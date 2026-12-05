const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const boardAssets = path.join(__dirname, '../../wsdashboard/assets');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
(async () => {
 const browser = await chromium.launch({headless:true});
 try {
  for (const narrow of [false,true]) for (const decorated of [false,true]) for (const touch of [false,true]) {
   const page = await browser.newPage({viewport:{width:1000,height:800},hasTouch:touch,isMobile:touch});
   await page.setContent(fs.readFileSync(process.argv[2],'utf8'));
   await page.evaluate(() => { window.wsT = k => k; document.documentElement.setAttribute('data-board-incarnation','1'); });
   await page.addScriptTag({content:fs.readFileSync(process.argv[3],'utf8')});
   if (decorated) {
    await page.addStyleTag({content: fs.readFileSync(path.join(boardAssets, 'dashboard-board.css'), 'utf8')});
    const unit = fs.readFileSync(path.join(boardAssets, 'cards-unit.js'), 'utf8');
    const helpers = fs.readFileSync(path.join(boardAssets, 'cards.js'), 'utf8');
    // Exercise the production decoration prefix, before unrelated docking machinery.
    const decorate = unit.slice(unit.indexOf('      var head ='), unit.indexOf('      if (auditUI)'));
    const child = unit.slice(unit.indexOf('  function child('), unit.indexOf('  // pinTopic'));
    const ibtn = helpers.slice(helpers.indexOf('  function ibtn('), helpers.indexOf('  function isCard('));
    await page.evaluate(({decorate, child, ibtn}) => {
     const doc = document, topics = {}, docked = () => false;
     const mk = (tag, cls) => {const el = doc.createElement(tag); el.className = cls; return el;};
     const licon = () => '<svg class="li" width="16" height="16"></svg>';
     const build = new Function('sec','topics','docked','mk','licon','wsT', child + ibtn + decorate);
     const sec = doc.querySelector('.topic');
     build(sec, topics, docked, mk, licon, window.wsT);
     build(sec, topics, docked, mk, licon, window.wsT);
     sec.querySelector('.wb-topic-audit').hidden = false;
    }, {decorate, child, ibtn});
    assert.equal(await page.locator('.wb-tbar-actions > button').count(), 9, 'eight visible actions plus hidden minimize alternative; decoration is idempotent');
    assert.equal(await page.locator('.d-min').isVisible(), false);
   }
   if (narrow) await page.evaluate(() => {
    const topic = document.querySelector('.topic'); topic.classList.add('quiet'); topic.style.width = '420px';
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
    const rows = await head.evaluate(h => {
     const bar = h.querySelector('.tbar'), r = bar.getBoundingClientRect();
     return [...bar.querySelectorAll('button')].filter(b => b.getBoundingClientRect().width && getComputedStyle(b).display !== 'none').every(b => {
      const box = b.getBoundingClientRect(); return box.top >= r.top && box.bottom <= r.bottom;
     });
    });
    assert(rows, 'every visible action stays within the single header row');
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
