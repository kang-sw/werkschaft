const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
(async () => {
 const browser = await chromium.launch({headless:true});
 try {
  const tab = await browser.newPage({viewport:{width:420,height:800}});
  for (const compact of [false,true]) for (const board of [false,true]) {
   let page = tab;
   if(compact) {
    await tab.goto(process.argv[3] + '/s/livesession');
    await tab.evaluate(url => { document.body.innerHTML = ''; const frame=document.createElement('iframe'); frame.src=url; frame.style='width:100%;height:780px;border:0'; document.body.appendChild(frame); }, process.argv[3] + '/s/livesession?frame=1&compact=1');
    page = await (await tab.locator('iframe').elementHandle()).contentFrame();
   } else await page.goto(process.argv[2] + (board ? '/board' : '/plain'));
   await page.locator('#cattach').waitFor();
   for (const theme of ['dark','light']) for (const messenger of compact ? ['','butter','skyline','forest','mint','channel'] : ['']) {
    await page.evaluate(({theme,messenger}) => { document.documentElement.dataset.theme=theme; document.documentElement.dataset.cmTheme=messenger; },{theme,messenger});
    const result = await page.evaluate(() => {
     const box = e => { const r=e.getBoundingClientRect(); return {x:r.x,y:r.y,right:r.right,bottom:r.bottom,width:r.width,height:r.height}; };
     const attach=document.querySelector('#cattach'), foot=attach.closest('.cfoot');
     const wb=document.querySelector('#wbonly');
     return {attach:box(attach),foot:box(foot),wb:wb && box(wb),ctx:box(document.querySelector('.composer > [data-region="ctx"]')),send:box(document.querySelector('#csend')),row:box(document.querySelector('.crow')),inRow:!!attach.closest('.crow,.cacts'), hidden:foot.hidden, empty:foot.hasAttribute('data-cfoot-empty'), border:getComputedStyle(attach).borderTopWidth};
    });
    const label=JSON.stringify({compact,board,theme,messenger,result});
    assert.equal(result.inRow,false,label); assert.equal(result.hidden,false,label); assert.equal(result.empty,false,label);
    assert.equal(result.attach.width,24,label); assert.equal(result.attach.height,24,label); assert.equal(result.border,'0px',label);
    assert.ok(result.send.y >= result.row.y-1 && result.send.bottom <= result.row.bottom+1,label);
    if(compact) {
     assert.ok(result.wb === null || result.wb.width===0,label);
     assert.ok(result.ctx.x-result.attach.right >= 0 && result.ctx.x-result.attach.right <= 6,label);
    } else if(board) {
     assert.ok(Math.abs(result.wb.x-result.attach.right-3)<1,label);
    } else assert.ok(Math.abs(result.attach.right-result.foot.right)<1,label);
   }
  }
  console.log('PASS attachment geometry: board/plain non-hosted, dark/light, compact default/butter/skyline/forest/mint/channel; 24px, footer adjacency, send row containment');
 } finally { await browser.close(); }
})().catch(e=>{console.error(e);process.exit(1);});
