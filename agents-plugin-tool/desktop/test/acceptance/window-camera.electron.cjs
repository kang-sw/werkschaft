'use strict';
// Opt-in native acceptance, deliberately outside test/*.test.cjs. The Go
// browser-tagged TestWindowCameraElectronAcceptance serves the real shell.
// No fake Electron, emitted before-input-event, DOM rasterizer or tab screenshot.
// Direct: pipe the fixture's one-use LoginLink on stdin and run
// WS_ELECTRON_ACCEPTANCE=1 node test/acceptance/window-camera.electron.cjs <fixture-base>
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const os = require('node:os');
const crypto = require('node:crypto');
const { execFileSync, spawnSync } = require('node:child_process');
const { EventEmitter, once } = require('node:events');
const http = require('node:http');
const { suiteBudgetMs, waitBudgetMs, waitUntil } = require('../../../internal/wstestutil/js/testwait.cjs');
const desktop = path.resolve(__dirname, '../..');
const repo = path.resolve(desktop, '../..');
const OLD = '3de23e63b4';
const hash = bytes => crypto.createHash('sha256').update(bytes).digest('hex');

if (process.env.WS_ELECTRON_ACCEPTANCE !== '1') {
  console.log('SKIP real Electron acceptance: set WS_ELECTRON_ACCEPTANCE=1');
} else if (!process.versions.electron) {
  const base = process.argv[2];
  assert(base, 'supply isolated Go page fixture URL (use TestWindowCameraElectronAcceptance)');
  const parent = process.env.WS_ELECTRON_EVIDENCE || path.join(os.tmpdir(), 'ws-camera-electron-acceptance');
  fs.mkdirSync(parent, { recursive: true });
  const out = fs.mkdtempSync(path.join(parent, 'run-'));
  const old = path.join(out, 'old');
  // Materialize only the requested historical desktop sources; no worktree,
  // checkout mutation, old frontend build, or dependency on previous evidence.
  const names = execFileSync('git', ['ls-tree', '-r', '--name-only', OLD, '--', 'agents-plugin-tool/desktop/electron'], { cwd: repo, encoding: 'utf8' }).trim().split('\n');
  for (const name of names) {
    const dest = path.join(old, name);
    fs.mkdirSync(path.dirname(dest), { recursive: true });
    fs.writeFileSync(dest, execFileSync('git', ['show', `${OLD}:${name}`], { cwd: repo }));
  }
  const binary = process.env.WS_ELECTRON_BINARY || require(path.join(desktop, 'node_modules/electron'));
  const env = { ...process.env, CAMERA_FIXTURE_LOGIN: fs.readFileSync(0, 'utf8').trim() };
  delete env.ELECTRON_RUN_AS_NODE;
  for (const key of Object.keys(env)) if (/^(?:AWS_|ANTHROPIC_|OPENAI_|CODEX_|CLAUDE_)/.test(key)) delete env[key];
  const home = path.join(out, 'home');
  fs.mkdirSync(home);
  Object.assign(env, { HOME: home, XDG_CONFIG_HOME: home, XDG_CACHE_HOME: home, XDG_DATA_HOME: home });
  // An isolated Linux container may forbid Chromium sandbox namespaces. This
  // explicit test-only opt-in never changes the macOS launch or production app.
  const noSandbox = process.platform === 'linux' && process.env.WS_ELECTRON_NO_SANDBOX === '1';
  const electronArgs = [__filename, base, out, old];
  if (noSandbox) electronArgs.unshift('--no-sandbox');
  const child = spawnSync(binary, electronArgs, { cwd: desktop, env, encoding: 'utf8', timeout: suiteBudgetMs(), maxBuffer: 8 * 1024 * 1024 });
  const log = (child.stdout || '') + (child.stderr || '') + (child.error ? String(child.error) : '');
  fs.writeFileSync(path.join(out, 'execution.log'), log);
  fs.writeFileSync(path.join(out, 'source.json'), JSON.stringify({ head: execFileSync('git', ['rev-parse', 'HEAD'], { cwd: repo, encoding: 'utf8' }).trim(), old: OLD, binary, noSandbox }, null, 2));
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
  const { app, BrowserWindow, WebContentsView, session, ipcMain, nativeImage, screen } = require('electron');
  const [base, out, old] = process.argv.slice(-3);
  app.setPath('userData', path.join(out, 'user-data'));
  app.on('window-all-closed', () => {});
  await app.whenReady();
  assert.equal(process.versions.electron, '45.3.2', 'acceptance is pinned to Electron 45.3.2');
  console.log('VERSIONS', JSON.stringify(process.versions), process.platform, process.arch);
  const results = [];
  const pass = (name, detail = {}) => { results.push({ name, ...detail }); console.log('PASS', name, JSON.stringify(detail)); };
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
    catch (error) { throw new Error('renderer '+wc.id+' at '+wc.getURL()+': '+source.slice(0,180)+'; '+error.message); }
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
  function make() {
    const win = new BrowserWindow({ show: true, useContentSize: true, width: 1100, height: 720,
      webPreferences: { ...policy.webPreferences({ preload: path.join(desktop, 'electron/preload.cjs'), devTools: true }), backgroundThrottling: false } });
    windows.push(win);
    return win;
  }
  const main = make();
  let secondary = make();
  const wc = main.webContents;
  const tracked = () => windows.filter(win => !win.isDestroyed());
  async function step(label, work) {
    console.log('STEP', label);
    try { return await deadline(label, work); }
    catch (error) {
      const dump = await Promise.all(windows.map(async win => {
        if (win.isDestroyed()) return { destroyed: true };
        const target = win.webContents;
        const native = { id: win.id, destroyed: false, visible: win.isVisible(), focused: win.isFocused(),
          url: target.getURL(), loading: target.isLoading(), pid: target.getOSProcessId() };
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
  const bridges = installNativeBridges({ ipcMain, runtime, screen, getMainWindow: () => main, getWindows: tracked, getCards: () => cards,
    isDashboardSender: e => policy.isDashboardFrame(details(e)), isAudioDuckSender: e => policy.isAudioDuckFrame(details(e)) });
  cards = new BrowserCards({ window: main, WebContentsView, session, dashboard: wc, dashboardUrl: () => base,
    onCameraInput: bridges.camera.cardInput, log: line => console.log('CARD', line) });
  let reads = 0;
  const captures = new Map();
  const inputs = new Map(), inputBaseline = new Map();
  // Observe real IPC and real capturePage without changing arguments/results.
  // Tokens are used only to replay deliberately stale/cross-window replies.
  const prepared = [];
  const observePrepared = (event, payload) => prepared.push({ sender: event.sender.id, payload });
  ipcMain.on(DASHBOARD.CAMERA_PREPARED, observePrepared);
  function observe(win) {
    const target = win.webContents, original = target.capturePage.bind(target);
    nativeRead.set(target.id, original);
    inputs.set(target.id, []);
    target.on('before-input-event', (_event, input) => inputs.get(target.id).push(input));
    inputBaseline.set(target.id, target.listenerCount('before-input-event'));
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
  observe(main); observe(secondary);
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
      !!document.querySelector('iframe.sframe.on')?.contentDocument?.querySelector('#ctext')`));
  }
  async function events() { return js(wc, 'window.nativeEvents'); }
  async function installObserver() { await js(wc, 'window.nativeEvents=[];wsWindowCamera.onEvent(e=>nativeEvents.push(e));true;'); }
  const state = () => js(wc, `document.querySelector('#camera')?.getAttribute('data-camera-state')`);
  async function clickMain(selector) {
    app.focus({ steal: true }); main.focus(); wc.focus();
    await until('main native window focused for picker input', async () => {
      if (!main.isFocused()) { app.focus({ steal: true }); main.focus(); }
      const focused = await js(wc, 'document.hasFocus()');
      if (!focused) wc.focus();
      return main.isFocused() && focused;
    });
    await paint(wc);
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
  async function arm(target) {
    await cleanCamera();
    await clickMain('#camera');
    await until('production picker lists target', () => js(wc, `!!document.querySelector('.wcam-opt[data-target="${target.id}"]')`));
    await clickMain(`.wcam-opt[data-target="${target.id}"]`);
    await until('production status bar armed', async () => await state() === 'armed');
    return js(wc, 'nativeEvents.length');
  }
  async function hover(target) {
    const owner = BrowserWindow.fromWebContents(target);
    owner.focus(); target.focus();
    await until('target native window and contents focused', () => owner.isFocused() && target.isFocused());
    assert.equal(await js(target, `document.elementFromPoint(100,125)?.id`), 'native-hover', 'top-level fixture patch wins hit testing');
    await js(target, `document.querySelector('#native-hover').focus()`);
    const zoom = target.getZoomFactor();
    target.sendInputEvent({ type: 'mouseMove', x: 4, y: 4 });
    target.sendInputEvent({ type: 'mouseMove', x: Math.round(100 * zoom), y: Math.round(125 * zoom) });
    await until('real mouse CSS hover', () => js(target, `document.querySelector('#native-hover').matches(':hover') && getComputedStyle(document.querySelector('#native-hover')).backgroundColor==='rgb(0, 0, 255)'`));
    await paint(target);
  }
  async function frozen(start) {
    const ev = await until('native frozen event', async () => (await events()).slice(start).find(e => e.type === 'frozen' || e.type === 'failed'));
    assert.equal(ev.type, 'frozen', JSON.stringify(ev));
    await until('production session frozen overlay', () => js(wc, `!!document.querySelector('iframe.sframe.on')?.contentDocument?.querySelector('.wcam-layer[data-ready]')`));
    return ev.frame;
  }
  async function cleanCamera() {
    await until('native arm listeners released', () => tracked().every(w => w.webContents.listenerCount('before-input-event') === inputBaseline.get(w.webContents.id)));
    await until('frozen overlays released from active and parked receivers', () => js(wc,
      `Array.from(document.querySelectorAll('iframe.sframe')).every(f=>!f.contentDocument?.querySelector('.wcam-layer'))`));
  }
  async function cancelReview() {
    await js(wc, `document.querySelector('iframe.sframe.on').contentDocument.querySelector('.wcam-x').click()`, true);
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
    await secondary.loadURL(base + '/s/livesession');
    console.log('STEP await production camera');
    await ready(); await installObserver();
    await decorate(wc); await decorate(secondary.webContents);
    const targets = await until('main and secondary handshake', async () => {
      const list = await js(wc, 'wsWindowCamera.list()');
      return list.length === 2 && list;
    });
    assert.deepEqual(targets.map(t => [t.id, t.source]), [[main.id, 'main'], [secondary.id, 'secondary']]);
    assert.deepEqual(await js(secondary.webContents, 'Object.keys(wsWindowCamera)'), ['onCollect']);
    pass('1.target-list-and-real-preloads', { targets });
    const unsupported = make(); observe(unsupported);
    await unsupported.loadURL('about:blank');
    assert(!(await js(wc, 'wsWindowCamera.list()')).some(t => t.id === unsupported.id));
    assert.equal(await js(wc, `wsWindowCamera.arm('unsupported',${unsupported.id})`, true), false);
    await cleanCamera(); unsupported.destroy();
    pass('1.unsupported-target-rejected');
    for (const [source, win] of [['main', main], ['secondary', secondary]]) {
      for (const zoom of [0.8, 1, 1.25]) {
        const target = win.webContents;
        target.setZoomFactor(zoom); await paint(target);
        const start = await arm(win);
        const name = `${source}-z${zoom}`;
        await save(wc, name + '-armed-bar');
        await hover(target);
        const size = await js(target, '({width:innerWidth,height:innerHeight,density:devicePixelRatio})');
        const before = reads;
        // A real Electron input event enters the shipping before-input-event
        // handler. The repeated keyDown is a native auto-repeat, not an emit.
        const mod = zoom === 1 && process.platform === 'darwin' ? 'meta' : 'control';
        const inputStart = inputs.get(target.id).length;
        key(target, mod);
        const frame = await frozen(start);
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
        const live = await save(target, name + '-live-mutated');
        pixel(live, 100 * density, 125 * density, [0, 255, 255, 255]);
        const retained = (await events()).find(e => e.type === 'frozen' && e.frame.id === frame.id).frame;
        assert.equal(hash(Buffer.from(retained.png_base64, 'base64')), hash(png));
        const overlay = await js(wc, `(async()=>{const d=document.querySelector('iframe.sframe.on').contentDocument;
          const i=d.querySelector('.wcam-layer img');const c=d.createElement('canvas');c.width=i.naturalWidth;c.height=i.naturalHeight;
          c.getContext('2d').drawImage(i,0,0);return Array.from(c.getContext('2d').getImageData(${Math.round(100 * density)},${Math.round(125 * density)},1,1).data)})()`);
        assert.deepEqual(overlay, [0, 0, 255, 255], 'displayed frozen image retains hover pixels after live mutation');
        await cancelReview();
        await js(target, `document.querySelector('#native-hover').style.background=''`);
        pass(`1.native-pixels-${name}`, { mod, viewport: frame.viewport, density, png: [png.readUInt32BE(16), png.readUInt32BE(20)], nativeReads: reads - before });
        pass(`2.hover-shortcut-single-freeze-${name}`, { nativeKeyDowns: nativeKeys.length, autorepeat: true, focus: observation.focus, overlayRetained: true });
      }
    }
    wc.setZoomFactor(1); await paint(wc);
    let start = (await events()).length, before = reads;
    key(wc); key(secondary.webContents, process.platform === 'darwin' ? 'meta' : 'control');
    await paint(secondary.webContents); await noFreezeSince(start, 0); assert.equal(reads, before);
    pass('2.unarmed-windows-ignore-shortcut');

    start = await arm(main);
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

    // The card uses the production class with the exact main.cjs callback.
    const cardURL = 'https://camera-card.invalid/';
    const partition = session.fromPartition('persist:ws-browser');
    await partition.protocol.handle('https', () => new Response('<!doctype html><input id="card-focus" value="preload-less card">', { headers: { 'content-type': 'text/html' } }));
    assert(cards.handle('open', { id: 'native-card', url: cardURL, visible: true, bounds: { x: 350, y: 150, w: 320, h: 170 } }));
    const card = await until('real card WebContentsView', () => main.contentView.children.find(v => v.webContents && v.webContents !== wc));
    await until('real card loaded', () => !card.webContents.isLoading() && card.webContents.getURL() === cardURL);
    assert.equal(await js(card.webContents, 'typeof wsWindowCamera'), 'undefined');
    assert.equal(await js(card.webContents, 'typeof require'), 'undefined');
    start = await arm(main); card.webContents.focus();
    await js(card.webContents, `document.querySelector('#card-focus').focus()`);
    await until('card focused for native shortcut', () => cards.focusedContents() === card.webContents);
    before = reads; key(card.webContents);
    await frozen(start); assert.equal(reads - before, 1);
    assert.equal(card.getVisible(), false, 'card suppressed during real review');
    await save(wc, 'browser-card-frozen-overlay');
    await cancelReview();
    assert.equal(card.getVisible(), true, 'card restored after cancel');
    cards.handle('close', { id: 'native-card' });
    await until('card retired', () => cards.ids().length === 0);
    pass('3.browser-card-attached-forwarding', { behaviour: 'focused preload-less WebContentsView forwards to armed main; suppressed during review, restored after cancel' });

    start = await arm(main); await js(wc, `document.querySelector('#camera').click()`, true);
    await until('status control cancels arm', async () => await state() === 'idle');
    before = reads; key(wc); await noFreezeSince(start, 0); assert.equal(reads, before);
    pass('4.status-control-cancel-cleans-listener');
    for (const stage of ['armed', 'frozen']) {
      start = await arm(secondary);
      if (stage === 'frozen') { key(secondary.webContents); await frozen(start); }
      const sourceClosed = once(secondary, 'closed');
      secondary.close(); await sourceClosed;
      await until('source close cancels ' + stage, async () => await state() === 'idle');
      assert(!(await js(wc, 'wsWindowCamera.list()')).some(t => t.source === 'secondary'));
      pass('4.source-close-' + stage);
      secondary = make(); observe(secondary); await secondary.loadURL(base + '/s/livesession');
      await until('replacement secondary ready', async () => (await js(wc, 'wsWindowCamera.list()')).length === 2);
      await decorate(secondary.webContents);
    }
    for (const stage of ['armed', 'frozen']) {
      start = await arm(secondary);
      if (stage === 'frozen') { key(secondary.webContents); await frozen(start); }
      await secondary.loadURL(base + '/s/livesession?navigation=' + stage);
      await until('navigation cancels ' + stage, async () => await state() === 'idle');
      await until('navigated secondary ready', async () => (await js(wc, 'wsWindowCamera.list()')).length === 2);
      pass('4.renderer-navigation-' + stage);
    }
    start = await arm(main);
    wc.reload(); await once(wc, 'did-finish-load'); await ready(); await installObserver();
    assert.equal(await state(), 'idle'); await decorate(wc);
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
  } finally {
    cards.closeAll(); bridges.dispose(); ipcMain.removeListener(DASHBOARD.INIT, init);
    ipcMain.removeListener(DASHBOARD.CAMERA_PREPARED, observePrepared);
    for (const win of tracked()) win.destroy();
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
          api:typeof window.wsWindowCamera?.arm==='function',density:devicePixelRatio,width:innerWidth,height:innerHeight})`);
        assert(declared.rect); assert.equal(declared.host, host === 'current');
        assert.equal(declared.api, host === 'current' && preload === 'current');
        const availability = await js(target, `(async()=>{const m=await import(${JSON.stringify(peerBase + 'camera.mjs')});return m.cameraAvailability(WsDesktopCaps,window.wsWindowCamera,true)})()`);
        assert.equal(availability, declared.api ? 'ready' : 'unavailable');
        for (const [name, arg] of [['capture', ''], ['empty', '{}'], ['rect', '{rect:{x:16,y:16,width:32,height:40}}']]) {
          const answer = await js(target, `wsDaemonNativeCapture.capture(${arg})`);
          assert.equal(answer.ok, true, answer.error);
          assert.deepEqual(Object.keys(answer).sort(), ['ok', 'png_base64']);
          const png = Buffer.from(answer.png_base64, 'base64');
          const expected = (name === 'rect' ? [32, 40] : [declared.width, declared.height]).map(n => Math.round(n * declared.density));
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
  ipcMain.removeHandler(DASHBOARD.TITLEBAR_REPORT);
  fs.writeFileSync(path.join(out, 'checks.json'), JSON.stringify({ electron: process.versions.electron, chromium: process.versions.chrome, node: process.versions.node,
    platform: process.platform, arch: process.arch, results }, null, 2));
  console.log(`ACCEPTANCE PASS ${results.length} named checks; real Electron ${process.versions.electron}; Chromium ${process.versions.chrome}; platform=${process.platform}/${process.arch}`);
  app.exit(0);
}
