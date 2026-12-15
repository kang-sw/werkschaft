// TestDashboardLatencyBrowser. Trace the production bundle and scheduler in
// the live session frame. No machine-dependent duration is an assertion.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const [base, graphFile, regionsFile] = process.argv.slice(2);
const payload = fs.readFileSync(graphFile);
const graph = JSON.parse(payload);
const regions = JSON.parse(fs.readFileSync(regionsFile, 'utf8'));
const graphPath = '/s/livesession/tickets/graph';

// Like swap-layouts.browser.cjs, count a Layout with a script stack or
// nested in script, excluding normal rendering and other documents.
function layoutCounts(events, frameID, label) {
  const mark = suffix => events.find(e => e.name === 'TimeStamp' && e.args.data.message === label + suffix);
  const start = mark(':start'), end = mark(':end');
  assert.ok(start && end, 'missing trace boundaries for ' + label);
  const thread = events.filter(e => e.pid === start.pid && e.tid === start.tid).sort((a, b) => a.ts - b.ts);
  const script = new Set(['FunctionCall', 'EvaluateScript', 'EventDispatch', 'TimerFire', 'FireAnimationFrame',
    'FireIdleCallback', 'RunMicrotasks', 'v8.run', 'v8.callFunction', 'V8.Execute', 'v8.evaluateModule']);
  let scriptEnd = -1, depth = 0, layouts = 0, forcedLayouts = 0;
  for (const e of thread) {
    if (script.has(e.name)) {
      if (e.ph === 'X') scriptEnd = Math.max(scriptEnd, e.ts + e.dur);
      if (e.ph === 'B') depth++;
      if (e.ph === 'E') depth--;
    }
    if (e.ts < start.ts || e.ts > end.ts || e.name !== 'Layout' || !['X', 'B'].includes(e.ph)) continue;
    const data = e.args.beginData;
    if (data?.frame !== frameID) continue;
    layouts++;
    if (data.stackTrace?.length || depth > 0 || e.ts < scriptEnd) forcedLayouts++;
  }
  return { layouts, forcedLayouts };
}

// Start on a frame boundary so the first sample includes synchronous work.
// Use callback arrival times, since rAF timestamps can precede a long task.
async function measure(frame, label) {
  await frame.evaluate(({ label, nodes, graphPath }) => {
    const trace = window.latency = { frameMs: [], applied: [] };
    performance.clearResourceTimings();
    const reveal = label === 'reveal';
    const hashes = new MutationObserver(records => {
      for (const { target } of records) {
        if (target.dataset.h === window.expectedHashes[target.dataset.region]) {
          trace.applied.push({ name: target.dataset.region, frame: trace.frameMs.length });
        }
      }
    });
    if (reveal) {
      for (const name of ['board', 'entries']) {
        hashes.observe(document.getElementById('r-' + name), { attributes: true, attributeFilter: ['data-h'] });
      }
    }
    function complete() {
      if (reveal) {
        if (trace.applied.length < 2) return false;
        const history = document.querySelector('#r-board .wb-history');
        return history?._wbHistoryBound && !history._wbHistoryFilling && !history._wbHistoryPending.length;
      }
      // The previous SVG can remain mounted on Refresh. Require this fetch
      // to finish and the control to re-enable, even on a cache hit.
      const resource = performance.getEntriesByName(location.origin + graphPath, 'resource').at(-1);
      if (!resource || document.getElementById('tmrefresh').disabled || !document.getElementById('tmnote').hidden) return false;
      trace.graphResourceMs = resource.duration;
      return window.__tmap?.view === 'C' && window.__tmapc?.stats().W > 0 &&
        document.querySelectorAll('#tmworld[transform] .d-tm-cnd').length === nodes;
    }
    requestAnimationFrame(() => {
      console.timeStamp(label + ':start');
      const start = trace.start = top.performance.now();
      let last = start;
      function sample() {
        const now = top.performance.now();
        trace.frameMs.push(now - last);
        last = now;
        if (!complete()) return requestAnimationFrame(sample);
        trace.wallMs = now - start;
        // Include the paint following publication in the frame samples.
        requestAnimationFrame(() => {
          trace.end = top.performance.now();
          trace.frameMs.push(trace.end - last);
          console.timeStamp(label + ':end');
          hashes.disconnect();
          trace.done = true;
        });
      }
      if (reveal) {
        for (const doc of [top.document, document]) {
          delete doc.hidden;
          delete doc.visibilityState;
          delete doc.hasFocus;
          doc.dispatchEvent(new Event('visibilitychange'));
        }
      } else if (label === 'cold') {
        WsCards.showSys('ticketmap');
      } else {
        document.getElementById('tmrefresh').click();
      }
      requestAnimationFrame(sample);
    });
  }, { label, nodes: graph.nodes.length, graphPath });
  await frame.waitForFunction(() => window.latency.done);
  return frame.evaluate(() => window.latency);
}

async function holdRegions(frame) {
  const held = await frame.evaluate(events => {
    // Both the frame and the shell participate in docHidden(). Keep real
    // Chromium frames running while simulating a background tab.
    for (const doc of [top.document, document]) {
      Object.defineProperties(doc, {
        hidden: { configurable: true, value: true },
        visibilityState: { configurable: true, value: 'hidden' },
        hasFocus: { configurable: true, value: () => false },
      });
      doc.dispatchEvent(new Event('visibilitychange'));
    }
    window.expectedHashes = {};
    for (const data of events) {
      window.expectedHashes[data.name] = data.hash;
      window.sessionSocket.dispatchEvent(new MessageEvent('message', { data: JSON.stringify({ event: 'region', data }) }));
      if (document.getElementById('r-' + data.name).dataset.h === data.hash) throw Error('installed while hidden: ' + data.name);
    }
    return WsSessionState().held;
  }, regions);
  assert.deepEqual(held, ['board', 'entries']);
}

(async () => {
  const browser = await chromium.launch();
  try {
    const page = await browser.newPage({ viewport: { width: 1440, height: 960 }, reducedMotion: 'reduce' });
    applyDefaultTimeouts(page);
    const errors = [], responses = [];
    page.on('pageerror', e => errors.push(e.message));
    page.on('response', r => { if (new URL(r.url()).pathname === graphPath) responses.push(r); });
    await page.addInitScript(() => {
      if (location.pathname !== '/s/livesession') return;
      localStorage.setItem('ws.ticketmap.view', 'C');
      window.WebSocket = class extends WebSocket {
        constructor(...args) {
          super(...args);
          if (new URL(this.url).pathname === '/s/livesession/events') window.sessionSocket = this;
        }
      };
    });
    await page.goto(base + '/s/livesession');
    const frame = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await frame.waitForFunction(() => window.wsLayoutScheduler && window.sessionSocket?.readyState === WebSocket.OPEN &&
      document.querySelector('#bgal[data-narrow] #tmdock') && document.querySelector('#r-board section.topic'));
    await frame.evaluate(() => document.documentElement.setAttribute('data-test-hooks', ''));
    assert.equal(responses.length, 0, 'cold dock has not fetched a graph');

    // LoAF is reported on the top document. Use its clock and a single
    // observer across actions, since delivery can lag the next rAF.
    await page.evaluate(() => {
      const loafs = [];
      const collect = entries => {
        for (const { startTime, duration } of entries) loafs.push({ midpoint: startTime + duration / 2, duration });
      };
      const observer = new PerformanceObserver(list => collect(list.getEntries()));
      observer.observe({ type: 'long-animation-frame' });
      window.finishLoafs = () => {
        collect(observer.takeRecords());
        observer.disconnect();
        return loafs;
      };
    });
    const cdp = await page.context().newCDPSession(page);
    const { frameTree } = await cdp.send('Page.getFrameTree');
    const session = frameTree.childFrames.find(f => f.frame.url === frame.url()).frame;
    const events = [];
    cdp.on('Tracing.dataCollected', batch => {
      for (const e of batch.value) if (e.ph === 'X' || e.ph === 'B' || e.ph === 'E' || e.name === 'TimeStamp') events.push(e);
    });
    await cdp.send('Tracing.start', { categories: 'devtools.timeline,disabled-by-default-devtools.timeline,disabled-by-default-devtools.timeline.stack', transferMode: 'ReportEvents' });
    const cold = await measure(frame, 'cold');
    const refresh = await measure(frame, 'refresh');
    await frame.evaluate(() => WsCards.activate(document.querySelector('#r-board section.topic')));
    await frame.waitForFunction(() => !document.documentElement.hasAttribute('data-gal-away'));
    await holdRegions(frame);
    const reveal = await measure(frame, 'reveal');
    const done = new Promise(resolve => cdp.once('Tracing.tracingComplete', resolve));
    await cdp.send('Tracing.end');
    await done;
    const loafs = await page.evaluate(() => window.finishLoafs());

    assert.equal(responses.length, 2);
    for (const response of responses) assert.ok((await response.body()).equals(payload), 'identical graph bytes');
    assert.deepEqual(reveal.applied.map(a => a.name), ['board', 'entries']);
    const dom = await frame.evaluate(() => ({
      topics: document.querySelectorAll('#r-board section.topic').length,
      folds: document.querySelectorAll('#r-board .history-live details.wb-lfold').length,
      entries: document.querySelectorAll('#r-entries .centries > [data-entry]').length,
      lastMessage: document.getElementById('r-entries').textContent.includes('Review message 39'),
      held: WsSessionState().held,
    }));
    console.log('Chromium', browser.version(), 'graph', graph.meta.fingerprint, graph.nodes.length, 'nodes, reveal DOM', dom);
    for (const [label, sample] of Object.entries({ cold, refresh, reveal })) {
      const { start, end, wallMs, frameMs, graphResourceMs, applied } = sample;
      const loafMs = loafs.filter(e => e.midpoint >= start && e.midpoint < end).map(e => e.duration);
      console.log(label, JSON.stringify({ wallMs, graphResourceMs, frames: frameMs.length, maxFrameMs: Math.max(...frameMs),
        loafs: loafMs.length, maxLoafMs: Math.max(0, ...loafMs), ...layoutCounts(events, session.id, label), applied },
        (_, n) => typeof n === 'number' ? Math.round(n * 10) / 10 : n));
    }
    assert.ok(dom.topics && dom.folds && dom.entries && dom.lastMessage, 'rendered history folds and conversation');
    assert.deepEqual(dom.held, []);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
