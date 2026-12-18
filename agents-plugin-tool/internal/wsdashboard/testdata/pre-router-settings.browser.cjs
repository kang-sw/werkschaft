const assert = require('node:assert/strict');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const [login] = process.argv.slice(2);

(async () => {
  const browser = await chromium.launch({headless: true});
  try {
    const page = await browser.newPage({viewport: {width: 1440, height: 960}, locale: 'en-US', reducedMotion: 'reduce'});
    const errors = [];
    page.on('pageerror', error => errors.push(error.message));
    await page.goto(login);
    const frame = page.frameLocator('#workflow-settings-card > iframe');
    const nav = frame.locator('[data-settings-section="agents"]');
    const row = key => frame.locator('[data-config-key="' + key + '"]');
    await nav.click();
    await nav.and(frame.locator('[aria-current="true"]')).waitFor();
    await row('agent.tiny').waitFor();
    assert.equal(await row('agent.tiny').count(), 1, 'agent.tiny must remain visible in Global Settings');
    assert.equal(await row('agent.user_message_pre_router').count(), 0,
      'retired global pre-router control must not render');

    const search = frame.locator('[data-settings-search]');
    await search.fill('agent.user_message_pre_router');
    await frame.locator('[data-search-results]').waitFor();
    assert.equal(await frame.locator('[data-search-hit-key="agent.user_message_pre_router"]').count(), 0,
      'retired global pre-router control must not be searchable');
    assert.deepEqual(errors, []);
    console.log('PASS pre-router global Settings control retired; agent.tiny remains visible.');
  } finally {
    await browser.close();
  }
})().catch(error => {
  console.error(error);
  process.exitCode = 1;
});
