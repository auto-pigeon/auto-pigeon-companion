#!/usr/bin/env node
// The Build & Run page when the build tools finish installing under it, in a
// REAL `companion serve` process and a REAL browser (NEW_1338, AUCOM #66).
//
// What this is, and what it is not
// --------------------------------
// AUCOM #66 was seen on a native Windows run (NEW_1148C, v1.515): the page the
// Companion opened kept saying "Other pipelines (10 need setup)" about 40 s
// after the tools were installed, and a reload showed the truth. This lane
// holds the install while Chrome is already on that page, completes it, and
// measures WHEN the page's own pipeline list changes, with the document's
// identity pinned so a reload cannot pass for an update.
//
// It is NOT part of `go test ./...`: it builds a fixture Companion
// (`-tags aucom_fixture_releases`) and the loopback release server
// (internal/managedtools/managedtoolstest, TestServeFixtureReleasesForALiveTask),
// starts both, and drives Chrome through AUT's scripts/aup/lib/cdp.mjs. Run it on
// purpose, through Fleet, on the host whose browser and kernel it is evidence for:
//
//   python3 ../auto-pigeon-tools/scripts/fleet.py test --task <task> \
//     --run-dir $MAPPER_ROOT/LLM/runs/auto-pigeon-tools/managed-tests \
//     --exact-machine-reason "native browser and real-process witness" \
//     --in-place -- node internal/web/testdata/realprocess/tools-install-refresh.mjs \
//     --out $MAPPER_ROOT/LLM/runs/auto-pigeon/<task>
//
// Nothing in it is a second implementation of anything the product does: the
// release feed is the Companion's own test stand-in for GitHub (real zip
// archives holding the one fixture program), the install is the page's own
// "Install" button, and "the page updated" is read from the page's own
// pipeline list (`#build-pipeline` and its "Other pipelines" disclosure) and
// compared with what GET /api/v1/build/pipelines says at the same moment.
//
// Scenarios (--only <name,…>):
//   held      the install is held while the page is open, then completes: the page changes by itself
//   partial   one tool's release fails its version check, the other installs: the page follows the one that did
//   failed    a download fails, then Retry on the same page completes it
//   declined  Cancel in the install window: nothing downloads, nothing polls fast, and a later install on the SAME page works
//   repeat    the install is asked for again while it runs: one download per archive, the same page afterwards
//   repairstart  the Companion replaces a lost program by itself at start, under an open page
//   away      the install completes while the person is on Profiles; Build & Run is right on return and keeps what was typed
//
// Evidence goes under --out and nothing is written elsewhere. Paths that name
// the task's own scratch tree are replaced by <work> in everything saved.

import { spawn, spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import {
  closeSync, existsSync, mkdirSync, openSync, readFileSync, readlinkSync, rmSync, writeFileSync,
} from 'node:fs';
import { createServer } from 'node:net';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const HERE = dirname(fileURLToPath(import.meta.url));
const REPO = resolve(HERE, '../../../..');
const sleep = (ms) => new Promise((done) => setTimeout(done, ms));

// The page's own polling cadence (tools.js FAST_MS / SLOW_MS). The bound the
// acceptance asserts is derived from it, not from what happened to be seen:
// one fast poll to notice, one pipeline read, and slack for a busy host.
const FAST_MS = 2500;
const SLOW_MS = 60000;
const UPDATE_BOUND_MS = 2 * FAST_MS + 1500;

// ---- arguments --------------------------------------------------------------------------------

function parseArguments(argv) {
  const options = { out: '', chrome: 'google-chrome', only: [], rebuild: false, keepWork: false, companionFrom: '' };
  for (let at = 0; at < argv.length; at += 1) {
    const flag = argv[at];
    if (flag === '--rebuild') options.rebuild = true;
    else if (flag === '--keep-work') options.keepWork = true;
    else if (flag === '--out') options.out = resolve(argv[++at]);
    else if (flag === '--chrome') options.chrome = argv[++at];
    else if (flag === '--only') options.only = argv[++at].split(',');
    else if (flag === '--companion-from') options.companionFrom = argv[++at];
    else throw new Error(`unknown argument ${flag}`);
  }
  if (!options.out) throw new Error('--out <directory for this run\'s evidence> is required');
  return options;
}

const options = parseArguments(process.argv.slice(2));
const AUT_CDP = process.env.AUT_CDP_MJS || resolve(REPO, '../auto-pigeon-tools/scripts/aup/lib/cdp.mjs');
if (!existsSync(AUT_CDP)) throw new Error(`AUT's cdp.mjs is not at ${AUT_CDP}; set AUT_CDP_MJS`);
const { launch } = await import(pathToFileURL(AUT_CDP));

const BIN = join(options.out, 'bin');
const WORK = join(options.out, 'work');
mkdirSync(BIN, { recursive: true });
mkdirSync(WORK, { recursive: true });

// ---- evidence ---------------------------------------------------------------------------------

const evidence = { schema: 'aucom.tools-install-refresh-lane/1', started_at: new Date().toISOString(), scenarios: [], failures: [] };

function sanitize(text) {
  return String(text).split(WORK).join('<work>').split(options.out).join('<out>').split(REPO).join('<repo>');
}

let current = null;
function check(name, ok, detail = '') {
  const row = { check: name, ok: Boolean(ok), detail: sanitize(detail) };
  current.checks.push(row);
  process.stdout.write(`${row.ok ? 'ok  ' : 'FAIL'} ${current.name} — ${name}${row.detail ? ` — ${row.detail}` : ''}\n`);
  if (!row.ok) evidence.failures.push(`${current.name}: ${name}${row.detail ? ` — ${row.detail}` : ''}`);
  return row.ok;
}

function sha256(path) {
  return createHash('sha256').update(readFileSync(path)).digest('hex');
}

function run(command, args, extra = {}) {
  const result = spawnSync(command, args, { encoding: 'utf8', maxBuffer: 64 << 20, ...extra });
  return { code: result.status, signal: result.signal, stdout: result.stdout || '', stderr: result.stderr || '', error: result.error };
}

// ---- the binaries -----------------------------------------------------------------------------

function ensureBinaries() {
  const companion = join(BIN, 'companion-fixture');
  const feed = join(BIN, 'managedtoolstest.test');
  const built = [];
  if (options.rebuild || !existsSync(companion)) {
    // --companion-from <rev>: the Companion under test is built from that commit, as it was, for a red
    // control (the page's script is embedded in the binary); the release feed and this lane stay as they are.
    let source = REPO;
    if (options.companionFrom) {
      source = join(options.out, 'companion-src');
      rmSync(source, { recursive: true, force: true });
      mkdirSync(source, { recursive: true });
      const archive = run('sh', ['-c', `git archive ${JSON.stringify(options.companionFrom)} | tar -x -C ${JSON.stringify(source)}`], { cwd: REPO });
      if (archive.code !== 0) throw new Error(`git archive ${options.companionFrom} failed: ${archive.stderr}`);
    }
    const result = run('go', ['build', '-tags', 'aucom_fixture_releases', '-o', companion, './cmd/companion'], { cwd: source });
    if (result.code !== 0) throw new Error(`go build failed: ${result.stderr}`);
    built.push('companion-fixture');
  }
  if (options.rebuild || !existsSync(feed)) {
    const result = run('go', ['test', '-c', '-o', feed, './internal/managedtools/managedtoolstest'], { cwd: REPO });
    if (result.code !== 0) throw new Error(`go test -c ./internal/managedtools/managedtoolstest failed: ${result.stderr}`);
    built.push('managedtoolstest.test');
  }
  const dirty = run('git', ['status', '--short'], { cwd: REPO }).stdout.trim();
  evidence.native = {
    host: run('hostname').stdout.trim(), uname: run('uname', ['-srvm']).stdout.trim(), arch: process.arch, platform: process.platform,
    go: run('go', ['version']).stdout.trim(), node: process.version, chrome: run(options.chrome, ['--version']).stdout.trim(),
    repo_head: run('git', ['rev-parse', 'HEAD'], { cwd: REPO }).stdout.trim(), repo_dirty_paths: dirty ? dirty.split('\n').length : 0,
    companion_sha256: sha256(companion), feed_sha256: sha256(feed), built_this_run: built,
    companion_built_from: options.companionFrom ? `git rev ${options.companionFrom} (${run('git', ['rev-parse', options.companionFrom], { cwd: REPO }).stdout.trim()})` : 'the working tree',
    companion_file: run('file', ['-b', companion]).stdout.trim(),
  };
  return { companion, feed };
}

// ---- one task-owned machine -------------------------------------------------------------------

function freePort() {
  return new Promise((done, fail) => {
    const probe = createServer();
    probe.once('error', fail);
    probe.listen(0, '127.0.0.1', () => {
      const { port } = probe.address();
      probe.close(() => done(port));
    });
  });
}

function makeMachine(name, binaries) {
  const root = join(WORK, name);
  rmSync(root, { recursive: true, force: true });
  const m = {
    name, root, binaries,
    home: join(root, 'home'), cwd: join(root, 'cwd'), tmp: join(root, 'tmp'), tools: join(root, 'build-tools'),
    feedDir: join(root, 'feed'),
  };
  for (const dir of [m.cwd, m.tmp, m.feedDir, join(m.home, 'cfg'), join(m.home, 'data'), join(m.home, 'cache'), join(m.home, 'state')]) {
    mkdirSync(dir, { recursive: true });
  }
  m.configDir = join(m.home, 'cfg', 'auto-pigeon-companion');
  m.env = {
    PATH: process.env.PATH, LANG: 'C.UTF-8', HOME: m.home, TMPDIR: m.tmp,
    XDG_CONFIG_HOME: join(m.home, 'cfg'), XDG_DATA_HOME: join(m.home, 'data'),
    XDG_CACHE_HOME: join(m.home, 'cache'), XDG_STATE_HOME: join(m.home, 'state'),
    AUCOM_TOOLS_DIR: m.tools,
  };
  return m;
}

// The release feed: the Companion's own stand-in for GitHub. It compiles one
// small fixture program once, so it needs the Go toolchain's caches (nothing
// of the Companion's profile).
let goEnv = null;
function feedEnvironment(m) {
  if (!goEnv) {
    const read = (name) => run('go', ['env', name]).stdout.trim();
    goEnv = { GOCACHE: read('GOCACHE'), GOMODCACHE: read('GOMODCACHE'), GOPATH: read('GOPATH') };
  }
  return { PATH: process.env.PATH, LANG: 'C.UTF-8', HOME: process.env.HOME, TMPDIR: m.tmp, ...goEnv,
    AUCOM_FIXTURE_RELEASES_DIR: m.feedDir, AUCOM_FIXTURE_RELEASES_MINUTES: '25' };
}

async function startFeed(m) {
  m.feedLogPath = join(m.root, 'feed.log');
  const log = openSync(m.feedLogPath, 'w');
  m.feed = spawn(m.binaries.feed, ['-test.run', '^TestServeFixtureReleasesForALiveTask$', '-test.v', '-test.timeout', '40m'],
    { cwd: join(REPO, 'internal/managedtools/managedtoolstest'), env: feedEnvironment(m), stdio: ['ignore', log, log], detached: true });
  closeSync(log);
  m.feedExit = new Promise((done) => m.feed.once('exit', (code, signal) => done({ code, signal })));
  for (let tries = 0; tries < 300 && !(existsSync(join(m.feedDir, 'url.txt')) && existsSync(join(m.feedDir, 'control.txt'))); tries += 1) await sleep(100);
  if (!existsSync(join(m.feedDir, 'control.txt'))) throw new Error(`the release feed did not come up: ${sanitize(readFileSync(m.feedLogPath, 'utf8'))}`);
  m.feedUrl = readFileSync(join(m.feedDir, 'url.txt'), 'utf8').trim();
  m.control = readFileSync(join(m.feedDir, 'control.txt'), 'utf8').trim();
}

async function feedControl(m, path) {
  const response = await fetch(m.control + path, { method: 'POST' });
  if (!response.ok) throw new Error(`feed ${path} = ${response.status}: ${await response.text()}`);
}

async function stopFeed(m) {
  if (!m.feed) return { stopped: true };
  writeFileSync(join(m.feedDir, 'stop.txt'), 'stop\n');
  let exited = await Promise.race([m.feedExit, sleep(8000).then(() => null)]);
  let killed = false;
  if (!exited) { killed = true; try { process.kill(-m.feed.pid, 'SIGKILL'); } catch { /* gone */ } exited = await m.feedExit; }
  m.feed = null;
  return { stopped: true, killed, exit: exited };
}

async function startServer(m) {
  m.port = await freePort();
  m.url = `http://127.0.0.1:${m.port}`;
  m.logPath = join(m.root, 'serve.log');
  const log = openSync(m.logPath, 'w');
  m.server = spawn(m.binaries.companion, ['serve', '--port', String(m.port), '--managed-tools', 'on', '--stay-running'],
    { cwd: m.cwd, env: { ...m.env, AUCOM_FIXTURE_RELEASES_URL: m.feedUrl }, stdio: ['ignore', log, log], detached: true });
  closeSync(log);
  m.serverExit = new Promise((done) => m.server.once('exit', (code, signal) => done({ code, signal })));
  const tokenPath = join(m.configDir, 'api-token');
  for (let tries = 0; tries < 100 && !m.token; tries += 1) {
    if (existsSync(tokenPath)) {
      const token = readFileSync(tokenPath, 'utf8').trim();
      const status = await fetch(`${m.url}/api/status`, { headers: { 'X-AUCOM-Token': token } }).catch(() => null);
      if (status?.ok) m.token = token;
    }
    if (!m.token) await sleep(100);
  }
  if (!m.token) throw new Error(`the Companion did not come up; log: ${sanitize(readFileSync(m.logPath, 'utf8'))}`);
  const exe = readlinkSync(`/proc/${m.server.pid}/exe`);
  const cmdline = readFileSync(`/proc/${m.server.pid}/cmdline`, 'utf8').split('\0').filter(Boolean);
  return { pid: m.server.pid, exe_sha256: sha256(exe), exe_is_pinned_binary: exe === m.binaries.companion, argv: cmdline.map(sanitize), listening: `127.0.0.1:${m.port}` };
}

async function api(m, path, { method = 'GET', body } = {}) {
  const response = await fetch(m.url + path, {
    method, headers: { 'X-AUCOM-Token': m.token, 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const text = await response.text();
  let parsed = null;
  try { parsed = JSON.parse(text); } catch { /* not JSON */ }
  return { status: response.status, body: parsed, text };
}

async function stopServer(m) {
  if (!m.server) return { stopped: true };
  const pid = m.server.pid;
  try { process.kill(-pid, 'SIGTERM'); } catch { /* already gone */ }
  let exited = await Promise.race([m.serverExit, sleep(8000).then(() => null)]);
  let killed = false;
  if (!exited) { killed = true; try { process.kill(-pid, 'SIGKILL'); } catch { /* gone */ } exited = await m.serverExit; }
  m.server = null;
  return { stopped: true, killed, exit: exited };
}

// What the Companion itself says, from the process: the tools' phases and how
// many pipelines it counts as ready.
const BUILD_TOOLS = ['ericw-tools', 'q3map2'];
async function serverTruth(m) {
  const tools = await api(m, '/api/v1/tools');
  const pipelines = await api(m, '/api/v1/build/pipelines');
  const rows = (tools.body?.tools || []).filter((tool) => BUILD_TOOLS.includes(tool.id));
  const phases = {};
  for (const tool of rows) phases[tool.id] = tool.phase;
  const items = pipelines.body?.items || [];
  const ready = items.filter((item) => item.readiness?.ready === true).length;
  return { phases, awaiting: rows.filter((tool) => tool.awaiting_install).map((tool) => tool.id),
    repairs: rows.filter((tool) => tool.repair).map((tool) => tool.id), programs: Object.fromEntries(rows.map((tool) => [tool.id, tool.active?.programs ?? null])),
    checks: (tools.body?.checks || []).length, pipelines: items.length, ready, waiting: items.length - ready,
    allReady: rows.length === BUILD_TOOLS.length && rows.every((tool) => tool.phase === 'ready' && !tool.repair) };
}

// ---- the browser ------------------------------------------------------------------------------

class Page {
  constructor(cdp) { this.cdp = cdp; }

  eval(expression) { return this.cdp.evaluate(expression); }

  async wait(what, expression, ms = 20000) {
    const value = await this.cdp.waitFor(expression, ms, 100);
    if (!value) throw new Error(`timed out (${ms} ms) waiting for ${what}`);
    return value;
  }

  text(id) { return this.eval(`(document.getElementById(${JSON.stringify(id)})?.textContent ?? '')`); }

  // press is a real pointer press at the middle of the element, after asking the
  // browser what is at that point: a control another element covers is NOT pressed.
  async press(selector) {
    const hit = await this.eval(`(() => {
      const node = document.querySelector(${JSON.stringify(selector)});
      if (!node) return { error: 'no such element' };
      node.scrollIntoView({ block: 'center', inline: 'nearest' });
      const r = node.getBoundingClientRect();
      const x = Math.round(r.left + r.width / 2), y = Math.round(r.top + r.height / 2);
      const top = document.elementFromPoint(x, y);
      return { x, y, disabled: Boolean(node.disabled), reachable: Boolean(top && (top === node || node.contains(top))) };
    })()`);
    if (hit.error) throw new Error(`${selector}: ${hit.error}`);
    if (hit.disabled) throw new Error(`${selector} is disabled`);
    if (!hit.reachable) throw new Error(`${selector} is covered by another element at (${hit.x}, ${hit.y})`);
    await sleep(60);
    await this.cdp.mouseMove(hit.x, hit.y);
    await this.cdp.mouseDown(hit.x, hit.y);
    await this.cdp.mouseUp(hit.x, hit.y);
    return hit;
  }

  // What the page shows of the build-profile list and of the tools, and which
  // document this is. `marker` and `navigations` are what tell a reload from an update.
  snapshot() {
    return this.eval(`(() => {
      const select = document.getElementById('build-pipeline');
      const options = [...(select?.options || [])].filter((o) => o.value);
      const summary = select?.parentNode?.querySelector('.choice-setup > summary')?.textContent ?? '';
      const card = document.getElementById('tools-setup');
      const known = window.AUCOM?.toolsStatus?.();
      const phases = {};
      for (const tool of known?.tools || []) if (tool.id !== 'companion') phases[tool.id] = tool.phase;
      const fetches = performance.getEntriesByType('resource').filter((e) => /\\/api\\/v1\\/tools(\\?|$)/.test(e.name)).map((e) => Math.round(e.startTime));
      return { marker: window.__aucom1338?.marker ?? null, label: document.getElementById('build-label')?.value ?? null,
        hash: location.hash, navigations: performance.getEntriesByType('navigation').length, timeOrigin: performance.timeOrigin,
        now: Math.round(performance.now()), pipelines: options.length, enabled: options.filter((o) => !o.disabled).length,
        selected: select?.value ?? null, summary, setupCard: card ? { hidden: card.hidden, title: document.getElementById('tools-setup-title')?.textContent ?? '' } : null,
        phases, toolsFetches: fetches, dialog: document.querySelector('dialog[open] h2')?.textContent ?? '',
        retryShown: !document.getElementById('tools-setup-retry')?.hidden };
    })()`);
  }
}

const waitingIn = (summary) => {
  const found = /\((\d+) needs? setup\)/.exec(summary || '');
  return found ? Number(found[1]) : 0;
};

async function openPage(m, viewport = { width: 1280, height: 900 }) {
  const cdp = await launch({ binary: options.chrome, width: viewport.width, height: viewport.height });
  const page = new Page(cdp);
  await cdp.send('Page.addScriptToEvaluateOnNewDocument', { source: `window.__aucom1338 = { marker: crypto.randomUUID() };
    performance.setResourceTimingBufferSize(5000);` });
  await cdp.navigate(`${m.url}/#play/local`);
  await page.wait('Build & Run to list its build profiles', `Boolean(window.AUCOM) && document.getElementById('build-pipeline')?.options.length > 1`);
  return { cdp, page };
}

// The install window the page opens by itself, answered through its real buttons.
async function installWindowShown(page) {
  return page.wait('the install window', `document.querySelector('dialog[open] h2')?.textContent === 'Install the Auto-Pigeon build tools'`, 20000);
}

// sampleUntil reports when the Companion first says its work is done (`serverDone`,
// by default every build tool ready) and when the page's list first matches what
// the Companion says then (`predicate`). Both are read every ~100 ms, the page's
// by a Runtime.evaluate in the page, the Companion's over HTTP; a row is kept
// whenever either side's view changes.
async function sampleUntil(m, page, label, predicate, ms, serverDone = (truth) => truth.allReady) {
  const started = Date.now();
  const timeline = [];
  let serverReadyAt = null;
  let pageUpdatedAt = null;
  let last = null;
  while (Date.now() - started < ms) {
    const [truth, shown] = await Promise.all([serverTruth(m), page.snapshot()]);
    const at = Date.now() - started;
    if (serverReadyAt === null && serverDone(truth)) serverReadyAt = at;
    if (pageUpdatedAt === null && predicate(truth, shown)) pageUpdatedAt = at;
    const row = `${JSON.stringify(truth.phases)}|${truth.ready}|enabled ${shown.enabled}|${shown.summary || '-'}`;
    if (row !== last) { timeline.push({ at, server_phases: truth.phases, server_ready_pipelines: truth.ready, page_enabled: shown.enabled, page_summary: shown.summary }); last = row; }
    if (pageUpdatedAt !== null && serverReadyAt !== null) break;
    await sleep(100);
  }
  current.timelines[label] = timeline;
  return { serverReadyAt, pageUpdatedAt };
}

async function shot(cdp, m, label) {
  try {
    const png = await cdp.screenshot();
    const dir = join(options.out, 'screens');
    mkdirSync(dir, { recursive: true });
    writeFileSync(join(dir, `${m.name}-${label}.jpg`), png);
  } catch { /* a screenshot is a courtesy; the measured checks are the evidence */ }
}

// The page's list equals the Companion's, by count.
function agrees(shown, truth) {
  return shown.enabled === truth.ready && waitingIn(shown.summary) === truth.waiting;
}

// ---- scenarios --------------------------------------------------------------------------------

async function begin(kind, binaries) {
  current = { name: kind, checks: [], timelines: {}, phases: {} };
  evidence.scenarios.push(current);
  const m = makeMachine(kind, binaries);
  await startFeed(m);
  return m;
}

async function start(m) {
  current.process = await startServer(m);
  check('the server is the pinned fixture binary', current.process.exe_is_pinned_binary && current.process.exe_sha256 === evidence.native.companion_sha256,
    `pid ${current.process.pid}, sha256 ${current.process.exe_sha256.slice(0, 12)}…, ${current.process.listening}`);
  const log = readFileSync(m.logPath, 'utf8');
  check('the managed tools run against the task\'s release feed, not GitHub', /TASK FIXTURE release source in use/.test(log) && !/api\.github\.com/.test(log));
}

// One held install, up to the moment it is released: the page open on Build &
// Run, the install pressed in the page's own window.
async function holdAnInstall(m, ui) {
  const { page } = ui;
  await installWindowShown(page);
  const asked = await serverTruth(m);
  check('before the press nothing is installed and both tools wait to be asked for', asked.awaiting.length === 2 && Object.values(asked.phases).every((p) => p !== 'ready'), JSON.stringify(asked));
  const before = await page.snapshot();
  check('before the install the list says some pipelines need setup', waitingIn(before.summary) > 0 && before.enabled === 0, `${before.summary}; ${before.enabled} ready`);
  await feedControl(m, '/control/hold');
  await page.press('dialog[open] .modal-actions button.primary');
  await page.wait('the download to start', `(window.AUCOM.toolsStatus()?.tools || []).some((t) => t.phase === 'downloading')`, 20000);
  return before;
}

const scenarios = {
  // The install is held while the page is open, then completes.
  async held(m) {
    await start(m);
    const ui = await openPage(m);
    m.ui = ui;
    const { page, cdp } = ui;
    const before = await holdAnInstall(m, ui);
    await page.eval(`(() => { const label = document.getElementById('build-label'); label.value = 'typed before the install'; label.dispatchEvent(new Event('input', { bubbles: true })); })()`);
    // Held: the page keeps asking, quickly, and the list must still say what it said.
    const heldFor = 5000;
    await sleep(heldFor);
    const held = await page.snapshot();
    check('while the download is held the page shows the install running', held.setupCard && !held.setupCard.hidden && /Setting up build tools/.test(held.setupCard.title), JSON.stringify(held.setupCard));
    check('while it is held the list is unchanged', held.enabled === 0 && waitingIn(held.summary) === waitingIn(before.summary), held.summary);
    const heldFetches = held.toolsFetches.filter((at) => at > held.now - heldFor);
    check('while it runs the page asks the Companion about the tools at the fast cadence', heldFetches.length >= 1 && heldFetches.length <= Math.ceil(heldFor / FAST_MS) + 2,
      `${heldFetches.length} requests in the last ${heldFor} ms`);
    await shot(cdp, m, 'held');
    // Release: complete the install and watch the page.
    await feedControl(m, '/control/release');
    const released = Date.now();
    const { serverReadyAt, pageUpdatedAt } = await sampleUntil(m, page, 'release', (truth, shown) => truth.allReady && agrees(shown, truth) && truth.ready > 0, 30000);
    current.measured = { release_to_server_ready_ms: serverReadyAt, release_to_page_updated_ms: pageUpdatedAt, bound_ms: UPDATE_BOUND_MS, released_at: new Date(released).toISOString() };
    check('the Companion finished the install', serverReadyAt !== null, `${serverReadyAt} ms after the release`);
    check('the page\'s list changed by itself, to what the Companion says', pageUpdatedAt !== null, `${pageUpdatedAt} ms after the release`);
    check(`the page followed within ${UPDATE_BOUND_MS} ms of the install being ready`, pageUpdatedAt !== null && serverReadyAt !== null && pageUpdatedAt - serverReadyAt <= UPDATE_BOUND_MS,
      `server ready at ${serverReadyAt} ms, page updated at ${pageUpdatedAt} ms (${pageUpdatedAt - serverReadyAt} ms later)`);
    const after = await page.snapshot();
    const truth = await serverTruth(m);
    check('the page is still the same document: no reload, no new navigation', after.marker === held.marker && after.marker !== null && after.navigations === 1 && after.timeOrigin === held.timeOrigin,
      `marker kept ${after.marker === held.marker}, navigations ${after.navigations}, timeOrigin kept ${after.timeOrigin === held.timeOrigin}`);
    check('what the person typed survived', after.label === 'typed before the install', JSON.stringify(after.label));
    check('a ready pipeline is chosen for them, and every ready one is enabled', after.enabled === truth.ready && after.selected !== '' && after.selected !== null, `${after.enabled} enabled, selected ${after.selected}`);
    await shot(cdp, m, 'after');
    // A fresh page must say the same.
    const fresh = await openPage(m);
    const reloaded = await fresh.page.snapshot();
    check('a fresh page says what the updated one says', reloaded.enabled === after.enabled && waitingIn(reloaded.summary) === waitingIn(after.summary), `${reloaded.summary} / ${after.summary}`);
    await fresh.cdp.close();
    // Terminal: the page stops asking quickly.
    const told = await page.wait('the "installed" notice', `document.querySelector('dialog[open] h2')?.textContent === 'Build tools installed'`, 10000).then(() => true, () => false);
    check('with every tool ready the closing window says the build tools were installed', told, (await page.snapshot()).dialog);
    const quietFrom = (await page.snapshot()).now;
    await sleep(9000);
    const quiet = await page.snapshot();
    const later = quiet.toolsFetches.filter((at) => at > quietFrom);
    check('after the terminal state the page does not keep polling fast', later.length <= 1, `${later.length} requests in the 9 s after the install settled (the slow cadence is ${SLOW_MS} ms)`);
  },

  // The Windows case (NEW_1148C `four`): the Companion replaces an installation by
  // itself at start, with nobody pressing Install, while the page it opened is
  // already showing "Other pipelines (n need setup)". The installed program is
  // removed while the Companion is stopped, which is the same repair-and-replace
  // path (managedtools advance: repairReason, installVerified, activateWhenIdle),
  // and the release list answers slowly, as GitHub does, so the page's first read
  // comes while the Companion is still asking what to install. The status then
  // says "ready" and names a repair, which is no phase the page polled fast for.
  async repairstart(m) {
    await start(m);
    let ui = await openPage(m);
    m.ui = ui;
    // 1. an ordinary install first, so there is an installation to lose.
    await installWindowShown(ui.page);
    await ui.page.press('dialog[open] .modal-actions button.primary');
    await ui.page.wait('both tools installed', `(window.AUCOM.toolsStatus()?.tools || []).filter((t) => t.id !== 'companion').every((t) => t.phase === 'ready')`, 40000);
    const good = await serverTruth(m);
    const victim = good.programs['ericw-tools'] && Object.values(good.programs['ericw-tools'])[0];
    if (!victim) throw new Error('the Companion names no installed program to remove');
    await ui.cdp.close();
    m.ui = null;
    await stopServer(m);
    // 2. the program is gone; the next start finds it out and replaces it.
    rmSync(victim);
    await feedControl(m, '/control/delay-list?ms=4000');
    m.token = null;
    current.second_process = await startServer(m);
    const startedAt = Date.now();
    ui = await openPage(m);
    m.ui = ui;
    const { page, cdp } = ui;
    const opened = await page.snapshot();
    const openedTruth = await serverTruth(m);
    const pageOpenedAfter = Date.now() - startedAt;
    check('the page opened while the program was being replaced: its first list says some pipelines wait',
      opened.enabled < good.ready && waitingIn(opened.summary) > good.waiting,
      `page ${opened.enabled} ready / ${opened.summary}; the Companion said ${openedTruth.ready} ready ${pageOpenedAfter} ms after the start (repairs: ${JSON.stringify(openedTruth.repairs)}); before it, ${good.ready} ready`);
    await shot(cdp, m, 'opened');
    await page.eval(`(() => { const label = document.getElementById('build-label'); label.value = 'typed while it replaced'; label.dispatchEvent(new Event('input', { bubbles: true })); })()`);
    // 3. nobody touches the page; the Companion finishes by itself.
    const { serverReadyAt, pageUpdatedAt } = await sampleUntil(m, page, 'repair', (truth, shown) => truth.allReady && agrees(shown, truth) && truth.ready === good.ready, 90000);
    current.measured = { opened_after_start_ms: pageOpenedAfter, ready_after_open_ms: serverReadyAt, page_updated_after_open_ms: pageUpdatedAt, bound_ms: UPDATE_BOUND_MS };
    check('the Companion replaced the program by itself', serverReadyAt !== null, `${serverReadyAt} ms after the page opened`);
    check('the page\'s list changed by itself, to what the Companion says', pageUpdatedAt !== null, `${pageUpdatedAt} ms after the page opened`);
    check(`the page followed within ${UPDATE_BOUND_MS} ms of the replacement being ready`, pageUpdatedAt !== null && serverReadyAt !== null && pageUpdatedAt - serverReadyAt <= UPDATE_BOUND_MS,
      `ready at ${serverReadyAt} ms, page updated at ${pageUpdatedAt} ms`);
    const after = await page.snapshot();
    check('the page is still the same document: no reload, no new navigation', after.marker === opened.marker && after.marker !== null && after.navigations === 1 && after.timeOrigin === opened.timeOrigin,
      `marker kept ${after.marker === opened.marker}, navigations ${after.navigations}`);
    check('what the person typed survived', after.label === 'typed while it replaced', JSON.stringify(after.label));
    await shot(cdp, m, 'after');
  },

  // Readiness that changes with no tool changing: the programs on disk are the
  // installed ones, but the bindings carry no answers from them (the state an
  // older build leaves, or a restore), so at the next start the Companion asks
  // every program what it is (RefreshCompatibility, "Checking build tools…",
  // internal/web/compat.go). Each answer is slow, as a first launch is on
  // Windows. The page opens while that runs, shows what the Companion says then,
  // and the answers arrive later. No tool's phase or version is different at any
  // time, so nothing a tool's row says tells the page to look again.
  async slowcheck(m) {
    await start(m);
    let ui = await openPage(m);
    m.ui = ui;
    await installWindowShown(ui.page);
    await ui.page.press('dialog[open] .modal-actions button.primary');
    await ui.page.wait('both tools installed', `(window.AUCOM.toolsStatus()?.tools || []).filter((t) => t.id !== 'companion').every((t) => t.phase === 'ready')`, 40000);
    const good = await serverTruth(m);
    await ui.cdp.close();
    m.ui = null;
    await stopServer(m);
    const bindingsPath = join(m.configDir, 'bindings.json');
    const bindings = JSON.parse(readFileSync(bindingsPath, 'utf8'));
    let dropped = 0;
    for (const entry of bindings.bindings) { if (entry.compatibility) { dropped += Object.keys(entry.compatibility).length; delete entry.compatibility; } }
    writeFileSync(bindingsPath, JSON.stringify(bindings, null, 2));
    current.phases.facts_dropped = dropped;
    writeFileSync(join(m.tools, 'FIXTURE_DELAY_MS'), '700\n');
    m.token = null;
    current.second_process = await startServer(m);
    ui = await openPage(m);
    m.ui = ui;
    const { page, cdp } = ui;
    const opened = await page.snapshot();
    const openedTruth = await serverTruth(m);
    check('the page opened while the Companion was still asking the programs what they are: some pipelines wait and the tools are unchanged',
      opened.enabled < good.ready && openedTruth.allReady, `page ${opened.enabled} ready / ${opened.summary}; Companion ${openedTruth.ready} ready; phases ${JSON.stringify(openedTruth.phases)}`);
    await shot(cdp, m, 'opened');
    const { serverReadyAt: answeredAt, pageUpdatedAt } = await sampleUntil(m, page, 'check', (truth, shown) => truth.ready === good.ready && agrees(shown, truth), 90000,
      (truth) => truth.ready === good.ready && truth.checks === 0);
    current.measured = { companion_answered_after_open_ms: answeredAt, page_updated_after_open_ms: pageUpdatedAt, bound_ms: UPDATE_BOUND_MS };
    check('the Companion finished asking every program by itself', answeredAt !== null, `${answeredAt} ms after the page opened`);
    check('the page\'s list changed by itself, to what the Companion says', pageUpdatedAt !== null, `${pageUpdatedAt} ms after the page opened`);
    check(`the page followed within ${UPDATE_BOUND_MS} ms of the Companion's answer`, pageUpdatedAt !== null && answeredAt !== null && pageUpdatedAt - answeredAt <= UPDATE_BOUND_MS,
      `answered at ${answeredAt} ms, page updated at ${pageUpdatedAt} ms`);
    const after = await page.snapshot();
    check('the page is still the same document: no reload, no new navigation', after.marker === opened.marker && after.marker !== null && after.navigations === 1 && after.timeOrigin === opened.timeOrigin,
      `marker kept ${after.marker === opened.marker}, navigations ${after.navigations}`);
    await shot(cdp, m, 'after');
  },

  // The release of Q3Map2 is bad (its programs fail the version check), EricW's is
  // good. The page shows what EricW makes possible by itself, says Q3Map2 failed, and
  // stops asking quickly.
  async partial(m) {
    // The feed's built-in releases are replaced before the Companion first asks.
    await feedControl(m, '/control/withdraw?tool=q3map2');
    await feedControl(m, '/control/publish?tool=q3map2&version=2.5.17n-ap.3040&prints=2.5.17n-ap.3039');
    await start(m);
    const ui = await openPage(m);
    m.ui = ui;
    const { page, cdp } = ui;
    await installWindowShown(page);
    const before = await page.snapshot();
    await page.press('dialog[open] .modal-actions button.primary');
    const first = await sampleUntil(m, page, 'first', (truth, shown) => truth.phases.q3map2 === 'failed' && truth.phases['ericw-tools'] === 'ready' && agrees(shown, truth) && truth.ready > 0, 40000,
      (truth) => truth.phases.q3map2 === 'failed' && truth.phases['ericw-tools'] === 'ready' && truth.checks === 0);
    check('the Companion installed EricW and recorded Q3Map2 as failed', first.serverReadyAt !== null, `${first.serverReadyAt} ms after the press`);
    check('the page\'s list changed by itself to what the good tool makes possible (EricW)', first.pageUpdatedAt !== null && first.pageUpdatedAt - first.serverReadyAt <= UPDATE_BOUND_MS,
      `Companion at ${first.serverReadyAt} ms, page at ${first.pageUpdatedAt} ms`);
    const failed = await page.snapshot();
    check('the failure is said on the page, with Retry', failed.phases.q3map2 === 'failed' && failed.retryShown && /Setting up build tools/.test(failed.setupCard?.title || ''), JSON.stringify({ phases: failed.phases, retry: failed.retryShown, card: failed.setupCard }));
    // The page tells what happened in a window of its own first; that is the person's to close.
    await page.wait('the notice that ends the install', `Boolean(document.querySelector('dialog[open] h2'))`, 10000).catch(() => null);
    // What the window that ends an install with one failed tool says (NEW_1378, AUCOM #68).
    const closing = await page.eval(`(() => { const d = document.querySelector('dialog[open]'); return d ? { title: d.querySelector('h2')?.textContent ?? '', text: [...d.querySelectorAll('p')].map((p) => p.textContent).join('\\n') } : null; })()`);
    current.phases.closing_window = closing;
    check('the closing window does not say the build tools were installed', closing !== null && closing.title === 'Some build tools were not installed' && !/The build tools were installed/.test(closing.text), JSON.stringify(closing));
    check('it names what was installed, what was not, and where Retry is', /^Installed: .*EricW/m.test(closing?.text || '') && /^Not installed: .*q3map2/im.test(closing?.text || '') && /open Activity and press Retry/.test(closing?.text || ''), closing?.text || '');
    await shot(cdp, m, 'closing-window');
    if (await page.eval(`Boolean(document.querySelector('dialog[open]'))`)) await page.press('dialog[open] .modal-actions button.primary');
    await page.press('#activity-open');
    await page.wait('the Activity list', `!document.getElementById('activity').hidden`, 5000);
    await shot(cdp, m, 'failed');
    // Terminal: a failure is not polled for quickly, for ever.
    const quietFrom = (await page.snapshot()).now;
    await sleep(8000);
    const quiet = await page.snapshot();
    const during = quiet.toolsFetches.filter((at) => at > quietFrom);
    check('after the failure the page does not keep polling fast', during.length <= 1, `${during.length} requests in 8 s (fast is every ${FAST_MS} ms)`);
    const after = await page.snapshot();
    check('the same document the whole time', after.marker === before.marker && after.navigations === 1, `marker kept ${after.marker === before.marker}, navigations ${after.navigations}`);
  },

  // A download fails, as one does on a bad link: the page says so, stops asking
  // quickly, and Retry — pressed when the link is back — completes the install on the
  // same page, which follows by itself.
  async failed(m) {
    await start(m);
    const ui = await openPage(m);
    m.ui = ui;
    const { page, cdp } = ui;
    await installWindowShown(page);
    // The Companion has asked what to install by now; the download is what fails.
    await page.wait('the Companion to have read the releases', `(window.AUCOM.toolsStatus()?.tools || []).filter((t) => t.id !== 'companion').every((t) => t.check?.last_success)`, 20000);
    const before = await page.snapshot();
    await feedControl(m, '/control/fail?on=1');
    await page.press('dialog[open] .modal-actions button.primary');
    await page.wait('both tools to have failed', `(window.AUCOM.toolsStatus()?.tools || []).filter((t) => t.id !== 'companion').every((t) => t.phase === 'failed')`, 60000);
    await sleep(1500);
    const claimed = (await page.snapshot()).dialog;
    check('with every tool failed no window says the build tools were installed', claimed !== 'Build tools installed' && claimed !== 'Some build tools were not installed', JSON.stringify(claimed));
    if (await page.eval(`Boolean(document.querySelector('dialog[open]'))`)) await page.press('dialog[open] .modal-actions button.primary');
    const failed = await page.snapshot();
    const failedTruth = await serverTruth(m);
    check('the failure is said on the page, with Retry, and nothing is claimed ready', failed.retryShown && failedTruth.ready === 0 && failed.enabled === 0 && Object.values(failed.phases).every((p) => p === 'failed'),
      JSON.stringify({ retry: failed.retryShown, phases: failed.phases, ready: failed.enabled }));
    await page.press('#activity-open');
    await page.wait('the Activity list', `!document.getElementById('activity').hidden`, 5000);
    await shot(cdp, m, 'failed');
    // Terminal: a failure is not polled for quickly, for ever.
    const quietFrom = (await page.snapshot()).now;
    await sleep(8000);
    const quiet = await page.snapshot();
    const during = quiet.toolsFetches.filter((at) => at > quietFrom);
    check('after the failure the page does not keep polling fast', during.length <= 1, `${during.length} requests in 8 s (fast is every ${FAST_MS} ms)`);
    // The link is back; Retry, on the same page.
    await feedControl(m, '/control/fail?on=0');
    await page.eval(`(() => { const label = document.getElementById('build-label'); label.value = 'typed during the retry'; label.dispatchEvent(new Event('input', { bubbles: true })); })()`);
    await page.press('#tools-setup-retry');
    const retried = await sampleUntil(m, page, 'retry', (truth, shown) => truth.allReady && agrees(shown, truth) && truth.ready > 0, 40000);
    current.measured = { retry_server_ready_ms: retried.serverReadyAt, retry_page_updated_ms: retried.pageUpdatedAt, bound_ms: UPDATE_BOUND_MS };
    check('Retry installed both tools', retried.serverReadyAt !== null, `${retried.serverReadyAt} ms after the press`);
    check('the page followed Retry by itself', retried.pageUpdatedAt !== null && retried.pageUpdatedAt - retried.serverReadyAt <= UPDATE_BOUND_MS, `Companion at ${retried.serverReadyAt} ms, page at ${retried.pageUpdatedAt} ms`);
    const after = await page.snapshot();
    check('the same document the whole time, and what was typed survived', after.marker === before.marker && after.navigations === 1 && after.label === 'typed during the retry',
      `marker kept ${after.marker === before.marker}, navigations ${after.navigations}, label ${JSON.stringify(after.label)}`);
  },

  // Cancel in the install window: nothing downloads, nothing polls quickly, the page
  // offers the install beside the choice it blocks, and pressing that installs — on the
  // same page, which then follows by itself.
  async declined(m) {
    await start(m);
    const ui = await openPage(m);
    m.ui = ui;
    const { page, cdp } = ui;
    await installWindowShown(page);
    await page.press('dialog[open] .modal-actions button:not(.primary)');
    await page.wait('the window to close', `!document.querySelector('dialog[open]')`, 5000);
    const quietFrom = (await page.snapshot()).now;
    await sleep(8000);
    const declined = await page.snapshot();
    const truth = await serverTruth(m);
    check('nothing was installed or started', truth.awaiting.length === 2 && Object.values(truth.phases).every((phase) => phase !== 'ready' && phase !== 'downloading'), JSON.stringify(truth.phases));
    check('the list still says what it said', declined.enabled === 0 && waitingIn(declined.summary) > 0, declined.summary);
    const during = declined.toolsFetches.filter((at) => at > quietFrom);
    check('a declined install is not polled for quickly', during.length <= 1, `${during.length} requests in 8 s`);
    const offer = await page.eval(`Boolean(document.querySelector('#build-pipeline-note button'))`);
    check('the install is offered again beside the choice it blocks', offer);
    await shot(cdp, m, 'declined');
    await page.press('#build-pipeline-note button');
    await installWindowShown(page);
    await feedControl(m, '/control/hold');
    await page.press('dialog[open] .modal-actions button.primary');
    await page.wait('the download to start', `(window.AUCOM.toolsStatus()?.tools || []).some((t) => t.phase === 'downloading')`, 20000);
    await sleep(1500);
    await feedControl(m, '/control/release');
    const { serverReadyAt, pageUpdatedAt } = await sampleUntil(m, page, 'later', (t, shown) => t.allReady && agrees(shown, t) && t.ready > 0, 30000);
    current.measured = { release_to_server_ready_ms: serverReadyAt, release_to_page_updated_ms: pageUpdatedAt, bound_ms: UPDATE_BOUND_MS };
    check('the install pressed later on the same page completed', serverReadyAt !== null, `${serverReadyAt} ms after the release`);
    check('and the page followed by itself', pageUpdatedAt !== null && pageUpdatedAt - serverReadyAt <= UPDATE_BOUND_MS, `Companion at ${serverReadyAt} ms, page at ${pageUpdatedAt} ms`);
    const after = await page.snapshot();
    check('the same document the whole time', after.marker === declined.marker && after.navigations === 1, `marker kept ${after.marker === declined.marker}, navigations ${after.navigations}`);
  },

  // The install is asked for again while it runs, over the Companion's own API, as a
  // second window or a script would: one download per archive, one installation.
  async repeat(m) {
    await start(m);
    const ui = await openPage(m);
    m.ui = ui;
    const { page } = ui;
    const before = await holdAnInstall(m, ui);
    const again = await api(m, '/api/v1/tools/install', { method: 'POST', body: { tools: BUILD_TOOLS } });
    const third = await api(m, '/api/v1/tools/install', { method: 'POST', body: { tools: BUILD_TOOLS } });
    check('asking again while it runs is answered, not refused', again.status === 200 && third.status === 200, `${again.status}, ${third.status}`);
    await sleep(2500);
    const held = await page.snapshot();
    check('the page still shows one install running', /Setting up build tools/.test(held.setupCard?.title || '') && waitingIn(held.summary) === waitingIn(before.summary), `${held.setupCard?.title}; ${held.summary}`);
    await feedControl(m, '/control/release');
    const { serverReadyAt, pageUpdatedAt } = await sampleUntil(m, page, 'repeat', (truth, shown) => truth.allReady && agrees(shown, truth) && truth.ready > 0, 30000);
    check('the install completed and the page followed within the bound', serverReadyAt !== null && pageUpdatedAt !== null && pageUpdatedAt - serverReadyAt <= UPDATE_BOUND_MS, `Companion at ${serverReadyAt} ms, page at ${pageUpdatedAt} ms`);
    const log = readFileSync(m.logPath, 'utf8');
    const installs = (log.match(/managed tools: (ericw-tools|q3map2) installed/g) || []);
    check('each tool was installed once', installs.length === 2, installs.join(' | '));
    const after = await page.snapshot();
    check('the same document the whole time', after.marker === held.marker && after.navigations === 1, `marker kept ${after.marker === held.marker}, navigations ${after.navigations}`);
  },

  // The person leaves Build & Run while the install runs and comes back after it ended:
  // the page is right when they return, and what they typed is still there.
  async away(m) {
    await start(m);
    const ui = await openPage(m);
    m.ui = ui;
    const { page } = ui;
    const before = await holdAnInstall(m, ui);
    await page.eval(`(() => { const label = document.getElementById('build-label'); label.value = 'typed before leaving'; label.dispatchEvent(new Event('input', { bubbles: true })); })()`);
    await page.eval(`window.location.hash = '#profiles'`);
    await page.wait('Profiles to be shown', `!document.getElementById('area-profiles').hidden && document.getElementById('area-play').hidden`, 5000);
    await sleep(1500);
    await feedControl(m, '/control/release');
    // Not on Build & Run: measure the Companion, then go back and measure the page.
    const settled = await sampleUntil(m, page, 'away', () => false, 6000, (truth) => truth.allReady);
    check('the Companion finished the install while the person was on Profiles', settled.serverReadyAt !== null, `${settled.serverReadyAt} ms after the release`);
    await sleep(3000);
    const offered = await page.eval(`[...document.querySelectorAll('#area-profiles button')].filter((b) => b.textContent.trim() === 'Install' && b.offsetParent !== null).length`);
    check('Profiles does not still offer to install what is installed', offered === 0, `${offered} Install buttons`);
    const back = Date.now();
    await page.eval(`window.location.hash = '#play/local'`);
    const truth = await serverTruth(m);
    let shown = null;
    for (let tries = 0; tries < 100; tries += 1) { shown = await page.snapshot(); if (agrees(shown, truth)) break; await sleep(100); }
    current.measured = { back_to_page_right_ms: Date.now() - back, bound_ms: UPDATE_BOUND_MS };
    check('back on Build & Run the list says what the Companion says', agrees(shown, truth) && shown.enabled > 0, `${shown.enabled} ready / ${shown.summary}; Companion ${truth.ready} ready`);
    check('what was typed before leaving is still there', shown.label === 'typed before leaving', JSON.stringify(shown.label));
    check('the same document the whole time', shown.marker === before.marker && shown.navigations === 1, `marker kept ${shown.marker === before.marker}, navigations ${shown.navigations}`);
  },
};

// ---- main -------------------------------------------------------------------------------------

const binaries = ensureBinaries();
const kinds = Object.keys(scenarios).filter((kind) => !options.only.length || options.only.includes(kind));
for (const kind of kinds) {
  let m = null;
  try {
    m = await begin(kind, binaries);
    await scenarios[kind](m);
  } catch (error) {
    check('the scenario ran to its end', false, String(error?.stack || error).split('\n').slice(0, 4).join(' | '));
    try { current.page_at_failure = m?.ui ? JSON.stringify(await m.ui.page.snapshot()) : null; } catch { /* the page is gone */ }
    if (current.page_at_failure) process.stdout.write(`     page: ${sanitize(current.page_at_failure)}\n`);
  } finally {
    try { await m?.ui?.cdp?.close(); } catch { /* already gone */ }
    if (m) {
      current.server_stop = await stopServer(m);
      current.feed_stop = await stopFeed(m);
      try { current.serve_log_tail = sanitize(readFileSync(m.logPath, 'utf8')).split('\n').slice(-40); } catch { /* none */ }
      if (!options.keepWork) rmSync(m.root, { recursive: true, force: true });
    }
  }
}
evidence.finished_at = new Date().toISOString();
evidence.totals = {
  scenarios: evidence.scenarios.length,
  checks: evidence.scenarios.reduce((sum, s) => sum + s.checks.length, 0),
  failed: evidence.failures.length,
};
writeFileSync(join(options.out, 'evidence.json'), JSON.stringify(evidence, null, 2) + '\n');
process.stdout.write(`\n${evidence.totals.checks} checks in ${evidence.totals.scenarios} scenarios, ${evidence.totals.failed} failed — ${join(options.out, 'evidence.json')}\n`);
process.exit(evidence.failures.length ? 1 : 0);
