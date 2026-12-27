'use strict';

// Dedicated positive incremental acceptance. No route interception, synthetic
// DOM, model substitution, or calls into private adapter functions.
const assert = require('node:assert/strict');
const crypto = require('node:crypto');
const fs = require('node:fs');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, ctl, scenario] = process.argv.slice(2);
const NOW = Date.now();
const MARKER = 'exec-hud-changes/v1';
const tab = id => '.xp-tab[data-xtab="' + id + '"]';
const row = id => '.bgp-row[data-bg-id="' + id + '"]';
const badge = key => '#agcompact .hud-node.xk[data-id="x:' + key + '"]';
const J = (id, extra = {}) => ({
  id, owner: 'livesession', tool: 'exec.shell', command: 'example --full', cwd: 'web/',
  state: 'running', origin: 'agent', async: true, started_at: NOW - 90000,
  ended_at: 0, written: 0, text: '', ...extra,
});
// The owner surfaces (.xgroup/.xpeek) keep only the user's own jobs; agent
// jobs belong to the subtree popover (#bgpop).
const U = (id, extra = {}) => J(id, { origin: 'user', ...extra });
const chip = id => '.xgroup .xchip[data-xid="' + id + '"]';
async function assertNotInStrip(p, jobs) {
  for (const j of jobs) assert.equal(await p.view.locator(chip(j.id)).count(), 0, j.id + ': agent job stays out of the owner strip');
}
async function post(path, body = {}) {
  const r = await fetch(ctl + path, { method: 'POST', body: JSON.stringify(body) });
  assert.equal(r.status, 200, path);
  return r.json();
}
const mutate = body => post('/mutate', body);
const gate = (Kind, Hold) => post('/gate', { Kind, Hold });
const stats = () => fetch(ctl + '/stats').then(r => r.json());
const changedURL = (r, scope) => new URL(r.url()).pathname.endsWith('/exec/' + (scope === 'tree' ? 'bg/' : '') + 'changes');

async function open(browser) {
  const context = await browser.newContext({
    viewport: { width: 1440, height: 900 }, locale: 'en-US',
    colorScheme: 'light', reducedMotion: 'reduce',
  });
  await context.addCookies([{ name: 'ws_dashboard_lang', value: 'en', url: base }]);
  // Freeze Date only, keeping native event/RAF scheduling and shipped timers.
  // Clock ticks now compute identical text: idle mutation counts stay honest.
  await context.clock.setFixedTime(new Date(NOW));
  await context.addInitScript(() => {
    window.__cost = { reads: {}, historySorts: 0 };
    const record = name => {
      const stack = new Error().stack || '';
      if (/xh|bg(Position|Render|Tail|Rows)/.test(stack)) {
        const site = stack.split('\n').find(l => /at (xh|bg)/.test(l))?.trim() || name;
        const key = name + ': ' + site;
        window.__cost.reads[key] = (window.__cost.reads[key] || 0) + 1;
      }
    };
    const bounds = Element.prototype.getBoundingClientRect;
    Element.prototype.getBoundingClientRect = function (...args) { record('getBoundingClientRect'); return bounds.apply(this, args); };
    for (const [proto, name] of [[HTMLElement.prototype, 'offsetWidth'], [HTMLElement.prototype, 'offsetHeight'], [Element.prototype, 'scrollHeight'], [Element.prototype, 'clientHeight']]) {
      const d = Object.getOwnPropertyDescriptor(proto, name);
      if (d?.get) Object.defineProperty(proto, name, { ...d, get() { record(name); return d.get.call(this); } });
    }
    const sort = Array.prototype.sort;
    Array.prototype.sort = function (...args) {
      if (this.length >= 1000) window.__cost.historySorts++;
      return sort.apply(this, args);
    };
  });
  const page = await context.newPage();
  page.setDefaultTimeout(15000);
  const errors = [], traffic = [];
  page.on('pageerror', e => errors.push(e.message));
  page.on('response', response => {
    if (!/\/exec\/(?:bg\/)?changes(?:\?|$)/.test(response.url())) return;
    const entry = { url: response.url(), status: response.status(), bytes: 0, body: null };
    entry.done = (async () => {
      if (entry.status === 200) {
        const body = await response.body();
        entry.bytes = body.length;
        entry.body = JSON.parse(body.toString());
      }
    })();
    traffic.push(entry);
  });
  await page.goto(base + '/s/livesession');
  const frameElement = await page.waitForSelector('iframe[src*="/s/livesession"]');
  const view = await frameElement.contentFrame();
  assert.ok(view, 'assembled session iframe');
  await view.waitForSelector('#composer[data-cexec="1"]', { state: 'attached' });
  await view.waitForSelector('#agisland[data-mode="compact"]:not([hidden])');
  await view.waitForFunction(() => !document.querySelector('#r-tree [data-lazy-tree]'));
  const cdp = await context.newCDPSession(page);
  await cdp.send('Performance.enable');
  return { context, page, view, errors, traffic, cdp };
}
async function paint(view) {
  await view.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
}
async function held(_view, kind) {
  const barrier = await post('/barrier', { Kind:kind, State:'held' });
  assert.equal(barrier.negative_held, true, kind + ': uncaptured held channel stayed blocked');
  assert.equal(barrier.negative_settled, true, kind + ': uncaptured settled channel stayed blocked');
  assert.equal(barrier.captured, true, kind + ': actual capture required');
  assert.ok(barrier.active > 0, kind + ': snapshot still held');
  console.log('BARRIER_HELD', JSON.stringify(barrier));
  return barrier;
}
async function settled(_view, kind) {
  const barrier = await post('/barrier', { Kind:kind, State:'settled' });
  assert.equal(barrier.negative_held, true, kind + ': uncaptured held channel stayed blocked');
  assert.equal(barrier.negative_settled, true, kind + ': false/uncaptured state cannot settle');
  assert.equal(barrier.captured, true, kind + ': completion follows actual capture');
  assert.equal(barrier.active, 0, kind + ': captured wait completed');
  console.log('BARRIER_SETTLED', JSON.stringify(barrier));
  return barrier;
}
async function wake(p, action = () => post('/bump'), scopes = ['owner', 'tree']) {
  const reads = scopes.map(scope => p.page.waitForResponse(r => changedURL(r, scope)));
  const value = await action();
  const responses = await Promise.all(reads);
  await Promise.all(responses.map(r => r.finished()));
  await paint(p.view);
  return { value, responses };
}
async function clickChip(p, id) {
  await p.view.locator('.xgroup .xchip[data-xid="' + id + '"]').click();
  await p.view.waitForSelector('.xpeek:not([hidden]) .xout');
}
async function closePeek(p) {
  await p.view.locator('.xpeek [data-xact="close"]').click();
  await p.view.waitForSelector('.xpeek', { state: 'hidden' });
}
async function openPopup(p) {
  await p.view.locator('#bgbadge').click();
  await p.view.waitForSelector('#bgpop:not([hidden]) .bgp-row');
}
async function closePopup(p) {
  await p.view.locator('#bgbadge').click();
  await p.view.waitForSelector('#bgpop', { state: 'hidden' });
}
async function metrics(p) {
  return Object.fromEntries((await p.cdp.send('Performance.getMetrics')).metrics.map(m => [m.name, m.value]));
}
async function beginCost(p) {
  await paint(p.view);
  const start = await metrics(p);
  const netStart = p.traffic.length;
  await p.view.evaluate(() => {
    window.__cost = { reads: {}, historySorts: 0 };
    const sels = { tabs: '.xpeek .xp-tab', rows: '#bgpop .bgp-row', chips: '.xgroup .xchip[data-xid]' };
    const seed = {};
    window.__visibleChipSeed = new Map([...document.querySelectorAll('.xgroup .xchip[data-xid]')].filter(el => el.getClientRects().length && !el.closest('[hidden]')).map(el => [el.dataset.xid, el]));
    for (const [key, sel] of Object.entries(sels)) seed[key] = new Map([...document.querySelectorAll(sel)].map(el => [el.getAttribute('data-xtab') || el.getAttribute('data-bg-id') || el.getAttribute('data-xid'), el]));
    const counts = { records: 0, added: 0, removed: 0, tabsRemoved: 0, rowsRemoved: 0, chipsRemoved: 0 };
    const observer = new MutationObserver(records => {
      counts.records += records.length;
      for (const r of records) {
        for (const node of r.addedNodes) counts.added += 1 + (node.querySelectorAll?.('*').length || 0);
        for (const node of r.removedNodes) {
          counts.removed += 1 + (node.querySelectorAll?.('*').length || 0);
          for (const [name, sel] of [['tabsRemoved', '.xp-tab'], ['rowsRemoved', '.bgp-row'], ['chipsRemoved', '.xchip']])
            counts[name] += (node.matches?.(sel) ? 1 : 0) + (node.querySelectorAll?.(sel).length || 0);
        }
      }
    });
    for (const sel of ['.xpeek', '.xgroup', '#bgpop']) {
      const el = document.querySelector(sel);
      if (el) observer.observe(el, { subtree: true, childList: true, attributes: true, characterData: true });
    }
    window.__measure = { sels, seed, counts, observer };
  });
  return { start, netStart };
}
async function endCost(p, before, label) {
  await paint(p.view);
  const dom = await p.view.evaluate(() => {
    const m = window.__measure;
    m.observer.disconnect();
    const result = { ...m.counts, ...window.__cost };
    result.visibleChips = window.__visibleChipSeed.size;
    result.visibleChipsIdentical = [...window.__visibleChipSeed].filter(([id, el]) => document.querySelector('.xgroup .xchip[data-xid="' + id + '"]') === el && el.getClientRects().length && !el.closest('[hidden]')).length;
    for (const [key, sel] of Object.entries(m.sels)) {
      const els = [...document.querySelectorAll(sel)];
      result[key] = els.length;
      result[key + 'Identical'] = els.filter(el => m.seed[key].get(el.getAttribute('data-xtab') || el.getAttribute('data-bg-id') || el.getAttribute('data-xid')) === el).length;
    }
    return result;
  });
  const after = await metrics(p);
  const transfers = p.traffic.slice(before.netStart);
  await Promise.all(transfers.map(e => e.done));
  const result = {
    label, ...dom, wholePageLayoutCount: after.LayoutCount - before.start.LayoutCount,
    // These are potential flush sites, NOT a claim that every read forced a
    // layout. Whole-page LayoutCount includes normal rendering as well.
    layoutReadSiteCounts: dom.reads,
    responses: transfers.map(e => ({ scope: /\/bg\//.test(e.url) ? 'tree' : 'owner', status: e.status, bytes: e.bytes,
      reset: e.body?.reset, upserts: e.body?.upserts.length, removed: e.body?.removed.length, cursor: e.body?.cursor })),
  };
  console.log('COST', JSON.stringify(result));
  return result;
}
async function assertDeltaResponses(responses, expected) {
  assert.equal(responses.length, 2, 'one answer per scope');
  for (const scope of ['owner', 'tree']) {
    const replies = responses.filter(r => changedURL(r, scope));
    assert.equal(replies.length, 1, 'exactly one ' + scope + ' answer');
    assert.equal(replies[0].status(), expected.status || 200);
    if (expected.status === 304) continue;
    const body = await replies[0].json();
    // The scopes hold different jobs, so an expectation may name each scope.
    const want = expected.owner || expected.tree ? expected[scope] : expected;
    assert.equal(body.reset, false);
    assert.deepEqual(body.removed, want.removed || []);
    assert.equal(body.upserts.length, want.id ? 1 : 0);
    if (want.id) {
      assert.equal(body.upserts[0].id, want.id);
      if (want.written !== undefined) assert.equal(body.upserts[0].written, want.written);
    }
  }
}
async function swap(p, id) {
  const originalDocument = await p.view.evaluateHandle(() => document);
  const from = await originalDocument.evaluate(doc => doc.documentElement.getAttribute('data-rid'));
  try {
    await p.page.evaluate(id => {
      document.querySelector('iframe').contentWindow.postMessage({ wsShell:'swap', rid:id, path:'/s/' + id, hash:'', anchor:'' }, location.origin);
    }, id);
    await p.view.waitForFunction(id => document.documentElement.getAttribute('data-rid') === id, id);
    await p.view.waitForSelector('#composer[data-cexec="1"]', { state:'attached' });
    // data-rid can also change after location.replace fallback. Compare the
    // actual Document object; a destroyed execution context fails here too.
    const sameDocument = await p.view.evaluate(original => document === original, originalDocument);
    console.log('SWAP_DOCUMENT_IDENTITY', JSON.stringify({ from, to:id, sameDocument }));
    assert.equal(sameDocument, true, from + ' -> ' + id + ': warm swap preserved the real Document');
  } finally { await originalDocument.dispose(); }
}
async function assertOrder(p, jobs) {
  const expectedList = [...jobs].sort((a, b) => {
    const terminal = x => x.state !== 'running';
    if (terminal(a) !== terminal(b)) return terminal(a) ? 1 : -1;
    const time = x => terminal(x) ? x.ended_at || 0 : x.started_at;
    return time(b) - time(a) || a.id.localeCompare(b.id);
  });
  const actual = await p.view.locator('#bgpop .bgp-row').evaluateAll(els => els.map(el => el.dataset.bgId));
  assert.deepEqual(actual, expectedList.map(j => j.id), 'list matches independent full reference order');
  const divider = await p.view.evaluate(() => {
    const d = document.querySelector('#bgpop .bgp-div');
    return d ? { before: d.previousElementSibling?.dataset.bgId, after: d.nextElementSibling?.dataset.bgId } : null;
  });
  const live = expectedList.filter(j => j.state === 'running');
  const ended = expectedList.filter(j => j.state !== 'running');
  assert.deepEqual(divider, live.length && ended.length ? { before: live.at(-1).id, after: ended[0].id } : null, 'divider follows running partition');
}
async function selected(p, scope, id) {
  await p.view.waitForFunction(({ scope, id }) => document.querySelector(scope === 'tree' ? '#bgpop .bgp-row[aria-selected="true"]' : '.xpeek .xp-tab[aria-selected="true"]')?.getAttribute(scope === 'tree' ? 'data-bg-id' : 'data-xtab') === id, { scope, id });
}
async function assertNoErrors(p) {
  await Promise.all(p.traffic.map(e => e.done));
  assert.deepEqual(p.errors, [], 'no browser exceptions');
  assert.ok(p.traffic.some(e => e.status === 304), 'positive conditional 304 reached real routes');
}

async function scale(browser) {
  const n = 4104;
  const history = (make, prefix, extra) => Array.from({ length: n }, (_, i) => make(prefix + i, {
    started_at: NOW - 200000 - i, ended_at: i < 8 ? 0 : NOW - 80000 - i,
    state: i < 8 ? 'running' : 'exited', exit_code: i < 8 ? null : 0, ...extra,
  }));
  // Full history on both surfaces at once. One agent job belongs to the open
  // lead itself, so the owner scope must drop it by origin, not by owner.
  const userJobs = history(U, 'exec_u');
  const agentJobs = history(J, 'exec_a', { owner: 'childa1' });
  agentJobs[0].owner = 'livesession';
  await mutate({ Reset: true, Upserts: [...userJobs, ...agentJobs] });
  const p = await open(browser);
  try {
    // Exact pre-change workload: 4096 exited async zeroes + 8 running,
    // example --full, open peek, exec_u4000 flips 0 -> 1 -> 0 -> 1.
    await p.view.locator('.xgroup .xchip:visible,.xgroup .xmore:visible').first().click();
    await p.view.waitForFunction(n => document.querySelectorAll('.xpeek .xp-tab').length === n, n);
    const results = [];
    for (const exit_code of [1, 0, 1]) {
      const before = await beginCost(p);
      userJobs[4000] = { ...userJobs[4000], exit_code };
      await wake(p, () => mutate({ Upserts: [userJobs[4000]] }));
      await p.view.waitForFunction(st => document.querySelector('.xpeek .xp-tab[data-xtab="exec_u4000"] .xp-dot')?.dataset.st === st, exit_code ? 'failed' : 'ok');
      const cost = await endCost(p, before, 'exact-4104-flip-' + exit_code);
      assert.equal(cost.tabs, n);
      assert.equal(cost.tabsIdentical, n, 'all 4104 tab identities retained');
      assert.equal(cost.tabsRemoved, 0, 'no tab removal on one exit-code flip');
      assert.equal(cost.historySorts, 0, 'no retained-history sort during churn');
      const owner = cost.responses.filter(e => e.scope === 'owner' && e.status === 200);
      assert.equal(owner.length, 1, 'one owner delta per flip');
      assert.equal(owner[0].upserts, 1);
      assert.equal(owner[0].reset, false);
      assert.ok(owner[0].bytes < 2048, 'one row, bounded transfer vs 839925-byte baseline');
      assert.ok(cost.records < 250, 'bounded DOM mutations per flip');
      assert.ok(Object.values(cost.layoutReadSiteCounts).reduce((a,b) => a+b, 0) < 150, 'bounded potential layout-read sites');
      results.push(cost);
    }
    await closePeek(p);
    await openPopup(p); // cached subtree first-open must use aligned list order.
    await p.view.waitForFunction(n => document.querySelectorAll('#bgpop .bgp-row').length === n, n);
    await assertOrder(p, agentJobs);
    assert.match(await p.view.locator('.bgp-counts').textContent(), /8.*4096/);
    await closePopup(p);
    await p.view.locator('.xgroup .xchip:visible,.xgroup .xmore:visible').first().click();
    // Keep the peek pinned so opening the actual popup preserves both surfaces.
    await p.view.locator('.xpeek [data-xact="pin"]').click();
    await openPopup(p);
    await p.view.waitForFunction(n => document.querySelectorAll('#bgpop .bgp-row').length === n && document.querySelectorAll('.xpeek .xp-tab').length === n, n);
    console.log('SCALE_CARDINALITY retained=4096 active=8 tabs=4104 rows=4104');
    const selectedTab = await p.view.locator('.xp-tab[aria-selected="true"]').getAttribute('data-xtab');
    for (let round = 1; round <= 10; round++) {
      const before = await beginCost(p);
      userJobs[4000] = { ...userJobs[4000], written: round }; // output-only, no state/order change
      agentJobs[4000] = { ...agentJobs[4000], written: round };
      const update = await wake(p, () => mutate({ Upserts: [userJobs[4000], agentJobs[4000]] }));
      await assertDeltaResponses(update.responses, {
        owner: { id: 'exec_u4000', written: round }, tree: { id: 'exec_a4000', written: round },
      });
      const cost = await endCost(p, before, '4104-written-only-' + round);
      for (const key of ['tabs', 'rows']) {
        assert.equal(cost[key], n);
        assert.equal(cost[key + 'Identical'], n);
        assert.equal(cost[key + 'Removed'], 0);
      }
      assert.equal(cost.historySorts, 0);
      assert.ok(cost.records < 100, 'written-only churn has bounded DOM changes');
      assert.ok(Object.values(cost.layoutReadSiteCounts).reduce((a,b) => a+b, 0) < 20, 'written-only potential flush sites bounded');
      assert.equal(cost.responses.length, 2);
      assert.ok(cost.responses.every(e => e.status === 200 && e.bytes < 2048 && e.upserts === 1 && !e.reset));
      await selected(p, 'owner', selectedTab);
    }
    const idleBefore = await beginCost(p);
    const idle = await wake(p); // unchanged 304s preserve both views.
    await assertDeltaResponses(idle.responses, { status:304 });
    const idleCost = await endCost(p, idleBefore, '4104-idle-304');
    assert.equal(idleCost.tabsIdentical, n); assert.equal(idleCost.rowsIdentical, n);
    assert.equal(idleCost.tabsRemoved, 0); assert.equal(idleCost.rowsRemoved, 0);
    const emptyBefore = await beginCost(p);
    const empty = await wake(p, () => mutate({}));
    await assertDeltaResponses(empty.responses, {});
    const emptyCost = await endCost(p, emptyBefore, '4104-empty-advanced-200');
    assert.equal(emptyCost.tabsIdentical, n); assert.equal(emptyCost.rowsIdentical, n);
    // Eviction plus admission at full scale: all other keyed nodes remain.
    const ended = { state:'exited', exit_code:0, ended_at:NOW-84000, started_at:NOW-204000 };
    const replacements = [U('exec_u_replacement', ended), J('exec_a_replacement', { ...ended, owner:'childa1' })];
    const evictBefore = await beginCost(p);
    await wake(p, () => mutate({ Removed:['exec_u3999', 'exec_a3999'], Upserts:replacements }));
    await p.view.waitForSelector(tab('exec_u_replacement'));
    await p.view.waitForSelector(row('exec_a_replacement'));
    const evictCost = await endCost(p, evictBefore, '4104-eviction-admission');
    assert.equal(evictCost.tabs, n); assert.equal(evictCost.rows, n);
    assert.equal(evictCost.tabsIdentical, n-1); assert.equal(evictCost.rowsIdentical, n-1);
    assert.equal(evictCost.tabsRemoved, 1); assert.equal(evictCost.rowsRemoved, 1);
    await assertNoErrors(p);
    console.log('SCALE_SUMMARY', JSON.stringify({ script: MARKER, rows: n, flips: 3, writtenRounds: 10,
      ownerFlipBytes: results.map(r => r.responses.find(e => e.scope === 'owner' && e.status === 200).bytes),
      tabIdentities: results.map(r => r.tabsIdentical), tabRemovals: results.map(r => r.tabsRemoved) }));
  } finally { await p.context.close(); }
}

async function ordering(browser) {
  let jobs = [
    J('exec_a', { started_at: NOW - 90004, text: 'A-OLD\n', written: 6 }),
    J('exec_b', { started_at: NOW - 90003, text: 'B-OLD\n', written: 6 }),
    J('exec_c', { started_at: NOW - 90002 }),
    J('exec_sync', { async: false, started_at: NOW - 90001 }),
  ];
  let own = [
    U('exec_ua', { started_at: NOW - 90004, text: 'A-OLD\n', written: 6 }),
    U('exec_ub', { started_at: NOW - 90003, text: 'B-OLD\n', written: 6 }),
    U('exec_usync', { async: false, started_at: NOW - 90001 }),
  ];
  await mutate({ Reset: true, Upserts: [...jobs, ...own] });
  const p = await open(browser);
  try {
    await openPopup(p); // cold first open: no synthetic cached list.
    await p.view.waitForFunction(() => document.querySelectorAll('#bgpop .bgp-row').length === 4);
    await assertOrder(p, jobs);
    await selected(p, 'tree', 'exec_sync');
    for (const j of own) await p.view.locator(chip(j.id)).waitFor({ state: 'attached' });
    await assertNotInStrip(p, jobs);
    await closePopup(p);
    await clickChip(p, 'exec_ua');
    await p.view.waitForFunction(() => document.querySelector('.xout')?.textContent.includes('A-OLD'));
    await p.view.locator('.xpeek [data-xact="pin"]').click();
    await openPopup(p);
    await p.view.locator(row('exec_a')).click();
    await p.view.waitForFunction(() => document.querySelector('.bgp-tail')?.textContent.includes('A-OLD'));
    // A held running snapshot arrives after newer terminal list metadata.
    const late = { text:'A-OLD\nLATE-RUNNING\n', written:19 };
    jobs[0] = { ...jobs[0], ...late };
    own[0] = { ...own[0], ...late };
    await wake(p, () => mutate({ Upserts:[jobs[0], own[0]], Hold:['ownerOutput','treeOutput'] }));
    const heldOutputs = await Promise.all(['ownerOutput','treeOutput'].map(kind => held(p.view,kind)));
    for (let i = 0; i < heldOutputs.length; i++) {
      assert.deepEqual(heldOutputs[i].snapshot, { kind:['ownerOutput','treeOutput'][i],
        id:['exec_ua','exec_a'][i], state:'running', from:6, next:19, text:'LATE-RUNNING\n' }, 'actual stale running snapshot captured before list mutations');
    }
    console.log('BOTH_RUNNING_SNAPSHOTS_PROVEN', JSON.stringify(heldOutputs.map(b => b.snapshot)));
    await gate('owner', true);
    await gate('tree', true);
    jobs[0] = { ...jobs[0], command:'old-list-metadata' };
    own[0] = { ...own[0], command:'old-list-metadata' };
    await mutate({ Upserts:[jobs[0], own[0]] });
    await held(p.view, 'owner');
    await held(p.view, 'tree');
    const stopped = { command:'new-list-metadata', state: 'stopped', stopped_by_user: true, stop_notice: 'sent', ended_at: NOW };
    const failed = { state: 'exited', exit_code: 1, ended_at: NOW + 1 };
    jobs[0] = { ...jobs[0], ...stopped };
    jobs[1] = { ...jobs[1], ...failed };
    own[0] = { ...own[0], ...stopped };
    own[1] = { ...own[1], ...failed };
    await mutate({ Upserts: [jobs[0], jobs[1], own[0], own[1]] }); // dirty while old snapshots are held
    const freshLists = [['owner','exec_ua'],['tree','exec_a']].map(([scope,id]) => p.page.waitForResponse(async r => changedURL(r,scope) && r.status() === 200 && (await r.json()).upserts.some(j => j.id === id && j.state === 'stopped')));
    await gate('owner', false);
    await gate('tree', false);
    await Promise.all(freshLists);
    await p.view.waitForFunction(() =>
      document.querySelector('.xpeek .xp-tab[data-xtab="exec_ua"] .xp-dot')?.dataset.st === 'stopped' &&
      document.querySelector('.xpeek')?.textContent.includes('new-list-metadata') &&
      document.querySelector('.bgp-row[data-bg-id="exec_a"]')?.textContent.includes('new-list-metadata') &&
      document.querySelector('.bgp-row[data-bg-id="exec_a"]')?.textContent.includes('Stopped by you'));
    assert.ok(!(await p.view.locator('.xout').textContent()).includes('LATE-RUNNING'), 'owner bytes still held after terminal DOM committed');
    assert.ok(!(await p.view.locator('.bgp-tail').textContent()).includes('LATE-RUNNING'), 'tree bytes still held after terminal DOM committed');
    console.log('FRESH_TERMINAL_BEFORE_RELEASE', JSON.stringify(await p.view.evaluate(() => ({
      ownerState:document.querySelector('.xp-tab[data-xtab="exec_ua"] .xp-dot')?.dataset.st,
      owner:document.querySelector('.xpeek')?.textContent,
      tree:document.querySelector('.bgp-row[data-bg-id="exec_a"]')?.textContent
    }))));
    const lateOwner = p.page.waitForResponse(r => new URL(r.url()).pathname.endsWith('/exec/exec_ua/output'));
    // This held tree sample follows the first A-OLD SSE frame. A delivered
    // terminal frame may make the client cancel its stream (ERR_ABORTED), so
    // synchronous DOM predicates prove bytes/state, independent of transport end.
    await gate('ownerOutput', false);
    await gate('treeOutput', false);
    await (await lateOwner).finished();
    await Promise.all(['ownerOutput','treeOutput'].map(kind => settled(p.view,kind)));
    await p.view.waitForFunction(() =>
      document.querySelector('.xout')?.textContent.includes('LATE-RUNNING') &&
      document.querySelector('.bgp-tail')?.textContent.includes('LATE-RUNNING') &&
      document.querySelector('.xp-tab[data-xtab="exec_ua"] .xp-dot')?.dataset.st === 'stopped');
    for (const selector of ['.xout .l', '.bgp-tail .bgp-line']) {
      const bytes = await p.view.locator(selector).evaluateAll(els => els.map(el => el.textContent).filter(text => text.includes('LATE-RUNNING')));
      assert.deepEqual(bytes, ['LATE-RUNNING'], selector + ': exact late bytes delivered once');
    }
    const guardedOffsets = (await stats()).from;
    for (const [scope, id] of [['owner','exec_ua'],['tree','exec_a']]) {
      const offsets = guardedOffsets[scope + ':' + id];
      assert.ok(offsets.includes(6), scope + ': stale read began at the acknowledged offset');
      assert.ok(offsets.every((offset,i) => !i || offset >= offsets[i-1]), scope + ': no tail rewind before lifetime replacement');
    }
    console.log('LATE_BYTES_ONCE_TERMINAL_GUARDS', JSON.stringify({ offsets:guardedOffsets, bytes:'LATE-RUNNING', occurrences:{owner:1,tree:1} }));
    await assertOrder(p, jobs);
    await selected(p, 'tree', 'exec_a');
    assert.match(await p.view.locator('.bgp-counts').textContent(), /2.*2/);
    assert.match(await p.view.locator(row('exec_a')).textContent(), /new-list-metadata/);
    // Select a still-synchronous running user job in the real peek. Success
    // drops its strip chip at once; its selected tab stays in start order.
    await closePopup(p);
    await p.view.locator(tab('exec_usync')).click();
    await selected(p, 'owner', 'exec_usync');
    assert.equal(await p.view.locator(chip('exec_usync')).count(), 1, 'running user job has a strip chip');
    own[2] = { ...own[2], state:'exited', exit_code:0, ended_at:NOW+2 };
    await wake(p, () => mutate({ Upserts:[own[2]] }));
    // One list application patches the strip before the tabs, so no wait is
    // needed (and none may hide a pin or fade) once the tab shows success.
    await p.view.waitForFunction(() => document.querySelector('.xp-tab[data-xtab="exec_usync"] .xp-dot')?.dataset.st === 'ok');
    assert.equal(await p.view.locator(chip('exec_usync')).count(), 0, 'successful job leaves the strip at once');
    await selected(p, 'owner', 'exec_usync');
    own[0] = { ...own[0], written:20, text:'A-OLD\nLATE-RUNNING\nX' };
    await wake(p, () => mutate({ Upserts:[own[0]] }));
    assert.deepEqual(await p.view.locator('.xp-tab').evaluateAll(els => els.map(el => el.dataset.xtab)), [...own].sort((a,b) => a.started_at-b.started_at || a.id.localeCompare(b.id)).map(j => j.id), 'selected synchronous job keeps its sorted position after predecessor output change');
    await selected(p, 'owner', 'exec_usync');
    await p.view.locator(tab('exec_ua')).click();
    // Reuse the visible stopped tab's ID, holding an old output snapshot first.
    own[0] = U('exec_ua', { text: 'PRIOR-LIFETIME\n', written: 15 });
    await wake(p, () => mutate({ Removed: ['exec_ua'], Upserts: [own[0]] }));
    await p.view.waitForFunction(() => document.querySelector('.xout')?.textContent.includes('PRIOR-LIFETIME'));
    await gate('ownerOutput', true);
    await held(p.view, 'ownerOutput');
    own[0] = U('exec_ua', { text: 'NEW-LIFETIME\n', written: 13, started_at: NOW - 5000 });
    await wake(p, () => mutate({ Removed: ['exec_ua'], Upserts: [own[0]] }));
    await p.view.waitForFunction(() => document.querySelector('.xout')?.textContent.includes('NEW-LIFETIME'));
    const oldLifetime = p.page.waitForResponse(r => new URL(r.url()).pathname.endsWith('/exec/exec_ua/output'));
    await gate('ownerOutput', false);
    await (await oldLifetime).finished();
    await paint(p.view);
    assert.ok(!(await p.view.locator('.xout').textContent()).includes('PRIOR-LIFETIME'));
    // Offset/gap recovery after eviction: one copy, then resume at next.
    own[0] = { ...own[0], evicted: 20, written: 29, text: 'GAP-TAIL\n' };
    await wake(p, () => mutate({ Upserts: [own[0]] }));
    await p.view.waitForFunction(() => document.querySelector('.xout')?.textContent.includes('GAP-TAIL'));
    assert.match(await p.view.locator('.xout').textContent(), /earlier output was dropped/);
    own[0] = { ...own[0], written: 36, text: 'GAP-TAIL\nAPPEND\n' };
    await wake(p, () => mutate({ Upserts: [own[0]] }));
    await p.view.waitForFunction(() => document.querySelector('.xout')?.textContent.includes('APPEND'));
    assert.equal((await p.view.locator('.xout').textContent()).split('GAP-TAIL').length - 1, 1);
    assert.ok((await stats()).from['owner:exec_ua'].includes(29), 'tail resumes at acknowledged next');
    await wake(p);
    // Explicit removed IDs evict just their nodes; empty advanced 200 leaves
    // unchanged identities/selection and pending state intact.
    await openPopup(p);
    await p.view.locator(row('exec_c')).click();
    const identity = await beginCost(p);
    await wake(p, () => mutate({ Removed: ['exec_b'] }));
    jobs = jobs.filter(j => j.id !== 'exec_b');
    await p.view.waitForSelector(row('exec_b'), { state: 'detached' });
    await assertOrder(p, jobs);
    const cost = await endCost(p, identity, 'eviction');
    assert.equal(cost.rowsIdentical, 3);
    const advance = await wake(p, () => mutate({}));
    for (const r of advance.responses) {
      assert.equal(r.status(), 200);
      const b = await r.json();
      assert.equal(b.reset, false); assert.deepEqual(b.upserts, []); assert.deepEqual(b.removed, []);
    }
    await selected(p, 'tree', 'exec_c');
    // Hold a stop response after effect, then change the session generation.
    // The fresh reset is authoritative; late stop data cannot revive removed c.
    await gate('treeStopBefore', true);
    await gate('treeStopAfter', true);
    const stopButton = p.view.locator('[data-bg-stop="exec_c"]');
    await stopButton.focus();
    await p.page.keyboard.down('Enter');
    await p.view.waitForSelector('[data-bg-stop="exec_c"][data-hold-state="ready"]');
    await p.page.keyboard.up('Enter');
    await held(p.view, 'treeStopBefore');
    const stopped304 = await wake(p);
    await assertDeltaResponses(stopped304.responses, { status:304 });
    assert.equal(await p.view.locator('[data-bg-stop="exec_c"]').isDisabled(), true, 'subtree stop marker survives 304');
    await wake(p, () => mutate({}));
    assert.equal(await p.view.locator('[data-bg-stop="exec_c"]').isDisabled(), true, 'subtree marker survives empty advanced 200');
    await gate('treeStopBefore', false);
    await held(p.view, 'treeStopAfter');
    // Exercise the actual client reset hook via warm shell session swaps, as
    // well as the independent service generation reset on returning.
    await swap(p, 'livepeer');
    assert.equal(await p.view.locator('#bgpop:not([hidden])').count(), 0);
    jobs = [J('exec_new', { text: 'NEW-GENERATION\n', written: 15 })];
    own = [U('exec_new_u', { text: 'NEW-GENERATION\n', written: 15 })];
    await mutate({ Reset: true, Upserts: [...jobs, ...own] });
    await gate('treeStopAfter', false);
    await settled(p.view, 'treeStopAfter');
    await swap(p, 'livesession');
    await p.view.locator(chip('exec_new_u')).waitFor();
    await openPopup(p);
    await p.view.waitForSelector(row('exec_new'));
    await assertOrder(p, jobs);
    await assertNotInStrip(p, jobs);
    assert.equal(await p.view.locator(row('exec_c')).count(), 0);
    await closePopup(p);
    await p.view.locator('.xpeek:not([hidden])').count().then(async count => { if (count) await closePeek(p); });
    await clickChip(p, 'exec_new_u');
    await gate('ownerStopBefore', true);
    await p.view.locator('.xpeek [data-xact="stop"]').click();
    await p.view.locator('.xpeek [data-xact="confirm"]').click();
    await held(p.view, 'ownerStopBefore');
    const owner304 = await wake(p);
    await assertDeltaResponses(owner304.responses, { status:304 });
    assert.equal(await p.view.locator(tab('exec_new_u') + ' .xp-dot').getAttribute('data-st'), 'stopping', 'owner stop marker survives 304');
    const peer = U('exec_peer', { state:'exited', exit_code:0, ended_at:NOW });
    await wake(p, () => mutate({ Upserts:[peer] }));
    assert.equal(await p.view.locator(tab('exec_new_u') + ' .xp-dot').getAttribute('data-st'), 'stopping', 'owner marker survives unrelated upsert');
    await gate('ownerStopBefore', false);
    await settled(p.view, 'ownerStopBefore');
    await p.view.waitForFunction(() => document.querySelector('.xp-tab[data-xtab="exec_new_u"] .xp-dot')?.dataset.st === 'stopped');
    await closePeek(p);
    const dismiss = U('exec_dismiss', { state:'exited', exit_code:1, ended_at:NOW+1 });
    await wake(p, () => mutate({ Upserts:[dismiss] }));
    assert.equal(await p.view.locator('.xchip[data-xid="exec_dismiss"]').count(), 1, 'job is present before the real dismissal click');
    const dismissSlot = p.view.locator('.xslot[data-xid="exec_dismiss"]');
    let dismissRoute;
    if (await dismissSlot.isVisible()) {
      await dismissSlot.hover();
      const dismissButton = dismissSlot.locator('.xstop[data-xact="dismiss"]');
      assert.equal(await dismissButton.isVisible(), true, 'hover exposes the real strip Dismiss');
      dismissRoute = 'strip-hover';
      console.log('DISMISS_VISIBLE_ROUTE', JSON.stringify({ route:dismissRoute, id:'exec_dismiss', buttonVisible:true }));
      await dismissButton.click();
    } else {
      const fold = p.view.locator('.xgroup .xmore:visible,.xgroup .xagg:visible').first();
      assert.equal(await fold.isVisible(), true, 'actual visible fold opens the peek');
      await fold.click();
      await p.view.locator(tab('exec_dismiss')).click();
      await selected(p, 'owner', 'exec_dismiss');
      const dismissButton = p.view.locator('.xpeek:not([hidden]) [data-xact="dismiss"]');
      assert.equal(await dismissButton.isVisible(), true, 'selected ended job exposes visible peek Dismiss');
      dismissRoute = 'folded-peek';
      console.log('DISMISS_VISIBLE_ROUTE', JSON.stringify({ route:dismissRoute, id:'exec_dismiss', selected:'exec_dismiss', buttonVisible:true }));
      await dismissButton.click();
    }
    assert.equal(await p.view.locator('.xchip[data-xid="exec_dismiss"]').count(), 0, 'real dismissal removes the strip node before any wake');
    const persistedDismissal = await p.view.evaluate(() => JSON.parse(sessionStorage.getItem('ws.xhud.dismissed.livesession') || '[]').includes('exec_dismiss'));
    assert.equal(persistedDismissal, true, 'real click records the current session dismissal');
    console.log('DISMISS_EFFECT', JSON.stringify({ route:dismissRoute, id:'exec_dismiss', before:1, after:0, persistedDismissal }));
    const dismissal304 = await wake(p);
    await assertDeltaResponses(dismissal304.responses, { status:304 });
    assert.equal(await p.view.locator('.xchip[data-xid="exec_dismiss"]').count(), 0, 'dismissal survives unchanged 304');
    const dismissalUnrelated = await wake(p, () => mutate({ Upserts:[{...peer,written:1}] }));
    await assertDeltaResponses(dismissalUnrelated.responses, { owner: { id:'exec_peer', written:1 }, tree: {} });
    assert.equal(await p.view.locator('.xchip[data-xid="exec_dismiss"]').count(), 0, 'dismissal survives unrelated delta');
    await assertNoErrors(p);
    console.log('ORDERING_OK stale-list dirty-burst stale-output sync-selection reuse offsets gap eviction empty-200 warm-session-reset late-stop stop-markers dismissal');
  } finally { await p.context.close(); }
}

async function badges(browser) {
  let jobs = [
    J('exec_root', { started_at: NOW - 90000 }),
    J('exec_old', { owner: 'childa1', started_at: NOW - 90000 }),
    J('exec_young', { owner: 'childa1', started_at: NOW - 5000 }),
    J('exec_lock', { owner: 'childa1', tool: 'exec.locked', lock_state: 'queued', enqueued_at: NOW - 80000 }),
    J('exec_remote', { owner: 'granda2', tool: 'exec.locked', lock_profile: 'mini', lock_state: 'running' }),
  ];
  await mutate({ Reset: true, Upserts: jobs });
  const p = await open(browser);
  try {
    await p.view.locator(badge('childa1|shell')).waitFor();
    assert.equal((await stats()).counts.treeOutput || 0, 0, 'closed badges read no output');
    await p.view.locator(badge('childa1|shell')).click();
    await p.view.waitForFunction(() => document.querySelectorAll('#bgpop .bgp-row.is-group').length === 1);
    await selected(p, 'tree', 'exec_old'); // sub-minute peer is cached for its later crossing.
    await closePopup(p);
    await openPopup(p);
    assert.equal(await p.view.locator('#bgpop .bgp-row.is-group').count(), 0, 'reopen clears old group highlight');
    await assertOrder(p, jobs);
    assert.match(await p.view.locator('.bgp-split').textContent(), /Self 1.*Desc 4/);
    assert.match(await p.view.locator('.bgp-counts').textContent(), /5/);
    // The lead's own running agent job is in the popover, never in the strip.
    await p.view.locator(row('exec_root')).waitFor();
    assert.equal(await p.view.locator('.xgroup:not([hidden])').count(), 0, 'no user job, no owner strip');
    await assertNotInStrip(p, [jobs[0]]);
    await closePopup(p);
    // A pending unresolved target must be checked even on 304, and existing
    // target selection must settle against cached state on the same path.
    await gate('tree', true);
    const conditional = p.page.waitForResponse(r => changedURL(r, 'tree') && r.status() === 304);
    await p.view.evaluate(() => window.wsBgExecJump('exec_missing', null, ['exec_old']));
    await held(p.view, 'tree');
    assert.equal(await p.view.locator('#bgpop .bgp-row.is-group').count(), 0, 'unresolved jump still pending while read held');
    await gate('tree', false);
    await conditional;
    await p.view.waitForFunction(() => document.querySelector('.bgp-row[data-bg-id="exec_old"]')?.classList.contains('is-group'));
    await selected(p, 'tree', 'exec_old'); // missing target retains previous selection
    const admitted = J('exec_missing', { owner:'childa1', started_at:NOW-2000 });
    await wake(p, () => mutate({ Upserts:[admitted] }));
    await selected(p, 'tree', 'exec_old'); // 304 already consumed unresolved jump
    await wake(p, () => mutate({ Removed:['exec_missing'] }));
    await closePopup(p);
    const cached304 = p.page.waitForResponse(r => changedURL(r,'tree') && r.status() === 304);
    await p.view.evaluate(() => window.wsBgExecJump('exec_remote'));
    await cached304;
    await selected(p, 'tree', 'exec_remote');
    await closePopup(p);
    // Hiding uses the actual shell->frame visibility contract. Hidden wakes
    // carry dirty state; showing re-reads /changes and catches up.
    await p.page.evaluate(() => {
      document.querySelector('iframe[src*="/s/livesession"]').contentWindow.postMessage({ wsShell: 'shown', shown: false }, location.origin);
    });
    await p.view.waitForFunction(() => document.documentElement.hasAttribute('data-animation-paused'));
    const prior = (await stats()).counts.tree;
    jobs = jobs.filter(j => j.id !== 'exec_old');
    await mutate({ Removed: ['exec_old'] });
    // The shell hide acknowledgement has paused the stream. The control reply
    // proves the mutation committed before show; the recovery delta below
    // proves it was retained while the frame could not consume a wake.
    await paint(p.view);
    assert.equal((await stats()).counts.tree, prior, 'hidden subtree makes no /changes request');
    const recover = p.page.waitForResponse(r => changedURL(r, 'tree') && r.status() === 200);
    await p.page.evaluate(() => {
      document.querySelector('iframe[src*="/s/livesession"]').contentWindow.postMessage({ wsShell: 'shown', shown: true }, location.origin);
    });
    await recover;
    await p.view.waitForFunction(sel => !document.querySelector(sel), badge('childa1|shell'));
    // The cached young member crosses one minute without a network wake.
    const countBefore = (await stats()).counts.tree;
    await p.context.clock.setFixedTime(new Date(NOW + 60000));
    await p.page.evaluate(() => {
      document.querySelector('iframe[src*="/s/livesession"]').contentWindow.postMessage({ wsShell: 'shown', shown: true }, location.origin);
    });
    await p.view.locator(badge('childa1|shell')).waitFor();
    assert.equal((await stats()).counts.tree, countBefore, 'crossing uses cached complete live subset');
    await openPopup(p);
    await p.view.waitForSelector(row('exec_old'), { state: 'detached' });
    await assertOrder(p, jobs);
    await closePopup(p);
    // A folded-only replacement changes the +N's current target while nearby
    // visible keyed chips stay. Use actual measured strip folding.
    const rootJobs = Array.from({ length: 13 }, (_, i) => U('exec_fold' + i, { started_at: NOW - 100000 + i }));
    const foldAgent = J('exec_fold_agent', { started_at: NOW - 100000 });
    jobs = rootJobs;
    await wake(p, () => mutate({ Reset: true, Upserts: [...rootJobs, foldAgent] }));
    await p.view.locator('.xgroup .xmore:visible,.xgroup .xagg:visible').waitFor();
    await openPopup(p);
    await p.view.locator(row(foldAgent.id)).waitFor();
    await assertNotInStrip(p, [foldAgent]);
    await closePopup(p);
    const visible = await p.view.locator('.xgroup .xchip[data-xid]:visible').evaluateAll(els => els.filter(el => !el.classList.contains('xagg')).map(el => el.dataset.xid));
    assert.ok(visible.length > 0, 'real strip retains visible neighbors beside the fold');
    const folded = rootJobs.filter(j => !visible.includes(j.id));
    assert.ok(folded.length > 0, 'real geometry folds at least one chip');
    const replace = folded[0];
    const replacement = U('exec_fold_replacement', { started_at: replace.started_at });
    const before = await beginCost(p);
    await wake(p, () => mutate({ Removed: [replace.id], Upserts: [replacement] }));
    const cost = await endCost(p, before, 'folded-only-replacement');
    assert.equal(cost.visibleChipsIdentical, cost.visibleChips, 'visible nearby chip identities retained');
    await p.view.locator('.xgroup .xmore:visible,.xgroup .xagg:visible').click();
    await selected(p, 'owner', replacement.id);
    await wake(p);
    await assertNoErrors(p);
    console.log('BADGES_OK closed hidden mixed-subminute pending-304 reopen folded-target');
  } finally { await p.context.close(); }
}

(async () => {
  console.log('SCRIPT', JSON.stringify({ marker: MARKER, scenario, sha256: crypto.createHash('sha256').update(fs.readFileSync(__filename)).digest('hex') }));
  const browser = await chromium.launch({ headless: true });
  try {
    assert.ok(['scale', 'ordering', 'badges'].includes(scenario), 'named scenario is mandatory');
    await ({ scale, ordering, badges })[scenario](browser);
    console.log('POSITIVE ' + MARKER + ' ' + scenario);
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
