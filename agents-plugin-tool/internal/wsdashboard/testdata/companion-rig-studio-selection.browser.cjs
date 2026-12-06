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
  const selection = () => page.evaluate(() => window.WsCompanion._rigStudio.author.getSelection());
  const debug = () => page.evaluate(() => window.WsRigStudio.getStageDebug());
  const draft = () => page.evaluate(() => window.WsCompanion._rigStudio.author.getDraftPoseState());
  try {
    await page.goto(base + '/companion/studio?pack=' + pack);
    await page.waitForFunction(() => window.WsRigStudio?.getStageDebug()?.ready && document.querySelector('#vpLoading').hidden);
    await page.locator('[data-deck-key="selection"]').click();
    await page.waitForFunction(() => window.WsRigStudio.getState().selectedKey === 'selection');
    await page.locator('#btnViewMenu').click();
    assert.equal(await page.locator('#segModes, #popView [data-mode]').count(), 0);
    await page.keyboard.press('Escape');
    await page.locator('#btnInspectorToggle').click();
    const ik = page.locator('#studioInspectorProperties .rsa-cue[data-op="ik"]');
    await ik.locator('.rsa-cue-title').first().click();
    await page.waitForFunction(() => window.WsRigStudio.getStageDebug().poleHandle.visible);
    assert.equal(await page.locator('#stripIdentity').textContent(), 'ik:hand_l');
    assert.equal(await page.locator('#stripSlot').isVisible(), true);
    assert.equal((await debug()).tetherVisible, true);
    await page.locator('[data-strip-slot="pole"]').click();
    assert.equal((await selection()).slot, 'pole');
    assert.equal((await debug()).attachedGizmo, 'pole');
    const target = (await debug()).targetScreen;
    await page.mouse.click(target.x, target.y);
    await page.waitForFunction(() => window.WsCompanion._rigStudio.author.getSelection().slot === 'target');
    assert.equal((await debug()).attachedGizmo, 'target');
    await ik.locator('.rsa-cue-chev').click();
    const labels = await ik.locator('.rsa-number').evaluateAll(nodes => nodes.map(n => ({label:n.querySelector('.rsa-number-label').textContent,title:n.title})));
    for (const label of ['X','Y','Z','Rx','Ry','Rz']) {
      const chip = labels.find(n => n.label === label + (label.startsWith('R') ? ' (°)' : ' (m)'));
      assert.ok(chip && chip.title.includes('steps'), JSON.stringify(labels));
    }
    const pill = page.locator('#stripEditTarget');
    assert.match(await pill.textContent(), /Source @ t=/);
    await pill.click(); assert.match(await pill.textContent(), /New key @ t=/);
    await pill.click(); assert.match(await pill.textContent(), /Source @ t=/);
    await page.locator('#studioInspectorProperties .rsa-cue[data-op="prop"] .rsa-cue-title').first().click();
    await page.locator('[data-strip-mode="translate"]').click();
    await page.keyboard.press('e');
    assert.equal((await debug()).tcMode, 'rotate');
    // Real pointer drags across the projected rotation rings. Try several ring
    // radii because the fixture's framing changes with the Chromium viewport.
    let dirty = false;
    for (const radius of [65,80,95,110,125,45]) {
      const p = (await debug()).targetScreen;
      await page.mouse.move(p.x + radius, p.y);
      await page.mouse.down();
      await page.mouse.move(p.x + radius * 0.7, p.y - radius * 0.7, {steps:12});
      await page.mouse.up();
      dirty = (await draft()).dirty;
      if (dirty) break;
    }
    const changed = await draft();
    assert.ok(dirty && changed.deltas.some(d => d.path.includes('/rot/') && d.after !== d.before), JSON.stringify(changed));
    await page.keyboard.press('Escape');
    const cleared = await selection();
    assert.equal(cleared.kind, 'none'); assert.equal(cleared.explicitNone, true);
    assert.equal((await debug()).attachedGizmo, null);
    assert.deepEqual(await draft(), changed, 'Escape preserves rotation draft');
    assert.equal(await page.locator('#studioDrawer').isVisible(), true);
    console.log('PASS selection/pole pointer pick, real rotation ring drag, Escape draft preservation, semantic labels and target-time pill');
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
