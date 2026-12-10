const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, project] = process.argv.slice(2);
const prefix = 'ws.dashboard.cards.';
const readingContexts = new WeakSet();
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
  // History/live fallback navigates this frame, so rebind the range fixture too.
  if (readingContexts.has(f.page().context())) await f.evaluate(() => {
    if (document.getElementById('reading-fixture')) return;
    const css=document.createElement('style');css.id='reading-fixture';
    // Consecutive fixture logs fold into one system-run row, so give the deep
    // topic stream real height independently of history folding.
    css.textContent='.pv-sand {min-height:1800px} section.topic[data-topic="deep"] .topic-stream {min-height:1800px}';document.head.append(css);
  });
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
    readingContexts.add(ctx);
    await ctx.addInitScript(({prefix,record}) => {
      // Context init also runs in sandboxed document frames; only host frames own storage.
      try { void localStorage; } catch { return; }
      if(!localStorage.getItem(prefix+'livesession')) localStorage.setItem(prefix+'livesession',JSON.stringify(record));
      if(!localStorage.getItem(prefix+'livepeer')) localStorage.setItem(prefix+'livepeer',JSON.stringify({cards:[],topics:[]}));
      if(!localStorage.getItem('ws.dashboard.bgal.cursor')) localStorage.setItem('ws.dashboard.bgal.cursor','{"scope":"session"}');
    },{prefix,record});
    await ctx.route('**/api/gallery/global-panels',r=>r.fulfill({json:snap}));
    await ctx.route('**/fs/preview?*',r=>r.fulfill({json:new URL(r.request().url()).searchParams.get('path').endsWith('.html') ?
      {kind:'frame',frame:'about:blank'} : {kind:'text',text:Array.from({length:300},(_,i)=>'line '+i).join('\n')}}));
    const tab=await ctx.newPage(), errors=[];
    tab.on('pageerror',e=>errors.push(e.message));
    await tab.goto(base+'/s/livesession',{waitUntil:'domcontentloaded'});
    const f=await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();
    try { await settled(f,'livesession'); }
    catch(e) { console.log('initial-mount-failure',JSON.stringify(await f.evaluate(()=>({state:window.WsSessionState && WsSessionState(),cards:!!window.WsCards,store:!!window.WsCardScrollStore,hold:window.WsCards && WsCards.bound() && WsCards.gallery().hasAttribute('data-session-hold')}))),errors);throw e; }
    await ready(f);
    await f.evaluate(()=>document.querySelector('#conv-right-group [data-cv-right="board"], #tabbar [data-tab="board"]').click());
    await show(f,'preview');
    await f.evaluate(()=>{
      const c=WsCards.list('preview').find(c=>c.id==='pv'); c._previewZoomWheel(-19,0); c.body.scrollTop=321;
      window.__expectedPreview={top:c.body.scrollTop,zoom:c._previewZoom,raw:c._previewZoomRaw};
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
    try { await f.waitForFunction(()=>{const b=document.querySelector('section.topic[data-topic="deep"] > .gal-pbody');return b.scrollHeight-b.clientHeight>222;}); }
    catch(e) {
      console.log('topic-range-failure',JSON.stringify(await f.evaluate(()=>{const b=document.querySelector('section.topic[data-topic="deep"] > .gal-pbody');return {height:b.clientHeight,scrollHeight:b.scrollHeight,section:b.parentNode.outerHTML.slice(0,1200)};})),errors);
      throw e;
    }
    await f.evaluate(()=>{
      const b=document.querySelector('section.topic[data-topic="deep"] > .gal-pbody'); b.scrollTop=222; window.__expectedTopic=b.scrollTop;
      WsCards.setMockupZoom('mockup-sentinel',1.37);
    });
    await show(f,'preview');
    const expected=await f.evaluate(()=>({preview:__expectedPreview,inline:__expectedInline,topic:__expectedTopic}));
    assert.equal(expected.preview.top,321); assert.equal(expected.inline.scrollTop,234); assert.equal(expected.topic,222);
    try { await f.waitForFunction(()=>WsCards.list('preview').find(c=>c.id==='pv').body.scrollTop===321); }
    catch(e) {
      console.log('page-back-failure',JSON.stringify(await f.evaluate(()=>{const c=WsCards.list('preview').find(c=>c.id==='pv'),b=c.body;return {pending:c._previewScroll,memo:top.WsCardScrollStore.get(top.WsCardScrollStore.scope('livesession')+'c:pv'),top:b.scrollTop,height:b.clientHeight,scrollHeight:b.scrollHeight,selfVisible:b.checkVisibility({contentVisibilityAuto:true}),childVisible:b.firstElementChild.checkVisibility({contentVisibilityAuto:true})};})));
      throw e;
    }
    console.log('PASS in-session page-away/page-back preserves preview scroll');
    await swap(f,'livepeer');
    assert.equal(await f.evaluate(()=>top.WsCardScrollStore.has(top.WsCardScrollStore.scope('livesession')+'c:default')),false,'(b) defaults omitted');
    console.log('PASS (b) default card leaves no memo entry');
    await swap(f,'livesession'); await ready(f); await show(f,'preview');
    assert.deepEqual(await f.evaluate(()=>{const c=WsCards.list('preview').find(c=>c.id==='pv');return {top:c.body.scrollTop,zoom:c._previewZoom,raw:c._previewZoomRaw};}),expected.preview);
    await show(f,'explorer');
    try { await f.waitForFunction(()=>WsCards.list('explorer')[0].inlinePreview.viewState()?.scrollTop===234); }
    catch(e) {
      console.log('inline-restore-failure',JSON.stringify(await f.evaluate(()=>{const c=WsCards.list('explorer')[0];return {pending:c._inlineView,state:c.inlinePreview.viewState(),docked:WsCards.isDocked(c.el),memo:top.WsCardScrollStore.get(top.WsCardScrollStore.scope('livesession')+'c:xp'),previews:WsCards.list('preview').map(c=>c.data)};})));
      throw e;
    }
    assert.deepEqual(await f.evaluate(()=>WsCards.list('explorer')[0].inlinePreview.viewState()),expected.inline);
    await show(f,'topic');
    try { await f.waitForFunction(()=>document.querySelector('section.topic[data-topic="deep"] > .gal-pbody').scrollTop===222); }
    catch(e) {
      console.log('topic-restore-failure',JSON.stringify(await f.evaluate(()=>{const b=document.querySelector('section.topic[data-topic="deep"] > .gal-pbody');return {memo:top.WsCardScrollStore.get(top.WsCardScrollStore.scope('livesession')+'p:t:deep'),top:b.scrollTop,height:b.clientHeight,scrollHeight:b.scrollHeight,section:b.parentNode.outerHTML.slice(0,800)};})));
      throw e;
    }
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
    try { await f.waitForFunction(()=>document.querySelector('[data-global-card="global"] .bc-body').scrollTop===187); }
    catch(e) {
      console.log('global-restore-failure',JSON.stringify(await f.evaluate(()=>{const b=document.querySelector('[data-global-card="global"] .bc-body');return {memo:top.WsCardScrollStore.get(top.WsCardScrollStore.scope(null)+'c:global'),top:b.scrollTop,height:b.clientHeight,scrollHeight:b.scrollHeight,live:WsCards.viewLive(b),visibility:getComputedStyle(b).contentVisibility};})));
      throw e;
    }
    assert.equal(await f.locator('[data-global-card="global"] .d-zoom-pct').textContent(),'125%');
    assert.equal(await f.evaluate(()=>top.WsCardScrollStore.keys(top.WsCardScrollStore.scope(null)).length),1);
    console.log('PASS (d) global preview scroll and zoom survive live -> history -> live');

    await f.evaluate(()=>{
      const m=top.WsShell.memo('ws.gallery.view',64,0);
      for(let i=0;i<64;i++) m.table('capacity-'+i).set('c:sentinel','{"scrollTop":1}');
      m.table('capacity-64');
      if(m.get('capacity-0')!==undefined || m.get('capacity-1')===undefined || m.size()!==64) throw Error('session eviction');
      const table=m.table('capacity-64');
      for(let i=0;i<300;i++) table.set('c:'+i,JSON.stringify({scrollTop:i+1}));
      if(table.size!==300 || JSON.parse(table.get('c:299')).scrollTop!==300) throw Error('card truncation');
      if(top.WsCardScrollStore.keys(top.WsCardScrollStore.scope(null)).length!==1) throw Error('global was evicted');
    });
    console.log('PASS (c) 65th session evicts oldest only; 300 cards retained; global memo isolated');
    assert.deepEqual(errors,[],'no browser errors');
    console.log('PASS GalleryViewStateBrowser (a,b,c,d,g); skipped=0');
    await ctx.close();
    await persistenceAndCache(browser);
  } finally { await browser.close(); }
})().catch(e=>{console.error(e);process.exit(1);});

async function persistenceAndCache(browser) {
  const ctx=await browser.newContext({viewport:{width:2560,height:1000},reducedMotion:'reduce'});
  const seed={...record,cards:[record.cards[0],{id:'text',kind:'preview',data:{path:'cache.txt'}}]};
  await ctx.addInitScript(({prefix,seed})=>{
    try { void localStorage; } catch { return; }
    if(!localStorage.getItem(prefix+'livesession')) localStorage.setItem(prefix+'livesession',JSON.stringify(seed));
    if(!localStorage.getItem(prefix+'livepeer')) localStorage.setItem(prefix+'livepeer','{"cards":[],"topics":[]}');
    if(!localStorage.getItem('ws.dashboard.bgal.cursor')) localStorage.setItem('ws.dashboard.bgal.cursor','{"scope":"session"}');
  },{prefix,seed});
  const api=base+'/api/gallery/global-panels';
  const add=await ctx.request.post(api,{headers:{Origin:base},data:{action:'add',id:'gp-zoom',kind:'preview',data:{root:project,path:'zoom.html'}}});
  assert.equal(add.status(),200,await add.text());
  let hold=false, pending=[], serial=0;
  const text=()=>({kind:'text',text:'cached answer '+serial+'\n'+'long line\n'.repeat(300)});
  await ctx.route('**/fs/preview?*',async r=>{
    const p=new URL(r.request().url()).searchParams.get('path');
    if(p==='cache.txt' && hold) { pending.push(r); return; }
    await r.fulfill({json:p.endsWith('.html') ? {kind:'frame',frame:'about:blank',ttl:600} : text()});
  });
  const tab=await ctx.newPage(), errors=[];
  tab.on('pageerror',e=>errors.push(e.message));
  async function cold() {
    await tab.goto(base+'/s/livesession',{waitUntil:'domcontentloaded'});
    const f=await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await settled(f,'livesession'); await ready(f);
    await f.evaluate(()=>document.querySelector('#conv-right-group [data-cv-right="board"], #tabbar [data-tab="board"]').click());
    return f;
  }
  let f=await cold(); await show(f,'preview');
  await f.evaluate(()=>WsCards.list('preview').find(c=>c.id==='pv').body.querySelector('.d-zoom-in').click());
  assert.equal(await f.evaluate(()=>JSON.parse(localStorage.getItem('ws.dashboard.cards.livesession')).cards.find(c=>c.id==='pv').data.zoom),1.25);
  await f.evaluate(()=>WsCards.showGlobal('gp-zoom'));
  await f.locator('[data-global-card="gp-zoom"] .d-zoom-in').click();
  await f.waitForFunction(async()=>{
    const s=await (await fetch('/api/gallery/global-panels')).json();
    return s.panels.find(p=>p.id==='gp-zoom')?.data.zoom===1.25;
  });
  await tab.reload({waitUntil:'domcontentloaded'});
  f=await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();
  await settled(f,'livesession'); await ready(f);
  await f.locator('[data-global-card="gp-zoom"] .d-zoom-pct').waitFor();
  assert.equal(await f.locator('[data-global-card="gp-zoom"] .d-zoom-pct').textContent(),'125%');
  await show(f,'preview');
  assert.equal(await f.evaluate(()=>WsCards.list('preview').find(c=>c.id==='pv')._previewZoom),1.25);
  const daemon=await (await ctx.request.get(api)).json();
  assert.equal(daemon.panels.find(p=>p.id==='gp-zoom').data.zoom,1.25);
  console.log('PASS (e) session record and daemon preview zoom survive cold shell reload');

  // Deterministic clock for the gesture timer only: no wall-clock observation window.
  await f.evaluate(()=>{
    const c=WsCards.list('preview').find(c=>c.id==='pv');
    const save=Storage.prototype.setItem, set=window.setTimeout, clear=window.clearTimeout;
    let depth=0, next=1; const timers=new Map(); window.__burst={writes:0,timers};
    Storage.prototype.setItem=function(k,v){if(k==='ws.dashboard.cards.livesession') __burst.writes++;return save.call(this,k,v);};
    window.setTimeout=function(fn,ms,...a){if(depth && ms===180){const id=-next++;timers.set(id,fn);return id;}return set.call(this,fn,ms,...a);};
    window.clearTimeout=function(id){if(timers.delete(id))return;return clear.call(this,id);};
    __burst.tick=()=>{depth++;try{c._previewZoomWheel(-10,0);}finally{depth--;}};
    __burst.run=fn=>{depth++;try{fn();}finally{depth--;}};
    __burst.end=()=>{for(const [id,fn] of timers){timers.delete(id);fn();}};
  });
  assert.deepEqual(await f.evaluate(()=>[__burst.writes,__burst.timers.size]),[0,0]);
  await f.evaluate(()=>{__burst.tick();__burst.tick();__burst.tick();});
  assert.deepEqual(await f.evaluate(()=>[__burst.writes,__burst.timers.size]),[0,1]);
  await f.evaluate(()=>__burst.end());
  assert.deepEqual(await f.evaluate(()=>[__burst.writes,__burst.timers.size]),[1,0]);
  await f.evaluate(()=>WsCards.list('preview').find(c=>c.id==='pv').body.querySelector('.d-zoom-pct').click());
  assert.equal(await f.evaluate(()=>Object.hasOwn(JSON.parse(localStorage.getItem('ws.dashboard.cards.livesession')).cards.find(c=>c.id==='pv').data,'zoom')),false);
  console.log('PASS wheel burst writes once at end, default zoom omitted, no gesture timer at rest');
  await f.evaluate(()=>WsCards.showGlobal('gp-zoom'));
  await f.evaluate(()=>{
    const fetch=window.fetch;window.__globalUpdates=0;
    window.fetch=function(url,opts){if(String(url).endsWith('/api/gallery/global-panels') && opts?.method==='POST' && JSON.parse(opts.body).action==='update')__globalUpdates++;return fetch.apply(this,arguments);};
    const el=document.querySelector('[data-global-card="gp-zoom"]');
    __burst.run(()=>{for(let i=0;i<3;i++)el.dispatchEvent(new WheelEvent('wheel',{ctrlKey:true,deltaY:-10,bubbles:true,cancelable:true}));});
  });
  assert.deepEqual(await f.evaluate(()=>[__globalUpdates,__burst.timers.size]),[0,1]);
  await f.evaluate(()=>__burst.end());
  assert.deepEqual(await f.evaluate(()=>[__globalUpdates,__burst.timers.size]),[1,0]);
  await f.waitForFunction(async()=>{
    const s=await (await fetch('/api/gallery/global-panels')).json();return s.panels.find(p=>p.id==='gp-zoom')?.data.zoom>1.25;
  });
  await f.locator('[data-global-card="gp-zoom"] .d-zoom-pct').click();
  await f.waitForFunction(async()=>{
    const s=await (await fetch('/api/gallery/global-panels')).json();return !Object.hasOwn(s.panels.find(p=>p.id==='gp-zoom').data,'zoom');
  });
  console.log('PASS global wheel burst sends one update at end, no resting timer, default zoom omitted');

  await f.waitForFunction(()=>WsCards.list('preview').find(c=>c.id==='text')?._previewFilled);
  await swap(f,'livepeer'); hold=true;
  let entered; const atRoute=new Promise(resolve=>entered=resolve);
  // Wait for route entry as well as rendering; the response remains held in Playwright.
  await ctx.route('**/fs/preview?path=cache.txt',async r=>{pending.push(r);entered();});
  await swap(f,'livesession'); await atRoute;
  assert.ok(await f.evaluate(()=>WsCards.list('preview').find(c=>c.id==='text').body.textContent.includes('cached answer 0')));
  await f.evaluate(()=>{
    const c=WsCards.list('preview').find(c=>c.id==='text');c.body.scrollTop=42;
    window.__cachedNode=c.body.firstChild;window.__redraws=0;
    const append=c.body.appendChild;c.body.appendChild=function(n){__redraws++;return append.call(this,n);};
    const m=top.WsShell.memo('ws.preview.answers',16,2*1024*1024), set=m.set;
    window.__revalidated=false;m.set=function(k,v){const r=set.call(this,k,v);if(k.endsWith('\ncache.txt'))__revalidated=true;return r;};
  });
  const identical=pending.shift(); await identical.fulfill({json:text()});
  await f.waitForFunction(()=>__revalidated);
  assert.equal(await f.evaluate(()=>__redraws),0);
  assert.equal(await f.evaluate(()=>WsCards.list('preview').find(c=>c.id==='text').body.firstChild===__cachedNode),true);
  await swap(f,'livepeer'); serial=1; await swap(f,'livesession');
  assert.ok(pending.length);
  assert.ok(await f.evaluate(()=>WsCards.list('preview').find(c=>c.id==='text').body.textContent.includes('cached answer 0')));
  await f.evaluate(()=>WsCards.list('preview').find(c=>c.id==='text').body.scrollTop=42);
  const changed=pending.shift(); await changed.fulfill({json:text()});
  await f.waitForFunction(()=>WsCards.list('preview').find(c=>c.id==='text').body.textContent.includes('cached answer 1'));
  assert.equal(await f.evaluate(()=>WsCards.list('preview').find(c=>c.id==='text').body.scrollTop),42);
  console.log('PASS (f) cached answer draws while fetch pending; identical answer keeps DOM; changed answer redraws and keeps scroll');
  assert.deepEqual(errors,[]);
  console.log('PASS GalleryViewStateBrowser (e,f,wheel); skipped=0');
  await ctx.close();
}
