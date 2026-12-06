// Build & Run when the engine it will run is bound to another game folder
// while the page is open (NEW_992, the sibling of issue #2), driven inside the
// real page with a Quake II build.
//
// Issue #2 was the Package page. Build & Run draws the same fact — "The game is
// at {folder}. The Companion will create {mod} beside baseq2" — from the engine
// list it loaded when the area was shown, while Start resolves the folder from
// the binding file at the moment it runs. A person who re-binds in Profiles, a
// second window or a terminal and comes back to this one must be told the
// folder the run will write to, and must not have to answer anything again.
//
// What is retained across the re-bind is asserted as carefully as what
// changes: only the derived selection is refreshed, never the person's own
// choices.

"use strict";

(async () => {
  const steps = [];
  let fatal = "";
  const log = (text) => {
    fetch("/journey/log", { method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ text: String(text) }) }).catch(() => {});
  };
  const record = (step, ok, detail) => {
    steps.push({ step, ok, detail: String(detail || "") });
    log(`${ok ? "ok  " : "FAIL"} ${step} — ${detail || ""}`);
  };
  const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
  window.addEventListener("error", (event) => log(`page error: ${event.message} (${event.filename}:${event.lineno})`));
  async function waitFor(what, predicate, timeout = 30000) {
    const deadline = Date.now() + timeout;
    for (;;) {
      let value = null;
      try { value = await predicate(); } catch { value = null; }
      if (value) return value;
      if (Date.now() > deadline) throw new Error(`timed out waiting for ${what}`);
      await sleep(100);
    }
  }
  const $ = (id) => document.getElementById(id);
  const visible = (node) => node && !node.hidden && node.offsetParent !== null;
  const textOf = (node) => (node ? node.textContent || "" : "");
  const setValue = (node, value) => {
    node.value = value;
    node.dispatchEvent(new Event("input", { bubbles: true }));
    node.dispatchEvent(new Event("change", { bubbles: true }));
  };
  const line = () => textOf($("play-game-root"));

  try {
    const settings = await (await fetch("/journey/config")).json();
    await waitFor("the page", () => $("identity") && textOf($("identity")).length > 0);
    $("sign-in-open").click();
    await waitFor("the sign-in dialog", () => visible($("first-run")));
    setValue($("email"), settings.email);
    setValue($("password"), settings.password);
    $("sign-in-form").requestSubmit();
    await waitFor("a signed-in session", () => window.AUCOM.status?.authenticated === true);
    await waitFor("Build & Run", () => visible($("area-play")), 20000);
    window.location.hash = "#play";
    await sleep(200);

    await waitFor("the map list", () => $("play-map").options.length > 1);
    setValue($("play-map"), settings.asset_id);
    await waitFor("the revisions", () => $("play-revision").options.length > 0);
    setValue($("play-map-name"), "q2room");
    await waitFor("the build profiles", () => $("play-pipeline").options.length > 1);
    setValue($("play-pipeline"), settings.pipeline_id);
    await waitFor("the stages", () => $("play-stages").children.length > 0);
    await waitFor("the engines", () => $("play-engine").options.length > 1);
    setValue($("play-engine"), settings.engine_id);
    await waitFor("the actions", () => $("play-action").options.length > 0);
    await waitFor("the review", () => textOf($("play-review")).includes("Where files will be written"), 40000);
    await waitFor("the package card", () => $("play-review-attention").querySelector("#play-grant-basis"), 10000);
    setValue($("play-grant-basis"), "own_work");
    await waitFor("the summary to restate the answer", () => textOf($("play-final-summary")).includes("It is my own work"));

    // --- bound to A ---------------------------------------------------------
    record("bound to the first folder, the page names it",
      line().includes(settings.root_before) && !line().includes(settings.root_after), line().slice(0, 160));

    // --- the engine is bound to B, under the open page -----------------------
    const rebound = await fetch("/journey/rebind", { method: "POST" });
    record("the engine is bound again, to another folder, with this page open", rebound.status === 204, `HTTP ${rebound.status}`);
    // The person comes back to this window. The page was not told anything else.
    window.dispatchEvent(new Event("focus"));
    document.dispatchEvent(new Event("visibilitychange"));
    let named = true;
    await waitFor("the line to name the new folder", () => line().includes(settings.root_after), 8000).catch(() => { named = false; });
    record("coming back to the page, the line names the folder the run will write to",
      named && !line().includes(settings.root_before), line().slice(0, 200));

    // --- only the derived selection moved -------------------------------------
    record("the person's own choices are kept: engine, build profile, map name, answer about their files",
      $("play-engine").value === settings.engine_id && $("play-pipeline").value === settings.pipeline_id &&
        $("play-map-name").value === "q2room" && $("play-grant-basis").value === "own_work" &&
        $("play-map").value === settings.asset_id,
      `engine ${$("play-engine").value} · pipeline ${$("play-pipeline").value} · name ${$("play-map-name").value} · basis ${$("play-grant-basis").value}`);
    await waitFor("the review of the new folder", () => textOf($("play-review")).includes("Where files will be written") &&
      !/Checking setup/.test(textOf($("play-start-message"))), 40000);
    await waitFor("Start to be offered again", () => !$("play-start").disabled && textOf($("play-final-summary")).includes("It is my own work"), 20000);
    record("the summary names the new folder and can start, with no question asked again",
      textOf($("play-final-summary")).includes(settings.root_after) && !textOf($("play-final-summary")).includes(settings.root_before),
      textOf($("play-final-summary")).replace(/\s+/g, " ").slice(0, 200));

    // --- the run goes where the line said ------------------------------------
    $("play-start").click();
    const run = await waitFor("the run to finish", async () => {
      const { ok, body } = await window.AUCOM.api("/api/v1/play/runs");
      const newest = ok && (body.items || [])[0];
      return newest && !newest.active ? newest : null;
    }, 90000);
    // The drawer polls; the card is drawn again once it has the finished run.
    const details = await waitFor("the run's card to show where the engine loaded the package from",
      () => /accepted/.test(textOf(document.querySelector(".activity-run details"))) &&
        textOf(document.querySelector(".activity-run details")), 20000)
      .catch(() => textOf(document.querySelector(".activity-run details")));
    record("the run succeeded, and the engine loaded the package from the new folder, never the old one",
      run.state === "succeeded" && details.includes(settings.root_after + "/aup-q2room/q2room.pak") && !details.includes(settings.root_before),
      `${run.state}: ${details.replace(/\s+/g, " ").slice(0, 260)}`);
    // Stop the engine this journey started, through the package panel.
    const latest = await window.AUCOM.api(`/api/v1/q2/installs/${encodeURIComponent(run.installation?.id || "")}/runs`);
    if (latest.ok && latest.body.run) {
      await window.AUCOM.api(`/api/v1/q2/runs/${encodeURIComponent(latest.body.run.id)}/cancel`, { method: "POST" });
    }
  } catch (err) {
    fatal = err && err.message ? err.message : String(err);
    log("fatal: " + fatal);
  }
  await fetch("/journey/report", { method: "POST", headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ steps, error: fatal }) });
})();
