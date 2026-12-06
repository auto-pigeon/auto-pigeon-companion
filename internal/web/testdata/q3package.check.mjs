// The Package → Install page (q3package.js, both families) when the engine it
// names is bound to another game folder while the page is open (NEW_992,
// issue #2), run on the shipped file against a page this script stubs.
//
//   node q3package.check.mjs [path-to-another-q3package.js]
//
// The optional path is the negative control: the same check against the file
// as it was before the fix, which must fail it.
//
// What is stubbed, and what is not. The page's own state machine is the
// shipped file, unmodified. Stubbed: the DOM (generic elements), the helpers
// core.js owns (`el`, `t`, `api`, `withBusy`…), and the server — which answers
// from `server`, the one value this script changes to re-bind. The engine
// select's choosing rule (`executionChoices`) is copied from core.js so the
// engine stays selected across a refresh the way the real one does.
//
// For each family: the line under the engine names the folder Install will
// write to, before and after a re-bind, and what a person typed is not reset.

import { readFileSync } from "node:fs";
import assert from "node:assert/strict";

const path = process.argv[2] || new URL("../assets/q3package.js", import.meta.url);
const source = readFileSync(path, "utf8");

function element(tag, options = {}) {
  const node = {
    tag, children: [], hidden: false, disabled: false, checked: false, value: "", dataset: {}, placeholder: "",
    className: options.className || "", attrs: options.attrs || {}, handlers: {},
    style: {}, classList: { add() {}, remove() {}, toggle() {}, contains: () => false },
    append(...items) { node.children.push(...items); },
    prepend(...items) { node.children.unshift(...items); },
    replaceChildren(...items) { node.own = ""; node.children = items; },
    addEventListener(type, handler) { node.handlers[type] = handler; },
    setAttribute(name, v) { node.attrs[name] = v; }, removeAttribute() {},
    querySelector: () => null, querySelectorAll: () => [], remove() {},
    focus() { node.focused = true; }, contains: () => false, checkVisibility: () => true,
    closest: () => element("div"),
    get childElementCount() { return node.children.length; },
    // As in a page: assigning text drops the children, and reading it gives
    // the text of the whole subtree.
    own: options.text || "",
    get textContent() { return node.own + node.children.map((c) => (typeof c === "string" ? c : c.textContent ?? "")).join(""); },
    set textContent(value) { node.own = String(value); node.children = []; },
  };
  for (const child of options.children || []) node.children.push(child);
  return node;
}
const nodes = {};
const $ = (id) => (nodes[id] ??= element("div"));
const tick = () => new Promise((resolve) => setImmediate(resolve));
async function settle() { for (let i = 0; i < 12; i++) await tick(); }

// The server: what `GET <api>/engines` answers is whatever binding the script
// last set. A re-bind is `server.root = ...`; nothing tells the page.
const server = { root: "", ready: true, problem: "" };
const calls = [];
const engineView = () => ({
  id: "fixture.engine", name: "Fixture engine", game_root: server.root,
  set_up: server.ready, problem: server.ready ? undefined : server.problem,
  actions: [{ id: "play_map", title: "Play", ready: server.ready, options: [], session_role: "client" }],
});
const installation = () => ({
  id: "inst-1", kind: "managed", game_root: server.root, fs_game: "mod", base_game: "baseq3",
  base_path: server.root, archive: { path: server.root + "/mod/map.pk3" }, load_order: [], bound_packages: [],
  complete: true, map_name: "map", map_member: { path: "maps/map.bsp", sha256: "sha256:00" },
});
const package_ = { id: "pkg-1", archive: { file: "map.pk3", sha256: "sha256:00", size: 1, entries: 1 }, complete: true,
  grants: [], plan: { not_carried: [] }, archive_path: "/p/map.pk3" };
async function api(path, init = {}) {
  calls.push({ method: init.method || "GET", path, body: init.body });
  if (path.endsWith("/engines")) return { ok: true, body: { engines: [engineView()] } };
  if (path.includes("/packages?build=")) return { ok: true, body: { packages: [package_] } };
  if (path.endsWith("/installs") && !init.method) return { ok: true, body: { installations: [] } };
  if (path.endsWith("/installs/preview") || path.endsWith("/installs")) return { ok: true, body: { installation: installation() } };
  return { ok: false, body: { error: "not under test" } };
}

// Copied from core.js: the selection rule the page relies on to keep its engine.
function executionChoices(select, items, previous, ready, label, placeholder, chooseReady = false, retain = false) {
  select.replaceChildren(element("option", { text: placeholder, attrs: { value: "" } }));
  for (const item of items) select.append(element("option", { text: label(item), attrs: { value: item.id } }));
  select.value = items.some((item) => item.id === previous && (retain || ready(item))) ? previous
    : !previous && chooseReady ? items.find(ready)?.id || "" : "";
  return select.value;
}

const listeners = {};
const window = {
  AUCOM: {
    $, el: element, api, executionChoices, record() {}, badge: (text) => element("span", { text }),
    bytes: (n) => String(n), t: (message, slots = {}) => message.replace(/\{(\w+)\}/g, (_, key) => String(slots[key])),
    setMessage: (id, message) => { $(id).textContent = message; },
    busy: (id, message) => { $(id).textContent = message; },
    withBusy: async (_button, work) => work(),
  },
  addEventListener: (type, listener) => { (listeners[`window:${type}`] ??= []).push(listener); },
  setTimeout, clearTimeout, setInterval: () => 0, clearInterval() {},
};
const document = {
  hidden: false,
  addEventListener: (type, listener) => { (listeners[`document:${type}`] ??= []).push(listener); },
  createTextNode: (value) => ({ textContent: value }), activeElement: null,
};
new Function("window", "document", "CSS", source)(window, document, { escape: (value) => value });
const page = window.AUCOM.q3package;
const fire = async (target, type) => { for (const listener of listeners[`${target}:${type}`] || []) listener(); await settle(); };
const press = async (id) => { await $(id).handlers.click({ currentTarget: $(id) }); await settle(); };
const line = () => $("q3pkg-engine-note").textContent;
const posted = (suffix) => calls.filter((call) => call.method === "POST" && call.path.endsWith(suffix));

for (const family of ["quake3", "quake2"]) {
  const label = (text) => `${family}: ${text}`;
  calls.length = 0;
  Object.assign(server, { root: "/games/A", ready: true, problem: "" });

  // The page is open on a built map, at the install step, bound to A.
  page.show({ engine_family: family, build_id: `build-${family}`, state: "succeeded",
    outputs: [{ name: "bsp", path: "/b/map.bsp" }] }, false);
  await settle();
  assert.equal($("q3pkg-engine").value, "fixture.engine", label("the ready engine is chosen"));
  assert.equal(line(), "Its game folder: /games/A", label("the line names the bound folder"));
  assert.equal($("q3pkg-step-install").hidden, false, label("the install step is open"));

  // What the person has typed, and a preview made for A.
  $("q3pkg-mod").value = "my-mod";
  $("q3pkg-basegame").value = "my-base";
  $("q3pkg-into").value = "game_folder";
  await press("q3pkg-install-preview");
  assert.ok($("q3pkg-install-out").children.length > 0, label("a preview of A is on the page"));

  // 1. The engine is bound to B — in Profiles, another window or a terminal.
  //    The person comes back to this window.
  server.root = "/games/B";
  const listings = calls.filter((call) => call.path.endsWith("/engines")).length;
  await fire("window", "focus");
  assert.ok(calls.filter((call) => call.path.endsWith("/engines")).length > listings,
    label("coming back to the window asks the server for the engine again"));
  assert.equal(line(), "Its game folder: /games/B", label("after a re-bind the line names the NEW folder"));
  assert.equal($("q3pkg-install-out").children.length, 0, label("a preview made for the old folder is gone"));

  // 2. Only the derived selection was refreshed.
  assert.equal($("q3pkg-engine").value, "fixture.engine", label("the engine choice is kept"));
  assert.equal($("q3pkg-mod").value, "my-mod", label("the mod folder somebody typed is kept"));
  assert.equal($("q3pkg-basegame").value, "my-base", label("the base game somebody typed is kept"));
  assert.equal($("q3pkg-into").value, "game_folder", label("the target kind somebody chose is kept"));

  // 3. The page was NOT told (another window re-binds to C and this one never
  //    gets focus back). Install still never writes into a folder the page had
  //    not shown: the binding is read again first, Install stops, shows C.
  server.root = "/games/C";
  const installsBefore = posted("/installs").length;
  await press("q3pkg-install");
  assert.equal(posted("/installs").length, installsBefore, label("Install did not write on the stale page"));
  assert.match($("q3pkg-install-message").textContent, /game folder changed to \/games\/C\. Nothing was written/,
    label("it says the folder changed and that nothing was written"));
  assert.equal(line(), "Its game folder: /games/C", label("and the line now names C"));
  await press("q3pkg-install");
  assert.equal(posted("/installs").length, installsBefore + 1, label("the second press installs"));
  assert.match($("q3pkg-install-out").textContent, /Your game folder\/games\/C/,
    label("the written installation names the folder it wrote to"));
  const sent = Object.keys(posted("/installs").at(-1).body).sort().join(",");
  assert.equal(sent, family === "quake2" ? "engine,mod,package" : "base_game,engine,into,mod,package",
    label("the request names no folder: the game folder is the engine's own setup"));

  // 4. The program the engine runs is gone. The engine is no longer one that
  //    can be chosen, so no folder is claimed for it: the line sends the
  //    person to setup, the list says "needs setup", and Install is off.
  server.ready = false;
  server.problem = "engine-helper is not where this profile points";
  await fire("window", "focus");
  assert.doesNotMatch(line(), /Its game folder/, label("no folder is claimed for an engine that cannot run"));
  assert.match(line(), /Choose a ready/, label("the line asks for a ready engine"));
  assert.match($("q3pkg-engine").children.at(-1).textContent, /needs setup/, label("the engine is listed as needing setup"));
  assert.equal($("q3pkg-install").disabled, true, label("Install is off while the engine is not ready"));
  assert.equal($("q3pkg-install-preview").disabled, true, label("so is the preview"));
  server.ready = true;
  await fire("window", "focus");
  assert.equal(line(), "Its game folder: /games/C", label("bound again, the line names the folder again"));
  assert.equal($("q3pkg-install").disabled, false, label("Install is on again"));

  // 5. A hidden window is not a reason to ask: nothing is read while away.
  server.root = "/games/D";
  document.hidden = true;
  const quiet = calls.length;
  await fire("document", "visibilitychange");
  assert.equal(calls.length, quiet, label("a hidden window asks nothing"));
  document.hidden = false;
  await fire("document", "visibilitychange");
  assert.equal(line(), "Its game folder: /games/D", label("shown again, it reads the binding"));
  console.log(`ok ${family}`);
}
console.log("q3package re-bind: ok");
