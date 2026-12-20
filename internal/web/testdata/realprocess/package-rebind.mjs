#!/usr/bin/env node
// The Package / install page after an engine re-bind, in a REAL `companion
// serve` process and a REAL browser (NEW_1298, AUCOM #53).
//
// What this is, and what it is not
// --------------------------------
// internal/web/rebind_test.go and testdata/q3package.check.mjs prove the same
// thing in-process: a handler, and a page with a stubbed fetch. Neither starts
// the shipped binary, neither lets the browser deliver a `visibilitychange`,
// and neither can tell an HTTP answer from a page that drew it. This lane
// does. It is NOT part of `go test ./...`: it builds two native binaries,
// starts a server, and drives Chrome through AUT's `scripts/aup/lib/cdp.mjs`,
// so it is run on purpose, through Fleet, on the host whose browser and kernel
// it is evidence for:
//
//   python3 ../auto-pigeon-tools/scripts/fleet.py test --task <task> \
//     --run-dir $MAPPER_ROOT/LLM/runs/auto-pigeon-tools/managed-tests \
//     --exact-machine-reason "native browser and real-process witness" \
//     --in-place -- node internal/web/testdata/realprocess/package-rebind.mjs \
//     --out $MAPPER_ROOT/LLM/runs/auto-pigeon/<task>
//
// Nothing in it is a second implementation of anything the product does:
//
//   build      `companion build run` on the shipped Q3 pipeline, with the Q3Map2
//              stand-in the CLI tests already use (internal/cli/q3fixture_test.go:
//              the cli test binary, run through a link named `q3map2`);
//   package    the page's own "Create the package" button;
//   rebind     `companion engine bind …` in another OS process, which is what an
//              operator in a terminal does while the page stays open;
//   return     a second browser tab is opened and the first one activated again,
//              so Chrome itself raises `visibilitychange` (a script calling
//              dispatchEvent would prove nothing about the handler's gate);
//   narrow     `Emulation.setDeviceMetricsOverride` at 390 CSS px, because
//              headless Chrome's smallest window is 500 (NEW_1012).
//
// No proprietary data: the two "game folders" hold a placeholder text file, the
// textures are one-line stand-ins, and the engine is the Companion's own
// fixture engine profile. No real Quake III is started.
//
// Evidence goes under --out and nothing is written elsewhere. Paths that name
// the task's own scratch tree are replaced by <work> in everything saved.

import { spawn, spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import {
  closeSync, cpSync, existsSync, mkdirSync, openSync, readdirSync, readFileSync, readlinkSync, rmSync,
  statSync, symlinkSync, writeFileSync,
} from 'node:fs';
import { createServer } from 'node:net';
import { dirname, join, relative, resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const HERE = dirname(fileURLToPath(import.meta.url));
const REPO = resolve(HERE, '../../../..');
const sleep = (ms) => new Promise((done) => setTimeout(done, ms));

// ---- arguments --------------------------------------------------------------------------------

function parseArguments(argv) {
  const options = { out: '', chrome: 'google-chrome', only: [], rebuild: false, keepWork: false };
  for (let at = 0; at < argv.length; at += 1) {
    const flag = argv[at];
    if (flag === '--rebuild') options.rebuild = true;
    else if (flag === '--keep-work') options.keepWork = true;
    else if (flag === '--out') options.out = resolve(argv[++at]);
    else if (flag === '--chrome') options.chrome = argv[++at];
    else if (flag === '--only') options.only = argv[++at].split(',');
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

const evidence = { schema: 'aucom.package-rebind-lane/1', started_at: new Date().toISOString(), scenarios: [], failures: [] };

// sanitize removes this task's scratch paths from anything saved.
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

// ---- the two native binaries ------------------------------------------------------------------

function ensureBinaries() {
  const companion = join(BIN, 'companion');
  const fixture = join(BIN, 'cli.test');
  const built = [];
  if (options.rebuild || !existsSync(companion)) {
    const result = run('go', ['build', '-o', companion, './cmd/companion'], { cwd: REPO });
    if (result.code !== 0) throw new Error(`go build failed: ${result.stderr}`);
    built.push('companion');
  }
  if (options.rebuild || !existsSync(fixture)) {
    const result = run('go', ['test', '-c', '-o', fixture, './internal/cli'], { cwd: REPO });
    if (result.code !== 0) throw new Error(`go test -c ./internal/cli failed: ${result.stderr}`);
    built.push('cli.test');
  }
  const dirty = run('git', ['status', '--short'], { cwd: REPO }).stdout.trim();
  evidence.native = {
    host: run('hostname').stdout.trim(), uname: run('uname', ['-srvm']).stdout.trim(), arch: process.arch, platform: process.platform,
    go: run('go', ['version']).stdout.trim(), node: process.version, chrome: run(options.chrome, ['--version']).stdout.trim(),
    repo_head: run('git', ['rev-parse', 'HEAD'], { cwd: REPO }).stdout.trim(), repo_dirty_paths: dirty ? dirty.split('\n').length : 0,
    companion_sha256: sha256(companion), fixture_sha256: sha256(fixture), built_this_run: built,
    companion_file: run('file', ['-b', companion]).stdout.trim(),
  };
  return { companion, fixture };
}

// ---- one task-owned machine -------------------------------------------------------------------

const FIXTURE_ENGINE = 'aucom.fixture.q3-engine';
const Q3MAP2 = 'auto-pigeon.q3map2.auto-pigeon-build';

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

// listing is every file under a folder with its digest, for "nothing was added".
function listing(root) {
  const rows = {};
  const walk = (dir) => {
    for (const entry of readdirSync(dir, { withFileTypes: true })) {
      const path = join(dir, entry.name);
      if (entry.isDirectory()) walk(path);
      else rows[relative(root, path)] = sha256(path);
    }
  };
  if (existsSync(root)) walk(root);
  return rows;
}

function changedFiles(before, after) {
  const paths = new Set([...Object.keys(before), ...Object.keys(after)]);
  return [...paths].filter((path) => before[path] !== after[path]);
}

// The syntheticQ3Map of internal/cli/q3_acceptance_test.go: two rooms and a
// patch under shader names in a namespace that is ours.
function syntheticMap() {
  const source = readFileSync(join(REPO, 'internal/cli/q3_acceptance_test.go'), 'utf8');
  const marker = 'const syntheticQ3Map = `';
  const start = source.indexOf(marker);
  if (start < 0) throw new Error('syntheticQ3Map is not where the lane expects it');
  const body = source.slice(start + marker.length);
  return body.slice(0, body.indexOf('`'));
}

function makeMachine(name, binaries) {
  const root = join(WORK, name);
  rmSync(root, { recursive: true, force: true });
  const m = {
    name, root, binaries,
    home: join(root, 'home'), cwd: join(root, 'cwd'), tmp: join(root, 'tmp'), tools: join(root, 'tools'),
    gameA: join(root, 'gameA'), gameB: join(root, 'game B with a space'), content: join(root, 'content'),
    engineContent: join(root, 'engine-content'), map: join(root, 'aucomdm1.map'),
  };
  const dirs = [
    m.cwd, m.tmp, m.tools, join(m.home, 'cfg'), join(m.home, 'data'), join(m.home, 'cache'), join(m.home, 'state'),
    join(m.gameA, 'baseq3'), join(m.gameB, 'baseq3'), join(m.content, 'baseq3/textures/aucom'), join(m.content, 'baseq3/scripts'),
    m.engineContent,
  ];
  for (const dir of dirs) mkdirSync(dir, { recursive: true });
  writeFileSync(join(m.gameA, 'baseq3', 'aucom-test-placeholder.txt'), 'stands in for the tester\'s own copy of Quake III (A)\n');
  writeFileSync(join(m.gameB, 'baseq3', 'aucom-test-placeholder.txt'), 'stands in for the tester\'s own copy of Quake III (B)\n');
  for (const texture of ['wall.tga', 'floor.tga']) {
    writeFileSync(join(m.content, 'baseq3/textures/aucom', texture), 'stands in for the author\'s own texture; no id Software content here\n');
  }
  writeFileSync(join(m.content, 'baseq3/scripts/aucom.shader'),
    'textures/aucom/wall\n{\n\tqer_editorimage textures/aucom/wall.tga\n\t{\n\t\tmap textures/aucom/wall.tga\n\t}\n}\n');
  writeFileSync(m.map, syntheticMap());
  symlinkSync(binaries.fixture, join(m.tools, 'q3map2'));
  // The fixture engine profile sits in the profiles folder, as the CLI acceptance puts it.
  m.configDir = join(m.home, 'cfg', 'auto-pigeon-companion');
  mkdirSync(join(m.configDir, 'profiles'), { recursive: true });
  cpSync(join(REPO, 'internal/enginefixture/fixture-q3.engine.json'), join(m.configDir, 'profiles', 'fixture-q3.engine.json'));
  m.env = {
    PATH: process.env.PATH, LANG: 'C.UTF-8', HOME: m.home, TMPDIR: m.tmp,
    XDG_CONFIG_HOME: join(m.home, 'cfg'), XDG_DATA_HOME: join(m.home, 'data'),
    XDG_CACHE_HOME: join(m.home, 'cache'), XDG_STATE_HOME: join(m.home, 'state'),
  };
  return m;
}

// cli runs the shipped binary as the operator's terminal would: its own process,
// the machine's home, an explicit subcommand — never the bare binary.
function cli(m, args) {
  return run(m.binaries.companion, args, { cwd: m.cwd, env: m.env });
}

async function startServer(m) {
  m.port = await freePort();
  m.url = `http://127.0.0.1:${m.port}`;
  m.logPath = join(m.root, 'serve.log');
  const log = openSync(m.logPath, 'w');
  m.server = spawn(m.binaries.companion, ['serve', '--port', String(m.port), '--managed-tools', 'off', '--stay-running'],
    { cwd: m.cwd, env: m.env, stdio: ['ignore', log, log], detached: true });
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

// bindTool is the Profiles page's own call: the same route, the same digest it read.
async function bindTool(m) {
  const profile = await api(m, `/api/v1/profiles/${Q3MAP2}`);
  const bound = await api(m, `/api/v1/profiles/${Q3MAP2}/bind`, { method: 'POST', body: {
    executables: { q3map2: join(m.tools, 'q3map2') },
    roots: { game_root: m.content, content_root: m.content }, approve: true, digest: profile.body.digest } });
  if (bound.status !== 200) throw new Error(`binding Q3Map2 = ${bound.status}: ${bound.text.slice(0, 300)}`);
}

function bindEngine(m, gameRoot, program = m.binaries.fixture) {
  return cli(m, ['engine', 'bind', FIXTURE_ENGINE, '--engine', program, '--game-root', gameRoot,
    '--content-root', m.engineContent, '--approve']);
}

function buildMap(m) {
  const result = cli(m, ['build', 'run', '--json', '--pipeline', 'auto-pigeon.q3.normal', '--input', `source_map=${m.map}`,
    '--label', `NEW_1298 ${m.name}`]);
  if (result.code !== 0) throw new Error(`build run exit ${result.code}: ${sanitize(result.stderr || result.stdout).slice(0, 600)}`);
  const manifest = JSON.parse(result.stdout.slice(result.stdout.indexOf('{')));
  if (manifest.state !== 'succeeded' || manifest.engine_family !== 'quake3') {
    throw new Error(`the build is ${manifest.state} (${manifest.engine_family}): ${manifest.error}`);
  }
  return manifest.build_id;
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
  // browser what is at that point: a control another element covers is NOT pressed,
  // which at 390 px is the question being asked.
  async press(selector) {
    const hit = await this.eval(`(() => {
      const node = document.querySelector(${JSON.stringify(selector)});
      if (!node) return { error: 'no such element' };
      node.scrollIntoView({ block: 'center', inline: 'nearest' });
      const r = node.getBoundingClientRect();
      const x = Math.round(r.left + r.width / 2), y = Math.round(r.top + r.height / 2);
      const top = document.elementFromPoint(x, y);
      return { x, y, disabled: Boolean(node.disabled), reachable: Boolean(top && (top === node || node.contains(top))),
        inside: r.left >= 0 && r.right <= window.innerWidth && r.top >= 0 && r.bottom <= window.innerHeight };
    })()`);
    if (hit.error) throw new Error(`${selector}: ${hit.error}`);
    if (hit.disabled) throw new Error(`${selector} is disabled`);
    if (!hit.reachable) throw new Error(`${selector} is covered by another element at (${hit.x}, ${hit.y})`);
    if (!hit.inside) throw new Error(`${selector} is not inside the viewport`);
    await sleep(60);
    await this.cdp.mouseMove(hit.x, hit.y);
    await this.cdp.mouseDown(hit.x, hit.y);
    await this.cdp.mouseUp(hit.x, hit.y);
    return hit;
  }

  // A native <select> has no popup to click in an automated browser, so its value
  // is set and the page is told, exactly as the browser tells it on a choice.
  setSelect(id, value) {
    return this.eval(`(() => { const s = document.getElementById(${JSON.stringify(id)}); s.value = ${JSON.stringify(value)};
      s.dispatchEvent(new Event('change', { bubbles: true })); return s.value; })()`);
  }
}

// geometry is what "usable at this width" means, measured rather than looked at:
// the viewport the page really has, whether the page scrolls sideways, whether any
// element of the panel pokes out of the viewport's edges, and where the install
// row's controls are.
async function geometry(page, wanted, phase) {
  const measured = await page.eval(`(() => {
    const root = document.documentElement;
    // The layout width is what is left of the viewport after a classic scrollbar, so that is what
    // content must fit in; innerWidth is the viewport the override set.
    const vw = root.clientWidth;
    const panel = document.getElementById('q3pkg-panel');
    const out = [];
    for (const node of panel.querySelectorAll('*')) {
      if (!node.checkVisibility?.()) continue;
      const r = node.getBoundingClientRect();
      if (r.width > 0 && (r.right > vw + 1 || r.left < -1)) out.push({ id: node.id || node.tagName.toLowerCase(), cls: String(node.className).slice(0, 40), left: Math.round(r.left), right: Math.round(r.right) });
    }
    const control = (id) => { const n = document.getElementById(id); if (!n || !n.checkVisibility?.()) return null;
      const r = n.getBoundingClientRect(); return { left: Math.round(r.left), right: Math.round(r.right), width: Math.round(r.width), height: Math.round(r.height) }; };
    return { innerWidth: window.innerWidth, innerHeight: window.innerHeight, clientWidth: root.clientWidth,
      scrollbar: window.innerWidth - root.clientWidth,
      visualViewportWidth: window.visualViewport ? window.visualViewport.width : null, devicePixelRatio: window.devicePixelRatio,
      scrollWidth: root.scrollWidth, bodyScrollWidth: document.body.scrollWidth,
      sidewaysScroll: Math.max(root.scrollWidth, document.body.scrollWidth) > root.clientWidth + 1,
      poking: out.slice(0, 8), pokingCount: out.length, panelWidth: Math.round(panel.getBoundingClientRect().width),
      install: control('q3pkg-install'), preview: control('q3pkg-install-preview'), engine: control('q3pkg-engine') };
  })()`);
  const ok = (name, good, detail) => check(`${phase}, ${wanted.label}: ${name}`, good, detail);
  ok(`the viewport really is ${wanted.width} CSS px wide`, measured.innerWidth === wanted.width
    && measured.scrollbar >= 0 && measured.scrollbar <= 20 && measured.clientWidth === wanted.width - measured.scrollbar
    && Math.round(measured.visualViewportWidth) === measured.clientWidth && measured.devicePixelRatio === 1,
  `innerWidth ${measured.innerWidth}, layout width ${measured.clientWidth} (scrollbar ${measured.scrollbar}), visualViewport ${measured.visualViewportWidth}, dpr ${measured.devicePixelRatio}`);
  ok('the install row is visible', Boolean(measured.install && measured.preview && measured.engine), JSON.stringify({ install: measured.install, preview: measured.preview }));
  ok('the install button sits inside the viewport width', Boolean(measured.install) && measured.install.left >= 0 && measured.install.right <= measured.clientWidth, JSON.stringify(measured.install));
  ok('the page does not scroll sideways', !measured.sidewaysScroll, `scrollWidth ${measured.scrollWidth}, body ${measured.bodyScrollWidth}, layout width ${measured.clientWidth}`);
  ok('no element of the package panel pokes out of the viewport', measured.pokingCount === 0, JSON.stringify(measured.poking));
  return measured;
}

// foregroundReturn is what a person does after changing the binding in a
// terminal: look at another window, come back to this one. A second tab is
// opened and left in front, so this page is truly hidden, and then this tab is
// brought back — Chrome raises the visibilitychange, and the page's own gate
// (`!document.hidden && the install step is visible`) decides.
async function foregroundReturn(page, state) {
  const me = page.cdp.targetId;
  await page.eval('window.__aucom1298.events.length = 0');
  if (!state.other) {
    const created = await page.cdp.send('Target.createTarget', { url: 'about:blank' });
    state.other = created.targetId;
  } else {
    await page.cdp.send('Target.activateTarget', { targetId: state.other });
  }
  await page.wait('the page to be hidden', 'document.hidden === true', 8000);
  const whileAway = await page.eval('window.__aucom1298.events.slice()');
  await page.cdp.send('Target.activateTarget', { targetId: me });
  await page.wait('the page to be visible again', 'document.hidden === false', 8000);
  await sleep(200);
  return { while_away: whileAway, events: await page.eval('window.__aucom1298.events.slice()') };
}

// ---- one scenario -----------------------------------------------------------------------------

const VIEWPORTS = [
  { label: '390 CSS px', width: 390, height: 844 },
  { label: 'standard 1280 CSS px', width: 1280, height: 900 },
];

// Kinds: "rebind" (A → B), "stale" (B, but the page is never brought back), "control" (no rebind, A stays), "invalid" (a rebind the CLI
// refuses and then a program that is gone: A stays and nothing is written).
async function scenario(kind, viewport, binaries) {
  const name = `${kind}-${viewport.width}`;
  current = { name, kind, viewport: viewport.label, checks: [], phases: {} };
  evidence.scenarios.push(current);
  const m = makeMachine(name, binaries);
  const before = { A: listing(join(m.gameA, 'baseq3')), B: listing(join(m.gameB, 'baseq3')) };
  const untouched = (side) => changedFiles(before[side], listing(join(side === 'A' ? m.gameA : m.gameB, 'baseq3'))).length === 0;
  let cdp = null;
  let page = null;
  try {
    // --- a real process, a real build -----------------------------------------------------
    current.process = await startServer(m);
    check('the server is the pinned native binary', current.process.exe_is_pinned_binary && current.process.exe_sha256 === evidence.native.companion_sha256,
      `pid ${current.process.pid}, sha256 ${current.process.exe_sha256.slice(0, 12)}…, ${current.process.listening}`);
    await bindTool(m);
    const bound = bindEngine(m, m.gameA);
    check('the engine is bound to folder A through the CLI', bound.code === 0, bound.stderr || '');
    current.build_id = buildMap(m);
    check('a real build of the synthetic Q3 map succeeded through the shipped pipeline', Boolean(current.build_id), current.build_id);

    // --- a fresh browser, at the width under test ------------------------------------------
    cdp = await launch({ binary: options.chrome, width: viewport.width, height: viewport.height });
    current.browser = { fresh_profile_dir: Boolean(cdp.profileDir), profile_dir_leaf: String(cdp.profileDir).split('/').pop() };
    page = new Page(cdp);
    await cdp.send('Emulation.setDeviceMetricsOverride', { width: viewport.width, height: viewport.height, deviceScaleFactor: 1, mobile: false });
    await cdp.send('Page.addScriptToEvaluateOnNewDocument', { source: `window.__aucom1298 = { events: [] };
      window.addEventListener('focus', () => window.__aucom1298.events.push('focus'));
      document.addEventListener('visibilitychange', () => window.__aucom1298.events.push('visibilitychange:' + document.visibilityState));` });

    await cdp.navigate(`${m.url}/#builds`);
    await page.wait('Builds on this machine to list the build', 'Boolean(window.AUCOM) && Boolean(document.querySelector("#build-history button"))');
    await page.press('#build-history button');
    await page.wait('the Package panel', `document.getElementById('q3pkg-panel') && !document.getElementById('q3pkg-panel').hidden`);
    check('the Package page is shown for the real build, opened from Builds on this machine', true);

    // --- Package: the page's own answers and button --------------------------------------
    // The stand-in compiler's BSP names no shader the engine must read at run time, so the plan has
    // no content of the author's to ask about ("This build read no content of yours"); were there
    // a source, the page's own answer is given for it.
    await page.wait('the plan', `document.getElementById('q3pkg-plan-message').textContent.length > 0 && !/Reading what/.test(document.getElementById('q3pkg-plan-message').textContent)`);
    if (await page.eval(`Boolean(document.getElementById('q3pkg-basis-loose'))`)) await page.setSelect('q3pkg-basis-loose', 'own_work');
    await page.wait('the plan to be acceptable', `!document.getElementById('q3pkg-create').disabled`);
    await page.press('#q3pkg-create');
    await page.wait('the package to be written', `!document.getElementById('q3pkg-step-install').hidden`);
    const created = await page.text('q3pkg-created');
    check('a package was written for the build (archive, size and sha256 shown)', /\.pk3/.test(created) && /SHA-256/.test(created), created.slice(0, 160));
    await page.wait('the fixture engine to be listed', `Array.from(document.getElementById('q3pkg-engine').options).some(o => o.value === ${JSON.stringify(FIXTURE_ENGINE)})`);
    await page.setSelect('q3pkg-engine', FIXTURE_ENGINE);
    await page.setSelect('q3pkg-into', 'game_folder');
    const noteA = await page.text('q3pkg-engine-note');
    check('bound to A: the target hint names A', noteA.includes(m.gameA) && !noteA.includes(m.gameB), noteA);
    await page.press('#q3pkg-install-preview');
    await page.wait('the install preview', `document.getElementById('q3pkg-install-out').textContent.includes('Would be written')`);
    const previewA = await page.text('q3pkg-install-out');
    check('bound to A: the install destination names A', previewA.includes(join(m.gameA, 'baseq3')), previewA.slice(0, 240));
    current.phases.bound_a = await geometry(page, viewport, 'bound to A');
    await shot(cdp, m, 'bound-a');

    // --- the three cases -----------------------------------------------------------------
    const away = { other: null };
    if (kind === 'rebind') {
      const rebound = bindEngine(m, m.gameB);
      check('the engine is bound to folder B by another process, while the page stays open', rebound.code === 0, rebound.stderr || '');
      const stale = await page.text('q3pkg-engine-note');
      check('before the foreground return the page still shows A (nothing has told it)', stale.includes(m.gameA), stale);
      const returned = await foregroundReturn(page, away);
      current.phases.foreground = returned;
      check('Chrome raised a real visibilitychange, hidden then visible', returned.while_away.includes('visibilitychange:hidden')
        && returned.events.includes('visibilitychange:visible'), JSON.stringify(returned));
      await page.wait('the hint to name B', `document.getElementById('q3pkg-engine-note').textContent.includes(${JSON.stringify(m.gameB)})`, 10000);
      const noteB = await page.text('q3pkg-engine-note');
      check('rebound to B: the target hint names B and no longer A', noteB.includes(m.gameB) && !noteB.includes(m.gameA), noteB);
      await page.press('#q3pkg-install-preview');
      await page.wait('the install preview', `document.getElementById('q3pkg-install-out').textContent.includes(${JSON.stringify(m.gameB)})`);
      const previewB = await page.text('q3pkg-install-out');
      check('rebound to B: the install destination names B', previewB.includes(join(m.gameB, 'baseq3')) && !previewB.includes(m.gameA), previewB.slice(0, 240));
      current.phases.rebound_b = await geometry(page, viewport, 'rebound to B');
      await page.press('#q3pkg-install');
      await page.wait('Installed', `document.getElementById('q3pkg-install-message').textContent.trim() === 'Installed.'`);
      const written = await page.text('q3pkg-install-out');
      check('Install says it wrote into B, with one press (no "folder changed" stop)', written.includes(join(m.gameB, 'baseq3')) && written.includes('Written'), written.slice(0, 240));
      await shot(cdp, m, 'installed-b');
      const afterB = listing(join(m.gameB, 'baseq3'));
      const addedB = changedFiles(before.B, afterB);
      check('the package bytes landed under B (one new .pk3, nothing replaced)', addedB.length === 1 && addedB[0].endsWith('.pk3') && !(addedB[0] in before.B), JSON.stringify(addedB));
      const pk3 = join(m.gameB, 'baseq3', addedB[0] ?? '');
      current.package = { file: addedB[0], size: existsSync(pk3) ? statSync(pk3).size : 0, sha256: existsSync(pk3) ? sha256(pk3) : '' };
      const shown = await page.text('q3pkg-created');
      check('the installed bytes are the package the page showed', Boolean(current.package.sha256) && shown.includes(current.package.sha256), `sha256 ${current.package.sha256.slice(0, 16)}…`);
      check('A received no new file and nothing of A changed', untouched('A'));
      current.phases.installed_b = await geometry(page, viewport, 'installed in B');
    } else if (kind === 'stale') {
      // The page was never told (no foreground return): pressing Install reads the binding again
      // first, and stops with the new folder named rather than writing where the person last looked.
      const rebound = bindEngine(m, m.gameB);
      check('the engine is bound to folder B by another process, and the page is not brought back', rebound.code === 0, rebound.stderr || '');
      await page.press('#q3pkg-install');
      await page.wait('the stop', `/changed to/.test(document.getElementById('q3pkg-install-message').textContent)`, 10000);
      const stop = await page.text('q3pkg-install-message');
      check('Install stopped, named B, and said nothing was written', stop.includes(m.gameB) && /Nothing was written/.test(stop), stop);
      check('nothing was written into A or B by that press', untouched('A') && untouched('B'));
      const noteNow = await page.text('q3pkg-engine-note');
      check('the hint now names B', noteNow.includes(m.gameB) && !noteNow.includes(m.gameA), noteNow);
      await page.press('#q3pkg-install');
      await page.wait('Installed', `document.getElementById('q3pkg-install-message').textContent.trim() === 'Installed.'`);
      const addedB = changedFiles(before.B, listing(join(m.gameB, 'baseq3')));
      check('the second press installed into B only', addedB.length === 1 && addedB[0].endsWith('.pk3') && untouched('A'), JSON.stringify(addedB));
      current.phases.installed_b = await geometry(page, viewport, 'installed in B after the stop');
    } else if (kind === 'control') {
      const returned = await foregroundReturn(page, away);
      current.phases.foreground = returned;
      check('Chrome raised a real visibilitychange, hidden then visible', returned.while_away.includes('visibilitychange:hidden')
        && returned.events.includes('visibilitychange:visible'), JSON.stringify(returned));
      await sleep(400);
      const noteBack = await page.text('q3pkg-engine-note');
      check('no rebind: after the return the hint still names A', noteBack.includes(m.gameA) && !noteBack.includes(m.gameB), noteBack);
      await page.press('#q3pkg-install');
      await page.wait('Installed', `document.getElementById('q3pkg-install-message').textContent.trim() === 'Installed.'`);
      const addedA = changedFiles(before.A, listing(join(m.gameA, 'baseq3')));
      check('no rebind: the package landed under A in one press', addedA.length === 1 && addedA[0].endsWith('.pk3'), JSON.stringify(addedA));
      check('no rebind: B received no new file', untouched('B'));
      current.phases.installed_a = await geometry(page, viewport, 'installed in A');
      await shot(cdp, m, 'installed-a');
    } else {
      // A rebind the CLI refuses (a folder that is not there), then the engine's program gone.
      const refused = bindEngine(m, join(m.root, 'no such folder'));
      check('a rebind to a folder that is not there is refused by the CLI', refused.code !== 0, (refused.stderr || refused.stdout).slice(0, 240));
      let returned = await foregroundReturn(page, away);
      check('Chrome raised a real visibilitychange on return', returned.events.includes('visibilitychange:visible'), JSON.stringify(returned));
      await sleep(400);
      const noteRefused = await page.text('q3pkg-engine-note');
      const offered = await page.eval(`!document.getElementById('q3pkg-install').disabled`);
      check('refused rebind: the hint still names A and Install is still offered', noteRefused.includes(m.gameA) && offered, noteRefused);
      // The engine's program moves away (an operator's rename): the page must say so, and write nothing.
      const program = join(m.root, 'engine-program');
      cpSync(binaries.fixture, program);
      const moved = bindEngine(m, m.gameA, program);
      check('the engine is bound to a program of its own, still at A', moved.code === 0, moved.stderr || '');
      rmSync(program);
      returned = await foregroundReturn(page, away);
      check('Chrome raised a real visibilitychange on return', returned.events.includes('visibilitychange:visible'), JSON.stringify(returned));
      await page.wait('Install to be switched off', `document.getElementById('q3pkg-install').disabled === true`, 10000);
      // The existing fallback: an engine that is no longer ready is not kept selected. Its entry says
      // so, the note asks for a ready engine and links to Profiles, and Install and Run are off.
      const gone = await page.eval(`JSON.stringify({ note: document.getElementById('q3pkg-engine-note').textContent,
        link: document.querySelector('#q3pkg-engine-note a')?.getAttribute('href') ?? '', selected: document.getElementById('q3pkg-engine').value,
        options: Array.from(document.getElementById('q3pkg-engine').options).map(o => o.textContent),
        install: document.getElementById('q3pkg-install').disabled, preview: document.getElementById('q3pkg-install-preview').disabled })`);
      const shown = JSON.parse(gone);
      check('helper missing: no engine stays selected, the page asks for a ready one and links to Profiles',
        shown.selected === '' && /Choose a ready Quake III engine/.test(shown.note) && shown.link.startsWith('#profiles'), gone);
      check('helper missing: the engine is listed as needing setup, and Install and the preview are off',
        shown.options.some((text) => /Fixture Q3 engine — needs setup/.test(text)) && shown.install && shown.preview, gone);
      check('nothing was written into A or B', untouched('A') && untouched('B'));
      current.phases.helper_missing = await geometry(page, viewport, 'helper missing');
      await shot(cdp, m, 'helper-missing');
    }
    current.server_log_tail = sanitize(readFileSync(m.logPath, 'utf8')).split('\n').filter(Boolean).slice(-4);
  } catch (error) {
    check('the scenario ran to its end', false, String(error.stack ?? error).slice(0, 700));
    // What the page was showing when it stopped, so a failure names itself.
    try {
      current.page_at_failure = await page?.eval(`JSON.stringify({ hash: location.hash, panel: !document.getElementById('q3pkg-panel')?.hidden,
        planMessage: document.getElementById('q3pkg-plan-message')?.textContent, sources: document.getElementById('q3pkg-sources')?.innerText?.slice(0, 400),
        createMessage: document.getElementById('q3pkg-create-message')?.textContent, installMessage: document.getElementById('q3pkg-install-message')?.textContent,
        note: document.getElementById('q3pkg-engine-note')?.textContent })`);
    } catch { /* the page is gone */ }
    if (current.page_at_failure) process.stdout.write(`     page: ${sanitize(current.page_at_failure)}\n`);
  } finally {
    try { await cdp?.close(); } catch { /* already gone */ }
    current.server_stop = await stopServer(m);
    if (!options.keepWork) rmSync(m.root, { recursive: true, force: true });
  }
}

async function shot(cdp, m, label) {
  try {
    const png = await cdp.screenshot();
    const dir = join(options.out, 'screens');
    mkdirSync(dir, { recursive: true });
    writeFileSync(join(dir, `${m.name}-${label}.png`), png);
  } catch { /* a screenshot is a courtesy; the measured checks are the evidence */ }
}

// ---- main -------------------------------------------------------------------------------------

const binaries = ensureBinaries();
const kinds = ['rebind', 'stale', 'control', 'invalid'].filter((kind) => !options.only.length || options.only.includes(kind));
for (const viewport of VIEWPORTS) {
  for (const kind of kinds) await scenario(kind, viewport, binaries);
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
