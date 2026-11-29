// Run by TestCompanionNarrowEntryBrowser.
// Below 1600px the rail companion slot is hidden, so a compact tonal trigger
// stands in: it must be visible there, open the Companion Messenger cleanly with
// zero console/page errors, and disappear again on a wide viewport.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, shots] = process.argv.slice(2);

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1280, height: 800 }, colorScheme: 'dark' });
    await context.addInitScript(() => {
      if (self !== top) return;
      const workers = navigator.serviceWorker;
      if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error('No service workers in fixture'); };
    });
    const blocked = [];
    await context.route('**/*', route => {
      const url = new URL(route.request().url());
      if (url.origin !== base) { blocked.push(url.href); return route.abort(); }
      return route.continue();
    });
    const page = await context.newPage();
    const errors = [];
    const consoleErrors = [];
    const failedUrls = [];
    page.on('pageerror', e => errors.push(e.message));
    page.on('console', m => { if (m.type() === 'error') consoleErrors.push(m.text()); });
    page.on('response', r => { if (r.status() >= 400) failedUrls.push(r.status() + ' ' + r.url()); });

    await page.goto(base + '/s/livesession');
    await page.frameLocator('.sframe.on').locator('#grid').waitFor();
    await page.locator('#companion-narrow-entry').waitFor({ state: 'attached' });
    await page.waitForTimeout(300);

    const probe = () => page.evaluate(() => {
      const entry = document.querySelector('#companion-narrow-entry');
      const slot = document.querySelector('#rail-companion-slot');
      const pop = document.querySelector('#companion-messenger');
      const box = entry.getBoundingClientRect();
      const style = getComputedStyle(entry);
      const pbox = pop ? pop.getBoundingClientRect() : null;
      return {
        width: window.innerWidth,
        entryDisplay: style.display,
        entryBorder: style.borderTopWidth,
        entryBox: { left: box.left, top: box.top, width: box.width, height: box.height },
        slotDisplay: slot ? getComputedStyle(slot).display : 'missing',
        expanded: entry.getAttribute('aria-expanded'),
        label: entry.getAttribute('aria-label'),
        popupOpen: !!pop && !pop.classList.contains('is-closed') && pop.getAttribute('aria-hidden') !== 'true',
        brainSrc: pop?.querySelector('iframe.ws-cm-frame')?.getAttribute('src') || '',
        popupBox: pbox && { left: pbox.left, top: pbox.top, right: pbox.right, bottom: pbox.bottom }
      };
    });

    const narrow = await probe();
    assert.equal(narrow.slotDisplay, 'none', 'rail companion slot is hidden below 1600px');
    assert.equal(narrow.entryDisplay, 'grid', 'narrow entry is shown below 1600px');
    assert.equal(narrow.entryBorder, '0px', 'entry is borderless');
    assert.ok(narrow.entryBox.width >= 32 && narrow.entryBox.height >= 32, 'entry is a usable tap target');
    assert.ok(narrow.entryBox.left + narrow.entryBox.width <= narrow.width && narrow.entryBox.top + narrow.entryBox.height <= 800,
      'entry sits inside the viewport');
    assert.ok(narrow.label, 'entry has a localized label');
    assert.equal(narrow.popupOpen, false);
    if (shots) {
      fs.mkdirSync(shots, { recursive: true });
      await page.screenshot({ path: path.join(shots, 'narrow-entry-closed.png') });
    }

    await page.locator('#companion-narrow-entry').click();
    await page.locator('#companion-messenger:not(.is-closed)').waitFor();
    await page.waitForTimeout(300);
    const open = await probe();
    assert.equal(open.expanded, 'true', 'entry reports the open messenger');
    assert.equal(open.popupOpen, true, 'messenger popup opens');
    assert.equal(open.brainSrc, '/s/boardsession?frame=1&compact=1', 'the ready Brain frame is mounted');
    assert.ok(open.popupBox.left >= 0 && open.popupBox.top >= 0 && open.popupBox.right <= open.width && open.popupBox.bottom <= 800,
      'popup stays inside the viewport');
    assert.ok(open.popupBox.right <= open.entryBox.left, 'popup anchors beside the entry without covering it');
    if (shots) await page.screenshot({ path: path.join(shots, 'narrow-entry-open.png') });

    await page.locator('#companion-narrow-entry').click();
    await page.waitForFunction(() => document.querySelector('#companion-messenger').classList.contains('is-closed'));
    assert.equal((await probe()).expanded, 'false', 'second click closes the messenger');

    await page.setViewportSize({ width: 1680, height: 900 });
    await page.waitForTimeout(250);
    const wide = await probe();
    assert.equal(wide.entryDisplay, 'none', 'narrow entry is hidden on a wide viewport');

    // The fixture has no tracker store; that unrelated 404 is the only tolerated one.
    const appFailedUrls = failedUrls.filter(u => !u.includes('/tracker/stores'));
    const trackerMissing = failedUrls.length - appFailedUrls.length;
    const appConsoleErrors = consoleErrors.filter(msg =>
      !(trackerMissing > 0 && msg.includes('Failed to load resource') && msg.includes('404')));
    assert.deepEqual(blocked, [], 'no external requests left the daemon');
    assert.deepEqual(errors, [], 'zero page errors');
    assert.deepEqual(appFailedUrls, [], 'zero failed asset/companion requests');
    assert.deepEqual(appConsoleErrors, [], 'zero console errors');
    console.log('companion narrow-entry browser: ok', JSON.stringify({ narrow, open, wide, brainFrame: open.brainSrc }));
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exit(1); });
