'use strict';
const assert = require('node:assert/strict');
let chromium;
try { ({chromium} = require(process.env.WS_PLAYWRIGHT_MODULE)); }
catch { process.exit(77); }
const [base, pack] = process.argv.slice(2);
(async () => {
  let browser;
  try {
    browser = await chromium.launch({headless:true, args:['--use-gl=angle','--use-angle=swiftshader','--enable-unsafe-swiftshader','--ignore-gpu-blocklist']});
  } catch (error) {
    if (/Executable doesn't exist/.test(String(error))) process.exit(77);
    throw error;
  }
  const page = await browser.newPage({viewport:{width:1440,height:900}});
  page.setDefaultTimeout(process.env.CI ? 60000 : 20000);
  const errors = [];
  page.on('pageerror', error => errors.push(error.message));
  const ready = () => page.waitForFunction(() => window.WsRigStudio?.getStageDebug()?.ready && document.querySelector('#vpLoading').hidden);
  const idle = () => page.waitForFunction(() => !window.WsRigStudio.getStageDebug().rafActive);
  const snapshot = () => page.evaluate(() => {
    const S = window.WsCompanion._rigStudio, item = S.getSelectedItem();
    return { t:S.state.playTime,total:S.state.v2Total,playing:S.state.playing,selection:S.author.getSelection(),
      draft:S.author.getDraftPoseState(),locks:S.author.getLockedKeyframesSummary(),dirty:item.dirty,
      clip:JSON.stringify(item.clip),pose:S.stage.getHumanoidPose() };
  });
  const ghosts = () => page.evaluate(() => {
    const S = window.WsCompanion._rigStudio, {root} = S.stage.getOnionHost();
    let skins = 0; root.traverse(o => { if (o.isSkinnedMesh) skins++; });
    return {count:root.children.length,skins,lines:root.children.every(o => o.isLineSegments),
      names:root.children.map(o => o.name)};
  });
  try {
    await page.goto(base + '/companion/studio?pack=' + pack);
    await ready();
    // PiP calibration translates the avatar after its alpha probe. Wait for that
    // world-space change before comparing the exact gaze/pose across onion sampling.
    await page.waitForFunction(() => window.WsRigStudio.getStageDebug().calibration.framesPending === 0);
    assert.equal(await page.locator('#btnOnion').getAttribute('aria-pressed'), 'false');
    assert.equal((await ghosts()).count, 0);
    await page.evaluate(async () => {
      const S = window.WsCompanion._rigStudio;
      await S.selectClip('desk_loop');
      S.setPlaying(false); S.state.playTime = S.state.v2Total = .7;
      S.evaluateCurrentPose(); S.author.pose(); S.author.time();
    });
    const before = await snapshot();
    await page.locator('#btnOnion').click();
    await page.waitForFunction(() => window.WsCompanion._rigStudio.stage.getOnionHost().root.children.length === 2);
    assert.deepEqual(await snapshot(), before, 'sampling preserves current non-spring pose and author state');
    assert.deepEqual(await ghosts(), {count:2,skins:0,lines:true,names:['onion-previous','onion-next']});
    assert.equal(await page.locator('#w2OnionLegend').isVisible(), true);
    await idle();
    const settled = await page.evaluate(() => window.WsRigStudio.getStageDebug().renderCount);
    await page.evaluate(() => window.WsCompanion._rigStudio.author.time());
    assert.equal(await page.evaluate(() => window.WsRigStudio.getStageDebug().renderCount), settled, 'unchanged onion does no rendering');
    await idle();

    await page.locator('#btnOnionMenu').click();
    await page.locator('#onionN [data-n="2"]').click();
    await page.locator('#onionStride [data-s="3"]').click();
    await page.keyboard.press('Escape');
    assert.equal((await ghosts()).count, 4);
    await page.waitForFunction(() => {
      const l = JSON.parse(localStorage.getItem('ws.rig-studio.layout.v1'));
      return l?.onionCount === 2 && l?.onionStride === 3;
    });
    assert.equal(await page.evaluate(() => Object.keys(JSON.parse(localStorage.getItem('ws.rig-studio.layout.v1'))).some(k => /onion/i.test(k) && k !== 'onionCount' && k !== 'onionStride')), false);

    // Instrument actual WebGL draws: main viewport shows ghosts, PiP and offscreen capture hide the same root.
    await page.evaluate(() => {
      const S = window.WsCompanion._rigStudio, input = S.stage.getCaptureInputs(), host = S.stage.getOnionHost();
      window.__onionDraws = [];
      if (!input.helpers.includes(host.root)) throw Error('onion missing from capture helpers');
      const render = input.renderer.render;
      input.renderer.render = function(scene, camera) {
        window.__onionDraws.push({offscreen:!!this.getRenderTarget(),visible:host.root.visible,count:host.root.children.length});
        return render.call(this,scene,camera);
      };
    });
    const pipExpanded = await page.locator('#btnPipToggle').getAttribute('aria-expanded');
    if (pipExpanded !== 'true') await page.locator('#btnPipToggle').click();
    await page.evaluate(() => window.WsCompanion._rigStudio.stage.getOnionHost().requestRender());
    await page.waitForFunction(() => window.__onionDraws.some(d => !d.offscreen && !d.visible && d.count > 0));
    assert.ok(await page.evaluate(() => window.__onionDraws.some(d => !d.offscreen && d.visible && d.count > 0)), 'main viewport draws ghosts');
    await page.locator('#btnQuadCapture').click();
    await page.waitForFunction(() => window.__onionDraws.filter(d => d.offscreen).length >= 4);
    assert.equal(await page.evaluate(() => window.__onionDraws.filter(d => d.offscreen).every(d => !d.visible)), true, 'all capture panes exclude ghosts');
    await page.locator('#studioCapturePreview header button').click();
    await page.locator('#studioCapturePreview').waitFor({state:'hidden'});
    await idle();

    // Actual simulator startup/stop suspends and resumes an ON overlay.
    await page.locator('[data-drawer-tab="sm"]').click();
    await page.waitForFunction(() => document.querySelector('#btnOnion').disabled).catch(async error => {
      console.error(await page.evaluate(() => ({sim:{...document.querySelector('#studioSim').dataset},
        log:document.querySelector('#studioSimLog').textContent,mixer:window.WsCompanion._rigStudio.author.getSimulatorMixerState()})));
      throw error;
    });
    assert.equal((await ghosts()).count, 0);
    assert.match(await page.locator('#btnOnion').getAttribute('title'), /simulator/i);
    await page.locator('[data-sim-action="stop"]').click();
    await page.waitForFunction(() => !document.querySelector('#btnOnion').disabled && window.WsCompanion._rigStudio.stage.getOnionHost().root.children.length > 0);
    assert.equal(await page.locator('#btnOnion').getAttribute('aria-pressed'), 'true');
    await page.locator('[data-drawer-tab="timeline"]').click();

    // Playback advances through and beyond onion batches, with sane live deltas and no transport mutation.
    await page.evaluate(() => {
      const S = window.WsCompanion._rigStudio, apply = S.stage.applyClipV2;
      window.__onionDt = [];
      S.stage.applyClipV2 = function(asset,t,dt) { if (dt > 0) window.__onionDt.push(dt); return apply.call(this,asset,t,dt); };
      S.state.playTime = S.state.v2Total = 0; S.evaluateCurrentPose(); S.setPlaying(true);
    });
    await page.waitForFunction(() => window.WsCompanion._rigStudio.state.playTime > .65 && window.__onionDt.length > 4);
    assert.equal(await page.evaluate(() => window.WsCompanion._rigStudio.state.playing), true);
    assert.equal(await page.evaluate(() => window.__onionDt.every(dt => Number.isFinite(dt) && dt > 0 && dt <= .1)), true);
    await page.evaluate(() => window.WsCompanion._rigStudio.setPlaying(false));
    await idle();
    await page.locator('#btnOnion').click();
    assert.equal((await ghosts()).count, 0);
    assert.equal(await page.locator('#w2OnionLegend').isVisible(), false);
    await page.locator('#btnOnion').click();
    await page.reload();
    await ready();
    assert.equal(await page.locator('#btnOnion').getAttribute('aria-pressed'), 'false');
    assert.equal((await ghosts()).count, 0);
    await page.locator('#btnOnionMenu').click();
    assert.equal(await page.locator('#onionN [data-n="2"]').getAttribute('aria-pressed'), 'true');
    assert.equal(await page.locator('#onionStride [data-s="3"]').getAttribute('aria-pressed'), 'true');
    assert.deepEqual(errors, []);
    console.log('PASS companion-rig-studio-onion: OFF/reload, skeletons, pose, persistence, PiP/capture, simulator, playback and idle');
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exit(1); });
