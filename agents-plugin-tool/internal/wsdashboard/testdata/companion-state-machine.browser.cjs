// Run by TestCompanionStateMachineSandboxBrowser against a live dashboard: the
// sandbox host module, framed bridge and Worker in headless Chromium.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [base] = process.argv.slice(2);

// The built-in table, read the way the daemon's director reads it.
const builtinsSrc = fs.readFileSync('assets/dashboard-companion-builtins.js', 'utf8');
const marker = 'window.WsCompanionBuiltins = ';
assert.ok(builtinsSrc.includes(marker));
const builtinScenarios = JSON.parse(builtinsSrc.slice(builtinsSrc.indexOf(marker) + marker.length).trim().replace(/;$/, '')).scenarios;

const NEUTERED = [
  'setTimeout', 'setInterval', 'fetch', 'XMLHttpRequest', 'WebSocket', 'EventSource', 'importScripts', 'Worker',
  'SharedWorker', 'MessageChannel', 'BroadcastChannel', 'indexedDB', 'caches', 'requestAnimationFrame', 'scheduler',
  'WebTransport', 'WebSocketStream', 'postMessage',
];

// Runs in the page: each scenario gets a fresh host and disposes it.
async function scenarios({ builtinScenarios }) {
  const M = await import('/s/companion-state-machine.mjs');
  const frames = () => document.querySelectorAll('iframe[src*="state-machine-sandbox"]').length;
  // Causal fallback waits: the host diagnostic callback resolves the next
  // fallback waiter (or hands out an already-queued fallback diagnostic),
  // so scenarios never poll host state on a timer.
  const busy = ms => `const t = Date.now(); while (Date.now() - t < ${ms}) {}`;
  const event = { kind: 'lead:state_change', atMs: 1000, payload: { phase: 'replying' } };
  const ctx = { ui: { clockMs: Date.now() } };
  const out = {};
  const run = async (name, fn) => {
    const host = M.createSandboxHost();
    const diagnostics = [];
    const fallbackQueue = [];
    const fallbackWaiters = [];
    const waitForFallback = () => fallbackQueue.length
      ? Promise.resolve(fallbackQueue.shift())
      : new Promise(resolve => fallbackWaiters.push(resolve));
    host.onDiagnostic(d => {
      diagnostics.push(d.kind + ': ' + d.message + (d.hostReason ? ' [hostReason=' + d.hostReason + ']' : ''));
      if (d.kind === 'fallback') {
        if (fallbackWaiters.length) fallbackWaiters.shift()(d);
        else fallbackQueue.push(d);
      }
    });
    try {
      out[name] = { ...(await fn(host, waitForFallback)), diagnostics };
    } catch (err) {
      out[name] = { thrown: String(err && err.stack || err), diagnostics };
    } finally {
      host.dispose();
    }
  };

  await run('probe', async host => {
    const loaded = await host.load({ packId: 'probe', etag: 'e1', scriptText: 'export function onEvent() { return null; }', builtinScenarios });
    return { loaded, probe: await host.probe(), frames: frames() };
  });

  await run('hardStall', async (host, waitForFallback) => {
    const loaded = await host.load({ packId: 'stall', etag: 'e1', scriptText: `export function onEvent() { ${busy(1600)} return null; }`, builtinScenarios });
    const first = await host.onEvent(event, ctx);
    await waitForFallback();
    const state = host.state();
    const after = await host.onEvent(event, ctx);
    return { loaded, first, state, after, frames: frames() };
  });

  await run('initHang', async (host, waitForFallback) => {
    const loaded = await host.load({ packId: 'init', etag: 'e1', scriptText: `${busy(2100)}\nexport function onEvent() { return null; }`, builtinScenarios });
    await waitForFallback();
    return { loaded, state: host.state(), frames: frames() };
  });

  await run('strikes', async (host, waitForFallback) => {
    const loaded = await host.load({ packId: 'slow', etag: 'e1', scriptText: `export function onEvent() { ${busy(30)} return null; }`, builtinScenarios });
    const results = [];
    for (let i = 0; i < 5; i++) results.push(await host.onEvent(event, ctx));
    await waitForFallback();
    const state = host.state();
    const sameEtag = await host.load({ packId: 'slow', etag: 'e1', scriptText: `export function onEvent() { ${busy(30)} return null; }`, builtinScenarios });
    const newEtag = await host.load({ packId: 'slow', etag: 'e2', scriptText: 'export function onEvent() { return null; }', builtinScenarios });
    const clean = await host.onEvent(event, ctx);
    return { loaded, results, state, sameEtag, newEtag, clean };
  });

  await run('retry', async (host, waitForFallback) => {
    await host.load({ packId: 'retry', etag: 'e1', scriptText: `${busy(2100)}\nexport function onEvent() { return null; }`, builtinScenarios });
    await waitForFallback();
    const failed = host.state();
    // The same script still hangs, so Retry restarts it and it falls back again.
    const retrying = host.retry();
    const during = host.state().status;
    return { failed, during, again: await retrying };
  });

  const reference = await (await fetch('/api/companion/state-machine/reference.js')).text();
  for (const [name, scriptText] of [['reference', reference], ['builtin', '']]) {
    await run(name, async host => {
      const loaded = await host.load({ packId: name, etag: 'e1', scriptText, builtinScenarios });
      return { loaded, result: await host.onEvent(event, ctx) };
    });
  }
  out.framesLeft = frames();
  return out;
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  const errors = [];
  try {
    const context = await browser.newContext();
    await context.route(base + '/tracker/stores', route => route.fulfill({ json: { rev: 1, stores: [] } }));
    const page = await context.newPage();
    page.on('pageerror', error => errors.push('page: ' + error.message));
    page.on('console', message => {
      if (message.type() === 'error') errors.push('console: ' + message.text());
    });
    await page.goto(base + '/s/livesession');
    const out = await page.evaluate(scenarios, { builtinScenarios });
    console.log(JSON.stringify(out, null, 2));

    const { probe } = out;
    assert.equal(probe.loaded.status, 'active', 'probe pack loads');
    assert.equal(probe.probe.origin, 'null', 'the Worker runs at an opaque origin');
    for (const name of [...NEUTERED, 'localStorage', 'sessionStorage', 'document', 'window']) {
      assert.equal(probe.probe.globals[name], 'undefined', name + ' is unreachable in the Worker');
    }
    assert.equal(probe.frames, 1, 'one sandbox frame per active host');

    const { hardStall } = out;
    assert.equal(hardStall.loaded.status, 'active');
    // Ordering, not wall time: a busy page delays both timers alike, and the
    // 150ms deadline answers with a warning before the stall's fallback.
    assert.equal(hardStall.first.intent, null, 'a missed call answers without an intent');
    assert.equal(hardStall.first.fallback, false, 'the caller is released at the 150ms deadline, not the stall');
    assert.match(hardStall.first.warnings.join(' '), /150 ms/);
    assert.equal(hardStall.state.status, 'fallback', 'a >1000ms stall falls back');
    assert.match(hardStall.state.reason, /1000|stall/i);
    assert.equal(hardStall.state.hostReason, 'hard-stall', 'stall fallback carries its closed hostReason');
    assert.equal(hardStall.after.fallback, true, 'later calls defer to the built-in runner');
    assert.equal(hardStall.frames, 0, 'the stalled sandbox frame is removed');

    const { initHang } = out;
    assert.equal(initHang.state.status, 'fallback', 'a top-level hang past 1500ms falls back');
    // The 1500 ms window opens at the Worker's "booted" report, so the hang is
    // charged to the script's top level, not to frame or Worker startup.
    assert.match(initHang.state.reason, /did not initialize within 1500 ms/);
    assert.equal(initHang.state.hostReason, 'init-timeout', 'init fallback carries its closed hostReason');
    assert.equal(initHang.frames, 0);

    const { strikes } = out;
    assert.equal(strikes.loaded.status, 'active');
    assert.equal(strikes.state.status, 'fallback', 'five >15ms handlers fall back');
    assert.match(strikes.state.reason, /strike|15ms|budget/i);
    assert.equal(strikes.state.hostReason, 'self-budget', 'strike-limit fallback carries the triggering closed hostReason');
    assert.equal(strikes.sameEtag.status, 'fallback', 'the same etag stays in fallback');
    assert.equal(strikes.newEtag.status, 'active', 'a new etag resets the fallback');
    assert.equal(strikes.clean.fallback, false);

    const { retry } = out;
    assert.equal(retry.failed.status, 'fallback');
    assert.equal(retry.failed.hostReason, 'init-timeout', 'first init fallback carries its closed hostReason');
    assert.equal(retry.during, 'loading', 'Retry restarts the remembered fallback');
    assert.equal(retry.again.status, 'fallback');
    assert.equal(retry.again.hostReason, 'init-timeout', 'retried init fallback carries its closed hostReason');
    assert.equal(retry.diagnostics.filter(d => d.startsWith('fallback:')).length, 2);

    const { reference, builtin } = out;
    assert.equal(reference.loaded.status, 'active', 'the reference script loads');
    assert.equal(builtin.loaded.status, 'active');
    assert.ok(reference.result.intent, 'the reference script reacts to replying');
    assert.equal(reference.result.fallback, false);
    assert.deepEqual(reference.result.intent, builtin.result.intent, 'reference and built-in engine agree');
    assert.equal(out.framesLeft, 0, 'dispose removes every sandbox frame');

    const sandboxErrors = errors.filter(e => /state-machine|sandbox|Content Security Policy/i.test(e));
    assert.deepEqual(sandboxErrors, [], 'no sandbox page or CSP errors');
    console.log('companion state-machine sandbox browser verification passed');
    if (errors.length) console.log('unrelated page errors:\n' + errors.join('\n'));
  } catch (err) {
    if (errors.length) console.error('page errors:\n' + errors.join('\n'));
    throw err;
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err);
  process.exit(1);
});
