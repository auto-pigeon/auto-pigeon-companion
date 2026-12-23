---
id: aucom.managed-tools
schema: aut-agent-module/1
repository: auto-pigeon-companion
title: Two official toolchains are installed and updated by one owner, and nothing else is downloaded
authority:
  - aucom-managed-toolchains
  - aucom-managed-tool-updates
topics:
  - managed-tools
  - managedtools
  - ericw-tools
  - q3map2
  - install
  - update
  - github-release
  - first-launch
  - setup-card
  - skipped-version
  - self-update
  - selfupdate
paths:
  - internal/managedtools/**
  - internal/web/managedtools.go
  - internal/web/assets/tools.js
  - internal/cli/tools_cmd.go
  - internal/cli/managedtools_*.go
  - internal/selfupdate/**
  - internal/web/selfupdate.go
  - internal/cli/selfupdate_cmd.go
  - docs/adr/0010-the-companion-installs-and-updates-two-official-toolchains.md
---

# Two official toolchains are installed and updated by one owner, and nothing else is downloaded

HITL, 2026-10-28 (`NEW_367`): the Companion installs the Auto-Pigeon builds of ericw-tools and
q3map2 on first launch and, while it runs, checks their GitHub releases about hourly and OFFERS
updates. [ADR-0010](../adr/0010-the-companion-installs-and-updates-two-official-toolchains.md) is the
decision record; this module is the rules a change to the code must keep. The Companion's own
update belongs to `NEW_368`, which consumes this coordinator and its verification.

## The rules

1. **One owner, a closed allowlist.** `internal/managedtools` is the only package that downloads a
   program. `Tools` (two repositories, two tag families, the manifest schemas this build reads)
   and `githubHosts` are compiled in. Nothing a profile, binding, config file, environment variable
   or page says can add a source, a host or a URL. `NewLoopbackSource` refuses every non-loopback
   host; the only non-test caller is behind the `aucom_fixture_releases` build tag, which no
   release build uses.
2. **Generic acquisition stays closed.** `internal/acquire`, `internal/converter` and `internal/profile`
   import no HTTP client (`TestNothingThatFindsAProgramCanDownloadOne`). `managed_download` in a
   document is read and refused. `managed_official` is a BINDING mode and is not in the document
   schema's list of modes — do not add it there.
3. **Eligibility before bytes.** Drafts never; prereleases only on the beta channel (the shipped
   default, `DefaultChannel`); versions ordered by `Tool.Version`, never by text or date; nothing
   older than `Tool.Baseline` (a safety floor — the oldest qualified release — never a ceiling and not tied to a profile's `tool_version`, NEW_508C); a known manifest
   schema whose tag, version and prerelease flag agree with GitHub; a published target for this
   OS/processor with a passing acceptance and a SHA-256 and size agreeing with GitHub's listing
   and digest; a banner the strict built-in profile accepts and does not refuse. An unknown schema
   is "unsupported", never guessed at.
4. **Verify, then install, then ask the programs.** Archive digest against the manifest and
   GitHub; bounded extraction into staging refusing escaping/absolute/linked/device/case-colliding
   entries; every file against the archive's `MANIFEST.json`; program headers against this
   processor; one rename. Then `job.Service.ProbeAt` — the executor's own version check — before
   anything is bound. A failure removes the installation; the active one is untouched.
4a. **Asked again before every run (AUCOM #58).** `install.json` records every file's SHA-256 from the
    archive's list. `VerifyProgram` (`job.Options.VerifyProgram`, wired in `cli.openJobs`) runs before any
    process of a managed installation, and a recorded "compatible" is not believed about a refused one;
    status is then `failed`, never `ready`, with a repair. A changed, missing or unrecorded file refuses the
    whole installation, **including one an earlier Companion made with no record**: the coordinator installs
    the newest verified release beside it (never into the folder), keeps the old one until that has arrived,
    then prunes it. A person's own programs are not judged. This is identity against what was installed, not
    against someone who can rewrite the record too (T55).
4b. **A folder the person chose is held to its own file list (AUCOM #14, NEW_1339).** An official archive's
    `MANIFEST.json` lists every other file with size and SHA-256. When a program is in a `user_path` folder
    that still carries one with an official archive schema — the program's own folder or up to three above
    it — `managedtools.VerifyProgramEvidence` (the same hook as 4a, so `toolchain check`, a probe, `Compatible`
    and every run) hashes **every** file the list names, in its order, and refuses the first that is missing,
    not a regular file, reached through a link that leaves the folder, a different size or a different
    SHA-256, naming that file; and a program the list does not name. Not compared: permission bits (the
    resolver already refuses a program that is not executable) and files the list does not name. A folder with
    no such list is the **legacy path**: accepted as before, the person is the authority. A `MANIFEST.json`
    that is not JSON or names another schema is somebody else's document and no declaration; one of ours that
    cannot be read is refused. Case-insensitive file systems compare the program's spelling folded. What
    passed is recorded: `command.program` of the job (`aucom.job/1.7`) carries `sha256`, `size`, `basis`
    (`install_record`, `manifest`, `none`) and `files`, the digest of the very bytes the check read. It is
    asked again before every start, never cached. Residual: a file swapped in the instants between that read
    and the operating system's `exec` is not caught (T55's class, and a user folder is writable by its owner).
5. **Bind only what nobody chose.** `web.bindManaged` rebinds a profile only when it is unbound,
   has no programs, or is already `managed_official`; all of a tool's profiles in one
   `binding.Update`. A person's own program clears `managed` and is never replaced; Settings and
   `companion tools use-managed` are the only way back. At every start `bindUnboundToInstalled` gives a
   built-in profile with no programs the verified installation already here (`NEW_380`: a person's
   earlier bindings could all be on a retired document); it downloads nothing and looks at nothing else.
6. **Offer, never apply unasked.** Update now / Update when I close Companion / Cancel, and "Don't
   notify me about this version" suppresses exactly `(tool, version, asset id, sha256)`. A Cancel
   without it is NOT suppression (NEW_508C): the offer stays in the status (`offer` +
   `offer_dismissed`), available from Settings, the sidebar's Update and the CLI, and is announced
   again at the next start (a new session) or after a day in one that keeps running. A version seen with other bytes is
   an `IntegrityEvent`, never an install. Suppression is per tool and never shared with the
   Companion's own update.
   `NEW_508`: an offer a routine check found is ONE Activity entry (`#tools-update-badge`) and opens nothing; the
   dialog opens from that entry, or straight after the person's own **Check for updates** (`tools.js`
   `askedToCheck`). The first-install question also names the folder, never re-asks over the install it started
   (`installing`), and is offered again beside the build profile after a Cancel (`AUCOM.offerBuildTools`).
7. **Never switch under work — in ANY process sharing the tools folder (01_NEW_368).** Each
   version is its own folder, never changed after its rename. `internal/tooluse` is the one owner
   of the cross-process protocol, in `<tools>/.in-use/` (the folder's canonical path, so two
   configurations sharing it share it, and two folders never block each other):
   - every `build.Runner.Run` — server and `companion build run` alike — takes a **use lease**
     (`build.Options.Lease`, keys `companion` + each managed toolchain of its stages) *before* it
     asks any program anything, freezes every tool profile's `Executables` with their digests,
     runs every stage with those paths (`job.Request.Executables`) and refuses a stage whose frozen
     program changed; the lease is held until `Run` returns;
   - activation and pruning take the toolchain's **switch gate** and then read the leases; an
     "Update now" KEEPS the gate while it waits (`Manager.gates`), so new leases wait at most
     30 s (server) / 2 min (CLI) and are refused retryably (`503 tools_updating`, Auto-build
     `autobuild.ErrNotNow`: not consumed) — the switch is not starved; the gate is dropped when
     the intent ends;
   - **a gate's pathname is not its owner (NEW_368 gate ownership).** Publishing a gate, judging
     it abandoned and removing it, refreshing its heartbeat and releasing it all happen holding
     the folder's **guard** — the OS lock (flock / `LockFileEx`) on `.in-use/guard.lock`, a file
     never removed, which the kernel lets go of when its holder dies — so what is removed is what
     was judged. It is held for a few file operations, never through a build, download or wait
     (bounded at 10 s; a lease needs it only to reclaim an abandoned gate). Each gate carries an
     immutable `id`; its holder refreshes or releases it only while the record at the path carries
     that id, and `Manager.switchGate` re-checks `Gate.Held` before trusting a gate it kept, so a
     holder whose gate was reclaimed (no heartbeat for a stale period, as across a sleep) neither
     touches the replacement nor activates under it. A gate that cannot be read is held until it
     has gone a stale period unrefreshed. Companions from before the guard (≤ v1.325) do not take
     it: the race stays possible only between one of them and a new one;
   - liveness is pid + start time against the kernel (`job.ProcessRunning`), a heartbeat where
     that is unknown. Switching does not wait for a dead lease. Removal does, while a job its
     writer launched (read from the job store the lease names) still runs as the same process, or
     cannot be verified, for up to 48 h. Nothing here ever signals a process.
   The in-process `Server.toolGate`/`Host.Busy` stay as the in-process half. The previous version is
   kept; `prune` removes only what nothing references, keeping at most three.
8. **Schedule.** About hourly with jitter, claimed in the state file so a second Companion does not
   check too; a restart does not reset it; failures back off 1, 2, 4 … 60 minutes; `Retry-After` and
   an exhausted rate limit are honoured and shown; a 304 is a successful check (but a list whose
   evaluation hit a manifest FETCH error is not cached behind its ETag). No goroutine outlives
   `Run`'s context, and nothing is scheduled outside the process.
9. **Close.** "Update when I close" is applied after the server and the executor have closed, on a
   normal exit only; an update that a crash left chosen-and-staged is applied by `ApplyAtStart`
   before anything runs. Bindings activated at a close keep their facts cleared, and the next start
   asks the programs.
10. **Who runs it.** The application (`companion`, `companion --stay-running`) runs the coordinator;
    `companion serve` only with `--managed-tools on`; `managed_tools_off`, `AUCOM_OFFLINE` and
    `AUCOM_MANAGED_TOOLS=off` stop checks and installs and keep the status. ONE coordinator per
    configuration: a `serve` that finds another Companion answering for its config (asked before it
    replaces the token file) runs none, and the coordinator — with its at-start apply — starts only
    after the process has bound its port (found live: a second instance applied an "on close" update
    at its start while the first was still running). Every test that starts
    a server keeps it off (`internal/cli` sets `AUCOM_MANAGED_TOOLS=off` and its own
    `XDG_DATA_HOME`): no test may reach GitHub or this machine's data folder.

10a. **Nothing is installed before a person says so (HITL, 2026-10-31; replaces installing on
    first launch).** `Options.AskFirst` holds a toolchain until `ApproveInstall`; the page asks in a
    blocking modal at start — listing EVERY catalogue toolchain with its state, an unavailable one with
    its reason (NEW_508C) — and Profiles has an Install button. A release bundle's default tools
    folder is `<bundle>/build-tools` (`managedtools.PortableToolsDir` → `config.SetBundleToolsDir`, set
    in `cli.Run`): any release bundle, portable or not (an unwritable folder, a macOS application
    whose `Root` is the folder holding the `.app`), from the executable's path and never the working
    directory (NEW_508C; before, only a self-updatable bundle anchored it and the rest silently used
    the per-user folder). It is no member of the bundle, so a self-update leaves it, and
    `selfupdate` accepts a staged copy there (`Request.stagedBesideMembers`). `AUCOM_TOOLS_DIR` and a configured folder still win, and a
    toolchain installed earlier stays where it is.
    `uninstall --purge` removes that folder by path (`config.IsBundleToolsDir`): its name alone
    would be refused, and a folder of that name anywhere else still is.
    `internal/cli/firstrun_release_test.go` proves this on the real `main` of a real unpacked bundle,
    with the Install window answered in the real page; only the fixture tag differs from a release.

11. **The Companion's own update (NEW_368) is a third target on the same coordinator**, never
    a second downloader. `managedtools.Self` is added by `Options.Self`; there is no first
    install of oneself; the bundle is checked against both manifests and proved before it is
    staged. Only `internal/selfupdate` writes the Companion's own folder: the folder comes from
    `InspectSelf` (the executable), never from the journal or a request; the files are the old
    and new bundle manifests' members only; every step is journaled in
    `<bundle>/.companion-update/`, proved in place, rolled back on failure, at the next start
    after an interruption, or after three unready starts. `portable` is replaced; `manual` (a
    folder it cannot write, macOS) is downloaded and left for a person; `development` is never
    replaced. Update now waits for `ActiveWork`, the tool gate and any toolchain install, then
    closes the admission fence (`503 companion_updating`) and stops with `ExitUpdate`; the
    after-serve action replaces and relaunches with fixed arguments (mode, `--debug`, the same
    port) once every defer has run, and puts the old one back if the new one does not serve
    within 90 s. A live fixture candidate that refuses to serve is
    `AUCOM_FIXTURE_FAIL_SERVE=<version>` in an `aucom_fixture_releases` build only.
    **No bundle is replaced while a build runs, in any process (HITL, 2026-10-30).** Every
    pipeline holds `companion` in the tools folder's `.in-use/` and, for a portable bundle, in
    `<bundle>/.companion-update/.in-use/` (`web.BundleRegistry`): two configurations can run
    from one bundle with two tools folders, so the bundle is its own exclusion domain, and one
    tools folder shared by two bundles waits too. Update now and a close take the same
    `web.SelfExclusion` (both gates, then `Gate.Holders`), which counts a dead lease whose
    compiler still runs or cannot be verified gone (at most `abandonAfter`). Anything that
    cannot be read means waiting, with the reason shown, never going ahead. It is held from
    the last look until the new Companion serves or the old one is back, because a rollback
    changes the bundle too. A close that finds work leaves the update chosen and the app
    closed; a Quit with `now` chosen leaves it for the next start. Staging never waits.

12. **The self-update transaction is write-ahead and reconciled by bytes (01_NEW_368).** The
    journal (`aucom.self-update-journal/2`) is written once, before anything moves, with every
    owned path's old and new SHA-256; nothing during the swap is recorded as done. Forward and
    reverse passes are idempotent and decide from the files at the path, in `previous/` and
    `incoming/`; a file that is neither bundle's is never moved (`recovery_needed`).
    `rolled_back` is written only after every member is read back; otherwise `recovery_needed`
    (non-terminal): a start then refuses to serve, no new update starts, and nothing kept is
    removed. `selfupdate recover` finds its bundle from where the program is, so the copy in
    `previous/` can run it when a Windows rename-aside left no program at the path. A 1.323
    (`/1`) journal is read, confirmed in its own schema (1.323's updater waits for it), and an
    interrupted one is undone by file location. The update lock breaks a dead holder at once
    (`lockfile.Options.BreakDeadHolder`), judged and broken under the lock's OS guard, so two
    Companions starting an update at that moment never both activate
    (`TestTwoUpdatesThatFindADeadHoldersLockNeverBothActivate`, NEW_368 post-push review). A
    Companion from before the guard (≤ v1.332) still running beside a new one is not excluded by
    it: the self-update starts the new one after the old one's locked steps, and a manual upgrade
    closes the old Companion first. Abrupt process death is PROVEN (children killed at every
    boundary, `internal/selfupdate/crash_test.go`); power loss is argued from fsync ordering, not
    tested. An "Update now" or a close also takes the `companion` switch gate and waits for other
    processes' leases. `Reason` is why a rollback began and every later pass keeps it, so a start
    that finishes an interrupted rollback says what began it; `recoverSelfAtStart` prints that and
    the recorded starts, and never infers "unready" from a rollback (NEW_374).

13. **A migration bridge is the only way an older updater crosses to a MapIO-only release, and it is not a
    release (`NEW_371A`, ADR-0011).** Self-update exists in v1.323, 1.325, 1.332, 1.334 and 1.336; every older
    release can only be replaced by hand. Those five read `aucom.release-manifest/1.0` and
    `aucom.bundle-manifest/1.2` and nothing else, and changing a reader here does not reach them.
    `build/migration-bridge.py` makes a bundle in that shape: this Companion and its converter, plus the
    historical extractor pinned by digest in `build/migration-bridge.json`, each listed under its own name
    and licence. What the older program does decides the rest, all read from its source and observed on the
    released binary:
    - its `Prove` needs `extractor_verified`, so a bridge's `selfupdate prove` checks the listed extractor's
      digest and says so. It never runs it. An ordinary bundle omits both fields;
    - it marks executable only the programs its schema names, so it installs the converter as a plain file,
      and `converter.Resolver` restores the bit, only when the file's digest is the one a bridge's manifest
      lists;
    - it reads `maxManifestsPerCheck` (6) manifests, newest version first, skipping what it cannot read, so a
      bridge stops being reachable once six releases have a higher version. A version is `N.M` and nothing
      else parses, so it must also be a number no release used, below the releases it should update to:
      `migration-bridge.py plan` answers both from the release list.

    `parseOwnBundle` reads the older shape only about the bundle this process runs from, and only when it
    carries `migration_bridge`. `Self.ArchiveSchemas` keeps refusing it as a download, so nothing updates TO a
    bridge. The next ordinary update removes the extractor: it is a member of the old bundle and not of the
    new one. macOS is `manual` and has no bridge. No workflow runs the tool, it reads local files, and
    publishing one is a reviewed decision, never a step of a release.

14. **Newest, one Update, and nothing left that cannot be built with (HITL 2026-11-12, NEW_508C).**
    Installs and updates take the newest verified official release; ADR-0010's 2026-11-12 amendment
    is the decision. `Manager.UpdateAll` (`POST /api/v1/tools/update`, `companion tools update`, the
    sidebar's **Update**) checks every target and records the person's answer for each — approve an
    install, an IntentNow for a newer release (a skipped version included: it is a notice suppression),
    a repair — and answers at once; it never takes `workMu` (a download holds it for minutes). The
    coordinator then does the work in its order: an approved install or a repair is `toolWork`, so the
    Companion's restart waits for the compilers. `Manager.repairReason` replaces, unasked, an active
    installation its strict profile refuses or does not accept, one older than `Baseline`, and — with
    `Options.ImplicitRoot` — one outside the tools folder beside a portable bundle; never one in a
    folder a person chose, never with the same bytes (`installedIn` must be another folder), always
    through `activateWhenIdle`. A tools folder that cannot be written is `Status.RootError` (path and
    remedy, found once at start without creating anything), and the coordinator still runs without a
    `tooluse` registry so it can say so. The page keeps the update dialog through the operation and
    the restart (`tools.js` `startOperation`, sessionStorage `aucom:update-op`; `lifecycle.js`
    `awaitUpdate` keeps it instead of the stopped screen) and shows a determinate bar only from real
    byte totals.

15. **An open page follows what it is shown, by itself, without polling for ever (NEW_1338, AUCOM #66).**
    A page that was open while the Companion installed, replaced or checked build tools used to keep
    "Other pipelines (10 need setup)" until it was reloaded, and one that met a failed install polled
    the Companion every 2.5 s for as long as it stayed open. The rules, all in `tools.js`:
    (a) the visible Build & Run and Profiles lists are read again when **what a build can use
    changed**, which is a tool becoming ready with another version *or another folder* (a repair
    installs the same version into a new one), **or work ending** — a download, or the Companion
    asking the installed programs what they are (`checks`), which move no tool's phase — whether the
    install succeeded or failed (`readListsAgain`, `working()`); (b) a tool is polled quickly only
    while it is *moving* (`moving()`: checking, downloading, verifying, queued, or approved and not
    started) or a pending update waits — never because `setting_up` is still true, which it stays for
    any tool that is not installed, a failed one included; (c) a replacement the Companion has decided
    on (`ToolStatus.repair`, tool still "ready") is watched quickly for `REPAIR_WATCH_MS` (3 minutes) from
    when the page first sees it, and not at all once an attempt failed (`failure`) — its phase says
    nothing until it starts, and a page that polled slowly could miss all of it; (d) nothing is read
    again for a status that did not move, and every other look is the slow one (60 s). The stub that
    holds the rule is `internal/web/testdata/toolsrefresh.check.mjs` (run by
    `TestThePageReadsItsListsAgainWhenWhatABuildCanUseChanges`). The witness in a real Companion and a
    real browser is `internal/web/testdata/realprocess/tools-install-refresh.mjs`, which builds a
    FIXTURE Companion (`-tags aucom_fixture_releases`) and the loopback release feed
    (`managedtoolstest.TestServeFixtureReleasesForALiveTask`, with `/control/hold`, `release`, `fail`,
    `withdraw`, `delay-list`), starts them in a task-owned home, and measures — from the Companion's
    own answer and from the page's own pipeline list — how long the page took, with the document's
    identity pinned (a per-document marker, one navigation entry) so a reload cannot pass for an
    update. Scenarios: `held`, `repairstart`, `slowcheck`, `partial`, `failed`, `declined`, `repeat`,
    `away`; `--companion-from <rev>` builds the Companion from an earlier commit for a red control.
    Run it through Fleet on the host whose browser is the evidence (the command is in the lane's header).
    A download held for more than about 30 s is abandoned by the client, so a lane that holds one
    releases it well inside that.

16. **A copy recognises what its own build-tools hold (NEW_1379, AUCOM #67).** The state file is per
    user; each unpacked copy has its own folder. At start (`Manager.ApplyAtStart` → `adoptLocal`, before
    the page can ask anything), only for the implicit folder beside the bundle and only where the state's
    active installation is not already inside it, the newest installation found there is taken into use
    when **all** hold: the record names this exact path, tool, repository and computer; every file
    matches (`VerifyFiles`); not older than `Baseline` or than the one in use elsewhere; the strict
    profile accepts the banner; no other bytes are known for that version; and the programs answer
    the version check. Nothing is downloaded, no other copy's folder is written, a person's own programs
    stay (`bindManaged`), and it approves no later install. A folder moved or copied to another path
    fails the first check, as before. Tests: `internal/managedtools/local_test.go`,
    `TestAReleaseRecognisesTheToolsBesideItWithNoStateAndAfterAnotherCopy`.

## Trust, said honestly

The digests are published in the same release as the archive: they show integrity, not who
published it. Nothing may display "signed" or "verified publisher". The accepted residual is threat
row T55; T05 and T56 are the other rows this owner answers for.

## Where it lives on disk

`config.Config.Tools()`: `AUCOM_TOOLS_DIR`, else `managed_tools_dir`, else the per-user DATA
directory (`$XDG_DATA_HOME` or `~/.local/share`, `~/Library/Application Support`,
`%LocalAppData%`) + `auto-pigeon-companion/tools`. `managed-tools.json` (schedule, offers, choices)
sits beside `config.json`; each installation's `install.json` is its provenance record and a
build's manifest copies the binding's `managed` into `tools[].managed`.
