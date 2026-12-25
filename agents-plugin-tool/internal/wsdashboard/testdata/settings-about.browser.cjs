"use strict";
// Run by TestSettingsAboutBrowser. /api/about and /api/about/notices are the
// production routes; only the harness-choice lookup is stubbed.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');

const [login, shots] = process.argv.slice(2);
const step = name => console.log('step: ' + name);

(async () => {
  if (shots) fs.mkdirSync(shots, { recursive: true });
  const browser = await chromium.launch({ headless: true });
  try {
    const page = await browser.newPage({
      viewport: { width: 1280, height: 1000 }, locale: 'en-US', reducedMotion: 'reduce', serviceWorkers: 'block',
    });
    applyDefaultTimeouts(page);
    const errors = [], aboutRequests = [];
    page.on('pageerror', error => errors.push(error.stack || error.message));
    page.on('request', request => {
      const url = new URL(request.url());
      if (url.pathname.startsWith('/api/about')) aboutRequests.push(url.pathname);
    });
    await page.route('**/support/choices', route => route.fulfill({ json: { harnesses: [] } }));
    step('login');
    await page.goto(login);
    const origin = new URL(page.url()).origin;
    const frame = page.frameLocator('#workflow-settings-card > iframe');

    // ?section=about deep-links to the About panel and renders identity.
    step('deep link');
    await page.goto(origin + '/settings?section=about');
    await frame.locator('[data-settings-section="about"][aria-current=true]').waitFor();
    step('identity');
    // Test binaries may carry no release version, so the pill can stay hidden.
    await frame.locator('[data-about-info] .about-name').waitFor();
    const info = await frame.locator('[data-about-info]').innerText();
    assert.match(info, /Werkschaft/);
    assert.match(info, /Apache-2\.0/);
    assert.equal(await frame.locator('[data-about-info] a.about-link').count(), 1, 'repository link renders');
    assert.deepEqual([...new Set(aboutRequests)], ['/api/about'], 'opening the section never fetches notices');
    if (shots) await page.screenshot({ path: path.join(shots, 'settings-about-dark.png') });

    // Notices load only on explicit expand.
    step('expand notices');
    await frame.locator('[data-about-notices-toggle]').click();
    const text = frame.locator('[data-about-notices-text]');
    await text.waitFor();
    const fullLength = await text.evaluate(el => el.textContent.length);
    assert.ok(fullLength > 1000, 'notices text rendered: ' + fullLength);
    assert.equal(aboutRequests.filter(p => p === '/api/about/notices').length, 1, 'notices fetched once on expand');
    assert.equal(await text.evaluate(el => getComputedStyle(el).userSelect), 'text', 'notices text is selectable');

    // The debounced filter narrows the text to matching blocks and updates the count.
    step('filter');
    const count = frame.locator('.about-count');
    const unfiltered = await count.innerText();
    await frame.locator('[data-about-filter]').fill('apache');
    await count.filter({ hasNotText: unfiltered }).waitFor();
    const filteredLength = await text.evaluate(el => el.textContent.length);
    assert.ok(filteredLength < fullLength, `filter narrows the text (${filteredLength} < ${fullLength})`);
    if (shots) await page.screenshot({ path: path.join(shots, 'settings-about-notices-dark.png') });

    // Leaving the section unmounts the panel.
    step('leave');
    await frame.locator('[data-settings-section="adapters"]').click();
    await frame.locator('[data-about-panel]').waitFor({ state: 'detached' });
    assert.deepEqual(errors, [], 'no page errors');
    console.log('about requests:', JSON.stringify(aboutRequests));
  } finally {
    await browser.close();
  }
})().catch(error => {
  console.error(error.stack || error);
  process.exit(1);
});
