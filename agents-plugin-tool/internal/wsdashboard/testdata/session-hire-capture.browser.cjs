// Run by TestSessionHireCaptureBrowser. argv: <base url> <shots dir> <root>.
// Frames: a-arrival, b-queue, c-modal (dark and light), d-toggle-*.
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, shots, root] = process.argv.slice(2);
const T = Date.now();
const iso = off => new Date(T + off * 1000).toISOString();
const prop = (id, requester, label, reason, created, expires) => ({
  id, requester, root, label, reason, recovery_context: 'Epic 261114-epic-ws-dashboard-file-explorer, phase 3. Owner approved (930) media preview; PDF was deferred. '.repeat(14),
  harness: 'claude', model: 'opus', effort: 'high', created_at: iso(created), expires_at: iso(expires), status: 'pending',
});
const REASON = 'Need a parallel session to spike PDF preview in the file explorer while I keep the multi-select work moving. Small, isolated, report by mail.';
(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const page = await browser.newPage({ viewport: { width: 1600, height: 980 } });
    page.on('pageerror', e => { console.error('pageerror', e.message); process.exitCode = 1; });
    await page.clock.install({ time: T });
    const seed = list => fetch(base + '/__hire-seed', { method: 'POST', body: JSON.stringify(list) }).then(r => { if (!r.ok) throw new Error('seed ' + r.status); });
    const shot = (name, loc) => (loc || page).screenshot({ path: path.join(shots, 'live-' + name + '.png') });
    await page.goto(base + '/s/boardsession');
    await page.waitForSelector('#rail .d-hire-root', { timeout: 8000 }).catch(async e => { await shot('debug'); console.log((await page.evaluate(() => document.title + '|' + (document.getElementById('rail') || document.body).outerHTML.slice(0, 1500)))); throw e; });
    await page.clock.runFor(2000);
    // (a) arrival: a new request appears after the page loaded.
    await seed([prop('hire-pdf', 'livesession', 'pdf preview spike', REASON, -139, 1661)]);
    await page.waitForSelector('.d-hire-ghost', { timeout: 15000 });
    await page.clock.runFor(1000);
    await page.waitForSelector('.d-hire-toast, [class*="hire-toast"]', { timeout: 5000 });
    await shot('a-arrival');
    // (b) queue: oldest first, one soon.
    await seed([
      prop('hire-notes', 'boardsession', 'release notes', 'Draft the 0.51 release notes from the merged tickets while the exec lane keeps shipping.', -1608, 192),
      prop('hire-i18n', 'livesession', 'i18n sweep', 'Fill the missing locale keys for the explorer strings across 11 tables.', -55, 1745),
    ]);
    await page.waitForFunction(() => document.querySelectorAll('.d-hire-ghost').length >= 3, null, { timeout: 15000 });
    await page.clock.runFor(9000);
    await page.click('.d-hire-chip[data-hire-open="livesession"]');
    await page.waitForSelector('.d-hire-queue');
    await shot('b-queue');
    // (c) modal from the queue, 2 of 3.
    await page.click('.d-hire-q-list > * >> nth=1');
    await page.waitForSelector('.d-hire-modal');
    await page.waitForTimeout(300);
    await shot('c-modal-dark');
    await page.evaluate(() => { document.documentElement.dataset.theme = 'light'; });
    await page.waitForTimeout(300);
    await shot('c-modal-light');
    await page.evaluate(() => { document.documentElement.dataset.theme = 'dark'; });
    await page.keyboard.press('Escape');
    await page.mouse.click(900, 600);
    // (d) root switch in the CLI lead row menu: enabled, then locked (hired / nested).
    const menu = async (rid, name) => {
      const row = page.locator('#rail .rs:has(a.rl[href="/s/' + rid + '"])');
      await row.hover();
      await row.locator('button[aria-haspopup="menu"]').first().click();
      await page.waitForSelector('.rpop .d-hire-mi');
      await page.waitForTimeout(400);
      await shot(name, page.locator('.rpop:has(.d-hire-mi)').first());
      await page.keyboard.press('Escape');
      await page.mouse.click(900, 600);
    };
    await menu('boardsession', 'd-toggle-enabled');
    // Locked: a session grouped under a requester answers locked:"nested" (the
    // fixture's rows are roots, so the response is stubbed for this frame).
    await page.route('**/s/livesession/hiring', route => route.fulfill({ contentType: 'application/json', body: JSON.stringify({ enabled: false, hired: false, locked: 'nested' }) }));
    await menu('livesession', 'd-toggle-locked-nested');
    console.log('ok');
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exit(1); });
