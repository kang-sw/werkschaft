const assert = require('node:assert/strict');
const {createHash} = require('node:crypto');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const base=process.argv[2], hash=b64=>createHash('sha256').update(Buffer.from(b64,'base64')).digest('hex');
const hook='window.captureParallel={ready:()=>draftLoaded,row:()=>draftTransaction(false,null,rid,draftCaptureDB),images:()=>imgs,files:()=>textFiles,addFiles,outbox:()=>outbox,send:sendMessageNow,readDraft,addRefs(count){for(let i=0;i<count;i++){const n=nextNum(),ref="0123456789abcdef-"+(i+1)+".png";imgs.push({id:"ref:"+ref,n,ref,name:ref,url:attachSrc(ref)});insertMarkers([n]);}renderImgs();}};';
(async()=>{
 const browser=await chromium.launch({headless:true}), measures=[];
 try {
  async function fixture(name,run) {
   const context=await browser.newContext({viewport:{width:1440,height:900},locale:'en-US'});
   const errors=[],sent=[],leaks=[];
   let resolveSent;
   const sentReady=new Promise(resolve=>{resolveSent=resolve;});
   await context.addCookies([{name:'ws_dashboard_lang',value:'en',url:base}]);
   await context.exposeBinding('captureWrite',(_source,{where,marked})=>{
     if(marked && (where==='ws.dashboard.recovery' || where==='local'))leaks.push(where);
   });
   await context.addInitScript(()=>{
     function report(where,value) {
       const text=typeof value==='string'?value:JSON.stringify(value,(_k,v)=>v instanceof Blob?'blob:'+v.type:v);
       void window.captureWrite({where,marked:!!text && (text.includes('[capture:window]') || text.includes('parallel-private-') || text.includes('blob:image/png'))});
     }
     const put=IDBObjectStore.prototype.put;
     IDBObjectStore.prototype.put=function(v,...args){report(this.transaction.db.name,v);return put.call(this,v,...args)};
     const set=Storage.prototype.setItem;
     Storage.prototype.setItem=function(k,v){if(this===localStorage&&k.startsWith('ws.dashboard.draft.'))report('local',v);return set.call(this,k,v)};
   });
   await context.route('**/*',async route=>{
     const url=route.request().url();
     if(!url.startsWith(base+'/'))return route.abort();
     if(/\/s\/[^/]+\/message(?:\?|$)/.test(url)){
       sent.push(route.request().postDataJSON());resolveSent();
       return route.fulfill({status:503,body:'fixture pauses actual delivery'});
     }
     if(/\/s\/[^/?]+\.js(?:\?.*)?$/.test(url)){
       const response=await route.fetch();
       const body=(await response.text()).replace('  function inlineSend() {',hook+'\n  function inlineSend() {');
       return route.fulfill({response,body});
     }
     return route.continue();
   });
   const pages=[];
   async function open(page) {
     page ||= await context.newPage();
     if(!pages.includes(page)){pages.push(page);page.on('pageerror',e=>errors.push(e.message));}
     await page.goto(base+'/s/livesession',{waitUntil:'domcontentloaded'});
     const handle=await page.locator('iframe.sframe.on[src^="/s/livesession?"]').elementHandle();
     const frame=await handle.contentFrame();
     await frame.waitForFunction(()=>window.captureParallel?.ready() && document.getElementById('ctext')?.wsc && !document.getElementById('grid').inert);
     return {page,frame};
   }
   const save=async w=>assert.equal(await w.frame.evaluate(()=>wsSaveSessionDraft()),true,name+' saved');
   const input=async(w,text)=>w.frame.evaluate(text=>{
     const c=document.getElementById('ctext');c.value=text;c.setSelectionRange(text.length,text.length);c.dispatchEvent(new Event('input',{bubbles:true}));
   },text);
   const snapshot=async w=>w.frame.evaluate(async()=>{
     const c=document.getElementById('ctext'), images=[];
     for(const p of captureParallel.images()){
       const blob=p.blob || await (await fetch(p.url)).blob();
       images.push({id:p.id,n:p.n,b64:btoa(String.fromCharCode(...new Uint8Array(await blob.arrayBuffer())))});
     }
     return {text:c.value,rows:c.wsc.snapshot(),images,held:await captureParallel.row()};
   });
   const apply=async(w,label,color='#176dff')=>{
     const res=await w.frame.evaluate(async({label,color})=>{
       const canvas=document.createElement('canvas');canvas.width=3;canvas.height=2;
       const ctx=canvas.getContext('2d');ctx.fillStyle=color;ctx.fillRect(0,0,3,2);
       const blob=await new Promise(r=>canvas.toBlob(r,'image/png'));
       const c=document.getElementById('ctext');c.focus();c.setSelectionRange(c.value.length,c.value.length);
       const result=WsComposer.addPreviewRegionCapture({card:'window',rect:{x:1,y:2,width:3,height:2},
         image:blob,raster:'ok',lineage:null,lineageState:'none',note:'parallel-private-'+label,
         context:{v:1,source:'main',hits:[1],nodes:[{id:1,parent:null,segment:'div.parallel',text:'context '+label+' 1',children:[]}],partial:false,truncated:false}});
       return {result,b64:btoa(String.fromCharCode(...new Uint8Array(await blob.arrayBuffer())))};
     },{label,color});
     assert.equal(res.result.ok,true,JSON.stringify(res.result));
     return {key:res.result.key,hash:hash(res.b64)};
   };
   const note=async(w,key,value)=>{
     const index=await w.frame.evaluate(key=>document.getElementById('ctext').wsc.snapshot().filter(r=>r.kind==='capture').findIndex(r=>r.key===key),key);
     await w.frame.locator('.wsc-capture-label').nth(index).click();
     await w.frame.locator('.bpc-input').fill(value);
     await w.frame.locator('.bpc-input').press('Control+Enter');await save(w);
   };
   const remove=async(w,key)=>{
     const index=await w.frame.evaluate(key=>document.getElementById('ctext').wsc.snapshot().filter(r=>r.kind==='capture').findIndex(r=>r.key===key),key);
     assert(index>=0);await w.frame.locator('.wsc-capture-remove').nth(index).click();await save(w);
   };
   const reopen=async w=>open(w.page);
   function valid(state) {
     for(const r of state.rows){
       assert.equal(state.text.slice(r.start,r.end),r.payload.anchor,'range matches its anchor');
       if(r.kind!=='capture')continue;
       const c=r.payload.capture;
       if(c.image!=null){
         const pic=state.images.find(p=>p.id===r.payload.captureImageId);
         assert(pic,'capture owns stable image ID');assert.equal(pic.n,c.image,'number follows stable identity');
       }else assert.equal(c.raster,'image-removed');
     }
     assert.equal(new Set(state.images.map(p=>p.n)).size,state.images.length,'image numbers never collide');
   }
   try {
     await run({open,save,input,snapshot,apply,note,remove,reopen,valid,sent,sentReady});
     assert.deepEqual(errors,[]);assert.deepEqual(leaks,[]);
     measures.push({case:name,errors:errors.length,legacyLeaks:leaks.length,sends:sent.length});
     console.log(JSON.stringify(measures.at(-1)));
   }finally{await context.close();}
  }
  await fixture('stale capture-free window, further edits and clean saves',async f=>{
    let a=await f.open();await f.input(a,'plain seed note');await f.save(a);
    const b=await f.open(), alpha=await f.apply(a,'alpha');await f.save(a);
    await f.input(b,'plain revised note');await f.save(b);
    let state=await f.snapshot(b);
    assert.equal(state.held.held.length,0,'no false held version');
    assert.equal(state.held.active.draft.text,'plain revised note [capture:window] ');
    await f.save(b);await f.input(b,'plain revised note!');await f.save(b);
    a=await f.reopen(a);state=await f.snapshot(a);f.valid(state);
    assert.equal(state.text,'plain revised note! [capture:window] ');
    assert.equal(hash(state.images[0].b64),alpha.hash);assert.equal(state.held.held.length,0);
    assert.equal(await a.frame.evaluate(()=>localStorage.getItem('ws.dashboard.draft.livesession')),null);
  });
  await fixture('single and concurrent notes versus other text, complete overlap recovery',async f=>{
    let a=await f.open();await f.input(a,'plain seed note');await f.save(a);
    const alpha=await f.apply(a,'alpha');await f.save(a);
    await f.note(a,alpha.key,'parallel-private-single edited');
    let b=await f.open();await f.input(b,'new '+(await f.snapshot(b)).text);await f.save(b);
    await f.note(a,alpha.key,'parallel-private-revised note');
    a=await f.reopen(a);let state=await f.snapshot(a);f.valid(state);
    assert(state.text.startsWith('new plain'));assert.equal(state.rows[0].payload.capture.note,'parallel-private-revised note');
    b=await f.reopen(b);
    await f.note(a,alpha.key,'parallel-private-ONE');await f.note(b,alpha.key,'parallel-private-TWO');
    state=await f.snapshot(b);assert.equal(state.held.held.length,1,'overlapping notes retain complete conflict');
    const held=state.held.held[0].active;
    assert.equal(held.draft.capsules[0].payload.capture.note,'parallel-private-ONE');
    assert.equal(held.images[0].id,state.images[0].id);
    assert.equal(await b.frame.evaluate(async()=>btoa(String.fromCharCode(...new Uint8Array(await (await captureParallel.row()).held[0].active.images[0].blob.arrayBuffer())))),state.images[0].b64);
    await f.save(b);assert.equal((await f.snapshot(b)).held.held.length,1,'clean save does not duplicate held version');
  });
  await fixture('independent captures at same offset preserve PNG identity and metadata',async f=>{
    let a=await f.open();await f.input(a,'plain seed note');await f.save(a);
    let b=await f.open();
    // Both Apply calls snapshot one base while their real row lock is held.
    await a.page.evaluate(()=>{window.parallelRelease=null;window.parallelEntered=false;
      navigator.locks.request('ws.dashboard.capture.livesession',()=>new Promise(resolve=>{window.parallelRelease=resolve;window.parallelEntered=true;}));});
    await a.page.waitForFunction(()=>window.parallelEntered);
    const alpha=await f.apply(a,'alpha','#176dff'), beta=await f.apply(b,'beta','#ff3900');
    assert.notEqual(alpha.key,beta.key);await a.page.evaluate(()=>window.parallelRelease());
    await Promise.all([f.save(a),f.save(b)]);
    a=await f.reopen(a);let state=await f.snapshot(a);f.valid(state);
    assert.equal(state.rows.length,2);assert.equal(state.images.length,2);
    for(const [item,label] of [[alpha,'alpha'],[beta,'beta']]){
      const row=state.rows.find(r=>r.key===item.key),c=row.payload.capture;
      assert.equal(hash(state.images.find(p=>p.n===c.image).b64),item.hash);
      assert.deepEqual(c.rect,{x:1,y:2,width:3,height:2});assert.equal(c.context.nodes[0].text,'context '+label+' 1');
      assert.equal(c.note,'parallel-private-'+label);
    }
    const numbers=state.rows.map(r=>[r.key,r.payload.capture.image]);
    b=await f.reopen(b);await f.note(b,beta.key,'parallel-private-beta edited');await f.save(a);
    b=await f.reopen(b);state=await f.snapshot(b);f.valid(state);
    assert.deepEqual(state.rows.map(r=>[r.key,r.payload.capture.image]),numbers);
    assert.equal(state.rows.find(r=>r.key===beta.key).payload.capture.note,'parallel-private-beta edited');
    assert.equal(state.held.held.length,0);
  });
  await fixture('dual removal retains beta visible without PNG and retires last capsule',async f=>{
    let a=await f.open();await f.input(a,'plain seed note');await f.save(a);
    const alpha=await f.apply(a,'alpha','#176dff');await f.save(a);
    const beta=await f.apply(a,'beta','#ff3900');await f.save(a);
    a=await f.reopen(a);let state=await f.snapshot(a);
    const betaN=state.rows.find(r=>r.key===beta.key).payload.capture.image;
    await a.frame.locator('#cimgs .ichip').filter({hasText:'#'+betaN}).locator('[data-unimg]').click();await f.save(a);
    await f.remove(a,alpha.key);a=await f.reopen(a);state=await f.snapshot(a);f.valid(state);
    assert.equal(state.text,'plain seed note [capture:window] ');
    assert.equal(state.rows.length,1,'surviving beta remains visible');assert.equal(state.rows[0].key,beta.key);
    assert.equal(state.rows[0].payload.capture.note,'parallel-private-beta');
    assert.equal(state.rows[0].payload.capture.context.nodes[0].text,'context beta 1');
    assert.equal(state.rows[0].payload.capture.image,null);assert.equal(state.rows[0].payload.capture.raster,'image-removed');
    assert.equal(state.images.length,0);assert.equal(state.held.held.length,0);
    await f.remove(a,beta.key);assert.equal((await f.snapshot(a)).held,null,'last capsule retires');
    a=await f.reopen(a);state=await f.snapshot(a);assert.equal(state.rows.length,0);assert.equal(state.text,'plain seed note ');
    const gamma=await f.apply(a,'gamma');await f.save(a);
    await f.remove(a,gamma.key);assert.equal((await f.snapshot(a)).held,null,'one-click reentry retirement has no false held duplicate');
  });
  await fixture('removal wins stale notes and text after last-row retirement',async f=>{
    let a=await f.open();await f.input(a,'plain seed note');await f.save(a);
    const alpha=await f.apply(a,'alpha');await f.save(a);
    let b=await f.open();
    await a.frame.locator('[data-unimg]').click();await f.save(a);
    await f.note(b,alpha.key,'parallel-private-stale revised');
    b=await f.reopen(b);let state=await f.snapshot(b);f.valid(state);
    assert.equal(state.rows[0].payload.capture.note,'parallel-private-stale revised');
    assert.equal(state.rows[0].payload.capture.image,null);assert.equal(state.images.length,0);assert.equal(state.held.held.length,0);
    a=await f.reopen(a);await f.remove(a,alpha.key);
    assert.equal((await f.snapshot(a)).held,null,'one-click last removal retires');
    await f.input(b,'new '+(await f.snapshot(b)).text);await f.save(b);
    a=await f.reopen(a);state=await f.snapshot(a);
    assert.equal(state.rows.length,0);assert.equal(state.images.length,0);assert.equal(state.held,null,'stale writer does not recreate protected row');
    assert.equal(state.text,'new plain seed note ');
    b=await f.reopen(b);state=await f.snapshot(b);assert.equal(state.rows.length,0);
  });
  await fixture('stale removed PNG cannot reach send',async f=>{
    const a=await f.open();await f.input(a,'plain seed note');await f.save(a);
    await f.apply(a,'alpha');await f.save(a);
    const b=await f.open();
    await a.frame.locator('[data-unimg]').click();await f.save(a);
    await b.frame.evaluate(()=>captureParallel.send());
    await b.frame.waitForFunction(()=>captureParallel.outbox().some(m=>m.paused));
    assert.equal(f.sent.length,0,'stale removed PNG is paused before message POST');
  });
  await fixture('concurrent unrelated text files retain bytes and stable numbers',async f=>{
    let a=await f.open();await f.input(a,'plain seed note');await f.save(a);
    await f.apply(a,'alpha');await f.save(a);
    const b=await f.open();
    for(const [w,label] of [[a,'a'],[b,'b']]){
      await w.frame.evaluate(async label=>{
        const file=new File([label.repeat(5000)],label+'.txt',{type:'text/plain'});
        await captureParallel.addFiles([file],document.getElementById('ctext'));
      },label);
      await f.save(w);
    }
    a=await f.reopen(a);const state=await f.snapshot(a);f.valid(state);
    const files=await a.frame.evaluate(async()=>Promise.all(captureParallel.files().map(async p=>({id:p.id,n:p.n,name:p.name,body:await p.blob.text()}))));
    assert.equal(files.length,2);assert.equal(new Set(files.map(p=>p.n)).size,2);
    for(const label of ['a','b']){
      const file=files.find(p=>p.name===label+'.txt');assert.equal(file.body,label.repeat(5000));
      assert(state.text.includes('[Text #'+file.n+']'),'each marker follows its own Blob');
    }
  });
  await fixture('references count toward shared cap; rejected merge retains bytes',async f=>{
    const a=await f.open();await f.input(a,'plain seed note');await f.save(a);
    await f.apply(a,'alpha');await f.save(a);
    const b=await f.open();
    await a.frame.evaluate(()=>captureParallel.addRefs(7));await f.save(a);
    const original=(await f.snapshot(a)).held.active;
    await f.apply(b,'beta','#ff3900');
    assert.equal(await b.frame.evaluate(()=>wsSaveSessionDraft()),false,'ninth attachment fails closed');
    const rejected=(await f.snapshot(b)).held.active;
    assert.equal(rejected.images.length,1);assert.equal(rejected.draft.refs.length,7);
    assert.deepEqual(rejected.draft,original.draft,'over-cap merge leaves authoritative draft intact');
  });
  await fixture('genuinely missing capture bytes fail closed',async f=>{
    const a=await f.open();await f.input(a,'plain seed note');await f.save(a);
    await f.apply(a,'alpha');await f.save(a);
    const before=(await f.snapshot(a)).held.active;
    await a.frame.evaluate(()=>{captureParallel.images()[0].blob=null;captureParallel.images()[0].data=null;});
    assert.equal(await a.frame.evaluate(()=>wsSaveSessionDraft()),false,'missing bytes remain unsaved');
    const after=await a.frame.evaluate(()=>captureParallel.row());
    assert.equal(after.active.images.length,1);assert.equal(after.active.images[0].id,before.images[0].id);
  });
  await fixture('fresh complete window send retains exact PNG association',async f=>{
    const a=await f.open();await f.input(a,'plain seed note');await f.save(a);
    const alpha=await f.apply(a,'alpha');await f.save(a);
    await a.frame.evaluate(()=>captureParallel.send());
    await f.sentReady;
    assert.equal(f.sent.length,1,'fresh complete capture reaches the ordinary message path');
    assert.equal(f.sent[0].images.length,1);assert.equal(hash(f.sent[0].images[0].data),alpha.hash);
    const captures=await a.frame.evaluate(text=>WsCaptureCodec.parseCaptures(text).filter(p=>p.capture).map(p=>p.capture),f.sent[0].text);
    assert.equal(captures.length,1);
    assert.equal(captures[0].card,'window');
    assert.equal(captures[0].image,f.sent[0].images[0].n,'envelope owns the exact PNG attachment');
  });
  console.log(JSON.stringify({measures,cases:measures.length}));
 }finally{await browser.close();}
})().catch(error=>{console.error(error);process.exitCode=1});
