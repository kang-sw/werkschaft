// Re-entry pacing (ticket 261127 phase 2): a returning page can owe hundreds of
// audit rows and several /audit/events pages. The reconcile builds a bounded
// number of rows per pass and the interval fetch yields between pages; none of
// it may change the final rows, their order, or epoch cancellation.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const { makeFakeDOM } = require('./testdata/audit-rows-fake-dom.cjs');

const planSrc = fs.readFileSync(__dirname + '/assets/dashboard-audit-plan.js', 'utf8');
const rowsSrc = planSrc + fs.readFileSync(__dirname + '/assets/dashboard-audit-rows.js', 'utf8');
const auditPage = (page) => ({ ok: true, status: 200, async json() { return page; } });
const tick = () => new Promise(setImmediate);

// No setTimeout / requestAnimationFrame in the context: scheduling falls back
// to microtasks, so a test steps the controller deterministically.
function harness(fetchFn, extra) {
  const dom = makeFakeDOM();
  const ctx = {
    Date, Math, Number, String, Array, Object, JSON, Promise, Map, Set, isFinite, encodeURIComponent,
    fetch: fetchFn || (async () => auditPage({ events: [], end: true })), root: dom.rootEl, rid: 's1', doc: dom.doc,
    $(id) { return dom.doc.getElementById(id); },
    region() { return dom.rEntries; }, wsT(k) { return k; },
    window: { fetch: fetchFn, localStorage: { getItem() { return null; }, setItem() {} },
      WsAudit: { syncSelection() {}, fmtBytes(n) { return String(n); } } },
    ...extra
  };
  vm.createContext(ctx);
  vm.runInContext(rowsSrc.replace('    auInitialSync();', ''), ctx);
  return { ctx, dom };
}

const stamp = (sec) => new Date(Date.UTC(2026, 10, 20, 10, 0, 0) + sec * 1000).toISOString().replace('.000Z', 'Z');

function addTurn(dom, key, at) {
  const turn = new dom.El('DETAILS');
  turn.className = 'turnline';
  turn.setAttribute('data-entry', key);
  turn.setAttribute('data-at', at);
  const counts = new dom.El('SPAN');
  counts.className = 'turn-audit-counts';
  turn.appendChild(counts);
  const body = new dom.El('DIV');
  body.className = 'conv-audit-items';
  turn.appendChild(body);
  dom.centries.appendChild(turn);
  return turn;
}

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

const rowIds = (turn) => turn.querySelector('.conv-audit-items').children.map((r) => r.getAttribute('data-event-id'));
const rowCount = (h) => h.dom.convo.querySelectorAll('[data-au-row-key]').length;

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

test('budgeted passes end in exactly the rows and order of one unbounded pass', async () => {
  const paced = harness();
  const pt = backlog(paced, 90);
  paced.ctx.auReconcileRows();
  await tick();

  const whole = harness();
  whole.dom.doc.hidden = true; // a hidden page reconciles in one pass
  const wt = backlog(whole, 90);
  whole.ctx.auReconcileRows();
  assert.equal(rowCount(whole), 180);

  assert.deepEqual(rowIds(pt.t1), rowIds(wt.t1));
  assert.deepEqual(rowIds(pt.t2), rowIds(wt.t2));
  assert.equal(
    pt.t2.querySelector('.turn-audit-counts').textContent,
    wt.t2.querySelector('.turn-audit-counts').textContent);
  // A settled pass is a no-op: nothing is rebuilt.
  const before = paced.dom.convo.querySelectorAll('[data-au-row-key]');
  paced.ctx.auReconcileRows();
  const after = paced.dom.convo.querySelectorAll('[data-au-row-key]');
  assert.equal(after.length, before.length);
  assert.ok(after.every((el, i) => el === before[i]), 'existing row nodes are reused');
});

test('interval fetch yields once per page and a gap reset during the yield cancels it', async () => {
  const urls = [];
  const pages = [
    { events: [{ id: 'a', kind: 'thinking', at: stamp(1) }], before: 'p2', after: 'x', end: false },
    { events: [{ id: 'b', kind: 'thinking', at: stamp(0) }], before: 'p3', end: false },
    { events: [{ id: 'c', kind: 'thinking', at: stamp(-1) }], end: true }
  ];
  const h = harness(async (url) => { urls.push(url); return auditPage(pages[urls.length - 1]); });
  const done = await h.ctx.auFetchInterval(stamp(-5), '', true);
  assert.equal(done.ok, true);
  assert.equal(urls.length, 3);
  assert.deepEqual(Object.keys(h.ctx.auEventsById).sort(), ['a', 'b', 'c']);

  // A reset after page one lands while the controller yields: page two is
  // never requested and nothing from the stale epoch is kept.
  urls.length = 0;
  const h2 = harness(async (url) => { urls.push(url); return auditPage(pages[urls.length - 1]); });
  const pending = h2.ctx.auFetchInterval(stamp(-5), '', true);
  while (urls.length < 1) await tick();
  h2.dom.doc.dispatchEvent({ type: 'ws-history-reset' });
  const res = await pending;
  assert.equal(res.ok, false);
  assert.equal(urls.length, 1);
  assert.deepEqual(Object.keys(h2.ctx.auEventsById), []);
});

test('timestamp parse cache hands out independent copies and keeps ordering', () => {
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
  for (let i = 0; i < 9000; i++) ctx.auParseRFC3339Ns(stamp(i)); // past the bound
  assert.equal(ctx.auCmpStrNs(stamp(3), stamp(4)), -1);
});
