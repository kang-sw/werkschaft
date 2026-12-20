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
    // Positive visible sentinel first: the neighbouring delegation row
    // renders in the same Agents section, proving the panel loaded before
    // the deprecated-key absence assertions below.
    await row('agent.child_waiting_days').waitFor();
    assert.equal(await row('agent.child_waiting_days').count(), 1,
      'visible sentinel agent.child_waiting_days must render in Global Settings');
    assert.equal(await row('agent.tiny').count(), 0,
      'deprecated agent.tiny control must not render (6187)');
    assert.equal(await row('agent.tier_routing_dynamic_classifier').count(), 0,
      'deprecated agent.tier_routing_dynamic_classifier control must not render (6187)');
    assert.equal(await row('agent.user_message_pre_router').count(), 0,
      'retired global pre-router control must not render');

    const search = frame.locator('[data-settings-search]');
    await search.fill('agent.child_waiting_days');
    await frame.locator('[data-search-results]').waitFor();
    assert.equal(await frame.locator('[data-search-hit-key="agent.child_waiting_days"]').count(), 1,
      'visible sentinel agent.child_waiting_days must be searchable');
    await search.fill('agent.tiny');
    await frame.locator('[data-search-results]').waitFor();
    assert.equal(await frame.locator('[data-search-hit-key="agent.tiny"]').count(), 0,
      'deprecated agent.tiny must not be searchable');
    await search.fill('agent.tier_routing_dynamic_classifier');
    await frame.locator('[data-search-results]').waitFor();
    assert.equal(await frame.locator('[data-search-hit-key="agent.tier_routing_dynamic_classifier"]').count(), 0,
      'deprecated agent.tier_routing_dynamic_classifier must not be searchable');
    await search.fill('agent.user_message_pre_router');
    await frame.locator('[data-search-results]').waitFor();
    assert.equal(await frame.locator('[data-search-hit-key="agent.user_message_pre_router"]').count(), 0,
      'retired global pre-router control must not be searchable');
    assert.deepEqual(errors, []);
    console.log('PASS pre-router and deprecated tiny/classifier Settings controls retired; sentinel agent.child_waiting_days remains visible and searchable.');
  } finally {
    await browser.close();
  }
})().catch(error => {
  console.error(error);
  process.exitCode = 1;
});
