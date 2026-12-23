// The window that ends a pressed install (tools.js, NEW_1378, AUCOM #68), run on
// the shipped file against a page this script stubs: every asked tool ready says
// "Build tools installed"; some ready and some not names both and says where
// Retry is, without claiming the tools were installed; none ready opens no
// window. Retry then asks again for the failed tool only.

import { readFileSync } from "node:fs";
import assert from "node:assert/strict";

const source = readFileSync(new URL("../assets/tools.js", import.meta.url), "utf8");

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
const text = (node) => [node.textContent, ...(node.children || []).map(text)].filter(Boolean).join("");
const tick = () => new Promise((resolve) => setImmediate(resolve));

const TITLES = { "ericw-tools": "EricW tools (Quake)", q3map2: "Q3Map2 (Quake III)" };
const tool = (id, phase, extra = {}) => ({ id, title: TITLES[id], kind: "toolchain", releases_url: "https://example.test/" + id, phase, version: "1.0", ...extra });
const status = (tools) => ({ available: true, setting_up: tools.some((row) => row.phase !== "ready"), root: "/t/build-tools", tools, profiles: {} });

// install presses Install in the page's own window, lets the two tools settle as
// given, and returns what the page then did.
async function install(ericw, q3map2) {
  const nodes = {};
  const $ = (id) => (nodes[id] ??= element("div"));
  const windows = [];
  const calls = [];
  const pending = [];
  const settled = status([tool("ericw-tools", ericw), tool("q3map2", q3map2)]);
  let answer = status([tool("ericw-tools", "queued", { awaiting_install: true }), tool("q3map2", "queued", { awaiting_install: true })]);
  const window = {
    AUCOM: {
      $, el: element, record() {}, trapFocus() {}, areas: {},
      t: (message, slots = {}) => message.replace(/\{(\w+)\}/g, (_, key) => String(slots[key])),
      bytes: (n) => String(n), when: (v) => String(v),
      setMessage: (id, message) => { $(id).textContent = message; },
      withBusy: async (_button, work) => work(),
      confirmModal: async (dialog) => { windows.push(dialog); return true; },
      api: async (path, init = {}) => {
        calls.push([init.method || "GET", path]);
        if (path === "/api/v1/tools/install") answer = status([tool("ericw-tools", "downloading"), tool("q3map2", "downloading")]);
        return { ok: true, body: answer };
      },
    },
    setTimeout: (fn) => { pending.push(fn); return pending.length; },
    clearTimeout() {},
    addEventListener() {},
    sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} },
  };
  const document = {
    createTextNode: (value) => ({ textContent: value }),
    querySelector: (selector) => (selector.startsWith("[data-dismiss") ? element("div") : null),
    dispatchEvent() {}, activeElement: null,
  };
  new Function("window", "document", "CustomEvent", source)(window, document, class {});
  await tick();
  assert.equal(windows.length, 1, "the install was not offered");
  assert.equal(windows[0].title, "Install the Auto-Pigeon build tools");
  answer = settled;
  await pending.pop()();
  await tick();
  const notices = windows.slice(1).map((dialog) => [dialog.title, dialog.body, ...(dialog.content || []).map(text)]);
  return { $, notices, calls, press: async () => {
    const before = calls.length;
    await $("tools-setup-retry").listeners.click({ currentTarget: $("tools-setup-retry") });
    await tick();
    return calls.slice(before).filter(([method]) => method === "POST").map(([, path]) => path);
  } };
}

// Every asked tool ready: the window is the one it was.
let run = await install("ready", "ready");
assert.deepEqual(run.notices, [["Build tools installed", "The build tools were installed in this folder:", "/t/build-tools"]]);

// One ready, one failed: both are named, and Retry is pointed at.
run = await install("ready", "failed");
assert.deepEqual(run.notices, [["Some build tools were not installed", "Installed: EricW tools (Quake)",
  "Not installed: Q3Map2 (Quake III)", "To try again, open Activity and press Retry."]]);
assert.equal(run.$("tools-setup-retry").hidden, false, "Retry is not offered after a mixed result");
assert.equal(run.$("tools-setup").hidden, false);
assert.deepEqual(await run.press(), ["/api/v1/tools/q3map2/retry"], "Retry asked for more than the tool that failed");

// One ready, one that cannot be installed here: named, with no Retry to press.
run = await install("ready", "unsupported");
assert.deepEqual(run.notices, [["Some build tools were not installed", "Installed: EricW tools (Quake)", "Not installed: Q3Map2 (Quake III)"]]);
assert.equal(run.$("tools-setup-retry").hidden, true);

// None ready: no window claims anything; Retry is there.
run = await install("failed", "failed");
assert.deepEqual(run.notices, []);
assert.equal(run.$("tools-setup-retry").hidden, false);

console.log("ok: the window that ends an install names what was and was not installed, and Retry asks for the failed tool only");
