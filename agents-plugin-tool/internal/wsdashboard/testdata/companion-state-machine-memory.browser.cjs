// Ephemeral SM memory on the live stage: refresh survival with a synchronous
// first-update read, original custom deadline across a near-expiry reload, a
// delayed mirror that must not revive expired data, an older-daemon (404)
// host-RAM-only boot, and Rig Studio simulator isolation. Memory-route HTTP
// statuses are asserted explicitly at each step, so the generic error tracker
// skips that path; sandbox probe/CSP assertions stay with the separate
// sandbox browser test.
//
// Time is controlled, not slept: Playwright's context clock freezes Date
// at an initial fake epoch shared with the daemon route clock (the Go
// fixture wires Daemon.smMemoryNow to the same epoch before any request).
// advanceClock below moves BOTH clocks together through the loopback
// control server, so host stamps are never in the daemon's future and
// expiry is judged against the same instant on both sides. The frozen
// clock keeps native timers/rAF running (setFixedTime, no pause), so
// rendering and the mirror coalescing timer still advance in real time.
// All waits below are condition/event barriers, never fixed delays.
'use strict';
const assert = require('node:assert/strict');
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [base, packID, clockCtl, initialNowMsText] = process.argv.slice(2);
const initialNowMs = Number(initialNowMsText);
assert.ok(Number.isSafeInteger(initialNowMs) && initialNowMs > 0, 'initial fake epoch passed by the Go fixture');
assert.ok(clockCtl, 'daemon clock control URL passed by the Go fixture');
const RID = 'alpha01';
const MEMORY_SUFFIX = '/state-machine/memory';
const ABSENT = new Map([
  ['/favicon.ico', 404], ['/tracker/stores', 404], ['/api/companion/brain', 404], ['/support/choices', 404],
  ['/api/remote/sessions', 503], ['/api/locks', 503],
]);

// A guarded setter called exactly once; the script signals ctx.memory
// presence through its expression ("merong" if present, else "happy"), so
// the happy intent proves the simulator handed it no memory. It must run
// without strikes and without any memory-route traffic.
const STUDIO_SCRIPT = `let called = false;
export function update(dtMs, events, ctx) {
  const sawMemory = !!ctx.memory;
  if (!called) {
    called = true;
    ctx.setMemory?.({ schema: 1, value: { phase: "studio", n: 1 } });
  }
  return { base: { clip: "idle", loop: true, seq: 200 }, expression: sawMemory ? "merong" : "happy" };
}
`;

function isMemoryResponse(response) {
  return new URL(response.url()).pathname.endsWith(MEMORY_SUFFIX);
}
function isMemoryRequest(request) {
  return new URL(request.url()).pathname.endsWith(MEMORY_SUFFIX);
}
function memoryHeaders(request) {
  const headers = request.headers();
  return {
    savedAtMs: Number(headers['x-companion-memory-saved-at-ms']),
    expiresAtMs: Number(headers['x-companion-memory-expires-at-ms']),
  };
}

function trackErrors(page, label, errors) {
  page.on('pageerror', error => errors.push(label + ' pageerror: ' + (error && error.message ? error.message : String(error))));
  page.on('console', message => {
    const url = message.location().url || '';
    if (message.type() !== 'error') return;
    if (url) {
      try {
        const path = new URL(url).pathname;
        if (path.endsWith(MEMORY_SUFFIX)) return;
        if (ABSENT.has(path) && message.text().includes(String(ABSENT.get(path)))) return;
      } catch (_) { /* fall through */ }
    }
    errors.push(label + ' console: ' + url + ' ' + message.text());
  });
  page.on('response', response => {
    const path = new URL(response.url()).pathname;
    if (path.endsWith(MEMORY_SUFFIX)) return; // statuses asserted explicitly below
    if (response.status() >= 400 && ABSENT.get(path) !== response.status()) {
      errors.push(label + ' HTTP ' + response.status() + ' ' + path);
    }
  });
}

async function activate(page) {
  await page.evaluate(pack => document.dispatchEvent(new CustomEvent('ws-companion-config', {
    detail: { enabled: true, director: 'rules', pack, preset: '' },
  })), packID);
  await page.waitForFunction(pack => {
    const state = window.WsCompanion?.debugStage?.();
    return state?.pack === pack && state.renderer === 'vrm' && state.vrm?.loaded && state.vrm.framesRendered >= 2;
  }, packID).catch(async error => {
    throw new Error('stage did not load pack: ' + JSON.stringify(await page.evaluate(() => window.WsCompanion?.debugStage?.() ?? null)) + ': ' + error.message);
  });
}

async function ensureActive(page) {
  await page.waitForFunction(() => ['active', 'fallback'].includes(document.querySelector('.ws-companion')?.dataset.stateMachine));
  const status = await page.evaluate(() => window.WsCompanion.stateMachine.status());
  assert.equal(status.status, 'active', 'script must stay active: ' + JSON.stringify(status));
}

async function openStage(page) {
  await page.goto(base + '/s/' + RID);
  await page.frameLocator('.sframe.on').locator('#grid').waitFor();
  await activate(page);
  await ensureActive(page);
}

async function reloadStage(page) {
  await page.reload();
  await page.frameLocator('.sframe.on').locator('#grid').waitFor();
  await activate(page);
  await ensureActive(page);
}

async function waitFace(page, expression) {
  await page.waitForFunction(want => window.WsCompanion.debugStage().vrm.expression === want, expression)
    .catch(async error => {
      const state = await page.evaluate(() => {
        const d = window.WsCompanion?.debugStage?.();
        return d ? { pack: d.pack, expression: d.vrm?.expression, status: document.querySelector('.ws-companion')?.dataset.stateMachine } : null;
      }).catch(() => null);
      throw new Error('face ' + expression + ' not reached (state ' + JSON.stringify(state) + '): ' + error.message);
    });
}

// Causal tick barrier: rendering keeps advancing only while the ticker runs,
// so N further frames at the wanted expression prove later ticks observed it.
async function waitTicksAt(page, expression, frames = 3) {
  const before = await page.evaluate(() => window.WsCompanion.debugStage().vrm.framesRendered);
  await page.waitForFunction(({ want, n, frames }) => {
    const d = window.WsCompanion.debugStage().vrm;
    return d.expression === want && d.framesRendered >= n + frames;
  }, { want: expression, n: before, frames }).catch(async error => {
    throw new Error('ticks at ' + expression + ' did not advance: ' + error.message);
  });
}

async function daemonMemory(page) {
  return page.evaluate(async id => {
    const response = await fetch('/api/companion/packs/' + encodeURIComponent(id) + '/state-machine/memory', { credentials: 'same-origin' });
    return {
      status: response.status,
      expiresAtMs: response.headers.get('x-companion-memory-expires-at-ms'),
      body: response.status === 200 ? await response.json() : null,
    };
  }, packID);
}

// Seed a KNOWN-VALID daemon snapshot at the current aligned fake instant:
// after the delayed-mirror rejection the slot is expired (204), and the
// 404-phase and Studio checks below need a live slot to prove they do not
// clobber. Stamps come from the page's frozen Date.now, so saved <=
// daemonNow < expires holds exactly as for a host-written mirror.
async function seedDaemonMemory(page) {
  return page.evaluate(async id => {
    const savedAtMs = Date.now();
    const response = await fetch('/api/companion/packs/' + encodeURIComponent(id) + '/state-machine/memory', {
      method: 'POST', credentials: 'same-origin',
      headers: {
        'Content-Type': 'application/json',
        'X-Companion-Memory-Saved-At-Ms': String(savedAtMs),
        'X-Companion-Memory-Expires-At-Ms': String(savedAtMs + 600000),
      },
      body: JSON.stringify({ schema: 1, value: { phase: 'seeded', n: 3 }, ttlMs: 600000 }),
    });
    return {
      status: response.status,
      expiresAtMs: response.headers.get('x-companion-memory-expires-at-ms'),
      body: response.status === 200 ? await response.json() : null,
      savedAtMs,
    };
  }, packID);
}

const simData = (page, key) => page.evaluate(k => document.getElementById('studioSim')?.dataset[k] ?? '', key);
async function waitSim(page, key, want) {
  await page.waitForFunction(([k, w]) => document.getElementById('studioSim')?.dataset[k] === w, [key, want])
    .catch(async error => {
      const log = await page.locator('#studioSimLog li').allTextContents().catch(() => []);
      throw new Error('simulator ' + key + '=' + JSON.stringify(await simData(page, key)) + ' want ' + want + '; log: ' + log.join(' | ') + ': ' + error.message);
    });
}

(async () => {
  const browser = await chromium.launch({
    headless: true,
    args: ['--use-gl=angle', '--use-angle=swiftshader', '--enable-unsafe-swiftshader', '--ignore-gpu-blocklist'],
  });
  const errors = [];
  try {
    const context = await browser.newContext({ viewport: { width: 1680, height: 960 }, colorScheme: 'dark' });
    await context.addInitScript(() => {
      if (self !== top) return;
      const workers = navigator.serviceWorker;
      if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error('No service workers in fixture'); };
    });
    // Controlled clocks, aligned: Playwright's context clock freezes Date
    // at the shared fake epoch in every frame (reloads included) without
    // pausing timers or rAF, and advanceClock moves the daemon route clock
    // (via the Go loopback control) by the same delta before re-freezing
    // the page clock, asserting both sides report the identical instant.
    // No localStorage: the context clock is the one shared source.
    await context.clock.setFixedTime(new Date(initialNowMs));
    let fakeNow = initialNowMs;
    const advanceClock = async ms => {
      const response = await fetch(clockCtl + '/advance?addMs=' + ms, { method: 'POST' });
      assert.equal(response.status, 200, 'daemon clock advance');
      fakeNow += ms;
      assert.equal((await response.json()).nowMs, fakeNow, 'daemon and browser clocks agree after advance');
      await context.clock.setFixedTime(new Date(fakeNow));
    };

    const page = await context.newPage();
    applyDefaultTimeouts(page);
    trackErrors(page, 'Stage', errors);

    // One route gate for the memory path: pass-through, a causal hold on the
    // delayed generation's POST, and a simulated older daemon (404).
    let memoryMode = 'pass';
    let gateResolve;
    const gate = new Promise(resolve => { gateResolve = resolve; });
    await page.route('**' + MEMORY_SUFFIX, async route => {
      const request = route.request();
      if (memoryMode === 'offline') {
        await route.fulfill({ status: 404, contentType: 'application/json', body: '{"error":"not found"}' });
        return;
      }
      if (memoryMode === 'hold' && request.method() === 'POST') {
        let body = null;
        try { body = request.postDataJSON(); } catch (_) { /* not JSON */ }
        if (body && body.value && body.value.phase === 'delayed') {
          await gate;
        }
      }
      await route.continue();
    });

    const firstMirror = page.waitForResponse(r => isMemoryResponse(r) && r.request().method() === 'POST');
    await openStage(page);

    // Cold start: tick 1 sees no memory and writes it, tick 2 reads host RAM.
    await waitFace(page, 'annoyed');
    await waitFace(page, 'happy');
    const mirrorResponse = await firstMirror;
    assert.equal(mirrorResponse.status(), 200, 'first mirror accepted by the daemon');
    const mirrorRequest = mirrorResponse.request();
    const firstStamps = memoryHeaders(mirrorRequest);
    assert.equal(firstStamps.expiresAtMs - firstStamps.savedAtMs, 600000, 'custom TTL carried in the mirror headers');
    assert.equal(firstStamps.savedAtMs, initialNowMs, 'host stamp is the shared fake epoch, never ahead of the daemon clock');
    assert.deepEqual(mirrorRequest.postDataJSON(), { schema: 1, value: { phase: 'custom', n: 1 }, ttlMs: 600000 });
    console.log('host RAM read-back and daemon mirror with original custom deadline verified');

    // Near expiry (10s of fake time left): a full reload must seed the host
    // from the daemon before the conductor loads, so tick 1 already sees it.
    await advanceClock(590000);
    await reloadStage(page);
    await waitFace(page, 'startled');
    await waitFace(page, 'happy');
    console.log('refresh just before expiry: first update received the snapshot synchronously');

    // Past the ORIGINAL deadline the snapshot must be gone: bootstrap did not
    // restart the TTL at reload. The tick that observes expiry writes the
    // short-lived delayed generation instead. Register the Playwright event
    // waits BEFORE that write: they carry the page default timeout, so a
    // missing mirror fails observably instead of hanging on a bare promise.
    memoryMode = 'hold';
    const isDelayedPost = request => {
      if (!isMemoryRequest(request) || request.method() !== 'POST') return false;
      try { return request.postDataJSON()?.value?.phase === 'delayed'; } catch (_) { return false; }
    };
    const delayedRequestWait = page.waitForRequest(isDelayedPost);
    const delayedResponseWait = page.waitForResponse(r => isDelayedPost(r.request()));
    await advanceClock(11000);
    await waitFace(page, 'cry');
    const delayedRequest = await delayedRequestWait;
    await waitFace(page, 'wink');
    const delayedStamps = memoryHeaders(delayedRequest);
    assert.deepEqual(delayedRequest.postDataJSON(), { schema: 1, value: { phase: 'delayed', n: 2 }, ttlMs: 20000 });
    assert.equal(delayedStamps.expiresAtMs - delayedStamps.savedAtMs, 20000, 'delayed write keeps its original stamps');
    assert.equal(delayedStamps.savedAtMs, fakeNow, 'delayed write stamped at the aligned instant it was written');
    // Let the delayed generation expire on BOTH aligned clocks while its
    // POST is still held in flight, then release it. At release the
    // evidence is explicit: saved <= expires <= daemonNow (= fakeNow), so
    // the 400 below can only be the expiry rejection — the stamp is not in
    // the daemon's future, and the original custom snapshot is expired
    // too. A single focused tick is the causal barrier while held; the
    // multi-tick barrier runs only after the rejection lands.
    await advanceClock(21000);
    assert.ok(delayedStamps.savedAtMs <= delayedStamps.expiresAtMs && delayedStamps.expiresAtMs <= fakeNow,
      'at release saved <= expires <= daemonNow: saved=' + delayedStamps.savedAtMs + ' expires=' + delayedStamps.expiresAtMs + ' daemonNow=' + fakeNow);
    await waitFace(page, 'focused');
    gateResolve();
    memoryMode = 'pass';
    const rejected = await delayedResponseWait;
    assert.equal(rejected.status(), 400, 'daemon rejects the delayed mirror past its deadline');
    await waitTicksAt(page, 'focused');
    const afterReject = await daemonMemory(page);
    assert.equal(afterReject.status, 204, 'known empty: original custom snapshot expired at the aligned daemon clock and the delayed write was rejected');
    assert.equal(afterReject.body, null);
    assert.equal(afterReject.expiresAtMs, null);
    console.log('original deadline held across refresh; delayed mirror rejected on expiry without revival (saved=' + delayedStamps.savedAtMs + ' expires=' + delayedStamps.expiresAtMs + ' daemonNow=' + fakeNow + ')');
    const seeded = await seedDaemonMemory(page);
    assert.equal(seeded.status, 200, 'daemon re-seeded with valid aligned data');
    assert.deepEqual(seeded.body.value, { phase: 'seeded', n: 3 });
    assert.equal(seeded.body.savedAtMs, seeded.savedAtMs);
    assert.equal(Number(seeded.expiresAtMs), seeded.savedAtMs + 600000);

    // Older daemon: every memory request answers 404. Bootstrap treats it as
    // empty and the page runs host-RAM-only; the failed mirror is swallowed.
    memoryMode = 'offline';
    const offlineBootstrap = page.waitForResponse(r => isMemoryResponse(r) && r.request().method() === 'GET');
    const offlineMirror = page.waitForResponse(r => isMemoryResponse(r) && r.request().method() === 'POST');
    await reloadStage(page);
    assert.equal((await offlineBootstrap).status(), 404, 'bootstrap GET answered by the simulated older daemon');
    await waitFace(page, 'annoyed');
    await waitFace(page, 'happy');
    assert.equal((await offlineMirror).status(), 404, 'mirror attempted against the 404 daemon');
    await waitTicksAt(page, 'happy');
    memoryMode = 'pass';
    const daemonBefore = await daemonMemory(page);
    assert.equal(daemonBefore.status, 200);
    assert.deepEqual(daemonBefore.body, seeded.body, '404 boot and host-RAM-only write never reached/clobbered the daemon slot');
    assert.equal(Number(daemonBefore.expiresAtMs), seeded.savedAtMs + 600000);
    console.log('404 older-daemon boot: empty bootstrap, host-RAM-only operation verified');

    // Studio isolation: a guarded-setter script runs in the actual simulator
    // against the same pack, with no memory-route traffic from the Studio
    // page, no ctx.memory, no strike/fallback log entries, and the daemon
    // slot byte-identical afterwards.
    await page.evaluate(async ({ id, script }) => {
      const catalog = await (await fetch('/api/companion/packs')).json();
      const pack = catalog.packs.find(p => p.id === id);
      const response = await fetch('/api/companion/packs/' + id + '/state-machine', {
        method: 'PUT', headers: { 'Content-Type': 'text/javascript', 'If-Match': '"' + pack.rev + '"' }, body: script,
      });
      if (!response.ok) throw new Error('studio script save ' + response.status + ': ' + await response.text());
    }, { id: packID, script: STUDIO_SCRIPT });

    const studio = await context.newPage();
    applyDefaultTimeouts(studio);
    trackErrors(studio, 'Studio', errors);
    const studioMemoryRequests = [];
    studio.on('request', request => { if (isMemoryRequest(request)) studioMemoryRequests.push(request.method() + ' ' + new URL(request.url()).pathname); });
    await studio.bringToFront();
    await studio.goto(base + '/companion/studio?pack=' + packID);
    await studio.waitForFunction(id => {
      const state = window.WsRigStudio?.getState();
      return state?.packId === id && window.WsRigStudio.getStageDebug()?.ready && window.WsRigStudio.getStageDebug().renderCount >= 3;
    }, packID);
    await studio.locator('[data-drawer-tab="sm"]').click();
    await waitSim(studio, 'script', 'yes');
    await waitSim(studio, 'contract', 'update');
    await waitSim(studio, 'status', 'active');
    // The happy intent is the script's own signal that ctx.memory was
    // absent (it returns "merong" instead when memory is present).
    await studio.waitForFunction(() => (document.getElementById('studioSimIntent')?.textContent || '').includes('"expression": "happy"'));
    // The ctx assertion reads the CTX pre — the .rsa-sim-pre inside the ctx
    // details panel — not the first .rsa-sim-pre in the DOM, which is the
    // intent pre (#studioSimIntent). Parse it and require a nonempty
    // object with no memory key, so the check cannot pass on intent text.
    await studio.waitForFunction(() => {
      const el = document.querySelector('details.rsa-sim-details .rsa-sim-pre');
      if (!el) return false;
      try {
        const ctx = JSON.parse(el.textContent || '');
        return !!ctx && typeof ctx === 'object' && !Array.isArray(ctx) && Object.keys(ctx).length > 0;
      } catch (_) { return false; }
    });
    const simCtx = await studio.evaluate(() => JSON.parse(document.querySelector('details.rsa-sim-details .rsa-sim-pre')?.textContent || 'null'));
    assert.ok(simCtx && typeof simCtx === 'object' && Object.keys(simCtx).length > 0, 'simulator ctx JSON is a nonempty object: ' + JSON.stringify(simCtx));
    assert.equal(Object.hasOwn(simCtx, 'memory'), false, 'simulator ctx carries no memory key: ' + JSON.stringify(simCtx));
    assert.ok('lead' in simCtx, 'parsed ctx is the simulator context (lead field present)');
    const rendersBefore = await studio.evaluate(() => window.WsRigStudio.getStageDebug().renderCount);
    await studio.waitForFunction(n => window.WsRigStudio.getStageDebug().renderCount >= n + 3, rendersBefore);
    assert.equal(await simData(studio, 'status'), 'active', 'guarded setter produced no strike or fallback');
    const logKinds = await studio.evaluate(() => [...document.querySelectorAll('#studioSimLog li')].map(li => li.dataset.kind));
    assert.deepEqual(logKinds.filter(kind => ['fallback', 'error', 'warning'].includes(kind)), [], 'no fallback/strike warnings in the simulator log: ' + JSON.stringify(logKinds));
    assert.deepEqual(studioMemoryRequests, [], 'Studio issued no memory-route requests');
    const daemonAfter = await daemonMemory(page);
    assert.deepEqual(daemonAfter, daemonBefore, 'daemon slot unchanged by the Studio simulation');
    console.log('Studio simulator isolation verified (no network, no strikes, daemon unchanged)');

    assert.deepEqual(errors, [], 'unexpected page errors');
    console.log('companion SM ephemeral memory browser verification passed');
  } finally {
    await browser.close().catch(() => {});
  }
})().catch(error => {
  console.error(error && error.stack ? error.stack : String(error));
  process.exitCode = 1;
});
