'use strict';
// Drive the actual IPC registration, two tracked windows and a manual clock.
const test = require('node:test');
const assert = require('node:assert/strict');
const { EventEmitter } = require('node:events');
const { installNativeBridges } = require('../electron/native-bridges.cjs');
const { DASHBOARD: C } = require('../electron/ipc-channels.cjs');
const { PNG_MAGIC } = require('../electron/capture.cjs');
const { FakeIpcMain, FakeWebContents, FakeWindow, FakeClock, senderEvent } = require('./e1-fakes.cjs');

const ORIGIN = 'http://127.0.0.1:39417';
const control = { type: 'keyDown', key: 'A', code: 'KeyA', control: true, shift: true };
const command = { ...control, control: false, meta: true };
const escape = { type: 'keyDown', key: 'Escape' };
const viewport = { width: 512, height: 320 };
const node = { id: 1, parent: null, segment: 'div.title', text: 'ok', rank: 0,
  rect: { x: 2, y: 3, width: 10, height: 11 } };
const snapshot = { viewport, nodes: [node], truncated: false, partial: false };
const tick = () => new Promise(setImmediate);

function png(width = 1280, height = 800) {
  const bytes = Buffer.alloc(33);
  PNG_MAGIC.copy(bytes);
  bytes.writeUInt32BE(13, 8);
  bytes.write('IHDR', 12);
  bytes.writeUInt32BE(width, 16);
  bytes.writeUInt32BE(height, 20);
  return bytes;
}

function setup(t, platform = 'linux') {
  const ipc = new FakeIpcMain(), timers = new FakeClock(), calls = [];
  const runtime = Object.assign(new EventEmitter(), { pinned: () => ({ origin: ORIGIN }) });
  const screen = Object.assign(new EventEmitter(), { scale: 2, getDisplayMatching: () => ({ scaleFactor: screen.scale }) });
  function window(id, path) {
    const wc = new FakeWebContents(ORIGIN + path);
    const win = new FakeWindow(wc);
    Object.assign(win, { id, isVisible: () => true, focus: () => calls.push('focus' + id),
      getContentBounds: () => ({ x: 0, y: 0, width: 640, height: 400 }) });
    Object.assign(wc, { getZoomFactor: () => 1.25, isDevToolsFocused: () => false,
      isLoadingMainFrame: () => false, capturePage: async (...args) => {
        calls.push(['capture', id, ...args]);
        return { toPNG: () => png() };
      } });
    Object.assign(wc.mainFrame, { origin: ORIGIN, send: wc.send.bind(wc) });
    return win;
  }
  const main = window(1, '/s/abc'), aux = window(2, '/companion/studio?pack=user');
  const windows = [main, aux];
  const event = win => senderEvent(win.webContents);
  const cards = { captureForCamera: () => [],
    suppressForCamera(value) { calls.push(value ? 'hide' : 'restore'); return true; } };
  // Electron 45 shape: write() takes ClipboardItem[] and settles async.
  class ClipboardItem {
    constructor(record) { this.record = record; }
  }
  const clipboard = { writes: [], attempts: 0, fail: false, write(items) {
    this.attempts++;
    if (this.fail) return Promise.reject(new Error('clipboard busy'));
    if (!Array.isArray(items) || !items.every(item => item instanceof ClipboardItem)) {
      return Promise.reject(new TypeError('clipboard.write expects an array of ClipboardItem'));
    }
    this.writes.push(...items.map(item => item.record));
    return Promise.resolve();
  } };
  const nativeImage = { empty: false, createFromBuffer(buf) {
    const empty = this.empty;
    return { bytes: Buffer.from(buf), isEmpty: () => empty };
  } };
  const bridges = installNativeBridges({
    ipcMain: ipc, getMainWindow: () => main, getWindows: () => windows, getCards: () => cards,
    isDashboardSender: e => e.sender === main.webContents,
    isCaptureSender: e => windows.some(w => w.webContents === e.sender),
    runtime, screen, timers, platform, clipboard, nativeImage, ClipboardItem,
  });
  t.after(() => bridges.dispose());
  const ready = win => ipc.deliver(C.CAMERA_READY, event(win));
  windows.forEach(ready);
  const arm = (win = main, id = 'a') => ipc.invoke(C.CAMERA_ARM, event(main), { id, target: win.id });
  const capture = (win = main, id = 'a') => ipc.invoke(C.CAMERA_CAPTURE, event(main), { id, target: win.id });
  const cancel = (id = 'a', sender = main) => ipc.deliver(C.CAMERA_CANCEL, event(sender), id);
  const key = (win, input = control, card = false) => {
    let count = 0;
    const e = { preventDefault() { count++; } };
    if (card) bridges.camera.cardInput(win.webContents, e, input);
    else win.webContents.emit('before-input-event', e, input);
    return count;
  };
  const collect = win => win.webContents.sentOn(C.CAMERA_COLLECT).at(-1);
  const prepare = (win, fields = {}) => ipc.deliver(C.CAMERA_PREPARED, event(win), { ...collect(win), ...viewport, density: 2.5, ...fields });
  const reply = (win, data = snapshot, request = collect(win)) =>
    ipc.deliver(C.CAMERA_RESULT, event(win), { ...request, snapshot: JSON.stringify(data) });
  const events = () => main.webContents.sentOn(C.CAMERA_EVENT);
  const copy = (payload, e = event(main)) => ipc.invoke(C.CAMERA_COPY, e, payload);
  const review = async (win = main, id = 'a') => {
    assert.equal(await capture(win, id), true);
    prepare(win);
    reply(win);
    await tick();
    assert.equal(events().at(-1).type, 'frozen');
  };
  return { ipc, timers, runtime, screen, main, aux, windows, ready, arm, capture, cancel, key, prepare,
    collect, reply, calls, event, events, cards, bridges, clipboard, nativeImage, copy, review };
}

test('only eligible tracked documents can be listed and armed, and controls stay main-only', async t => {
  const { ipc, main, aux, windows, event, ready, arm, key, cancel, runtime } = setup(t);
  const list = (e = event(main)) => ipc.invoke(C.CAMERA_LIST, e);
  assert.deepEqual(await list(), [
    { id: 1, source: 'main', label: 'Werkschaft' }, { id: 2, source: 'secondary', label: 'Rig Studio #2' },
  ]);
  assert.deepEqual(await list(event(aux)), []);
  assert.deepEqual(await list(senderEvent(main.webContents, { ...main.webContents.mainFrame })), []);
  assert.equal(await ipc.invoke(C.CAMERA_ARM, event(aux), { id: 'a', target: 1 }), false);
  for (const req of [{ id: 'a', target: 7 }, { id: '', target: 1 }, { id: 'a', target: 1, rect: {} }]) {
    assert.equal(await ipc.invoke(C.CAMERA_ARM, event(main), req), false);
  }
  for (const [channel, payload, refusal] of [
    [C.CAPTURE, { extra: true }, { ok: false, error: 'bad_request' }],
    [C.DRAG, {}, { ok: false, error: 'drag_unavailable' }], [C.NOTIFY, {}, false], [C.DAEMON_INFO, undefined, null],
  ]) assert.deepEqual(await ipc.invoke(channel, event(aux), payload), refusal);
  assert.equal(await arm(aux), true);
  cancel('a', aux);
  assert.equal(key(aux, escape), 1);
  const wc = aux.webContents;
  wc.emit('did-navigate');
  assert.equal(await arm(aux), false);
  ready(aux);
  aux.isVisible = () => false;
  assert.equal(await arm(aux), false);
  aux.isVisible = () => true;
  aux.minimized = true;
  assert.equal((await list()).length, 1);
  aux.minimized = false;
  for (const url of ['file:///recovery', 'devtools://devtools/', ORIGIN + '/?login=abc', ORIGIN + '/login',
    ORIGIN + '/s/abc/fs/view', 'http://localhost:8900/s/abc']) {
    wc.navigate(url);
    assert.equal(await arm(aux), false, url);
  }
  wc.navigate(ORIGIN + '/');
  wc.mainFrame.origin = 'null';
  assert.equal(await arm(aux), false);
  wc.mainFrame.origin = ORIGIN;
  windows.pop();
  assert.equal(await arm(aux), false);
  runtime.pinned = () => null;
  assert.deepEqual(await list(), []);
  assert.equal(await arm(), false);
});

test('exclusive target keyDown captures once before suppression and returns only to main', async t => {
  for (const platform of ['linux', 'win32', 'darwin']) {
    const { main, aux, arm, cancel, key, collect, prepare, reply, calls, events, timers } = setup(t, platform);
    assert.equal(key(aux), 1);
    assert.deepEqual(events(), [{ type: 'shortcut', target: 2 }]);
    assert.equal(aux.webContents.sentOn(C.CAMERA_EVENT).length, 0);
    assert.equal(collect(aux), undefined);
    assert.equal(await arm(aux), true);
    assert.deepEqual(calls, ['focus2']);
    assert.equal(key(main), 0);
    assert.equal(key(main, escape), 0);
    assert.equal(key(main, control, true), 0);
    aux.webContents.isDevToolsFocused = () => true;
    assert.equal(key(aux), 0);
    aux.webContents.isDevToolsFocused = () => false;
    for (const k of [{ ...control, alt: true }, { ...control, isAutoRepeat: true }, { ...control, type: 'keyUp' },
      { ...control, meta: true }, { ...control, key: 'R', code: 'KeyR' }, { ...escape, shift: true },
      ...(platform === 'darwin' ? [] : [command])]) assert.equal(key(aux, k), 0);
    aux.emit('blur');
    assert.equal(key(aux, platform === 'darwin' ? command : control), 1);
    assert.equal(key(aux), 0);
    assert.equal(collect(main), undefined);
    assert.equal(collect(aux).id, 'a');
    prepare(aux);
    assert.deepEqual(calls, ['focus2', ['capture', 2]]);
    reply(aux);
    reply(aux);
    await tick();
    assert.deepEqual(calls, ['focus2', ['capture', 2], 'hide', 'focus1']);
    assert.deepEqual(events(), [
      { type: 'shortcut', target: 2 },
      { type: 'frozen', frame: {
        id: 'a', target: 2, source: 'secondary', viewport, snapshot, png_base64: png().toString('base64'),
      } },
    ]);
    assert.equal(aux.webContents.sentOn(C.CAMERA_EVENT).length, 0);
    timers.advance(200000);
    cancel('wrong');
    assert.equal(key(aux, escape), 0);
    assert.equal(calls.at(-1), 'focus1');
    cancel();
    cancel();
    assert.deepEqual(calls.slice(4), ['restore']);
    assert.equal(timers.pending, 0);
    assert.equal(aux.webContents.listenerCount('before-input-event'), 1);
  }
});

test('a slow metadata reply cannot replace the prepared hover with later live pixels', async t => {
  const { main, aux, arm, key, prepare, reply, events, calls, timers, cancel } = setup(t);
  for (const target of [main, aux]) {
    let live = png(), captures = 0;
    const staged = live.toString('base64');
    target.webContents.capturePage = async () => {
      captures++;
      const pixels = live;
      return { toPNG: () => pixels };
    };
    const count = events().length;
    await arm(target);
    key(target);
    prepare(target);
    assert.equal(captures, 1);
    live = png();
    live[32] = 1;
    prepare(target);
    timers.advance(700);
    await tick();
    assert.equal(events().length, count);
    assert.equal(calls.at(-1), 'focus' + target.id);
    reply(target);
    await tick();
    assert.equal(captures, 1);
    assert.equal(events().at(-1).frame.png_base64, staged);
    assert.deepEqual(events().at(-1).frame.snapshot, snapshot);
    cancel();
    assert.equal(timers.pending, 0);
  }
});

test('card input freezes only main and a stalled collector cannot leave camera chrome in the image', async t => {
  const { main, arm, cancel, key, prepare, reply, calls, events, timers } = setup(t, 'darwin');
  await arm();
  assert.equal(key(main, control, true), 1);
  prepare(main);
  timers.advance(749);
  await tick();
  assert.deepEqual(calls, ['focus1', ['capture', 1]]);
  assert.deepEqual(events(), []);
  timers.advance(1);
  reply(main);
  await tick();
  assert.equal(events()[0].frame.snapshot, null);
  assert.equal(events()[0].frame.source, 'main');
  assert.deepEqual(calls[1], ['capture', 1]);
  cancel();
  await arm();
  key(main);
  reply(main);
  timers.advance(750);
  assert.equal(events().at(-1).reason, 'chrome');
  assert.equal(calls.filter(Array.isArray).length, 1);
});

test('closing the receiver after readback discards pixels still waiting for metadata', async t => {
  const { main, aux, arm, key, prepare, reply, calls, events, timers } = setup(t);
  await arm(aux);
  key(aux);
  prepare(aux);
  await tick();
  assert.deepEqual(calls, ['focus2', ['capture', 2]]);
  main.emit('close');
  reply(aux);
  await tick();
  assert.deepEqual(events().map(event => event.type), ['cancelled']);
  assert.equal(timers.pending, 0);
  assert.ok(!calls.includes('hide'));
});

test('old tokens, another top frame, subframes and another window never settle a request', async t => {
  const { main, aux, arm, key, collect, prepare, reply, ipc, events, timers } = setup(t);
  await arm(aux);
  key(aux);
  const stale = collect(aux);
  await arm(aux);
  key(aux);
  const request = collect(aux);
  assert.notEqual(request.token, stale.token);
  prepare(aux);
  reply(aux, snapshot, stale);
  reply(main, snapshot, request);
  const wc = aux.webContents;
  for (const frame of [{ ...wc.mainFrame }, { ...wc.mainFrame, parent: wc.mainFrame }]) {
    ipc.deliver(C.CAMERA_RESULT, senderEvent(wc, frame), { ...request, snapshot: JSON.stringify(snapshot) });
  }
  await tick();
  assert.deepEqual(events(), []);
  timers.advance(750);
  await tick();
  assert.equal(events()[0].frame.snapshot, null);
});

test('late response is discarded even while the deadline timer is waiting to run', async t => {
  const { main, arm, key, prepare, reply, timers, events } = setup(t);
  await arm();
  key(main);
  prepare(main);
  timers.time += 751;
  reply(main);
  timers.fireNext();
  await tick();
  assert.equal(events()[0].frame.snapshot, null);
});

test('no response from a secondary yields partial context using native geometry', async t => {
  const { aux, arm, key, timers, events } = setup(t);
  await arm(aux);
  key(aux);
  timers.advance(750);
  await tick();
  assert.deepEqual(events()[0].frame.viewport, viewport);
  assert.equal(events()[0].frame.snapshot, null);
});

test('discard invalid or mismatched context without forwarding extra fields', async t => {
  const { main, arm, key, prepare, reply, events, cancel } = setup(t);
  for (const data of [{ ...snapshot, viewport: { width: 900, height: 320 } }, { ...snapshot, nodes: Array(1501).fill(node) },
    ...[{ value: 'hidden' }, { segment: 'x'.repeat(121) }, { text: 'x'.repeat(201) }, { parent: 1 },
      { segment: 'https://user.test/' }, { rect: { ...node.rect, height: -1 } }].map(fields =>
      ({ ...snapshot, nodes: [{ ...node, ...fields }] }))]) {
    await arm();
    key(main);
    prepare(main);
    reply(main, data);
    await tick();
    assert.equal(events().at(-1).frame.snapshot, null);
    cancel();
  }
});

test('a URL in visible text is omitted without losing the rest of the snapshot', async t => {
  const { main, arm, key, prepare, reply, events } = setup(t);
  await arm();
  key(main);
  prepare(main);
  reply(main, { ...snapshot, nodes: [node, { ...node, id: 2, text: 'See https://user.test/' }] });
  await tick();
  const snap = events()[0].frame.snapshot;
  assert.equal(snap.partial, true);
  assert.equal(snap.nodes[1].text, undefined);
  assert.deepEqual(snap.nodes[0], node);
});

test('invalid geometry, oversized pixels, malformed PNG or capture failure cannot publish', async t => {
  const { main, arm, key, prepare, reply, events, calls } = setup(t);
  const wc = main.webContents;
  for (const change of [{ width: 500 }, { density: 1 }, { height: Infinity }]) {
    await arm();
    key(main);
    prepare(main, change);
    assert.equal(events().at(-1).reason, 'geometry');
  }
  assert.ok(!calls.some(Array.isArray));
  for (const bytes of [Buffer.alloc(33), PNG_MAGIC, png(600), png(1280, 999), null]) {
    wc.capturePage = async () => {
      if (!bytes) throw new Error('failed');
      return { toPNG: () => bytes };
    };
    await arm();
    key(main);
    prepare(main);
    reply(main);
    await tick();
    assert.equal(events().at(-1).type, 'failed');
  }
  main.getContentBounds = () => ({ width: 4096, height: 4096 });
  assert.equal(await arm(), false);
  assert.ok(!calls.includes('hide'));
});

test('navigation, target loss, timeout and geometry changes retire in-flight capture even with reused id', async t => {
  const { main, aux, arm, key, prepare, reply, events, timers, calls, screen, cancel } = setup(t);
  const wc = aux.webContents;
  let complete;
  wc.capturePage = () => new Promise(resolve => { complete = () => resolve({ toPNG: () => png() }); });
  for (const stop of [() => aux.emit('closed'), () => aux.emit('hide'), () => main.emit('close'),
    () => main.emit('minimize'), () => wc.emit('render-process-gone'), () => wc.emit('destroyed'),
    () => wc.emit('did-start-navigation', { isMainFrame: true }), () => main.webContents.emit('did-start-navigation', {}, '/', false, true),
    () => aux.emit('resize'), () => wc.emit('zoom-changed'), () => { screen.scale = 1; },
    () => { wc.getZoomFactor = () => 1; }, () => timers.advance(2500), () => key(aux, escape), () => arm(main)]) {
    await arm(aux);
    key(aux);
    prepare(aux);
    reply(aux);
    await stop();
    complete();
    await tick();
    assert.ok(!events().some(e => e.type === 'frozen'));
    assert.ok(!calls.includes('hide'));
    screen.scale = 2;
    wc.getZoomFactor = () => 1.25;
    cancel();
    assert.equal(timers.pending, 0);
  }
  await arm();
  timers.advance(120000);
  assert.deepEqual(events().at(-1), { type: 'cancelled', id: 'a', reason: 'timeout' });
  const collects = main.webContents.sentOn(C.CAMERA_COLLECT).length;
  assert.equal(key(main), 1);
  assert.deepEqual(events().at(-1), { type: 'shortcut', target: 1 });
  assert.equal(main.webContents.sentOn(C.CAMERA_COLLECT).length, collects);
});

test('review releases native views on hide, close, runtime loss and bridge disposal', async t => {
  const { main, aux, arm, key, prepare, reply, calls, runtime, bridges, timers } = setup(t);
  const pin = runtime.pinned;
  for (const release of [() => main.emit('hide'), () => aux.emit('close'), () => {
    runtime.pinned = () => null;
    runtime.emit('lost');
    assert.equal(main.webContents.sentOn(C.CAMERA_EVENT).at(-1).type, 'cancelled');
    runtime.pinned = pin;
  }, () => bridges.dispose()]) {
    await arm(aux);
    key(aux);
    prepare(aux);
    reply(aux);
    await tick();
    assert.equal(calls.at(-2), 'hide');
    release();
    assert.equal(calls.at(-1), 'restore');
    assert.equal(timers.pending, 0);
  }
});

test('logical letters isolate camera from reload and DevTools across layouts and stages', async t => {
  const devtools = require('../electron/devtools-shortcut.cjs');
  for (const platform of ['linux', 'win32', 'darwin']) {
    for (const variant of platform === 'darwin' ? [control, command] : [control]) {
      const h = setup(t, platform), wc = h.main.webContents;
      let opened = 0;
      wc.openDevTools = () => opened++;
      wc.isDevToolsOpened = () => false;
      devtools.attach(wc, { platform });
      const conflicts = ['R', 'r', 'I', 'Q', 'z'].flatMap(key =>
        [false, true].map(shift => ({ ...variant, key, code: 'KeyA', shift })));
      const guards = [{ ...variant, isComposing: true }, { ...variant, alt: true },
        { ...variant, isAutoRepeat: true }, { ...variant, type: 'keyUp' },
        { ...variant, control: true, meta: true }, { ...escape, shift: true }];
      for (const armed of [false, true]) {
        if (armed) assert.equal(await h.arm(), true);
        for (const input of [...conflicts, ...guards]) {
          const before = opened;
          const expectedDevtools = devtools.isShortcut(input, platform) ? 1 : 0;
          assert.equal(h.key(h.main, input), expectedDevtools, JSON.stringify(input));
          assert.equal(opened - before, expectedDevtools);
          assert.equal(h.collect(h.main), undefined);
        }
        // Exercise the platform's actual DevTools entry too (Cmd+Alt+I on macOS).
        const input = platform === 'darwin'
          ? { type: 'keyDown', key: 'I', code: 'KeyA', meta: true, alt: true }
          : { ...control, key: 'I', code: 'KeyA' };
        const before = opened;
        assert.equal(h.key(h.main, input), 1);
        assert.equal(opened, before + 1);
        assert.equal(h.collect(h.main), undefined);
        h.cancel();
      }
      for (const fields of [{ key: 'ㅁ' }, { key: '' }, { key: 'Unidentified' },
        { key: undefined }, { key: 'a', code: 'KeyQ' }, { key: 'A', code: 'KeyI' }]) {
        const input = { ...variant, ...fields };
        const beforeCollect = wc.sentOn(C.CAMERA_COLLECT).length;
        assert.equal(h.key(h.main, input), 1);
        assert.deepEqual(h.events().at(-1), { type: 'shortcut', target: 1 });
        assert.equal(wc.sentOn(C.CAMERA_COLLECT).length, beforeCollect);
        assert.equal(await h.arm(), true);
        assert.equal(h.key(h.main, input), 1);
        const request = h.collect(h.main);
        assert.ok(request.token);
        assert.equal(h.key(h.main, input), 0);
        assert.equal(h.key(h.main, { ...input, isAutoRepeat: true }), 0);
        h.prepare(h.main); h.reply(h.main);
        await tick();
        assert.equal(h.events().at(-1).type, 'frozen');
        const count = wc.sentOn(C.CAMERA_COLLECT).length;
        for (const k of [...conflicts, input, escape]) h.key(h.main, k);
        assert.equal(wc.sentOn(C.CAMERA_COLLECT).length, count);
        assert.equal(h.events().at(-1).type, 'frozen');
        h.cancel();
      }
    }
  }
});

test('idle shortcut emits shortcut event to main only for main, secondary and forwarded card', t => {
  for (const platform of ['linux', 'win32', 'darwin']) {
    const triggers = platform === 'darwin' ? [control, command] : [control];
    for (const trigger of triggers) {
      const { main, aux, key, collect, calls, events } = setup(t, platform);
      assert.equal(key(main, trigger), 1);
      assert.equal(key(aux, trigger), 1);
      assert.equal(key(main, trigger, true), 1);
      assert.deepEqual(events(), [
        { type: 'shortcut', target: 1 },
        { type: 'shortcut', target: 2 },
        { type: 'shortcut', target: 1 },
      ]);
      for (const ev of events()) assert.deepEqual(Object.keys(ev).sort(), ['target', 'type']);
      assert.equal(aux.webContents.sentOn(C.CAMERA_EVENT).length, 0);
      assert.equal(collect(main), undefined);
      assert.equal(collect(aux), undefined);
      assert.deepEqual(calls, []);
    }
  }
});

test('idle shortcut respects input, focus, eligibility, ready and active-stage guards', async t => {
  const { main, aux, capture, cancel, key, prepare, reply, events, ready } = setup(t, 'linux');
  for (const bad of [
    { ...control, isAutoRepeat: true },
    { ...control, isComposing: true },
    { ...control, alt: true },
    { ...control, type: 'keyUp' },
    { ...control, meta: true },
    { ...control, key: 'R', code: 'KeyR' },
    command,
    escape,
  ]) {
    assert.equal(key(main, bad), 0);
    assert.equal(key(aux, bad), 0);
    assert.equal(key(main, bad, true), 0);
  }
  assert.deepEqual(events(), []);

  // DevTools focused suppresses idle shortcut on direct and forwarded inputs.
  main.webContents.isDevToolsFocused = () => true;
  assert.equal(key(main), 0);
  assert.equal(key(main, control, true), 0);
  main.webContents.isDevToolsFocused = () => false;
  aux.webContents.isDevToolsFocused = () => true;
  assert.equal(key(aux), 0);
  aux.webContents.isDevToolsFocused = () => false;
  assert.deepEqual(events(), []);

  // Eligibility and readiness guards on target and main windows.
  const auxUrl = aux.webContents.getURL();
  for (const [apply, restore] of [
    [() => { aux.isVisible = () => false; }, () => { aux.isVisible = () => true; }],
    [() => { aux.minimized = true; }, () => { aux.minimized = false; }],
    [() => { aux.webContents.isLoadingMainFrame = () => true; }, () => { aux.webContents.isLoadingMainFrame = () => false; }],
    [() => { aux.webContents.navigate('https://evil.test/'); }, () => { aux.webContents.navigate(auxUrl); }],
    [() => { aux.webContents.mainFrame.origin = 'null'; }, () => { aux.webContents.mainFrame.origin = ORIGIN; }],
    [() => { aux.webContents.emit('did-navigate'); }, () => { ready(aux); }],
    [() => { main.minimized = true; }, () => { main.minimized = false; }],
    [() => { main.webContents.emit('did-navigate'); }, () => { ready(main); }],
  ]) {
    apply();
    assert.equal(key(aux), 0);
    restore();
  }
  assert.deepEqual(events(), []);

  // Active stages (collecting and review) block idle shortcuts on all windows.
  assert.equal(await capture(main, 'c1'), true);
  assert.equal(key(main), 0);
  assert.equal(key(aux), 0);
  assert.equal(key(main, control, true), 0);
  prepare(main);
  reply(main);
  await tick();
  assert.equal(events().length, 1);
  assert.equal(events()[0].type, 'frozen');
  assert.equal(key(main), 0);
  assert.equal(key(aux), 0);
  assert.equal(key(main, control, true), 0);
  assert.equal(events().length, 1);
  cancel('c1');
  assert.equal(key(aux), 1);
  assert.deepEqual(events().at(-1), { type: 'shortcut', target: 2 });
});

test('instant capture collects immediately on main and secondary with the same frozen frame shape as arm', async t => {
  const { main, aux, capture, cancel, key, collect, prepare, reply, calls, events, timers } = setup(t);
  // Main window: immediate COLLECT without focusing, capturePage only at PREPARED.
  assert.equal(await capture(main, 'm1'), true);
  assert.deepEqual(calls, []);
  assert.equal(collect(main).id, 'm1');
  prepare(main);
  assert.deepEqual(calls, [['capture', 1]]);
  reply(main);
  await tick();
  assert.deepEqual(calls, [['capture', 1], 'hide', 'focus1']);
  assert.deepEqual(events(), [{ type: 'frozen', frame: {
    id: 'm1', target: 1, source: 'main', viewport, snapshot, png_base64: png().toString('base64'),
  } }]);
  assert.equal(aux.webContents.sentOn(C.CAMERA_EVENT).length, 0);
  cancel('m1');
  assert.equal(calls.at(-1), 'restore');
  assert.equal(timers.pending, 0);

  // Main window without PREPARED fails with chrome.
  assert.equal(await capture(main, 'm2'), true);
  reply(main);
  timers.advance(750);
  assert.deepEqual(events().at(-1), { type: 'failed', id: 'm2', reason: 'chrome' });

  // Secondary window: immediate COLLECT without focusing aux, same frozen frame shape.
  calls.length = 0;
  assert.equal(await capture(aux, 's1'), true);
  assert.deepEqual(calls, []);
  assert.equal(collect(aux).id, 's1');
  prepare(aux);
  reply(aux);
  await tick();
  assert.deepEqual(calls, [['capture', 2], 'hide', 'focus1']);
  assert.deepEqual(events().at(-1), { type: 'frozen', frame: {
    id: 's1', target: 2, source: 'secondary', viewport, snapshot, png_base64: png().toString('base64'),
  } });
  cancel('s1');

  // Secondary without PREPARED falls back to native geometry.
  assert.equal(await capture(aux, 's2'), true);
  timers.advance(750);
  await tick();
  assert.equal(events().at(-1).type, 'frozen');
  assert.equal(events().at(-1).frame.id, 's2');
  assert.deepEqual(events().at(-1).frame.viewport, viewport);
  assert.equal(events().at(-1).frame.snapshot, null);
  cancel('s2');

  // Escape cancels while collecting (direct target and forwarded card for main).
  assert.equal(await capture(aux, 's3'), true);
  assert.equal(key(aux, escape), 1);
  assert.deepEqual(events().at(-1), { type: 'cancelled', id: 's3', reason: 'escape' });
  assert.equal(timers.pending, 0);
  assert.equal(await capture(main, 'm3'), true);
  assert.equal(key(main, escape, true), 1);
  assert.deepEqual(events().at(-1), { type: 'cancelled', id: 'm3', reason: 'escape' });
  assert.equal(timers.pending, 0);
});

test('instant capture enforces main-only gate, validation, active-stage refusal and armed superseding', async t => {
  const { ipc, main, aux, arm, capture, cancel, collect, prepare, reply, calls, events, event, timers } = setup(t);
  // Secondary sender refused by main-only predicate.
  assert.equal(await ipc.invoke(C.CAMERA_CAPTURE, event(aux), { id: 'a', target: 1 }), false);
  // Bad payloads refused with no side effects.
  for (const req of [
    null, undefined, {}, { id: '', target: 1 }, { id: 'a'.repeat(129), target: 1 },
    { id: 'bad id', target: 1 }, { id: 'a', target: 7 }, { id: 'a', target: 1.5 },
    { id: 'a', target: 1, extra: true },
  ]) assert.equal(await ipc.invoke(C.CAMERA_CAPTURE, event(main), req), false);
  assert.equal(collect(main), undefined);
  assert.deepEqual(events(), []);

  // Capture supersedes an armed session (emitting superseded for different id, silent for same id).
  assert.equal(await arm(aux, 'arm1'), true);
  assert.equal(await capture(main, 'cap1'), true);
  assert.deepEqual(events(), [{ type: 'cancelled', id: 'arm1', reason: 'superseded' }]);
  assert.equal(collect(main).id, 'cap1');
  assert.equal(collect(aux), undefined);

  // Refused while collecting: active capture continues undisturbed.
  assert.equal(await capture(aux, 'cap2'), false);
  assert.equal(collect(aux), undefined);
  prepare(main);
  reply(main);
  await tick();
  assert.equal(events().at(-1).type, 'frozen');
  assert.equal(events().at(-1).frame.id, 'cap1');

  // Refused while review (overlay open): no side effects, cards stay suppressed.
  const eventCount = events().length;
  const callCount = calls.length;
  assert.equal(await capture(main, 'cap3'), false);
  assert.equal(await capture(aux, 'cap4'), false);
  assert.equal(events().length, eventCount);
  assert.equal(calls.length, callCount);
  cancel('cap1');

  // Superseding armed with the same id emits no superseded event.
  assert.equal(await arm(main, 'same'), true);
  const beforeSame = events().length;
  assert.equal(await capture(main, 'same'), true);
  assert.equal(events().length, beforeSame);
  cancel('same');
  assert.equal(timers.pending, 0);
});

test('review leaves Escape to the shell and only its current owner can release native suppression', async t => {
  const { main, aux, key, capture, prepare, reply, cancel, events, calls, timers } = setup(t, 'darwin');
  const ownerBase = main.webContents.listenerCount('before-input-event');
  for (const target of [main, aux]) {
    const id = 'review-' + target.id;
    const baseline = target.webContents.listenerCount('before-input-event');
    assert.equal(key(target, command), 1);
    assert.deepEqual(events().at(-1), { type: 'shortcut', target: target.id });
    assert.equal(await capture(target, id), true);
    prepare(target);
    reply(target);
    await tick();
    assert.equal(events().at(-1).frame.id, id);
    const count = calls.length;
    assert.equal(key(main, escape), 0);
    assert.equal(key(target, escape), 0);
    cancel('stale');
    cancel(id, aux);
    assert.equal(key(main), 0);
    assert.equal(calls.length, count);
    // The target's capture listener plus the owner's review copy listener.
    assert.equal(target.webContents.listenerCount('before-input-event'), baseline + (target === main ? 2 : 1));
    assert.equal(main.webContents.listenerCount('before-input-event'), ownerBase + (target === main ? 2 : 1));
    cancel(id);
    cancel(id);
    assert.deepEqual(calls.slice(count), ['restore']);
    assert.equal(target.webContents.listenerCount('before-input-event'), baseline);
    assert.equal(main.webContents.listenerCount('before-input-event'), ownerBase);
    assert.equal(timers.pending, 0);
  }
});

test('persistent shortcut listeners detach on webContents destroyed and bridge dispose', t => {
  const { main, aux, ready, key, events, bridges } = setup(t);
  assert.equal(main.webContents.listenerCount('before-input-event'), 1);
  assert.equal(main.webContents.listenerCount('destroyed'), 1);
  assert.equal(aux.webContents.listenerCount('before-input-event'), 1);
  assert.equal(aux.webContents.listenerCount('destroyed'), 1);

  // Repeat ready on same webContents (even after did-navigate) stays a single listener.
  ready(aux);
  aux.webContents.emit('did-navigate');
  ready(aux);
  assert.equal(aux.webContents.listenerCount('before-input-event'), 1);
  assert.equal(aux.webContents.listenerCount('destroyed'), 1);

  // Destroying a secondary webContents removes its persistent listeners only.
  aux.webContents.emit('destroyed');
  assert.equal(aux.webContents.listenerCount('before-input-event'), 0);
  assert.equal(aux.webContents.listenerCount('destroyed'), 0);
  assert.equal(main.webContents.listenerCount('before-input-event'), 1);

  // Disposing bridges detaches remaining persistent listeners and is idempotent.
  bridges.dispose();
  bridges.dispose();
  bridges.camera.dispose();
  assert.equal(main.webContents.listenerCount('before-input-event'), 0);
  assert.equal(main.webContents.listenerCount('destroyed'), 0);
  assert.equal(key(main), 0);
  assert.deepEqual(events(), []);
});

test('copy needs the reviewing trusted shell and otherwise leaves the clipboard untouched', async t => {
  const { main, aux, arm, capture, cancel, copy, review, clipboard, events } = setup(t);
  const payload = () => ({ png: png(), text: 'ctx' });
  const unavailable = { ok: false, code: 'unavailable' };
  assert.deepEqual(await copy(payload()), unavailable);
  assert.equal(await arm(aux), true);
  assert.deepEqual(await copy(payload()), unavailable);
  cancel();
  assert.equal(await capture(main, 'c'), true);
  assert.deepEqual(await copy(payload()), unavailable);
  cancel('c');
  await review(aux);
  const wc = main.webContents;
  for (const e of [senderEvent(aux.webContents), senderEvent(wc, { ...wc.mainFrame }),
    senderEvent(wc, { ...wc.mainFrame, parent: wc.mainFrame }), senderEvent(new FakeWebContents(ORIGIN + '/s/abc'))]) {
    assert.deepEqual(await copy(payload(), e), unavailable);
  }
  assert.equal(clipboard.writes.length, 0);
  assert.deepEqual(await copy(payload()), { ok: true });
  assert.equal(clipboard.writes.length, 1);
  // An untrusted page in the owner is refused before any write.
  wc.navigate(ORIGIN + '/?login=abc');
  assert.deepEqual(await copy(payload()), unavailable);
  wc.navigate(ORIGIN + '/s/abc');
  cancel();
  assert.deepEqual(await copy(payload()), unavailable);
  assert.ok(!events().some(e => e.type === 'copy'));
  await review(aux, 'b');
  cancel('b');
  assert.deepEqual(await copy(payload()), unavailable);
  assert.equal(clipboard.writes.length, 1);
});

test('copy validates PNG bounds and text, then writes image-only without a text key', async t => {
  const { aux, copy, review, clipboard, nativeImage } = setup(t);
  await review(aux);
  const big = Buffer.alloc(10 * 1024 * 1024 + 1);
  png().copy(big);
  const ten = big.subarray(0, 10 * 1024 * 1024);
  for (const [request, code] of [
    [null, 'invalid-png'], ['x', 'invalid-png'], [{}, 'invalid-png'], [{ png: 'abc' }, 'invalid-png'],
    [{ png: [...png()] }, 'invalid-png'], [{ png: png(), extra: 1 }, 'invalid-png'],
    [{ png: Buffer.alloc(33) }, 'invalid-png'], [{ png: png().subarray(0, 32) }, 'invalid-png'],
    [{ png: png(0, 10) }, 'invalid-png'], [{ png: png(10, 0) }, 'invalid-png'],
    [{ png: big }, 'too-large'], [{ png: png(16385, 1) }, 'too-large'], [{ png: png(1, 16385) }, 'too-large'],
    [{ png: png(8192, 8192) }, 'too-large'],
    [{ png: png(), text: 1 }, 'invalid-text'], [{ png: png(), text: null }, 'invalid-text'],
    [{ png: png(), text: 'a\u0000b' }, 'invalid-text'], [{ png: png(), text: 'x'.repeat(65537) }, 'invalid-text'],
    [{ png: png(), text: '가'.repeat(21846) }, 'invalid-text'],
  ]) assert.deepEqual(await copy(request), { ok: false, code }, JSON.stringify(request)?.slice(0, 80));
  assert.equal(clipboard.attempts, 0);
  // An undecodable PNG never reaches write(): Electron would resolve it as a no-op.
  nativeImage.empty = true;
  assert.deepEqual(await copy({ png: png(), text: 'ctx' }), { ok: false, code: 'invalid-png' });
  nativeImage.empty = false;
  assert.equal(clipboard.attempts, 0);
  clipboard.fail = true;
  assert.deepEqual(await copy({ png: png(), text: 'ctx' }), { ok: false, code: 'write-failed' });
  clipboard.fail = false;
  assert.equal(clipboard.attempts, 1);
  assert.equal(clipboard.writes.length, 0);

  // Bounds are inclusive; a Uint8Array view keeps its own offset.
  const padded = Buffer.concat([Buffer.alloc(5, 7), png()]);
  const view = new Uint8Array(padded.buffer, padded.byteOffset + 5, 33);
  const arrayBuffer = new ArrayBuffer(33);
  new Uint8Array(arrayBuffer).set(png());
  for (const request of [{ png: view, text: 'ctx' }, { png: ten, text: 'x'.repeat(65536) },
    { png: png(16384, 2048), text: '' }, { png: arrayBuffer }, { png: png(), text: undefined }]) {
    assert.deepEqual(await copy(request), { ok: true });
  }
  assert.equal(clipboard.writes.length, 5);
  const bytes = async blob => Buffer.from(await blob.arrayBuffer());
  const [bundle, sized, boundary, imageOnly, undefinedText] = clipboard.writes;
  assert.deepEqual(Object.keys(bundle).sort(), ['image/png', 'text/plain']);
  assert.equal(bundle['text/plain'], 'ctx');
  assert.ok(bundle['image/png'] instanceof Blob);
  assert.equal(bundle['image/png'].type, 'image/png');
  assert.deepEqual(await bytes(bundle['image/png']), png(), 'view offset honored');
  assert.equal(sized['image/png'].size, 10 * 1024 * 1024);
  assert.equal(boundary['text/plain'], '');
  for (const write of [imageOnly, undefinedText]) {
    assert.deepEqual(Object.keys(write), ['image/png']);
    assert.ok(!('text/plain' in write));
  }
  assert.deepEqual(await bytes(imageOnly['image/png']), png());
});

test('review copy chords relay bundle or image-only from the owner and detach on every exit', async t => {
  for (const platform of ['linux', 'win32', 'darwin']) {
    const h = setup(t, platform);
    const { main, aux, key, events, cancel, capture, review } = h;
    const mod = platform === 'darwin' ? { meta: true } : { control: true };
    const other = platform === 'darwin' ? { control: true } : { meta: true };
    const chord = { type: 'keyDown', key: 'c', code: 'KeyC', ...mod };
    const owner = main.webContents;
    const base = owner.listenerCount('before-input-event');
    const copies = () => events().filter(e => e.type === 'copy');
    for (const target of [main, aux]) {
      const id = 'copy-' + target.id;
      assert.equal(key(main, chord), 0);
      assert.equal(await capture(target, id), true);
      assert.equal(key(main, chord), 0);
      cancel(id);
      await review(target, id);
      const listeners = owner.listenerCount('before-input-event');
      assert.equal(listeners, base + (target === main ? 2 : 1));
      const expect = [];
      for (const [input, mode] of [
        [chord, 'bundle'], [{ ...chord, key: 'C', shift: true }, 'image-only'],
        [{ ...chord, key: 'ㅊ' }, 'bundle'], [{ ...chord, key: 'Unidentified', shift: true }, 'image-only'],
        [{ ...chord, key: 'c', code: 'KeyQ' }, 'bundle'],
      ]) {
        assert.equal(key(main, input), 1, JSON.stringify(input));
        expect.push({ type: 'copy', id, mode });
      }
      for (const input of [{ ...chord, isComposing: true }, { ...chord, isAutoRepeat: true }, { ...chord, alt: true },
        { ...chord, type: 'keyUp' }, { ...chord, ...other }, { ...chord, ...mod, ...other }, { type: 'keyDown', key: 'c', code: 'KeyC' },
        { ...chord, key: 'q', code: 'KeyC' }, { ...chord, key: 'ㅁ', code: 'KeyA' }]) {
        assert.equal(key(main, input), 0, JSON.stringify(input));
      }
      if (target === aux) assert.equal(key(aux, chord), 0);
      owner.isDevToolsFocused = () => true;
      assert.equal(key(main, chord), 0);
      owner.isDevToolsFocused = () => false;
      assert.deepEqual(copies().slice(-expect.length), expect);
      assert.equal(copies().length % expect.length, 0);
      assert.equal(aux.webContents.sentOn(C.CAMERA_EVENT).length, 0);
      assert.equal(owner.listenerCount('before-input-event'), listeners);
      cancel(id);
      const count = copies().length;
      assert.equal(key(main, chord), 0);
      assert.equal(copies().length, count);
      assert.equal(owner.listenerCount('before-input-event'), base);
    }
    // destroyed also detaches the idle listener, so it runs last.
    for (const exit of [() => main.emit('hide'), () => aux.emit('close'), () => h.runtime.emit('lost'),
      () => owner.emit('destroyed')]) {
      const before = owner.listeners('before-input-event');
      await review(aux, 'exit');
      const added = owner.listeners('before-input-event').filter(fn => !before.includes(fn));
      assert.equal(added.length, 1);
      exit();
      assert.ok(!owner.listeners('before-input-event').includes(added[0]));
      const count = copies().length;
      assert.equal(key(main, chord), 0);
      assert.equal(copies().length, count);
    }
  }
});
