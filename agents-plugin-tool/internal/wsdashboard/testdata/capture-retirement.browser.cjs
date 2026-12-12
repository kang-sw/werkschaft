const assert = require('node:assert/strict');
const {createHash} = require('node:crypto');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const base=process.argv[2], hash=b64=>createHash('sha256').update(Buffer.from(b64,'base64')).digest('hex');
const hook='window.captureRetirement={ready:()=>draftLoaded,stopTimer(){clearTimeout(draftTimer);},row:()=>draftTransaction(false,null,rid,draftCaptureDB),images:()=>imgs,files:()=>textFiles,addFiles,outbox:()=>outbox,send:sendMessageNow,readDraft,editor:captureEditorVersion,key:captureVersionKey,ack(id){const m=outbox.find(m=>m.recoveryID===id);if(m)outboxAcked(m,"20261212T070000.000000001Z-12345678",false);},addRefs(count){for(let i=0;i<count;i++){const n=nextNum(),ref="0123456789abcdef-"+(i+1)+".png";imgs.push({id:"ref:"+ref,n,ref,name:ref,url:attachSrc(ref)});insertMarkers([n]);}renderImgs();}};';
(async()=>{
 const browser=await chromium.launch({headless:true}), measures=[];
 try {
  async function fixture(name,run,init) {
   if(process.argv[3] && !name.includes(process.argv[3]))return;
   const context=await browser.newContext({viewport:{width:1440,height:900},locale:'en-US'});
   if(init)await context.addInitScript(init);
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
       void window.captureWrite({where,marked:!!text && (text.includes('[capture:window]') || text.includes('parallel-private-'))});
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
       return route.fulfill({status:200,body:'{}',contentType:'application/json'});
     }
     if(/\/s\/[^/?]+\.js(?:\?.*)?$/.test(url)){
       const response=await route.fetch();
       const extra='window.addEventListener("capture-test-close",()=>{draftCaptureDB?.close();draftCaptureDB=null;draftCaptureOpening=null;});captureRetirement.unsaved=()=>draftUnsaved;';
       const body=(await response.text()).replace('  function inlineSend() {',hook+extra+'\n  function inlineSend() {');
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
     await frame.waitForFunction(()=>window.captureRetirement?.ready() && document.getElementById('ctext')?.wsc && !document.getElementById('grid').inert);
     return {page,frame};
   }
   const save=async w=>assert.equal(await w.frame.evaluate(()=>wsSaveSessionDraft()),true,name+' saved');
   const input=async(w,text)=>w.frame.evaluate(text=>{
     const c=document.getElementById('ctext');c.value=text;c.setSelectionRange(text.length,text.length);c.dispatchEvent(new Event('input',{bubbles:true}));
   },text);
   const snapshot=async w=>w.frame.evaluate(async()=>{
     const c=document.getElementById('ctext'), images=[];
     for(const p of captureRetirement.images()){
       const blob=p.blob || await (await fetch(p.url)).blob();
       images.push({id:p.id,n:p.n,b64:btoa(String.fromCharCode(...new Uint8Array(await blob.arrayBuffer())))});
     }
     return {text:c.value,rows:c.wsc.snapshot(),images,held:await captureRetirement.row()};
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
     const detail=await run({open,save,input,snapshot,apply,note,remove,reopen,valid,sent,sentReady});
     assert.deepEqual(errors,[]);assert.deepEqual(leaks,[]);
     measures.push({case:name,errors:errors.length,legacyLeaks:leaks.length,sends:sent.length,...detail});
     console.log(JSON.stringify(measures.at(-1)));
   }finally{await context.close();}
  }

  function denyCaptureOpen() {
    const open=indexedDB.open.bind(indexedDB);
    indexedDB.open=function(name,...args){
      if(name==='ws.dashboard.recovery.capture'){
        window.deniedCaptureOpens=(window.deniedCaptureOpens||0)+1;
        const request={error:new DOMException('fixture denied protected recovery','SecurityError')};
        queueMicrotask(()=>request.onerror?.());
        return request;
      }
      return open(name,...args);
    };
  }
  await fixture('read failure ordinary draft saves and restores',async f=>{
    let a=await f.open();await f.input(a,'ordinary fallback');await f.save(a);
    assert.equal(await a.frame.evaluate(()=>JSON.parse(localStorage.getItem('ws.dashboard.draft.livesession')).text),'ordinary fallback');
    assert(await a.frame.evaluate(()=>deniedCaptureOpens>=2),'load and commit each attempt protected open');
    a=await f.reopen(a);assert.equal((await f.snapshot(a)).text,'ordinary fallback');
    await f.input(a,'ordinary fallback edited');await f.save(a);
    a=await f.reopen(a);assert.equal((await f.snapshot(a)).text,'ordinary fallback edited');
  },denyCaptureOpen);
  await fixture('read failure previously protected session stays unsaved',async f=>{
    let a=await f.open();await f.apply(a,'read-failure');await f.save(a);
    await a.frame.evaluate(()=>{
      // Lose the handle after a successful protected commit; the open retry
      // now fails, even after removing the last Desktop capsule locally.
      captureRetirement.stopTimer();
    });
    await a.frame.evaluate(denyCaptureOpen);
    // Inject only handle invalidation into the existing closure.
    await a.frame.evaluate(()=>window.dispatchEvent(new Event('capture-test-close')));
    await a.frame.locator('.wsc-capture-remove').click();
    assert.equal(await a.frame.evaluate(()=>wsSaveSessionDraft()),false);
    assert.equal(await a.frame.evaluate(()=>localStorage.getItem('ws.dashboard.draft.livesession')),null,'no regular overwrite');
    assert.equal(await a.frame.evaluate(()=>captureRetirement.unsaved()),true);
    a=await f.reopen(a);assert.equal((await f.snapshot(a)).rows.filter(r=>r.kind==='capture').length,1,'durable original survives');
  });

  await fixture('autosave work reuses protected PNGs for text and caret edits',async f=>{
    let a=await f.open();await f.input(a,'work seed');await f.save(a);
    await f.apply(a,'work');await f.save(a);
    // Reopen forces fresh Blob identities, which defeated the WeakMap cache.
    a=await f.reopen(a);
    await a.frame.evaluate(()=>{
      captureRetirement.stopTimer();
      window.work={pngReads:0,pngWrites:0,puts:0,gets:0};
      const read=Blob.prototype.arrayBuffer,put=IDBObjectStore.prototype.put,get=IDBObjectStore.prototype.get;
      Blob.prototype.arrayBuffer=function(){if(this.type==='image/png')work.pngReads++;return read.call(this)};
      function pngs(v){if(v instanceof Blob)return v.type==='image/png'?1:0;if(!v||typeof v!=='object')return 0;return Object.values(v).reduce((n,p)=>n+pngs(p),0)}
      IDBObjectStore.prototype.put=function(v,...args){work.pngWrites+=pngs(v);work.puts++;return put.call(this,v,...args)};
      IDBObjectStore.prototype.get=function(...args){work.gets++;return get.apply(this,args)};
    });
    const counts=[];
    for(const suffix of ['a','b','c']){
      await a.frame.evaluate(suffix=>{
        work={pngReads:0,pngWrites:0,puts:0,gets:0};
        const c=document.getElementById('ctext');c.setSelectionRange(c.value.length,c.value.length);
        c.setRangeText(suffix,c.selectionStart,c.selectionEnd,'end');c.dispatchEvent(new Event('input',{bubbles:true}));
      },suffix);await f.save(a);counts.push(await a.frame.evaluate(()=>({...work})));
    }
    await a.frame.evaluate(()=>{
      work={pngReads:0,pngWrites:0,puts:0,gets:0};
      const c=document.getElementById('ctext');c.setSelectionRange(1,1);c.dispatchEvent(new Event('click',{bubbles:true}));
    });await f.save(a);const caret=await a.frame.evaluate(()=>({...work}));
    if(!process.env.CAPTURE_WORK_BASELINE){
      for(const count of counts){assert.equal(count.pngReads,0);assert.equal(count.pngWrites,0);}
      assert.deepEqual(caret,{pngReads:0,pngWrites:0,puts:0,gets:0});
    }
    return {keystrokes:counts,caret};
  });
  await fixture('ordinary caret remains durable',async f=>{
    let a=await f.open();await f.input(a,'ordinary caret');await f.save(a);
    await a.frame.evaluate(()=>{const c=document.getElementById('ctext');c.setSelectionRange(2,5);c.dispatchEvent(new Event('click',{bubbles:true}));});
    await f.save(a);
    assert.deepEqual(await a.frame.evaluate(()=>JSON.parse(localStorage.getItem('ws.dashboard.draft.livesession')).sel),[2,5]);
    a=await f.reopen(a);
    assert.deepEqual(await a.frame.evaluate(()=>{const c=document.getElementById('ctext');return [c.selectionStart,c.selectionEnd]}),[2,5]);
  });

  async function storage(w) {
    return w.frame.evaluate(async()=>{
      const req=r=>new Promise((ok,bad)=>{r.onsuccess=()=>ok(r.result);r.onerror=()=>bad(r.error)});
      const result={local:JSON.parse(localStorage.getItem('ws.dashboard.draft.livesession')),index:JSON.parse(localStorage.getItem('ws.dashboard.drafts')),rows:[],meta:[]};
      for(const name of ['ws.dashboard.recovery','ws.dashboard.recovery.capture']){
        const db=await req(indexedDB.open(name));
        result.rows.push(name.endsWith('.capture')?await captureRetirement.row():await req(db.transaction('drafts').objectStore('drafts').get('livesession'))||null);
        if(name.endsWith('.capture'))result.meta=await req(db.transaction('sessions').objectStore('sessions').getAll());
        db.close();
      }
      return JSON.parse(JSON.stringify(result,(_key,v)=>v instanceof Blob?{size:v.size,type:v.type}:v));
    });
  }
  async function race(w, mode) {
    await w.frame.evaluate(mode=>{
      const key='ws.dashboard.draft.livesession', set=Storage.prototype.setItem, put=IDBObjectStore.prototype.put;
      window.exitEvents=[];let injected=false;
      function edit() {
        injected=true;exitEvents.push('writer');
        if(mode==='delete')localStorage.removeItem(key);
        else {
          const was=JSON.parse(localStorage.getItem(key))||{};
          set.call(localStorage,key,JSON.stringify({...was,text:'independent regular',...(mode==='token'?{captureTransfer:'changed'}:{})}));
        }
      }
      IDBObjectStore.prototype.put=function(value,...keys){
        const request=put.call(this,value,...keys);
        if(this.transaction.db.name.endsWith('.capture') && this.name==='sessions' && keys[0]==='livesession')exitEvents.push('metadata');
        if(this.transaction.db.name.endsWith('.capture') && this.name==='drafts' && keys[0]==='livesession'){
          const kind=value.handoff;
          const before=value.active?.draft.text, bytes=value.active?.images?.[0]?.blob?.size;
          this.transaction.addEventListener('complete',()=>{
            exitEvents.push({kind,before,bytes,stamp:value.stamp,transfer:value.transferId});
            if(kind==='retiring' && !injected && mode==='between')edit();
          },{once:true});
        }
        return request;
      };
      Storage.prototype.setItem=function(k,v){
        const result=set.call(this,k,v);
        if(this===localStorage && k===key && JSON.parse(v)?.captureTransfer){
          exitEvents.push('projection');
          if(!injected && ['after','token','delete'].includes(mode))edit();
          if(!injected && mode==='interrupt'){injected=true;throw Error('fixture interrupted after projection');}
        }
        return result;
      };
      if(mode==='prior')edit();
    },mode);
  }
  for(const mode of ['prior','between','after','token','delete'])await fixture('retirement '+mode+' retains complete versions',async f=>{
    let a=await f.open();await f.input(a,'entry seed');await f.save(a);
    const alpha=await f.apply(a,'alpha');await f.save(a);
    await f.input(a,'edited while protected '+(await f.snapshot(a)).text);await f.save(a);
    const original=(await f.snapshot(a)).held.active;
    await race(a,mode);
    await a.frame.locator('.wsc-capture-remove').click();
    assert.equal(await a.frame.evaluate(()=>wsSaveSessionDraft()),false,'ambiguous exit requires a recovery decision');
    let state=await storage(a), row=state.rows[1];
    assert(row,'uncertain exit retains protection');
    assert.equal(row.active,null,'possibly delivered text never silently activated');
    const pre=row.held.find(v=>v.active.draft.text.includes('[capture:window]'));
    assert(pre);assert.equal(pre.active.draft.text,original.draft.text);
    assert.equal(pre.active.images[0].id,original.images[0].id);assert(pre.active.images[0].blob.size>0);
    assert(pre.ambiguity.text.startsWith('edited while protected'),'EXIT evidence uses outgoing edit');
    assert(!pre.ambiguity.text.includes('[capture:window]'));
    if(mode!=='delete')assert.equal(state.local.text,'independent regular');
    const events=await a.frame.evaluate(()=>exitEvents);
    assert.equal(events.filter(e=>e.kind==='retiring').length,1,'one retirement mark');
    assert(events.find(e=>e.kind==='retiring').before.includes('[capture:window]'),'pre-exit version at mark');
    if(['prior','between'].includes(mode))assert(!events.includes('projection'),'never overwrites an independent projection');
    await a.frame.evaluate(()=>captureRetirement.send());
    await a.frame.waitForFunction(()=>captureRetirement.outbox().some(m=>m.paused));
    assert.equal(f.sent.length,0,'possibly delivered live proposal needs Keep/Edit');
    a=await f.reopen(a);assert.equal(await a.frame.locator('.wcr').count(),1);
    assert.equal((await f.snapshot(a)).text,'','ambiguous versions stay held on reopen');
    assert.equal((await storage(a)).rows[1].held.some(v=>v.active.draft.text===original.draft.text),true);
    const reopened=await a.frame.evaluate(async()=>{
      const row=await captureRetirement.row();
      const pre=row.held.find(v=>v.active.draft.text.includes('[capture:window]')).active;
      const image=pre.images[0];
      return {id:image.id,n:image.n,sha:Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256',await image.blob.arrayBuffer())),b=>b.toString(16).padStart(2,'0')).join(''),
        capsule:pre.draft.capsules.find(r=>r.kind==='capture'),outgoing:row.held.some(v=>v.active.draft.text.startsWith('edited while protected')&&!v.active.draft.text.includes('[capture:window]'))};
    });
    assert.equal(reopened.sha,alpha.hash);assert.equal(reopened.id,original.images[0].id);assert.equal(reopened.n,original.images[0].n);
    assert.deepEqual(reopened.capsule,original.draft.capsules.find(r=>r.kind==='capture'));assert(reopened.outgoing);
    if(mode!=='delete')assert(await a.frame.locator('.wcr-item[data-source="regular"] .wcr-keep').count()>0);
    assert.equal(f.sent.length,0);
    return {mode,retiring:1,held:row.held.length,preBytes:pre.active.images[0].blob.size};
  });

  await fixture('prior live Keep of identical outgoing proposal has one authoritative version',async f=>{
    let a=await f.open();await f.input(a,'entry seed');await f.save(a);
    await f.apply(a,'alpha');await f.save(a);
    await race(a,'prior');await a.frame.locator('.wsc-capture-remove').click();
    assert.equal(await a.frame.evaluate(()=>wsSaveSessionDraft()),false);
    const selected=await a.frame.evaluate(async()=>{
      const own=await captureRetirement.key(captureRetirement.editor()),row=await captureRetirement.row();
      const item=row.held.find(v=>v.active.versionKey===own.versionKey);
      if(!item)throw Error('fixture needs exact current outgoing equality');
      return {id:item.id,key:item.active.versionKey,text:item.active.draft.text};
    });
    await a.frame.locator('.wcr-item[data-recovery="'+selected.id+'"] .wcr-keep').click();
    await a.frame.waitForFunction(()=>!document.getElementById('composer').inert);
    let state=await storage(a),row=state.rows[1];
    assert.equal(row.active.draft.text,selected.text);
    assert(!row.held.some(v=>v.active.versionKey===selected.key),'selected editor proposal never re-added to held');
    assert(row.held.some(v=>v.active.draft.text.includes('[capture:window]')),'complete pre-exit version survives');
    assert(row.held.some(v=>v.active.draft.text==='independent regular'),'independent version survives');
    a=await f.reopen(a);row=(await storage(a)).rows[1];
    assert.equal((await f.snapshot(a)).text,selected.text);
    assert(!row.held.some(v=>v.active.versionKey===selected.key));assert.equal(row.held.length,2);
    assert.equal(f.sent.length,0,'Keep chooses the draft and does not send');
  });
  for(const empty of [false,true])await fixture('ordinary one-click exit '+(empty?'empty':'text')+' reopens clean',async f=>{
    let a=await f.open();
    if(!empty){await f.input(a,'ordinary retained');await f.save(a);}
    const alpha=await f.apply(a,'alpha');await f.save(a);
    // Genuine empty composer after capsule removal: preserve the real remove
    // button behavior and only place the caret at the capsule, with no seed.
    if(empty)await a.frame.evaluate(()=>{
      // Fill the independent regular index after capture entry, which itself
      // cleared this session. A temporary empty proof must not evict any row.
      for(let i=0;i<50;i++)localStorage.setItem('ws.dashboard.draft.other'+i,JSON.stringify({text:'other '+i}));
      localStorage.setItem('ws.dashboard.drafts',JSON.stringify(Array.from({length:50},(_,i)=>'other'+i)));
    });
    await race(a,'none');await f.remove(a,alpha.key);
    let state=await storage(a);
    assert.equal(state.rows[1],null);assert.equal(state.meta.find(v=>v.row==='livesession'),undefined);
    assert.equal(await a.frame.evaluate(()=>exitEvents.filter(e=>e==='metadata').length),1,'one same-transaction metadata write at retirement');
    if(empty){assert.equal(state.local,null);assert.equal(state.rows[0],null);assert.equal(state.index.length,50);assert(state.index.includes('other0'));}
    else assert(state.local.text.startsWith('ordinary retained'));
    a=await f.reopen(a);state=await storage(a);
    assert.equal(state.rows[1],null);assert.equal((await f.snapshot(a)).rows.length,0);
    assert.equal((await f.snapshot(a)).text,empty?'':state.local.text);
    return {empty,protectedRows:0,protectedMetadata:0,regularIndex:state.index?.length||0};
  });
  await fixture('completed empty proof cannot revive stale owner without Web Locks',async f=>{
    let a=await f.open();const alpha=await f.apply(a,'alpha');await f.save(a);
    const b=await f.open();
    await a.frame.evaluate(()=>Object.defineProperty(navigator,'locks',{value:undefined,configurable:true}));
    await f.remove(a,alpha.key);assert.equal((await storage(a)).rows[1],null);
    await f.input(b,'stale '+(await f.snapshot(b)).text);
    assert.equal(await b.frame.evaluate(()=>wsSaveSessionDraft()),false);
    assert.equal((await storage(b)).rows[1],null,'stale owner cannot recreate protection');
    a=await f.reopen(a);assert.equal((await f.snapshot(a)).text,'');
  });
  await fixture('ordinary PNG survives complete correlated retirement',async f=>{
    let a=await f.open();await f.input(a,'ordinary image');await f.save(a);
    await a.frame.evaluate(async()=>{
      const c=document.createElement('canvas');c.width=c.height=2;c.getContext('2d').fillRect(0,0,2,2);
      const blob=await new Promise(r=>c.toBlob(r));
      await captureRetirement.addFiles([new File([blob],'ordinary.png',{type:'image/png'})],document.getElementById('ctext'));
    });await f.save(a);
    const ordinary=(await f.snapshot(a)).images[0];
    const alpha=await f.apply(a,'alpha');await f.save(a);await f.remove(a,alpha.key);
    assert.equal((await storage(a)).rows[1],null);
    a=await f.reopen(a);const state=await f.snapshot(a);
    assert.equal(state.rows.filter(r=>r.kind==='capture').length,0);assert.equal(state.images.length,1);
    assert.equal(state.images[0].id,ordinary.id);assert.equal(state.images[0].b64,ordinary.b64);
  });
  await fixture('interrupted projection retry leaves reviewable versions',async f=>{
    let a=await f.open();await f.input(a,'retry text');await f.save(a);
    const alpha=await f.apply(a,'alpha');await f.save(a);
    await race(a,'interrupt');await a.frame.locator('.wsc-capture-remove').click();
    assert.equal(await a.frame.evaluate(()=>wsSaveSessionDraft()),false);
    assert((await storage(a)).rows[1].held.length>=2);
    assert.equal(await a.frame.evaluate(()=>wsSaveSessionDraft()),false);a=await f.reopen(a);assert(await a.frame.locator('.wcr-item').count()>=2);
    assert((await storage(a)).rows[1].held.length>=2,'retry never overwrites ambiguous content');
  });

  await fixture('empty correlated crash reopens without either row or index placeholder',async f=>{
    let a=await f.open();const alpha=await f.apply(a,'alpha');await f.save(a);
    const stale=await f.open();
    await a.frame.evaluate(()=>{
      const put=IDBObjectStore.prototype.put,del=IDBObjectStore.prototype.delete;
      IDBObjectStore.prototype.delete=function(key){
        if(this.transaction.db.name.endsWith('.capture')&&this.name==='drafts'&&key==='livesession'){
          throw Error('fixture renderer lost before protected delete');
        }
        return del.call(this,key);
      };
      IDBObjectStore.prototype.put=function(value,...keys){
        if(this.transaction.db.name.endsWith('.capture')&&this.name==='drafts'&&value.handoff==='done'&&value.transferId)
          throw Error('fixture renderer lost before ambiguous write');
        return put.call(this,value,...keys);
      };
    });
    await a.frame.locator('.wsc-capture-remove').click();
    assert.equal(await a.frame.evaluate(()=>wsSaveSessionDraft()),false);
    let state=await storage(a);
    assert.equal(state.rows[1].handoff,'retiring');assert(state.local.captureTransfer);
    assert.equal(state.rows[0].active.projection,JSON.stringify(state.local));
    assert(!state.index?.includes('livesession'));
    await f.input(stale,'stale '+(await f.snapshot(stale)).text);
    assert.equal(await stale.frame.evaluate(()=>wsSaveSessionDraft()),false,'positive completed mark refuses stale resurrection');
    a=await f.reopen(a);state=await storage(a);
    assert.equal(state.local,null);assert.equal(state.rows[0],null);assert.equal(state.rows[1],null);
    assert.equal(state.meta.find(v=>v.row==='livesession'),undefined);
    assert(!state.index?.includes('livesession'));assert.equal((await f.snapshot(a)).text,'');
  });
  await fixture('completed nonempty token disappears on ordinary clear',async f=>{
    let a=await f.open();await f.input(a,'retained then cleared');await f.save(a);
    const alpha=await f.apply(a,'alpha');await f.save(a);await f.remove(a,alpha.key);
    assert((await storage(a)).local.captureTransfer);
    await f.input(a,'');await f.save(a);
    let state=await storage(a);
    assert.equal(state.local,null);assert(!state.index?.includes('livesession'));
    a=await f.reopen(a);assert.equal((await f.snapshot(a)).text,'');
    assert.equal((await storage(a)).local,null);
  });
  await fixture('independent protected LRU respects pinned rows and regular fifty',async f=>{
    let a=await f.open();
    await a.frame.evaluate(async()=>{
      const db=await new Promise((ok,bad)=>{const r=indexedDB.open('ws.dashboard.recovery.capture');r.onsuccess=()=>ok(r.result);r.onerror=()=>bad(r.error)});
      const tx=db.transaction(['drafts','sessions'],'readwrite');
      for(let i=0;i<50;i++){
        const row='protected-'+i,pinned=i===0;
        tx.objectStore('drafts').put({stamp:row,handoff:pinned?'pending':'done',active:{draft:{text:row},images:[],textFiles:[]},deliveries:{},held:[]},row);
        tx.objectStore('sessions').put({row,at:i,hasDraft:true,pinned,dataPinned:pinned,cancels:[]},row);
        localStorage.setItem('ws.dashboard.draft.regular-'+i,JSON.stringify({text:'regular '+i}));
      }
      localStorage.setItem('ws.dashboard.drafts',JSON.stringify(Array.from({length:50},(_,i)=>'regular-'+i)));
      await new Promise((ok,bad)=>{tx.oncomplete=ok;tx.onabort=()=>bad(tx.error)});db.close();
    });
    const alpha=await f.apply(a,'alpha');await f.save(a);
    let state=await storage(a);
    assert.equal(state.meta.length,50);assert(state.meta.some(v=>v.row==='protected-0'&&v.pinned));
    assert(!state.meta.some(v=>v.row==='protected-1'),'oldest unpinned protected row evicted');
    assert.equal(state.index.length,50);assert(state.index.includes('regular-0'));
    await race(a,'none');await f.remove(a,alpha.key);
    state=await storage(a);assert.equal(state.meta.length,49);assert.equal(state.index.length,50);
    assert(state.meta.some(v=>v.row==='protected-0'&&v.pinned));assert(state.index.includes('regular-0'));
  });
  await fixture('delivery-only late acknowledgement retains independent regular draft and unknown',async f=>{
    let a=await f.open();await f.input(a,'delivery text');await f.save(a);
    await f.apply(a,'alpha');await f.save(a);await a.frame.evaluate(()=>captureRetirement.send());
    await f.sentReady;await a.frame.waitForFunction(()=>captureRetirement.outbox().some(m=>m.paused));
    await f.save(a);
    const delivery=(await a.frame.evaluate(()=>captureRetirement.outbox().map(m=>({id:m.recoveryID}))))[0];
    await a.frame.evaluate(async()=>{
      localStorage.setItem('ws.dashboard.draft.livesession',JSON.stringify({text:'independent regular'}));
      const db=await new Promise((ok,bad)=>{const r=indexedDB.open('ws.dashboard.recovery');r.onsuccess=()=>ok(r.result);r.onerror=()=>bad(r.error)});
      const tx=db.transaction('drafts','readwrite');
      tx.objectStore('drafts').put({stamp:'independent',active:null,removed:[],deliveries:{unknown:{id:'unknown',entryID:'u',state:'unknown',body:{text:'unsent unknown'},back:{text:'unsent unknown'},pics:[],tfiles:[]}}},'livesession');
      await new Promise((ok,bad)=>{tx.oncomplete=ok;tx.onabort=()=>bad(tx.error)});db.close();
    });
    await a.frame.evaluate(id=>captureRetirement.ack(id),delivery.id);await f.save(a);
    const state=await storage(a);
    assert.equal(state.local.text,'independent regular');assert(state.rows[0].deliveries.unknown);
    assert.equal(state.rows[1],null,'delivery-only ACK cleans protection and metadata');
    assert.equal(state.meta.find(v=>v.row==='livesession'),undefined);
    await f.save(a);assert((await storage(a)).rows[0].deliveries.unknown,'late repeated ACK cannot clear unrelated delivery');
  });
  console.log(JSON.stringify({measures,cases:measures.length}));
 }finally{await browser.close();}
})().catch(error=>{console.error(error);process.exitCode=1});
