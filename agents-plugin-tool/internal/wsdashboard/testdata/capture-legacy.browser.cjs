'use strict';
// Executes the two pinned 3de23e63b4 scripts unchanged in a neutral holder's
// only iframe. This is an old renderer on the current Go server, not an old binary.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {createHash} = require('node:crypto');
const digest = bytes => createHash('sha256').update(bytes).digest('hex');

async function regularStorage(frame) {
 return frame.evaluate(async () => {
  const values = [];
  for (let i=0;i<localStorage.length;i++) {
   const key=localStorage.key(i);
   if (/^ws\.dashboard\.draft/.test(key)) values.push([key,localStorage.getItem(key)]);
  }
  const databases=await indexedDB.databases();
  const found=databases.find(db=>db.name==='ws.dashboard.recovery');
  if(found) {
   const db=await new Promise((resolve,reject)=>{
    const req=indexedDB.open(found.name);
    req.onsuccess=()=>resolve(req.result);req.onerror=()=>reject(req.error);
   });
   try {
    if(db.objectStoreNames.length) await new Promise((resolve,reject)=>{
     const tx=db.transaction(Array.from(db.objectStoreNames),'readonly');
     for(const name of db.objectStoreNames) {
      const store=tx.objectStore(name),req=store.getAll();
      req.onsuccess=()=>values.push([name,req.result]);
     }
     tx.oncomplete=resolve;tx.onerror=()=>reject(tx.error);tx.onabort=()=>reject(tx.error);
    });
   } finally {db.close();}
  }
  let blobs=0;
  function countBlobs(value) {
   if(value instanceof Blob)blobs++;
   else if(value&&typeof value==='object')Object.values(value).forEach(countBlobs);
  }
  countBlobs(values);
  return {leaked:blobs>0||/expiry-private-|\[capture:window\]|Window capture v1|iVBORw0KGgoAAAANSUhEUgAAAAEAAAAB/.test(JSON.stringify(values)),records:values.length,blobs};
 });
}

async function openLegacyFrame(context,cfg,legacyPages,trace) {
 const page=await context.newPage();legacyPages.add(page);
 // Passive observers precede navigation and UI actions. Never log query values.
 function requestIdentity(request) {
  const url=new URL(request.url());
  return {method:request.method(),path:url.pathname,type:request.resourceType()};
 }
 page.on('request',request=>{
  if(request.method()==='POST')trace({event:'legacy-request',...requestIdentity(request)});
 });
 page.on('response',response=>{
  if(response.request().method()==='POST')trace({event:'legacy-response',...requestIdentity(response.request()),status:response.status()});
 });
 page.on('requestfailed',request=>trace({event:'legacy-request-failed',...requestIdentity(request),failure:request.failure()?.errorText||'unknown'}));
 page.on('pageerror',error=>trace({event:'legacy-page-error',message:error.message}));
 const scripts=new Map([
  [cfg.oldMain,{sha:cfg.oldMainSHA,bytes:fs.readFileSync(path.join(cfg.bundle,cfg.oldMain))}],
  [cfg.oldFrame,{sha:cfg.oldFrameSHA,bytes:fs.readFileSync(path.join(cfg.bundle,cfg.oldFrame))}]
 ]);
 const served=new Set(),executed=new Map();
 let resolveExecuted,rejectExecuted;
 const execution=new Promise((resolve,reject)=>{resolveExecuted=resolve;rejectExecuted=reject;});
 // Attach before navigation; source comes from the actual parsed script IDs.
 const cdp=await context.newCDPSession(page);
 await cdp.send('Debugger.enable');
 cdp.on('Debugger.scriptParsed',event=>{
  const filename=event.url.startsWith(cfg.base+'/s/')?event.url.slice((cfg.base+'/s/').length):'';
  if(!scripts.has(filename))return;
  cdp.send('Debugger.getScriptSource',{scriptId:event.scriptId}).then(({scriptSource})=>{
   assert.equal(digest(Buffer.from(scriptSource)),scripts.get(filename).sha,'executed historical script pin');
   executed.set(filename,scripts.get(filename).sha);
   if(executed.size===2)resolveExecuted();
  }).catch(rejectExecuted);
 });
 await page.route('**/*',async route=>{
  const req=route.request(),url=new URL(req.url());
  if(url.origin!==cfg.base)return route.abort();
  const filename=url.pathname.slice('/s/'.length);
  if(scripts.has(filename)) {
   const asset=scripts.get(filename);
   assert.equal(digest(asset.bytes),asset.sha,'served historical script pin');
   served.add(filename);
   return route.fulfill({status:200,contentType:'application/javascript',body:asset.bytes});
  }
  if(url.pathname==='/__camera_legacy_holder') {
   return route.fulfill({status:200,contentType:'text/html',body:'<!doctype html><title>isolated legacy writer</title>'});
  }
  if(req.isNavigationRequest()&&url.pathname==='/s/livesession') {
   assert.equal(url.searchParams.get('frame'),'1','legacy writer must be a session iframe');
   const response=await route.fetch(),html=await response.text();
   const main='/s/'+cfg.main,frame='/s/'+cfg.frame;
   assert.equal(html.split('src="'+main+'"').length,2);
   assert.equal(html.split('src="'+frame+'"').length,2);
   return route.fulfill({response,body:html.replace('src="'+main+'"','src="/s/'+cfg.oldMain+'"').replace('src="'+frame+'"','src="/s/'+cfg.oldFrame+'"')});
  }
  // Other UI dependencies are provided by the isolated current Go fixture.
  return route.fallback();
 });
 await page.goto(cfg.base+'/__camera_legacy_holder',{waitUntil:'domcontentloaded'});
 await page.evaluate(()=>{const el=document.createElement('iframe');el.style.cssText='position:fixed;inset:0;width:100vw;height:100vh;border:0';el.src='/s/livesession?frame=1';document.body.appendChild(el);});
 const iframe=await page.locator('iframe').elementHandle(),frame=await iframe.contentFrame();
 await frame.waitForFunction(()=>document.getElementById('ctext')?.wsc&&!document.getElementById('grid').inert&&typeof window.wsPersistDraftForWindowClose==='function');
 await execution;
 assert.deepEqual([...served].sort(),[cfg.oldMain,cfg.oldFrame].sort());
 assert.equal(page.frames().length,2,'neutral holder and exactly one old renderer');
 assert.equal(await page.evaluate(()=>!!window.WsComposer),false,'neutral holder has no composer');
 assert.equal(await frame.evaluate(()=>!!window.cancelExpiryProbe),false,'old source has no new fixture hook');
 const scriptsProof=[...executed].map(([file,sha256])=>({file,sha256}));
 return {page,frame,scripts:scriptsProof,async close(){
  await page.close();legacyPages.delete(page);
  await cdp.detach().catch(()=>{});
 }};
}

async function legacyWriter(context,cfg,legacyPages,trace) {
 const legacy=await openLegacyFrame(context,cfg,legacyPages,trace);
 const {page,frame}=legacy;
 assert.equal(await frame.locator('#ctext').inputValue(),'','legacy editor cannot see protected cancellation');
 const storage=await regularStorage(frame);assert.equal(storage.leaked,false,'legacy ordinary stores cannot see protected contents');
 trace({event:'legacy-served-executed',revision:'3de23e63b4',scripts:legacy.scripts,regularRecords:storage.records,protectedVisible:false});
 trace({event:'legacy-field-action-start'});
 try {
  await frame.locator('#ctext').evaluate(el=>{el.value='legacy unrelated text';el.dispatchEvent(new Event('input',{bubbles:true}));});
 } catch(error) {
  trace({event:'legacy-field-action-failed',message:error.message});
  throw error;
 }
 const readiness=await frame.evaluate(()=>{
  const field=document.getElementById('ctext'),editor=field.wsc.editor,button=document.getElementById('csend');
  const rect=el=>{const r=el.getBoundingClientRect();return {x:r.x,y:r.y,width:r.width,height:r.height};};
  const box=button.getBoundingClientRect(),hit=document.elementFromPoint(box.x+box.width/2,box.y+box.height/2);
  return {field:field.value,visible:editor.textContent,viewport:{width:innerWidth,height:innerHeight},
   editorRect:rect(editor),buttonRect:rect(button),disabled:button.disabled,inert:!!button.closest('[inert]'),
   hit:hit?{tag:hit.tagName,id:hit.id}:null,buttonReceivesHit:!!hit&&(hit===button||button.contains(hit))};
 });
 assert.equal(readiness.field,'legacy unrelated text','old supported setter value');
 assert.equal(readiness.visible,'legacy unrelated text','actual editor visible value');
 assert.deepEqual(readiness.viewport,page.viewportSize(),'neutral iframe fills intended viewport');
 assert.equal(readiness.disabled,false,'real send button enabled');
 assert.equal(readiness.inert,false,'real send button not inert');
 assert.equal(readiness.buttonReceivesHit,true,'real send control pointer reachable');
 const {field,visible,...measurements}=readiness;
 trace({event:'legacy-pre-click',fieldBytes:Buffer.byteLength(field),editorBytes:Buffer.byteLength(visible),
  buttonVisible:await frame.locator('#csend').isVisible(),...measurements});
 // Both rejections are owned immediately. A response timeout must never hide
 // the real locator action's completion or its Playwright actionability log.
 const response=page.waitForResponse(r=>r.request().method()==='POST'&&r.url()===cfg.base+'/s/livesession/message')
  .then(value=>({ok:true,value}),error=>{trace({event:'legacy-response-wait-failed',message:error.message});return {ok:false,error};});
 const click=frame.locator('#csend').click()
  .then(()=>{trace({event:'legacy-click-completed'});return {ok:true};},
   error=>{trace({event:'legacy-click-failed',message:error.message});return {ok:false,error};});
 const [clicked,responded]=await Promise.all([click,response]);
 if(!clicked.ok)throw clicked.error;
 if(!responded.ok)throw responded.error;
 const sent=responded.value;assert.equal(sent.status(),200);
 const ack=await sent.json();
 trace({event:'legacy-send-ACK',method:sent.request().method(),path:new URL(sent.url()).pathname,status:sent.status(),id:ack.id});
 await frame.waitForFunction(id=>!!document.querySelector('[data-cancel="'+id+'"],[data-entry="'+id+'"]'),ack.id);
 assert.equal(await frame.evaluate(()=>window.wsPersistDraftForWindowClose()),true,'settled legacy save');
 assert.equal((await regularStorage(frame)).leaked,false);
 await legacy.close();
 return ack;
}
module.exports={legacyWriter,regularStorage,openLegacyFrame};
