'use strict';
// Synthetic fixture data only; inspection exports leave production functions intact.
const assert=require('node:assert/strict');
const {chromium}=require(process.env.WS_PLAYWRIGHT_MODULE);
const base=process.argv[2], checks=[];
const hook='window.handoffProbe={ready:()=>draftLoaded,row:()=>draftTransaction(false,null,rid,draftCaptureDB),unsaved:()=>draftUnsaved,failed:()=>draftCaptureReadFailed,draft:readDraft,addFiles,attachTextFileBlob,images:()=>imgs,files:()=>textFiles,outbox:()=>outbox,settled:()=>!draftWrite};';
function check(name,actual,expected){assert.deepEqual(actual,expected,name);checks.push(name);}
(async()=>{
 const browser=await chromium.launch({headless:true});
 try{
  async function fixture(name,run,options={}){
   if(process.env.CAPTURE_HANDOFF_CASE&&!name.includes(process.env.CAPTURE_HANDOFF_CASE))return;
   const context=await browser.newContext({viewport:{width:1440,height:900},locale:'en-US'});
   const errors=[],posts=[],sequence=[],pending=[],windows=[];
   let blockModule=false,bootFault='',outcome='hold',sent;
   const entered=new Promise(resolve=>{sent=resolve;});
   await context.addCookies([{name:'ws_dashboard_lang',value:'en',url:base}]);
   await context.addInitScript(({noLocks})=>{
    window.handoffEvents=[];window.handoffFault='';window.handoffReads=0;window.handoffLeaks=[];
    if(noLocks)Object.defineProperty(navigator,'locks',{value:undefined});
    const transaction=IDBDatabase.prototype.transaction;
    IDBDatabase.prototype.transaction=function(...args){
     if(this.name.startsWith('ws.dashboard.recovery'))window.handoffReads++;
     return transaction.apply(this,args);
    };
    const put=IDBObjectStore.prototype.put,del=IDBObjectStore.prototype.delete;
    IDBObjectStore.prototype.put=function(value,key){
     const db=this.transaction.db.name,tx=this.transaction;
     if(db==='ws.dashboard.recovery.capture'&&key==='livesession'){
      if(window.handoffFault==='protected'||window.handoffFault==='done'&&value.handoff==='done')
       throw new DOMException('Synthetic protected commit failure','QuotaExceededError');
      const event={callback:'protected transaction complete',store:db,phase:value.handoff,states:Object.fromEntries(Object.entries(value.deliveries||{}).map(([id,v])=>[id,v.state])),ids:Object.keys(value.deliveries||{}),claims:Object.values(value.deliveries||{}).map(v=>v.claim||null),held:(value.held||[]).length,complete:value.entryComplete};
      tx.addEventListener('complete',()=>{
       window.handoffEvents.push(event);
       if(window.handoffFault==='edit-after-pending'&&value.handoff==='pending'){
        window.handoffFault='';
        const draft=JSON.parse(localStorage.getItem('ws.dashboard.draft.livesession'));
        localStorage.setItem('ws.dashboard.draft.livesession',JSON.stringify({...draft,text:'independent edit after handoff'}));
       }
      },{once:true});
     }
     const text=JSON.stringify(value);
     if(db==='ws.dashboard.recovery'&&(text.includes('[capture:window]')||text.includes('handoff-private-')))window.handoffLeaks.push('regular IDB');
     return put.call(this,value,key);
    };
    IDBObjectStore.prototype.delete=function(key){
     if(this.transaction.db.name==='ws.dashboard.recovery'&&key==='livesession'&&window.handoffFault==='regular-clear')
      throw new DOMException('Synthetic regular clear failure','QuotaExceededError');
     return del.call(this,key);
    };
    const set=Storage.prototype.setItem;
    Storage.prototype.setItem=function(key,value){
     if(this===localStorage&&key.startsWith('ws.dashboard.draft.')&&(String(value).includes('[capture:window]')||String(value).includes('handoff-private-')))window.handoffLeaks.push('regular projection');
     return set.call(this,key,value);
    };
   },{noLocks:!!options.noLocks});
   await context.route('**/*',async route=>{
    const url=route.request().url();
    if(!url.startsWith(base+'/'))return route.abort();
    if(/\/s\/livesession\/message(?:\?|$)/.test(url)){
     posts.push(route.request().postDataJSON());sequence.push('POST '+posts.length);sent();
     if(outcome==='hold')await new Promise(resolve=>pending.push(resolve));
     sequence.push('response '+outcome);
     if(outcome==='unknown')return route.abort();
     return route.fulfill({json:{id:'20261212T000000.000000001Z-0123abcd'}});
    }
    if(/\/s\/[^/?]+\.js(?:\?.*)?$/.test(url)){
     const response=await route.fetch(),text=await response.text();
     if(!text.includes('  function inlineSend() {'))return route.fulfill({response,body:text});
     const target=bootFault==='regular'?'ws.dashboard.recovery':'ws.dashboard.recovery.capture';
     const prefix=bootFault?'const syntheticOpen=indexedDB.open.bind(indexedDB);indexedDB.open=function(name,...args){const req=syntheticOpen(name,...args);if(name==='+JSON.stringify(target)+')queueMicrotask(()=>req.dispatchEvent(new Event("blocked")));return req;};\n':'';
     return route.fulfill({response,body:prefix+text.replace('  function inlineSend() {',hook+'\n  function inlineSend() {')});
    }
    if(blockModule&&/preview-region-capture.*\.mjs/.test(url))return route.abort();
    return route.continue();
   });
   async function open(page){
    page ||=await context.newPage();page.on('pageerror',e=>errors.push(e.message));
    await page.goto(base+'/s/livesession',{waitUntil:'domcontentloaded'});
    const handle=await page.locator('iframe.sframe.on[src^="/s/livesession?"]').elementHandle(),frame=await handle.contentFrame();
    await frame.waitForFunction(()=>window.handoffProbe?.ready()&&document.getElementById('ctext')?.wsc&&!document.getElementById('grid').inert);
    const w={page,frame};windows.push(w);return w;
   }
   async function input(w,text){await w.frame.evaluate(text=>{
    const c=document.getElementById('ctext');c.value=text;c.setSelectionRange(text.length,text.length);c.dispatchEvent(new Event('input',{bubbles:true}));
   },text);}
   const save=w=>w.frame.evaluate(()=>window.wsSaveSessionDraft());
   async function settle(w){await w.frame.waitForFunction(()=>handoffProbe.settled());}
   async function attach(w){await w.frame.evaluate(async()=>{
    const canvas=document.createElement('canvas');canvas.width=3;canvas.height=2;
    const g=canvas.getContext('2d');g.fillStyle='#1459dd';g.fillRect(0,0,3,2);
    const png=await new Promise(resolve=>canvas.toBlob(resolve,'image/png'));
    handoffProbe.addFiles([new File([png],'ordinary.png',{type:'image/png'})]);
    handoffProbe.attachTextFileBlob(new Blob(['synthetic text file\n'],{type:'text/plain'}),'ordinary.txt');
   });await w.frame.waitForFunction(()=>handoffProbe.images().length===1&&handoffProbe.files().length===1);}
   async function apply(w){await w.frame.evaluate(async()=>{
    const canvas=document.createElement('canvas');canvas.width=3;canvas.height=2;
    const g=canvas.getContext('2d');g.fillStyle='#ff2719';g.fillRect(0,0,3,2);
    const png=await new Promise(resolve=>canvas.toBlob(resolve,'image/png'));
    const c=document.getElementById('ctext');c.focus();c.setSelectionRange(c.value.length,c.value.length);
    const result=await WsComposer.addPreviewRegionCapture({card:'window',rect:{x:1,y:1,width:3,height:2},image:png,raster:'ok',lineage:null,lineageState:'none',note:'handoff-private-note',
     context:{v:1,source:'main',hits:[1],nodes:[{id:1,parent:null,segment:'div.synthetic',text:'handoff-private-context',children:[]}],partial:false,truncated:false}});
    if(!result.ok)throw Error(JSON.stringify(result));
   });}
   async function seed(w,{foreign=false,duplicate=false,queued=true,cancels=true}={}){
    await w.frame.evaluate(async({foreign,duplicate,queued,cancels})=>{
     const req=r=>new Promise((ok,bad)=>{r.onsuccess=()=>ok(r.result);r.onerror=()=>bad(r.error)});
     const canvas=document.createElement('canvas');canvas.width=3;canvas.height=2;
     const g=canvas.getContext('2d');g.fillStyle='#067f25';g.fillRect(0,0,3,2);
     const png=await new Promise(resolve=>canvas.toBlob(resolve,'image/png'));
     const db=await req(indexedDB.open('ws.dashboard.recovery',1)),tx=db.transaction('drafts','readwrite'),store=tx.objectStore('drafts');
     const complete=new Promise((ok,bad)=>{tx.oncomplete=ok;tx.onabort=()=>bad(tx.error)});
     const record=await req(store.get('livesession'))||{active:null,removed:[],deliveries:{}};
     record.stamp='synthetic-regular-stamp';
     const make=(id,state)=>({id,entryID:'synthetic-'+id,state,body:{text:'synthetic '+id},back:{text:'synthetic '+id},pics:[],tfiles:[]});
     record.deliveries={...record.deliveries,unknown:make('unknown','unknown')};
     if(queued)record.deliveries.queued=make('queued','queued');
     if(foreign){
      record.active={draft:{...handoffProbe.draft(),text:'foreign durable [Image #4] [Text #7]',lost:[4],lostTextFiles:[7],textFiles:[{n:7,name:'foreign.txt',bytes:12,lines:1}]},
       images:[{n:4,name:'foreign.png',ref:'',blob:png}],textFiles:[{n:7,name:'foreign.txt',bytes:12,lines:1,blob:new Blob(['foreign text'],{type:'text/plain'})}],mine:[],textMine:[],base:null};
      record.active.projection=JSON.stringify(record.active.draft);
      localStorage.setItem('ws.dashboard.draft.livesession',JSON.stringify({...handoffProbe.draft(),text:'foreign mirror'}));
     }
     store.put(record,'livesession');
     if(cancels)store.put({id:'idb-cancel',payload:{text:'synthetic idb cancel',pics:foreign?[{n:4,blob:png,name:'cancel.png'}]:[]}},['cancel','livesession','idb-cancel']);
     await complete;db.close();
     if(cancels)localStorage.setItem('ws.dashboard.draft-cancel-entry.livesession:local-cancel',JSON.stringify({text:'synthetic local cancel'}));
     if(duplicate){
      const p=await req(indexedDB.open('ws.dashboard.recovery.capture',1)),t=p.transaction('drafts','readwrite');
      const done=new Promise((ok,bad)=>{t.oncomplete=ok;t.onabort=()=>bad(t.error)});
      const existing=await req(t.objectStore('drafts').get('livesession'));
      existing.deliveries={...existing.deliveries,unknown:record.deliveries.unknown};
      existing.stamp='synthetic-protected-duplicate';t.objectStore('drafts').put(existing,'livesession');await done;p.close();
     }
    },{foreign,duplicate,queued,cancels});
   }
   async function snapshot(w){return w.frame.evaluate(async()=>{
    const req=r=>new Promise((ok,bad)=>{r.onsuccess=()=>ok(r.result);r.onerror=()=>bad(r.error)});
    async function read(name){
     const db=await req(indexedDB.open(name,1)),tx=db.transaction('drafts');
     const row=name.endsWith('.capture')?await handoffProbe.row():await req(tx.objectStore('drafts').get('livesession'));
     const journals=await req(db.transaction('drafts').objectStore('drafts').getAll(IDBKeyRange.bound(['cancel','livesession',''],['cancel','livesession',[]],false,true)));
     const sessions=db.objectStoreNames.contains('sessions')?await req(db.transaction('sessions').objectStore('sessions').get('livesession')):null;db.close();
     async function part(p){
      const hash=p.blob?Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256',await p.blob.arrayBuffer())),b=>b.toString(16).padStart(2,'0')).join(''):null;
      return {id:p.id,n:p.n,name:p.name,hash};
     }
     async function active(a){return a?{draft:a.draft,images:await Promise.all((a.images||[]).map(part)),files:await Promise.all((a.textFiles||[]).map(part))}:null;}
     return {stamp:row?.stamp||null,phase:row?.handoff||null,ids:Object.keys(row?.deliveries||{}),held:await Promise.all((row?.held||[]).map(async v=>({...v,active:await active(v.active)}))),
      active:await active(row?.active),supersedes:row?.supersedes,journals:journals.map(j=>j.id),
      journalImages:await Promise.all(journals.map(async j=>({id:j.id,images:await Promise.all((j.payload.pics||[]).map(part))}))),
      sessions,removed:row?.removedDeliveries||[]};
    }
    const [regular,protectedRow]=await Promise.all([read('ws.dashboard.recovery'),read('ws.dashboard.recovery.capture')]);
    return {regular,protected:protectedRow,text:document.getElementById('ctext').value,images:handoffProbe.images().map(p=>({id:p.id,n:p.n,name:p.name})),files:handoffProbe.files().map(p=>({id:p.id,n:p.n,name:p.name})),
     outbox:handoffProbe.outbox().map(m=>({id:m.recoveryID,claim:m.recoveryClaim||null,state:m.recoveryState,paused:m.paused,acked:!!m.acked,conflict:!!m.recoveryConflict})),
     projection:JSON.parse(localStorage.getItem('ws.dashboard.draft.livesession')),events:window.handoffEvents,leaks:window.handoffLeaks};
   });}
   async function resend(w,text='synthetic unknown'){
    const recovered=w.frame.locator('.d-outbox-recovery .d-outbox-row').filter({hasText:text});
    await recovered.getByRole('button',{name:/^(Resend|Send)$/}).click();
    const dialog=w.frame.locator('dialog[open]');
    if(await dialog.count())await dialog.getByRole('button',{name:'Resend',exact:true}).click();
   }
   async function release(response='ack'){outcome=response;pending.splice(0).forEach(done=>done());}
   const first=checks.length;
   try{
    await run({open,input,save,settle,attach,apply,seed,snapshot,resend,release,posts,sequence,entered:()=>entered,blockModule:v=>{blockModule=v;},bootFault:v=>{bootFault=v;}});
    check(name+': no renderer exceptions',errors,[]);
    for(const w of windows)if(!w.page.isClosed()&&!w.frame.isDetached())check(name+': no window envelope in regular storage',(await snapshot(w)).leaks,[]);
    const claims=[];
    for(const w of windows)if(!w.page.isClosed()&&!w.frame.isDetached())claims.push(...(await snapshot(w)).events);
    console.log(JSON.stringify({case:name,assertions:checks.slice(first),posts:posts.length,sequence,claims}));
   }catch(error){
    for(const w of windows)if(!w.page.isClosed()&&!w.frame.isDetached())
     console.log(JSON.stringify({failure:name,snapshot:await snapshot(w)}));
    throw error;
   }finally{await release('unknown');await context.close();}
  }
  await fixture('complete first protected write',async f=>{
   const a=await f.open();await f.input(a,'editor seed');check('seed saved',await f.save(a),true);
   await f.seed(a,{foreign:true});const source=await f.snapshot(a);await f.apply(a);check('entry saves',await f.save(a),true);
   let s=await f.snapshot(a);
   check('first pending includes unobserved unknown and queued',s.events.find(e=>e.phase==='pending').ids.sort(),['queued','unknown']);
   check('regular source cleared',s.regular.ids,[]);check('moved IDs stable',s.protected.ids.sort(),['queued','unknown']);
   check('complete journals transferred',s.protected.journals.sort(),['idb-cancel','local-cancel']);
   check('journal pin index retained',s.protected.sessions.cancels.sort(),['idb-cancel','local-cancel']);
   check('foreign row and mirror held independently',s.protected.held.map(v=>v.active.draft.text).sort(),['foreign durable [Image #4] [Text #7]','foreign mirror']);
   const held=s.protected.held.find(v=>v.active.images.length);
   check('foreign PNG exact bytes preserved',held.active.images[0].hash,source.regular.active.images[0].hash);
   check('foreign text exact bytes preserved',held.active.files[0].hash,source.regular.active.files[0].hash);
   check('foreign attachment numbers preserved',[held.active.images[0].n,held.active.files[0].n],[4,7]);
   check('moved IDB cancel owns exact PNG bytes',s.protected.journalImages.find(j=>j.id==='idb-cancel'),source.regular.journalImages.find(j=>j.id==='idb-cancel'));
   console.log(JSON.stringify({callback:'complete first write bytes',source:[source.regular.active.images[0],source.regular.active.files[0]],
    stored:[held.active.images[0],held.active.files[0]],journal:s.protected.journalImages}));
   const b=await f.open();s=await f.snapshot(b);
   check('unknown and queued restore paused',s.outbox.map(m=>[m.id,m.paused]).sort(),[['queued',true],['unknown',true]]);
   check('reopen never posts',f.posts.length,0);
  },{noLocks:true});
  await fixture('failed first write remains retryable',async f=>{
   const a=await f.open();await f.input(a,'seed');await f.save(a);await f.seed(a,{cancels:false});const before=await f.snapshot(a);
   await a.frame.evaluate(()=>{window.handoffFault='protected';});await f.apply(a);check('first write fails visibly',await f.save(a),false);
   check('live editor is unsaved',await a.frame.evaluate(()=>handoffProbe.unsaved()),true);
   let s=await f.snapshot(a);check('failed first write leaves regular intact',s.regular,before.regular);check('failed first write leaves projection intact',s.projection,before.projection);
   await a.frame.evaluate(()=>{window.handoffFault='';});check('same editor retry succeeds',await f.save(a),true);
   s=await f.snapshot(a);check('retry transfers both deliveries',s.protected.ids.sort(),['queued','unknown']);
  });
  await fixture('case b rich post-clear snapshot',async f=>{
   let a=await f.open();await f.input(a,'attached seed');await f.attach(a);await f.settle(a);check('rich seed saves',await f.save(a),true);
   await a.frame.evaluate(()=>{window.handoffFault='regular-clear';});await f.apply(a);check('clear interruption remains pending',await f.save(a),false);
   let s=await f.snapshot(a);check('pending before renderer loss',s.protected.phase,'pending');check('both PNGs protected before clear',s.protected.active.images.length,2);
   check('accounted ordinary source creates no held draft',s.protected.held.length,0);
   await a.page.close();a=await f.open();s=await f.snapshot(a);
   check('case b completes',s.protected.phase,'done');check('case b creates no false held draft',s.protected.held.length,0);
   check('post-clear regular source absent',s.regular.active,null);check('no regular restoration after clear',s.projection,null);
   check('ordinary PNG restored once',s.images.filter(p=>p.name==='ordinary.png').length,1);check('text file restored once',s.files.filter(p=>p.name==='ordinary.txt').length,1);
   check('case b never posts',f.posts.length,0);
  });
  for(const mode of ['done','edit-after-pending'])await fixture('case c '+mode,async f=>{
   let a=await f.open();await f.input(a,'ambiguous seed');await f.save(a);await f.seed(a,{cancels:false});
   await a.frame.evaluate(mode=>{window.handoffFault=mode;},mode);await f.apply(a);check('interrupted save fails',await f.save(a),false);
   await a.page.close();a=await f.open();const s=await f.snapshot(a);
   check('ambiguous capture held explicitly',s.protected.held.some(v=>v.source==='protected'&&!!v.ambiguity),true);
   check('ambiguous capture never activates',s.protected.active,null);check('recovered IDs deduplicated',s.outbox.map(m=>m.id).sort(),['queued','unknown']);
   check('all recovered deliveries paused',s.outbox.every(m=>m.paused),true);
   if(mode==='edit-after-pending')check('independent edit survives',s.protected.held.some(v=>v.active.draft.text==='independent edit after handoff'),true);
   check('case c never posts',f.posts.length,0);
  });
  for(const queued of [false,true])for(const response of ['ack','unknown'])await fixture('explicit '+(queued?'Send queued ':'Resend unknown ')+response+' with held response',async f=>{
   let a=await f.open();await f.input(a,'claim seed');await f.save(a);await f.seed(a,{cancels:false,queued});
   if(queued)await a.frame.evaluate(async()=>{const req=indexedDB.open('ws.dashboard.recovery',1);const db=await new Promise(ok=>{req.onsuccess=()=>ok(req.result)});const tx=db.transaction('drafts','readwrite'),store=tx.objectStore('drafts'),r=store.get('livesession');r.onsuccess=()=>{const row=r.result;delete row.deliveries.unknown;store.put(row,'livesession')};await new Promise(ok=>{tx.oncomplete=ok});db.close()});
   await f.apply(a);await f.save(a);await a.page.close();
   a=await f.open();const b=await f.open();const label=queued?'synthetic queued':'synthetic unknown';await f.resend(a,label);await f.entered();f.sequence.push('winner POST held');
   let s=await f.snapshot(a),winner=s.outbox[0].id;
   check('successful claim clears live claim latch',s.outbox[0].claim,null);check('winner durable ID replaces original',s.protected.ids,[winner]);
   await f.input(a,s.text+' later edit');check('save while POST unresolved succeeds',await f.save(a),true);f.sequence.push('winner later save');
   const stale=await f.snapshot(b);await f.input(b,stale.text+' stale peer edit');await f.save(b);f.sequence.push('peer stale save');
   check('stale observed ID cannot recreate consumed ID',(await f.snapshot(b)).protected.ids,[winner]);
   await f.input(b,stale.text+' second stale peer edit');await f.save(b);
   check('second stale save cannot recreate consumed ID',(await f.snapshot(b)).protected.ids,[winner]);
   await f.resend(b,label);await f.settle(b);f.sequence.push('competing click settled');check('no losing POST',f.posts.length,1);
   await f.release(response);
   await a.frame.waitForFunction(response=>{const m=handoffProbe.outbox()[0];return response==='ack'?(!m||m.acked):m?.paused;},response);
   await f.save(a);s=await f.snapshot(a);check('ACK clears or unknown preserves exact winner',s.protected.ids,response==='ack'?[]:[winner]);
   const c=await f.open();check('settled reopen has no duplicate',(await f.snapshot(c)).outbox.filter(m=>!m.acked).map(m=>m.id),response==='ack'?[]:[winner]);
  });
  for(const duplicate of [false,true])for(const action of ['resend','discard'])await fixture('combined '+action+' duplicate='+duplicate,async f=>{
   let a=await f.open();await f.input(a,'protected editor');await f.save(a);await f.apply(a);await f.save(a);await f.seed(a,{duplicate,queued:true,cancels:false});await a.page.close();
   a=await f.open();const b=await f.open();let s=await f.snapshot(a);check('combined load deduplicates IDs',s.outbox.map(m=>m.id).sort(),['queued','unknown']);
   if(action==='resend'){
    await f.resend(a);await f.entered();check('claim clears actual regular owner',(await f.snapshot(a)).regular.ids,['queued']);check('one claimant posts',f.posts.length,1);
    await f.resend(b);await f.settle(b);check('competing combined claim never posts',f.posts.length,1);
    await f.release('ack');await a.frame.waitForFunction(()=>handoffProbe.outbox().some(m=>m.acked));await f.save(a);
   }else{
    await a.frame.locator('.d-outbox-recovery .d-outbox-row').filter({hasText:'synthetic unknown'}).getByRole('button',{name:'Discard'}).click();await f.save(a);
    check('discard clears actual regular owner',(await f.snapshot(a)).regular.ids,['queued']);
   }
   const stale=await f.snapshot(b);await f.input(b,stale.text+' peer edit');await f.save(b);
   await f.input(b,stale.text+' second peer edit');await f.save(b);
   check('second combined stale save keeps actual regular IDs',(await f.snapshot(b)).regular.ids,['queued']);
   const c=await f.open();s=await f.snapshot(c);
   check('consumed combined ID cannot resurrect',s.outbox.filter(m=>!m.acked).map(m=>m.id),['queued']);
   check('unrelated queued stays regular',s.regular.ids,['queued']);check('protected editor survives',s.protected.active.draft.capsules.some(r=>r.payload?.capture?.card==='window'),true);
  });
  await fixture('failed Resend persistence retries same claim and ID',async f=>{
   let a=await f.open();await f.input(a,'claim retry');await f.save(a);await f.seed(a,{queued:false,cancels:false});await f.apply(a);await f.save(a);await a.page.close();a=await f.open();
   await a.frame.evaluate(()=>{window.handoffFault='protected';});await f.resend(a);await a.frame.waitForFunction(()=>{const m=handoffProbe.outbox()[0];return m?.paused&&m.recoveryClaim==='unknown'&&handoffProbe.unsaved()&&handoffProbe.settled();});
   let s=await f.snapshot(a),proposed=s.outbox[0].id;check('failed claim retains original claim',s.outbox[0].claim,'unknown');check('failed claim preserves durable original',s.protected.ids,['unknown']);check('failed persistence never posts',f.posts.length,0);
   await f.settle(a);
   await a.frame.evaluate(()=>{window.handoffFault='';});
   check('ordinary autosave can acquire paused claim',await f.save(a),true);
   console.log(JSON.stringify({callback:'acquired paused retry before click',snapshot:await f.snapshot(a)}));
   await f.resend(a);await f.entered();s=await f.snapshot(a);check('retry never mints different delivery',s.protected.ids,[proposed]);check('retry consumes once',s.outbox[0].claim,null);
   await f.release('unknown');await a.frame.waitForFunction(()=>{const m=handoffProbe.outbox()[0];return m?.paused&&m.sent;});await f.save(a);check('failed response retains winner',(await f.snapshot(a)).protected.ids,[proposed]);
  });
  await fixture('stale acquired unsent retry checks ownership after cached autosave',async f=>{
   let a=await f.open();await f.input(a,'cached claim retry');await f.save(a);await f.seed(a,{queued:false,cancels:false});
   await f.apply(a);await f.save(a);await a.page.close();a=await f.open();
   await a.frame.evaluate(()=>{window.handoffFault='protected';});await f.resend(a);
   await a.frame.waitForFunction(()=>{const m=handoffProbe.outbox()[0];return m?.paused&&m.recoveryClaim==='unknown'&&handoffProbe.unsaved()&&handoffProbe.settled();});await f.settle(a);
   check('failed cached claim never posted',f.posts.length,0);
   const proposed=(await f.snapshot(a)).outbox[0].id;
   await a.frame.evaluate(()=>{window.handoffFault='';});check('paused claim acquired by autosave',await f.save(a),true);
   const current=await f.snapshot(a);await f.input(a,current.text+' ordinary edit');check('later ordinary save succeeds',await f.save(a),true);
   const clean=await a.frame.evaluate(async()=>{const before=window.handoffReads;const saved=await wsSaveSessionDraft();return {saved,reads:window.handoffReads-before};});
   check('unchanged unrelated autosave remains read and write free',clean,{saved:true,reads:0});
   const b=await f.open();
   await b.frame.locator('.d-outbox-recovery .d-outbox-row').filter({hasText:'synthetic unknown'}).getByRole('button',{name:'Discard'}).click();await f.save(b);
   check('peer consumed proposed ID',(await f.snapshot(b)).protected.ids,[]);
   await f.resend(a);
   await a.frame.waitForFunction(id=>!handoffProbe.outbox().some(m=>m.recoveryID===id)&&handoffProbe.settled(),proposed);
   check('losing acquired attempt fully removed',(await f.snapshot(a)).outbox,[]);
   check('stale acquired ID never posts',f.posts.length,0);
   check('stale acquired ID cannot be recreated',(await f.snapshot(a)).protected.ids,[]);
   f.sequence.push('autosave acquired '+proposed,'later edit cached','peer discard','stale click rejected before POST');
  });
  await fixture('bootstrap transient protected open retries without losing protected content',async f=>{
   let a=await f.open();await f.input(a,'bootstrap seed');await f.save(a);await f.seed(a,{cancels:false});await f.apply(a);await f.save(a);
   const before=(await f.snapshot(a)).protected;await a.page.close();f.bootFault('protected');
   a=await f.open();check('retry clears protected read failure',await a.frame.evaluate(()=>handoffProbe.failed()),false);
   await f.input(a,'independent live edit');check('retried protected commit succeeds',await f.save(a),true);
   const after=await f.snapshot(a),versions=[after.protected.active,...after.protected.held.map(v=>v.active)].filter(Boolean);
   check('retry keeps existing protected PNG',versions.some(v=>v.images.some(p=>p.hash===before.active.images[0].hash)),true);
   check('retry keeps protected deliveries',after.protected.ids.sort(),before.ids.sort());
   check('retry creates no regular overwrite',after.projection,null);check('retry never posts',f.posts.length,0);
  });
  for(const failure of ['module','regular'])await fixture('bootstrap failure '+failure,async f=>{
   let a=await f.open();await f.input(a,'bootstrap seed');await f.save(a);await f.seed(a,{cancels:false});await f.apply(a);await f.save(a);
   const before=(await f.snapshot(a)).protected;await a.page.close();if(failure==='module')f.blockModule(true);else f.bootFault(failure);
   a=await f.open();check('classification failure visible',await a.frame.evaluate(()=>handoffProbe.failed()),true);await f.input(a,'independent live edit');check('unproven owner cannot save',await f.save(a),false);
   check('failed bootstrap preserves protected row',(await f.snapshot(a)).protected,before);
   if((await f.snapshot(a)).outbox.some(m=>m.id==='queued')){await f.resend(a,'synthetic queued');await f.settle(a);}
   check('unproven queued transport cannot POST',f.posts.length,0);
  });
 }finally{await browser.close();}
 console.log(JSON.stringify({summary:'capture-handoff: passed',assertions:checks.length}));
})().catch(error=>{console.error(error);process.exitCode=1;});
