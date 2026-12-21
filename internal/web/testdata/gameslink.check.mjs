// NEW_1341 (AUCOM #27): a join link handed to a Companion whose page is already
// open starts no second browser, so the open page has to notice it itself.
//
// Runs games.js itself — the file the page loads — against a page and a server
// this script controls: what the page asks for is answered by hand, and what it
// does (moves to Games, or does nothing) is what is asserted.

import { readFileSync } from "node:fs";
import assert from "node:assert/strict";

const source = readFileSync(new URL("../assets/games.js", import.meta.url), "utf8");

// `first` is what the server says when the page loads; the page's first read is
// made at load, before anything else can answer.
async function load(first = "") {
  const node = () => new Proxy({ hidden: false, value: "", textContent: "", classList: { add() {}, remove() {} } }, {
    get: (target, name) => (name in target ? target[name] : () => {}),
    set: (target, name, value) => { target[name] = value; return true; },
  });
  const nodes = {};
  const moved = [], asked = [];
  let answer = { ok: true, body: { received_at: first } };
  let interval = null;
  const heard = { focus: null, visibility: null };
  const window = {
    AUCOM: {
      $: (id) => (nodes[id] ||= node()), el: node, setMessage() {}, busy() {}, withBusy: async (_, work) => work(), announce() {},
      record() {}, badge: node, bytes: String, t: (text) => text, areas: {}, status: { authenticated: false },
      showArea(area) { moved.push(area); },
      api: async (path) => { asked.push(path); return answer; },
    },
    setInterval(fn) { interval = fn; },
    addEventListener(type, fn) { heard[type] = fn; },
  };
  const document = { hidden: false, addEventListener(type, fn) { heard.visibility = fn; } };
  new Function("window", "document", "CSS", source)(window, document, { escape: String });
  await new Promise((done) => setImmediate(done));
  asked.length = 0;
  return {
    moved, asked, heard, tick: async () => { await interval(); await new Promise((done) => setImmediate(done)); },
    say(body, ok = true) { answer = { ok, body }; },
  };
}

// 1. What was already there when the page opened is not "a link just arrived".
{
  const page = await load("2026-12-21T10:00:00Z");
  await page.tick();
  assert.deepEqual(page.moved, [], "a link from before the page opened moved it");
}

// 2. A link delivered while the page shows something else moves it to Games, once.
{
  const page = await load("");
  await page.tick();
  page.say({ received_at: "2026-12-21T10:01:00Z" });
  await page.tick();
  assert.deepEqual(page.moved, ["games"]);
  await page.tick();
  await page.tick();
  assert.deepEqual(page.moved, ["games"], "the same link moved the page again on every poll");
  assert.ok(page.asked.every((path) => path === "/api/v1/games/pending/received"), "the watcher asked for more than the stamp: " + page.asked);

  // The same link delivered again (the operating system does that) is a delivery.
  page.say({ received_at: "2026-12-21T10:02:00Z" });
  await page.tick();
  assert.deepEqual(page.moved, ["games", "games"]);

  // Cancelled: nothing waits, and nothing moves the page. The next link does.
  page.say({ received_at: "" });
  await page.tick();
  assert.deepEqual(page.moved, ["games", "games"]);
  page.say({ received_at: "2026-12-21T10:03:00Z" });
  await page.tick();
  assert.equal(page.moved.length, 3);
}

// 3. A failed read is not a link, and not a reason to forget what was seen.
{
  const page = await load("2026-12-21T10:00:00Z");
  await page.tick();
  page.say({ error: "x" }, false);
  await page.tick();
  page.say({ received_at: "2026-12-21T10:00:00Z" });
  await page.tick();
  assert.deepEqual(page.moved, []);
}

// 4. Coming back to the window asks at once, rather than waiting for the poll.
{
  const page = await load("");
  await page.tick();
  page.say({ received_at: "2026-12-21T10:04:00Z" });
  await page.heard.focus();
  await new Promise((done) => setImmediate(done));
  assert.deepEqual(page.moved, ["games"]);
}
console.log("games link watcher: ok");
