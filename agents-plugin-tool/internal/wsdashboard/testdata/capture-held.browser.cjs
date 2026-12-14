const assert = require('node:assert/strict');
const {createHash} = require('node:crypto');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const base=process.argv[2], hash=b64=>createHash('sha256').update(Buffer.from(b64,'base64')).digest('hex');
const hook='window.captureHeld={ready:()=>draftLoaded,row:()=>draftTransaction(false,null,rid,draftCaptureDB),images:()=>imgs,files:()=>textFiles,addFiles,outbox:()=>outbox,send:sendMessageNow,readDraft,editor:captureEditorVersion,key:captureVersionKey,unsaved:()=>draftUnsaved,addRefs(count){for(let i=0;i<count;i++){const n=nextNum(),ref="0123456789abcdef-"+(i+1)+".png";imgs.push({id:"ref:"+ref,n,ref,name:ref,url:attachSrc(ref)});insertMarkers([n]);}renderImgs();}};';
(async()=>{
 const browser=await chromium.launch({headless:true}), measures=[];
 try {
  async function fixture(name,run) {
   if(process.argv[3] && !name.includes(process.argv[3])) return;
   const context=await browser.newContext({viewport:{width:1440,height:900},locale:'en-US'});
   const errors=[],sent=[],leaks=[],protectedHashes=new Set();
   let resolveSent;
   const sentReady=new Promise(resolve=>{resolveSent=resolve;});
   await context.addCookies([{name:'ws_dashboard_lang',value:'en',url:base}]);
   await context.exposeBinding('captureWrite',(_source,{where,marked,hashes=[]})=>{
     if((marked || hashes.some(h=>protectedHashes.has(h))) && (where==='ws.dashboard.recovery' || where==='local'))leaks.push(where);
   });
   await context.addInitScript(()=>{
     function report(where,value) {
       const blobs=[];
       const text=typeof value==='string'?value:JSON.stringify(value,(_k,v)=>{
         if(v instanceof Blob){blobs.push(v);return 'blob:'+v.type;}return v;
       });
       const marked=!!text && (text.includes('[capture:window]') || text.includes('parallel-private-'));
       window.captureWrites=Promise.all([window.captureWrites,...blobs.map(async blob=>
         Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256',await blob.arrayBuffer())),n=>n.toString(16).padStart(2,'0')).join(''))
       ]).then(([, ...hashes])=>window.captureWrite({where,marked,hashes}));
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
     await frame.waitForFunction(()=>window.captureHeld?.ready() && document.getElementById('ctext')?.wsc && !document.getElementById('grid').inert);
     return {page,frame};
   }
   const save=async w=>assert.equal(await w.frame.evaluate(async()=>{const saved=await wsSaveSessionDraft();await window.captureWrites;return saved;}),true,name+' saved');
   const input=async(w,text)=>w.frame.evaluate(text=>{
     const c=document.getElementById('ctext');c.value=text;c.setSelectionRange(text.length,text.length);c.dispatchEvent(new Event('input',{bubbles:true}));
   },text);
   const snapshot=async w=>w.frame.evaluate(async()=>{
     const c=document.getElementById('ctext'), images=[];
     for(const p of captureHeld.images()){
       const blob=p.blob || await (await fetch(p.url)).blob();
       images.push({id:p.id,n:p.n,b64:btoa(String.fromCharCode(...new Uint8Array(await blob.arrayBuffer())))});
     }
     const files=[];
     for(const p of captureHeld.files()) files.push({id:p.id,n:p.n,name:p.name,text:p.blob?await p.blob.text():null,ref:p.ref});
     return {text:c.value,rows:c.wsc.snapshot(),images,files,draft:captureHeld.readDraft(),held:await captureHeld.row()};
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
     protectedHashes.add(hash(res.b64));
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
     const detail=await run({open,save,input,snapshot,apply,note,remove,reopen,valid,sent,sentReady});
     for(const page of pages)for(const frame of page.frames())await frame.evaluate(()=>window.captureWrites).catch(()=>{});
     assert.deepEqual(errors,[]);assert.deepEqual(leaks,[]);
     measures.push({case:name,errors:errors.length,legacyLeaks:leaks.length,sends:sent.length,...detail});
     console.log(JSON.stringify(measures.at(-1)));
   }finally{await context.close();}
  }

  async function mutate(w,dbName,update) {
    await w.frame.evaluate(async({dbName,source})=>{
      const req=r=>new Promise((ok,bad)=>{r.onsuccess=()=>ok(r.result);r.onerror=()=>bad(r.error)});
      const db=await req(indexedDB.open(dbName)),tx=db.transaction('drafts','readwrite');
      const done=new Promise((ok,bad)=>{tx.oncomplete=ok;tx.onabort=()=>bad(tx.error)});
      const store=tx.objectStore('drafts'),row=await req(store.get('livesession'));
      const next=Function('row',source)(row);
      if(next===null)store.delete('livesession');else store.put(next,'livesession');
      await done;db.close();
    },{dbName,source:update});
  }
  async function legacy(w,text) {
    await w.frame.evaluate(text=>{
      const key='ws.dashboard.draft.livesession',d=JSON.parse(localStorage.getItem(key));
      if(text==null)localStorage.removeItem(key);else localStorage.setItem(key,JSON.stringify({...d,text,sel:[0,0]}));
    },text);
  }
  async function seed(f, mode='pending', independent=true) {
    let a=await f.open();await f.input(a,'plain seed note');await f.save(a);
    const legacy=await a.frame.evaluate(()=>JSON.parse(localStorage.getItem('ws.dashboard.draft.livesession')));
    const alpha=await f.apply(a,'alpha');await f.save(a);
    await a.frame.evaluate(async({legacy,mode,independent})=>{
      const req=r=>new Promise((ok,bad)=>{r.onsuccess=()=>ok(r.result);r.onerror=()=>bad(r.error)});
      if(independent)localStorage.setItem('ws.dashboard.draft.livesession',JSON.stringify({...legacy,text:'independent-note-that-must-be-kept',sel:[0,0]}));
      const db=await req(indexedDB.open('ws.dashboard.recovery.capture'));
      const tx=db.transaction('drafts','readwrite'),done=new Promise((ok,bad)=>{tx.oncomplete=ok;tx.onabort=()=>bad(tx.error)});
      const row=await req(tx.objectStore('drafts').get('livesession'));row.handoff=mode;
      await req(tx.objectStore('drafts').put(row,'livesession'));await done;db.close();
    },{legacy,mode,independent});
    a=await f.reopen(a);
    return {a,alpha};
  }
  const controls=w=>w.frame.locator('.wcr-item');
  async function act(w,source,action) {
    const button=w.frame.locator('.wcr-item[data-source="'+source+'"] .wcr-'+action).first();
    const old=await button.elementHandle();
    if(action==='discard'){
      await button.focus();await w.page.keyboard.down('Space');
      await button.locator('..').locator('.d-hold-ready').waitFor();
      await w.page.keyboard.up('Space');
    }else await button.click();
    await w.frame.waitForFunction(el=>!el.isConnected,old);
    await w.frame.waitForFunction(()=>!document.getElementById('composer').inert);
  }
  for(const mode of ['done','pending','retiring']) {
    await fixture(mode+' regular Keep is durable and preserves protected version',async f=>{
      let {a,alpha}=await seed(f,mode);
      let state=await f.snapshot(a);
      if(mode!=='done')assert.equal(state.text,'','ambiguous bytes never enter active editor');
      assert.equal(await controls(a).count(),mode==='done'?1:2);
      await act(a,'regular','keep');
      state=await f.snapshot(a);assert.equal(state.text,'independent-note-that-must-be-kept');
      assert.equal(state.held.held.length,1,'one protected version remains, no implicit duplicate');
      assert.equal(hash(await a.frame.evaluate(async()=>btoa(String.fromCharCode(...new Uint8Array(await (await captureHeld.row()).held[0].active.images[0].blob.arrayBuffer()))))),alpha.hash);
      if(mode!=='done')assert.equal(await a.frame.locator('.wcr-warn').count(),1,'ambiguity remains item-local');
      a=await f.reopen(a);state=await f.snapshot(a);assert.equal(state.text,'independent-note-that-must-be-kept');
      assert.equal(state.held.held.length,1);assert.equal(f.sent.length,0);

    });
  }

  await fixture('protected Edit swaps full payload and focuses only composer after inert clears',async f=>{
    let {a,alpha}=await seed(f,'pending');
    await act(a,'regular','keep');
    await act(a,'protected','edit');
    let state=await f.snapshot(a);f.valid(state);
    assert.equal(state.rows.length,1);assert.equal(state.images.length,1);assert.equal(hash(state.images[0].b64),alpha.hash);
    assert.equal(state.rows[0].payload.capture.note,'parallel-private-alpha');
    assert.equal(state.rows[0].payload.capture.context.nodes[0].text,'context alpha 1');
    assert.equal(await a.frame.evaluate(()=>WsCapsules.focused(document.getElementById('ctext'))),true);
    assert.equal(state.held.held.length,1);assert.equal(state.held.held[0].active.draft.text,'independent-note-that-must-be-kept');
    a=await f.reopen(a);state=await f.snapshot(a);f.valid(state);
    assert.equal(hash(state.images[0].b64),alpha.hash);assert.equal(state.held.held.length,1);
  });
  for(const mode of ['pending','retiring']) {
    await fixture(mode+' absent legacy, clean pagehide and independent autosave keep warning and bytes held',async f=>{
      let {a,alpha}=await seed(f,mode,false);
      let state=await f.snapshot(a);assert.equal(state.text,'');assert.equal(state.images.length,0);
      assert.equal(await a.frame.locator('.wcr-warn').count(),1);
      await f.save(a);a=await f.reopen(a);state=await f.snapshot(a);assert.equal(state.text,'');
      assert.equal(await a.frame.locator('.wcr-warn').count(),1);
      await f.input(a,'unrelated fresh unsent note');await f.save(a);
      a=await f.reopen(a);state=await f.snapshot(a);assert.equal(state.text,'unrelated fresh unsent note');
      assert.equal(state.images.length,0);assert.equal(await a.frame.locator('.wcr-warn').count(),1);
      await act(a,'protected','keep');state=await f.snapshot(a);f.valid(state);
      assert.equal(hash(state.images[0].b64),alpha.hash);assert.equal(state.held.held.length,1);
      assert.equal(state.held.held[0].active.draft.text,'unrelated fresh unsent note');
    });
  }
  await fixture('last Discard removes row and metadata without an ack-only orphan or resurrection',async f=>{
    let {a}=await seed(f,'pending',false);
    // A click alone is insufficient for destructive disposal.
    await a.frame.locator('.wcr-discard').click();assert.equal(await controls(a).count(),1);
    await act(a,'protected','discard');
    assert.equal((await f.snapshot(a)).held,null);
    assert.equal(await a.frame.evaluate(async()=>{
      const req=r=>new Promise(ok=>{r.onsuccess=()=>ok(r.result)});
      const db=await req(indexedDB.open('ws.dashboard.recovery.capture'));
      const meta=await req(db.transaction('sessions').objectStore('sessions').get('livesession'));db.close();return meta||null;
    }),null);
    a=await f.reopen(a);assert.equal(await controls(a).count(),0);assert.equal((await f.snapshot(a)).text,'');
  });
  await fixture('Discard each independent source precisely, retaining later legacy edits on stale action',async f=>{
    let {a}=await seed(f,'pending');
    await legacy(a,'new legacy edit after controls');
    await act(a,'regular','discard');
    assert.equal(await controls(a).count(),2,'stale action remains available with failure feedback');
    assert.equal(await a.frame.evaluate(()=>captureHeld.unsaved()),true);
    assert.equal(await a.frame.evaluate(()=>JSON.parse(localStorage.getItem('ws.dashboard.draft.livesession')).text),'new legacy edit after controls');
    a=await f.reopen(a);assert.equal(await controls(a).count(),3,'older independent version remains retrievable');
    await act(a,'regular','keep'); // Detached older source can now be explicitly selected.
    assert.equal((await f.snapshot(a)).text,'independent-note-that-must-be-kept');
    assert.equal(await a.frame.evaluate(()=>JSON.parse(localStorage.getItem('ws.dashboard.draft.livesession')).text),'new legacy edit after controls');
    a=await f.reopen(a);assert.equal((await f.snapshot(a)).text,'independent-note-that-must-be-kept');
    assert.equal(await controls(a).count(),2);
  });
  await fixture('failed protected adoption rolls source and composer back; Edit retries and focuses',async f=>{
    let {a}=await seed(f,'done');const before=await f.snapshot(a);
    await a.frame.evaluate(()=>{
      const put=IDBObjectStore.prototype.put;
      IDBObjectStore.prototype.put=function(v,...args){
        if(this.transaction.db.name==='ws.dashboard.recovery.capture' && args[0]==='livesession'){
          IDBObjectStore.prototype.put=put;throw new DOMException('focused injected write failure','QuotaExceededError');
        }
        return put.call(this,v,...args);
      };
    });
    await act(a,'regular','edit');
    const failed=await f.snapshot(a);assert.equal(failed.text,before.text);assert.equal(hash(failed.images[0].b64),hash(before.images[0].b64));
    assert.equal(await controls(a).count(),1);assert.equal(await a.frame.evaluate(()=>captureHeld.unsaved()),true);
    assert.equal(await a.frame.evaluate(()=>WsCapsules.focused(document.getElementById('ctext'))),true);
    assert.equal(await a.frame.evaluate(()=>JSON.parse(localStorage.getItem('ws.dashboard.draft.livesession')).text),'independent-note-that-must-be-kept');
    await act(a,'regular','edit');assert.equal((await f.snapshot(a)).text,'independent-note-that-must-be-kept');
    a=await f.reopen(a);assert.equal((await f.snapshot(a)).text,'independent-note-that-must-be-kept');
  });
  await fixture('concurrent actions recheck protected stamp and preserve unsaved edits in a separate version',async f=>{
    let {a}=await seed(f,'pending'),b=await f.open();
    await f.input(a,'unsaved second-window draft');
    await act(a,'regular','keep');
    let state=await f.snapshot(a);assert.equal(state.text,'independent-note-that-must-be-kept');
    assert.equal(state.held.held.length,2);assert(state.held.held.some(v=>v.active.draft.text==='unsaved second-window draft'));
    await act(b,'regular','edit');
    assert.equal((await f.snapshot(b)).text,'','stale action cannot activate an old source');
    assert.equal(await b.frame.evaluate(()=>captureHeld.unsaved()),true);
    assert.equal(await controls(b).count(),2);
    b=await f.reopen(b);assert.equal((await f.snapshot(b)).text,'independent-note-that-must-be-kept');
    assert.equal(await controls(b).count(),2);
  });
  await fixture('discard fingerprints retain no discarded note or context, then both rows cleanly disappear',async f=>{
    let {a}=await seed(f,'pending');
    await act(a,'protected','discard');
    let state=await f.snapshot(a);
    const stored=JSON.stringify(state.held);
    assert(!stored.includes('parallel-private-alpha'),'no discarded note retained as identity');
    assert(!stored.includes('context alpha 1'),'no discarded context retained as identity');
    assert.match(state.held.regularVersion,/^[a-f0-9]{64}$/);
    assert.equal(state.held.regularProof,undefined);
    assert(state.held.removedVersions.every(k=>/^[a-f0-9]{64}$/.test(k)));
    assert.equal(state.held.held.length,1);
    a=await f.reopen(a);assert.equal(await controls(a).count(),1);
    await act(a,'regular','discard');assert.equal((await f.snapshot(a)).held,null);
    assert.equal(await a.frame.evaluate(()=>localStorage.getItem('ws.dashboard.draft.livesession')),null);
    a=await f.reopen(a);assert.equal(await controls(a).count(),0);assert.equal((await f.snapshot(a)).text,'');
  });
  for(const foreign of [false,true]) {
    await fixture('full independent PNG and text attachment adoption, foreign='+foreign,async f=>{
      let {a,alpha}=await seed(f,'pending',false);
      const independent=await a.frame.evaluate(async foreign=>{
        const req=r=>new Promise((ok,bad)=>{r.onsuccess=()=>ok(r.result);r.onerror=()=>bad(r.error)});
        const protectedRow=await captureHeld.row(),template=protectedRow.held.find(v=>v.source==='protected').active;
        const canvas=document.createElement('canvas');canvas.width=3;canvas.height=2;
        canvas.getContext('2d').fillStyle='#ffae17';canvas.getContext('2d').fillRect(0,0,3,2);
        const png=await new Promise(ok=>canvas.toBlob(ok,'image/png')),file=new Blob(['independent full text bytes'],{type:'text/plain'});
        const pic={id:crypto.randomUUID(),n:1,name:'independent.png',ref:'',blob:png};
        const tf={id:crypto.randomUUID(),n:1,name:'independent.txt',ref:'',blob:file,bytes:file.size,lines:1};
        const d={...template.draft,text:'independent-note-that-must-be-kept [Image #1] [Text #1]',capsules:[],sel:[0,0],
          refs:[],textRefs:[],lost:[1],lostTextFiles:[1],textFiles:[{n:1,name:tf.name,bytes:tf.bytes,lines:1}],txtSeq:1,
          composerVoiceInput:true,voiceInput:true,voiceInputDismissed:false,
          closeRequests:[{topic:'held-topic',reason:'independent close reason',voiceInput:false}]};
        const projection=JSON.stringify(d),stamp=crypto.randomUUID();
        const row={stamp,deliveries:{},removed:[],active:{draft:d,projection,base:projection,images:[pic],textFiles:[tf],
          mine:foreign?[]:[pic.id],textMine:foreign?[]:[tf.id]}};
        const db=await req(indexedDB.open('ws.dashboard.recovery')),tx=db.transaction('drafts','readwrite');
        const done=new Promise((ok,bad)=>{tx.oncomplete=ok;tx.onabort=()=>bad(tx.error)});
        tx.objectStore('drafts').put(row,'livesession');await done;db.close();
        localStorage.setItem('ws.dashboard.draft.livesession',projection);
        return {id:pic.id,textId:tf.id,b64:btoa(String.fromCharCode(...new Uint8Array(await png.arrayBuffer())))};
      },foreign);
      a=await f.reopen(a);await act(a,'regular','edit');
      let state=await f.snapshot(a);f.valid(state);
      assert.equal(state.images.length,1);assert.equal(state.images[0].id,independent.id);
      assert.equal(hash(state.images[0].b64),hash(independent.b64));
      assert.equal(state.files.length,1);assert.equal(state.files[0].text,'independent full text bytes');
      assert(state.text.includes('[Image #'+state.images[0].n+']'));
      assert(state.text.includes('[Text #'+state.files[0].n+']'));
      assert.equal((state.text.match(/\[Image #/g)||[]).length,1,'one associated image marker');
      assert.equal((state.text.match(/\[Text #/g)||[]).length,1,'one associated text marker');
      assert.equal(state.draft.composerVoiceInput,true);
      assert.equal(state.draft.closeRequests[0].reason,'independent close reason');
      const numbers=[state.images[0].n,state.files[0].n];
      a=await f.reopen(a);state=await f.snapshot(a);assert.deepEqual([state.images[0].n,state.files[0].n],numbers);
      assert.equal(state.files[0].text,'independent full text bytes');
      await act(a,'protected','keep');state=await f.snapshot(a);f.valid(state);
      assert.equal(state.images.length,1);assert.equal(hash(state.images[0].b64),alpha.hash);
      assert.equal(state.held.held.length,1,'the independent full payload is selectable exactly once');
      assert.equal(state.held.held[0].active.images[0].id,independent.id);
      await act(a,'protected','keep');state=await f.snapshot(a);
      assert.equal(hash(state.images[0].b64),hash(independent.b64));assert.equal(state.files[0].text,'independent full text bytes');
      await a.frame.locator('#cimgs .unimg').click();
      await a.frame.locator('#cimgs .untxt').click();await f.save(a);
      state=await f.snapshot(a);
      assert.deepEqual(state.images,[]);assert.deepEqual(state.files,[]);
      assert(!state.text.includes('[Image #'));assert(!state.text.includes('[Text #'));
      assert(state.held.removed.includes(independent.id),'explicit PNG removal records Blob ownership');
      assert(state.held.removed.includes(independent.textId),'explicit text-file removal records Blob ownership');
      a=await f.reopen(a);state=await f.snapshot(a);
      assert.deepEqual(state.images,[]);assert.deepEqual(state.files,[]);
      assert.deepEqual(state.held.active.images,[]);assert.deepEqual(state.held.active.textFiles,[]);
    });
  }
  await fixture('delivery-only regular state is paused without becoming an empty held version',async f=>{
    let {a}=await seed(f,'pending',false);
    await mutate(a,'ws.dashboard.recovery',`return {stamp:'delivery-only',active:null,deliveries:{unknown:{id:'unknown',entryID:'held-entry',state:'unknown',body:{text:'possibly delivered'},back:{text:'possibly delivered'},pics:[],tfiles:[]}},removed:[]}`);
    a=await f.reopen(a);assert.equal(await controls(a).count(),1);
    assert.equal(await a.frame.locator('.d-outbox-recovery .d-outbox-row').count(),1);
    assert.equal(await a.frame.evaluate(()=>captureHeld.outbox()[0].paused),true);
    await act(a,'protected','discard');assert.equal((await f.snapshot(a)).held,null);
    a=await f.reopen(a);assert.equal(await controls(a).count(),0);
    assert.equal(await a.frame.locator('.d-outbox-recovery .d-outbox-row').count(),1);
    assert.equal((await f.snapshot(a)).text,'');assert.equal(f.sent.length,0);
  });
  await fixture('explicit protected adoption sends canonical context and full PNG once',async f=>{
    let {a,alpha}=await seed(f,'pending',false);
    await act(a,'protected','keep');
    const state=await f.snapshot(a);f.valid(state);
    await a.frame.evaluate(()=>captureHeld.send());await f.sentReady;
    assert.equal(f.sent.length,1);const body=f.sent[0];
    assert.equal(body.images.length,1);assert.equal(hash(body.images[0].data),alpha.hash);
    assert(body.text.includes('<ws:capture card="window" rect="1,2,3x2" raster="attached" image="'+body.images[0].n+'" lineage-state="unavailable">'));
    assert(body.text.includes('<ws:note>parallel-private-alpha</ws:note>'));
    assert(!body.text.includes('<ws:dom'), 'camera-era context without projection stays omitted');
    assert.equal((body.text.match(/<ws:capture /g)||[]).length,1);
  });
  for(const stamped of [false,true]) {
    await fixture('regular row remains authoritative beside its older mirror, stamped='+stamped,async f=>{
      let {a}=await seed(f,'pending',false);
      const assigned=await a.frame.evaluate(async stamped=>{
        const req=r=>new Promise((ok,bad)=>{r.onsuccess=()=>ok(r.result);r.onerror=()=>bad(r.error)});
        const original=(await captureHeld.row()).held[0].active.draft;
        const ref={id:'ref:0123456789abcdef-71.png',ref:'0123456789abcdef-71.png',name:'older-mirror.png',n:1};
        const old={...original,text:'older mirror remains independently recoverable [Image #1]',capsules:[],refs:[ref],lost:[],lostTextFiles:[],sel:[0,0]};
        const canvas=document.createElement('canvas');canvas.width=3;canvas.height=2;
        const ctx=canvas.getContext('2d');ctx.fillStyle='#50ad31';ctx.fillRect(0,0,3,2);
        const blob=await new Promise(ok=>canvas.toBlob(ok,'image/png'));
        const pic={id:crypto.randomUUID(),n:1,name:'newer-row.png',ref:'',blob};
        const d={...old,text:'newer row text must never be replaced by its base [Image #1]',refs:[],lost:[1]};
        const base=JSON.stringify(old);if(stamped)old.stamp='late-mirror';
        const db=await req(indexedDB.open('ws.dashboard.recovery')),tx=db.transaction('drafts','readwrite');
        const done=new Promise((ok,bad)=>{tx.oncomplete=ok;tx.onabort=()=>bad(tx.error)});
        tx.objectStore('drafts').put({stamp:'newer-row',deliveries:{},removed:[],active:{draft:d,base,projection:JSON.stringify(d),images:[pic],textFiles:[],mine:[pic.id],textMine:[]}},'livesession');
        await done;db.close();localStorage.setItem('ws.dashboard.draft.livesession',JSON.stringify(old));
        return {id:pic.id,n:pic.n,b64:btoa(String.fromCharCode(...new Uint8Array(await blob.arrayBuffer()))),ref};
      },stamped);
      a=await f.reopen(a);assert.equal(await controls(a).count(),3);
      await act(a,'regular','keep');let state=await f.snapshot(a);
      assert.equal(state.text,'newer row text must never be replaced by its base [Image #1]');
      assert.equal(state.images.length,1);assert.equal(state.images[0].id,assigned.id);
      assert.equal(state.images[0].n,assigned.n);assert.equal(hash(state.images[0].b64),hash(assigned.b64));
      const mirror=state.held.held.find(v=>v.active.draft.text.startsWith('older mirror'));
      assert(mirror);assert.deepEqual(mirror.active.draft.refs,[assigned.ref]);
      assert.deepEqual(mirror.active.images,[],'mirror must never borrow the newer row PNG');
      assert.equal(await a.frame.evaluate(()=>localStorage.getItem('ws.dashboard.draft.livesession')),null);
      a=await f.reopen(a);state=await f.snapshot(a);
      assert.equal(state.text,'newer row text must never be replaced by its base [Image #1]');
      assert.equal(state.images[0].id,assigned.id);assert.equal(state.images[0].n,assigned.n);
      assert.equal(hash(state.images[0].b64),hash(assigned.b64));
      assert.equal(state.held.held.length,2,'protected payload and independent mirror both remain');
      const association={original:{id:assigned.id,slot:assigned.n,sha256:hash(assigned.b64)},restored:{id:state.images[0].id,slot:state.images[0].n,sha256:hash(state.images[0].b64)},mirror:assigned.ref};
      await controls(a).filter({hasText:'older mirror remains independently recoverable'}).locator('.wcr-keep').click();
      await a.frame.waitForFunction(()=>!document.getElementById('composer').inert && captureHeld.readDraft().text.startsWith('older mirror'));
      const liveMirror=await a.frame.evaluate(async()=>({draft:captureHeld.readDraft(),removed:(await captureHeld.row()).removed,images:captureHeld.images().map(p=>({id:p.id,ref:p.ref,name:p.name,n:p.n}))}));
      assert.deepEqual(liveMirror.images,[assigned.ref],'explicit adoption restores the mirror reference');
      assert.deepEqual(liveMirror.draft.refs,[assigned.ref]);
      assert(!liveMirror.removed.includes(assigned.ref.id),'adoption never tombstones a live reference as a Blob');
      a=await f.reopen(a);
      const restored=await a.frame.evaluate(()=>({draft:captureHeld.readDraft(),images:captureHeld.images().map(p=>({id:p.id,ref:p.ref,name:p.name,n:p.n}))}));
      assert.equal(restored.draft.text,'older mirror remains independently recoverable [Image #1]');
      assert.deepEqual(restored.images,[assigned.ref],'clean pagehide and reopen preserve the exact mirror attachment');
      assert.deepEqual(restored.draft.refs,[assigned.ref]);
      assert.deepEqual(restored.draft.lost,[],'the mirror owns a reference, not a local Blob');
      const retained=await a.frame.evaluate(()=>captureHeld.row());
      const newer=retained.held.find(v=>v.active.images.some(p=>p.id===assigned.id));
      assert(newer,'the newer owned PNG stays independently retrievable after mirror adoption');
      assert.equal(retained.held.length,2,'mirror adoption retains each other version exactly once');
      assert.deepEqual(retained.active.images,[],'mirror adoption creates no orphan Blob');
      assert(!retained.removed.includes(assigned.ref.id),'clean save never adds the live reference to Blob tombstones');
      assert(!retained.removedRefs.includes(assigned.ref.id),'the live mirror remains in the reference domain');
      assert.equal(newer.active.draft.text,'newer row text must never be replaced by its base [Image #1]');
      assert.deepEqual(newer.active.draft.lost,[assigned.n]);
      assert.deepEqual(newer.active.draft.refs,[]);
      assert.equal(newer.active.images.length,1);
      assert.equal(newer.active.images[0].id,assigned.id);assert.equal(newer.active.images[0].n,assigned.n);
      const retainedHash=await a.frame.evaluate(async id=>{
        const row=await captureHeld.row(),version=row.held.find(v=>v.active.images.some(p=>p.id===id));
        return btoa(String.fromCharCode(...new Uint8Array(await version.active.images[0].blob.arrayBuffer())));
      },assigned.id);
      assert.equal(hash(retainedHash),hash(assigned.b64),'the separately held newer version retains its own exact PNG');
      await a.frame.locator('#cimgs .unimg').click();await f.save(a);
      a=await f.reopen(a);
      const removed=await a.frame.evaluate(async()=>({draft:captureHeld.readDraft(),images:captureHeld.images().length,row:await captureHeld.row()}));
      assert.equal(removed.images,0);assert.deepEqual(removed.draft.refs,[]);
      assert(!removed.draft.text.includes('[Image #'),'explicit reference removal removes its marker');
      assert(removed.row.removedRefs.includes(assigned.ref.id),'explicit reference removal uses reference tombstones');
      assert(!removed.row.removed.includes(assigned.ref.id),'reference removal does not create a Blob tombstone');
      assert.deepEqual(removed.row.active.images,[]);
      return {associations:association};
    });
  }
  await fixture('ordinary image draft after cached capture module mounts no recovery card',async f=>{
    let {a}=await seed(f,'pending',false);
    await act(a,'protected','discard');
    assert.equal(await a.frame.evaluate(()=>Boolean(window.WsCaptureSerialization)),true,'capture module remains cached after discard');
    assert.equal((await f.snapshot(a)).held,null,'discarded capture leaves no protected row');
    await f.input(a,'ordinary live text ');
    await a.frame.evaluate(()=>{
      const bytes=Uint8Array.from(atob('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jZ9kAAAAASUVORK5CYII='),c=>c.charCodeAt(0));
      const transfer=new DataTransfer();
      transfer.items.add(new File([bytes],'draft.png',{type:'image/png'}));
      document.getElementById('ctext').dispatchEvent(new ClipboardEvent('paste',{clipboardData:transfer,bubbles:true,cancelable:true}));
    });
    await a.frame.locator('#cimgs img[alt="draft.png"]').waitFor();
    await f.save(a);
    assert.equal(await a.frame.locator('.wcr, .wcr-item').count(),0,'ordinary image draft mounts no protected recovery card');
    let state=await f.snapshot(a);
    assert.equal(state.held,null,'ordinary image draft writes no ws.dashboard.recovery.capture row');
    assert.match(state.text,/ordinary live text \[Image #1\]/);
    const continued=state.text+' continued typing';
    await f.input(a,continued);await f.save(a);
    assert.equal(await a.frame.locator('.wcr, .wcr-item').count(),0);
    state=await f.snapshot(a);assert.equal(state.held,null);
    a=await f.reopen(a);
    assert.equal(await a.frame.locator('.wcr, .wcr-item').count(),0);
    state=await f.snapshot(a);
    assert.equal(state.held,null);
    assert.equal(state.images.length,1);
    assert.equal(state.text,continued);
    return {images:state.images.length};
  });
 }finally{await browser.close();}
})().catch(e=>{console.error(e);process.exitCode=1});
