const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');
const source = fs.readFileSync(path.join(__dirname, '../assets/dashboard-companion-messenger-control.js'), 'utf8');
const tick = () => new Promise(setImmediate);

function fixture({ width = 1600, mounted = true, preopen = false, brain = false } = {}) {
  const counts = { moves: 0, focus: 0, settingsFocus: 0, layouts: 0, writes: 0, brainFocus: 0 };
  const listeners = {}, windowListeners = {};
  function node() {
    const attrs = new Map(), classes = new Set();
    return {
      hidden: false, dataset: {}, value: '', style: { setProperty() {} },
      classList: { add: x => classes.add(x), remove: x => classes.delete(x), contains: x => classes.has(x) },
      setAttribute: (k, v) => attrs.set(k, v), getAttribute: k => attrs.get(k),
      hasAttribute: k => attrs.has(k), removeAttribute: k => attrs.delete(k),
      addEventListener(k, f) { (this.listeners ||= {})[k] = f; },
      contains(n) { return n === this || n?.parentElement === this; },
      moveBefore(n) { n.parentElement = this; counts.moves++; },
      focus() { counts.focus++; }
    };
  }
  const body = node(), slot = node(), dialog = node(), popup = node();
  slot.hidden = true; popup.parentElement = body;
  dialog.contains = n => n === dialog || n === slot || n?.settings || slot.contains(n);
  dialog.querySelector = () => ({ focus: () => counts.settingsFocus++ });
  let resolveBrain;
  const response = new Promise(r => { resolveBrain = r; });
  const doc = { body, documentElement: { getAttribute: () => '' },
    addEventListener(k, f) { listeners[k] = f; }, dispatchEvent() {} };
  const S = { mounted, popup, openState: preopen, pinned: false,
    snapshot: { messages: [], tier1Summary: [] }, opts: {}, brainMode: brain,
    brainInfo: brain ? { replyId: 'brain' } : null,
    brainCloseArmTimer: null, brainInterruptTimer: null, brainStateVersion: 0, brainGeneration: 0 };
  for (const key of ['brainInterruptBtn', 'brainStopBtn', 'brainCloseBtn', 'brainActionErrorEl',
    'brainProcBadge', 'brainProcLabel', 'popoutBtn', 'brainRetryBtn', 'pinBtn',
    'settingsBtn', 'closeBtn']) S[key] = node();
  if (brain) S.brainFrame = { contentWindow: { postMessage(m) { if (m.wsShell === 'companion-focus') counts.brainFocus++; } } };
  const win = { innerWidth: width, location: { origin: 'http://fixture' },
    addEventListener(k, f) { windowListeners[k] = f; } };
  require("./appearance-bootstrap.cjs")(win);
  vm.runInNewContext(source, { window: win, AbortController, CustomEvent: class {}, setTimeout, clearTimeout });
  const F = win.WsCompanionMessengerControl.install({ S, t: (_, s) => s,
    statusForSnapshot: () => ({}), docRef: () => doc, fetchImpl: () => () => response,
    render() {}, reposition() { counts.layouts++; },
    buildDom() {}, isBrainActive: () => S.brainMode, dispose() {} });
  return { S, F, win, doc, dialog, slot, popup, counts, listeners, windowListeners,
    resolveBrain: () => resolveBrain({ status: 404, ok: false }), node };
}

test('wide auto-open is transient, moves the same node, and never requests focus after handshake', async () => {
  const h = fixture();
  h.F.beginSettings(h.dialog, h.slot);
  assert.equal(h.popup.parentElement, h.slot); assert.equal(h.S.openState, true);
  assert.equal(h.counts.focus, 0); assert.equal(h.counts.moves, 1);
  for (let i = 0; i < 20; i++) h.F.syncSettings();
  assert.equal(h.counts.moves, 1, 'unchanged settings/config updates do not move DOM');
  h.resolveBrain(); await tick(); assert.equal(h.counts.focus, 0);
  h.F.endSettings();
  assert.equal(h.popup.parentElement, h.doc.body); assert.equal(h.S.openState, false);
  assert.equal(h.counts.moves, 2); assert.equal(h.slot.hidden, true);
});

test('narrow, off and unsupported state-preserving move keep Settings single card', () => {
  for (const opts of [{ width: 1279 }, { mounted: false }, {}]) {
    const h = fixture(opts);
    if (!Object.keys(opts).length) h.slot.moveBefore = undefined;
    h.F.beginSettings(h.dialog, h.slot);
    assert.equal(h.popup.parentElement, h.doc.body); assert.equal(h.S.openState, false);
    assert.equal(h.counts.moves, 0); assert.equal(h.F.settingsShortcut(), false);
    h.F.endSettings();
  }
});

test('1280 is inclusive; resize closes unused auto-open then redocks without churn', () => {
  const h = fixture({ width: 1280 });
  h.F.beginSettings(h.dialog, h.slot); assert.equal(h.popup.parentElement, h.slot);
  h.win.innerWidth = 1279; h.F.syncSettings();
  assert.equal(h.popup.parentElement, h.doc.body); assert.equal(h.S.openState, false);
  h.win.innerWidth = 1280; h.F.syncSettings();
  assert.equal(h.popup.parentElement, h.slot); assert.equal(h.S.openState, true);
  assert.equal(h.counts.moves, 3);
});

test('pre-opened and pinned chat restore their open state outside the modal', () => {
  for (const kind of ['preopen', 'pinned', 'shortcut']) {
    const h = fixture({ brain: true, preopen: kind === 'preopen' });
    h.F.beginSettings(h.dialog, h.slot);
    if (kind === 'pinned') h.S.pinned = true;
    if (kind === 'shortcut') { assert.equal(h.F.settingsShortcut(), true); assert.equal(h.counts.brainFocus, 1); }
    h.win.innerWidth = 1279; h.F.syncSettings();
    assert.equal(h.S.openState, true, kind);
    h.F.endSettings(); assert.equal(h.S.openState, true, kind);
    assert.equal(h.popup.parentElement, h.doc.body);
  }
});

test('manual dismissal collapses/suppresses until explicit wide shortcut or next Settings session', () => {
  const h = fixture({ brain: true });
  h.F.beginSettings(h.dialog, h.slot); h.F.close();
  assert.equal(h.slot.hidden, true); assert.equal(h.S.openState, false);
  assert.equal(h.counts.settingsFocus, 1);
  h.win.innerWidth = 1279; h.F.syncSettings(); h.win.innerWidth = 1600; h.F.syncSettings();
  assert.equal(h.S.openState, false); assert.equal(h.popup.parentElement, h.doc.body);
  assert.equal(h.F.settingsShortcut(), true);
  assert.equal(h.popup.parentElement, h.slot); assert.equal(h.S.openState, true);
  assert.equal(h.counts.brainFocus, 1);
  h.F.close(); h.F.endSettings();
  h.F.beginSettings(h.dialog, h.slot); assert.equal(h.S.openState, true);
});

test('mount/unmount while Settings is open clears old dock and docks new popup', () => {
  const h = fixture({ mounted: false });
  h.F.beginSettings(h.dialog, h.slot); assert.equal(h.counts.moves, 0);
  h.S.mounted = true; h.F.syncSettings(); assert.equal(h.popup.parentElement, h.slot);
  h.F.releaseSettingsPopup(); h.S.mounted = false; h.S.openState = false;
  assert.equal(h.popup.parentElement, h.doc.body); assert.equal(h.slot.hidden, true);
  h.S.popup = h.node(); h.S.popup.parentElement = h.doc.body;
  h.S.mounted = true; h.F.syncSettings(); assert.equal(h.S.popup.parentElement, h.slot);
  h.F.endSettings(); assert.equal(h.S.openState, false);
});

test('docked pointer exemption, Escape scoping, and user-send retention use installed listeners', () => {
  const h = fixture({ mounted: false, brain: true });
  h.F.mount(); h.F.beginSettings(h.dialog, h.slot);
  h.listeners.pointerdown({ target: { settings: true } }); assert.equal(h.S.openState, true);
  let prevented = 0;
  h.listeners.keydown({ key: 'Escape', target: { settings: true }, preventDefault() { prevented++; } });
  assert.equal(prevented, 0); assert.equal(h.S.openState, true);
  h.windowListeners.message({ origin: 'http://fixture', source: h.S.brainFrame.contentWindow,
    data: { wsCompanionCompact: 'user-send' } });
  h.F.endSettings(); assert.equal(h.S.openState, true); assert.equal(h.popup.parentElement, h.doc.body);
});

test('docked compact shortcut focuses without closing; compact Escape dismisses chat only', () => {
  const h = fixture({ mounted: false, brain: true });
  h.F.mount(); h.F.beginSettings(h.dialog, h.slot);
  const source = h.S.brainFrame.contentWindow;
  h.windowListeners.message({ origin: 'http://fixture', source, data: { wsShell: 'key', key: 'companion' } });
  assert.equal(h.S.openState, true); assert.equal(h.counts.brainFocus, 1);
  h.windowListeners.message({ origin: 'http://fixture', source, data: { wsShell: 'key', key: 'esc' } });
  assert.equal(h.S.openState, false); assert.equal(h.slot.hidden, true);
});

test('pre-opened retention survives host replacement while Settings stays open', () => {
  const h = fixture({ preopen: true });
  h.F.beginSettings(h.dialog, h.slot);
  h.F.releaseSettingsPopup();
  h.S.popup = h.node(); h.S.popup.parentElement = h.doc.body; h.S.openState = false;
  h.F.syncSettings(); h.F.endSettings();
  assert.equal(h.S.openState, true);
  assert.equal(h.S.popup.parentElement, h.doc.body);
});

test('floating pinned keyboard focus works after narrow and wide Settings closes', () => {
  for (const width of [1279, 1600]) {
    const h = fixture({ preopen: true, width, brain: true });
    h.S.pinned = true; h.F.beginSettings(h.dialog, h.slot); h.F.endSettings();
    h.F.keyboardToggle();
    assert.equal(h.counts.brainFocus, 1);
  }
});
test('resize returns focus to Settings and later Settings presses cancel pending chat focus', () => {
  const h = fixture({ mounted: false });
  h.F.mount(); h.F.beginSettings(h.dialog, h.slot); h.F.settingsShortcut();
  h.doc.activeElement = h.popup;
  h.win.innerWidth = 1279; h.F.syncSettings();
  assert.equal(h.counts.settingsFocus, 1); assert.equal(h.S.openState, true);
  h.win.innerWidth = 1600; h.F.syncSettings(); h.F.settingsShortcut();
  assert.equal(h.S.focusRequested, true);
  h.listeners.pointerdown({ target: { settings: true } });
  assert.equal(h.S.focusRequested, false);
});

test('programmatic opens cannot bypass modal dismissal or open an inert narrow popup', () => {
  for (const width of [1279, 1600]) {
    const h = fixture({ width });
    h.F.beginSettings(h.dialog, h.slot);
    if (width >= 1280) h.F.close();
    assert.equal(h.F.open(), false);
    assert.equal(h.S.openState, false);
    h.F.endSettings();
    assert.equal(h.F.open(), true);
  }
});

test('outer Brain iframe focus is a one-shot Settings request; background loads keep normal focus', () => {
  let outer = 0, posts = 0;
  const S = { mounted: true, openState: true, brainMode: true,
    brainFrame: { focus() { outer++; } } };
  const start = source.indexOf('    function focusComposer()');
  const end = source.indexOf('    function keyboardToggle()', start);
  const ctx = vm.createContext({ S, postToBrainFrame() { posts++; } });
  vm.runInContext(source.slice(start, end), ctx);
  ctx.focusComposer(); assert.equal(outer, 0);
  S.settingsFocusPending = true;
  ctx.focusComposer(); assert.equal(outer, 1);
  ctx.focusComposer(); assert.equal(outer, 1);
  assert.equal(posts, 3);
});
