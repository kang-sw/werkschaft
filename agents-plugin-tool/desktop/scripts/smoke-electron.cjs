'use strict';
/*
 * Real-launch smoke for the Electron shell (not part of `npm test`: it starts
 * real Electron, and with --daemon-root a real ws-mcp daemon).
 *
 *   node scripts/smoke-electron.cjs                       # dev app, no daemon package
 *   node scripts/smoke-electron.cjs --daemon-root DIR     # dev app + WERKSCHAFT_DAEMON_ROOT
 *   node scripts/smoke-electron.cjs --app target/.../Werkschaft.app   # packaged app (bundled daemon)
 *     [--speech-addon FILE] [--expect-feature speech.v1]... [--timeout-ms 60000] [--keep-temp]
 *     [--hold-ms 1500]  (how long to keep the app up once reached, e.g. past the
 *                        updater's first feed check at 8 s)
 *
 * Isolation: every run gets a fresh temp HOME (so identity.cjs puts userData
 * under it), WS_CACHE_HOME (so the shell and any daemon it starts never see
 * the real cache, endpoint or daemon), and an environment with the WS_*,
 * WERKSCHAFT_*, ELECTRON_*, CLAUDE*, CODEX* and XDG_* variables removed.
 *
 * Expectations:
 *   - no daemon package (dev app without --daemon-root): the main window lands
 *     on ui/index.html with the failure card shown and a reason, and the shell
 *     log records the failure;
 *   - a daemon package: the main window reaches the daemon's loopback dashboard
 *     and window.__wsDesktopCaps reports shell 'electron' (plus every
 *     --expect-feature).
 * Either way stderr and shell.log must carry no uncaught exception or shell
 * module load failure. Before the launch, the same binary runs as Node
 * (ELECTRON_RUN_AS_NODE) through smoke-update-verify.cjs: the app sources'
 * Offer.verify must accept genuine minisign-signed payloads and reject
 * tampered ones under Electron's own crypto (checks.updateVerify). The page is inspected over the remote debugging port
 * (CDP Runtime.evaluate). Teardown stops only what this run started: the
 * Electron PID it spawned, the daemon PID named by the isolated
 * endpoint.json, then any leftover process whose command line names this
 * run's unique temp directory (Electron helpers, daemon children).
 */
const fs = require('node:fs');
const os = require('node:os');
const net = require('node:net');
const path = require('node:path');
const { spawn, execFileSync } = require('node:child_process');
const { parseArgs } = require('node:util');
const { verifyDmg } = require('./package-mac.cjs');
const updateVerify = require('./smoke-update-verify.cjs');

const desktop = path.resolve(__dirname, '..');
const APP_ID = 'dev.werkschaft.desktop';
const SCRUB = /^(WS_|WERKSCHAFT_|ELECTRON_|CLAUDE|CODEX|XDG_)/;
const FATAL = [
  /Uncaught/i, /A JavaScript error occurred/i, /UnhandledPromiseRejection/i,
  /\b(TypeError|ReferenceError|SyntaxError|RangeError):/, /Startup failed/, /Shell module \S+ (is missing|failed to load)/,
];

const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

function freePort() {
  return new Promise((resolve, reject) => {
    const server = net.createServer();
    server.once('error', reject);
    server.listen(0, '127.0.0.1', () => {
      const { port } = server.address();
      server.close(() => resolve(port));
    });
  });
}

// The executable for --app: a .app bundle, its Contents/MacOS binary, or an
// .exe; without --app, the installed electron package runs this directory.
function launchCommand(app) {
  if (!app) {
    let exe;
    try { exe = require(path.join(desktop, 'node_modules', 'electron')); } catch (error) {
      throw new Error(`No electron package: run npm ci in ${desktop} (${error.message})`);
    }
    if (typeof exe !== 'string' || !fs.existsSync(exe)) {
      throw new Error('The electron package has no binary: run `npx install-electron --no` (or node node_modules/electron/install.js)');
    }
    return { exe, args: [desktop], packaged: false };
  }
  let exe = path.resolve(app);
  if (exe.endsWith('.app')) exe = path.join(exe, 'Contents', 'MacOS', path.basename(exe, '.app'));
  if (!fs.existsSync(exe)) throw new Error(`No app executable at ${exe}`);
  return { exe, args: [], packaged: true };
}

function isolatedEnv(base, { daemonRoot, speechAddon }) {
  const env = {};
  for (const [key, value] of Object.entries(process.env)) if (!SCRUB.test(key)) env[key] = value;
  Object.assign(env, { HOME: path.join(base, 'home'), WS_CACHE_HOME: path.join(base, 'cache') });
  if (process.platform === 'win32') Object.assign(env, { USERPROFILE: env.HOME, LOCALAPPDATA: path.join(base, 'local') });
  if (daemonRoot) env.WERKSCHAFT_DAEMON_ROOT = path.resolve(daemonRoot);
  if (speechAddon) env.WERKSCHAFT_SPEECH_ADDON = path.resolve(speechAddon);
  for (const dir of [env.HOME, env.WS_CACHE_HOME]) fs.mkdirSync(dir, { recursive: true });
  return env;
}

function userDataOf(env) {
  if (process.platform === 'darwin') return path.join(env.HOME, 'Library', 'Application Support', APP_ID);
  if (process.platform === 'win32') return path.join(env.LOCALAPPDATA, APP_ID);
  return path.join(env.HOME, '.local', 'share', APP_ID);
}

const readText = (file) => { try { return fs.readFileSync(file, 'utf8'); } catch { return ''; } };

async function getJson(url) {
  const response = await fetch(url, { signal: AbortSignal.timeout(2000) });
  if (!response.ok) throw new Error(`${url}: HTTP ${response.status}`);
  return response.json();
}

// One CDP Runtime.evaluate over the target's WebSocket; resolves the value.
function evaluate(wsUrl, expression, timeoutMs = 3000) {
  return new Promise((resolve, reject) => {
    const socket = new WebSocket(wsUrl);
    const timer = setTimeout(() => { try { socket.close(); } catch {} reject(new Error('CDP timeout')); }, timeoutMs);
    const done = (fn, value) => { clearTimeout(timer); try { socket.close(); } catch {} fn(value); };
    socket.onerror = () => done(reject, new Error('CDP socket error'));
    socket.onopen = () => socket.send(JSON.stringify({ id: 1, method: 'Runtime.evaluate',
      params: { expression, returnByValue: true, awaitPromise: true } }));
    socket.onmessage = (event) => {
      let message;
      try { message = JSON.parse(String(event.data)); } catch { return; }
      if (message.id !== 1) return;
      if (message.error) done(reject, new Error(message.error.message));
      else if (message.result.exceptionDetails) done(reject, new Error(message.result.exceptionDetails.text));
      else done(resolve, message.result.result.value);
    };
  });
}

const PROBE = `(() => {
  const failure = document.querySelector('section[data-k="failure"]');
  const reason = document.querySelector('[data-k="fReason"]');
  const caps = window.__wsDesktopCaps;
  return {
    href: location.href, title: document.title, ready: document.readyState,
    caps: caps ? JSON.parse(JSON.stringify(caps)) : null,
    capsFrozen: caps ? Object.isFrozen(caps) : null,
    local: typeof window.werkschaftLocal,
    failureShown: !!failure && !failure.hidden,
    reason: reason ? reason.textContent : null,
    text: document.body ? document.body.innerText.slice(0, 300) : null,
  };
})()`;

// The main window's page: the bundled connect view or an http(s) dashboard,
// never the Windows title strip or DevTools.
async function mainPage(port) {
  const targets = await getJson(`http://127.0.0.1:${port}/json/list`);
  const pages = targets.filter((t) => t.type === 'page' && t.webSocketDebuggerUrl && !/strip\.html|^devtools:/.test(t.url));
  return pages.find((t) => /^https?:/.test(t.url)) || pages.find((t) => /\/ui\/index\.html$/.test(t.url)) || pages[0] || null;
}

function processTable() {
  if (process.platform === 'win32') return [];
  const out = execFileSync('ps', ['-axww', '-o', 'pid=,ppid=,command='], { encoding: 'utf8' });
  return out.split('\n').map((line) => line.match(/^\s*(\d+)\s+(\d+)\s+(.*)$/)).filter(Boolean)
    .map(([, pid, ppid, command]) => ({ pid: Number(pid), ppid: Number(ppid), command }));
}

const aliveP = (pid) => { try { process.kill(pid, 0); return true; } catch (error) { return error.code === 'EPERM'; } };

async function stopPid(pid, label, report, graceMs = 10000) {
  if (!aliveP(pid)) return;
  if (process.platform === 'win32') {
    try { execFileSync('taskkill', ['/PID', String(pid), '/T', '/F'], { stdio: 'ignore' }); } catch {}
  } else { try { process.kill(pid, 'SIGTERM'); } catch {} }
  const deadline = Date.now() + graceMs;
  while (Date.now() < deadline && aliveP(pid)) await pause(100);
  if (aliveP(pid)) {
    report.notes.push(`${label} ${pid} ignored SIGTERM for ${graceMs} ms; SIGKILL`);
    try { process.kill(pid, 'SIGKILL'); } catch {}
    const hard = Date.now() + 5000;
    while (Date.now() < hard && aliveP(pid)) await pause(100);
  }
  report.stopped.push({ label, pid, gone: !aliveP(pid) });
}

// Windows holds transient EPERM/EBUSY/ENOTEMPTY locks on .exe/.node files briefly after taskkill.
async function removeTree(dir, { timeoutMs = 5000, intervalMs = 150, remove = fs.rmSync, wait = pause, now = Date.now } = {}) {
  const deadline = now() + timeoutMs;
  for (;;) {
    try {
      remove(dir, { recursive: true, force: true });
      return null;
    } catch (error) {
      if (!['EPERM', 'EBUSY', 'ENOTEMPTY'].includes(error && error.code) || now() >= deadline) return error;
      await wait(intervalMs);
    }
  }
}

// An endpoint is trusted on Windows only under this run's fresh cache.
function isolatedDaemonCache(base, cache) {
  return !!base && !!cache && path.resolve(cache) === path.join(path.resolve(base), 'cache');
}

async function runApp(options) {
  const base = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'werkschaft-smoke-')));
  const report = { base, ok: false, mode: null, checks: {}, notes: [], stopped: [], leftovers: [] };
  const { exe, args, packaged } = launchCommand(options.app);
  const expectDashboard = packaged || !!options.daemonRoot;
  report.mode = `${packaged ? 'packaged' : 'dev'}${expectDashboard ? '+daemon' : '+no-daemon'}`;
  const env = isolatedEnv(base, options);
  const appImage = packaged && exe.endsWith('.AppImage');
  if (appImage) env.APPIMAGE_EXTRACT_AND_RUN = '1';
  const verify = updateVerify.runInElectron(exe, appImage ? null : updateVerify.appRootFor(exe, packaged), env);
  report.checks.updateVerify = verify.ok === true;
  if (packaged) {
    report.checks.packagedLayout = (!options.bundleType || verify.bundleType === options.bundleType) && verify.appRoot !== desktop;
    if (appImage) report.checks.appImagePath = verify.appImage === exe && verify.executable !== exe &&
      verify.appRoot === path.join(path.dirname(verify.executable), 'resources', 'app');
    else report.checks.packagedLayout = report.checks.packagedLayout &&
      verify.appRoot === fs.realpathSync(updateVerify.appRootFor(exe, true)) &&
      !!verify.executable && fs.realpathSync(verify.executable) === fs.realpathSync(exe);
    report.packaged = { appRoot: verify.appRoot, executable: verify.executable, bundleType: verify.bundleType, appImage: verify.appImage };
  }
  report.updateVerify = verify.ok === true ? { electron: verify.electron, nativeBlake2b: verify.nativeBlake2b, checks: verify.checks } : verify;
  const userData = userDataOf(env);
  // Exercise cutover over existing profiles, with rollback/data sentinels.
  const legacy = ['EBWebView/Default/Local Storage/leveldb/cutover-sentinel',
    'WebKit/WebsiteData/cutover-sentinel', 'Local Storage/leveldb/cutover-sentinel',
    'Cache/cutover-sentinel', 'sessions/cutover-sentinel', 'tickets/cutover-sentinel'];
  for (const name of legacy) {
    const file = path.join(userData, name);
    fs.mkdirSync(path.dirname(file), { recursive: true });
    fs.writeFileSync(file, name);
  }
  const logFile = path.join(userData, 'logs', 'shell.log');
  const port = await freePort();
  const child = spawn(exe, [...args, ...(options.noSandbox ? ['--no-sandbox'] : []), `--remote-debugging-port=${port}`], { cwd: base, env, stdio: ['ignore', 'pipe', 'pipe'] });
  report.pid = child.pid;
  let stdout = '', stderr = '', exited = null;
  child.stdout.on('data', (chunk) => { stdout += chunk; });
  child.stderr.on('data', (chunk) => { stderr += chunk; });
  child.on('exit', (code, signal) => { exited = { code, signal }; });
  child.on('error', (error) => { exited = { error: error.message }; });

  let page = null, last = null;
  const deadline = Date.now() + options.timeoutMs;
  const want = options.expectFeature;
  const reached = (probe) => {
    if (!probe || probe.ready !== 'complete') return false;
    if (expectDashboard) {
      return /^https?:\/\/(127\.0\.0\.1|localhost|\[::1\])[:/]/.test(probe.href) && !!probe.caps
        && probe.caps.shell === 'electron' && want.every((f) => (probe.caps.features || []).includes(f));
    }
    return /\/ui\/index\.html$/.test(probe.href) && probe.failureShown && !!(probe.reason && probe.reason.trim());
  };
  try {
    while (Date.now() < deadline && !exited) {
      try {
        page = await mainPage(port);
        if (page) last = await evaluate(page.webSocketDebuggerUrl, PROBE);
      } catch (error) { report.lastProbeError = error.message; }
      if (reached(last) && readText(logFile)) break;
      await pause(250);
    }
    // Let late errors (a second connect, a deferred module, the updater's
    // first check) surface.
    const hold = Date.now() + options.holdMs;
    while (!exited && Date.now() < hold) await pause(100);
    const log = readText(logFile);
    report.probe = last;
    report.checks.started = !exited;
    report.checks.shellLog = log.length > 0;
    report.checks.reached = reached(last);
    if (report.checks.reached) delete report.lastProbeError; // only early probes (DevTools not up yet) failed
    report.checks.noFatalStderr = !FATAL.some((re) => re.test(stderr));
    report.checks.noFatalLog = !FATAL.some((re) => re.test(log));
    if (!expectDashboard) report.checks.logRecordsFailure = /daemon|package|runtime|dashboard/i.test(log);
    if (expectDashboard && last && last.caps) report.checks.capsFrozen = last.capsFrozen === true;
    report.shellLog = log.split('\n').filter(Boolean).slice(-25);
    report.stderrTail = stderr.split('\n').filter(Boolean).slice(-25);
    if (stdout.trim()) report.stdoutTail = stdout.split('\n').filter(Boolean).slice(-10);
    if (exited) report.exited = exited;
  } finally {
    // The daemon first (its PID from the isolated endpoint), then the shell.
    const endpoint = path.join(env.WS_CACHE_HOME, 'dashboard', 'endpoint.json');
    let daemonPid = null;
    try { daemonPid = JSON.parse(fs.readFileSync(endpoint, 'utf8')).pid; } catch {}
    // AppImage extract-and-run may put its child images outside `base`.
    // Capture descendants while the launcher is alive so cleanup owns them.
    const rows = processTable(), owned = new Set([child.pid]);
    let size;
    do {
      size = owned.size;
      for (const row of rows) if (owned.has(row.ppid)) owned.add(row.pid);
    } while (owned.size !== size);
    await stopPid(child.pid, 'electron', report);
    for (const pid of [...owned].reverse()) if (pid !== child.pid) await stopPid(pid, 'electron-child', report, 3000);
    if (Number.isInteger(daemonPid) && daemonPid > 0) {
      const row = processTable().find((p) => p.pid === daemonPid);
      if ((process.platform === 'win32' && isolatedDaemonCache(base, env.WS_CACHE_HOME)) || row && row.command.includes(base) || row && options.daemonRoot && row.command.includes(path.resolve(options.daemonRoot))) {
        report.daemonPid = daemonPid;
        await stopPid(daemonPid, 'daemon', report, 15000);
      } else if (row) report.notes.push(`endpoint PID ${daemonPid} is not this run's daemon; left alone`);
    }
    const settle = Date.now() + 5000;
    let rest = [];
    do {
      rest = processTable().filter((p) => p.pid !== process.pid && p.command.includes(base));
      if (rest.length) await pause(200);
    } while (rest.length && Date.now() < settle);
    for (const p of rest) {
      report.leftovers.push({ pid: p.pid, command: p.command.slice(0, 160) });
      await stopPid(p.pid, 'leftover', report, 3000);
    }
    report.checks.legacyDataIntact = legacy.every(name => readText(path.join(userData, name)) === name);
    if (!options.keepTemp) {
      const cleanupError = await removeTree(base);
      if (cleanupError) report.notes.push(`temp cleanup: ${cleanupError.message}`);
    }
  }
  report.ok = Object.values(report.checks).every(Boolean) && report.checks.reached === true;
  return report;
}

// Exercise published containers, including mounted/extracted resource paths.
async function run(options, { launch = runApp, command = execFileSync, remove = fs.rmSync, wait = pause, cleanupTimeoutMs = 5000, verifyDmgOptions } = {}) {
  const file = options.app && path.resolve(options.app);
  if (!file || !/\.(dmg|zip)$/.test(file)) return launch({ ...options,
    bundleType: options.bundleType || (file && file.endsWith('.AppImage') ? 'appimage' : file && file.includes('.app') ? 'app' : undefined) });
  const work = fs.mkdtempSync(path.join(os.tmpdir(), 'werkschaft-artifact-smoke-'));
  let mounted = false, primaryError = null, report = null;
  try {
    if (file.endsWith('.dmg')) {
      verifyDmg(file, { ...verifyDmgOptions, run: command });
      command('hdiutil', ['attach', '-readonly', '-nobrowse', '-mountpoint', work, file], { stdio: 'inherit' });
      mounted = true;
      report = await launch({ ...options, app: path.join(work, 'Werkschaft.app'), bundleType: 'app' });
    } else {
      await require('../electron/zip-reader.cjs').extractZip(fs.readFileSync(file), work, { topLevel: 'Werkschaft' });
      report = await launch({ ...options, app: path.join(work, 'Werkschaft', 'werkschaft-desktop.exe'), bundleType: 'portable' });
    }
    return report;
  } catch (error) {
    primaryError = error;
    throw error;
  } finally {
    let detachError = null;
    if (mounted) {
      try {
        command('hdiutil', ['detach', work], { stdio: 'inherit' });
      } catch (error) {
        detachError = error;
        process.stderr.write(`[smoke] detach (${work}): ${error.message}\n`);
      }
    }
    const cleanupError = await removeTree(work, { timeoutMs: cleanupTimeoutMs, remove, wait });
    const primaryPassed = !primaryError && (!report || report.ok !== false);
    if (cleanupError) {
      if (primaryPassed) throw cleanupError;
      if (report && Array.isArray(report.notes)) report.notes.push(`temp cleanup: ${cleanupError.message}`);
      process.stderr.write(`[smoke] temp cleanup (${work}): ${cleanupError.message}\n`);
    }
    if (detachError && primaryPassed) throw detachError;
  }
}

if (require.main === module) {
  const { values } = parseArgs({ options: {
    app: { type: 'string' }, 'daemon-root': { type: 'string' }, 'speech-addon': { type: 'string' },
    'expect-feature': { type: 'string', multiple: true }, 'timeout-ms': { type: 'string' }, 'hold-ms': { type: 'string' }, 'keep-temp': { type: 'boolean' },
    'bundle-type': { type: 'string' }, 'no-sandbox': { type: 'boolean' },
  } });
  run({
    app: values.app, daemonRoot: values['daemon-root'], speechAddon: values['speech-addon'],
    expectFeature: values['expect-feature'] || [], timeoutMs: Number(values['timeout-ms'] || 60000),
    holdMs: Number(values['hold-ms'] || 1500), keepTemp: !!values['keep-temp'],
    bundleType: values['bundle-type'], noSandbox: !!values['no-sandbox'],
  }).then((report) => {
    console.log(JSON.stringify(report, null, 2));
    process.exitCode = report.ok ? 0 : 1;
  }, (error) => {
    console.error(error && error.stack ? error.stack : error);
    process.exitCode = 1;
  });
}

module.exports = { run, isolatedDaemonCache, removeTree };
