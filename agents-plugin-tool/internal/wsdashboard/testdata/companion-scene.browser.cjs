// Live dashboard composition: injected Three runtime, scene factory, and VRM.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
let chromium;
try { ({ chromium } = require(process.env.WS_PLAYWRIGHT_MODULE)); }
catch (error) {
  if (error.code !== 'MODULE_NOT_FOUND') throw error;
  console.log('Playwright is absent');
  process.exit(77);
}
const [base, captures, scene = "colosseum"] = process.argv.slice(2);
if (!fs.existsSync(chromium.executablePath())) {
  console.log('Cached Chromium is absent');
  process.exit(77);
}
(async () => {
  const browser = await chromium.launch({
    headless: true,
    args: ['--disable-features=LocalNetworkAccessChecks,LocalNetworkAccessChecksWebSocket',
      '--use-gl=angle', '--use-angle=swiftshader', '--enable-unsafe-swiftshader'],
  }).catch(error => {
    if (!/Executable doesn't exist/.test(error.message)) throw error;
    console.log('Cached Chromium is absent');
    process.exit(77);
  });
  const errors = [], modules = [], failed = [];
  fs.mkdirSync(captures, { recursive: true });
  try {
    const page = await browser.newPage({ viewport: { width: 1680, height: 960 }, deviceScaleFactor: 1 });
    page.setDefaultTimeout(60000);
    page.on('pageerror', error => errors.push(error.message));
    page.on('console', event => {
      if (event.type() === 'error' || /WebGL.*(ERROR|INVALID)|THREE.WebGLProgram|Companion scene .*failed/.test(event.text())) errors.push(event.text());
    });
    page.on('request', req => {
      if (/companion-scene-/.test(req.url())) modules.push(req.url());
    });
    page.on('requestfailed', req => failed.push({ url: req.url(), error: req.failure()?.errorText }));
    await page.addInitScript(() => {
      const probe = window.sceneSmoke = { draws: 0, config: false };
      document.addEventListener('ws-companion-config', () => probe.config = true, { once: true });
      const getContext = HTMLCanvasElement.prototype.getContext;
      HTMLCanvasElement.prototype.getContext = function (type, ...args) {
        const context = getContext.call(this, type, ...args);
        if (type === 'webgl2' && this.closest('.rail-companion-window') && !this.classList.contains('rail-window-fallback')) probe.gl = context;
        return context;
      };
      for (const method of ['drawArrays', 'drawElements', 'drawElementsInstanced', 'drawArraysInstanced']) {
        const original = WebGL2RenderingContext.prototype[method];
        WebGL2RenderingContext.prototype[method] = function (...args) {
          if (this === probe.gl) probe.draws++;
          return original.apply(this, args);
        };
      }
    });
    await page.route('**/tracker/stores', route => route.fulfill({ json: { stores: [], rev: 0 } }));
    await page.goto(base + '/s/alpha01');
    await page.waitForFunction(() => sceneSmoke.config && window.WsCompanion?.debugStage?.()?.vrm?.loaded);
    // Fix the production aperture at the approved dock dimensions for captures.
    // All modules and rendering still come from the live dashboard.
    await page.addStyleTag({ content: '.rail-companion-window { width:240px!important; height:280px!important; align-self:center; }' });
    await page.evaluate(() => {
      const list = document.getElementById('rlist');
      list.scrollTop = list.scrollHeight;
    });
    await page.waitForFunction(() => sceneSmoke.draws > 10 && !document.querySelector('.rail-window-fallback'));
    const bay = page.locator('.rail-companion-window');
    const bounds = await bay.boundingBox();
    assert.equal(bounds.width, 240); assert.equal(bounds.height, 280);
    for (const tod of ['day', 'golden', 'blue']) {
      await page.evaluate(({ tod, scene }) => {
        document.dispatchEvent(new CustomEvent('ws-companion-config', { detail: {
          level: 'avatar', director: 'rules', pack: 'scene-vrm1', stageScene: scene,
          stageSceneTod: tod, stageSceneQuality: 'balanced',
        } }));
        sceneSmoke.previousDraws = sceneSmoke.draws;
      }, { tod, scene });
      await page.waitForFunction(() => sceneSmoke.draws > sceneSmoke.previousDraws + 10);
      // screenshot() composites both canvases; a background canvas export omits VRM.
      const file = path.join(captures, scene + '-vrm1-' + tod + '.png');
      await page.screenshot({ path: file, clip: bounds, animations: 'disabled' });
      console.log('capture=' + file);
    }
    const gpu = await page.evaluate(() => ({
      error: sceneSmoke.gl.getError(), draws: sceneSmoke.draws,
      lost: sceneSmoke.gl.isContextLost(), vrm: WsCompanion.debugStage().vrm.loaded,
    }));
    assert.ok(gpu.draws > 0 && gpu.vrm); assert.equal(gpu.error, 0); assert.equal(gpu.lost, false);
    assert.ok(modules.some(url => /companion-scene-engine-/.test(url)));
    assert.ok(modules.some(url => url.includes('companion-scene-' + scene + '-')));
    assert.ok(modules.every(url => !url.includes('companion-scene-' + (scene === 'moraine' ? 'colosseum' : 'moraine'))));
    assert.deepEqual(failed, []); assert.deepEqual(errors, []);
    console.log(JSON.stringify({ gpu, modules, failed, errors }, null, 2));
  } finally {
    fs.writeFileSync(path.join(captures, 'network.json'), JSON.stringify({ modules, failed, errors }, null, 2));
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
