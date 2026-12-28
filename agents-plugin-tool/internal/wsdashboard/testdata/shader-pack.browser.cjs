// Real routes, slot hosts and WebGL2. Clock poses, the idle signal and frame
// costs are synthetic; the feed, compiler, sim, Settings and recovery run live.
const assert = require('node:assert/strict');
const fs = require('node:fs/promises');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, official, gallery, midwater, moraine] = process.argv.slice(2);
const stageCanvas = '.rail-companion-window canvas:not(.rail-window-fallback)';
let invalidPathStep = false;

// render === 'main' sets the test-only override that keeps gallery Scenery on
// the main thread for GL introspection; production mounts transfer the canvas.
function instrument(render) {
  if (render === 'main') window.__wsSceneryRenderMode = 'main';
  const qa = window.packQA = { gl: new Map(), errors: [], draws: 0, windows: [], config: false, samples: [], transfers: 0, gpuTiming: { issued: 0, samples: 0, maxMs: 0, first: [] } };
  const transfer = HTMLCanvasElement.prototype.transferControlToOffscreen;
  if (transfer) HTMLCanvasElement.prototype.transferControlToOffscreen = function (...args) {
    if (this.classList.contains('gl-scenery-canvas')) qa.transfers++;
    return transfer.apply(this, args);
  };
  if (self === top) {
    // Keep the avatar hidden while exercising the independently mounted scenery.
    localStorage.setItem('ws.companion.characterHidden', '1');
    const workers = navigator.serviceWorker;
    if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error('No service workers in fixture'); };
    document.addEventListener('ws-companion-config', () => { qa.config = true; }, { once: true });
    const C = window.WsCompanion = {};
    let stageWindow;
    Object.defineProperty(C, 'stageWindow', { configurable: true, get: () => stageWindow,
      set(fn) { stageWindow = (...args) => {
        // Stand in for the avatar idle signal: a hidden avatar never produces
        // it because its animation loop is paused. All fixture sessions are idle.
        args[2] = () => true;
        const h = fn(...args); qa.windows.push(h); return h;
      }; } });
  }
  const proto = WebGL2RenderingContext.prototype, get = HTMLCanvasElement.prototype.getContext;
  HTMLCanvasElement.prototype.getContext = function (type, ...args) {
    const gl = get.call(this, type, ...args);
    if (gl && type === 'webgl2' && !qa.gl.has(gl)) qa.gl.set(gl, { canvas: this, uniforms: {}, draws: 0 });
    return gl;
  };
  // SwiftShader wall-clock cost depends on the machine and its cold compiler.
  // Real-time measurement is opt-in per ai-docs/manuals/testing.md; this fixture
  // tests correctness without incidental three-frame >200 ms streaks.
  // Keep real query readiness and draws, but make elapsed cost deterministic.
  // The canvas frame-cost hook still adds 250 ms in recovery(), so the actual
  // production watchdog must quarantine and recover through the reload banner.
  const elapsedQueries = new WeakSet(), beginQuery = proto.beginQuery, queryParameter = proto.getQueryParameter;
  proto.beginQuery = function (target, query) {
    if (target === 0x88BF) { elapsedQueries.add(query); qa.gpuTiming.issued++; } // TIME_ELAPSED_EXT
    return beginQuery.call(this, target, query);
  };
  proto.getQueryParameter = function (query, parameter) {
    const value = queryParameter.call(this, query, parameter);
    if (parameter !== this.QUERY_RESULT || !elapsedQueries.has(query)) return value;
    const ms = Number(value) / 1e6, timing = qa.gpuTiming;
    timing.samples++; timing.maxMs = Math.max(timing.maxMs, ms);
    if (timing.first.length < 8) timing.first.push(ms);
    return 1e6; // One healthy millisecond, in the API's nanoseconds.
  };
  const locations = new WeakMap(), location = proto.getUniformLocation;
  proto.getUniformLocation = function (program, name) {
    const loc = location.call(this, program, name);
    if (loc) locations.set(loc, name);
    return loc;
  };
  for (const method of ['uniform1f', 'uniform4f', 'uniform4fv']) {
    const original = proto[method];
    proto[method] = function (loc, ...args) {
      const entry = qa.gl.get(this), name = loc && locations.get(loc);
      if (entry && ['uScroll', 'uAltitude', 'uBreach', 'uBreachT', 'uWater'].includes(name)) {
        entry.uniforms[name] = method === 'uniform4fv' ? Array.from(args[0]) : method === 'uniform1f' ? args[0] : args;
      }
      return original.call(this, loc, ...args);
    };
  }
  for (const method of ['drawArrays', 'drawElements', 'drawArraysInstanced', 'drawElementsInstanced']) {
    const original = proto[method];
    proto[method] = function (...args) {
      const result = original.apply(this, args), entry = qa.gl.get(this);
      if (entry) {
        qa.draws++; entry.draws++;
        const error = this.getError();
        if (error !== this.NO_ERROR && !(error === this.CONTEXT_LOST_WEBGL && this.isContextLost())) qa.errors.push({ method, error });
        const stats = entry.canvas.__wsCompanionStageStats;
        if (stats) {
          qa.samples.push({ at: performance.now(), fps: stats.fpsMode, sim: stats.shaderPack?.simPasses,
            uploads: stats.shaderPack?.waterUploads, water: entry.uniforms.uWater?.[1] });
          if (qa.samples.length > 1024) qa.samples.shift();
        }
      }
      return result;
    };
  }
}

async function until(page, predicate, arg, label) {
  try { return await page.waitForFunction(predicate, arg, { timeout: 30000 }); }
  catch (error) {
    const diagnostic = await page.evaluate(() => ({ config: packQA.config,
      state: packQA.windows.at(-1)?.debugState(),
      canvases: [...document.querySelectorAll('canvas')].map(c => c.__wsCompanionStageStats ?? c.__wsSceneryStats).filter(Boolean),
      gl: [...packQA.gl.values()].map(e => ({ uniforms: e.uniforms, draws: e.draws })), errors: packQA.errors }));
    throw new Error(label + ': ' + JSON.stringify(diagnostic), { cause: error });
  }
}
const stats = page => page.locator(stageCanvas).evaluate(c => c.__wsCompanionStageStats);
const uniforms = page => page.locator(stageCanvas).evaluate(c => [...packQA.gl.values()].find(e => e.canvas === c)?.uniforms);
async function select(page, scene = 'midwater', mode = 'scene-front') {
  await page.evaluate(({ scene, mode }) => document.dispatchEvent(new CustomEvent('ws-companion-config', {
    detail: { level: 'avatar', director: 'rules', pack: 'stage-fixture', stageScene: scene, windowMode: mode },
  })), { scene, mode });
  await until(page, ({ scene, mode }) => {
    const state = packQA.windows.at(-1)?.debugState();
    return document.getElementById('rail').dataset.companionWindowMode === mode && state?.scene === scene;
  }, { scene, mode }, 'selected scene and placement');
  await scroll(page, 0);
}
async function waitPack(page, id = 'midwater', layer = 'official') {
  await until(page, ({ id, layer }) => {
    const c = document.querySelector('.rail-companion-window canvas:not(.rail-window-fallback)'), s = c?.__wsCompanionStageStats;
    return s?.pack?.id === id && s.pack.layer === layer && s.shaderPack?.frames > 0 && !s.shaderPack.pending;
  }, { id, layer }, 'committed ' + layer + ' ' + id);
}
async function pose(page, value) {
  const before = (await stats(page)).frames;
  await page.locator(stageCanvas).evaluate((c, value) => c.__wsShaderPackPose(value), value);
  await until(page, before => document.querySelector('.rail-companion-window canvas:not(.rail-window-fallback)')?.__wsCompanionStageStats?.frames > before,
    before, 'pose rendered');
}
async function scroll(page, screens) {
  await page.evaluate(screens => {
    const list = document.getElementById('rlist'), bay = document.querySelector('.rail-companion-window');
    const rect = bay.getBoundingClientRect(), fixed = document.getElementById('rail').dataset.companionWindowMode !== 'bottom';
    const frameHeight = fixed && rect.width / rect.height < 1.25 ? rect.width / 1.25 : rect.height;
    list.scrollTop = list.scrollHeight - list.clientHeight - screens * frameHeight;
    list.dispatchEvent(new Event('scroll'));
  }, screens);
}
async function chatLength(page, screens) {
  return page.evaluate(screens => {
    const list = document.getElementById('rlist');
    for (const child of list.children) if (!child.matches('.rail-companion-window, .rail-companion-overlay')) child.style.display = 'none';
    let spacer = list.querySelector('[data-pack-chat]');
    if (!spacer) { spacer = document.createElement('div'); spacer.dataset.packChat = ''; list.prepend(spacer); }
    spacer.style.display = 'block'; spacer.style.flex = '0 0 auto'; spacer.style.height = ((screens + 1) * list.clientHeight) + 'px';
    spacer.style.height = (spacer.getBoundingClientRect().height + screens * list.clientHeight - (list.scrollHeight - list.clientHeight)) + 'px';
    list.scrollTop = list.scrollHeight;
    list.dispatchEvent(new Event('scroll'));
    return (list.scrollHeight - list.clientHeight) / list.clientHeight;
  }, screens);
}
async function api(page, method, route, body) {
  return page.evaluate(async ({ method, route, body }) => {
    const r = await fetch(route, { method, headers: { 'Content-Type': 'application/json' },
      ...(body ? { body: JSON.stringify(body) } : {}) });
    const data = await r.json();
    return { status: r.status, data };
  }, { method, route, body });
}
async function register(page, folder) {
  const r = await api(page, 'POST', '/api/scenery/packs/dev', { path: folder });
  assert.equal(r.status, 200, JSON.stringify(r));
  await page.evaluate(() => WsShaderPackFeed.refresh());
}
async function remove(page, folder) {
  const r = await api(page, 'DELETE', '/api/scenery/packs/dev', { path: folder });
  assert.equal(r.status, 200, JSON.stringify(r));
  await page.evaluate(() => WsShaderPackFeed.refresh());
}

async function scrollAndCadence(page) {
  for (const mode of ['bottom', 'scene-front']) {
    await select(page, 'midwater', mode); await waitPack(page);
    for (const length of [1, 50]) {
      const range = await chatLength(page, length);
      assert.ok(Math.abs(range - length) < .02, 'fixture scroll range in screens: ' + range);
      await pose(page, null); await scroll(page, 0);
      await until(page, () => [...packQA.gl.values()].some(e => e.canvas.__wsCompanionStageStats && e.uniforms.uAltitude < -1), null, 'underwater bottom');
      await scroll(page, .28);
      await until(page, () => [...packQA.gl.values()].some(e => e.canvas.__wsCompanionStageStats && e.uniforms.uAltitude > .3 && e.uniforms.uBreach?.[1] > 0), null, 'scroll emergence');
      const emerge = await uniforms(page), active = await stats(page);
      assert.ok(Math.abs(emerge.uAltitude - .5) < .03, 'camera knots at 0.28 screens: ' + JSON.stringify(emerge));
      assert.equal(active.fpsMode, 30, 'breach/wet glass uses active cadence');
      await scroll(page, 0);
      await until(page, () => [...packQA.gl.values()].some(e => e.canvas.__wsCompanionStageStats && e.uniforms.uAltitude < -1 && e.uniforms.uBreach?.[2] > 0), null, 'scroll plunge');
      console.log('ok scroll breach and plunge: ' + mode + ', ' + length + ' screens');
    }
  }
  await pose(page, { elevation: .6, emergeAge: .4, time: 42 });
  assert.equal((await stats(page)).fpsMode, 30);
  assert.equal((await uniforms(page)).uWater[1], 1, 'wet lens rendered');
  await pose(page, { elevation: 0, time: 42 });
  await until(page, () => {
    const s = document.querySelector('.rail-companion-window canvas:not(.rail-window-fallback)')?.__wsCompanionStageStats;
    return s?.idle && s.fpsMode === 6 && s.shaderPack.simPasses === 0 && s.shaderPack.waterUploads === 0;
  }, null, 'idle dry glass at 6 FPS with no sim or uploads');
  const dry = await stats(page), target = dry.frames + 5;
  await until(page, target => document.querySelector('.rail-companion-window canvas:not(.rail-window-fallback)')?.__wsCompanionStageStats?.frames >= target,
    target, 'five dry frames');
  const end = await stats(page);
  assert.equal(end.shaderPack.simPasses, 0); assert.equal(end.shaderPack.waterUploads, 0); assert.equal(end.fpsMode, 6);
  console.log('ok wet/breach 30 FPS; idle dry 6 FPS; zero dry sim passes/water uploads');
}

async function liveReload(page) {
  await register(page, official); await waitPack(page, 'midwater', 'dev');
  await scroll(page, .28);
  await pose(page, { elevation: .6, emergeAge: .4, time: 42 });
  const before = await stats(page), values = await uniforms(page);
  const topBefore = await page.locator('#rlist').evaluate(el => el.scrollTop);
  const file = path.join(official, 'lens.frag.glsl'), original = await fs.readFile(file, 'utf8');
  await fs.writeFile(file, original + '\n// live edit\n');
  // No explicit reload/refresh: the registered Dev watcher and WebSocket carry the edit.
  await until(page, rev => {
    const s = document.querySelector('.rail-companion-window canvas:not(.rail-window-fallback)')?.__wsCompanionStageStats;
    return s?.pack?.rev !== rev && s?.pack?.layer === 'dev' && !s.shaderPack.pending && s.shaderPack.frames > 0;
  }, before.pack.rev, 'watcher commits GLSL revision');
  const valid = await stats(page), after = await uniforms(page);
  assert.equal(await page.locator('#rlist').evaluate(el => el.scrollTop), topBefore);
  assert.equal(after.uAltitude, values.uAltitude); assert.deepEqual(after.uBreach, values.uBreach);
  assert.deepEqual(after.uBreachT, values.uBreachT); assert.deepEqual(after.uWater, values.uWater);
  assert.ok(valid.frames > before.frames);
  const line = original.split('\n').length + 1;
  await fs.writeFile(file, original + '\nTHIS_IS_A_BROKEN_GLSL_EDIT\n');
  const overlay = page.locator('.rail-companion-overlay .ws-sp-error');
  await overlay.waitFor({ state: 'visible', timeout: 30000 });
  assert.ok((await overlay.textContent()).includes('lens.frag.glsl:' + line), await overlay.textContent());
  assert.ok((await overlay.locator('[data-error-line]').textContent()).includes('THIS_IS_A_BROKEN_GLSL_EDIT'));
  const broken = await stats(page); assert.equal(broken.pack.rev, valid.pack.rev);
  const target = broken.frames + 2;
  await until(page, target => document.querySelector('.rail-companion-window canvas:not(.rail-window-fallback)')?.__wsCompanionStageStats?.frames >= target,
    target, 'last valid revision continues drawing');
  assert.equal((await stats(page)).pack.rev, valid.pack.rev);
  await fs.writeFile(file, original);
  await overlay.waitFor({ state: 'hidden', timeout: 30000 });
  console.log('ok Dev GLSL reload preserves scroll/breach/water; broken GLSL keeps last revision with exact file and line');
}

async function recovery(page) {
  const canvas = page.locator(stageCanvas), rev = (await stats(page)).pack.rev;
  await canvas.evaluate(c => {
    c.__lostEvent = false; c.__restoredEvent = false;
    c.addEventListener('webglcontextlost', () => { c.__lostEvent = true; }, { once: true });
    c.addEventListener('webglcontextrestored', () => { c.__restoredEvent = true; }, { once: true });
    c.__loseExtension = c.getContext('webgl2').getExtension('WEBGL_lose_context');
    c.__loseExtension.loseContext();
  });
  await until(page, () => document.querySelector('.rail-companion-window canvas:not(.rail-window-fallback)')?.__lostEvent, null, 'real WebGL context lost');
  await canvas.evaluate(c => c.__loseExtension.restoreContext());
  await until(page, () => document.querySelector('.rail-companion-window canvas:not(.rail-window-fallback)')?.__restoredEvent, null, 'real WebGL context restored');
  await waitPack(page, 'midwater', 'dev');
  assert.equal((await stats(page)).pack.rev, rev); assert.equal((await stats(page)).shaderPack.quarantined, false);
  await canvas.evaluate(c => c.__wsShaderPackFrameCost(250));
  await until(page, () => document.querySelector('.rail-companion-window canvas:not(.rail-window-fallback)')?.__wsCompanionStageStats?.shaderPack?.quarantined,
    null, 'injected slow frames quarantine');
  assert.equal((await stats(page)).fpsMode, 0);
  const banner = page.locator('.rail-companion-overlay .ws-sp-banner');
  await banner.waitFor({ state: 'visible' });
  await canvas.evaluate(c => c.__wsShaderPackFrameCost(0));
  await banner.locator('.ws-sp-banner-reload').click();
  await until(page, () => {
    const s = document.querySelector('.rail-companion-window canvas:not(.rail-window-fallback)')?.__wsCompanionStageStats;
    return s?.pack?.layer === 'dev' && !s.shaderPack.quarantined && s.fpsMode > 0;
  }, null, 'reload banner recovers pack');
  await banner.waitFor({ state: 'hidden' });
  console.log('ok real context lose/restore; watchdog quarantine and reload-banner click recovery');
  await remove(page, official); await waitPack(page);
}

async function openScenerySettings(page) {
  await page.locator('.ws-companion-gear:not(.ws-companion-remote)').click();
  const settings = page.frameLocator('#workflow-settings[open] #workflow-settings-card > iframe');
  await settings.locator('[data-settings-section="scenery"]').click();
  return settings;
}
async function closeSettings(page, settings) {
  await settings.locator('[data-settings-close]').click();
  await page.locator('#workflow-settings').waitFor({ state: 'hidden' });
}

async function settingsShadow(page, scene, folder) {
  await select(page, scene); if (scene === 'midwater') await waitPack(page);
  else await until(page, () => packQA.windows.at(-1)?.debugState()?.backend === '3d', null, 'Moraine uses 3D before override');
  // Settings pauses stage drawing. Confirm each write in the list before
  // closing the dialog and waiting for the resumed renderer.
  const settings = await openScenerySettings(page);
  const card = settings.locator('#settings-shader-dev-card');
  const row = card.locator('.shader-dev-folder').filter({ hasText: folder });
  await card.locator('.shader-dev-path-input').fill(folder);
  await card.locator('.shader-dev-add-button').click();
  await row.waitFor({ state: 'visible' });
  await closeSettings(page, settings);
  await waitPack(page, scene, 'dev');
  assert.equal(await page.evaluate(() => packQA.windows.at(-1).debugState().backend), 'legacy');
  assert.equal(await page.evaluate(() => window.__packDocument), 'same-document');
  const reopened = await openScenerySettings(page);
  const saved = reopened.locator('#settings-shader-dev-card .shader-dev-folder').filter({ hasText: folder });
  await saved.locator('.shader-dev-remove').click();
  await saved.waitFor({ state: 'detached' });
  await closeSettings(page, reopened);
  if (scene === 'midwater') await waitPack(page);
  else await until(page, () => packQA.windows.at(-1)?.debugState()?.backend === '3d' && !packQA.windows.at(-1)?.debugState()?.pack,
    null, 'Moraine removal restores 3D backend');
  assert.equal(await page.evaluate(() => window.__packDocument), 'same-document');
  console.log('ok Settings Dev folder shadows ' + scene + ' and removal restores backend without navigation');
}

async function invalidSettingsPath(page) {
  const sf = await openScenerySettings(page);
  const card = sf.locator('#settings-shader-dev-card');
  const response = page.waitForResponse(r => r.url().endsWith('/api/scenery/packs/dev') && r.request().method() === 'POST');
  await card.locator('.shader-dev-path-input').fill(path.join(midwater, 'missing-folder'));
  invalidPathStep = true;
  await card.locator('.shader-dev-add-button').click();
  const r = await response, body = await r.json();
  assert.equal(r.status(), 400);
  await card.locator('.shader-dev-failure').waitFor({ state: 'visible' });
  assert.ok((await card.locator('.shader-dev-failure').textContent()).includes(body.error));
  invalidPathStep = false;
  await closeSettings(page, sf);
  console.log('ok invalid Settings path displays the real route error inline');
}

async function galleryPack(page, render) {
  await register(page, gallery);
  const frame = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
  await frame.locator('#bgal .gal-dot.empty').click();
  const toggle = frame.locator('#bgal .gal-plus .gl-scenery-toggle');
  await toggle.click();
  await until(page, () => document.querySelector('#ws-scenery-portal canvas')?.__wsSceneryStats?.pack?.id === 'pasture',
    null, 'gallery-only pack mounted');
  const canvas = page.locator('#ws-scenery-portal canvas');
  if (render === 'main') {
    const result = await canvas.evaluate(c => {
      const gl = c.getContext('webgl2'), entry = packQA.gl.get(gl);
      return { stats: c.__wsSceneryStats, draws: entry.draws, error: gl.getError(), transfers: packQA.transfers,
        hook: Object.getOwnPropertyDescriptor(c, '__wsShaderPackFrameCost').enumerable };
    });
    assert.equal(result.stats.pack.layer, 'dev'); assert.ok(result.draws > 0); assert.equal(result.hook, false);
    assert.equal(result.error, 0); assert.equal(result.transfers, 0, 'forced main thread keeps the gallery canvas');
    assert.ok(result.stats.frames > 0, 'gallery renderFrame published pack output');
  } else {
    // The worker owns the context: assert through the canvas mirrors only.
    await until(page, () => document.querySelector('#ws-scenery-portal canvas')?.__wsSceneryStats?.frames > 0,
      null, 'worker gallery frames mirrored');
    const result = await canvas.evaluate(c => ({ stats: c.__wsSceneryStats, transfers: packQA.transfers,
      contexts: [...packQA.gl.values()].filter(e => e.canvas === c).length,
      hook: Object.getOwnPropertyDescriptor(c, '__wsShaderPackFrameCost').enumerable,
      hookType: typeof c.__wsShaderPackFrameCost,
      lease: window.wsActivityLease?.snapshot().owners['scenery-worker']?.entries.map(e => e.surface) }));
    assert.equal(result.stats.pack.layer, 'dev'); assert.ok(result.stats.frames > 0, 'worker renderFrame published pack output');
    assert.equal(result.transfers, 1, 'gallery canvas transferred to the scenery worker');
    assert.equal(result.contexts, 0, 'no main-thread WebGL context on the gallery canvas');
    assert.equal(result.hook, false); assert.equal(result.hookType, 'function');
    assert.deepEqual(result.lease, ['scenery:worker'], 'worker activity lease registered');
  }
  await remove(page, gallery);
  await until(page, () => document.querySelector('#ws-scenery-portal canvas')?.__wsSceneryStats?.pack === null,
    null, 'gallery returns to legacy ground');
  await toggle.click();
  await page.locator('#ws-scenery-portal').waitFor({ state: 'hidden' });
  console.log('ok gallery-only pasture fixture renders through renderFrame and removal restores legacy (' + render + ')');
}

(async () => {
  const browser = await chromium.launch({ headless: true, args: [
    '--disable-features=LocalNetworkAccessChecks,LocalNetworkAccessChecksWebSocket',
    '--use-gl=angle', '--use-angle=swiftshader', '--enable-unsafe-swiftshader',
  ] });
  const errors = [], httpDiagnostics = [], readbackWarnings = [];
  async function openShell(render) {
    const context = await browser.newContext({ viewport: { width: 1680, height: 960 }, locale: 'en-US' });
    await context.addInitScript(instrument, render);
    const page = await context.newPage();
    page.on('pageerror', e => errors.push(e.message));
    page.on('console', event => {
      if (!['error', 'warning'].includes(event.type())) return;
      // Instrumenting both WebGL prototypes recorded zero JS readPixels calls,
      // including with the screenshot removed: these are browser-internal readbacks.
      // Keep every other driver/WebGL warning fatal, including deleted programs.
      if (event.type() === 'warning' && event.text().includes('GPU stall due to ReadPixels')) {
        readbackWarnings.push(event.text()); return;
      }
      // Chromium reports the deliberately refused invalid-path POST as a
      // resource-load diagnostic. Keep it separate from application errors.
      if (invalidPathStep && event.type() === 'error' && event.location().url.endsWith('/api/scenery/packs/dev') && /400/.test(event.text())) httpDiagnostics.push(event.text());
      else errors.push(event.text() + ' ' + event.location().url);
    });
    await page.route('**/api/companion/agents', route => route.fulfill({ json: { resolved_agents: {} } }));
    await page.route('**/tracker/stores', route => route.fulfill({ json: { stores: [], rev: 0 } }));
    await page.goto(base + '/s/alpha01');
    await until(page, () => packQA.config && WsCompanion?.debugStage?.()?.vrm?.loaded, null, 'shell and synthetic VRM ready');
    return { context, page };
  }
  const glErrorsOf = page => page.evaluate(() => {
    for (const [gl] of packQA.gl) {
      const error = gl.getError();
      if (error && !(error === gl.CONTEXT_LOST_WEBGL && gl.isContextLost())) packQA.errors.push({ final: error });
    }
    return packQA.errors;
  });
  try {
    const { context, page } = await openShell('worker');
    await page.evaluate(() => { window.__packDocument = 'same-document'; });
    await scrollAndCadence(page);
    await liveReload(page);
    await recovery(page);
    await settingsShadow(page, 'midwater', midwater);
    await settingsShadow(page, 'moraine', moraine);
    await invalidSettingsPath(page);
    await galleryPack(page, 'worker');
    const glErrors = await glErrorsOf(page);
    assert.deepEqual(errors, []); assert.deepEqual(glErrors, []);
    assert.ok(httpDiagnostics.length <= 1, 'at most one expected invalid-path resource diagnostic');
    console.log('ok zero console errors, page errors and GL errors; expected HTTP 400 diagnostics: ' + httpDiagnostics.length
      + '; browser-internal readback performance warnings: ' + readbackWarnings.length);
    const timing = await page.evaluate(() => packQA.gpuTiming);
    assert.ok(timing.issued > 0 && timing.samples > 0, 'real elapsed queries are issued and read back');
    console.log('GPU timing fixture: ' + JSON.stringify(timing));
    await context.close();
    // Gallery GL introspection (draw counts, getError on the Scenery context)
    // needs the main-thread renderer: a transferred canvas has no page context.
    const main = await openShell('main');
    await galleryPack(main.page, 'main');
    assert.deepEqual(errors, []); assert.deepEqual(await glErrorsOf(main.page), []);
    console.log('ok forced main-thread gallery pack: zero console, page and GL errors');
    await main.context.close();
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exit(1); });
