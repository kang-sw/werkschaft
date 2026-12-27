'use strict';
// The daemon reload overlay: the main-process view (electron/reload-overlay.cjs),
// its sandboxed preload and its page (ui/reload-overlay.js) over a stubbed DOM.
const test = require('node:test');
const assert = require('node:assert/strict');
const { EventEmitter } = require('node:events');
const fs = require('node:fs');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const vm = require('node:vm');
const {
  OVERLAY_CHANNELS, OVERLAY_ACTIONS, OVERLAY_MODES, OVERLAY_PAGE, OVERLAY_PRELOAD, normalizeOverlayState, createReloadOverlay,
} = require('../electron/reload-overlay.cjs');
const { splashStrings } = require('../electron/i18n.cjs');
const { FakeIpcMain, FakeWebContents, FakeWindow, senderEvent, loadPreload, tick } = require('./e1-fakes.cjs');

const { INIT, STATE, ACTION } = OVERLAY_CHANNELS;
const full = (mode, extra = {}) => ({
  mode, stage: null, seq: null, total: null, reason: null, canConnectView: true, canReloadNow: true, ...extra,
});

// ---- main-process view ------------------------------------------------------

function setup(overrides = {}) {
  const views = [], actions = [], visibility = [], logs = [];
  const env = { inset: 0, failBuild: false };
  class View {
    constructor(options) {
      if (env.failBuild) throw new Error('no view');
      this.options = options;
      this.colors = [];
      const contents = this.webContents = new FakeWebContents('about:blank');
      contents.closes = 0;
      contents.loadFile = async file => { contents.loaded = file; };
      contents.close = () => { contents.closes++; contents.destroyed = true; };
      contents.setWindowOpenHandler = fn => { contents.openHandler = fn; };
      views.push(this);
    }
    setBounds(bounds) { this.bounds = bounds; }
    setBackgroundColor(color) { this.colors.push(color); }
  }
  const window = new FakeWindow();
  const ipcMain = new FakeIpcMain();
  const overlay = createReloadOverlay({
    window, WebContentsView: View, ipcMain, getTopInset: () => env.inset, log: line => logs.push(line),
    onAction: action => { actions.push(action); }, onVisibilityChange: visible => visibility.push(visible), ...overrides,
  });
  const contents = () => overlay.view().webContents;
  return { env, views, window, ipcMain, overlay, actions, visibility, logs, contents, init: event => ipcMain.sendSync(INIT, event) };
}

test('the overlay needs its window, view class and ipcMain', () => {
  for (const missing of ['window', 'WebContentsView', 'ipcMain']) assert.throws(() => setup({ [missing]: null }), TypeError, missing);
});

test('the overlay view exists only while it is shown', () => {
  const s = setup();
  assert.equal(s.views.length, 0, 'nothing is created up front');
  assert.deepEqual([s.overlay.isVisible(), s.overlay.view(), s.overlay.hide(), s.overlay.raise()], [false, null, false, false]);
  assert.equal(s.overlay.show({ mode: 'reloading' }), true);
  const [view] = s.views, wc = view.webContents;
  assert.deepEqual(s.window.children, [view]);
  assert.deepEqual(view.colors, ['#00000000'], 'the dashboard shows through');
  assert.equal(wc.loaded, OVERLAY_PAGE);
  const prefs = view.options.webPreferences;
  assert.equal(prefs.preload, OVERLAY_PRELOAD);
  assert.deepEqual([prefs.sandbox, prefs.contextIsolation, prefs.nodeIntegration, prefs.devTools], [true, true, false, false]);
  assert.deepEqual(wc.openHandler(), { action: 'deny' });
  s.overlay.show({ mode: 'draining' });
  assert.equal(s.views.length, 1, 'a second show reuses the view');
  assert.deepEqual(s.visibility, [true], 'only changes are reported');
  assert.equal(s.overlay.hide(), true);
  assert.deepEqual([s.window.children, wc.closes, s.overlay.view()], [[], 1, null]);
  s.overlay.hide();
  assert.deepEqual(s.visibility, [true, false]);
  s.overlay.show({ mode: 'reloading' });
  assert.equal(s.views.length, 2, 'a later show starts from a fresh page');
  s.contents().destroyed = true;
  s.overlay.show({ mode: 'reloading' });
  assert.equal(s.views.length, 3, 'a dead page is replaced');
  assert.deepEqual(s.window.children, [s.views[2]]);
});

test('a view that cannot be built reports failure and stays hidden', () => {
  const s = setup();
  s.env.failBuild = true;
  assert.equal(s.overlay.show({ mode: 'reloading' }), false);
  assert.deepEqual([s.overlay.isVisible(), s.visibility], [false, []]);
  assert.match(s.logs.join('\n'), /Could not create reload overlay: no view/);
  s.env.failBuild = false;
  s.window.destroyed = true;
  assert.equal(s.overlay.show({ mode: 'reloading' }), false);
});

test('raise puts the overlay above views added after it', () => {
  const s = setup();
  s.overlay.show({ mode: 'reloading' });
  const view = s.overlay.view(), card = { card: true };
  s.window.contentView.addChildView(card);
  assert.deepEqual(s.window.children, [view, card]);
  assert.equal(s.overlay.raise(), true);
  assert.deepEqual(s.window.children, [card, view]);
  assert.equal(s.views.length, 1);
});

test('the overlay leaves the title row free and follows the window', () => {
  const s = setup();
  s.env.inset = 36;
  s.overlay.show({ mode: 'reloading' });
  const view = s.overlay.view();
  assert.deepEqual(view.bounds, { x: 0, y: 36, width: 1200, height: 764 });
  let width = 1000;
  for (const event of ['resize', 'maximize', 'unmaximize', 'enter-full-screen', 'leave-full-screen']) {
    s.env.inset = event === 'enter-full-screen' ? 0 : 54;
    s.window.bounds = { x: 0, y: 0, width: ++width, height: 700 };
    s.window.emit(event);
    assert.deepEqual(view.bounds, { x: 0, y: s.env.inset, width, height: 700 - s.env.inset }, event);
  }
  s.env.inset = 34;
  s.overlay.layout();
  assert.equal(view.bounds.y, 34, 'the title row changed height');
  for (const bad of [NaN, -5, undefined, '36']) {
    s.env.inset = bad;
    s.overlay.layout();
    assert.equal(view.bounds.y, 0, String(bad));
  }
  s.window.bounds.height = 10;
  s.env.inset = 36;
  s.overlay.layout();
  assert.equal(view.bounds.height, 0);
  s.overlay.hide();
  s.window.emit('resize');
  assert.equal(view.bounds.height, 0, 'a hidden overlay is not laid out');
});

test('states are normalized, pushed while shown and pushed again after the page loads', () => {
  assert.deepEqual(normalizeOverlayState(null), full('reloading'));
  for (const mode of OVERLAY_MODES) assert.deepEqual(normalizeOverlayState({ mode }), full(mode));
  assert.deepEqual(normalizeOverlayState({
    mode: 'x', stage: ' lock ', seq: 1.5, total: -1, reason: 'r'.repeat(300), canConnectView: false, canReloadNow: false,
  }), full('reloading', { stage: 'lock', reason: 'r'.repeat(240), canConnectView: false, canReloadNow: false }));
  const s = setup();
  assert.equal(s.overlay.update({ mode: 'draining' }), false);
  assert.equal(s.overlay.state().mode, 'draining');
  s.overlay.show({ mode: 'reloading', stage: 'agents', seq: 4, total: 7 });
  assert.equal(s.overlay.update({ mode: 'failed', reason: 'timeout' }), true);
  const failed = full('failed', { reason: 'timeout' });
  s.contents().emit('did-finish-load');
  assert.deepEqual(s.contents().sentOn(STATE), [full('reloading', { stage: 'agents', seq: 4, total: 7 }), failed, failed]);
});

test('init and actions are answered to the overlay page only', async () => {
  let locale = 'ko-KR';
  const s = setup({ locale: () => locale });
  s.overlay.show({ mode: 'failed' });
  const wc = s.contents();
  assert.deepEqual(s.init(senderEvent(wc)), { locale: 'ko', strings: splashStrings('ko'), state: full('failed') });
  locale = 'en-US';
  assert.equal(s.init(senderEvent(wc)).locale, 'en', 'the locale is read when asked');
  for (const action of OVERLAY_ACTIONS) s.ipcMain.deliver(ACTION, senderEvent(wc), action);
  assert.deepEqual(s.actions, ['retry', 'connect-view', 'reload-now']);
  const foreign = [
    senderEvent(new FakeWebContents(pathToFileURL(OVERLAY_PAGE).href)), // another page
    senderEvent(s.window.webContents), // the dashboard
    senderEvent(wc, { url: 'about:srcdoc' }), // a frame inside the overlay
  ];
  const refused = () => {
    for (const event of foreign) {
      assert.equal(s.init(event), null);
      for (const action of OVERLAY_ACTIONS) s.ipcMain.deliver(ACTION, event, action);
    }
    assert.equal(s.actions.length, 3);
  };
  refused();
  for (const action of ['quit', 'Retry', '', null, undefined, ['retry'], { action: 'retry' }]) s.ipcMain.deliver(ACTION, senderEvent(wc), action);
  assert.equal(s.actions.length, 3, 'an unknown action does nothing');
  s.overlay.hide();
  foreign.push(senderEvent(wc));
  refused();
  await tick();
});

test('a failing action handler is logged, sync or async', async () => {
  for (const onAction of [() => { throw new Error('broken'); }, async () => { throw new Error('broken'); }]) {
    const s = setup({ onAction });
    s.overlay.show({ mode: 'failed' });
    s.ipcMain.deliver(ACTION, senderEvent(s.contents()), 'retry');
    await tick();
    assert.match(s.logs.join('\n'), /action retry failed: broken/);
  }
});

test('the overlay page cannot navigate away', () => {
  const s = setup();
  s.overlay.show({ mode: 'reloading' });
  const prevented = (name, url) => {
    let count = 0;
    s.contents().emit(name, { url, preventDefault() { count++; } }, url);
    return count === 1;
  };
  assert.equal(prevented('will-navigate', 'https://example.com/'), true);
  assert.equal(prevented('will-navigate', pathToFileURL(OVERLAY_PAGE).href), false);
  assert.equal(prevented('will-redirect', pathToFileURL(OVERLAY_PAGE).href), true);
});

test('dispose hides the overlay and removes every listener', () => {
  const s = setup();
  const counts = () => [INIT, ACTION].map(name => s.ipcMain.listenerCount(name))
    .concat(['resize', 'maximize', 'unmaximize', 'enter-full-screen', 'leave-full-screen'].map(name => s.window.listenerCount(name)));
  assert.deepEqual(counts(), [1, 1, 1, 1, 1, 1, 1]);
  s.overlay.show({ mode: 'reloading' });
  const wc = s.contents();
  s.overlay.dispose();
  s.overlay.dispose();
  assert.deepEqual(counts(), [0, 0, 0, 0, 0, 0, 0]);
  assert.deepEqual([wc.closes, s.window.children, s.visibility], [1, [], [true, false]]);
  assert.deepEqual([s.overlay.show({ mode: 'failed' }), s.overlay.update({ mode: 'failed' }), s.overlay.raise()], [false, false, false]);
  assert.equal(s.views.length, 1);
});

// ---- preload ----------------------------------------------------------------

function preload(init, { top = globalThis } = {}) {
  return loadPreload(OVERLAY_PRELOAD, {
    sendSync: channel => { assert.equal(channel, INIT); if (init instanceof Error) throw init; return init; },
    globals: { top, self: globalThis },
  });
}

// The page's activation is read at each call, after the preload has loaded.
function activation(t, isActive) {
  const saved = Object.getOwnPropertyDescriptor(globalThis, 'navigator');
  const navigator = { userActivation: { isActive } };
  Object.defineProperty(globalThis, 'navigator', { value: navigator, configurable: true, writable: true });
  t.after(() => {
    if (saved) Object.defineProperty(globalThis, 'navigator', saved); else delete globalThis.navigator;
  });
  return navigator.userActivation;
}

test('the preload repeats the main side\'s channels and actions', () => {
  const { exported } = preload(null);
  assert.deepEqual({ ...exported.CHANNELS }, { ...OVERLAY_CHANNELS });
  assert.deepEqual([...exported.ACTIONS], [...OVERLAY_ACTIONS]);
});

test('the preload exposes nothing in a subframe or when main refuses', () => {
  assert.deepEqual(preload({ locale: 'en', state: full('failed') }, { top: {} }).exposed, {});
  for (const refused of [null, undefined, 'yes', new Error('no handler')]) assert.deepEqual(preload(refused).exposed, {}, String(refused));
});

test('the preload sends known actions on a live activation only', t => {
  const user = activation(t, true);
  const p = preload({ locale: 'ko', strings: splashStrings('ko'), state: full('failed') });
  assert.deepEqual(Object.keys(p.exposed), ['werkschaftReloadOverlay']);
  const api = p.exposed.werkschaftReloadOverlay;
  assert.ok(Object.isFrozen(api));
  assert.equal(api.locale, 'ko');
  assert.deepEqual(api.strings, splashStrings('ko'));
  for (const action of OVERLAY_ACTIONS) api.action(action);
  assert.deepEqual(p.sent, OVERLAY_ACTIONS.map(action => [ACTION, action]));
  api.action('quit');
  user.isActive = false;
  api.action('retry');
  assert.equal(p.sent.length, 3);
});

test('the preload replays the latest state to a late listener', () => {
  const first = full('reloading'), second = full('draining'), third = full('failed');
  const p = preload({ state: first });
  const api = p.exposed.werkschaftReloadOverlay;
  assert.deepEqual([api.locale, api.strings, api.initialState], ['en', null, first]);
  p.push(STATE, second);
  const got = [], other = [];
  const stop = api.onState(state => got.push(state));
  assert.deepEqual(got, [second], 'the state sent before the page listened');
  api.onState(() => { throw new Error('page bug'); });
  api.onState(state => other.push(state));
  assert.equal(api.onState('not a function'), undefined);
  p.push(STATE, third);
  assert.deepEqual([got, other], [[second, third], [second, third]]);
  stop();
  p.push(STATE, first);
  assert.equal(got.length, 2);
  assert.deepEqual(api.initialState, first);
});

// ---- page -------------------------------------------------------------------

const ui = path.join(__dirname, '..', 'ui');
const pageHtml = fs.readFileSync(path.join(ui, 'reload-overlay.html'), 'utf8');
const pageJs = fs.readFileSync(path.join(ui, 'reload-overlay.js'), 'utf8');

function page({ locale, strings, state, api = true, active = true } = {}) {
  const el = {};
  for (const [tag, key] of pageHtml.matchAll(/<\w+ [^>]*data-k="([^"]+)"[^>]*>/g)) {
    const act = tag.match(/data-act="([^"]+)"/);
    el[key] = Object.assign(new EventEmitter(), {
      dataset: { k: key, ...(act ? { act: act[1] } : {}) }, hidden: / hidden[ >]/.test(tag), textContent: '', style: {},
      addEventListener(name, fn) { this.on(name, fn); },
    });
  }
  const sent = [];
  const document = {
    documentElement: { lang: 'en' },
    querySelectorAll: selector => (selector === '[data-k]' ? Object.values(el) : []),
  };
  const navigator = { userActivation: { isActive: active } };
  const context = { document, navigator };
  let push = null;
  if (api) context.werkschaftReloadOverlay = {
    locale, strings, initialState: state, action: act => sent.push(act), onState: callback => { push = callback; callback(state); },
  };
  context.window = context;
  vm.runInNewContext(pageJs, context, { filename: 'reload-overlay.js' });
  return { el, sent, document, navigator, render: next => (push || context.__werkschaftReloadOverlayState)(next) };
}

const COPY = {
  en: { step: 'Step 1 of 7', title: 'Reconnecting to background service', retry: 'Retry' },
  ko: { step: '7단계 중 1단계', title: '백그라운드 서비스에 다시 연결하는 중', retry: '다시 시도' },
};

function assertPage(p, locale) {
  const { overlay, stages, stageFallback } = splashStrings(locale), { el } = p;
  assert.equal(p.document.documentElement.lang, locale);
  assert.deepEqual([overlay.title, overlay.retry], [COPY[locale].title, COPY[locale].retry]);
  for (const key of ['retry', 'connectView', 'reloadNow']) assert.equal(el[key].textContent, overlay[key]);
  const heading = () => [el.badge, el.title, el.subtitle].map(node => node.textContent);

  // Determinate and indeterminate stages.
  const names = Object.keys(stages);
  assert.equal(names.length, 9);
  names.forEach((stage, i) => {
    const seq = i < 7 ? i + 1 : 0;
    p.render(full('reloading', { stage, seq, total: 7 }));
    assert.deepEqual(heading(), [overlay.badge, overlay.title, overlay.subtitle]);
    assert.equal(el.label.textContent, stages[stage], stage);
    assert.deepEqual([el.progress.hidden, el.step.hidden, el.fill.hidden, el.waiting.hidden, el.actions.hidden],
      [false, !seq, !seq, !!seq, true], stage);
    assert.equal(el.step.textContent, seq ? COPY[locale].step.replace('1', String(seq)) : '', stage);
    if (seq) assert.equal(el.fill.style.width, `${Math.round(seq / 7 * 100)}%`);
  });
  p.render(full('reloading', { stage: 'ready', seq: 9, total: 7 }));
  assert.equal(el.fill.style.width, '100%', 'never past the end');
  for (const stage of ['custom-stage', 'constructor']) {
    p.render(full('reloading', { stage }));
    assert.equal(el.label.textContent, stageFallback, stage);
  }
  p.render(full('reloading'));
  assert.equal(el.label.textContent, overlay.indeterminate, 'no stage is known yet');
  assert.equal(el.waiting.hidden, false);

  for (const mode of ['draining', 'indeterminate']) {
    p.render(full(mode, { stage: 'lock', seq: 1, total: 7 }));
    assert.deepEqual(heading(), [overlay.badge, overlay.title, overlay[mode]]);
    assert.equal(el.label.textContent, overlay[mode]);
    assert.deepEqual([el.actions.hidden, el.step.hidden, el.waiting.hidden], [true, true, false], mode);
  }

  p.render(full('failed'));
  assert.deepEqual(heading(), [overlay.badgeFailed, overlay.failedTitle, overlay.failedCopy]);
  assert.deepEqual([el.progress.hidden, el.actions.hidden, el.draft.hidden, el.reloadNow.hidden, el.connectView.hidden],
    [true, false, true, true, false]);

  p.render(full('draft-veto'));
  assert.deepEqual(heading(), [overlay.badgeDraft, overlay.draftVetoTitle, overlay.draftVetoCopy]);
  assert.deepEqual([el.progress.hidden, el.actions.hidden, el.draft.hidden, el.reloadNow.hidden, el.connectView.hidden],
    [true, false, false, false, false]);
}

test('the overlay page renders every mode and stage in en and ko', () => {
  for (const locale of ['en', 'ko']) {
    assertPage(page({ locale, strings: splashStrings(locale) }), locale);
    // The page's built-in copy must equal the catalog the shell sends.
    assertPage(page({ locale }), locale);
  }
  assertPage(page({ locale: 'ko-KR' }), 'ko');
  assertPage(page({ api: false }), 'en');
});

test('the overlay page paints the initial state before any push', () => {
  const p = page({ locale: 'en', state: full('failed') });
  assert.equal(p.el.title.textContent, splashStrings('en').overlay.failedTitle);
  assert.equal(p.el.actions.hidden, false);
  assert.equal(page({ locale: 'en', state: null }).el.label.textContent, splashStrings('en').overlay.indeterminate);
});

test('connect-view and reload-now can each be withheld', () => {
  const p = page({ locale: 'en' });
  p.render(full('draft-veto', { canReloadNow: false }));
  assert.deepEqual([p.el.reloadNow.hidden, p.el.connectView.hidden], [true, false]);
  p.render(full('draft-veto', { canConnectView: false }));
  assert.deepEqual([p.el.reloadNow.hidden, p.el.connectView.hidden], [false, true]);
  p.render(full('failed', { canConnectView: false }));
  assert.deepEqual([p.el.reloadNow.hidden, p.el.connectView.hidden], [true, true]);
});

test('page buttons act only while visible and on a live activation', () => {
  const p = page({ locale: 'en' });
  const buttons = ['retry', 'connectView', 'reloadNow'];
  const clickAll = () => { p.sent.length = 0; for (const key of buttons) p.el[key].emit('click'); return p.sent.slice(); };
  assert.deepEqual(clickAll(), [], 'reloading offers no action');
  p.render(full('failed'));
  assert.deepEqual(clickAll(), ['retry', 'connect-view']);
  p.render(full('draft-veto'));
  assert.deepEqual(clickAll(), ['retry', 'connect-view', 'reload-now']);
  p.navigator.userActivation.isActive = false;
  assert.deepEqual(clickAll(), []);
  const bare = page({ api: false });
  bare.render(full('failed'));
  assert.doesNotThrow(() => bare.el.retry.emit('click'));
});
