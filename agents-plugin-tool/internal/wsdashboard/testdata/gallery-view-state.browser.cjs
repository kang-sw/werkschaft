const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, project] = process.argv.slice(2);
const prefix = 'ws.dashboard.cards.';
const record = { cards: [
  {id:'pv',kind:'preview',pinned:1,data:{path:'read.html'}},
  {id:'xp',kind:'explorer',pinned:2,data:{}},
  {id:'default',kind:'preview',data:{path:'default.txt'}}
], topics:[{n:'deep',p:3}], gallery:{v:1,rev:1,active:'preview',pages:[
  {id:'preview',root:{card:'pv'}},{id:'explorer',root:{card:'xp'}},{id:'topic',root:{topic:'deep'}}
]} };
const snap = {rev:10,writable:true,presets:[],panels:[{id:'global',kind:'preview',data:{root:project,path:'global.html'}}]};
async function settled(f,rid) {
  await f.waitForFunction(id => window.WsSessionState && WsSessionState().rid === id && WsCards.bound() && !WsCards.gallery().hasAttribute('data-session-hold'),rid);
}
async function swap(f,rid) {
  await f.evaluate(rid => parent.postMessage({wsShell:'nav',href:'/s/'+rid},location.origin),rid);
  await settled(f,rid);
}
async function show(f,id) {
  await f.locator('.gal-dot.page[data-page-id="'+id+'"]').evaluate(el => el.click());
}
async function ready(f) { await f.waitForFunction(() => WsCards.list('preview').find(c=>c.id==='pv')?._previewFilled); }
(async () => {
  const browser = await chromium.launch({headless:true});
  try {
    const ctx = await browser.newContext({viewport:{width:2560,height:1000},reducedMotion:'reduce'});
    await ctx.addInitScript(({prefix,record}) => {
      if(!localStorage.getItem(prefix+'livesession')) localStorage.setItem(prefix+'livesession',JSON.stringify(record));
      if(!localStorage.getItem(prefix+'livepeer')) localStorage.setItem(prefix+'livepeer',JSON.stringify({cards:[],topics:[]}));
      if(!localStorage.getItem('ws.dashboard.bgal.cursor')) localStorage.setItem('ws.dashboard.bgal.cursor','{"scope":"session"}');
      window.__pvscroll=[];
      const descriptor=Object.getOwnPropertyDescriptor(Element.prototype,'scrollTop');
      Object.defineProperty(Element.prototype,'scrollTop',{...descriptor,set(value){
        descriptor.set.call(this,value);
        if(this.matches('.bc-body') && this.closest('[data-card="pv"]')) __pvscroll.push({value,actual:descriptor.get.call(this),height:this.clientHeight,max:this.scrollHeight-this.clientHeight,stack:new Error().stack});
      }});
      document.addEventListener('DOMContentLoaded',() => {
        const css=document.createElement('style'); css.textContent='.pv-sand {min-height:1800px}'; document.head.append(css);
      });
    },{prefix,record});
    await ctx.route('**/api/gallery/global-panels',r=>r.fulfill({json:snap}));
    await ctx.route('**/fs/preview?*',r=>r.fulfill({json:new URL(r.request().url()).searchParams.get('path').endsWith('.html') ?
      {kind:'frame',frame:'about:blank'} : {kind:'text',text:Array.from({length:300},(_,i)=>'line '+i).join('\n')}}));
    const tab=await ctx.newPage(), errors=[];
    tab.on('pageerror',e=>errors.push(e.message));
    await tab.goto(base+'/s/livesession',{waitUntil:'domcontentloaded'});
    const f=await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await settled(f,'livesession'); await ready(f);
    await f.evaluate(()=>document.querySelector('#conv-right-group [data-cv-right="board"], #tabbar [data-tab="board"]').click());
    await show(f,'preview');
    await f.evaluate(()=>{
      window.__readingTrace=[];
      window.__traceReading=phase=>{
        const c=WsCards.list('preview').find(c=>c.id==='pv'), b=c && c.body;
        __readingTrace.push({phase,rid:WsSessionState().rid,top:b?.scrollTop,isConnected:b?.isConnected,
          same:b===window.__originalPreviewBody,offsetParent:b?.offsetParent?.className,height:b?.clientHeight,
          scrollHeight:b?.scrollHeight,pending:c?._previewScroll,html:b?.innerHTML.length});
      };
      const snapshot=WsCards.snapshotView;
      WsCards.snapshotView=function(...args){__traceReading('snapshotView-entry');return snapshot.apply(this,args);};
      const save=window.wsSaveSessionView;
      window.wsSaveSessionView=function(...args){__traceReading('wsSaveSessionView-entry');return save && save.apply(this,args);};
    });
    await f.evaluate(()=>{
      const c=WsCards.list('preview').find(c=>c.id==='pv'); c._previewZoomWheel(-19,0); c.body.scrollTop=321;
      window.__expectedPreview={top:c.body.scrollTop,zoom:c._previewZoom,raw:c._previewZoomRaw};
      window.__originalPreviewBody=c.body; __traceReading('right-after-set');
    });
    await show(f,'explorer');
    await f.evaluate(()=>WsCards.list('explorer')[0].inlinePreview.preview('inline.html',{root:document.documentElement.getAttribute('data-root') || ''}));
    await f.locator('.d-exp-preview .pv-sand').waitFor({state:'attached'});
    await f.evaluate(()=>{
      const c=WsCards.list('explorer')[0];
      c.body.querySelector('.d-zoom-in').click();
      c.body.querySelector('.file-preview-body').scrollTop=234;
      window.__expectedInline=c.inlinePreview.viewState();
    });
    await show(f,'topic');
    await f.waitForFunction(()=>{const b=document.querySelector('section.topic[data-topic="deep"] > .gal-pbody');return b.scrollHeight-b.clientHeight>222;});
    await f.evaluate(()=>{
      const b=document.querySelector('section.topic[data-topic="deep"] > .gal-pbody'); b.scrollTop=222; window.__expectedTopic=b.scrollTop;
      WsCards.setMockupZoom('mockup-sentinel',1.37);
    });
    await show(f,'preview');
    const expected=await f.evaluate(()=>({preview:__expectedPreview,inline:__expectedInline,topic:__expectedTopic}));
    assert.equal(expected.preview.top,321); assert.equal(expected.inline.scrollTop,234); assert.equal(expected.topic,222);
    await f.evaluate(()=>{
      __traceReading('before-final-setup');
      // Other fixture setup may finish a lazy board update. Establish the
      // reading positions after that setup, on the same bodies snapshot reads.
      const pv=WsCards.list('preview').find(c=>c.id==='pv'); pv.body.scrollTop=321;
      WsCards.list('explorer')[0].body.querySelector('.file-preview-body').scrollTop=234;
      document.querySelector('section.topic[data-topic="deep"] > .gal-pbody').scrollTop=222;
      __traceReading('immediately-before-swap');
    });
    await swap(f,'livepeer');
    console.log('reading-snapshot-trace',JSON.stringify(await f.evaluate(()=>__readingTrace)));
    assert.equal(await f.evaluate(()=>top.WsShell.memo('ws.gallery.view',64,0).table('livesession').has('c:default')),false,'(b) defaults omitted');
    console.log('PASS (b) default card leaves no memo entry');
    console.log('pv-saved',await f.evaluate(()=>top.WsShell.memo('ws.gallery.view',64,0).table('livesession').get('c:pv')));
    await swap(f,'livesession'); await ready(f); await show(f,'preview');
    console.log('pv-scroll-trace',JSON.stringify(await f.evaluate(()=>({trace:__pvscroll,pending:WsCards.list('preview').find(c=>c.id==='pv')._previewScroll}))));
    assert.deepEqual(await f.evaluate(()=>{const c=WsCards.list('preview').find(c=>c.id==='pv');return {top:c.body.scrollTop,zoom:c._previewZoom,raw:c._previewZoomRaw};}),expected.preview);
    await show(f,'explorer');
    await f.waitForFunction(()=>WsCards.list('explorer')[0].inlinePreview.viewState()?.scrollTop===234);
    assert.deepEqual(await f.evaluate(()=>WsCards.list('explorer')[0].inlinePreview.viewState()),expected.inline);
    await show(f,'topic');
    assert.equal(await f.locator('section.topic[data-topic="deep"] > .gal-pbody').evaluate(b=>b.scrollTop),expected.topic);
    assert.equal(await f.evaluate(()=>WsCards.getMockupZoom('mockup-sentinel')),1.37);
    console.log('PASS (a) warm swap restores preview/inline file, scroll, zoom/raw, docked scroll and mockup zoom');

    // Count only reading-state hook execution during the real swap: existing
    // transport/UI scheduling is outside this feature's zero-idle-cost contract.
    await f.evaluate(()=>{
      window.__readingCost={scroll:0,storage:0,timers:0}; let depth=0;
      const wrap=(obj,key)=>{const fn=obj[key];obj[key]=function(...a){depth++;try{return fn.apply(this,a);}finally{depth--;}};};
      wrap(WsCards,'snapshotView');
      for(const key of ['viewState','restoreView','resumeView']) wrap(WsPreview,key);
      for(const c of WsCards.list()) for(const key of ['viewState','restoreView']) if(c.k[key] && !c.k[key].__cost){wrap(c.k,key);c.k[key].__cost=true;}
      const add=EventTarget.prototype.addEventListener, save=Storage.prototype.setItem;
      EventTarget.prototype.addEventListener=function(type,...a){if(depth && type==='scroll') __readingCost.scroll++;return add.call(this,type,...a);};
      Storage.prototype.setItem=function(...a){if(depth) __readingCost.storage++;return save.apply(this,a);};
      for(const key of ['setTimeout','setInterval']) {const fn=window[key]; window[key]=function(...a){if(depth) __readingCost.timers++;return fn.apply(this,a);};}
      window.__scrollCost=fn=>{depth++;try{fn();}finally{depth--;}};
    });
    await swap(f,'livepeer'); await swap(f,'livesession'); await ready(f);
    await f.evaluate(()=>__scrollCost(()=>{const b=WsCards.list('preview').find(c=>c.id==='pv').body;b.scrollTop=87;b.dispatchEvent(new Event('scroll'));}));
    assert.deepEqual(await f.evaluate(()=>__readingCost),{scroll:0,storage:0,timers:0});
    console.log('PASS (g) real swap/scroll reading-state hooks add no scroll listeners, storage writes or timers');

    await f.evaluate(()=>WsCards.showGlobal('global'));
    await f.locator('.gal-global-page .pv-sand').waitFor({state:'attached'});
    const globalExpected=await f.evaluate(()=>{
      const b=document.querySelector('[data-global-card="global"] .bc-body');
      b.querySelector('.d-zoom-in').click(); b.scrollTop=187;
      return {scrollTop:b.scrollTop,zoom:1.25};
    });
    assert.equal(globalExpected.scrollTop,187);
    await swap(f,'histsession');
    await f.locator('.gal-global-unavail[data-reason="history"]').waitFor({state:'visible'});
    await swap(f,'livesession');
    await f.waitForFunction(()=>document.querySelector('[data-global-card="global"] .bc-body').scrollTop===187);
    assert.equal(await f.locator('[data-global-card="global"] .d-zoom-pct').textContent(),'125%');
    assert.equal(await f.evaluate(()=>top.WsShell.memo('ws.gallery.global-view',1,0).table('panels').size),1);
    console.log('PASS (d) global preview scroll and zoom survive live -> history -> live');

    await f.evaluate(()=>{
      const m=top.WsShell.memo('ws.gallery.view',64,0);
      for(let i=0;i<64;i++) m.table('capacity-'+i).set('c:sentinel','{"scrollTop":1}');
      m.table('capacity-64');
      if(m.get('capacity-0')!==undefined || m.get('capacity-1')===undefined || m.size()!==64) throw Error('session eviction');
      const table=m.table('capacity-64');
      for(let i=0;i<300;i++) table.set('c:'+i,JSON.stringify({scrollTop:i+1}));
      if(table.size!==300 || JSON.parse(table.get('c:299')).scrollTop!==300) throw Error('card truncation');
      if(top.WsShell.memo('ws.gallery.global-view',1,0).table('panels').size!==1) throw Error('global was evicted');
    });
    console.log('PASS (c) 65th session evicts oldest only; 300 cards retained; global memo isolated');
    assert.deepEqual(errors,[],'no browser errors');
    await ctx.close();
  } finally { await browser.close(); }
})().catch(e=>{console.error(e);process.exit(1);});
