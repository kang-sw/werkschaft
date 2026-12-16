const test = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./testdata/asset-source.cjs');

const source = readAssetSource('wsdashboard', 'tracker.js');
function section(start, end) {
  const a = source.indexOf(start), b = source.indexOf(end, a);
  assert.ok(a >= 0 && b > a);
  return source.slice(a, b);
}
function storage() {
  const data = new Map();
  return { getItem: k => data.has(k) ? data.get(k) : null, setItem: (k, v) => data.set(k, v), removeItem: k => data.delete(k), data };
}
function harness(localStorage = storage()) {
  const ui = { store: 'a', itemDrafts: Object.create(null), eatt: {}, edpv: {}, iedit: null };
  const elements = { 'iw-etitle': { value: 'Title' }, 'iw-ebody': { value: 'Body' }, 'iw-eproj': { value: '' }, tkwinbody: { querySelector: () => null } };
  const item = { id: '1', title: 'Title', body: 'Body', project: '', labels: [], mentions: [] };
  const c = { ui, localStorage, PFX: 'ws.tracker.', VS: { items: { '1': item } }, $: id => elements[id], render() {}, toast() {}, wsT: x => x,
    sameLabels: (a, b) => JSON.stringify(a) === JSON.stringify(b), labelsOver: (a, b) => b, labelPicks: (a, b) => b,
    keptMentions: () => [], withPicks: () => [], refsIn: () => [], savedAtts: () => [],
    commit: (events, then, prep) => { c.events = events; c.finish = prep; } };
  vm.createContext(c);
  vm.runInContext(section('  function draftBucket(', '  function startCedit('), c);
  function edit() { return { item: '1', title: 'Title', origTitle: 'Title', body: 'Body', seen: 'Body', base: ['rev'], project: '', origProject: '', labels: [], lorig: [], mpick: [] }; }
  return { c, ui, elements, edit, localStorage };
}

test('drafts isolate stores and items and preserve merge metadata and uploads', () => {
  const { c, ui, edit } = harness();
  ui.iedit = edit(); ui.iedit.body = 'changed'; ui.iedit.mpick.push('member');
  ui.eatt['iw-ebody'] = [{ oid: 'image' }]; c.keepItemDraft();
  assert.equal(c.restoreItemDraft('b', '1'), null);
  assert.equal(c.restoreItemDraft('a', '2'), null);
  const restored = c.restoreItemDraft('a', '1');
  assert.equal(restored.body, 'changed'); assert.equal(restored.seen, 'Body');
  assert.equal(restored.base[0], 'rev'); assert.equal(restored.mpick[0], 'member');
  assert.equal(ui.eatt['iw-ebody'][0].oid, 'image'); assert.equal(restored.restored, true);
  restored.body = 'later'; assert.equal(c.restoreItemDraft('a', '1').body, 'changed');
});

test('reload restores isolated durable drafts and discard removes storage', () => {
  const store = storage(), first = harness(store);
  first.ui.iedit = first.edit(); first.ui.iedit.title = 'draft a'; first.c.keepItemDraft();
  first.ui.store = 'b'; first.ui.iedit.title = 'draft b'; first.c.keepItemDraft();
  first.ui.store = 'a'; first.ui.iedit.item = '2'; first.ui.iedit.title = 'draft 2'; first.c.keepItemDraft();
  const reloaded = harness(store);
  assert.equal(reloaded.c.restoreItemDraft('a', '1').title, 'draft a');
  assert.equal(reloaded.c.restoreItemDraft('b', '1').title, 'draft b');
  assert.equal(reloaded.c.restoreItemDraft('a', '2').title, 'draft 2');
  reloaded.ui.iedit = reloaded.c.restoreItemDraft('a', '1'); reloaded.c.endEdit();
  assert.equal(harness(store).c.restoreItemDraft('a', '1'), null);
  assert.equal(harness(store).c.restoreItemDraft('b', '1').title, 'draft b');
});

test('storage exceptions and corrupt records fall back safely', () => {
  const unavailable = { getItem() { throw Error('blocked'); }, setItem() { throw Error('full'); }, removeItem() { throw Error('blocked'); } };
  const h = harness(unavailable); h.ui.iedit = h.edit(); h.ui.iedit.body = 'safe';
  h.c.keepItemDraft(); assert.equal(h.c.restoreItemDraft('a', '1').body, 'safe');
  h.c.endEdit(); assert.equal(h.c.restoreItemDraft('a', '1'), null);
  const store = storage(), corrupt = harness(store);
  store.setItem(corrupt.c.draftKey('a', '1'), '{bad');
  assert.equal(corrupt.c.restoreItemDraft('a', '1'), null);
  store.setItem(corrupt.c.draftKey('a', '2'), JSON.stringify({ item: '2' }));
  assert.equal(corrupt.c.restoreItemDraft('a', '2'), null);
});

test('window replacement and closing restore the correct draft', () => {
  const { c, ui, edit } = harness();
  const views = { a: { items: { '1': {}, '2': {} } }, b: { items: { '1': {} } } };
  Object.assign(c, { AD: { stores: () => ['a', 'b'], view: s => views[s] }, document: { activeElement: null, querySelector: () => null },
    returnSel: () => null, MN: null, syncNow() {}, history: { pushState() {} }, applyRoute() {},
    $: id => id === 'tkwin' ? { firstElementChild: { focus() {} } } : null });
  vm.runInContext(section('  function openItemWindow(', '  // openNotify('), c);
  vm.runInContext(section('  function closeItemWindow()', '  // The store page:'), c);
  ui.win = true; ui.item = '1'; ui.iedit = edit(); ui.iedit.title = 'unsaved';
  c.openItemWindow('a', '2'); assert.equal(ui.iedit, null);
  c.openItemWindow('b', '1'); assert.equal(ui.iedit, null);
  c.openItemWindow('a', '1'); assert.equal(ui.iedit.title, 'unsaved'); assert.ok(ui.iedit.restored);
  c.closeItemWindow(); c.openItemWindow('a', '1'); assert.equal(ui.iedit.title, 'unsaved');
  assert.match(source, /Draft restored/); assert.match(source, /k === 'iedit-discard'/);
});

test('unchanged edits and explicit discard do not leave drafts', () => {
  const { c, ui, edit } = harness();
  ui.iedit = edit(); c.keepItemDraft(); assert.equal(c.restoreItemDraft('a', '1'), null);
  ui.iedit.title = 'new'; c.keepItemDraft(); c.endEdit();
  assert.equal(c.restoreItemDraft('a', '1'), null);
});

test('only applied save clears draft; a later edit survives an in-flight save', () => {
  const { c, ui, elements, edit } = harness();
  ui.iedit = edit(); ui.iedit.body = elements['iw-ebody'].value = 'changed';
  c.saveEdit(); assert.equal(c.events[0][1].base[0], 'rev');
  c.finish([{ status: 'refused' }]); assert.ok(c.restoreItemDraft('a', '1'));
  c.saveEdit(); ui.iedit.body = 'newer'; c.keepItemDraft(); c.finish([{ status: 'applied' }]);
  assert.equal(c.restoreItemDraft('a', '1').body, 'newer');
  elements['iw-ebody'].value = 'newer'; c.saveEdit(); c.finish([{ status: 'applied' }]);
  assert.equal(c.restoreItemDraft('a', '1'), null); assert.equal(ui.iedit, null);
});

function submittedComment() {
  const { c, ui, elements } = harness();
  Object.assign(ui, { win: true, item: '1', comment: 'same text', replyTo: 'first', mdraft: [], adraft: [] });
  elements.cbox = { value: ui.comment };
  Object.assign(c, { CAPS: {}, document: { activeElement: null }, windowHold: null });
  vm.runInContext(section('  var storeViews = ', '  function readTrackerPositions(') +
    section('  function parkThread(', '  function changeStore(') +
    section('  function quick(', '  function orgEdErrText('), c);
  c.paintedStore = ui.store;
  c.quick('comment', { getAttribute: key => key === 'data-item' ? ui.item : null });
  assert.equal(c.events[0][0], 'comment.add');
  assert.deepEqual({ ...c.events[0][1] }, { item: '1', body: 'same text', reply_to: 'first' });
  return { c, ui, elements, applied: () => c.finish([{ status: 'applied' }]) };
}

test('late comment success clears the submitted store’s parked draft only', () => {
  const { c, ui, elements, applied } = submittedComment();
  c.parkThread();
  assert.equal(c.storeView('a').drafts.get('1').comment, 'same text');
  // Both stores have the same item, reply target and text.
  ui.store = c.paintedStore = 'b';
  ui.comment = 'same text'; ui.replyTo = 'first';
  const upload = ui.eatt.cbox = [{ oid: 'new' }];
  applied();
  assert.equal(c.storeView('a').drafts.has('1'), false);
  assert.equal(elements.cbox.value, 'same text');
  assert.equal(ui.comment, 'same text');
  assert.equal(ui.replyTo, 'first');
  assert.equal(ui.eatt.cbox, upload);
});

test('late comment success respects a changed reply target even with identical text and mentions', () => {
  for (const park of [false, true]) {
    const { c, ui, elements, applied } = submittedComment();
    ui.replyTo = 'second';
    if (park) c.parkThread();
    applied();
    if (park) {
      assert.equal(c.storeView('a').drafts.get('1').comment, 'same text');
      c.resumeThread();
    } else assert.equal(elements.cbox.value, 'same text');
    assert.equal(ui.replyTo, 'second');
    assert.equal(ui.comment, 'same text');
  }
});

test('late comment success compares the live composer before clearing it', () => {
  const { ui, elements, applied } = submittedComment();
  elements.cbox.value = 'newer text';
  applied();
  assert.equal(elements.cbox.value, 'newer text');
  assert.equal(ui.replyTo, 'first');
  const unchanged = submittedComment();
  unchanged.applied();
  assert.equal(unchanged.elements.cbox.value, '');
  assert.equal(unchanged.ui.replyTo, null);
  assert.equal(unchanged.ui.comment, '');
});

test('real commit passes applied results to save and retains drafts on dispatch failure', () => {
  const store = storage(), h = harness(store), { c, ui, elements } = h;
  c.AD = { dispatch: (id, events, done) => { c.done = done; } };
  c.esc = x => x; c.wrote = () => {};
  vm.runInContext(section('  function commit(events, then, prep, fail)', '  // A written batch:'), c);
  ui.iedit = h.edit(); ui.iedit.body = elements['iw-ebody'].value = 'changed';
  c.saveEdit(); c.done({ ok: false, error: 'refused' });
  assert.equal(harness(store).c.restoreItemDraft('a', '1').body, 'changed');
  c.saveEdit(); c.done({ ok: true, results: [{ id: 'event', alias: '1', type: 'item.edit', status: 'flagged', reason: 'conflict' }] });
  assert.ok(harness(store).c.restoreItemDraft('a', '1'));
  c.saveEdit(); c.done({ ok: true, results: [{ id: 'event', alias: '1', type: 'item.edit', status: 'applied', reason: '' }] });
  assert.equal(harness(store).c.restoreItemDraft('a', '1'), null);
});

function dockHarness() {
  const { c, ui, elements } = harness(), pending = [], toasts = [], reads = [];
  const stores = ['a', 'b'];
  const views = Object.fromEntries(stores.map(id => [id, {
    members: { me: { admin: true } }, orgs: [], items: { '1': {}, '2': {} }, priority: { names: [id], default: 0 }
  }]));
  const classes = { add() {}, remove() {}, toggle() {} };
  function host() {
    return { open: false, classList: classes, toggleAttribute() {}, focus() {}, replaceChildren() {}, contains: () => false,
      addEventListener(type, fn) { this[type + 'Handler'] = fn; }, showModal() { this.open = true; },
      close() { this.open = false; }, querySelector() { return this.form; } };
  }
  for (const id of ['tkdrawer', 'tksheet', 'tkbody', 'tkclip', 'tkpage', 'tkwin', 'tkwinbody', 'tkmpop', 'tkdlg', 'tkorged', 'tkpm', 'tkmenu', 'tkcap']) elements[id] = host();
  elements.tkwin.firstElementChild = host();
  Object.assign(ui, { docking: {}, host: 'global', dockStore: 'a', active: true, width: 640,
    page: null, win: false, tab: {}, wiki: {}, psr: {}, mdraft: [], adraft: [], replyTo: null });
  Object.assign(c, {
    order: stores, VS: views.a, MN: null, PM: null, MP: null, MV: null, CAPS: {}, X: {}, windowHold: null,
    document: { activeElement: null, body: { classList: classes }, querySelector: () => null },
    AD: { stores: () => stores, view: id => views[id], dispatch(store, events, done) { pending.push({ store, events, done }); } },
    window: { ResizeObserver: true, wsReadPhase: fn => fn(), wsWritePhase: fn => fn() },
    layoutOf: () => 'wide', viewing: () => ui.active && ui.store === ui.dockStore,
    detailObserver: null, detailNodes: new Set(), visibleDetails: new Set(), imageRetries: new Map(),
    trackerScrollTargets: new Set(), LK: null, pauseSearch() {},
    renderHandles() {}, syncNow() {}, trackerActivity() {}, wkPause() {}, wkRefresh() {}, wkFrameSync() {},
    hideTip() {}, insHide() {}, bringUp() {}, returnSel: () => null, markRead: keys => reads.push([ui.store, ...keys]),
    memberOf: () => 'me', viewerOf: () => 'me.pc', profileView() {}, rtypeShow() {}, dialogHtml() { return ''; },
    esc: String, toast: msg => toasts.push(msg)
  });
  vm.runInContext(section('  var storeViews = ', '  function readTrackerPositions(') +
    section('  function queueTrackerRender(', '  function mount(adapter, opts)') +
    section('  function openDialog(', '  // ---------------------------------------------------------------- actions') +
    section('  function writeOwner(', '  function orgEdErrText(') +
    section('  function needsReveal(', '  // uiCommand performs') +
    section('  function closeItemWindow()', '  // The store page:'), c);
  c.paintedStore = 'a';
  const renderer = c.trackerDockRenderer();
  function form(kind) {
    const attrs = { 'data-kind': kind };
    const f = elements.tkdlg.form = { getAttribute: key => attrs[key], setAttribute(k, v) { attrs[k] = v; },
      querySelector: sel => sel.includes(':checked') ? { value: '0' } : null,
      elements: { pname0: { value: 'Edited' }, label: { value: 'In progress' } } };
    c.openDialog(kind, {});
    return f;
  }
  const applied = () => pending.shift().done({ ok: true, results: [{ status: 'applied', type: 'write', alias: '1' }] });
  return { c, ui, elements, renderer, pending, toasts, reads, stores, views, form, applied };
}

test('catalog selection preserves the settings model and fields until the originating form closes', () => {
  const { c, ui, elements, renderer, pending, stores, views, form, applied } = dockHarness();
  const priority = form('sprio');
  renderer.select('b');
  assert.equal(ui.dockStore, 'b');
  assert.equal(ui.store, 'a');
  assert.equal(c.VS, views.a);
  assert.equal(elements.tkdlg.form, priority);
  stores.shift();
  c.submit(priority);
  assert.equal(pending.length, 0);
  assert.equal(elements.tkdlg.open, true);
  stores.push('a');
  c.submit(priority);
  assert.equal(pending[0].store, 'a');
  assert.equal(pending[0].events[0].payload.names[0], 'Edited');
  applied();
  assert.equal(elements.tkdlg.open, false);
  elements.tkdlg.closeHandler();
  assert.equal(ui.store, 'b');
  assert.equal(c.VS, views.b);
  form('sprio');
  c.submit(priority);
  assert.equal(pending.length, 0);
});

test('org edits remain on their originating model through retarget and withdrawal', () => {
  const { c, ui, elements, renderer, pending, stores, views, applied } = dockHarness();
  vm.runInContext(readAssetSource('wsdashboard', 'tracker-org-dialog.js'), c);
  Object.assign(c, { orgEdInit: () => ({}), renderOrgEditor() {}, listOf: x => x, orgTree: () => ({}),
    orgEdPreflightAndBuild(ed, members) {
      assert.equal(members, views.a.members);
      return { ok: true, dropped: [], events: [{ type: 'org.create', payload: { name: ed.name } }] };
    } });
  c.openOrgEditor();
  const editor = ui.orged;
  editor.name = 'Edited';
  renderer.select('b');
  stores.shift();
  c.orgEdSave();
  assert.equal(pending.length, 0);
  assert.equal(ui.orged, editor);
  assert.equal(elements.tkorged.open, true);
  stores.push('a');
  c.orgEdSave();
  assert.equal(pending[0].store, 'a');
  assert.equal(pending[0].events[0].payload.name, 'Edited');
  applied();
  elements.tkorged.closeHandler();
  assert.equal(ui.store, 'b');
  assert.equal(ui.orged, null);
});

test('real dispatch settles a parked reply without closing or refocusing a later form', () => {
  for (const switchStore of [false, true]) {
    const { c, ui, elements, renderer, form, applied, toasts } = dockHarness();
    ui.win = true; ui.item = '1'; ui.replyTo = 'first';
    elements.cbox = { value: '\nreply' };
    c.quick('comment', { getAttribute: key => key === 'data-item' ? '1' : null });
    if (switchStore) renderer.select('b');
    const later = form('relabel');
    c.document.activeElement = later.elements.label;
    c.render = () => assert.fail('late write repainted a new form');
    applied();
    assert.equal(elements.tkdlg.open, true);
    assert.equal(elements.tkdlg.form, later);
    assert.equal(c.document.activeElement, later.elements.label);
    assert.equal(later.elements.label.value, 'In progress');
    assert.equal(c.storeView('a').drafts.size, 0);
    assert.equal(toasts.length, 1);
  }
});

function projectedThread() {
  const { c, ui, elements } = dockHarness(), requests = [], timers = [];
  vm.runInContext(readAssetSource('wsdashboard', 'dashboard-tracker.js'), c);
  Object.assign(c, {
    AD: c.tkAdapter, tkApi: {}, shHolding: () => false, shStage: fn => fn(),
    tkFetch(path, body, done) { requests.push({ path, body, done }); },
    setTimeout(fn) { const timer = { fn }; timers.push(timer); return timer; },
    clearTimeout(timer) { if (timer) timer.cancelled = true; },
    vss: {}, O: {}, changeTimer: 0, syncHandles() {}, dropGone() {}, readMap: () => ({}), feedEntries: () => [],
    viewingTabs: () => false, insPar() {}, placeItemWindow() {}, drawerHtml: () => '', placeSub() {}, measure() {},
    wkMarkLinks() {}, afterRender() {}, openRouteItem() {}, own: () => true, mentionBox: () => false,
    MAC: false, pvClass: () => '', pvHtml: () => '', refLinks: String, tipAttr: () => '', attChips: () => '', mentionChips: () => '',
    patchTrackerHTML(root, html) { root.innerHTML = html; },
    closeDialog() { assert.fail('a newer draft owns the composer'); }
  });
  c.document.getElementById = id => elements[id];
  c.document.addEventListener = (name, fn) => { c.document[name] = fn; };
  elements.tkdrawer.hasAttribute = () => false;
  ui.docking.sync = () => {};
  c.order = ['a'];
  ui.win = true; ui.item = '1';
  // Use the mounted input and change handlers and the real detail gate. Only
  // the thread portion of the window needs markup in this DOM fixture.
  vm.runInContext(section('  function esc(s)', '  function itemRef(') +
    section('  function originChip(', '  function orgNameOf(') +
    section('  function btn(', '  // A side card') +
    section('  function markerHtml(', '  function evLine(') +
    section('  function commentHtml(', '  // The edit mode (ui.iedit)') +
    section('  function editorHtml(', '  function pvClass(') +
    section('  function startCedit(', '  function endCedit(') +
    section('  function dropEditorState(', '  // renderDue:') +
    section('  function render(scheduleView)', '  // A store comes on screen:') +
    section('    // the inline inputs keep', "    document.addEventListener('input', function (e) {\n      var t = e.target, df") +
    section('    var MORE_HOLD', '    applyRoute();'), c);
  c.windowHtml = c.threadSectionHtml;
  function flush() {
    while (timers.length) {
      const timer = timers.shift();
      if (!timer.cancelled) timer.fn();
    }
  }
  function respond(path, status, data, tag) {
    const req = requests.shift();
    assert.equal(req?.path, '/tracker/stores' + path);
    req.done(status, data, tag);
    return req.body;
  }
  return { c, ui, elements, flush, respond, requests };
}

function checkThreadRefresh(composing) {
  const { c, ui, elements, flush, respond, requests } = projectedThread();
  const thread = elements.tkwinbody;
  function projection(version, comments) {
    const events = Object.entries(comments).map(([id, body]) => ({
      id, type: 'comment.add', thread: '1', member: 'me', status: 'applied', payload: { body }, markers: []
    }));
    const item = { id: '1', thread: Object.keys(comments) };
    const data = { events, comments: Object.fromEntries(events.map(e => [e.id, { id: e.id, item: '1', body: e.payload.body }])) };
    return {
      summary: { cursor: version, globals: { members: {} }, items: { 1: { detailVersion: version, data: { item } } } },
      detail: { items: { 1: { detailVersion: version, data } } }
    };
  }
  const first = projection('v1', { old: 'previous' });
  const next = projection('v2', { old: 'previous', sent: 'posted' });
  c.tkReload();
  respond('', 200, { stores: [{ id: 'a' }] }, 'stores');
  respond('/a/summary', 200, first.summary);
  flush();
  respond('/a/detail?id=1', 200, first.detail);
  flush();
  assert.match(thread.innerHTML, /previous/);

  const box = elements.cbox = c.document.activeElement = { id: 'cbox', value: 'posted', hasAttribute: k => k === 'data-keep' };
  ui.replyTo = 'old';
  c.quick('comment', { getAttribute: key => key === 'data-item' ? '1' : null });
  if (composing) elements.tkwin.compositionstartHandler({ target: box });
  box.value = 'newer text';
  c.document.input({ target: box });
  assert.equal(ui.commentPost, null);
  const upload = ui.eatt.cbox = [{ oid: 'new' }];
  const sent = respond('/a/dispatch', 200, { ids: ['sent'] });
  assert.equal(sent.events[0].payload.body, 'posted');
  respond('/a/delta?since=v1', 200, next.summary);
  respond('/a/detail?id=1', 200, next.detail); // dispatch reads the verdict only
  assert.equal(c.VS.comments.old, undefined);
  c.tkReload();
  respond('', 304, {});
  respond('/a/delta?since=v2', 304, {});
  flush();
  assert.match(thread.innerHTML, /previous/, 'loading must not displace the active composer');
  respond('/a/detail?id=1', 200, next.detail);
  flush();
  assert.equal(c.VS.comments.sent.body, 'posted');
  if (composing) {
    assert.doesNotMatch(thread.innerHTML, /posted/, 'defer painting until composition ends');
    elements.tkwin.compositionendHandler({ target: box });
  }
  assert.match(thread.innerHTML, /posted/);
  assert.match(thread.innerHTML, /data-act="cedit" data-cid="old"/);
  assert.equal(c.document.activeElement, box);
  assert.equal(box.value, 'newer text');
  assert.equal(ui.comment, box.value);
  assert.equal(ui.replyTo, 'old');
  assert.equal(ui.eatt.cbox, upload);
  c.startCedit('old');
  assert.equal(ui.cedit.body, 'previous');
  assert.equal(requests.length, 0);
}

test('typing before comment acknowledgement refreshes the visible thread even after a 304', () => checkThreadRefresh(false));
test('composition before comment acknowledgement defers painting the refreshed thread', () => checkThreadRefresh(true));

test('returning to a submitted comment settles only the matching composer before the next paint', () => {
  for (const mode of ['restored', 'composing', 'other thread', 'loading']) {
    const { c, ui, elements, renderer, applied } = dockHarness();
    ui.win = true; ui.item = '1'; ui.comment = 'first';
    const box = elements.cbox = { id: 'cbox', value: ui.comment };
    const mentions = ui.mdraft;
    c.quick('comment', { getAttribute: key => key === 'data-item' ? '1' : null });
    renderer.select('b');
    renderer.select('a');
    c.paintedStore = 'a';
    assert.equal(ui.mdraft, mentions);
    if (mode === 'composing') elements.tkwin.compositionstartHandler({ target: box });
    if (mode === 'other thread') {
      c.openItemWindow('a', '2');
      ui.comment = box.value = 'first';
    }
    if (mode === 'loading') {
      delete elements.cbox;
      c.windowHold = { store: 'a', item: '1', draft: 'first' };
    }
    c.render = () => assert.fail('the new visit must not be redrawn by a stale dispatch');
    applied();
    const kept = mode === 'composing' || mode === 'other thread';
    assert.equal(ui.comment, kept ? 'first' : '', mode);
    assert.equal(c.windowHold ? c.windowHold.draft : box.value, ui.comment, mode);
    assert.equal(c.storeView('a').drafts.size, 0);
  }
});

test('a late menu completion cannot open a dialog over another store or menu', () => {
  const { c, renderer, applied, toasts } = dockHarness();
  c.MN = { kind: 'item', step: 'labels' };
  c.commit([], () => assert.fail('stale label dialog'));
  c.MN = null;
  renderer.select('b');
  const menu = c.MN = { kind: 'item', step: 'note' };
  applied();
  assert.equal(c.MN, menu);
  assert.equal(toasts.length, 1);
});

test('confirmed item and Notify launches wait for a visible store in either callback order', async () => {
  for (const shownFirst of [false, true]) {
    const { c, ui, reads, renderer } = dockHarness();
    let confirm;
    ui.active = false;
    ui.docking.open = () => new Promise(resolve => { confirm = resolve; });
    assert.equal(c.openItemWindow('b', '2', { notice: 'key', focus: 'event' }), true);
    renderer.select('b');
    if (shownFirst) { renderer.shown(); renderer.resume(); }
    assert.deepEqual(reads, []);
    confirm(true); await Promise.resolve();
    if (!shownFirst) {
      assert.deepEqual(reads, []);
      renderer.shown(); renderer.resume();
    }
    assert.equal(ui.item, '2');
    assert.equal(ui.focus.ev, 'event');
    assert.deepEqual(reads, [['b', 'key']]);
    ui.active = false;
    c.openNotify('b');
    confirm(true); await Promise.resolve();
    assert.equal(ui.win, true);
    renderer.shown(); renderer.resume();
    assert.equal(ui.win, false);
    assert.equal(ui.tab.b.narrow, 'notify');
    assert.deepEqual(reads, [['b', 'key']]);
  }
});

test('supersession, failure, close, and withdrawal invalidate a pending notice before acknowledgement', async () => {
  for (const action of ['supersede', 'fail', 'close', 'withdraw', 'retarget', 'refocus']) {
    const { c, ui, reads, stores, renderer } = dockHarness();
    ui.active = false;
    ui.docking.open = () => Promise.resolve(action !== 'fail');
    c.openItemWindow('a', '1', { notice: 'old' });
    if (action === 'supersede') c.openItemWindow('a', '2', { notice: 'latest' });
    await Promise.resolve();
    if (action === 'close') { renderer.unmount(); renderer.attach('global', 'a'); }
    if (action === 'withdraw') stores.shift();
    if (action === 'refocus') renderer.focus();
    if (action === 'retarget') { renderer.select('b'); renderer.select('a'); }
    renderer.shown(); renderer.resume();
    assert.deepEqual(reads, action === 'supersede' ? [['a', 'latest']] : [], action);
    assert.equal(ui.navigation, null);
  }
});

test('suspending a menu parks its note or picks without applying and stops a range drag', () => {
  for (const step of ['handoff', 'labels', 'due']) {
    const { c, ui, elements, renderer, pending } = dockHarness();
    const cleared = [], released = [];
    vm.runInContext(section('  function suspendMenu()', '  // Whether the item menu'), c);
    Object.assign(c, { clearInterval: id => cleared.push(id), drawMenu() { elements.tkmenu.hidden = false; } });
    Object.assign(elements.tkmenu, { contains: () => true, hasPointerCapture: () => true, releasePointerCapture: id => released.push(id) });
    const m = c.MN = { kind: 'item', item: '1', step, backEl: null };
    if (step === 'handoff') {
      elements.tkmnote = c.document.activeElement = { id: 'tkmnote', value: ' keep me ', matches: sel => sel === 'input',
        selectionStart: 2, selectionEnd: 4, focus() {}, setSelectionRange(a, b) { this.selection = [a, b]; } };
    } else if (step === 'labels') m.lset = { L1: true };
    else m.rg = { d: '2026-11-10', drag: { id: 5, tm: 7 } };
    renderer.select('b');
    assert.equal(c.MN, null);
    assert.equal(elements.tkmenu.hidden, true);
    assert.equal(c.storeView('b').menu, undefined);
    if (step === 'due') {
      assert.deepEqual(cleared, [7]);
      assert.deepEqual(released, [5]);
      assert.equal(m.rg.drag, null);
    }
    if (elements.tkmnote) elements.tkmnote.value = '';
    renderer.select('a');
    const view = c.storeView('a');
    ui.win = true; ui.item = '2';
    c.resumeMenu(view);
    assert.equal(c.MN, null);
    ui.win = false;
    c.resumeMenu(view);
    assert.equal(c.MN, m);
    assert.equal(view.menu, null);
    if (step === 'handoff') {
      assert.equal(elements.tkmnote.value, ' keep me ');
      assert.deepEqual(elements.tkmnote.selection, [2, 4]);
    } else if (step === 'labels') assert.equal(m.lset.L1, true);
    else assert.equal(m.rg.d, '2026-11-10');
    assert.equal(pending.length, 0);
  }
});

test('a Due Back write settles its own pick through retarget, edits and retry', () => {
  for (const mode of ['parked', 'restored', 'edited', 'refused', 'superseded']) {
    const { c, renderer, pending, applied, views } = dockHarness();
    vm.runInContext(section('  function suspendMenu()', '  function drawMenu()') +
      section('  function rangeBad(', '  function rangeHtml(') +
      section('  function rangeInput(', '  // the month arrows') +
      section('  function rangePending(', '  // An inverted pick') +
      section('  function labelPending(', '  // The store label dialog'), c);
    Object.assign(c, { drawMenu() {}, rangeDraw() {}, canEdit: () => true, today: () => '2026-12-17' });
    views.a.items['1'].id = '1';
    const open = () => {
      c.MN = { kind: 'item', item: '1', step: 'due', from: 'main' };
      c.rangeOf(c.MN);
      return c.MN;
    };
    const pick = value => c.rangeInput({ getAttribute: () => 'd', value });
    const first = open();
    pick('2027-01-02');
    c.menuBack();
    assert.equal(pending.length, 1);
    assert.equal(pending[0].events[0].payload.due, '2027-01-02');
    renderer.select('b');
    const view = c.storeView('a');
    assert.equal(view.menu.state, first);
    if (mode !== 'parked') {
      renderer.select('a');
      c.resumeMenu(view);
      if (mode === 'edited' || mode === 'superseded') pick('2027-01-03');
      if (mode === 'superseded') c.menuBack();
    }
    if (mode === 'refused') pending.shift().done({ ok: false, error: 'refused' });
    else applied();
    if (mode === 'parked') {
      assert.equal(view.menu, null);
      renderer.select('a');
      open();
    } else assert.equal(c.MN, first);
    if (mode === 'superseded') {
      assert.ok(first.rsent);
      applied();
      assert.equal(c.MN, null);
      assert.equal(pending.length, 0);
      continue;
    }
    assert.equal(first.rsent, false);
    if (mode === 'restored') assert.equal(c.rangePending(first), null, 'no resend after success');
    if (mode === 'parked' || mode === 'restored') pick('2027-01-03');
    c.closeMenu(false);
    assert.equal(pending.length, 1, mode);
    const { store, events } = pending[0];
    assert.equal(store, 'a');
    assert.equal(events[0].type, 'item.edit');
    assert.deepEqual({ ...events[0].payload }, { item: '1', due: mode === 'refused' ? '2027-01-02' : '2027-01-03' });
    applied();
    assert.equal(pending.length, 0);
  }
});

test('composer markup protects an initial newline from textarea parsing', () => {
  const { c } = harness();
  Object.assign(c, { attr: () => '', pvClass: () => '', pvHtml: () => '' });
  vm.runInContext(section('  function esc(s)', '  // An item body or comment text') +
    section('  function editorHtml(', '  function pvClass('), c);
  for (const value of ['', 'text', '\n', '\n\ntext']) {
    const html = c.editorHtml('cbox', { value });
    assert.equal(html.match(/<textarea[^>]*>([^<]*)<\/textarea>/)[1].replace(/^\n/, ''), value);
  }
});
