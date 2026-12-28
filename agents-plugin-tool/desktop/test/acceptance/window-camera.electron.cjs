'use strict';
// Opt-in native acceptance, deliberately outside test/*.test.cjs. The Go
// browser-tagged TestWindowCameraElectronAcceptance serves the real shell.
// No fake Electron, emitted before-input-event, DOM rasterizer or tab screenshot.
// Direct: pipe the fixture's one-use LoginLink on stdin and run
// WS_ELECTRON_ACCEPTANCE=1 node test/acceptance/window-camera.electron.cjs <fixture-base> [--composer-file-drop-only]
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const os = require('node:os');
const crypto = require('node:crypto');
const { execFileSync, spawnSync } = require('node:child_process');
const { EventEmitter, once } = require('node:events');
const http = require('node:http');
const { createLeaveGuard, STAY, LEAVE } = require('../../electron/leave-guard.cjs');
const { releaseDocument } = require('../../electron/close.cjs');
const { translate } = require('../../electron/i18n.cjs');
const { suiteBudgetMs, waitBudgetMs, waitUntil } = require('../../../internal/wstestutil/js/testwait.cjs');
const desktop = path.resolve(__dirname, '../..');
const repo = path.resolve(desktop, '../..');
const ARM_ONLY = 'f32d55100d'; // last preload before instant capture
const OLD = '3de23e63b4';
const hash = bytes => crypto.createHash('sha256').update(bytes).digest('hex');
const { deriveSecondaryCrop, compareSecondaryCrop } = require('./window-camera-geometry.cjs');
const { browserPages, checkBrowserCards, checkLegacyPreload } = require('./browser-cards.electron.cjs');

if (process.env.WS_ELECTRON_ACCEPTANCE !== '1') {
  console.log('SKIP real Electron acceptance: set WS_ELECTRON_ACCEPTANCE=1');
} else if (!process.versions.electron) {
  const base = process.argv[2];
  const composerOnly = process.argv[3] === '--composer-file-drop-only';
  assert(base, 'supply isolated Go page fixture URL (use TestWindowCameraElectronAcceptance)');
  const parent = process.env.WS_ELECTRON_EVIDENCE || path.join(os.tmpdir(), 'ws-camera-electron-acceptance');
  fs.mkdirSync(parent, { recursive: true });
  const out = fs.mkdtempSync(path.join(parent, 'run-'));
  const old = path.join(out, 'old');
  if (!composerOnly) {
    // Materialize only the requested historical desktop sources; no worktree,
    // checkout mutation, old frontend build, or dependency on previous evidence.
    const names = execFileSync('git', ['ls-tree', '-r', '--name-only', OLD, '--', 'agents-plugin-tool/desktop/electron'], { cwd: repo, encoding: 'utf8' }).trim().split('\n');
    for (const name of names) {
      const dest = path.join(old, name);
      fs.mkdirSync(path.dirname(dest), { recursive: true });
      fs.writeFileSync(dest, execFileSync('git', ['show', `${OLD}:${name}`], { cwd: repo }));
    }
    fs.writeFileSync(path.join(old, 'arm-only.cjs'), execFileSync('git', ['show',
      ARM_ONLY + ':agents-plugin-tool/desktop/electron/preload.cjs'], { cwd: repo }));
  }
  const binary = process.env.WS_ELECTRON_BINARY || require(path.join(desktop, 'node_modules/electron'));
  const env = { ...process.env, CAMERA_FIXTURE_LOGIN: fs.readFileSync(0, 'utf8').trim() };
  env.CAMERA_FIXTURE_COMPOSER_ONLY = composerOnly ? '1' : '0';
  delete env.ELECTRON_RUN_AS_NODE;
  for (const key of Object.keys(env)) if (/^(?:AWS_|ANTHROPIC_|OPENAI_|CODEX_|CLAUDE_)/.test(key)) delete env[key];
  const home = path.join(out, 'home');
  fs.mkdirSync(home);
  Object.assign(env, { HOME: home, XDG_CONFIG_HOME: home, XDG_CACHE_HOME: home, XDG_DATA_HOME: home });
  // An isolated Linux container may forbid Chromium sandbox namespaces. This
  // explicit test-only opt-in never changes the macOS launch or production app.
  const noSandbox = process.platform === 'linux' && process.env.WS_ELECTRON_NO_SANDBOX === '1';
  // Keep macOS Keychain out of the run: Chromium's Safe Storage would otherwise
  // prompt for the login Keychain on every launch of this unsigned binary.
  // On a live macOS desktop other apps cover these windows; Chromium's native
  // occlusion tracking then stops rAF despite backgroundThrottling=false.
  // On Windows, Chromium exits -1 silently when a URL argument is followed by
  // more positional arguments; `--` ends switch parsing so base/out/old pass.
  const electronArgs = ['--use-mock-keychain', '--password-store=basic',
    `--user-data-dir=${path.join(out, 'user-data')}`, '--disable-backgrounding-occluded-windows',
    __filename, '--', base, out, old];
  if (noSandbox) electronArgs.unshift('--no-sandbox');
  const child = spawnSync(binary, electronArgs, { cwd: desktop, env, encoding: 'utf8', timeout: suiteBudgetMs(), maxBuffer: 8 * 1024 * 1024 });
  const log = ((child.stdout || '') + (child.stderr || '') + (child.error ? String(child.error) : '')).replace(/([?&]login=)[^&\s"']+/gi, '$1[redacted]');
  fs.writeFileSync(path.join(out, 'execution.log'), log);
  fs.writeFileSync(path.join(out, 'source.json'), JSON.stringify({ head: execFileSync('git', ['rev-parse', 'HEAD'], { cwd: repo, encoding: 'utf8' }).trim(), old: OLD, armOnly: ARM_ONLY, binary, noSandbox }, null, 2));
  const artifacts = fs.readdirSync(out).filter(name => fs.statSync(path.join(out, name)).isFile()).sort();
  fs.writeFileSync(path.join(out, 'SHA256SUMS'), artifacts.map(name => `${hash(fs.readFileSync(path.join(out, name)))}  ${name}\n`).join(''));
  console.log(log);
  console.log(`EVIDENCE ${out}`);
  const complete = child.status === 0 && /ACCEPTANCE PASS \d+ named checks/.test(log) && fs.existsSync(path.join(out, 'checks.json'));
  if (!complete && child.status === 0) console.error('Electron exited without its acceptance completion marker');
  process.exitCode = complete ? 0 : 1;
} else {
  runElectron().catch(error => { console.error(error.stack); require('electron').app.exit(1); });
}

async function runElectron() {
  const { app, BrowserWindow, WebContentsView, session, ipcMain, nativeImage, screen, clipboard, ClipboardItem, Menu } = require('electron');
  const [base, out, old] = process.argv.slice(-3);
  const composerOnly = process.env.CAMERA_FIXTURE_COMPOSER_ONLY === '1';
  app.setPath('userData', path.join(out, 'user-data'));
  app.on('window-all-closed', () => {});
  await app.whenReady();
  assert.equal(process.versions.electron, '45.3.2', 'acceptance is pinned to Electron 45.3.2');
  console.log('VERSIONS', JSON.stringify(process.versions), process.platform, process.arch);
  const results = [];
  const pass = (name, detail = {}) => { results.push({ name, ...detail }); console.log('PASS', name, JSON.stringify(detail)); };
  // Any assertion gated off on a platform must be reported as not run here,
  // never passed (checks.json notRun; a non-empty list ends ACCEPTANCE INCOMPLETE).
  const notRun = [];
  const skipped = (name, reason, detail = {}) => { notRun.push({ name, reason, ...detail }); console.log('NOT-RUN', name, reason, JSON.stringify(detail)); };
  async function deadline(label, work, budget = waitBudgetMs()) {
    let timer;
    try {
      return await Promise.race([Promise.resolve().then(work), new Promise((_, reject) => {
        // testwait:allow deadline guard racing executeJavaScript/work against waitBudgetMs()
        timer = setTimeout(() => reject(new Error('stalled at ' + label)), budget);
      })]);
    } finally { clearTimeout(timer); }
  }
  const js = async (wc, source, gesture = false) => {
    try { return await deadline('executeJavaScript ' + source.slice(0, 100), () => wc.executeJavaScript(source, gesture)); }
    catch (error) { throw new Error('renderer '+wc.id+' at '+wc.getURL().split('?')[0]+': '+source.slice(0,180)+'; '+error.message); }
  };
  async function until(name, predicate) {
    let value;
    await waitUntil(name, async () => {
      try { value = await predicate(); }
      catch (error) {
        if (!error.message.includes('Render frame was disposed')) throw error;
        value = false; // initial shell redirect retires its first document
      }
      if (value) return true;
      return { ok: false, detail: `last=${JSON.stringify(value)}` };
    }, { intervalMs: 20 });
    return value;
  }
  const paint = wc => js(wc, 'new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(()=>r(true))))');
  function key(wc, mod = 'control', repeat = true, keyCode = 'A') {
    const modifiers = keyCode === 'Escape' ? [] : ['shift', mod];
    if (keyCode === 'A') shortcutAt = Math.round(performance.now());
    wc.sendInputEvent({ type: 'keyDown', keyCode, modifiers });
    if (repeat) wc.sendInputEvent({ type: 'keyDown', keyCode, modifiers: [...modifiers, 'isAutoRepeat'] });
    wc.sendInputEvent({ type: 'keyUp', keyCode, modifiers });
  }
  const nativeRead = new Map();
  async function save(wc, name) {
    const png = (await (nativeRead.get(wc.id) || wc.capturePage.bind(wc))()).toPNG();
    fs.writeFileSync(path.join(out, name + '.png'), png);
    return png;
  }
  function sample(png, x, y) {
    const image = nativeImage.createFromBuffer(png), size = image.getSize();
    const bitmap = image.toBitmap();
    const offset = (Math.round(y) * size.width + Math.round(x)) * 4;
    return [...bitmap.subarray(offset, offset + 4)]; // native BGRA
  }
  function pixel(png, x, y, expected) {
    const actual = sample(png, x, y);
    assert.equal(actual.length, 4);
    assert(actual.every((n, i) => Math.abs(n - expected[i]) <= 4), JSON.stringify({ x, y, actual, expected }));
  }
  const policy = require(path.join(desktop, 'electron/main-policy.cjs'));
  const { DASHBOARD } = require(path.join(desktop, 'electron/ipc-channels.cjs'));
  const { installNativeBridges } = require(path.join(desktop, 'electron/native-bridges.cjs'));
  const { BrowserCards } = require(path.join(desktop, 'electron/browser-cards.cjs'));
  const caps = policy.buildCaps({ shellVersion: 'acceptance', apiVersion: 1, update: false });
  // This camera fixture uses ordinary native window frames. Decline the
  // optional Linux/Windows custom-titlebar handshake explicitly, as a host
  // without that subsystem, instead of producing missing-handler errors.
  ipcMain.handle(DASHBOARD.TITLEBAR_REPORT, () => null);
  session.defaultSession.registerPreloadScript({ type: 'frame', filePath: path.join(__dirname, 'window-camera-probe.cjs') });
  const windows = [];
  const requestedSize = new Map(); // window -> requested content size (DIP)
  // The PRODUCT leave guard (electron/leave-guard.cjs) is attached to every
  // dashboard window this harness builds, as main.cjs wireContents does. Real
  // native message boxes cannot be clicked headlessly, so the dialog stub sits
  // exactly at the dialog boundary: it records each request and answers from a
  // per-test queue, defaulting to Stay so an unexpected veto never silently
  // proceeds and the step fails loudly instead.
  const leaveDialogs = [], leaveAnswers = [];
  const leaveGuard = createLeaveGuard({
    dialog: { showMessageBoxSync(first, second) {
      const window = second === undefined ? null : first, options = second === undefined ? first : second;
      leaveDialogs.push({ windowId: window ? window.id : null, title: options.title, message: options.message, buttons: options.buttons });
      return leaveAnswers.length ? leaveAnswers.shift() : STAY;
    } },
    log: line => console.log('LEAVE-GUARD', line),
    t: key => translate('en', key),
    parentFor: contents => BrowserWindow.fromWebContents(contents),
    release: contents => releaseDocument(contents),
  });
  function make(width = 1100, preload = path.join(desktop, 'electron/preload.cjs')) {
    const win = new BrowserWindow({ show: true, useContentSize: true, width, height: 720,
      webPreferences: { ...policy.webPreferences({ preload, devTools: true }), backgroundThrottling: false } });
    // Diagnostic only: a page beforeunload veto silently keeps close() from
    // completing; log it so a stalled 'closed' wait names the cause.
    win.webContents.on('will-prevent-unload', () => console.log('WILL-PREVENT-UNLOAD window', win.id));
    leaveGuard.attach(win.webContents, { view: 'acceptance window ' + win.id });
    windows.push(win);
    requestedSize.set(win, { width, height: 720 });
    return win;
  }
  let main = make();
  let secondary = composerOnly ? null : make(720);
  let wc = main.webContents;
  const tracked = () => windows.filter(win => !win.isDestroyed());
  async function step(label, work) {
    console.log('STEP', label);
    try { return await deadline(label, work); }
    catch (error) {
      const dump = await Promise.all(windows.map(async win => {
        if (win.isDestroyed()) return { destroyed: true };
        const target = win.webContents;
        const native = { id: win.id, destroyed: false, visible: win.isVisible(), focused: win.isFocused(),
          url: target.getURL().split('?')[0], loading: target.isLoading(), pid: target.getOSProcessId() };
        try {
          native.renderer = await deadline('state dump renderer ' + target.id, () => target.executeJavaScript(`({
            visibility:document.visibilityState,focus:document.hasFocus(),camera:document.querySelector('#camera')?.getAttribute('data-camera-state'),
            events:window.nativeEvents?.slice(-5).map(e=>({type:e.type,id:e.id,reason:e.reason}))})`), 2000);
        } catch (dumpError) { native.rendererError = dumpError.message; }
        return native;
      }));
      fs.writeFileSync(path.join(out, 'stall.json'), JSON.stringify({ label, error: error.message, windows: dump }, null, 2));
      throw new Error('stalled at ' + label + ': ' + error.message + '; state=' + JSON.stringify(dump));
    }
  }
  const details = e => ({ isMainWindow: e.sender === wc, isSecondaryWindow: tracked().some(w => w !== main && w.webContents === e.sender),
    isMainFrame: e.senderFrame === e.sender.mainFrame, frameUrl: e.senderFrame.url, pin: base });
  const init = e => { e.returnValue = policy.initAnswer({ ...details(e), caps }); };
  ipcMain.on(DASHBOARD.INIT, init);
  const runtime = Object.assign(new EventEmitter(), { pinned: () => ({ url: base, origin: new URL(base).origin }) });
  let cards;
  // What the page asks of the cards and what they answer, passed on unchanged
  // as main.cjs does. The system browser is a recording stand-in.
  const cardTraffic = new EventEmitter(), sentOut = [];
  const cardBridge = { handle(op, fields) { cardTraffic.emit('request', op, fields); return cards.handle(op, fields); } };
  const bridges = installNativeBridges({ ipcMain, runtime, cards: cardBridge, screen, clipboard, nativeImage, ClipboardItem, getMainWindow: () => main, getWindows: tracked, getCards: () => cards,
    isDashboardSender: e => policy.isDashboardFrame(details(e)), isAudioDuckSender: e => policy.isAudioDuckFrame(details(e)),
    isCaptureSender: e => policy.isAudioDuckFrame(details(e)) });
  function makeCards() {
    const dashboard = wc;
    return new BrowserCards({ window: main, WebContentsView, session, dashboard, dashboardUrl: () => base,
      onCameraInput: bridges.camera.cardInput, log: line => console.log('CARD', line),
      emitState: payload => {
        cardTraffic.emit('state', payload);
        if (wc === dashboard && !dashboard.isDestroyed()) dashboard.send(DASHBOARD.BROWSER_STATE, payload);
      },
      openExternal: url => { sentOut.push(url); } });
  }
  cards = makeCards();
  let reads = 0;
  const captures = new Map();
  const inputs = new Map(), inputBaseline = new Map();
  // Diagnostic only: the last navigations each window started, and when the
  // last shortcut was pressed, on the performance.now() clock.
  const navigations = new Map(), NAVIGATIONS_KEPT = 12;
  let shortcutAt = null;
  // Evidence never holds a query, fragment, foreign address or workspace path.
  function navigationPath(value) {
    try {
      const url = new URL(value);
      if (!/^https?:$/.test(url.protocol)) return url.protocol;
      if (url.origin !== new URL(base).origin) return 'other-origin';
      return url.pathname.replace(/^\/w\/.+/, '/w/[path]').slice(0, 80);
    } catch { return 'unparsed'; }
  }
  // Observe real IPC and real capturePage without changing arguments/results.
  // Tokens are used only to replay deliberately stale/cross-window replies.
  const prepared = [];
  const observePrepared = (event, payload) => prepared.push({ sender: event.sender.id, payload });
  ipcMain.on(DASHBOARD.CAMERA_PREPARED, observePrepared);
  function observe(win) {
    const target = win.webContents, original = target.capturePage.bind(target);
    nativeRead.set(target.id, original);
    inputs.set(target.id, []);
    const started = [];
    navigations.set(target.id, started);
    // Electron passes a details object, older signatures positional arguments.
    target.on('did-start-navigation', (first, url, inPage, mainFrame) => {
      started.push({ at: Math.round(performance.now()), inPage: first?.isSameDocument ?? inPage,
        mainFrame: first?.isMainFrame ?? mainFrame, path: navigationPath(first?.url ?? url) });
      if (started.length > NAVIGATIONS_KEPT) started.shift();
    });
    target.on('before-input-event', (_event, input) => inputs.get(target.id).push(input));
    target.capturePage = (...args) => {
      reads++;
      captures.set(target.id, js(target, `({focus:document.activeElement?.id, frame:document.activeElement?.tagName,
        chrome:document.documentElement.getAttribute('data-camera-chrome'),
        control:document.querySelector('#camera') ? getComputedStyle(document.querySelector('#camera')).visibility : null,
        indications:Array.from(document.querySelectorAll('#camera .wcam-dot,#camera .wcam-kbd')).map(e=>getComputedStyle(e).visibility),
        overlay:!!document.querySelector('.wcam-layer')||!!document.querySelector('iframe.sframe.on')?.contentDocument?.querySelector('.wcam-layer'), hover:document.querySelector('#native-hover')?.matches(':hover')})`));
      return original(...args);
    };
  }
  // CAMERA_READY installs one persistent listener per eligible WebContents.
  // Take the baseline after registration and keep it across reloads.
  function registered(win) {
    const target = win.webContents;
    const count = target.listenerCount('before-input-event');
    assert(count >= 2, 'input observer and persistent shortcut listener');
    if (!inputBaseline.has(target.id)) inputBaseline.set(target.id, count);
    assert.equal(count, inputBaseline.get(target.id));
  }
  observe(main);
  if (secondary) observe(secondary);
  // A CSS hover, colour patches and a magenta capture-chrome sentinel provide
  // pixel oracles. They augment the real page; the production collector,
  // status control, frozen overlay and preload remain unchanged.
  async function decorate(target) {
    await js(target, `(() => {
      document.querySelector('#native-oracle')?.remove();
      const style=document.createElement('style');
      style.textContent='#native-oracle{position:fixed;inset:auto;left:25px;top:85px;z-index:2147483647;width:200px;height:110px;background:#00ff00;pointer-events:auto}'+
        '#native-hover{position:absolute;left:40px;top:20px;width:100px;height:70px;background:#ff0000;pointer-events:auto}'+
        '#native-hover:hover{background:#0000ff}'+
        '#native-chrome{position:absolute;left:160px;top:10px;width:25px;height:25px;background:#ff00ff}'+
        'html[data-camera-chrome="hidden"] #native-chrome{visibility:hidden}';
      document.head.append(style);
      const el=document.createElement('div');el.id='native-oracle';
      el.innerHTML='<div id="native-hover" tabindex="0"></div>'+
        (window.werkschaftSecondary ? '' : '<div id="native-chrome" data-camera-chrome=""></div>');
      document.body.append(el);
    })()`);
    await paint(target);
  }
  async function ready() {
    await until('live session and production status camera', () => js(wc, `document.querySelector('#camera')?.getAttribute('data-camera')==='ready' &&
      !!document.querySelector('iframe.sframe.on')?.contentDocument?.querySelector('#ctext')?.wsc`));
  }
  // Avoid transferring every PNG when polling for an event.
  async function events() { return js(wc, 'nativeEvents.map(({type,id,reason,target})=>({type,id,reason,target}))'); }
  async function installObserver() { await js(wc, 'window.nativeEvents=[];wsWindowCamera.onEvent(e=>nativeEvents.push(e));true;'); }
  const state = () => js(wc, `document.querySelector('#camera')?.getAttribute('data-camera-state')`);
  async function focusMain() {
    app.focus({ steal: true }); main.focus(); wc.focus();
    await until('main native window focused for input', async () => {
      if (!main.isFocused()) { app.focus({ steal: true }); main.focus(); }
      const focused = await js(wc, 'document.hasFocus()');
      if (!focused) wc.focus();
      return main.isFocused() && focused;
    });
    await paint(wc);
  }
  // Runs only once a check has failed, so a passing run sends no extra IPC.
  // Element names, never values or text; paths as navigationPath() keeps them.
  async function cameraDiagnostic() {
    const native = tracked().map(win => ({ id: win.id, main: win === main, focused: win.isFocused(), visible: win.isVisible(),
      contentsFocused: win.webContents.isFocused(), loading: win.webContents.isLoading(),
      navigations: navigations.get(win.webContents.id) }));
    let renderer;
    try {
      renderer = await deadline('camera diagnostic', () => wc.executeJavaScript(`(() => {
        const name = e => e && { tag: e.tagName, id: (e.getAttribute('id') || '').slice(0, 40), cls: (e.getAttribute('class') || '').slice(0, 80),
          search: e.hasAttribute('data-settings-search') };
        const page = d => d ? { ready: d.readyState, focus: d.hasFocus(), active: name(d.activeElement) } : null;
        const settings = document.querySelector('#workflow-settings:modal #workflow-settings-card > iframe')?.contentDocument;
        return { shell: page(document), session: page(document.querySelector('iframe.sframe.on')?.contentDocument),
          settings: page(settings), section: settings?.querySelector('[data-settings-section][aria-current="true"]')?.dataset.settingsSection,
          camera: document.querySelector('#camera')?.getAttribute('data-camera-state'),
          events: window.nativeEvents?.slice(-5).map(e => ({ type: e.type, reason: e.reason })) };
      })()`), 2000);
    } catch (error) { renderer = { error: error.message.slice(0, 200) }; }
    return JSON.stringify({ now: Math.round(performance.now()), shortcutAt, native, renderer });
  }
  async function diagnosed(work) {
    try { return await work(); }
    catch (error) { throw new Error(error.message + '; camera=' + await cameraDiagnostic(), { cause: error }); }
  }
  async function clickMain(selector) {
    await focusMain();
    const point = await js(wc, `(()=>{const e=document.querySelector(${JSON.stringify(selector)}),r=e.getBoundingClientRect();
      return {x:r.x+r.width/2,y:r.y+r.height/2}})()`);
    const zoom = wc.getZoomFactor(), x = Math.round(point.x * zoom), y = Math.round(point.y * zoom);
    // A DOM .click() does not move focus out of the previous session iframe.
    // Real input gives the status button the same focus/activation as a user
    // press and avoids racing the picker's intentional iframe-blur dismissal.
    wc.sendInputEvent({ type: 'mouseMove', x, y });
    wc.sendInputEvent({ type: 'mouseDown', x, y, button: 'left', clickCount: 1 });
    wc.sendInputEvent({ type: 'mouseUp', x, y, button: 'left', clickCount: 1 });
  }
  async function pick(target) {
    await cleanCamera();
    await clickMain('#camera');
    await until('production picker lists target', () => js(wc, `!!document.querySelector('.wcam-opt[data-target="${target.id}"]')`));
    await clickMain(`.wcam-opt[data-target="${target.id}"]`);
  }
  async function arm(target) {
    await pick(target);
    await until('production status bar armed', async () => await state() === 'armed');
    return js(wc, 'nativeEvents.length');
  }
  async function hover(target) {
    const owner = BrowserWindow.fromWebContents(target);
    app.focus({ steal: true }); owner.focus(); target.focus();
    // The live editor may still own iframe focus on activation, and on an
    // in-use desktop another app can take activation back; re-assert both
    // like focusMain() does instead of relying on a single focus request.
    await until('target window active', async () => {
      if (!owner.isFocused()) { app.focus({ steal: true }); owner.focus(); }
      const focused = await js(target, 'document.hasFocus()');
      if (!focused) target.focus();
      return owner.isFocused() && focused;
    });
    assert.equal(await js(target, `document.elementFromPoint(100,125)?.id`), 'native-hover', 'top-level fixture patch wins hit testing');
    await js(target, `document.querySelector('#native-hover').focus()`);
    await until('top-level hover target focused', () => owner.isFocused() && target.isFocused());
    const zoom = target.getZoomFactor();
    target.sendInputEvent({ type: 'mouseMove', x: 4, y: 4 });
    target.sendInputEvent({ type: 'mouseMove', x: Math.round(100 * zoom), y: Math.round(125 * zoom) });
    await until('real mouse CSS hover', () => js(target, `document.querySelector('#native-hover').matches(':hover') && getComputedStyle(document.querySelector('#native-hover')).backgroundColor==='rgb(0, 0, 255)'`));
    await paint(target);
  }
  async function checkViewport(frame) {
    const layout = await js(wc, `(() => {
      const layer = document.querySelector('dialog.wcam-layer:modal');
      const img = layer.querySelector('.wcam-img');
      const rect = el => { const r = el.getBoundingClientRect(); return [r.x,r.y,r.width,r.height]; };
      const bar = document.getElementById('shell-bottom');
      const hit = (x,y) => layer.contains(document.elementFromPoint(x,y));
      const settings = document.querySelector('#workflow-settings:modal')?.getBoundingClientRect();
      return { dialog:rect(layer), image:rect(img), fit:getComputedStyle(img).objectFit,
        natural:[img.naturalWidth,img.naturalHeight], viewport:[innerWidth,innerHeight], dpr:devicePixelRatio,
        exact:[visualViewport.width,visualViewport.height],
        focus:document.activeElement === layer,
        inner:[...document.querySelectorAll('iframe.sframe')].some(f=>!!f.contentDocument?.querySelector('.wcam-layer')),
        bar:rect(bar), covered:[1,Math.floor(innerWidth/2),innerWidth-2].every(x=>
          Array.from({length:26},(_,i)=>hit(x,innerHeight-i-1)).every(Boolean)),
        aboveSettings:!settings || hit(settings.x+settings.width/2,settings.y+settings.height/2) };
    })()`);
    const [width, height] = layout.viewport;
    // innerWidth/innerHeight round the CSS viewport to integers; at a fractional
    // device scale (Windows 125%: 903 px / 1.25 = 722.4) the full-viewport modal
    // is fractional. Compare layout boxes with the exact viewport within one
    // LayoutUnit at the modal's current zoom; hit-test coverage stays exact.
    const unit = 1 / 64 / wc.getZoomFactor();
    const [exactWidth, exactHeight] = layout.exact;
    assert(Math.abs(exactWidth - width) < 1 && Math.abs(exactHeight - height) < 1, JSON.stringify(layout));
    const near = (got, want) => got.length === want.length && got.every((v, i) => Math.abs(v - want[i]) <= unit);
    assert(near(layout.dialog, [0, 0, exactWidth, exactHeight]), JSON.stringify({ dialog: layout.dialog, exact: layout.exact }));
    assert.deepEqual(layout.image, layout.dialog);
    assert.equal(layout.fit, 'contain');
    assert.equal(layout.inner, false);
    assert(layout.focus && layout.covered && layout.aboveSettings, JSON.stringify(layout));
    // At fractional zoom (0.8) the 26 CSS px bar is 20.8 DIP, which Chromium's
    // 1/64 px LayoutUnit snaps to 20.796875 (25.99609375 CSS px); the same
    // one-LayoutUnit tolerance applies.
    const barWant = [0, exactHeight - 26, exactWidth, 26];
    assert(near(layout.bar, barWant), JSON.stringify({ bar: layout.bar, want: barWant }));
    const png = Buffer.from(frame.png_base64, 'base64');
    assert.deepEqual(layout.natural, [png.readUInt32BE(16), png.readUInt32BE(20)]);
    if (frame.source === 'main') {
      assert.deepEqual(frame.viewport, { width, height });
      assert(Math.abs(width * layout.dpr - layout.natural[0]) <= 1);
      assert(Math.abs(height * layout.dpr - layout.natural[1]) <= 1);
    }
    assert.equal(await state(), 'review');
  }
  async function assertShortcut(start, target) {
    const actions = (await events()).slice(start);
    assert.deepEqual(actions.map(e => e.type), ['shortcut', 'frozen']);
    assert.equal(actions[0].target, target.id);
    // The target's capture listener, plus the review copy listener on the owner (main).
    assert.equal(target.webContents.listenerCount('before-input-event'), inputBaseline.get(target.webContents.id) + (target === main ? 2 : 1));
    assert.equal(wc.listenerCount('before-input-event'), inputBaseline.get(wc.id) + (target === main ? 2 : 1));
  }
  // Electron 45's clipboard is the async ClipboardItem API. Items read back
  // cannot be rewritten as-is, so each saved type is rebuilt from its blob.
  async function saveClipboard() {
    const items = [];
    for (const item of await clipboard.read()) {
      const record = {};
      for (const type of item.types) {
        try { record[type] = await item.getType(type); } catch {}
      }
      if (Object.keys(record).length) items.push(new ClipboardItem(record));
    }
    return items;
  }
  async function readClipboard() {
    const items = await clipboard.read();
    const types = [...new Set(items.flatMap(item => [...item.types]))];
    const imageItem = items.find(item => item.types.includes('image/png'));
    const size = imageItem
      ? nativeImage.createFromBuffer(Buffer.from(await (await imageItem.getType('image/png')).arrayBuffer())).getSize()
      : null;
    return { types, size, hasImage: await clipboard.has('image/png'), text: await clipboard.readText() };
  }
  // Review copy chords and CAMERA_COPY against the real OS clipboard, with the
  // shipped application menu (Edit > Copy accelerator) installed. This runs on
  // the live desktop, so the prior clipboard is restored on every path.
  // Relayed copy events are held at the owner frame's native send so the
  // review stays open whichever frontend generation is served.
  async function clipboardCopy() {
    const saved = await saveClipboard();
    let completed = false;
    const priorMenu = Menu.getApplicationMenu();
    const { appMenuTemplate } = require(path.join(desktop, 'electron/tray-menu.cjs'));
    const frame = wc.mainFrame, originalSend = frame.send, relayed = [];
    frame.send = function(channel, payload) {
      if (channel === DASHBOARD.CAMERA_EVENT && payload?.type === 'copy') return void relayed.push(payload);
      return originalSend.call(this, channel, payload);
    };
    try {
      Menu.setApplicationMenu(Menu.buildFromTemplate(appMenuTemplate({ platform: process.platform, updateLabel: 'Check for Updates', click: () => {}, devTools: true })));
      const mod = process.platform === 'darwin' ? 'meta' : 'control';
      const sentinel = 'ws-camera-acceptance-sentinel';
      await clipboard.writeText(sentinel);
      const start = (await events()).length;
      await pick(main);
      const capture = await frozen(start);
      await js(wc, `window.copyKeys=[];addEventListener('keydown',e=>{if(e.code==='KeyC'||e.key.toLowerCase()==='c')copyKeys.push(e.key)},true);true`);
      const devtools = wc.isDevToolsOpened();
      const inputStart = inputs.get(wc.id).length;
      const chord = shift => {
        const modifiers = shift ? [mod, 'shift'] : [mod];
        wc.sendInputEvent({ type: 'keyDown', keyCode: 'C', modifiers });
        wc.sendInputEvent({ type: 'keyUp', keyCode: 'C', modifiers });
      };
      chord(false);
      await until('bundle copy chord relayed', () => relayed.length === 1);
      chord(true);
      await until('image-only copy chord relayed', () => relayed.length === 2);
      await paint(wc);
      assert.deepEqual(relayed, [{ type: 'copy', id: capture.id, mode: 'bundle' }, { type: 'copy', id: capture.id, mode: 'image-only' }]);
      const nativeKeys = inputs.get(wc.id).slice(inputStart).filter(i => i.type === 'keyDown' && i.key.toLowerCase() === 'c');
      assert.equal(nativeKeys.length, 2, 'native before-input-event saw both chords');
      assert.deepEqual(await js(wc, 'copyKeys'), [], 'main consumed the chords before the renderer');
      assert.equal(await clipboard.readText(), sentinel, 'Edit menu Copy did not preempt the chord');
      assert.equal(wc.isDevToolsOpened(), devtools, 'Cmd/Ctrl+Shift+C did not open the inspector');
      assert.equal(await state(), 'review');

      const png = nativeImage.createFromBitmap(Buffer.alloc(64 * 48 * 4, 0x80), { width: 64, height: 48 }).toPNG();
      const text = 'Window capture acceptance [Image #1]\nNote (JSON): ""\nEnd window capture';
      const copy = payload => js(wc, `(()=>{const png=Uint8Array.from(atob('${png.toString('base64')}'),c=>c.charCodeAt(0));return wsWindowCamera.copy(${payload})})()`);
      assert.deepEqual(await copy('{png:new Uint8Array(8)}'), { ok: false, code: 'invalid-png' });
      assert.deepEqual(await copy('{png,text:"a\\u0000b"}'), { ok: false, code: 'invalid-text' });
      assert.equal(await clipboard.readText(), sentinel, 'refused copies leave the clipboard');
      assert.deepEqual(await copy(`{png,text:${JSON.stringify(text)}}`), { ok: true });
      const bundle = await readClipboard();
      assert(bundle.hasImage && bundle.size, 'bundle image readable');
      assert.deepEqual(bundle.size, { width: 64, height: 48 });
      assert.equal(bundle.text.replace(/\r\n/g, '\n'), text);
      assert(bundle.types.includes('text/plain') && bundle.types.includes('image/png'), JSON.stringify(bundle.types));
      assert.deepEqual(await copy('{png}'), { ok: true });
      const imageOnly = await readClipboard();
      assert(imageOnly.hasImage && imageOnly.size, 'image-only image readable');
      assert.deepEqual(imageOnly.size, { width: 64, height: 48 });
      assert(!imageOnly.types.includes('text/plain'), JSON.stringify(imageOnly.types));
      assert.equal(imageOnly.text, '');
      await cancelReview();
      assert.deepEqual(await copy('{png,text:"late"}'), { ok: false, code: 'unavailable' });
      assert.equal(await clipboard.readText(), '', 'no write outside review');
      pass('6.review-clipboard-copy', { mod, bundleFormats: bundle.types, imageOnlyFormats: imageOnly.types,
        crlf: bundle.text.includes('\r\n'), devtoolsOpened: wc.isDevToolsOpened() });
      completed = true;
    } finally {
      frame.send = originalSend;
      Menu.setApplicationMenu(priorMenu);
      // A restore failure must not mask the step's own assertion failure.
      try {
        if (saved.length) await clipboard.write(saved);
        else clipboard.clear();
      } catch (error) {
        clipboard.clear();
        if (completed) throw error;
        console.error('clipboard restore failed', error);
      }
    }
  }
  function press(keyCode, modifiers = []) {
    for (const type of ['keyDown', 'keyUp']) wc.sendInputEvent({ type, keyCode, modifiers });
  }
  function drag(x, y, toX, toY) {
    const zoom = wc.getZoomFactor();
    const point = (x, y) => ({ x: Math.round(x * zoom), y: Math.round(y * zoom) });
    wc.sendInputEvent({ type: 'mouseMove', ...point(x,y) });
    wc.sendInputEvent({ type: 'mouseDown', ...point(x,y), button: 'left', clickCount: 1 });
    wc.sendInputEvent({ type: 'mouseMove', ...point(toX,toY), modifiers: ['leftButtonDown'] });
    wc.sendInputEvent({ type: 'mouseUp', ...point(toX,toY), button: 'left', clickCount: 1 });
  }
  const waitFor = (label, condition) => until(label, () => js(wc, condition));
  const drawing = () => waitFor('draw mode', `!!document.querySelector('.wcam-layer[data-annotate-mode="draw"]')`);
  const receiver = `document.querySelector('iframe.sframe.on').contentDocument`;
  const capsules = receiver + ".querySelector('#ctext').wsc.snapshot().filter(r=>r.kind==='capture')";
  const settingsFrame = `document.querySelector('#workflow-settings:modal #workflow-settings-card > iframe')`;
  // A subframe navigation while the host collects cancels the capture, so the
  // settings page must have finished booting. Its config request ends in the
  // section header, or in an alert when this fixture has no config to give.
  async function settingsReady() {
    await diagnosed(() => until('settings workflow section settled', async () => !wc.isLoading() && await js(wc, `(() => {
      const page = ${settingsFrame}?.contentDocument;
      const search = page?.querySelector('[data-settings-search]');
      return page?.readyState === 'complete' && !!search?.checkVisibility({ visibilityProperty: true }) &&
        !!page.querySelector('[data-settings-section="workflow"][aria-current="true"]') &&
        !!page.querySelector('[data-settings-content] > :is(.sec-head, [role="alert"])');
    })()`)));
  }
  // On an in-use desktop a single request can lose: re-assert the window, its
  // contents, the owning iframe and the element until all of them hold focus.
  async function focusOpener(opener, name, focused) {
    await diagnosed(() => until(name + ' opener focused', async () => {
      if (main.isFocused() && await js(wc, focused)) return true;
      if (!main.isFocused()) { app.focus({ steal: true }); main.focus(); }
      wc.focus();
      await js(wc, `(e => { e?.ownerDocument.defaultView.frameElement?.focus(); e?.focus(); })(${opener})`);
      return false;
    }));
  }
  async function focusShortcut(opener, name) {
    await cleanCamera();
    await focusMain();
    await waitFor(name + ' opener ready', '!!' + opener);
    const focused = opener + ".matches(':focus') && document.hasFocus()";
    await focusOpener(opener, name, focused);
    assert.equal(await state(), 'idle');
    const start = (await events()).length;
    const before = reads;
    key(wc, process.platform === 'darwin' ? 'meta' : 'control');
    await frozen(start);
    await assertShortcut(start, main);
    assert.equal(reads - before, 1);
    if (name === 'settings') {
      assert(await js(wc, `!!document.querySelector('#workflow-settings:modal')`));
      drag(400, 260, 720, 450);
      await drawing();
      assert.equal(await js(wc, `!!document.querySelector('dialog.wcam-layer:modal .bpc-pop[data-kind="capture-note"]')`), false);
      drag(450, 340, 670, 340);
      const undo = `document.querySelector('.wcam-layer [data-annotate-action="undo"]')`;
      await waitFor('stroke enables undo', '!' + undo + '.disabled');
      press('Z', ['control']);
      await waitFor('undo reaches review', undo + '.disabled');
      await save(wc, 'settings-annotate');
    }
    press('Escape');
    await cleanCamera();
    await waitFor(name + ' focus restored', focused);
    assert.equal(await state(), 'idle');
    if (name === 'settings') {
      assert(await js(wc, `!!document.querySelector('#workflow-settings:modal')`));
      assert.equal(await js(wc, opener + '.value'), '');
    }
    assert.equal(await js(wc, capsules + '.length'), 0);
    pass('2.idle-shortcut-and-escape-' + name);
  }
  async function staleApply() {
    const start = (await events()).length;
    await pick(main);
    const capture = await frozen(start);
    assert.equal(capture.target, main.id);
    assert.deepEqual((await events()).slice(start).map(e => e.type), ['frozen']);
    drag(380, 250, 660, 440);
    await drawing();
    // Hold the real request before it is posted to the receiving window.
    // Retire the pinned generation while Apply is outstanding, then deliver
    // it after returning. A capture listener with stopImmediatePropagation on
    // the receiver did not reliably keep its own bridge listener from acking
    // under Windows Electron 45, so the shell's post itself is intercepted.
    await js(wc, `(() => {
      const target = ${receiver}.defaultView;
      const post = target.postMessage;
      target.postMessage = function hold(data, ...rest) {
        if (data?.wsShell !== 'camera-attach') return post.call(this, data, ...rest);
        target.postMessage = post;
        window.heldRequest = data;
      };
    })()`);
    press('Enter');
    await waitFor('held Apply', `!!window.heldRequest && !!document.querySelector('.wcam-layer[aria-busy="true"]')`);
    assert.equal(await js(wc, 'heldRequest.captureId'), capture.id);
    await js(wc, `WsShellHost.navigate('/s/boardsession');true`);
    // Main-shell navigation can briefly drop #camera or reject the evaluation
    // outright ("Script failed to execute") under Windows display scaling;
    // both read as "not yet" so this stays a condition wait bounded by the
    // shared waitUntil deadline. Both conditions remain required.
    await until('retired receiver', async () => {
      try {
        return await js(wc, `document.querySelector('#camera')?.dataset.camera==='nosession' &&
          document.querySelector('iframe.sframe.on')?.contentDocument?.documentElement.dataset.rid==='boardsession'`);
      } catch (error) {
        if (!error.message.includes('Script failed to execute')) throw error;
        return false;
      }
    });
    await cleanCamera();
    assert.equal(await state(), 'idle');
    await js(wc, `WsShellHost.navigate('/s/livesession');true`);
    await ready();
    await js(wc, `new Promise(resolve=>{
      const target = ${receiver}.defaultView;
      target.addEventListener('message', function barrier(e) {
        if (e.source !== window || e.data !== 'camera-drained') return;
        target.removeEventListener('message',barrier);
        resolve(true);
      });
      target.postMessage(heldRequest,location.origin);
      target.postMessage('camera-drained',location.origin);
      delete window.heldRequest;
    })`);
    assert.equal(await js(wc, capsules + '.length'), 0);
    pass('4.stale-apply-after-receiver-retirement');
  }
  async function applySecondary() {
    wc.setZoomFactor(1.25);
    secondary.webContents.setZoomFactor(1.25);
    await paint(wc);
    // Expected viewport, drag, crop rect and image size are derived from native
    // metrics (content bounds, display scale factor, work area, requested size)
    // and the applied zoom, never from renderer-measured values; a work-area
    // clamp or fractional Windows scale is followed by the derivation.
    const metrics = win => {
      const contentBounds = win.getContentBounds();
      const display = screen.getDisplayMatching(win.getBounds());
      return { contentBounds: { width: contentBounds.width, height: contentBounds.height }, scaleFactor: display.scaleFactor,
        workArea: display.workArea, requested: requestedSize.get(win) };
    };
    const zoom = wc.getZoomFactor();
    assert.equal(secondary.webContents.getZoomFactor(), zoom);
    const derived = deriveSecondaryCrop({ main: metrics(main), secondary: metrics(secondary), zoom });
    await hover(secondary.webContents);
    const start = (await events()).length;
    key(secondary.webContents);
    const capture = await frozen(start);
    await assertShortcut(start, secondary);
    const mainViewport = await js(wc, '[innerWidth,innerHeight]');
    drag(...derived.drag);
    await drawing();
    // Drop the first real reply after insertion. The shell must keep the
    // review open until the pinned composer acknowledges the retry. The drop
    // intercepts the receiver's post to the shell (window.parent.postMessage
    // resolves to this own property): a shell capture listener with
    // stopImmediatePropagation did not reliably keep the shell's own listener
    // from consuming the ack under Windows Electron 45 (run-QITsEv). The
    // native post is restored on that first ack: forwarding through this
    // shell-realm wrapper would make the shell the incumbent, so the retry
    // would arrive with e.source === shell window and be ignored (run-2Xw6aX).
    await js(wc, `(() => {
      const target = ${receiver}.defaultView;
      window.requests = [];
      window.acks = [];
      target.addEventListener('message', e => {
        if (e.origin === location.origin && e.source === window && e.data?.wsShell === 'camera-attach') requests.push(e.data);
      },true);
      addEventListener('message', e => {
        if (e.origin === location.origin && e.source === target && e.data?.wsShell === 'camera-ack') acks.push(e.data);
      },true);
      // While installed, non-ack receiver posts forwarded here arrive with the
      // shell as incumbent (e.source === shell) and are dropped by the shell's
      // source gates; nothing asserted between Enter and the first ack uses them.
      const post = window.postMessage;
      window.postMessage = function dropFirstAck(data, ...rest) {
        if (data?.wsShell !== 'camera-ack') return post.call(this, data, ...rest);
        window.postMessage = post;
        acks.push(data);
      };
    })()`);
    press('Enter');
    await waitFor('pinned frame acknowledgement', 'acks.length===1');
    const request = await js(wc, `(async()=>{
      const {captureId,requestId,rid,gen,spec} = requests[0];
      const img = await createImageBitmap(spec.image);
      const {width,height} = img;
      const ctx = new OffscreenCanvas(width,height).getContext('2d');
      ctx.drawImage(img,0,0); img.close();
      const color = (x,y) => [...ctx.getImageData(x,y,1,1).data];
      return {captureId,requestId,rid,gen,rect:spec.rect,source:spec.context.source,note:spec.note,width,height,
        corner:color(3,3),center:color(width/2,height/2)};
    })()`);
    const {captureId, requestId, rid, gen} = request;
    assert.equal(captureId, capture.id);
    assert.equal(rid, 'livesession');
    assert(Number.isSafeInteger(gen) && gen >= 0 && requestId);
    const ack = {wsShell:'camera-ack', captureId, requestId, rid, gen, ok:true, reason:''};
    assert.deepEqual(await js(wc, 'acks[0]'), ack);
    assert.equal(request.source, 'secondary');
    assert.equal(request.note, '');
    const density = await js(secondary.webContents, 'devicePixelRatio');
    const measured = { secondaryViewport: capture.viewport, mainViewport, rect: request.rect, size: [request.width, request.height] };
    const problems = compareSecondaryCrop(derived, measured);
    assert.deepEqual(problems, [], JSON.stringify({ problems, derived, measured }));
    assert(Math.abs(density - derived.density) <= 0.01, `secondary devicePixelRatio ${density} != derived ${derived.density}`);
    assert.deepEqual(request.corner, [0,255,0,255]);
    assert.deepEqual(request.center, [0,0,255,255]);
    await waitFor('bounded lost-ack retry', `!document.querySelector('.wcam-layer[aria-busy]') && !!document.querySelector('dialog.wcam-layer:modal .wcam-feedback[role="alert"]')?.textContent`);
    assert.equal(await state(), 'review');
    assert.equal(await js(wc, `!!document.querySelector('dialog.wcam-layer:modal .bpc-pop[data-kind="capture-note"]')`), false);
    assert.equal(secondary.webContents.listenerCount('before-input-event'), inputBaseline.get(secondary.webContents.id) + 1);
    press('Enter');
    await waitFor('retry acknowledged', 'acks.length===2');
    await cleanCamera();
    assert.equal(await state(), 'idle');
    assert.deepEqual(await js(wc, 'acks'), [ack,ack]);
    assert.deepEqual(await js(wc, 'requests.map(r=>r.requestId)'), [requestId,requestId]);
    assert.deepEqual(await js(wc, capsules + '.map(r=>r.payload.capture.note)'), ['']);
    assert.equal(await js(wc, `(${receiver}.activeElement === ${receiver}.querySelector('#ctext + .wsc-editor'))`), true);
    pass('4.secondary-zoom-crop-pinned-ack-retry', { rect:request.rect, density, zoom, exact:derived.exact, tolerance:derived.tolerance,
      main:{ contentBounds:derived.main.contentBounds, scaleFactor:derived.main.scaleFactor, workArea:derived.main.workArea,
        requested:derived.main.requested, clamped:derived.main.clamped },
      secondary:{ contentBounds:derived.secondary.contentBounds, scaleFactor:derived.secondary.scaleFactor, workArea:derived.secondary.workArea,
        requested:derived.secondary.requested, clamped:derived.secondary.clamped },
      derived:{ drag:derived.drag, rect:derived.rect, size:derived.size, density:derived.density,
        secondaryViewport:derived.secondaryViewport, mainViewport:derived.mainViewport }, measured });
    wc.setZoomFactor(1);
    secondary.webContents.setZoomFactor(1);
  }
  // Attributes a page beforeunload veto without touching product code: lists
  // each realm's beforeunload listeners over CDP and invokes each one alone
  // with a synthetic cancelable event, plus the realm's visible draft state.
  async function beforeunloadEvidence(target) {
    const dbg = target.debugger, contexts = [], scripts = new Map();
    const onMessage = (_event, method, params) => {
      if (method === 'Runtime.executionContextCreated') contexts.push(params.context);
      if (method === 'Debugger.scriptParsed') scripts.set(params.scriptId, params.url);
    };
    dbg.attach('1.3');
    dbg.on('message', onMessage);
    try {
      await dbg.sendCommand('Runtime.enable');
      await dbg.sendCommand('Debugger.enable');
      const frames = [];
      for (const context of contexts.filter(c => c.auxData?.isDefault)) {
        const { result: win } = await dbg.sendCommand('Runtime.evaluate', { expression: 'window', contextId: context.id, objectGroup: 'veto' });
        // handler objects are only returned when an objectGroup is named.
        const { listeners } = await dbg.sendCommand('DOMDebugger.getEventListeners', { objectId: win.objectId, objectGroup: 'veto' });
        const handlers = [];
        for (const listener of listeners.filter(l => l.type === 'beforeunload')) {
          const { result } = await dbg.sendCommand('Runtime.callFunctionOn', { objectId: listener.handler.objectId, returnByValue: true,
            functionDeclaration: `function(){const e=new Event('beforeunload',{cancelable:true});let r;try{r=this.call(window,e)}catch(x){return {error:String(x)}}return {vetoed:e.defaultPrevented||typeof r==='string'}}` });
          handlers.push({ script: scripts.get(listener.scriptId) || listener.scriptId, line: listener.lineNumber + 1, column: listener.columnNumber + 1,
            source: String(listener.handler.description || '').slice(0, 160), ...result.value });
        }
        const { result: draft } = await dbg.sendCommand('Runtime.evaluate', { contextId: context.id, returnByValue: true, awaitPromise: true, expression: `(async()=>{
          const out={url:location.href.split('?')[0]};
          try{const c=document.querySelector('#ctext');if(c){out.composerText=String(c.value||'').slice(0,200);out.composerTextLength=String(c.value||'').length;
            out.capsules=c.wsc?.snapshot?.().map(r=>r.kind)||null;}}catch(x){out.composerError=String(x)}
          try{if(window.ExtDockHub?.hasUnsavedDrafts)out.extDockUnsaved=!!window.ExtDockHub.hasUnsavedDrafts()}catch(x){out.extDockError=String(x)}
          try{if(window.WsPreview?.hasDirty)out.previewDirty=!!window.WsPreview.hasDirty()}catch(x){}
          try{if(window.wsPrepareSessionLeave){const s=await window.wsPrepareSessionLeave({status:true});out.draft={saved:s.saved,needsDecision:s.needsDecision,answerKeys:Object.keys(s.answers||{})}}}catch(x){out.draftError=String(x)}
          return out})()` });
        frames.push({ ...draft.value, handlers });
      }
      return frames;
    } finally {
      dbg.removeListener('message', onMessage);
      dbg.detach();
    }
  }
  const stillOpen = stage => stage === 'frozen' ? 'review' : 'armed';
  // Only the drafts leaveGuard (rail.js leaveGuard, registered at
  // dashboard-drafts-recovery.js:415) may veto the confirmed-Leave close; any
  // other vetoing beforeunload handler (e.g. a new camera hold) fails here.
  function knownVeto(frames) {
    const unknown = frames.flatMap(f => f.handlers.filter(h => h.vetoed && !h.source.includes('if (!holds()) return undefined;')));
    assert.deepEqual(unknown, [], 'unexpected beforeunload veto source');
  }
  async function frozen(start) {
    const ev = await diagnosed(() => until('native frozen event', async () => (await events()).slice(start).find(e => e.type !== 'shortcut')));
    if (ev.type !== 'frozen') assert.fail(`expected frozen, got ${ev.type} (${ev.reason}); camera=${await cameraDiagnostic()}`);
    await until('outer modal ready', () => js(wc, `!!document.querySelector('dialog.wcam-layer:modal[data-ready]')`));
    const frame = await js(wc, `nativeEvents.slice(${start}).find(e=>e.type==='frozen').frame`);
    await checkViewport(frame);
    return frame;
  }
  async function cleanCamera() {
    await until('native capture listeners released', () => tracked().every(w => w.webContents.listenerCount('before-input-event') === inputBaseline.get(w.webContents.id)));
    await until('frozen overlays released from active and parked receivers', () => js(wc,
      `!document.querySelector('.wcam-layer') && Array.from(document.querySelectorAll('iframe.sframe')).every(f=>!f.wsCameraApply && !f.contentDocument?.querySelector('.wcam-layer'))`));
  }
  async function cancelReview() {
    await clickMain('dialog.wcam-layer .wcam-x');
    await until('review closed and host released', async () => await state() === 'idle');
    await cleanCamera();
  }
  async function noFreezeSince(start, count) {
    // Drain the target input queue at a positive renderer round-trip boundary.
    await paint(wc);
    assert.equal((await events()).slice(start).filter(e => e.type === 'frozen').length, count);
  }
  try {
    console.log('STEP load real shell');
    await main.loadURL(process.env.CAMERA_FIXTURE_LOGIN || base + '/s/livesession');
    delete process.env.CAMERA_FIXTURE_LOGIN;
    if (secondary) await secondary.loadURL(base + '/s/livesession');
    console.log('STEP await production camera');
    await ready();
    await step('live composer binary drop', () => require('./composer-file-drop.cjs')({
      wc, out, receiver, js, waitFor, paint, save, pass
    }));
    if (!composerOnly) await checkCamera();
  } finally {
    cards.closeAll(); bridges.dispose(); ipcMain.removeListener(DASHBOARD.INIT, init);
    ipcMain.removeListener(DASHBOARD.CAMERA_PREPARED, observePrepared);
    for (const win of tracked()) win.destroy();
  }

  if (composerOnly) {
    assert.deepEqual(results.map(r => r.name), ['composer.binary-drop-local-mention']);
    return finish();
  }

  async function checkCamera() {
    await focusMain();
    await installObserver();
    await decorate(wc); await decorate(secondary.webContents);
    const targets = await until('main and secondary handshake', async () => {
      const list = await js(wc, 'wsWindowCamera.list()');
      return list.length === 2 && list;
    });
    assert.deepEqual(targets.map(t => [t.id, t.source]), [[main.id, 'main'], [secondary.id, 'secondary']]);
    assert.deepEqual(await js(secondary.webContents, 'Object.keys(wsWindowCamera)'), ['onCollect']);
    registered(main); registered(secondary);
    assert.equal(await js(wc, 'typeof wsWindowCamera.capture'), 'function');
    pass('1.target-list-and-real-preloads', { targets });
    const unsupported = make(); observe(unsupported);
    await unsupported.loadURL('about:blank');
    assert(!(await js(wc, 'wsWindowCamera.list()')).some(t => t.id === unsupported.id));
    assert.equal(await js(wc, `wsWindowCamera.arm('unsupported',${unsupported.id})`, true), false);
    unsupported.destroy(); await cleanCamera();
    pass('1.unsupported-target-rejected');
    await focusShortcut(receiver + ".querySelector('#ctext + .wsc-editor')", 'session');
    await focusShortcut("document.querySelector('#gear')", 'shell');
    // Account, the default section, shows no search box: open one that does.
    await js(wc, "wsOpenSettings('/settings?section=workflow')");
    await settingsReady();
    await focusShortcut(settingsFrame + "?.contentDocument?.querySelector('[data-settings-search]')", 'settings');
    // Reload with the prior modal still open and require a fresh handshake.
    wc.reload(); await once(wc, 'did-finish-load'); await ready(); await installObserver();
    await decorate(wc);
    registered(main);
    for (const [source, win] of [['main', main], ['secondary', secondary]]) {
      for (const zoom of [0.8, 1, 1.25]) {
        const target = win.webContents;
        win.focus();
        target.setZoomFactor(zoom); await paint(target);
        await cleanCamera();
        const start = await js(wc, 'nativeEvents.length');
        const name = `${source}-z${zoom}`;
        await hover(target);
        const size = await js(target, '({width:innerWidth,height:innerHeight,density:devicePixelRatio})');
        const before = reads;
        // A real Electron input event enters the shipping before-input-event
        // handler. The repeated keyDown is a native auto-repeat, not an emit.
        const mod = zoom === 1 && process.platform === 'darwin' ? 'meta' : 'control';
        const inputStart = inputs.get(target.id).length;
        key(target, mod);
        const frame = await frozen(start);
        await assertShortcut(start, win);
        assert.equal(reads - before, 1, 'one capturePage per press including auto-repeat');
        const nativeKeys = inputs.get(target.id).slice(inputStart).filter(i => i.type === 'keyDown' && i.key.toLowerCase() === 'a');
        assert(nativeKeys.some(i => !i.isAutoRepeat) && nativeKeys.some(i => i.isAutoRepeat), 'native before-input-event received press and autorepeat');
        assert(nativeKeys.every(i => i.shift && (mod === 'meta' ? i.meta : i.control)));
        assert.equal(frame.source, source); assert.equal(frame.target, win.id);
        assert.deepEqual(frame.viewport, { width: size.width, height: size.height });
        assert(frame.snapshot, 'real bounded DOM metadata accompanies native pixels');
        const observation = await captures.get(target.id);
        assert.equal(observation.focus, 'native-hover', 'focus retained until readback');
        assert(observation.hover);
        assert.equal(observation.overlay, false, 'no frozen overlay exists at native readback');
        assert(!JSON.stringify(frame.snapshot).includes('native-chrome'), 'capture chrome excluded from metadata');
        if (source === 'main') {
          assert.equal(observation.chrome, 'hidden'); assert.equal(observation.control, 'hidden');
          assert(observation.indications.length >= 2 && observation.indications.every(v => v === 'hidden'));
        }
        const png = Buffer.from(frame.png_base64, 'base64'), density = size.density;
        assert(Math.abs(png.readUInt32BE(16) - size.width * density) <= 1);
        assert(Math.abs(png.readUInt32BE(20) - size.height * density) <= 1);
        pixel(png, 30 * density, 90 * density, [0, 255, 0, 255]);
        pixel(png, 100 * density, 125 * density, [255, 0, 0, 255]);
        pixel(png, 195 * density, 105 * density, [0, 255, 0, 255]); // chrome sentinel absent
        fs.writeFileSync(path.join(out, name + '-captured.png'), png);
        await save(wc, name + '-frozen-overlay');
        // Repeat while review is open must not recapture.
        key(target, mod); await noFreezeSince(start, 1); assert.equal(reads - before, 1);
        await js(target, `document.querySelector('#native-hover').style.background='#ffff00'`);
        target.sendInputEvent({ type: 'mouseMove', x: 4, y: 4 });
        await paint(target);
        assert.equal(await js(target, `document.querySelector('#native-hover').matches(':hover')`), false);
        const retained = await js(wc, `nativeEvents.slice(${start}).find(e=>e.type==='frozen').frame`);
        assert.equal(hash(Buffer.from(retained.png_base64, 'base64')), hash(png));
        const overlay = await js(wc, `(async()=>{const d=document;
          const i=d.querySelector('.wcam-layer img');const c=d.createElement('canvas');c.width=i.naturalWidth;c.height=i.naturalHeight;
          c.getContext('2d').drawImage(i,0,0);return Array.from(c.getContext('2d').getImageData(${Math.round(100 * density)},${Math.round(125 * density)},1,1).data)})()`);
        assert.deepEqual(overlay, [0, 0, 255, 255], 'displayed frozen image retains hover pixels after live mutation');
        await cancelReview();
        // The outer modal covers even the high-z-index main-window sentinel.
        await paint(target);
        const live = await save(target, name + '-live-mutated');
        pixel(live, 100 * density, 125 * density, [0, 255, 255, 255]);
        await js(target, `document.querySelector('#native-hover').style.background=''`);
        pass(`1.native-pixels-${name}`, { mod, viewport: frame.viewport, density, png: [png.readUInt32BE(16), png.readUInt32BE(20)], nativeReads: reads - before });
        pass(`2.hover-shortcut-single-freeze-${name}`, { nativeKeyDowns: nativeKeys.length, autorepeat: true, focus: observation.focus, overlayRetained: true });
      }
    }
    wc.setZoomFactor(1);
    await focusMain();
    await step('review clipboard copy', clipboardCopy);
    await focusMain();
    await step('current picker and stale Apply', staleApply);
    await step('secondary Apply', applySecondary);
    await focusMain();
    // The card uses the production class with the exact main.cjs callback.
    const cardURL = 'https://camera-card.invalid/';
    const partition = session.fromPartition('persist:ws-browser');
    const pages = browserPages();
    await partition.protocol.handle('https', request => pages.respond(request) || new Response('<!doctype html><input id="card-focus" value="preload-less card">', { headers: { 'content-type': 'text/html' } }));
    assert(cards.handle('open', { id: 'native-card', url: cardURL, visible: true, bounds: { x: 350, y: 150, w: 320, h: 170 } }));
    const card = await until('real card WebContentsView', () => main.contentView.children.find(v => v.webContents && v.webContents !== wc));
    await until('real card loaded', () => !card.webContents.isLoading() && card.webContents.getURL() === cardURL);
    assert.equal(await js(card.webContents, 'typeof wsWindowCamera'), 'undefined');
    assert.equal(await js(card.webContents, 'typeof require'), 'undefined');
    const cardStart = (await events()).length;
    card.webContents.focus();
    await js(card.webContents, `document.querySelector('#card-focus').focus()`);
    await until('card focused for native shortcut', () => cards.focusedContents() === card.webContents);
    const cardReads = reads;
    key(card.webContents);
    await frozen(cardStart);
    await assertShortcut(cardStart, main);
    assert.equal(reads - cardReads, 1);
    assert.equal(card.getVisible(), false, 'card suppressed during real review');
    await save(wc, 'browser-card-frozen-overlay');
    await cancelReview();
    assert.equal(card.getVisible(), true, 'card restored after cancel');
    cards.handle('close', { id: 'native-card' });
    await until('card retired', () => cards.ids().length === 0);
    pass('3.browser-card-attached-forwarding', { behaviour: 'focused preload-less WebContentsView forwards to idle main; suppressed during review, restored after cancel' });

    const cardContext = () => ({ main, wc, cards, pages, traffic: cardTraffic, external: sentOut,
      js, until, paint, pixel, press, focusMain, cancelReview, step, pass, skipped, receiver,
      savePng: (name, png) => fs.writeFileSync(path.join(out, name + '.png'), png),
      async freeze() {
        const from = (await events()).length;
        key(wc);
        return frozen(from);
      } });
    await checkBrowserCards(cardContext());

    // Exercise the real arm fallback using the unmodified historical
    // preload. Modern picker selections and idle shortcuts capture instantly.
    cards.closeAll();
    main.destroy();
    main = make(1100, path.join(old, 'arm-only.cjs'));
    wc = main.webContents;
    cards = makeCards();
    observe(main);
    await main.loadURL(base + '/s/livesession');
    await ready(); await installObserver(); registered(main);
    assert.equal(await js(wc, 'typeof wsWindowCamera.capture'), 'undefined');
    pass('2.legacy-arm-only-preload', { preload: ARM_ONLY });
    await checkLegacyPreload(cardContext());
    await focusMain();
    let before = reads;
    let start = await arm(main);
    const devWindow = new BrowserWindow({ show: true, width: 850, height: 600, webPreferences: { sandbox: true, contextIsolation: true, nodeIntegration: false } });
    wc.setDevToolsWebContents(devWindow.webContents);
    wc.openDevTools({ mode: 'detach', activate: true });
    const dev = devWindow.webContents;
    await until('real DevTools frontend loaded', () => dev.getURL().startsWith('devtools://'));
    console.log('DEVTOOLS', dev.getURL(), 'native=', devWindow.isFocused(), 'inspector=', wc.isDevToolsOpened());
    let devInputs = 0;
    dev.on('before-input-event', () => devInputs++);
    await until('DevTools document ready', () => js(dev, `document.readyState==='complete'`));
    devWindow.focus(); dev.focus();
    await until('DevTools contents focused', () => devWindow.isFocused() && dev.isFocused());
    await js(dev, `window.cameraDevKeys=0;document.addEventListener('keydown',()=>cameraDevKeys++,true);true;`);
    key(dev);
    await until('real DevTools input delivery', async () => devInputs > 0 || await js(dev, 'cameraDevKeys>0'));
    console.log('DEVTOOLS input', devInputs, await js(dev, 'cameraDevKeys'));
    await noFreezeSince(start, 0); assert.equal(reads, before);
    wc.closeDevTools(); devWindow.destroy(); main.focus(); wc.focus(); key(wc, 'control', false, 'Escape');
    await until('Esc cancels native arm', async () => await state() === 'idle');
    pass('2.devtools-ignore-shortcut'); pass('4.escape-cancel');

    start = await arm(main); await js(wc, `document.querySelector('#camera').click()`, true);
    await until('status control cancels arm', async () => await state() === 'idle');
    before = reads; key(wc); await noFreezeSince(start, 0); assert.equal(reads, before);
    pass('4.status-control-cancel-cleans-listener');
    for (const stage of ['armed', 'frozen']) {
      start = await step('source close arm ' + stage, () => arm(secondary));
      if (stage === 'frozen') { key(secondary.webContents); await step('source close freeze', () => frozen(start)); }
      const sourceClosed = once(secondary, 'closed');
      // The close must complete with no beforeunload veto and so no leave
      // dialog. A veto is recorded as evidence and fails the step.
      const vetoed = new Promise(resolve => secondary.webContents.once('will-prevent-unload', () => resolve('veto')));
      // Zero-dialog asserts bind only for 'frozen' (its key() input gives the frame sticky activation); 'armed' gets no click, which could pick a capture.
      const dialogsBefore = leaveDialogs.length;
      // A post-veto probe finds every listener quiet (a transient hold), so
      // the frozen stage also probes each listener just before close().
      if (stage === 'frozen') {
        const preClose = await step('beforeunload pre-close evidence', () => beforeunloadEvidence(secondary.webContents));
        fs.writeFileSync(path.join(out, 'beforeunload-preclose.json'), JSON.stringify(preClose, null, 2));
        console.log('BEFOREUNLOAD-PRECLOSE', JSON.stringify(preClose.map(f => ({ url: f.url, composerText: f.composerText, vetoing: f.handlers.filter(h => h.vetoed) }))));
        knownVeto(preClose);
      }
      // The probe must not have cancelled the camera: the cancel asserted
      // below has to come from the source close itself.
      assert.equal(await state(), stillOpen(stage), 'camera still ' + stage + ' just before source close');
      secondary.close();
      if (await step('source closed or vetoed ' + stage, () => Promise.race([sourceClosed.then(() => 'closed'), vetoed])) === 'veto') {
        const unloadVeto = await step('beforeunload veto evidence', () => beforeunloadEvidence(secondary.webContents));
        fs.writeFileSync(path.join(out, 'beforeunload-veto.json'), JSON.stringify(unloadVeto, null, 2));
        console.log('BEFOREUNLOAD-VETO', JSON.stringify(unloadVeto));
        knownVeto(unloadVeto);
        assert.fail('source close ' + stage + ' met a beforeunload veto; evidence in beforeunload-veto.json');
      }
      await step('source closed ' + stage, () => sourceClosed);
      await until('source close cancels ' + stage, async () => await state() === 'idle');
      assert(!(await js(wc, 'wsWindowCamera.list()')).some(t => t.source === 'secondary'));
      assert.equal(leaveDialogs.length, dialogsBefore, 'source close ' + stage + ' requested a leave dialog');
      pass('4.source-close-' + stage, { leaveDialogs: 0 });
      secondary = make(); observe(secondary);
      await step('replacement secondary load ' + stage, () => secondary.loadURL(base + '/s/livesession'));
      await until('replacement secondary ready', async () => (await js(wc, 'wsWindowCamera.list()')).length === 2);
      registered(secondary);
      await step('replacement secondary decorate ' + stage, () => decorate(secondary.webContents));
    }
    for (const stage of ['armed', 'frozen']) {
      start = await step('navigation arm ' + stage, () => arm(secondary));
      if (stage === 'frozen') { key(secondary.webContents); await step('navigation freeze', () => frozen(start)); }
      assert.equal(await state(), stillOpen(stage), 'camera still ' + stage + ' just before navigation');
      const navDialogs = leaveDialogs.length;
      await step('navigation load ' + stage, () => secondary.loadURL(base + '/s/livesession?navigation=' + stage));
      assert.equal(leaveDialogs.length, navDialogs, 'navigation ' + stage + ' requested a leave dialog');
      await until('navigation cancels ' + stage, async () => await state() === 'idle');
      await until('navigated secondary ready', async () => (await js(wc, 'wsWindowCamera.list()')).length === 2);
      pass('4.renderer-navigation-' + stage);
    }
    start = await step('reload arm main', () => arm(main));
    assert.equal(await state(), 'armed', 'camera still armed just before reload');
    const reloaded = once(wc, 'did-finish-load');
    const reloadDialogs = leaveDialogs.length;
    wc.reload(); await step('main reload', () => reloaded); await step('ready after reload', ready); await installObserver();
    assert.equal(leaveDialogs.length, reloadDialogs, 'main reload requested a leave dialog');
    assert.equal(await state(), 'idle');
    registered(main); await decorate(wc);
    pass('4.main-renderer-reload');
    for (const stage of ['armed', 'frozen']) {
      start = await arm(main);
      if (stage === 'frozen') { key(wc); await frozen(start); }
      // Exercise the shell's real receiver-retirement path, including its
      // generation bump, instead of externally deleting a managed DOM node.
      await js(wc, `WsShellHost.navigate('/s/boardsession');true;`);
      await until('lost receiving session cancels ' + stage, async () => await state() === 'idle');
      before = reads; key(wc); await noFreezeSince(start, stage === 'frozen' ? 1 : 0); assert.equal(reads, before);
      pass('4.lost-receiving-session-' + stage);
      await step('return to live receiver after ' + stage, () => js(wc, `WsShellHost.navigate('/s/livesession');true;`));
      await step('ready after lost receiver ' + stage, ready);
    }

    // Actual raw IPC from a different tracked window. Its production preload
    // remains loaded; a test-only isolated-world probe imports Electron IPC
    // solely to send stale data unavailable through the public page API.
    const oldReply = prepared[0].payload;
    start = await step('stale-reply arm main', () => arm(main));
    const secondaryWC = secondary.webContents;
    async function sendStale(payload) {
      let acknowledged = false;
      const ack = (event, reply) => {
        if (event.sender === secondaryWC && reply?.id === payload.id && reply.token === payload.token) acknowledged = true;
      };
      ipcMain.on('camera-acceptance:stale-sent', ack);
      try {
        secondaryWC.send('camera-acceptance:stale', payload);
        await until('foreign renderer acknowledged stale IPC', () => acknowledged);
      } finally { ipcMain.removeListener('camera-acceptance:stale-sent', ack); }
    }
    await step('old stale reply acknowledged', () => sendStale(oldReply));
    // Its ordered IPC acknowledgement proves both foreign replies reached
    // main. No secondary pixels change here. Xvfb can stop rAF for this
    // occluded, unfocused window despite visibilityState=visible and
    // backgroundThrottling=false; waiting for its paint adds no evidence.
    await step('paint main before stale freeze', () => paint(wc));
    assert.equal(await step('state before stale freeze', state), 'armed');
    let forgedWhileCollecting = false;
    let transportError;
    const frame = wc.mainFrame, originalSend = frame.send;
    // Gate only this one native transport send after production enters
    // collecting. Blocking a renderer with sendSync can deadlock a same-site
    // secondary sharing its process. Both replies use real renderer IPC here;
    // the unchanged production collect message is delivered after the foreign
    // reply is observed. No result, geometry or pixels are substituted.
    frame.send = function(channel, payload) {
      if (channel !== DASHBOARD.CAMERA_COLLECT) return originalSend.call(this, channel, payload);
      frame.send = originalSend;
      step('current-token foreign reply before collect delivery', () => sendStale({ ...payload, width: 1, height: 1, density: 1 })).then(() => {
        forgedWhileCollecting = true;
        originalSend.call(frame, channel, payload);
      }).catch(error => { transportError = error; });
    };
    let valid;
    try {
      before = reads; key(wc); valid = await step('frozen after stale reply', () => frozen(start));
      if (transportError) throw transportError;
    } finally { frame.send = originalSend; }
    assert(forgedWhileCollecting, 'cross-window reply sent while actual target was collecting');
    assert.notEqual(valid.id, oldReply.id); assert.equal(reads - before, 1);
    assert(valid.snapshot, 'foreign snapshot cannot replace the real snapshot');
    await step('cancel review after stale reply', cancelReview); pass('4.stale-cross-window-reply-rejected', {
      exactCurrentTokenWrongSender: true, sharedRendererProcess: wc.getOSProcessId() === secondaryWC.getOSProcessId(),
    });
    start = await step('runtime-loss arm main', () => arm(main)); runtime.emit('lost');
    await step('runtime loss releases native state', () => until('runtime loss releases native state', async () => await state() === 'idle'));
    await step('runtime-loss clean camera', cleanCamera);
    pass('4.runtime-receiver-loss');

    // 7. Product leave guard (leave-guard.cjs) on the secondary window. The
    // dialog stub answers Stay unless a test queues Leave, so a veto that a
    // step did not expect never proceeds silently.
    const draftField = receiver + ".querySelector('#ctext')";
    const setComposer = (target, text) => js(target, `(() => { const f = ${draftField}; f.value = ${JSON.stringify(text)}; f.setSelectionRange(f.value.length, f.value.length); return f.value; })()`);
    const sessionSaved = target => until('session draft saved', () => js(target, `(async()=>{const w=document.querySelector('iframe.sframe.on')?.contentWindow;
      if(!w||typeof w.wsPrepareSessionLeave!=='function')return false;
      const s=await w.wsPrepareSessionLeave({status:true});return s.saved===true})()`));
    async function freshSecondary(label) {
      // Retire the previous secondary first (destroy skips beforeunload) so
      // exactly one secondary target is listed again.
      if (secondary && !secondary.isDestroyed()) {
        const retired = once(secondary, 'closed');
        secondary.destroy();
        await step(label + ' retire previous secondary', () => retired);
      }
      await until(label + ' previous secondary unlisted', async () => (await js(wc, 'wsWindowCamera.list()')).length === 1);
      secondary = make(720); observe(secondary);
      await step(label + ' load', () => secondary.loadURL(base + '/s/livesession'));
      await until(label + ' ready', async () => (await js(wc, 'wsWindowCamera.list()')).length === 2);
      registered(secondary);
      await step(label + ' decorate', () => decorate(secondary.webContents));
      await until(label + ' composer ready', () => js(secondary.webContents, `!!${receiver}.querySelector('#grid:not([inert]) #ctext')`));
      return secondary;
    }
    const interactive = target => js(target, `document.documentElement.inert===false && ${receiver}.documentElement.inert!==true`);
    // Chromium ignores a beforeunload veto from a frame without sticky user
    // activation, and js() runs without a gesture: real input on the session
    // composer activates its frame, so each close/navigation below reaches
    // the guard. The click queues a debounced draft save; it is settled
    // before the scenario sets its own content (with no input event).
    const activated = target => js(target, receiver + '.defaultView.navigator.userActivation.hasBeenActive');
    async function activateSession(target, label) {
      const point = await js(target, `(()=>{const f=document.querySelector('iframe.sframe.on'),d=f.contentDocument;
        const e=[d.querySelector('#ctext'),d.querySelector('#ctext + .wsc-editor')].find(x=>x&&x.getBoundingClientRect().width>0);
        if(!e)return null;const o=f.getBoundingClientRect(),r=e.getBoundingClientRect();
        return {x:o.x+f.clientLeft+r.x+r.width/2,y:o.y+f.clientTop+r.y+r.height/2}})()`);
      assert(point, label + ': the session composer has a laid-out rect');
      const zoom = target.getZoomFactor(), x = Math.round(point.x * zoom), y = Math.round(point.y * zoom);
      target.sendInputEvent({ type: 'mouseMove', x, y });
      target.sendInputEvent({ type: 'mouseDown', x, y, button: 'left', clickCount: 1 });
      target.sendInputEvent({ type: 'mouseUp', x, y, button: 'left', clickCount: 1 });
      await until(label + ' session frame activated', () => activated(target));
      await sessionSaved(target);
    }
    const assertActivated = async (target, label) =>
      assert.equal(await activated(target), true, label + ': the session frame has sticky user activation');
    {
      let mark = leaveDialogs.length;
      await freshSecondary('leave-guard same-content');
      const target = secondary.webContents;
      await setComposer(target, 'leave-guard committed');
      await activateSession(target, 'leave-guard same-content');
      // Selection-only change: the in-flight save carries the committed content.
      await js(target, `(() => { const f = ${draftField}; f.setSelectionRange(0, 5); return true; })()`);
      await assertActivated(target, 'leave-guard same-content close');
      const closed = once(secondary, 'closed');
      secondary.close();
      await step('leave-guard same-content closed', () => closed);
      assert.equal(leaveDialogs.length, mark, 'same-content close requested a leave dialog');
      pass('7.leave-guard-same-content-close', { dialogs: 0 });

      await freshSecondary('leave-guard held-close');
      const held = secondary.webContents;
      await activateSession(held, 'leave-guard held-close');
      mark = leaveDialogs.length;
      // No input event: no debounce is queued, beforeunload's own saveDraft
      // starts the write, which is the deterministic veto.
      await setComposer(held, 'leave-guard stay text');
      await assertActivated(held, 'leave-guard held-close stay');
      leaveAnswers.push(STAY);
      secondary.close();
      await until('leave-guard held-close dialog', () => leaveDialogs.length === mark + 1);
      assert(!secondary.isDestroyed(), 'Stay kept the window open');
      await until('leave-guard held-close interactive', () => interactive(held));
      assert.equal(await js(held, `${draftField}.value`), 'leave-guard stay text');
      assert.equal(leaveDialogs.length, mark + 1);
      assert.equal(leaveDialogs[mark].windowId, secondary.id);
      await activateSession(held, 'leave-guard held-close after stay');
      await setComposer(held, 'leave-guard leave text');
      await assertActivated(held, 'leave-guard held-close leave');
      leaveAnswers.push(LEAVE);
      const closedAfterLeave = once(secondary, 'closed');
      secondary.close();
      await step('leave-guard held-close leave', () => closedAfterLeave);
      assert.equal(leaveDialogs.length, mark + 2, 'Leave closed after exactly one more dialog');
      assert.equal(leaveAnswers.length, 0, 'every queued answer was consumed');
      pass('7.leave-guard-held-close-stay-then-leave', { dialogs: leaveDialogs.slice(mark).map(d => ({ title: d.title, message: d.message, buttons: d.buttons })) });

      await freshSecondary('leave-guard held-navigation');
      const nav = secondary.webContents, navUrl = nav.getURL();
      await activateSession(nav, 'leave-guard held-navigation');
      mark = leaveDialogs.length;
      await setComposer(nav, 'leave-guard nav stay text');
      await assertActivated(nav, 'leave-guard held-navigation stay');
      leaveAnswers.push(STAY);
      let aborted = null;
      await secondary.loadURL(base + '/s/livesession?leave=1').catch(error => { aborted = error; });
      assert(aborted, 'Stay aborts the navigation');
      assert.match(String(aborted.code || aborted.message), /ERR_ABORTED/);
      assert.equal(leaveDialogs.length, mark + 1);
      assert.equal(nav.getURL(), navUrl, 'Stay left the URL unchanged');
      await until('leave-guard held-navigation interactive', () => interactive(nav));
      assert.equal(await js(nav, `${draftField}.value`), 'leave-guard nav stay text');
      await activateSession(nav, 'leave-guard held-navigation after stay');
      await setComposer(nav, 'leave-guard nav leave text');
      await assertActivated(nav, 'leave-guard held-navigation leave');
      leaveAnswers.push(LEAVE);
      await step('leave-guard held-navigation leave', () => secondary.loadURL(base + '/s/livesession?leave=1'));
      assert.equal(leaveDialogs.length, mark + 2, 'Leave navigated after exactly one more dialog');
      assert(nav.getURL().includes('leave=1'), 'Leave completed the navigation');
      assert.equal(leaveAnswers.length, 0);
      pass('7.leave-guard-held-navigation-stay-then-leave', { dialogs: leaveDialogs.slice(mark).map(d => d.message) });

      // Leave the shared session draft clean for later runs.
      await until('leave-guard navigated composer ready', () => js(nav, `!!${receiver}.querySelector('#grid:not([inert]) #ctext')`));
      await setComposer(nav, '');
      await sessionSaved(nav);
      assert.equal(await js(nav, `${draftField}.value`), '');
      assert.equal(leaveAnswers.length, 0);
    }
  }

  // Peer matrix deliberately uses minimal pages so exact old rect pixels can
  // be compared independently of current dashboard markup.
  const capsJS = fs.readFileSync(path.resolve(desktop, '../internal/wsdashboard/assets/dashboard-desktop-caps.js'));
  const server = http.createServer((req, res) => {
    if (req.url === '/camera.mjs') { res.setHeader('content-type', 'text/javascript'); res.end(fs.readFileSync(path.resolve(desktop, '../internal/wsdashboard/assets/generated/preview-region-capture.mjs'))); return; }
    if (req.url === '/caps.js') { res.setHeader('content-type', 'text/javascript'); res.end(capsJS); return; }
    res.setHeader('content-type', 'text/html; charset=utf-8');
    res.end('<!doctype html><html data-mode="shell" data-assets="test"><style>html{background:#00ff00}body{margin:0}#blue{position:absolute;left:16px;top:16px;width:32px;height:40px;background:#0000ff}</style><div id="blue"></div><script src="/caps.js"></script></html>');
  });
  server.listen(0, '127.0.0.1'); await once(server, 'listening');
  const peerBase = 'http://127.0.0.1:' + server.address().port + '/';
  const peerPixels = new Map();
  try {
    for (const host of ['old', 'current']) for (const preload of ['old', 'current']) {
      const root = name => name === 'old' ? path.join(old, 'agents-plugin-tool/desktop/electron') : path.join(desktop, 'electron');
      const hostPolicy = require(path.join(root(host), 'main-policy.cjs'));
      const channels = require(path.join(root(host), 'ipc-channels.cjs')).DASHBOARD;
      const install = require(path.join(root(host), 'native-bridges.cjs')).installNativeBridges;
      const hostCaps = hostPolicy.buildCaps({ shellVersion: 'peer', apiVersion: 1, update: false });
      const win = new BrowserWindow({ show: true, useContentSize: true, width: 640, height: 400,
        webPreferences: { ...hostPolicy.webPreferences({ preload: path.join(root(preload), 'preload.cjs') }), backgroundThrottling: false } });
      const target = win.webContents;
      const info = e => ({ isMainWindow: e.sender === target, isMainFrame: e.senderFrame === target.mainFrame, frameUrl: e.senderFrame.url, pin: peerBase });
      const answer = e => { e.returnValue = hostPolicy.initAnswer({ ...info(e), caps: hostCaps }); };
      ipcMain.on(channels.INIT, answer);
      const bridge = install({ ipcMain, screen, runtime: Object.assign(new EventEmitter(), { pinned: () => ({ url: peerBase }) }),
        getMainWindow: () => win, getWindows: () => [win], isDashboardSender: e => hostPolicy.isDashboardFrame(info(e)), isAudioDuckSender: e => hostPolicy.isDashboardFrame(info(e)) });
      try {
        await win.loadURL(peerBase); target.setZoomFactor(1.25); await paint(target);
        const declared = await js(target, `({rect:WsDesktopCaps.has('capture.rect.v1'),host:WsDesktopCaps.has('capture.window.v1'),
          api:typeof window.wsWindowCamera?.arm==='function',density:devicePixelRatio,width:innerWidth,height:innerHeight,
          exact:[visualViewport.width,visualViewport.height]})`);
        // innerWidth/innerHeight round a fractional CSS viewport (e.g. a work-area
        // clamped window at Windows 150%: 603 px / 1.875 = 321.6); the native
        // capture size follows the exact viewport. No scrollbar: exact ~ inner.
        assert(declared.exact.every((v, i) => Math.abs(v - [declared.width, declared.height][i]) < 1), JSON.stringify(declared));
        assert(declared.rect); assert.equal(declared.host, host === 'current');
        assert.equal(declared.api, host === 'current' && preload === 'current');
        const availability = await js(target, `(async()=>{const m=await import(${JSON.stringify(peerBase + 'camera.mjs')});return m.cameraAvailability(WsDesktopCaps,window.wsWindowCamera,true)})()`);
        assert.equal(availability, declared.api ? 'ready' : 'unavailable');
        for (const [name, arg] of [['capture', ''], ['empty', '{}'], ['rect', '{rect:{x:16,y:16,width:32,height:40}}']]) {
          const answer = await js(target, `wsDaemonNativeCapture.capture(${arg})`);
          assert.equal(answer.ok, true, answer.error);
          assert.deepEqual(Object.keys(answer).sort(), ['ok', 'png_base64']);
          const png = Buffer.from(answer.png_base64, 'base64');
          const expected = (name === 'rect' ? [32, 40] : declared.exact).map(n => Math.round(n * declared.density));
          assert.deepEqual([png.readUInt32BE(16), png.readUInt32BE(20)], expected);
          pixel(png, 1, 1, name === 'rect' ? [255, 0, 0, 255] : [0, 255, 0, 255]);
          if (name !== 'rect') pixel(png, 25 * declared.density, 25 * declared.density, [255, 0, 0, 255]);
          pixel(png, expected[0] - 2, expected[1] - 2, name === 'rect' ? [255, 0, 0, 255] : [0, 255, 0, 255]);
          const bitmapHash = hash(nativeImage.createFromBuffer(png).toBitmap());
          if (peerPixels.has(name)) assert.equal(bitmapHash, peerPixels.get(name), 'peer pixels match old-host/old-preload');
          else peerPixels.set(name, bitmapHash);
          fs.writeFileSync(path.join(out, `peer-${host}-${preload}-${name}.png`), png);
        }
        pass(`5.T0-peer-${host}-host-${preload}-preload`, { old: OLD, availability, ...declared });
      } finally { bridge.dispose(); ipcMain.removeListener(channels.INIT, answer); win.destroy(); }
    }
  } finally { server.close(); }
  finish();

  function finish() {
    ipcMain.removeHandler(DASHBOARD.TITLEBAR_REPORT);
    fs.writeFileSync(path.join(out, 'checks.json'), JSON.stringify({ electron: process.versions.electron, chromium: process.versions.chrome, node: process.versions.node,
      platform: process.platform, arch: process.arch, results, notRun }, null, 2));
    if (notRun.length) {
      console.log(`ACCEPTANCE INCOMPLETE ${results.length} named checks passed; ${notRun.length} not run: ${notRun.map(n => n.name + ' (' + n.reason + ')').join(', ')}`);
      app.exit(2);
      return;
    }
    console.log(`ACCEPTANCE PASS ${results.length} named checks; real Electron ${process.versions.electron}; Chromium ${process.versions.chrome}; platform=${process.platform}/${process.arch}`);
    app.exit(0);
  }
}
