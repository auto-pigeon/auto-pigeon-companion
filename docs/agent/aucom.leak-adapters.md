---
id: aucom.leak-adapters
schema: aut-agent-module/1
repository: auto-pigeon-companion
title: A leak test is one adapter per game, measured before it is listed
authority:
  - aucom-leak-adapter-table
  - aucom-leak-profile-authority
  - aucom-leak-verdict-evidence
  - aucom-leak-next-game
topics:
  - leak
  - leaktest
  - leak-test
  - pointfile
  - lin
  - pts
  - q3map2
  - qbsp
  - quake2
  - q2bsp
  - adapter
  - next-game
  - verdict
paths:
  - internal/leakadapter/**
  - internal/web/leaktest.go
  - internal/web/leakpipeline.go
  - internal/web/leakrelay.go
  - internal/aub/leaklink.go
  - internal/profile/builtin/q1-leak-test.pipeline.json
  - internal/profile/builtin/q2-leak-test.pipeline.json
  - internal/profile/builtin/q3-leak-test.pipeline.json
prerequisites:
---

# A leak test is one adapter per game, measured before it is listed

`Q3_018` turned the editor's Leaks → Test in Companion flow from a Quake 1 feature into a table
with two rows; `Q2_010` added the third, Quake II, by meeting the contract below. This module is
that contract, and the note a next-game template (`Q3_015`) links to rather than restates.

## The table, and what decides a row

`internal/leakadapter` is the only place that says which compiler answers "does this saved map
leak" for which game. The editor (`frontend/src/domain/leakPointfile.ts`) and the account's server
(`internal/companion/leakresult.go`) hold the same rows, because each of them refuses a claim that
is not one.

| game | built-in pipeline | compiler | point file | direction | envelope |
| --- | --- | --- | --- | --- | --- |
| `quake1` | `auto-pigeon.q1.leak-test` | `ericw-qbsp` (run by the Auto-Pigeon build; EricW 2.0.0-alpha11 and 0.18.1 are also read) | `ericw-pts` | `occupant_to_outside` | `aucom.leak-result/1.0` |
| `quake2` | `auto-pigeon.q2.leak-test` | `ericw-qbsp-q2` (qbsp `-q2bsp`, Auto-Pigeon build 1.4518; 1.4522; releases 1.4524, 1.4533, 1.4535, 1.4556, 1.4559, 1.4560, 1.4587, 1.4598 and 1.4599) | `ericw-pts` | `occupant_to_outside` | `aucom.leak-result/1.1` |
| `quake3` | `auto-pigeon.q3.leak-test` | `q3map2` (2.5.17n-git-68ecbed; the Auto-Pigeon fork's releases 2.5.17n-ap.3026, 2.5.17n-ap.3030 and 2.5.17n-ap.3052) | `q3map2-lin` | `outside_to_occupant` | `aucom.leak-result/1.1` |

The pipeline column is the built-in one. It is not what runs unless the user chose it — see the
next section. Since `NEW_380` each row has exactly one, and it names the game's Auto-Pigeon build on its
stage. `Adapter.Retired` keeps a pipeline earlier Companions shipped for the row
(`auto-pigeon.q3.leak-test.auto-pigeon-build`): nothing offers it, a pin on it means its replacement
(`builtin.Current`, at read time, so config.json is not rewritten), and a build recorded with it is still read.

**A game with no row is unsupported, by name. It is never Quake 1.** Quake II's `qbsp` being Quake
1's program was never the reason it has a row: the authored controls in
`internal/leakadapter/testdata/q2` are. Its compiler is named `ericw-qbsp-q2`, apart from Quake 1's,
because its log is read by other rules (`ClassifyEricwQ2`) and a compiler here has one game; its
point file grammar and direction were measured to be Quake 1's, and are not assumed from it.

**The game is the saved document's own word**: the `game` field of the pinned, digest-checked
APMap. The review reads it from the asset cache's verified bytes (`savedMapGame`); the build start
reads it again from the bytes it just staged (`leakBindingForBuild`); the result builder refuses a
build whose conversion record names another game than its pipeline's. A link's `profile=` hint, the
pipeline a page selected and the state of any toolbar are checked against it and never used instead
of it. `build.CheckConvertedGames` applies the same rule to every pipeline: a map of one game is
not handed to another game's compiler.

## Which pipeline answers: the user's pin (HITL, 2026-10-06)

The Companion ships profiles; the compilers are programs the user installs. So **which pipeline
answers a game's leak test is the user's choice, per game, with no default**: `leak_test_pipelines`
in config.json, `GET/POST /api/v1/leak-test/pipelines`, and a chooser the Companion opens when a
request arrives for a game with nothing pinned (eligible pipelines, built-in first, unready ones
disabled with their reasons, a way to Profiles). There is no "first ready" fallback and no automatic
pin (`NEW_380` kept this for HITL review: a pin is a choice, and the chooser now leads straight to Build); Cancel starts nothing and keeps the request; a pin that is gone or unusable is reported and
asked for again, never replaced by another.

A pipeline is ELIGIBLE when `leakadapter.Adapter.Bind` binds it: it is for that game and publishes,
by ROLE, the point file and the compiler's text (a role-named log, or the reserved
`aucom.step.stdout` of the step producing the point file). A friendly name or an output's file name
is not evidence. The binding — game, pipeline, point-file/log/BSP output names and the compile step
— is recorded in the build manifest (schema 1.4, `leak_test`), and the result is read from THAT
record, never from today's pin or a fixed step id.

## A request opens ready to Build (NEW_380, HITL)

There is no Review step. `GET /api/v1/leak-test/pending` says the map, the game, the pinned pipeline, the tool
that compiles and `readiness`, the one every surface reads. `leakrequest.js` prepares a request that can run by
itself, once per request, revision and pipeline: it opens Build & Run and `build.js` `adoptLeakRequest` fills the
form on the exact revision; the form's own check (`POST /api/v1/build/preview`, which fetches a Quake 1 request's
textures) enables the ordinary `#build-start`. An opened page has started zero jobs. The states and who owns them:

| state | owner | Build |
| --- | --- | --- |
| sign in, revision changed, unreadable, account server away, unsupported game | `leakRevision` (the one check, used by `pending` and by the press) | not offered; the notice says the remedy |
| nothing pinned, or the pin unusable | the chooser | not offered until a choice |
| pinned, needs setup (no tool, unverified program, no game folder) | `pipelineReadiness` | not offered; the notice links to the tool. `recheckSetup` asks this machine on the existing 2 s watch and prepares on recovery |
| check refused (texture bundle, inputs) | the form's check | disabled; its sentence in both places, with Retry |
| another build running here | `build.js` | prepared when it ends (`aucom:build-ended`) |
| a person changed the form | `leakBound` | an ordinary build; the notice offers **Open leak test** |
| ready | the form's check | enabled; the editor is told `reviewing` only now |

`reviewing` stays the wire value AUB and AUP read ("open and ready to build"); it is not a step any more. A
received or prepared request is neither compiling nor finished.

**A restart does not move a request back (NEW_1255, AUCOM #48).** The sender's table is memory, so after a
Companion restart the first watch re-says every held request, with a newer sequence than AUB holds, and AUB keeps
the highest. That a person opened a request's review is therefore kept with the request in the intent store
(`leakintent.Pending.ReviewedAt`, set by `leakintent.MarkReviewed` when the page reports `reviewing`, kept when the
same link is delivered again, dropped when the request is consumed or the id names other bytes), and the watch
(`reportLeakOpening`) says `reviewing` for it and `received` only for a request nobody opened.

**The Build button follows the notice.** When a request is replaced, dismissed, gone, or the account changes,
`dropForm` takes it out of the form in that same turn, before anything newer is prepared; `adoptLeakRequest`
asks `current()` after each wait, so a held answer lands nowhere. `start()` sends what `leakBound` still vouches
for. The server does not rely on any of that: `handleBuildStart` asks `leakRevision` again at the press (code
`sign_in_required`, `revision_changed` or `account_unavailable`; the page re-resolves on `aucom:leak-build-refused`),
then the pin, then `leakintent.Consume`.

**One press, one job.** `claimBuild` refuses a second press while one runs, `Consume` uses a request up, and
`leakintent` remembers a used or dismissed id for `RetiredFor`, so a link delivered again cannot put it back under a
Build button.

**Several requests stay pending (`NEW_502`, AUCOM #35).** `leakintent` 2.0 (`leak-test-requests.json`) holds a LIST:
a second link of the same kind is added beside the first, never retires it, and each is listed (`List`), resolved
(`/pending?request_id=`), consumed, dismissed and expired by its own id; the same id delivered again only renews its
lifetime, an id-less link (an editor older than request ids) still replaces the other id-less one, and the list is
bounded at `PendingLimit`. An id-less link is never a request a page may build (`NEW_503`, AUCOM #22): `/request`
lists it with `malformed: "no_request_id"` and no relay, it is never acknowledged, resolved, prepared or auto-opened,
its card offers only Dismiss, and Dismiss posts `{"without_id": true}` (`leakintent.DismissWithoutID`), which forgets
id-less entries and nothing else — a body naming no id still forgets everything, for an older page. The version rule is the file name: a Companion older than 2.0 reads and writes only the
1.0 `leak-test-intent.json`, so it never overwrites the list; whatever it leaves there — request, retired and used ids,
repeat — is imported on the next read and the 1.0 file removed, and a retired id is never brought back by it. The
page keeps one card per request; the Build form holds at most one (`formID`), a request arriving while it holds none
is prepared by itself, and any other waits on its card with **Open this request** — a second link never takes the
form. `nothingPending` is told every id still held. `internal/buildintent` 2.0 (`build-requests.json`) is the same
list for the editor's build requests, imported the same way from `build-request-intent.json`.
`NEW_508` (#20, alternative A): a request a build was STARTED for is marked `Used` with its build id
(`leakintent.Used`; a dismissed one is consumed and not used), and the same link delivered again is kept for
`RepeatFor` as a `Repeat` the watch returns beside `pending` — the page says *This leak test already ran* with
**Open the result**. It is never pending and never a second build.

## What the pipeline owns

- The built-in leak test is one step, the compiler's structural/BSP stage with its leak test on.
  A user's pinned pipeline may have more stages; its leak stops at the bound compile stage, and the
  later stages are skipped, never run on a BSP that was not written. On a sealed map they DO run, so
  nothing may promise one stage (NEW_340A): the chooser lists each pipeline's `steps`, the pending
  request carries the pinned pipeline's `pipeline_name` and `pipeline_steps`, and a `building`
  status's stage is `<running step> of <every step>` (inside AUB's 120 characters; a longer plan is
  dropped, never the running step). The editor reads a bare step id from an older Companion as before.
- The compiler's own text is the reserved step output `<step>.stdout` (role `aucom.step.stdout`):
  the job's stored log, written once when the process ends — success, failure, timeout or cancel —
  and never the live buffer a page polls. A compiler that writes a log file of its own (qbsp)
  declares it instead.
- Every output is collected from the job's own fresh workspace and published inside the build.
  Nothing is ever looked for by pattern, and nothing is written beside the user's source. The
  result builder checks the point file's digest, that it sits inside the build, and that it is
  named after the source the build staged.
- The compile action's BSP stays REQUIRED. A leaked test is therefore a failed step — the truthful
  state of a compile that wrote no BSP — and ordinary builds are not relaxed to make it succeed.

## Quake II, as measured (`Q2_010`)

Release 1.4518 of the Auto-Pigeon build, `qbsp -nocolor -q2bsp -basedir … -gamedir … -leaktest` — and, with the
same rows, the fork's candidate 1.4522 (`Q2_005B`: commit 0d64c054; `testdata/q2/logs-1.4522`), release 1.4524
(`Q2_021`: the published linux-amd64 archive; `testdata/q2/logs-1.4524`) release 1.4533 (`NEW_329D`: the
published linux-amd64 archive; `testdata/q2/logs-1.4533`), release 1.4535 (`NEW_353A`: the published linux-amd64
archive; `testdata/q2/logs-1.4535`) and release 1.4556 (`NEW_425`: the published linux-amd64 archive;
`testdata/q2/logs-1.4556`; its qbsp repairs NEW_377, NEW_390 and NEW_396 changed no control — every exit, file left and
point file is 1.4535's, every BSP and portal file byte for byte — and the Quake 1 controls of `NEW_335` compile to
1.4535's and 1.4533's bytes too) and release 1.4559 (`NEW_507A`: the published linux-amd64 archive, the one a fresh
managed install takes; `testdata/q2/logs-1.4559`; 1.4556's compiler source, and every exit, file left, point file, BSP and
portal file is 1.4556's). A
build is qualified by its EXACT banner and its own measured controls, never by a prefix or a version range:

| control | exit | left | what decides it |
| --- | --- | --- | --- |
| sealed | 0 | BSP `IBSP:38`, PRT | `N outside leaves`, `Writing … as Quake II BSP IBSP:38`, footer |
| slot in a wall; light outside; detail, clip or window across the slot | 1 | `level.pts`, `level.leak.prt`, no BSP | `Reached occupant "…" at (x y z)`, `Leak file written` |
| no entity; every entity in a brush | **0** | **BSP** | `No entities in empty space -- no filling performed (hull 0)` — not tested |
| a wall naming a texture with no WAL | 0 | BSP | `Couldn't locate texture for …` — not called sealed |
| a file cut off | 1 | nothing | `************ ERROR ************` |
| `-quiet` sealed | 0 | BSP | no fill report at all — no verdict |

So for Quake II the BSP and exit 0 are not a pass (three controls have both), and the point file is
a leak's only when the log says it wrote one: measured, a sealed run DELETES a stale `level.pts` but
keeps a stale `level.leak.prt`, and a run that stops before the fill keeps both. The text is the
step's own output: qbsp's `level.log` file leaves out every `---- Stage ----` heading, the fill
report among them, so the Quake II row binds only `aucom.step.stdout`. The BSP's header is read
(`BSPFormatOf`) and must be `IBSP:38`. qbsp prints `Couldn't locate texture for skip` on every run;
that lookup is its own and is not a missing texture of the map.

### Qualifying the next managed release (`NEW_507A`, #21 option A)

HITL chose option A for #21 (2026-11-12 prompt): each release the managed installer offers is measured before the
Quake II reading is qualified for it. The managed installer takes the newest eligible release, so a new fork release
reads `version_unqualified` — a leak still reported, a sealed map **no verdict**, and the Build page names that release
and the measured ones — until somebody does this:

1. Find what a fresh install takes: `companion serve --managed-tools on` in a task-owned `HOME`/`XDG_*`, then
   `companion tools status` (or `gh release list -R auto-pigeon/ericw-tools`). Download that release's linux-amd64
   archive and `SHA256SUMS`; `sha256sum -c --ignore-missing SHA256SUMS`.
2. Run every control with the previous qualified release's runner, once with the new qbsp and once with the last
   qualified one, the same day (`…/NEW_507A_…/scripts/run_aucom_controls_1.4559.sh <qbsp> <out>`: the retail `baseq2`
   pak0–pak2 as the game view, `controls/content` as the gamedir, the `/q2010/…` layout, plain plus `-quiet`/`-verbose`).
3. Qualify only when every exit, every file left and every point file is the last release's, and the logs differ only
   in the banner, timings and progress ticks. A changed BSP or portal file is a finding to attribute, not a reason to
   stop; a changed **verdict** row stops qualification and is reported.
4. Commit `testdata/q2/logs-<release>/` and `pts-<release>/`, add the exact banner as its own constant to
   `EricwQ2MeasuredVersions`, a `TestTheRelease<N>QbspIsReadAsTheMeasuredRelease` with one-commit-away and next-release
   negatives, and a section in `testdata/q2/README.md`.
5. Prove it live: a fresh managed install's editor **Leak Test** on an isolated local stack reads the sealed control
   **No leak found** and the slot **Leak found**, the leak raising no incident, and a cut-off map still **Leak test
   couldn't finish** with one.

What the release in use is, everywhere it is named, is what the program that ran said: the run's own banner for the
reading, and for the envelope's `compiler_version` the identity its executable record holds (`ExecutableRecord.Identity`,
checked before the run) — never the version the tool profile was written for. Seen live in NEW_507A: a fresh managed
install ran 1.4559 under the built-in profile that declares 1.4556, and every result sent to AUB said 1.4556. The Build
page's leak view carries `compiler_release` and `qualified_releases` so its sentence names the release that ran and the
measured ones, not the 1.4518 baseline.

**A newer release may publish only some platforms, and then a fresh install differs by platform** (`NEW_1124`,
2026-12-10): one Companion installed EricW 1.4599 on Linux and Windows, 1.4598 on an Intel Mac and 1.4587 on Apple
silicon, because the newer releases' macOS jobs failed. Qualify every one of them: run the product's own evaluator for
each target (a throwaway test calling `evaluator.evaluate` against the live feed), not only the Linux install of step 1.
A release's Linux archive is what is run, and its banner is what every platform of that release prints.

The managed `Baseline` (`internal/managedtools`) is a floor, not a pin; it must itself be a qualified release, which
`TestTheManagedEricwBaselineIsAQualifiedQuake2Release` holds.

## Quake III, the fork's release (`NEW_340`)

The ten `Q3_018` controls, run from the published linux-amd64 archive of release 2.5.17n-ap.3026 in the job
layout (`/tools/bin/q3map2`, the map staged under `/work/input/source_map/`, quiet and `-v`): every exit and every
file left is 68ecbed's, every `.lin` is byte-identical, and the logs differ only in the banner, the timings and the
BSP's byte count (`testdata/q3/logs-ap.3026`, `lin-ap.3026`, read row for row by
`TestTheForkReleaseIsReadAsTheMeasuredBuild`). An added control plants a stale `i_stale_lin.lin` beside the sealed
room: the compiler deletes it, and read anyway it is not a leak. Only that exact banner,
`2.5.17n-ap.3026+g7e109335.upstream.82161339`, joins `Q3Map2MeasuredVersions` — not 3020, not the bare version.

Release 2.5.17n-ap.3030 (`NEW_340A`: narrow openings keep their portals) was run the same way from its published
linux-amd64 archive: every exit and every file left is 3026's, every `.lin` byte-identical, the logs differ only in
the banner and its build date (`testdata/q3/logs-ap.3030`, `lin-ap.3030`); the stale `.lin` is deleted. Its exact
banner `2.5.17n-ap.3030+gca2e281d.upstream.82161339` joins the list; the built-in fork profile names it.

Release 2.5.17n-ap.3052 (`NEW_1124`, commit 165a6594), what a fresh install takes, was run the same way beside 3030
on one day: every exit, file left and `.lin` is 3030's; the quiet logs differ only in the banner, build date and
timings, and the `-v` logs add two zero counts of its leaf repairs; the sealed BSPs differ in bytes
(`testdata/q3/logs-ap.3052`, `lin-ap.3052`). The built-in fork profile still names 3030: reading a release is not
adopting it.

## Three states that are never one

| state | where | a leaked Quake III test | a Quake II map with no entity |
| --- | --- | --- | --- |
| process exit | `compile_exit_code` | `0` | `0` |
| pipeline state | `build_state` | `failed` | `succeeded` |
| leak outcome | `diagnostic.outcome` | `leak` | `no_interior` |

Delivery to the editor is a fourth, kept beside the build in `leak-return.json`; a failed delivery
is retried from there and compiles nothing.

**A test that never reached its compiler is `blocked`, not `return_failed` (`NEW_515`, AUCOM #44).** A
leak build that ended before its bound compile step started (`Skipped`, no state) has no result and
never will: its map input may not even be staged, so there is no pinned source to name. Before any
publication, `deliverLeakResult` asks `leakNotCompiled`: cancelled there → stage `build_cancelled`;
failed there → the manifest's `failure_class` as the stage (`map_external_file`, `map_refused`,
`converter_unavailable`, … — a token matching `^[a-z][a-z0-9_]{0,63}$`, else `not_compiled`). It
reports the terminal `blocked` status through the sender (transient AUB failures back off and land
once, same status), writes `leak-return.json` as `state: blocked` with `reason`, and fabricates no
result. A `blocked` record is never published as a result: `POST …/return` answers 409
`not_compiled` and only re-says the status; `GET …/return` adds `reason` and the sender's `relay` view
and, within the relay's 30 minutes, re-says the status a restart may have lost. The page shows whether
the editor was told and offers no Retry. An older `failed` record of such a build turns `blocked` on
its Retry. A build whose compile step ran keeps the old path, including `return_failed` with Retry.
The class comes from the converter's own terminal record (`map_refused`, narrowed by
`"refusal":"external_map"`), never from a sentence. Tests: `internal/web/leakrefusal_test.go` (real
`cmd/mapio`, Quake II fixture pipeline, two pending requests, outage, older record),
`internal/build/mapconfine_test.go` `TestARefusedMapIsClassedOnTheManifest`.

**A found leak is a result, not an incident (`NEW_503`, AUCOM #24).** The bound compile step of an
editor's leak test is submitted with `job.Request.FailureReportedBy = build.FailureReportedByLeakTest`
(in memory only: the job store is decoded strictly). `incident.JobHook` raises nothing for such a job;
after the build, `web.settleLeakFailure` raises `aucom.job_failed` through `Options.ReportJobFailure`
only when the run gave NO verdict (`leakVerdict` is ""): `leak`, `no_leak` and `no_interior` are
answers about the map, `incomplete` and an unreadable run are not. The evidence and its order are the
page's `leakOutcome` (the adapter's reading, or with none a point file this run wrote). The step and
build states above do not change; the build list carries `leak_verdict` (and `leak_found`) for a
failed build, and the page badges it **leak found** or **not tested**, never **failed**, with no
"The build failed" line. A manual build of a leak pipeline (no editor request) is not marked and is
reported as before. HITL review (`NEW_503`, decided at night): `no_interior` raises no incident.
A program that exited 0 and still failed is reported as `job.failed`, not `job.exit_nonzero`.

**The way back to the editor (AUCOM #37, traced in `NEW_503`).** The editor has one solo route,
`/edit/map/<map id>/<slug>`, which opens the map's LATEST revision; no route opens an exact saved
revision, and a newly opened tab cannot adopt a returned result (the rendezvous is keyed by the asking
tab's request id). So there is no verified return action: the page keeps *Sent to the editor for
saved revision N. Switch to its tab to see it.* A future action needs (1) an editor route for an
exact saved revision that adopts the result by request, and (2) AUB returning that address, built
from its configured editor origin and the request it owns, for the Companion to check against the
signed-in server before opening it.

**The Companion's half is built (`NEW_633`); the producer half is not.** The address arrives only in
AUB's `201` receipt for this request's own `POST /api/companion/v1/leak-results/<request id>`, as the
optional `editor_return_url` beside `request_id` and `received` (`aub.LeakResultReceipt`) — option B
of #37, chosen during quiet hours and marked for HITL review in the `NEW_633` handoff.
`aub.VerifyEditorReturn` is the one checker: the receipt's `request_id` is this request's; `http`/`https`
only; no userinfo; no `http` when AUB was reached over `https`; the path is exactly
`/edit/map/<asset id>[/<slug>]`; the query is exactly `revision=<n>&leak_request=<request id>`
matching the request; no fragment. A passing address is kept in `leak-return.json` (`editor_url`), a
refusal as its token (`editor_refused`), and `GET /api/v1/leak-test/runs/{id}/return` answers
`editor_return: verified | missing | refused` — re-checking a stored address, so a file edited on disk
is refused. The page shows **Show in editor** (leak found) / **Back to editor** only for `verified`, as
a new-tab link with `noopener noreferrer`; otherwise the sentence stays. Nothing is derived from the
leak link's text. Until AUP adds the revision route and AUB sends the field (built from its own
configured editor URL, never `AUB_MAIL_EDITOR_ORIGIN` by accident), every receipt reads `missing`.

## Reading a run: the evidence, in order

`ClassifyQ3Map2` is the reference, and `ClassifyEricwQ2` follows it with Quake II's measured words.
Their precedence is the contract:

1. A text that is not this compiler's log is no verdict.
2. The compiler SAYING it reached an entity from outside is a `leak`, whatever the exit status. A
   fresh, well-formed point file under the leak banner says the same. A leak without a usable
   point file is still a leak, without a route.
3. An error the compiler stopped on, a cancelled step or a log cut short is `incomplete`.
4. The leak banner with nothing reached is an empty flood — `no_interior`, "not tested". Measured:
   with no entity in open space, or every entity inside a brush, Q3Map2 prints the same `leaked`
   banner, names no entity and writes no `.lin`.
5. `no_leak` needs everything: the fill ran, the BSP was written AND is there, the footer was
   printed, exit 0, the step succeeded, and the version is the measured one.

Never: a missing point file read as a pass; exit 0 read as a pass; a BSP read as a pass; any
`severity: error` diagnostic read as a leak. Qualifications travel with the verdict
(`shader_image_missing`, `version_unqualified`); a shader the compiler could not find is reported,
not replaced with a guess about whether it is solid.

What "sealed" means is the compiler's, and is measured per game: for Q3Map2 a curved patch, a
detail brush and a nonsolid shader do not seal a gap.

## Adding a game

A row is a claim that somebody did all of this, on the machine, with the installed compiler:

1. Authored controls — sealed, a wall missing, an entity outside, no entity, every entity in solid,
   the gap covered by whatever that game has that is not structural, an unreadable map — compiled
   DIRECTLY, with exit status, files left and decisive lines written down
   (`internal/leakadapter/testdata/q3/controls` and its `gen_controls.py` are the pattern).
2. The compiler's point file format and DIRECTION established from those runs, not assumed.
3. A classifier with the precedence above, tested against the recorded output, in both Companion
   and the editor, from the same vectors.
4. A dedicated one-step pipeline, a row in each of the three tables, and — when the envelope needs
   a field it does not have — a new envelope version that the old readers refuse.
5. The live journey: saved revision → link → notice → Build → return → route, on the real
   desktop.

Until then the game is unsupported, and says so.

## Delivery to the editor, and the result file (moved from README.md, 2026-10-17)

These were user-manual paragraphs until HITL made `README.md` user-facing only; the behaviour is
unchanged and `internal/web/leakrelay.go` owns it.

- **A status is delivered, not merely sent.** When the account server does not accept a status
  (away, restarting) the Companion keeps the NEWEST thing to say about that request and resends it
  after 1, 2, 4, 8, 16 and then every 30 seconds, for as long as the request is worth telling anyone
  about (30 minutes). It sends where the work IS: a Build pressed while the server was away is
  reported as "building", never walked back through "received". While a request is being worked on
  its line is repeated every 30 seconds, so a server that restarted and forgot it has it again.
  Signed out, or signed in as another account, nothing is sent and nothing is lost: the request is
  acknowledged when the owning account signs in. None of this delays a build.
- `GET /api/v1/leak-test/request` carries `relay`: `state` is `delivered`, `pending`, `retrying`,
  `sign_in_required`, `other_account` or `stopped` (the server rejected the request itself; it is not
  sent again), with `desired`, `failures` and `error`. Since `NEW_502` it lists every pending request
  in `requests` (oldest first; the newest is also at the top level, as before).
  `GET /api/v1/leak-test/pending?request_id=<id>` answers about THAT request, or `"pending": false`
  under its id when it is gone; it never hands over another request's details. A page that names none
  is answered about the newest.
- **The result file** (`GET /api/v1/leak-test/runs/<build>/result`) records the pinned map identity
  and artifact hashes; it is a local file, not a signed attestation, and never carries the BSP. A
  Quake 1 result is `aucom.leak-result/1.0`, unchanged. Quake II and Quake III results are
  `aucom.leak-result/1.1`: they add `game_profile`, `compiler`, `pointfile_format` and
  `pointfile_direction`, keep `content_sha256` (the saved revision) apart from
  `compiler_source_sha256` (the converted `.map` the compiler read), and carry `diagnostic` — the
  reading, with its evidence.
