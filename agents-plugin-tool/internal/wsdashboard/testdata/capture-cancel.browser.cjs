'use strict';
// Isolated real inbox routes; every exported probe calls the shipped composer.
const assert = require('node:assert/strict');
const {createHash} = require('node:crypto');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const base = process.argv[2];
const png = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==';
const digest = data => createHash('sha256').update(data).digest('hex');
const pngHash = digest(Buffer.from(png, 'base64'));
const hook = `window.cancelProbe={ready:()=>draftLoaded,booted:()=>cancelRestoreBooted,row:()=>rid,pending:()=>pendingCancelRestores.size,unsaved:()=>draftUnsaved,settled:()=>!draftWrite,
 images:()=>imgs,files:()=>textFiles,outbox:()=>outbox,draft:readDraft,cancel:cancelEntry,interrupt:interruptTurn,send:sendMessageNow,
 flush:flushCancelRestores,save:saveDraft,pause(){cancelRestoreBooted=false;onSessionBoot(function fixturePause(){cancelRestoreBooted=false;});},swap:swapSession,
 async data(row){const db=await captureDatabase();const records=await draftTransaction(false,null,row,db,true);return {record:records[0],journals:Array.from(records[1])};},
 occupy(){for(let i=0;i<8;i++){const ref='0123456789abcdef-'+(i+1)+'.png';imgs.push({id:'ref:'+ref,n:i+1,name:ref,ref,url:attachSrc(ref)});insertMarkers([i+1]);}renderImgs();},
 clear(){ctext.value='';ctext.wsc.restore([]);imgs.forEach(release);imgs=[];textFiles=[];syncMarkers();renderImgs();}};`;
const contextValue = {v:1,source:'main',hits:[1],nodes:[{id:1,parent:null,segment:'div.synthetic',text:'cancel-private-context',children:[]}],partial:false,truncated:false};
const canonical = n => `Window capture v1 (1x1 at 0,0 css px) [Image #${n}]\nNote (JSON): "cancel-private-note"\nContext (JSON): ${JSON.stringify(contextValue)}\nEnd window capture v1`;
(async () => {
 const browser = await chromium.launch({headless:true});
 try {
  async function fixture(name, run) {
   if(process.env.CAPTURE_CANCEL_CASE && !name.includes(process.env.CAPTURE_CANCEL_CASE))return;
   const context = await browser.newContext({locale:'en-US',viewport:{width:1440,height:900}});
   const errors=[], posts=[], reads=[], pages=[];
   let deny=false, fault='', holdReturn=false, releaseReturn, enteredReturn;
   let returnEntered = new Promise(resolve=>enteredReturn=resolve);
   await context.addCookies([{name:'ws_dashboard_lang',value:'en',url:base}]);
   await context.addInitScript(()=>{
    window.cancelMutations=[];window.cancelLeaks=[];window.cancelStorageFault=false;
    const put=IDBObjectStore.prototype.put,del=IDBObjectStore.prototype.delete;
    IDBObjectStore.prototype.put=function(v,k){
     const db=this.transaction.db.name;
     if(db==='ws.dashboard.recovery.capture'){
      window.cancelMutations.push({store:this.name,op:'put'});
      if(window.cancelStorageFault && Array.isArray(k) && (v.payload?.windowCaptureImages||[]).some(p=>p.blob))throw new DOMException('Synthetic quota','QuotaExceededError');
     }
     const text=JSON.stringify(v);
     if(db==='ws.dashboard.recovery'&&(text.includes('cancel-private-')||text.includes('[capture:window]')))window.cancelLeaks.push('regular IDB');
     return put.call(this,v,k);
    };
    IDBObjectStore.prototype.delete=function(k){if(this.transaction.db.name==='ws.dashboard.recovery.capture')window.cancelMutations.push({store:this.name,op:'delete'});return del.call(this,k);};
    const set=Storage.prototype.setItem;
    Storage.prototype.setItem=function(k,v){if(this===localStorage && /ws.dashboard.draft/.test(k) && /cancel-private-|\[capture:window\]/.test(v))window.cancelLeaks.push('local');return set.call(this,k,v);};
   });
   await context.route('**/*',async route=>{
    const req=route.request(),url=req.url();
    if(!url.startsWith(base+'/'))return route.abort();
    if(/\/attachment\//.test(url)){
     reads.push(new URL(url).pathname.split('/').slice(0,4).join('/'));
     if(deny)return route.fulfill({status:404,body:'synthetic unavailable'});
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
     if(action==='message')posts.push(req.postDataJSON());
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
   async function journals(w,count){await w.frame.waitForFunction(async count=>(await cancelProbe.data('livesession')).journals.length===count,count);}
   async function send(w){
    const response=w.page.waitForResponse(r=>r.request().method()==='POST'&&r.url()===base+'/s/livesession/message');
    await w.frame.evaluate(()=>cancelProbe.send());const r=await response;assert.equal(r.status(),200);await saved(w);return r.json();
   }
   try{await run({open,api,seed,snapshot,saved,restored,journals,send,reads,posts,deny:v=>deny=v,fault:v=>fault=v,
    hold(){holdReturn=true;return returnEntered;},release(){holdReturn=false;releaseReturn?.();}});
    assert.deepEqual(errors,[],'renderer exceptions');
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
  for(const active of [false,true])await fixture('cancel-only true boot '+(active?'with draft':'empty draft'),async f=>{
   const w=await f.open();
   if(active){await w.frame.evaluate(()=>{document.getElementById('ctext').value='existing draft';});await f.saved(w);}
   const res=await f.seed(w);
   await w.frame.evaluate(id=>{cancelProbe.pause();cancelProbe.cancel(id,()=>{throw Error('cancel refusal')});},res.id);
   await w.frame.waitForFunction(async()=>{const d=await cancelProbe.data('livesession');return d.journals.length===1&&d.journals[0][1].windowCaptureImages?.[0]?.blob?.size>0;});
   const before=await f.snapshot(w);assert.equal(before.journals.length,1,'paused canonical journal retained');assert.equal(before.journals[0].copies[0].hash,pngHash);
   f.deny(true);await w.page.close();const a=await f.open();await f.restored(a);
   const restored=await f.snapshot(a);assert.equal(restored.images[0].hash,pngHash);assert.equal(restored.images[0].ref,'');
   assert.equal(restored.draft.capsules[0].payload.capture.note,'cancel-private-note');assert.deepEqual(restored.draft.capsules[0].payload.capture.context,contextValue);
   assert.ok(restored.text.endsWith(active?'existing draft':'[capture:window]'));
   await f.journals(a,0);const b=await f.open();await f.restored(b);assert.equal((await f.snapshot(b)).images.length,1);
   const count=f.reads.length;await f.send(a);assert.equal(f.posts.at(-1).images.length,1);assert.equal(digest(Buffer.from(f.posts.at(-1).images[0].data,'base64')),pngHash);
   assert.equal(f.posts.at(-1).text.includes(canonical(9)),true,'canonical image number preserved');
   await a.frame.waitForFunction(async()=>{const d=await cancelProbe.data('livesession');return !d.record?.active&&!Object.keys(d.record?.deliveries||{}).length&&!d.journals.length;});
   assert.equal(f.reads.length,count,'no read after durable copies');
  });
 } finally {await browser.close();}
})().catch(error=>{console.error(error.stack||error);process.exitCode=1;});
