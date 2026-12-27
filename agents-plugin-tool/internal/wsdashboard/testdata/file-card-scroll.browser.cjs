const assert=require('node:assert/strict'), fs=require('node:fs');
const {chromium}=require(process.env.WS_PLAYWRIGHT_MODULE);
const [base,project,bridgePath]=process.argv.slice(2),bridge=fs.readFileSync(bridgePath,'utf8');
const paths=['scroll.txt','scroll.md','scroll.diff','scroll.png','scroll.html'];
const record={cards:paths.map((path,i)=>({id:'p'+i,kind:'preview',pinned:i+1,data:{path}})).concat([{id:'xp',kind:'explorer',pinned:6,data:{}}]),topics:[],gallery:{v:1,rev:1,active:'p0',pages:paths.map((_,i)=>({id:'p'+i,root:{card:'p'+i}})).concat([{id:'xp',root:{card:'xp'}}])}};
async function settled(f,rid){
  await f.waitForFunction(id=>window.WsSessionState&&WsSessionState().rid===id&&WsCards.bound()&&!WsCards.gallery().hasAttribute('data-session-hold'),rid);
  // WsCards can be ready before DOMContentLoaded. Install overflow fixtures in the
  // actual session document on every bind (including F5), before testing ranges.
  await f.evaluate(()=>{
    if(document.getElementById('scroll-fixture'))return;
    const css=document.createElement('style');css.id='scroll-fixture';
    css.textContent='.pv-img img{max-width:none;width:2400px}.pv-md,.pv-diff{min-width:2400px}.pv-txt,.panel-card-doc:not(:has(.mockup-wrap)){min-width:2400px}';
    document.head.append(css);
  });
}
async function swap(f,rid){await f.evaluate(id=>parent.postMessage({wsShell:'nav',href:'/s/'+id,force:true},location.origin),rid);await settled(f,rid);}
async function show(f,id){
  await f.locator('.gal-dot.page[data-page-id="'+id+'"]').evaluate(e=>e.click());
  // A drawn preview may still be in an inert, content-visibility-skipped gallery page.
  await f.waitForFunction(id=>{const c=WsCards.list().find(c=>c.id===id);return c&&c.el.closest('[data-active]')&&!c.el.closest('[inert]')&&(c.folded||WsCards.viewLive(c.body));},id);
}
async function cardReady(f,id){await f.waitForFunction(id=>WsCards.list().find(c=>c.id===id)?._previewFilled&&WsCards.list().find(c=>c.id===id)._previewDrawTurn===WsCards.list().find(c=>c.id===id).turn,id);}
async function pos(f,id,y=180,x=30){
  await f.waitForFunction(({id,y,x})=>{const c=WsCards.list().find(c=>c.id===id);return c&&c.body.scrollHeight-c.body.clientHeight>=y&&c.body.scrollWidth-c.body.clientWidth>=x&&!c._scrollFillReset;},{id,y,x});
  await f.evaluate(({id,y,x})=>{const c=WsCards.list().find(c=>c.id===id);c.body.scrollTop=y;c.body.scrollLeft=x;c.body.dispatchEvent(new Event('scroll'));},{id,y,x});
}
async function hasPos(f,id,y=180,x=30){await f.waitForFunction(({id,y,x})=>{const c=WsCards.list().find(c=>c.id===id);return c&&Math.abs(c.body.scrollTop-y)<2&&Math.abs(c.body.scrollLeft-x)<2;},{id,y,x});}
async function child(f,id){const h=await f.locator('.bcard[data-card="'+id+'"] iframe').elementHandle();assert.ok(h);const fr=await h.contentFrame();await fr.waitForFunction(()=>document.readyState==='complete');return fr;}
async function setFrame(fr){await fr.evaluate(()=>{window.scrollTo(70,420);document.querySelectorAll('.inner').forEach((el,i)=>{el.scrollTop=100+i;el.scrollLeft=20+i;el.dispatchEvent(new Event('scroll',{bubbles:false}));});});}
async function hasFrame(fr){try{await fr.waitForFunction(()=>Math.abs(scrollY-420)<2&&Math.abs(scrollX-70)<2&&document.querySelectorAll('.inner')[9].scrollTop===109);}catch(e){console.error("Frame scroll diagnostic",await fr.evaluate(()=>({x:scrollX,y:scrollY,inner:[...document.querySelectorAll(".inner")].map(n=>n.scrollTop),ready:document.readyState})));throw e;}}
// Page.evaluate has no default timeout for returned promises. Bound asynchronous
// store probes so callback failures cannot consume the whole Go fixture budget.
async function bounded(promise,label){
  let timer;
  try{return await Promise.race([promise,new Promise((_,reject)=>{timer=setTimeout(()=>reject(new Error(label+' exceeded 20s')),20000);})]);}
  finally{clearTimeout(timer);}
}
// Diagnostic connections bypass the owner-open counter and close after reading.
async function persisted(tab){return bounded(tab.evaluate(async()=>{
  await WsCardScrollStore.ready();await WsCardScrollStore.flush();
  return new Promise((resolve,reject)=>{
    const req=__scrollNativeOpen('ws.dashboard.card-scroll',1);
    req.onblocked=()=>reject(new Error('card scroll IDB inspection blocked'));
    req.onerror=()=>reject(req.error);req.onsuccess=()=>{
      const db=req.result,tx=db.transaction('entries','readonly'),all=tx.objectStore('entries').getAll();
      tx.oncomplete=()=>{try{resolve(Object.fromEntries(all.result.map(r=>[r.key,r.v])));}catch(e){reject(e);}finally{db.close();}};
      tx.onerror=()=>{db.close();reject(tx.error);};
    };
  });
}),'card scroll IDB inspection');}
async function cardKeys(f,id){return f.evaluate(id=>{
  const c=WsCards.list().find(c=>c.id===id),prefix=WsCardScrollStore.scope('livesession');
  return {card:prefix+'c:'+id,file:prefix+'f:'+WsPreview.targetKey(c.data)};
},id);}
async function closeCard(f,id){
  await f.evaluate(id=>WsCards.list().find(c=>c.id===id).close(),id);
  await f.waitForFunction(id=>!WsCards.list().some(c=>c.id===id),id);
}
async function openFile(f,path,options={}){
  const id=await f.evaluate(({path,options})=>WsPreview.open(path,options).id,{path,options});
  await cardReady(f,id);await f.waitForFunction(id=>WsCards.viewLive(WsCards.list().find(c=>c.id===id).body),id);
  return id;
}
(async()=>{
 const browser=await chromium.launch({headless:true});let checks=0;
 try{
  const ctx=await browser.newContext({viewport:{width:2560,height:1000},reducedMotion:'reduce'});
  ctx.setDefaultTimeout(30000);
  await ctx.addInitScript(()=>{
   window.__scrollOpens=0;
   try{
    window.__scrollNativeOpen=indexedDB.open.bind(indexedDB);
    indexedDB.open=function(name,...args){if(name==='ws.dashboard.card-scroll')__scrollOpens++;return __scrollNativeOpen(name,...args);};
   }catch{/* opaque preview frames have no IndexedDB access */}
  });
  await ctx.addInitScript(record=>{try{void localStorage;}catch{return;}
   for(const id of ['livesession','livepeer'])if(!localStorage.getItem('ws.dashboard.cards.'+id))localStorage.setItem('ws.dashboard.cards.'+id,JSON.stringify(id==='livesession'?record:{cards:[],topics:[]}));
   if(!localStorage.getItem('ws.dashboard.bgal.cursor'))localStorage.setItem('ws.dashboard.bgal.cursor','{"scope":"session"}');
  },record);
  const snap={rev:10,writable:true,presets:[],panels:[{id:'global',kind:'preview',data:{root:project,path:'scroll.txt'}}]};
  await ctx.route('**/api/gallery/global-panels',r=>r.fulfill({json:snap}));
  const mockHTML='<!doctype html><html><body style="margin:0;width:2400px;height:5000px">'+Array.from({length:10},()=>'<div class="inner" style="display:inline-block;width:160px;height:100px;overflow:auto"><div style="width:800px;height:900px">nested</div></div>').join('')+bridge+'</body></html>';
  await ctx.route('**/fs/mock/**',r=>r.fulfill({contentType:'text/html',body:mockHTML}));
  // Exercise post-load layout and query identity in an opaque bridge document.
  await ctx.route('**/fs/mock/**/delayed.html?*', r=>r.fulfill({contentType:'text/html',body:
   '<!doctype html><body style="margin:0"><div id="growth"></div>'+bridge+
   '<script>addEventListener("load",()=>setTimeout(()=>{document.querySelector("#growth").style.height="5000px"},350))</script>'}));
  const probe=await ctx.newPage();
  await probe.goto(base+'/s/livesession',{waitUntil:'domcontentloaded'});
  await probe.evaluate(()=>{window.probeMessages=[];addEventListener('message',e=>probeMessages.push(e.data));document.body.innerHTML='<iframe sandbox="allow-scripts" src="/s/livesession/fs/mock/cap/delayed.html?t=2&ws_preview=1&tab=a"></iframe>';});
  const pf=await (await probe.locator('iframe').elementHandle()).contentFrame();
  await pf.waitForFunction(()=>document.readyState==='complete');
  await probe.evaluate(()=>document.querySelector('iframe').contentWindow.postMessage({wsPreviewRestoreScroll:{docPath:'delayed.html?tab=a',x:0,y:420,gen:99,targets:[]}},'*'));
  await pf.evaluate(()=>{dispatchEvent(new KeyboardEvent('keydown',{key:'Control'}));dispatchEvent(new KeyboardEvent('keydown',{key:'F5'}));dispatchEvent(new KeyboardEvent('keydown',{key:'r',ctrlKey:true}));});
  await pf.waitForFunction(()=>scrollY===420);
  await probe.waitForFunction(()=>probeMessages.some(m=>m.wsPreviewRestoreDone&&m.gen===99&&m.state.y===420));
  assert.equal(await probe.evaluate(()=>probeMessages.some(m=>m.wsPreviewRestoreCancel)),false);
  await probe.close();checks++;console.log('PASS post-load growth, canonical query and reload keys');
  let holdImage=false,releaseImage,imageEntered;
  const holdNextImage=()=>{holdImage=true;return new Promise(resolve=>imageEntered=resolve);};
  await ctx.route('**/slow.svg',async r=>{if(holdImage){imageEntered();await new Promise(resolve=>releaseImage=resolve);}try{await r.continue();}catch{/* old frame can be disposed during the held load */}});
  const tab=await ctx.newPage(),errors=[];tab.on('pageerror',e=>{errors.push(e.message);console.error('PAGEERROR',e.stack);});
  await tab.goto(base+'/s/livesession',{waitUntil:'domcontentloaded'});
  let f=await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();await settled(f,'livesession');
  await f.evaluate(()=>document.querySelector('#conv-right-group [data-cv-right="board"], #tabbar [data-tab="board"]').click());
  for(let i=0;i<4;i++){
   const id='p'+i;await show(f,id);await cardReady(f,id);
   await pos(f,id);
   await f.evaluate(id=>{const c=WsCards.list('preview').find(c=>c.id===id);c.k.viewState(c);c.acts.querySelector('button[data-pv-refresh]').click();},id);
   await cardReady(f,id);await hasPos(f,id);checks++;console.log('STAGE reload',id);
   await f.evaluate(id=>WsCards.list('preview').find(c=>c.id===id).fold(true),id);
   await f.waitForFunction(id=>WsCards.list().find(c=>c.id===id).k.viewState(WsCards.list().find(c=>c.id===id)).scrollTop===180,id);
   await swap(f,'livepeer');await swap(f,'livesession');await show(f,id);await cardReady(f,id);
   await f.evaluate(id=>WsCards.list().find(c=>c.id===id).fold(false),id);await hasPos(f,id);checks++;console.log('STAGE swap',id);
   await tab.reload({waitUntil:'domcontentloaded'});f=await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();await settled(f,'livesession');await show(f,id);await cardReady(f,id);await hasPos(f,id);checks++;console.log('STAGE F5',id);
  }
  console.log('PASS inline text/markdown/diff/image same-file reload, folded swap, F5 (12 checks)');
  for(let i=0;i<4;i++){
   const id='p'+i;await show(f,id);await cardReady(f,id);await pos(f,id);
   // Exercise the floating-card auto policy; docked gallery CSS opts out with
   // !important, so the fixture must override that policy at the same priority.
   const skip=async()=>{
    await f.evaluate(id=>{const c=WsCards.list().find(c=>c.id===id);c.body.style.setProperty('content-visibility','auto','important');c.el.style.transform='translateY(8000px)';},id);
    await f.waitForFunction(id=>WsCards.list().find(c=>c.id===id)._scrollHidden===true,id);
   };
   await skip();
   await f.evaluate(id=>WsCards.list().find(c=>c.id===id).el.style.transform='',id);
   await f.waitForFunction(id=>!WsCards.list().find(c=>c.id===id)._scrollHidden,id);await hasPos(f,id);checks++;
   await skip();await swap(f,'livepeer');await swap(f,'livesession');await show(f,id);await cardReady(f,id);await hasPos(f,id);checks++;
  }
  console.log('PASS native content-visibility skip/reveal and skipped session swap (8 checks)');
  await f.evaluate(()=>WsCards.setMockupZoom('teardown-probe',1.5));
  await show(f,'xp');await f.evaluate(()=>WsCards.list('explorer')[0].inlinePreview.preview('scroll.txt',{}));
  await f.waitForFunction(()=>WsCards.list('explorer')[0].inlinePreview.viewState()?.path==='scroll.txt');
  await f.waitForFunction(()=>{const b=document.querySelector('.bcard[data-card="xp"] .file-preview-body');return b&&b.clientHeight>0&&b.scrollHeight-b.clientHeight>=180&&b.scrollWidth-b.clientWidth>=30;});
  await f.locator('.bcard[data-card="xp"] .file-preview-body').evaluate(b=>{b.scrollTop=180;b.scrollLeft=30;b.dispatchEvent(new Event('scroll'));});
  await f.evaluate(()=>wsSaveSessionView());
  await f.locator('.bcard[data-card="xp"] .file-preview-body').evaluate(b=>{b.scrollTop=220;b.dispatchEvent(new Event('scroll'));});
  await f.evaluate(()=>wsSaveSessionView());
  assert.equal(await f.evaluate(()=>JSON.parse(top.WsCardScrollStore.get(top.WsCardScrollStore.scope('livesession')+'c:xp')).inlinePreview.scrollTop),220,'second live snapshot captures the later position');checks++;
  await f.locator('.bcard[data-card="xp"] .file-preview-body').evaluate(b=>{b.scrollTop=180;b.dispatchEvent(new Event('scroll'));});
  await swap(f,'livepeer');await swap(f,'livesession');await show(f,'xp');
  assert.equal(await f.evaluate(()=>WsCards.getMockupZoom('teardown-probe')),1.5);
  await f.evaluate(()=>WsCards.setMockupZoom('teardown-probe',1));
  assert.equal(await f.evaluate(()=>WsCards.list('explorer')[0].inlinePreview.viewState()?.path),'scroll.txt');
  await f.waitForFunction(()=>{const b=document.querySelector('.bcard[data-card="xp"] .file-preview-body');return b&&b.scrollTop===180&&b.scrollLeft===30;});checks++;
  await f.evaluate(()=>WsCards.list('explorer')[0].inlinePreview.preview('scroll.txt',{}));
  await f.waitForFunction(()=>{const b=document.querySelector('.bcard[data-card="xp"] .file-preview-body');return b&&b.scrollTop===180&&b.scrollLeft===30;});checks++;
  await f.evaluate(()=>WsCards.list('explorer')[0].inlinePreview.preview('other.txt',{}));
  await f.waitForFunction(()=>WsCards.list('explorer')[0].inlinePreview.viewState()?.path==='other.txt'&&WsCards.list('explorer')[0].inlinePreview.viewState()?.scrollTop===0);checks++;
  await f.evaluate(()=>WsCards.list('explorer')[0].inlinePreview.preview('scroll.txt',{}));
  await f.waitForFunction(()=>{const b=document.querySelector('.bcard[data-card="xp"] .file-preview-body');return b&&b.scrollTop===180&&b.scrollLeft===30;});checks++;
  console.log('PASS (3) explorer inline preview A -> B -> A restores A');
  console.log('PASS explorer SPA reading state and different-file reset');
  // Use the real preview card lifecycle with a body that scrolls independently.
  let bodyFixture=true, shortBody=false;
  await ctx.route(/\/fs\/(?:o?cap)\/.*\/scroll\.html(?:\?|$)/,r=>bodyFixture?r.fulfill({contentType:'text/html',body:
   '<!doctype html><html><head><style>html{height:100%;overflow:hidden}body{margin:0;height:100%;overflow-y:auto}</style></head><body><div style="height:'+ (shortBody?'10':'5000') +'px">body scroll</div>'+bridge+'</body></html>'}):r.fallback());
  await show(f,'p4');await cardReady(f,'p4');
  await f.evaluate(()=>WsCards.list().find(c=>c.id==='p4').acts.querySelector('button[data-pv-refresh]').click());
  await cardReady(f,'p4');
  let bodyFrame=await child(f,'p4');
  assert.equal(await bodyFrame.evaluate(()=>getComputedStyle(document.body).overflowY),'auto');
  await bodyFrame.evaluate(()=>{document.body.scrollTop=420;});
  await f.waitForFunction(()=>WsCards.list().find(c=>c.id==='p4')._previewFrameScroll?.targets.some(t=>t.y===420));
  assert.equal(await bodyFrame.evaluate(()=>scrollY),0);
  const refreshBody=async()=>{
   await f.evaluate(()=>WsCards.list().find(c=>c.id==='p4').acts.querySelector('button[data-pv-refresh]').click());
   await cardReady(f,'p4');
   await f.waitForFunction(()=>!WsCards.list().find(c=>c.id==='p4')._previewFramePending);
   return child(f,'p4');
  };
  bodyFrame=await refreshBody();
  assert.equal(await bodyFrame.evaluate(()=>document.body.scrollTop),420);
  shortBody=true;
  await f.evaluate(()=>{
   const c=WsCards.list().find(c=>c.id==='p4');
   c.acts.querySelector('button[data-pv-refresh]').click();
   // A cold reopened card likewise holds its saved position only in Pending.
   c._previewFrameScroll=null;
  });
  await cardReady(f,'p4');
  await f.waitForFunction(()=>!WsCards.list().find(c=>c.id==='p4')._previewFramePending);
  bodyFrame=await child(f,'p4');
  assert.equal(await bodyFrame.evaluate(()=>document.body.scrollTop),0);
  assert.equal(await f.evaluate(()=>WsCards.list().find(c=>c.id==='p4')._previewFrameScroll.targets[0].y),420);
  await f.evaluate(()=>{
   window.clampedPassiveReports=0;
   addEventListener('message',e=>{if(e.data?.wsPreviewScroll?.clamped)clampedPassiveReports++;});
  });
  await bodyFrame.evaluate(()=>{
   Object.defineProperty(document,'hidden',{configurable:true,value:true});
   document.dispatchEvent(new Event('visibilitychange'));
   delete document.hidden;
   dispatchEvent(new Event('pagehide'));
   dispatchEvent(new Event('scrollend'));
   dispatchEvent(new Event('scroll'));
  });
  await f.waitForFunction(()=>clampedPassiveReports>=4);
  assert.equal(await f.evaluate(()=>WsCards.list().find(c=>c.id==='p4')._previewFrameScroll.targets[0].y),420);
  // Grow the same document so restoreClamped remains set until user input.
  await bodyFrame.evaluate(()=>{document.body.firstElementChild.style.height='5000px';dispatchEvent(new WheelEvent('wheel'));document.body.scrollTop=180;});
  await f.waitForFunction(()=>WsCards.list().find(c=>c.id==='p4')._previewFrameScroll?.targets[0]?.y===180);
  // Clear the fixture target through user scroll before returning to window coverage.
  await bodyFrame.evaluate(()=>{document.body.scrollTop=0;});
  await f.waitForFunction(()=>!WsCards.list().find(c=>c.id==='p4')._previewFrameScroll?.targets.length);
  bodyFixture=false;await refreshBody();checks+=3;
  console.log('PASS independent body refresh, clamped deadline retains target, subsequent user scroll');
  console.log('STAGE HTML show');await show(f,'p4');await cardReady(f,'p4');console.log('STAGE HTML ready');let fr=await child(f,'p4');assert.equal(await fr.evaluate(()=>origin),'null');await setFrame(fr);console.log('STAGE HTML scroll');
  await f.waitForFunction(()=>WsCards.list().find(c=>c.id==='p4')._previewFrameScroll?.targets.length===8);checks++;
  await f.evaluate(()=>{const c=WsCards.list().find(c=>c.id==='p4');c.acts.querySelector('button[data-pv-refresh]').click();});
  await cardReady(f,'p4');await f.waitForFunction(()=>!WsCards.list().find(c=>c.id==='p4')._previewFramePending);fr=await child(f,'p4');await hasFrame(fr);checks++;
  await swap(f,'livepeer');await swap(f,'livesession');await show(f,'p4');await cardReady(f,'p4');fr=await child(f,'p4');await hasFrame(fr);checks++;
  await tab.reload({waitUntil:'domcontentloaded'});f=await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();await settled(f,'livesession');await show(f,'p4');fr=await child(f,'p4');await hasFrame(fr);checks++;
  const mediaRecords=await persisted(tab);
  for(let i=0;i<5;i++){
   const keys=await cardKeys(f,'p'+i),entry=mediaRecords[keys.card];
   assert.ok(entry,'media card '+i+' has an IndexedDB record');
   if(i===4)assert.equal(entry.frame.y,420);else assert.equal(entry.y,180);
  }
  checks++;console.log('PASS (1) text, markdown, image and HTML swap/F5 have durable IDB records');
  console.log('PASS opaque HTML root/nested LRU scroll across reload, SPA and F5');
  // Keep an iframe load open at a fixture boundary, then snapshot while pending.
  const imageSeen=holdNextImage();
  await f.evaluate(()=>{const c=WsCards.list().find(c=>c.id==='p4');c.acts.querySelector('button[data-pv-refresh]').click();});await imageSeen;
  await f.waitForFunction(()=>WsCards.list().find(c=>c.id==='p4')._previewFramePending?.y===420);
  fr=await (await f.locator('.bcard[data-card="p4"] iframe').elementHandle()).contentFrame();
  await fr.waitForFunction(()=>document.readyState==='interactive'&&document.documentElement.scrollHeight-innerHeight<420);
  assert.equal(await fr.evaluate(()=>scrollY),0,'held image leaves no root range');
  assert.equal(await f.evaluate(()=>WsCards.list().find(c=>c.id==='p4')._previewFramePending.y),420,'pre-image clamp cannot replace target');checks++;
  await swap(f,'livepeer');holdImage=false;releaseImage();await swap(f,'livesession');await show(f,'p4');fr=await child(f,'p4');await hasFrame(fr);checks++;
  const cancelImage=holdNextImage();
  await f.evaluate(()=>WsCards.list().find(c=>c.id==='p4').acts.querySelector('button[data-pv-refresh]').click());await cancelImage;
  fr=await (await f.locator('.bcard[data-card="p4"] iframe').elementHandle()).contentFrame();
  await fr.waitForFunction(()=>document.readyState==='interactive');
  await fr.evaluate(()=>dispatchEvent(new WheelEvent('wheel',{deltaY:1})));
  await f.waitForFunction(()=>WsCards.list().find(c=>c.id==='p4')._previewFramePending?.cancelled===true);
  holdImage=false;releaseImage();await fr.waitForFunction(()=>document.readyState==='complete');
  await f.waitForFunction(()=>WsCards.list().find(c=>c.id==='p4')._previewFrameScroll?.y===0);
  assert.equal(await fr.evaluate(()=>scrollY),0,'late image load must not replay cancelled target');checks++;
  console.log('PASS delayed iframe range/clamp, quick session switch and user cancellation');
  const article=(mock,rev)=>{
   // Match the production srcdoc height contract; bare HTML never sizes its host iframe.
   const sd='<!doctype html><html><body><div style="height:5000px;width:2400px">reading panel</div><script>function report(){parent.postMessage({wbDoc:"height",docKey:"scroll-d",height:document.body.scrollHeight},"*")}addEventListener("load",report);addEventListener("message",e=>{if(e.source===parent&&e.data.wbDoc==="size")report()});</script></body></html>';
   const attrs=mock?'class="doc-frame mockup-frame" data-mockup-src="/s/livesession/fs/mock/cap/index.html" data-mockup-sha="'+rev+'"':'class="doc-frame" data-srcdoc="'+sd.replaceAll('&','&amp;').replaceAll('"','&quot;').replaceAll('<','&lt;')+'"';
   return '<article class="wb-entry panel" data-panel="'+(mock?'pm':'pd')+'" data-entry="e'+rev+'"><div class="entry-panel" data-key="entry:e'+rev+'" data-open><button type="button" class="entry-panel-head" aria-expanded="true"><span class="entry-recap">Reading '+rev+'</span></button><span class="entry-panel-tools"><button type="button" class="pchev" aria-expanded="true"></button></span><div class="doc-body entry-body"><div '+attrs+' data-doc="scroll-'+(mock?'m':'d')+'" data-doc-key="scroll-'+(mock?'m':'d')+'" data-entry="e'+rev+'" data-sandbox="allow-scripts"></div></div></div></article>';
  };
  // Ordinary board frames have no pinned card owner. Fold through production
  // lifecycle hooks and verify the replacement frame inherits its reading state.
  await f.evaluate(()=>{
   window.scrollBindings=new Map();
   window.ordinaryCapTrace=[];
   const lifecycle=WsPanelCard.frameLifecycle;
   WsPanelCard.frameLifecycle=(frame,unmount)=>{
    if(frame.closest('#ordinary-scroll'))ordinaryCapTrace.push({unmount,eviction:!!frame.wbCapEvicting,mounted:document.querySelectorAll('iframe.doc-frame').length});
    return lifecycle(frame,unmount);
   };
   const bind=WsCards.frameBind,unbind=WsCards.frameUnbind;
   WsCards.frameBind=(c,f)=>{for(const [old,owner] of scrollBindings)if(owner===c)scrollBindings.delete(old);scrollBindings.set(f,c);return bind(c,f);};
   WsCards.frameUnbind=(c,f)=>{for(const [old,owner] of scrollBindings)if(owner===c&&(!f||old===f))scrollBindings.delete(old);return unbind(c,f);};
  });
  await f.evaluate(html=>{
   const box=document.createElement('section');box.id='ordinary-scroll';box.className='topic';
   box.style.cssText='position:fixed;top:0;left:0;width:1000px;height:500px;z-index:9999';
   box.innerHTML=html;document.body.append(box);
   const frame=box.querySelector('.mockup-frame');frame.style.cssText='width:1000px;height:400px';
   document.dispatchEvent(new Event('visibilitychange'));
  },article(true,'ordinary'));
  let ordinaryHandle=await f.locator('#ordinary-scroll iframe').elementHandle();
  await f.locator('#ordinary-scroll iframe').waitFor({state:'attached'});
  ordinaryHandle=await f.locator('#ordinary-scroll iframe').elementHandle();
  let ordinary=await ordinaryHandle.contentFrame();await ordinary.waitForFunction(()=>document.readyState==='complete');await setFrame(ordinary);
  // The bridge sends a leading root/first-target report, then batches the
  // complete nested-target LRU in rAF. A fold must wait for that acknowledgement
  // before unbinding the old frame, otherwise it snapshots a partial report.
  await f.waitForFunction(()=>{
   const state=document.querySelector('#ordinary-scroll iframe').wbScrollCard?._panelFrameScroll;
   return state?.y===420 && state.x===70 && state.targets.length===8 && state.targets.at(-1).y===109;
  });
  await f.locator('#ordinary-scroll div.entry-panel').evaluate(el=>wbPanel.setOpen(el,false));
  await f.locator('#ordinary-scroll div.mockup-frame').waitFor({state:'attached'});
  await f.locator('#ordinary-scroll div.entry-panel').evaluate(el=>wbPanel.setOpen(el,true));
  await f.locator('#ordinary-scroll iframe').waitFor({state:'attached'});
  ordinary=await (await f.locator('#ordinary-scroll iframe').elementHandle()).contentFrame();
  console.log('ORDINARY CAP TRACE',JSON.stringify(await f.evaluate(()=>ordinaryCapTrace)));
  await hasFrame(ordinary);
  await f.locator('#ordinary-scroll').evaluate(el=>{el.parentNode.moveBefore(el,el.parentNode.firstElementChild);});
  await hasFrame(ordinary);
  for(let i=0;i<4;i++){
   await f.locator('#ordinary-scroll iframe').evaluate(el=>{const next=el.cloneNode(true);el.parentNode.replaceChild(next,el);WsPanelCard.frameLifecycle(next,false);});
   await f.waitForFunction(()=>[...scrollBindings.keys()].every(f=>f.isConnected));
  }
  await f.locator('#ordinary-scroll').evaluate(el=>el.remove());
  await f.waitForFunction(()=>[...scrollBindings.keys()].every(f=>f.isConnected));checks++;
  const capTrace=await f.evaluate(()=>ordinaryCapTrace);
  assert.equal(capTrace.filter(x=>x.eviction).length,0,'ordinary mockup restoration has no cap eviction');
  console.log('PASS ordinary unpinned mockup fold/unmount/remount; cap evictions=0, peak mounted='+Math.max(...capTrace.map(x=>x.mounted)));
  let panelRev=1;
  await ctx.route('**/topic?*',r=>r.fulfill({json:{topics:[{name:'scroll-test',html:'<section class="topic" data-topic="scroll-test">'+article(true,panelRev)+article(false,panelRev)+'</section>'}]}}));
  await f.evaluate(html=>{const box=document.createElement('section');box.className='topic';box.dataset.topic='scroll-test';box.innerHTML=html;document.querySelector('#r-board').append(box);for(const a of box.querySelectorAll('article'))WsPanelCard.toggle(a.dataset.panel,'scroll-test',a);},article(true,1)+article(false,1));
  let ids=await f.evaluate(()=>Object.fromEntries(WsCards.list('panel').map(c=>[c.data.panel,c.id])));
  const showCard=async id=>{await f.evaluate(id=>WsCards.list().find(c=>c.id===id).show(),id);};
  await showCard(ids.pm);fr=await child(f,ids.pm);await setFrame(fr);
  await f.waitForFunction(id=>WsCards.list().find(c=>c.id===id)._panelFrameScroll?.y===420,ids.pm);
  await f.locator('.bcard[data-card="'+ids.pm+'"]').evaluate(el=>el.style.transform='translateY(8000px)');
  await f.locator('.bcard[data-card="'+ids.pm+'"] div.mockup-frame').waitFor({state:'attached'});
  await f.locator('.bcard[data-card="'+ids.pm+'"]').evaluate(el=>el.style.transform='');fr=await child(f,ids.pm);await hasFrame(fr);checks++;
  await showCard(ids.pd);await pos(f,ids.pd);checks++;
  panelRev=2;
  await f.evaluate(html=>{const box=document.querySelector('section.topic[data-topic="scroll-test"]');box.innerHTML=html;WsPanelCard.sync();},article(true,2)+article(false,2));
  await hasPos(f,ids.pd);await showCard(ids.pm);fr=await child(f,ids.pm);await hasFrame(fr);checks+=2;
  await swap(f,'livepeer');await swap(f,'livesession');await showCard(ids.pd);await hasPos(f,ids.pd);await showCard(ids.pm);fr=await child(f,ids.pm);await hasFrame(fr);checks+=2;
  await tab.reload({waitUntil:'domcontentloaded'});f=await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();await settled(f,'livesession');await showCard(ids.pd);await hasPos(f,ids.pd);await showCard(ids.pm);fr=await child(f,ids.pm);await hasFrame(fr);checks+=2;
  await fr.evaluate(()=>location.href='sub.html');await fr.waitForURL('**/sub.html');await fr.waitForFunction(()=>document.readyState==='complete');assert.equal(await fr.evaluate(()=>scrollY),0);checks++;
  console.log('PASS mockup eviction/remount, panel async height, SSE rebuild, SPA, F5, subpage mismatch');
  await f.evaluate(()=>WsCards.showGlobal('global'));
  await f.waitForFunction(()=>{const b=document.querySelector('[data-global-card="global"] .bc-body');return b&&b.scrollHeight-b.clientHeight>180;});
  await f.locator('[data-global-card="global"] .bc-body').evaluate(b=>{b.scrollTop=180;b.scrollLeft=30;b.dispatchEvent(new Event('scroll'));});
  await tab.reload({waitUntil:'domcontentloaded'});f=await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();await settled(f,'livesession');await f.evaluate(()=>WsCards.showGlobal('global'));
  await f.waitForFunction(()=>document.querySelector('[data-global-card="global"] .bc-body')?.scrollTop===180);checks++;
  // Reset through actual user scroll/close events and the production save lifecycle.
  // Clearing memo tables here would hide stale capture/snapshot bugs.
  await show(f,'xp');
  await f.locator('.bcard[data-card="xp"] .file-preview-head button[aria-label="'+await f.evaluate(()=>wsT('js.card.close'))+'"]').evaluate(b=>b.click());
  const resetIds=await f.evaluate(()=>WsCards.list().filter(c=>c.kind==='preview'||c.kind==='panel').map(c=>c.id));
  for(const id of resetIds){
   await showCard(id);
   await f.waitForFunction(id=>{const c=WsCards.list().find(c=>c.id===id);return WsCards.viewLive(c.body)&&(c.kind==='preview'?c._previewFilled&&c._previewDrawTurn===c.turn:c._panelMounted)&&!c._scrollFillReset;},id);
   await f.evaluate(id=>{const b=WsCards.list().find(c=>c.id===id).body;b.dispatchEvent(new WheelEvent('wheel'));b.scrollTop=0;b.scrollLeft=0;b.dispatchEvent(new Event('scroll'));},id);
   const isFrame=await f.evaluate(id=>!!WsCards.list().find(c=>c.id===id).body.querySelector('iframe.mockup-frame,.pv-sand iframe'),id);
   if(isFrame){
    const doc=await child(f,id);
    await doc.evaluate(()=>{dispatchEvent(new WheelEvent('wheel'));scrollTo(0,0);document.querySelectorAll('.inner').forEach(el=>{el.scrollTop=0;el.scrollLeft=0;el.dispatchEvent(new Event('scroll'));});dispatchEvent(new Event('scroll'));});
    try {
     await f.waitForFunction(id=>{const c=WsCards.list().find(c=>c.id===id),s=c._previewFrameScroll||c._panelFrameScroll;return s&&s.x===0&&s.y===0&&!s.targets.length;},id);
    } catch(error) {
     console.error('FRAME RESET '+JSON.stringify(await f.evaluate(id=>{const c=WsCards.list().find(c=>c.id===id);return {id,kind:c.kind,input:c._viewInput,preview:c._previewFrameScroll,panel:c._panelFrameScroll,previewPending:c._previewFramePending,panelPending:c._panelFramePending};},id)));
     console.error('FRAME POSITION '+JSON.stringify(await doc.evaluate(()=>({x:scrollX,y:scrollY,targets:[...document.querySelectorAll('.inner')].map(el=>[el.scrollLeft,el.scrollTop])}))));
     throw error;
    }
   }
   await hasPos(f,id,0,0);
  }
  await f.evaluate(()=>{WsCards.showGlobal('global');const b=document.querySelector('[data-global-card="global"] .bc-body');b.dispatchEvent(new WheelEvent('wheel'));b.scrollTop=0;b.scrollLeft=0;b.dispatchEvent(new Event('scroll'));wsSaveSessionView();});
  const cleared=await f.evaluate(()=>WsCards.exportViewState());
  assert.equal(cleared.sessions.livesession,undefined);assert.deepEqual(cleared.global.cards,{});checks++;
  await tab.reload({waitUntil:'domcontentloaded'});f=await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();await settled(f,'livesession');
  for(const id of resetIds){await showCard(id);if(await f.evaluate(id=>WsCards.list().find(c=>c.id===id).kind==='preview',id))await cardReady(f,id);await hasPos(f,id,0,0);
   if(await f.evaluate(id=>!!WsCards.list().find(c=>c.id===id).body.querySelector('iframe.mockup-frame,.pv-sand iframe'),id)){
    const doc=await child(f,id);assert.deepEqual(await doc.evaluate(()=>[scrollX,scrollY,...Array.from(document.querySelectorAll('.inner'),el=>el.scrollTop+el.scrollLeft)]),[0,0,...Array( await doc.locator('.inner').count()).fill(0)]);
   }
  }
  await f.evaluate(()=>WsCards.showGlobal('global'));
  await f.waitForFunction(()=>{const b=document.querySelector('[data-global-card="global"] .bc-body');return b&&b.firstElementChild&&b.scrollTop===0&&b.scrollLeft===0;});checks++;
  console.log('PASS global F5 and real default scroll clearing survives F5');
  // More than the retired 32-card memo limit must survive an actual new realm.
  const seeded=await f.evaluate(()=>{
   const s=WsCardScrollStore,p=s.scope('livesession'),keys=[];
   for(let i=0;i<48;i++){const key=p+'c:capacity-'+i;keys.push(key);s.set(key,JSON.stringify({x:i,y:200+i,k:'capacity-'+i}));}
   return keys;
  });
  let disk=await persisted(tab);for(const [i,key] of seeded.entries())assert.equal(disk[key].y,200+i);
  await tab.reload({waitUntil:'domcontentloaded'});f=await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();await settled(f,'livesession');
  await bounded(tab.evaluate(()=>WsCardScrollStore.ready()),'card scroll hydration');
  assert.deepEqual(await f.evaluate(keys=>keys.map(k=>JSON.parse(WsCardScrollStore.get(k)).y),seeded),seeded.map((_,i)=>200+i));
  checks++;console.log('PASS (1) 48 card entries persist through IndexedDB and F5');

  let a=await openFile(f,'accept-a.txt',{keep:true});
  const b=await f.evaluate(()=>{const c=WsCards.open('preview',{path:'accept-a.txt'});c.show();return c.id;});
  await cardReady(f,b);await hasPos(f,b,0,0);
  await pos(f,a,240,40);await pos(f,b,360,60);await hasPos(f,a,240,40);await hasPos(f,b,360,60);
  await f.evaluate(()=>wsSaveSessionView());
  const ak=await cardKeys(f,a),bk=await cardKeys(f,b);disk=await persisted(tab);
  assert.equal(disk[ak.card].y,240);assert.equal(disk[bk.card].y,360);
  checks++;console.log('PASS (4) simultaneously open same-file cards keep independent positions');
  await closeCard(f,b);await closeCard(f,a);
  // Remove the prior pair's fixture history before creating pristine siblings.
  // All deletion assertions below exercise production lifecycle hooks.
  await f.evaluate(key=>WsCardScrollStore.delete(key),ak.file);
  a=await openFile(f,'accept-a.txt',{keep:true});
  const untouched=await f.evaluate(()=>{const c=WsCards.open('preview',{path:'accept-a.txt'});c.show();return c.id;});
  await cardReady(f,untouched);await hasPos(f,untouched,0,0);
  await pos(f,a,240,40);await f.evaluate(()=>wsSaveSessionView());
  const closed=await cardKeys(f,a);await closeCard(f,a);
  assert.equal(await f.evaluate(k=>WsCardScrollStore.has(k),closed.card),false);
  disk=await persisted(tab);assert.equal(disk[closed.card],undefined);assert.equal(disk[closed.file].y,240);
  await closeCard(f,untouched);disk=await persisted(tab);assert.equal(disk[closed.file].y,240);
  checks++;console.log('PASS (8) untouched top sibling leaves closed sibling file fallback intact');
  a=await openFile(f,'accept-a.txt');assert.notEqual('s:livesession:c:'+a,closed.card);await hasPos(f,a,240,40);
  checks++;console.log('PASS (2) close deletes dead card in RAM/IDB and reopen restores file fallback');

  const slot=a;
  assert.equal(await openFile(f,'accept-b.txt'),slot,'B reuses floating preview slot');await hasPos(f,slot,0,0);
  await pos(f,slot,320,20);
  assert.equal(await openFile(f,'accept-a.txt'),slot,'A reuses floating preview slot');await hasPos(f,slot,240,40);
  checks++;console.log('PASS (3) WsPreview.open slot A -> B -> A restores A');
  await openFile(f,'accept-a.txt',{line:100});
  await f.waitForFunction(id=>{const c=WsCards.list().find(c=>c.id===id),mark=c.body.querySelector('.pv-mark');return mark&&c.body.scrollTop>1000&&Math.abs(c.body.scrollTop-(parseFloat(mark.style.top)-Math.round(c.body.clientHeight/3)))<2;},slot);
  checks++;console.log('PASS (5) explicit #L100 jumps over cached scroll');
  await openFile(f,'accept-a.txt');await pos(f,slot,240,40);await f.evaluate(()=>wsSaveSessionView());
  const reset=await cardKeys(f,slot);
  await f.evaluate(id=>{const c=WsCards.list().find(c=>c.id===id);c.body.dispatchEvent(new WheelEvent('wheel'));c.body.scrollTo(0,0);c.body.dispatchEvent(new Event('scroll'));wsSaveSessionView();},slot);
  assert.deepEqual(await f.evaluate(keys=>keys.map(k=>WsCardScrollStore.has(k)),[reset.card,reset.file]),[false,false]);
  disk=await persisted(tab);assert.equal(disk[reset.card],undefined);assert.equal(disk[reset.file],undefined);
  await tab.reload({waitUntil:'domcontentloaded'});f=await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();await settled(f,'livesession');
  await f.evaluate(id=>WsCards.list().find(c=>c.id===id).show(),slot);await cardReady(f,slot);await hasPos(f,slot,0,0);
  await closeCard(f,slot);a=await openFile(f,'accept-a.txt');await hasPos(f,a,0,0);
  disk=await persisted(tab);assert.equal(disk[reset.card],undefined);assert.equal(disk[reset.file],undefined);
  checks++;console.log('PASS (6) explicit top reset deletes card/file keys and survives F5 and reopen');

  // SysOpen embeds the store in the head and again in CardsScript. Count only
  // owner opens, not the short-lived diagnostic connections in persisted().
  assert.equal(await tab.evaluate(()=>document.documentElement.dataset.sysopen),'1');
  assert.equal(await tab.evaluate(()=>Array.from(document.scripts).filter(s=>s.textContent.includes('ws.dashboard.card-scroll')).length),2);
  assert.equal(await tab.evaluate(()=>__scrollOpens),1);
  assert.deepEqual(await f.evaluate(()=>[WsCardScrollStore===top.WsCardScrollStore,__scrollOpens]),[true,0]);
  await pos(f,a,260,40);await f.evaluate(()=>wsSaveSessionView());const evictedKeys=await cardKeys(f,a);
  // Dispose the real session realm while retaining its shell, as a host cache
  // eviction does. Clone its src into a fresh realm rather than reusing globals.
  await tab.evaluate(()=>{window.__scrollOwner=WsCardScrollStore;const old=document.querySelector('iframe.sframe.on');const next=old.cloneNode();old.replaceWith(next);});
  await tab.waitForFunction(()=>document.querySelector('iframe.sframe.on').contentWindow.WsCards?.bound());
  assert.equal(f.isDetached(),true,'old session realm was evicted');
  f=await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();await settled(f,'livesession');
  await f.evaluate(id=>WsCards.list().find(c=>c.id===id).show(),a);await cardReady(f,a);await hasPos(f,a,260,40);
  assert.deepEqual(await f.evaluate(()=>[WsCardScrollStore===top.__scrollOwner,__scrollOpens]),[true,0]);
  assert.equal(await tab.evaluate(()=>__scrollOpens),1);disk=await persisted(tab);assert.equal(disk[evictedKeys.card].y,260);
  checks++;console.log('PASS (7) SysOpen duplicate evaluation owns one IDB connection; frame eviction retains shell state');
  assert.deepEqual(errors,[]);console.log('CHECKS '+checks+' FAIL 0 SKIP 0');
 }finally{await browser.close();}
})().catch(e=>{console.error(e);process.exitCode=1;});
