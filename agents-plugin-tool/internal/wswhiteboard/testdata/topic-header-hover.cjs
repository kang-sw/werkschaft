const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const boardAssets = path.join(__dirname, '../../wsdashboard/assets');
const {readAssetSource} = require('../../wsdashboard/testdata/asset-source.cjs');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
(async () => {
 const browser = await chromium.launch({headless:true});
 try {
  for (const width of [1000,420,245]) for (const decorated of [false,true]) for (const touch of [false,true]) {
   const page = await browser.newPage({viewport:{width:1000,height:800},hasTouch:touch,isMobile:touch});
   await page.setContent(fs.readFileSync(process.argv[2],'utf8'));
   await page.evaluate(() => { window.wsT = k => k; document.documentElement.setAttribute('data-board-incarnation','1'); });
   await page.addScriptTag({content:fs.readFileSync(process.argv[3],'utf8')});
   const stamp = page.locator('button.wb-topic-rubber-stamp');
   assert.equal(await stamp.count(), 1);
   assert.equal(await stamp.evaluate(b => b.hidden && getComputedStyle(b).display === 'none'), true, 'no composer registered');
   if (decorated) {
    await page.addStyleTag({content: readAssetSource('wsdashboard', 'dashboard-board.css')});
    const unit = fs.readFileSync(path.join(boardAssets, 'cards-unit.js'), 'utf8');
    const helpers = fs.readFileSync(path.join(boardAssets, 'cards.js'), 'utf8');
    // Exercise the production decoration prefix, before unrelated docking machinery.
    const decorateStart = unit.indexOf('    var head = child(sec, "tophead"');
    const decorateEnd = unit.indexOf('    var sizeVal = r && r.folded');
    assert.ok(decorateStart >= 0 && decorateEnd > decorateStart, 'cards decoration prefix markers');
    const decorate = unit.slice(decorateStart, decorateEnd);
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
    }, {decorate, child, ibtn});
    assert.equal(await page.locator('.wb-tbar-actions > button').count(), 7, 'five visible actions plus hidden stamp and minimize alternative; decoration is idempotent');
    assert.equal(await page.locator('.d-min').isVisible(), false);
   }
   if (width < 1000) await page.evaluate(width => {
    const topic = document.querySelector('.topic'); topic.classList.add('quiet'); topic.style.width = `${width}px`;
   }, width);
   const head = page.locator('.tophead').first(), actions = head.locator('.wb-tbar-actions'), toggle = head.locator('.wb-tbar-toggle');
   await page.mouse.move(990,790);
   const height = (await head.boundingBox()).height;
   assert.equal((await actions.boundingBox()).width,0);
   assert(await toggle.isVisible());
   async function expanded() {
    await page.waitForFunction(() => document.querySelector('.wb-tbar-actions').getBoundingClientRect().width > 30);
    await actions.evaluate(el => Promise.all(el.getAnimations().map(a=>a.finished)));
    assert.equal((await head.boundingBox()).height,height);
    if (decorated && width >= 420) assert((await actions.boundingBox()).width >= 140);
    const geometry = await head.evaluate(h => {
     const bar = h.querySelector('.tbar'), actionTray = h.querySelector('.wb-tbar-actions');
     const r = bar.getBoundingClientRect(), ar = actionTray.getBoundingClientRect();
     const buttons = [...actionTray.querySelectorAll('button')].filter(b => b.getBoundingClientRect().width && getComputedStyle(b).display !== 'none');
     actionTray.scrollLeft = 0;
     const first = buttons[0].getBoundingClientRect();
     actionTray.scrollLeft = actionTray.scrollWidth;
     const last = buttons[buttons.length - 1].getBoundingClientRect();
     return {barRight:r.right, actionLeft:ar.left, actionRight:ar.right, clientWidth:actionTray.clientWidth, scrollWidth:actionTray.scrollWidth, firstLeft:first.left, firstRight:first.right, lastLeft:last.left, lastRight:last.right};
    });
    assert(Math.abs(geometry.lastRight - geometry.barRight) <= 1, 'close sits at far right');
    assert.equal((await toggle.boundingBox()).width, 0);
    assert(geometry.firstLeft >= geometry.actionLeft - 0.5 && geometry.firstRight <= geometry.actionRight + 0.5, 'first visible action is reachable');
    if (width <= 245 && decorated) {

     assert(geometry.lastLeft >= geometry.actionLeft - 0.5 && geometry.lastRight <= geometry.actionRight + 0.5, 'last visible action is reachable after scrolling');
    }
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
    await page.touchscreen.tap(990,790);
    await page.waitForFunction(() => document.querySelector('.wb-tbar-actions').getBoundingClientRect().width === 0);
    await toggle.tap(); await expanded();

   } else {
    await head.hover(); await expanded();
    await page.mouse.move(990,790);
    await toggle.focus(); await expanded();
   }
   const close = head.locator('.wb-topic-close');
   await close.scrollIntoViewIfNeeded();
   await close.click({force:true});
   assert.equal(await close.getAttribute('aria-expanded'),'true', `close confirmation did not open at ${width}px decorated=${decorated} touch=${touch}`);
   assert.equal((await head.boundingBox()).height,height);
   await page.close();
  }
  const touchPage = await browser.newPage({hasTouch:true,isMobile:true});
  await touchPage.setContent('<div class="tophead"><button class="wb-tbar-toggle">‹</button></div>'.repeat(2));
  await touchPage.addScriptTag({content:fs.readFileSync(process.argv[3],'utf8')});
  const toggles = touchPage.locator('.wb-tbar-toggle');
  await toggles.nth(0).tap(); await toggles.nth(1).tap();
  assert.equal(await touchPage.locator('.wb-tbar-open').count(), 1);
  assert.equal(await toggles.nth(0).getAttribute('aria-expanded'), 'false');
  assert.equal(await toggles.nth(1).getAttribute('aria-expanded'), 'true');
  await touchPage.close();
  console.log('topic header: collapsed, hover, focus, confirmation, touch, zero height delta passed');
 } finally { await browser.close(); }
})().catch(e=>{console.error(e);process.exit(1)});
