const assert = require('node:assert/strict');
const fs = require('node:fs/promises');
const path = require('node:path');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, standalone] = process.argv.slice(2);
(async () => {
 const browser = await chromium.launch({headless:true});
 try {
  for (const live of [true, false]) {
   const tab = await browser.newPage({viewport:{width:1440,height:1000}});
   const errors=[]; tab.on('pageerror',e=>errors.push(e.message));
   await tab.goto(live ? base+'/s/livesession' : standalone);
   let page=tab;
   if(live) {
    const iframe=tab.locator('iframe.sframe.on'); await iframe.waitFor();
    page=await (await iframe.elementHandle()).contentFrame();
    await page.locator('#ctext + .wsc-editor').waitFor();
    if(!await page.locator('.tnote-toggle').first().isVisible()) await page.locator('#conv-right-group [data-cv-right="board"]').click();
   }
   if(live) await page.evaluate(()=>{const attach=WsVoiceInput.attachField;WsVoiceInput.attachField=function(el,opts){window.bpcVoiceCommit=opts.onVoiceCommitted;return attach(el,opts);};});
   const pop=page.locator('.bpc-pop'), editor=page.locator('.bpc-flow .wsc-editor, .bpc-flow textarea:visible').first();
   const close=()=>page.locator('.bpc-close').click();
   async function open(selector){await page.locator(selector).first().click(); await pop.waitFor({state:'visible'});assert.equal(await pop.count(),1);}
   async function shot(name){if(!live || !process.env.WS_BPC_SCREENSHOT_DIR)return;await fs.mkdir(process.env.WS_BPC_SCREENSHOT_DIR,{recursive:true});await tab.screenshot({path:path.join(process.env.WS_BPC_SCREENSHOT_DIR,name+'.png')});}
   await open('.tnote-toggle');
   assert.equal(await pop.getAttribute('data-has-text'),'0');
   if(!live)assert.equal(await pop.getAttribute('data-no-voice'),'1');
   await shot('live-empty');
   await editor.fill('preserved topic draft'); await shot('live-nonempty');
   await open('.card.policy[data-id] .note-toggle');
   assert.equal(await editor.inputValue().catch(()=>editor.textContent()),'');
   assert.match(await page.locator('.bpc-pending-pill').first().textContent(),/preserved topic draft/);
   await close(); await page.locator('.bpc-pending-pill').first().click();
   assert.match(await editor.inputValue().catch(()=>editor.textContent()),/preserved topic draft/);
   await close(); await shot('live-pending-pill');
   for(const selector of ['.arow[data-id] .note-toggle','.ckrow[data-id]:not([data-assumed]) .note-toggle','.ckrow[data-assumed] .note-toggle']){await open(selector);await close();}
   const row=page.locator('.ckrow[data-id="03"]'), no=row.locator('.no-toggle');
   await no.click(); await pop.waitFor({state:'visible'});assert.equal(await pop.getAttribute('data-kind'),'reject');
   await editor.fill('reason');await close();assert.equal(await row.locator('.bpc-pending-pill').count(),1);
   await row.locator('.bpc-pending-pill').click();await page.locator('.bpc-trash').click();
   assert.equal(await no.getAttribute('aria-pressed'),'true');assert.equal(await row.locator('.bpc-pending-pill').count(),0);
   await open('.ckrow[data-id="03"] .note-toggle');await editor.fill('plain check note');await no.click();
   assert.equal(await no.getAttribute('aria-pressed'),'false');await close();
   await open('.tnote-toggle');
   await page.locator('body').click({position:{x:2,y:2},force:true});assert.equal(await pop.isVisible(),true);
   assert.equal(await page.locator('.bpc-close.is-nudge').count(),1);
   if(live){
    assert.equal(await page.locator('.bpc-scroll > .bpc-flow .bpc-mic').isVisible(),true);
    await editor.fill(Array.from({length:24},(_,i)=>`Line ${i} long note`).join('\n'));
    await page.locator('.bpc-scroll').evaluate(e=>{e.scrollTop=0;});
    const before=await page.locator('.bpc-mic').evaluate(e=>e.getBoundingClientRect().top);
    await page.locator('.bpc-scroll').evaluate(e=>{e.scrollTop=e.scrollHeight;});
    const after=await page.locator('.bpc-mic').evaluate(e=>e.getBoundingClientRect().top);
    assert.ok(after<before-10); await shot('live-scroll');
    await editor.fill('dictated board note');
    await page.evaluate(()=>{window.bpcVoiceCommit('dictated board note');});
    await page.waitForFunction(()=>window.WsComposer.getVoiceInput());
    const sent=tab.waitForResponse(r=>r.url().endsWith('/s/livesession/message') && r.request().method()==='POST');
    await editor.press('Control+Shift+Enter');const response=await sent;
    assert.equal(response.request().postDataJSON().voiceInput,true);assert.equal(response.ok(),true, `${response.status()}: ${await response.text()}`);
    await page.locator('.vox-badge').first().waitFor();
    await tab.reload();const iframe=tab.locator('iframe.sframe.on');await iframe.waitFor();page=await(await iframe.elementHandle()).contentFrame();await page.locator('.vox-badge').first().waitFor();
   } else {
    await editor.fill('topic note');await close();
    const reply=await page.locator('#reply-text').inputValue();assert.match(reply,/<wb:answers>/);assert.match(reply,/3=\^plain check note/);assert.match(reply,/topic note/);
   }
   assert.deepEqual(errors,[]);await tab.close();
  }
  console.log('PASS board popup live and standalone acceptance');
 } finally {await browser.close();}
})().catch(e=>{console.error(e);process.exitCode=1;});
