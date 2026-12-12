'use strict';
const assert=require('node:assert/strict');
const fs=require('node:fs'),path=require('node:path');
const {createHash}=require('node:crypto');
const {chromium}=require(process.env.WS_PLAYWRIGHT_MODULE);
const {openLegacyFrame}=require('./capture-legacy.browser.cjs');
const cfg=JSON.parse(process.argv[2]);
assert.ok(['html','svg'].includes(cfg.kind));
const label='legacy '+cfg.kind+' card';
const digest=bytes=>createHash('sha256').update(bytes).digest('hex');
const trace=value=>console.log(JSON.stringify({case:label,...value}));

// Read after transaction completion, including private rollback metadata. A
// visible editor alone cannot establish that an old resave kept nested fields.
async function snapshot(frame) {
 return frame.evaluate(async()=>{
  async function image(blob) {
   if(!(blob instanceof Blob))return null;
   const bitmap=await createImageBitmap(blob),dimensions=[bitmap.width,bitmap.height];bitmap.close();
   return {bytes:blob.size,type:blob.type,dimensions,
    sha256:Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256',await blob.arrayBuffer())),b=>b.toString(16).padStart(2,'0')).join('')};
  }
  async function records(name) {
   if(!(await indexedDB.databases()).some(d=>d.name===name))return [];
   const db=await new Promise((resolve,reject)=>{const r=indexedDB.open(name);r.onsuccess=()=>resolve(r.result);r.onerror=()=>reject(r.error);});
   try {
    return await new Promise((resolve,reject)=>{
     const values=[],names=Array.from(db.objectStoreNames);
     const tx=db.transaction(names,'readonly');
     names.forEach(name=>{const r=tx.objectStore(name).getAll();r.onsuccess=()=>values.push({store:name,rows:r.result});});
     tx.oncomplete=()=>resolve(values);tx.onabort=tx.onerror=()=>reject(tx.error);
    });
   }finally{db.close();}
  }
  const regular=await records('ws.dashboard.recovery');
  const protectedRows=await records('ws.dashboard.recovery.capture');
  const row=regular.find(s=>s.store==='drafts')?.rows.find(r=>r.active||r.deliveries)||null;
  const active=row?.active;
  const storedImages=await Promise.all((active?.images||[]).map(async p=>({n:p.n,name:p.name,ref:p.ref||'',image:await image(p.blob)})));
  const field=document.getElementById('ctext');
  const uiImages=await Promise.all(Array.from(document.querySelectorAll('#cimgs .ichip')).map(async chip=>({
   n:Number(chip.querySelector('.inum').textContent.slice(1)),image:await image(await (await fetch(chip.querySelector('img').src)).blob())
  })));
  let regularBlobs=0,regularCaptures=0;
  function count(value){
   if(value instanceof Blob){regularBlobs++;return;}
   if(!value||typeof value!=='object')return;
   if(value.capture?.card)regularCaptures++;
   Object.values(value).forEach(count);
  }count(regular);
  return {text:field.value,rows:field.wsc.snapshot(),uiImages,
   local:JSON.parse(localStorage.getItem('ws.dashboard.draft.livesession')||'null'),
   draft:active?.draft||null,storedImages,deliveries:Object.keys(row?.deliveries||{}),
   rollback:Object.values(row?.deliveries||{}).map(m=>m.back?.inline),regularBlobs,regularCaptures,
   protectedCount:protectedRows.reduce((n,s)=>n+s.rows.length,0),
   regularCount:regular.reduce((n,s)=>n+s.rows.length,0)};
 });
}
const captures=state=>state.rows.filter(r=>r.kind==='capture').map(r=>r.payload.capture);
function legacyBlock(c) {
 const r=c.rect;
 return 'Preview capture: '+c.path+' (frame, '+r.width+'x'+r.height+' at '+r.x+','+r.y+' css px) '+
  (c.image===null?'[raster omitted: image removed]':'[Image #'+c.image+']')+
  '\nDOM: '+c.lineage.chain.concat(c.lineage.target).join(' > ')+(c.lineage.text?' "'+c.lineage.text+'"':'')+'\nNote: '+c.note;
}
function deliveryText(state) {
 let text='',at=0;
 for(const row of state.rows){assert.equal(row.kind,'capture');text+=state.text.slice(at,row.start)+'\n\n'+legacyBlock(row.payload.capture)+'\n\n';at=row.end;}
 return (text+state.text.slice(at)).replace(/^(?:[ \t]*\r?\n)+|\s+$/g,'');
}
function checkState(state,expected,images) {
 assert.deepEqual(captures(state),expected,'complete visible capture payloads');
 for(const draft of [state.draft,state.local]) {
  assert.ok(draft,'committed regular draft and legacy mirror');
  assert.equal(draft.text,state.text,'persisted canonical anchors and prose');
  assert.deepEqual(draft.capsules,state.rows,'all payload fields and ordered capsule identities persist');
  assert.deepEqual(draft.refs,[],'no orphan server references');
  assert.deepEqual(draft.lost,images.map(p=>p.n),'only live local image numbers remain in the draft');
 }
 assert.deepEqual(state.uiImages,images,'visible PNGs by actual numeric slot');
 assert.deepEqual(state.storedImages.map(p=>({n:p.n,image:p.image})),images,'durable PNGs by actual numeric slot');
 assert.ok(state.storedImages.every(p=>!p.ref),'ordinary raster drafts retain actual PNG Blobs');
 assert.equal(state.protectedCount,0,'card drafts contain no protected Desktop data');
 assert.deepEqual(state.deliveries,[],'no unrelated pending deliveries');
 assert.ok(expected.every(c=>c.card==='frame'&&c.context.source==='frame'),'only regular preview cards');
}

(async()=>{
 const browser=await chromium.launch({headless:true});
 const context=await browser.newContext({locale:'en-US',viewport:{width:1440,height:900}});
 const legacyPages=new Set(),errors=[],posts=[],imageReads=[];
 const entryImages=new Map();
 let phase='seed',expectedText,expectedImage,expectedRollback,sendFrame;
 try {
  await context.addCookies([{name:'ws_dashboard_lang',value:'en',url:cfg.base}]);
  context.on('page',page=>page.on('pageerror',e=>errors.push(e.message)));
  await context.route('**/*',async route=>{
   const request=route.request(),url=new URL(request.url());
   if(url.origin!==cfg.base)return route.abort();
   if(url.pathname==='/__legacy_card_document') {
    const content=cfg.kind==='html'?
     '<main id="scene" style="position:absolute;left:16px;top:16px;width:240px;height:120px;background:#eef"><button id="centre" style="position:absolute;left:80px;top:40px;width:80px;height:40px">Review</button><p id="sibling" style="margin:0;position:absolute;left:4px;top:4px">Card detail</p></main>':
     '<svg xmlns="http://www.w3.org/2000/svg" width="320" height="180"><g id="scene"><rect x="16" y="16" width="240" height="120" fill="#eef"/><g id="centre"><rect x="96" y="56" width="80" height="40" fill="#aca"/><text x="101" y="80">Review</text></g><text id="sibling" x="20" y="36">Card detail</text></g></svg>';
    return route.fulfill({status:200,contentType:cfg.kind==='svg'?'image/svg+xml':'text/html',body:cfg.kind==='svg'?content:'<!doctype html><html><head><style>body{margin:0;font:16px sans-serif}</style></head><body>'+content+'</body></html>'});
   }
   if(url.pathname.endsWith('/message')&&request.method()==='POST') {
    assert.equal(phase,'send','only the historical writer sends');
    assert.equal(posts.length,0,'one actual legacy send');
    const body=request.postDataJSON();
    assert.equal(body.text,expectedText,'complete exact legacy delivery text');
    assert.equal(body.text.includes('Context (JSON):'),false,'only approved derived-context delivery loss');
    assert.equal(JSON.stringify(body).includes('"context":'),false,'private rollback context is not delivered metadata');
    const pending=await snapshot(sendFrame);
    assert.deepEqual(pending.rollback,[expectedRollback],'complete private inline rollback commits before the legacy POST');
    assert.equal(pending.protectedCount,0);
    trace({event:'legacy-rollback-committed',entries:pending.deliveries.length,contextPreserved:true,deliveryContext:false});
    assert.equal((body.refs||[]).length,0);
    assert.equal(body.images.length,1);assert.equal(body.images[0].n,2,'numeric image slot survives removal of #1');
    const bytes=Buffer.from(body.images[0].data,'base64');
    assert.equal(bytes.length,expectedImage.bytes);assert.equal(digest(bytes),expectedImage.sha256);
    const response=await route.fetch();assert.equal(response.status(),200);
    const ack=await response.json();assert.ok(ack.id);
    const entry=JSON.parse(fs.readFileSync(path.join(cfg.inbox,ack.id+'.json'),'utf8'));
    assert.deepEqual(entry.parts,[expectedText],'actual stored delivery text');
    assert.equal(entry.images.length,1);
    const stored=fs.readFileSync(entry.images[0]);assert.equal(stored.length,expectedImage.bytes);assert.equal(digest(stored),expectedImage.sha256);
    const ref=path.basename(entry.images[0]);assert.match(ref,/^[0-9a-f]{16}-[1-9][0-9]?\.png$/);
    entryImages.set('/s/livesession/attachment/'+ref,{id:ack.id,ref,n:2,bytes:stored.length,sha256:digest(stored)});
    posts.push({id:ack.id});
    trace({event:'legacy-stored-ACK',id:ack.id,ref,n:2,bytes:stored.length,sha256:digest(stored),deliveryText:body.text,privateRollbackContextDelivered:false});
    return route.fulfill({response});
   }
   if(url.pathname.includes('/attachment/')) {
    const identity=entryImages.get(url.pathname);assert.ok(identity,'preview filename belongs to exact acknowledged entry');
    const response=await route.fetch(),bytes=await response.body();assert.equal(response.status(),200);
    assert.equal(digest(bytes),expectedImage.sha256);assert.equal(bytes.length,expectedImage.bytes);
    imageReads.push(identity);
    return route.fulfill({response});
   }
   return route.continue();
  });
  async function openNew() {
   const page=await context.newPage();
   await page.goto(cfg.base+'/s/livesession',{waitUntil:'domcontentloaded'});
   const frame=await (await page.locator('iframe.sframe.on[src^="/s/livesession?"]').elementHandle()).contentFrame();
   try{await frame.waitForFunction(()=>document.getElementById('ctext')?.wsc&&!document.getElementById('grid').inert&&typeof window.wsPersistDraftForWindowClose==='function');}
   catch(error){trace({event:'new-renderer-not-ready',pageErrors:errors});throw error;}
   assert.equal(await frame.evaluate(()=>!!window.WsCaptureSerialization?.boundedCaptureContext),true,'normal classic asset assembly supplies codec before ordinary Apply');
   assert.equal(await frame.evaluate(()=>window.wsPersistDraftForWindowClose()),true,'actual new renderer recovery and save completed');
   return {page,frame,close:()=>page.close()};
  }
  const first=await openNew();
  const moduleURL=await first.frame.evaluate(()=>document.querySelector('[data-preview-region-module]').getAttribute('data-preview-region-module'));
  // Actual HTML/SVG layout and pixels; collect using the shipping frame-context
  // functions, then hand the real PNG and payload to the existing composer API.
  const documentPage=await context.newPage();await documentPage.setViewportSize({width:320,height:180});
  await documentPage.goto(cfg.base+'/__legacy_card_document');
  const rect={x:16,y:16,width:240,height:120};
  const collected=await documentPage.evaluate(async({moduleURL,rect})=>{
   const mod=await import(moduleURL);
   const frozen=await mod.collectFrozenDOM(document,{deadline:performance.now()+mod.COLLECT_DEADLINE_MS,maxNodes:mod.CONTEXT_MAX_NODES});
   if(!frozen)throw Error('real frame context collection failed');
   const context=mod.regionContext(frozen,rect,'frame');
   if(!mod.validFrameContext(context))throw Error('real frame context rejected');
   const table=new Map(context.nodes.map(n=>[n.id,n])),target=table.get(context.hits[0]),ancestors=[];
   for(let n=target?.parent==null?null:table.get(target.parent);n;n=n.parent==null?null:table.get(n.parent))ancestors.unshift(n.segment);
   return {context,lineage:{chain:ancestors,target:target?.segment,text:target?.text||''}};
  },{moduleURL,rect});
  assert.ok(collected.context.hits.length>=2,'multi-element frame context');
  assert.equal(collected.context.partial,false);assert.equal(collected.context.truncated,false);
  assert.ok(collected.lineage.target);
  const png=await documentPage.screenshot({type:'png',clip:rect});await documentPage.close();
  expectedImage={bytes:png.length,type:'image/png',dimensions:[240,120],sha256:digest(png)};
  const spec={path:'/fixture/review.'+cfg.kind,card:'frame',rect,raster:'ok',lineage:collected.lineage,lineageState:'ok',context:collected.context};
  const added=await first.frame.evaluate(({spec,png})=>{
   const field=document.getElementById('ctext');field.value='card review ';field.setSelectionRange(field.value.length,field.value.length);
   return ['remove initial','keep initial'].map(note=>{
    const blob=new Blob([Uint8Array.from(atob(png),c=>c.charCodeAt(0))],{type:'image/png'});
    return window.WsComposer.addPreviewRegionCapture({...spec,image:blob,note});
   });
  },{spec,png:png.toString('base64')});
  assert.ok(added.every(r=>r.ok),'ordinary frame Apply succeeds');assert.notEqual(added[0].key,added[1].key);
  assert.equal(await first.frame.evaluate(()=>window.wsPersistDraftForWindowClose()),true);
  const expected=[{...spec,image:1,note:'remove initial'},{...spec,image:2,note:'keep initial'}];
  const original=await snapshot(first.frame);checkState(original,expected,[{n:1,image:expectedImage},{n:2,image:expectedImage}]);
  trace({event:'new-regular-durable',codec:true,ordered:expected.map(c=>({path:c.path,n:c.image,note:c.note})),context:collected.context,lineage:collected.lineage,image:expectedImage});
  await first.close();assert.equal(context.pages().length,0,'no new writers during historical stage');
  phase='edit';
  const old=await openLegacyFrame(context,cfg,legacyPages,trace);
  assert.equal(await old.frame.evaluate(()=>!!window.WsCaptureSerialization),false,'unmodified old classic renderer has no new codec');
  assert.equal(await old.frame.evaluate(()=>window.wsPersistDraftForWindowClose()),true);
  const oldLoaded=await snapshot(old.frame);
  checkState(oldLoaded,expected,[{n:1,image:expectedImage},{n:2,image:expectedImage}]);
  assert.deepEqual(oldLoaded.rows,original.rows,'old reader preserves original ordered capsule identities and complete payloads');
  trace({event:'legacy-served-executed',revision:'3de23e63b4',scripts:old.scripts});
  for(const [index,note] of ['remove edited','keep edited'].entries()) {
   await old.frame.locator('.wsc-capture-label').nth(index).click();
   await old.frame.locator('.bpc-pop[data-kind="capture-note"]').waitFor({state:'visible'});
   await old.frame.locator('.bpc-input').fill(note);await old.frame.locator('.bpc-input').press('Control+Enter');
   expected[index].note=note;
  }
  await old.frame.locator('#cimgs .unimg').nth(0).click();expected[0].image=null;expected[0].raster='image-removed';
  const editor=old.frame.locator('#ctext').evaluateHandle(el=>el.wsc.editor);
  const editorElement=await editor;
  await editorElement.evaluate(el=>{el.focus();const range=document.createRange();range.selectNodeContents(el);range.collapse(false);const sel=getSelection();sel.removeAllRanges();sel.addRange(range);});
  await old.page.keyboard.insertText(' unrelated legacy edit');await editorElement.dispose();
  assert.equal(await old.frame.evaluate(()=>window.wsPersistDraftForWindowClose()),true,'actual old resave commits');
  const edited=await snapshot(old.frame);assert.ok(edited.text.endsWith(' unrelated legacy edit'));
  checkState(edited,expected,[{n:2,image:expectedImage}]);
  assert.deepEqual(edited.rows.map(r=>r.key),original.rows.map(r=>r.key),'old note and image edits keep each capsule identity');
  trace({event:'legacy-edited-durable',ordered:expected.map(c=>({path:c.path,n:c.image,note:c.note,raster:c.raster})),privateRollbackContextPreserved:true,storedImages:edited.storedImages.map(p=>({n:p.n,...p.image}))});
  await old.close();assert.equal(context.pages().length,0);
  phase='reopen';const reopened=await openNew();
  const recovered=await snapshot(reopened.frame);checkState(recovered,expected,[{n:2,image:expectedImage}]);
  assert.equal(recovered.text,edited.text);assert.deepEqual(recovered.rows,edited.rows,'capsule identities and all metadata after new reopen');
  trace({event:'new-reopen-complete',contextPreserved:true,imageRemoved:captures(recovered)[0].image===null,orphanImages:0});
  await reopened.close();assert.equal(context.pages().length,0);
  phase='send';const sender=await openLegacyFrame(context,cfg,legacyPages,trace);
  assert.equal(await sender.frame.evaluate(()=>window.wsPersistDraftForWindowClose()),true);
  const beforeSend=await snapshot(sender.frame);checkState(beforeSend,expected,[{n:2,image:expectedImage}]);
  sendFrame=sender.frame;expectedRollback={text:beforeSend.text,capsules:beforeSend.rows,selections:[]};
  expectedText=deliveryText(beforeSend);
  assert.ok(expectedText.includes('Note: keep edited'));assert.ok(expectedText.includes('Note: remove edited'));
  assert.ok(expectedText.includes('[Image #2]'));assert.ok(!expectedText.includes('[Image #1]'));
  const ready=await sender.frame.locator('#csend').evaluate(button=>{
   const r=button.getBoundingClientRect(),hit=document.elementFromPoint(r.x+r.width/2,r.y+r.height/2);
   return {disabled:button.disabled,inert:!!button.closest('[inert]'),hit:!!hit&&(hit===button||button.contains(hit))};
  });assert.deepEqual(ready,{disabled:false,inert:false,hit:true});trace({event:'legacy-send-ready',...ready});
  const response=sender.page.waitForResponse(r=>r.request().method()==='POST'&&r.url()===cfg.base+'/s/livesession/message')
   .then(value=>({value}),error=>({error}));
  const click=sender.frame.locator('#csend').click().then(()=>({clicked:true}),error=>({error}));
  const [clicked,responded]=await Promise.all([click,response]);if(clicked.error)throw clicked.error;if(responded.error)throw responded.error;
  assert.equal(responded.value.status(),200);const ack=await responded.value.json();assert.equal(ack.id,posts[0].id);
  await sender.frame.waitForFunction(id=>!!document.querySelector('[data-entry="'+id+'"] .thumbs img'),ack.id);
  // The historical renderer echoes its own acknowledged message from the local
  // Blob it just sent, so no HTTP attachment read happens here. Check the
  // linked thumbnail bytes of the bubble that carries this ACK id instead; the
  // stored inbox PNG was already matched byte for byte when the ACK arrived.
  const echoed=await sender.frame.evaluate(async id=>{
   const bubble=document.querySelector('[data-entry="'+id+'"]'),thumbs=Array.from(bubble.querySelectorAll('.thumbs .thumb'));
   return Promise.all(thumbs.map(async thumb=>{
    const blob=await (await fetch(thumb.querySelector('img').src)).blob();
    return {n:thumb.querySelector('.tnum')?.textContent||'',type:blob.type,bytes:blob.size,
     sha256:Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256',await blob.arrayBuffer())),b=>b.toString(16).padStart(2,'0')).join('')};
   }));
  },ack.id);
  assert.deepEqual(echoed,[{n:'#2',type:'image/png',bytes:expectedImage.bytes,sha256:expectedImage.sha256}],'acknowledged bubble links exactly the retained PNG as #2');
  trace({event:'legacy-ACK-bubble',id:ack.id,thumbs:echoed});
  assert.equal(await sender.frame.evaluate(()=>window.wsPersistDraftForWindowClose()),true,'acknowledged cleanup settled');
  await sender.close();assert.equal(context.pages().length,0);
  phase='cleanup';const clean=await openNew();const final=await snapshot(clean.frame);
  assert.equal(final.text,'');assert.deepEqual(final.rows,[]);assert.deepEqual(final.uiImages,[]);assert.deepEqual(final.storedImages,[]);
  assert.equal(final.local,null);assert.equal(final.draft,null);assert.equal(final.regularBlobs,0);assert.equal(final.regularCaptures,0);
  assert.equal(final.protectedCount,0);assert.deepEqual(final.deliveries,[]);assert.deepEqual(final.rollback,[]);
  assert.equal(posts.length,1);assert.ok(imageReads.every(r=>r.id===ack.id));assert.deepEqual(errors,[]);
  await clean.close();
  trace({event:'completed',passed:true,messagePosts:posts.length,ackID:ack.id,orderedBefore:[1,2],orderedAfter:[null,2],pngBytes:expectedImage.bytes,pngSHA256:expectedImage.sha256,contextRoundTrip:true,onlyDeliveryLoss:'derived multi-element context',regularRecords:final.regularCount,protectedRecords:final.protectedCount});
 }finally{await context.close();await browser.close();}
})().catch(error=>{console.error(error.stack||error);process.exitCode=1;});
