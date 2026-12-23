// Re-entry pacing (ticket 261127 phase 2): a returning page can owe hundreds of
// audit rows and several /audit/events pages. The reconcile builds a bounded
// number of rows per pass and the interval fetch yields between pages; none of
// it may change the final rows, their order, or epoch cancellation.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const { makeFakeDOM } = require('./testdata/audit-rows-fake-dom.cjs');
const { readAssetSource } = require('./testdata/asset-source.cjs');

const planSrc = fs.readFileSync(__dirname + '/assets/dashboard-audit-plan.js', 'utf8');
const rowsSrc = planSrc + readAssetSource('wsdashboard', 'dashboard-audit-rows.js');
const auditPage = (page) => ({ ok: true, status: 200, async json() { return page; } });
const tick = () => new Promise(setImmediate);

// Without `extra` the context has no setTimeout / requestAnimationFrame:
// scheduling falls back to microtasks, so one tick() drains a paced catch-up.
function harness(fetchFn, extra) {
  const dom = makeFakeDOM();
  const fetch = fetchFn || (async () => auditPage({ events: [], end: true }));
  const ctx = {
    Date, Math, Number, String, Array, Object, JSON, Promise, Map, Set, isFinite, encodeURIComponent,
    fetch, root: dom.rootEl, rid: 's1', doc: dom.doc,
    $(id) { return dom.doc.getElementById(id); },
    region() { return dom.rEntries; }, wsT(k) { return k; },
    window: { fetch, localStorage: { getItem() { return null; }, setItem() {} },
      WsAudit: { syncSelection() {}, fmtBytes(n) { return String(n); } } },
    ...extra
  };
  ctx.sessionAfterPaint = f => f();
  vm.createContext(ctx);
  vm.runInContext(rowsSrc.replace('    auInitialSync();', ''), ctx);
  return { ctx, dom };
}

// Hand-driven frame and timer queues: nothing runs until the test says so.
function fakeClock() {
  const c = { raf: [], timers: [], now: 0, id: 1 };
  c.api = {
    requestAnimationFrame(fn) { const id = c.id++; c.raf.push({ id, fn }); return id; },
    cancelAnimationFrame(id) { c.raf = c.raf.filter((x) => x.id !== id); },
    setTimeout(fn, ms) { const id = c.id++; c.timers.push({ id, fn, ms: ms || 0, at: c.now + (ms || 0) }); return id; },
    clearTimeout(id) { c.timers = c.timers.filter((x) => x.id !== id); }
  };
  c.frame = () => { const q = c.raf; c.raf = []; q.forEach((x) => x.fn(c.now)); };
  c.advance = (ms) => {
    c.now += ms;
    const due = c.timers.filter((t) => t.at <= c.now).sort((a, b) => a.at - b.at);
    c.timers = c.timers.filter((t) => t.at > c.now);
    due.forEach((t) => t.fn());
  };
  return c;
}

const stamp = (sec) => new Date(Date.UTC(2026, 10, 20, 10, 0, 0) + sec * 1000).toISOString().replace('.000Z', 'Z');

function mk(dom, tag, cls, attrs) {
  const e = new dom.El(tag);
  if (cls) e.className = cls;
  for (const [k, v] of Object.entries(attrs || {})) e.setAttribute(k, v);
  return e;
}
const slot = (dom) => mk(dom, 'DIV', 'conv-audit-items');

function addTurn(dom, key, at) {
  const turn = mk(dom, 'DETAILS', 'turnline', { 'data-entry': key, 'data-at': at });
  turn.appendChild(mk(dom, 'SPAN', 'turn-audit-counts'));
  turn.appendChild(slot(dom));
  dom.centries.appendChild(turn);
  return turn;
}

const rowIds = (parent) => parent.querySelector('.conv-audit-items').children.map((r) => r.getAttribute('data-event-id'));
const rowCount = (h) => h.dom.convo.querySelectorAll('[data-au-row-key]').length;

// Two finished turns; `perTurn` thinking events before each.
function backlog(h, perTurn) {
  const t1 = addTurn(h.dom, 'turn-1', stamp(perTurn + 1));
  const t2 = addTurn(h.dom, 'turn-2', stamp(2 * perTurn + 3));
  const events = {};
  for (let i = 0; i < 2 * perTurn; i++) {
    const id = 'ev-' + String(i).padStart(4, '0');
    events[id] = { id, seq: i + 1, kind: 'thinking', at: stamp(i + (i < perTurn ? 0 : 2)) };
  }
  h.ctx.auEventsById = events;
  return { t1, t2 };
}

test('a visible reconcile pass builds a bounded number of rows and finishes on the next passes', async () => {
  const h = harness();
  const { t1, t2 } = backlog(h, 150);
  h.ctx.auReconcileRows();
  const first = rowCount(h);
  assert.ok(first > 0 && first <= 120, 'first pass is bounded, built ' + first);
  assert.ok(rowIds(t2).length > 0, 'the newest turn is filled first');
  await tick();
  assert.equal(rowCount(h), 300, 'queued passes place every remaining event');
  assert.equal(rowIds(t1).length, 150);
  assert.equal(rowIds(t2).length, 150);
});

// --- a scene with every placement kind, for paced-vs-single-pass equivalence ---

function sceneEvents(late) {
  const ev = {};
  let seq = 0;
  const add = (id, kind, sec, extra) => { ev[id] = { id, seq: ++seq, kind, at: stamp(sec), ...extra }; };
  add('sys0', 'system', 0, { subkind: 'init', out_bytes: 12 });
  for (let i = 0; i < 70; i++) add('t1-' + i, 'thinking', 1 + i * 0.5);
  for (let i = 0; i < 70; i++) add('t2-' + i, 'thinking', 41 + i * 0.5);
  for (let i = 0; i < 8; i++) add('a1-' + i, 'hook', 10.1 + i * 0.1, { call_id: 'c1' });
  for (let i = 0; i < 8; i++) add('a2-' + i, 'hook', 20.1 + i * 0.1, { call_id: 'c2' });
  add('appr', 'system', 12, { subkind: 'control_request:can_use_tool', call_id: 'c1' });
  add('cmp', 'compaction', 60.5);
  for (let i = 0; i < 6; i++) add('o-' + i, 'other', 100 + i);
  if (late) {
    add('late-t', 'thinking', 76);
    add('late-a', 'hook', 10.55, { call_id: 'c1' });
    add('late-o', 'other', 120);
  }
  return ev;
}

function scene(h, late) {
  const { dom } = h;
  const tools = mk(dom, 'DIV', 'au-tools', { 'data-entry': 'e-tools', 'data-at': stamp(10) });
  const r1 = mk(dom, 'DIV', 'au-row', { 'data-call': 'c1' });
  r1.textContent = 'Read';
  const d2 = mk(dom, 'DETAILS', 'au-call-details');
  const r2 = mk(dom, 'SUMMARY', 'au-row', { 'data-call': 'c2' });
  r2.textContent = 'Edit';
  d2.appendChild(r2);
  d2.appendChild(slot(dom));
  tools.appendChild(r1);
  tools.appendChild(d2);
  dom.centries.appendChild(tools);
  const msg = mk(dom, 'DIV', 'msg', { 'data-entry': 'e-msg', 'data-at': stamp(30) });
  msg.appendChild(mk(dom, 'DIV', 'bub'));
  msg.firstElementChild.textContent = 'hello';
  dom.centries.appendChild(msg);
  const turn1 = addTurn(dom, 'e-turn1', stamp(40));
  const turn2 = addTurn(dom, 'e-turn2', stamp(80));
  const owners = {};
  for (const [kind, at, call] of [['compaction', 60, ''], ['approval', 12, 'c1']]) {
    const o = mk(dom, 'DETAILS', 'owner', { 'data-audit-owner': kind, 'data-at': stamp(at) });
    if (call) o.setAttribute('data-approval-call', call);
    o.appendChild(slot(dom));
    dom.convo.appendChild(o);
    owners[kind] = o;
  }
  h.ctx.auEventsById = sceneEvents(late);
  return { tools, r1, d2, turn1, turn2, owners };
}

function ser(el) {
  const attrs = Object.keys(el.attrs).sort().map((k) => k + '=' + el.attrs[k]).join(';');
  return '<' + el.tagName + '.' + el.className + '|' + attrs + '|' + (el.children.length ? '' : el._textContent) + '>' +
    el.children.map(ser).join('') + '</>';
}
const dump = (h) => ser(h.dom.convo);

test('budgeted passes end in exactly the DOM of one unbounded pass, for every placement kind', async () => {
  const whole = harness();
  whole.dom.doc.hidden = true; // a hidden page reconciles in one pass
  scene(whole, false);
  whole.ctx.auReconcileRows();
  const expected = dump(whole);
  assert.ok(rowCount(whole) > 120, 'the scene owes more rows than one visible pass builds: ' + rowCount(whole));
  for (const kind of ['sys', 'standalone', 'turn-event', 'attached']) {
    const marker = { sys: 'au-sysrow', standalone: 'au-kind-other', 'turn-event': 'au-kind-thinking', attached: 'data-event-id=a1-0' }[kind];
    assert.ok(expected.includes(marker), 'scene covers ' + kind);
  }
  assert.equal(expected.includes('au-turn-tool'), false, 'no duplicate inline turn-ref clones');

  const paced = harness();
  scene(paced, false);
  paced.ctx.auReconcileRows();
  assert.ok(rowCount(paced) <= 120, 'first pass is bounded');
  assert.notEqual(dump(paced), expected);
  await tick();
  assert.equal(dump(paced), expected);

  // A settled pass rebuilds and moves nothing.
  const before = paced.dom.convo.querySelectorAll('[data-au-row-key]');
  paced.ctx.auReconcileRows();
  const after = paced.dom.convo.querySelectorAll('[data-au-row-key]');
  assert.equal(after.length, before.length);
  assert.ok(after.every((el, i) => el === before[i]), 'existing row nodes are reused');
});

test('events arriving between paced passes land exactly where a single pass would put them', async () => {
  const whole = harness();
  whole.dom.doc.hidden = true;
  scene(whole, true);
  whole.ctx.auReconcileRows();

  const paced = harness();
  scene(paced, false);
  paced.ctx.auReconcileRows(); // bounded first pass, more queued
  Object.assign(paced.ctx.auEventsById, sceneEvents(true)); // the late ones arrive mid-pacing
  await tick();
  assert.equal(dump(paced), dump(whole));
});

test('a history reset between paced passes drops the stale rows and a refetch restores the same DOM', async () => {
  const whole = harness();
  whole.dom.doc.hidden = true;
  scene(whole, false);
  whole.ctx.auReconcileRows();

  const paced = harness();
  scene(paced, false);
  paced.ctx.auReconcileRows();
  assert.ok(rowCount(paced) > 0 && rowCount(paced) <= 120);
  paced.dom.doc.dispatchEvent({ type: 'ws-history-reset' });
  await tick();
  const stale = paced.dom.convo.querySelectorAll('[data-au-row-key]');
  assert.equal(stale.length, 0, 'no event row of the old epoch survives the reset');
  paced.ctx.auEventsById = sceneEvents(false);
  paced.ctx.auReconcileRows();
  await tick();
  assert.equal(dump(paced), dump(whole));
});

test('expanded disclosures and their nodes survive every paced pass', async () => {
  const h = harness();
  const s = scene(h, false);
  h.ctx.auReconcileRows();
  await tick();
  const start = h.dom.convo.querySelector('.au-sysrow') || h.dom.centries.querySelector('.au-sysrow');
  assert.ok(start, 'the session start row exists');
  for (const el of [start, s.turn1, s.turn2, s.d2, s.owners.compaction]) el.toggleAttribute('open', true);
  Object.assign(h.ctx.auEventsById, sceneEvents(true));
  h.ctx.auReconcileRows();
  await tick();
  assert.equal(h.dom.centries.querySelector('.au-sysrow') || h.dom.convo.querySelector('.au-sysrow'), start);
  for (const el of [start, s.turn1, s.turn2, s.d2, s.owners.compaction]) assert.equal(el.hasAttribute('open'), true);
  assert.ok(rowIds(s.turn2).includes('late-t'));
});

// --- attached call events: no re-insertion by later passes ---

function insertionCounter(dom) {
  const proto = dom.El.prototype, saved = proto.insertBefore, n = { inserts: 0, moves: 0 };
  proto.insertBefore = function (child, ref) {
    n.inserts++;
    if (child.parentNode) n.moves++;
    return saved.call(this, child, ref);
  };
  n.stop = () => { proto.insertBefore = saved; };
  return n;
}

test('attached call events are inserted once; later passes move none and a new event costs one insert', () => {
  const h = harness();
  const tools = mk(h.dom, 'DIV', 'au-tools', { 'data-entry': 'tools', 'data-at': stamp(1) });
  const c1 = mk(h.dom, 'DIV', 'au-row', { 'data-call': 'c1' });
  const c2 = mk(h.dom, 'DIV', 'au-row', { 'data-call': 'c2' });
  tools.appendChild(c1);
  tools.appendChild(c2);
  h.dom.centries.appendChild(tools);
  const ev = {};
  const add = (id, sec, call) => { ev[id] = { id, seq: Object.keys(ev).length + 1, kind: 'hook', at: stamp(sec), call_id: call }; };
  for (let i = 0; i < 5; i++) add('a' + i, 10 + i, 'c1');
  h.ctx.auEventsById = ev;
  const order = () => tools.children.map((el) => el.getAttribute('data-event-id') || el.getAttribute('data-call'));
  const count = insertionCounter(h.dom);
  try {
    h.ctx.auReconcileRows();
    assert.deepEqual(order(), ['c1', 'a0', 'a1', 'a2', 'a3', 'a4', 'c2']);
    count.inserts = count.moves = 0;
    h.ctx.auReconcileRows();
    assert.deepEqual([count.inserts, count.moves], [0, 0], 'a settled pass touches nothing');
    add('older', 9.5, 'c1');
    add('newer', 20, 'c1');
    count.inserts = count.moves = 0;
    h.ctx.auReconcileRows();
    assert.deepEqual([count.inserts, count.moves], [2, 0], 'one insert per new event, no moves');
    assert.deepEqual(order(), ['c1', 'older', 'a0', 'a1', 'a2', 'a3', 'a4', 'newer', 'c2']);
  } finally { count.stop(); }
});

// --- /audit/events paging yields ---

function pagedFetch() {
  const urls = [];
  const pages = [
    { events: [{ id: 'a', kind: 'thinking', at: stamp(1) }], before: 'p2', after: 'x', end: false },
    { events: [{ id: 'b', kind: 'thinking', at: stamp(0) }], before: 'p3', end: false },
    { events: [{ id: 'c', kind: 'thinking', at: stamp(-1) }], end: true }
  ];
  return { urls, fetch: async (url) => { urls.push(url); return auditPage(pages[urls.length - 1]); } };
}

test('a visible page yields to the next frame; a stalled frame falls back to the 64 ms timer', async () => {
  const f = pagedFetch(), clock = fakeClock();
  const h = harness(f.fetch, clock.api);
  const pending = h.ctx.auFetchInterval(stamp(-5), '', true);
  await tick();
  assert.equal(f.urls.length, 1, 'page two waits for the yield');
  assert.equal(clock.raf.length, 1);
  assert.deepEqual(clock.timers.map((t) => t.ms), [64]);
  clock.frame();
  await tick();
  assert.equal(f.urls.length, 2, 'the frame resolves the yield');
  assert.equal(clock.raf.length, 1, 'page two yields again');
  assert.equal(clock.timers.length, 1, 'and the first fallback timer was cleared');

  clock.advance(63);
  await tick();
  assert.equal(f.urls.length, 2, 'no frame, but 63 ms is not yet the fallback');
  clock.advance(1);
  await tick();
  assert.equal(f.urls.length, 3, 'the fallback resolves a stalled frame');
  const res = await pending;
  assert.equal(res.ok, true);
  assert.deepEqual(Object.keys(h.ctx.auEventsById).sort(), ['a', 'b', 'c']);
});

for (const mode of ['document hidden', 'docHidden()', 'shell hidden']) {
  test('a hidden page yields on a zero timer, never a frame (' + mode + ')', async () => {
    const f = pagedFetch(), clock = fakeClock();
    const extra = { ...clock.api };
    if (mode === 'docHidden()') extra.docHidden = () => true;
    if (mode === 'shell hidden') extra.shHidden = true;
    const h = harness(f.fetch, extra);
    if (mode === 'document hidden') h.dom.doc.hidden = true;
    const pending = h.ctx.auFetchInterval(stamp(-5), '', true);
    await tick();
    assert.equal(f.urls.length, 1);
    assert.equal(clock.raf.length, 0);
    assert.deepEqual(clock.timers.map((t) => t.ms), [0]);
    clock.advance(0);
    await tick();
    assert.equal(f.urls.length, 2);
    clock.advance(0);
    assert.equal((await pending).ok, true);
    assert.equal(f.urls.length, 3);
  });
}

test('docHidden() wins over a stale document.hidden', async () => {
  const f = pagedFetch(), clock = fakeClock();
  const h = harness(f.fetch, { ...clock.api, docHidden: () => false });
  h.dom.doc.hidden = true; // WKWebView can report a stale hidden flag
  h.ctx.auFetchInterval(stamp(-5), '', true);
  await tick();
  assert.equal(clock.raf.length, 1, 'treated as visible');
});

test('a gap reset that lands during the yield cancels the interval before the next page', async () => {
  const f = pagedFetch(), clock = fakeClock();
  const h = harness(f.fetch, clock.api);
  const pending = h.ctx.auFetchInterval(stamp(-5), '', true);
  await tick();
  assert.equal(f.urls.length, 1);
  assert.deepEqual(Object.keys(h.ctx.auEventsById), ['a'], 'page one is stored before the yield');
  h.dom.doc.dispatchEvent({ type: 'ws-history-reset' });
  clock.frame(); // the yield resolves after the reset
  const res = await pending;
  assert.equal(res.ok, false);
  assert.equal(f.urls.length, 1, 'page two is never requested');
  assert.deepEqual(Object.keys(h.ctx.auEventsById), [], 'nothing of the old epoch is kept');
});

test('the latest-after drain yields between pages and a reset during the yield stops it', async () => {
  const cursors = [];
  const clock = fakeClock();
  const h = harness(async (url) => {
    const cursor = new URL(url, 'http://fixture').searchParams.get('after');
    cursors.push(cursor);
    const n = Number(cursor);
    return auditPage({ events: [{ id: 'e' + n, kind: 'tool_call' }], after: String(n + 1) });
  }, clock.api);
  h.ctx.auLatestAfter = '0';
  const pending = h.ctx.auRefreshLatestAfter();
  await tick();
  assert.deepEqual(cursors, ['0'], 'the next page waits for the yield');
  clock.frame();
  await tick();
  assert.deepEqual(cursors, ['0', '1']);
  h.dom.doc.dispatchEvent({ type: 'ws-history-reset' });
  clock.frame();
  assert.equal((await pending).ok, false);
  assert.deepEqual(cursors, ['0', '1'], 'no page after the reset');
});

// --- RFC3339 parse cache ---

test('timestamp parse cache hands out independent copies, keeps ordering and stays bounded', () => {
  const { ctx } = harness();
  const a = ctx.auParseRFC3339Ns('2026-11-20T10:00:01.123456789Z');
  a.ms = 0; a.ns = 0; // a caller may mutate its copy
  const b = ctx.auParseRFC3339Ns('2026-11-20T10:00:01.123456789Z');
  assert.equal(b.ms, Date.UTC(2026, 10, 20, 10, 0, 1) + 123);
  assert.equal(b.ns, 456789);
  assert.equal(ctx.auParseRFC3339Ns('not a time'), null);
  assert.equal(ctx.auParseRFC3339Ns('not a time'), null);
  assert.equal(ctx.auParseRFC3339Ns(''), null);
  assert.equal(ctx.auCmpStrNs('2026-11-20T10:00:01Z', '2026-11-20T10:00:01.5Z'), -1);
  assert.equal(ctx.auCmpStrNs('2026-11-20T11:00:00+01:00', '2026-11-20T10:00:00Z'), 0);

  const fresh = harness().ctx, keep = stamp(1);
  for (let i = 1; i < 8192; i++) fresh.auParseRFC3339Ns(stamp(i));
  assert.equal(fresh.auParseCache.size, 8191);
  fresh.auParseRFC3339Ns(stamp(9000));
  assert.equal(fresh.auParseCache.size, 8192);
  fresh.auParseRFC3339Ns(stamp(9001)); // full: the oldest block goes, not everything
  const size = fresh.auParseCache.size;
  assert.ok(size > 4000 && size < 8192, 'trimmed, not cleared: ' + size);
  assert.equal(fresh.auParseCache.has(keep), false, 'the oldest entry was dropped');
  assert.equal(fresh.auParseCache.has(stamp(8000)), true, 'recent entries stay');
  for (let i = 0; i < 20000; i++) fresh.auParseRFC3339Ns(stamp(10000 + i));
  assert.ok(fresh.auParseCache.size <= 8192, 'bounded');
  assert.equal(ctx.auCmpStrNs(stamp(3), stamp(4)), -1);
});
