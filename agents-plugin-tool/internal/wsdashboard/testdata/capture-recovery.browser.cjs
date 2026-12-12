'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs'),path=require('node:path'),readline=require('node:readline');
const {createHash}=require('node:crypto');
const {chromium}=require(process.env.WS_PLAYWRIGHT_MODULE);
const {legacyWriter,regularStorage}=require('./capture-legacy.browser.cjs');
const cfg=JSON.parse(process.argv[2]);
const label='legacy cancelled Desktop expiry';
const digest=data=>createHash('sha256').update(data).digest('hex');
const png='iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==';
const pngHash=digest(Buffer.from(png,'base64'));
const contextValue={v:1,source:'main',hits:[1],nodes:[{id:1,parent:null,segment:'div.synthetic',text:'expiry-private-context',children:[]}],partial:false,truncated:false};
const canonical=n=>'Window capture v1 (1x1 at 0,0 css px) [Image #'+n+']\nNote (JSON): "expiry-private-note"\nContext (JSON): '+JSON.stringify(contextValue)+'\nEnd window capture v1';
const trace=value=>console.log(JSON.stringify({case:label,...value}));
const input=readline.createInterface({input:process.stdin});
let controlReply;
input.on('line',line=>{const reply=JSON.parse(line);assert.ok(controlReply,'expected Go control reply');const resolve=controlReply;controlReply=undefined;resolve(reply);});
async function control(action,id,ref,extra={}) {
 const ready=new Promise(resolve=>{assert.equal(controlReply,undefined);controlReply=resolve;});
 console.log(JSON.stringify({control:action,id,ref,...extra}));
 const reply=await ready;assert.equal(reply.ok,true,'Go '+action+' proof');assert.equal(reply.id,id);assert.equal(reply.ref,ref);
 trace({event:'go-'+action+'-confirmed',id,ref,...extra});
}
const hook=`
window.cancelExpiryAcked=new Set();
const expiryOutboxAcked=outboxAcked;
outboxAcked=function(m,id,steered){const result=expiryOutboxAcked(m,id,steered);window.cancelExpiryAcked.add(id);return result;};
window.cancelExpiryProbe={
 ready:()=>draftLoaded,
 images:()=>imgs,
 draft:readDraft,
 save:saveDraft,
 send:sendMessageNow,
 async cancelDurably(id){
  cancelRestoreBooted=false;
  onSessionBoot(function expiryPause(){cancelRestoreBooted=false;});
  const row=rid,before=new Set(cancelRequests);
  cancelEntry(id,()=>{throw Error('expiry cancel refusal');});
  const registered=Array.from(cancelRequests).filter(request=>!before.has(request));
  if(registered.length!==1)throw Error('expiry cancellation registration mismatch');
  await Promise.all(registered);
  const hydration=cancelHydrations.get(cancelLocalKey(row,id));
  if(hydration)await hydration;
  const db=await captureDatabase(),records=await draftTransaction(false,null,row,db,true);
  const payload=records[1].get(id);
  if(!payload||payload.windowCaptureCancelID!==id)throw Error('expiry cancellation identity mismatch');
  const slots=cancelSlots(payload);
  if(slots.length!==1||slots.some(slot=>!cancelImage(payload,slot)))throw Error('expiry committed PNG missing');
  const image=cancelImage(payload,slots[0]);
  return {id,row,text:payload.text,ref:payload.images[slots[0]],n:payload.nums[slots[0]],slot:slots[0],
   capture:returnedWindowCaptureSlots(payload)[0].capture,image:await expiryImage(image),registrations:registered.length};
 },
 async snapshot(){
  const db=await captureDatabase(),records=await draftTransaction(false,null,rid,db,true);
  return {draft:readDraft(),images:await Promise.all(imgs.map(expiryImage)),
   active:!!records[0]?.active,deliveries:Object.keys(records[0]?.deliveries||{}).length,
   journals:Array.from(records[1].keys()),receipts:draftCancelReceipts.slice(),outbox:outbox.filter(m=>!m.acked).length};
 }
};
async function expiryImage(p){
 const blob=p.blob;
 if(!(blob instanceof Blob))return {id:p.id,n:p.n,ref:p.ref||'',bytes:0};
 const bitmap=await createImageBitmap(blob),dimensions=[bitmap.width,bitmap.height];bitmap.close();
 return {id:p.id,n:p.n,ref:p.ref||'',name:p.name,bytes:blob.size,type:blob.type,dimensions,
  sha256:Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256',await blob.arrayBuffer())),b=>b.toString(16).padStart(2,'0')).join('')};
}
`;

(async()=>{
 const browser=await chromium.launch({headless:true});
 const context=await browser.newContext({locale:'en-US',viewport:{width:1440,height:900}});
 const legacyPages=new Set(),errors=[],posts=[],reads=[],ackImages=new Map(),leaks=[];
 let phase='seed',sourcePath=null,resolvePreview;
 const previewReady=new Promise(resolve=>resolvePreview=resolve);
 try {
  await context.addCookies([{name:'ws_dashboard_lang',value:'en',url:cfg.base}]);
  await context.exposeFunction('expiryStorageLeak',kind=>leaks.push(kind));
  await context.addInitScript(()=>{
   const put=IDBObjectStore.prototype.put;
   IDBObjectStore.prototype.put=function(value,key){
    if(this.transaction.db.name==='ws.dashboard.recovery'&&/expiry-private-|\[capture:window\]|Window capture v1/.test(JSON.stringify(value)))window.expiryStorageLeak('regular IDB');
    return put.call(this,value,key);
   };
   const set=Storage.prototype.setItem;
   Storage.prototype.setItem=function(key,value){
    if(this===localStorage&&/^ws\.dashboard\.draft/.test(key)&&/expiry-private-|\[capture:window\]|Window capture v1/.test(value))window.expiryStorageLeak('regular localStorage');
    return set.call(this,key,value);
   };
   window.expiryRetired=new Set();
   const del=IDBObjectStore.prototype.delete;
   IDBObjectStore.prototype.delete=function(key){
    if(this.transaction.db.name==='ws.dashboard.recovery.capture'&&Array.isArray(key)&&key[0]==='cancel')this.transaction.addEventListener('complete',()=>window.expiryRetired.add(JSON.stringify(key)));
    return del.call(this,key);
   };
  });
  context.on('page',page=>page.on('pageerror',error=>errors.push(error.message)));
  await context.route('**/*',async route=>{
   const req=route.request(),url=new URL(req.url());
   if(url.origin!==cfg.base)return route.abort();
   if(url.pathname.includes('/attachment/')){
    reads.push({phase,path:url.pathname});
    if(sourcePath===url.pathname&&phase!=='seed')return route.continue();
    const response=await route.fetch(),bytes=await response.body();
    assert.equal(response.status(),200,'fixture PNG response');assert.equal(bytes.length,70);assert.equal(digest(bytes),pngHash);
    const ack=ackImages.get(url.pathname);
    if(phase==='resend'){assert.ok(ack&&ack.ordinal===3,'resend preview belongs to exact ACK');resolvePreview(ack);}
    return route.fulfill({response});
   }
   if(req.method()==='POST'&&/\/(message|cancel)$/.test(url.pathname)){
    const response=await route.fetch();
    assert.equal(response.status(),200,'real inbox operation');
    if(url.pathname.endsWith('/message')){
     const body=req.postDataJSON(),ack=await response.json();
     posts.push({phase,body,ack});
     const entry=JSON.parse(fs.readFileSync(path.join(cfg.inbox,ack.id+'.json'),'utf8'));
     if(phase==='legacy'){
      assert.equal(body.text,'legacy unrelated text');assert.equal((body.images||[]).length,0);assert.equal((entry.images||[]).length,0);
     } else {
      assert.equal(body.images.length,1);assert.equal(body.images[0].n,9);
      const bytes=Buffer.from(body.images[0].data,'base64');assert.equal(bytes.length,70);assert.equal(digest(bytes),pngHash);
      assert.ok(body.text.includes(canonical(9)),'canonical payload exact');
      assert.equal(entry.images.length,1);assert.deepEqual(entry.imageNums,[9]);
      const stored=fs.readFileSync(entry.images[0]);assert.equal(stored.length,70);assert.equal(digest(stored),pngHash);
      const file=path.basename(entry.images[0]);assert.match(file,/^[0-9a-f]{16}-[1-9][0-9]?\.png$/);
      ackImages.set('/s/livesession/attachment/'+file,{id:ack.id,ordinal:posts.length,ref:file,n:9,bytes:70,sha256:pngHash});
     }
    }
    return route.fulfill({response});
   }
   if(!legacyPages.has(req.frame().page())&&url.pathname==='/s/'+cfg.main){
    const response=await route.fetch(),text=await response.text();
    const marker='  function inlineSend() {';assert.equal(text.split(marker).length,2);
    return route.fulfill({response,body:text.replace(marker,hook+'\n'+marker)});
   }
   return route.continue();
  });
  async function openNew(){
   const page=await context.newPage();
   await page.goto(cfg.base+'/s/livesession',{waitUntil:'domcontentloaded'});
   const el=await page.locator('iframe.sframe.on[src^="/s/livesession?"]').elementHandle(),frame=await el.contentFrame();
   await frame.waitForFunction(()=>window.cancelExpiryProbe?.ready()&&document.getElementById('ctext')?.wsc&&!document.getElementById('grid').inert);
   return {page,frame};
  }
  const first=await openNew();
  const initial=await first.frame.evaluate(async({text,png})=>{
   const response=await fetch('/s/livesession/message',{method:'POST',headers:{'Content-Type':'application/json'},cache:'no-store',body:JSON.stringify({text,images:[{name:'synthetic.png',n:9,data:png}]})});
   if(!response.ok)throw Error('expiry seed route');
   return response.json();
  },{text:canonical(9),png});
  const original=Array.from(ackImages.values()).find(image=>image.id===initial.id);assert.ok(original);
  await control('register',initial.id,original.ref);
  const durable=await first.frame.evaluate(id=>cancelExpiryProbe.cancelDurably(id),initial.id);
  assert.equal(durable.id,initial.id);assert.equal(durable.row,'livesession');assert.equal(durable.registrations,1);assert.equal(durable.slot,0);assert.equal(durable.n,9);assert.equal(durable.ref,original.ref);
  assert.equal(durable.text,canonical(9));assert.equal(durable.capture.note,'expiry-private-note');assert.deepEqual(durable.capture.context,contextValue);
  assert.equal(durable.image.bytes,70);assert.equal(durable.image.sha256,pngHash);assert.equal(durable.image.type,'image/png');assert.deepEqual(durable.image.dimensions,[1,1]);
  assert.equal((await first.frame.evaluate(()=>cancelExpiryProbe.snapshot())).journals.length,1,'materialized receipt retained');
  assert.equal((await regularStorage(first.frame)).leaked,false);
  sourcePath='/s/livesession/attachment/'+original.ref;
  const durableReads=reads.filter(read=>read.path===sourcePath).length;assert.equal(durableReads,2,'original read budget');
  trace({event:'durable-cancel',id:initial.id,ref:original.ref,n:9,bytes:70,sha256:pngHash,sourceReads:durableReads});
  await first.page.close();
  assert.equal(context.pages().length,0,'all new renderer frames fully closed');
  await control('age',initial.id,original.ref);
  phase='legacy';
  const legacyAck=await legacyWriter(context,cfg,legacyPages,trace);
  assert.equal(context.pages().length,0,'old writer fully closed before reopening new renderer');
  assert.equal(posts.length,2);assert.equal(posts[1].ack.id,legacyAck.id);
  await control('sweep',initial.id,original.ref,{ackID:legacyAck.id});
  phase='reopen';
  const reopened=await openNew();
  await reopened.frame.waitForFunction(()=>cancelExpiryProbe.images().length===1&&document.getElementById('ctext').wsc.snapshot().some(row=>row.kind==='capture'));
  assert.equal(await reopened.frame.evaluate(()=>cancelExpiryProbe.save()),true);
  await reopened.frame.waitForFunction(()=>window.expiryRetired.size>0);
  const recovered=await reopened.frame.evaluate(()=>cancelExpiryProbe.snapshot());
  assert.deepEqual(recovered.journals,[],'receipt retired after saved restore');
  assert.equal(recovered.images.length,1);assert.equal(recovered.images[0].n,9);assert.equal(recovered.images[0].ref,'');assert.equal(recovered.images[0].id,'ref:'+original.ref);
  assert.equal(recovered.images[0].sha256,pngHash);assert.equal(recovered.images[0].bytes,70);assert.deepEqual(recovered.images[0].dimensions,[1,1]);
  assert.equal(recovered.draft.capsules.length,1);assert.equal(recovered.draft.capsules[0].payload.capture.note,'expiry-private-note');
  assert.deepEqual(recovered.draft.capsules[0].payload.capture.context,contextValue);
  assert.equal(recovered.draft.text,'[capture:window]');
  assert.equal(reads.filter(read=>read.path===sourcePath).length,durableReads,'reopen never refetches swept original');
  assert.equal((await regularStorage(reopened.frame)).leaked,false);
  trace({event:'recovered-after-real-sweep',id:initial.id,ref:original.ref,n:9,bytes:70,sha256:recovered.images[0].sha256,sourceReads:durableReads,journals:0});
  phase='resend';
  const response=reopened.page.waitForResponse(r=>r.request().method()==='POST'&&r.url()===cfg.base+'/s/livesession/message');
  await reopened.frame.evaluate(()=>cancelExpiryProbe.send());
  const sent=await response;assert.equal(sent.status(),200);const ack=await sent.json();
  await reopened.frame.waitForFunction(id=>window.cancelExpiryAcked.has(id),ack.id);
  assert.equal(await reopened.frame.evaluate(()=>cancelExpiryProbe.save()),true);
  const preview=await previewReady;assert.equal(preview.id,ack.id);assert.notEqual(preview.ref,original.ref);
  const cleaned=await reopened.frame.evaluate(()=>cancelExpiryProbe.snapshot());
  assert.equal(cleaned.active,false);assert.equal(cleaned.deliveries,0);assert.deepEqual(cleaned.journals,[]);assert.deepEqual(cleaned.receipts,[]);assert.equal(cleaned.outbox,0);assert.equal(cleaned.images.length,0);
  assert.equal(posts.length,3,'exactly one protected resend');
  assert.equal(posts.filter(post=>post.phase==='resend').length,1);
  assert.equal((posts[2].body.refs||[]).length,0,'resend uploads bytes instead of swept refs');
  assert.equal(reads.filter(read=>read.path===sourcePath).length,2,'no original reads after durability through ACK');
  assert.equal((await regularStorage(reopened.frame)).leaked,false);assert.deepEqual(leaks,[]);assert.deepEqual(errors,[]);
  trace({passed:true,event:'resend-ACK-clean',originalID:initial.id,legacyAckID:legacyAck.id,resendAckID:ack.id,originalRef:original.ref,resendRef:preview.ref,originalReads:2,totalAttachmentReads:reads.length,messagePosts:posts.length,pngBytes:70,pngSHA256:pngHash,protectedActive:0,protectedDeliveries:0,cancelJournals:0,regularLeaks:0,oldWriterCurrentServer:true});
 } finally {await context.close();await browser.close();input.close();}
})().catch(error=>{console.error(error.stack||error);process.exitCode=1;input.close();});
