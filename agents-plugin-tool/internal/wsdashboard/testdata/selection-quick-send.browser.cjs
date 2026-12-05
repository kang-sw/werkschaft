const assert=require('node:assert/strict');
const {chromium}=require(process.env.WS_PLAYWRIGHT_MODULE);
const [base]=process.argv.slice(2);
(async()=>{
 const browser=await chromium.launch({headless:true});
 try {
  const tab=await browser.newPage();
  tab.on('pageerror',e=>console.error('PAGE ERROR',e.stack));
  await tab.goto(base+'/s/livesession');
  const el=tab.locator('iframe.sframe.on');await el.waitFor({state:'visible'});
  const page=await(await el.elementHandle()).contentFrame();
  const quote=page.locator('#bcol').getByText('Selectable quote text').first();
  await quote.scrollIntoViewIfNeeded();await quote.click({clickCount:3});
  await page.locator('[data-wbsel-memo]').click();
  const input=page.locator('.bpc-flow .wsc-editor');await input.fill('quick memo');
  const req=tab.waitForRequest(r=>r.method()==='POST'&&r.url().endsWith('/message'));
  await input.press('Control+Shift+Enter');
  const body=(await req).postDataJSON();
  assert.match(body.text,/<wb:comment>quick memo<\/wb:comment>/);
  assert.equal((body.text.match(/<wb:selection>/g)||[]).length,1);
  await page.locator('.bpc-pop').waitFor({state:'hidden'});
  console.log('PASS popup Mod Shift Enter stages and sends');
 }finally{await browser.close();}
})().catch(e=>{console.error(e);process.exitCode=1;});
