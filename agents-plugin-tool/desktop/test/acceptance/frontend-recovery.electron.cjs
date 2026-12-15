'use strict';
// Launched only by TestFrontendRecoveryElectronAcceptance. Keep the real main,
// preloads, IPC gates, navigation and Crashpad. No runtime discovery or updates.
const assert = require('node:assert/strict');
const { EventEmitter, once } = require('node:events');
const fs = require('node:fs');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { app } = require('electron');
const { waitUntil } = require('../../../internal/wstestutil/js/testwait.cjs');
const identity = require('../../electron/identity.cjs');

const origin = process.argv.at(-1);
const dashboard = origin + '/s/livesession';
const card = pathToFileURL(path.resolve(__dirname, '../../ui/index.html')).href;
const paths = identity.paths(identity.userDataDir());
let connections = 0, ring;

function isolate() {
  assert.equal(process.env.WS_ELECTRON_ACCEPTANCE, '1');
  assert.equal(app.isPackaged, false);
  assert.match(origin, /^http:\/\/127\.0\.0\.1:\d+$/);
  const root = process.cwd();
  assert(root.endsWith(path.join('AppData', 'Local', 'Werkschaft-Dev')));
  assert.equal(root, process.env.HOME);
  assert(paths.userData.startsWith(root + path.sep));
  assert(!fs.existsSync(paths.userData), 'expected a fresh profile');
  for (const key of ['home', 'appData', 'temp', 'downloads', 'documents', 'desktop']) {
    const dir = key === 'home' ? root : path.join(root, key);
    fs.mkdirSync(dir, { recursive: true });
    app.setPath(key, dir);
  }
  app.setAppLogsPath(paths.logs);

  const login = fs.readFileSync(0, 'utf8').trim();
  assert(login.startsWith(dashboard + '?login=') && new URL(login).origin === origin);
  const pin = { origin, url: dashboard };
  class FixtureRuntime extends EventEmitter {
    pinned() { return connections ? pin : null; }
    async connect() {
      connections++;
      return connections === 1 ? { origin, url: login } : pin;
    }
    startWatch() {}
    stopWatch() {}
    startAutoFetch() {}
    stopAutoFetch() {}
    recover() { throw new Error('healthy fixture pin must survive renderer loss'); }
  }
  require.cache[require.resolve('../../electron/runtime-manager.cjs')] = {
    loaded: true, exports: { RuntimeManager: FixtureRuntime },
  };
  require.cache[require.resolve('../../electron/shell-updater.cjs')] = { loaded: true, exports: null };

  // Observe the exact ring main.cjs owns. Waiting on snapshot() below proves
  // receipt after both preload throttling and main-process sender validation.
  const breadcrumbs = require('../../electron/crash-breadcrumbs.cjs');
  const create = breadcrumbs.createCrashBreadcrumbs;
  breadcrumbs.createCrashBreadcrumbs = options => {
    ring = create(options);
    return ring;
  };
}

async function healthy(wc) {
  let id;
  await waitUntil('booted dashboard with visible live session', async () => {
    if (wc.isCrashed() || wc.isLoadingMainFrame() || wc.getURL() !== dashboard) return false;
    id = await wc.executeJavaScript(`(() => {
      const frame = document.querySelector('iframe.sframe.on');
      const child = frame?.contentWindow;
      if (window.wsDashboardBooting !== false || child?.wsDashboardBooting !== false) return '';
      if (document.querySelector('#ws-recovery-banner')) throw new Error('failed dashboard boot');
      if (!frame.checkVisibility() || !child.document.querySelector('#grid')?.checkVisibility()) return '';
      if (!window.WsFrontendLog?.relayEnabled()) throw new Error('missing native mirror');
      return child.WsFrontendLog?.documentId && WsFrontendLog.sessionFor(child) === 'livesession' &&
        WsFrontendLog.documentId;
    })()`);
    return !!id;
  });
  assert.equal(connections, 1);
  return id;
}

function preserved(entries, n) {
  return entries.some(e => e.kind === 'console.warn' && e.message === 'shell-marker-' + n) &&
    entries.some(e => e.kind === 'console.warn' && e.message === 'frame-marker-' + n && e.session === 'livesession');
}

function dumps() {
  return fs.readdirSync(paths.crashDumps, { recursive: true }).filter(file => /\.dmp$/i.test(file));
}

async function crash(wc, n) {
  await wc.executeJavaScript(`
    console.warn('shell-marker-${n}');
    document.querySelector('iframe.sframe.on').contentWindow.console.warn('frame-marker-${n}');
  `);
  await waitUntil('both markers in main RAM', () => preserved(ring.snapshot(), n));

  console.log('Both markers received in main RAM before crash', n);
  const before = new Set(dumps().map(file => path.basename(file)));
  const gone = once(wc, 'render-process-gone');
  const loaded = once(wc, 'did-finish-load');
  if (!wc.debugger.isAttached()) wc.debugger.attach();
  // Page.crash may reject when its own target disappears. Only the native
  // event, a fresh minidump and the replacement document count as success.
  wc.debugger.sendCommand('Page.crash').catch(error => {
    if (!wc.isCrashed()) console.log('Page.crash', error.message);
  });
  const [, details] = await gone;
  assert.equal(details.reason, 'crashed');
  assert(Number.isInteger(details.exitCode));
  await loaded;
  assert(wc.getURL() === (n === 3 ? card : dashboard), 'wrong automatic navigation after crash ' + n);

  await ring.whenIdle();
  const records = fs.readdirSync(paths.logs).filter(file => /^crash-breadcrumbs-\d+\.json$/.test(file))
    .map(file => ({ file, data: JSON.parse(fs.readFileSync(path.join(paths.logs, file), 'utf8')) }))
    .filter(({ data }) => data.event === 'render-process-gone' && data.view === 'main');
  assert.equal(records.length, n);
  const record = records.find(({ data }) => preserved(data.entries, n));
  assert(record, 'missing live shell or frame marker in crash snapshot');
  assert.equal(record.data.id, wc.id);
  assert.equal(record.data.reason, details.reason);
  assert.equal(record.data.exitCode, details.exitCode);
  assert.equal(record.data.url, dashboard);

  let dump;
  await waitUntil('fresh Crashpad minidump', () => {
    dump = dumps().find(file => !before.has(path.basename(file)));
    if (!dump) return false;
    try {
      const fd = fs.openSync(path.join(paths.crashDumps, dump), 'r');
      try {
        const header = Buffer.alloc(4);
        return fs.readSync(fd, header) === 4 && header.toString('ascii') === 'MDMP';
      } finally { fs.closeSync(fd); }
    } catch (err) {
      if (err.code !== 'ENOENT') throw err; // Crashpad moves completed reports.
      return false;
    }
  });
  console.log('Crash', n, details.reason, details.exitCode, 'shell + livesession', record.file, dump);
  return record.data;
}

async function run() {
  isolate();
  const created = once(app, 'browser-window-created');
  require('../../electron/main.cjs');
  const [, window] = await created;
  const wc = window.webContents;
  for (const key of ['userData', 'sessionData', 'crashDumps']) assert.equal(app.getPath(key), paths[key]);
  const log = path.join(paths.logs, 'shell.log');
  const start = fs.readFileSync(log, 'utf8').split('\n').find(line => line.includes('"event":"starting"'));
  assert(start && start.includes(process.versions.electron) && start.includes(process.versions.chrome));
  console.log('Electron', process.versions.electron, 'startup', log, 'dumps', paths.crashDumps);

  let id = await healthy(wc);
  const first = await crash(wc, 1);
  let last;
  for (const n of [2, 3]) {
    const next = await healthy(wc);
    assert.notEqual(next, id, 'automatic reload must replace the document');
    console.log('Healthy pinned dashboard after crash', n - 1);
    id = next;
    last = await crash(wc, n);
  }
  assert(last.timestamp - first.timestamp <= 60_000);
  assert.equal(connections, 1);
  await waitUntil('local crash card with diagnostics and three enabled controls', () => wc.executeJavaScript(`(() => {
    const view = document.querySelector('[data-k="crash"]');
    const text = key => view.querySelector('[data-k="' + key + '"]').innerText;
    return view?.checkVisibility() && text('cReason') === 'crashed' && text('cExit') === '${last.exitCode}' &&
      text('cDumpsPath').endsWith('Crashpad') && text('cLatestDump').endsWith('.dmp') &&
      ['retry', 'copy-diagnostics', 'open-logs'].every(action =>
        view.querySelector('button:enabled[data-act="' + action + '"]')?.checkVisibility());
  })()`));
  console.log('FRONTEND RECOVERY ACCEPTANCE PASS', last.timestamp - first.timestamp, 'ms, local crash card');
}

run().then(() => app.exit(0), error => {
  console.error(error.stack);
  app.exit(1);
});
