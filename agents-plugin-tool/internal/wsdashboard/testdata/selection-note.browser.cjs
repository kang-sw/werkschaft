// Real Chromium selection action and protected popup acceptance.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, updates] = process.argv.slice(2);
(async () => {
 const browser = await chromium.launch({headless:true});
 try {
  for (const width of [1440, 430]) {
   if (updates) await fetch(updates+'?reset=1');
   const context = await browser.newContext({viewport:{width,height:900},locale:'en-US'});
   const tab = await context.newPage(), errors=[];
   tab.on('pageerror',e=>console.error('PAGE ERROR',e.stack));
   tab.on('console',m=>{if(m.type()==='error')console.error('CONSOLE',m.text());});
   tab.on('pageerror',e=>errors.push(e.message));
   await tab.goto(base+'/s/livesession');
   const frameEl=tab.locator('iframe.sframe.on'); await frameEl.waitFor({state:'visible'});
   const page=await (await frameEl.elementHandle()).contentFrame();
   await page.locator('#ctext + .wsc-editor').waitFor();
   const quote=page.locator('#quote-first');
   if (!(await quote.isVisible())) await page.locator('#conv-right-group [data-cv-right="board"]').click();
   async function select() {
    await quote.scrollIntoViewIfNeeded();
    await quote.evaluate(el=>{const r=document.createRange();r.selectNodeContents(el);getSelection().removeAllRanges();getSelection().addRange(r);});
    await page.locator('.wbsel-chip').waitFor({state:'visible'});
   }
   const pop=page.locator('.bpc-pop'), input=page.locator('.bpc-flow .wsc-editor');
   const bundles=page.locator('#ctext + .wsc-editor .wsc-mention');
   await select();
   assert.equal(await pop.isVisible(),false,'copy selection does not open popup');
   await tab.keyboard.press('Control+c');
   assert.equal(await bundles.count(),0);
   await page.locator('[data-wbsel-quote]').click();
   assert.equal(await bundles.count(),1,'Quote attaches immediately');
   await select(); await page.locator('[data-wbsel-memo]').click();
   await input.waitFor({state:'visible'});
   await page.locator('.bpc-close').click();
   assert.equal(await bundles.count(),1,'untouched new close adds nothing');
   await select(); await page.locator('[data-wbsel-memo]').click();
   await input.fill('saved memo 한글');
   await page.locator('body').click({position:{x:2,y:2},force:true});
   assert.equal(await pop.isVisible(),true,'outside click preserves editor');
   assert.equal(await bundles.count(),1,'memo stays local until staged');
   await input.press('Control+Enter');
   await pop.waitFor({state:'hidden'});
   assert.equal(await bundles.count(),2,'Mod Enter stages');
   if (!(await bundles.last().isVisible())) await page.locator('#conv-sys-group [data-tab-id="main"]').click();
   await bundles.last().click();
   await input.waitFor({state:'visible'});
   assert.equal(await input.textContent(),'saved memo 한글');
   await page.locator('.bpc-trash').click();
   const data=await bundles.last().getAttribute('data-wsc-payload');
   assert.equal(JSON.parse(data).selection.comment,'','trash retains quote');
   assert.deepEqual(errors,[]);
   await context.close();
  }
  console.log('PASS selection Quote/Memo, copy, Option C, outside protection and stage chord');
 } finally {await browser.close();}
})().catch(e=>{console.error(e);process.exitCode=1;});
