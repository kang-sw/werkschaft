'use strict';

const assert = require('node:assert/strict');
const { waitUntil } = require('../../wstestutil/js/testwait.cjs');
const { measurement: M, ceilings: C } = require('./composite-budget.json');
const { read, settle, remember, released, until } = require('./tasks-panel-probe.cjs');

// Like the composite gate, charge a Layout with a stack or one nested in
// script, even if the stack is missing. No scheduler allowance on this path.
function forcedLayouts(events) {
  const scripts = new Set(['FunctionCall', 'EvaluateScript', 'EventDispatch', 'TimerFire', 'FireAnimationFrame',
    'FireIdleCallback', 'RunMicrotasks', 'v8.run', 'v8.callFunction', 'V8.Execute', 'v8.evaluateModule',
    'XHRReadyStateChange', 'XHRLoad']);
  const spans = [], open = new Map();
  for (const e of events.sort((a, b) => a.ts - b.ts)) {
    const thread = e.pid + ':' + e.tid, key = thread + ':' + e.name;
    if (e.ph === 'X') spans.push({ e, thread, end: e.ts + (e.dur || 0) });
    if (e.ph === 'B') {
      if (!open.has(key)) open.set(key, []);
      open.get(key).push(e);
    }
    if (e.ph === 'E') {
      const start = open.get(key)?.pop();
      if (start) spans.push({ e: start, thread, end: e.ts });
    }
  }
  const script = spans.filter(s => scripts.has(s.e.name));
  const forced = [];
  for (const { e, thread, end } of spans) {
    if (e.name !== 'Layout') continue;
    const stack = e.args?.beginData?.stackTrace;
    if (stack?.length) forced.push(stack.slice(0, 3));
    else if (script.some(s => s.thread === thread && s.e.ts <= e.ts && s.end >= end)) forced.push('nested in script');
  }
  return forced;
}

async function scroll(f, cdp) {
  const tab = f.page();
  const list = f.locator('.tasks-process-scroll');
  const box = await list.boundingBox();
  await tab.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  await list.evaluate(node => {
    node.scrollTop = 0;
    const onScroll = () => { window.tasksProbe.scrolled++; };
    window.tasksProbe.endScroll = () => {
      node.removeEventListener('scroll', onScroll);
      delete window.tasksProbe.endScroll;
    };
    node.addEventListener('scroll', onScroll, { passive: true });
    window.tasksProbe.scrolled = 0;
  });
  await settle(f, 'before native wheel input');
  const events = [];
  const collect = ({ value }) => { events.push(...value); };
  cdp.on('Tracing.dataCollected', collect);
  await cdp.send('Tracing.start', {
    categories: 'devtools.timeline,disabled-by-default-devtools.timeline,disabled-by-default-devtools.timeline.stack',
    transferMode: 'ReportEvents',
  });
  let top = 0;
  try {
    for (let i = 0; i < M.traceSteps; i++) {
      await tab.mouse.wheel(0, M.traceDeltaPx);
      await waitUntil('native list scroll ' + i, async () =>
        await f.evaluate(() => window.tasksProbe.scrolled) > i);
    }
    await cdp.send('Runtime.evaluate', { expression: 'console.timeStamp("tasks-wheel")' });
  } finally {
    const done = new Promise(resolve => cdp.once('Tracing.tracingComplete', resolve));
    await cdp.send('Tracing.end');
    await done;
    cdp.off('Tracing.dataCollected', collect);
    top = await list.evaluate(node => node.scrollTop);
    assert.ok(top >= M.minTraceSteps * M.traceDeltaPx);
    await list.evaluate(node => { window.tasksProbe.endScroll(); node.scrollTop = 0; });
  }
  assert.ok(events.some(e => e.name === 'TimeStamp' && e.args?.data?.message === 'tasks-wheel'));
  assert.ok(events.some(e => e.name === 'EventDispatch' && e.args?.data?.type === 'scroll'));
  const forced = forcedLayouts(events);
  console.log('pure scroll', { top, forced: forced.length });
  assert.deepEqual(forced, []);
}

// Runtime.getHeapUsage includes V8's growing InstructionStream, feedback
// vectors and other compiled code. Record that raw value first. Then reset
// only the dashboard's public latency log (it records test clicks and GC
// stalls in bounded rings), and independently sum live JS payload bytes in
// a heap snapshot. Keep closures, array/map backing, strings, DOM wrappers
// and the probe. V8 retains boilerplate object literals in AllocationSite
// feedback, and Chromium buffers script lists in long-frame entries. Walk
// from the GC roots so any payload also held by the app still counts.
function payload({ snapshot, nodes, strings, edges }) {
  const { node_fields: nf, node_types: nt, edge_fields: ef, edge_types: et } = snapshot.meta;
  const type = nf.indexOf('type'), name = nf.indexOf('name'), size = nf.indexOf('self_size');
  const count = nf.indexOf('edge_count'), width = nf.length;
  const edgeType = ef.indexOf('type'), target = ef.indexOf('to_node'), edgeName = ef.indexOf('name_or_index');
  const offsets = new Uint32Array(nodes.length / width + 1);
  for (let i = 0; i < nodes.length; i += width) {
    offsets[i / width + 1] = offsets[i / width] + nodes[i + count] * ef.length;
  }
  assert.equal(offsets.at(-1), edges.length);
  const seen = new Uint8Array(nodes.length / width), stack = [0];
  seen[0] = 1;
  const totals = {};
  while (stack.length) {
    const i = stack.pop(), index = i / width;
    const kind = nt[type][nodes[i + type]], label = strings[nodes[i + name]];
    totals[kind] = (totals[kind] || 0) + nodes[i + size];
    for (let j = offsets[index]; j < offsets[index + 1]; j += ef.length) {
      const child = edges[j + target];
      if (seen[child / width] || et[edgeType][edges[j + edgeType]] === 'weak') continue;
      const key = strings[edges[j + edgeName]];
      if (label === 'system / AllocationSite' && key === 'transition_info') continue;
      if (label === 'PerformanceLongAnimationFrameTiming' && (key === 'properties' || key === '<symbol >')) continue;
      seen[child / width] = 1;
      stack.push(child);
    }
  }
  const { code, native, hidden, synthetic, 'object shape': shapes, ...js } = totals;
  assert.ok(code > 0 && js.object > 0 && js.closure > 0 && js.array > 0, JSON.stringify(totals));
  return { data: Object.values(js).reduce((a, b) => a + b, 0), code, native, hidden, shapes, js };
}

async function retained(f, cdp) {
  await Promise.all(f.page().frames().map(doc => doc.evaluate(() => window.WsJank?.clear())));
  const chunks = [];
  const collect = ({ chunk }) => chunks.push(chunk);
  cdp.on('HeapProfiler.addHeapSnapshotChunk', collect);
  try {
    await cdp.send('HeapProfiler.takeHeapSnapshot', { reportProgress: false });
  } finally { cdp.off('HeapProfiler.addHeapSnapshotChunk', collect); }
  return payload(JSON.parse(chunks.join('')));
}

async function sample(f, cdp) {
  await settle(f, 'cycle');
  await cdp.send('HeapProfiler.collectGarbage');
  const { usedSize: heap } = await cdp.send('Runtime.getHeapUsage');
  const { jsEventListeners: listeners } = await cdp.send('Memory.getDOMCounters');
  const counts = await Promise.all(f.page().frames().map(doc => doc.evaluate(() => {
    const p = window.tasksProbe;
    return { detached: p.detached(), peak: p.peak };
  })));
  const detached = counts.flatMap(c => Object.entries(c.detached));
  const peak = counts.reduce((sum, c) => sum + c.peak, 0);
  const s = await read(f);
  return { peak, heap, ...await retained(f, cdp), listeners, tasksListeners: s.listeners, detached: detached.reduce((n, [, count]) => n + count, 0), nodes: detached };
}

async function cycles(f, cdp, transfer, hide, check) {
  async function cycle(label) {
    await Promise.all(f.page().frames().map(doc => doc.evaluate(() => window.tasksProbe.startPeak())));
    await transfer(f, true);
    await check(true);
    await transfer(f, false);
    await check(false);
    await remember(f);
    await hide(true);
    await until(f, 'cycle suspended', s => !s.leases);
    released(await read(f), label);
    await f.evaluate(() => { delete window.tasksProbe.canvases; });
    await hide(false);
    await check(false);
    const result = await sample(f, cdp);
    console.log(label, JSON.stringify(result));
    assert.equal(result.detached, 0, label + ' retained detached nodes');
    return result;
  }

  for (let i = 0; i < M.warmupCycles; i++) await cycle('warm-up');
  const measured = [];
  async function measure() {
    for (let i = 0; i < M.cycles; i++) {
      const point = await cycle('cycle ' + (measured.length + 1));
      measured.push(point);
      assert.ok(point.peak <= measured[0].peak * (1 + C.plateauTolerance));
      assert.ok(point.listeners <= measured[0].listeners, 'renderer listener growth');
      assert.equal(point.tasksListeners, measured[0].tasksListeners);
    }
  }
  await measure();
  function growing() {
    const series = measured.slice(-M.cycles);
    return series.slice(1).every((point, i) => point.data > series[i].data);
  }
  // A single rising series can reflect map rehashes. Repeat the same three
  // cycles in this renderer before declaring a reproducible increase.
  if (growing()) {
    await measure();
    assert.ok(!growing(), 'reproducible post-GC heap growth');
  }
}

module.exports = { scroll, cycles };
