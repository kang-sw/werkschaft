// Deterministic cached-session re-entry profile. Run by TestReentryProfileBrowser
// (or directly: WS_PLAYWRIGHT_MODULE=... node reentry-profile.browser.cjs <base>).
//
// A framed session page loads, is filled with a held conversation (150 rows),
// is hidden by the shell (wsShell shown:false, which closes its stream), and
// then re-shown with a backlog it missed: a newest window that does not reach
// what it holds (gapped()), and a dense /audit/events backlog (multi-page).
// Everything the stream would send is delivered by a stand-in socket in the
// reveal turn, so no network or timer decides the load. Metrics are taken from
// the shown message until the page settles:
//   longTasks / tbtMs / maxTaskMs   PerformanceObserver "longtask" (>50 ms)
//   maxFrameMs                      largest rAF-to-rAF gap
//   deliverMs                       synchronous cost of applying the entries message
//   layoutCount / recalcStyleCount  CDP Performance.getMetrics deltas
//   rowsRemoved / rowsAdded         .centries children torn down / created
//   nodesRemoved / nodesAdded       element nodes inside those rows
//   rowsRetained                    held rows still the same node afterwards
//   auditRequests / auditSpanMs     /audit/events requests, first start to last end
//   auRowsMaxPerFrame               most audit rows built in one frame
//   auRowsMoved                     audit rows re-inserted although attached
// Env: WS_REENTRY_RUNS (default 3), WS_REENTRY_OUT (write JSON),
// WS_REENTRY_BASELINE (print deltas against a saved JSON), WS_REENTRY_SCENARIO
// (gapped|overlap|both, default both), WS_REENTRY_ASSERT=0 skips budget checks.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base] = process.argv.slice(2);
const wait = ms => new Promise(r => setTimeout(r, ms));
const RUNS = Number(process.env.WS_REENTRY_RUNS || 3);
const HELD = 150, WINDOW = 50, AUDIT_PER_ENTRY = 12, AUDIT_PAGE = 200;
const SCENARIOS = { gapped: { from: 200, name: 'gapped' }, overlap: { from: 140, name: 'overlap' } };
const picked = (process.env.WS_REENTRY_SCENARIO || 'both') === 'both' ? ['gapped', 'overlap'] : [process.env.WS_REENTRY_SCENARIO];
const T0 = Date.parse('2026-01-01T00:00:00.000Z');
const keyOf = i => 'zz-' + String(i).padStart(5, '0');
const atOf = i => new Date(T0 + i * 60000).toISOString();

// Audit events sit between the entries: AUDIT_PER_ENTRY hidden-kind events each.
function auditEvents(total) {
  const kinds = ['thinking', 'hook', 'system_reminder'], list = [];
  for (let i = 0; i < total; i++) {
    for (let j = 0; j < AUDIT_PER_ENTRY; j++) {
      const n = i * AUDIT_PER_ENTRY + j;
      list.push({ id: 'ev-' + String(n).padStart(6, '0'), seq: n, at: new Date(T0 + i * 60000 + 1000 + j * 50).toISOString(),
        kind: kinds[n % 3], subkind: 'fixture', call_id: n % 8 === 0 ? 'c-' + keyOf(i) + '-0' : '', parent_id: '', agent_id: 'lead',
        model_seen: true, title: 'fixture event ' + n, in_bytes: 120 + n, out_bytes: 80 + n, attached: [], duration_ms: n % 90, request_id: null, ctx_before: null, ctx_after: null });
    }
  }
  return list;
}

function entryRow(i) {
  const k = keyOf(i), at = atOf(i), attrs = `data-entry="${k}" data-at="${at}"`;
  const t = `<time class="row-time" datetime="${at}" data-ms="${T0 + i * 60000}"></time>`;
  if (i % 3 === 0) return `<div class="msg user" ${attrs}><div class="bub"><p>user request ${i}: please check the module and report back</p></div>${t}</div>`;
  if (i % 3 === 1) {
    const items = [0, 1, 2, 3, 4].map(n => `<li>point ${n} of reply ${i} with <code>inline</code> and <b>bold</b> text</li>`).join('');
    return `<div class="msg assistant" ${attrs}><div class="bub md"><p>Reply ${i} first paragraph with <a href="#x">a link</a>.</p><ul>${items}</ul><pre><code>const a = ${i};\nconst b = a + 1;\n</code></pre><p>Closing paragraph ${i}.</p></div>${t}</div>`;
  }
  if (i % 6 === 5) { // a finished turn: its footer carries the turn's audit rows
    return `<details class="d-turn turn-with-summary" ${attrs} data-conv-turn="1" data-turn-at="${at}" data-turn-key="${k}" data-turn-rev="1"><summary class="turnline">Worked for ${i}s</summary><span class="turn-audit-counts" hidden></span><div class="conv-audit-items"></div></details>`;
  }
  const rows = [0, 1, 2].map(n => `<li class="au-row au-done" data-call="c-${k}-${n}"><span class="row-icon"><svg class="i"><use href="#i-wrench"></use></svg></span><span class="row-content"><span class="au-tool" title="bash">bash</span><span class="au-args">ls -la ${i}/${n}</span></span><span class="au-dur">0.${n}s</span></li>`).join('');
  return `<div class="au-tools" ${attrs}><ol class="au-calls">${rows}</ol></div>`;
}

const pageHooks = () => {
  // Stand-in for the session stream: the page's /events socket never reaches
  // the server; the harness hands it region messages, and reads entry names.
  const Real = window.WebSocket;
  window.rp = { sockets: [], frame: 0, auRows: Object.create(null), longTasks: [], resources: [] };
  function Fake(url, ...rest) {
    if (!/\/s\/[^/]+\/events/.test(String(url))) return new Real(url, ...rest);
    const s = { fake: true, __closed: false, send() {}, close() { s.__closed = true; } };
    Object.defineProperty(s, 'readyState', { get: () => (s.__closed ? 3 : 1) });
    window.rp.sockets.push(s);
    setTimeout(() => { if (!s.__closed && s.onopen) s.onopen({}); }, 0);
    return s;
  }
  Object.assign(Fake, { CONNECTING: 0, OPEN: 1, CLOSING: 2, CLOSED: 3 });
  window.WebSocket = Fake;
  new PerformanceObserver(l => { for (const e of l.getEntries()) window.rp.longTasks.push({ start: e.startTime, dur: e.duration }); }).observe({ type: 'longtask', buffered: true });
  new PerformanceObserver(l => { for (const e of l.getEntries()) if (e.name.includes('/audit/events')) window.rp.resources.push({ start: e.startTime, end: e.responseEnd }); }).observe({ type: 'resource', buffered: true });
  window.rp.deliver = (name, hash, html) => {
    const s = window.rp.sockets.filter(x => x.fake && !x.__closed).pop();
    if (!s) throw new Error('no open stand-in socket');
    s.onmessage({ data: JSON.stringify({ event: 'region', data: { name, hash, html } }) });
  };
};

(async () => {
  const browser = await chromium.launch({ headless: true });
  const results = {};
  try {
    for (const name of picked) {
      const runs = [];
      for (let r = 0; r < RUNS; r++) runs.push(await runOnce(browser, SCENARIOS[name]));
      results[name] = { runs, median: median(runs) };
      console.log('REENTRY-METRICS ' + JSON.stringify({ scenario: name, median: results[name].median }));
    }
  } finally { await browser.close(); }
  if (process.env.WS_REENTRY_OUT) fs.writeFileSync(process.env.WS_REENTRY_OUT, JSON.stringify(results, null, 1));
  if (process.env.WS_REENTRY_BASELINE) {
    const was = JSON.parse(fs.readFileSync(process.env.WS_REENTRY_BASELINE, 'utf8'));
    for (const name of picked) {
      const rows = Object.keys(results[name].median).map(k => `${k}: ${was[name].median[k]} -> ${results[name].median[k]}`);
      console.log('REENTRY-DELTA ' + name + '\n  ' + rows.join('\n  '));
    }
  }
  if (process.env.WS_REENTRY_ASSERT !== '0') budgets(results);
})().catch(e => { console.error(e); process.exit(1); });

function median(runs) {
  const out = {};
  for (const k of Object.keys(runs[0])) {
    if (typeof runs[0][k] !== 'number') continue;
    const v = runs.map(r => r[k]).sort((a, b) => a - b);
    out[k] = Math.round(v[Math.floor(v.length / 2)] * 100) / 100;
  }
  return out;
}

// Count-based budgets only: wall-clock numbers are reported, never asserted.
function budgets(results) {
  const g = results.gapped && results.gapped.median, o = results.overlap && results.overlap.median;
  if (g) {
    assert.ok(g.auRowsMaxPerFrame <= 160, `audit rows are built in bounded batches (${g.auRowsMaxPerFrame} in one frame)`);
    assert.ok(g.auditRequests >= 2, `the audit backlog spans several pages (${g.auditRequests})`);
  }
  if (o) {
    assert.equal(o.rowsRetained, HELD - 40, 'an overlapping catch-up keeps the held rows it has, less the cap eviction');
    assert.ok(o.auRowsMaxPerFrame <= 160, `overlap audit rows are built in bounded batches (${o.auRowsMaxPerFrame} in one frame)`);
    assert.equal(o.auRowsMoved, 0, 'settled audit rows are not re-inserted by later passes');
  }
  console.log('PASS re-entry budgets');
}

async function runOnce(browser, sc) {
  const context = await browser.newContext({ viewport: { width: 1700, height: 1000 } });
  try {
    const total = sc.from + WINDOW;
    const events = auditEvents(total);
    const served = [], lim = { n: HELD };
    await context.addInitScript(pageHooks);
    const tab = await context.newPage();
    const errors = [];
    tab.on('pageerror', e => errors.push(e.message));
    await context.route('**/audit/events*', route => {
      const u = new URL(route.request().url()), q = u.searchParams;
      const since = q.get('since') || '', until = q.get('until') || '', before = q.get('before');
      const vis = events.slice(0, lim.n * AUDIT_PER_ENTRY);
      served.push(u.search);
      const n = Number(q.get('n') || AUDIT_PAGE), after = q.get('after');
      if (after) { // live tail: events past the cursor, oldest first
        const page = vis.slice(Number(after.slice(1)), Number(after.slice(1)) + n);
        return route.fulfill({ contentType: 'application/json', body: JSON.stringify({ events: page, before: '', after: 'a' + (Number(after.slice(1)) + page.length), end: true, cut: false }) });
      }
      const list = vis.filter(e => (!since || e.at >= since) && (!until || e.at < until));
      const hi = before ? Number(before.slice(1)) : list.length;
      const lo = Math.max(0, hi - n);
      route.fulfill({ contentType: 'application/json', body: JSON.stringify({ events: list.slice(lo, hi), before: lo > 0 ? 'i' + lo : '', after: 'a' + vis.length, end: lo === 0, cut: false }) });
    });
    await tab.route('**/__host', route => route.fulfill({ contentType: 'text/html', body: '<!doctype html><title>host</title><body></body>' }));
    await tab.goto(base + '/__host');
    await tab.evaluate(() => {
      const f = document.createElement('iframe');
      f.id = 'f'; f.style.cssText = 'position:absolute;inset:0;width:100%;height:100%;border:0';
      f.src = '/s/livesession?frame=1';
      document.body.append(f);
    });
    const frame = async () => (await (await tab.locator('#f').elementHandle()).contentFrame());
    for (let i = 0; i < 200; i++) { try { if (await (await frame()).evaluate(() => document.readyState === 'complete')) break; } catch (e) { /* loading */ } await wait(25); }
    const f = await frame();
    await f.waitForSelector('#bcol');
    const post = shown => tab.evaluate(s => document.getElementById('f').contentWindow.postMessage({ wsShell: 'shown', shown: s }, location.origin), shown);
    await post(true);
    await f.waitForFunction(() => window.rp && window.rp.sockets.some(s => s.fake && !s.__closed));
    // Build the held conversation in overlapping windows, as a stream would.
    const deliver = (lo, hi, hash) => f.evaluate(({ lo, hi, hash, rows }) => {
      const el = document.querySelector('[data-region="entries"]');
      const t = document.createElement('template'); t.innerHTML = el.innerHTML;
      const box = t.content.querySelector('.centries');
      box.innerHTML = rows.slice(lo, hi).join('');
      window.rp.deliver('entries', hash, t.innerHTML);
    }, { lo, hi, hash, rows: allRows(total) });
    for (let lo = 0; lo + WINDOW <= HELD; lo += 25) { await deliver(lo, lo + WINDOW, 'held' + lo); await wait(60); }
    await f.evaluate(() => { const c = document.getElementById('convo'); c.scrollTop = c.scrollHeight; c.dispatchEvent(new Event('scroll')); });
    await wait(1500);
    const heldKeys = await f.evaluate(() => [...document.querySelectorAll('#r-entries .centries > [data-entry]')].map(e => e.getAttribute('data-entry')));
    assert.ok(heldKeys.length >= 100 && heldKeys.includes(keyOf(HELD - 1)), 'the held conversation is in place (' + heldKeys.length + ')');
    // Hide: the shell closes the page's stream. Mark held rows by identity.
    await post(false);
    await wait(300);
    await f.evaluate(() => {
      const rp = window.rp;
      document.querySelectorAll('#r-entries .centries > [data-entry]').forEach((e, i) => { e.__held = i; });
      rp.removed = []; rp.added = []; rp.fr = []; rp.last = 0;
      new MutationObserver(recs => {
        for (const r of recs) {
          r.removedNodes.forEach(n => { if (n.nodeType === 1 && r.target.classList.contains('centries')) rp.removed.push(n); });
          r.addedNodes.forEach(n => { if (n.nodeType === 1 && r.target.classList.contains('centries')) rp.added.push(n); });
        }
      }).observe(document.querySelector('#r-entries .centries'), { childList: true });
      rp.rowsMoved = 0;
      const ib = Element.prototype.insertBefore;
      Element.prototype.insertBefore = function (n, ref) {
        if (n && n.nodeType === 1 && n.parentNode && n.hasAttribute('data-au-row-key')) rp.rowsMoved++;
        return ib.call(this, n, ref);
      };
      new MutationObserver(recs => {
        for (const r of recs) r.addedNodes.forEach(n => { if (n.nodeType === 1 && n.hasAttribute('data-au-row-key')) rp.auRows[rp.frame] = (rp.auRows[rp.frame] || 0) + 1; });
      }).observe(document.getElementById('convo'), { childList: true, subtree: true });
      const tick = ts => { if (rp.last) rp.fr.push(ts - rp.last); rp.last = ts; rp.frame++; requestAnimationFrame(tick); };
      requestAnimationFrame(tick);
    });
    const cdp = await context.newCDPSession(tab);
    await cdp.send('Performance.enable');
    const snap = async () => Object.fromEntries((await cdp.send('Performance.getMetrics')).metrics.map(m => [m.name, m.value]));
    const cpu = Number(process.env.WS_REENTRY_CPU || 4);
    await cdp.send('Emulation.setCPUThrottlingRate', { rate: cpu });
    const m0 = await snap();
    const profiling = !!process.env.WS_REENTRY_PROFILE;
    if (profiling) { await cdp.send('Profiler.enable'); await cdp.send('Profiler.setSamplingInterval', { interval: 200 }); await cdp.send('Profiler.start'); }
    served.length = 0;
    lim.n = total;
    const t0 = await f.evaluate(() => performance.now());
    await post(true);
    await f.waitForFunction(n => window.rp.sockets.filter(s => s.fake).length > n && window.rp.sockets.some(s => s.fake && !s.__closed), 1);
    await f.evaluate(({ lo, hi, rows }) => {
      const el = document.querySelector('[data-region="entries"]');
      const t = document.createElement('template'); t.innerHTML = el.innerHTML;
      t.content.querySelector('.centries').innerHTML = rows.slice(lo, hi).join('');
      const html = t.innerHTML, at = performance.now();
      window.rp.deliver('entries', 'backlog', html);
      window.rp.deliverMs = performance.now() - at;
    }, { lo: sc.from, hi: sc.from + WINDOW, rows: allRows(total) });
    // Settle: audit requests and mutations quiet for 800 ms (bounded at 12 s).
    let quiet = 0, lastN = -1;
    for (let i = 0; i < 120 && quiet < 8; i++) {
      await wait(100);
      const n = served.length + await f.evaluate(() => Object.keys(window.rp.auRows).length * 1000 + window.rp.added.length);
      quiet = n === lastN ? quiet + 1 : 0; lastN = n;
    }
    await wait(300);
    const m1 = await snap();
    if (profiling) topSelf((await cdp.send('Profiler.stop')).profile, sc.name);
    const out = await f.evaluate(({ t0 }) => {
      const rp = window.rp, box = document.querySelector('#r-entries .centries');
      const count = list => list.reduce((s, n) => s + 1 + n.querySelectorAll('*').length, 0);
      const longs = rp.longTasks.filter(l => l.start >= t0 - 1);
      const res = rp.resources.filter(r => r.start >= t0 - 1);
      const perFrame = Object.values(rp.auRows);
      return {
        deliverMs: Math.round(rp.deliverMs * 10) / 10, longTasks: longs.length, tbtMs: longs.reduce((s, l) => s + Math.max(0, l.dur - 50), 0), maxTaskMs: longs.reduce((s, l) => Math.max(s, l.dur), 0),
        maxFrameMs: rp.fr.reduce((s, d) => Math.max(s, d), 0),
        rowsRemoved: rp.removed.length, rowsAdded: rp.added.length, nodesRemoved: count(rp.removed), nodesAdded: count(rp.added),
        rowsRetained: [...box.children].filter(e => e.__held !== undefined).length,
        auditRequests: res.length, auditSpanMs: res.length ? Math.max(...res.map(r => r.end)) - Math.min(...res.map(r => r.start)) : 0,
        auRowsMoved: rp.rowsMoved,
        auRowsTotal: perFrame.reduce((s, n) => s + n, 0), auRowsMaxPerFrame: perFrame.reduce((s, n) => Math.max(s, n), 0),
        keys: [...box.children].map(e => e.getAttribute('data-entry')).filter(Boolean),
        pinnedGap: Math.round((() => { const c = document.getElementById('convo'); return c.scrollHeight - c.clientHeight - c.scrollTop; })()),
        auRowsInDom: document.querySelectorAll('#convo [data-au-row-key]').length,
        auRowDupes: (() => { const ks = [...document.querySelectorAll('#convo [data-au-row-key]')].map(e => e.getAttribute('data-au-row-key')); return ks.length - new Set(ks).size; })(),
      };
    }, { t0 });
    assert.deepEqual(errors, [], 'no page errors');
    // Invariants of the final conversation, whatever the catch-up strategy.
    const sorted = [...out.keys].sort();
    assert.deepEqual(out.keys, sorted, 'entries stay in ring order');
    assert.equal(new Set(out.keys).size, out.keys.length, 'no entry is duplicated');
    assert.ok(out.keys.includes(keyOf(sc.from + WINDOW - 1)), 'the newest entry is shown');
    assert.ok(out.keys.includes(keyOf(sc.from)), 'the backlog window is shown');
    if (sc.name === 'gapped') assert.equal(out.keys.length, WINDOW, 'a window past a gap starts the box over');
    assert.ok(out.pinnedGap <= 24, 'a bottom-pinned conversation stays pinned (' + out.pinnedGap + 'px)');
    assert.equal(out.auRowsInDom, expectedAuditRows(sc), 'every audit row the workload owes is in the page, however it was paced');
    assert.equal(out.auRowDupes, 0, 'no audit row is built twice');
    const { keys, ...metrics } = out;
    return Object.assign(metrics, {
      layoutCount: m1.LayoutCount - m0.LayoutCount, recalcStyleCount: m1.RecalcStyleCount - m0.RecalcStyleCount,
      layoutMs: Math.round((m1.LayoutDuration - m0.LayoutDuration) * 1000), recalcStyleMs: Math.round((m1.RecalcStyleDuration - m0.RecalcStyleDuration) * 1000),
      scriptMs: Math.round((m1.ScriptDuration - m0.ScriptDuration) * 1000), taskMs: Math.round((m1.TaskDuration - m0.TaskDuration) * 1000),
    });
  } finally { await context.close(); }
}

// The audit rows the synthetic workload owes once the page settles, from the
// plan's rules alone: the events up to the last finished turn sit in turn
// footers, an event of a call row sits under it wherever it falls, later
// events wait for a turn; each row before the last turn gets a reference row
// (3 per tools entry, 1 per message, none for the turn footer itself).
function expectedAuditRows(sc) {
  const last = sc.from + WINDOW - 1;
  const first = sc.from >= HELD ? sc.from : Math.max(0, last + 1 - 150); // a gap starts over; else the 150 cap trims the oldest
  let lastTurn = last;
  while (lastTurn % 6 !== 5) lastTurn--;
  let rows = (lastTurn - first) * AUDIT_PER_ENTRY;
  for (let i = first; i <= lastTurn; i++) rows += i % 6 === 5 ? 0 : i % 6 === 2 ? 3 : 1;
  for (let i = lastTurn + 1; i <= last; i++) {
    if (i % 6 !== 2) continue;
    for (let j = 0; j < AUDIT_PER_ENTRY; j++) if ((i * AUDIT_PER_ENTRY + j) % 8 === 0) rows++;
  }
  return rows;
}

let rowCache = null;
function allRows(n) { return rowCache && rowCache.length >= n ? rowCache : (rowCache = Array.from({ length: n }, (_, i) => entryRow(i))); }

// WS_REENTRY_PROFILE=1: print the top self-time functions of the measured
// window, and the call-tree weight of its longest busy stretch.
function topSelf(profile, label) {
  const byId = new Map(profile.nodes.map(n => [n.id, n])), parent = new Map(), self = new Map();
  profile.nodes.forEach(n => (n.children || []).forEach(c => parent.set(c, n.id)));
  const name = id => { const cf = byId.get(id).callFrame; return (cf.functionName || '(anon)') + ' ' + cf.url.split('/').pop().slice(0, 12) + ':' + cf.lineNumber; };
  let t = 0, runStart = 0, run = [], best = { dur: 0, ids: [] };
  profile.samples.forEach((id, i) => {
    const dt = (profile.timeDeltas[i] || 0) / 1000, idle = byId.get(id).callFrame.functionName === '(idle)';
    if (!idle) { if (!run.length) runStart = t; run.push([id, dt]); } else if (run.length) { const dur = t - runStart; if (dur > best.dur) best = { dur, ids: run }; run = []; }
    t += dt; self.set(name(id), (self.get(name(id)) || 0) + dt);
  });
  const incl = new Map();
  best.ids.forEach(([id, dt]) => { const seen = new Set(); for (let n = id; n; n = parent.get(n)) { const k = name(n); if (!seen.has(k)) { seen.add(k); incl.set(k, (incl.get(k) || 0) + dt); } } });
  const fmt = m => [...m].sort((a, b) => b[1] - a[1]).slice(0, 14).map(([k, v]) => '  ' + v.toFixed(1) + 'ms ' + k).join('\n');
  console.log('REENTRY-PROFILE ' + label + ' self\n' + fmt(self) + '\nlongest busy stretch ' + best.dur.toFixed(1) + 'ms, inclusive\n' + fmt(incl));
}
