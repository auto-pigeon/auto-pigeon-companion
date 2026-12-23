---
id: aucom.ux
schema: aut-agent-module/1
repository: auto-pigeon-companion
title: One task per surface, the selected choice in the open, everything else one click away
authority:
  - aucom-ux-copy-and-disclosure
topics:
  - ux
  - copy
  - wording
  - disclosure
  - dialog
  - readiness
  - needs-setup
  - setup-link
  - leak-chooser
  - i18n
paths:
  - internal/web/assets/core.js
  - internal/web/assets/profiles.js
  - internal/web/assets/play.js
  - internal/web/assets/autobuild.js
  - internal/web/assets/leakrequest.js
  - internal/web/assets/buildrequest.js
  - internal/web/assets/account.js
  - internal/web/assets/app.js
  - internal/web/assets/notices.mjs
  - internal/web/assets/index.html
  - internal/web/assets/app.css
  - internal/web/assets/locales/it.js
---

# One task per surface, the selected choice in the open, everything else one click away

`NEW_345` came from one screenshot: the leak-test chooser with one READY pipeline selected, four
built-in pipelines that needed setup, a 321-word dialog that said the same missing compiler four
times, links to four pipeline pages where nothing could be set up, and its action footer below the
bottom of the window. Nothing was wrong in any single sentence. These rules are what fixed it, and
they bind every surface that offers a choice, says why something cannot start, or asks to run.

## The rules

- **Name the task and the action.** Before changing a surface, say its primary task in one sentence
  and its primary action in one verb phrase ("Choose a leak-test pipeline" / **Use pipeline**). The
  ordinary state is a title, at most two short sentences, the controls, the selected choice's state
  and the actions. Aim at 60 authored visible words for an ordinary dialog, not counting names and
  the mandated work-in-progress, legal and approval notices; never game the count.
- **The selected choice is said in the open; the others are not.** What the SELECTED item needs
  appears beside the control (`leak-pin-status`). What unrelated items need is ONE closed disclosure
  under the list — `core.js` `setupActions`, labelled by `SETUP_LABELS` ("Other pipelines (4 need
  setup)") — and an option's own label says only `— needs setup`. Never concatenate problem
  summaries into an option or a paragraph.
- **A setup link goes where the fix is.** A pipeline problem carries the tool profile, the stage and
  the program it is about (`readiness.go` `problemOrigin`: `profile`, `profile_name`, `step`,
  `executable`). `setupCauses` groups by those ids and by `fault`, and links `#profiles/<tool>`. An
  engine's action is set up on the engine (`setupProfile`). Never derive a group, a program name or
  a destination from the English of a summary.
- **Summary first, exact words on demand.** A row's cause is one line in the page's words; the
  server's exact sentences and fixes stay under **Details**, unedited. Compiler output, argv, paths,
  digests and versions are never translated, shortened or hidden when they decide what runs.
- **One fact, one statement.** If a line above already says why, a second badge, banner or sentence
  below it is removed, not reworded (`profiles.js` provenance, `play.js` not-sent WADs).
- **Dialog shape.** `.dialog--split`: head (title, helper, `×` top right), one scrolling body, a
  footer that stays in view with **Cancel** bottom left and the primary bottom right. Focus is
  trapped while open and returned on close; Escape closes; closing changes nothing.
- **Dead ends are not offered.** With nothing ready, the list is replaced by one sentence and the
  open setup rows; the primary stays disabled. A list that cannot be read is one message and one
  **Retry**, never a blank select.
- **Preparing is not executing.** Choosing or pinning runs nothing, and its copy never says it will
  ("Nothing runs until you press Build"). Execution keeps its own explicit press; no surface
  replaces it with a vague Continue, and no surface adds a second press before it (NEW_380: a leak
  request opens with Build ready; the command stays under **Technical details**).
- **An answer belongs to the opening that asked.** A late response — a list, a pin — for a dialog
  that has since closed or reopened for another request neither closes the new one nor starts a
  review (`pinSession`).
- **Every sentence through `t()`, in both languages.** A count gets a singular and a plural key; an
  Italian phrase avoids agreement it cannot know ("qbsp, vis e light ancora da configurare").
  Leak test is *test delle perdite*, as in AUP.

## Nothing sits between the header and the page (NEW_508)

HITL: *remove the global green band completely*. `<body>` used to hold six full-width surfaces under the header —
tool setup, service notices, the editor's two requests, "back online" and the stale-page bar — each pushing every
area down, plus a standing green **Synced** in the header. A smaller, recoloured or renamed strip is the same defect.

- **An idle, connected, installed, up-to-date Companion shows nothing.** No status light, no "all good" row. The
  header is the brand and three utilities with their names: **Activity**, **Settings**, **Account**.
- **Each surface has ONE home, beside what it is about:**

  | was a strip | now |
  | --- | --- |
  | `#leak-request`, `#build-request` | a `.request-card` at the top of Build & Run's right column, above Run after build and Review (HITL 2026-11-17); a link just followed moves the window there (`app.js` `requestArrived`: never over an open dialog, never for a request found waiting by a page opened later); from elsewhere Activity has **Open in Build & Run** |
  | `#tools-setup` | an Activity entry; `data-attention` = `1` wants the person, `0` work going on, empty a routine check (listed, never counted) |
  | `#notice-banner` | Activity entries, same fetch/scope/severity/expiry/dismissal (`notices.mjs`); a critical notice or started maintenance is also ONE line in My Maps and Live Games (`.service-blocker`), announced once |
  | `#reconnect-banner`, **Synced** | `#account-button`, a chip shown only while there is something to sync; the Account menu says the rest |
  | update offer dialog opening by itself | one Activity entry (`#tools-update-badge`); the same dialog opens from it, or straight after the person's own **Check for updates** |
  | `#stale-page` bar | a small fixed card, `role="alert"`, with **Reload** |

- **Activity is always in the header.** Its pill is a number when entries want the person, `running` while work
  goes on, and absent otherwise (`app.js` `activityBadge`, one MutationObserver, no poll). An entry is refreshed in
  place and rebuilt only when what it says changed, so a focused button survives; a growing count is announced
  once, politely.
- **A modal is for a decision the person just asked for.** Nothing routine opens one.
- **"Sync" names its object.** **Sync profiles** (account), **Download revision** (a map), **Check for updates**
  (tools and the app, in Settings). Three states, never one indicator.
- **Sync profiles is a review, then one press — of that review.** The plans are made ONCE (`account.go` `planSync`:
  `publish.PreviewOf` per upload, `publish.PlanInstall` at the version the account's state named, never "latest"), the
  review's identity is computed from them (`reviewIdentity`: the backend's actual ADDRESS and the signed-in user id —
  never the server's display label, which two development backends share — and per operation its direction, version,
  content digest, disclosures and permissions) and the press executes those same plans through the ONE client the
  request began with (`syncSession`; a backend or account that changes mid-request stops the remaining writes). A confirmation without that
  identity, or with one that is not the list as it stands, is `409 changed` with the current review and sends,
  installs and approves nothing (NEW_508A; the first fingerprint hashed summary rows made before the plans). A
  same-version conflict says *Both copies changed. Save the one you want to keep as a new version.*
- **Colour:** teal is interactive, never a status ground. Green is on a confirmed result only. A leak is amber — a
  result, not a failure; red is a test that could not finish. Tokens are AUP's, mapped in `app.css` `:root`; a new
  one is added there with the AUP token it stands for.
- **Navigation is one flat list in task order:** Build & Run, My Maps (Builds on this machine under it), Run, Live
  Games, Profiles, Jobs. Routes and fragments are unchanged.
- **A leak result leads with one of four headlines**, read from evidence by ONE function the headline and the sentence
  share (`build.js` `leakOutcome`, NEW_508A): *Leak found* (the adapter's reading or a written route), *No leak found*
  (the adapter's `no_leak`, or for Quake 1 the portal file qbsp writes only for a map it found no leak in —
  `leak_test.portal_output`), *Couldn’t determine whether the map leaks* (no interior, a clean exit that left
  neither route nor portal file, or a finished compile whose evidence nothing is qualified to read — a local file),
  *Leak test couldn’t finish* (the compile never ran or failed, checked BEFORE "nothing could be read"). A process
  that exited 0 is not a verdict.
- **A profile that changed since it was set up says so** — *Changed: approve this version*, and that the folders
  and programs chosen are kept (#3). A profile installed from a listing stays **Community** (#19,
  `binding.Provenance`).
- **"Ready to build" is said only when it is true with no connection** (#38). **Download revision** fetches and verifies
  the map AND that revision's texture bundle into the one cache a build reads (`library.go` `downloadedTextures` →
  `verifiedTextureBundle`). The answer and each **On this computer** card carry one of three states: `cached` (builds
  offline), `incomplete` (here, but the revision's own textures are incomplete — a build is refused connected or not),
  `missing` (the map is here, its textures are not). `TestADownloadedRevisionCarriesItsTextures`.
- **A second window does not go stale.** Settings and the package page's game folder are read again when the
  window comes back; an unsaved edit is kept and a real conflict is named (#23, #2).

Held by `new508_test.go` (structure, wording, the repeat), `new508a_sync_test.go` (the review's identity through the
handler with a fake catalog; `testdata/leakoutcome.check.mjs`), the shell records in
`testdata/notices.js` and `testdata/leakjourney.js`, `TestApprovingAnInstalledCommunityProfileKeepsItsProvenance`,
`TestAUsedLinkDeliveredAgainIsARepeatNotASecondRequest`, `TestTheHandlerIsNamedForTheProgramNotOneOfItsUses`.

## One Update, bottom left, and a dialog that stays (NEW_508C)

The sidebar's last control is **Update** (`#sidebar-update`, described by `#sidebar-update-why`): the explicit
"check now and install the current official versions" for the Companion, EricW and q3map2. It opens the update
dialog AT ONCE in its progress view (`#tools-update-progress`) and the dialog stays until the operation ends — the
check, each download (a determinate bar only from real byte totals, otherwise the native indeterminate
`<progress>`), verification, waiting for work (with the elapsed seconds and what it waits for), switching, the
Companion's restart (the page reloads and reopens it from sessionStorage), and a result per row (`data-state`:
`installed`, `current`, `unavailable`, `failed` …). **Hide — it goes on** and ×/Escape hide it without cancelling;
the button reopens it; a second press never starts a second operation. An offer's **Update now** continues in the
same view; **Cancel** keeps the offer available and quiet until the next start. A tools folder the Companion cannot
write is said in the Install window and Settings with its path, never as a failed download.

## A request from the editor opens ready (NEW_366, NEW_380)

An editor's build request and an editor's leak request open Build & Run on the exact saved revision with the
form's ordinary button; the card at the top of Build & Run's right column says what is prepared and what, if anything, stops it.
A used leak link opened again says *This leak test already ran* with **Open the result** and starts nothing (#20). The leak
contract is `aucom.leak-adapters` ("A request opens ready to Build").

Several requests of both kinds may be pending at once, one card each, and the form holds one of them (NEW_522, #35).
Opening another — a person's **Open this request**, of either kind — lets the one in the form go: it stays pending on
its card (*the other stays here*), and is never dismissed or reported cancelled for it. A request opens by itself
only into a form that holds no request of either kind. `leakrequest.js` and `buildrequest.js` share the form through
`aucom:form-request` and each other's `inForm`; a page reload with both kinds pending once dismissed the build request
in the form on AUB.

## No block spans the page width (HITL 2026-11-17)

HITL, looking at Build & Run: *"a bunch of horizontal blocks stacked, all spanning the whole width of the page, without
a real organization"*. The rule, for every page and every new or changed surface:

- **A block — a panel, card, form section, result, log or notice — is at most half the content width** on a wide
  window. Blocks sit in a two-column grid of equal columns (`repeat(2, minmax(0, 1fr))`), grouped by what they are
  for: the input on the left, what happens with it (the request, the outcome, the action) on the right. A block that
  belongs to neither column takes one column's width, never both.
- **Only the page frame spans the width**: the header, the navigation and the area heading. A table or a log that
  needs room scrolls inside its own block.
- **Under 60rem the columns stack**, left first, and a block may then be the full width: that is one column, not a
  page-wide block.
- **The primary action stays in view** beside the column it acts on, not at the end of a scroll — as a **dock**, not
  a sticky panel (`NEW_1012`, AUCOM #50): see "Build & Run is one form with one primary".

Build & Run (below) is the worked example. A surface added before this rule keeps its layout until a task changes it;
a task that changes it brings it under the rule.

## Build & Run is one form with one primary (NEW_363)

- **One journey, one form.** Map (saved map | file on this computer) → Build profile → Run after build → Review.
  No wizard of steps and no second build page: `#build` is the form on a file, `#autobuild` its checkbox
  (`app.js` `aliases`). Run, Live Games, My Maps, Profiles and Jobs are destinations, not builds.
- **Two equal columns, no block wider than half the page** (HITL 2026-11-17). Left, what to build: Map, Build
  profile. Right, what happens with it: the editor's request cards, Run after build, then Review with the primary,
  kept in view by the **dock** (below). During and after a build the same grid holds the verdict (status, leak result,
  notes, warnings and errors) on the left and the evidence (stages, files, output) on the right; Quake III packaging
  and **Play this build** follow below it at one column's width.
  Under 60rem both stack, left column first. Layout only: every id and every journey is unchanged.
- **The primary is docked, never sticky-by-panel (`NEW_1012`, AUCOM #50).** Review used to be `position: sticky; top: 1rem`,
  but it is the LAST block of a column only as tall as its content, so a top-sticky element had no travel and the button
  stayed at the foot of a column taller than the window (measured at 1440×900 and 1024×600 with Run options open).
  Now `.brun-dock` (the footer: start message, **Build & Run**, **Build**) is a sibling after Review, the form's columns are
  as tall as the form (`align-items: stretch`), and the dock is `sticky; top: 1rem; bottom: 0` inside the right column:
  held at the bottom while its place is below the fold, at the top when a short column's dock would scroll away above a
  long left one, in its natural place at the end. `scroll-padding-bottom: 6rem` keeps a control reached with the keyboard
  clear of it. At 60rem and below it is `static`, an ordinary element after Review. Do not put the primary back inside a
  sticky panel, and do not make the dock `fixed`. Witness: `TestBuildAndRunPrimaryActionStaysReachableInBothLayouts`
  (`testdata/brunlayout.js`: Build & Run, a leak request and Build, at 1440×900, 1024×600 and a 500-wide window — the narrowest
  headless Chrome makes, the same `max-width: 60rem` rules as 390).
- **The primary says what it does, always** (HITL 2026-10-28, NEW_365 — supersedes NEW_363's two-press
  *Review build*). It reads **Build & Run** when Run after build is on, else **Build**, and never changes label.
  It is enabled once the server's check of these exact choices passed (`play.js` `refreshPlan`/`runCheck`,
  `build.js` `preview`/`scheduleCheck`): the check runs by itself 250 ms after a change, one at a time, and an
  answer for choices or a setup (pipeline readiness, engine action problems and roots, grants) that changed
  since is dropped (`planKey`, `setupKey`). Meanwhile the sentence beside it says **Checking setup…**; when
  blocked it says the one reason with its **Set up** link. Never a tooltip. The check starts, launches and
  downloads nothing — the texture bundle is the run's first step, or **Check the textures now** in Technical
  details.
- **One press, one run.** The press says **Starting…** in the same instant and the run's card follows. A second
  press, another tab or a retry of the same request is refused by the server (`playrun.Live.claim`,
  `buildRuns.claim`: `409 already_running` with the run) and the page follows the running one; a hand build of
  the revision Auto-build is building with the same profile is refused atomically (`autobuild.AdmitManual`).
- **A decision only the person can make is a focused dialog, and only then:** listing a game for everyone, or
  whose own files a Quake II package may carry. Its action at bottom right says the same **Build & Run** /
  **Build**, with **Cancel** and the × (core.js `confirmModal({content, closeX})`). No recap dialog otherwise.
- **Details fold.** What only the person can answer (a WAD not sent, a Quake II package's files, a listing) is in
  the open; downloads, programs and versions, writes and argv are under **Technical details**.
- **A run gets one card** with its pinned identities from the run record (never the form's draft) and one
  primary: **Try again** when it failed and can be retried, else **View progress**.
- **Automatic builds are a checkbox under the build profile,** using that same profile and the same readiness
  (`pipelineReady`); a different profile applies only through **Apply to automatic builds**.
- **A server failure is said by its code** (`internal/web/failurewords.go`: status + AUB reason, never the
  English), each with its own action; the server's words fold under *What the server answered*.
- Budget: the ordinary viewport carries at most 90 authored explanatory words (measured 38 at 1440x900 with
  the compiler's name included; the five-step page carried 91 on step 1 alone).

## The first start asks one thing, and only one (NEW_374, NEW_508A)

- **Install is the only question a first start opens.** The Install window, the download it starts and the
  *Build tools installed* notice are one interaction (`tools.js`) — claimed only when every asked tool is ready, else
  *Some build tools were not installed* names both lists and points at Activity's **Retry**, and nothing ready opens no
  window (NEW_1378, `testdata/toolsinstall.check.mjs`); `AUCOM.installSettled` answers how it ended. Any
  other `<dialog>` is waited for by its own `close` event; nothing polls for a dialog to go away.
- **A missing game is a line, never a dialog** (NEW_508A; it was *Configure a game*, opening by itself and saying
  Build & Run "needs a game" — a build alone needs none). `#play-no-game` sits in **Run after build**, shown only
  while that is ticked for a saved map and no engine can start one (`play.js` `askForGame`: the newest call draws,
  from the server's answer). It links **Configure a game** to Profiles and names the other way out: untick to build
  only. A signed-out first start can Build a file on this computer with an installed compiler and no game.

## Profiles: one row, one state, one page in task order (NEW_364)

- **A row is a name, a kind and game, and ONE state** — the server's `setup_state`, said as *Ready*, *Partly ready*
  (*Ready: Play a map only* for one startable action), *Needs setup*, *Needs approval*, *Incompatible program*,
  *Unavailable on this platform*. The name is the row's link; no Configure button per row. A pipeline row names the
  tool it waits for.
- **A page answers what it is for, what to configure, whether it can be used** — Setup, Options, Approval — and keeps
  trust, provenance, exact versions, paths, digests, commands and Remove under a closed **Details**.
- **Nothing executes from a list:** selecting a row or opening a page starts no program (job count unchanged, live).
- Measured at 1440x900 (authored words in the area, names included): AP 1.4535 tool with an incompatible light
  **626 → 205**, Q1 normal pipeline 267 → 98, vkQuake 451 → 150; the list's 6 Configure + 6 Homepage buttons per tab
  → 0 (row links).

## Jobs, Activity and a running tool (NEW_365)

- **A job row is its name (the link), one state word, when and how long, and at most one control:** Stop while it
  runs. No Open button beside the link; a failed row adds its kind of failure.
- **A job's page** is state, times, the live line, the error, findings, outputs, Stop / Run this again, then the
  output; command, program, folders, digests, exit status and pid are under a closed **Technical details**.
- **The live line is one rendering** (`core.js` `liveLine`) of one executor-owned sampler, shown by Jobs and by the
  Activity card: `VIS · Full VIS 37% · CPU 285% · RAM 640 MiB · last output 4 s ago`. A percentage only when the
  tool printed one, per phase; quiet is said as *running; no output for N*, never *hung* or *healthy*.
- **Activity's run name is the link to the running stage's job;** the card's live line is redrawn as text, so a
  focused Cancel survives the poll.
- **Play latest build** appears on a My Maps card only for a verified normal build (`build.Latest`), says the
  revision it was built from and, when older, *Built from revision N; newer changes are not included.*; a map
  with only leak tests says *No playable build yet: only leak tests.* once. It opens Run on that build; nothing
  starts until Start.

## Examples

| | before | after |
| --- | --- | --- |
| selected vs unrelated | four paragraphs of other pipelines' reasons under the select | `ready` + the selected name + its summary; "Other pipelines (4 need setup)" closed |
| summary vs diagnostics | "Compile the map: \"Compile the map\" needs …" | "ericw-tools 2.0.0-alpha11 (Quake 1): qbsp, vis, and light not set up yet. Set up" + Details |
| preparing vs execute | **Pin and review** / **Not now** | **Use pipeline** / **Cancel**; Build & Run opens ready, and only **Build** runs anything |

## Tests that hold it

`testdata/playjourney.js` (one form, F1/F2 refusals, late-answer fence), `new363_test.go`,
`testdata/profilespage.check.mjs` and `new364_test.go` (Profiles state, fences, argument revisions),
`testdata/setupcauses.check.mjs` (`TestWhatTheUnreadyChoicesNeedIsSaidOnce`),
`testdata/leakrequest.check.mjs` cases 12–14, `TestAnUnreadyChoiceNamesTheToolToSetUp`.
NEW_365: `testdata/playjourney.js` (Checking setup…, a held plan answer never enables the button, reason + link
beside it, two fast presses → one run), `testdata/hostjourney.js` (the listing dialog: Cancel starts nothing),
`testdata/liveline.check.mjs`, `testdata/buildreview.check.mjs`, `internal/playrun/new365_test.go`,
`internal/autobuild/new365_test.go`, `TestAFileBuildRequestIsAdmittedOnceUntilItEnds`.
NEW_380: `testdata/leakjourney.js` (`TestALeakRequestOpensReadyToBuildInABrowser`: a real page, a held answer, the
aim of the button sampled throughout), `testdata/leakrequest.check.mjs` cases 15–21, `new380_test.go`.
NEW_374 / NEW_508A: `testdata/configuregame.js` (`TestConfigureAGameFollowsTheInstallWindowInABrowser`, eleven pages in a
real browser: no dialog ever opens for the game, the line shows and goes with the tick).
