// Window camera acceptance against the real
// dashboard bundle. The Desktop host is a test-only mock installed into the
// top shell window by addInitScript; shipped code carries no mock. Usage:
//   node window-camera.browser.cjs <base> <scenario>
// Set WS_CAMERA_SHOT_DIR to keep screenshots (never committed).
const assert = require('node:assert/strict');
const path = require('node:path');
const fs = require('node:fs');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');

const base = process.argv[2];
const scenario = process.argv[3];
const shotDir = process.env.WS_CAMERA_SHOT_DIR || '';
const TARGETS = [{ id: 1, source: 'main', label: 'Werkschaft' }, { id: 2, source: 'secondary', label: 'Companion' }];

// installHost runs in every frame before page scripts; only the top window is
// the Desktop main window, so frames stay plain.
function installHost(opt) {
  if (window !== window.top) return;
  if (opt.platform) Object.defineProperty(navigator, 'platform', { get: () => opt.platform });
  if (opt.legacyDesktop) { window.werkschaftDesktop = {}; return; }
  if (opt.features) window.__wsDesktopCaps = { shell: 'werkschaft', apiVersion: 1, features: opt.features };
  if (!opt.camera) return;
  // Install before the shell's own message listener. Both handlers run at
  // the window target, so a later listener can observe an already handled ack.
  window.__acks = [];
  addEventListener('message', event => {
    if (event.data?.wsShell !== 'camera-ack' || event.origin !== location.origin ||
        event.source !== document.querySelector('iframe.sframe.on')?.contentWindow) return;
    __acks.push(event.data);
    if (__acks.length <= opt.holdReplies) event.stopImmediatePropagation();
  }, true);
  const listeners = new Set();
  let collector = null;
  const mock = window.__camMock = {
    log: [], armed: null, snapshot: null, chromeDuring: null, popDuring: null,
    emit(ev) { listeners.forEach(fn => fn(ev)); },
    collect(id) {
      const a = id || (mock.armed && mock.armed.id);
      const p = collector ? collector(a) : Promise.resolve(null);
      mock.chromeDuring = document.documentElement.getAttribute('data-camera-chrome');
      mock.popDuring = !!document.getElementById('wcam-pop');
      return p.then(s => { mock.snapshot = s; return s; });
    },
    freeze(b64, extra) {
      const a = mock.armed;
      mock.emit({ type: 'frozen', frame: Object.assign({
        id: a.id, target: a.target, source: a.source,
        viewport: { width: innerWidth, height: innerHeight }, png_base64: b64, snapshot: mock.snapshot
      }, extra || {}) });
    }
  };
  if (opt.secondary) {
    window.wsWindowCamera = { onCollect(fn) { collector = fn; return () => { collector = null; }; } };
    return;
  }
  const api = {
    list: () => Promise.resolve(opt.targets),
    arm: (id, target) => {
      mock.log.push(['arm', id, target]);
      const t = opt.targets.find(x => x.id === target) || {};
      mock.armed = { id, target, source: t.source };
      return Promise.resolve(true);
    },
    cancel: id => { mock.log.push(['cancel', id]); },
    onEvent: fn => { listeners.add(fn); return () => listeners.delete(fn); },
    onCollect: fn => { collector = fn; return () => { if (collector === fn) collector = null; }; }
  };
  if (opt.instant) {
    api.capture = (id, target) => {
      mock.log.push(['capture', id, target]);
      const t = opt.targets.find(x => x.id === target) || {};
      mock.armed = { id, target, source: t.source };
      return Promise.resolve(true);
    };
  }
  if (opt.copy) {
    // Review-stage clipboard bridge: record payload shape, answer copyResult.
    mock.copies = [];
    mock.copyResult = { ok: true };
    api.copy = payload => {
      mock.copies.push({
        keys: Object.keys(payload).sort(), text: payload.text, u8: payload.png instanceof Uint8Array,
        sig: Array.from(payload.png.subarray(0, 8)), size: payload.png.byteLength,
      });
      return Promise.resolve(mock.copyResult);
    };
  }
  window.wsWindowCamera = api;
}

async function shot(target, name) {
  if (!shotDir) return;
  fs.mkdirSync(shotDir, { recursive: true });
  await target.screenshot({ path: path.join(shotDir, name + '.png') });
}

async function open(browser, opt, view) {
  const ctx = await browser.newContext({ viewport: view || { width: 1280, height: 800 }, deviceScaleFactor: (view && view.dsf) || 1 });
  applyDefaultTimeouts(ctx);
  const tab = await ctx.newPage();
  const errors = [];
  tab.on('pageerror', e => { errors.push(e.message); console.error(e); });
  await tab.addInitScript(installHost, Object.assign({ targets: TARGETS }, opt));
  return { ctx, tab, errors };
}

async function sessionFrame(tab) {
  const el = tab.locator('iframe.sframe.on[src^="/s/livesession?"]');
  await el.waitFor();
  const frame = await (await el.elementHandle()).contentFrame();
  await frame.waitForFunction(() => window.WsComposer && typeof WsComposer.openCaptureNote === 'function');
  return { el, frame };
}

async function ready(tab) {
  await tab.waitForFunction(() => {
    const b = document.getElementById('camera');
    return b && !b.hidden && b.getAttribute('data-camera') === 'ready';
  });
}

// Keep the real listener, popup, Apply and draft writer. Only the chord
// scenario replaces the final send effect inside the dashboard closure.
async function exposeCameraDraft(tab) {
  await tab.route(/\/s\/[^/?]+\.js(?:\?.*)?$/, async route => {
    const response = await route.fetch();
    const body = (await response.text()).replace('  function inlineSend() {', `
window.cameraTest = {
  ready: windowCaptureProtectionReady,
  stubSendAndSteer: function () {
    window.__steered = [];
    sendAndSteerAll = function () { __steered.push(readDraft().capsules.length); };
  },
  read: function () { return { draft: readDraft(), images: imgs.map(savedImage) }; },
  records: async function () { return {
    regular: await draftTransaction(false, null, rid, draftDB),
    protected: await draftTransaction(false, null, rid, draftCaptureDB),
    projection: draftStore.load(rid)
  }; }
};
  function inlineSend() {`);
    await route.fulfill({ response, body });
  });
}

async function watchCameraDraft(frame) {
  await frame.waitForFunction(() => window.cameraTest && cameraTest.ready());
  await frame.evaluate(async () => {
    const field = document.getElementById('ctext');
    field.value = 'ordinary draft before camera';
    field.setSelectionRange(field.value.length, field.value.length);
    field.dispatchEvent(new Event('input', { bubbles: true }));
    if (!await wsSaveSessionDraft()) throw new Error('seeded ordinary draft did not commit');
    window.__cameraDraftBefore = cameraTest.read().draft;
    window.__cameraWrites = [];
    for (const method of ['setItem', 'removeItem']) {
      const original = Storage.prototype[method];
      Storage.prototype[method] = function (key, ...args) {
        if (this === localStorage && key.startsWith('ws.dashboard.draft')) __cameraWrites.push(['localStorage', method, key]);
        return original.call(this, key, ...args);
      };
    }
    for (const method of ['put', 'add', 'delete', 'clear']) {
      const original = IDBObjectStore.prototype[method];
      IDBObjectStore.prototype[method] = function (...args) {
        if (['ws.dashboard.recovery', 'ws.dashboard.recovery.capture'].includes(this.transaction.db.name))
          __cameraWrites.push([this.transaction.db.name, this.name, method]);
        return original.apply(this, args);
      };
    }
  });
}

async function assertNoCameraWrites(frame, label) {
  const state = await frame.evaluate(async () => {
    // Drain event-triggered autosave at this known interaction boundary.
    // The seeded draft is unchanged, so the production writer must be a no-op.
    const saved = await wsSaveSessionDraft(), current = cameraTest.read();
    return { saved, writes: __cameraWrites, draft: current.draft, before: __cameraDraftBefore, images: current.images.length };
  });
  assert(state.saved, label + ': ordinary draft remains saved');
  assert.deepEqual(state.writes, [], label + ': no regular or protected writes');
  assert.deepEqual(state.draft, state.before, label + ': no camera content in the ordinary draft');
  assert.equal(state.images, 0, label + ': no camera PNG attached');
}

const cam = tab => tab.locator('#camera');
const camState = tab => tab.evaluate(() => document.getElementById('camera').getAttribute('data-camera-state'));
const toasts = page => page.evaluate(() => Array.from(document.querySelectorAll('.wstoast')).map(t => t.textContent));

async function assertBeside(tab, label) {
  const g = await tab.evaluate(() => {
    const gear = document.getElementById('gear'), c = document.getElementById('camera');
    const a = gear.getBoundingClientRect(), b = c.getBoundingClientRect();
    const bar = c.parentElement;
    return { next: gear.nextElementSibling && gear.nextElementSibling.id, gr: a.right, gy: a.top + a.height / 2, cl: b.left, cr: b.right, cy: b.top + b.height / 2,
      cw: b.width, ch: b.height, vw: innerWidth, barOver: bar.scrollWidth - bar.clientWidth, shown: getComputedStyle(c).display !== 'none' };
  });
  assert.equal(g.next, 'camera', label + ': #camera follows #gear');
  assert(g.shown, label + ': camera shown');
  assert(g.cl >= g.gr - 0.5, label + ': camera right of gear ' + JSON.stringify(g));
  assert(Math.abs(g.cy - g.gy) <= 2, label + ': same row ' + JSON.stringify(g));
  assert(g.cr <= g.vw, label + ': inside viewport ' + JSON.stringify(g));
  assert(g.cw <= 26 && g.ch <= 26, label + ': compact icon ' + JSON.stringify(g));
  assert(g.barOver <= 0, label + ': bar does not overflow ' + JSON.stringify(g));
  return g;
}

function insertCaptureFixture() {
  const panel = document.createElement('section');
  panel.style.cssText = 'position:fixed;left:205px;top:190px;width:150px;height:130px;z-index:8888;pointer-events:none;font:14px/20px sans-serif';
  panel.id = 'staged';
  panel.innerHTML = '<div>Before freeze</div>' +
    '<span data-daemon-confirm>forbidden-confirm</span><span data-ws-dom-exclude="1">forbidden-private</span>' +
    '<span data-camera-chrome="">forbidden-chrome</span><span style="opacity:0">forbidden-hidden</span>' +
    '<div contenteditable><span>forbidden-edit</span></div><textarea>forbidden-value</textarea>' +
    '<input value="forbidden-input"><select><option>forbidden-option</option></select>' +
    '<span style="position:absolute;top:30px" id="token-forbidden">Bearer forbidden-value</span>';
  document.body.prepend(panel);
}

// Exercise the responder-only bridge in a second real dashboard document.
async function checkSecondary(browser) {
  const { ctx, tab, errors } = await open(browser, { camera: true, secondary: true });
  try {
    await tab.goto(base + '/s/livesession');
    const { frame } = await sessionFrame(tab);
    await frame.evaluate(() => {
      const marker = document.createElement('div');
      marker.style.cssText = 'position:fixed;left:10px;top:70px';
      marker.textContent = 'Active session';
      document.body.prepend(marker);
    });
    await tab.evaluate(insertCaptureFixture);
    const snapshot = await tab.evaluate(async () => {
      const parked = document.createElement('iframe');
      parked.className = 'sframe';
      parked.srcdoc = '<p>forbidden-parked</p>';
      await new Promise(resolve => { parked.onload = resolve; document.body.prepend(parked); });
      const rail = document.createElement('div');
      rail.style.cssText = 'position:fixed;top:0;left:0;width:32px';
      rail.innerHTML = '<span style="position:absolute">X</span>'.repeat(1700);
      document.getElementById('staged').after(rail);
      return __camMock.collect('secondary');
    });
    assert(snapshot.nodes.some(n => n.text === 'Active session'), 'long rails must not starve the shown frame');
    assert(snapshot.nodes.some(n => n.text === 'Before freeze'));
    assert(!/forbidden|button#camera/i.test(JSON.stringify(snapshot)));
    assert(snapshot.truncated && snapshot.nodes.length <= 1500);
    assert.deepEqual(errors, []);
  } finally { await ctx.close(); }
}

// Feed the Chromium snapshot through the shipping host validator. Only
// Electron's window, keyboard source and native pixel readback are fakes.
async function hostFreeze(tab) {
  const { EventEmitter } = require('node:events');
  const { createWindowCamera } = require('../../../desktop/electron/window-camera.cjs');
  const { DASHBOARD } = require('../../../desktop/electron/ipc-channels.cjs');
  const { FakeWebContents, FakeWindow, FakeClock, senderEvent } = require('../../../desktop/test/e1-fakes.cjs');
  const wc = new FakeWebContents(base + '/s/livesession'), origin = new URL(base).origin;
  const event = senderEvent(wc), scaleFactor = await tab.evaluate(() => devicePixelRatio);
  const win = Object.assign(new FakeWindow(wc), { id: 1, isVisible: () => true, bounds: tab.viewportSize() });
  let readback;
  Object.assign(wc, {
    isLoadingMainFrame: () => false, isDevToolsFocused: () => false, getZoomFactor: () => 1,
    capturePage() {
      assert(!readback);
      readback = tab.screenshot().then(png => ({ toPNG: () => png }));
      return readback;
    }
  });
  Object.assign(wc.mainFrame, { origin, send: wc.send.bind(wc) });
  const host = createWindowCamera({
    mainWindow: () => win, getWindows: () => [win], isTracked: () => true, pinned: () => origin,
    screen: Object.assign(new EventEmitter(), { getDisplayMatching: () => ({ scaleFactor }) }), timers: new FakeClock(),
  });
  const id = await tab.evaluate(() => __camMock.armed.id);
  host.ready(event);
  assert(host.arm(event, { id, target: win.id }));
  wc.emit('before-input-event', { preventDefault() {} }, { type: 'keyDown', control: true, shift: true, code: 'KeyA' });
  const message = wc.sentOn(DASHBOARD.CAMERA_COLLECT).at(-1);
  assert.equal(message.id, id);
  // The preload schedules this signal before invoking the two-frame chrome hide.
  await tab.evaluate(id => new Promise(resolve => {
    requestAnimationFrame(() => requestAnimationFrame(() => resolve()));
    window.__camCollect = __camMock.collect(id);
  }), id);
  host.prepared(event, { ...message, ...tab.viewportSize(), density: scaleFactor });
  assert(readback, 'pixel readback starts at prepared paint');
  return async snapshot => {
    await readback;
    assert.equal(wc.sentOn(DASHBOARD.CAMERA_EVENT).length, 0, 'review still awaits metadata');
    host.result(event, { ...message, snapshot: JSON.stringify(snapshot) });
    await new Promise(setImmediate);
    const frozen = wc.sentOn(DASHBOARD.CAMERA_EVENT).at(-1);
    assert.equal(frozen.type, 'frozen');
    assert.deepEqual(frozen.frame.snapshot, snapshot, 'transport accepts the complete generation');
    await tab.evaluate(ev => __camMock.emit(ev), frozen);
    host.cancel(event, id);
  };
}

// armAndFreeze drives picker -> arm -> collect (chrome hidden) -> frozen.
async function armAndFreeze(tab, opts) {
  opts = opts || {};
  await cam(tab).click();
  await tab.locator('#wcam-pop .wcam-opt').first().waitFor();
  if (opts.checkDraft) await opts.checkDraft('choosing');
  await tab.locator('#wcam-pop .wcam-opt[data-target="' + (opts.target || 1) + '"]').click();
  await tab.waitForFunction(() => document.getElementById('camera').getAttribute('data-camera-state') === 'armed');
  if (opts.checkDraft) await opts.checkDraft('armed');
  if (opts.armedShot) await shot(tab.locator('.shell-bottom'), opts.armedShot);
  const before = await tab.evaluate(() => { const r = document.getElementById('camera').getBoundingClientRect(); return [r.x, r.y, r.width, r.height]; });
  const send = opts.stale ? await hostFreeze(tab) : null;
  if (!send) await tab.evaluate(() => { window.__camCollect = __camMock.collect(); });
  const hidden = await tab.evaluate(async () => {
    const b = document.getElementById('camera');
    const st = b.getAttribute('data-camera-state');
    const r = b.getBoundingClientRect(), ctl = getComputedStyle(b).visibility, rect = [r.x, r.y, r.width, r.height];
    const snap = await window.__camCollect;
    return { during: __camMock.chromeDuring, st, ctl, rect, dot: getComputedStyle(b.querySelector('.wcam-dot')).visibility,
      kbd: getComputedStyle(b.querySelector('.wcam-kbd')).visibility, snap };
  });
  assert.equal(hidden.during, 'hidden', 'chrome hidden while collecting');
  assert.equal(hidden.st, 'collecting');
  assert.equal(hidden.ctl, 'hidden', 'the camera control never reaches the frozen PNG');
  assert.deepEqual(hidden.rect, before, 'hiding the control keeps the bar layout');
  assert.equal(hidden.dot, 'hidden', 'armed dot never reaches the frozen PNG');
  assert.equal(hidden.kbd, 'hidden', 'shortcut never reaches the frozen PNG');
  assert(hidden.snap.nodes.some(n => n.segment.startsWith('iframe.sframe.on')), 'active session included');
  assert(hidden.snap.nodes.length <= 1500);
  assert(!/button#camera|wcam-dot|wcam-kbd|wcam-pop|forbidden/i.test(JSON.stringify(hidden.snap)), 'camera chrome and private content absent');
  if (opts.stale) {
    assert(hidden.snap.nodes.some(n => n.text === 'Inside session'));
    assert(hidden.snap.nodes.some(n => n.text === 'Before freeze'));
    assert.equal(await tab.evaluate(async () => {
      const mod = await import(document.documentElement.dataset.previewRegionModule);
      return !!mod.validSnapshot(__camMock.snapshot);
    }), true);
  }
  if (opts.stale) {
    // The event dispatch is synchronous, so the state read in the same turn
    // reflects whether the stale frame was taken.
    const after = await tab.evaluate(b64 => { __camMock.freeze(b64, { id: 'stale-capture' }); return document.getElementById('camera').getAttribute('data-camera-state'); }, 'iVBORw0KGgo=');
    assert.equal(after, 'collecting', 'a stale frozen id is ignored');
  }
  if (opts.checkDraft) await opts.checkDraft('freezing');
  if (send) await send(hidden.snap);
  else await tab.evaluate(b64 => __camMock.freeze(b64), (await tab.screenshot()).toString('base64'));
  await tab.waitForFunction(() => document.getElementById('camera').getAttribute('data-camera-state') === 'review');
  if (opts.checkDraft) await opts.checkDraft('reviewing before Apply');
  assert.equal(await tab.evaluate(() => document.documentElement.getAttribute('data-camera-chrome')), null, 'chrome restored after freeze');
  return tab.evaluate(() => __camMock.armed.id);
}

async function drag(tab, from, to, steps) {
  await tab.mouse.move(from[0], from[1]);
  await tab.mouse.down();
  await tab.mouse.move(to[0], to[1], { steps: steps || 6 });
  await tab.mouse.up();
}
const selBox = tab => tab.evaluate(() => {
  const b = document.querySelector('.wcam-layer .pv-rc-box');
  if (!b || b.hidden) return null;
  const r = b.getBoundingClientRect();
  return { x: r.x, y: r.y, w: r.width, h: r.height };
});
const review = tab => tab.locator('dialog.wcam-layer[data-ready]:modal');
const note = tab => review(tab).locator('.bpc-pop[data-kind="capture-note"]:not([hidden])');

async function feedback(tab, expected) {
  const alert = review(tab).locator('.wcam-feedback[role="alert"]');
  await alert.waitFor({ state: 'visible' });
  assert.equal(await note(tab).count(), 0, 'window camera never opens a pre-attach note popover');
  const metrics = await alert.evaluate(el => {
    const r = el.getBoundingClientRect();
    const cs = getComputedStyle(el);
    const sample = color => {
      const cv = document.createElement('canvas');
      cv.width = 1; cv.height = 1;
      const g = cv.getContext('2d');
      g.fillStyle = color; g.fillRect(0, 0, 1, 1);
      return Array.from(g.getImageData(0, 0, 1, 1).data);
    };
    const lum = ([r, g, b]) => {
      const f = c => { c /= 255; return c <= 0.03928 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4); };
      return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(b);
    };
    const fg = sample(cs.color), bg = sample(cs.backgroundColor);
    const l1 = lum(fg), l2 = lum(bg);
    return {
      text: el.textContent.trim(),
      visible: el.checkVisibility() && cs.visibility === 'visible' && parseFloat(cs.opacity) > 0.9,
      rect: { l: r.left, r: r.right, t: r.top, b: r.bottom, w: r.width, h: r.height },
      vw: innerWidth, vh: innerHeight,
      contrast: (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05),
    };
  });
  assert.equal(metrics.text, expected);
  assert(metrics.visible, 'modal alert must be visible ' + JSON.stringify(metrics));
  assert(metrics.rect.w > 20 && metrics.rect.h > 16, 'modal alert has non-empty box ' + JSON.stringify(metrics));
  assert(metrics.rect.l >= 0 && metrics.rect.r <= metrics.vw && metrics.rect.t >= 0 && metrics.rect.b <= metrics.vh,
    'modal alert strictly inside viewport ' + JSON.stringify(metrics));
  assert(metrics.contrast >= 4.5, 'modal alert WCAG AA contrast >= 4.5 (got ' + metrics.contrast.toFixed(2) + ')');
}

async function assertComposerFocused(tab, frame, label) {
  const state = await tab.evaluate(() => {
    const f = document.querySelector('iframe.sframe.on');
    const fd = f && f.contentDocument;
    const editor = fd && fd.querySelector('#ctext + .wsc-editor');
    return {
      shellActiveIsFrame: document.activeElement === f,
      frameActiveIsEditor: !!editor && fd.activeElement === editor,
      shellHasFocus: document.hasFocus(),
    };
  });
  assert.deepEqual(state, { shellActiveIsFrame: true, frameActiveIsEditor: true, shellHasFocus: true },
    label + ': pinned composer focused after instant attach ' + JSON.stringify(state));
}

async function assertViewport(tab, frame) {
  const layout = await review(tab).evaluate(layer => {
    const rect = el => {
      const { x, y, width, height } = el.getBoundingClientRect();
      return [x, y, width, height];
    };
    const bar = document.getElementById('shell-bottom');
    const missed = () => {
      for (let y = innerHeight - 26; y < innerHeight; y++) {
        for (let x = 0; x < innerWidth; x++) {
          if (!layer.contains(document.elementFromPoint(x, y))) return [x, y];
        }
      }
      return null;
    };
    return { dialog: rect(layer), image: rect(layer.querySelector('.wcam-img')), bar: rect(bar), missed: missed() };
  });
  const { width, height } = tab.viewportSize();
  assert.deepEqual(layout.dialog, [0, 0, width, height]);
  assert.deepEqual(layout.image, layout.dialog);
  assert.deepEqual(layout.bar, [0, height - 26, width, 26], 'underlying shell footer');
  assert.equal(layout.missed, null, 'first uncovered bottom-bar pixel ' + JSON.stringify(layout.missed));
  assert.equal(await frame.locator('.wcam-layer').count(), 0, 'receiver has no overlay');
}

// Snapshot the request before the real composer runs so we can compare
// every field, including PNG bytes, across attempts.
async function observeApply(frame) {
  await frame.evaluate(() => {
    window.__requests = [];
    addEventListener('message', event => {
      if (event.origin === location.origin && event.source === parent && event.data?.wsShell === 'camera-attach')
        __requests.push(structuredClone(event.data));
    }, true);
    window.__insertions = 0;
    const original = WsComposer.addPreviewRegionCapture;
    WsComposer.addPreviewRegionCapture = function (spec) {
      __insertions++;
      return original.call(this, spec);
    };
  });
}

async function checkReply(tab, frame, id, index, reason = '') {
  await tab.waitForFunction(i => __acks.length > i, index);
  const request = await frame.evaluate(async i => {
    const { spec, ...envelope } = __requests[i];
    const { image, ...fields } = spec;
    const hash = await crypto.subtle.digest('SHA-256', await image.arrayBuffer());
    return { ...envelope, spec: { ...fields, image: { type: image.type, size: image.size, hash: [...new Uint8Array(hash)] } } };
  }, index);
  assert.equal(request.captureId, id);
  assert.equal(request.rid, 'livesession');
  assert(Number.isSafeInteger(request.gen) && request.gen >= 0);
  assert.match(request.requestId, /^[a-zA-Z0-9_-]+$/);
  assert.deepEqual(await tab.evaluate(i => __acks[i], index), {
    wsShell: 'camera-ack', captureId: id, requestId: request.requestId, rid: request.rid, gen: request.gen, ok: !reason, reason
  });
  return request;
}

async function applyCrop(tab, mode = 'step2') {
  const id = await armAndFreeze(tab);
  await review(tab).waitFor();
  if (mode === 'full') {
    await review(tab).locator('.wcam-full').click();
  } else {
    await drag(tab, [200, 200], [400, 320]);
    const attachBtn = review(tab).locator('[data-annotate-action="next"]');
    assert.equal((await attachBtn.textContent()).trim(), 'Attach');
    assert.equal(await attachBtn.getAttribute('title'), 'Attach to message (Enter)');
    await attachBtn.click();
  }
  assert.equal(await note(tab).count(), 0, 'no pre-attach note popover on window camera');
  assert.equal(await tab.locator('.wcam-layer').getAttribute('aria-busy'), 'true', 'held Apply must remain pending');
  return id;
}

async function assertReleased(tab, ...ids) {
  await tab.waitForFunction(() => document.getElementById('camera').dataset.cameraState === 'idle');
  assert.equal(await tab.locator('.wcam-layer').count(), 0);
  assert.deepEqual(await tab.evaluate(() => __camMock.log.filter(e => e[0] === 'cancel')), ids.map(id => ['cancel', id]));
  assert.equal(await tab.evaluate(() => !!document.querySelector('iframe.sframe.on').wsCameraApply), false);
}

// Keep the real field, pointer PTT and span controller. Only the speech
// controller is simulated, so no microphone or transcription service is used.
function stubCameraVoice() {
  if (window !== window.top) return;
  // Other shell fields can initialize the shared controller before review.
  Object.defineProperty(window, 'WsVoiceInput', {
    configurable: true,
    set(api) {
      Object.defineProperty(window, 'WsVoiceInput', { configurable: true, writable: true, value: api });
      api.createController = createController;
    },
  });
  window.__takes = [];
  function createController(opts) {
    let state = 'idle';
    const settled = 'settled words';
    const change = (next, detail) => { state = next; opts.onStateChange(next, detail); };
    return {
      refreshCapabilities() {}, isEligible: () => true, getResolvedBackend: () => ({ id: 'stub' }),
      getState: () => state, canRetry: () => state === 'error', canKeepSettled: () => state === 'error',
      getSettledText: () => settled,
      async start() { change('recording'); opts.onPartial(settled); },
      stop() {
        change('transcribing');
        const error = { code: 'upstream_timeout' };
        change('error', { error });
        opts.onError(error);
      },
      retry() { change('transcribing', { retry: true }); },
      keepSettled() { change('idle'); opts.onFinal(settled); },
      cancel({ discardLast }) { __takes.push(discardLast); change('idle'); },
      destroy() {},
    };
  }
}

const scenarios = {
  async modal(browser) {
    const { ctx, tab, errors } = await open(browser, { features: ['capture.window.v1'], camera: true, instant: true });
    await tab.addInitScript(stubCameraVoice);
    await exposeCameraDraft(tab);
    await tab.goto(base + '/s/livesession');
    const { frame } = await sessionFrame(tab);
    await ready(tab);
    const editor = frame.locator('#ctext + .wsc-editor');
    await editor.focus();
    await watchCameraDraft(frame);
    await tab.evaluate(() => document.documentElement.setAttribute('data-desktop-titlebar', 'linux'));
    const drags = tab.locator('.dwrap > .top .tb-drag');
    const dragState = () => drags.evaluateAll(nodes => nodes.map(el => {
      const css = getComputedStyle(el);
      return [css.visibility, css.pointerEvents, css.getPropertyValue('app-region') || css.getPropertyValue('-webkit-app-region')];
    }));
    const baseline = await dragState();
    assert(baseline.some(([visible, pointer, region]) => visible === 'visible' && pointer === 'auto' && region === 'drag'),
      'Desktop titlebar has active native drag regions ' + JSON.stringify(baseline));
    const ids = [], focus = [];
    const trace = async phase => {
      const state = await tab.evaluate(() => {
        const active = doc => doc && [doc.activeElement?.tagName, doc.activeElement?.id, doc.activeElement?.className, doc.hasFocus()];
        return { shell: active(document), session: active(document.querySelector('iframe.sframe.on').contentDocument),
          settings: active(document.querySelector('#workflow-settings-card iframe')?.contentDocument) };
      });
      focus.push({ phase, ...state });
    };
    const shortcut = async opener => {
      await opener.focus();
      await trace('before');
      assert(await opener.evaluate(el => el.matches(':focus') && document.hasFocus()));
      // Electron owns Ctrl+Shift+A and delivers this event regardless of which document was focused.
      await tab.evaluate(() => __camMock.emit({ type: 'shortcut', target: 1 }));
      await tab.waitForFunction(n => __camMock.log.filter(([kind]) => kind === 'capture').length === n, ids.length + 1);
      ids.push(await tab.evaluate(async () => {
        await __camMock.collect();
        return __camMock.armed.id;
      }));
      await tab.evaluate(png => __camMock.freeze(png), (await tab.screenshot()).toString('base64'));
      await review(tab).waitFor();
      await trace('during');
      assert(await review(tab).evaluate(el => el === document.activeElement), 'review owns keyboard focus');
      assert.deepEqual(await dragState(), baseline.map(([, , region]) => ['hidden', 'none', region]));
      assert(await review(tab).locator('#desktop-caps').isVisible(), 'Linux captions follow review');
    };
    const escape = async opener => {
      await tab.keyboard.press('Escape');
      await assertReleased(tab, ...ids);
      await trace('after');
      focus.at(-1).restored = await opener.evaluate(el => el.matches(':focus') && document.hasFocus());
      assert.deepEqual(await dragState(), baseline);
    };

    await shortcut(editor);
    await escape(editor);
    const gear = tab.locator('#gear');
    await shortcut(gear);
    await tab.evaluate(() => window.wsOpenSettings('/settings'));
    assert.equal(await tab.locator('#workflow-settings[open]').count(), 0);
    await tab.keyboard.press('Control+k');
    assert.equal(await tab.evaluate(() => window.WsCommandModalOwner.isOpen()), false);
    assert.equal(await tab.evaluate(() => {
      window.WsCommandModalOwner.trigger('search-button', 'open');
      return window.WsCommandModalOwner.isOpen();
    }), false, 'direct search cannot open under review');
    await escape(gear);
    await tab.keyboard.press('Control+k');
    await tab.waitForFunction(() => window.WsCommandModalOwner.isOpen());
    await tab.evaluate(() => window.WsCommandModalOwner.close());

    await tab.evaluate(() => window.wsOpenSettings('/settings'));
    const settings = tab.locator('#workflow-settings:modal');
    const input = settings.frameLocator('#workflow-settings-card > iframe').locator('[data-settings-search]');
    await input.waitFor();
    await shortcut(input);
    await assertViewport(tab, frame);
    assert(await settings.evaluate(el => {
      const rect = el.getBoundingClientRect();
      const hit = document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2);
      return !!hit.closest('dialog.wcam-layer:modal');
    }), 'review receives pointer hits over open settings');
    await drag(tab, [400, 260], [720, 450]);
    await tab.locator('.wcam-layer[data-annotate-mode="draw"]').waitFor();
    assert.equal(await note(tab).count(), 0, 'no pre-attach note popover over settings');
    await drag(tab, [450, 340], [670, 340]);
    const undo = review(tab).locator('[data-annotate-action="undo"]');
    assert(await undo.isEnabled());
    await tab.keyboard.press('Control+z');
    assert(await undo.isDisabled(), 'undo reaches the drawing over settings');
    const attachBtn = review(tab).locator('[data-annotate-action="next"]');
    assert.equal((await attachBtn.textContent()).trim(), 'Attach');
    assert.equal(await attachBtn.getAttribute('title'), 'Attach to message (Enter)');
    await shot(tab, 'modal-settings-annotate');
    await escape(input);
    assert(await settings.locator('#desktop-caps').isVisible(), 'Linux captions return to settings');
    assert.equal(await input.inputValue(), '');
    await assertNoCameraWrites(frame, 'shortcut cancellations');
    assert(focus.every(state => state.phase !== 'after' || state.restored), 'restore prior keyboard focus ' + JSON.stringify(focus));

    // Close settings and verify shortcut -> Step-2 Enter attaches immediately and focuses #ctext.
    await tab.evaluate(() => document.getElementById('workflow-settings')?.click());
    await tab.waitForFunction(() => !document.querySelector('#workflow-settings[open]'));
    await shortcut(gear);
    await drag(tab, [300, 220], [500, 340]);
    await tab.locator('.wcam-layer[data-annotate-mode="draw"]').waitFor();
    await tab.keyboard.press('Enter');
    await assertReleased(tab, ...ids);
    await assertComposerFocused(tab, frame, 'shortcut instant attach');
    await tab.keyboard.type('typed immediately');
    assert(await frame.evaluate(() => document.getElementById('ctext').value.includes('typed immediately')),
      'typing after instant attach lands directly in composer');
    assert.deepEqual(errors, []);
    await ctx.close();
  },

  async secondary(browser) {
    const { ctx, tab, errors } = await open(browser, { features: ['capture.window.v1'], camera: true, instant: true });
    await exposeCameraDraft(tab);
    await tab.goto(base + '/s/livesession');
    const { frame } = await sessionFrame(tab);
    await ready(tab);
    await watchCameraDraft(frame);
    // A separate, square target at fractional DPR, shown letterboxed in the
    // 1280x800 shell. Place distinct colors just inside both crop corners.
    const target = await open(browser, { camera: true, secondary: true }, { width: 640, height: 640, dsf: 1.5 });
    await target.tab.goto(base + '/s/livesession');
    await sessionFrame(target.tab);
    await target.tab.evaluate(() => {
      const panel = document.createElement('div');
      panel.style.cssText = 'position:fixed;inset:0;background:black;z-index:8888';
      panel.innerHTML = '<div style="position:absolute;left:96px;top:112px;width:160px;height:128px;background:red">' +
        '<div style="position:absolute;right:0;bottom:0;width:80px;height:64px;background:blue"></div></div>';
      document.body.append(panel);
    });
    await cam(tab).click();
    await tab.locator('#wcam-pop .wcam-opt[data-target="2"]').click();
    await tab.waitForFunction(() => __camMock.armed?.target === 2);
    const id = await tab.evaluate(() => __camMock.armed.id);
    const snapshot = await target.tab.evaluate(id => __camMock.collect(id), id);
    const png = (await target.tab.screenshot()).toString('base64');
    await tab.evaluate(({ png, ...extra }) => __camMock.freeze(png, extra), { viewport: target.tab.viewportSize(), snapshot, png });
    await review(tab).waitFor();
    assert.deepEqual(await review(tab).locator('.wcam-img').evaluate(im => [im.naturalWidth, im.naturalHeight]), [960, 960]);
    // Content is 800x800, left offset 240, CSS scale 1.25.
    await drag(tab, [360, 140], [560, 300]);
    await shot(tab, 'secondary-crop');
    await review(tab).locator('[data-annotate-action="next"]').click();
    await assertReleased(tab, id);
    await assertComposerFocused(tab, frame, 'secondary instant attach');
    const crop = await frame.evaluate(async () => {
      const live = cameraTest.read();
      const capture = live.draft.capsules[0].payload.capture;
      const bitmap = await createImageBitmap(live.images[0].blob);
      const { width, height } = bitmap;
      const canvas = new OffscreenCanvas(width, height).getContext('2d');
      canvas.drawImage(bitmap, 0, 0);
      bitmap.close();
      return { source: capture.context.source, note: capture.note, rect: capture.rect, width, height,
        first: [...canvas.getImageData(0, 0, 1, 1).data], last: [...canvas.getImageData(width - 1, height - 1, 1, 1).data] };
    });
    assert.deepEqual(crop, { source: 'secondary', note: '', rect: { x: 96, y: 112, width: 160, height: 128 },
      width: 240, height: 192, first: [255, 0, 0, 255], last: [0, 0, 255, 255] });
    assert.deepEqual(target.errors, []);
    assert.deepEqual(errors, []);
    await target.ctx.close();
    await ctx.close();
  },

  async lostack(browser) {
    for (const mode of ['step2', 'full']) {
      const { ctx, tab, errors } = await open(browser, { features: ['capture.window.v1'], camera: true, holdReplies: 1 });
      await exposeCameraDraft(tab);
      await tab.goto(base + '/s/livesession');
      const { frame } = await sessionFrame(tab);
      await ready(tab);
      await watchCameraDraft(frame);
      await observeApply(frame);
      const id = await applyCrop(tab, mode);
      const first = await checkReply(tab, frame, id, 0);
      assert.equal(first.spec.note, '');
      assert.equal(first.spec.image.type, 'image/png');
      const read = () => frame.evaluate(async () => {
        if (!await wsSaveSessionDraft()) throw new Error('protected save failed');
        const live = cameraTest.read(), records = await cameraTest.records();
        return { calls: __insertions, live: live.draft, images: live.images.length,
          stored: records.protected.active.draft, storedImages: records.protected.active.images.length,
          regular: records.regular, projection: records.projection };
      });
      const inserted = await read();
      assert.equal(inserted.calls, 1);
      assert.equal(inserted.images, 1);
      assert.equal(inserted.storedImages, 1);
      assert.equal(inserted.live.capsules.length, 1);
      assert.equal(inserted.live.capsules[0].payload.capture.note, '');
      assert.deepEqual(inserted.live.capsules, inserted.stored.capsules);
      assert.equal(inserted.regular, null);
      assert.equal(inserted.projection, null);
      // Let the production deadline expire without clicking or cancelling.
      await tab.waitForFunction(() => !document.querySelector('.wcam-layer[aria-busy]'));
      assert.equal(await camState(tab), 'review', mode + ': timeout keeps review open');
      await feedback(tab, 'The session did not respond. Try again.');
      assert.equal(await review(tab).getAttribute('aria-busy'), null);
      assert(await review(tab).locator('.wcam-x').isEnabled());
      assert.equal(await tab.evaluate(() => __camMock.log.some(e => e[0] === 'cancel')), false);
      await shot(tab, 'lostack-retry-' + mode);
      if (mode === 'step2') await tab.keyboard.press('Enter');
      else await review(tab).locator('.wcam-full').click();
      assert.deepEqual(await checkReply(tab, frame, id, 1), first, mode + ': retry replays the original envelope and PNG');
      await assertReleased(tab, id);
      await assertComposerFocused(tab, frame, 'lostack-' + mode);
      assert.deepEqual(await read(), inserted, mode + ': one real insertion and unchanged protected draft');
      assert.deepEqual(errors, []);
      await ctx.close();
    }
  },

  async lateack(browser) {
    const { ctx, tab, errors } = await open(browser, { features: ['capture.window.v1'], camera: true, holdReplies: 2 });
    await exposeCameraDraft(tab);
    await tab.goto(base + '/s/livesession');
    const { frame } = await sessionFrame(tab);
    await ready(tab);
    await watchCameraDraft(frame);
    await observeApply(frame);
    const first = await applyCrop(tab, 'step2');
    await checkReply(tab, frame, first, 0);
    assert.equal(await camState(tab), 'review', 'waiting on first reply');
    assert.equal(await review(tab).getAttribute('aria-busy'), 'true');
    await tab.keyboard.press('Escape');
    await assertReleased(tab, first);

    const second = await applyCrop(tab, 'step2');
    await checkReply(tab, frame, second, 1);
    assert.equal(await camState(tab), 'review', 'waiting on second reply');
    assert.notEqual(second, first);
    const [old, current] = await tab.evaluate(() => __acks);
    assert.notEqual(current.requestId, old.requestId);
    // Deliver from the pinned window, then wait for all three posted
    // messages to be dispatched before checking the pending request.
    await frame.evaluate(([old, current]) => {
      for (const reply of [old, { ...current, gen: current.gen + 1 }, { ...current, requestId: old.requestId }])
        parent.postMessage(reply, location.origin);
    }, [old, current]);
    await tab.waitForFunction(() => __acks.length >= 5);
    assert.equal(await camState(tab), 'review', 'stale reply left the review intact');
    assert.equal(await review(tab).getAttribute('aria-busy'), 'true', 'late reply cannot finish another Apply');
    assert.equal(await tab.evaluate(() => __camMock.log.filter(e => e[0] === 'cancel').length), 1);
    await frame.evaluate(reply => parent.postMessage(reply, location.origin), current);
    await assertReleased(tab, first, second);
    assert.equal(await frame.evaluate(() => __insertions), 2);
    assert.deepEqual(errors, []);
    await ctx.close();
  },

  async text(browser) {
    const { ctx, tab, errors } = await open(browser, {});
    try {
      await tab.goto(base + '/s/livesession');
      const url = await tab.evaluate(() => new URL(document.documentElement.dataset.previewRegionModule, location.href).href);
      await tab.route('**/text-host', route => route.fulfill({ contentType: 'text/html', body: '<!doctype html><body>' }));
      await tab.goto(base + '/text-host');
      const results = await tab.evaluate(async url => {
        const mod = await import(url), results = [];
        const hidden = 'buried phrase', shown = 'Public phrase';
        const svg = css => '<svg width="320" height="180"><text id="paint" x="20" y="100" style="' + css + '">' + hidden + '</text></svg>';
        const html = css => '<div id="paint" style="' + css + '">' + hidden + '</div>';
        const cases = [
          ['masked', html('-webkit-text-security:disc'), ''],
          ['inherited', '<div style="-webkit-text-security:square"><span id="paint">' + hidden + '</span></div>', ''],
          ['alpha', html('color:rgba(127,7,3,0)'), ''],
          ['fill', html('-webkit-text-fill-color:rgba(0,220,0,0)'), ''],
          ['modern-alpha', html('color:color(display-p3 1 0 0 / 0)'), ''],
          ['svg-transparent', svg('fill:rgba(127,7,3,0)'), ''],
          ['svg-none', svg('fill:none;stroke:none'), ''],
          ['svg-opacity', svg('fill-opacity:0'), ''],
          ['svg-stroke-zero', svg('fill:none;stroke:red;stroke-opacity:0'), ''],
          ['svg-stroke-width', svg('fill:none;stroke:red;stroke-width:0'), ''],
          ['clip', html('position:absolute;clip:rect(0,0,0,0)'), ''],
          ['clip-path', html('clip-path:inset(100%)'), ''],
          ['filter', html('filter:opacity(0%)'), ''],
          ['filter-child', '<div style="filter:opacity(0)"><span id="paint">' + hidden + '</span></div>', ''],
          ['clip-child', '<div style="clip-path:inset(100%)"><span id="paint">' + hidden + '</span></div>', ''],
          ['mask-child', '<div style="mask-image:linear-gradient(transparent,transparent)"><span id="paint">' + hidden + '</span></div>', ''],
          ['svg-group', '<svg width="320" height="180"><g fill="none"><text id="paint" x="20" y="100">' + hidden + '</text></g></svg>', ''],
          ['before', '<div id="paint">' + shown + '<span style="-webkit-text-security:disc">' + hidden + '</span> later</div>', shown],
          ['after', '<div id="paint"><span style="-webkit-text-security:disc">' + hidden + '</span>' + shown + '</div>', shown],
          ['color-child', '<div style="color:transparent"><span id="paint" style="color:rgba(210,200,50,.8)">' + shown + '</span></div>', shown],
          ['color', html('color:rgba(210,200,50,.8)').replace(hidden, shown), shown],
          ['filter-visible', html('filter:opacity(.6)').replace(hidden, shown), shown],
          ['fill-visible', html('color:transparent;-webkit-text-fill-color:red').replace(hidden, shown), shown],
          ['svg-visible', svg('fill:rgba(210,20,50,.8);color:transparent').replace(hidden, shown), shown],
          ['svg-stroke', svg('fill:none;stroke:red;stroke-width:1;stroke-opacity:.5').replace(hidden, shown), shown],
        ];
        document.body.style.cssText = 'margin:0;font:16px/24px sans-serif;color:black';
        const sheet = new CSSStyleSheet();
        sheet.replaceSync('div{width:330px;height:104px}svg{display:block}');
        document.adoptedStyleSheets = [sheet];
        for (const [name, markup, expected] of cases) {
          document.body.innerHTML = markup;
          const snap = await mod.collectFrozenDOM(document, { maxNodes: 1500, deadline: performance.now() + 750 });
          const context = mod.regionContext(snap, { x: 0, y: 0, width: 500, height: 300 }, 'main');
          results.push({ name, expected, valid: !!mod.validSnapshot(snap),
            row: snap.nodes.find(n => n.segment.endsWith('#paint')),
            frozen: snap.nodes.flatMap(n => n.text ? [n.text] : []),
            texts: context.nodes.flatMap(n => n.text ? [n.text] : []) });
        }
        // Same-origin frames share the ancestor's suppression, while a
        // following sibling keeps its visible text and matching cues.
        document.body.innerHTML = '<div style="filter:opacity(0)"><iframe></iframe></div><p id="paint">' + shown + '</p>';
        const frame = document.querySelector('iframe');
        await new Promise(resolve => { frame.onload = resolve; frame.srcdoc = '<p>' + hidden + '</p>'; });
        const snap = await mod.collectFrozenDOM(document, { maxNodes: 1500, deadline: performance.now() + 750 });
        results.push({ name: 'nested-frame', expected: shown, valid: !!mod.validSnapshot(snap),
          row: snap.nodes.find(n => n.segment === 'p#paint'),
          frozen: snap.nodes.flatMap(n => n.text ? [n.text] : []),
          texts: mod.regionContext(snap, { x: 0, y: 0, width: 500, height: 300 }, 'main').nodes.flatMap(n => n.text ? [n.text] : []) });
        return results;
      }, url);
      for (const r of results) {
        assert(r.valid, r.name + ': valid frozen snapshot');
        assert(r.row, r.name + ': matching row retained');
        assert.deepEqual(r.frozen, r.expected ? [r.expected] : [], r.name + ': transient text');
        assert.deepEqual(r.texts, r.expected ? [r.expected] : [], r.name + ': selected text');
        assert.equal(r.row.text, r.expected || undefined, r.name + ': own excerpt');
        if (!r.expected) assert.equal(r.row.textRect, undefined, r.name + ': no text bounds');
      }
      assert.deepEqual(errors, []);
      console.log(results.length + ' production collector text cases passed');
    } finally { await ctx.close(); }
  },
  async order(browser) {
    const { ctx, tab, errors } = await open(browser, {});
    try {
      const opaque = '/s/livesession/fs/cap/example/order.html';
      const responder = fs.readFileSync(path.join(__dirname, '../assets/generated/capture-responder.mjs'), 'utf8');
      await tab.route('**' + opaque, route => route.fulfill({ contentType: 'text/html', body:
        '<!doctype html><style>body{margin:0}div{width:90px;height:60px}</style>' +
        '<div id="opaqueTop" style="position:absolute"></div><div id="opaqueBottom"></div>' +
        '<script>(function(){' + responder + '})();</script>' }));
      await tab.goto(base + '/s/livesession');
      const url = await tab.evaluate(() => new URL(document.documentElement.dataset.previewRegionModule, location.href).href);
      // Run in the preview's direct parent, as required by the responder.
      await tab.route('**/order-host', route => route.fulfill({ contentType: 'text/html', body:
        '<!doctype html><style>body{margin:0}div{width:100px;height:80px}</style><body>' }));
      await tab.goto(base + '/order-host');
      const results = await tab.evaluate(async ({ opaque, url }) => {
        const mod = await import(url);
        const doc = document;
        const freeze = async () => mod.validSnapshot(structuredClone(await mod.collectFrozenDOM(doc, {
          deadline: performance.now() + 750, maxNodes: 1500,
        })));
        const select = (snap, x, y) => {
          const c = mod.regionContext(snap, { x: x - 2, y: y - 2, width: 4, height: 4 }, 'main');
          return c.hits.map(id => c.nodes.find(n => n.id === id).segment);
        };
        const cases = [];
        for (const [markup, x] of [
          ['<div id="auto" style="position:absolute;left:85px"></div><div id="static"></div>', 92],
          ...['transform:translateX(0)', 'position:absolute;z-index:0'].map(style => [
            '<div id="group" style="' + style + '"><div id="child" style="position:absolute;z-index:999"></div></div>' +
            '<div id="sibling" style="position:absolute;top:0;z-index:1"></div>', 40]),
          ['<dialog id="modal" style="margin:0;width:100px;height:80px"></dialog>' +
            '<div id="page" style="position:absolute;z-index:100"></div>', 40],
          ['<div id="target" style="position:absolute"></div>' +
            '<div id="decor" style="position:absolute;pointer-events:none;z-index:9"></div>', 40],
        ]) {
          doc.body.innerHTML = markup;
          doc.querySelector('dialog')?.showModal();
          const hit = doc.elementFromPoint(x, 30);
          const snap = await freeze();
          doc.body.replaceChildren();
          cases.push({ expected: hit.localName + '#' + hit.id, hits: select(snap, x, 30) });
        }

        // The iframe border and scale move the sampled centre. A page
        // sibling covers only the right half of the same-origin child.
        doc.body.innerHTML = '<section class="pv-sand-stage"></section>' +
          '<div id="cover" style="position:absolute;left:125px;top:45px;z-index:1"></div>';
        const add = async (left, sandbox) => {
          const f = doc.createElement('iframe');
          f.style.cssText = 'position:absolute;top:40px;left:' + left + 'px;width:100px;height:70px;border:3px solid;transform-origin:0 0;transform:scale(2)';
          if (sandbox) { f.sandbox = 'allow-scripts'; f.src = opaque; }
          else f.srcdoc = '<!doctype html><style>body{margin:0}div{width:90px;height:60px}</style>' +
            '<div id="inner" style="position:absolute;z-index:999"></div><div id="base"></div>';
          await new Promise(resolve => { f.onload = resolve; doc.querySelector('section').appendChild(f); });
        };
        await add(20, false);
        await add(300, true);
        const snap = await freeze();
        doc.body.replaceChildren();
        return { cases, inner: select(snap, 70, 80), cover: select(snap, 155, 80), opaque: select(snap, 355, 80) };
      }, { opaque, url });
      const named = hits => hits.filter(s => s.includes('#'));
      const expected = [
        ['div#auto', 'div#static'], ['div#sibling', 'div#group', 'div#child'],
        ['div#sibling', 'div#group', 'div#child'], ['dialog#modal', 'div#page'], ['div#target', 'div#decor'],
      ];
      results.cases.forEach(({ hits, expected: actual }, i) => {
        assert.equal(hits[0], actual, 'frozen first hit matches Chromium ' + JSON.stringify(hits));
        assert.deepEqual(named(hits), expected[i]);
      });
      for (const [hits, order] of [
        [results.inner, ['div#inner', 'div#base']],
        [results.cover, ['div#cover', 'div#inner', 'div#base']],
        [results.opaque, ['div#opaqueTop', 'div#opaqueBottom']],
      ]) {
        assert.equal(hits[0], order[0], JSON.stringify(hits));
        assert.deepEqual(named(hits), order);
      }
      assert.deepEqual(errors, []);
    } finally { await ctx.close(); }
  },

  // The real shell collector must dispatch from the session owner, while
  // opaque previews retain the direct-parent guard and stale-frame rejection.
  async owner(browser) {
    for (const secondary of [false, true]) {
      const { ctx, tab, errors } = await open(browser, { camera: true, secondary,
        features: ['capture.window.v1', 'capture.region-context.v1'] });
      try {
        const opaque = '/s/livesession/fs/cap/example/owner.html';
        const responder = fs.readFileSync(path.join(__dirname, '../assets/generated/capture-responder.mjs'), 'utf8');
        await tab.route('**' + opaque, route => route.fulfill({ contentType: 'text/html', body:
          '<!doctype html><style>body{margin:0}div{width:90px;height:60px}</style>' +
          '<div id="opaqueTop" style="position:absolute">Opaque card</div><div id="opaqueBottom"></div>' +
          '<script>addEventListener("message",e=>{if(e.data?.wsPreviewSnapshot)parent.postMessage({ownerTrace:{parent:e.source===parent,top:e.source===top,keys:Object.keys(e.data.wsPreviewSnapshot).sort()}},"*")});' +
          responder + '</script>' }));
        await tab.goto(base + '/s/livesession');
        const { frame } = await sessionFrame(tab);
        await frame.waitForFunction(() => typeof window.wsPreviewSnapshotOwner === 'function');
        if (!secondary) {
          await ready(tab);
          await cam(tab).click();
          await tab.locator('#wcam-pop .wcam-opt').first().click();
          await tab.waitForFunction(() => document.getElementById('camera').getAttribute('data-camera-state') === 'armed');
        }
        await tab.evaluate(() => {
          const f = document.querySelector('iframe.sframe.on');
          f.style.cssText = 'position:fixed;left:180px;top:90px;width:900px;height:650px;transform-origin:0 0;transform:scale(.8);border:3px solid';
        });
        await frame.evaluate(async opaque => {
          window.__ownerTrace = []; window.__opaqueReplies = 0; window.__invalidate = '';
          const stage = document.createElement('section');
          stage.className = 'pv-sand-stage';
          stage.style.cssText = 'position:fixed;left:20px;top:30px;width:300px;height:200px;z-index:99999';
          const f = document.createElement('iframe'); f.id = 'owned'; f.sandbox = 'allow-scripts'; f.src = opaque;
          f.style.cssText = 'position:absolute;left:10px;top:10px;width:100px;height:70px;border:2px solid;transform-origin:0 0;transform:scale(1.5)';
          await new Promise(resolve => { f.onload = resolve; stage.appendChild(f); document.body.prepend(stage); });
          addEventListener('message', e => {
            if (e.source !== f.contentWindow || e.origin !== 'null') return;
            if (e.data?.ownerTrace) __ownerTrace.push({ ...e.data.ownerTrace, origin: e.origin });
            if (e.data?.wsPreviewSnapshot) {
              __opaqueReplies++;
              if (__invalidate === 'bounds') f.style.left = (parseInt(f.style.left) + 4) + 'px';
              if (__invalidate === 'session') parent.document.querySelector('iframe.sframe.on').style.left = '184px';
              if (__invalidate === 'eligibility') f.parentElement.className = '';
              if (__invalidate === 'navigation') {
                window.__navigated = new Promise(resolve => f.addEventListener('load', resolve, { once: true }));
                f.src = opaque + '?navigated';
              }
            }
          });
          // An unrelated sandbox receives no snapshot asks.
          const unsupported = document.createElement('iframe'); unsupported.sandbox = 'allow-scripts';
          unsupported.style.cssText = 'position:fixed;left:400px;top:30px;width:100px;height:70px';
          unsupported.srcdoc = '<script>onmessage=e=>{if(e.data?.wsPreviewSnapshot)parent.postMessage({unsupportedAsk:true},"*")}</script>';
          await new Promise(resolve => { unsupported.onload = resolve; document.body.prepend(unsupported); });
          window.__unsupportedAsks = 0;
          addEventListener('message', e => { if (e.data?.unsupportedAsk) __unsupportedAsks++; });
        }, opaque);
        assert.equal(await tab.evaluate(() => {
          const outer = document.querySelector('iframe.sframe.on');
          return outer.contentWindow.wsPreviewSnapshotOwner(outer, '00000000-0000-0000-0000-000000000000', 10, 100);
        }), false, 'owner function rejects a target from a different document');
        assert.equal(await frame.evaluate(() => wsPreviewSnapshotOwner(document.querySelector('iframe[sandbox][srcdoc]'),
          '00000000-0000-0000-0000-000000000000', 10, 100)), false, 'owner function rejects unsupported local frames');
        // A parked session must never be visited.
        await tab.evaluate(async () => {
          const f = document.createElement('iframe'); f.className = 'sframe';
          f.srcdoc = '<div id="parked">Parked card</div>';
          await new Promise(resolve => { f.onload = resolve; document.body.prepend(f); });
        });
        const collect = () => tab.evaluate(() => __camMock.collect(__camMock.armed?.id || 'owner-test'));
        const snapshot = await collect();
        assert(snapshot && snapshot.partial, 'unsupported frames make the generation partial');
        const top = snapshot.nodes.find(n => n.segment === 'div#opaqueTop');
        assert(top && top.text === 'Opaque card', 'nested opaque responder joins the production shell generation');
        const geometry = await tab.evaluate(() => {
          const outer = document.querySelector('iframe.sframe.on'), d = outer.contentDocument;
          const inner = d.getElementById('owned'), a = outer.getBoundingClientRect(), b = inner.getBoundingClientRect();
          const sx = a.width / outer.offsetWidth, sy = a.height / outer.offsetHeight;
          return { x: a.x + (outer.clientLeft + b.x + inner.clientLeft * b.width / inner.offsetWidth) * sx,
            y: a.y + (outer.clientTop + b.y + inner.clientTop * b.height / inner.offsetHeight) * sy,
            width: 90 * b.width / inner.offsetWidth * sx, height: 60 * b.height / inner.offsetHeight * sy };
        });
        for (const k of Object.keys(geometry)) assert(Math.abs(top.rect[k] - geometry[k]) < .01, k + ': shell/session/card projection');
        const context = await tab.evaluate(async rect => {
          const mod = await import(document.documentElement.dataset.previewRegionModule);
          return mod.regionContext(__camMock.snapshot, { x: rect.x + 2, y: rect.y + 2, width: rect.width - 4, height: rect.height - 4 }, 'main');
        }, top.rect);
        assert.equal(context.nodes.find(n => n.id === context.hits[0]).segment, 'div#opaqueTop');
        assert(context.nodes.some(n => n.segment === 'div#opaqueBottom'), 'overlapping sibling retained in crop context');
        assert(!/Parked card|parked/.test(JSON.stringify(snapshot)), 'non-owner parked frame excluded');
        assert.deepEqual(await frame.evaluate(() => __ownerTrace), [{ parent: true, top: false,
          keys: ['maxNodes', 'remaining', 'token'], origin: 'null' }]);
        // Same-origin top can address the child WindowProxy, but is still
        // not its parent. The real responder must reject this wrong sender.
        await tab.evaluate(() => {
          const d = document.querySelector('iframe.sframe.on').contentDocument;
          d.getElementById('owned').contentWindow.postMessage({ wsPreviewSnapshot: {
            token: '00000000-0000-0000-0000-000000000000', maxNodes: 100, remaining: 700 } }, '*');
        });
        await frame.waitForFunction(() => __ownerTrace.length === 2);
        // Drain both message queues using a positive owner collection.
        await collect();
        assert.equal(await frame.evaluate(() => __opaqueReplies), 2, 'wrong/non-owner sender receives no snapshot');
        assert.deepEqual(await frame.evaluate(() => __ownerTrace[1]), { parent: false, top: true,
          keys: ['maxNodes', 'remaining', 'token'], origin: 'null' });
        for (const invalidation of ['bounds', 'session', 'navigation', 'eligibility']) {
          await frame.evaluate(kind => { __invalidate = kind; }, invalidation);
          const stale = await collect();
          if (invalidation === 'navigation') await frame.evaluate(() => __navigated.then(() => true));
          assert(stale.partial && !stale.nodes.some(n => n.segment === 'div#opaqueTop'), invalidation + ': stale snapshot rejected');
        }
        assert.equal(await frame.evaluate(() => __unsupportedAsks), 0, 'no asks to unrelated unsupported frames');
        assert.deepEqual(errors, []);
      } finally { await ctx.close(); }
    }
  },

  // Wide and compact status bars: the camera sits right of the gear and fits.
  async layout(browser) {
    for (const v of [{ width: 1280, height: 800 }, { width: 760, height: 800 }, { width: 360, height: 740 }]) {
      const { ctx, tab, errors } = await open(browser, { features: ['capture.window.v1'], camera: true }, v);
      await tab.goto(base + '/s/livesession');
      await sessionFrame(tab);
      await ready(tab);
      await assertBeside(tab, v.width + 'px');
      assert.equal(await cam(tab).getAttribute('aria-disabled'), 'false');
      await cam(tab).click();
      await tab.locator('#wcam-pop .wcam-opt').first().waitFor();
      const pop = await tab.evaluate(() => { const r = document.getElementById('wcam-pop').getBoundingClientRect(); return { l: r.left, r: r.right, t: r.top, b: r.bottom, vw: innerWidth, vh: innerHeight }; });
      assert(pop.l >= 0 && pop.r <= pop.vw && pop.t >= 0 && pop.b <= pop.vh, v.width + ': picker inside viewport ' + JSON.stringify(pop));
      await shot(tab, 'layout-' + v.width + '-picker');
      await tab.keyboard.press('Escape');
      await shot(tab.locator('.shell-bottom'), 'layout-' + v.width + '-bar');
      assert.deepEqual(errors, []);
      await ctx.close();
    }
  },

  // Footer fit (ticket 261212): at 601-900px an idle or armed camera must not
  // clip or overlap the real right-side telemetry in any shipped language, the
  // left group goes icon-only with names kept in title/aria-label, and the dot
  // and freeze shortcut stay when armed. Windows' longer shortcut is the worst
  // case; macOS is covered for English.
  async fit(browser) {
    const at = Date.now();
    const usage = [{ harness: 'claude', asOf: at, windows: [
      { kind: 'five_hour', percent: 20, asOf: at, resetsAt: at + 3 * 3600000 },
      { kind: 'seven_day', percent: 53, asOf: at, resetsAt: at + 4 * 86400000 }] },
    { harness: 'codex', asOf: at, windows: [{ kind: 'seven_day', percent: 38, asOf: at, resetsAt: at + 4 * 86400000 }] }];
    const runs = [['en', 'Win32'], ['ko', 'Win32'], ['de', 'Win32'], ['fr', 'Win32'], ['es', 'Win32'], ['ja', 'Win32'], ['en', 'MacIntel']];
    for (const [lang, platform] of runs) {
      const { ctx, tab, errors } = await open(browser, { features: ['capture.window.v1'], camera: true, platform });
      await ctx.addCookies([{ name: 'ws_dashboard_lang', value: lang, url: base }]);
      await ctx.route('**/*', route => {
        const u = new URL(route.request().url());
        if (u.origin !== new URL(base).origin) return route.abort();
        if (u.pathname === '/rail/usage') return route.fulfill({ json: { entries: usage, warnPercent: 80, critPercent: 95 } });
        return route.continue();
      });
      await tab.goto(base + '/s/livesession');
      await sessionFrame(tab);
      await ready(tab);
      assert.equal(await tab.locator('html').getAttribute('data-lang'), lang, 'live dashboard language matches ' + lang);
      await tab.locator('.usage-meter').first().waitFor({ state: 'attached' });
      const keys = platform === 'MacIntel' ? '⌘⇧A' : 'Ctrl+Shift+A';
      for (const width of [360, 601, 640, 760, 900, 901, 1280]) {
        await tab.setViewportSize({ width, height: 840 });
        await ready(tab);
        await tab.evaluate(() => document.fonts.ready);
        for (const mode of ['idle', 'armed']) {
          const tag = lang + '/' + platform + '/' + width + '/' + mode;
          await cam(tab).click();
          await tab.locator('#wcam-pop .wcam-opt').first().waitFor();
          const pop = await tab.evaluate(() => {
            const picker = document.getElementById('wcam-pop'), hd = picker.querySelector('.wcam-hd');
            const title = hd.querySelector('.wcam-title'), to = hd.querySelector('.wcam-to');
            const r = picker.getBoundingClientRect(), h = hd.getBoundingClientRect(), cs = getComputedStyle(hd);
            const a = title.getBoundingClientRect(), b = to.getBoundingClientRect();
            const visible = (el, box) => el.checkVisibility() && box.width > 0 && box.height > 0 &&
              el.scrollWidth <= el.clientWidth && el.scrollHeight <= el.clientHeight &&
              box.left >= h.left - 0.5 && box.right <= h.right + 0.5 && box.top >= h.top - 0.5 && box.bottom <= h.bottom + 0.5;
            return { l: r.left, r: r.right, t: r.top, b: r.bottom, vw: innerWidth, vh: innerHeight,
              to: to.textContent.trim(), toClip: to.scrollWidth - to.clientWidth, toR: b.right,
              toOv: getComputedStyle(to).textOverflow, hdOver: hd.scrollWidth - hd.clientWidth,
              bothVisible: visible(title, a) && visible(to, b), beside: b.left >= a.right - 0.5,
              toBelowTitle: b.top >= a.bottom - 0.5,
              spare: h.width - parseFloat(cs.paddingLeft) - parseFloat(cs.paddingRight) - a.width - parseFloat(cs.columnGap) - b.width,
              title: title.textContent.trim(), aria: picker.getAttribute('aria-label'), full: to.title };
          });
          assert(pop.l >= 0 && pop.r <= pop.vw && pop.t >= 0 && pop.b <= pop.vh, tag + ': picker inside viewport ' + JSON.stringify(pop));
          assert(pop.to.length > 3, tag + ': picker names the pinned recipient ' + pop.to);
          assert(pop.toClip <= 0, tag + ': pinned recipient label is not clipped ' + JSON.stringify(pop));
          assert(pop.hdOver <= 0 && pop.toR <= pop.r + 0.5, tag + ': picker header does not overflow ' + JSON.stringify(pop));
          assert.equal(pop.toOv, 'clip', tag + ': recipient is never ellipsized');
          assert(pop.to.includes('livesession') && pop.full === 'livesession', tag + ': full recipient id is visible ' + JSON.stringify(pop));
          assert(pop.title.length > 0 && pop.aria === pop.title, tag + ': picker title and accessible label intact ' + JSON.stringify(pop));
          assert(pop.bothVisible && (pop.beside || pop.toBelowTitle), tag + ': full title and recipient without overlap ' + JSON.stringify(pop));
          if (Math.abs(pop.spare) > 0.5) assert.equal(pop.toBelowTitle, pop.spare < 0, tag + ': chip wraps only when needed ' + JSON.stringify(pop));
          if (lang === 'en') assert.match(pop.to, /^To \S/);
          if (width === 360) await shot(tab.locator('#wcam-pop'), 'picker-' + lang + '-' + platform + '-' + mode);
          if (mode === 'armed') {
            await tab.locator('#wcam-pop .wcam-opt').first().click();
            await tab.waitForFunction(() => document.getElementById('camera').getAttribute('data-camera-state') === 'armed');
          } else {
            await tab.keyboard.press('Escape');
          }
          const m = await tab.evaluate(async () => {
            for (let i = 0; i < 3; i++) await new Promise(r => requestAnimationFrame(r));
            const $ = id => document.getElementById(id), n = Math.round;
            const bar = $('shell-bottom'), left = $('slot-bot-left'), right = $('slot-bot-right'), c = $('camera');
            const lr = left.getBoundingClientRect(), rr = right.getBoundingClientRect(), cr = c.getBoundingClientRect(), br = bar.getBoundingClientRect();
            const kids = Array.from(right.children).filter(e => getComputedStyle(e).display !== 'none');
            const kr = kids.map(e => ({ cls: e.className, r: e.getBoundingClientRect() }));
            const hit = kids.map(e => { const r = e.getBoundingClientRect(); const t = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2); return !!t && e.contains(t); });
            const lefts = Array.from(left.querySelectorAll('.bot-btn,button')).filter(e => getComputedStyle(e).display !== 'none' && e.id !== 'camera')
              .map(e => ({ id: e.id || e.className, w: n(e.getBoundingClientRect().width), name: e.getAttribute('aria-label') || e.getAttribute('title') || '', lbl: !!e.querySelector('.bot-lbl') && getComputedStyle(e.querySelector('.bot-lbl')).display !== 'none' }));
            return { vw: innerWidth, bar: [br.left, br.right], left: [lr.left, lr.right], leftOver: left.scrollWidth - left.clientWidth,
              right: [rr.left, rr.right], rightOver: right.scrollWidth - right.clientWidth, cam: [cr.left, cr.right, cr.width],
              kids: kr.map(k => [k.cls, k.r.left, k.r.right]), hit, lefts,
              state: c.getAttribute('data-camera-state'), title: c.title, label: c.getAttribute('aria-label'),
              dot: getComputedStyle(c.querySelector('.wcam-dot')).display, kbd: c.querySelector('.wcam-kbd').textContent, kbdShown: c.querySelector('.wcam-kbd').getBoundingClientRect().width };
          });
          const J = JSON.stringify(m);
          assert.equal(m.state, mode, tag);
          assert(m.cam[0] >= m.left[0] - 0.5 && m.cam[1] <= m.left[1] + 0.5, tag + ': camera not clipped by the left cell ' + J);
          assert(m.cam[1] <= m.vw, tag + ': camera inside viewport ' + J);
          assert(m.leftOver <= 0 && m.rightOver <= 0, tag + ': neither cell scrolls/clips ' + J);
          assert(m.kids.length > 0, tag + ': real right controls present');
          for (const k of m.kids) {
            assert(k[1] >= m.left[1] - 0.5, tag + ': right control ' + k[0] + ' does not overlap the left group ' + J);
            assert(k[1] >= m.right[0] - 0.5 && k[2] <= m.right[1] + 0.5 && k[2] <= m.vw + 0.5, tag + ': right control ' + k[0] + ' not clipped ' + J);
          }
          assert(m.hit.every(Boolean), tag + ': right controls reachable ' + J);
          for (const b of m.lefts) assert(b.name.length > 0, tag + ': left control keeps an accessible name ' + J);
          if (width <= 900) assert(m.lefts.every(b => !b.lbl), tag + ': narrow bar with camera is icon-only ' + J);
          else assert(m.lefts.some(b => b.lbl), tag + ': wide bar keeps labels ' + J);
          if (mode === 'armed') {
            assert.equal(m.dot, 'block', tag + ': armed dot');
            assert.equal(m.label && m.title.includes(keys), true, tag + ': title names ' + keys + ' ' + J);
            if (width > 600) { assert.equal(m.kbd, keys, tag); assert(m.kbdShown > 0, tag + ': shortcut visible ' + J); }
            else assert.equal(m.kbdShown, 0, tag + ': compact hides shortcut text, title keeps it');
          }
          if ([360, 601, 760, 900, 901, 1280].includes(width)) await shot(tab.locator('.shell-bottom'), 'fit-' + lang + '-' + platform + '-' + width + '-' + mode);
          if (mode === 'armed') await cam(tab).click();
          assert.equal(await camState(tab), 'idle', tag);
        }
      }
      // A pinned label that grows after the popup opened still wraps inside it.
      await tab.setViewportSize({ width: 360, height: 840 });
      await ready(tab);
      await cam(tab).click();
      await tab.locator('#wcam-pop .wcam-opt').first().waitFor();
      const longLabel = lang + ' ' + 'VeryLongSessionLabelWithoutSpaces'.repeat(4) + ' second words that wrap';
      const grown = await tab.evaluate(label => {
        const to = document.querySelector('#wcam-pop .wcam-to'), hd = document.querySelector('#wcam-pop .wcam-hd'), p = document.getElementById('wcam-pop').getBoundingClientRect();
        to.textContent = label;
        const r = to.getBoundingClientRect(), title = hd.querySelector('.wcam-title').getBoundingClientRect();
        return { ownRow: r.top >= title.bottom - 0.5, lines: Math.round(r.height / parseFloat(getComputedStyle(to).lineHeight)), r: r.right, l: r.left, pr: p.right, pl: p.left,
          hdOver: hd.scrollWidth - hd.clientWidth, toOver: to.scrollWidth - to.clientWidth, full: to.textContent === label };
      }, longLabel);
      assert(grown.ownRow && grown.lines > 1 && grown.full && grown.hdOver <= 0 && grown.toOver <= 0 && grown.r <= grown.pr + 0.5 && grown.l >= grown.pl - 0.5, lang + ': grown label wraps in the picker ' + JSON.stringify(grown));
      if (lang === 'ja' || lang === 'es') await shot(tab.locator('#wcam-pop'), 'picker-' + lang + '-long-label');
      await tab.keyboard.press('Escape');
      assert.deepEqual(errors, []);
      await ctx.close();
    }
  },

  // A Desktop host without a session shows the camera disabled.
  async nosession(browser) {
    const { ctx, tab, errors } = await open(browser, { features: ['capture.window.v1'], camera: true });
    await tab.goto(base + '/');
    await tab.waitForFunction(() => { const b = document.getElementById('camera'); return b && !b.hidden; });
    assert.equal(await cam(tab).getAttribute('data-camera'), 'nosession');
    assert.equal(await cam(tab).getAttribute('aria-disabled'), 'true');
    assert.equal(await cam(tab).getAttribute('title'), 'Open a session to capture a window');
    await cam(tab).click({ force: true }); // aria-disabled: still focusable and announced
    assert.equal(await tab.locator('#wcam-pop').count(), 0, 'no picker without a session');
    assert(/Open a session to capture a window/.test((await toasts(tab)).join('|')), 'no-session click explains itself');
    await shot(tab.locator('.shell-bottom'), 'nosession-bar');
    assert.deepEqual(errors, []);
    await ctx.close();
  },

  // An older Desktop app: declared caps without the feature, or a legacy
  // bridge without declarations, both show an honest unavailable control. A
  // plain browser shows nothing.
  async older(browser) {
    const lazyPreview = async frame => {
      assert.equal(await frame.evaluate(() => typeof window.wsPreviewSnapshotOwner), 'undefined');
      assert.equal(await frame.evaluate(() => {
        const url = new URL(document.documentElement.dataset.previewRegionModule, location.href).href;
        return performance.getEntriesByType('resource').some(e => e.name === url);
      }), false, 'browser and older-host sessions keep the preview module lazy');
    };
    for (const opt of [{ features: [] }, { features: ['capture.window.v1'] }, { legacyDesktop: true }]) {
      const { ctx, tab, errors } = await open(browser, opt);
      await tab.goto(base + '/s/livesession');
      await lazyPreview((await sessionFrame(tab)).frame);
      await tab.waitForFunction(() => { const b = document.getElementById('camera'); return b && !b.hidden; });
      assert.equal(await cam(tab).getAttribute('data-camera'), 'unavailable', JSON.stringify(opt));
      assert.equal(await cam(tab).getAttribute('aria-disabled'), 'true');
      assert.equal(await cam(tab).getAttribute('title'), 'Window capture needs a newer Werkschaft app');
      await cam(tab).click({ force: true });
      assert.equal(await tab.locator('#wcam-pop').count(), 0);
      assert(/needs a newer Werkschaft app/.test((await toasts(tab)).join('|')), 'older-host click explains itself');
      if (opt.legacyDesktop) await shot(tab.locator('.shell-bottom'), 'older-bar');
      assert.deepEqual(errors, []);
      await ctx.close();
    }
    const { ctx, tab } = await open(browser, {});
    await tab.goto(base + '/s/livesession');
    await lazyPreview((await sessionFrame(tab)).frame);
    assert.equal(await cam(tab).getAttribute('hidden'), '', 'plain browser: no camera');
    await ctx.close();
  },

  // Picker keyboard: focus lands on the first window, arrows/Home/End move,
  // Esc closes and returns focus; armed click cancels with cancel(id).
  async picker(browser) {
    const { ctx, tab, errors } = await open(browser, { features: ['capture.window.v1'], camera: true });
    await tab.goto(base + '/s/livesession');
    await sessionFrame(tab);
    await ready(tab);
    await cam(tab).focus();
    await tab.keyboard.press('Enter');
    await tab.locator('#wcam-pop .wcam-opt').first().waitFor();
    assert.equal(await cam(tab).getAttribute('aria-expanded'), 'true');
    const focused = () => tab.evaluate(() => document.activeElement && document.activeElement.getAttribute('data-target'));
    assert.equal(await focused(), '1');
    await tab.keyboard.press('ArrowDown'); assert.equal(await focused(), '2');
    await tab.keyboard.press('ArrowDown'); assert.equal(await focused(), '1', 'wraps');
    await tab.keyboard.press('End'); assert.equal(await focused(), '2');
    await tab.keyboard.press('Home'); assert.equal(await focused(), '1');
    await tab.keyboard.press('ArrowUp'); assert.equal(await focused(), '2');
    const head = await tab.locator('#wcam-pop .wcam-to').textContent();
    assert.match(head, /^To \S/, 'picker names the pinned recipient');
    assert.match(await tab.locator('#wcam-pop .wcam-hint').textContent(), /press (Ctrl\+Shift\+A|⌘⇧A) to freeze/);
    await shot(tab.locator('#wcam-pop'), 'picker-keyboard');
    await tab.keyboard.press('Escape');
    assert.equal(await tab.locator('#wcam-pop').count(), 0);
    assert.equal(await tab.evaluate(() => document.activeElement && document.activeElement.id), 'camera', 'focus returns');
    assert.equal(await camState(tab), 'idle');
    // Outside pointerdown closes too.
    await cam(tab).click();
    await tab.locator('#wcam-pop .wcam-opt').first().waitFor();
    await tab.mouse.click(640, 200);
    await tab.waitForFunction(() => !document.getElementById('wcam-pop'));
    // Arm by keyboard, then cancel by clicking the armed control.
    await cam(tab).focus();
    await tab.keyboard.press('Enter');
    await tab.locator('#wcam-pop .wcam-opt').first().waitFor();
    await tab.keyboard.press('ArrowDown');
    await tab.keyboard.press('Enter');
    await tab.waitForFunction(() => document.getElementById('camera').getAttribute('data-camera-state') === 'armed');
    const armed = await tab.evaluate(() => ({ log: __camMock.log.slice(), pressed: document.getElementById('camera').getAttribute('aria-pressed'),
      title: document.getElementById('camera').title, kbd: document.querySelector('#camera .wcam-kbd').textContent }));
    assert.deepEqual(armed.log[0].slice(0, 1).concat(armed.log[0].slice(2)), ['arm', 2]);
    assert.equal(armed.pressed, 'true');
    assert.match(armed.title, /^Armed: press .+ to freeze · click to cancel$/);
    assert(armed.kbd.length > 0, 'wide bar shows the shortcut');
    await shot(tab.locator('.shell-bottom'), 'picker-armed-bar');
    await cam(tab).click();
    assert.equal(await camState(tab), 'idle');
    const log = await tab.evaluate(() => __camMock.log);
    assert.deepEqual(log[1], ['cancel', log[0][1]], 'armed click cancels with the same id');
    assert.deepEqual(errors, []);
    await ctx.close();
  },

  // The full capture at device scale 2: outer modal, pinned session,
  // draw/move/resize/reselect, note text retention (a deliberate clear
  // included), rejected Apply and retry through the real protected composer.
  async flow(browser) {
    const { ctx, tab, errors } = await open(browser, { features: ['capture.window.v1'], camera: true }, { width: 1280, height: 800, dsf: 2 });
    await exposeCameraDraft(tab);
    await tab.goto(base + '/s/livesession');
    const { frame } = await sessionFrame(tab);
    await ready(tab);
    await watchCameraDraft(frame);
    await tab.evaluate(insertCaptureFixture);
    await frame.evaluate(() => {
      const marker = document.createElement('div');
      marker.style.cssText = 'position:fixed;left:10px;top:70px';
      marker.textContent = 'Inside session';
      document.body.prepend(marker);
    });
    const id = await armAndFreeze(tab, { stale: true, armedShot: 'flow-armed-bar', checkDraft: label => assertNoCameraWrites(frame, label) });
    await review(tab).waitFor();
    await tab.evaluate(() => { document.getElementById('staged').firstChild.textContent = 'After freeze'; });
    const lay = await tab.evaluate(() => {
      const l = document.querySelector('.wcam-layer'), im = l.querySelector('.wcam-img');
      const r = l.getBoundingClientRect();
      return { pos: getComputedStyle(l).position, w: r.width, h: r.height, vw: innerWidth, vh: innerHeight,
        nat: [im.naturalWidth, im.naturalHeight], fit: getComputedStyle(im).objectFit, src: l.querySelector('.wcam-src').textContent };
    });
    assert.equal(lay.pos, 'fixed');
    assert.equal(lay.w, lay.vw); assert.equal(lay.h, lay.vh);
    assert.deepEqual(lay.nat, [2560, 1600], 'PNG is viewport x devicePixelRatio');
    assert.equal(lay.fit, 'contain');
    assert.equal(lay.src, 'Werkschaft');
    await assertViewport(tab, frame);
    await shot(tab, 'flow-overlay');
    const viewport = tab.viewportSize();
    // Draw -> enters Step 2 Draw mode (toolbar visible, handles/grip hidden, note closed).
    await drag(tab, [viewport.width * 0.3, viewport.height * 0.3], [viewport.width * 0.3 + 160, viewport.height * 0.3 + 90]);
    await tab.locator('.wcam-layer[data-annotate-mode="draw"][data-annotate-tool="pen"]').waitFor();
    await tab.locator('.wcam-layer .pv-rc-atoolbar[role="toolbar"]').waitFor({ state: 'visible' });
    assert.equal(await note(tab).count(), 0, 'Step 2 Draw keeps capture note closed');
    assert.equal(await tab.evaluate(() =>
      Array.from(document.querySelectorAll('.wcam-layer .pv-rc-handle, .wcam-layer .pv-rc-grip'))
        .every(el => getComputedStyle(el).display === 'none')
    ), true, 'Step 2 Draw hides resize handles and move grip');
    const r1 = await selBox(tab);
    assert(Math.abs(r1.w - 160) <= 1 && Math.abs(r1.h - 90) <= 1, 'drawn ' + JSON.stringify(r1));
    // Switch to Adjust mode to move from the box center and resize from SE handle.
    await tab.locator('.wcam-layer [data-annotate-action="adjust"]').click();
    await tab.locator('.wcam-layer[data-annotate-mode="adjust"]').waitFor();
    // Move from the box center.
    await drag(tab, [r1.x + r1.w / 2, r1.y + r1.h / 2], [r1.x + r1.w / 2 + 40, r1.y + r1.h / 2 + 25]);
    const r2 = await selBox(tab);
    assert(Math.abs(r2.x - r1.x - 40) <= 1 && Math.abs(r2.y - r1.y - 25) <= 1 && Math.abs(r2.w - r1.w) <= 1, 'moved ' + JSON.stringify([r1, r2]));
    // Resize from the south-east handle.
    const se = await tab.locator('.wcam-layer .pv-rc-handle.h-se').boundingBox();
    await drag(tab, [se.x + se.width / 2, se.y + se.height / 2], [se.x + se.width / 2 + 30, se.y + se.height / 2 + 20]);
    const r3 = await selBox(tab);
    assert(Math.abs(r3.w - r2.w - 30) <= 1 && Math.abs(r3.h - r2.h - 20) <= 1 && Math.abs(r3.x - r2.x) <= 1, 'resized ' + JSON.stringify([r2, r3]));
    // Redraw over #staged ("Before freeze") from Adjust mode so DOM context
    // covers the frozen fixture.
    await drag(tab, [120, 140], [340, 300]);
    const sel = await selBox(tab);
    await assertNoCameraWrites(frame, 'draw, move, resize, and redraw before Apply');
    await observeApply(frame);
    // Reject one call (protection-unavailable) and one 8-image cap refusal
    // (reason 'invalid') to verify visible modal alerts and retry behavior.
    // Every successful call passes through to production unchanged.
    await frame.evaluate(() => {
      window.__specs = []; window.__applyResults = [];
      const original = WsComposer.addPreviewRegionCapture;
      WsComposer.addPreviewRegionCapture = function (spec) {
        __specs.push(spec);
        const result = __specs.length === 1 ? { ok: false, reason: 'protection-unavailable' }
          : __specs.length === 2 ? { ok: false, reason: 'invalid' }
          : original.call(this, spec);
        __applyResults.push(result);
        return result;
      };
    });
    const attachBtn = review(tab).locator('[data-annotate-action="next"]');
    assert.equal((await attachBtn.textContent()).trim(), 'Attach');
    assert.equal(await attachBtn.getAttribute('title'), 'Attach to message (Enter)');
    await attachBtn.click();
    const refused = await checkReply(tab, frame, id, 0, 'protection-unavailable');
    await feedback(tab, 'Window captures cannot be attached yet');
    assert.equal(await tab.locator('.wcam-layer').count(), 1, 'overlay stays after a fail-closed apply');
    assert.equal(await camState(tab), 'review');
    assert.deepEqual(await frame.evaluate(() => __applyResults), [{ ok: false, reason: 'protection-unavailable' }]);
    await assertNoCameraWrites(frame, 'rejected Apply retains the ordinary draft without camera content');
    await shot(tab, 'flow-apply-unsupported');
    // Second refusal simulates 8-image tray cap returning reason 'invalid'.
    await attachBtn.click();
    const capped = await checkReply(tab, frame, id, 1, 'invalid');
    assert.notEqual(capped.requestId, refused.requestId, 'definitive refusal mints a fresh requestId');
    await feedback(tab, 'Window captures cannot be attached yet');
    assert.equal(await frame.evaluate(() => cameraTest.ready()), true, 'retry uses the actual enabled protection gate');
    // Third attempt succeeds immediately without opening any pre-attach popover.
    await attachBtn.click();
    await tab.locator('.wcam-layer').waitFor({ state: 'detached' });
    const accepted = await checkReply(tab, frame, id, 2);
    assert.notEqual(accepted.requestId, capped.requestId, 'a definitive refusal permits a fresh Apply');
    assert.equal(await frame.evaluate(() => __specs.length), 3);
    await assertComposerFocused(tab, frame, 'flow instant attach');
    const spec = await frame.evaluate(async () => {
      const s = window.__specs[2];
      const bm = await createImageBitmap(s.image);
      const out = { keys: Object.keys(s).sort(), card: s.card, rect: s.rect, raster: s.raster, lineage: s.lineage, lineageState: s.lineageState,
        note: s.note, type: s.image.type, size: s.image.size, bw: bm.width, bh: bm.height, ctx: s.context, projection: s.projection };
      bm.close(); return out;
    });
    assert.deepEqual(spec.keys, ['card', 'context', 'image', 'lineage', 'lineageState', 'note', 'projection', 'raster', 'rect']);
    assert.equal(spec.card, 'window');
    assert.equal(spec.raster, 'ok');
    assert.equal(spec.lineage, null);
    assert.equal(spec.lineageState, 'ok');
    assert.equal(spec.projection.v, 1);
    assert(spec.projection.items.length > 0 || spec.projection.center, 'Apply stores DOM evidence for ok lineage');
    assert.equal(spec.note, '');
    assert.equal(spec.type, 'image/png');
    assert(spec.size > 0);
    for (const k of ['x', 'y', 'width', 'height']) assert(Number.isInteger(spec.rect[k]), 'integer css rect ' + JSON.stringify(spec.rect));
    assert.deepEqual(sel, { x: 120, y: 140, w: 220, h: 160 });
    assert.deepEqual(spec.rect, { x: 120, y: 140, width: 220, height: 160 });
    assert.deepEqual([spec.bw, spec.bh], [440, 320], '1:1 outer viewport at DPR 2');
    assert.equal(spec.ctx.v, 1);
    assert.equal(spec.ctx.source, 'main');
    assert(spec.ctx.hits.length > 0 && spec.ctx.hits.length <= 40);
    assert(spec.ctx.nodes.some(n => n.text === 'Before freeze'), JSON.stringify(spec.ctx));
    assert(!/After freeze|forbidden|Inside session/i.test(JSON.stringify(spec.ctx)));
    const committed = await frame.evaluate(async () => {
      const saved = await wsSaveSessionDraft(), records = await cameraTest.records(), live = cameraTest.read();
      const digest = async blob => Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256', await blob.arrayBuffer())));
      const image = records.protected.active.images[0];
      return { saved, result: __applyResults[2], handoff: records.protected.handoff,
        regular: records.regular, projection: records.projection, active: records.protected.active.draft, live: live.draft,
        stored: { n: image.n, type: image.blob.type, size: image.blob.size, hash: await digest(image.blob) },
        images: live.images.length, storedImages: records.protected.active.images.length,
        liveHash: await digest(live.images[0].blob), cropHash: await digest(__specs[2].image) };
    });
    assert(committed.saved, 'production wsSaveSessionDraft commits the protected capture');
    assert(committed.result.ok);
    assert.equal(committed.handoff, 'done');
    assert.equal(committed.regular, null, 'no regular recovery copy');
    assert.equal(committed.projection, null, 'no regular localStorage projection');
    assert.equal(committed.images, 1); assert.equal(committed.storedImages, 1);
    assert.deepEqual(committed.stored.hash, committed.cropHash, 'protected PNG matches the frozen crop');
    assert.deepEqual(committed.liveHash, committed.cropHash, 'live capsule owns that PNG');
    assert.equal(committed.stored.type, 'image/png'); assert.equal(committed.stored.size, spec.size);
    const capsule = committed.live.capsules[0];
    assert.equal(committed.live.capsules.length, 1);
    assert.equal(capsule.key, committed.result.key);
    assert.equal(capsule.payload.capture.image, committed.stored.n);
    assert.equal(capsule.payload.capture.note, '');
    assert(Buffer.byteLength(JSON.stringify(capsule.payload.capture.context)) <= 16384);
    assert.deepEqual(capsule.payload.capture.context, spec.ctx);
    assert.deepEqual(committed.active.capsules, committed.live.capsules, 'protected state keeps the live capsule and context');
    assert(committed.active.text.startsWith('ordinary draft before camera'), 'seeded ordinary prose joins protected state');

    // Post-attach chip click still opens wsc:capture-edit note editing in the composer.
    const chip = frame.locator('.wsc-capsule[data-wsc-kind="capture"]').first();
    await chip.click();
    const editPop = frame.locator('.bpc-pop[data-kind="capture-note"]:not([hidden])');
    await editPop.waitFor({ state: 'visible' });
    await editPop.locator('.bpc-input').fill('post-attach note');
    await editPop.locator('.bpc-input').press('Control+Enter');
    await editPop.waitFor({ state: 'hidden' });
    assert.equal(await frame.evaluate(() => cameraTest.read().draft.capsules[0].payload.capture.note), 'post-attach note',
      'post-attach capture chip click still edits note');

    await tab.waitForFunction(() => document.getElementById('camera').getAttribute('data-camera-state') === 'idle');
    const log = await tab.evaluate(() => __camMock.log);
    assert.deepEqual(log[log.length - 1], ['cancel', id], 'Apply releases the host freeze with cancel(id)');
    assert.equal(log.filter(e => e[0] === 'cancel').length, 1, 'released exactly once');
    assert.deepEqual(errors, []);
    await ctx.close();
  },

  // Step 2 annotation mode at DSF=2 across dark & light themes: Draw, Adjust,
  // Esc transitions, Eraser, Undo/Redo, Clear + Undo, toolbar bounds/WCAG
  // contrast, DPR 2x stroke compositing into PNG, and Draw-mode Esc cancel.
  async annotate(browser) {
    const { ctx, tab, errors } = await open(browser, { features: ['capture.window.v1'], camera: true }, { width: 1280, height: 800, dsf: 2 });
    await exposeCameraDraft(tab);
    await tab.goto(base + '/s/livesession');
    const { frame } = await sessionFrame(tab);
    await ready(tab);
    await watchCameraDraft(frame);

    // Seed a neutral dark panel in the shell so the frozen screenshot has
    // deterministic pixels under the selection without existing red/blue art.
    await tab.evaluate(() => {
      const panel = document.createElement('div');
      panel.id = 'annotate-backdrop';
      panel.style.cssText = 'position:fixed;left:140px;top:120px;width:440px;height:300px;background:#1e2024;border-radius:10px;z-index:8888;pointer-events:none';
      document.body.prepend(panel);
    });

    const inspectToolbar = async label => {
      const m = await tab.evaluate(() => {
        const layer = document.querySelector('.wcam-layer');
        const tb = layer.querySelector('.pv-rc-atoolbar[role="toolbar"]');
        const bar = layer.querySelector('.wcam-bar');
        const tr = tb.getBoundingClientRect(), br = bar.getBoundingClientRect();
        const handlesHidden = Array.from(layer.querySelectorAll('.pv-rc-handle, .pv-rc-grip'))
          .every(n => getComputedStyle(n).display === 'none');
        const buttonsClipped = Array.from(tb.querySelectorAll('button')).some(b => {
          const r = b.getBoundingClientRect();
          return r.left < tr.left - 0.5 || r.right > tr.right + 0.5 || r.top < tr.top - 0.5 || r.bottom > tr.bottom + 0.5;
        });
        const sample = (bg, fg) => {
          const cv = document.createElement('canvas');
          cv.width = 1; cv.height = 1;
          const g = cv.getContext('2d');
          g.fillStyle = bg; g.fillRect(0, 0, 1, 1);
          if (fg) { g.fillStyle = fg; g.fillRect(0, 0, 1, 1); }
          return Array.from(g.getImageData(0, 0, 1, 1).data);
        };
        const lum = ([r, g, b]) => {
          const f = c => { c /= 255; return c <= 0.03928 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4); };
          return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(b);
        };
        const ratio = (c1, c2) => {
          const l1 = lum(c1), l2 = lum(c2);
          return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
        };
        const tbStyle = getComputedStyle(tb);
        const tbBg = sample('rgb(10, 11, 14)', tbStyle.backgroundColor);
        const adj = tb.querySelector('[data-annotate-action="adjust"]');
        const next = tb.querySelector('[data-annotate-action="next"]');
        const adjFg = sample(tbBg.slice(0, 3).map(v => v).join(',').replace(/^/, 'rgb(') + ')', getComputedStyle(adj).color);
        const nextStyle = getComputedStyle(next);
        const nextBg = sample('rgb(' + tbBg.slice(0, 3).join(',') + ')', nextStyle.backgroundColor);
        const nextFg = sample('rgb(' + nextBg.slice(0, 3).join(',') + ')', nextStyle.color);
        return {
          mode: layer.getAttribute('data-annotate-mode'),
          handlesHidden,
          tbVisible: !tb.hidden && getComputedStyle(tb).display !== 'none',
          tr: { l: tr.left, r: tr.right, t: tr.top, b: tr.bottom },
          brBottom: br.bottom,
          vw: innerWidth, vh: innerHeight,
          overX: tb.scrollWidth - tb.clientWidth,
          overY: tb.scrollHeight - tb.clientHeight,
          buttonsClipped,
          adjContrast: ratio(adjFg, tbBg),
          nextContrast: ratio(nextFg, nextBg),
        };
      });
      assert.equal(m.mode, 'draw', label + ': Draw mode active');
      assert(m.handlesHidden, label + ': handles and grip hidden in Draw mode');
      assert(m.tbVisible, label + ': toolbar visible');
      assert(m.tr.l >= 0 && m.tr.r <= m.vw && m.tr.t >= 0 && m.tr.b <= m.vh, label + ': toolbar strictly inside viewport ' + JSON.stringify(m.tr));
      assert(m.overX <= 0.5 && m.overY <= 0.5 && !m.buttonsClipped, label + ': zero toolbar clipping ' + JSON.stringify(m));
      assert(m.adjContrast >= 4.5, label + ': toolbar text contrast >= 4.5 (got ' + m.adjContrast.toFixed(2) + ')');
      assert(m.nextContrast >= 4.5, label + ': toolbar primary button contrast >= 4.5 (got ' + m.nextContrast.toFixed(2) + ')');
      return m;
    };

    const canvasHasColor = (clientX, clientY, pred) => tab.evaluate(({ x, y, predSource }) => {
      const cv = document.querySelector('.wcam-layer .pv-rc-draw-canvas');
      const dpr = devicePixelRatio || 1;
      const g = cv.getContext('2d');
      const cx = Math.round(x * dpr), cy = Math.round(y * dpr), rad = 6 * dpr;
      const x0 = Math.max(0, cx - rad), y0 = Math.max(0, cy - rad);
      const w = Math.min(cv.width - x0, rad * 2 + 1), h = Math.min(cv.height - y0, rad * 2 + 1);
      const data = g.getImageData(x0, y0, w, h).data;
      const match = new Function('r', 'g', 'b', 'a', 'return ' + predSource);
      for (let i = 0; i < data.length; i += 4) {
        if (data[i + 3] > 128 && match(data[i], data[i + 1], data[i + 2], data[i + 3])) return true;
      }
      return false;
    }, { x: clientX, y: clientY, predSource: pred });

    // Dark theme freeze & selection inside the clean backdrop.
    const id1 = await armAndFreeze(tab);
    await review(tab).waitFor();
    const viewport = tab.viewportSize();
    await drag(tab, [180, 150], [480, 340]);
    await tab.locator('.wcam-layer[data-annotate-mode="draw"][data-annotate-tool="pen"]').waitFor();
    await inspectToolbar('dark');

    const r = await selBox(tab);
    const redY = r.y + Math.round(r.h * 0.3);
    const blueY = r.y + Math.round(r.h * 0.7);
    const midX = r.x + Math.round(r.w * 0.5);

    // Draw default horizontal red stroke (#FF3B30).
    assert.equal(await tab.locator('.wcam-layer [data-annotate-color="#FF3B30"]').getAttribute('aria-pressed'), 'true');
    await drag(tab, [r.x + 25, redY], [r.x + r.w - 25, redY], 8);
    assert.equal(await canvasHasColor(midX, redY, 'r > 200 && g < 100 && b < 100'), true, 'red stroke rendered on canvas');

    // Select blue (#0A84FF) and width 8, draw horizontal blue stroke.
    await tab.locator('.wcam-layer [data-annotate-color="#0A84FF"]').click();
    await tab.locator('.wcam-layer [data-annotate-width="8"]').click();
    assert.equal(await tab.locator('.wcam-layer [data-annotate-color="#0A84FF"]').getAttribute('aria-pressed'), 'true');
    assert.equal(await tab.locator('.wcam-layer [data-annotate-width="8"]').getAttribute('aria-pressed'), 'true');
    await drag(tab, [r.x + 25, blueY], [r.x + r.w - 25, blueY], 8);
    assert.equal(await canvasHasColor(midX, blueY, 'b > 200 && r < 80'), true, 'blue stroke rendered on canvas');
    await shot(tab, 'annotate-draw-dark');

    // Switch to Adjust mode -> move/resize box slightly -> press Escape -> returns to Draw (overlay open).
    await tab.locator('.wcam-layer [data-annotate-action="adjust"]').click();
    await tab.locator('.wcam-layer[data-annotate-mode="adjust"]').waitFor();
    assert.equal(await tab.evaluate(() =>
      Array.from(document.querySelectorAll('.wcam-layer .pv-rc-handle, .wcam-layer .pv-rc-grip'))
        .every(n => getComputedStyle(n).display !== 'none')
    ), true, 'Adjust mode reveals handles and grip');
    await shot(tab, 'annotate-adjust-dark');
    await drag(tab, [r.x + r.w / 2, r.y + r.h / 2], [r.x + r.w / 2 + 8, r.y + r.h / 2 + 6]);
    const se = await tab.locator('.wcam-layer .pv-rc-handle.h-se').boundingBox();
    await drag(tab, [se.x + se.width / 2, se.y + se.height / 2], [se.x + se.width / 2 + 12, se.y + se.height / 2 + 10]);
    await tab.locator('.wcam-layer').focus();
    await tab.keyboard.press('Escape');
    await tab.locator('.wcam-layer[data-annotate-mode="draw"]').waitFor();
    assert.equal(await tab.locator('.wcam-layer').count(), 1, 'Escape from Adjust stays in Draw with overlay open');

    // Switch to Eraser -> drag across the blue stroke to remove it; test Ctrl+Z, Ctrl+Shift+Z, Ctrl+Y, Clear + Ctrl+Z.
    await tab.locator('.wcam-layer [data-annotate-action="eraser"]').click();
    await tab.locator('.wcam-layer[data-annotate-tool="eraser"]').waitFor();
    await drag(tab, [midX, blueY - 14], [midX, blueY + 14], 6);
    assert.equal(await canvasHasColor(midX, blueY, 'b > 200 && r < 80'), false, 'blue stroke erased');
    assert.equal(await canvasHasColor(midX, redY, 'r > 200 && g < 100 && b < 100'), true, 'red stroke kept');

    await tab.locator('.wcam-layer').focus();
    await tab.keyboard.press('Control+z');
    await tab.waitForFunction(() => !document.querySelector('.wcam-layer [data-annotate-action="redo"]').disabled);
    assert.equal(await canvasHasColor(midX, blueY, 'b > 200 && r < 80'), true, 'Ctrl+Z restores erased blue stroke');

    await tab.keyboard.press('Control+Shift+Z');
    await tab.waitForFunction(() => document.querySelector('.wcam-layer [data-annotate-action="redo"]').disabled);
    assert.equal(await canvasHasColor(midX, blueY, 'b > 200 && r < 80'), false, 'Ctrl+Shift+Z redoes erase');

    await tab.keyboard.press('Control+z');
    await tab.waitForFunction(() => !document.querySelector('.wcam-layer [data-annotate-action="redo"]').disabled);
    await tab.keyboard.press('Control+y');
    await tab.waitForFunction(() => document.querySelector('.wcam-layer [data-annotate-action="redo"]').disabled);
    assert.equal(await canvasHasColor(midX, blueY, 'b > 200 && r < 80'), false, 'Ctrl+Y redoes erase');

    await tab.locator('.wcam-layer [data-annotate-action="clear"]').click();
    await tab.waitForFunction(() => document.querySelector('.wcam-layer [data-annotate-action="clear"]').disabled);
    assert.equal(await canvasHasColor(midX, redY, 'r > 200 && g < 100 && b < 100'), false, 'Clear removes remaining stroke');
    await tab.locator('.wcam-layer').focus();
    await tab.keyboard.press('Control+z');
    await tab.waitForFunction(() => !document.querySelector('.wcam-layer [data-annotate-action="clear"]').disabled);
    assert.equal(await canvasHasColor(midX, redY, 'r > 200 && g < 100 && b < 100'), true, 'Ctrl+Z restores stroke after Clear');

    // Press Enter -> attaches directly without note popover -> verify baked pixels at 2x DPR & composer focus.
    const nextBtn = review(tab).locator('[data-annotate-action="next"]');
    assert.equal((await nextBtn.textContent()).trim(), 'Attach');
    assert.equal(await nextBtn.getAttribute('title'), 'Attach to message (Enter)');
    await tab.keyboard.press('Enter');
    await tab.waitForFunction(() => !document.querySelector('.wcam-layer'));
    await tab.waitForFunction(() => document.getElementById('camera').getAttribute('data-camera-state') === 'idle');
    await assertComposerFocused(tab, frame, 'annotate Enter instant attach');

    const baked = await frame.evaluate(async () => {
      const live = cameraTest.read();
      const cap = live.draft.capsules[0].payload.capture;
      const bm = await createImageBitmap(live.images[0].blob);
      const cv = document.createElement('canvas');
      cv.width = bm.width; cv.height = bm.height;
      const g = cv.getContext('2d');
      g.drawImage(bm, 0, 0);
      const d = g.getImageData(0, 0, bm.width, bm.height).data;
      bm.close();
      let red = 0, blue = 0;
      for (let i = 0; i < d.length; i += 4) {
        const r = d[i], gr = d[i + 1], b = d[i + 2];
        if (r > 200 && gr < 100 && b < 100) red++;
        if (b > 200 && r < 80) blue++;
      }
      return { images: live.images.length, w: cv.width, h: cv.height, rect: cap.rect, red, blue };
    });
    assert.equal(baked.images, 1);
    assert(Math.abs(baked.w - baked.rect.width * 2) <= 2 && Math.abs(baked.h - baked.rect.height * 2) <= 2, 'DPR 2x export dimensions: ' + JSON.stringify(baked));
    assert(baked.red > 0, 'red stroke pixels baked into exported PNG: ' + JSON.stringify(baked));
    assert.equal(baked.blue, 0, 'erased blue stroke absent from exported PNG: ' + JSON.stringify(baked));
    assert.deepEqual((await tab.evaluate(() => __camMock.log)).at(-1), ['cancel', id1]);

    // Dark theme edge-clamped full selection -> toolbar strictly inside viewport -> Escape in Draw cancels cleanly.
    const id2 = await armAndFreeze(tab);
    await review(tab).waitFor();
    await drag(tab, [2, 2], [viewport.width - 2, viewport.height - 2]);
    await tab.locator('.wcam-layer[data-annotate-mode="draw"]').waitFor();
    await inspectToolbar('dark-edge-clamped');
    await shot(tab, 'annotate-edge-clamped-dark');
    await tab.locator('.wcam-layer').focus();
    await tab.keyboard.press('Escape');
    await tab.waitForFunction(() => !document.querySelector('.wcam-layer'));
    await tab.waitForFunction(() => document.getElementById('camera').getAttribute('data-camera-state') === 'idle');
    assert.deepEqual((await tab.evaluate(() => __camMock.log)).at(-1), ['cancel', id2], 'Escape in Draw releases host with cancel');

    // Light theme via gear menu -> Draw mode toolbar & WCAG contrast + edge-clamped toolbar -> Escape cancels.
    await tab.locator('#gear').click();
    await tab.locator('#gmenu [data-theme-set="light"]').click();
    await tab.keyboard.press('Escape');
    await tab.waitForFunction(() => document.documentElement.getAttribute('data-theme') === 'light');
    await frame.waitForFunction(() => document.documentElement.getAttribute('data-theme') === 'light');

    const id3 = await armAndFreeze(tab);
    await review(tab).waitFor();
    await drag(tab, [180, 150], [480, 340]);
    await tab.locator('.wcam-layer[data-annotate-mode="draw"]').waitFor();
    await inspectToolbar('light');
    await drag(tab, [210, 210], [430, 210], 6);
    await shot(tab, 'annotate-draw-light');

    await tab.locator('.wcam-layer [data-annotate-action="adjust"]').click();
    await tab.locator('.wcam-layer[data-annotate-mode="adjust"]').waitFor();
    await drag(tab, [2, 2], [viewport.width - 2, viewport.height - 2]);
    await tab.locator('.wcam-layer [data-annotate-action="pen"]').click();
    await tab.locator('.wcam-layer[data-annotate-mode="draw"]').waitFor();
    await inspectToolbar('light-edge-clamped');
    await shot(tab, 'annotate-edge-clamped-light');

    await tab.locator('.wcam-layer').focus();
    await tab.keyboard.press('Escape');
    await tab.waitForFunction(() => !document.querySelector('.wcam-layer'));
    await tab.waitForFunction(() => document.getElementById('camera').getAttribute('data-camera-state') === 'idle');
    assert.deepEqual((await tab.evaluate(() => __camMock.log)).at(-1), ['cancel', id3], 'light-theme Escape in Draw releases host with cancel');

    assert.deepEqual(errors, []);
    await ctx.close();
  },

  // Esc closes the overlay and releases the host; a secondary window's
  // frozen generation still opens in the shell.
  async escape(browser) {
    await checkSecondary(browser);
    const { ctx, tab, errors } = await open(browser, { features: ['capture.window.v1'], camera: true });
    await exposeCameraDraft(tab);
    await tab.goto(base + '/s/livesession');
    const { frame } = await sessionFrame(tab);
    await ready(tab);
    await watchCameraDraft(frame);
    const checkDraft = label => assertNoCameraWrites(frame, label);
    const id = await armAndFreeze(tab, { target: 2, checkDraft });
    await review(tab).waitFor();
    assert.equal(await tab.locator('.wcam-layer .wcam-src').textContent(), 'Companion');
    await shot(tab, 'escape-secondary-overlay');
    // Inert behind the modal, the real control still rejects a programmatic toggle.
    await cam(tab).evaluate(button => button.click());
    assert(/Finish the current window capture first/.test((await toasts(tab)).join('|')), 'busy while reviewing');
    await tab.locator('.wcam-layer').focus();
    await tab.keyboard.press('Escape');
    await tab.waitForFunction(() => !document.querySelector('.wcam-layer'));
    await tab.waitForFunction(() => document.getElementById('camera').getAttribute('data-camera-state') === 'idle');
    assert.deepEqual((await tab.evaluate(() => __camMock.log)).filter(e => e[0] === 'cancel'), [['cancel', id]]);
    await checkDraft('Esc cancellation');
    // The close button ends the next capture the same way.
    const id2 = await armAndFreeze(tab, { checkDraft });
    await review(tab).waitFor();
    await tab.locator('.wcam-layer .wcam-x').click();
    await tab.waitForFunction(() => document.getElementById('camera').getAttribute('data-camera-state') === 'idle');
    assert.deepEqual((await tab.evaluate(() => __camMock.log)).filter(e => e[0] === 'cancel').map(e => e[1]), [id, id2]);
    await checkDraft('re-arm and close cancellation');
    await cam(tab).click();
    await tab.locator('#wcam-pop .wcam-opt').first().click();
    await tab.waitForFunction(() => document.getElementById('camera').getAttribute('data-camera-state') === 'armed');
    await checkDraft('re-armed without freezing');
    const id3 = await tab.evaluate(() => __camMock.armed.id);
    await cam(tab).click();
    await checkDraft('armed cancellation');
    assert.deepEqual((await tab.evaluate(() => __camMock.log)).filter(e => e[0] === 'cancel').map(e => e[1]), [id, id2, id3]);
    assert.deepEqual(errors, []);
    await ctx.close();
  },

  // Receiver loss: a reload while armed, and while reviewing, cancels the
  // capture, releases the host and clears the overlay.
  // A window resize makes the shell send `sync`, and the frame answers with a
  // repeated `ready`: that must keep an armed capture, an open picker and an
  // open review. A real document or session change still cancels.
  async resize(browser) {
    const { ctx, tab, errors } = await open(browser, { features: ['capture.window.v1'], camera: true });
    await tab.goto(base + '/s/livesession');
    let { frame } = await sessionFrame(tab);
    await ready(tab);
    // Added after the shell's listener, so a counted ready is already handled.
    await tab.evaluate(() => {
      window.__readys = 0;
      addEventListener('message', event => {
        if (event.data?.wsShell === 'ready' && event.source === document.querySelector('iframe.sframe.on')?.contentWindow) __readys++;
      });
    });
    const resize = async (width, height) => {
      const before = await tab.evaluate(() => __readys);
      await tab.setViewportSize({ width, height });
      await tab.waitForFunction(n => __readys > n, before);
    };
    const log = () => tab.evaluate(() => __camMock.log.slice());
    const cancels = async () => (await log()).filter(e => e[0] === 'cancel');
    const waitState = state => tab.waitForFunction(s => document.getElementById('camera').getAttribute('data-camera-state') === s, state);
    const arm = async () => {
      await cam(tab).click();
      await tab.locator('#wcam-pop .wcam-opt[data-target="1"]').click();
      await waitState('armed');
    };

    // Picker.
    await cam(tab).click();
    await tab.locator('#wcam-pop .wcam-opt').first().waitFor();
    await resize(1100, 760);
    assert.equal(await camState(tab), 'picking', 'the picker survives a resize');
    assert.equal(await tab.locator('#wcam-pop').count(), 1);
    await tab.locator('#wcam-pop .wcam-opt[data-target="1"]').click();
    await waitState('armed');

    // Armed, resized once and repeatedly, then captured at the final size.
    for (const [width, height] of [[1200, 800], [1000, 700], [1180, 740], [1240, 780]]) {
      await resize(width, height);
      assert.equal(await camState(tab), 'armed', 'armed capture survives ' + width + 'x' + height);
    }
    assert.deepEqual(await cancels(), []);
    const armed = (await log()).filter(e => e[0] === 'arm');
    assert.deepEqual(armed.map(e => e[2]), [1], 'one arm, of the chosen window');
    await tab.evaluate(() => { window.__camCollect = __camMock.collect(); });
    await tab.evaluate(() => window.__camCollect);
    const png = (await tab.screenshot()).toString('base64');
    await tab.evaluate(b64 => __camMock.freeze(b64), png);
    await review(tab).waitFor();
    await assertViewport(tab, frame);
    assert.deepEqual(await review(tab).locator('.wcam-img').evaluate(img => [img.naturalWidth, img.naturalHeight]), [1240, 780]);

    // Open review with an annotation.
    await drag(tab, [200, 200], [520, 420]);
    await tab.locator('.wcam-layer[data-annotate-mode="draw"]').waitFor();
    await drag(tab, [260, 260], [420, 340]);
    const annotation = () => tab.evaluate(() => {
      const cv = document.querySelector('.wcam-layer .pv-rc-draw-canvas');
      const inked = cv.getContext('2d').getImageData(0, 0, cv.width, cv.height).data.some((v, i) => i % 4 === 3 && v > 0);
      return { inked, undo: !document.querySelector('.wcam-layer [data-annotate-action="undo"]').disabled,
        same: !!document.querySelector('.wcam-layer').__marked };
    });
    await tab.waitForFunction(() => !document.querySelector('.wcam-layer [data-annotate-action="undo"]').disabled);
    await tab.evaluate(() => { document.querySelector('.wcam-layer').__marked = true; });
    await resize(1100, 720);
    await resize(1240, 780);
    assert.equal(await camState(tab), 'review', 'the review survives a resize');
    assert.deepEqual(await annotation(), { inked: true, undo: true, same: true });
    assert.deepEqual(await cancels(), []);
    assert(!/session changed/.test((await toasts(tab)).join('|')), 'no cancel toast');
    await review(tab).locator('.wcam-x').click();
    await waitState('idle');

    // A frame's own reload is a new document: armed capture and review cancel.
    const reloadSelf = async label => {
      const before = (await cancels()).length;
      await frame.evaluate(() => { setTimeout(() => location.reload()); });
      await waitState('idle');
      assert.equal((await cancels()).length, before + 1, label + ': the host is released');
      assert.equal(await tab.locator('.wcam-layer').count(), 0, label);
      ({ frame } = await sessionFrame(tab));
      await ready(tab);
    };
    await arm();
    await reloadSelf('self-reload while armed');
    assert(/session changed/.test((await toasts(tab)).join('|')));
    await armAndFreeze(tab);
    await review(tab).waitFor();
    await reloadSelf('self-reload while reviewing');

    // A warm session swap keeps the document but still cancels, and leaves the
    // button usable afterwards.
    await frame.evaluate(() => { window.__sameDocument = true; });
    const go = async (rid, status) => {
      await tab.evaluate(r => WsShellHost.navigate('/s/' + r), rid);
      await tab.waitForFunction(([r, s]) => {
        const f = document.querySelector('iframe.sframe.on');
        return f.contentDocument.documentElement.getAttribute('data-rid') === r && !f.inert &&
          document.getElementById('camera').getAttribute('data-camera') === s;
      }, [rid, status]);
    };
    await arm();
    const before = (await cancels()).length;
    await go('livepeer', 'ready');
    await waitState('idle');
    assert.equal((await cancels()).length, before + 1, 'warm swap cancels the armed capture');
    await go('livesession', 'ready');
    const live = await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();
    assert.equal(await live.evaluate(() => window.__sameDocument), true,
      'the swap was warm ' + await tab.evaluate(() => JSON.stringify(window.WsJank?.getCrumbs().filter(c => c.task === 'session-swap' || /swap/.test(JSON.stringify(c))).slice(-6))));
    assert.equal(await cam(tab).getAttribute('aria-disabled'), 'false');
    await cam(tab).click();
    await tab.locator('#wcam-pop .wcam-opt').first().waitFor();
    await tab.keyboard.press('Escape');
    assert.deepEqual(errors, []);
    await ctx.close();
  },

  async reload(browser) {
    const { ctx, tab, errors } = await open(browser, { features: ['capture.window.v1'], camera: true });
    await tab.goto(base + '/s/livesession');
    let { frame } = await sessionFrame(tab);
    await ready(tab);
    await cam(tab).click();
    await tab.locator('#wcam-pop .wcam-opt').first().click();
    await tab.waitForFunction(() => document.getElementById('camera').getAttribute('data-camera-state') === 'armed');
    await tab.evaluate(() => WsShellHost.reloadFrame());
    await tab.waitForFunction(() => document.getElementById('camera').getAttribute('data-camera-state') === 'idle');
    let log = await tab.evaluate(() => __camMock.log);
    assert.deepEqual(log[1], ['cancel', log[0][1]], 'reload while armed cancels');
    assert(/session changed/.test((await toasts(tab)).join('|')));
    ({ frame } = await sessionFrame(tab));
    await ready(tab);
    const id = await armAndFreeze(tab);
    await review(tab).waitFor();
    await tab.evaluate(() => WsShellHost.reloadFrame());
    await tab.waitForFunction(() => document.getElementById('camera').getAttribute('data-camera-state') === 'idle');
    log = await tab.evaluate(() => __camMock.log);
    assert.deepEqual(log[log.length - 1], ['cancel', id], 'reload while reviewing releases the host');
    ({ frame } = await sessionFrame(tab));
    assert.equal(await frame.locator('.wcam-layer').count(), 0, 'reloaded frame has no overlay');
    assert.equal(await tab.locator('.wcam-layer').count(), 0, 'reload dismissed shell review');
    // A frozen event the host sends after cancellation is ignored.
    const late = await tab.evaluate(b64 => { __camMock.freeze(b64); return document.getElementById('camera').getAttribute('data-camera-state'); }, (await tab.screenshot()).toString('base64'));
    assert.equal(late, 'idle');
    assert.equal(await tab.locator('.wcam-layer').count(), 0);
    assert.deepEqual(errors, []);
    await ctx.close();
  },

  // Receiver gate: a rid and a loaded frame are not a receiver. Only a live
  // session frame with a rendered composer (same-origin root data-rid match,
  // live mode, visible #ctext) enables the camera, at entry and while armed;
  // a board-only or history route has no picker, a lost receiver cancels, and
  // a late frozen generation never lands in a replacement frame.
  async receiver(browser) {
    const { ctx, tab, errors } = await open(browser, { features: ['capture.window.v1'], camera: true });
    const desc = () => tab.evaluate(() => {
      const b = document.getElementById('camera'), f = document.querySelector('iframe.sframe.on');
      const d = f && f.contentDocument, r = d && d.documentElement;
      return { rid: r && r.getAttribute('data-rid'), mode: r && r.getAttribute('data-mode'), ctext: !!(d && d.getElementById('ctext')),
        status: b.getAttribute('data-camera'), aria: b.getAttribute('aria-disabled'), picker: !!document.getElementById('wcam-pop'),
        state: b.getAttribute('data-camera-state') };
    });
    const settled = async (src, status) => {
      // A warm swap keeps the iframe src; the document root names the session.
      await tab.waitForFunction(r => { const f = document.querySelector('iframe.sframe.on'); try { return f && f.contentDocument.documentElement.getAttribute('data-rid') === r; } catch (e) { return false; } }, src.replace('/s/', ''));
      const f = await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();
      await f.locator('#grid:not([inert])').waitFor();
      await tab.waitForFunction(s => document.getElementById('camera').getAttribute('data-camera') === s, status);
      return f;
    };
    const noPicker = async (label, stale) => {
      await cam(tab).click({ force: true });
      assert.equal(await tab.locator('#wcam-pop').count(), 0, label + ': no picker');
      if (!stale) assert.equal(await cam(tab).getAttribute('aria-disabled'), 'true', label);
    };
    // Board-only route: loaded frame with a rid, no composer.
    await tab.goto(base + '/s/boardsession');
    await settled('/s/boardsession', 'nosession');
    let d = await desc();
    assert.equal(d.ctext, false, 'board-only frame has no composer');
    assert.notEqual(d.mode, 'live');
    assert.equal(d.rid, 'boardsession');
    await noPicker('board-only');
    assert(/Open a session to capture a window/.test((await toasts(tab)).join('|')), 'board-only click explains itself');
    assert.equal((await tab.evaluate(() => __camMock.log)).length, 0, 'nothing armed');
    // The live route enables it without any nudge, straight from boot.
    await tab.goto(base + '/s/livesession');
    let { frame } = await sessionFrame(tab);
    await ready(tab);
    d = await desc();
    assert.deepEqual([d.rid, d.mode, d.ctext, d.aria], ['livesession', 'live', true, 'false']);
    // A saved-history session (offline, no live composer) is no receiver;
    // warm navigation back to live restores it.
    await tab.evaluate(() => WsShellHost.navigate('/s/histsession'));
    await settled('/s/histsession', 'nosession');
    d = await desc();
    assert.equal(d.mode, 'history');
    await noPicker('history');
    assert(/Open a session to capture a window/.test((await toasts(tab)).join('|')), 'history click explains itself');
    await tab.evaluate(() => WsShellHost.navigate('/s/livesession'));
    await settled('/s/livesession', 'ready');
    await cam(tab).click();
    await tab.locator('#wcam-pop .wcam-opt').first().waitFor();
    await tab.keyboard.press('Escape');
    // Switching live -> board-only (warm swap or reload) disables it again.
    await tab.evaluate(() => WsShellHost.navigate('/s/boardsession'));
    await settled('/s/boardsession', 'nosession');
    await noPicker('after swap to board');
    await tab.evaluate(() => WsShellHost.navigate('/s/livesession'));
    frame = await settled('/s/livesession', 'ready');
    // Stale receiver loss while armed: the session swaps to a board-only route.
    await cam(tab).click();
    await tab.locator('#wcam-pop .wcam-opt').first().click();
    await tab.waitForFunction(() => document.getElementById('camera').getAttribute('data-camera-state') === 'armed');
    const armedId = await tab.evaluate(() => __camMock.armed.id);
    await tab.evaluate(() => WsShellHost.navigate('/s/boardsession'));
    await tab.waitForFunction(() => document.getElementById('camera').getAttribute('data-camera-state') === 'idle');
    const log = await tab.evaluate(() => __camMock.log);
    assert.deepEqual(log[log.length - 1], ['cancel', armedId], 'receiver loss releases the host');
    const board = await settled('/s/boardsession', 'nosession');
    const late = await tab.evaluate(b64 => { __camMock.freeze(b64); return document.getElementById('camera').getAttribute('data-camera-state'); }, (await tab.screenshot()).toString('base64'));
    assert.equal(late, 'idle', 'a late frozen event after receiver loss is ignored');
    assert.equal(await tab.locator('.wcam-layer').count(), 0, 'no shell review after receiver loss');
    assert.equal(await board.locator('.wcam-layer').count(), 0, 'the replacement frame is never targeted');
    // An invalid receiver cannot be frozen through a stale path: the frame
    // stops being a live composer between arm and freeze, without a swap.
    await tab.evaluate(() => WsShellHost.navigate('/s/livesession'));
    frame = await settled('/s/livesession', 'ready');
    await cam(tab).click();
    await tab.locator('#wcam-pop .wcam-opt').first().click();
    await tab.waitForFunction(() => document.getElementById('camera').getAttribute('data-camera-state') === 'armed');
    await tab.evaluate(() => { window.__camCollect = __camMock.collect(); });
    await tab.evaluate(() => window.__camCollect);
    await tab.evaluate(() => document.querySelector('iframe.sframe.on').contentDocument.documentElement.setAttribute('data-mode', 'board'));
    await tab.evaluate(b64 => __camMock.freeze(b64), (await tab.screenshot()).toString('base64'));
    await tab.waitForFunction(() => document.getElementById('camera').getAttribute('data-camera-state') === 'idle');
    assert.equal(await tab.locator('.wcam-layer').count(), 0, 'no overlay for an invalid receiver');
    const log2 = await tab.evaluate(() => __camMock.log);
    assert.equal(log2[log2.length - 1][0], 'cancel', 'host freeze released');
    // Loss while reviewing: Attach must not reach a stale composer.
    await tab.evaluate(() => WsShellHost.navigate('/s/boardsession'));
    await settled('/s/boardsession', 'nosession');
    await tab.evaluate(() => WsShellHost.navigate('/s/livesession'));
    frame = await settled('/s/livesession', 'ready');
    const id3 = await armAndFreeze(tab);
    await review(tab).waitFor();
    const viewport = tab.viewportSize();
    await drag(tab, [viewport.width * 0.3, viewport.height * 0.3], [viewport.width * 0.3 + 160, viewport.height * 0.3 + 90]);
    await tab.locator('.wcam-layer[data-annotate-mode="draw"]').waitFor();
    await frame.evaluate(() => {
      window.__adds = 0;
      const orig = WsComposer.addPreviewRegionCapture;
      WsComposer.addPreviewRegionCapture = function () { window.__adds++; return orig.apply(this, arguments); };
      document.documentElement.setAttribute('data-mode', 'board');
    });
    await tab.locator('.wcam-layer [data-annotate-action="next"]').click();
    await tab.waitForFunction(() => document.getElementById('camera').getAttribute('data-camera-state') === 'idle');
    assert.equal(await frame.evaluate(() => window.__adds), 0, 'a lost receiver never gets the capture');
    assert.equal(await tab.locator('.wcam-layer').count(), 0);
    assert(/No session to attach the capture to/i.test((await toasts(tab)).join('|')), 'no-session shell toast shown after close');
    const log3 = await tab.evaluate(() => __camMock.log);
    assert.deepEqual(log3[log3.length - 1], ['cancel', id3], 'host released after refused Apply');
    assert.deepEqual(errors, []);
    await ctx.close();
  },

  // Held recovery UI: per-version text, possibly-delivered warning, evidence,
  // Keep/Edit, hold-to-Discard, and no action without a user choice.
  async recovery(browser) {
    const { ctx, tab, errors } = await open(browser, {}, { width: 760, height: 800 });
    await tab.goto(base + '/s/livesession');
    const { frame } = await sessionFrame(tab);
    await frame.evaluate(async () => {
      const mod = await import(document.documentElement.getAttribute('data-preview-region-module'));
      window.__acts = [];
      const items = [
        { id: 'p1', source: 'protected', text: 'Please fix the header. Also check the footer spacing.', sharedText: 'Please fix the header.',
          evidence: 'A later message began with "Please fix the header."', possiblyDelivered: true },
        { id: 'r1', source: 'regular', text: 'Draft about the sidebar.', sharedText: '', possiblyDelivered: false }
      ];
      const host = document.createElement('div');
      host.style.cssText = 'position:fixed;inset:24px;z-index:90;overflow:auto;background:var(--wb-bg)';
      document.body.appendChild(host);
      window.__view = mod.renderHeldRecovery(document, items, { t: wsT, onAction: (id, a) => window.__acts.push([id, a]), hold: window.WsHoldConfirm });
      host.appendChild(window.__view.el);
      window.__noHold = mod.renderHeldRecovery(document, items.slice(1), { t: wsT, onAction: () => {} });
    });
    const card = id => frame.locator('.wcr-item[data-recovery="' + id + '"]');
    assert.equal(await frame.locator('.wcr .wcr-item').count(), 2);
    assert.equal(await card('p1').locator('.wcr-warn').textContent(), 'May already have been delivered');
    assert.equal(await card('p1').locator('mark.wcr-shared').textContent(), 'Please fix the header.');
    assert.match(await card('p1').locator('.wcr-evidence').textContent(), /later message/);
    assert.equal(await card('r1').locator('.wcr-warn').count(), 0);
    assert.deepEqual(await frame.evaluate(() => window.__acts), [], 'nothing happens automatically');
    assert.equal(await frame.evaluate(() => window.__noHold.el.querySelector('.wcr-discard').disabled), true, 'no hold, no discard');
    await shot(tab, 'recovery');
    // A short press does not discard; a full hold does.
    await card('p1').locator('.wcr-discard').click();
    assert.deepEqual(await frame.evaluate(() => window.__acts), []);
    const db = await card('p1').locator('.wcr-discard').boundingBox();
    // Frame locator boxes are already in top-level page coordinates.
    await tab.mouse.move(db.x + db.width / 2, db.y + db.height / 2);
    // The hold confirms on release once the control reports ready.
    await tab.mouse.down();
    await card('p1').locator('.wcr-discard[data-hold-state="ready"]').waitFor();
    await tab.mouse.up();
    await frame.waitForFunction(() => window.__acts.length === 1);
    await card('r1').locator('.wcr-keep').click();
    await card('r1').locator('.wcr-edit').click({ force: true });
    assert.deepEqual(await frame.evaluate(() => window.__acts), [['p1', 'discard'], ['r1', 'keep']], 'one action per version');
    assert.equal(await card('r1').getAttribute('data-acted'), 'keep');
    await shot(tab, 'recovery-acted');
    assert.deepEqual(errors, []);
    await ctx.close();
  },

  // Instant capture + full-window attach + dark/light overlay bar contrast.
  async full(browser) {
    const { ctx, tab, errors } = await open(browser, { features: ['capture.window.v1'], camera: true, instant: true }, { width: 1280, height: 800, dsf: 2 });
    await exposeCameraDraft(tab);
    await tab.goto(base + '/s/livesession');
    const { frame } = await sessionFrame(tab);
    await ready(tab);

    const instantFreeze = async expectedCaptures => {
      await cam(tab).click();
      await tab.locator('#wcam-pop .wcam-opt').first().waitFor();
      await tab.locator('#wcam-pop .wcam-opt[data-target="1"]').click();
      await tab.waitForFunction(n => __camMock.log.filter(e => e[0] === 'capture').length === n, expectedCaptures);
      const afterClick = await tab.evaluate(() => ({
        log: __camMock.log.slice(),
        popPresent: !!document.getElementById('wcam-pop'),
      }));
      assert.equal(afterClick.log.filter(e => e[0] === 'arm').length, 0, 'instant capture never calls arm');
      assert.equal(afterClick.popPresent, false, '#wcam-pop removed before host capture');

      await tab.evaluate(() => { window.__camCollect = __camMock.collect(); });
      const collectState = await tab.evaluate(async () => {
        const b = document.getElementById('camera');
        const snap = await window.__camCollect;
        return {
          chromeDuring: __camMock.chromeDuring,
          popDuring: __camMock.popDuring,
          st: b.getAttribute('data-camera-state'),
          ctlVis: getComputedStyle(b).visibility,
          nodes: snap ? snap.nodes.length : 0,
        };
      });
      assert.equal(collectState.chromeDuring, 'hidden', 'chrome hidden during collect');
      assert.equal(collectState.popDuring, false, '#wcam-pop absent from DOM at collect time');
      assert.equal(collectState.st, 'collecting');
      assert.equal(collectState.ctlVis, 'hidden');

      await tab.evaluate(b64 => __camMock.freeze(b64), (await tab.screenshot()).toString('base64'));
      await tab.waitForFunction(() => document.getElementById('camera').getAttribute('data-camera-state') === 'review');
      await review(tab).waitFor();
      assert.equal(await tab.evaluate(() => document.documentElement.getAttribute('data-camera-chrome')), null, 'chrome restored after freeze');
      return tab.evaluate(() => __camMock.armed.id);
    };

    const inspectBar = async themeName => {
      const m = await tab.evaluate(() => {
        const bar = document.querySelector('.wcam-layer .wcam-bar');
        const kids = Array.from(bar.children);
        const src = bar.querySelector('.wcam-src');
        const fullBtn = bar.querySelector('.wcam-full');
        const closeBtn = bar.querySelector('.wcam-x');
        const sr = src.getBoundingClientRect(), fr = fullBtn.getBoundingClientRect(), xr = closeBtn.getBoundingClientRect();
        const cs = getComputedStyle(fullBtn);
        const sample = color => {
          const cv = document.createElement('canvas');
          cv.width = 1; cv.height = 1;
          const ctx2d = cv.getContext('2d');
          ctx2d.fillStyle = color;
          ctx2d.fillRect(0, 0, 1, 1);
          return Array.from(ctx2d.getImageData(0, 0, 1, 1).data);
        };
        const lum = ([r, g, b]) => {
          const f = c => { c /= 255; return c <= 0.03928 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4); };
          return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(b);
        };
        const fg = sample(cs.color), bg = sample(cs.backgroundColor);
        const l1 = lum(fg), l2 = lum(bg);
        const contrast = (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
        return {
          theme: document.documentElement.getAttribute('data-theme') || 'dark',
          order: kids.map(k => k.className),
          disabled: fullBtn.disabled,
          text: fullBtn.textContent.trim(),
          src: { l: sr.left, r: sr.right, h: sr.height, cy: sr.top + sr.height / 2 },
          full: { l: fr.left, r: fr.right, h: fr.height, cy: fr.top + fr.height / 2 },
          x: { l: xr.left, r: xr.right, h: xr.height, cy: xr.top + xr.height / 2 },
          fg, bg, contrast,
        };
      });
      assert.equal(m.theme, themeName, themeName + ': shell theme matches');
      assert.deepEqual(m.order, ['wcam-src', 'wcam-full', 'wcam-x'], themeName + ': bar pill order');
      assert.equal(m.disabled, false, themeName + ': full button enabled once ready');
      assert.equal(m.text, 'Attach full window');
      assert(Math.abs(m.full.h - 24) <= 0.5, themeName + ': 24px pill height ' + JSON.stringify(m.full));
      assert(m.src.r < m.full.l && m.full.r < m.x.l, themeName + ': single-row non-overlapping pills ' + JSON.stringify(m));
      assert(Math.abs(m.src.cy - m.full.cy) <= 1.5 && Math.abs(m.full.cy - m.x.cy) <= 1.5, themeName + ': vertically aligned ' + JSON.stringify(m));
      assert(m.contrast >= 4.5, themeName + ': WCAG AA contrast >= 4.5 (got ' + m.contrast.toFixed(2) + ') ' + JSON.stringify({ fg: m.fg, bg: m.bg }));
      return m;
    };

    // Dark theme: instant capture -> verify bar -> click Attach full window -> attaches immediately.
    const id1 = await instantFreeze(1);
    await inspectBar('dark');
    await shot(tab.locator('.wcam-bar'), 'full-overlay-bar-dark');
    await shot(tab, 'full-overlay-dark');

    await tab.locator('.wcam-layer .wcam-full').click();
    await tab.waitForFunction(() => !document.querySelector('.wcam-layer'));
    await tab.waitForFunction(() => document.getElementById('camera').getAttribute('data-camera-state') === 'idle');
    await assertComposerFocused(tab, frame, 'full-window instant attach');

    const attached = await frame.evaluate(async () => {
      const live = cameraTest.read();
      const bm = await createImageBitmap(live.images[0].blob);
      const dims = { w: bm.width, h: bm.height };
      bm.close();
      return { images: live.images.length, capsules: live.draft.capsules.length, note: live.draft.capsules[0].payload.capture.note, rect: live.draft.capsules[0].payload.capture.rect, dims };
    });
    assert.equal(attached.images, 1, 'Apply attaches exactly one image');
    assert.equal(attached.capsules, 1, 'Apply inserts exactly one capture capsule');
    assert.equal(attached.note, '', 'full-window instant attach leaves note empty');
    assert.deepEqual(attached.rect, { x: 0, y: 0, width: 1280, height: 800 });
    assert.deepEqual(attached.dims, { w: 2560, h: 1600 });
    const logAfterDark = await tab.evaluate(() => __camMock.log.slice());
    assert.deepEqual(logAfterDark[logAfterDark.length - 1], ['cancel', id1]);

    // Light theme via the real gear-menu theme switcher -> instant capture -> verify bar, modal error visibility & screenshot.
    await tab.locator('#gear').click();
    await tab.locator('#gmenu [data-theme-set="light"]').click();
    await tab.keyboard.press('Escape');
    await tab.waitForFunction(() => document.documentElement.getAttribute('data-theme') === 'light');
    await frame.waitForFunction(() => document.documentElement.getAttribute('data-theme') === 'light');

    const id2 = await instantFreeze(2);
    await inspectBar('light');
    await shot(tab.locator('.wcam-bar'), 'full-overlay-bar-light');
    await shot(tab, 'full-overlay-light');

    // Verify recoverable modal error visibility and contrast in light theme as well.
    await frame.evaluate(() => {
      window.__origAdd = WsComposer.addPreviewRegionCapture;
      WsComposer.addPreviewRegionCapture = () => ({ ok: false, reason: 'invalid' });
    });
    await tab.locator('.wcam-layer .wcam-full').click();
    await feedback(tab, 'Window captures cannot be attached yet');
    await shot(tab, 'full-overlay-error-light');
    await frame.evaluate(() => {
      if (window.__origAdd) WsComposer.addPreviewRegionCapture = window.__origAdd;
    });

    await tab.locator('.wcam-layer .wcam-x').click();
    await tab.waitForFunction(() => !document.querySelector('.wcam-layer'));
    await tab.waitForFunction(() => document.getElementById('camera').getAttribute('data-camera-state') === 'idle');
    const logAfterLight = await tab.evaluate(() => __camMock.log.slice());
    assert.deepEqual(logAfterLight[logAfterLight.length - 1], ['cancel', id2]);
    assert.equal(logAfterLight.filter(e => e[0] === 'arm').length, 0);
    assert.deepEqual(errors, []);
    await ctx.close();
  },

  // Review-stage clipboard copy without Electron's input interception: the
  // overlay buttons and the DOM chord fallback write through a stub copy().
  async copy(browser) {
    const { ctx, tab, errors } = await open(browser, { features: ['capture.window.v1', 'capture.clipboard.v1'], camera: true, copy: true });
    await tab.goto(base + '/s/livesession');
    const { frame } = await sessionFrame(tab);
    await ready(tab);
    const mac = await tab.evaluate(() => /Mac|iPhone|iPad/.test(navigator.platform));
    const copies = () => tab.evaluate(() => __camMock.copies.slice());
    const PNG_SIG = [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a];

    // 1. Initial frozen view: both buttons, image-only via the chord copies the whole window.
    const id1 = await armAndFreeze(tab);
    await review(tab).waitFor();
    const bundleBtn = review(tab).locator('.wcam-bar .wcam-copy[data-copy="bundle"]');
    const imageBtn = review(tab).locator('.wcam-bar .wcam-copy[data-copy="image-only"]');
    await bundleBtn.waitFor();
    assert.equal((await bundleBtn.locator('.wcam-copy-lbl').textContent()).trim(), 'Copy');
    assert.equal((await imageBtn.locator('.wcam-copy-lbl').textContent()).trim(), 'Copy image only');
    assert.equal(await bundleBtn.locator('.wcam-copy-kbd').textContent(), mac ? '⌘C' : 'Ctrl+C');
    assert.equal(await imageBtn.locator('.wcam-copy-kbd').textContent(), mac ? '⌘⇧C' : 'Ctrl+Shift+C');
    assert.equal(await bundleBtn.isEnabled(), true);
    const order = await tab.evaluate(() => Array.from(document.querySelectorAll('.wcam-layer .wcam-bar > *')).map(e => e.className));
    assert.deepEqual(order, ['wcam-src', 'wcam-copy', 'wcam-copy', 'wcam-full', 'wcam-x']);
    const fits = await tab.evaluate(() => Array.from(document.querySelectorAll('.wcam-layer .wcam-copy')).every(b => {
      const r = b.getBoundingClientRect();
      return r.width > 0 && r.height >= 20 && r.left >= 0 && r.right <= innerWidth && b.scrollWidth <= b.clientWidth + 1;
    }));
    assert(fits, 'copy buttons render inside the bar without clipping');
    await shot(review(tab).locator('.wcam-bar'), 'copy-bar');

    // A relayed copy for another review id is dropped.
    await tab.evaluate(() => __camMock.emit({ type: 'copy', id: 'stale-review', mode: 'bundle' }));
    await tab.keyboard.press(mac ? 'Meta+Shift+C' : 'Control+Shift+C');
    await tab.waitForFunction(() => __camMock.copies.length === 1);
    await tab.waitForFunction(() => document.getElementById('camera').getAttribute('data-camera-state') === 'idle');
    let got = await copies();
    assert.equal(got.length, 1, 'stale relay ignored; one chord copy');
    assert.deepEqual(got[0].keys, ['png'], 'image-only omits text');
    assert.equal(got[0].u8, true);
    assert.deepEqual(got[0].sig, PNG_SIG);
    assert(/Copied image only/.test((await toasts(tab)).join('|')), 'image-only toast');
    assert.equal(await tab.evaluate(() => __acks.length), 0, 'copy never sends a camera apply to the session');

    // 2. Settled selection: the bundle button copies the crop with its slot-1 block.
    const id2 = await armAndFreeze(tab);
    await review(tab).waitFor();
    await drag(tab, [200, 200], [520, 420]);
    await tab.waitForFunction(() => document.querySelector('.wcam-layer')?.getAttribute('data-annotate-mode') === 'draw');
    await bundleBtn.click();
    await tab.waitForFunction(() => __camMock.copies.length === 2);
    await tab.waitForFunction(() => document.getElementById('camera').getAttribute('data-camera-state') === 'idle');
    got = await copies();
    assert.deepEqual(got[1].keys, ['png', 'text']);
    assert.deepEqual(got[1].sig, PNG_SIG);
    assert.match(got[1].text, /^Window capture v1 \(\d+x\d+ at \d+,\d+ css px\) \[Image #1\]\nNote \(JSON\): ""\nContext \(JSON\): .+\nEnd window capture v1$/);
    const slots = await tab.evaluate(async text => {
      const mod = await import(document.documentElement.dataset.previewRegionModule);
      return mod.returnedWindowCaptureSlots({ text, images: ['clip.png'], nums: [1] }).map(r => ({ note: r.capture.note, image: r.capture.image, w: r.capture.rect.width }));
    }, got[1].text);
    assert.equal(slots.length, 1);
    assert.equal(slots[0].note, '');
    assert.equal(slots[0].image, 1);
    assert(slots[0].w >= 300 && slots[0].w <= 340, 'crop width follows the selection ' + slots[0].w);
    assert(/Copied image and capture context/.test((await toasts(tab)).join('|')), 'bundle toast');

    // 3. A failed write keeps the review and refuses inline; a matching relay then copies.
    const id3 = await armAndFreeze(tab);
    await review(tab).waitFor();
    await tab.evaluate(() => { __camMock.copyResult = { ok: false, code: 'write-failed' }; });
    await bundleBtn.click();
    await feedback(tab, 'Could not copy the capture to the clipboard');
    assert.equal(await tab.evaluate(() => document.getElementById('camera').getAttribute('data-camera-state')), 'review');
    await tab.evaluate(id => { __camMock.copyResult = { ok: true }; __camMock.emit({ type: 'copy', id, mode: 'bundle' }); }, id3);
    await tab.waitForFunction(() => __camMock.copies.length === 4);
    await assertReleased(tab, id1, id2, id3);
    assert.deepEqual(errors, []);
    await ctx.close();
  },
};

(async () => {
  const fn = scenarios[scenario];
  if (!fn) throw new Error('unknown scenario ' + scenario);
  const browser = await chromium.launch({ headless: true });
  try { await fn(browser); } finally { await browser.close(); }
  console.log('ok ' + scenario);
})().catch(e => { console.error(e); process.exit(1); });
