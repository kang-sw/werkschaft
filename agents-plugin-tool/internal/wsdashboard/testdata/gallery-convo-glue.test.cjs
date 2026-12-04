// The live dashboard's glue to the conversation gallery
// (dashboard-convo-glue.js, dcSelectPanelInFrame in dashboard-daemon-bridge.js):
// the former column-tab hooks map onto WsCards.convo, the main dot is the
// conversation's unread dot, and a hidden Page 0 reads as not shown.
const test = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

const glue = readAssetSource('wsdashboard', 'dashboard-convo-glue.js');
const bridge = readAssetSource('wsdashboard', 'dashboard-daemon-bridge.js');
// Values built inside the VM carry its realm's prototypes.
const plain = v => JSON.parse(JSON.stringify(v));
const select = bridge.match(/  function dcSelectPanelInFrame\(panel\) \{[\s\S]*?\n  \}\n/)[0];

function node(id) {
  const n = {
    id, attrs: {}, listeners: {}, classes: new Set(), kids: {}, hidden: false,
    setAttribute(k, v) { this.attrs[k] = String(v); },
    getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; },
    hasAttribute(k) { return k in this.attrs; },
    removeAttribute(k) { delete this.attrs[k]; },
    toggleAttribute(k, on) { if (on) this.attrs[k] = ''; else delete this.attrs[k]; },
    addEventListener(k, fn) { (this.listeners[k] ||= []).push(fn); },
    querySelector(sel) { return this.kids[sel] || null; },
  };
  n.classList = { toggle: (c, on) => { if (on) n.classes.add(c); else n.classes.delete(c); }, contains: c => n.classes.has(c) };
  return n;
}

// page builds a live page (gallery = true) or one without #conv-gal (a
// Worktree or saved page); convo = false leaves WsCards.convo absent.
function page({ gallery = true, convo = true } = {}) {
  const calls = [], observers = [];
  const ids = { grid: node('grid'), 'convo-shell': node('convo-shell') };
  if (gallery) Object.assign(ids, { 'conv-gal': node('conv-gal'), 'conv-strip': node('conv-strip'), 'conv-right-group': node('conv-right-group') });
  const main = node('main'), board = node('board'), mainDot = node('tdot'), boardDot = node('tdot');
  main.kids['.tdot'] = mainDot; board.kids['.tdot'] = boardDot;
  const root = node('html');
  const sel = gallery ? {
    '#conv-sys-group [data-tab-id="main"]': main, '#conv-right-group [data-cv-right="board"]': board,
    '#conv-sys-group [data-tab-id="main"] .tdot': mainDot,
  } : {};
  const ctx = {
    calls, observers, main, board, mainDot, boardDot, root, ids,
    $: id => ids[id] || null, q: () => [],
    doc: { documentElement: root, querySelector: s => sel[s] || null },
    revealPanes() { calls.push(['reveal']); }, modelHistorySync() {},
    runGlobalShortcut(k) { calls.push(['global', k]); return true; },
    MutationObserver: class { constructor(fn) { this.fn = fn; observers.push(this); } observe(t, o) { this.target = t; this.opts = o; } },
  };
  ctx.grid = ids.grid;
  ctx.window = {
    matchMedia: () => ({ matches: true }), addEventListener() {},
    MutationObserver: ctx.MutationObserver,
    WsCards: convo ? { convo: {
      activate(id) { calls.push(['activate', id]); return true; },
      focusKind(kind, open) { calls.push(['focusKind', kind, open]); return Promise.resolve('t1'); },
    } } : {},
  };
  vm.createContext(ctx);
  vm.runInContext(glue + '\n' + select + '\nfunction setTab(t) { calls.push(["tab", t]); }', ctx);
  return ctx;
}

test('setCtab maps the former column tabs onto the gallery runtime', () => {
  const p = page();
  p.setCtab('files');
  p.setCtab('term');
  p.setCtab('convo');
  assert.deepEqual(plain(p.calls), [
    ['focusKind', 'explorer', true], ['reveal'],
    ['focusKind', 'terminal', true], ['reveal'],
    ['activate', 'main'], ['reveal'],
  ]);
});

test('without the gallery runtime setCtab shows Page 0; a page without #conv-gal reaches nothing', () => {
  const p = page({ convo: false });
  p.ids['conv-gal'].setAttribute('data-cv-active', 't1');
  p.ids['convo-shell'].setAttribute('data-cv-off', '');
  p.setCtab('files');
  assert.equal(p.ids['conv-gal'].getAttribute('data-cv-active'), 'main');
  assert.equal(p.ids['convo-shell'].hasAttribute('data-cv-off'), false);
  const wt = page({ gallery: false });
  assert.equal(wt.cvApi(), null, 'a Worktree or saved page never reaches WsCards.convo');
  wt.setCtab('term');
  assert.deepEqual(plain(wt.calls), [['reveal']]);
});

test('the main dot is the conversation unread dot; the board dot the board tab', () => {
  const p = page();
  assert.equal(p.ctabDot(), p.mainDot);
  assert.equal(p.tabDot('convo'), p.mainDot);
  assert.equal(p.tabDot('board'), p.boardDot);
  assert.equal(page({ gallery: false }).ctabDot(), null);
});

test('cvOff: a hidden Page 0 is not shown, except under Brain compact', () => {
  const p = page();
  assert.equal(p.cvOff('convo'), false);
  p.ids['convo-shell'].setAttribute('data-cv-off', '');
  assert.equal(p.cvOff('convo'), true);
  assert.equal(p.cvOff('bcol'), false, 'only the conversation pane sits on Page 0');
  p.root.setAttribute('data-compact', '1');
  assert.equal(p.cvOff('convo'), false);
});

test('a page switch (data-cv-active) re-reads the panes and the dots', () => {
  const p = page();
  const mo = p.observers.find(o => o.target === p.ids['conv-gal']);
  assert.ok(mo, '#conv-gal is observed');
  assert.deepEqual(plain(mo.opts.attributeFilter), ['data-cv-active']);
  assert.equal(mo.opts.attributeOldValue, true);
  p.ids['conv-gal'].setAttribute('data-cv-active', 't1');
  p.calls.length = 0;
  mo.fn([{ oldValue: 'main' }]);
  assert.deepEqual(plain(p.calls), [['reveal']]);
  assert.equal(p.main.classes.has('active'), false, 'the main dot is not selected while a user tab shows');
  p.calls.length = 0;
  mo.fn([{ oldValue: 't1' }]);
  assert.deepEqual(plain(p.calls), [], 'an unchanged page is not a switch');
});

test('cvShowTab switches the side only in one column; the dots repaint the runtime strip', () => {
  const p = page();
  let mirrored = 0;
  p.window.WsCards.convo.mirror = () => { mirrored++; };
  p.grid.setAttribute('data-tab', 'board');
  p.cvShowTab('convo');
  assert.deepEqual(plain(p.calls), [], 'two columns show both sides');
  p.grid.setAttribute('data-cv-unified', '');
  p.cvShowTab('board');
  assert.deepEqual(plain(p.calls), [], 'the side already shown is left alone');
  p.cvShowTab('convo');
  assert.deepEqual(plain(p.calls), [['tab', 'convo']]);
  p.cvSyncDots();
  assert.equal(mirrored, 1, 'the runtime repaints its dots and the rail mirror');
  assert.equal(p.board.classes.has('active'), true, 'the board dot reads as selected on the board side');
});

test('dcSelectPanelInFrame: files and terminals focus gallery cards; Worktree files keep the global shortcut', () => {
  const p = page();
  assert.equal(p.dcSelectPanelInFrame('files'), true);
  assert.equal(p.dcSelectPanelInFrame('term'), true);
  assert.equal(p.dcSelectPanelInFrame('convo'), true);
  assert.deepEqual(plain(p.calls), [
    ['tab', 'convo'], ['focusKind', 'explorer', true],
    ['tab', 'convo'], ['focusKind', 'terminal', true],
    ['tab', 'convo'], ['activate', 'main'], ['reveal'],
  ]);
  const wt = page({ gallery: false });
  assert.equal(wt.dcSelectPanelInFrame('files'), true);
  assert.equal(wt.dcSelectPanelInFrame('term'), false);
  assert.deepEqual(plain(wt.calls), [['global', 'files']]);
});
