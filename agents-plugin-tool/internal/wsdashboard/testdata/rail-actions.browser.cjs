const assert = require('node:assert/strict');
const fs = require('node:fs');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
(async () => {
 const browser = await chromium.launch({headless:true});
 try {
  const page = await browser.newPage();
  await page.goto('file://' + process.argv[2]);
  const add = page.locator('.rhd .radd');
  assert(await add.isVisible());
  assert(Number(await add.evaluate(e=>getComputedStyle(e).opacity))>0);
  assert(await add.locator('.lbl').evaluate(e=>e.getBoundingClientRect().width>40));
  const row=page.locator('.wthd').first(), button=row.locator('.rnew');
  assert(await button.isVisible());
  const width=await button.evaluate(e=>e.getBoundingClientRect().width);
  await button.hover();
  await page.waitForFunction(w=>document.querySelector('.wthd .rnew').getBoundingClientRect().width>w+20,width);
  assert(await row.evaluate(e=>e.querySelector('.r-config-gear').getBoundingClientRect().right<=e.querySelector('.rnew').getBoundingClientRect().left));
  await page.mouse.move(900,500);
  for (const [i,want] of ['', '1','99','99+','99+'].entries()) {
   const badges=page.locator('.wthd').nth(i).locator('.d-rfh-sub');
   assert.equal(await badges.count(),want?2:0);
   if(want) {assert.equal(await badges.first().innerText(),want);assert(await badges.first().isVisible());}
  }
  await page.locator('.rail').evaluate(e=>e.style.width='300px');
  await page.waitForFunction(()=>getComputedStyle(document.querySelector('.rhd .lbl')).display==='none');
  await page.locator('.rail').evaluate(e=>e.style.width='220px');
  const narrow=await row.evaluate(e=>{const w=s=>e.querySelector(s).getBoundingClientRect().width;return {wf:w('.wf'),br:w('.br'),shrink:Number(getComputedStyle(e.querySelector('.wf')).flexShrink)>Number(getComputedStyle(e.querySelector('.br')).flexShrink)};});
  assert(narrow.shrink);assert(narrow.wf<2, JSON.stringify(narrow));assert(narrow.br>10);
  await page.locator('.rail').evaluate(e=>e.style.width='500px');
  await page.waitForFunction(()=>getComputedStyle(document.querySelector('.rhd .lbl')).display!=='none');
  const labels = JSON.parse(fs.readFileSync(process.argv[3], 'utf8'));
  assert.equal(Object.keys(labels).length, 11);
  for (const [locale, label] of Object.entries(labels)) {
   await button.locator('.d-rnew-text').evaluate((e,text)=>e.textContent=text,label);
   for (const mode of ['hover', 'focus']) {
    await page.mouse.move(900,500);
    await button.evaluate(e=>e.blur());
    await page.waitForFunction(()=>document.querySelector('.wthd .rnew .lbl').getBoundingClientRect().width<1);
    if (mode==='hover') await button.hover();
    else { await row.locator('.r-config-gear').focus(); await page.keyboard.press('Tab'); assert(await button.evaluate(e=>e===document.activeElement && e.matches(':focus-visible'))); }
    await page.waitForFunction(()=>{
     const b=document.querySelector('.wthd .rnew'), l=b.querySelector('.lbl'), t=l.firstElementChild;
     return getComputedStyle(l).opacity==='1' && t.clientWidth>0 && t.scrollWidth<=t.clientWidth && l.scrollWidth<=l.clientWidth && b.scrollWidth<=b.clientWidth;
    });
    console.log(`PASS: ${locale} ${mode}: complete label "${label}"`);
   }
  }
  console.log('PASS: always-visible actions, hover expansion, left gear, shrink priority, 300px container collapse, 0/1/99/100/250 badges');
 } finally {await browser.close();}
})().catch(e=>{console.error(e);process.exit(1)});
