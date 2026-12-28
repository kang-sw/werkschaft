const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { heldFilesSource } = require('./composer-files-harness.cjs');
const { makeFakeDOM } = require('./audit-rows-fake-dom.cjs');
const { readAssetSource } = require('./asset-source.cjs');
const source = name => readAssetSource('wsdashboard', name + '.js');
const extractFn = (src, name) => {
  const at = src.indexOf('  function ' + name + '(');
  assert.ok(at >= 0, 'function ' + name + ' missing');
  const end = src.indexOf('\n  }\n', at);
  assert.ok(end > at, 'function ' + name + ' end missing');
  return src.slice(at, end + 4);
};
const tick = () => new Promise(resolve => setImmediate(resolve));
const deferred = () => {
  let resolve, reject;
  const promise = new Promise((yes, no) => { resolve = yes; reject = no; });
  return { promise, resolve, reject };
};
const response = (value, status = 200) => ({ ok: status < 400, status, json: async () => value, text: async () => JSON.stringify(value) });

function harness() {
  const dom = makeFakeDOM(), timers = new Map(), frames = new Map(), requests = [], observers = [];
  const { El, rootEl, doc, convo, rEntries } = dom;
  let seq = 0, writes = 0, layouts = 0;
  El.prototype.remove = function () { if (this.parentNode) this.parentNode.removeChild(this); };
  El.prototype.contains = function (el) { for (; el; el = el.parentNode) if (el === this) return true; return false; };
  El.prototype.getBoundingClientRect = function () { layouts++; return { left: 50, top: 50, right: 650, bottom: 550, width: 600, height: 500 }; };
  El.prototype.removeEventListener = function (type, fn) { this.listeners[type] = (this.listeners[type] || []).filter(f => f !== fn); };
  const insert = El.prototype.insertBefore;
  El.prototype.insertBefore = function (...args) { writes++; return insert.apply(this, args); };
  doc.body = new El('body'); rootEl.appendChild(doc.body); doc.body.appendChild(convo);
  doc.documentElement = rootEl; doc.activeElement = doc.body;
  doc.querySelector = sel => rootEl.querySelector(sel);
  doc.removeEventListener = El.prototype.removeEventListener;
  const byId = doc.getElementById;
  const live = new El('div'); live.id = 'r-convlive'; convo.appendChild(live);
  doc.getElementById = id => id === 'r-convlive' ? live : byId(id);
  class MutationObserver {
    constructor(fn) { this.fn = fn; observers.push(this); }
    observe() { this.active = true; }
    disconnect() { this.active = false; }
  }
  const ctx = {
    console, Promise, AbortController, WeakMap, WeakSet, Map, Set,
    doc, root: rootEl, rid: 's1', hostedPage: true,
    $: id => doc.getElementById(id),
    q: (sel, base = doc.body) => {
      if (sel.includes(':not([data-au-hydrated])')) return Array.from(base.querySelectorAll('.au-row[data-call]')).filter(el => !el.hasAttribute('data-au-hydrated'));
      return base.querySelectorAll(sel);
    },
    region: name => name === 'entries' ? rEntries : name === 'convlive' ? live : null,
    wsT: key => key, noteWarn: () => { ctx.warnings++; }, noteOk: () => { ctx.notices++; }, toast: () => { ctx.warnings++; },
    warnings: 0, notices: 0, innerWidth: 1440, innerHeight: 900,
    recomputeVoiceInput: () => {},
    addEventListener() {}, MutationObserver,
    CustomEvent: function (type, opts) { this.type = type; this.detail = opts && opts.detail; },
    setTimeout: fn => { const id = ++seq; timers.set(id, fn); return id; }, clearTimeout: id => timers.delete(id),
    requestAnimationFrame: fn => { const id = ++seq; frames.set(id, fn); return id; }, cancelAnimationFrame: id => frames.delete(id),
    fetch: (url, options) => {
      const result = deferred(); requests.push({ url, options, ...result }); return result.promise;
    }
  };
  ctx.window = ctx;
  ctx.ctext = null;
  ctx.inlineRows = () => [];
  vm.createContext(ctx);
  const run = code => vm.runInContext(code, ctx);
  run(source('dashboard-session-scope'));
  run(source('dashboard-bundles'));
  run(['hasWindowCapture', 'returnedCaptureSlots', 'returnedWindowCaptureSlots'].map(name => extractFn(source('dashboard-composer-delivery'), name)).join('\n'));
  run(['swapStepBegin', 'swapStep'].map(name => extractFn(source('dashboard-session-swap'), name)).join(String.fromCharCode(10)));
  const reset = () => run('sessionEpoch++; sessionDispose(); sessionRun(sessionResetHooks);');
  const boot = rid => { ctx.rid = rid; rootEl.setAttribute('data-rid', rid); run('sessionRun(sessionBootHooks);'); };
  const flush = map => { const jobs = [...map.values()]; map.clear(); jobs.forEach(fn => fn()); };
  return { ...dom, ctx, run, reset, boot, timers, frames, requests, observers, live,
    flushTimers: () => flush(timers), flushFrames: () => flush(frames), costs: () => ({ writes, layouts }) };
}

function loadCancelEntry(h) {
  h.run(source('dashboard-cancel-journal') + '\n' + extractFn(source('dashboard-composer-delivery'), 'cancelEntry'));
}

function auditHarness() {
  const h = harness();
  h.run(source('dashboard-audit-window') + '\n' + source('dashboard-audit'));
  // The fixture supplies the DOM that innerHTML creates in a browser.
  h.ctx.auBuildWindowDOM = win => {
    win.el = h.doc.createElement('div'); win.el.className = 'au-win';
    for (const cls of ['au-whd', 'au-resize', 'au-panel', 'au-sinp', 'au-scnt']) {
      const el = h.doc.createElement('div'); el.className = cls; win.el.appendChild(el);
    }
  };
  return h;
}

test('floating audit reset closes pinned windows, aborts reads and clears hydration, focus, scrims and timers', async () => {
  const h = auditHarness(), c = h.ctx;
  const win = c.auEnsureWindow('in'); win.pinned = true;
  c.auFetchCallEnvelopes(win, 'input', 'output');
  c.auHydratedSessions.s1 = { events: [{ id: 'secret' }] };
  c.auHydrateTimer = c.setTimeout(() => assert.fail('old hydration timer'));
  c.auMutDirty = true; c.auMutRaf = c.requestAnimationFrame(() => assert.fail('old mutation frame'));
  const hd = win.el.querySelector('.au-whd');
  hd.dispatchEvent({ type: 'pointerdown', button: 0, clientX: 0, clientY: 0, target: hd, preventDefault() {} });
  assert.equal(h.doc.listeners.pointermove.length, 1);
  h.reset(); h.reset(); h.boot('s2');
  assert.equal(c.WsAudit.windows().length, 0);
  assert.equal(win.el.isConnected, false);
  assert.equal(h.doc.listeners.pointermove.length, 0);
  assert.equal(c.auFocusedWin, null);
  assert.equal(c.auScrimEl, null); assert.equal(c.auSheetBackEl, null);
  assert.equal(h.rootEl.hasAttribute('data-au-darkroom'), false);
  assert.equal(Object.keys(c.auHydratedSessions).length, 0);
  assert.equal(h.timers.size + h.frames.size, 0);
  assert.ok(h.requests.every(r => r.options.signal.aborted));
  const costs = h.costs();
  for (const req of h.requests) req.resolve(response({ id: 'input', in: 'OLD SECRET' }));
  await tick();
  assert.deepEqual(h.costs(), costs, 'late completions cause zero DOM writes or layout reads');
  assert.equal(win.activeEnvelope, null); assert.equal(Object.keys(win.cache).length, 0);
  const before = h.requests.length;
  c.auFetchEnvelope(win, 'old'); c.auLoadCallIntoWindow(win, 'old');
  assert.equal(h.requests.length, before, 'closed window cannot target the new rid');
  const next = c.auEnsureWindow(); c.auFetchEnvelope(next, 'input');
  assert.match(h.requests.at(-1).url, /^\/s\/s2\/audit\/event\/input/);
});

test('ordinary audit close disposes unpinned windows and aborts response bodies still being read', async () => {
  const h = auditHarness(), c = h.ctx;
  const pinned = c.auEnsureWindow(); pinned.pinned = true;
  const win = c.auEnsureWindow('in');
  c.auFetchEnvelope(win, 'event');
  const req = h.requests[0], body = deferred();
  req.resolve({ ok: true, json: () => body.promise }); await tick();
  assert.equal(req.options.signal.aborted, false);
  win.activeEnvelope = { id: 'event', kind: 'tool_call', in: 'old' }; win.search = 'old';
  c.auSpansFor(win, win.activeEnvelope);
  const spans = h.requests.at(-1);
  c.auCloseUnpinned();
  assert.equal(c.auWindows.length, 1); assert.equal(c.auWindows[0], pinned);
  assert.ok(req.options.signal.aborted && spans.options.signal.aborted);
  body.resolve({ id: 'event', in: 'OLD SECRET' }); spans.resolve(response({ matches: {} })); await tick();
  assert.equal(win.activeEnvelope, null); assert.equal(Object.keys(win.cache).length, 0);
  assert.equal(c.auRequests.size, 0);
  h.reset(); assert.equal(c.auWindows.length, 0);
});

test('audit hydration rejects old pages and stale 410 retries even after returning to the same rid', async () => {
  for (const status of [200, 410]) {
    const h = auditHarness(), c = h.ctx;
    const row = h.doc.createElement('div'); row.className = 'au-row'; row.setAttribute('data-call', 'call'); h.convo.appendChild(row);
    const pending = c.auHydrateCalls(), req = h.requests.at(-1);
    assert.match(req.url, /^\/s\/s1\/audit\/events/);
    h.reset(); h.boot('s1');
    req.resolve(response({ events: [{ id: 'old', call_id: 'call', kind: 'tool_call' }], end: true }, status));
    await pending;
    assert.equal(row.hasAttribute('data-au-hydrated'), false);
    assert.equal(h.requests.length, 1, 'stale page cannot trigger another request');
    assert.equal(Object.keys(c.auHydratedSessions).length, 0);
  }
});

test('audit spans and range paging discard stale success and error completions', async () => {
  for (const fail of [false, true]) {
    const h = auditHarness(), c = h.ctx, win = c.auEnsureWindow('in');
    const ev = { id: 'event', kind: 'tool_call', in: 'old', range: { in: { offset: 3 } } };
    win.activeEnvelope = ev; win.search = 'old';
    c.auSpansFor(win, ev);
    const pending = c.auLoadMorePart(win, 'in', 3);
    assert.ok(h.requests.every(r => r.url.startsWith('/s/s1/')));
    h.reset(); h.boot('s2');
    assert.ok(h.requests.every(r => r.options.signal.aborted));
    for (const req of h.requests) {
      if (fail) req.reject(new Error('late failure'));
      else req.resolve(response({ matches: { in: { spans: [] } }, data: ' SECRET', next: 10, end: true }));
    }
    assert.equal(await pending, false); await tick();
    assert.equal(ev.in, 'old'); assert.equal(win.spans, null);
    assert.equal(c.warnings, 0);
  }
});

function rowsHarness() {
  const h = harness();
  h.ctx.WsAudit = { syncSelection() {} };
  const audit = source('dashboard-audit');
  h.run(audit.slice(audit.indexOf('  function auLookupCall('), audit.indexOf('  function auAutoEventTab(')));
  h.run(source('dashboard-audit-plan') + '\n' + source('dashboard-audit-rows'));
  h.flushFrames(); h.flushFrames(); h.flushTimers();
  const boot = h.boot;
  h.boot = rid => { boot(rid); h.flushFrames(); h.flushFrames(); h.flushTimers(); };
  return h;
}

test('inline audit rebinds rid, clears coverage, caches, failed jobs and queue without waiting for old requests', async () => {
  const h = rowsHarness(), c = h.ctx;
  await tick();
  const old = h.requests[0]; assert.match(old.url, /^\/s\/s1\/audit\/events/);
  const focused = h.doc.createElement('div'); focused.classList.add('au-cur');
  c.auFocusedAuditEl = focused;
  c.auEventsById.secret = { id: 'secret' };
  c.auPreviewCache.set('call', ['SECRET']);
  c.auCoveredSince = 'old'; c.auLatestAfter = 'old-cursor';
  c.auOpenBelowDone = c.auUnboundedDone = c.auReset410Done = true;
  c.auFailedJobs.push(() => assert.fail('old failed job'));
  c.auScheduleReconcile();
  h.reset();
  assert.equal(c.auEpoch, 1); assert.equal(c.auRowsRid, '');
  assert.equal(c.auCoveredSince, ''); assert.equal(c.auLatestAfter, '');
  assert.equal(c.auOpenBelowDone || c.auUnboundedDone || c.auReset410Done, false);
  assert.equal(c.auPreviewCache.size, 0); assert.equal(c.auFailedJobs.length, 0);
  assert.equal(Object.keys(c.auEventsById).length, 0); assert.equal(h.frames.size + h.timers.size, 0);
  assert.equal(focused.classList.contains('au-cur'), false);
  h.boot('s2'); await tick();
  const next = h.requests[1]; assert.match(next.url, /^\/s\/s2\/audit\/events/);
  old.resolve(response({ events: [{ id: 'secret', kind: 'system' }], after: 'old-cursor', end: true }));
  await tick();
  assert.equal(Object.keys(c.auEventsById).length, 0);
  assert.equal(c.auUnboundedDone, false, 'old completion cannot mark new fetch complete');
  next.resolve(response({ events: [{ id: 'new', kind: 'system' }], after: 'new-cursor', end: true }));
  await tick();
  assert.equal(c.auEventsById.new.id, 'new'); assert.equal(c.auLatestAfter, 'new-cursor');
  assert.equal(c.auUnboundedDone, true);
});

test('inline preview callbacks cannot clear or populate the new session pending state', async () => {
  const h = rowsHarness(), c = h.ctx;
  await tick();
  h.requests[0].resolve(response({ events: [], end: true })); await tick();
  const detail = h.doc.createElement('details'); detail.className = 'au-call-details'; detail.setAttribute('open', ''); detail.open = true;
  const summary = h.doc.createElement('summary'); summary.className = 'au-row'; summary.setAttribute('data-call', 'call'); detail.appendChild(summary); h.convo.appendChild(detail);
  c.auLoadPreview(detail); const old = h.requests.at(-1);
  assert.ok(old.url.startsWith('/s/s1/'));
  h.reset(); h.boot('s2');
  c.auLoadPreview(detail); const next = h.requests.at(-1);
  assert.ok(next.url.startsWith('/s/s2/'));
  old.resolve(response({ call: { id: 'old', in_bytes: 3 }, events: [] })); await tick();
  assert.equal(h.requests.filter(r => r.url.includes('/event/old')).length, 0);
  assert.equal(c.auInlinePending.has(detail), true, 'old finally must not delete the new pending marker');
  assert.equal(detail.hasAttribute('data-au-out-inflight'), true);
  assert.equal(c.auPreviewCache.size, 0);
  next.resolve(response({ call: null, events: [] })); await tick();
  h.requests.at(-1).resolve(response({ call: null, events: [] })); await tick();
  assert.equal(c.auInlinePending.has(detail), false);
});

function bootstrapHarness() {
  const h = harness(), storage = new Map(), sent = [];
  h.ctx.sessionStorage = { getItem: key => storage.get(key), setItem: (key, value) => storage.set(key, value) };
  h.ctx.wsComposerRunCommand = command => sent.push(['command', h.ctx.rid, command]);
  h.ctx.wsComposerSendPlain = text => sent.push(['plain', h.ctx.rid, text]);
  h.run(source('dashboard-bootstrap-prompt'));
  // Advance the two paints and idle fallback; leave the debounce timer pending.
  const settleIdle = () => { h.flushFrames(); h.flushFrames(); h.flushTimers(); };
  settleIdle();
  return { ...h, storage, sent, boot: rid => { h.boot(rid); settleIdle(); } };
}

test('bootstrap mute and card belong to their session, observers/timers reset and new boot checks again', async () => {
  const h = bootstrapHarness(), c = h.ctx;
  h.flushTimers(); h.requests[0].resolve(response({ show: true })); await tick();
  const card = c.bpState.card; assert.ok(card.isConnected);
  c.bpLater(); assert.equal(h.storage.get('wsBootstrapPrompt:s1'), 'missing');
  h.reset(); h.boot('s2'); h.flushTimers();
  assert.equal(card.isConnected, false); assert.equal(c.bpState.muted, false);
  assert.equal(c.bpState.sending, false); assert.equal(c.bpState.answer, null);
  assert.equal(h.observers.filter(o => o.active).length, 2, 'only current region observers remain');
  h.requests.at(-1).resolve(response({ show: true })); await tick();
  assert.ok(c.bpState.card.isConnected); assert.equal(h.storage.has('wsBootstrapPrompt:s2'), false);
  h.reset(); h.boot('s1'); h.flushTimers();
  h.requests.at(-1).resolve(response({ show: true })); await tick();
  assert.equal(c.bpState.card, null, 's1 missing stays muted on return');
  assert.equal(h.requests.length, 3);
});

test('bootstrap check/start callbacks cannot send old commands or plain text after reset, including same-rid return', async () => {
  for (const mode of ['command', 'message']) {
    for (const returnRid of ['s2', 's1']) {
      const h = bootstrapHarness(), c = h.ctx;
      c.bpCheck(false); const check = h.requests.at(-1);
      c.bpStart(); const start = h.requests.at(-1);
      const staleTimer = [...h.timers.values()][0];
      h.reset(); h.boot(returnRid);
      const costs = h.costs();
      const answer = { show: true, mode, command: 'lead-bootstrap', message: 'OLD BOOTSTRAP' };
      check.resolve(response(answer)); start.resolve(response(answer)); staleTimer(); await tick();
      assert.deepEqual(h.sent, []); assert.equal(h.storage.size, 0);
      assert.equal(c.bpState.card, null); assert.equal(c.bpState.sending, false); assert.equal(c.bpState.busy, false);
      assert.deepEqual(h.costs(), costs, 'stale check/start/timer perform no DOM work');
      assert.equal(c.warnings, 0);
      c.bpStart(); h.requests.at(-1).resolve(response(answer)); await tick();
      assert.equal(h.sent.length, 1); assert.equal(h.sent[0][1], returnRid, 'current start still works');
    }
  }
});

test('bootstrap dismiss success and delayed refusal never mute, remove or warn in the next session', async () => {
  for (const fail of [false, true]) {
    const h = bootstrapHarness(), c = h.ctx;
    c.bpDismiss(); const old = h.requests.at(-1);
    const text = deferred();
    old.resolve({ ok: !fail, status: 403, text: () => text.promise });
    if (fail) await tick(); // Enter the delayed refusal-body path before swapping.
    h.reset(); h.boot('s2');
    c.bpShow(); const card = c.bpState.card;
    text.resolve('late refusal'); await tick();
    assert.equal(h.storage.size, 0); assert.equal(c.bpState.muted, false);
    assert.equal(c.bpState.card, card); assert.equal(card.isConnected, true); assert.equal(c.warnings, 0);
  }
});

test('cancelEntry pins old rid and refuses draft restoration, focus, and error UI after any reset', async () => {
  for (const kind of ['refusal', 'transport']) {
    for (const nextRid of ['s2', 's1']) {
      const h = harness(), c = h.ctx, restored = [];
      c.ctext = { value: 'NEW DRAFT', focus: () => assert.fail('stale cancel focused composer') };
      c.CSS = { supports: () => true };
      c.outbox = []; c.outboxDrop = () => {}; c.restoreHeld = rows => restored.push(rows);
      h.run(source('dashboard-composer-input'));
      loadCancelEntry(h);
      c.cancelEntry('held-1', () => assert.fail('stale cancel ran failed UI'));
      const req = h.requests[0]; assert.equal(req.url, '/s/s1/cancel');
      const body = deferred();
      if (kind !== 'transport') {
        req.resolve({ ok: kind === 'success', status: 409, text: () => body.promise }); await tick();
      }
      h.reset(); h.boot(nextRid);
      if (kind === 'transport') req.reject(new Error('late network failure'));
      else body.resolve(JSON.stringify({ text: 'OLD SECRET', images: ['old.png'], mentions: [{ topic: 'old' }] }));
      await tick();
      assert.deepEqual(restored, []); assert.equal(c.ctext.value, 'NEW DRAFT');
      assert.equal(c.warnings + c.notices, 0);
    }
  }
});

test('cancel started after reset and resolved before destination boot restores on origin return', async () => {
  const h = harness(), c = h.ctx, restored = [];
  c.ctext = { value: '', focus: () => {} }; c.CSS = { supports: () => true };
  c.outbox = []; c.outboxDrop = () => {}; c.restoreHeld = rows => restored.push(rows);
  h.run(source('dashboard-composer-input'));
  loadCancelEntry(h);
  h.boot('s1'); h.reset();
  c.cancelEntry('held', () => assert.fail('unexpected refusal'));
  h.requests[0].resolve(response({ text: 'cancelled A' })); await tick();
  const counts = [restored.length];
  h.boot('s2'); await tick(); counts.push(restored.length);
  h.reset(); h.boot('s1'); await tick(); counts.push(restored.length);
  assert.deepEqual(counts, [0, 0, 1]);
});

test('successful cancel survives a warm swap and merges once after the origin draft loads', async () => {
  const h = harness(), c = h.ctx;
  let focuses = 0;
  c.ctext = { value: 'B draft', focus: () => focuses++ };
  c.CSS = { supports: () => true };
  c.outbox = []; c.outboxDrop = () => {};
  c.imgs = []; c.imgSeq = 0; c.chips = {}; c.chipOrder = [];
  c.bmentions = []; c.bselections = []; c.closeRequests = []; c.stagedActions = []; c.wpicks = []; c.wconsoles = []; c.voiceInput = false;
  c.cmdSel = null; c.MARKER = '\[image:(\d+)\]';
  c.marker = n => '[image:' + n + ']'; c.markerNums = () => ({});
  c.allNums = () => ({}); c.attachSrc = name => name;
  c.inlineEditor = () => null; c.splitSelectionText = text => ({ text, groups: [] });
  c.putChip = chip => { c.chips[chip.id] = chip; c.chipOrder.push(chip.id); };
  c.setItem = c.grow = c.shiftMentions = c.renderChips = c.syncMarkers = c.renderImgs = () => {};
  c.validCloseRequests = c.validStagedActions = c.validPicks = c.validConsoles = list => list || [];
  h.run(source('dashboard-composer-input'));
  c.grow = () => {};
  h.run(heldFilesSource(c.window));
  h.run(source('dashboard-composer-restore'));
  loadCancelEntry(h);
  c.cancelEntry('held', () => assert.fail('unexpected refusal'));
  h.reset();
  h.requests[0].resolve(response({ text: 'A cancelled', images: ['a.png'],
    chips: [{ id: 'a' }], mentions: [{ topic: 'A', text: 'A mention' }] }));
  await tick();
  c.ctext.value = 'B draft';
  c.imgs = [{ ref: 'b.png', n: 1 }]; c.chips = { b: { id: 'b' } };
  c.bmentions = [{ topic: 'B', text: 'B mention' }];
  h.boot('s2'); await tick();
  assert.equal(c.ctext.value, 'B draft');
  assert.deepEqual(c.imgs, [{ ref: 'b.png', n: 1 }]);
  assert.deepEqual(c.chips, { b: { id: 'b' } });
  assert.deepEqual(c.bmentions, [{ topic: 'B', text: 'B mention' }]);
  assert.equal(focuses, 0); assert.equal(c.warnings + c.notices, 0);
  h.reset();
  const loaded = deferred(); c.draftReady = loaded.promise;
  h.boot('s1');
  c.ctext.value = 'A draft'; c.imgs = [{ ref: 'draft.png', n: 1 }];
  c.chips = { draft: { id: 'draft' } }; c.chipOrder = ['draft'];
  c.bmentions = [{ topic: 'draft', text: 'draft mention' }];
  await tick();
  assert.equal(c.ctext.value, 'A draft', 'wait for saved draft restoration');
  loaded.resolve(); await tick();
  assert.match(c.ctext.value, /^A cancelled/); assert.match(c.ctext.value, /A draft$/);
  assert.deepEqual(Array.from(c.imgs, p => p.ref), ['draft.png', 'a.png']);
  assert.deepEqual(Object.keys(c.chips).sort(), ['a', 'draft']);
  assert.deepEqual(Array.from(c.bmentions, m => m.topic), ['A', 'draft']);
  const restored = JSON.stringify([c.ctext.value, c.imgs, c.chips, c.bmentions]);
  h.reset(); h.boot('s2'); h.reset(); h.boot('s1'); await tick();
  assert.equal(JSON.stringify([c.ctext.value, c.imgs, c.chips, c.bmentions]), restored);
  assert.equal(focuses, 0);
});

test('cancel during outgoing draft write queues for A and never leaks to B', async () => {
  const h = harness(), c = h.ctx, restored = [], outgoing = deferred();
  c.ctext = { value: 'A draft', focus: () => {} }; c.CSS = { supports: () => true };
  c.outbox = []; c.outboxDrop = () => {}; c.restoreHeld = rows => restored.push(rows);
  h.run(source('dashboard-composer-input'));
  loadCancelEntry(h);
  c.saveDraft = () => outgoing.promise;
  c.framed = true; c.compact = false; c.worktree = ''; c.mode = 'live';
  c.root.setAttribute('data-kind', 'session');
  c.window.WsShell = { src: m => m.path }; c.window.fetch = c.fetch;
  c.window.history = c.history = { state: null, replaceState: () => {} };
  let failed = 0;
  c.location = { replace: () => { failed++; }, reload: () => {} };
  const shellPosts = [];
  c.shPost = (...args) => shellPosts.push(args); c.shStaged = false; c.agClearLoading = () => {};
  c.swapGen = 0; c.swapping = false; c.swapShown = () => {};
  c.wsSaveSessionView = () => {}; c.sessionCurrent = () => () => true; c.sessionAbort = () => null;
  let applied = 0;
  c.applySwap = () => { applied++; c.rid = 's2'; h.boot('s2'); c.ctext.value = 'B draft'; };
  let resets = 0;
  c.resetSession = () => { resets++; h.reset(); c.ctext.value = ''; };
  const swap = source('dashboard-session-swap');
  h.run(['swapCapable', 'prepareCancelLeave', 'swapSession'].map(name => extractFn(swap, name)).join('\n'));
  h.boot('s1'); c.swapSession({ rid: 's2', path: '/s/s2' });
  c.cancelEntry('held', () => assert.fail('unexpected refusal'));
  h.requests[0].resolve(response({ text: 'cancelled A' })); await tick();
  assert.equal(resets, 0); assert.equal(restored.length, 0); assert.equal(c.ctext.value, 'A draft');
  outgoing.resolve(); await tick();
  const fragment = h.requests[1];
  fragment.resolve(response({ v: 1, kind: 'session', boot: { rid: 's2' }, regions: {}, slots: {} })); await tick(); await tick();
  assert.equal(resets, 1); assert.deepEqual(h.requests.map(r => r.url), ['/s/s1/cancel', '/s/s2/fragment?frame=1&kind=session']);
  assert.equal(failed, 0, JSON.stringify({ shellPosts, rid: c.rid, kind: c.root.getAttribute('data-kind') }));
  assert.equal(applied, 1); assert.equal(restored.length, 0); assert.equal(c.ctext.value, 'B draft');
  h.reset(); c.rid = 's1'; c.ctext.value = ''; h.boot('s1'); await tick();
  assert.equal(restored.length, 1); assert.equal(restored[0][0].text, 'cancelled A');
});

test('cold initial boot arms cancel restore before the first warm swap', async () => {
  const h = harness(), c = h.ctx, restored = [], outgoing = deferred();
  c.ctext = { value: 'A draft', focus: () => {} }; c.CSS = { supports: () => true };
  c.outbox = []; c.outboxDrop = () => {}; c.restoreHeld = rows => restored.push(rows);
  h.run(source('dashboard-composer-input'));
  loadCancelEntry(h);
  c.saveDraft = () => outgoing.promise;
  c.framed = true; c.compact = false; c.worktree = ''; c.mode = 'live';
  c.root.setAttribute('data-kind', 'session');
  c.window.WsShell = { src: m => m.path }; c.window.fetch = c.fetch;
  c.window.history = c.history = { state: null, replaceState: () => {} };
  c.location = { replace: () => {}, reload: () => {} }; c.shPost = () => {};
  c.swapGen = 0; c.swapping = false; c.swapShown = () => {};
  c.wsSaveSessionView = () => {}; c.sessionCurrent = () => () => true; c.sessionAbort = () => null;
  c.resetSession = () => { h.reset(); c.ctext.value = ''; };
  c.applySwap = () => { c.rid = 's2'; h.boot('s2'); c.ctext.value = 'B draft'; };
  const swap = source('dashboard-session-swap');
  h.run(['swapCapable', 'prepareCancelLeave', 'swapSession'].map(name => extractFn(swap, name)).join('\n'));
  c.swapSession({ rid: 's2', path: '/s/s2' });
  c.cancelEntry('held', () => assert.fail('unexpected refusal'));
  h.requests[0].resolve(response({ text: 'cancelled A' })); await tick();
  assert.equal(restored.length, 0, 'cold boot must disarm before the outgoing save');
  outgoing.resolve(); await tick();
  h.requests[1].resolve(response({ v: 1, kind: 'session', boot: { rid: 's2' }, regions: {}, slots: {} })); await tick(); await tick();
  assert.equal(restored.length, 0); assert.equal(c.ctext.value, 'B draft');
  h.reset(); c.rid = 's1'; c.ctext.value = ''; h.boot('s1'); await tick();
  assert.equal(restored.length, 1); assert.equal(restored[0][0].text, 'cancelled A');
});

test('successful cancel after destination boot waits for the origin boot', async () => {
  const h = harness(), c = h.ctx, restored = [];
  c.ctext = { value: 'A draft', focus: () => {} }; c.CSS = { supports: () => true };
  c.outbox = []; c.outboxDrop = () => {}; c.restoreHeld = rows => restored.push(rows);
  h.run(source('dashboard-composer-input'));
  loadCancelEntry(h);
  h.boot('s1'); c.cancelEntry('held', () => assert.fail('unexpected refusal'));
  h.reset(); c.ctext.value = 'B draft'; c.imgs = [{ ref: 'b.png', n: 1 }];
  h.boot('s2'); await tick();
  assert.equal(c.ctext.value, 'B draft'); assert.deepEqual(c.imgs, [{ ref: 'b.png', n: 1 }]);
  h.requests[0].resolve(response({ text: 'cancelled A' })); await tick();
  assert.equal(restored.length, 0);
  h.reset(); h.boot('s1'); await tick();
  assert.equal(restored.length, 1); assert.equal(restored[0][0].text, 'cancelled A');
});

test('pre-boot cancel while re-booting the same session waits for its draft and merges once', async () => {
  const h = harness(), c = h.ctx;
  c.ctext = { value: 'old draft', focus: () => {} }; c.CSS = { supports: () => true };
  c.outbox = []; c.outboxDrop = () => {};
  c.imgs = []; c.imgSeq = 0; c.chips = {}; c.chipOrder = [];
  c.bmentions = []; c.bselections = []; c.closeRequests = []; c.stagedActions = []; c.wpicks = []; c.wconsoles = []; c.voiceInput = false;
  c.cmdSel = null; c.MARKER = '\\[image:(\\d+)\\]';
  c.marker = n => '[image:' + n + ']'; c.markerNums = () => ({});
  c.allNums = () => ({}); c.attachSrc = name => name;
  c.inlineEditor = () => null; c.splitSelectionText = text => ({ text, groups: [] });
  c.putChip = chip => { c.chips[chip.id] = chip; c.chipOrder.push(chip.id); };
  c.setItem = c.grow = c.shiftMentions = c.renderChips = c.syncMarkers = c.renderImgs = () => {};
  c.validCloseRequests = c.validStagedActions = c.validPicks = c.validConsoles = list => list || [];
  h.run(source('dashboard-composer-input'));
  h.run(heldFilesSource(c.window));
  h.run(source('dashboard-composer-restore'));
  loadCancelEntry(h);
  h.boot('s1');
  c.cancelEntry('held', () => assert.fail('unexpected refusal'));
  h.reset(); c.ctext.value = ''; c.draftReady = null;
  h.requests[0].resolve(response({ text: 'cancelled A' })); await tick();
  assert.equal(c.ctext.value, '', 'pre-boot success does not write into the cleared composer');
  const loaded = deferred(); c.draftReady = loaded.promise;
  h.boot('s1');
  c.ctext.value = 'loaded A';
  loaded.resolve(); await tick();
  assert.equal(c.ctext.value, 'cancelled A\n\nloaded A');
});

test('cancel restore runs when draft readiness rejects without an unhandled rejection', async () => {
  const h = harness(), c = h.ctx, restored = [];
  c.ctext = { focus: () => {} }; c.CSS = { supports: () => true };
  c.outbox = []; c.outboxDrop = () => {}; c.restoreHeld = rows => restored.push(rows);
  h.run(source('dashboard-composer-input'));
  loadCancelEntry(h);
  h.boot('s1');
  c.cancelEntry('held', () => assert.fail('unexpected refusal'));
  h.reset();
  h.requests[0].resolve(response({ text: 'recover after rejection' })); await tick();
  const rejected = deferred(); c.draftReady = rejected.promise;
  h.boot('s1');
  rejected.reject(new Error('draft load failed')); await tick();
  assert.equal(restored[0][0].text, 'recover after rejection');
  assert.equal(restored.length, 1);
});

test('current-session cancel still restores held content and focuses the composer', async () => {
  const h = harness(), c = h.ctx, restored = [];
  let focuses = 0;
  c.ctext = { focus: () => focuses++ }; c.CSS = { supports: () => true };
  c.outbox = []; c.outboxDrop = () => {}; c.restoreHeld = rows => restored.push(rows);
  h.run(source('dashboard-composer-input'));
  loadCancelEntry(h);
  c.cancelEntry('held', () => assert.fail('unexpected refusal'));
  h.requests[0].resolve(response({ text: 'recover me' })); await tick();
  assert.equal(restored[0][0].text, 'recover me'); assert.equal(focuses, 1); assert.equal(c.notices, 1);
});

test('locked mention reset clears note, composing state, popup, voice and frame before composer arrays reset', () => {
  const h = harness(), c = h.ctx, calls = [];
  c.inlineEditor = () => null; c.cchips = {}; c.cimgs = {}; c.imgs = [{ n: 1 }]; c.bselections = [{ images: [2] }];
  c.renderImgs = () => calls.push('render');
  c.dropImg = () => calls.push('drop'); c.release = () => calls.push('release');
  c.WsBoardVirtual = { markExemptDirty: () => calls.push('frame') };
  h.run(readAssetSource('wswhiteboard', 'layout-phase.js'));
  h.run(source('dashboard-composer-selections'));
  const editor = h.doc.createElement('div'); h.doc.body.appendChild(editor);
  h.run(readAssetSource('wswhiteboard', 'board-popup-composer.js'));
  c.boardPopup = c.BoardPopupComposer.shared({document:h.doc,window:c,attachEditor:note=>({
    getValue:()=>note.value,setValue:value=>{note.value=value;},focus:()=>{},
    destroy:()=>{calls.push('popups');calls.push('voice/editor destroyed');}
  })});
  c.boardPopup.open({key:'mention:old',kind:'selection',value:'OLD SECRET'});
  const note = c.boardPopup.getTextarea();
  c.mbtn = editor; c.mnote = note; c.mimgs = c.boardPopup.getImagesContainer();
  c.mpend = { locked: true, rid: 's1', frame: {}, images: [1], ms: [{ topic: 'OLD', text: 'SECRET' }] };
  c.mcomposing = true;
  // A queued follow of the old selection belongs to the composer's own job.
  c.wsReadPhase(() => assert.fail('old selection read'), c.mjob); h.run('mbits = MFOLLOW');
  assert.equal(c.wsLayoutScheduler.pending().reads, 1);
  const resetSource = source('dashboard-session-reset');
  h.run('var boardSwapGen = 0;\n' + resetSource.slice(resetSource.indexOf('  function resetSession()'), resetSource.indexOf('  function resetSessionCommands()')));
  c.resetSessionDoc = c.resetSessionCommands = c.resetSessionState = () => {};
  c.BoardViewport = { reset() {} };
  c.resetSessionComposer = () => {
    assert.equal(c.mpend, null); assert.equal(c.mnote, null); assert.equal(c.mcomposing, false);
    assert.equal(note.value, ''); assert.equal(editor.isConnected, false);
    if (c.imgs.length) assert.equal(calls.filter(s => s === 'release').length, 1);
    c.imgs = []; c.bselections = [];
  };
  c.resetSession(); c.resetSession();
  assert.equal(h.frames.size, 0); assert.equal(c.wsLayoutScheduler.pending().reads, 0); assert.equal(c.mbits, 0);
  assert.equal(c.mbtn, null); assert.equal(c.mimgs, null);
  assert.equal(calls.filter(s => s === 'voice/editor destroyed').length, 1);
  assert.equal(calls.filter(s => s === 'release').length, 1);
  assert.ok(calls.includes('popups')); assert.ok(calls.includes('frame'));
});

for (const action of ['reset', 'close', 'destroy']) {
  test('popup ' + action + ' cancels pending input UI frames', () => {
    const h = harness(), c = h.ctx;
    h.run(readAssetSource('wswhiteboard', 'board-popup-composer.js'));
    const popup = new c.BoardPopupComposer({ document: h.doc, window: c });
    popup.open({ key: 'old', value: 'old draft', preventFocus: true });
    const frame = popup._inputUiRafId;
    assert.ok(h.frames.has(frame), 'open schedules input UI work');
    popup._syncTextAndGrow();
    assert.equal(popup._inputUiRafId, frame, 'input work coalesces');
    popup[action]();
    assert.equal(h.frames.size, 0);
    assert.equal(popup._inputUiRafId, 0);
    assert.equal(popup._inputUiPending, false);
    const syncHasText = popup._syncHasText, autoGrow = popup._autoGrow;
    popup._syncHasText = popup._autoGrow = () => assert.fail('closed popup UI work');
    h.flushFrames();
    popup._syncHasText = syncHasText; popup._autoGrow = autoGrow;
    if (action !== 'destroy') {
      popup.open({ key: 'new', value: 'new draft', preventFocus: true });
      assert.ok(h.frames.has(popup._inputUiRafId), 'reopen schedules fresh input work');
      popup.destroy();
    }
  });
}

test('popup target switch replaces the old input UI frame and settles once', () => {
  const h = harness(), c = h.ctx;
  h.run(readAssetSource('wswhiteboard', 'board-popup-composer.js'));
  const popup = new c.BoardPopupComposer({ document: h.doc, window: c });
  popup.open({ key: 'old', value: 'old draft', preventFocus: true });
  const oldFrame = popup._inputUiRafId;
  popup.open({ key: 'new', value: 'new draft', preventFocus: true });
  assert.equal(h.frames.has(oldFrame), false);
  assert.ok(h.frames.has(popup._inputUiRafId));
  assert.equal(h.frames.size, 1, 'only the new target has pending work');
  let updates = 0;
  popup._syncHasText = () => { updates++; assert.equal(popup.currentTarget().key, 'new'); };
  popup._autoGrow = () => {};
  h.flushFrames();
  assert.equal(updates, 1);
  assert.equal(popup._inputUiRafId, 0);
  assert.equal(popup._inputUiPending, false);
  popup.destroy();
});

test('duplicate idle empty-rid abort preserves one pending reload', async () => {
  const h = harness(), c = h.ctx, restored = [], outgoing = deferred();
  c.ctext = { value: 'A draft', focus: () => {} }; c.CSS = { supports: () => true };
  c.outbox = []; c.outboxDrop = () => {}; c.restoreHeld = rows => restored.push(rows);
  h.run(source('dashboard-composer-input'));
  loadCancelEntry(h);
  c.saveDraft = () => outgoing.promise;
  c.framed = true; c.compact = false; c.worktree = ''; c.mode = 'live'; c.root.setAttribute('data-kind', 'session');
  c.window.WsShell = { src: m => m.path }; c.window.fetch = c.fetch;
  c.window.history = c.history = { state: null, replaceState: () => {} };
  let reloads = 0;
  c.location = { replace: () => {}, reload: () => { reloads++; } }; c.shPost = () => {};
  c.swapGen = 0; c.swapping = false; c.agClearLoading = () => {};
  c.wsSaveSessionView = () => {}; c.sessionCurrent = () => () => true; c.sessionAbort = () => null;
  c.resetSession = () => h.reset();
  const swap = source('dashboard-session-swap');
  h.run(swap.slice(swap.indexOf('  var swapGen'), swap.indexOf('  // swapCapable')) + '\n' + ['swapCapable', 'prepareCancelLeave', 'swapSession'].map(name => extractFn(swap, name)).join('\n'));
  h.boot('s1'); c.swapSession({ rid: 's2', path: '/s/s2' });
  c.cancelEntry('held', () => assert.fail('unexpected refusal'));
  h.requests[0].resolve(response({ text: 'cancelled A' })); await tick();
  c.swapSession({ rid: '' }); await tick();
  c.swapSession({ rid: '' }); await tick();
  assert.equal(reloads, 0);
  outgoing.resolve(); await tick();
  assert.equal(reloads, 1);
  assert.equal(restored.length, 0, 'leaving keeps the payload out of the outgoing composer');
  assert.equal(c.pendingCancelRestores.get('s1').size, 1);
  h.reset(); h.boot('s1'); await tick();
  assert.equal(restored.length, 1, 'the origin boot restores the queued payload once');
});

test('post-reset empty-rid cancel keeps the journal restore gate closed before reload', async () => {
  const h = harness(), c = h.ctx, outgoing = deferred();
  c.ctext = { value: 'A draft', focus: () => {} }; c.CSS = { supports: () => true };
  c.outbox = []; c.outboxDrop = () => {}; c.restoreHeld = () => {};
  h.run(source('dashboard-composer-input'));
  loadCancelEntry(h);
  c.saveDraft = () => outgoing.promise;
  c.framed = true; c.compact = false; c.worktree = ''; c.mode = 'live'; c.root.setAttribute('data-kind', 'session');
  c.window.WsShell = { src: m => m.path }; c.window.fetch = c.fetch;
  c.window.history = c.history = { state: null, replaceState: () => {} };
  let reloads = 0;
  c.location = { replace: () => {}, reload: () => { reloads++; } }; c.shPost = () => {};
  c.swapGen = 0; c.swapping = false; c.agClearLoading = () => {};
  c.wsSaveSessionView = () => {}; c.sessionCurrent = () => () => true; c.sessionAbort = () => null;
  c.resetSession = () => h.reset();
  const swap = source('dashboard-session-swap');
  h.run(swap.slice(swap.indexOf('  var swapGen'), swap.indexOf('  // swapCapable')) + '\n' + ['swapCapable', 'prepareCancelLeave', 'swapSession'].map(name => extractFn(swap, name)).join('\n'));
  h.boot('s1'); c.swapSession({ rid: 's2', path: '/s/s2' });
  outgoing.resolve(); await tick();
  assert.equal(c.swapReset, true);
  c.swapSession({ rid: '' }); await tick();
  assert.equal(c.cancelRestoreBooted, false);
  assert.equal(reloads, 1);
});

test('aborted pre-reset reload is suppressed after a successor swap boots', async () => {
  const h = harness(), c = h.ctx, restored = [], saveA = deferred(), saveC = deferred();
  c.ctext = { value: 'A draft', focus: () => {} }; c.CSS = { supports: () => true };
  c.outbox = []; c.outboxDrop = () => {}; c.restoreHeld = rows => restored.push(rows);
  h.run(source('dashboard-composer-input'));
  loadCancelEntry(h);
  c.saveDraft = () => saveA.promise;
  c.framed = true; c.compact = false; c.worktree = ''; c.mode = 'live'; c.root.setAttribute('data-kind', 'session');
  c.window.WsShell = { src: m => m.path }; c.window.fetch = c.fetch;
  c.window.history = c.history = { state: null, replaceState: () => {} };
  let reloads = 0;
  c.location = { replace: () => {}, reload: () => { reloads++; } }; c.shPost = () => {};
  c.swapGen = 0; c.swapping = false; c.agClearLoading = () => {};
  c.wsSaveSessionView = () => {}; c.sessionCurrent = () => () => true; c.sessionAbort = () => null;
  c.resetSession = () => h.reset();
  c.applySwap = () => { c.rid = 's3'; h.boot('s3'); };
  const swap = source('dashboard-session-swap');
  h.run(swap.slice(swap.indexOf('  var swapGen'), swap.indexOf('  // swapCapable')) + '\n' + ['swapCapable', 'prepareCancelLeave', 'swapSession'].map(name => extractFn(swap, name)).join('\n'));
  h.boot('s1'); c.swapSession({ rid: 's2', path: '/s/s2' });
  c.cancelEntry('held', () => assert.fail('unexpected refusal'));
  h.requests[0].resolve(response({ text: 'cancelled A' })); await tick();
  c.swapSession({ rid: '' }); await tick();
  c.saveDraft = () => saveC.promise;
  c.swapSession({ rid: 's3', path: '/s/s3' });
  saveC.resolve(); await tick();
  const fragment = h.requests.at(-1);
  fragment.resolve(response({ v: 1, kind: 'session', boot: { rid: 's3' }, regions: {}, slots: {} })); await tick(); await tick();
  assert.equal(c.rid, 's3');
  saveA.resolve(); await tick();
  assert.equal(reloads, 0);
  assert.equal(restored.length, 0, 'leaving keeps the payload out of the outgoing composer');
  assert.equal(c.pendingCancelRestores.get('s1').size, 1);
  h.reset(); h.boot('s1'); await tick();
  assert.equal(restored.length, 1, 'the origin boot restores the queued payload once');
});

test('session reset tolerates absent document and broadcasts before disposal',()=>{
  for(const withDocument of [false,true]){
    const h=harness(),c=h.ctx,calls=[];
    c.boardSwapGen=0;
    c.resetSessionDoc=c.resetSessionCommands=c.resetSessionComposer=c.resetSessionState=()=>{};
    c.BoardViewport={reset(){}};
    c.sessionDispose=()=>calls.push('dispose');
    if(withDocument)c.document={dispatchEvent:event=>calls.push(event.type)};
    h.run(extractFn(source('dashboard-session-reset'),'resetSession'));
    c.resetSession();
    assert.deepEqual(calls,withDocument?['ws-session-reset','dispose']:['dispose']);
  }
});
