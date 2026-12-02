// Opt-in Chromium acceptance against live dashboard modules and real local avatars.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { captureReferences } = require('./companion-scene-reference.cjs');
let chromium;
try { ({ chromium } = require(process.env.WS_PLAYWRIGHT_MODULE)); }
catch (error) {
  if (error.code !== 'MODULE_NOT_FOUND') throw error;
  console.log('Playwright is absent'); process.exit(77);
}
if (!fs.existsSync(chromium.executablePath())) {
  console.log('Cached Chromium is absent'); process.exit(77);
}
const [base, captures] = process.argv.slice(2);
const scenes = ['colosseum', 'moraine'], tods = ['day', 'golden', 'blue'];
const summary = {
  configPath: 'ws-companion-config dashboard event; stageWindowImport test seam retains handles',
  visibility: 'own document.hidden/visibilityState override + visibilitychange (scheduler remains live)',
  idle: 'stageWindow isIdle dependency forced true; real stage idle recorded separately',
  io: 'all network requests counted after ready; proxy for daemon per-tick file access',
  avatars: {}, captures: [], references: [], composites: [],
};
function instrument() {
  const qa = window.sceneQA = { config: false, contexts: [], handles: [], idle: null, lastIdle: null, renderCosts: [] };
  document.addEventListener('ws-companion-config', () => qa.config = true);
  // Preserve the production import path; retain the actual 3D handle after off.
  const C = window.WsCompanion = {};
  C.stageWindowImport = async url => {
    const module = await import(url);
    if (!/companion-scene-engine-/.test(url)) return module;
    return { ...module, mount(...args) {
      const opts = args[0], Renderer = opts.THREE.WebGLRenderer;
      let cost = 0;
      const instrumented = class extends Renderer {
        constructor(...input) {
          super(...input);
          const gl = this.getContext(), ext = gl.getExtension('WEBGL_debug_renderer_info');
          qa.renderer = gl.getParameter(ext ? ext.UNMASKED_RENDERER_WEBGL : gl.RENDERER);
          const render = this.render;
          this.render = (...a) => {
            const at = performance.now();
            try { return render.apply(this, a); } finally { cost += performance.now() - at; }
          };
        }
      };
      const lighting = opts.onLighting;
      args[0] = { ...opts, THREE: { ...opts.THREE, WebGLRenderer: instrumented },
        onLighting(snapshot) {
          if (snapshot) { qa.renderCosts.push(cost); cost = 0; }
          lighting?.(snapshot);
        } };
      const handle = module.mount(...args); qa.handles.push(handle); return handle;
    } };
  };
  let stageWindow;
  Object.defineProperty(C, 'stageWindow', { configurable: true,
    get: () => stageWindow,
    set(fn) {
      stageWindow = (rail, scene, idle, activity, extra) =>
        fn(rail, scene, () => (qa.lastIdle = qa.idle ?? idle()), activity, extra);
    },
  });
  const original = HTMLCanvasElement.prototype.getContext;
  HTMLCanvasElement.prototype.getContext = function(type, ...args) {
    const gl = original.call(this, type, ...args);
    if (gl && /^(webgl|webgl2|experimental-webgl)$/.test(type) &&
        !qa.contexts.some(c => c.gl === gl)) {
      const record = { gl, canvas: this, bay: !!this.closest('.rail-companion-window'),
        live: { geometry: new Set(), texture: new Set(), program: new Set(), framebuffer: new Set() } };
      qa.contexts.push(record);
      // Raw WebGL allocation/deletion counters supplement renderer.info, which resets on dispose.
      for (const [kind, suffix] of Object.entries({ geometry: 'Buffer', texture: 'Texture',
        program: 'Program', framebuffer: 'Framebuffer' })) {
        const create = gl['create' + suffix].bind(gl), del = gl['delete' + suffix].bind(gl);
        gl['create' + suffix] = (...a) => { const v = create(...a); if (v) record.live[kind].add(v); return v; };
        gl['delete' + suffix] = v => { record.live[kind].delete(v); return del(v); };
      }
    }
    return gl;
  };
}
async function state(page) {
  return page.evaluate(() => ({
    stage: WsCompanion.debugStage(),
    scene: sceneQA.handles.at(-1)?.debugState() || {
      frames: 0, renderTargets: 0, geometries: 0, textures: 0, programs: 0 },
    contexts: sceneQA.contexts.map(c => ({
      bay: c.bay, lost: c.gl.isContextLost(),
      undeleted: Object.fromEntries(Object.entries(c.live).map(([k, v]) => [k, v.size])),
      live: Object.fromEntries(Object.entries(c.live).map(([k, v]) => [k,
        [...v].filter(object => c.gl[{ geometry: 'isBuffer', texture: 'isTexture',
          program: 'isProgram', framebuffer: 'isFramebuffer' }[k]](object)).length])),
      renderer: sceneQA.renderer,
    })),
  }));
}
async function configure(page, pack, scene, tod = 'day') {
  await page.evaluate(({ pack, scene, tod }) => {
    document.dispatchEvent(new CustomEvent('ws-companion-config', { detail: {
      level: 'avatar', director: 'rules', pack, stageScene: scene,
      stageSceneTod: tod, stageSceneQuality: 'balanced',
    } }));
  }, { pack, scene, tod });
  if (scene !== 'off') {
    await page.locator('.rail-companion-window').waitFor({ state: 'attached' });
    await page.evaluate(() => {
      const list = document.getElementById('rlist'); list.scrollTop = list.scrollHeight;
    });
    await page.waitForFunction(({ scene, tod }) => {
      const s = sceneQA.handles.at(-1)?.debugState();
      return s?.ready && s.scene === scene && s.tod === tod && s.frames > 1;
    }, { scene, tod });
    await page.evaluate(() => {
      const list = document.getElementById('rlist'); list.scrollTop = list.scrollHeight;
    });
    await page.waitForFunction(() => WsCompanion.debugStage().vrm.studio.sceneOverride);
  } else {
    await page.waitForFunction(() => !document.querySelector('.rail-companion-window') &&
      !WsCompanion.debugStage().vrm.studio.sceneOverride);
  }
}
// These explicit observation windows measure FPS/no-I/O after readiness, rather
// than using a delay to infer that a scene has finished loading.
async function windowMetrics(page, requests, milliseconds = 1600) {
  const start = await state(page), at = await page.evaluate(() => performance.now());
  const first = requests.length;
  const renderStart = await page.evaluate(() => sceneQA.renderCosts.length);
  await page.waitForFunction(({ at, milliseconds }) => performance.now() - at >= milliseconds,
    { at, milliseconds }, { polling: 50 });
  const end = await state(page), elapsed = await page.evaluate(at => performance.now() - at, at);
  return { frames: end.scene.frames - start.scene.frames, elapsed,
    fps: (end.scene.frames - start.scene.frames) * 1000 / elapsed,
    requests: requests.slice(first),
    renderer: await page.evaluate(() => sceneQA.renderer),
    idle: await page.evaluate(() => sceneQA.lastIdle),
    schedulerFps: end.scene.fps,
    renderCost: await page.evaluate(start => {
      const costs = sceneQA.renderCosts.slice(start);
      return { frames: costs.length, meanMs: costs.reduce((a, b) => a + b, 0) / (costs.length || 1),
        maxMs: Math.max(0, ...costs) };
    }, renderStart),
    vrmFrames: end.stage.vrm.framesRendered - start.stage.vrm.framesRendered };
}
function overlayInvariant(actual, baseline) {
  // Sizes/scissors can vary as the rail reflows; AA policy and outline materials cannot.
  const metrics = m => ({ dpr: m.viewport.dpr, active: m.supersample.active,
    samples: m.supersample.samples, scale: m.supersample.scale });
  assert.deepEqual(metrics(actual.renderMetrics), metrics(baseline.renderMetrics));
  assert.deepEqual(actual.materialStats, baseline.materialStats);
  assert.equal(actual.activeClip?.schema, 'ws-companion-clip/v2', 'authored v2 clip active');
  assert.equal(actual.loaded, true); assert.equal(actual.contextLost, false);
}
(async () => {
  fs.mkdirSync(captures, { recursive: true });
  const browser = await chromium.launch({ headless: true, args: [
    '--disable-features=LocalNetworkAccessChecks,LocalNetworkAccessChecksWebSocket',
    '--use-gl=angle', '--use-angle=' + (process.env.WS_SCENE_ANGLE || 'swiftshader'),
    '--enable-gpu', '--enable-unsafe-swiftshader',
  ] });
  try {
    for (const version of ['vrm1', 'vrm0']) {
      const pack = 'scene-' + version, record = summary.avatars[version] = { lazy: {}, lighting: {}, cycle: [] };
      async function open() {
        const page = await browser.newPage({ viewport: { width: 1680, height: 960 }, deviceScaleFactor: 1 });
        page.setDefaultTimeout(90000);
        const requests = [], errors = [], failed = [];
        page.on('request', r => requests.push(r.url()));
        page.on('requestfailed', r => failed.push({ url: r.url(), error: r.failure()?.errorText }));
        page.on('pageerror', e => errors.push(e.message));
        page.on('console', e => {
          if (e.type() === 'error' || /WebGL.*(ERROR|INVALID)|THREE.WebGLProgram|Companion scene .*failed/.test(e.text())) errors.push(e.text());
        });
        await page.addInitScript(instrument);
        await page.route('**/tracker/stores', r => r.fulfill({ json: { stores: [], rev: 0 } }));
        await page.goto(base + '/s/alpha01');
        await page.waitForFunction(() => sceneQA.config && WsCompanion.debugStage()?.vrm?.loaded);
        await configure(page, pack, 'off');
        await page.waitForFunction(pack => WsCompanion.debugStage().pack === pack &&
          WsCompanion.debugStage().vrm.loaded &&
          WsCompanion.debugStage().vrm.activeClip?.schema === 'ws-companion-clip/v2' &&
          !WsCompanion.debugStage().vrm.headroomCalibPending, pack);
        await page.addStyleTag({ content: '.rail-companion-window { width:240px!important; height:280px!important; align-self:center; }' });
        return { page, requests, errors, failed };
      }
      // Fresh contexts/pages for each isolation direction; same live avatar.
      for (const scene of scenes) {
        const { page, requests, errors, failed } = await open();
        try {
          const before = await state(page);
          assert.equal(before.contexts.filter(c => c.bay).length, 0);
          assert.equal(requests.filter(u => /companion-scene-/.test(u)).length, 0);
          assert.equal(before.scene.renderTargets, 0);
          assert.equal(before.stage.vrm.isVrm0, version === 'vrm0');
          record.off = { requests: 0, bayContexts: 0, renderTargets: 0, overlay: before.stage.vrm };
          await configure(page, pack, scene);
          const modules = requests.filter(u => /companion-scene-/.test(u));
          assert.ok(modules.some(u => u.includes('companion-scene-' + scene + '-')));
          assert.ok(modules.every(u => !u.includes('companion-scene-' + (scene === 'moraine' ? 'colosseum' : 'moraine') + '-')));
          record.lazy[scene] = modules;
          record.lighting[scene] = {};
          for (const tod of tods) {
            const frames = (await state(page)).scene.frames;
            await configure(page, pack, scene, tod);
            await page.waitForFunction(frames => sceneQA.handles.at(-1).debugState().frames > frames + 2, frames);
            const snap = await state(page);
            assert.equal(snap.stage.vrm.studio.sceneOverride, true);
            overlayInvariant(snap.stage.vrm, before.stage.vrm);
            record.lighting[scene][tod] = snap.stage.vrm.studio;
            record.cycle.push({ scene, tod, ...snap.scene });
            const bounds = await page.locator('.rail-companion-window').boundingBox();
            assert.equal(bounds.width, 240); assert.equal(bounds.height, 280);
            const file = path.join(captures, scene + '-' + version + '-' + tod + '.png');
            await page.screenshot({ path: file, clip: bounds, animations: 'disabled' });
            summary.captures.push(file);
          }
          for (const key of ['keyIntensity', 'hemiIntensity', 'rimIntensity']) {
            assert.ok(new Set(tods.map(t => record.lighting[scene][t][key])).size >= 2, scene + ' ' + key);
          }
          // The approved readability clamp can put day and blue key at the same
          // floor inside the cabin. Every ToD must still have a distinct light rig.
          assert.equal(new Set(tods.map(t => JSON.stringify(record.lighting[scene][t]))).size, 3);
          record.lazy[scene] = requests.filter(u => /companion-scene-/.test(u));
          assert.ok(record.lazy[scene].every(u => !u.includes('companion-scene-' +
            (scene === 'moraine' ? 'colosseum' : 'moraine') + '-')));
          assert.deepEqual(errors, []); assert.deepEqual(failed, []);
        } finally { await page.close(); }
      }
      const { page, requests, errors, failed } = await open();
      try {
        const initial = await state(page), baseline = initial.stage.vrm;
        const transitions = [];
        for (const scene of ['colosseum', 'moraine', 'colosseum']) {
          await configure(page, pack, scene);
          const current = await state(page);
          record.cycle.push(current.scene); transitions.push(current.scene);
          overlayInvariant(current.stage.vrm, baseline);
        }
        for (const field of ['geometries', 'textures', 'programs', 'renderTargets']) {
          assert.equal(transitions[2][field], transitions[0][field], 'repeat Colosseum ' + field);
        }
        // Raw per-context disposal is checked below; repeated active scene counts
        // are retained for diagnosis (shader programs may compile lazily by ToD).
        record.beforeOff = await state(page);
        await page.evaluate(() => {
          sceneQA.idle = true;
          const list = document.getElementById('rlist'); list.scrollTop = list.scrollHeight;
          sceneQA.handles.at(-1).refresh(true);
          sceneQA.idleStart = sceneQA.handles.at(-1).debugState().frames;
        });
        await page.waitForFunction(() => sceneQA.handles.at(-1).debugState().frames > sceneQA.idleStart + 1);
        record.idle = await windowMetrics(page, requests, 2200);
        assert.ok(record.idle.frames > 0 && record.idle.fps <= 6, JSON.stringify(record.idle));
        // Force only the visibility source, dispatch the real browser event.
        // Timers/rAF keep running, so 0 frames proves application scheduling stopped.
        await page.evaluate(() => {
          Object.defineProperty(document, 'hidden', { configurable: true, get: () => true });
          Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => 'hidden' });
          document.dispatchEvent(new Event('visibilitychange'));
        });
        record.hidden = await windowMetrics(page, requests);
        assert.equal(record.hidden.frames, 0);
        await page.evaluate(() => {
          delete document.hidden; delete document.visibilityState;
          document.dispatchEvent(new Event('visibilitychange'));
          sceneQA.idle = false;
          const list = document.getElementById('rlist'); list.scrollTop = 0;
        });
        await page.waitForFunction(() => sceneQA.handles.at(-1).debugState().fps === 0);
        record.outOfView = await windowMetrics(page, requests);
        assert.equal(record.outOfView.frames, 0);
        await page.evaluate(() => {
          const list = document.getElementById('rlist'); list.scrollTop = list.scrollHeight;
        });
        await page.waitForFunction(() => sceneQA.handles.at(-1).debugState().fps > 0);
        await page.evaluate(() => { sceneQA.idle = false; WsCompanion.wakeStage(); });
        record.interactive = await windowMetrics(page, requests);
        assert.ok(record.interactive.frames > 0);
        assert.equal(record.interactive.idle, false);
        assert.deepEqual(record.interactive.requests, []);
        record.breakout = await page.evaluate(async () => {
          const out = {};
          for (const mode of ['bleed', 'roam', 'docked']) {
            WsCompanion.setVrmRenderMode(mode);
            await new Promise(requestAnimationFrame);
            out[mode] = WsCompanion.debugStage().vrm.renderMetrics;
          }
          return out;
        });
        for (const mode of ['bleed', 'roam', 'docked']) assert.equal(record.breakout[mode].mode, mode);
        await configure(page, pack, 'off');
        await page.waitForFunction(() => sceneQA.contexts.filter(c => c.bay).every(c => c.gl.isContextLost()));
        record.afterOff = await state(page);
        assert.equal(record.afterOff.scene.renderTargets, 0);
        for (const field of ['geometries', 'textures', 'programs']) assert.equal(record.afterOff.scene[field], 0, field);
        for (const c of record.afterOff.contexts.filter(c => c.bay)) {
          assert.equal(c.lost, true);
          for (const [kind, count] of Object.entries(c.live)) assert.equal(count, 0, kind + ' leaked');
        }
        const studio = record.afterOff.stage.vrm.studio;
        const preset = await page.evaluate(mode => WsCompanion.vrmStudio.STUDIO_PRESETS[mode], studio.mode);
        for (const key of ['key', 'fill', 'rim', 'hemi']) assert.equal(studio[key + 'Intensity'], preset[key].intensity);
        assert.equal(studio.sceneOverride, false);
        record.offWindow = await windowMetrics(page, requests);
        assert.equal(record.offWindow.frames, 0);
        overlayInvariant(record.afterOff.stage.vrm, baseline);
        assert.deepEqual(record.afterOff.contexts.filter(c => !c.bay).map(c => c.lost),
          initial.contexts.filter(c => !c.bay).map(c => c.lost), 'overlay contexts unaffected');
        assert.deepEqual(errors, []); assert.deepEqual(failed, []);
        record.errors = errors; record.failed = failed;
        console.log(version + '=' + JSON.stringify({
          off: { requests: record.off.requests, bayContexts: record.off.bayContexts,
            renderTargets: record.off.renderTargets },
          lazy: record.lazy, lighting: record.lighting,
          cycle: record.cycle.slice(-3),
          idle: record.idle, hidden: record.hidden, outOfView: record.outOfView,
          interactive: record.interactive, offWindow: record.offWindow,
          afterOff: { scene: record.afterOff.scene, contexts: record.afterOff.contexts },
          clip: record.afterOff.stage.vrm.activeClip,
          renderMetrics: record.afterOff.stage.vrm.renderMetrics.supersample,
          materialStats: record.afterOff.stage.vrm.materialStats,
          restoredStudio: studio, breakoutModes: Object.keys(record.breakout),
        }));
      } finally { await page.close(); }
    }
    await captureReferences(browser, captures, summary);
    summary.passed = true;
  } catch (error) {
    summary.failure = error.stack; throw error;
  } finally {
    fs.writeFileSync(path.join(captures, 'summary.json'), JSON.stringify(summary, null, 2));
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
