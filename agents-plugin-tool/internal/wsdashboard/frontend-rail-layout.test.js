const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const asset = name => (name === 'dashboard-rail.js' || name === 'dashboard-rail-popovers.js' || name === 'rail.js' || name === 'dashboard-board.js') ? require('./testdata/asset-source.cjs').readAssetSource('wsdashboard', name) : fs.readFileSync(path.join(__dirname, 'assets', name), 'utf8');
function fn(file, name) {
  const source = asset(file), start = source.indexOf('  function ' + name + '(');
  assert.ok(start >= 0, name);
  return source.slice(start, source.indexOf(String.fromCharCode(10) + '  }', start) + 5);
}
function world(extra = {}) {
  let seq = 0, dirty = true, forced = 0, turn = 0;
  const frames = new Map(), resets = [], ops = [];
  const read = name => { ops.push([turn, 'read', name]); if (dirty) { forced++; dirty = false; } };
  const write = name => { ops.push([turn, 'write', name]); dirty = true; };
  const c = { onSessionReset: f => resets.push(f), setTimeout: f => { throw Error('unexpected timer'); },
    requestAnimationFrame(f) { frames.set(++seq, f); return seq; }, cancelAnimationFrame: id => frames.delete(id), ...extra };
  c.window = c; vm.createContext(c);
  vm.runInContext(asset('../../wswhiteboard/assets/layout-phase.js'), c);
  return { c, ops, read, write, frames, resets,
    load(file, names) { names.forEach(n => vm.runInContext(fn(file, n), c)); },
    frame() { turn++; const fs = [...frames.values()]; frames.clear(); fs.forEach(f => f()); },
    get forced() { return forced; } };
}

for (const merge of [true, false, null, 'string']) test('rail swap captures only document and rail scroll: ' + merge, () => {
  const counts = { page: 0, rail: 0, panes: 0, restored: 0, marked: 0, companion: 0 };
  const page = { get scrollTop() { counts.page++; return 23; } };
  const el = { getAttribute: () => 'old', setAttribute() {}, set innerHTML(v) {}, replaceChildren() {} };
  const c = { doc: { scrollingElement: page, activeElement: null }, region: () => el,
    window: { WsCompanion: { railSwapped() { counts.companion++; }, railRowsChanged() { counts.companion++; } } },
    WsRail: { staleRail: () => false, mergeRows: () => merge, rowInputHTML: () => 'rows', hoverUpdates: () => null },
    railRendered: null, railHoverUpdates: null, railGate: null, railMinGen: 0,
    scrollState() { counts.panes++; throw Error('unrelated pane geometry'); },
    restoreScroll(s) { counts.restored++; assert.equal(s.length, 1); assert.equal(s[0][0], page); assert.equal(s[0][1], 23); },
    wsAdmissionCapture() {}, railScrollTop() { counts.rail++; return 81; }, railFocus: () => ({ rid: 'a', sel: '.rl' }),
    railScrollTo(top) { assert.equal(top, 81); }, railRefocus(f) { assert.equal(f.rid, 'a'); },
    railMarks() { counts.marked++; }, syncSpinnerPhases() {}, fmtTimes() {}, apScan() {}, restoreOpen() {}, sweepOutImgs() {},
    boardReturnTimer: 0, boardPending: {}, live: false, TAB: {}, TL_REGIONS: {} };
  vm.createContext(c); vm.runInContext(fn('dashboard-board.js', 'prepareSwap'), c);
  const input = { rows: { a: { node: {} } }, parsed: { nodeType: 1, childNodes: [] } };
  const apply = c.prepareSwap('rail', 'new', merge === 'string' ? 'rows' : input);
  assert.equal(counts.panes, 0); assert.equal(counts.page, 1); assert.equal(counts.rail, 1);
  apply();
  assert.equal(counts.restored, merge === null || merge === 'string' ? 1 : 0);
  assert.equal(counts.marked, merge === false ? 0 : 1);
  assert.equal(counts.companion, merge === false ? 0 : 1);
  if (merge === null) {
    assert.equal(input.parsed, null, "full installation consumes the parsed snapshot");
    assert.equal(input.rows.a.node, null, "full installation releases unused row scratch DOM");
  }
});

function focusWorld() {
  const w = world(), { c } = w, rows = new Map(), body = {};
  const rail = {};
  Object.assign(c, { doc: { body, activeElement: body }, region: () => rail,
    WsRail: { refind: (_r, key) => rows.get(key.val) }, railRefocusPending: null,
    railEl: { contains: () => true }, RAIL_FOCUS: ['.rl'] });
  w.load('dashboard-rail.js', ['railFocus', 'railRefocusClear', 'railRefocus']);
  const row = id => {
    const classes = new Set();
    const r = { classList: { add(k) { classes.add(k); w.write(k); }, remove(k) { if (classes.delete(k)) w.write(k); } } };
    const n = { isConnected: true, closest: () => r, getClientRects() { w.read(id); return n.hidden ? [] : [{}]; },
      focus(options) { assert.equal(options.preventScroll, true); c.doc.activeElement = n; w.write('focus ' + id); },
      matches: () => true };
    r.querySelector = () => n; rows.set(id, r); return { r, n, classes };
  };
  return Object.assign(w, { row });
}
test('rail hover control is exposed before shared reads and focused after all reads', () => {
  const w = focusWorld(), a = w.row('a');
  w.c.railRefocus({ rid: 'a', sel: '.rl' });
  w.c.wsReadPhase(() => w.read('peer'));
  assert.equal(w.ops.filter(x => x[1] === 'read').length, 0);
  assert.equal(a.classes.has('d-rfocus'), true);
  w.frame();
  assert.deepEqual(w.ops.filter(x => x[0] === 1).map(x => x[1]), ['read', 'read', 'write', 'write']);
  assert.equal(w.forced, 1); assert.equal(w.c.doc.activeElement, a.n);
  assert.equal(a.classes.has('d-rfocus'), false); assert.equal(w.frames.size, 0);
});
test('consecutive swaps carry focus while measuring only the final connected control', () => {
  const w = focusWorld(), a = w.row('a');
  w.c.railRefocus({ rid: 'a', sel: '.rl' });
  const descriptor = w.c.railFocus(); a.n.isConnected = false;
  const replacement = w.row('a');
  w.c.railRefocus(descriptor); w.frame();
  assert.equal(w.ops.filter(x => x[1] === 'read').length, 1);
  assert.equal(w.c.doc.activeElement, replacement.n); assert.equal(a.classes.size, 0);
});
for (const reason of ['focus', 'hidden', 'disconnected', 'reset']) test('pending refocus respects ' + reason, () => {
  const w = focusWorld(), a = w.row('a');
  w.c.railRefocus({ rid: 'a', sel: '.rl' });
  if (reason === 'focus') w.c.doc.activeElement = {};
  if (reason === 'hidden') a.n.hidden = true;
  if (reason === 'disconnected') a.n.isConnected = false;
  if (reason === 'reset') { w.c.railRefocusClear(); w.resets.forEach(f => f()); }
  w.frame();
  assert.notEqual(w.c.doc.activeElement, a.n); assert.equal(a.classes.size, 0);
});

function popWorld(kind = 'row', bottom = false) {
  const w = world(), { c } = w;
  const style = new Proxy({ maxHeight: '', top: '', left: '', width: '', overflowY: '' }, {
    set(o, k, v) { o[k] = v; w.write('style ' + k); return true; }
  });
  const attrs = { 'aria-expanded': 'true' }, rect = { top: bottom ? 877 : 200, bottom: bottom ? 901 : 224, left: 100, right: 140 };
  const button = { isConnected: true, getAttribute: k => attrs[k], setAttribute(k, v) { attrs[k] = v; w.write(k); },
    getClientRects() { w.read('visible'); return button.hidden ? [] : [{}]; },
    getBoundingClientRect() { w.read('anchor'); return rect; }, closest() { return button; } };
  const el = { style, get offsetWidth() { w.read('width'); return 240; },
    get offsetHeight() { w.read('height'); return Math.min(700, parseInt(style.maxHeight, 10) || 700); } };
  let draws = 0, closed = 0;
  const state = { P: { el, sync(b) { draws++; w.write('redraw'); return b; } }, kind, btn: button, placeClean: false, more: false };
  Object.assign(c, { rp: state, railPopBtn: () => button, railPopClose() { closed++; c.rp = { P: null }; },
    root: { get clientWidth() { w.read('vw'); return 1000; }, get clientHeight() { w.read('vh'); return 1000; } },
    botBarEl: { contains: () => bottom }, railEl: { getBoundingClientRect: () => ({ left: 0, right: 280, width: 280 }) },
    WsRail: { popPlace(a, width, height) { return { left: a.left, top: a.top - height - 6 }; } } });
  w.load('dashboard-rail-popovers.js', ['railPopBox', 'railPopPlace', 'railPopSync', 'railPopSyncApply']);
  return Object.defineProperties(Object.assign(w, { el, button, state }), { draws: { get: () => draws }, closed: { get: () => closed } });
}
test('rail marks coalesce popover redraws before a shared visibility and box read', () => {
  const w = popWorld();
  for (let i = 0; i < 20; i++) w.c.railPopSync(true);
  assert.equal(w.draws, 0); assert.equal(w.ops.length, 0);
  w.frame(); assert.equal(w.draws, 1); assert.equal(w.ops.filter(x => x[1] === 'read').length, 0);
  w.frame();
  const ops = w.ops.filter(x => x[0] === 2).map(x => x[1]);
  assert.equal(ops.lastIndexOf('read') < ops.indexOf('write'), true);
  assert.equal(w.forced, 1); assert.equal(w.frames.size, 0);
});
test('changed popup max height is applied before actual height is measured and position written', () => {
  const w = popWorld('usage', true); w.el.style.maxHeight = '120px';
  w.c.railPopSync(true); w.frame(); w.frame();
  assert.equal(w.ops.filter(x => x[2] === 'height').length, 0, 'old capped height is never sampled');
  assert.equal(w.el.style.maxHeight, '863px');
  w.frame();
  assert.equal(w.ops.filter(x => x[2] === 'height').length, 1);
  assert.equal(w.el.style.top, '171px', 'new 700px height fits above bottom anchor');
  assert.equal(w.forced, 2, 'one anchor/visibility pass plus one constrained box pass');
  assert.equal(w.frames.size, 0);
});
test('synchronous opener also measures after releasing the old cap', () => {
  const w = popWorld('usage'); w.el.style.maxHeight = '120px';
  w.c.railPopPlace();
  assert.equal(w.ops.filter(x => x[2] === 'height').length, 1);
  assert.equal(w.el.style.maxHeight, '764px');
  assert.equal(w.el.style.top, '-506px');
});
test('pending popup phases do not place a closed or replaced popup', () => {
  const w = popWorld(); w.c.railPopSync(true); w.frame();
  w.c.rp = { P: null }; w.frame();
  assert.equal(w.ops.filter(x => x[1] === 'read').length, 0);
});
test('hidden popup anchors close after the visibility read without dimension probes', () => {
  const w = popWorld(); w.button.hidden = true;
  w.c.railPopSync(true); w.frame(); w.frame();
  assert.equal(w.closed, 1); assert.equal(w.ops.filter(x => x[2] === 'width').length, 0);
});
function admissionWorld() {
  const w = world(), body = {}, calls = [], r = {}, details = { open: true };
  let top = 0;
  const list = { get scrollTop() { w.read('admission scroll'); return top; }, set scrollTop(v) { top = v; w.write('admission scroll'); } };
  const input = { focus(options) { calls.push(options); w.c.doc.activeElement = input; w.write('filter focus'); }, setSelectionRange(a, b) { calls.push([a,b]); } };
  r.querySelector = s => s === '.unreg-list' ? list : s === '.rws-unreg' ? details : input;
  Object.assign(w.c, { doc: { body, activeElement: body }, region: () => r, wsUnregScroll: 42, wsUnregFocus: [2,4], wsUnregRestore: null });
  w.load('dashboard-workspace-admission.js', ['wsAdmissionRestore']);
  return Object.assign(w, { r, list, input, calls });
}
test('admission scroll read joins peer geometry before scroll and filter focus writes', () => {
  const w = admissionWorld(); w.write('admission marks');
  w.c.wsAdmissionRestore(w.r, true); w.c.wsReadPhase(() => w.read('peer'));
  assert.equal(w.ops.filter(x => x[1] === 'read').length, 0);
  w.frame();
  assert.equal(w.forced, 1); assert.equal(w.c.doc.activeElement, w.input);
  assert.deepEqual(w.calls[1], [2,4]);
  assert.equal(w.ops.filter(x => x[0] === 1).map(x => x[1]).join(','), 'read,read,write,write');
});
test('admission restoration coalesces and respects intervening user scroll and focus', () => {
  const w = admissionWorld(); w.c.wsAdmissionRestore(w.r, true); w.c.wsAdmissionRestore(w.r, true);
  w.c.wsUnregScroll = 99; w.c.doc.activeElement = {};
  w.frame();
  assert.equal(w.ops.filter(x => x[1] === 'read').length, 1);
  assert.equal(w.ops.filter(x => x[1] === 'write').length, 0); assert.equal(w.calls.length, 0);
});

test('worktree exec rollup sums hidden rows and invalidates when only exec counts change', () => {
  let counts = [2, 3], renders = 0, descendants = "";
  const slot = {children: [], attrs: {}, getAttribute(k) { return this.attrs[k]; }, setAttribute(k,v) { this.attrs[k]=v; }, appendChild(n) {this.children.push(n);}, set textContent(v) { this.children=[]; renders++; }};
  slot.ownerDocument = { createElement() { return { appendChild() {} }; }, createTextNode(v) {return {textContent:v};} };
  const rows = counts.map((_, i) => ({getAttribute:()=>String(i), hasAttribute:()=>false, querySelector(sel) { if (sel === '.ebn') return { getAttribute: k => k === "data-bgexec" ? String(counts[i]) : (i === 0 ? descendants : "") }; return null; }}));
  const box = {children:[]};
  const wt = {classList:{toggle(){}}, querySelector(sel) {return sel.includes('rsessions') ? box : slot;} };
  const c = {window:{wsT:(k,n)=>k+':'+n,wsTn:(k,n)=>k+':'+n}, hasClass:()=>false, rowsIn:()=>rows};
  vm.createContext(c); vm.runInContext(fn('rail.js','wtRollup'),c);
  const rail = {querySelectorAll:sel=>sel==='.rwt.wtcol'?[wt]:[]};
  c.wtRollup(rail);
  assert.ok(slot.children.some(n=>n.className==='wt-rollup-ebn'));
  assert.match(slot.attrs['data-sig'], /\|5\|/);
  const first=renders; c.wtRollup(rail); assert.equal(renders,first);
  descendants="1"; c.wtRollup(rail);
  assert.match(slot.attrs['data-sig'], /\|2\|/, 'listed descendant is covered by its ancestor');
  descendants=""; counts=[0,0]; c.wtRollup(rail);
  assert.equal(renders,first+2);
  assert.ok(!slot.children.some(n=>n.className==='wt-rollup-ebn'));
});

test('worktree user-exec rollup sums hidden rows and invalidates sig independently', () => {
  let userCounts = [1, 4], renders = 0;
  const slot = {children: [], attrs: {}, getAttribute(k) { return this.attrs[k]; }, setAttribute(k,v) { this.attrs[k]=v; }, appendChild(n) {this.children.push(n);}, set textContent(v) { this.children=[]; renders++; }};
  slot.ownerDocument = { createElement() { return { appendChild() {} }; }, createTextNode(v) {return {textContent:v};} };
  const rows = userCounts.map((_, i) => ({getAttribute:()=>String(i), hasAttribute:()=>false, querySelector(sel) {
    if (sel === '.ubn' && userCounts[i] > 0) return { getAttribute: k => k === 'data-userexec' ? String(userCounts[i]) : '' };
    return null;
  }}));
  const box = {children:[]};
  const wt = {classList:{toggle(){}}, querySelector(sel) {return sel.includes('rsessions') ? box : slot;} };
  const c = {window:{wsT:(k,n)=>k+':'+n,wsTn:(k,n)=>k+':'+n}, hasClass:()=>false, rowsIn:()=>rows};
  vm.createContext(c); vm.runInContext(fn('rail.js','wtRollup'),c);
  const rail = {querySelectorAll:sel=>sel==='.rwt.wtcol'?[wt]:[]};
  c.wtRollup(rail);
  const badge = slot.children.find(n => n.className === 'wt-rollup-ubn');
  assert.ok(badge);
  assert.equal(badge.title, 'js.rail.userexec.count:5');
  assert.match(slot.attrs['data-sig'], /\|0\|5\|0\|/);
  const first = renders; c.wtRollup(rail); assert.equal(renders, first);
  userCounts = [1, 1]; c.wtRollup(rail);
  assert.equal(renders, first + 1);
  assert.match(slot.attrs['data-sig'], /\|0\|2\|0\|/);
  userCounts = [0, 0]; c.wtRollup(rail);
  assert.ok(!slot.children.some(n => n.className === 'wt-rollup-ubn'));
});

test('worktree cron rollup sums hidden rows and invalidates sig independently', () => {
  let cronCounts = [1, 2], renders = 0;
  const slot = {children: [], attrs: {}, getAttribute(k) { return this.attrs[k]; }, setAttribute(k,v) { this.attrs[k]=v; }, appendChild(n) {this.children.push(n);}, set textContent(v) { this.children=[]; renders++; }};
  slot.ownerDocument = { createElement() { return { appendChild() {} }; }, createTextNode(v) {return {textContent:v};} };
  const rows = cronCounts.map((_, i) => ({getAttribute:()=>String(i), hasAttribute:()=>false, querySelector(sel) {
    if (sel === '.cbn' && cronCounts[i] > 0) return { getAttribute: k => k === 'data-cron' ? String(cronCounts[i]) : '', querySelector: () => null };
    return null;
  }}));
  const box = {children:[]};
  const wt = {classList:{toggle(){}}, querySelector(sel) {return sel.includes('rsessions') ? box : slot;} };
  const c = {window:{wsT:(k,n)=>k+':'+n,wsTn:(k,n)=>k+':'+n}, hasClass:()=>false, rowsIn:()=>rows};
  vm.createContext(c); vm.runInContext(fn('rail.js','wtRollup'),c);
  const rail = {querySelectorAll:sel=>sel==='.rwt.wtcol'?[wt]:[]};
  c.wtRollup(rail);
  const badge = slot.children.find(n => n.className === 'wt-rollup-cbn');
  assert.ok(badge);
  assert.equal(badge.title, 'js.rail.cron.count:3');
  assert.match(slot.attrs['data-sig'], /\|0\|0\|3\|0\|/);
  const first = renders; c.wtRollup(rail); assert.equal(renders, first);
  cronCounts = [1, 0]; c.wtRollup(rail);
  assert.equal(renders, first + 1);
  assert.match(slot.attrs['data-sig'], /\|0\|0\|1\|0\|/);
  cronCounts = [0, 0]; c.wtRollup(rail);
  assert.ok(!slot.children.some(n => n.className === 'wt-rollup-cbn'));
});

test('railRename hides .ebn, .ubn, and .cbn badges alongside .sbn', () => {
  let captured = null;
  const elems = { '.s1': {}, '.rid': { id: 'rid' }, '.drren': { getAttribute: () => '' }, '.drcopy': {}, '.drtail': {}, '.sbn': { id: 'sbn' }, '.ebn': { id: 'ebn' }, '.ubn': { id: 'ubn' }, '.cbn': { id: 'cbn' }, '.rbt': { id: 'rbt' }, '.ract': { id: 'ract' } };
  const row = { getAttribute: () => 's1', querySelector: sel => elems[sel] || null };
  const c = { window: {}, railEditing: () => false, $: () => ({ getAttribute: () => '64' }), labelStart: cfg => { captured = cfg; }, railRelease() {}, region() {}, rid: 's1' };
  vm.createContext(c); vm.runInContext(fn('dashboard-rail.js', 'railRename'), c);
  c.railRename(row);
  assert.ok(captured);
  assert.deepEqual(Array.from(captured.hide, e => e && e.id), ['rid', 'sbn', 'ebn', 'ubn', 'cbn', 'rbt', 'ract']);
});

test('railParallelToggle lives in dashboard-rail-worktree-actions.js and toggles worktree parallel mode', async () => {
  const attrs = { 'data-path': '/repo/wt', 'aria-pressed': 'false', 'data-title-on': 'Parallel ON', 'data-title-off': 'Parallel OFF' };
  const classes = new Set();
  const btn = {
    disabled: false, title: 'Parallel OFF',
    classList: { toggle(k, on) { if (on) classes.add(k); else classes.delete(k); } },
    getAttribute: k => attrs[k] ?? null,
    setAttribute(k, v) { attrs[k] = String(v); },
  };
  let fetchReq = null, said = null, toasted = null, released = 0;
  const fetchFn = (url, init) => {
    fetchReq = { url, init };
    return Promise.resolve({ ok: true, status: 200, text: () => Promise.resolve(JSON.stringify({ ok: true, enabled: true })) });
  };
  const c = {
    window: { fetch: fetchFn }, fetch: fetchFn, railSaving: 0,
    wsT: k => 'T:' + k, railSay: m => { said = m; }, toast: m => { toasted = m; }, railRelease: () => { released++; },
  };
  vm.createContext(c);
  vm.runInContext(fn('dashboard-rail-worktree-actions.js', 'railParallelToggle'), c);
  c.railParallelToggle(btn);
  assert.equal(btn.disabled, true);
  assert.equal(attrs['aria-pressed'], 'true');
  assert.equal(classes.has('on'), true);
  assert.equal(c.railSaving, 1);
  await new Promise(r => setImmediate(r));
  await new Promise(r => setImmediate(r));
  assert.equal(fetchReq.url, '/api/worktree/parallel-mode');
  assert.deepEqual(JSON.parse(fetchReq.init.body), { path: '/repo/wt', enabled: true });
  assert.equal(btn.disabled, false);
  assert.equal(c.railSaving, 0);
  assert.equal(btn.title, 'Parallel ON');
  assert.equal(attrs['aria-label'], 'Parallel ON');
  assert.equal(said, 'T:js.rail.wt.parallel.enabled');
  assert.equal(toasted, null);
  assert.equal(released, 1);
  // Revert on server failure.
  const failFetch = () => Promise.resolve({ ok: false, status: 500, text: () => Promise.resolve('{}') });
  c.window.fetch = c.fetch = failFetch;
  c.railParallelToggle(btn);
  await new Promise(r => setImmediate(r));
  await new Promise(r => setImmediate(r));
  assert.equal(attrs['aria-pressed'], 'true');
  assert.equal(classes.has('on'), true);
  assert.equal(toasted, 'T:js.rail.wt.parallel.failed');
  assert.equal(c.railSaving, 0);
  assert.equal(released, 2);
});

// Runs the real drop host, railMarks and scroll restoration against fake frames.
function dropWorld() {
  let seq = 0;
  const frames = new Map(), list = { scrollTop: 0 }, rail = { getAttribute: () => null };
  const c = {
    requestAnimationFrame(f) { frames.set(++seq, f); return seq; }, cancelAnimationFrame: id => frames.delete(id),
    reducedMotion: () => true, framed: false, railEl: {}, shell: false, railWide: () => true, region: () => rail, $: () => list,
    q: () => [], rid: '', railSets: null, railRevealState: null, railStopNeedsHold: new Set(), stopBusy: null,
    usageGutter: null, memoPad: null, revBusy: null, location: { pathname: '/' }, wsT: k => k,
    WsRail: { marks() {}, wtRollup() {}, markRevive() {} }, railAttention: { mark() {} },
    railCloseRows() {}, railSettingsMark() {}, admissionSync() {}, railPopSync() {}, railRevealApply() {},
    railRevealExpand() {}, railBarQueue() {}, markArchiveTrash() {}, markArchiveButton() {}
  };
  c.window = c; vm.createContext(c);
  const source = asset('dashboard-rail.js');
  const host = source.slice(source.indexOf('  var railDropAfterSwap'), source.indexOf('  var railHoverUpdates'));
  const scroll = source.indexOf('  var railScrollRaf');
  vm.runInContext(host + source.slice(scroll, source.indexOf('\n', scroll)), c);
  ['cancelRailScroll', 'bindRailScrollCancel', 'restoreRailTop', 'railScrollTo', 'railMarks']
    .forEach(n => vm.runInContext(fn('dashboard-rail.js', n), c));
  // Like a browser, a callback cancelled earlier in the same frame does not run.
  const frame = () => [...frames.keys()].forEach(id => { const f = frames.get(id); if (f) { frames.delete(id); f(); } });
  const row = { scrollIntoView(o) { assert.equal(o.behavior, 'instant'); list.scrollTop = 428; } };
  const swap = () => { c.railMarks(); c.railScrollTo(0); };
  return { c, list, row, frame, swap, frames, host: c.WsRailDropHost };
}
test('a newer rail swap cancels the previous pending drop reveal', () => {
  const w = dropWorld();
  let reveals = 0;
  w.host.onAfterSwap(() => { reveals++; w.host.revealRow(w.row); });
  w.swap(); w.frame(); // Swap 1, Frame N
  w.list.scrollTop = 7;
  w.swap(); w.frame(); // Swap 2, Frame N+1
  assert.equal(reveals, 0, 'the first swap reveal is stale'); assert.equal(w.list.scrollTop, 0);
  w.frame();
  assert.equal(reveals, 1); assert.equal(w.list.scrollTop, 428); assert.equal(w.frames.size, 0);
});
test('drop reveal cancels a pending rail scroll restoration', () => {
  const w = dropWorld();
  w.c.railScrollTo(0); w.host.revealRow(w.row); w.frame();
  assert.equal(w.list.scrollTop, 428);
});
test('clearing the drop hook cancels its pending frame', () => {
  const w = dropWorld();
  w.host.onAfterSwap(() => assert.fail('cleared hook ran'));
  w.c.railMarks(); w.host.onAfterSwap(null);
  assert.equal(w.frames.size, 0);
});
