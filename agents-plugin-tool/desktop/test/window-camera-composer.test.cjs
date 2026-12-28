'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { sessionComposer } = require('./acceptance/window-camera-composer.cjs');

const SECRET = 'do-not-report';

// A DOM double of the shell and its session frame, with the page rules the
// helper depends on: the board tab removes the conversation's layout in one
// column, another gallery page hides it, and the main tab control undoes both.
function page({ tab = 'convo', active = 'main', wide = false, zoom = 1 } = {}) {
  const log = [];
  const p = { log, wide, editorInert: false, overlay: null, popover: null, editorRect: { x: 40, y: 500, width: 624, height: 60 } };
  const element = (tagName, attrs = {}, extra = {}) => ({
    tagName, attrs, inert: false, textContent: SECRET, value: SECRET,
    getAttribute: key => attrs[key] ?? null,
    closest() { return this.inert ? this : null; },
    contains(other) { return other === this; },
    checkVisibility: () => true,
    getBoundingClientRect: () => ({ x: 0, y: 0, width: 0, height: 0 }),
    ...extra,
  });
  const grid = element('MAIN', { id: 'grid', 'data-tab': tab });
  const gallery = element('SECTION', { id: 'conv-gal', 'data-cv-active': active });
  const laidOut = () => p.wide || attrsTab() !== 'board';
  const attrsTab = () => grid.attrs['data-tab'];
  const capsule = element('SPAN', { class: 'wsc-capsule' });
  const editor = element('DIV', { class: 'wsc-editor' }, {
    contains: other => other === editor || other === capsule,
    closest: () => (p.editorInert || grid.inert ? grid : null),
    checkVisibility: options => laidOut() && !(options?.visibilityProperty && gallery.attrs['data-cv-active'] !== 'main'),
    getBoundingClientRect: () => (laidOut() ? p.editorRect : { x: 0, y: 0, width: 0, height: 0 }),
  });
  const field = element('TEXTAREA', { id: 'ctext', class: 'wsc-backing' }, { wsc: { editor }, checkVisibility: () => false });
  const main = element('BUTTON', { 'data-tab-id': 'main' }, {
    click() { log.push('main tab'); grid.attrs['data-tab'] = 'convo'; gallery.attrs['data-cv-active'] = 'main'; },
  });
  const nodes = { '#grid': grid, '#conv-gal': gallery, '#ctext': field, '#conv-sys-group [data-tab-id="main"]': main };
  const inside = (r, x, y) => x >= r.x && y >= r.y && x < r.x + r.width && y < r.y + r.height;
  const view = { innerWidth: 700, innerHeight: 600, wsPrepareSessionLeave() {},
    getComputedStyle: e => ({ display: e === field ? 'none' : 'block' }) };
  const doc = { readyState: 'complete', defaultView: view, hasFocus: () => p.focused,
    querySelector: selector => nodes[selector] || null,
    elementFromPoint: (x, y) => p.popover || (inside(p.editorRect, x, y) ? capsule : grid) };
  const frame = element('IFRAME', { class: 'sframe on' }, { contentDocument: doc, clientLeft: 2, clientTop: 3,
    offsetWidth: 704, offsetHeight: 606, getBoundingClientRect: () => ({ x: 10, y: 80, width: 704, height: 606 }) });
  const shell = { visibilityState: 'visible', hasFocus: () => p.focused,
    querySelector: selector => (selector === 'iframe.sframe.on' ? p.frame : null),
    elementFromPoint: (x, y) => p.overlay || (inside(p.frame.getBoundingClientRect(), x, y) ? p.frame : null) };
  const context = vm.createContext({ document: shell, innerWidth: 720, innerHeight: 720 });

  const contents = {
    focus() { log.push('contents focus'); p.focused = true; }, isFocused: () => p.focused, isLoading: () => false,
    getZoomFactor: () => zoom,
    getURL: () => 'http://127.0.0.1/' + SECRET,
    sendInputEvent(event) { log.push(event.type); p.inputs.push(event); if (event.type === 'mouseUp' && !p.loseClick) p.activated = true; },
  };
  const win = { webContents: contents, isDestroyed: () => false, isVisible: () => true, isMinimized: () => false, isFocused: () => p.raised };
  Object.assign(p, { grid, gallery, field, editor, main, nodes, view, doc, frame, win, inputs: [], gestures: [],
    focused: true, raised: true, activated: false, polls: 0, onPoll: () => {} });

  // until() without a clock: a fixed number of polls, with the page free to
  // change between them. Results cross a structured copy, as from a renderer.
  const LIMIT = 8;
  p.composer = sessionComposer({
    js: async (target, source, gesture = false) => {
      assert.equal(target, contents);
      p.gestures.push(gesture);
      return JSON.parse(JSON.stringify(vm.runInContext(source, context)));
    },
    until: async (name, predicate) => {
      for (let i = 0; i < LIMIT; i++) {
        p.onPoll(p.polls++);
        const value = await predicate();
        if (value) return value;
      }
      throw new Error('waiting for ' + name);
    },
    activated: async () => p.activated,
    raise(raised) { assert.equal(raised, win); log.push('raise'); p.raised = true; },
  });
  return p;
}
const diagnostics = error => JSON.parse(error.message.slice(error.message.indexOf('; composer=') + '; composer='.length));
const failure = promise => promise.then(() => assert.fail('expected a failure'), error => error);

test('a restored board tab is switched to the conversation by its own control, without a gesture', async () => {
  const p = page({ tab: 'board' });
  const point = await p.composer.ready(p.win, 'fresh');
  assert.deepEqual(p.log, ['main tab']);
  assert.equal(p.grid.attrs['data-tab'], 'convo');
  assert.deepEqual(point, { x: 10 + 2 + 40 + 312, y: 80 + 3 + 500 + 30 });
  assert(p.gestures.length > 0 && p.gestures.every(gesture => gesture === false));
  assert.equal(p.activated, false);
});

test('another gallery page hiding the conversation is switched too', async () => {
  const p = page({ active: 'user-page' });
  await p.composer.ready(p.win, 'fresh');
  assert.deepEqual(p.log, ['main tab']);
});

test('a visible composer is left alone, also beside the board in two columns', async () => {
  for (const options of [{}, { tab: 'board', wide: true }]) {
    const p = page(options), before = p.grid.attrs['data-tab'];
    assert(await p.composer.ready(p.win, 'fresh'));
    assert.deepEqual(p.log, []);
    assert.equal(p.grid.attrs['data-tab'], before);
  }
});

test('the tab is not touched until the frame, boot and draft recovery are done', async () => {
  const stages = {
    'no active frame': p => { const { frame } = p; p.frame = null; return () => { p.frame = frame; }; },
    'frame between documents': p => { p.frame.contentDocument = null; return () => { p.frame.contentDocument = p.doc; }; },
    'document still loading': p => { p.doc.readyState = 'loading'; return () => { p.doc.readyState = 'complete'; }; },
    'editor not mounted': p => { const { wsc } = p.field; delete p.field.wsc; return () => { p.field.wsc = wsc; }; },
    'drafts not started': p => { const f = p.view.wsPrepareSessionLeave; delete p.view.wsPrepareSessionLeave; return () => { p.view.wsPrepareSessionLeave = f; }; },
    'grid inert': p => { p.grid.inert = true; return () => { p.grid.inert = false; }; },
    'frame inert': p => { p.frame.inert = true; return () => { p.frame.inert = false; }; },
    'editor inert': p => { p.editorInert = true; return () => { p.editorInert = false; }; },
  };
  for (const [name, hold] of Object.entries(stages)) {
    const p = page({ tab: 'board' }), release = hold(p);
    p.onPoll = poll => {
      if (poll !== 3) return;
      assert.deepEqual(p.log, [], name + ': untouched while unready');
      release();
    };
    assert(await p.composer.ready(p.win, name), name);
    assert.deepEqual(p.log, ['main tab'], name);
  }
});

test('an editor that is laid out late, or covered at first, is waited for', async () => {
  const covers = {
    layout: p => { const rect = p.editorRect; p.editorRect = { ...rect, width: 0, height: 0 }; return () => { p.editorRect = rect; }; },
    'shell overlay': p => { p.overlay = p.main; return () => { p.overlay = null; }; },
    'session popover': p => { p.popover = p.main; return () => { p.popover = null; }; },
    'outside the frame viewport': p => { const rect = p.editorRect; p.editorRect = { ...rect, y: 900 }; return () => { p.editorRect = rect; }; },
  };
  for (const [name, hold] of Object.entries(covers)) {
    const p = page(), release = hold(p);
    p.onPoll = poll => { if (poll === 3) release(); };
    assert(await p.composer.ready(p.win, name), name);
    assert.equal(p.polls, 4, name + ': waited for the editor');
    assert.deepEqual(p.log, [], name + ': the conversation tab was already showing');
  }
});

test('activation clicks once at the current point, in window pixels', async () => {
  const p = page({ zoom: 1.25 });
  await p.composer.ready(p.win, 'fresh');
  p.editorRect = { x: 40, y: 400, width: 200, height: 400 }; // moved since, and cut off at 600
  await p.composer.activate(p.win, 'close');
  const x = Math.round((10 + 2 + 140) * 1.25), y = Math.round((80 + 3 + 500) * 1.25);
  assert.deepEqual(p.inputs, [
    { type: 'mouseMove', x, y },
    { type: 'mouseDown', x, y, button: 'left', clickCount: 1 },
    { type: 'mouseUp', x, y, button: 'left', clickCount: 1 },
  ]);
});

test('a scaled session frame maps the point through its scale', async () => {
  const p = page();
  p.frame.getBoundingClientRect = () => ({ x: 10, y: 80, width: 352, height: 303 });
  assert.deepEqual(await p.composer.ready(p.win, 'scaled'), { x: 10 + (2 + 352) / 2, y: 80 + (3 + 530) / 2 });
});

test('activation shows the conversation again and takes focus before any input', async () => {
  const p = page();
  await p.composer.ready(p.win, 'fresh');
  p.grid.attrs['data-tab'] = 'board';
  p.raised = p.focused = false;
  await p.composer.activate(p.win, 'close');
  const first = p.log.indexOf('mouseMove');
  assert.deepEqual(p.log.slice(first), ['mouseMove', 'mouseDown', 'mouseUp']);
  assert.deepEqual(p.log.slice(0, first).sort(), ['contents focus', 'main tab', 'raise']);
});

test('an unreachable composer fails with bounded state and no content', async () => {
  const p = page({ tab: 'board' });
  p.main.click = () => {};
  p.win.isVisible = () => false;
  p.win.isMinimized = () => true;
  const error = await failure(p.composer.ready(p.win, 'fresh composer ready'));
  assert.match(error.message, /fresh composer ready/);
  const { native, renderer } = diagnostics(error);
  assert.deepEqual(native, { visible: false, minimized: true, focused: true, contentsFocused: true, loading: false, zoom: 1 });
  assert.equal(renderer.tab, 'board');
  assert.equal(renderer.mainPage, true);
  assert.equal(renderer.booted, true);
  assert.deepEqual(renderer.inert, { frame: false, grid: false, editor: false });
  assert.deepEqual(renderer.viewport, { shell: [720, 720], session: [700, 600] });
  assert.deepEqual(renderer.frame, [10, 80, 704, 606]);
  assert.deepEqual(renderer.field, { cls: 'wsc-backing', display: 'none', visible: false, rect: [0, 0, 0, 0] });
  assert.deepEqual(renderer.editor, { cls: 'wsc-editor', display: 'block', visible: false, rect: [0, 0, 0, 0] });
  assert(!error.message.includes(SECRET) && !error.message.includes('http'));
});

test('a covered composer names what covers it, and a missing frame still reports', async () => {
  const covered = page();
  covered.popover = covered.main;
  const hit = diagnostics(await failure(covered.composer.ready(covered.win, 'covered'))).renderer.hit;
  assert.deepEqual(hit, { shell: { tag: 'IFRAME', cls: 'sframe on' }, session: { tag: 'BUTTON', cls: '' } });
  const gone = page();
  gone.frame = null;
  const { renderer } = diagnostics(await failure(gone.composer.ready(gone.win, 'gone')));
  assert.equal(renderer.booted, false);
  assert.equal(renderer.frame, null);
  assert.equal(renderer.editor, null);
});

test('a click that never activates the frame is not repeated and is explained', async () => {
  const p = page();
  p.loseClick = true;
  const error = await failure(p.composer.activate(p.win, 'close'));
  assert.match(error.message, /close session frame activated/);
  assert.equal(p.inputs.filter(event => event.type === 'mouseDown').length, 1);
  assert.deepEqual(diagnostics(error).renderer.editor.rect, [40, 500, 624, 60]);
});

test('a window destroyed during the wait keeps the original failure', async () => {
  const p = page();
  p.onPoll = () => { p.win.isDestroyed = () => true; throw new Error('contents gone'); };
  const error = await failure(p.composer.ready(p.win, 'fresh'));
  assert.match(error.message, /^contents gone/);
  assert.deepEqual(diagnostics(error), { native: { destroyed: true }, renderer: null });
});
