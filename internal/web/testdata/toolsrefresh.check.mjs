// When the lists the person is looking at are read again (tools.js), run on the
// shipped file against a page this script stubs (NEW_1338, AUCOM #66).
//
// The page asks the Companion about the build tools by itself, and the Build &
// Run list of pipelines (and Profiles) says what a build can use. What a build
// can use changes when a toolchain is installed or replaced, and ALSO when the
// Companion finishes asking the installed programs what they are, which moves
// no tool's phase or version. #66 was a page that kept "Other pipelines (10 need
// setup)" after the tools were installed, until it was reloaded.
//
//   - a background check that ends                       reads the visible lists again, once
//   - an installation replaced by the same version       reads them again (the version did not move)
//   - an install that ran and ended, failed or not        reads them again, once
//   - a replacement the Companion has decided on          is polled for quickly while it can happen,
//                                                         for a bounded time, and not at all once it failed
//   - a status that did not move                          reads nothing and asks again slowly

import { readFileSync } from "node:fs";
import assert from "node:assert/strict";

const source = readFileSync(new URL("../assets/tools.js", import.meta.url), "utf8");
const FAST = 2500;
const SLOW = 60000;

function element(tag, options = {}) {
  const node = {
    tag, children: [], listeners: {}, hidden: false, disabled: false, checked: false, value: "", dataset: {},
    textContent: options.text || "", className: options.className || "", attrs: options.attrs || {},
    style: {}, classList: { add() {}, remove() {}, toggle() {}, contains: () => false },
    append(...items) { node.children.push(...items); },
    prepend(...items) { node.children.unshift(...items); },
    replaceChildren(...items) { node.children = items; },
    addEventListener(type, listener) { node.listeners[type] = listener; },
    setAttribute(name, value) { node.attrs[name] = value; },
    removeAttribute(name) { delete node.attrs[name]; },
    querySelector: () => null, querySelectorAll: () => [], focus() {}, contains: () => false,
  };
  for (const child of options.children || []) node.children.push(child);
  return node;
}

const nodes = {};
const $ = (id) => (nodes[id] ??= element("div"));
$("area-play").hidden = false;
$("area-profiles").hidden = true;
let answer = null;
const timers = [];
const reads = [];
const events = [];
let now = 1_000_000;
const window = {
  AUCOM: {
    $, el: element, record() {}, trapFocus() {},
    areas: { play: { refresh: () => { reads.push("play"); } }, profiles: { refresh: () => { reads.push("profiles"); } } },
    t: (message, slots = {}) => message.replace(/\{(\w+)\}/g, (_, key) => String(slots[key])),
    bytes: (n) => String(n), when: (v) => String(v),
    setMessage: (id, message) => { $(id).textContent = message; },
    withBusy: async (_button, work) => work(),
    api: async () => ({ ok: true, body: answer() }),
  },
  setTimeout: (fn, ms) => { timers.push({ fn, ms }); return timers.length; },
  clearTimeout() {},
  addEventListener() {},
  sessionStorage: { getItem: () => null, removeItem() {} },
};
const document = {
  createTextNode: (value) => ({ textContent: value }),
  querySelector: (selector) => (selector.startsWith("[data-dismiss") ? element("div") : null),
  dispatchEvent: (event) => { events.push(event?.type); }, activeElement: null,
};
class FakeEvent { constructor(type) { this.type = type; } }
const FakeDate = class extends Date { static now() { return now; } };
const tick = () => new Promise((resolve) => setImmediate(resolve));

const tool = (id, extra = {}) => ({ id, title: id, kind: "toolchain", releases_url: "https://example.test/" + id, phase: "ready", version: "1.0", active: { dir: `/t/${id}/1.0-a`, version: "1.0" }, ...extra });
const status = (tools, extra = {}) => ({ available: true, setting_up: false, tools, profiles: {}, ...extra });

// next runs the page's pending timer (the next poll) and lets it settle.
async function next() {
  const timer = timers.pop();
  assert.ok(timer, "the page scheduled no further poll");
  await timer.fn();
  await tick();
  return timer.ms;
}
const reset = () => { reads.length = 0; events.length = 0; };

answer = () => status([tool("ericw-tools"), tool("q3map2")]);
new Function("window", "document", "CustomEvent", "Date", source)(window, document, FakeEvent, FakeDate);
await tick();
assert.equal(timers.at(-1).ms, SLOW, "an idle first look is not polled fast");
assert.deepEqual(reads, [], "the first look reads nothing again: the page has just read its lists");

// A status that did not move reads nothing, and the next look is the slow one.
reset();
assert.equal(await next(), SLOW);
assert.deepEqual(reads, [], "an unchanged status read the lists again");
assert.equal(timers.at(-1).ms, SLOW);

// 1. A background check ends. No tool moved; what a build can use did.
reset();
answer = () => status([tool("ericw-tools"), tool("q3map2")], { checks: [{ kind: "checking_programs", detail: "EricW tools (Quake)" }] });
await next();
assert.deepEqual(reads, [], "a check that started is not news");
assert.equal(timers.at(-1).ms, FAST, "a running check is polled quickly");
answer = () => status([tool("ericw-tools"), tool("q3map2")]);
await next();
assert.deepEqual(reads, ["play"], "a check that ended must read the visible lists again, once (the hidden Profiles page is not read)");
assert.equal(timers.at(-1).ms, SLOW, "after the check the page goes back to the slow look");
reset();
await next();
assert.deepEqual(reads, [], "the lists were read again after the same check twice");

// 2. A replacement of the same version: the version did not move, the installation did.
reset();
answer = () => status([tool("ericw-tools", { active: { dir: "/t/ericw-tools/1.0-a.1", version: "1.0" } }), tool("q3map2")]);
await next();
assert.deepEqual(reads, ["play"], "an installation replaced by the same version must read the lists again");
reset();
await next();
assert.deepEqual(reads, [], "and only once");

// 3. An install that runs and ends: no read while it runs, one when it ends.
reset();
answer = () => status([tool("ericw-tools", { phase: "downloading", version: "1.1", active: undefined, done: 1, total: 10 }), tool("q3map2")], { setting_up: true });
await next();
assert.deepEqual(reads, [], "an install that has only started read the lists");
assert.equal(timers.at(-1).ms, FAST);
answer = () => status([tool("ericw-tools", { version: "1.1", active: { dir: "/t/ericw-tools/1.1-b", version: "1.1" } }), tool("q3map2")]);
await next();
assert.deepEqual(reads, ["play"], "an install that ended read the lists " + reads.length + " times");
assert.deepEqual(events, ["aucom:tools-ready"]);
assert.equal(timers.at(-1).ms, SLOW);

// 4. An install that failed also ends: the lists are read once, and it is not polled fast any more —
// though the server goes on saying "setting up" for a tool that is not installed.
reset();
answer = () => status([tool("ericw-tools", { phase: "downloading", version: "1.2", done: 1, total: 10 }), tool("q3map2")]);
await next();
answer = () => status([tool("ericw-tools", { phase: "failed", version: "1.2", detail: "download failed", active: undefined }), tool("q3map2")], { setting_up: true });
await next();
assert.equal(reads.length, 1, "a failed install read the lists " + reads.length + " times");
assert.equal(timers.at(-1).ms, SLOW, "a failed install is polled fast for ever");
reset();
await next();
assert.deepEqual(reads, [], "a failed install keeps reading the lists");

// 5. A replacement the Companion has decided on (a "repair"): nothing in the
// tool's phase says so, and it can begin and end between two slow looks.
answer = () => status([tool("ericw-tools", { phase: "ready", version: "1.1", active: { dir: "/t/ericw-tools/1.1-b", version: "1.1" } }), tool("q3map2")]);
await next();
reset();
const repairing = () => status([tool("ericw-tools", { repair: "its installation lives outside this folder" }), tool("q3map2")]);
answer = repairing;
await next();
assert.equal(timers.at(-1).ms, FAST, "a replacement that is about to happen is polled for slowly: the page can miss all of it");
now += 120_000;
await next();
assert.equal(timers.at(-1).ms, FAST, "two minutes into the same replacement it is still being watched");
now += 90_000;
await next();
assert.equal(timers.at(-1).ms, SLOW, "a replacement that does not happen for ever is polled fast for ever");
// It does happen, after all: the lists are read again whatever the cadence was.
reset();
answer = () => status([tool("ericw-tools", { active: { dir: "/t/ericw-tools/1.1-b.1", version: "1.1" } }), tool("q3map2")]);
await next();
assert.deepEqual(reads, ["play"]);
// One that failed is not polled fast: nothing is going to happen soon.
answer = () => status([tool("ericw-tools", { repair: "its installation is damaged", failure: { version: "1.1", error: "offline" } }), tool("q3map2")]);
await next();
assert.equal(timers.at(-1).ms, SLOW, "a replacement that failed is polled fast");

console.log("ok: the visible lists are read again when a check ends, an installation is replaced, or an install ends; a pending replacement is watched for a bounded time");
