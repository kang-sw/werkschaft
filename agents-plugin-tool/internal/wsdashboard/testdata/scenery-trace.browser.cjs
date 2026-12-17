// SCENERY_TRACE=1 with TestSceneryPortalBrowser. Use the same fixture, build
// settings and Chromium for both runs. Only this opt-in adds CDP and GL hooks.
const assert = require('node:assert/strict');
const {applyDefaultTimeouts, waitUntil} = require('../../wstestutil/js/testwait.cjs');

const weather = {seed:41217, weather:'partly_cloudy', tod:'day', season:'summer'};
const small = {width:384,height:216}, large = {width:768,height:432};

// Installed before the dashboard scripts. Mark only selected work, keeping
// status polls and repeated uniform lookups out of the trace event stream.
function installTrace(disableKHR) {
  if (window !== top) return;
  const work = new Set(['linkProgram','framebufferTextureLayer','createFramebuffer','blitFramebuffer']);
  const channel = new MessageChannel();
  let current = null, taskPending = false, framePending = false;
  channel.port1.onmessage = () => {
    taskPending = false;
    if (current) performance.mark('sc:task');
  };
  function batch(name) {
    performance.mark('sc:'+name);
    // Coalesce probes. A posted task demonstrates an input opportunity, and
    // a native rAF a paint opportunity. Neither proves browser input latency.
    if (!taskPending) {
      taskPending = true;
      channel.port2.postMessage(null);
    }
    if (!framePending) {
      framePending = true;
      window.__nativeRaf(() => {
        framePending = false;
        if (current) performance.mark('sc:frame');
      });
    }
  }
  window.startTrace = () => {
    current = {glMaxMs:{}, khrRequests:0, khrPolls:0};
    performance.mark('sc:start');
  };
  window.endTrace = () => {
    performance.mark('sc:end');
    const result = current;
    current = null;
    return result;
  };
  const seen = new WeakSet(), get = HTMLCanvasElement.prototype.getContext;
  HTMLCanvasElement.prototype.getContext = function(type, ...args) {
    if (type !== 'webgl2' || !this.classList.contains('gl-scenery-canvas')) return get.call(this,type,...args);
    const start = performance.now(), gl = get.call(this,type,...args);
    if (!gl || seen.has(gl)) return gl;
    seen.add(gl);
    if (current) current.glMaxMs.getContext = performance.now()-start;
    let completion;
    const proto = WebGL2RenderingContext.prototype;
    for (const name of Object.getOwnPropertyNames(proto)) {
      if (name === 'constructor' || typeof Object.getOwnPropertyDescriptor(proto,name).value !== 'function') continue;
      const original = gl[name].bind(gl);
      gl[name] = (...values) => {
        const khr = name === 'getExtension' && values[0] === 'KHR_parallel_shader_compile';
        if (current && khr) current.khrRequests++;
        if (khr && disableKHR) return null;
        if (!current) return original(...values);
        if (work.has(name)) batch(name);
        if (name === 'getProgramParameter' && completion !== undefined && values[1] === completion) current.khrPolls++;
        const start = performance.now();
        const result = original(...values);
        const ms = performance.now()-start;
        if (ms > (current.glMaxMs[name] || 0)) current.glMaxMs[name] = ms;
        if (khr) completion = result?.COMPLETION_STATUS_KHR;
        return result;
      };
    }
    return gl;
  };
}

const round = n => +n.toFixed(2);
function summarize(events) {
  // User timing marks identify this document's exact renderer pid/tid. Discard
  // GPU, browser and worker tasks, even when several renderer processes exist.
  const start = events.find(e => e.name === 'sc:start');
  assert.ok(start,'missing renderer start mark');
  const main = events.filter(e => e.pid === start.pid && e.tid === start.tid);
  const end = main.find(e => e.name === 'sc:end');
  assert.ok(end,'missing renderer end mark');
  const ms = e => round(e.dur/1000);
  const tasks = main.filter(e => e.ph === 'X' && e.dur > 0 && e.ts <= end.ts && e.ts+e.dur >= start.ts);
  const name = tasks.some(e => e.name === 'RunTask') ? 'RunTask' : 'ThreadControllerImpl::RunTask';
  const runs = tasks.filter(e => e.name === name).sort((a,b) => a.ts-b.ts);
  assert.ok(runs.length,'missing renderer RunTask durations');
  const marks = main.filter(e => e.name.startsWith('sc:')).sort((a,b) => a.ts-b.ts);
  const work = marks.filter(e => !['sc:start','sc:end','sc:task','sc:frame'].includes(e.name));
  const counts = new Map(), maxPerTask = {};
  let index = 0;
  for (const mark of work) {
    while (index < runs.length && runs[index].ts+runs[index].dur < mark.ts) index++;
    const run = runs[index];
    assert.ok(run && run.ts <= mark.ts, 'work mark outside renderer task: '+mark.name);
    if (!counts.has(run)) counts.set(run,{});
    const row = counts.get(run), key = mark.name.slice(3);
    row[key] = (row[key] || 0)+1;
    maxPerTask[key] = Math.max(maxPerTask[key] || 0,row[key]);
  }
  // Start counting at allocation, excluding the resize's hysteresis idle gap.
  const between = kind => marks.filter(e => e.name === kind && e.ts > work[0]?.ts && e.ts < work.at(-1)?.ts).length;
  const max = list => list.reduce((peak,e) => Math.max(peak,ms(e)),0);
  return {wallMs:round((end.ts-start.ts)/1000), tasks:runs.length,
    longTasks:runs.filter(e => e.dur>=50000).length, maxTaskMs:max(runs),
    workTasks:counts.size, maxWorkTaskMs:max([...counts.keys()]), maxPerTask,
    postedTasksBetween:between('sc:task'), rafBetween:between('sc:frame')};
}

async function tracePhase(tab, mode, phase, rect, tier) {
  const cdp = await tab.context().newCDPSession(tab);
  const events = [];
  cdp.on('Tracing.dataCollected', ({value}) => {
    for (const e of value) {
      if (e.name === 'RunTask' || e.name === 'ThreadControllerImpl::RunTask' || e.name.startsWith('sc:')) events.push(e);
    }
  });
  await cdp.send('Tracing.start',{categories:'blink.user_timing,devtools.timeline,disabled-by-default-devtools.timeline,toplevel',
    transferMode:'ReportEvents'});
  const before = await tab.evaluate(({phase,rect,weather}) => {
    const frames = document.querySelector('#ws-scenery-portal canvas')?.__wsSceneryStats.frames || 0;
    window.startTrace();
    if (phase === 'restore') window.loss.restoreContext();
    else WsSceneryManager.setPresentation({
      rid:'livesession', slotId:'trace', visible:true, on:true, rect:{left:0,top:0,...rect}, weather,
      options:{url:document.documentElement.dataset.gallerySceneryModule}
    });
    return frames;
  },{phase,rect,weather});
  await tab.waitForFunction(({tier,before}) => {
    const diag = WsSceneryManager.getDiagnostics();
    if (diag.failed) throw new Error('trace manager mount failed');
    const stats = document.querySelector('#ws-scenery-portal canvas')?.__wsSceneryStats;
    return diag.active && stats?.tier === tier && stats.frames > before;
  },{tier,before});
  const {glMaxMs,khrRequests,khrPolls,stats,init} = await tab.evaluate(() => ({
    ...window.endTrace(), stats:document.querySelector('#ws-scenery-portal canvas').__wsSceneryStats,
    init:WsSceneryManager.getDiagnostics().initStats
  }));
  let done;
  cdp.once('Tracing.tracingComplete', e => { done = e; });
  await cdp.send('Tracing.end');
  await waitUntil('Chromium trace flush', () => !!done);
  await cdp.detach();
  assert.ok(!done.dataLossOccurred,'incomplete Chromium trace');
  assert.equal(stats.seed,weather.seed);
  assert.equal(stats.width,rect.width);
  assert.equal(stats.height,rect.height);
  const report = summarize(events);
  const peaks = Object.entries(glMaxMs).sort((a,b) => b[1]-a[1]).slice(0,8).map(([name,ms]) => [name,round(ms)]);
  const initializing = phase === 'cold' || phase === 'restore';
  console.log('scenery-trace '+JSON.stringify({mode,phase,rect,tier,...report,
    glMaxMs:Object.fromEntries(peaks), khrRequests,khrPolls,parallelCompile:init.parallelCompile,
    initMaxMs:initializing ? round(init.maxTaskMs) : undefined}));
  if (mode === 'worker') assert.equal(report.workTasks,0);
  else {
    assert.ok(report.maxPerTask.createFramebuffer && report.maxPerTask.blitFramebuffer,'target and preview work recorded');
    if (initializing) {
      assert.ok(khrRequests && report.maxPerTask.linkProgram && report.maxPerTask.framebufferTextureLayer);
      if (mode === 'main-no-khr') assert.equal(init.parallelCompile,false);
      if (init.parallelCompile) assert.ok(khrPolls>0,'KHR completion polled');
    }
  }
}

// Keep synchronous readback and the extra mounts entirely outside CDP timing.
// Both hosts use the same bundled meadow and clock. With reduced motion the
// presentation draws once, synchronously by the end of the ready turn, before
// the compositor clears the non-preserved drawing buffer.
async function compareFrames(tab, mode) {
  await tab.evaluate(async ({weather,small}) => {
    WsSceneryManager.dispose();
    const mod = await import(document.documentElement.dataset.gallerySceneryModule);
    mod.applyWeatherState(weather);
    function capture(asyncInit) {
      const canvas = document.createElement('canvas');
      const key = asyncInit ? 'sliced' : 'sync';
      const handle = mod.mount({host:canvas, externalPresentation:true, asyncInit, reduced:true,
        now:() => new Date(2026,6,15,13), onFallback:reason => { window.frameError = reason; },
        onReady:() => queueMicrotask(() => {
          try {
            const gl = canvas.getContext('webgl2');
            const pixels = new Uint8Array(canvas.width*canvas.height*4);
            gl.readPixels(0,0,canvas.width,canvas.height,gl.RGBA,gl.UNSIGNED_BYTE,pixels);
            window[key] = {pixels, width:canvas.width, height:canvas.height, stats:handle.getStats()};
          } catch (e) { window.frameError = String(e); }
          finally { handle.dispose(); }
        })});
      handle.setPresentation({...small,visible:true});
    }
    capture(false);
    capture(true);
  },{weather,small});
  await tab.waitForFunction(() => {
    if (window.frameError) throw new Error(window.frameError);
    return !!(window.sync && window.sliced);
  });
  const result = await tab.evaluate(async () => {
    const {sync,sliced} = window;
    async function describe({pixels,width,height,stats}) {
      const digest = await crypto.subtle.digest('SHA-256',pixels);
      const hash = Array.from(new Uint8Array(digest),v => v.toString(16).padStart(2,'0')).join('');
      return {width,height,seed:stats.seed,frames:stats.frames,hash,colors:new Set(new Uint32Array(pixels.buffer)).size};
    }
    let sum = 0, max = 0;
    for (let i=0;i<sync.pixels.length;i++) {
      const delta = Math.abs(sync.pixels[i]-sliced.pixels[i]);
      sum += delta;
      max = Math.max(max,delta);
    }
    return {sync:await describe(sync), sliced:await describe(sliced), max, mean:sum/sync.pixels.length};
  });
  console.log('scenery-parity '+JSON.stringify({mode,weather,...result}));
  for (const frame of [result.sync,result.sliced]) {
    assert.equal(frame.seed,weather.seed);
    assert.equal(frame.frames,1);
    assert.ok(frame.colors>1,'nonuniform first frame');
  }
  assert.equal(result.sync.width,result.sliced.width);
  assert.equal(result.sync.height,result.sliced.height);
}

module.exports = async function traceScenery(browser, base, probe, rendererMode) {
  // Feed fixed portal rects directly through the shell manager. At DPR 3
  // they straddle both thresholds with modest SwiftShader backing stores.
  console.log('scenery-trace Chromium '+browser.version()+' DPR=3 reduced motion');
  for (const mode of ['main','main-no-khr','worker']) {
    const render = mode === 'worker' ? 'worker' : 'main';
    const context = await browser.newContext({viewport:{width:1600,height:1000},deviceScaleFactor:3,reducedMotion:'reduce'});
    try {
      await context.addInitScript(probe,render);
      await context.addInitScript(installTrace,mode === 'main-no-khr');
      const tab = await context.newPage(), errors = [];
      applyDefaultTimeouts(tab);
      tab.on('pageerror',e => errors.push(e.message));
      await tab.goto(base+'/s/livesession');
      await tab.waitForFunction(() => window.WsShellState?.().on?.ready && window.WsSceneryManager);
      await tracePhase(tab,mode,'cold',small,1);
      if (render === 'main') {
        await tab.evaluate(() => {
          const canvas = document.querySelector('#ws-scenery-portal canvas');
          window.loss = canvas.getContext('webgl2').getExtension('WEBGL_lose_context');
          window.loss.loseContext();
        });
        await tab.waitForFunction(() => WsSceneryManager.getDiagnostics().contextLost);
        await tracePhase(tab,mode,'restore',small,1);
      }
      await tracePhase(tab,mode,'promote',large,2);
      await tracePhase(tab,mode,'demote',small,1);
      if (render === 'worker') await rendererMode(tab,render,'trace control');
      else {
        const sc = await tab.evaluate(() => window.__sc);
        assert.ok(sc.contexts === 1 && sc.transfers === 0 && sc.draws > 0,'forced main trace');
        await compareFrames(tab,mode);
      }
      assert.deepEqual(errors,[]);
    } finally { await context.close(); }
  }
};
