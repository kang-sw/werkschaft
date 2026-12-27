const assert = require('node:assert/strict');
const { pathToFileURL } = require('node:url');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
(async () => {
  const browser = await chromium.launch();
  try {
    for (const theme of ['dark', 'light']) {
      const page = await browser.newPage({ viewport: { width: 1180, height: 850 } });
      await page.goto(pathToFileURL(process.argv[2]).href);
      await page.evaluate(value => document.documentElement.setAttribute('data-theme', value), theme);
      const pen = page.locator('.wb-entry.panel:not(.historical) .pfmention').first();
      const panel = page.locator('.wb-entry.panel:not(.historical) > .entry-panel').first();
      const isOpen = () => panel.evaluate(el => window.wbPanel.isOpen(el));
      const open = await isOpen();
      assert.equal(await panel.evaluate(el => el.contains(document.querySelector('.wb-entry.panel:not(.historical) .pfmention'))), true);
      await pen.click();
      assert.equal(await isOpen(), open);
      assert(await page.evaluate(() => BoardPopupComposer.shared().isOpen()));
      const target = await page.evaluate(() => BoardPopupComposer.shared().currentTarget().key);
      assert.match(target, /^panel:auth-profile:p1$/);
      await page.evaluate(() => {
        const popup = BoardPopupComposer.shared();
        popup.getTextarea().value = 'panel memo';
        popup.apply();
      });
      // Stream initialization retires the historical version from the live card.
      assert.equal(await panel.locator('.bpc-pending-pill').count(), 1);
      assert.equal(await page.evaluate(() => WsBoardNotes.topics()[0].topic), 'auth-profile#p1');
      await pen.click();
      assert.equal(await page.evaluate(() => BoardPopupComposer.shared().getValue()), 'panel memo');
      await page.evaluate(() => BoardPopupComposer.shared().discard());
      assert.equal(await page.locator('.bpc-pending-pill').count(), 0);
      await page.close();
    }
    console.log('panel note popup: dark/light, no fold toggle, save, reopen, discard passed');
  } finally { await browser.close(); }
})().catch(err => { console.error(err); process.exitCode = 1; });
