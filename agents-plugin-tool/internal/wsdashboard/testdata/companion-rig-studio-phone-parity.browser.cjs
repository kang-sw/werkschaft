// Run by TestCompanionRigStudioPhoneParityBrowser: scrubs std:motion/phone_check
// in Rig Studio on real VRM packs and asserts the held phone is palm-fitted and
// the desk laptop stays visible. Optional shots dir receives QA PNGs.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
// View-popover controls live in #studioPopLayer: open 보기 ▾, pick, then dismiss.
const viewPick = async (page, selector) => {
  const anchor = page.locator('#btnViewMenu');
  if (await anchor.getAttribute('aria-expanded') !== 'true') await anchor.click();
  await page.locator(selector).click();
  await page.keyboard.press('Escape');
};

const [base, shots, ...ids] = process.argv.slice(2);
const key = 'phone_parity_qa';
const dur = 2.74;
const clip = {
  schema: 'ws-companion-clip/v2', key, dur,
  steps: [['at', 0], ['blend', 'std:motion/phone_check', { dur }]],
};
const times = (process.env.WS_PHONE_TIMES || '0.55,1.05').split(',').map(Number);

async function stage(page, id, clipDocument = clip) {
  await page.evaluate(async ({ id, clip }) => {
    const root = '/api/companion/packs/' + id;
    const { packs } = await (await fetch('/api/companion/packs')).json();
    const rev = packs.find(p => p.id === id).rev;
    const res = await fetch(root + '/clips-v2/' + clip.key, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json', 'If-Match': '"' + rev + '"' },
      body: JSON.stringify({ clip, entry: { key: clip.key, expose: true } }),
    });
    if (!res.ok) throw new Error(res.status + ' ' + await res.text());
  }, { id, clip: clipDocument });
}

(async () => {
  const browser = await chromium.launch({
    headless: true,
    args: ['--use-gl=angle', '--use-angle=swiftshader', '--enable-unsafe-swiftshader', '--ignore-gpu-blocklist'],
  });
  const errors = [];
  try {
    const context = await browser.newContext({ viewport: { width: 1680, height: 960 }, colorScheme: 'dark' });
    const page = await context.newPage();
    page.on('pageerror', error => errors.push('page: ' + error.message));
    await page.goto(base + '/s/alpha01');
    await page.frameLocator('.sframe.on').locator('#grid').waitFor();
    for (const id of ids) {
      await stage(page, id);
      await stage(page, id, { schema:'ws-companion-clip/v2', key:'idle_parity_qa', dur:1,
        steps:[['at',0],['blend','std:pose/idle-relaxed',{dur:1}]] });
      const studio = await context.newPage();
      studio.on('pageerror', error => errors.push(id + ' studio: ' + error.message));
      // Optional probe fetches (404/503) log "Failed to load resource"; script errors are real.
      studio.on('console', msg => {
        if (msg.type() === 'error' && !/^Failed to load resource/.test(msg.text())) errors.push(id + ' console: ' + msg.text());
      });
      const manifest = await (await page.request.get(base + '/api/companion/packs/' + id + '/pack.json')).json();
      const calibrated = manifest.calibration?.props?.smartphone?.scale ?? manifest.calibration?.smartphone?.scale;
      const expectedScale = typeof calibrated === 'number' ? calibrated : 1;
      await studio.goto(base + '/companion/studio?pack=' + id);
      await studio.locator('[data-deck-key="' + key + '"]').click({ timeout: 30_000 });
      await studio.waitForFunction(() => !document.getElementById('btnPlay').disabled);
      await viewPick(studio, '#segProp button[data-prop="both"]');
      for (const time of times) {
        const lane = await studio.locator('#w2Lanes').boundingBox();
        await studio.mouse.click(lane.x + lane.width * (time / dur), lane.y + lane.height / 2);
        // Event-driven: wait (bounded) until the scrubbed pose shows the phone.
        await studio.waitForFunction(() => {
          const visible = window.WsRigStudio.getStageDebug()?.propsVisible;
          return visible?.['ws-colead-phone'] === true && visible?.['ws-colead-laptop'] === true;
        }, undefined, { timeout: 30_000 });
        const seen = await studio.evaluate(() => {
          const state = window.WsRigStudio.getState();
          return { props: window.WsRigStudio.getStageDebug()?.propsVisible, phoneScale: window.WsRigStudio.getStageDebug()?.phoneScale };
        });
        assert.equal(seen.phoneScale, expectedScale, id + ' phone grip scale follows calibration: ' + JSON.stringify(seen));
        assert.equal(seen.props?.['ws-colead-laptop'], true, id + ' laptop stays visible with the phone: ' + JSON.stringify(seen));
        assert.equal(seen.props?.['ws-colead-phone'], true, id + ' phone visible: ' + JSON.stringify(seen));
        if (shots) {
          const dir = shots;
          fs.mkdirSync(dir, { recursive: true });
          await studio.locator('#studioCanvas').screenshot({ path: path.join(dir, id + '-' + time.toFixed(2) + 's.png') });
        }
      }
      const tickClipProp = async (propMode, expectLaptop, expectPhone) => {
        await viewPick(studio, '#segProp button[data-prop="' + propMode + '"]');
        await studio.evaluate(() => {
          const S = window.WsCompanion._rigStudio;
          const item = S.getSelectedItem();
          for (let i = 0; i < 60; i++) S.stage.applyClipV2(item.v2Asset, i / 60, 1 / 60);
        });
        await studio.waitForFunction(() => !window.WsRigStudio.getStageDebug().rafActive);
        const st = await studio.evaluate(() => window.WsRigStudio.getStageDebug());
        assert.equal(st.propsVisible['ws-colead-laptop'], expectLaptop, propMode + ' ticks laptop visibility');
        assert.equal(st.propsVisible['ws-colead-phone'], expectPhone, propMode + ' ticks phone visibility');
        return st;
      };
      // A clip-owned prop keeps the clip's visibility in every selector mode, so
      // the phone-owning clip still shows its phone under the laptop selector.
      await tickClipProp('laptop', true, true);
      await viewPick(studio,'#segProp button[data-prop="laptop"]');
      await studio.locator('[data-deck-key="idle_parity_qa"]').click();
      await studio.waitForFunction(() => !!window.WsCompanion._rigStudio.getSelectedItem()?.v2Asset);
      const debug = await tickClipProp('laptop', true, false);
      await tickClipProp('smartphone', false, true);
      await tickClipProp('none', false, false);
      await tickClipProp('both', true, true);
      await tickClipProp('laptop', true, false);
      assert.ok(Math.abs(debug.pip.camera.aspect - 240/280) < 0.0001);
      assert.ok(Number.isFinite(debug.framing.avatarSinkY));
      assert.ok(debug.framing.qa.pixelHeadroomPct > 0, 'transparent reference pass measures avatar headroom');
      assert.ok(Math.abs(debug.pip.camera.y - debug.framing.targetY) < 0.0001);
      // Reframe the same stationary avatar both visibly and while collapsed.
      // The hidden interval must consume no alpha probes or calibration budget.
      await viewPick(studio,'#segSlot button[data-slot="240"]');
      await studio.waitForFunction(() => !window.WsRigStudio.getStageDebug().rafActive);
      const reference = await studio.evaluate(() => window.WsRigStudio.getStageDebug().framing);
      await studio.locator('#btnPipToggle').click();
      await viewPick(studio,'#segSlot button[data-slot="220"]');
      await studio.waitForFunction(() => !window.WsRigStudio.getStageDebug().rafActive);
      await viewPick(studio,'#segSlot button[data-slot="240"]');
      await studio.waitForFunction(() => !window.WsRigStudio.getStageDebug().rafActive);
      const suspended = await studio.evaluate(() => window.WsRigStudio.getStageDebug());
      assert.equal(suspended.calibration.framesPending, 6);
      assert.equal(suspended.calibration.passes, 0);
      assert.equal(suspended.framing.qa, undefined);
      await studio.locator('#btnPipToggle').click();
      await studio.waitForFunction(() => !window.WsRigStudio.getStageDebug().rafActive);
      const resumed = await studio.evaluate(() => window.WsRigStudio.getStageDebug());
      assert.equal(resumed.calibration.framesPending, 0);
      assert.ok(resumed.framing.qa.pixelHeadroomPct > 0);
      assert.ok(Math.abs(resumed.framing.targetY - reference.targetY) < 0.0001);
      assert.ok(Math.abs(resumed.framing.avatarSinkY - reference.avatarSinkY) < 0.0001);
      await studio.close();
    }
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
})().catch(error => {
  console.error(error);
  process.exitCode = 1;
});
