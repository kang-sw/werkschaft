const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

const { readAssetSource } = require('./testdata/asset-source.cjs');

const planSrc = fs.readFileSync(__dirname + '/assets/dashboard-audit-plan.js', 'utf8');
const rowsSrc = planSrc + readAssetSource('wsdashboard', 'dashboard-audit-rows.js');

function loadAuditRowsHelpers(wsTFn) {
  const ctx = {
    Date,
    Math,
    Number,
    String,
    Array,
    Object,
    JSON,
    Promise,
    isFinite,
    wsT: wsTFn || function wsT(key) {
      return key;
    }
  };
  ctx.sessionAfterPaint = f => f();
  vm.createContext(ctx);
  const ctrlIdx = rowsSrc.indexOf('  // Controller active only');
  assert.ok(ctrlIdx > 0, 'helper slice marker exists');
  vm.runInContext(rowsSrc.slice(0, ctrlIdx), ctx);
  return ctx;
}

const { makeFakeDOM } = require('./testdata/audit-rows-fake-dom.cjs');

test('auParseRFC3339Ns and auCmpNs order sub-millisecond timestamps and offsets accurately', () => {
  const h = loadAuditRowsHelpers();
  const a = h.auParseRFC3339Ns('2026-11-20T10:00:00.123456789Z');
  const b = h.auParseRFC3339Ns('2026-11-20T10:00:00.123456790Z');
  const c = h.auParseRFC3339Ns('2026-11-20T19:00:00.123456789+09:00');
  assert.ok(a && b && c);
  assert.equal(h.auCmpNs(a, b), -1);
  assert.equal(h.auCmpNs(b, a), 1);
  assert.equal(h.auCmpNs(a, c), 0);
  assert.equal(h.auParseRFC3339Ns('not-a-timestamp'), null);
});

test('auCmpAuditEvent breaks same-nanosecond ties numerically on seq then lexicographically on id', () => {
  const h = loadAuditRowsHelpers();
  const ts = '2026-11-20T10:00:00.000000100Z';
  assert.equal(h.auCmpAuditEvent({ at: ts, seq: 9, id: 'z' }, { at: ts, seq: 10, id: 'a' }), -1);
  assert.equal(h.auCmpAuditEvent({ at: ts, seq: 10, id: 'a' }, { at: ts, seq: 10, id: 'b' }), -1);
  assert.equal(h.auCmpAuditEvent({ at: ts, seq: 10, id: 'a' }, { at: ts, seq: 10, id: 'a' }), 0);
});

test('auIsHiddenAuditKind and auIsSessionStartEvent classify all audit kinds accurately', () => {
  const h = loadAuditRowsHelpers();
  for (const k of ['thinking', 'hook', 'system_reminder', 'subagent', 'compaction', 'system', 'other']) {
    assert.equal(h.auIsHiddenAuditKind(k), true, `expected ${k} to be hidden kind`);
  }
  for (const k of ['tool_call', 'tool_result', 'assistant_text', 'user_input', 'bogus']) {
    assert.equal(h.auIsHiddenAuditKind(k), false, `expected ${k} to not be hidden kind`);
  }
  assert.equal(h.auIsSessionStartEvent({ kind: 'system', subkind: 'system_prompt' }), true);
  assert.equal(h.auIsSessionStartEvent({ kind: 'system', subkind: 'session_start' }), true);
  assert.equal(h.auIsSessionStartEvent({ kind: 'system', subkind: 'system:init' }), true);
  assert.equal(h.auIsSessionStartEvent({ kind: 'system', subkind: 'rate_limit' }), false);
  assert.equal(h.auIsSessionStartEvent({ kind: 'hook', subkind: 'system_prompt' }), false);
});

test('auInterleavePlan attaches matching call_ids, falls back orphans chronologically, and anchors sysStart', () => {
  const h = loadAuditRowsHelpers();
  const entries = [
    { el: 'E1', key: 'k1', at: '2026-11-20T10:00:01Z' },
    { el: 'E2', key: 'k2', at: '2026-11-20T10:00:05Z' }
  ];
  const renderedCallIds = { c1: true };
  const events = [
    { id: 'e-attached', seq: 5, kind: 'hook', at: '2026-11-20T10:00:02Z', call_id: 'c1' },
    { id: 'e-orphan', seq: 6, kind: 'other', at: '2026-11-20T10:00:03Z', call_id: 'c-missing' },
    { id: 'e-sys-eq', seq: 1, kind: 'system', subkind: 'system_prompt', at: '2026-11-20T10:00:01Z' },
    { id: 'e-tail', seq: 8, kind: 'compaction', at: '2026-11-20T10:00:08Z' },
    { id: 'e-non-hidden', seq: 2, kind: 'tool_call', at: '2026-11-20T10:00:02Z', call_id: 'c1' }
  ];
  const plan = h.auInterleavePlan(entries, events, renderedCallIds);
  assert.deepEqual(Array.from(plan.attached.c1.map((e) => e.id)), ['e-attached']);
  assert.deepEqual(Array.from(plan.standalone.map((s) => [s.event.id, s.sysStart, s.beforeIndex])), [
    ['e-sys-eq', true, 0],
    ['e-orphan', false, 1],
    ['e-tail', false, 2]
  ]);
});

test('controller executes (607)/(681) paging, open-below oldest, 410 reset, 503 retry, and scoped J/K/Enter keys', async () => {
  const dom = makeFakeDOM();
  const e1 = new dom.El('DIV');
  e1.setAttribute('data-entry', 'k2');
  e1.setAttribute('data-at', '2026-11-20T10:00:02Z');
  const tools = new dom.El('DIV');
  tools.className = 'au-tools';
  tools.setAttribute('data-entry', 'k3');
  tools.setAttribute('data-at', '2026-11-20T10:00:03Z');
  const calls = new dom.El('OL');
  calls.className = 'au-calls';
  const r1 = new dom.El('LI');
  r1.className = 'au-row au-done';
  r1.setAttribute('data-call', 'c1');
  const call = new dom.El('DETAILS');
  call.className = 'au-call-details';
  call.appendChild(r1);
  call.appendChild(itemsSlot(dom));
  calls.appendChild(call);
  tools.appendChild(calls);
  dom.centries.appendChild(e1);
  dom.centries.appendChild(tools);
  const turn = addTurn(dom, 'k4', '2026-11-20T10:00:03.500Z');

  const fetched = [];
  const opened = [];
  let mode = 'normal';

  const fetchFn = async (url) => {
        fetched.push(url);
        if (mode === '503') return { ok: false, status: 503, async json() { return {}; } };
        if (mode === '410' && url.includes('after=')) return { ok: false, status: 410, async json() { return {}; } };
        if (url.includes('until=2026-11-20T10%3A00%3A01Z')) {
          return {
            ok: true, status: 200,
            async json() {
              return {
                events: [{ id: 'ev-sys', seq: 1, kind: 'system', subkind: 'system_prompt', at: '2026-11-20T10:00:00Z' }],
                end: true
              };
            }
          };
        }
        if (url.includes('until=2026-11-20T10%3A00%3A02Z')) {
          return {
            ok: true, status: 200,
            async json() {
              return {
                events: [{ id: 'ev-think', seq: 3, kind: 'thinking', at: '2026-11-20T10:00:01.500000000Z', title: 'thought' }],
                end: true
              };
            }
          };
        }
        if (url.includes('after=cur2')) return { ok: true, status: 200, async json() { return { events: [], after: 'cur2' }; } };
        if (url.includes('after=cur1')) {
          return {
            ok: true, status: 200,
            async json() {
              return {
                events: [{ id: 'ev-other', seq: 9, kind: 'other', at: '2026-11-20T10:00:04Z', title: 'raw item' }],
                after: 'cur2', end: true
              };
            }
          };
        }
        return {
          ok: true, status: 200,
          async json() {
            return {
              events: [{ id: 'ev-hook', seq: 4, kind: 'hook', at: '2026-11-20T10:00:03Z', call_id: 'c1', subkind: 'PreToolUse' }],
              after: 'cur1', end: true
            };
          }
        };
      };

  const ctx = {
    Date, Math, Number, String, Array, Object, JSON, Promise, isFinite,
    encodeURIComponent,
    fetch: fetchFn,
    root: dom.rootEl,
    rid: 's1',
    doc: dom.doc,
    $(id) { return dom.doc.getElementById(id); },
    region(name) { return name === 'entries' ? dom.rEntries : null; },
    wsT(k) { return k; },
    CustomEvent: function CustomEvent(type, init) { this.type = type; this.detail = (init || {}).detail || {}; },
    window: {
      getSelection() { return { isCollapsed: true }; },
      fetch: fetchFn
    }
  };
  ctx.window.WsAudit = {
    fmtBytes: (n) => `${n} B`,
    openCall(id) { opened.push(['call', id]); },
    openEvent(id, opts) { opened.push(['event', id, opts && opts.tab]); },
    visibleRows() { return dom.centries.querySelectorAll('.au-row[data-call], .au-hid[data-event-id], .au-sysrow .au-hid[data-event-id]'); },
    syncSelection() {}
  };
  ctx.sessionAfterPaint = f => f();
  vm.createContext(ctx);
  vm.runInContext(rowsSrc, ctx);

  // Allow initial queued sync to complete
  await new Promise((r) => setTimeout(r, 20));
  assert.ok(fetched[0].includes('since=2026-11-20T10%3A00%3A02Z') && !fetched[0].includes('until='));
  assert.ok(dom.centries.querySelector('.au-call-details .conv-audit-items .au-hid[data-event-id="ev-hook"]'));

  // Older history page arrives with end: true -> fetches [T1, T2) AND open-below [, T1)
  const e0 = new dom.El('DIV');
  e0.setAttribute('data-entry', 'k1');
  e0.setAttribute('data-at', '2026-11-20T10:00:01Z');
  dom.centries.insertBefore(e0, e1);
  dom.doc.dispatchEvent({ type: 'ws-history-page', detail: { prevOldestAt: '2026-11-20T10:00:02Z', oldestAt: '2026-11-20T10:00:01Z', end: true, empty: false } });
  await new Promise((r) => setTimeout(r, 20));
  assert.ok(fetched.some((u) => u.includes('since=2026-11-20T10%3A00%3A01Z') && u.includes('until=2026-11-20T10%3A00%3A02Z')));
  assert.ok(fetched.some((u) => !u.includes('since=') && u.includes('until=2026-11-20T10%3A00%3A01Z')));
  assert.ok(dom.centries.querySelector('.au-sysrow .au-hid[data-event-id="ev-sys"]'));
  assert.ok(turn.querySelector('.au-hid[data-event-id="ev-think"]'));

  // 503 preserves cur1 for subsequent retry; 410 resets once and recovers
  mode = '503';
  dom.doc.dispatchEvent({ type: 'ws-entries-merged', detail: { oldestAt: '2026-11-20T10:00:01Z', empty: false } });
  await new Promise((r) => setTimeout(r, 20));
  mode = 'normal';
  dom.doc.dispatchEvent({ type: 'ws-entries-merged', detail: { oldestAt: '2026-11-20T10:00:01Z', empty: false } });
  await new Promise((r) => setTimeout(r, 20));
  assert.ok(fetched.filter((u) => u.includes('after=cur1')).length >= 2, '503 kept after=cur1 for retry');
  assert.ok(dom.centries.querySelector('.au-hid[data-event-id="ev-other"]'));

  mode = '410';
  dom.doc.dispatchEvent({ type: 'ws-entries-merged', detail: { oldestAt: '2026-11-20T10:00:01Z', empty: false } });
  await new Promise((r) => setTimeout(r, 20));
  assert.ok(fetched.some((u) => u.includes('after=cur2')), '410 triggered once then reset from floor');

  // No filter bar is drawn: every kind of hidden-event row stays in the stream.
  assert.equal(dom.convo.querySelector('.au-bar'), null);
  assert.equal(dom.centries.querySelector('.au-hid[data-event-id="ev-think"]').classList.contains('au-kind-hidden'), false);

  // Scoped J/K/Enter: ignores outside containers (.au-win, #composer)
  const composer = new dom.El('DIV');
  composer.id = 'composer';
  const composerBtn = new dom.El('BUTTON');
  composer.appendChild(composerBtn);
  dom.doc.dispatchEvent({ type: 'keydown', key: 'j', target: composerBtn, preventDefault() { throw new Error('must not fire in #composer'); } });

  dom.doc.dispatchEvent({ type: 'keydown', key: 'j', target: dom.convo, preventDefault() {} });
  const initEl = dom.centries.querySelector('.au-sysrow .au-hid');
  assert.equal(initEl.focused, true);
  dom.doc.dispatchEvent({ type: 'keydown', key: 'j', target: initEl, preventDefault() {} });
  assert.equal(r1.focused, true);
  dom.doc.dispatchEvent({ type: 'keydown', key: 'j', target: r1, preventDefault() {} });
  const hookEl = dom.centries.querySelector('.au-hid[data-event-id="ev-hook"]');
  assert.equal(hookEl.focused, true);
  dom.doc.dispatchEvent({ type: 'keydown', key: 'j', target: hookEl, preventDefault() {} });
  const thinkEl = turn.querySelector('.au-hid[data-event-id="ev-think"]');
  assert.equal(thinkEl.focused, true);
  dom.doc.dispatchEvent({ type: 'keydown', key: 'j', target: thinkEl, preventDefault() {} });
  const otherEl = dom.centries.querySelector('.au-hid[data-event-id="ev-other"]');
  assert.equal(otherEl.focused, true);
  dom.doc.dispatchEvent({ type: 'keydown', key: 'Enter', target: otherEl, preventDefault() {} });
  assert.deepEqual(opened[opened.length - 1], ['event', 'ev-other', 'raw']);

  // Audit rows end in the tool/mail right column: span.row-time.au-right holding
  // the time and an empty .au-tok spacer, so timestamps share one right axis.
  for (const row of [hookEl, thinkEl, otherEl]) {
    const id = row.getAttribute('data-event-id');
    const right = row.children[row.children.length - 1];
    assert.equal(right.tagName, 'SPAN', `${id}: right column is a span`);
    assert.ok(right.classList.contains('row-time') && right.classList.contains('au-right'), `${id}: right column is .row-time.au-right`);
    assert.deepEqual(right.children.map((c) => c.tagName), ['TIME', 'SPAN'], `${id}: right column holds time then spacer`);
    const [time, tok] = right.children;
    assert.equal(time.className, '', `${id}: inner time carries no .row-time`);
    assert.ok(time.getAttribute('datetime') && time.getAttribute('data-ms'), `${id}: time keeps datetime and data-ms`);
    assert.equal(tok.className, 'au-tok', `${id}: spacer is a bare .au-tok`);
    assert.equal(tok.textContent, '', `${id}: spacer is empty`);
  }
  // Session-start .au-sysrow summaries keep the bare time.row-time without a spacer.
  const sysSum = dom.centries.querySelector('.au-sysrow').children[0];
  assert.equal(sysSum.tagName, 'SUMMARY');
  const sysTime = sysSum.children[sysSum.children.length - 1];
  assert.equal(sysTime.tagName, 'TIME');
  assert.equal(sysTime.className, 'row-time');
  assert.equal(sysSum.querySelector('.au-right'), null);
  assert.equal(sysSum.querySelector('.au-tok'), null);
});


function raceRowsHarness(fetchFn, wsTFn) {
  const dom = makeFakeDOM();
  const ctx = {
    Date, Math, Number, String, Array, Object, JSON, Promise, isFinite, encodeURIComponent,
    fetch: fetchFn, root: dom.rootEl, rid: 's1', doc: dom.doc,
    $(id) { return dom.doc.getElementById(id); },
    region() { return dom.rEntries; }, wsT: wsTFn || ((k) => k),
    window: { fetch: fetchFn, localStorage: { getItem() { return null; }, setItem() {} },
      WsAudit: { syncSelection() {}, fmtBytes(n) { return String(n); } } }
  };
  ctx.sessionAfterPaint = f => f();
  vm.createContext(ctx);
  const auditSrc = readAssetSource('wsdashboard', 'dashboard-audit.js');
  vm.runInContext(auditSrc.slice(auditSrc.indexOf('  function auIsResultSummary('),
    auditSrc.indexOf('  function auAutoEventTab(')), ctx);
  vm.runInContext(rowsSrc.replace('    auInitialSync();', ''), ctx);
  return { ctx, dom };
}
const auditPage = (page) => ({ ok: true, status: 200, async json() { return page; } });

test('gap reset invalidates pending interval and refetches displayed coverage', async () => {
  let finish;
  const urls = [];
  const { ctx, dom } = raceRowsHarness((url) => {
    urls.push(url);
    if (urls.length === 1) return new Promise((resolve) => { finish = resolve; });
    return Promise.resolve(auditPage({ events: [], after: 'fresh', end: true }));
  });
  ctx.auLatestAfter = 'stale'; ctx.auCoveredSince = 'old';
  ctx.auOpenBelowDone = ctx.auUnboundedDone = ctx.auReset410Done = true;
  const pending = ctx.auFetchInterval('old', '', true);
  dom.doc.dispatchEvent({ type: 'ws-history-reset' });
  assert.equal(ctx.auLatestAfter, '');
  assert.equal(ctx.auCoveredSince, '');
  assert.equal(ctx.auOpenBelowDone, false);
  assert.equal(ctx.auUnboundedDone, false);
  assert.equal(ctx.auReset410Done, false);
  finish(auditPage({ events: [{ id: 'stale', kind: 'thinking' }], after: 'stale', end: true }));
  assert.equal((await pending).ok, false);
  assert.equal(ctx.auEventsById.stale, undefined);
  dom.doc.dispatchEvent({ type: 'ws-entries-merged', detail: { oldestAt: '2026-11-20T10:00:02Z' } });
  await ctx.auFetchQueue;
  assert.match(urls[1], /since=/);
  assert.doesNotMatch(urls[1], /include_archived=0/);
  assert.doesNotMatch(urls[1], /after=/);
  assert.equal(ctx.auLatestAfter, 'fresh');
});

test('page two 503 leaves interval uncommitted and next merge retries full interval', async () => {
  const urls = [];
  let fail = true;
  const { ctx, dom } = raceRowsHarness(async (url) => {
    urls.push(url);
    if (url.includes('before=older')) {
      if (fail) return { ok: false, status: 503 };
      return auditPage({ events: [], end: true });
    }
    if (url.includes('after=')) return auditPage({ events: [], after: 'latest' });
    return auditPage({ events: [], before: 'older', after: 'latest', end: false });
  });
  const merge = () => dom.doc.dispatchEvent({ type: 'ws-entries-merged', detail: { oldestAt: '2026-11-20T10:00:02Z' } });
  merge(); await ctx.auFetchQueue;
  assert.equal(ctx.auLatestAfter, '');
  assert.equal(ctx.auCoveredSince, '');
  fail = false;
  merge(); await ctx.auFetchQueue;
  assert.match(urls[2], /since=/);
  assert.doesNotMatch(urls[2], /after=|before=/);
  assert.equal(ctx.auLatestAfter, 'latest');
  assert.equal(ctx.auCoveredSince, '2026-11-20T10:00:02Z');
});

test('live refresh drains reconnect backlog beyond 200 events', async () => {
  const cursors = [];
  const { ctx } = raceRowsHarness(async (url) => {
    assert.equal(new URL(url, 'http://fixture').searchParams.get('include_archived'), '0');
    const cursor = new URL(url, 'http://fixture').searchParams.get('after');
    cursors.push(cursor);
    const n = Number(cursor);
    return auditPage({ events: n < 2 ? Array.from({ length: 200 }, (_, i) => ({ id: n + '-' + i, kind: 'tool_call' })) : [],
      after: String(n < 2 ? n + 1 : n) });
  });
  ctx.auLatestAfter = '0';
  await ctx.auRefreshLatestAfter();
  assert.deepEqual(cursors, ['0', '1', '2']);
  assert.equal(ctx.auLatestAfter, '2');
});


test('history end continuation cannot start open-below work after a gap reset', async () => {
  const t1 = '2026-11-20T10:00:01Z', t2 = '2026-11-20T10:00:02Z';
  let finish;
  const urls = [];
  const { ctx, dom } = raceRowsHarness((url) => {
    urls.push(url);
    return new Promise((resolve) => { finish = resolve; });
  });
  ctx.auCoveredSince = t2;
  dom.doc.dispatchEvent({ type: 'ws-history-page', detail: { oldestAt: t1, end: true } });
  const savedQueue = ctx.auFetchQueue;
  while (!finish) await new Promise((r) => setTimeout(r, 0));
  assert.equal(new URL(urls[0], 'http://fixture').searchParams.get('until'), t2);
  dom.doc.dispatchEvent({ type: 'ws-history-reset' });
  finish(auditPage({ events: [{ id: 'pre-reset', kind: 'thinking', at: t1 }], end: true }));
  await savedQueue;
  assert.equal(urls.length, 1, 'no open-below until=T1 request escapes the old epoch');
  assert.equal(ctx.auEventsById['pre-reset'], undefined);
  assert.equal(ctx.auOpenBelowDone, false);
  assert.equal(ctx.auCoveredSince, '');
});

test('history end still opens below an already covered interval', async () => {
  const t1 = '2026-11-20T10:00:01Z';
  const urls = [];
  const { ctx, dom } = raceRowsHarness(async (url) => {
    urls.push(url);
    return auditPage({ events: [], end: true });
  });
  ctx.auCoveredSince = t1;
  dom.doc.dispatchEvent({ type: 'ws-history-page', detail: { oldestAt: t1, end: true } });
  await ctx.auFetchQueue;
  assert.equal(urls.length, 1);
  assert.equal(new URL(urls[0], 'http://fixture').searchParams.get('until'), t1);
  assert.equal(ctx.auOpenBelowDone, true);
});

function itemsSlot(dom) {
  const body = new dom.El('DIV');
  body.className = 'conv-audit-items';
  return body;
}

function addTurn(dom, key, at) {
  const turn = new dom.El('DETAILS');
  turn.className = 'turnline';
  turn.setAttribute('data-entry', key);
  turn.setAttribute('data-at', at);
  turn.setAttribute('data-turn-start', '2026-11-20T10:00:00Z');
  const sum = new dom.El('SUMMARY');
  sum.className = 'conv-row';
  const content = new dom.El('SPAN');
  content.className = 'row-content';
  const counts = new dom.El('SPAN');
  counts.className = 'turn-audit-counts';
  content.appendChild(counts);
  sum.appendChild(content);
  turn.appendChild(sum);
  turn.appendChild(itemsSlot(dom));
  dom.centries.appendChild(turn);
  return turn;
}

function turnFixture(finished = true, fetch = async () => auditPage({ events: [], end: true }), wsTFn) {
  const { ctx, dom } = raceRowsHarness(fetch, wsTFn);
  const at = (seconds) => '2026-11-20T10:00:' + String(seconds).padStart(2, '0') + 'Z';
  const tools = new dom.El('DIV');
  tools.className = 'au-tools';
  tools.setAttribute('data-entry', 'tools');
  tools.setAttribute('data-at', at(10));
  const call = new dom.El('DETAILS');
  call.className = 'au-call-details';
  const summary = new dom.El('SUMMARY');
  summary.className = 'au-row';
  summary.setAttribute('data-call', 'c1');
  summary.textContent = 'Read';
  call.appendChild(summary);
  call.appendChild(itemsSlot(dom));
  tools.appendChild(call);
  dom.centries.appendChild(tools);
  const turn = finished ? addTurn(dom, 'turn', at(20)) : null;
  function owner(kind, seconds, callId) {
    const el = new dom.El('DETAILS');
    el.setAttribute('data-audit-owner', kind);
    if (callId) el.setAttribute('data-approval-call', callId);
    el.setAttribute('data-at', at(seconds));
    el.appendChild(itemsSlot(dom));
    dom.convo.appendChild(el);
    return el;
  }
  const events = {};
  ctx.auEventsById = events;
  function add(id, seq, kind, seconds, extra) {
    events[id] = { id, seq, kind, at: at(seconds), ...extra };
  }
  return { ctx, dom, at, call, turn, owner, add };
}

function countDomOps(dom, fn) {
  const proto = dom.El.prototype;
  const names = ['appendChild', 'insertBefore', 'removeChild', 'setAttribute', 'toggleAttribute'];
  const saved = {};
  let ops = 0;
  for (const n of names) {
    saved[n] = proto[n];
    proto[n] = function (...a) { ops++; return saved[n].apply(this, a); };
  }
  const tc = Object.getOwnPropertyDescriptor(proto, 'textContent');
  Object.defineProperty(proto, 'textContent', { configurable: true, get: tc.get, set(v) { ops++; tc.set.call(this, v); } });
  try { fn(); } finally {
    for (const n of names) proto[n] = saved[n];
    Object.defineProperty(proto, 'textContent', tc);
  }
  return ops;
}

function rowById(dom, id) {
  return dom.convo.querySelector('.au-hid[data-event-id="' + id + '"]');
}

test('audit counterparts stay in their owning disclosures and the finished turn orders the remaining events', () => {
  const f = turnFixture();
  const compact = f.owner('compaction', 14);
  const approval = f.owner('approval', 5, 'c1');
  const completion = f.owner('subagent', 17);
  f.add('prompt', 1, 'system', 1, { subkind: 'init', out_bytes: 20 });
  f.add('thinking', 2, 'thinking', 2);
  f.add('hook', 3, 'hook', 3, { parent_id: 'c1' });
  f.add('request', 4, 'system', 5, { subkind: 'control_request:can_use_tool', call_id: 'c1' });
  f.add('start', 5, 'tool_call', 6, { call_id: 'c1' });
  f.add('task-start', 6, 'subagent', 7, { subkind: 'task_started', agent_id: 'a1' });
  f.add('progress', 7, 'system', 8, { subkind: 'tool_progress', call_id: 'c1' });
  f.add('orphan-progress', 8, 'other', 9, { subkind: 'tool_progress' });
  f.add('reminder', 9, 'system_reminder', 12);
  f.add('compact', 10, 'compaction', 14);
  f.add('task-end', 11, 'subagent', 17, { subkind: 'task_notification', agent_id: 'a1' });
  f.ctx.auReconcileRows();

  const ids = (root) => root.querySelector('.conv-audit-items').children.map((row) => row.getAttribute('data-event-id'));
  assert.deepEqual(ids(f.dom.convo.querySelector('.au-sysrow')), ['prompt']);
  assert.deepEqual(ids(f.call), ['hook', 'progress']);
  assert.deepEqual(ids(compact), ['compact']);
  assert.deepEqual(ids(approval), ['request']);
  assert.deepEqual(ids(completion), ['task-start', 'task-end']);
  assert.deepEqual(ids(f.turn), ['thinking', 'reminder']);
  assert.equal(f.turn.querySelector('.au-turn-tool'), null, 'inline entries are not duplicated inside the turn fold');
  assert.equal(f.turn.querySelector('.turn-audit-counts').textContent,
    'js.audit.kind.system 2 · js.audit.kind.hook 1 · js.audit.kind.reminder 1 · js.audit.kind.thinking 1 · js.audit.kind.subagent 2 · js.audit.kind.compaction 1');
  assert.equal(rowById(f.dom, 'orphan-progress'), null);
  assert.equal(f.dom.centries.querySelectorAll('.au-run').length, 0);
});

test('Antigravity approval audit requests pair with the live owner by call ID', () => {
  const f = turnFixture(false);
  const sameTime = f.owner('approval', 5, 'another-call');
  const approval = f.owner('approval', 9, 'c1');
  f.add('agy-request', 1, 'system', 5, {
    subkind: 'request:session/request_permission', call_id: 'c1'
  });
  f.ctx.auReconcileRows();

  assert.equal(sameTime.querySelector('.conv-audit-items').children.length, 0);
  assert.equal(rowById(f.dom, 'agy-request')?.parentNode, approval.querySelector('.conv-audit-items'));
});

for (const failedPart of ['bundle', 'body']) {
  test('reopening the inline audit preview retries a failed HTTP ' + failedPart, async () => {
    const bundle = '/s/s1/audit/events?call=c1&include_archived=0';
    const body = '/s/s1/audit/event/in1?part=in&len=4096';
    const calls = [];
    let finishFailure;
    const f = turnFixture(false, async url => {
      calls.push(url);
      if (!finishFailure && url === (failedPart === 'bundle' ? bundle : body)) {
        return new Promise(resolve => { finishFailure = resolve; });
      }
      if (url === bundle) return auditPage({ call: { id: 'in1', in_bytes: 5 }, events: [] });
      assert.equal(url, body);
      return auditPage({ data: 'input', end: true });
    });
    function toggle(open) {
      f.call.toggleAttribute('open', open);
      f.dom.doc.dispatchEvent({ type: 'toggle', target: f.call });
    }
    const settle = () => new Promise(setImmediate);

    toggle(true);
    await settle();
    assert.equal(typeof finishFailure, 'function');
    const beforeRetry = calls.slice();
    toggle(false);
    toggle(true);
    assert.deepEqual(calls, beforeRetry);
    finishFailure({ ok: false, status: 503 });
    await settle();
    assert.equal(f.call.querySelector('.au-call-input'), null);

    toggle(false);
    toggle(true);
    await settle();
    assert.deepEqual(calls, [...beforeRetry, bundle, body]);
    assert.equal(f.call.querySelector('.au-call-input')?.textContent, 'input');

    toggle(false);
    toggle(true);
    await settle();
    assert.deepEqual(calls, [...beforeRetry, bundle, body]);
  });
}

test('retry detail leaves the live badge and counts under the finished turn on recovery', () => {
  const f = turnFixture(false);
  const retry = f.owner('retry', 13);
  f.add('retry-old', 1, 'system', 12, { subkind: 'api_retry' });
  f.add('retry-live', 2, 'system', 13, { subkind: 'api_retry' });
  f.ctx.auReconcileRows();
  const live = rowById(f.dom, 'retry-live');
  assert.equal(live.parentNode, retry.querySelector('.conv-audit-items'));
  assert.equal(rowById(f.dom, 'retry-old').parentNode, f.dom.centries);
  f.dom.convo.removeChild(retry);
  const turn = addTurn(f.dom, 'turn', f.at(20));
  f.ctx.auReconcileRows();
  assert.equal(f.dom.convo.querySelector('[data-audit-owner="retry"]'), null);
  assert.equal(turn.querySelectorAll('[data-kind="system"]').length, 2);
  assert.equal(turn.querySelector('.turn-audit-counts').textContent, 'js.audit.kind.system 2');
});

test('pi auto_retry rows join the live retry badge like api_retry', () => {
  const h = loadAuditRowsHelpers();
  for (const subkind of ['api_retry', 'auto_retry_start', 'auto_retry_end']) {
    assert.equal(h.auEventOwnerKind({ kind: 'system', subkind }), 'retry', `expected ${subkind} to own retry`);
  }
  const f = turnFixture(false);
  const retry = f.owner('retry', 13);
  f.add('pi-retry-old', 1, 'system', 12, { subkind: 'auto_retry_start' });
  f.add('pi-retry-live', 2, 'system', 13, { subkind: 'auto_retry_start' });
  f.ctx.auReconcileRows();
  assert.equal(rowById(f.dom, 'pi-retry-live').parentNode, retry.querySelector('.conv-audit-items'));
  assert.equal(rowById(f.dom, 'pi-retry-old').parentNode, f.dom.centries);
});

test('pi notify, summarization retries, and context-floor advisories stay inline and counted', () => {
  const f = turnFixture();
  f.add('notify', 1, 'system', 4, { subkind: 'notify' });
  f.add('sum-sched', 2, 'system', 5, { subkind: 'summarization_retry_scheduled' });
  f.add('sum-start', 3, 'system', 6, { subkind: 'summarization_retry_attempt_start' });
  f.add('floor-high', 4, 'system', 7, { subkind: 'compaction_floor_high' });
  f.add('floor-warn', 5, 'system', 8, { subkind: 'compaction_floor_warning' });
  f.add('noise', 6, 'system', 9, { subkind: 'unknown_system_subtype' });
  f.ctx.auReconcileRows();
  const items = f.turn.querySelector('.conv-audit-items');
  for (const id of ['notify', 'sum-sched', 'sum-start', 'floor-high', 'floor-warn']) {
    assert.equal(rowById(f.dom, id)?.parentNode, items, `expected ${id} inline under the turn`);
  }
  assert.equal(rowById(f.dom, 'noise'), null);
  assert.equal(f.turn.querySelector('.turn-audit-counts').textContent, 'js.audit.kind.system 5');
});

test('new audit events update the keyed turn disclosure without structural churn', () => {
  const f = turnFixture();
  f.add('s1', 1, 'system', 12);
  f.add('t1', 2, 'thinking', 13);
  f.ctx.auReconcileRows();
  const sum = f.turn.querySelector('.turn-audit-counts');
  const retained = rowById(f.dom, 't1');
  assert.equal(countDomOps(f.dom, () => f.ctx.auReconcileRows()), 0);
  f.turn.setAttribute('open', '');
  f.add('s2', 3, 'system', 14);
  const ops = countDomOps(f.dom, () => f.ctx.auReconcileRows());
  // Budget covers one row build (including its right-column span + .au-tok spacer) and one label.
  assert.ok(ops <= 23, 'one event and one label cost ' + ops + ' DOM writes');
  assert.equal(rowById(f.dom, 't1'), retained);
  assert.equal(sum.textContent, 'js.audit.kind.system 2 · js.audit.kind.thinking 1');
  assert.equal(f.turn.hasAttribute('open'), true);
  assert.equal(countDomOps(f.dom, () => f.ctx.auReconcileRows()), 0);
});

// A fixture audit store behind the real /audit/events selection: the filter
// (kinds, since <= at < until) first, then the cursor and n, newest page when
// no cursor, oldest-first events, before/after naming the page's ends.
function simAuditFetch(store, log) {
  return async (url) => {
    log.push(url);
    const q = new URL(url, 'http://fixture').searchParams;
    const n = Number(q.get('n') || 100);
    const kinds = q.get('kinds') ? q.get('kinds').split(',') : null;
    const since = q.get('since') ? Date.parse(q.get('since')) : null;
    const until = q.get('until') ? Date.parse(q.get('until')) : null;
    const sel = [];
    store.forEach((ev, i) => {
      const at = Date.parse(ev.at);
      if (kinds && !kinds.includes(ev.kind)) return;
      if (since !== null && at < since) return;
      if (until !== null && at >= until) return;
      sel.push(i);
    });
    const posOf = (id) => store.findIndex((e) => e.id === id);
    let start, stop;
    if (q.get('before')) { stop = sel.filter((i) => i < posOf(q.get('before'))).length; start = Math.max(stop - n, 0); }
    else if (q.get('after')) { start = sel.filter((i) => i <= posOf(q.get('after'))).length; stop = Math.min(start + n, sel.length); }
    else { stop = sel.length; start = Math.max(stop - n, 0); }
    const idx = sel.slice(start, stop);
    return auditPage({ events: idx.map((i) => store[i]), before: idx.length ? store[idx[0]].id : '',
      after: idx.length ? store[idx[idx.length - 1]].id : '', end: start === 0 });
  };
}

const boundBase = Date.parse('2026-11-20T00:00:00Z');
const boundAt = (sec) => new Date(boundBase + sec * 1000).toISOString().replace('.000Z', 'Z');
function boundStore(oldCount, spanCount) {
  const store = [];
  const kinds = ['system', 'thinking', 'hook', 'subagent'];
  for (let i = 0; i < oldCount; i++) store.push({ id: 'old-' + i, seq: i, kind: kinds[i % 4], at: boundAt(i) });
  for (let i = 0; i < spanCount; i++) store.push({ id: 'span-' + i, seq: oldCount + i, kind: kinds[i % 4], at: boundAt(100000 + i) });
  return store;
}
function boundEntries(dom, firstAt) {
  const t0 = Date.parse(firstAt);
  for (let i = 0; i < 3; i++) {
    const el = new dom.El('DIV');
    el.setAttribute('data-entry', 'k' + i);
    el.setAttribute('data-at', new Date(t0 + i * 60000).toISOString().replace('.000Z', 'Z'));
    dom.centries.appendChild(el);
  }
}
const urlParams = (u) => new URL(u, 'http://fixture').searchParams;

test('history end with a short covered span fetches the span and one page below, not the whole older store', async () => {
  const store = boundStore(5000, 30);
  const urls = [];
  const { ctx, dom } = raceRowsHarness(simAuditFetch(store, urls));
  const first = boundAt(100000);
  boundEntries(dom, first);
  dom.doc.dispatchEvent({ type: 'ws-history-page', detail: { oldestAt: first, end: true } });
  await ctx.auFetchQueue;
  const stored = Object.keys(ctx.auEventsById).length;
  assert.ok(urls.length <= 3, 'requests: ' + urls.length);
  assert.ok(stored <= 30 + 200, 'stored events: ' + stored);
  assert.equal(ctx.auOpenBelowDone, true);
  assert.equal(ctx.auCoveredSince, first);
});

test('an oversized covered span stops at the page cap and records the floor it reached', async () => {
  const store = boundStore(0, 6000);
  const urls = [];
  const { ctx, dom } = raceRowsHarness(simAuditFetch(store, urls));
  const first = boundAt(100000);
  boundEntries(dom, first);
  dom.doc.dispatchEvent({ type: 'ws-entries-merged', detail: { oldestAt: first } });
  await ctx.auFetchQueue;
  assert.ok(urls.length <= 10, 'requests: ' + urls.length);
  assert.ok(Object.keys(ctx.auEventsById).length <= 2000);
  const floor = ctx.auCoveredSince;
  assert.ok(floor && ctx.auCmpStrNs(floor, first) > 0, 'covered floor moved up to ' + floor);
  const lowest = Object.values(ctx.auEventsById).map((e) => e.at).sort()[0];
  assert.equal(floor, lowest, 'floor is the oldest fetched event');
});

test('entries without a date fetch one newest page, never the whole store', async () => {
  const store = boundStore(5000, 0);
  const urls = [];
  const { ctx, dom } = raceRowsHarness(simAuditFetch(store, urls));
  dom.doc.dispatchEvent({ type: 'ws-history-page', detail: { oldestAt: '', end: true, empty: true } });
  await ctx.auFetchQueue;
  assert.equal(urls.length, 1);
  assert.equal(Object.keys(ctx.auEventsById).length, 200);
  dom.doc.dispatchEvent({ type: 'ws-entries-merged', detail: { oldestAt: '', empty: true } });
  await ctx.auFetchQueue;
  assert.ok(urls.length <= 2, 'a second look reuses the latest cursor: ' + urls.length);
});

test('the earliest retained init owns the only session-start badge', () => {
  const f = turnFixture();
  f.add('init1', 1, 'system', 5, { subkind: 'init' });
  f.add('init2', 2, 'system', 12, { subkind: 'init' });
  f.ctx.auReconcileRows();
  assert.equal(f.dom.centries.querySelectorAll('.au-sysrow').length, 1);
  assert.equal(f.dom.centries.firstElementChild, f.dom.centries.querySelector('.au-sysrow'));
  assert.equal(f.dom.centries.querySelector('.au-sysrow .au-hid').getAttribute('data-event-id'), 'init1');
  assert.ok(f.turn.querySelector('[data-event-id="init2"]'));

  f.add('init0', 0, 'system', 1, { subkind: 'init' });
  f.ctx.auReconcileRows();
  assert.equal(f.dom.centries.querySelectorAll('.au-sysrow').length, 1);
  assert.equal(f.dom.centries.querySelector('.au-sysrow .au-hid').getAttribute('data-event-id'), 'init0');
  assert.ok(f.turn.querySelector('[data-event-id="init1"]'));
});

test('rows added to the conversation restore the reading anchor; no-op reconciles leave the scroll alone', () => {
  const f = turnFixture();
  const log = [];
  f.ctx.ConvoScroll = {
    captureAnchor() { log.push('capture'); return { tok: log.length }; },
    restoreAnchor(tok) { assert.ok(tok && tok.tok); log.push('restore'); }
  };
  f.add('t1', 1, 'thinking', 5);
  f.ctx.auReconcileRows();
  assert.deepEqual(log, ['capture', 'restore'], 'rows arriving re-place the anchor once, after the DOM change');
  log.length = 0;
  f.ctx.auReconcileRows();
  assert.deepEqual(log, ['capture'], 'an unchanged reconcile restores nothing');
  log.length = 0;
  f.add('t2', 2, 'hook', 6);
  f.ctx.auReconcileRows();
  assert.deepEqual(log, ['capture', 'restore']);
});

test('launch_* subagent events pair under subagent owner or remain standalone while running', () => {
  const h = loadAuditRowsHelpers();
  assert.equal(h.auEventOwnerKind({ kind: 'subagent', subkind: 'launch_started' }), 'subagent');
  assert.equal(h.auEventOwnerKind({ kind: 'subagent', subkind: 'launch_completed' }), 'subagent');
  assert.equal(h.auEventOwnerKind({ kind: 'subagent', subkind: 'launch_failed' }), 'subagent');

  const f = turnFixture();
  const doneOwner = f.owner('subagent', 15);
  const failOwner = f.owner('subagent', 18);
  f.add('l1-start', 1, 'subagent', 12, { subkind: 'launch_started', agent_id: 'agy:c1', parent_id: 'c1' });
  f.add('l1-end', 2, 'subagent', 15, { subkind: 'launch_completed', agent_id: 'agy:c1', parent_id: 'c1' });
  f.add('l2-start', 3, 'subagent', 16, { subkind: 'launch_started', agent_id: 'agy:c2', parent_id: 'c2' });
  f.add('l2-fail', 4, 'subagent', 18, { subkind: 'launch_failed', agent_id: 'agy:c2', parent_id: 'c2' });
  f.ctx.auReconcileRows();

  const ids = (root) => root.querySelector('.conv-audit-items').children.map((row) => row.getAttribute('data-event-id'));
  assert.deepEqual(ids(doneOwner), ['l1-start', 'l1-end']);
  assert.deepEqual(ids(failOwner), ['l2-start', 'l2-fail']);

  // Without a measured finished window or completion owner, keep the event standalone.
  const running = turnFixture(false);
  running.add('l3-start', 1, 'subagent', 12, { subkind: 'launch_started', agent_id: 'agy:c3' });
  running.ctx.auReconcileRows();
  assert.equal(rowById(running.dom, 'l3-start').parentNode, running.dom.centries);
});

test('estimated compaction renders badge on row and compaction owner summary with zero churn on no-op reconcile', () => {
  const f = turnFixture();
  const compact = f.owner('compaction', 14);
  const sum = new f.dom.El('SUMMARY');
  sum.appendChild(f.dom.doc.createTextNode('context compacted (auto)'));
  const timeEl = new f.dom.El('TIME');
  sum.appendChild(timeEl);
  compact.insertBefore(sum, compact.firstChild);

  f.add('cmp-est', 1, 'compaction', 14, { subkind: 'auto', estimated: true });
  f.ctx.auReconcileRows();

  const row = rowById(f.dom, 'cmp-est');
  assert.ok(row && row.classList.contains('au-estimated'));
  const rowBadge = row.querySelector('.au-est-badge');
  assert.ok(rowBadge && rowBadge.textContent === 'js.audit.compaction.estimated');
  const sumBadge = sum.querySelector('.au-est-badge');
  assert.ok(sumBadge && sumBadge.textContent === 'js.audit.compaction.estimated');
  assert.equal(sumBadge.nextElementSibling, timeEl, 'owner summary badge sits before timestamp');

  // Reconciling again with no changes performs zero DOM operations.
  assert.equal(countDomOps(f.dom, () => f.ctx.auReconcileRows()), 0);
});

test('turn fold never emits duplicate .au-turn-tool clones or hammer fallbacks', () => {
  assert.ok(!rowsSrc.includes('"hammer"'), 'dashboard-audit-rows.js must not fall back to hammer icon');
  assert.ok(!rowsSrc.includes('au-turn-tool'), 'dashboard-audit-rows.js must not emit duplicate .au-turn-tool reference clones');
});

// Use nanoseconds at the shared boundary; rounding to milliseconds can assign
// one event to two footers or exclude the first nanosecond after the old end.
for (const scenario of [
  { name: 'normal in-turn', seconds: '25', kind: 'system_reminder', owner: 'B' },
  { name: 'inter-turn beyond slack', seconds: '15', kind: 'system_reminder', owner: null },
  { name: 'inclusive slack start', seconds: '18', kind: 'system_reminder', owner: 'B' },
  { name: 'earlier end wins equal boundary', seconds: '10', start: '12', kind: 'system_reminder', owner: 'A' },
  { name: 'slack clamped strictly after previous end', seconds: '10.000000001', start: '10', kind: 'system_reminder', owner: 'B' },
  { name: 'compaction in inter-turn gap', seconds: '15', kind: 'compaction', owner: null },
  { name: 'absent start is conservative for non-thinking', seconds: '25', kind: 'system_reminder', missing: true, owner: null },
  { name: 'thinking folds into covering turn even without turn-start', seconds: '25', kind: 'thinking', missing: true, owner: 'B' },
  { name: 'thinking before 2s slack still folds into covering turn', seconds: '15', kind: 'thinking', owner: 'B' },
  { name: 'after every window', seconds: '31', kind: 'thinking', owner: null },
]) test('footer window owns counts and hidden events without duplicating inline sources: ' + scenario.name, () => {
  const h = loadAuditRowsHelpers();
  const at = s => '2026-11-20T10:00:' + s.padStart(2, '0') + 'Z';
  const entries = [
    { key: 'A', el: 'A', turn: true, at: at('10'), turnStart: at('02') },
    { key: 'source', el: 'source', source: 'source', at: at(scenario.seconds) },
    { key: 'tools', el: 'tools', at: at(scenario.seconds), tools: [{ el: 'call', key: 'call', call: 'c1' }] },
    { key: 'B', el: 'B', turn: true, at: at('30'), turnStart: scenario.missing ? '' : at(scenario.start || '20') }
  ];
  const ev = { id: 'event', kind: scenario.kind || 'thinking', at: at(scenario.seconds) };
  const plan = h.auInterleavePlan(entries, [ev], {});
  for (const footer of ['A', 'B']) {
    const items = plan.turns.get(footer), owns = scenario.owner === footer;
    assert.equal(items.auditCounts[ev.kind] || 0, owns ? 1 : 0, footer + ' count');
    assert.equal(items.filter(x => x.event).length, owns ? 1 : 0, footer + ' event rows');
    assert.equal(items.filter(x => x.source).length, 0, footer + ' never duplicates inline sources');
  }
  assert.equal(plan.standalone.length, scenario.owner ? 0 : 1);
});

test('rendered turn-start controls footer ownership for reminders while thinking stays folded', () => {
  const f = turnFixture();
  f.turn.setAttribute('data-turn-start', f.at(15));
  f.add('gap', 1, 'compaction', 11);
  f.add('slack', 2, 'system_reminder', 13);
  f.add('think', 3, 'thinking', 12);
  f.ctx.auReconcileRows();
  assert.equal(rowById(f.dom, 'gap').parentNode, f.dom.centries);
  assert.equal(rowById(f.dom, 'slack').parentNode, f.turn.querySelector('.conv-audit-items'));
  assert.equal(rowById(f.dom, 'think').parentNode, f.turn.querySelector('.conv-audit-items'));
  assert.equal(f.turn.querySelector('.turn-audit-counts').textContent, 'js.audit.kind.reminder 1 · js.audit.kind.thinking 1');
  assert.equal(f.turn.querySelector('.au-turn-tool'), null, 'inline tool source is never duplicated');
  f.turn.removeAttribute('data-turn-start');
  f.ctx.auReconcileRows();
  assert.equal(rowById(f.dom, 'slack').parentNode, f.dom.centries);
  assert.equal(rowById(f.dom, 'think').parentNode, f.turn.querySelector('.conv-audit-items'));
  assert.equal(f.turn.querySelector('.turn-audit-counts').textContent, 'js.audit.kind.thinking 1');
});

test('raw protocol KindSystem frames are filtered from inline stream and turn counts while meaningful notices remain', () => {
  const h = loadAuditRowsHelpers();
  const noiseSubkinds = [
    'response', 'response:error', 'usage_update', 'config_option_update',
    'available_commands_update', 'current_mode_update', 'session_info_update',
    'plan', 'request:session/load', 'usage', 'item:agentMessage',
    'control_request:set_model', 'control_response', 'keep_alive',
    'turn_start', 'turn_end', 'thread/tokenUsage/updated', 'result', 'result:success',
    'thinking_tokens', 'unknown_system_subtype'
  ];
  for (const subkind of noiseSubkinds) {
    assert.equal(h.auIsProtocolNoiseEvent({ kind: 'system', subkind }), true, `expected ${subkind} to be filtered`);
  }
  const keepSubkinds = [
    'system_prompt', 'session_start', 'init', 'system:init',
    'audit_loss', 'compact_boundary', 'compact_failed', 'compaction_failed',
    'api_retry', 'auto_retry_start', 'auto_retry_end',
    'summarization_retry_scheduled', 'summarization_retry_attempt_start',
    'notify', 'compaction_floor_high', 'compaction_floor_warning',
    'request:session/request_permission',
    'control_request:can_use_tool', 'error', 'notice', 'tool_progress', ''
  ];
  for (const subkind of keepSubkinds) {
    assert.equal(h.auIsProtocolNoiseEvent({ kind: 'system', subkind }), false, `expected ${subkind} to be preserved`);
  }

  const f = turnFixture();
  f.add('init', 1, 'system', 1, { subkind: 'init' });
  f.add('resp-in-turn', 2, 'system', 5, { subkind: 'response' });
  f.add('usage-in-turn', 3, 'system', 6, { subkind: 'usage_update' });
  f.add('cfg-outside', 4, 'system', 25, { subkind: 'config_option_update' });
  f.add('codex-notif', 5, 'system', 26, { subkind: 'thread/tokenUsage/updated' });
  f.add('thinking-tokens', 6, 'system', 27, { subkind: 'thinking_tokens', out: '{"type":"system","subtype":"thinking_tokens"}' });
  f.add('unknown-system', 7, 'system', 28, { subkind: 'unknown_system_subtype', out: '{"type":"system","subtype":"unknown_system_subtype"}' });
  f.add('loss', 8, 'system', 29, { subkind: 'audit_loss' });
  f.add('err', 9, 'system', 8, { subkind: 'error' });
  f.ctx.auReconcileRows();

  assert.ok(f.dom.centries.querySelector('.au-sysrow .au-hid[data-event-id="init"]'));
  assert.equal(rowById(f.dom, 'resp-in-turn'), null);
  assert.equal(rowById(f.dom, 'usage-in-turn'), null);
  assert.equal(rowById(f.dom, 'cfg-outside'), null);
  assert.equal(rowById(f.dom, 'codex-notif'), null);
  assert.equal(rowById(f.dom, 'thinking-tokens'), null);
  assert.equal(rowById(f.dom, 'unknown-system'), null);
  assert.equal(rowById(f.dom, 'loss')?.parentNode, f.dom.centries);
  assert.equal(rowById(f.dom, 'err')?.parentNode, f.turn.querySelector('.conv-audit-items'));
  // Only init + err are counted (not response or usage_update).
  assert.equal(f.turn.querySelector('.turn-audit-counts').textContent, 'js.audit.kind.system 2');
});

test('multiple compaction audit events with timestamp skew attach to one compaction divider without leaking standalone', () => {
  const f = turnFixture();
  const divider = f.owner('compaction', 40);
  f.add('cmp-pre', 1, 'compaction', 15, { subkind: 'pre_compact' });
  f.add('cmp-post', 2, 'compaction', 48, { subkind: 'compact_boundary' });
  f.ctx.auReconcileRows();

  const ids = divider.querySelector('.conv-audit-items').children.map((r) => r.getAttribute('data-event-id'));
  assert.deepEqual(ids, ['cmp-pre', 'cmp-post']);
  assert.equal(f.dom.centries.querySelectorAll('.au-kind-compaction').length, 0);
});

test('two compaction dividers with chained incremental streaming establish cycle ownership without splitting across disclosures', () => {
  const secAt = (sec) => new Date(Date.parse('2026-11-20T10:00:00Z') + sec * 1000).toISOString().replace('.000Z', 'Z');
  const ids = (root) => root.querySelector('.conv-audit-items').children.map((r) => r.getAttribute('data-event-id'));

  // Scenario A: Cycle 0 complete at t=0, cycle 1 pre arrives at t=15 during streaming
  // before divider 1 exists, then divider 1 and cycle 1 post arrive at t=60.
  {
    const f = turnFixture(false);
    const d0 = f.owner('compaction', 0);
    d0.setAttribute('data-at', secAt(0));
    f.ctx.auEventsById['c0-post'] = { id: 'c0-post', seq: 1, kind: 'compaction', subkind: 'compact_boundary', at: secAt(0) };
    f.ctx.auReconcileRows();
    assert.deepEqual(ids(d0), ['c0-post']);

    // Streaming update 1: cycle 1 pre arrives at t=15 (closer to d0 at t=0 than future d1 at t=60).
    // It must NOT attach backward to historical disclosure d0.
    f.ctx.auEventsById['c1-pre'] = { id: 'c1-pre', seq: 2, kind: 'compaction', subkind: 'pre_compact', at: secAt(15) };
    f.ctx.auReconcileRows();
    assert.deepEqual(ids(d0), ['c0-post'], 'cycle 2 pre event must not attach backward to divider 1');
    assert.equal(rowById(f.dom, 'c1-pre')?.parentNode, f.dom.centries, 'unattached cycle 2 pre stays out of divider 1 while streaming');

    // Streaming update 2: divider 1 and cycle 1 post arrive at t=60.
    const d1 = f.owner('compaction', 0);
    d1.setAttribute('data-at', secAt(60));
    f.ctx.auEventsById['c1-post'] = { id: 'c1-post', seq: 3, kind: 'compaction', subkind: 'compact_boundary', at: secAt(60) };
    f.ctx.auReconcileRows();
    assert.deepEqual(ids(d0), ['c0-post'], 'divider 1 retains only cycle 1');
    assert.deepEqual(ids(d1), ['c1-pre', 'c1-post'], 'both cycle 2 pre and post attach cleanly to divider 2');
    assert.equal(f.dom.centries.querySelectorAll('.au-kind-compaction').length, 0);
  }

  // Scenario B: Divider 0 has no retained audit events; cycle 1 events at t=15 and t=60
  // must still never split across d0(t=0) and d1(t=60).
  {
    const f = turnFixture(false);
    const d0 = f.owner('compaction', 0);
    d0.setAttribute('data-at', secAt(0));
    f.ctx.auEventsById['c1-pre'] = { id: 'c1-pre', seq: 1, kind: 'compaction', subkind: 'pre_compact', at: secAt(15) };
    f.ctx.auReconcileRows();
    assert.deepEqual(ids(d0), [], 'cycle 2 pre does not attach to empty historical divider 1');

    const d1 = f.owner('compaction', 0);
    d1.setAttribute('data-at', secAt(60));
    f.ctx.auEventsById['c1-post'] = { id: 'c1-post', seq: 2, kind: 'compaction', subkind: 'compact_boundary', at: secAt(60) };
    f.ctx.auReconcileRows();
    assert.deepEqual(ids(d0), []);
    assert.deepEqual(ids(d1), ['c1-pre', 'c1-post']);
  }

  // Scenario C: Generic unlabelled compaction events (empty subkind) still respect cycle boundaries.
  {
    const f = turnFixture(false);
    const d0 = f.owner('compaction', 0);
    d0.setAttribute('data-at', secAt(0));
    const d1 = f.owner('compaction', 0);
    d1.setAttribute('data-at', secAt(60));
    f.ctx.auEventsById['g0'] = { id: 'g0', seq: 1, kind: 'compaction', subkind: '', at: secAt(0) };
    f.ctx.auEventsById['g1-pre'] = { id: 'g1-pre', seq: 2, kind: 'compaction', subkind: '', at: secAt(15) };
    f.ctx.auEventsById['g1-post'] = { id: 'g1-post', seq: 3, kind: 'compaction', subkind: '', at: secAt(60) };
    f.ctx.auReconcileRows();
    assert.deepEqual(ids(d0), ['g0']);
    assert.deepEqual(ids(d1), ['g1-pre', 'g1-post']);
  }
});

test('subagent audit rows attach to nearby wake owner, spawn call, or covering turn instead of leaking standalone', () => {
  const f = turnFixture();
  const wake = f.owner('subagent', 30);
  f.add('sub-near-wake', 1, 'subagent', 24, { subkind: 'task_started', agent_id: 'a-near' });
  f.add('sub-by-call', 2, 'subagent', 5, { subkind: 'launch_started', parent_id: 'c1' });
  f.add('sub-in-turn', 3, 'subagent', 10, { subkind: 'task_progress' });
  f.ctx.auReconcileRows();

  assert.equal(rowById(f.dom, 'sub-near-wake')?.parentNode, wake.querySelector('.conv-audit-items'));
  assert.equal(rowById(f.dom, 'sub-by-call')?.parentNode, f.call.querySelector('.conv-audit-items'));
  assert.equal(rowById(f.dom, 'sub-in-turn')?.parentNode, f.turn.querySelector('.conv-audit-items'));
  assert.equal(f.dom.centries.children.filter((n) => n.classList.contains('au-kind-subagent')).length, 0);
});

for (const initialInflight of [false, true]) {
  test('running duration never refetches completion, initial inflight=' + initialInflight, async () => {
    const bundle = '/s/s1/audit/events?call=c1&include_archived=0';
    const urls = [];
    let completed = false, release;
    const f = turnFixture(false, async url => {
      urls.push(url);
      assert.equal(url, bundle);
      if (initialInflight && urls.length === 1) {
        await new Promise(resolve => { release = resolve; });
      }
      return auditPage({ call: { id: 'in1' }, events: completed ? [{ id: 'result', call_id: 'c1', kind: 'tool_result' }] : [] });
    });
    const row = f.call.querySelector('.au-row');
    row.classList.add('au-run');
    const duration = new f.dom.El('SPAN');
    duration.className = 'au-dur';
    duration.textContent = '1s';
    row.appendChild(duration);
    const tokens = new f.dom.El('SPAN');
    tokens.className = 'au-tok';
    row.appendChild(tokens);
    const settle = () => new Promise(setImmediate);
    const update = () => f.dom.doc.dispatchEvent({ type: 'ws-call-details-updated', detail: { el: f.call } });

    // Opening the input once is allowed; live updates must add zero requests.
    f.call.setAttribute('open', '');
    f.dom.doc.dispatchEvent({ type: 'toggle', target: f.call });
    await settle();
    assert.deepEqual(urls, [bundle]);
    for (let i = 0; i < 5; i++) {
      duration.textContent = (i + 2) + 's';
      tokens.textContent = String(i + 1);
      update();
      await settle();
      assert.deepEqual(urls, [bundle], 'no live-update completion fetch');
      assert.equal(f.call.hasAttribute('data-au-refresh-queued'), false);
    }
    if (initialInflight) {
      release();
      await settle();
      assert.deepEqual(urls, [bundle], 'no queued live-update refetch');
    }
    assert.equal(f.call.hasAttribute('data-au-out-pending'), true);
    completed = true;
    row.classList.remove('au-run');
    row.classList.add('au-done');
    update();
    await settle();
    assert.deepEqual(urls, [bundle, bundle], 'one completion fetch after running clears');
    assert.equal(f.call.hasAttribute('data-au-out-pending'), false);
    for (let i = 0; i < 5; i++) update();
    await settle();
    assert.deepEqual(urls, [bundle, bundle], 'completed preview stays cached');
  });
}

test('auSelectCompactionPrimaryEvent prefers non-estimated compaction output across multi-event cycles', () => {
  const h = loadAuditRowsHelpers();
  assert.equal(h.auSelectCompactionPrimaryEvent([]), null);
  assert.equal(h.auSelectCompactionPrimaryEvent(null), null);

  // Non-estimated compaction with output beats estimated and pre-compact events regardless of position.
  const multi = [
    { id: 'pre', kind: 'compaction', subkind: 'pre_compact', in_bytes: 120, out_bytes: 0 },
    { id: 'est-out', kind: 'compaction', subkind: 'auto', estimated: true, out_bytes: 512 },
    { id: 'cut-out', kind: 'compaction', subkind: 'manual', out_bytes: 4096 },
    { id: 'post-est', kind: 'compaction', subkind: 'auto', estimated: true, out_bytes: 2048 }
  ];
  assert.equal(h.auSelectCompactionPrimaryEvent(multi)?.id, 'cut-out');

  // Among multiple non-estimated compaction outputs, latest (checkpoint cut) wins.
  const twoOut = [
    { id: 'early-out', kind: 'compaction', subkind: 'pre_compact', out_bytes: 64 },
    { id: 'final-out', kind: 'compaction', subkind: 'compact_boundary', out_bytes: 2048 }
  ];
  assert.equal(h.auSelectCompactionPrimaryEvent(twoOut)?.id, 'final-out');

  // Falls back to any owned event with output (e.g. estimated-only or compact_failed).
  const estOnly = [
    { id: 'pre-empty', kind: 'compaction', subkind: 'pre_compact', out_bytes: 0 },
    { id: 'est-only', kind: 'compaction', subkind: 'auto', estimated: true, out_bytes: 900 }
  ];
  assert.equal(h.auSelectCompactionPrimaryEvent(estOnly)?.id, 'est-only');

  const failOnly = [
    { id: 'fail-ev', kind: 'system', subkind: 'compact_failed', out_bytes: 80 }
  ];
  assert.equal(h.auSelectCompactionPrimaryEvent(failOnly)?.id, 'fail-ev');

  // Native boundary with no output prefers non-estimated compaction over estimated, then latest.
  const noOut = [
    { id: 'est-empty', kind: 'compaction', subkind: 'auto', estimated: true, out_bytes: 0 },
    { id: 'native-boundary', kind: 'compaction', subkind: 'compact_boundary', out_bytes: 0 }
  ];
  assert.equal(h.auSelectCompactionPrimaryEvent(noOut)?.id, 'native-boundary');
});

test('clicking or pressing Enter/Space on compaction badge summary prevents details toggle and opens primary compaction event directly', () => {
  const f = turnFixture(false);
  const opened = [];
  f.ctx.window.WsAudit.openEvent = (id, opts) => { opened.push({ id, opts }); };

  const compact = f.owner('compaction', 14);
  compact.className = 'sysline boundary-badge compaction';
  compact.open = false;
  const sum = new f.dom.El('SUMMARY');
  const lbl = new f.dom.El('SPAN');
  lbl.textContent = 'context compacted (manual)';
  sum.appendChild(lbl);
  compact.insertBefore(sum, compact.firstChild);

  // Empty divider without audit events: click prevents default toggle and does not open audit UI.
  f.ctx.auReconcileRows();
  assert.equal(compact.hasAttribute('data-has-audit'), false);
  let prevented = false;
  f.dom.doc.dispatchEvent({ type: 'click', target: lbl, preventDefault() { prevented = true; } });
  assert.equal(prevented, true, 'empty compaction summary still prevents native details toggle');
  assert.equal(compact.open, false);
  assert.equal(opened.length, 0);

  // Multi-event compaction cycle: estimated pre-event + primary checkpoint output event.
  f.add('cmp-est', 1, 'compaction', 12, { subkind: 'pre_compact', estimated: true, out_bytes: 200 });
  f.add('cmp-cut', 2, 'compaction', 14, { subkind: 'manual', out_bytes: 4096 });
  f.ctx.auReconcileRows();
  assert.equal(compact.hasAttribute('data-has-audit'), true);
  assert.equal(compact.getAttribute('data-audit-event-id'), 'cmp-cut');
  assert.equal(countDomOps(f.dom, () => f.ctx.auReconcileRows()), 0, 'compaction primary id attribute causes zero churn on no-op reconcile');

  // Click on inner span inside summary opens primary compaction event directly on out tab without opening details.
  prevented = false;
  f.dom.doc.dispatchEvent({ type: 'click', target: lbl, preventDefault() { prevented = true; } });
  assert.equal(prevented, true);
  assert.equal(compact.open, false);
  assert.equal(opened.length, 1);
  assert.equal(opened[0].id, 'cmp-cut');
  assert.equal(opened[0].opts.tab, 'out');
  assert.deepEqual(Array.from(opened[0].opts.linkedEvents, (e) => e.id), ['cmp-est', 'cmp-cut']);

  // Enter and Space on compaction summary both prevent default and open audit event directly.
  for (const key of ['Enter', ' ']) {
    prevented = false;
    f.dom.doc.dispatchEvent({ type: 'keydown', key, target: sum, preventDefault() { prevented = true; } });
    assert.equal(prevented, true, key + ' prevents native details toggle');
    assert.equal(compact.open, false);
  }
  assert.equal(opened.length, 3);
  assert.equal(opened[2].id, 'cmp-cut');
  assert.equal(opened[2].opts.tab, 'out');

  // Native boundary without out_bytes leaves opts.tab unset so auAutoEventTab picks meta/out from full envelope.
  const nativeDiv = f.owner('compaction', 50);
  nativeDiv.className = 'sysline boundary-badge compaction';
  nativeDiv.open = false;
  const nativeSum = new f.dom.El('SUMMARY');
  nativeSum.textContent = 'context compacted (auto)';
  nativeDiv.insertBefore(nativeSum, nativeDiv.firstChild);
  f.add('cmp-native', 3, 'compaction', 50, { subkind: 'compact_boundary', out_bytes: 0 });
  f.ctx.auReconcileRows();
  f.dom.doc.dispatchEvent({ type: 'click', target: nativeSum, preventDefault() {} });
  assert.equal(opened.length, 4);
  assert.equal(opened[3].id, 'cmp-native');
  assert.equal(opened[3].opts.tab, undefined);
});

test('two unlabeled compaction completions 5s apart with dividers at t=0s and t=5s keep separate ownership', () => {
  const secAt = (sec) => new Date(Date.parse('2026-11-20T10:00:00Z') + sec * 1000).toISOString().replace('.000Z', 'Z');
  const ids = (root) => root.querySelector('.conv-audit-items').children.map((r) => r.getAttribute('data-event-id'));

  const f = turnFixture(false);
  const d0 = f.owner('compaction', 0);
  d0.setAttribute('data-at', secAt(0));
  const d1 = f.owner('compaction', 0);
  d1.setAttribute('data-at', secAt(5));

  f.ctx.auEventsById['cmp-0'] = { id: 'cmp-0', seq: 1, kind: 'compaction', subkind: '', at: secAt(0), out_bytes: 512 };
  f.ctx.auEventsById['cmp-5'] = { id: 'cmp-5', seq: 2, kind: 'compaction', subkind: '', at: secAt(5), out_bytes: 768 };
  f.ctx.auReconcileRows();

  assert.deepEqual(ids(d0), ['cmp-0'], 'divider 1 owns only event 1');
  assert.deepEqual(ids(d1), ['cmp-5'], 'divider 2 owns only event 2');
  assert.equal(d0.getAttribute('data-audit-event-id'), 'cmp-0');
  assert.equal(d1.getAttribute('data-audit-event-id'), 'cmp-5');
});

for (const tc of [
  { label: 'auto +25s', subkind: 'auto', lagSec: 25 },
  { label: 'manual +90s', subkind: 'manual', lagSec: 90 }
]) {
  test('historical slow rotation pairs trailing compaction divider (' + tc.label + ') with cut event', () => {
    const secAt = (sec) => new Date(Date.parse('2026-11-20T10:00:00Z') + sec * 1000).toISOString().replace('.000Z', 'Z');
    const ids = (root) => root.querySelector('.conv-audit-items').children.map((r) => r.getAttribute('data-event-id'));

    const f = turnFixture(false);
    const compact = f.owner('compaction', 0);
    compact.className = 'sysline boundary-badge compaction';
    compact.setAttribute('data-at', secAt(tc.lagSec));
    f.ctx.auEventsById['cmp-cut'] = {
      id: 'cmp-cut', seq: 1, kind: 'compaction', subkind: tc.subkind, at: secAt(0), out_bytes: 2048
    };
    f.ctx.auReconcileRows();

    assert.deepEqual(ids(compact), ['cmp-cut'], 'trailing divider owns slow-rotation cut event');
    assert.equal(compact.hasAttribute('data-has-audit'), true, 'trailing divider is clickable (data-has-audit)');
    assert.equal(compact.getAttribute('data-audit-event-id'), 'cmp-cut');
    assert.equal(f.dom.centries.querySelectorAll('.au-kind-compaction').length, 0, 'no standalone compaction row');
  });
}

test('trailing compaction divider beyond AU_COMPACT_PRE_MS (300s) does not pair with closed cycle', () => {
  const secAt = (sec) => new Date(Date.parse('2026-11-20T10:00:00Z') + sec * 1000).toISOString().replace('.000Z', 'Z');
  const ids = (root) => root.querySelector('.conv-audit-items').children.map((r) => r.getAttribute('data-event-id'));

  const f = turnFixture(false);
  const compact = f.owner('compaction', 0);
  compact.className = 'sysline boundary-badge compaction';
  compact.setAttribute('data-at', secAt(301));
  f.ctx.auEventsById['cmp-cut'] = {
    id: 'cmp-cut', seq: 1, kind: 'compaction', subkind: 'auto', at: secAt(0), out_bytes: 1024
  };
  f.ctx.auReconcileRows();

  assert.deepEqual(ids(compact), []);
  assert.equal(compact.hasAttribute('data-has-audit'), false);
  assert.equal(rowById(f.dom, 'cmp-cut')?.parentNode, f.dom.centries);
});

test('intervening compaction cycle prevents closed cycle A from claiming later divider', () => {
  const secAt = (sec) => new Date(Date.parse('2026-11-20T10:00:00Z') + sec * 1000).toISOString().replace('.000Z', 'Z');
  const ids = (root) => root.querySelector('.conv-audit-items').children.map((r) => r.getAttribute('data-event-id'));

  const f = turnFixture(false);
  const divB = f.owner('compaction', 0);
  divB.className = 'sysline boundary-badge compaction';
  divB.setAttribute('data-at', secAt(25));

  f.ctx.auEventsById['a-cut'] = { id: 'a-cut', seq: 1, kind: 'compaction', subkind: 'auto', at: secAt(0), out_bytes: 512 };
  f.ctx.auEventsById['b-pre'] = { id: 'b-pre', seq: 2, kind: 'compaction', subkind: 'pre_compact', at: secAt(20) };
  f.ctx.auEventsById['b-cut'] = { id: 'b-cut', seq: 3, kind: 'compaction', subkind: 'manual', at: secAt(22), out_bytes: 1024 };
  f.ctx.auReconcileRows();

  assert.deepEqual(ids(divB), ['b-pre', 'b-cut'], 'divider at T+25s goes to cycle B only');
  assert.equal(divB.getAttribute('data-audit-event-id'), 'b-cut');
  assert.equal(rowById(f.dom, 'a-cut')?.parentNode, f.dom.centries, 'cycle A stays unattached');
});

test('intervening divider blocks cross-attach across cycles and limits single cycle to nearest trailing divider', () => {
  const secAt = (sec) => new Date(Date.parse('2026-11-20T10:00:00Z') + sec * 1000).toISOString().replace('.000Z', 'Z');
  const ids = (root) => root.querySelector('.conv-audit-items').children.map((r) => r.getAttribute('data-event-id'));

  // Case 1: Cycle A closed at T, dividers at T+5s and T+40s, cycle B closed at ~T+40s -> A pairs with T+5s, B with T+40s.
  {
    const f = turnFixture(false);
    const divA = f.owner('compaction', 0);
    divA.className = 'sysline boundary-badge compaction';
    divA.setAttribute('data-at', secAt(5));
    const divB = f.owner('compaction', 0);
    divB.className = 'sysline boundary-badge compaction';
    divB.setAttribute('data-at', secAt(40));

    f.ctx.auEventsById['a-cut'] = { id: 'a-cut', seq: 1, kind: 'compaction', subkind: 'auto', at: secAt(0), out_bytes: 512 };
    f.ctx.auEventsById['b-cut'] = { id: 'b-cut', seq: 2, kind: 'compaction', subkind: 'manual', at: secAt(40), out_bytes: 1024 };
    f.ctx.auReconcileRows();

    assert.deepEqual(ids(divA), ['a-cut']);
    assert.deepEqual(ids(divB), ['b-cut']);
    assert.equal(divA.getAttribute('data-audit-event-id'), 'a-cut');
    assert.equal(divB.getAttribute('data-audit-event-id'), 'b-cut');
  }

  // Case 2: Cycle A closes at T, dividers at T+20s and T+40s with no other cycle -> A takes T+20s only, T+40s stays unowned.
  {
    const f = turnFixture(false);
    const divFirst = f.owner('compaction', 0);
    divFirst.className = 'sysline boundary-badge compaction';
    divFirst.setAttribute('data-at', secAt(20));
    const divLater = f.owner('compaction', 0);
    divLater.className = 'sysline boundary-badge compaction';
    divLater.setAttribute('data-at', secAt(40));

    f.ctx.auEventsById['a-cut'] = { id: 'a-cut', seq: 1, kind: 'compaction', subkind: 'auto', at: secAt(0), out_bytes: 512 };
    f.ctx.auReconcileRows();

    assert.deepEqual(ids(divFirst), ['a-cut']);
    assert.equal(divFirst.hasAttribute('data-has-audit'), true);
    assert.deepEqual(ids(divLater), [], 'second trailing divider stays unowned');
    assert.equal(divLater.hasAttribute('data-has-audit'), false);
  }

  // Case 3: Intervening failed compaction divider at T+15s blocks non-failed cycle A (at T) from claiming T+30s divider.
  {
    const f = turnFixture(false);
    const divFail = f.owner('compaction', 0);
    divFail.className = 'sysline boundary-badge compaction fail';
    divFail.setAttribute('data-at', secAt(15));
    const divOk = f.owner('compaction', 0);
    divOk.className = 'sysline boundary-badge compaction';
    divOk.setAttribute('data-at', secAt(30));

    f.ctx.auEventsById['a-cut'] = { id: 'a-cut', seq: 1, kind: 'compaction', subkind: 'auto', at: secAt(0), out_bytes: 512 };
    f.ctx.auReconcileRows();

    assert.deepEqual(ids(divFail), []);
    assert.deepEqual(ids(divOk), [], 'failed divider at T+15s blocks crossing to T+30s');
    assert.equal(rowById(f.dom, 'a-cut')?.parentNode, f.dom.centries);
  }
});

test('turn summary click prevents details toggle, opens floating popup card, and click-through opens Audit UI', () => {
  const f = turnFixture();
  const openedAudit = [];
  f.ctx.window.WsAudit.openEvent = (id, opts) => { openedAudit.push({ id, opts }); };
  const popCalls = [];
  let popOpen = false, popOwner = null, popBody = null;
  f.ctx.window.WsConvPop = {
    toggle(trigger, opts) {
      popCalls.push({ action: 'toggle', trigger, opts });
      if (popOpen && popOwner === opts.ownerEl) {
        popOpen = false;
        popOwner = null;
        return false;
      }
      popOpen = true;
      popOwner = opts.ownerEl;
      popBody = new f.dom.El('DIV');
      opts.buildBody(popBody);
      return true;
    },
    close() {
      popCalls.push({ action: 'close' });
      popOpen = false;
      popOwner = null;
    },
    isOpen(target) {
      if (!popOpen) return false;
      return !target || popOwner === target;
    },
    syncIfOpen(owner, fn) {
      if (!popOpen || popOwner !== owner) return false;
      const next = fn(owner);
      popCalls.push({ action: 'sync', next });
      if (next) {
        popBody = new f.dom.El('DIV');
        next.buildBody(popBody);
      }
      return true;
    }
  };

  // Ensure cloneNode is supported in mock El for popup list building.
  f.dom.El.prototype.cloneNode = function cloneNode(deep) {
    const copy = new f.dom.El(this.tagName);
    copy.className = this.className;
    for (const [k, v] of Object.entries(this.attrs)) copy.setAttribute(k, v);
    if (deep) {
      if (this.children.length === 0) copy.textContent = this.textContent;
      else for (const ch of this.children) copy.appendChild(ch.cloneNode(true));
    }
    return copy;
  };

  const sum = f.turn.querySelector('summary');
  // Empty turn summary: prevents native details toggle and does not open popup.
  f.ctx.auReconcileRows();
  assert.equal(f.turn.hasAttribute('data-has-audit'), false);
  let prevented = false;
  f.dom.doc.dispatchEvent({ type: 'click', target: sum, preventDefault() { prevented = true; } });
  assert.equal(prevented, true);
  assert.equal(popCalls.length, 0);

  // Add audit event inside turn, reconcile, click summary -> opens popup with cloned row.
  f.add('think-1', 1, 'thinking', 12, { title: 'plan step' });
  f.ctx.auReconcileRows();
  assert.equal(f.turn.hasAttribute('data-has-audit'), true);
  assert.equal(countDomOps(f.dom, () => f.ctx.auReconcileRows()), 0, 'turn data-has-audit causes zero churn');

  prevented = false;
  f.dom.doc.dispatchEvent({ type: 'click', target: sum, preventDefault() { prevented = true; } });
  assert.equal(prevented, true);
  assert.equal(popOpen, true);
  const popRow = popBody.querySelector('.au-hid[data-event-id]');
  assert.ok(popRow, 'popup contains cloned audit item');
  assert.equal(popRow.getAttribute('data-event-id'), 'think-1');
  assert.equal(popRow.getAttribute('data-au-row-key'), null, 'cloned popup item strips reconciliation key');

  // Reconcile while popup is open keeps popup synced.
  f.add('hook-2', 2, 'hook', 13, { title: 'post-hook' });
  f.ctx.auReconcileRows();
  assert.equal(popBody.querySelectorAll('.au-hid[data-event-id]').length, 2, 'open turn popup syncs new audit rows');

  // Clicking an audit item inside popup closes popup and opens Audit UI.
  const targetPopRow = popBody.querySelector('.au-hid[data-event-id]');
  f.dom.doc.dispatchEvent({ type: 'click', target: targetPopRow, preventDefault() {} });
  assert.equal(popOpen, false, 'clicking popup item closes popup');
  assert.equal(openedAudit.length, 1);
  assert.equal(openedAudit[0].id, 'think-1');
});

test('real WsConvPop.syncIfOpen is zero-churn on no-op, reconciles .au-hid in place, preserves nested scroll, and keeps bg-exec jump connected during click bubble', async () => {
  const icapsulePopSrc = fs.readFileSync(__dirname + '/assets/dashboard-icapsule-pop.js', 'utf8');
  const dom = makeFakeDOM();
  const openedAudit = [];
  const pendingTimers = [];
  const ctx = {
    Date, Math, Number, String, Array, Object, JSON, Promise, isFinite, encodeURIComponent,
    setTimeout(fn) { pendingTimers.push(fn); return pendingTimers.length; },
    clearTimeout() {},
    fetch: async () => auditPage({ events: [], end: true }),
    root: dom.rootEl,
    convo: dom.convo,
    rid: 's1',
    doc: dom.doc,
    $(id) { return dom.doc.getElementById(id); },
    entriesBox() { return dom.centries; },
    region(name) { return name === 'entries' ? dom.rEntries : null; },
    wsT(k) { return k; },
    window: {
      innerWidth: 1280,
      innerHeight: 800,
      addEventListener() {},
      fetch: async () => auditPage({ events: [], end: true }),
      localStorage: { getItem() { return null; }, setItem() {} },
      WsAudit: {
        syncSelection() {},
        closeUnpinned() {},
        fmtBytes(n) { return String(n); },
        openEvent(id, opts) { openedAudit.push({ id, opts }); }
      }
    }
  };
  ctx.sessionAfterPaint = f => f();
  vm.createContext(ctx);
  vm.runInContext(icapsulePopSrc, ctx);
  const auditSrc = readAssetSource('wsdashboard', 'dashboard-audit.js');
  vm.runInContext(auditSrc.slice(auditSrc.indexOf('  function auIsResultSummary('),
    auditSrc.indexOf('  function auAutoEventTab(')), ctx);
  vm.runInContext(rowsSrc.replace('    auInitialSync();', ''), ctx);

  const at = (s) => '2026-11-20T10:00:' + String(s).padStart(2, '0') + 'Z';
  const turn = addTurn(dom, 'turn-1', at(20));
  ctx.auEventsById = {
    'think-1': { id: 'think-1', seq: 1, kind: 'thinking', at: at(12), title: 'plan step' }
  };
  ctx.auReconcileRows();

  // Open real turn summary popup.
  const turnSum = turn.querySelector('summary');
  dom.doc.dispatchEvent({ type: 'click', target: turnSum, preventDefault() {} });
  const pop = ctx.window.WsConvPop.element();
  assert.ok(pop && pop.hidden === false, 'real #d-conv-pop opened');
  const firstRow = pop.querySelector('.au-hid[data-event-id="think-1"]');
  assert.ok(firstRow, 'turn popup rendered initial .au-hid row');
  firstRow.focus();
  assert.equal(firstRow.focused, true);

  // 1) No-op reconcile (simulating unrelated streamed entry elsewhere in #convo):
  //    zero DOM ops and exact same focused DOM node identity preserved.
  const noOpOps = countDomOps(dom, () => ctx.auReconcileRows());
  assert.equal(noOpOps, 0, 'unrelated reconcile performs zero DOM ops on open #d-conv-pop');
  assert.equal(pop.querySelector('.au-hid[data-event-id="think-1"]'), firstRow, 'focused .au-hid DOM node identity preserved');
  assert.equal(firstRow.focused, true, 'focus preserved across no-op reconcile');

  // 2) Appending a new sibling audit event to the open turn reconciles by data-event-id in place:
  //    existing focused row keeps exact === node identity while only the new sibling is inserted.
  ctx.auEventsById['hook-2'] = { id: 'hook-2', seq: 2, kind: 'hook', at: at(15), title: 'post-hook' };
  ctx.auReconcileRows();
  const rowsAfterAppend = pop.querySelectorAll('.au-hid[data-event-id]');
  assert.equal(rowsAfterAppend.length, 2, 'new sibling row appended to open turn popup');
  assert.equal(rowsAfterAppend[0], firstRow, 'existing focused .au-hid node identity preserved on sibling append');
  assert.equal(rowsAfterAppend[0].focused, true, 'existing row focus preserved on sibling append');
  assert.equal(rowsAfterAppend[1].getAttribute('data-event-id'), 'hook-2');

  // 3) Subagent popup with nested .wake-body + audit list: preserves exact .wake-body node
  //    and nested scrollTop on no-op reconcile and on sibling audit row append.
  const subDet = new dom.El('DETAILS');
  subDet.className = 'mailline child-report';
  subDet.setAttribute('data-audit-owner', 'subagent');
  subDet.setAttribute('data-at', at(30));
  const subSum = new dom.El('SUMMARY');
  subSum.className = 'conv-row';
  subSum.textContent = 'worker report';
  const rowDetails = new dom.El('DIV');
  rowDetails.className = 'row-details';
  const wakeBody = new dom.El('PRE');
  wakeBody.className = 'wake-body';
  wakeBody.textContent = 'line 1\nline 2\nline 3';
  rowDetails.appendChild(wakeBody);
  subDet.appendChild(subSum);
  subDet.appendChild(rowDetails);
  subDet.appendChild(itemsSlot(dom));
  dom.centries.appendChild(subDet);

  dom.doc.dispatchEvent({ type: 'click', target: subSum, preventDefault() {} });
  const popWake = pop.querySelector('.wake-body');
  assert.ok(popWake, 'subagent popup rendered .wake-body');
  popWake.scrollTop = 140;
  assert.equal(countDomOps(dom, () => ctx.auReconcileRows()), 0, 'subagent popup zero churn on no-op reconcile');
  assert.equal(pop.querySelector('.wake-body'), popWake, 'same .wake-body node preserved');
  assert.equal(popWake.scrollTop, 140, 'nested .wake-body scrollTop preserved on no-op reconcile');

  // Adding an audit item under the open subagent keeps .wake-body DOM node & scrollTop intact.
  ctx.auEventsById['sub-ev-1'] = { id: 'sub-ev-1', seq: 3, kind: 'subagent', at: at(30), title: 'subagent detail' };
  ctx.auReconcileRows();
  assert.equal(pop.querySelector('.wake-body'), popWake, 'same .wake-body node preserved when subagent audit row arrives');
  assert.equal(popWake.scrollTop, 140, 'nested .wake-body scrollTop preserved when subagent audit row arrives');
  assert.equal(pop.querySelectorAll('.au-hid[data-event-id="sub-ev-1"]').length, 1, 'subagent audit row added in place');

  // Restore popup nested .ws-restore-body scrollTop preservation on both no-op and content update.
  const restDet = new dom.El('DETAILS');
  restDet.className = 'ws-restore-fold';
  const restSum = new dom.El('SUMMARY');
  const restLbl = new dom.El('SPAN');
  restLbl.className = 'ws-restore-lbl';
  restLbl.textContent = 'Restored state';
  restSum.appendChild(restLbl);
  const restBody = new dom.El('DIV');
  restBody.className = 'ws-restore-body';
  restBody.textContent = 'initial restored payload';
  restDet.appendChild(restSum);
  restDet.appendChild(restBody);
  dom.centries.appendChild(restDet);

  dom.doc.dispatchEvent({ type: 'click', target: restSum, preventDefault() {} });
  const popRest = pop.querySelector('.ws-restore-body');
  assert.ok(popRest, 'restore popup rendered .ws-restore-body');
  popRest.scrollTop = 95;
  assert.equal(countDomOps(dom, () => ctx.auReconcileRows()), 0, 'restore popup zero churn on no-op reconcile');
  assert.equal(pop.querySelector('.ws-restore-body'), popRest, 'same .ws-restore-body node preserved');
  assert.equal(popRest.scrollTop, 95, 'nested .ws-restore-body scrollTop preserved on no-op reconcile');

  // Content update re-renders .ws-restore-body while still restoring nested scrollTop.
  restBody.textContent = 'updated restored payload';
  ctx.auReconcileRows();
  const updatedPopRest = pop.querySelector('.ws-restore-body');
  assert.equal(updatedPopRest.textContent, 'updated restored payload');
  assert.equal(updatedPopRest.scrollTop, 95, 'nested .ws-restore-body scrollTop restored after content update');

  // 4) Exec-notice popup output-jump button remains connected & unhidden when document click
  //    handler (dashboard-bg-exec-monitor.js) runs, then deferred close clears popup DOM cleanly.
  const execDet = new dom.El('DETAILS');
  execDet.className = 'exec-notice';
  execDet.setAttribute('data-exec-id', 'exec-job-1');
  const execSum = new dom.El('SUMMARY');
  execSum.className = 'conv-row';
  const execCmd = new dom.El('SPAN');
  execCmd.className = 'exec-cmd';
  execCmd.textContent = 'go test ./...';
  execSum.appendChild(execCmd);
  const execBody = new dom.El('DIV');
  execBody.className = 'row-details';
  const jumpBtn = new dom.El('BUTTON');
  jumpBtn.setAttribute('data-bg-exec-jump', 'exec-job-1');
  jumpBtn.textContent = 'Open output';
  execBody.appendChild(jumpBtn);
  execDet.appendChild(execSum);
  execDet.appendChild(execBody);
  dom.centries.appendChild(execDet);

  dom.doc.dispatchEvent({ type: 'click', target: execSum, preventDefault() {} });
  const popJump = pop.querySelector('[data-bg-exec-jump="exec-job-1"]');
  assert.ok(popJump && popJump.isConnected, 'exec popup rendered connected jump button');

  let bgMonitorSawConnected = false;
  let bgMonitorJobId = '';
  dom.doc.addEventListener('click', (e) => {
    const btn = e.target && e.target.closest ? e.target.closest('[data-bg-exec-jump]') : null;
    if (btn && !btn.hidden) {
      bgMonitorSawConnected = btn.isConnected;
      bgMonitorJobId = btn.getAttribute('data-bg-exec-jump');
    }
  });

  // Simulate DOM click bubbling: target (#d-conv-pop) listener runs first, then document listener.
  const clickEv = { type: 'click', target: popJump, preventDefault() {} };
  pop.dispatchEvent(clickEv);
  dom.doc.dispatchEvent(clickEv);

  assert.equal(bgMonitorSawConnected, true, 'bg-exec jump button stays connected during document click bubble');
  assert.equal(bgMonitorJobId, 'exec-job-1', 'bg-exec monitor receives jump job id');
  assert.equal(pop.hidden, true, 'exec popup hides immediately on jump click');

  // Flush deferred close timer -> popup body is cleared with zero lingering cloned nodes.
  while (pendingTimers.length) pendingTimers.shift()();
  assert.equal(pop.querySelector('.d-conv-pop-body').children.length, 0, 'deferred close clears popup body DOM');
});

test('real WsConvPop replaces changed same-ID audit row without leaving stale duplicates and preserves sibling identity', async () => {
  const icapsulePopSrc = fs.readFileSync(__dirname + '/assets/dashboard-icapsule-pop.js', 'utf8');
  const dom = makeFakeDOM();
  const ctx = {
    Date, Math, Number, String, Array, Object, JSON, Promise, isFinite, encodeURIComponent,
    setTimeout(fn) { fn(); return 1; },
    clearTimeout() {},
    fetch: async () => auditPage({ events: [], end: true }),
    root: dom.rootEl,
    convo: dom.convo,
    rid: 's1',
    doc: dom.doc,
    $(id) { return dom.doc.getElementById(id); },
    entriesBox() { return dom.centries; },
    region(name) { return name === 'entries' ? dom.rEntries : null; },
    wsT(k) { return k; },
    window: {
      innerWidth: 1280,
      innerHeight: 800,
      addEventListener() {},
      fetch: async () => auditPage({ events: [], end: true }),
      localStorage: { getItem() { return null; }, setItem() {} },
      WsAudit: {
        syncSelection() {},
        closeUnpinned() {},
        fmtBytes(n) { return String(n); },
        openEvent() {}
      }
    }
  };
  ctx.sessionAfterPaint = f => f();
  vm.createContext(ctx);
  vm.runInContext(icapsulePopSrc, ctx);
  const auditSrc = readAssetSource('wsdashboard', 'dashboard-audit.js');
  vm.runInContext(auditSrc.slice(auditSrc.indexOf('  function auIsResultSummary('),
    auditSrc.indexOf('  function auAutoEventTab(')), ctx);
  vm.runInContext(rowsSrc.replace('    auInitialSync();', ''), ctx);

  const at = (s) => '2026-11-20T10:00:' + String(s).padStart(2, '0') + 'Z';
  const turn = addTurn(dom, 'turn-1', at(25));
  ctx.auEventsById = {
    'think-1': { id: 'think-1', seq: 1, kind: 'thinking', at: at(10), title: 'first thought' },
    'hook-2': { id: 'hook-2', seq: 2, kind: 'hook', at: at(15), title: 'middle hook' },
    'hook-3': { id: 'hook-3', seq: 3, kind: 'hook', at: at(20), title: 'last hook' }
  };
  ctx.auReconcileRows();

  const turnSum = turn.querySelector('summary');
  dom.doc.dispatchEvent({ type: 'click', target: turnSum, preventDefault() {} });
  const pop = ctx.window.WsConvPop.element();
  assert.ok(pop && pop.hidden === false, 'real #d-conv-pop opened');

  const initialRows = pop.querySelectorAll('.au-hid[data-event-id]');
  assert.equal(initialRows.length, 3);
  const firstSibling = initialRows[0];
  const oldMiddle = initialRows[1];
  const lastSibling = initialRows[2];
  firstSibling.focus();

  // 1) Mutate middle row's source class (simulating WsAudit.syncSelection toggling .au-sel) and reconcile.
  const srcMiddle = turn.querySelector('.au-hid[data-event-id="hook-2"]');
  assert.ok(srcMiddle, 'source middle row exists in turn slot');
  srcMiddle.classList.add('au-sel');
  ctx.auReconcileRows();

  const afterClassRows = pop.querySelectorAll('.au-hid[data-event-id]');
  assert.deepEqual(
    afterClassRows.map(r => r.getAttribute('data-event-id')),
    ['think-1', 'hook-2', 'hook-3'],
    'class-mutated row replaced in exact order with zero stale duplicates'
  );
  assert.equal(pop.querySelectorAll('.au-hid[data-event-id="hook-2"]').length, 1, 'exactly one row for hook-2 after class change');
  assert.notEqual(afterClassRows[1], oldMiddle, 'changed row replaced with fresh clone');
  assert.equal(afterClassRows[1].classList.contains('au-sel'), true, 'replacement clone carries updated class');
  assert.equal(afterClassRows[0], firstSibling, 'preceding unaffected sibling keeps exact node identity');
  assert.equal(afterClassRows[0].focused, true, 'preceding sibling focus preserved');
  assert.equal(afterClassRows[2], lastSibling, 'following unaffected sibling keeps exact node identity');

  // 2) Mutate middle row's source text and reconcile.
  const midAfterClass = afterClassRows[1];
  const srcTitle = srcMiddle.querySelector('.au-hid-title') || srcMiddle;
  srcTitle.textContent = 'middle hook updated';
  ctx.auReconcileRows();

  const afterTextRows = pop.querySelectorAll('.au-hid[data-event-id]');
  assert.deepEqual(
    afterTextRows.map(r => r.getAttribute('data-event-id')),
    ['think-1', 'hook-2', 'hook-3'],
    'text-mutated row replaced in exact order with zero stale duplicates'
  );
  assert.equal(pop.querySelectorAll('.au-hid[data-event-id="hook-2"]').length, 1, 'exactly one row for hook-2 after text change');
  assert.notEqual(afterTextRows[1], midAfterClass, 'text-mutated row replaced with fresh clone');
  assert.ok(afterTextRows[1].textContent.includes('middle hook updated'), 'replacement clone carries updated text');
  assert.equal(afterTextRows[0], firstSibling, 'preceding sibling identity preserved after text change');
  assert.equal(afterTextRows[2], lastSibling, 'following sibling identity preserved after text change');
  assert.equal(countDomOps(dom, () => ctx.auReconcileRows()), 0, 'subsequent no-op reconcile performs zero DOM ops');
});

test('conversation popup scroll/resize phases and cancellation reject stale placements', () => {
  const dom = makeFakeDOM();
  const reads = [], writes = [], cancelled = [], listeners = {};
  let phase = '', measured = 0, y = 100;
  const scheduler = {
    readPhase(fn, job) { reads.splice(0, reads.length, { fn, job }); },
    writePhase(fn, job) { writes.splice(0, writes.length, { fn, job }); },
    cancelOwner(owner) { cancelled.push(owner); reads.length = writes.length = 0; }
  };
  const ctx = {
    doc: dom.doc, root: dom.rootEl, convo: dom.convo, setTimeout, clearTimeout,
    window: { wsLayoutScheduler: scheduler, innerWidth: 1280, innerHeight: 800,
      addEventListener(type, fn) { listeners[type] = fn; } }
  };
  vm.createContext(ctx);
  vm.runInContext(fs.readFileSync(__dirname + '/assets/dashboard-icapsule-pop.js', 'utf8'), ctx);
  const api = ctx.window.WsConvPop;
  const trigger = dom.doc.createElement('button');
  dom.convo.appendChild(trigger);
  trigger.getBoundingClientRect = () => {
    assert.notEqual(phase, 'listener');
    assert.notEqual(phase, 'write');
    measured++;
    return { left: 40, top: y, bottom: y + 20, right: 80 };
  };
  const open = () => api.open(trigger, { buildBody(body) { body.textContent = 'details'; } });
  const scroll = target => {
    phase = 'listener';
    dom.doc.dispatchEvent({ type: 'scroll', target: target || dom.convo });
    phase = '';
  };
  const read = () => { phase = 'read'; reads.shift().fn(); phase = ''; };
  const write = () => { phase = 'write'; writes.shift().fn(); phase = ''; };
  open();
  const pop = api.element();
  assert.equal(pop.style.top, '126px', 'initial placement is immediate');
  const initialReads = measured;
  y = 150;
  scroll(); scroll();
  assert.equal(measured, initialReads);
  assert.equal(reads.length, 1, 'same owner/key coalesces');
  assert.equal(reads[0].job.owner, 'conversation-popup');
  assert.equal(reads[0].job.key, 'placement');
  assert.equal(typeof reads[0].job.gen, 'number');
  read();
  assert.equal(pop.style.top, '126px', 'read phase does not write styles');
  write();
  assert.equal(pop.style.top, '176px');
  scroll(pop);
  assert.equal(reads.length, 0, 'popup internal scrolling is ignored');
  listeners.resize();
  const staleRead = reads[0].fn;
  api.close(false);
  assert.equal(reads.length, 0);
  open();
  const before = measured;
  staleRead();
  assert.equal(measured, before, 'cancelled read cannot measure a new open');
  scroll(); read();
  const staleWrite = writes[0].fn;
  api.close(false);
  assert.equal(writes.length, 0);
  y = 200; open();
  staleWrite();
  assert.equal(pop.style.top, '226px', 'cancelled write cannot place a new open');

  // A queued close must also be invalidated by a new open, even on the same anchor.
  dom.convo.removeChild(trigger);
  scroll(); read();
  const staleClose = writes[0].fn;
  dom.convo.appendChild(trigger);
  open();
  staleClose();
  assert.equal(api.isOpen(), true);
  dom.convo.removeChild(trigger);
  scroll(); read();
  assert.equal(api.isOpen(), true, 'read phase does not close');
  write();
  assert.equal(api.isOpen(), false);
  assert.equal(pop.querySelector('.d-conv-pop-body').textContent, '');
  dom.convo.appendChild(trigger);
  open();
  dom.convo.getBoundingClientRect = () => ({ top: 0, bottom: 50, height: 50 });
  scroll(); read();
  assert.equal(api.isOpen(), true, 'offscreen close waits for write phase');
  write();
  assert.equal(api.isOpen(), false, 'anchor outside conversation viewport closes');
  assert.ok(cancelled.every(owner => owner === 'conversation-popup'));
  scroll();
  assert.equal(reads.length, 0, 'closed popup queues no work');
});

function localizedWsT() {
  const enTable = JSON.parse(fs.readFileSync(__dirname + '/../wsi18n/tables/en.json', 'utf8'));
  return (key, ...args) => String(enTable[key] || key).replace(/\{(\d+)\}/g, (_, i) => (
    Number(i) < args.length ? String(args[Number(i)]) : '{' + i + '}'
  ));
}

test('audit display auIsProtocolNoiseEvent classifies thinking and hook summaries accurately', () => {
  const h = loadAuditRowsHelpers();

  // Suppressed thinking: encrypted/redacted/signed, empty, explicit zero bytes, or bare redacted subkind.
  for (const ev of [
    { id: 't-sig', kind: 'thinking', signature_only: true, thinking_empty: true },
    { id: 't-sig-only', kind: 'thinking', signature_only: true },
    { id: 't-empty', kind: 'thinking', thinking_empty: true },
    { id: 't-zero-bytes', kind: 'thinking', in_bytes: 0, out_bytes: 0 },
    { id: 't-redacted-empty', kind: 'thinking', subkind: 'redacted' }
  ]) {
    assert.equal(h.auIsProtocolNoiseEvent(ev), true, `expected ${ev.id} to be suppressed`);
  }

  // Preserved thinking: incomplete (including incomplete + signed or stored_trunc), non-empty, or legacy absent fields.
  for (const ev of [
    { id: 't-inc', kind: 'thinking', incomplete: true },
    { id: 't-inc-signed', kind: 'thinking', signature_only: true, thinking_empty: true, incomplete: true },
    { id: 't-trunc-signed', kind: 'thinking', signature_only: true, thinking_empty: true, stored_trunc: { out: { original_bytes: 120 } } },
    { id: 't-trunc-in', kind: 'thinking', thinking_empty: true, stored_trunc: { in: { original_bytes: 40 } } },
    { id: 't-nonempty-flag', kind: 'thinking', thinking_empty: false },
    { id: 't-legacy-absent', kind: 'thinking' },
    { id: 't-legacy-title', kind: 'thinking', title: 'check invariants' },
    { id: 't-legacy-bytes', kind: 'thinking', out_bytes: 24 },
    { id: 't-redacted-bytes', kind: 'thinking', subkind: 'redacted', out_bytes: 24 }
  ]) {
    assert.equal(h.auIsProtocolNoiseEvent(ev), false, `expected ${ev.id} to be preserved`);
  }

  // Suppressed hooks: started phases and confirmed silent_success completions.
  for (const ev of [
    { id: 'h-codex-start', kind: 'hook', hook: { phase: 'started', status: 'running' } },
    { id: 'h-claude-start', kind: 'hook', hook: { phase: 'hook_started' } },
    { id: 'h-codex-quiet', kind: 'hook', hook: { phase: 'completed', status: 'completed', silent_success: true } },
    { id: 'h-claude-quiet', kind: 'hook', hook: { phase: 'hook_response', outcome: 'success', exit_code: 0, silent_success: true } }
  ]) {
    assert.equal(h.auIsProtocolNoiseEvent(ev), true, `expected ${ev.id} to be suppressed`);
  }

  // Preserved hooks: legacy absent hook object, progress, unknown/ambiguous, dropped-stderr (success + exit 0 without silent_success), and informative outcomes.
  for (const ev of [
    { id: 'h-legacy-absent', kind: 'hook', subkind: 'PreToolUse', title: '{"threadId":"abc' },
    { id: 'h-progress-msg', kind: 'hook', hook: { phase: 'hook_progress', message: 'linting' } },
    { id: 'h-progress-bare', kind: 'hook', hook: { phase: 'hook_progress' } },
    { id: 'h-unknown-empty', kind: 'hook', hook: {} },
    { id: 'h-unknown-completed', kind: 'hook', hook: { phase: 'completed', status: 'completed' } },
    { id: 'h-missing-exit', kind: 'hook', hook: { phase: 'hook_response', outcome: 'success' } },
    { id: 'h-dropped-stderr', kind: 'hook', hook: { phase: 'hook_response', outcome: 'success', exit_code: 0 } },
    { id: 'h-failed', kind: 'hook', hook: { phase: 'completed', status: 'failed' } },
    { id: 'h-blocked', kind: 'hook', hook: { phase: 'completed', status: 'blocked' } },
    { id: 'h-denied', kind: 'hook', hook: { phase: 'completed', status: 'completed', outcome: 'denied' } },
    { id: 'h-exit2', kind: 'hook', hook: { phase: 'completed', status: 'completed', exit_code: 2 } },
    { id: 'h-message', kind: 'hook', hook: { phase: 'hook_response', outcome: 'success', exit_code: 0, message: 'warning' } }
  ]) {
    assert.equal(h.auIsProtocolNoiseEvent(ev), false, `expected ${ev.id} to be preserved`);
  }

  assert.equal(h.auIsProtocolNoiseEvent(null), false);
  assert.equal(h.auIsProtocolNoiseEvent({ kind: 'system', subkind: 'response' }), true);
  assert.equal(h.auIsProtocolNoiseEvent({ kind: 'system', subkind: 'error' }), false);
});

test('audit display auInterleavePlan filters noise before call attachment, turn counts, and standalone placement', () => {
  const h = loadAuditRowsHelpers();
  const at = (s) => '2026-11-20T10:00:' + String(s).padStart(2, '0') + 'Z';
  const entries = [
    { key: 'tools', el: 'tools', at: at(10), tools: [{ el: 'c1', key: 'tools:0', call: 'c1' }] },
    { key: 'turn', el: 'turn', turn: true, at: at(20), turnStart: at(0) }
  ];
  const events = [
    { id: 't-sig-call', seq: 1, kind: 'thinking', at: at(5), call_id: 'c1', signature_only: true, thinking_empty: true },
    { id: 'h-start-call', seq: 2, kind: 'hook', at: at(6), call_id: 'c1', hook: { phase: 'started', status: 'running' } },
    { id: 'h-info-call', seq: 3, kind: 'hook', at: at(7), call_id: 'c1', hook: { phase: 'completed', status: 'completed', exit_code: 2, message: 'lint failed' } },
    { id: 'h-dropped-stderr', seq: 4, kind: 'hook', at: at(12), hook: { phase: 'hook_response', outcome: 'success', exit_code: 0 } },
    { id: 'h-quiet-standalone', seq: 5, kind: 'hook', at: at(25), hook: { phase: 'hook_response', outcome: 'success', exit_code: 0, silent_success: true } },
    { id: 't-empty-standalone', seq: 6, kind: 'thinking', at: at(26), thinking_empty: true },
    { id: 't-inc-standalone', seq: 7, kind: 'thinking', at: at(27), signature_only: true, thinking_empty: true, incomplete: true },
    { id: 'h-legacy-standalone', seq: 8, kind: 'hook', at: at(28), subkind: 'PostToolUse' }
  ];

  const plan = h.auInterleavePlan(entries, events, { c1: true });
  assert.deepEqual(Array.from(plan.attached.c1.map((e) => e.id)), ['h-info-call']);
  const turnItems = plan.turns.get('turn');
  assert.deepEqual(Array.from(turnItems.map((it) => it.event.id)), ['h-dropped-stderr']);
  assert.equal(turnItems.auditCounts.hook, 2, 'counts both call-attached informative hook and turn dropped-stderr hook');
  assert.equal(turnItems.auditCounts.thinking || 0, 0, 'suppressed thinking is excluded from turn counts');
  assert.deepEqual(Array.from(plan.standalone.map((s) => s.event.id)), ['t-inc-standalone', 'h-legacy-standalone']);
});

test('audit display auFormatHiddenPreview and rendered rows show meaningful previews and localized exit placeholder without raw JSON or IDs', () => {
  const wsT = localizedWsT();
  const h = loadAuditRowsHelpers(wsT);
  const fmtBytes = (n) => n + ' B';
  const clippedObj = '{"threadId":"' + 'x'.repeat(148);
  const clippedArr = '[{"type":"hook"';

  assert.equal(
    h.auFormatHiddenPreview({ id: 'inc-signed', kind: 'thinking', incomplete: true, signature_only: true, thinking_empty: true }, fmtBytes),
    'Truncated thinking'
  );
  assert.equal(
    h.auFormatHiddenPreview({ id: 'inc-title', kind: 'thinking', incomplete: true, title: 'partial reasoning' }, fmtBytes),
    'Truncated thinking · partial reasoning'
  );
  assert.equal(
    h.auFormatHiddenPreview({ id: 'hook-exit-msg', kind: 'hook', hook: { phase: 'completed', status: 'completed', exit_code: 2, message: 'check scope' } }, fmtBytes),
    'exit 2 · check scope'
  );
  assert.equal(
    h.auFormatHiddenPreview({ id: 'hook-exit-only', kind: 'hook', hook: { phase: 'completed', status: 'completed', exit_code: 2 } }, fmtBytes),
    'exit 2'
  );
  assert.equal(
    h.auFormatHiddenPreview({ id: 'hook-fail-deny', kind: 'hook', hook: { phase: 'completed', status: 'failed', outcome: 'denied' } }, fmtBytes),
    'failed · denied'
  );
  assert.equal(
    h.auFormatHiddenPreview({ id: 'hook-dropped-stderr', kind: 'hook', hook: { phase: 'hook_response', outcome: 'success', exit_code: 0 } }, fmtBytes),
    'success'
  );
  assert.equal(
    h.auFormatHiddenPreview({ id: 'hook-exit-zero-only', kind: 'hook', hook: { phase: 'hook_response', exit_code: 0 } }, fmtBytes),
    'exit 0'
  );
  assert.equal(
    h.auFormatHiddenPreview({ id: 'hook-progress', kind: 'hook', hook: { phase: 'hook_progress', message: 'checking' } }, fmtBytes),
    'checking'
  );
  assert.equal(
    h.auFormatHiddenPreview({ id: 'hook-progress-bare', kind: 'hook', hook: { phase: 'hook_progress' } }, fmtBytes),
    'hook_progress'
  );
  assert.equal(
    h.auFormatHiddenPreview({ id: 'hook-unknown-completed', kind: 'hook', hook: { phase: 'completed', status: 'completed' } }, fmtBytes),
    'completed'
  );
  assert.equal(
    h.auFormatHiddenPreview({ id: 'secret-raw-id-1', kind: 'hook', title: clippedObj }, fmtBytes),
    'Hook'
  );
  assert.equal(
    h.auFormatHiddenPreview({ id: 'secret-raw-id-2', kind: 'hook', title: clippedArr }, fmtBytes),
    'Hook'
  );
  assert.equal(
    h.auFormatHiddenPreview({ id: 'secret-raw-id-3', kind: 'hook', subkind: 'PreToolUse', title: clippedObj }, fmtBytes),
    'PreToolUse'
  );

  // Verify rendered DOM .au-pv textContent and title through auReconcileRows.
  const f = turnFixture(true, undefined, wsT);
  f.add('dom-inc-signed', 1, 'thinking', 4, { signature_only: true, thinking_empty: true, incomplete: true });
  f.add('dom-dropped-stderr', 2, 'hook', 5, { hook: { phase: 'hook_response', outcome: 'success', exit_code: 0 } });
  f.add('dom-exit0-only', 3, 'hook', 5, { hook: { phase: 'hook_response', exit_code: 0 } });
  f.add('dom-exit2', 4, 'hook', 6, { call_id: 'c1', hook: { phase: 'completed', status: 'completed', exit_code: 2, message: 'lint failed' } });
  f.add('dom-raw-no-id', 5, 'hook', 7, { title: clippedObj });
  f.add('dom-unknown-empty', 6, 'hook', 8, { hook: {} });
  f.ctx.auReconcileRows();

  const cases = [
    ['dom-inc-signed', 'Truncated thinking'],
    ['dom-dropped-stderr', 'success'],
    ['dom-exit0-only', 'exit 0'],
    ['dom-exit2', 'exit 2 · lint failed'],
    ['dom-raw-no-id', 'Hook'],
    ['dom-unknown-empty', 'Hook']
  ];
  for (const [id, want] of cases) {
    const row = rowById(f.dom, id);
    assert.ok(row, `expected row ${id} in DOM`);
    const pv = row.querySelector('.au-pv');
    assert.equal(pv.textContent, want, `${id} preview text`);
    assert.equal(pv.title, want, `${id} preview title`);
    assert.ok(!pv.textContent.includes(id), `${id} preview must not expose raw event id`);
    assert.ok(!pv.textContent.includes('{'), `${id} preview must not expose raw clipped JSON`);
  }
});

test('audit display renders mixed turns, hides fully suppressed turns, and retains suppressed events in index', () => {
  const wsT = localizedWsT();
  const f = turnFixture(true, undefined, wsT);

  // 1) Fully suppressed turn (attached + turn-scoped).
  f.add('sup-think-sig', 1, 'thinking', 4, { signature_only: true, thinking_empty: true });
  f.add('sup-think-empty', 2, 'thinking', 5, { thinking_empty: true });
  f.add('sup-hook-start', 3, 'hook', 6, { call_id: 'c1', hook: { phase: 'started', status: 'running' } });
  f.add('sup-hook-quiet', 4, 'hook', 7, { hook: { phase: 'hook_response', outcome: 'success', exit_code: 0, silent_success: true } });
  f.ctx.auReconcileRows();

  const countsEl = f.turn.querySelector('.turn-audit-counts');
  assert.equal(countsEl.textContent, '');
  assert.equal(countsEl.hidden, true);
  assert.equal(f.turn.hasAttribute('data-has-audit'), false);
  assert.equal(f.turn.querySelector('.conv-audit-items').children.length, 0);
  assert.equal(f.call.querySelector('.conv-audit-items').children.length, 0);
  assert.equal(f.dom.centries.querySelectorAll('.au-hid').length, 0);
  for (const id of ['sup-think-sig', 'sup-think-empty', 'sup-hook-start', 'sup-hook-quiet']) {
    assert.ok(f.ctx.auEventsById[id], `suppressed event ${id} retained in auEventsById`);
  }

  // 2) Mixed turn: add informative, progress, unknown, dropped-stderr, and incomplete+signed events.
  f.add('vis-inc-signed', 5, 'thinking', 8, { signature_only: true, thinking_empty: true, incomplete: true });
  f.add('vis-hook-dropped', 6, 'hook', 9, { hook: { phase: 'hook_response', outcome: 'success', exit_code: 0 } });
  f.add('vis-hook-call-fail', 7, 'hook', 10, { call_id: 'c1', hook: { phase: 'completed', status: 'failed', exit_code: 1 } });
  f.add('vis-hook-progress', 8, 'hook', 11, { hook: { phase: 'hook_progress', message: 'running checks' } });
  f.add('vis-hook-unknown', 9, 'hook', 12, { hook: { phase: 'completed', status: 'completed' } });
  f.ctx.auReconcileRows();

  assert.equal(countsEl.hidden, false);
  assert.equal(countsEl.textContent, 'Hook 4 · Thinking 1');
  assert.equal(f.turn.hasAttribute('data-has-audit'), true);
  for (const id of ['sup-think-sig', 'sup-think-empty', 'sup-hook-start', 'sup-hook-quiet']) {
    assert.equal(rowById(f.dom, id), null, `suppressed ${id} stays absent from DOM`);
    assert.ok(f.ctx.auEventsById[id], `suppressed ${id} stays retained in auEventsById`);
  }
  assert.equal(rowById(f.dom, 'vis-hook-call-fail')?.parentNode, f.call.querySelector('.conv-audit-items'));
  for (const id of ['vis-inc-signed', 'vis-hook-dropped', 'vis-hook-progress', 'vis-hook-unknown']) {
    assert.equal(rowById(f.dom, id)?.parentNode, f.turn.querySelector('.conv-audit-items'));
  }
});

test('audit display handles history replay and live incremental updates with index retention', async () => {
  const wsT = localizedWsT();
  const urls = [];
  let liveBatch = 0;
  const at = (s) => '2026-11-20T10:00:' + String(s).padStart(2, '0') + 'Z';

  const { ctx, dom } = raceRowsHarness(async (url) => {
    urls.push(url);
    const q = new URL(url, 'http://fixture').searchParams;
    if (q.get('until')) {
      return auditPage({ events: [], end: true });
    }
    const after = q.get('after');
    if (!after) {
      return auditPage({
        events: [
          { id: 'h-think-sig', seq: 1, kind: 'thinking', at: at(2), signature_only: true, thinking_empty: true },
          { id: 'h-hook-silent', seq: 2, kind: 'hook', at: at(3), hook: { phase: 'completed', status: 'completed', silent_success: true } },
          { id: 'h-think-inc', seq: 3, kind: 'thinking', at: at(4), signature_only: true, thinking_empty: true, incomplete: true },
          { id: 'h-hook-dropped', seq: 4, kind: 'hook', at: at(5), hook: { phase: 'hook_response', outcome: 'success', exit_code: 0 } },
          { id: 'h-hook-legacy-raw', seq: 5, kind: 'hook', at: at(6), title: '{"threadId":"' + 'x'.repeat(148) }
        ],
        before: 'h-think-sig',
        after: 'cur-hist',
        end: true
      });
    }
    if (after === 'cur-hist' && liveBatch === 1) {
      return auditPage({
        events: [
          { id: 'l-hook-start', seq: 6, kind: 'hook', at: at(11), hook: { phase: 'started', status: 'running' } },
          { id: 'l-hook-silent', seq: 7, kind: 'hook', at: at(12), hook: { phase: 'hook_response', outcome: 'success', exit_code: 0, silent_success: true } },
          { id: 'l-think-empty', seq: 8, kind: 'thinking', at: at(13), thinking_empty: true }
        ],
        after: 'cur-live-1'
      });
    }
    if (after === 'cur-live-1' && liveBatch === 2) {
      return auditPage({
        events: [
          { id: 'l-think-sig', seq: 9, kind: 'thinking', at: at(14), signature_only: true },
          { id: 'l-hook-fail', seq: 10, kind: 'hook', at: at(15), call_id: 'c1', hook: { phase: 'completed', status: 'failed', exit_code: 3, message: 'policy failed' } }
        ],
        after: 'cur-live-2'
      });
    }
    return auditPage({ events: [], after });
  }, wsT);

  const tools = new dom.El('DIV');
  tools.className = 'au-tools';
  tools.setAttribute('data-entry', 'tools');
  tools.setAttribute('data-at', at(10));
  const call = new dom.El('DETAILS');
  call.className = 'au-call-details';
  const sum = new dom.El('SUMMARY');
  sum.className = 'au-row';
  sum.setAttribute('data-call', 'c1');
  call.appendChild(sum);
  call.appendChild(itemsSlot(dom));
  tools.appendChild(call);
  dom.centries.appendChild(tools);
  const turn = addTurn(dom, 'turn-1', at(20));

  // 1) History replay.
  dom.doc.dispatchEvent({ type: 'ws-history-page', detail: { oldestAt: at(1), end: true } });
  await ctx.auFetchQueue;
  await Promise.resolve();

  for (const id of ['h-think-sig', 'h-hook-silent', 'h-think-inc', 'h-hook-dropped', 'h-hook-legacy-raw']) {
    assert.ok(ctx.auEventsById[id], `history replay retains ${id} in index`);
  }
  assert.equal(rowById(dom, 'h-think-sig'), null);
  assert.equal(rowById(dom, 'h-hook-silent'), null);
  assert.equal(rowById(dom, 'h-think-inc')?.querySelector('.au-pv').textContent, 'Truncated thinking');
  assert.equal(rowById(dom, 'h-hook-dropped')?.querySelector('.au-pv').textContent, 'success');
  assert.equal(rowById(dom, 'h-hook-legacy-raw')?.querySelector('.au-pv').textContent, 'Hook');
  assert.equal(turn.querySelector('.turn-audit-counts').textContent, 'Hook 2 · Thinking 1');

  // 2) Live increment #1: suppressed-only delta advances cursor and index without DOM rows or count inflation.
  liveBatch = 1;
  dom.doc.dispatchEvent({ type: 'ws-entries-merged', detail: { oldestAt: at(1) } });
  await ctx.auFetchQueue;
  await Promise.resolve();

  assert.ok(urls.some((u) => u.includes('after=cur-hist') && u.includes('include_archived=0')));
  assert.equal(ctx.auLatestAfter, 'cur-live-1');
  for (const id of ['l-hook-start', 'l-hook-silent', 'l-think-empty']) {
    assert.ok(ctx.auEventsById[id], `live suppressed ${id} retained in index`);
    assert.equal(rowById(dom, id), null, `live suppressed ${id} absent from DOM`);
  }
  assert.equal(turn.querySelector('.turn-audit-counts').textContent, 'Hook 2 · Thinking 1');

  // 3) Live increment #2: mixed delta renders informative call-attached hook and ignores suppressed thinking.
  liveBatch = 2;
  dom.doc.dispatchEvent({ type: 'ws-entries-merged', detail: { oldestAt: at(1) } });
  await ctx.auFetchQueue;
  await Promise.resolve();

  assert.equal(ctx.auLatestAfter, 'cur-live-2');
  assert.ok(ctx.auEventsById['l-think-sig'], 'live suppressed thinking retained in index');
  assert.equal(rowById(dom, 'l-think-sig'), null);
  const failRow = rowById(dom, 'l-hook-fail');
  assert.ok(failRow, 'informative live hook rendered');
  assert.equal(failRow.parentNode, call.querySelector('.conv-audit-items'));
  assert.equal(failRow.querySelector('.au-pv').textContent, 'failed · exit 3 · policy failed');
  assert.equal(failRow.querySelector('.au-pv').title, 'failed · exit 3 · policy failed');
  assert.equal(turn.querySelector('.turn-audit-counts').textContent, 'Hook 3 · Thinking 1');
});

function inlinePreview(answer) {
  const urls = [];
  const f = turnFixture(false, async url => {
    urls.push(url);
    if (url.includes('/events?call=')) return answer(url);
    return auditPage({ data: url.includes('part=out') ? 'output' : 'input', end: true });
  });
  const toggle = async (open) => {
    f.call.toggleAttribute('open', open);
    f.dom.doc.dispatchEvent({ type: 'toggle', target: f.call });
    await new Promise(setImmediate);
    await new Promise(setImmediate);
  };
  const lookups = () => urls.filter(u => u.includes('/events?call='));
  return { f, urls, toggle, lookups };
}
const rawLookup = '/s/s1/audit/events?call=c1&include_archived=0';
const archiveLookup = '/s/s1/audit/events?call=c1&include_archived=1';
const heldCall = {
  call: { id: 'in1', in_bytes: 5 },
  events: [{ id: 'r1', call_id: 'c1', kind: 'tool_result', out_bytes: 6 }]
};

test('inline preview of a call RAW holds sends exactly one lookup', async () => {
  const p = inlinePreview(() => auditPage(heldCall));
  await p.toggle(true);
  assert.deepEqual(p.lookups(), [rawLookup]);
  assert.equal(p.f.call.querySelector('.au-call-input')?.textContent, 'input');
});

test('inline preview falls back to the archive and shows its input and output', async () => {
  const p = inlinePreview(url => auditPage(url === rawLookup ? { call: null, events: [] } : heldCall));
  await p.toggle(true);
  assert.deepEqual(p.lookups(), [rawLookup, archiveLookup]);
  assert.equal(p.f.call.querySelector('.au-call-input')?.textContent, 'input');
  assert.ok(p.urls.some(u => u.includes('/event/r1?part=out')), p.urls.join(' '));
});

for (const [label, archive] of [
  ['fails', () => ({ ok: false, status: 503 })],
  ['is incomplete without a call', () => auditPage({ call: null, events: [], incomplete: true })]
]) {
  test('inline preview renders no partial answer and retries when the archive lookup ' + label, async () => {
    let recovered = false;
    const p = inlinePreview(url => {
      if (url === rawLookup) return auditPage({ call: null, events: heldCall.events });
      return recovered ? auditPage(heldCall) : archive();
    });
    await p.toggle(true);
    assert.deepEqual(p.urls, [rawLookup, archiveLookup]);
    assert.equal(p.f.call.hasAttribute('data-au-preview'), false);
    assert.equal(p.f.call.querySelector('.au-call-input'), null);
    recovered = true;
    await p.toggle(false);
    await p.toggle(true);
    assert.deepEqual(p.lookups(), [rawLookup, archiveLookup, rawLookup, archiveLookup]);
    assert.equal(p.f.call.querySelector('.au-call-input')?.textContent, 'input');
  });
}

const spanFrom = '2026-11-20T10:00:00Z';
const incompletePage = (before, events = []) => ({ events, before, after: '', end: false, incomplete: true });
function pagedRows(pages) {
  const urls = [];
  const h = raceRowsHarness(async url => {
    urls.push(url);
    return auditPage(pages[Math.min(urls.length, pages.length) - 1]);
  });
  return { ...h, urls };
}

for (const since of [spanFrom, '']) {
  const span = since ? 'bounded' : 'unbounded';
  test(span + ' interval fetch continues over an incomplete empty page', async () => {
    const { ctx, urls } = pagedRows([incompletePage('cur1'), { events: [{ id: 'a', kind: 'thinking', at: spanFrom }], end: true }]);
    const res = await ctx.auFetchInterval(since, '', false);
    assert.equal(urls.length, 2);
    assert.equal(urlParams(urls[1]).get('before'), 'cur1');
    assert.equal(res.capped, false);
    assert.equal(res.unknown, false);
    assert.ok(ctx.auEventsById.a);
  });
  for (const [label, pages, requests] of [
    ['a repeated cursor', [incompletePage('cur1'), incompletePage('cur1')], 2],
    ['a missing cursor', [incompletePage('')], 1]
  ]) {
    test(span + ' interval fetch stops unknown and claims no coverage on ' + label, async () => {
      const { ctx, urls } = pagedRows(pages);
      const res = await ctx.auFetchInterval(since, '', false);
      assert.equal(urls.length, requests);
      assert.equal(res.unknown, true);
      assert.equal(res.capped, true);
      assert.equal(ctx.auCoveredFrom(res, since), '');
    });
  }
}

test('coverage floor stays at the returned events when the resume cursor lies below them', async () => {
  const at = '2026-11-20T10:00:05Z';
  const { ctx } = pagedRows([incompletePage('deep', [{ id: 'a', kind: 'thinking', at }]), incompletePage('deep')]);
  const res = await ctx.auFetchInterval(spanFrom, '', false);
  assert.equal(res.unknown, true);
  assert.equal(ctx.auCoveredFrom(res, spanFrom), at);
});

test('a stuck walk marks neither coverage nor the unbounded fetch done', async () => {
  const { ctx, dom } = pagedRows([incompletePage('')]);
  dom.doc.dispatchEvent({ type: 'ws-entries-merged', detail: { oldestAt: spanFrom } });
  await ctx.auFetchQueue;
  assert.equal(ctx.auCoveredSince, '');
  dom.doc.dispatchEvent({ type: 'ws-history-page', detail: { oldestAt: '', end: true, empty: true } });
  await ctx.auFetchQueue;
  assert.equal(ctx.auUnboundedDone, false);
});

test('live refresh continues over an incomplete empty page', async () => {
  const { ctx, urls } = pagedRows([{ events: [], after: 'scanned', incomplete: true, end: true }, { events: [], after: 'scanned', end: true }]);
  ctx.auLatestAfter = 'start';
  await ctx.auRefreshLatestAfter();
  assert.equal(urls.length, 2);
  assert.equal(urlParams(urls[1]).get('after'), 'scanned');
});

const positionedPage = (before, cursor_position) => ({ ...incompletePage(before), cursor_position });
const sentCursors = (urls, name) => urls.map(u => [urlParams(u).get(name), urlParams(u).get('cursor_position')]);

test('interval fetch sends each cursor with the position it came with', async () => {
  const { ctx, urls } = pagedRows([positionedPage('x', 'p1'), positionedPage('x', 'p2'), { events: [], before: 'y', end: false },
    positionedPage('y', 'p3'), positionedPage('y', 'p3')]);
  const res = await ctx.auFetchInterval(spanFrom, '', false);
  assert.deepEqual(sentCursors(urls, 'before'), [[null, null], ['x', 'p1'], ['x', 'p2'], ['y', null], ['y', 'p3']]);
  assert.equal(res.unknown, true);
});

test('interval fetch takes the live cursor from the first page holding one', async () => {
  const { ctx } = pagedRows([incompletePage('cur1'),
    { events: [{ id: 'a', kind: 'thinking', at: spanFrom }], after: 'live', end: true }]);
  await ctx.auFetchInterval(spanFrom, '', true);
  assert.equal(ctx.auLatestAfter, 'live');
});

test('a stale interval cursor restarts and drops what the first walk gathered', async () => {
  const urls = [];
  const { ctx } = raceRowsHarness(async url => {
    urls.push(url);
    if (urls.length === 1) return auditPage({ ...positionedPage('x', 'p1'), after: 'stale',
      events: [{ id: 'old', kind: 'thinking', at: spanFrom }] });
    if (urls.length === 2) return { ok: false, status: 410 };
    if (urls.length === 3) return auditPage(incompletePage('z'));
    return auditPage(incompletePage(''));
  });
  const res = await ctx.auFetchInterval(spanFrom, '', true);
  assert.deepEqual(sentCursors(urls, 'before'), [[null, null], ['x', 'p1'], [null, null], ['z', null]]);
  assert.equal(res.floor, '');
  assert.equal(ctx.auLatestAfter, '');
});

test('interval fetch over endless new cursors stops at the page cap and ends unknown', async () => {
  let n = 0;
  const { ctx } = raceRowsHarness(async () => auditPage(incompletePage('cur' + ++n)));
  const res = await ctx.auFetchInterval(spanFrom, '', false);
  assert.equal(n, ctx.AU_MAX_INTERVAL_PAGES);
  assert.equal(res.capped, true);
  assert.equal(res.floor, '');
  assert.equal(ctx.auCoveredFrom(res, spanFrom), '');
});

test('live refresh resumes by position and drops it after a complete page', async () => {
  const { ctx, urls } = pagedRows([
    { events: [], after: 'x', incomplete: true, cursor_position: 'p1', end: true },
    { events: [], after: 'x', incomplete: true, cursor_position: 'p2', end: true },
    { events: [{ id: 'a', kind: 'thinking' }], after: 'y', end: true },
    { events: [], after: 'y', end: true }
  ]);
  ctx.auLatestAfter = 'start';
  await ctx.auRefreshLatestAfter();
  assert.deepEqual(sentCursors(urls, 'after'), [['start', null], ['x', 'p1'], ['x', 'p2'], ['y', null]]);
});

test('inline preview shows a cut answer with a notice, also from its cache', async () => {
  const p = inlinePreview(() => auditPage({ ...heldCall, incomplete: true, truncated: true }));
  await p.toggle(true);
  assert.equal(p.f.call.querySelector('.au-call-input')?.textContent, 'input');
  assert.equal(p.f.call.querySelector('.au-call-cut')?.textContent, 'js.audit.call.truncated');
  p.f.call.removeChild(p.f.call.querySelector('.au-call-cut'));
  p.f.call.removeAttribute('data-au-preview');
  await p.toggle(false);
  await p.toggle(true);
  assert.deepEqual(p.lookups(), [rawLookup]);
  assert.ok(p.f.call.querySelector('.au-call-cut'), 'cached preview keeps the notice');
});

test('inline preview takes a cut archive answer without the call as final', async () => {
  const p = inlinePreview(url => auditPage(url === rawLookup ? { call: null, events: [] }
    : { call: null, events: heldCall.events, incomplete: true, truncated: true }));
  await p.toggle(true);
  assert.ok(p.f.call.querySelector('.au-call-cut'));
  assert.equal(p.f.call.hasAttribute('data-au-preview'), true);
  await p.toggle(false);
  await p.toggle(true);
  assert.deepEqual(p.lookups(), [rawLookup, archiveLookup]);
});
