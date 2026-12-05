const assert = require('node:assert/strict');
const fs = require('node:fs');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
(async () => {
 const browser = await chromium.launch({headless:true});
 try {
  const page = await browser.newPage();
  await page.setContent(fs.readFileSync(process.argv[2], 'utf8'));
  for (const name of ['plain','badge']) {
   const topic = page.locator(`.topic[data-topic="${name}"]`), icon = topic.locator('.tbar > .topic-state');
   const body = topic.locator('.topic-stream');
   await body.waitFor({state:'visible'});
   async function state(folded) {
    assert.equal(await topic.getAttribute('data-size'), folded ? 'fold' : 'base');
    assert.equal(await icon.getAttribute('aria-expanded'), String(!folded));
    assert.equal(await body.isVisible(), !folded);
   }
   await icon.click(); await state(true);
   await icon.click(); await state(false);
   await icon.focus(); await page.keyboard.press('Enter'); await state(true);
   await page.keyboard.press('Space'); await state(false);
  }
  // Dashboard-owned topics are left entirely to cards-mount/foldUnit.
  const owned = page.locator('.topic[data-topic="badge"]');
  await owned.evaluate(n => n.setAttribute('data-wb-fold-owner','dashboard'));
  await owned.locator('.topic-state').click();
  assert.equal(await owned.getAttribute('data-size'), 'base');
  console.log('PASS standalone script assembly: plain/state click, Enter/Space, aria, body visibility and dashboard ownership');
 } finally { await browser.close(); }
})().catch(e => {console.error(e);process.exit(1);});
