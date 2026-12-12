'use strict';
// Isolated real inbox routes; every exported probe calls the shipped composer.
const assert = require('node:assert/strict');
const {createHash} = require('node:crypto');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const base = process.argv[2];
const fs=require('node:fs'),path=require('node:path'),inboxDir=process.argv[3];
const png = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==';
const digest = data => createHash('sha256').update(data).digest('hex');
const pngHash = digest(Buffer.from(png, 'base64'));
const hook = `window.cancelAcked=new Set();
const fixtureOutboxAcked=outboxAcked;outboxAcked=function(m,id,steered){const result=fixtureOutboxAcked(m,id,steered);window.cancelAcked.add(id);return result;};
window.cancelProbe={ready:()=>draftLoaded,booted:()=>cancelRestoreBooted,row:()=>rid,pending:()=>pendingCancelRestores.size,unsaved:()=>draftUnsaved,settled:()=>!draftWrite,
 images:()=>imgs,files:()=>textFiles,outbox:()=>outbox,draft:readDraft,cancel:cancelEntry,interrupt:interruptTurn,send:sendMessageNow,
 flush:flushCancelRestores,save:saveDraft,pause(){cancelRestoreBooted=false;onSessionBoot(function fixturePause(){cancelRestoreBooted=false;});},swap:swapSession,
 async cancelAndMaterialize(id){
  const row=rid,before=new Set(cancelRequests);
  cancelEntry(id,()=>{throw Error('cancel refusal')});
  const registered=Array.from(cancelRequests).filter(request=>!before.has(request));
  if(registered.length!==1)throw Error('fixture cancel request registration mismatch');
  await Promise.all(registered);
  const hydration=cancelHydrations.get(cancelLocalKey(row,id));
  if(hydration)await hydration;
  // This read resolves on transaction completion, after the specific request
  // and any pending hydration. Initial reference-only journaling is insufficient.
  const db=await captureDatabase(),records=await draftTransaction(false,null,row,db,true),payload=records[1].get(id);
  if(!payload||payload.windowCaptureCancelID!==id)throw Error('fixture cancellation identity mismatch');
  const slots=cancelSlots(payload);
  if(!slots.length||slots.some(slot=>!cancelImage(payload,slot)))throw Error('fixture committed cancellation PNG missing');
  return {row,id,requestRegistrations:registered.length,slots:slots.map(slot=>({slot,ref:payload.images[slot],n:payload.nums[slot],bytes:cancelImage(payload,slot).blob.size}))};
 },
 async data(row){const db=await captureDatabase();const records=await draftTransaction(false,null,row,db,true);return {record:records[0],journals:Array.from(records[1])};},
 occupy(){for(let i=0;i<8;i++){const ref='0123456789abcdef-'+(i+1)+'.png';imgs.push({id:'ref:'+ref,n:i+1,name:ref,ref,url:attachSrc(ref)});insertMarkers([i+1]);}renderImgs();},
 clear(){ctext.value='';ctext.wsc.restore([]);imgs.forEach(release);imgs=[];textFiles=[];syncMarkers();renderImgs();}};`;
const contextValue = {v:1,source:'main',hits:[1],nodes:[{id:1,parent:null,segment:'div.synthetic',text:'cancel-private-context',children:[]}],partial:false,truncated:false};
const canonical = n => `Window capture v1 (1x1 at 0,0 css px) [Image #${n}]\nNote (JSON): "cancel-private-note"\nContext (JSON): ${JSON.stringify(contextValue)}\nEnd window capture v1`;
(async () => {
 const browser = await chromium.launch({headless:true});
 try {
  // Cases share the isolated server inbox, so later pages can render earlier ACKs.
  const historicalPreviews = new Map();
  async function fixture(name, run) {
   if(process.env.CAPTURE_CANCEL_CASE && !name.includes(process.env.CAPTURE_CANCEL_CASE))return;
   const context = await browser.newContext({locale:'en-US',viewport:{width:1440,height:900}});
   const sourceRequests=[], errors=[], posts=[], reads=[], pages=[],unexpected=[],ackImages=new Map();
   let originalPath=null,previewResolve;const previewReady=new Promise(resolve=>previewResolve=resolve);
   let deny=false, fault='', holdReturn=false, releaseReturn, enteredReturn;
   let returnEntered = new Promise(resolve=>enteredReturn=resolve);
   await context.addCookies([{name:'ws_dashboard_lang',value:'en',url:base}]);
   await context.addInitScript(()=>{
    window.cancelMutations=[];window.cancelLeaks=[];window.cancelStorageFault=false;window.cancelRetiredKeys=new Set();
    const put=IDBObjectStore.prototype.put,del=IDBObjectStore.prototype.delete;
    IDBObjectStore.prototype.put=function(v,k){
     const db=this.transaction.db.name;
     if(db==='ws.dashboard.recovery.capture'){
      window.cancelMutations.push({store:this.name,op:'put'});
      if(window.cancelAllStorageFault)throw new DOMException('Synthetic protected storage failure','QuotaExceededError');
      if(window.cancelStorageFault && Array.isArray(k) && (v.payload?.windowCaptureImages||[]).some(p=>p.blob))throw new DOMException('Synthetic quota','QuotaExceededError');
     }
     const text=JSON.stringify(v);
     if(db==='ws.dashboard.recovery'&&(text.includes('cancel-private-')||text.includes('[capture:window]')))window.cancelLeaks.push('regular IDB');
     return put.call(this,v,k);
    };
    IDBObjectStore.prototype.delete=function(k){if(this.transaction.db.name==='ws.dashboard.recovery.capture'){window.cancelMutations.push({store:this.name,op:'delete'});if(Array.isArray(k)&&k[0]==='cancel')this.transaction.addEventListener('complete',()=>window.cancelRetiredKeys.add(JSON.stringify(k)));}return del.call(this,k);};
    const set=Storage.prototype.setItem;
    Storage.prototype.setItem=function(k,v){if(this===localStorage && /ws.dashboard.draft/.test(k) && /cancel-private-|\[capture:window\]/.test(v))window.cancelLeaks.push('local');return set.call(this,k,v);};
   });
   await context.route('**/*',async route=>{
    const req=route.request(),url=req.url();
    if(!url.startsWith(base+'/'))return route.abort();
    if(/\/attachment\//.test(url)){
     const requestPath=new URL(url).pathname;reads.push(requestPath);sourceRequests.push({path:requestPath,type:req.resourceType()});
     if(deny){
      // Acknowledged messages render their newly uploaded attachment. Only
      // the exact ACK record's image may pass; the cancelled source stays gone.
      const current=ackImages.get(requestPath), allowed=current||historicalPreviews.get(requestPath);
      if(allowed&&allowed.ordinal===2&&requestPath!==originalPath&&req.method()==='GET'&&req.resourceType()==='image'){
       const response=await route.fetch(),bytes=await response.body();
       assert.equal(response.status(),200);assert.equal(bytes.length,70);assert.equal(digest(bytes),pngHash);
       await route.fulfill({response});if(current)previewResolve(allowed);return;
      }
      if(requestPath!==originalPath)unexpected.push(requestPath);
      return route.fulfill({status:404,body:'synthetic unavailable'});
     }
     if(fault==='type')return route.fulfill({status:200,contentType:'text/html',body:'synthetic wrong type'});
     if(fault==='redirect')return route.fulfill({status:302,headers:{Location:base+'/s/boardsession'}});
     if(fault==='oversize')return route.fulfill({status:200,contentType:'image/png',body:Buffer.alloc(10*1024*1024+1)});
    }
    if(/\/s\/[^/?]+\.js(?:\?.*)?$/.test(url)){
     const response=await route.fetch(),text=await response.text();
     return route.fulfill({response,body:text.replace('  function inlineSend() {',hook+'\n  function inlineSend() {')});
    }
    if(req.method()==='POST'&&/\/(message|cancel|interrupt)$/.test(url)){
     const action=new URL(url).pathname.split('/').pop();
     const response=await route.fetch();
     if(action==='message'){
      posts.push(req.postDataJSON());const ack=await response.json();
      assert.match(ack.id,/^[0-9]{8}T[0-9]{6}\.[0-9]{9}Z-[0-9a-f]{8}$/);
      const entry=JSON.parse(fs.readFileSync(path.join(inboxDir,ack.id+'.json'),'utf8'));
      (entry.images||[]).forEach((file,slot)=>{
       const filename=path.basename(file);assert.match(filename,/^[0-9a-f]{16}-[1-9][0-9]?\.png$/);
       const bytes=fs.readFileSync(file);assert.equal(bytes.length,70);assert.equal(digest(bytes),pngHash);
       const requestPath='/s/livesession/attachment/'+filename;
       ackImages.set(requestPath,{ackID:ack.id,ordinal:posts.length,slot,n:entry.imageNums[slot],path:requestPath,bytes:bytes.length,sha256:digest(bytes)});
      });
     }
     if(holdReturn && action!=='message'){
      enteredReturn();await new Promise(resolve=>releaseReturn=resolve);
     }
     return route.fulfill({response});
    }
    return route.continue();
   });
   async function open(row='livesession'){
    const page=await context.newPage();pages.push(page);page.on('pageerror',e=>errors.push(e.message));
    await page.goto(base+'/s/'+row,{waitUntil:'domcontentloaded'});
    const el=await page.locator('iframe.sframe.on[src^="/s/'+row+'?"]').elementHandle();
    const frame=await el.contentFrame();
    await frame.waitForFunction(()=>window.cancelProbe?.ready()&&document.getElementById('ctext')?.wsc&&!document.getElementById('grid').inert);
    return {page,frame};
   }
   async function api(w,action,body,row='livesession'){
    return w.frame.evaluate(async({action,body,row})=>{
     const r=await fetch('/s/'+row+'/'+action,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body),cache:'no-store'});
     const text=await r.text();if(!r.ok)throw Error('fixture route '+r.status+' '+text);return JSON.parse(text);
    },{action,body,row});
   }
   async function seed(w,{text=canonical(9),image=true,textFile=false}={}){
    const body={text};if(image)body.images=[{name:'synthetic.png',n:9,data:png}];
    if(textFile)body.textFiles=[{name:'synthetic.txt',n:4,data:Buffer.from('synthetic returned text\n').toString('base64')}];
    return api(w,'message',body);
   }
   async function snapshot(w,row='livesession'){
    return w.frame.evaluate(async row=>{
     const data=await cancelProbe.data(row);
     const hash=async p=>({id:p.id,n:p.n,ref:p.ref||'',name:p.name,bytes:p.blob?.size||0,hash:p.blob?Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256',await p.blob.arrayBuffer())),b=>b.toString(16).padStart(2,'0')).join(''):null});
     return {text:document.getElementById('ctext').value,draft:cancelProbe.draft(),images:await Promise.all(cancelProbe.images().map(hash)),files:cancelProbe.files().map(f=>({n:f.n,ref:f.ref})),
      record:data.record,journals:await Promise.all(data.journals.map(async([id,p])=>({id,text:p.text,copies:await Promise.all((p.windowCaptureImages||[]).map(hash))}))),
      leaks:window.cancelLeaks,mutations:window.cancelMutations,unsaved:cancelProbe.unsaved()};
    },row);
   }
   async function saved(w){assert.equal(await w.frame.evaluate(()=>cancelProbe.save()),true,'fixture save');await w.frame.waitForFunction(()=>cancelProbe.settled());}
   async function restored(w,count=1){await w.frame.waitForFunction(count=>cancelProbe.images().length===count&&document.getElementById('ctext').wsc.snapshot().some(r=>r.kind==='capture'),count);await saved(w);}
   async function journals(w,count){
    assert.equal(count,0);await w.frame.waitForFunction(()=>window.cancelRetiredKeys.size>0);
    assert.equal(await w.frame.evaluate(async()=>(await cancelProbe.data('livesession')).journals.length),count);
   }
   async function send(w){
    const response=w.page.waitForResponse(r=>r.request().method()==='POST'&&r.url()===base+'/s/livesession/message');
    await w.frame.evaluate(()=>cancelProbe.send());const r=await response;assert.equal(r.status(),200);const ack=await r.json();await w.frame.waitForFunction(id=>window.cancelAcked.has(id),ack.id);await saved(w);return ack;
   }
   try{await run({open,api,seed,snapshot,saved,restored,journals,send,reads,posts,sourceRequests,
    protectSource(value){originalPath=value;},sourceReads(value){return reads.filter(p=>p===value).length;},preview:()=>previewReady,deny:v=>deny=v,fault:v=>fault=v,
    hold(){holdReturn=true;return returnEntered;},release(){holdReturn=false;releaseReturn?.();}});
    assert.deepEqual(errors,[],'renderer exceptions');assert.deepEqual(unexpected,[],'no unexpected attachment paths');
    for(const [requestPath,preview] of ackImages)if(preview.ordinal===2)historicalPreviews.set(requestPath,preview);
    for(const page of pages)for(const frame of page.frames())if(!frame.isDetached()&&await frame.evaluate(()=>!!window.cancelProbe).catch(()=>false))assert.deepEqual((await snapshot({frame})).leaks,[],'no raw capture storage leakage');
    console.log(JSON.stringify({case:name,passed:true,attachmentReads:reads.length,messagePosts:posts.length,pngBytes:Buffer.from(png,'base64').length,pngSHA256:pngHash}));
   }finally{holdReturn=false;releaseReturn?.();await context.close();}
  }
  await fixture('ordinary cancellation has no protected mutations',async f=>{
   const w=await f.open(),res=await f.seed(w,{text:'ordinary returned',image:false});
   await w.frame.evaluate(()=>window.cancelMutations=[]);
   await w.frame.evaluate(id=>cancelProbe.cancel(id,()=>{throw Error('cancel refusal')}),res.id);
   await w.frame.waitForFunction(()=>document.getElementById('ctext').value==='ordinary returned');await f.saved(w);
   assert.deepEqual((await f.snapshot(w)).mutations,[]);assert.equal(f.reads.length,0);
  });
  await fixture('failed protected journal restores complete unsaved memory and retries once',async f=>{
   let w=await f.open(),res=await f.seed(w);
   await w.frame.evaluate(()=>{window.cancelAllStorageFault=true;});
   await w.frame.evaluate(id=>cancelProbe.cancel(id,()=>{throw Error('cancel refusal')}),res.id);
   await w.frame.waitForFunction(()=>cancelProbe.images().length===1&&document.getElementById('ctext').wsc.snapshot().some(r=>r.kind==='capture')&&cancelProbe.settled());
   const state=await f.snapshot(w);
   assert.equal(state.unsaved,true);assert.equal(state.journals.length,0);assert.equal(state.record,null);
   assert.equal(state.images[0].hash,pngHash);assert.equal(state.draft.capsules[0].payload.capture.note,'cancel-private-note');
   assert.deepEqual(state.draft.capsules[0].payload.capture.context,contextValue);
   assert.equal(await w.frame.evaluate(()=>cancelProbe.pending()),1,'unsaved payload retained for retry');
   assert.equal(await w.frame.evaluate(()=>localStorage.getItem('ws.dashboard.draft.livesession')),null,'no regular overwrite');
   await w.frame.evaluate(async()=>{window.cancelAllStorageFault=false;await cancelProbe.flush();await cancelProbe.flush();});
   await f.saved(w);assert.equal((await f.snapshot(w)).images.length,1,'retry never duplicates the return');
   assert.equal(await w.frame.evaluate(()=>cancelProbe.pending()),0);
   await w.page.close();w=await f.open();await f.restored(w);
   assert.equal((await f.snapshot(w)).images[0].hash,pngHash);
  });
  for(const active of [false,true])await fixture('cancel-only true boot '+(active?'with draft':'empty draft'),async f=>{
   const w=await f.open();
   if(active){await w.frame.evaluate(()=>{document.getElementById('ctext').value='existing draft';});await f.saved(w);}
   const res=await f.seed(w);
   const barrier=await w.frame.evaluate(async id=>{cancelProbe.pause();return await cancelProbe.cancelAndMaterialize(id);},res.id);
   assert.equal(barrier.row,'livesession');assert.equal(barrier.id,res.id);assert.equal(barrier.requestRegistrations,1);
   const before=await f.snapshot(w);assert.equal(before.journals.length,1,'paused canonical journal retained');assert.equal(before.journals[0].copies[0].hash,pngHash);
   console.log(JSON.stringify({case:'cancel-only true boot '+(active?'with draft':'empty draft'),event:'durable-cancel-PNG',...barrier,sha256:before.journals[0].copies[0].hash}));
   const sourcePath='/s/livesession/attachment/'+barrier.slots[0].ref;f.protectSource(sourcePath);
   const durableReads=f.sourceReads(sourcePath);const sourceTypes=f.sourceRequests.filter(r=>r.path===sourcePath).map(r=>r.type);
   assert.equal(sourceTypes.filter(type=>type==='fetch').length,1,'one PNG materialization fetch');
   assert.ok(sourceTypes.every(type=>type==='fetch'||type==='image'),'only materialization and thumbnail reads');
   assert.ok(sourceTypes.filter(type=>type==='image').length<=1,'at most one incidental source thumbnail');
   f.deny(true);await w.page.close();const a=await f.open();await f.restored(a);
   assert.equal(f.sourceReads(sourcePath),durableReads,'no original source read on first reopen');
   const restored=await f.snapshot(a);assert.equal(restored.images[0].hash,pngHash);assert.equal(restored.images[0].ref,'');
   assert.equal(restored.draft.capsules[0].payload.capture.note,'cancel-private-note');assert.deepEqual(restored.draft.capsules[0].payload.capture.context,contextValue);
   assert.ok(restored.text.endsWith(active?'existing draft':'[capture:window]'));
   await f.journals(a,0);const b=await f.open();await f.restored(b);assert.equal((await f.snapshot(b)).images.length,1);
   assert.equal(f.sourceReads(sourcePath),durableReads,'no original source read on second reopen');
   const count=f.sourceReads(sourcePath),postsBefore=f.posts.length,ack=await f.send(a);assert.equal(f.posts.length,postsBefore+1,'one resend');assert.notEqual(ack.id,res.id);assert.equal(f.posts.at(-1).images.length,1);assert.equal(Buffer.from(f.posts.at(-1).images[0].data,'base64').length,70);assert.equal(digest(Buffer.from(f.posts.at(-1).images[0].data,'base64')),pngHash);
   assert.equal(f.posts.at(-1).images[0].n,9,'canonical image number preserved');
   assert(f.posts.at(-1).text.includes('<ws:capture card="window" rect="0,0,1x1" raster="attached" image="9" lineage-state="unavailable">\n<ws:note>cancel-private-note</ws:note>\n</ws:capture>'),
     'legacy cancellation resends a canonical envelope bound to the original PNG');
   // The badge keeps its thumbnail inert until the receipt details open.
   await a.frame.locator('.msg[data-entry="'+ack.id+'"] .icapsule-capture').click();
   await a.frame.locator('#icapsule-pop img').waitFor({state:'visible'});
   const preview=await f.preview();assert.equal(preview.ackID,ack.id);assert.equal(preview.n,9);assert.notEqual(preview.path,sourcePath);
   const cleaned=await a.frame.evaluate(async()=>{const d=await cancelProbe.data('livesession');return !d.record?.active&&!Object.keys(d.record?.deliveries||{}).length&&!d.journals.length;});assert.equal(cleaned,true,'acknowledged send and cancel cleanup');
   // One materialization fetch is required; the seed's lazy thumbnail can
   // race cancellation. Neither both reopens nor ACK may reread the source.
   assert.equal(f.sourceReads(sourcePath),count,'no read after durable copies');assert.equal(count,durableReads);
   console.log(JSON.stringify({case:'cancel-only true boot '+(active?'with draft':'empty draft'),event:'source-and-ack-budget',cancellationID:res.id,sourcePath,originalRequests:count,sourceTypes,globalRequests:f.reads.length,preview}));
  });
 } finally {await browser.close();}
})().catch(error=>{console.error(error.stack||error);process.exitCode=1;});
