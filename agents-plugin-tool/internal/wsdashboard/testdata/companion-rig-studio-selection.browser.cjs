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

    const chipSelection = await selection();
    await page.locator('#studioAmbient').click();
    assert.equal(await page.locator('#studioContextPopover').isVisible(), true);
    await page.keyboard.press('Escape');
    assert.equal(await page.locator('#studioContextPopover').isVisible(), false);
    assert.deepEqual(await selection(), chipSelection, 'first Escape belongs to context chip');
    await page.keyboard.press('Escape');
    assert.equal((await selection()).kind, 'none', 'hidden context chip lets Escape clear selection');
    await ik.locator('.rsa-cue-title').first().click();
    // Dispatch on real focused Inspector controls, through pane then document.
    const title = ik.locator('.rsa-cue-title').first();
    const escape = () => page.evaluate(() => document.activeElement.dispatchEvent(
      new KeyboardEvent('keydown', {key:'Escape', code:'Escape', bubbles:true, cancelable:true})));
    await page.evaluate(() => {
      const input = document.createElement('input');
      input.id = 'escapeTextEntry';
      document.querySelector('#studioInspectorProperties').append(input);
      input.focus();
    });
    await escape();
    assert.equal((await selection()).kind, 'cue', 'text input owns Escape');
    await page.locator('#escapeTextEntry').evaluate(node => node.remove());
    await title.focus();
    await page.evaluate(() => {
      const modal = document.createElement('div');
      modal.id = 'escapeModal'; modal.className = 'rs-modal-scrim';
      document.body.append(modal);
    });
    await escape();
    assert.equal((await selection()).kind, 'cue', 'modal owns Escape');
    await page.locator('#escapeModal').evaluate(node => node.remove());
    await escape();
    assert.equal((await selection()).kind, 'none');
    assert.equal((await selection()).explicitNone, true);
    assert.equal(await page.locator('#studioInspectorPane').isVisible(), true, 'first Escape keeps Inspector open');
    await escape();
    assert.equal(await page.locator('#studioInspectorPane').isVisible(), false, 'second Escape closes Inspector');
    await page.locator('#btnInspectorToggle').click();
    await title.click();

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
    const sourceCue = (await selection()).cueKey;
    const beforeStep = await pill.textContent();
    await pill.evaluate(node => node.blur());
    await page.keyboard.press('Period');
    const playTime = await page.evaluate(() => window.WsRigStudio.getState().playTime);
    assert.ok(playTime > 0 && playTime < 1);
    assert.deepEqual((await selection()).cueKey, sourceCue, 'frame step stays in same cue group');
    assert.notEqual(await pill.textContent(), beforeStep);
    assert.ok((await pill.textContent()).includes(playTime.toFixed(2)), 'production seek refreshes actual target-time pill');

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
