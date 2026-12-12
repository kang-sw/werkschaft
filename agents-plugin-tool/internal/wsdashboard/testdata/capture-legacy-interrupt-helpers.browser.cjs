'use strict';
// Only current scripts receive inspection exports and crash boundaries.
// Historical scripts are served unchanged by openLegacyFrame.
const assert=require('node:assert/strict');
const {openLegacyFrame,regularStorage}=require('./capture-legacy.browser.cjs');
const hook=String.raw`
window.legacyInterrupt={ready:()=>draftLoaded,images:()=>imgs,outbox:()=>outbox,
 unsaved:()=>draftUnsaved,settled:()=>!draftWrite,stop:'',fail:false,stopTimer(){clearTimeout(draftTimer);},
 pauseCancel(){cancelRestoreBooted=false;onSessionBoot(function(){cancelRestoreBooted=false;});},
 async cancelDurable(id){
  const row=rid,before=new Set(cancelRequests);cancelEntry(id,()=>{throw Error('cancel refused');});
  const requests=Array.from(cancelRequests).filter(r=>!before.has(r));if(requests.length!==1)throw Error('cancel registration');
  await Promise.all(requests);const hydration=cancelHydrations.get(cancelLocalKey(row,id));if(hydration)await hydration;
  const parts=await draftTransaction(false,null,row,await captureDatabase(),true);
  const payload=parts[1].get(id);if(!payload||!cancelSlots(payload).every(n=>cancelImage(payload,n)))throw Error('durable cancel missing');
  return payload.windowCaptureCancelID;
 }};
const fixtureFinishEntry=captureFinishEntry;
captureFinishEntry=function(){if(legacyInterrupt.stop==='entry')debugger;return fixtureFinishEntry.apply(this,arguments);};
const fixtureRetire=captureRetireTransaction;
captureRetireTransaction=function(){if(legacyInterrupt.stop==='retiring')debugger;return fixtureRetire.apply(this,arguments);};
const fixturePut=IDBObjectStore.prototype.put;
IDBObjectStore.prototype.put=function(value,key){
 if(legacyInterrupt.fail&&this.transaction.db.name==='ws.dashboard.recovery.capture')throw new DOMException('fixture quota','QuotaExceededError');
 return fixturePut.call(this,value,key);
};
const fixtureSet=Storage.prototype.setItem;
Storage.prototype.setItem=function(key,value){
 const result=fixtureSet.call(this,key,value);
 if(legacyInterrupt.stop==='transferred'&&key==='ws.dashboard.draft.livesession'&&JSON.parse(value).captureTransfer)debugger;
 return result;
};
`;
const png='iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==';
const spec={card:'window',rect:{x:0,y:0,width:1,height:1},raster:'ok',lineage:null,lineageState:'none',
 note:'interrupt-private-note',context:{v:1,source:'main',hits:[1],nodes:[{id:1,parent:null,segment:'div.acceptance',text:'interrupt-private-context',children:[]}],partial:false,truncated:false}};
const pngSHA='6b7fa434f92a8b80aab02d9bf1a12e49ffcae424e4013a1c4f68b67e3d2bbcd0';
const budget=process.env.CI&&!/^(0|false)$/i.test(process.env.CI)?90000:30000;

async function fixture(browser,cfg,run) {
 const context=await browser.newContext({locale:'en-US',viewport:{width:1440,height:900}});
 context.setDefaultTimeout(budget);
 const errors=[],posts=[],legacyPages=new Set(),legacyProofs=[];
 let holdACK=false,releaseACK,enteredACK;
 let ackEntered=new Promise(resolve=>enteredACK=resolve);
 const trace=event=>console.log(JSON.stringify({case:cfg.case,...event}));
 await context.addInitScript(()=>{
  window.fixtureDBOpens=[];const open=indexedDB.open.bind(indexedDB);
  indexedDB.open=function(name,...args){fixtureDBOpens.push(name);return open(name,...args);};
 });
 await context.addCookies([{name:'ws_dashboard_lang',value:'en',url:cfg.base}]);
 await context.route('**/*',async route=>{
  const req=route.request(),url=new URL(req.url());
  if(url.origin!==cfg.base)return route.abort();
  if(url.pathname==='/s/livesession/message'&&req.method()==='POST'){
   const response=await route.fetch(),ack=await response.json();
   posts.push({body:req.postDataJSON(),id:ack.id,legacy:legacyPages.has(req.frame().page())});
   trace({event:'message-committed',id:ack.id,legacy:posts.at(-1).legacy});
   if(holdACK){enteredACK();await new Promise(resolve=>releaseACK=resolve);}
   return route.fulfill({response}).catch(()=>{});
  }
  if(url.pathname==='/s/'+cfg.main||url.pathname==='/s/'+cfg.frame){
   const response=await route.fetch(),body=await response.text();
   return route.fulfill({response,body:body.replace('  function inlineSend() {',hook+'\n  function inlineSend() {')});
  }
  return route.continue();
 });
 async function open(){
  const page=await context.newPage();page.on('pageerror',e=>errors.push(e.message));
  await page.goto(cfg.base+'/s/livesession',{waitUntil:'domcontentloaded'});
  const frame=await(await page.locator('iframe.sframe.on[src^="/s/livesession?"]').elementHandle()).contentFrame();
  await frame.waitForFunction(()=>window.legacyInterrupt?.ready()&&document.getElementById('ctext')?.wsc&&!document.getElementById('grid').inert);
  return {page,frame,close:()=>page.close()};
 }
 async function old(){
  const w=await openLegacyFrame(context,cfg,legacyPages,trace);
  legacyProofs.push(w.scripts);
  assert.equal(await w.frame.evaluate(()=>!!window.legacyInterrupt),false,'historical renderer is unmodified');
  assert.equal(await w.frame.evaluate(()=>fixtureDBOpens.includes('ws.dashboard.recovery.capture')),false,'historical renderer never opens protection');
  assert.equal((await regularStorage(w.frame)).leaked,false,'no protected content in legacy stores');
  return w;
 }
 async function input(w,text){
  const editor=await w.frame.locator('#ctext').evaluateHandle(el=>el.wsc.editor);
  await editor.asElement().fill(text);await editor.dispose();
 }
 async function save(w,expected=true){
  assert.equal(await w.frame.evaluate(()=>window.wsPersistDraftForWindowClose()),expected,'renderer save outcome');
 }
 async function apply(w){
  const result=await w.frame.evaluate(({spec,png})=>{
   const c=document.getElementById('ctext');c.setSelectionRange(c.value.length,c.value.length);
   return WsComposer.addPreviewRegionCapture({...spec,image:new Blob([Uint8Array.from(atob(png),c=>c.charCodeAt(0))],{type:'image/png'})});
  },{spec,png});assert.equal(result.ok,true);
 }
 async function snap(w){
  return w.frame.evaluate(async()=>{
   const req=r=>new Promise((ok,bad)=>{r.onsuccess=()=>ok(r.result);r.onerror=()=>bad(r.error);});
   async function normalize(value){
    if(value instanceof Blob)return {bytes:value.size,type:value.type,sha256:Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256',await value.arrayBuffer())),b=>b.toString(16).padStart(2,'0')).join('')};
    if(Array.isArray(value))return Promise.all(value.map(normalize));
    if(value&&typeof value==='object')return Object.fromEntries(await Promise.all(Object.entries(value).map(async([k,v])=>[k,await normalize(v)])));
    return value;
   }
   const databases=await indexedDB.databases(),stores=[];
   for(const name of ['ws.dashboard.recovery','ws.dashboard.recovery.capture']){
    if(!databases.some(d=>d.name===name)){stores.push({row:null,cancels:[],keys:[]});continue;}
    const db=await req(indexedDB.open(name,1));
    const row=await req(db.transaction('drafts').objectStore('drafts').get('livesession'))||null;
    // Inspect the physical metadata and referenced bytes independently of the
    // renderer, including while that renderer is the historical build.
    async function hydrate(value){
     if(!value||typeof value!=='object'||value instanceof Blob)return;
     if(value.blobKey&&!value.blob)value.blob=(await req(db.transaction('drafts').objectStore('drafts').get(value.blobKey))).blob;
     for(const part of Object.values(value))await hydrate(part);
    }
    if(name.endsWith('.capture'))await hydrate(row);
    const keys=await req(db.transaction('drafts').objectStore('drafts').getAllKeys());
    const cancelKeys=keys.filter(k=>Array.isArray(k)&&k[0]==='cancel'&&k[1]==='livesession');
    const cancels=[];for(const key of cancelKeys)cancels.push(await req(db.transaction('drafts').objectStore('drafts').get(key)));
    stores.push(await normalize({row,cancels,keys}));db.close();
   }
   const field=document.getElementById('ctext');
   return {regular:stores[0],protected:stores[1],local:JSON.parse(localStorage.getItem('ws.dashboard.draft.livesession')),
    text:field.value,capsules:field.wsc.snapshot(),
    images:window.legacyInterrupt?await normalize(legacyInterrupt.images().map(p=>({id:p.id,n:p.n,blob:p.blob,ref:p.ref}))):[],
    outbox:window.legacyInterrupt?legacyInterrupt.outbox().filter(m=>!m.acked).map(m=>({id:m.recoveryID,paused:m.paused,sent:m.sent})):[]};
  });
 }
 async function kill(w){
  // Closing a page does not dispatch beforeunload/pagehide by default. Disable
  // execution first so pending continuations cannot save while CDP closes it.
  const cdp=await context.newCDPSession(w.page);await cdp.send('Emulation.setScriptExecutionDisabled',{value:true});
  await w.page.close({runBeforeUnload:false});await cdp.detach().catch(()=>{});
 }
 async function stop(w,point,trigger){
  const cdp=await context.newCDPSession(w.page);await cdp.send('Debugger.enable');
  const paused=new Promise((resolve,reject)=>{
   const timer=setTimeout(()=>reject(Error('crash boundary not reached: '+point)),budget);
   cdp.once('Debugger.paused',event=>{clearTimeout(timer);resolve(event);});
  });
  await w.frame.evaluate(point=>{legacyInterrupt.stop=point;legacyInterrupt.stopTimer();},point);
  // Own the pending action immediately: close intentionally rejects evaluate.
  const action=trigger().then(()=>null,error=>error);
  await paused;
  trace({event:'renderer-interrupted',point});
  await w.page.close({runBeforeUnload:false});await action;
  await cdp.detach().catch(()=>{});
 }
 async function entry(){
  const w=await open();await input(w,'stale autosave');await save(w);
  await apply(w);
  await stop(w,'entry',()=>w.frame.evaluate(()=>wsSaveSessionDraft()));
 }
 async function retiring(point){
  const w=await open();await input(w,'transfer text');await save(w);await apply(w);await save(w);
  const before=(await snap(w)).protected.row.active;
  await stop(w,point,()=>w.frame.locator('.wsc-capture-remove').click());
  return before;
 }
 async function send(w){
  const response=w.page.waitForResponse(r=>r.request().method()==='POST'&&r.url()===cfg.base+'/s/livesession/message');
  await w.frame.locator('#csend').click();const r=await response;assert.equal(r.status(),200);const ack=await r.json();
  await w.frame.waitForFunction(id=>!!document.querySelector('[data-entry="'+id+'"]'),ack.id);
  await save(w);return ack;
 }
 async function legacySession({text='legacy unrelated text',sendText=true,keepText}={}){
  const w=await old();await input(w,text);await save(w);
  if(sendText)await send(w);
  if(keepText){await input(w,keepText);await save(w);}
  assert.equal((await regularStorage(w.frame)).leaked,false);await w.close();
 }
 try{
  await run({context,trace,open,old,input,save,apply,snap,kill,stop,entry,retiring,send,legacySession,posts,
   hold(){holdACK=true;return ackEntered;},release(){holdACK=false;releaseACK?.();}});
  assert.deepEqual(errors,[],'no current renderer exceptions');
  assert.ok(legacyProofs.length,'each named case executes a pinned historical renderer');
  trace({event:'completed',passed:true,legacySessions:legacyProofs.length,messagePosts:posts.length});
 }finally{holdACK=false;releaseACK?.();await context.close();}
}
function complete(active){
 assert.ok(active,'complete draft');
 const capsule=active.draft.capsules.find(c=>c.kind==='capture');
 assert.ok(capsule);assert.deepEqual(capsule.payload.capture,{...spec,image:capsule.payload.capture.image});
 const image=active.images.find(p=>p.id===capsule.payload.captureImageId);
 assert.ok(image,'stable capture image association');assert.equal(image.n,capsule.payload.capture.image);
 assert.deepEqual(image.blob,{bytes:70,type:'image/png',sha256:pngSHA});
 return capsule;
}
function held(state){
 assert.equal(state.text,'','no automatic composer merge');
 assert.equal(state.protected.row.active,null,'ambiguous active stays held');
 const versions=state.protected.row.held;
 const capture=versions.find(v=>v.active.draft.capsules?.some(c=>c.kind==='capture'));
 assert.ok(capture?.ambiguity,'possibly delivered evidence retained');complete(capture.active);
 return capture;
}
async function controls(w){
 const item=w.frame.locator('.wcr-item[data-source="protected"]').filter({hasText:'interrupt-private-note'}).first();
 // Notes may be rendered inside the version text only; the generic first
 // protected item always carries the pre-exit complete capture in these cases.
 const target=await item.count()?item:w.frame.locator('.wcr-item[data-source="protected"]').first();
 for(const action of ['keep','edit','discard'])assert.equal(await target.locator('.wcr-'+action).count(),1);
 assert.ok(await w.frame.locator('.wcr-warn').count(),'possibly delivered warning visible');
}
module.exports={fixture,complete,held,controls,budget};
