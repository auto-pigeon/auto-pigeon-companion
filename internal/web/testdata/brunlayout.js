// Build & Run's one primary action, measured in the real page at one window
// size (NEW_1012, issue #50).
//
// The page is the real one against the real server, with two editor requests on
// their own cards and every "Run options" disclosure open, so the right-hand
// column is as tall as it gets. What is measured is where the primary stands
// while a person scrolls through the form and moves through it with the keyboard,
// at the window size the Go driver chose:
//
//   wide (> 60rem): two columns. The primary must be inside the window at EVERY
//     scroll position, must be the element under its own centre (so it can be
//     pressed), and a control reached with the keyboard must not end up behind it.
//   narrow (<= 60rem): one column in the same reading order, the primary an
//     ordinary in-flow element (not sticky, not fixed) that scrolling and the
//     keyboard both reach.
//   both: exactly one visible primary, and the page never scrolls sideways.
//
// Every number is logged, so the first failing position is in the output.

"use strict";

(async () => {
  const steps = [];
  let fatal = "";
  const log = (text) => {
    fetch("/journey/log", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ text: String(text) }) }).catch(() => {});
  };
  const record = (step, ok, detail) => {
    steps.push({ step, ok, detail: String(detail || "") });
    log(`${ok ? "ok  " : "FAIL"} ${step} — ${detail || ""}`);
  };
  const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
  window.addEventListener("error", (event) => log(`page error: ${event.message} (${event.filename}:${event.lineno})`));

  const $ = (id) => document.getElementById(id);
  const textOf = (node) => (node ? node.textContent.replace(/\s+/g, " ").trim() : "");
  const visible = (node) => node && !node.hidden && node.offsetParent !== null && getComputedStyle(node).visibility !== "hidden";
  async function waitFor(what, predicate, timeout = 40000) {
    const deadline = Date.now() + timeout;
    for (;;) {
      const value = predicate();
      if (value) return value;
      if (Date.now() > deadline) {
        // What was on screen instead: a slow runner and a request that was let
        // go look the same without it (#59).
        const cards = [...document.querySelectorAll("#build-request .leak-request__card")].map(textOf).join(" || ");
        throw new Error(`timed out waiting for ${what}; play hidden=${$("area-play")?.hidden}; cards: ${cards.slice(0, 300)}; ` +
          `start hidden=${$("play-start")?.hidden}; note: ${textOf($("play-request-note"))}; map=${$("play-map")?.value} ` +
          `revision=${$("play-revision")?.value}; review: ${textOf($("play-review")).slice(0, 160)}`);
      }
      await sleep(50);
    }
  }
  const rect = (node) => { const r = node.getBoundingClientRect(); return { top: r.top, bottom: r.bottom, left: r.left, right: r.right }; };
  const overlap = (a, b) => a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom;
  const round = (n) => Math.round(n);

  try {
    const settings = await (await fetch("/journey/config")).json();
    const mode = settings.mode;
    // build_run: two editor build requests; leak: a leak request on the same
    // page; build: "File on this computer", where the primary is Build.
    if (mode === "build") {
      await waitFor("the source choice", () => visible($("play-source-local")) || $("play-source-local")?.offsetParent !== null);
      $("play-source-local").click();
      await waitFor("the Build button", () => visible($("build-start")));
    } else if (mode === "leak") {
      await waitFor("the leak request's card", () => $("leak-request") && !$("leak-request").hidden && textOf($("leak-request")) !== "");
      await waitFor("the primary", () => visible($("play-start")) || visible($("build-start")));
    } else {
      await waitFor("the first request's card",
        () => [...document.querySelectorAll("#build-request .leak-request__card")].some((card) => /Ready in Build & Run/.test(textOf(card))));
      await waitFor("the primary", () => visible($("play-start")));
    }
    // The run options, open: the right-hand column at its tallest.
    for (const details of document.querySelectorAll("#area-play details.brun-options")) details.open = true;
    await sleep(300);

    const primary = visible($("build-start")) ? $("build-start") : $("play-start");
    const form = document.querySelector("#area-play .brun-form");
    const viewport = { width: window.innerWidth, height: window.innerHeight };
    const columns = getComputedStyle(form).gridTemplateColumns.split(" ").length;
    const wide = viewport.width > 16 * 60;
    const maxScroll = () => document.documentElement.scrollHeight - viewport.height;
    log(`mode ${mode}, primary #${primary.id}, window ${viewport.width}x${viewport.height}, ${columns} column(s), page ${document.documentElement.scrollHeight}px tall, ` +
      `form ${round(rect(form).top + scrollY)}..${round(rect(form).bottom + scrollY)}, primary at y=${round(rect(primary).top + scrollY)}`);
    record(`${wide ? "wide" : "narrow"} window gets ${wide ? "two columns" : "one column"}`, columns === (wide ? 2 : 1),
      `${viewport.width}px wide, ${columns} column(s)`);

    // One primary on the form, visible and enabled: the Build button is the
    // other mode's. The editor's request cards have actions of their own (a
    // waiting request's "Open"); they are not the form's primary.
    // (Enabled or not: the position does not depend on it, and in this fixture
    // the primary waits on the request's own-WADs step, so it is disabled.)
    const primaries = [...document.querySelectorAll("#area-play .brun-form button.primary")]
      .filter((button) => visible(button) && !button.closest(".request-card") && !button.closest(".leak-request__card"));
    record("exactly one primary action on the form", primaries.length === 1 && primaries[0] === primary,
      `${primaries.map((button) => button.id || textOf(button)).join(",")} (disabled=${primary.disabled})`);

    // Reading order: map, run after build, review — left column first.
    const order = ["brun-map-title", "brun-run-title", "brun-review-title"].map((id) => $(id));
    const sequence = order.every((node, index) => index === 0 || (order[index - 1].compareDocumentPosition(node) & Node.DOCUMENT_POSITION_FOLLOWING));
    record("the reading order is Map, Run after build, Review", sequence, "");

    // The page does not scroll sideways.
    record("no horizontal overflow", document.documentElement.scrollWidth <= viewport.width,
      `scrollWidth ${document.documentElement.scrollWidth} vs ${viewport.width}`);

    // Scroll through the whole form; where is the primary at each position?
    const positions = [];
    const bad = [];
    const stop = Math.min(maxScroll(), rect(form).bottom + scrollY);
    for (let y = 0; y <= Math.max(stop, 0) + 1; y += Math.max(40, Math.round(viewport.height / 8))) {
      window.scrollTo(0, y);
      await sleep(60);
      const at = rect(primary);
      const centre = document.elementFromPoint((at.left + at.right) / 2, (at.top + at.bottom) / 2);
      const inside = at.top >= 0 && at.bottom <= viewport.height;
      const pressable = Boolean(centre && (centre === primary || primary.contains(centre)));
      positions.push(`${round(scrollY)}:${round(at.top)}${inside ? "" : "!"}${pressable ? "" : "x"}`);
      // While the form is on screen the primary must be reachable without
      // scrolling to it.
      const formOnScreen = rect(form).bottom > 0 && rect(form).top < viewport.height;
      if (wide && formOnScreen && (!inside || !pressable)) bad.push(`scrollY ${round(scrollY)}: primary ${round(at.top)}..${round(at.bottom)} of ${viewport.height}${pressable ? "" : ", covered"}`);
    }
    log(`primary top at each scroll position (scrollY:top, ! outside the window, x covered): ${positions.join(" ")}`);
    const holder = primary.closest(".brun-dock") || primary.closest(".brun-footer") || primary;
    if (wide) {
      record("the primary is inside the window and pressable at every scroll position of the form", bad.length === 0,
        bad.length ? `${bad.length} failing; first: ${bad[0]}` : `${positions.length} positions`);
    } else {
      const sticky = ["sticky", "fixed"].includes(getComputedStyle(holder).position) ||
        ["sticky", "fixed"].includes(getComputedStyle(document.querySelector(".brun-review")).position);
      record("narrow: the primary is an ordinary in-flow element", !sticky, "");
      window.scrollTo(0, 0);
      primary.scrollIntoView({ block: "center" });
      await sleep(60);
      const at = rect(primary);
      record("narrow: scrolling reaches the primary", at.top >= 0 && at.bottom <= viewport.height, `${round(at.top)}..${round(at.bottom)} of ${viewport.height}`);
    }

    // The keyboard: every control of the form, focused the way Tab focuses it,
    // must end up in the window and not behind the primary.
    window.scrollTo(0, 0);
    const selector = ["a[href]", "button", "input", "select", "textarea", "summary"].map((tag) => `#area-play .brun-form ${tag}`).join(", ");
    const controls = [...document.querySelectorAll(selector)]
      .filter((node) => visible(node) && !node.disabled && node.tabIndex >= 0 && node !== primary && !primary.contains(node))
      // Tab does not reach what a closed disclosure holds (its own summary excepted).
      .filter((node) => { for (let up = node.parentElement; up; up = up.parentElement) { if (up.tagName === "DETAILS" && !up.open) return false; } return true; });
    const hidden = [];
    for (const control of controls) {
      control.focus();
      await sleep(90);
      const at = rect(control);
      const behind = overlap(at, rect(primary)) && getComputedStyle(holder).position !== "static";
      if (at.bottom < 0 || at.top > viewport.height || behind) {
        hidden.push(`${control.id || control.tagName.toLowerCase() + (control.name ? "[" + control.name + "]" : "") + "(" + textOf(control).slice(0, 24) + ")"} ` +
          `${round(at.top)}..${round(at.bottom)} at scrollY ${round(scrollY)}${behind ? " behind the primary" : ""}, in ${control.closest("[id]")?.id || "?"}, ` +
          `position ${getComputedStyle(control).position}`);
      }
    }
    record("a control reached with the keyboard is in the window and not behind the primary", hidden.length === 0,
      hidden.length ? `${hidden.length} of ${controls.length}; first: ${hidden[0]}; then: ${hidden.slice(1, 4).join(" | ")}` : `${controls.length} controls`);
    // The fixture parks the primary on a step of its own, disabled, and a disabled
    // button cannot take focus. This measures where the keyboard can REACH it, so
    // it is enabled in the DOM for the focus alone; nothing is pressed.
    primary.disabled = false;
    primary.focus();
    await sleep(90);
    const last = rect(primary);
    record("the keyboard reaches the primary itself", document.activeElement === primary && last.top >= 0 && last.bottom <= viewport.height,
      `${round(last.top)}..${round(last.bottom)} of ${viewport.height}`);
  } catch (error) {
    fatal = error.message;
    log(`stopped: ${error.message}`);
  }
  await fetch("/journey/report", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ steps, error: fatal }),
  });
})();
