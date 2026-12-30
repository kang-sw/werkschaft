'use strict';
// Go owns the isolated listener/profile. This driver runs only on explicitly
// opted-in Windows, with the real main, preload, IPC and webcard navigation gate.
// Default: deterministic dialog-boundary stub. Native switch: operator selects
// the fixture defaultPath; never global SendKeys or unrestricted UI automation.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const net = require('node:net');
const { once } = require('node:events');
const { app, BrowserWindow, dialog, ipcMain, session, shell } = require('electron');
const { waitUntil } = require('../../../internal/wstestutil/js/testwait.cjs');
const identity = require('../../electron/identity.cjs');
const { DASHBOARD } = require('../../electron/ipc-channels.cjs');

assert.equal(process.platform, 'win32', 'never launch this fixture on macOS');
assert.equal(process.env.WS_ELECTRON_ACCEPTANCE, '1');
assert.equal(app.isPackaged, false);
const origin = process.argv.at(-1);
assert.match(origin, /^http:\/\/127\.0\.0\.1:\d+$/);
const dashboard = origin + '/s/livesession';
const root = process.cwd();
assert(root.endsWith(path.join('AppData', 'Local', 'Werkschaft-Dev')));
assert.equal(root, process.env.HOME);
const fixture = JSON.parse(fs.readFileSync(0, 'utf8'));
assert(fixture.login.startsWith(dashboard + '?login='));
assert.equal(new URL(fixture.login).origin, origin);
assert.equal(fixture.endpoint.port, Number(new URL(origin).port));
assert.match(fixture.endpoint.token, /^[0-9a-f]{64}$/);
for (const dir of [fixture.cache, fixture.outside]) {
  assert(path.resolve(dir).startsWith(root + path.sep), 'fixture path containment');
}
const paths = identity.paths(identity.userDataDir());
assert(paths.userData.startsWith(root + path.sep));
assert(!fs.existsSync(paths.userData), 'fresh profile required');
for (const key of ['home', 'appData', 'temp', 'downloads', 'documents', 'desktop']) {
  const dir = key === 'home' ? root : path.join(root, key);
  fs.mkdirSync(dir, { recursive: true });
  app.setPath(key, dir);
}
app.setAppLogsPath(paths.logs);

const permitted = new Set([origin]);
const cookieRequests = [];
const ipcResults = [];
const handlers = new Map();
let window, wc, runtime, gate, pickedPath, connects = 0, pickerCalls = 0;
const nativePicker = process.env.WS_ELECTRON_WEBCARD_NATIVE_PICKER === '1';
const sf = "document.querySelector('iframe.sframe.on').contentWindow";
const card = name => sf + '.wsWebcardAcceptance[' + JSON.stringify(name) + ']';

// No external CDN, updater, bootstrap, discovery or arbitrary loopback traffic.
const nativeFetch = globalThis.fetch;
globalThis.fetch = (url, options) => {
  assert(permitted.has(new URL(url).origin), 'nonfixture Node network refused');
  return nativeFetch(url, options);
};
shell.openExternal = async () => { throw new Error('external opening refused by fixture'); };
const guardedSessions = new WeakSet();
function guardSession(ses) {
  if (guardedSessions.has(ses)) return;
  guardedSessions.add(ses);
  ses.webRequest.onBeforeRequest((details, done) => {
    const url = new URL(details.url);
    const allowed = (url.protocol === 'http:' && permitted.has(url.origin)) ||
      (url.protocol === 'ws:' && url.host === new URL(origin).host) ||
      (url.protocol === 'file:' && path.resolve(require('node:url').fileURLToPath(url))
        .startsWith(path.resolve(__dirname, '../../ui') + path.sep));
    done({ cancel: !allowed });
  });
  ses.webRequest.onBeforeSendHeaders((details, done) => {
    const url = new URL(details.url);
    if (url.origin !== origin && permitted.has(url.origin)) {
      const cookie = Object.entries(details.requestHeaders).find(([name]) => name.toLowerCase() === 'cookie')?.[1] || '';
      cookieRequests.push({ origin: url.origin, sentinel: cookie.includes('ws_webcard_sentinel=fixture') });
    }
    done({ requestHeaders: details.requestHeaders });
  });
}
app.on('session-created', guardSession);
app.whenReady().then(() => guardSession(session.defaultSession));

// Observe production answers, preserving the real event and handler.
const handle = ipcMain.handle.bind(ipcMain);
ipcMain.handle = (channel, handler) => {
  if (![DASHBOARD.WEBCARD_ADMIT, DASHBOARD.WEBCARD_REVOKE, DASHBOARD.FOLDER_PICK].includes(channel)) {
    return handle(channel, handler);
  }
  handlers.set(channel, handler);
  return handle(channel, async (event, value) => {
    const result = await handler(event, value);
    ipcResults.push({ channel, top: event.sender === wc && event.senderFrame === wc.mainFrame, value, result });
    return result;
  });
};
const webcards = require('../../electron/webcard-subframe.cjs');
const install = webcards.installWebcardSubframes;
webcards.installWebcardSubframes = options => (gate = install(options));

const { RuntimeManager } = require('../../electron/runtime-manager.cjs');
const { Daemon } = require('../../electron/daemon-endpoint.cjs');
class FixtureRuntime extends RuntimeManager {
  async connect() {
    connects++;
    assert.equal(connects, 1, 'fixture must never recover/discover another daemon');
    const ep = fixture.endpoint;
    const daemon = new Daemon({
      url: origin + '/', version: ep.version, startedAt: ep.started_at,
      root: fixture.cache, endpoint: ep,
    }, { fetch: globalThis.fetch });
    // Keep the production RAM generation, pin validation and bearer lookup.
    this._pinned = { daemon, origin, url: dashboard, version: ep.version, source: 'fixture' };
    return { ...this.pinned(), url: fixture.login };
  }
  async lookupWebcard(pair, proof) {
    const active = await super.lookupWebcard(pair, proof);
    if (active === true) permitted.add(pair.origin);
    return active;
  }
  startWatch() {}
  stopWatch() {}
  startAutoFetch() {}
  stopAutoFetch() {}
  recover() { throw new Error('fixture daemon discovery/recovery forbidden'); }
  constructor(options) { super(options); runtime = this; }
}
require.cache[require.resolve('../../electron/runtime-manager.cjs')] = {
  loaded: true, exports: { RuntimeManager: FixtureRuntime },
};
require.cache[require.resolve('../../electron/shell-updater.cjs')] = { loaded: true, exports: null };

const showOpenDialog = dialog.showOpenDialog.bind(dialog);
dialog.showOpenDialog = async (parent, options) => {
  assert.equal(parent, window);
  assert.deepEqual(options, { properties: ['openDirectory'] });
  pickerCalls++;
  if (!nativePicker) {
    pickedPath = fixture.outside;
    return { canceled: false, filePaths: [pickedPath] };
  }
  // The sole native chooser gap in deterministic mode. An operator/helper can
  // scope to this fresh PID; no credentials or filesystem paths go to stdout.
  console.log('WEBCARD NATIVE PICKER PID', process.pid);
  const result = await showOpenDialog(parent, {
    ...options, defaultPath: fixture.outside, title: 'Webcard fixture directory',
  });
  assert.equal(result.canceled, false, 'select the preselected fixture directory');
  assert.equal(fs.realpathSync.native(result.filePaths[0]).toLowerCase(),
    fs.realpathSync.native(fixture.outside).toLowerCase(), 'only the fixture directory may be selected');
  // The chooser may spell the directory differently (case, short names); the
  // mounted card carries the chooser's spelling.
  pickedPath = result.filePaths[0];
  return result;
};

const js = expression => wc.executeJavaScript(expression);
async function ready() {
  await waitUntil('real shell session and top-only webcard bridges', async () => {
    if (wc.isLoadingMainFrame() || wc.getURL() !== dashboard) return false;
    return js('(() => { const f = document.querySelector("iframe.sframe.on"); return ' +
      'window.wsDashboardBooting === false && f?.contentWindow?.wsDashboardBooting === false && ' +
      'f.contentWindow.WsWeb?.ready() && !!window.werkschaftWebcard && !!window.werkschaftFolderPicker; })()');
  });
  assert.equal(connects, 1);
  assert(gate && runtime.webcardPin(origin));
  assert.equal(await js('typeof ' + sf + '.werkschaftWebcard'), 'undefined');
}

// Runs in the shell document, serialized, so it must stay self-contained. It
// yields a shell-document point only when the control and its session frame held
// still across rendered frames and both documents hit-test to them there.
// Reports flags and geometry only.
async function controlPoint(e) {
  const f = document.querySelector('iframe.sframe.on');
  const ready = () => !!f && f.isConnected && !!e?.isConnected && !e.disabled &&
    e.ownerDocument === f.contentDocument && e.checkVisibility({ visibilityProperty: true });
  if (!ready()) return { detail: { ready: false } };
  e.scrollIntoView({ block: 'center', inline: 'center', behavior: 'instant' });
  const geometry = () => [e, f].map(node => {
    const r = node.getBoundingClientRect();
    return [r.x, r.y, r.width, r.height];
  });
  const before = JSON.stringify(geometry());
  await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)));
  if (!ready()) return { detail: { ready: false } };
  const rects = geometry();
  if (JSON.stringify(rects) !== before) return { detail: { moving: rects } };
  const [r, o] = rects;
  const x = r[0] + r[2] / 2, y = r[1] + r[3] / 2;
  const point = { x: o[0] + (f.clientLeft + x) * (o[2] / f.offsetWidth),
    y: o[1] + (f.clientTop + y) * (o[3] / f.offsetHeight) };
  const outer = document.elementFromPoint(point.x, point.y) === f;
  const hit = e.ownerDocument.elementFromPoint(x, y);
  const inner = hit === e || e.contains(hit);
  return r[2] > 0 && r[3] > 0 && outer && inner ? { point } : { detail: { outer, inner, rects } };
}

// Use trusted Electron input, including the actual folder-button activation.
// Coordinates are session-local plus its shell iframe offset, scaled for zoom.
async function click(element) {
  window.show();
  window.focus();
  wc.focus();
  await waitUntil('fixture main window focused', () => window.isFocused() && wc.isFocused());
  let point;
  await waitUntil('stable, hittable fixture control ' + element, async () => {
    const state = await js('(' + controlPoint + ')(' + element + ')');
    point = state.point;
    return { ok: !!point, detail: JSON.stringify(state.detail) };
  });
  await js('(() => { window.wsFixtureClicked = false; ' + element + '.addEventListener("click", ' +
    'event => { window.wsFixtureClicked = event.isTrusted; }, { capture: true, once: true }); })()');
  const zoom = wc.getZoomFactor(), x = Math.round(point.x * zoom), y = Math.round(point.y * zoom);
  wc.sendInputEvent({ type: 'mouseMove', x, y });
  wc.sendInputEvent({ type: 'mouseDown', x, y, button: 'left', clickCount: 1 });
  wc.sendInputEvent({ type: 'mouseUp', x, y, button: 'left', clickCount: 1 });
  await waitUntil('trusted click delivered to ' + element, () => js('window.wsFixtureClicked === true'));
}

async function remember(name, target) {
  assert.equal(await js('(() => { const f = ' + sf + '; f.wsWebcardAcceptance ||= {}; ' +
    'const c = f.WsWeb.open(' + JSON.stringify(target) + '); ' +
    'f.wsWebcardAcceptance[' + JSON.stringify(name) + '] = c; return !!c; })()'), true);
}
async function registration(name, outside) {
  let reg;
  await waitUntil(name + ' inner ready after verified top-frame admission', async () => {
    reg = await js('(() => { const c = ' + card(name) + '; return c?.w?.ready && c.w.reg; })()');
    return !!reg;
  });
  assert.match(reg.id, /^[0-9a-f]{24}$/);
  const url = new URL(reg.origin);
  assert.equal(url.hostname, outside ? reg.id + '.localhost' : '127.0.0.1');
  assert(gate.allows(reg.origin + '/index.html'));
  assert(ipcResults.some(item => item.top && item.channel === DASHBOARD.WEBCARD_ADMIT && item.result === true));
  const wrapper = await js(card(name) + '.w.frame.src');
  const query = new URL(wrapper).searchParams;
  assert.equal(query.get('origin'), reg.origin);
  assert(query.get('card_instance_id'));
  const innerPath = query.get('p');
  assert(innerPath?.startsWith('/'));
  let inner;
  await waitUntil(name + ' rendered Go static page', () => {
    inner = wc.mainFrame.framesInSubtree.find(frame => frame.url === reg.origin + innerPath);
    return !!inner;
  });
  assert.deepEqual(await inner.executeJavaScript('({marker:!!document.querySelector("#fixture-marker"),' +
    'loaded:document.body.dataset.loaded,sentinel:document.body.dataset.sentinel})'),
  { marker: true, loaded: 'yes', sentinel: String(!outside) });
  assert(cookieRequests.some(request => request.origin === reg.origin && request.sentinel === !outside));
  if (outside) assert(cookieRequests.filter(request => request.origin === reg.origin).every(request => !request.sentinel));
  return { id: reg.id, origin: reg.origin };
}

const post = (route, body) => js('(async () => { const r = await fetch(' + JSON.stringify(route) +
  ',{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(' + JSON.stringify(body) +
  ')}); return {status:r.status,body:r.status===200?await r.json():null}; })()');
const bridge = (op, pair) => js('window.werkschaftWebcard.' + op + '(' + JSON.stringify(pair) + ')');

async function unauthorized(pair) {
  const before = pickerCalls;
  const subframe = wc.mainFrame.framesInSubtree.find(frame => frame.parent === wc.mainFrame &&
    frame.url.startsWith(dashboard));
  assert(subframe, 'real session WebFrameMain required for sender-frame refusal');
  // Exercise the exact installed handler with the actual main WebContents and
  // child frame. Do not fabricate a top-level event or weaken isDashboardSender.
  const event = { sender: wc, senderFrame: subframe };
  assert.equal(await handlers.get(DASHBOARD.WEBCARD_ADMIT)(event, pair), false);
  assert.equal(await handlers.get(DASHBOARD.WEBCARD_REVOKE)(event, pair), false);
  assert.deepEqual(await handlers.get(DASHBOARD.FOLDER_PICK)(event), { canceled: true });

  // A second real WebContents invokes the actual IPC transport from a sandboxed
  // preload, at the pinned origin, proving that origin alone grants no authority.
  // It must not load the dashboard: that would restore this session's persisted
  // card and register a second lease that outlives the window.
  const preload = path.join(root, 'unauthorized-preload.cjs');
  fs.writeFileSync(preload, 'const {contextBridge,ipcRenderer}=require("electron");' +
    'contextBridge.exposeInMainWorld("fixtureIPC",{invoke:(name,value)=>ipcRenderer.invoke(name,value)});');
  const rogue = new BrowserWindow({ show: false, webPreferences: {
    preload, sandbox: true, contextIsolation: true, nodeIntegration: false,
  } });
  try {
    await rogue.loadURL(origin + '/health');
    assert.equal(await rogue.webContents.executeJavaScript('location.origin'), origin);
    assert.equal(new URL(rogue.webContents.getURL()).pathname, '/health');
    for (const channel of [DASHBOARD.WEBCARD_ADMIT, DASHBOARD.WEBCARD_REVOKE, DASHBOARD.FOLDER_PICK]) {
      const result = await rogue.webContents.executeJavaScript('fixtureIPC.invoke(' +
        JSON.stringify(channel) + (channel === DASHBOARD.FOLDER_PICK ? '' : ',' + JSON.stringify(pair)) + ')');
      assert.deepEqual(result, channel === DASHBOARD.FOLDER_PICK ? { canceled: true } : false);
    }
  } finally { rogue.destroy(); fs.unlinkSync(preload); }
  assert.equal(pickerCalls, before, 'unauthorized picker never reaches the dialog');
}

async function cancelAndClose(name, pair) {
  const selector = sf + '.document.querySelector';
  await click(card(name) + '.closeBtn');
  await waitUntil('static close confirmation visible', () => js(selector + '("dialog.ws-confirm[open]") !== null'));
  await click(selector + '("dialog.ws-confirm[open] .rdrow button:first-child")');
  await waitUntil('static close canceled', () => js(selector + '("dialog.ws-confirm[open]") === null'));
  assert.equal(await js('!' + card(name) + '.disposed'), true);
  assert(gate.allows(pair.origin + '/index.html'));
  assert.equal(await bridge('admit', pair), true, 'cancel retained the real registration');

  await click(card(name) + '.closeBtn');
  await waitUntil('static close confirmation reopened', () => js(selector + '("dialog.ws-confirm[open]") !== null'));
  // The gate already refuses while a revoke lookup is pending, so only the
  // shell's own answer to the card's revoke proves the close finished.
  const beforeConfirm = ipcResults.length;
  await click(selector + '("dialog.ws-confirm[open] .rdrow button.danger")');
  await waitUntil('confirmed close removed card and revoked admission', async () =>
    await js(card(name) + '.disposed === true') && ipcResults.slice(beforeConfirm).some(item =>
      item.channel === DASHBOARD.WEBCARD_REVOKE && item.top && item.result === true &&
      item.value?.id === pair.id && item.value?.origin === pair.origin));
  assert.equal(gate.allows(pair.origin + '/index.html'), false);
  assert.equal(await bridge('admit', pair), false, 'closed exact pair is no longer registered');
  assert.equal(await bridge('revoke', pair), true, 'closed pair explicitly revocable');
  await waitUntil('closed static TCP listener refuses connections', () => new Promise((resolve, reject) => {
    // Use numeric loopback for Node: Chromium owns *.localhost resolution.
    const socket = net.createConnection({ host: '127.0.0.1', port: Number(new URL(pair.origin).port) });
    socket.once('connect', () => { socket.destroy(); resolve(false); });
    socket.once('error', error => {
      socket.destroy();
      if (error.code === 'ECONNREFUSED') resolve(true);
      else reject(new Error('unexpected fixture TCP error: ' + error.code));
    });
  }));
}

async function run() {
  const created = once(app, 'browser-window-created');
  require('../../electron/main.cjs');
  [, window] = await created;
  wc = window.webContents;
  await ready();
  await session.defaultSession.cookies.set({ url: origin, name: 'ws_webcard_sentinel', value: 'fixture', path: '/', sameSite: 'lax' });

  await remember('loopback', { path: 'site' });
  const local = await registration('loopback', false);
  await unauthorized(local);
  assert(gate.allows(local.origin + '/'), 'refused senders cannot revoke the owner admission');
  assert.equal(await bridge('admit', { ...local, id: '0'.repeat(24) }), false);
  assert.equal(gate.allows(local.origin + '/'), false, 'failed exact-id proof cannot admit navigation');
  assert.equal(await bridge('admit', { ...local, origin: origin }), false, 'daemon origin is not this registered pair');
  const alias = local.origin.replace('127.0.0.1', 'localhost');
  assert.equal(await bridge('admit', { ...local, origin: alias }), false);
  assert.equal(gate.allows(alias + '/'), false, 'a loopback alias is not a registered origin');
  assert.equal(await bridge('admit', local), true, 'exact registered pair admitted again');
  await cancelAndClose('loopback', local);

  // The visible session toolbar owns the picker; no direct bridge invocation.
  await click(sf + '.document.querySelector("#board-web-slot .wnew")');
  await waitUntil('native folder control offered', () => js(sf + '.document.querySelector(".wc-folder")?.checkVisibility()'));
  await click(sf + '.document.querySelector(".wc-folder")');
  await waitUntil('activated picker mounted outside static card', () => !!pickedPath && js('(() => { const f = ' + sf +
    '; const c = f.WsCards.list("web").find(c => c.data.path === ' + JSON.stringify(pickedPath) +
    '); if (!c) return false; f.wsWebcardAcceptance.outside = c; return true; })()'));
  assert.equal(pickerCalls, 1);
  const outside = await registration('outside', true);
  assert.equal(await bridge('admit', { id: local.id, origin: outside.origin }), false, 'isolated host must match id');
  assert(gate.allows(outside.origin + '/index.html'));

  // A second genuine lease keeps a shared origin admitted on revoke; releasing
  // it cannot revoke the still-mounted card's verified origin.
  const second = await post('/s/livesession/web', { path: pickedPath, card_instance_id: 'fixture_shared' });
  assert.equal(second.status, 200);
  assert.equal(second.body.id, outside.id);
  assert.equal(second.body.origin, outside.origin);
  assert.equal(await bridge('revoke', outside), false);
  assert(gate.allows(outside.origin + '/index.html'));
  assert.equal((await post('/s/livesession/web/' + outside.id + '/unregister',
    { card_instance_id: 'fixture_shared' })).status, 204);
  assert.equal(await bridge('revoke', outside), false);
  assert(gate.allows(outside.origin + '/index.html'));
  await cancelAndClose('outside', outside);

  // Production runtime generation invalidates a still-live admission on reset.
  await remember('reset', { path: 'site' });
  const reset = await registration('reset', false);
  runtime._invalidateWebcards();
  assert.equal(gate.allows(reset.origin + '/index.html'), false);
  assert.equal(await bridge('admit', reset), true);
  await cancelAndClose('reset', reset);
  assert.equal(connects, 1);
  console.log('WEBCARD ELECTRON ACCEPTANCE PASS', nativePicker ? 'native picker' : 'dialog stub; native chooser not exercised');
}

run().then(() => app.exit(0), error => {
  // Engine failures may contain fixture login URLs. Keep every secret confined
  // to stdin/RAM/private fixture files even when this process fails early.
  let message = String(error.stack || error);
  for (const secret of [fixture.endpoint.token, new URL(fixture.login).searchParams.get('login')]) {
    if (secret) message = message.split(secret).join('[fixture credential]');
  }
  console.error(message);
  app.exit(1);
});
