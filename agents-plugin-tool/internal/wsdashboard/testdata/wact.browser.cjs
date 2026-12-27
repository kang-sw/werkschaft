const assert = require('node:assert/strict');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base] = process.argv.slice(2);
assert(['127.0.0.1','localhost','[::1]'].includes(new URL(base).hostname));
assert.notEqual(new URL(base).port,'29417');
async function until(fn) {
  const end=Date.now()+12000;
  while(Date.now()<end) { if(await fn()) return; await new Promise(r=>setTimeout(r,25)); }
  assert.fail('condition timed out');
}
// Observation windows cover the production 150ms ack timer after a known click.
const observe = () => new Promise(r=>setTimeout(r,250));
(async()=>{
 const browser=await chromium.launch({headless:true});
 try {
  const context=await browser.newContext({viewport:{width:1300,height:1000}});
  context.setDefaultTimeout(12000);
  const host=await context.newPage(), pageErrors=[], consoleErrors=[];
  const trackErrors=p=>{
    p.on('pageerror',e=>pageErrors.push(e.message));
    p.on('response',r=>{if(r.status()>=400) console.log('HTTP',r.status(),r.url());});
    p.on('console',m=>{
      if(m.type()!=='error') return;
      const t=m.text();
      if(/ERR_BLOCKED_BY_LOCAL_NETWORK_ACCESS_CHECKS|access the `loopback` address space|Failed to load resource: net::ERR_FAILED/.test(t)) return;
      consoleErrors.push(t);
    });
  };
  trackErrors(host);
  await host.route('**/__wact-host',r=>r.fulfill({contentType:'text/html',body:`<!doctype html><iframe id="session" style="width:100%;height:950px"></iframe><script>
   window.calls=[]; window.mode=true;
   addEventListener('message',e=>{if(e.data?.wsShell==='ready') e.source.postMessage({wsShell:'shown',shown:true},location.origin); if(e.data?.wsHostAction!=='invoke') return;
    calls.push(e.data); if(mode!==null) e.source.postMessage({wsHostAction:'ack',requestId:e.data.requestId,handled:mode},location.origin);
   });</script>`}));
  await host.goto(base+'/__wact-host');
  await host.locator('#session').evaluate((n,url)=>n.src=url,base+'/s/wact?frame=1');
  const page=await (await host.locator('#session').elementHandle()).contentFrame();
  const button=page.locator('.fromlead span.wsact[role="button"][tabindex="0"][data-ws-act="demo.item.focus"]').first();
  await button.waitFor();await page.waitForLoadState("load");
  await host.evaluate(()=>document.querySelector('iframe').contentWindow.postMessage({wsShell:'shown',shown:true},location.origin));
  const narrowStyle=await page.addStyleTag({content:'.fromlead .bub {width:280px!important;max-width:280px!important}'});
  for(const theme of ['light','dark']) {
   await page.evaluate(t=>document.documentElement.setAttribute('data-theme',t),theme);
   const style=await button.evaluate(n=>{const s=getComputedStyle(n); return {display:s.display,dec:s.boxDecorationBreak||s.webkitBoxDecorationBreak,rects:n.getClientRects().length,overflow:n.closest('.bub').scrollWidth>n.closest('.bub').clientWidth};});
   assert.equal(style.display,'inline'); assert.equal(style.dec,'clone'); assert(style.rects>1,JSON.stringify(style)); assert.equal(style.overflow,false);
   assert(await button.locator('.wsact-ico').isVisible()); assert(await button.locator('.wsact-lbl').isVisible());
  }
  await narrowStyle.evaluate(n=>n.remove());
  assert.equal(await page.locator('[data-ws-act^="demo.forged"]').count(),0);
  assert.equal(await page.getByText('Forged Span',{exact:true}).getAttribute('role'),null);
  const toast=page.locator('.wstoast');
  async function count(){return host.evaluate(()=>calls.length);}
  await page.locator('#convo').evaluate(n=>{const s=document.createElement('div');s.id='__wact-spacer';s.style.height='1800px';n.appendChild(s);});
  const scrollTarget=await page.evaluate(()=>{
    const c=document.getElementById('convo'), d=document.scrollingElement;
    if(c && c.scrollHeight>c.clientHeight) return '#convo';
    if(d && d.scrollHeight>d.clientHeight) return 'document';
    return JSON.stringify({
      convo: c ? {sh:c.scrollHeight,ch:c.clientHeight,ov:getComputedStyle(c).overflowY,h:c.getBoundingClientRect().height} : null,
      doc: d ? {sh:d.scrollHeight,ch:d.clientHeight} : null,
      dgrid: document.querySelector('.dgrid')?.className || null
    });
  });
  assert(scrollTarget==='#convo' || scrollTarget==='document', 'scrollable container expected: '+scrollTarget);
  const getScrollTop=()=>page.evaluate(t=>t==='#convo'?document.getElementById('convo').scrollTop:document.scrollingElement.scrollTop, scrollTarget);
  for(const input of ['click','Enter','Space']) {
   const before=await count();
   await button.focus();
   const scroll=await getScrollTop();
   if(input==='click') await button.click(); else {await button.focus();await button.press(input);}
   await until(async()=>await count()===before+1);
   const payload=await host.evaluate(()=>calls.at(-1));
   assert.deepEqual(Object.keys(payload).sort(),['wsHostAction','requestId','action','params','label','rid'].sort());
   assert.equal(payload.wsHostAction,'invoke');assert.match(payload.requestId,/^wsact-\d+$/);
   assert.equal(payload.action,'demo.item.focus'); assert.deepEqual(payload.params,{item:'alpha'});
   assert.equal(payload.label,'Long wrappable inline action label for narrow panes');assert.equal(payload.rid,'wact');
   await observe(); assert.equal(await count(),before+1);
   if(input==='Space') assert.equal(await getScrollTop(),scroll);
   assert.equal(await toast.filter({hasText:/./}).isVisible(),false);
  }
  await page.locator('#__wact-spacer').evaluate(n=>n.remove());
  // Prevent the pointer default from collapsing the established selection.
  await button.evaluate(n=>{const r=document.createRange();r.selectNodeContents(n);getSelection().removeAllRanges();getSelection().addRange(r);n.addEventListener('mousedown',e=>e.preventDefault(),{once:true});});
  const before=await count();await button.click();await observe();assert.equal(await count(),before);assert.equal(await toast.isVisible(),false);
  await page.evaluate(()=>getSelection().removeAllRanges());
  const frameEl=page.locator('#r-entries iframe.doc-frame').first();
  await frameEl.waitFor();
  const frame=await (await frameEl.elementHandle()).contentFrame();
  const viewAct=frame.locator('span.wsact[role="button"][tabindex="0"][data-ws-act="demo.view.open"]');await viewAct.waitFor();
  assert.equal(await frame.locator('[data-ws-act^="demo.forged"]').count(),0);
  assert.equal(await frame.locator('[data-ws-act-trust]').count(),0);
  assert.equal(await frame.getByText('Forged Span',{exact:true}).getAttribute('role'),null);
  assert.equal(await frame.locator('[data-ws-act]').count(),1);
  assert.equal(await frameEl.getAttribute('src'),null);assert(await frameEl.getAttribute('sandbox'));
  await viewAct.click();await until(async()=>await count()===before+1);
  assert.deepEqual(await host.evaluate(()=>calls.at(-1).params),{panel:'panel1'});
  assert.equal(await host.evaluate(()=>calls.at(-1).action),'demo.view.open');
  await observe();assert.equal(await toast.isVisible(),false);
  const beforeKey=await count();
  await viewAct.focus();await viewAct.press('Enter');await until(async()=>await count()===beforeKey+1);
  assert.equal(await host.evaluate(()=>calls.at(-1).action),'demo.view.open');
  await observe();assert.equal(await count(),beforeKey+1);assert.equal(await toast.isVisible(),false);
  assert.equal(await page.locator('#r-board span.wsact[role="button"][tabindex="0"]').count(),0);
  // Known mounted board frame, valid source/key, forged message still cannot relay.
  await page.locator('#p1').evaluate(n=>window.wbPanel.setOpen(n,true));
  await page.locator('#p1').scrollIntoViewIfNeeded();
  const boardEl=page.locator('#r-board iframe.doc-frame').first();await boardEl.waitFor();
  const boardFrame=await (await boardEl.elementHandle()).contentFrame();
  const key=await boardEl.getAttribute('data-doc-key');
  const prior=await count();
  await boardFrame.evaluate(k=>parent.postMessage({wbDoc:'act',docKey:k,action:'demo.board.forged',params:{},label:'Forged'},'*'),key);
  await observe();assert.equal(await count(),prior);
  for(const mode of [false,null]) {
   await host.evaluate(m=>window.mode=m,mode);
   const reloadBtn=page.locator('.fromlead span.wsact[role="button"][tabindex="0"][data-ws-act="demo.item.focus"]').first();
   await reloadBtn.click();await until(()=>toast.isVisible());
   const text=await toast.innerText(); assert(text.trim());console.log('fallback',mode,text);
   // Reload the embedded frame to clear toast and pending state before the next scenario.
   await page.evaluate(()=>location.reload());
   await reloadBtn.waitFor();
   await page.waitForLoadState('load');
  }
  // Real dashboard shell (non-host parent sframe) triggers 150ms fallback toast.
  const shellPage=await context.newPage();
  trackErrors(shellPage);
  await shellPage.goto(base+'/s/wact');
  const sframe=shellPage.frameLocator('iframe.sframe').first();
  await sframe.locator('.fromlead span.wsact[role="button"][tabindex="0"]').first().click();
  await sframe.locator('.wstoast').waitFor({state:'visible'});
  // Top-level standalone page (window.parent === window) triggers immediate fallback toast.
  const standalone=await context.newPage();
  trackErrors(standalone);
  await standalone.route('**/s/wact?frame=1',async r=>{const resp=await r.fetch();const html=(await resp.text()).replace(' data-frame="1"','');await r.fulfill({response:resp,body:html});});
  await standalone.goto(base+'/s/wact?frame=1');
  assert.equal(await standalone.evaluate(()=>window.parent===window),true);
  await standalone.locator('.fromlead span.wsact[role="button"][tabindex="0"]').first().click();
  await standalone.locator('.wstoast').waitFor({state:'visible'});
  assert.deepEqual(pageErrors,[]);assert.deepEqual(consoleErrors,[]);console.log('PASS: wrapping, sanitization, activation, selection, host ack/fallback, opaque frame relay, board rejection, shell & standalone fallback; zero browser errors');
 } finally {await browser.close();}
})().catch(e=>{console.error(e);process.exit(1);});
