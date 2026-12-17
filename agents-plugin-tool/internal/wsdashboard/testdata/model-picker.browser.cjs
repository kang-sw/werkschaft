// TestHireModelPickerBrowser runs against a real pending hire and a fake launcher.
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const { openModel, closedModel, option } = require('./model-picker-browser-helpers.cjs');
const [base, id, shots] = process.argv.slice(2);

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const page = await browser.newPage({ viewport: { width: 1440, height: 960 }, reducedMotion: 'reduce' });
    applyDefaultTimeouts(page);
    const errors = [];
    page.on('pageerror', err => { console.error(err); errors.push(err.message); });
    await page.route('**/support/choices', route => route.fulfill({ json: { harnesses: [{
      harness: 'claude', lead: true, available: true,
      models: [{ id: 'sonnet', display_name: 'Balanced' }],
      efforts: ['low', 'high'], permission_modes: ['auto', 'plan'],
    }] } }));
    await page.goto(base + '/s/boardsession');
    // The rail is hidden at this width. Its top-bar badge lists all requests.
    await page.locator('#d-hire-badge').click();
    await page.locator('.d-hire-q-row[data-hire-id="' + id + '"]').click();
    const modal = page.locator('.d-hire-modal');
    const rows = modal.locator('.d-hire-rows');
    const model = rows.locator('button.spsm.mono');
    const effort = rows.locator('select.spsm:has(option[value="high"])');
    const mode = rows.locator('select.spsm:has(option[value="plan"])');
    await mode.waitFor();
    assert.equal(await model.evaluate(el => el.value), 'suggested');
    const search = await openModel(page, model);
    const sonnet = option(page, 'sonnet');
    await sonnet.waitFor();
    assert.equal(await option(page, 'suggested').getAttribute('aria-selected'), 'true',
      'unadvertised request stays selected');
    if (shots) await page.screenshot({ path: path.join(shots, 'hire-model.png'), animations: 'disabled' });
    await page.keyboard.press('Escape');
    await closedModel(page, model);
    assert(await modal.isVisible(), 'Escape closes the model list only');

    await openModel(page, model);
    await search.fill('balanced');
    assert.equal(await search.getAttribute('aria-activedescendant'), await sonnet.getAttribute('id'));
    await search.press('Enter');
    await closedModel(page, model);
    assert.equal(await model.textContent(), 'Balanced');
    assert.match(await model.getAttribute('title'), /sonnet/);
    await effort.selectOption('high');
    await mode.selectOption('plan');
    await modal.locator('.d-hire-req.is-changed').waitFor();
    const [approval] = await Promise.all([
      page.waitForResponse(base + '/session-hire/' + id + '/approve'),
      modal.locator('.d-hire-approve').click(),
    ]);
    assert.equal(approval.status(), 200, await approval.text());
    await modal.waitFor({ state: 'detached' });
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
