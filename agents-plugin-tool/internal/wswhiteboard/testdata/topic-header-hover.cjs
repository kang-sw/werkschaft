const assert = require('node:assert/strict');
const fs = require('node:fs');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
(async () => {
 const browser = await chromium.launch({headless:true});
 try {
  for (const decorated of [false,true]) for (const touch of [false,true]) {
   const page = await browser.newPage({viewport:{width:1000,height:800},hasTouch:touch,isMobile:touch});
   await page.setContent(fs.readFileSync(process.argv[2],'utf8'));
   await page.evaluate(() => { window.wsT = k => k; document.documentElement.setAttribute('data-board-incarnation','1'); });
   await page.addScriptTag({content:fs.readFileSync(process.argv[3],'utf8')});
   if (decorated) await page.evaluate(() => {
    const actions = document.querySelector('.wb-tbar-actions');
    const pencil = actions.querySelector('.tnote-toggle');
    for (const cls of ['tpin','t-fold','t-raise','d-max']) {
     const b = document.createElement('button'); b.className = cls; b.textContent = 'x'; actions.insertBefore(b,pencil);
    }
    actions.querySelector('.wb-topic-audit').hidden = false;
   });
   const head = page.locator('.tophead').first(), actions = head.locator('.wb-tbar-actions'), toggle = head.locator('.wb-tbar-toggle');
   await page.mouse.move(990,790);
   const height = (await head.boundingBox()).height;
   assert.equal((await actions.boundingBox()).width,0);
   assert(await toggle.isVisible());
   async function expanded() {
    await page.waitForFunction(() => document.querySelector('.wb-tbar-actions').getBoundingClientRect().width > 30);
    await actions.evaluate(el => Promise.all(el.getAnimations().map(a=>a.finished)));
    assert.equal((await head.boundingBox()).height,height);
    if (decorated) assert((await actions.boundingBox()).width >= 220);
   }
   if (touch) {
    await toggle.tap(); await expanded();
    assert.equal(await toggle.getAttribute('aria-expanded'),'true');
    await toggle.tap();
    await page.waitForFunction(() => document.querySelector('.wb-tbar-actions').getBoundingClientRect().width === 0);
    assert.equal(await toggle.getAttribute('aria-expanded'),'false');
    await toggle.tap(); await expanded();
   } else {
    await head.hover(); await expanded();
    await page.mouse.move(990,790);
    await toggle.focus(); await expanded();
   }
   await head.locator('.wb-topic-close').click();
   await page.mouse.move(990,790);
   await expanded();
   assert.equal(await head.locator('.wb-topic-close').getAttribute('aria-expanded'),'true');
   await page.close();
  }
  console.log('topic header: collapsed, hover, focus, confirmation, touch, zero height delta passed');
 } finally { await browser.close(); }
})().catch(e=>{console.error(e);process.exit(1)});
