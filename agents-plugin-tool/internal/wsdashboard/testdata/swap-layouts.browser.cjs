// Run by TestSwapForcedLayoutsBrowser: a session swap (shell message swap,
// dashboard-session-swap.js) forces at most MAX_FORCED layouts, from the
// swap message to the frame's swapped answer and the read phase after it.
// The boot's geometry reads batch into the read phase (dashboard-layout-
// phase.js); the target is two (the read phase's and the board settle's),
// and what still forces its own is listed per swap: the cards toolbar fit,
// the free canvas's landing read and card resize, the jump button's check.
// The bound holds the count where it is (8 before the read phase). A
// forced layout is a Layout trace event of the session document that script
// asked for (it carries a stack, or runs nested in script); the rendering
// steps' own Layout is not, nor one in another document (a topic's body
// frame lays out its own srcdoc). Counted from a Chromium trace.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base] = process.argv.slice(2);
const wait = ms => new Promise(r => setTimeout(r, ms));
const MAX_FORCED = 6;
// The trace events script runs in (DevTools' JS invocation events).
const JS = new Set(['FunctionCall', 'EvaluateScript', 'EventDispatch', 'TimerFire', 'FireAnimationFrame', 'FireIdleCallback', 'RunMicrotasks', 'v8.run', 'v8.callFunction', 'V8.Execute', 'v8.evaluateModule', 'XHRReadyStateChange', 'XHRLoad']);

// spans turns a thread's B/E/X events into [start, end, event] spans.
function spans(events) {
  const out = [], open = new Map();
  for (const e of events) {
    if (e.ph === 'X') out.push([e.ts, e.ts + (e.dur || 0), e]);
    else if (e.ph === 'B') { const k = e.name; if (!open.has(k)) open.set(k, []); open.get(k).push(e); }
    else if (e.ph === 'E') { const s = open.get(e.name); const b = s && s.pop(); if (b) out.push([b.ts, e.ts, b]); }
  }
  return out;
}

async function trace(cdp, run) {
  const events = [];
  const onData = d => { for (const e of d.value) events.push(e); };
  cdp.on('Tracing.dataCollected', onData);
  await cdp.send('Tracing.start', { categories: 'devtools.timeline,disabled-by-default-devtools.timeline,disabled-by-default-devtools.timeline.stack', transferMode: 'ReportEvents' });
  await run();
  const done = new Promise(r => cdp.once('Tracing.tracingComplete', r));
  await cdp.send('Tracing.end');
  await done;
  cdp.off('Tracing.dataCollected', onData);
  return events;
}

// forced counts the Layouts nested in script between the two time stamps.
function forced(events, from, to) {
  const mark = n => events.find(e => e.name === 'TimeStamp' && e.args && e.args.data && e.args.data.message === n);
  const a = mark(from), b = mark(to);
  assert.ok(a && b, 'the trace holds both marks');
  // The session documents: frames at a /s/<rid> address (a swap keeps the frame).
  const docs = new Set();
  for (const e of events) {
    const d = e.args && e.args.data;
    for (const f of (d && d.frames) || (d && d.frame && d.url ? [d] : [])) if (/\/s\/[^/?#]+/.test(f.url || '')) docs.add(f.frame);
  }
  assert.ok(docs.size, 'the trace names the session frame');
  const threads = new Map();
  for (const e of events) { const k = e.pid + ':' + e.tid; if (!threads.has(k)) threads.set(k, []); threads.get(k).push(e); }
  const found = [];
  for (const evs of threads.values()) {
    const all = spans(evs.sort((x, y) => x.ts - y.ts));
    const js = all.filter(s => JS.has(s[2].name));
    for (const s of all) {
      if (s[2].name !== 'Layout' || s[0] < a.ts || s[0] > b.ts) continue;
      if (!docs.has(s[2].args && s[2].args.beginData && s[2].args.beginData.frame)) continue;
      // Script asked for it: the Layout carries its stack, or runs inside script.
      const st = (s[2].args && s[2].args.beginData && s[2].args.beginData.stackTrace) || [];
      if (!st.length && !js.some(j => j[0] <= s[0] && j[1] >= s[1])) continue;
      found.push(st.slice(0, 4).map(f => (f.functionName || '(anon)') + '@' + String(f.url || '').split('/').pop() + ':' + f.lineNumber).join(' < '));
    }
  }
  return found;
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1600, height: 1000 } });
    const tab = await context.newPage();
    const errors = [];
    tab.on('pageerror', e => errors.push(e.message));
    if (process.env.WS_VIEWPORT_DIAGNOSTIC) {
      tab.on('console', m => { if (m.text().startsWith('DIAGNOSTIC frame')) console.log(m.text()); });
      await context.addInitScript(() => {
        if (location.href !== 'about:srcdoc') return;
        const rect = Element.prototype.getBoundingClientRect;
        Element.prototype.getBoundingClientRect = function () {
          const r = rect.call(this);
          if (this === document.body) console.log('DIAGNOSTIC frame size ' + JSON.stringify({ t: performance.now(), h: r.height, stack: new Error().stack }));
          return r;
        };
        addEventListener('message', e => { if (e.data && ['size', 'pause', 'theme'].includes(e.data.wbDoc)) console.log('DIAGNOSTIC frame message ' + JSON.stringify({ t: performance.now(), data: e.data })); });
      });
    }
    await tab.route('**/__host', route => route.fulfill({ contentType: 'text/html', body: '<!doctype html><title>host</title><body></body>' }));
    // The next session's older history page is its own read, not the swap's:
    // answered after the window (between swaps), its merge and pin never
    // land in a count by network timing alone.
    await tab.route(/\/s\/[^/]+\/history(\?|$)/, async route => { await wait(1200); await route.continue().catch(() => {}); });
    await tab.goto(base + '/__host');
    await tab.evaluate(() => {
      window.msgs = [];
      window.addEventListener('message', e => {
        if (!e.data || !e.data.wsShell) return;
        window.msgs.push(e.data);
        if (e.data.wsShell === 'swapped' && window.swapDone) window.swapDone(e.data);
      });
      const f = document.createElement('iframe');
      f.id = 'f'; f.style.cssText = 'position:absolute;inset:0;width:100%;height:100%;border:0';
      f.src = '/s/livesession?frame=1';
      document.body.append(f);
    });
    const frame = async () => (await (await tab.locator('#f').elementHandle()).contentFrame());
    for (let i = 0; i < 200; i++) { try { if (await (await frame()).evaluate(() => document.readyState === 'complete')) break; } catch (e) { /* loading */ } await wait(25); }
    const f = await frame();
    await f.waitForSelector('#bcol');
    await tab.evaluate(() => document.getElementById('f').contentWindow.postMessage({ wsShell: 'shown', shown: true }, location.origin));
    await wait(2500);
    const cdp = await context.newCDPSession(tab);
    const counts = [];
    for (const id of ['livepeer', 'livesession', 'livepeer']) {
      const events = await trace(cdp, async () => {
        // One evaluate posts the swap and waits for swapped and two frames
        // after it, the read phase the swap queued (wsReadPhase).
        const m = await tab.evaluate(id => new Promise(resolve => {
          window.swapDone = m => {
            window.swapDone = null;
            const w = document.getElementById('f').contentWindow;
            w.requestAnimationFrame(() => w.requestAnimationFrame(() => setTimeout(() => { console.timeStamp('swap-end'); resolve(m); }, 0)));
          };
          console.timeStamp('swap-begin');
          document.getElementById('f').contentWindow.postMessage({ wsShell: 'swap', rid: id, path: '/s/' + id, hash: '', anchor: '' }, location.origin);
        }), id);
        assert.deepEqual({ ok: m.ok, rid: m.rid }, { ok: true, rid: id }, 'the swap to ' + id + ' lands in place');
      });
      const found = forced(events, 'swap-begin', 'swap-end');
      console.log('swap to ' + id + ': ' + found.length + ' forced layout(s)' + (found.length ? '\n  ' + found.join('\n  ') : ''));
      counts.push(found.length);
      await wait(1500);
    }
    for (const n of counts) assert.ok(n <= MAX_FORCED, 'a swap forces at most ' + MAX_FORCED + ' layouts, got ' + counts.join(', '));
    assert.deepEqual(errors, []);
    console.log('PASS swaps force ' + counts.join(', ') + ' layout(s) (<= ' + MAX_FORCED + ')');
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exitCode = 1; });
