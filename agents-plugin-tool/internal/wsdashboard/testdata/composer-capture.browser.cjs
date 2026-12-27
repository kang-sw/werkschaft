const assert = require('node:assert/strict');
const fixtures = require('../../wsinbox/testdata/capture-envelope.json');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const tab = await browser.newPage({ viewport: { width: 980, height: 900 } });
    const errors = [];
    if (process.argv[3] === 'badge_history') {
      let holdHistory = true;
      // The optimistic bubble is built on ACK. Hold stream hydration until
      // reload so the client bubble remains the interaction target.
      tab.resumeCaptureStream = () => { holdHistory = false; };
      await tab.routeWebSocket('**/*', socket => {
        const server = socket.connectToServer();
        server.onMessage(data => { if (!holdHistory) socket.send(data); });
      });
    }
    tab.on('pageerror', e => errors.push(e.message));
    // Exercise the complete production bundle; only expose closure state to the fixture.
    const hooks = [
      'window.captureTest = {',
      ' inlineSend, captureBlock, boundedCapture, syncMarkers, readDraft, restoreDraft, restoreHeld, savedImage,',
      ' hasWindowCapture, returnedWindowCaptureSlots, serializeTextRefs, selectionBlock,',
      ' protectionReady: windowCaptureProtectionReady,',
      ' withoutProtection: function (action) { var original=windowCaptureProtectionReady; windowCaptureProtectionReady=function () { return false; }; try { return action(); } finally { windowCaptureProtectionReady=original; } },',
      ' protectedRow: function () { return draftTransaction(false,null,rid,draftCaptureDB); },',
      ' setImageSeq: function (n) { imgSeq = n; },',
      ' imageState: function () { return imgs.map(function (p) { return {n:p.n,ref:p.ref,blob:!!p.blob}; }); },',
      ' sendNow: sendMessageNow, command: function (value) { cmdSel = value; },',
      ' queued: function () { return outbox.length; },',
      ' textNumbers: function () { return textRefs.map(function (r) { return r.n; }); },',
      ' textFileCount: function () { return textFiles.length; },',
      ' images: function () { return imgs.map(function (p) { return {n:p.n,name:p.name}; }); },',
      ' addWindow: function (blob) { var result=addPreviewRegionCapture({card:"window",rect:{x:1,y:2,width:20,height:30},image:blob,raster:"ok",lineage:null,lineageState:"none",note:"private window note",context:{v:1,source:"main",hits:[1],nodes:[{id:1,parent:null,segment:"button#private-window-dom",children:[]}],partial:false,truncated:false}}); if (!result.ok) throw new Error("Window fixture Apply refused: "+result.reason); return inlineRows("capture").find(function (r) { return r.key===result.key; }); },',
      ' draftReady: function () { return draftLoaded; },',
      ' loadCaptureModule: function () { return captureModule(); },',
      ' setSession: function (s) { rid = s; },',
      ' clear: function () { holdSync=true; imgs.forEach(release); Object.keys(imgTrash).forEach(function(k){release(imgTrash[k]);}); imgs=[]; imgTrash={}; ctext.value=""; bselections=[]; imgSeq=0; textRefs=[]; textFiles=[]; txtSeq=0; cmdSel=null; holdSync=false; renderImgs(); },',
      ' snapshot: function () { return {d:JSON.parse(JSON.stringify(readDraft())),images:imgs.map(savedImage)}; },',
      ' restore: function (saved) { this.clear(); holdSync=true; try {restoreDraft(saved.d,saved.images);} finally {holdSync=false;} syncMarkers(); renderImgs(); },',
      ' refSnapshot: function () { var saved=readDraft(),n=imgs[0].n; saved.refs=[{n:n,name:"saved capture",ref:"0123456789abcdef-1.png"}]; saved.lost=[]; return {d:saved,images:[]}; }',
      '};'
    ].join('\n');
    const expose = async route => {
      const response = await route.fetch();
      let body = await response.text();
      if (body.includes('  function inlineSend() {')) body=body.replace('  function inlineSend() {',hooks+'\n  function inlineSend() {');
      await route.fulfill({ response, body });
    };
    await tab.route(/\/s\/[^/?]+\.js(?:\?.*)?$/, expose);
    await tab.goto(process.argv[2] + '/s/livesession');
    const handle = await tab.locator('iframe.sframe.on[src^="/s/livesession?"]').elementHandle();
    const page = await handle.contentFrame();
    await page.waitForFunction(() => window.captureTest && captureTest.draftReady());
    // This leaf reuses one composer for many independent edits. Drain the real
    // async writer before changing its closure state for the next case, as
    // session navigation does, rather than racing earlier synthetic clears.
    const evaluate=page.evaluate.bind(page);
    page.evaluate=async (...args) => {
      await evaluate(() => wsSaveSessionDraft());
      return evaluate(...args);
    };
    assert.equal(await page.evaluate(() => captureTest.protectionReady()),true,'positive cases use the production protected-store gate');
    await page.evaluate(() => {
      window.ctext = document.getElementById('ctext');
      window.addCapture = (extra = {}) => {
        const bytes = Uint8Array.from(atob('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=='), c => c.charCodeAt(0));
        return WsComposer.addPreviewRegionCapture(Object.assign({
          path:'/proj/view.html', card:'frame', rect:{x:4,y:8,width:40,height:30},
          image:new Blob([bytes],{type:'image/png'}), raster:'ok',
          lineage:{chain:['html','body','main'],target:'button#save.primary',text:'Save changes'},
          lineageState:'ok', note:'  Please fix\r\nthis  '
        },extra));
      };
      captureTest.clear();
    });
    assert.deepEqual(await page.evaluate(async () => {
      const bytes=Uint8Array.from(atob('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=='),c=>c.charCodeAt(0));
      window.capturePngBlob=new Blob([bytes],{type:'image/png'});
      const bitmap=await createImageBitmap(capturePngBlob);
      const size={width:bitmap.width,height:bitmap.height}; bitmap.close(); return size;
    }),{width:1,height:1},'the PNG fixture decodes to real pixels');
    const scenario = process.argv[3] || 'composer';
    if (scenario === 'smart_paste') {
      await require('./composer-capture-smart-paste.cjs')(tab, page);
      assert.deepEqual(errors, []);
      console.log('PASS ' + scenario);
      return;
    }
    if (scenario !== 'composer') {
      await envelopeScenario(tab, page, scenario);
      assert.deepEqual(errors, []);
      console.log('PASS ' + scenario);
      return;
    }
    assert.deepEqual(await page.evaluate(() => {
      captureTest.setSession(''); const result=addCapture(); captureTest.setSession('livesession'); return result;
    }), {ok:false,reason:'no-session'});
    for (const invalid of [{path:'relative.html'},{rect:{x:1.5,y:0,width:2,height:3}},{card:'text'},{note:null},{image:'bytes'}]) {
      assert.deepEqual(await page.evaluate(x => addCapture(x), invalid), {ok:false,reason:'invalid'});
    }
    let state = await page.evaluate(() => {
      ctext.value='before after'; ctext.focus(); ctext.setSelectionRange(7,7);
      window.captureKey=addCapture().key;
      ctext.wsc.insertCapsule('mention',{anchor:'{{p1}}',label:'p1 · sibling',mention:{topic:'review',text:'sibling'}});
      captureTest.syncMarkers();
      return {raw:ctext.value,rows:ctext.wsc.snapshot(),images:captureTest.images(),
        badges:Array.from(ctext.wsc.editor.querySelectorAll('.wsc-capsule'),n=>[n.dataset.wscKind,n.textContent]),
        first:captureTest.inlineSend(),second:captureTest.inlineSend()};
    });
    assert.equal(state.rows.length,2); assert.equal(state.images.length,1);
    assert(!state.raw.includes('[Image #'),'capture owns its image without visible markers');
    assert(state.badges[0][1].includes('view.html · 40×30'));
    assert(state.raw.startsWith('before ')); assert(state.raw.endsWith('after'));
    assert.equal(state.badges[0][0],'capture'); assert.equal(state.badges[1][0],'mention');
    assert.deepEqual(state.first,state.second,'identical input serializes byte-identically');
    assert.equal((state.first.text.match(/ image="1"/g)||[]).length,1);
    assert.equal(state.first.text,'before \n\n<ws:capture path="/proj/view.html" card="frame" rect="4,8,40x30" raster="attached" image="1" lineage-state="ok">\n<ws:dom untrusted="page-data" method="center" incomplete="true">\n<ws:context>html &gt; body &gt; main</ws:context>\n<ws:item selector="button#save.primary">Save changes</ws:item>\n</ws:dom>\n<ws:note>Please fix\nthis</ws:note>\n</ws:capture>\n\n {{p1}} after');
    assert.equal(state.first.mentions[0].text,'sibling');

    await page.locator('.wsc-capture-label').click();
    await page.locator('.bpc-pop[data-kind="capture-note"]').waitFor({state:'visible'});
    assert.equal(await page.locator('.bpc-content .capture-note-chips > span').count(),2);
    assert.equal(await page.locator('.bpc-content img').count(),1);
    assert.equal(await page.locator('.bpc-content .capture-note-lineage').count(),1);
    assert.equal(await page.locator('.bpc-flow .wsc-editor').count(),0);
    assert.deepEqual(await page.evaluate(() => {
      const ta=document.querySelector('.bpc-input'),dt=new DataTransfer();
      dt.items.add(new File(['png'],'paste.png',{type:'image/png'}));
      ta.dispatchEvent(new ClipboardEvent('paste',{bubbles:true,cancelable:true,clipboardData:dt}));
      const drop=new Event('drop',{bubbles:true,cancelable:true}); Object.defineProperty(drop,'dataTransfer',{value:dt});
      document.querySelector('.bpc-pop').dispatchEvent(drop);
      return {text:ta.value,images:captureTest.images().length,capsules:!!ta.wsc,rich:!!ta.wsInput};
    }), {text:'Please fix\nthis',images:1,capsules:false,rich:false});
    await page.locator('.bpc-input').fill('edited note');
    await page.locator('.bpc-input').press('Control+Enter');
    assert.equal(await page.evaluate(() => ctext.wsc.snapshot()[0].payload.capture.note),'edited note');

    // Caller Node identity is preserved; close handles never apply or cancel twice.
    state = await page.evaluate(() => {
      window.noteResults=[];
      const content=document.createElement('div'); content.id='capture-custom-content'; content.textContent='custom chips';
      const handle=WsComposer.openCaptureNote({key:'custom',title:'custom',content,value:'draft',
        anchorRect:{left:10,right:90,top:10,bottom:30,width:80,height:20},
        onApply:s=>noteResults.push(['apply',s]),onCancel:r=>noteResults.push(['cancel',r])});
      const same=document.querySelector('.bpc-content').firstChild===content;
      const order=Array.from(document.querySelector('.bpc-pop').children,n=>n.className);
      handle.close('caller-close'); handle.close('twice');
      return {same,order,results:noteResults};
    });
    assert(state.same); assert(state.order.indexOf('bpc-content')>state.order.indexOf('bpc-quote'));
    assert(state.order.indexOf('bpc-content')<state.order.indexOf('bpc-body'));
    assert.deepEqual(state.results,[['cancel','caller-close']]);
    await page.evaluate(() => WsComposer.openCaptureNote({key:'escape',value:'x',onCancel:r=>noteResults.push(['cancel',r])}));
    await page.locator('.bpc-input').press('Escape');
    assert.deepEqual(await page.evaluate(() => noteResults.at(-1)),['cancel','escape']);
    await page.evaluate(() => {
      WsComposer.openCaptureNote({key:'switched',value:'x',onCancel:r=>noteResults.push(['cancel',r])});
      BoardPopupComposer.shared().open({key:'topic:review',kind:'topic',value:'old target'});
    });
    assert.deepEqual(await page.evaluate(() => noteResults.at(-1)),['cancel','switch']);
    assert.equal(await page.locator('.bpc-content').count(),0,'legacy targets have no added content node');
    assert.deepEqual(await page.locator('.bpc-pop').evaluate(n=>Array.from(n.children,c=>c.className)),
      ['bpc-head','bpc-quote','bpc-body','bpc-foot'],'legacy popup child order unchanged');
    await page.evaluate(() => BoardPopupComposer.shared().close());

    await page.evaluate(() => { window.savedCapture=captureTest.snapshot(); captureTest.restore(savedCapture); captureTest.syncMarkers(); });
    state=await page.evaluate(() => ({images:captureTest.images(),raw:ctext.value,rows:ctext.wsc.snapshot()}));
    assert.equal(state.images.length,1); assert.equal(state.rows[0].payload.capture.image,1); assert(!state.raw.includes('[Image #'));
    await page.evaluate(() => { window.savedRef=captureTest.refSnapshot(); captureTest.restore(savedRef); captureTest.syncMarkers(); });
    assert.equal(await page.evaluate(() => captureTest.images().length),1,'uploaded ref remains named by capsule');
    assert.equal(await page.evaluate(() => ctext.value.includes('[Image #')),false);
    await page.evaluate(() => captureTest.restore(savedCapture));
    state = await page.evaluate(() => {
      captureTest.clear(); addCapture({path:'/proj/current.html'});
      captureTest.restoreHeld([{sentAt:Date.now(),text:'',images:['0123456789abcdef-1.png'],nums:[1],
        inline:{text:savedCapture.d.text,capsules:savedCapture.d.capsules,selections:[]}}]);
      captureTest.syncMarkers();
      return {images:captureTest.images(),raw:ctext.value,captures:ctext.wsc.snapshot().filter(r=>r.kind==='capture').map(r=>r.payload.capture.image)};
    });
    assert.equal(state.images.length,2); assert.deepEqual(state.captures,[2,1]);
    assert(!state.raw.includes('[Image #'),'held restore renumbers capsule links without adding visible markers');
    await page.evaluate(() => captureTest.restore(savedCapture));

    await page.locator('#cimgs .unimg').click();
    await page.evaluate(() => { captureTest.syncMarkers(); captureTest.syncMarkers(); });
    state=await page.evaluate(() => ({images:captureTest.images(),capture:ctext.wsc.snapshot()[0].payload.capture,text:captureTest.inlineSend().text}));
    assert.equal(state.images.length,0); assert.equal(state.capture.image,null); assert.equal(state.capture.raster,'image-removed');
    assert.equal(state.capture.note,'edited note'); assert(state.text.includes('raster="image-removed"'));
    await page.locator('.wsc-capture-label').click();
    assert.equal(await page.locator('.capture-note-fallback').count(),1);
    await page.locator('.bpc-input').press('Escape');

    for (const action of ['Backspace','Delete','cut','remove']) {
      await page.evaluate(() => { captureTest.clear(); addCapture(); const r=ctext.wsc.snapshot()[0]; ctext.focus(); ctext.setSelectionRange(r.end,r.end); });
      if(action==='remove') await page.locator('.wsc-capture-remove').click();
      else if(action==='cut') await page.evaluate(() => {
        const r=ctext.wsc.snapshot()[0]; ctext.setSelectionRange(r.start,r.end);
        ctext.wsc.editor.dispatchEvent(new ClipboardEvent('cut',{clipboardData:new DataTransfer(),bubbles:true,cancelable:true}));
      });
      else {
        if(action==='Delete') await page.evaluate(() => { const r=ctext.wsc.snapshot()[0]; ctext.setSelectionRange(r.start,r.start); });
        await tab.keyboard.press(action);
      }
      await page.evaluate(() => captureTest.syncMarkers());
      assert.equal(await page.evaluate(() => captureTest.images().length),0,action+' drops image');
      assert.equal(await page.locator('.wsc-capture').count(),0,action+' removes capsule');
    }
    // Actual shared editor + production ownership/listeners, using only DataTransfer.
    await page.evaluate(() => {
      window.clipboardMime='application/x-wsc-capsules+json';
      window.clipboardEvent=(field,type,dt) => {
        const event=new ClipboardEvent(type,{clipboardData:dt,bubbles:true,cancelable:true});
        field.wsc.editor.dispatchEvent(event);
        return event.defaultPrevented;
      };
      window.addWindow=() => captureTest.addWindow(new Blob([Uint8Array.from(atob('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=='),c=>c.charCodeAt(0))],{type:'image/png'}));
      window.clipboardNotices=[];
      window.originalToast=WsToast.show;
      WsToast.show=(text,opts)=>{clipboardNotices.push({text,kind:opts.kind});};
      captureTest.clear(); ctext.value='ordinary before '; ctext.focus(); ctext.setSelectionRange(ctext.value.length,ctext.value.length);
      window.windowRow=addWindow();
      // Keep the original adversarial marker/plain clipboard inputs after a
      // real gated Apply has established the capsule and its PNG ownership.
      windowRow=ctext.wsc.upsert('capture',windowRow.key,{...windowRow.payload,
        anchor:'[capture:private-window-marker]',plain:'private flattened window note'});
      window.windowSource=captureTest.snapshot();
      ctext.setSelectionRange(windowRow.start,windowRow.end);
      window.windowCopy=new DataTransfer();
    });
    state=await page.evaluate(() => ({
      prevented:clipboardEvent(ctext,'copy',windowCopy),
      plain:windowCopy.getData('text/plain'),rich:windowCopy.getData(clipboardMime),
      imageSame:captureTest.snapshot().images[0].blob===windowSource.images[0].blob
    }));
    assert.deepEqual(state,{prevented:true,plain:'[capture:window]',rich:'',imageSame:true});
    state=await page.evaluate(() => {
      ctext.setSelectionRange(0,ctext.value.length);
      const dt=new DataTransfer(); dt.setData('text/plain','unchanged clipboard');
      const prevented=clipboardEvent(ctext,'cut',dt);
      const now=captureTest.snapshot();
      return {prevented,text:ctext.value,rows:ctext.wsc.snapshot(),images:now.images.map(i=>i.n),
        imageSame:now.images[0].blob===windowSource.images[0].blob,
        source:windowSource.d,clipboard:dt.getData('text/plain'),notice:clipboardNotices.at(-1)};
    });
    assert(state.prevented); assert.equal(state.text,state.source.text);
    assert.deepEqual(state.rows,state.source.capsules);
    assert.deepEqual(state.images,[1]); assert(state.imageSame);
    assert.equal(state.clipboard,'unchanged clipboard');
    assert.deepEqual(state.notice,{text:'Window captures cannot be cut because their images cannot follow. The original capture was kept.',kind:'warn'});
    // Mixed selection keeps ordinary text and other kinds rich, with corrected offsets.
    state=await page.evaluate(() => {
      ctext.setSelectionRange(ctext.value.length,ctext.value.length);
      addCapture({path:'/proj/mixed.html',note:'frame remains rich'});
      ctext.wsc.insertCapsule('mention',{anchor:'{{p2}}',plain:'mention plain',label:'p2',mention:{topic:'review',text:'sibling'}});
      ctext.setSelectionRange(0,ctext.value.length);
      window.mixedCopy=new DataTransfer(); clipboardEvent(ctext,'copy',mixedCopy);
      const rich=JSON.parse(mixedCopy.getData(clipboardMime));
      return {plain:mixedCopy.getData('text/plain'),rich,valid:WsCapsules.valid(rich.text,rich.ranges).length};
    });
    assert(state.plain.startsWith('ordinary before [capture:window]'));
    assert.deepEqual(state.rich.ranges.map(r=>r.kind),['capture','mention']);
    assert.equal(state.rich.ranges[0].payload.capture.card,'frame');
    assert.equal(state.rich.ranges[0].payload.capture.note,'frame remains rich');
    assert.equal(state.valid,2);
    assert(!JSON.stringify(state).includes('private'),'neither marker nor nested metadata reaches clipboard');
    state=await page.evaluate(() => {
      const note=document.createElement('textarea'); document.body.appendChild(note); WsCapsules.attach(note); note.focus();
      clipboardEvent(note,'paste',mixedCopy);
      const rows=note.wsc.snapshot(); note.wsc.editor.remove(); note.remove();
      return {text:note.value,rows};
    });
    assert(state.text.includes('[capture:window]'));
    assert.deepEqual(state.rows.map(r=>r.kind),['capture','mention']);
    assert.equal(state.rows[0].payload.capture.card,'frame','another editor gets only old richness');
    // Raw incoming rich data cannot borrow an occupied image number, replace a
    // selected capsule, or let the earlier field listener attach another PNG.
    for (const selected of ['caret','capsule','image-marker','raw']) {
      state=await page.evaluate(selected => {
        captureTest.clear(); addCapture({note:'unrelated original frame'});
        if(selected==='image-marker') ctext.value+='[Image #1]';
        ctext.focus();
        const row=ctext.wsc.snapshot()[0];
        ctext.setSelectionRange(selected==='caret'?ctext.value.length:selected==='image-marker'?row.end:row.start,
          selected==='capsule'||selected==='raw'?row.end:ctext.value.length);
        if(selected==='raw') ctext.wsc.editor.dispatchEvent(new KeyboardEvent('keydown',{key:'V',code:'KeyV',ctrlKey:true,shiftKey:true,bubbles:true,cancelable:true}));
        const before=captureTest.snapshot(),dt=new DataTransfer();
        const incoming={...windowRow,start:0,end:windowRow.payload.anchor.length};
        dt.setData(clipboardMime,JSON.stringify({text:incoming.payload.anchor,ranges:[incoming]}));
        dt.setData('text/plain','private flattened window note');
        if(selected!=='caret') dt.items.add(new File(['unrelated bytes'],'unrelated.png',{type:'image/png'}));
        let forwarded=0; const count=()=>forwarded++;
        ctext.addEventListener('paste',count);
        const prevented=clipboardEvent(ctext,'paste',dt);
        ctext.removeEventListener('paste',count);
        const now=captureTest.snapshot();
        return {prevented,forwarded,before:before.d,after:now.d,
          images:now.images.map(i=>i.n),imageSame:now.images[0].blob===before.images[0].blob,notice:clipboardNotices.at(-1)};
      },selected);
      assert(state.prevented); assert.equal(state.forwarded,0,selected+' rejects before forwarding');
      assert.deepEqual(state.after,state.before,selected+' preserves text and capsules');
      assert.deepEqual(state.images,[1]); assert(state.imageSame,selected+' preserves unrelated PNG');
      assert.deepEqual(state.notice,{text:'This window capture cannot be pasted with its image. Nothing was replaced.',kind:'warn'});
    }
    state=await page.evaluate(() => {
      const note=document.createElement('textarea'); note.value='existing note';
      document.body.appendChild(note); WsCapsules.attach(note); note.focus(); note.setSelectionRange(0,note.value.length);
      const dt=new DataTransfer(),incoming={...windowRow,start:0,end:windowRow.payload.anchor.length};
      dt.setData(clipboardMime,JSON.stringify({text:incoming.payload.anchor,ranges:[incoming]}));
      dt.setData('text/plain','private flattened window note');
      const prevented=clipboardEvent(note,'paste',dt),result={prevented,text:note.value,rows:note.wsc.snapshot()};
      note.wsc.editor.remove(); note.remove(); return result;
    });
    assert.deepEqual(state,{prevented:true,text:'existing note',rows:[]},'another note cannot import window identity or metadata');
    // Window delete and explicit removal retain the same ownership cleanup as frames.
    for (const action of ['Backspace','Delete','remove']) {
      await page.evaluate(action => {
        captureTest.clear(); const row=addWindow(); ctext.focus();
        const at=action==='Delete'?row.start:row.end; ctext.setSelectionRange(at,at);
      },action);
      if(action==='remove') await page.locator('.wsc-capture-remove').click();
      else await tab.keyboard.press(action);
      assert.equal(await page.evaluate(()=>captureTest.images().length),0,action+' detaches window PNG');
      assert.equal(await page.locator('.wsc-capture').count(),0);
    }
    // An ordinary old frame still copies/pastes rich metadata and cuts its PNG.
    state=await page.evaluate(() => {
      captureTest.clear(); ctext.value='ordinary old '; addCapture({note:'old frame copy'});
      ctext.focus(); ctext.setSelectionRange(0,ctext.value.length);
      const before=ctext.wsc.snapshot(),dt=new DataTransfer();
      clipboardEvent(ctext,'copy',dt);
      const copy=JSON.parse(dt.getData(clipboardMime));
      clipboardEvent(ctext,'cut',dt);
      const empty={text:ctext.value,images:captureTest.images().length,rows:ctext.wsc.snapshot().length};
      clipboardEvent(ctext,'paste',dt);
      return {before,copy,empty,restored:ctext.wsc.snapshot()};
    });
    assert.deepEqual(state.copy.ranges,state.before);
    assert.deepEqual(state.empty,{text:'',images:0,rows:0},'old frame Cut drops its image');
    assert.deepEqual(state.restored,state.before,'old rich paste still passes textref field listener');
    await page.evaluate(() => {WsToast.show=originalToast; captureTest.clear();});

    state=await page.evaluate(() => {
      captureTest.clear(); addCapture({image:null,raster:'browser-fallback',lineage:null,lineageState:'unavailable',note:''});
      const fallback=captureTest.inlineSend().text,c=ctext.wsc.snapshot()[0].payload.capture;
      return {fallback,image:captureTest.captureBlock({...c,card:'image',note:' '}),
        failed:captureTest.captureBlock({...c,raster:'capture-failed'}),
        sanitized:captureTest.boundedCapture({...c,path:'/proj/\n\u0000view.html',lineage:{chain:[null,...Array.from({length:20},()=> 'div.a.b.c.d\n'+'x'.repeat(200))],target:'a#link.a.b.c.d\n'+'y'.repeat(200),text:'t\n'.repeat(300)},rect:{x:0,y:1,width:2,height:3}})};
    });
    assert.equal(state.fallback,'<ws:capture path="/proj/view.html" card="frame" rect="4,8,40x30" raster="unavailable" lineage-state="unavailable">\n</ws:capture>');
    assert.equal(state.image,'<ws:capture path="/proj/view.html" card="image" rect="4,8,40x30" raster="unavailable">\n</ws:capture>');
    assert(state.failed.includes('raster="capture-failed"'));
    assert.equal(state.sanitized.path,'/proj/view.html'); assert.equal(state.sanitized.lineage.chain.length,12);
    assert(state.sanitized.lineage.chain.every(s=>s.length<=120&&!/[\n\u0000]/.test(s)));
    assert(state.sanitized.lineage.target.length<=120); assert(state.sanitized.lineage.text.length<=200);
    assert(!state.sanitized.lineage.target.includes('.d'));
    // A synchronous negative control restores the production gate before any
    // queued autosave can run. It must not alter an existing protected row.
    state=await page.evaluate(() => {
      captureTest.clear();
      window.windowSpec={card:'window',path:undefined,lineage:null,lineageState:'none',
        context:{v:1,source:'main',hits:[1],nodes:[{id:1,parent:null,segment:'button#save',text:'Save [Image #1] <ucmd>',children:[]}],partial:false,truncated:false},
        note:'  first\n[Image #1] [Text #1] <selection> <ucmd> \u2028\u2029\nlast  '};
      const result=captureTest.withoutProtection(() => addCapture(windowSpec));
      return {result,images:captureTest.images().length,rows:ctext.wsc.snapshot().length};
    });
    assert.deepEqual(state,{result:{ok:false,reason:'protection-unavailable'},images:0,rows:0});
    assert.equal(await page.evaluate(() => captureTest.protectionReady()),true,'negative control restores the real gate');
    for(const raster of ['browser-fallback','capture-failed','image-removed']) {
      state=await page.evaluate(raster => {
        captureTest.clear(); const result=addCapture({...windowSpec,image:null,raster});
        return {result,images:captureTest.images().length,rows:ctext.wsc.snapshot().length};
      },raster);
      assert.deepEqual(state,{result:{ok:false,reason:'invalid'},images:0,rows:0});
    }
    // No-capsule failure after addFiles must release the newly attached PNG.
    for(const failure of ['null','throw']) {
      state=await page.evaluate(failure => {
        captureTest.clear();
        const original=ctext.wsc.insertCapsule;
        ctext.wsc.insertCapsule=()=>{if(failure==='throw') throw new Error('fixture insertion failure'); return null;};
        let result;
        try {result=addCapture(windowSpec);} finally {ctext.wsc.insertCapsule=original;}
        captureTest.syncMarkers();
        return {result,images:captureTest.images().length,rows:ctext.wsc.snapshot().length};
      },failure);
      assert.deepEqual(state,{result:{ok:false,reason:'invalid'},images:0,rows:0});
    }
    state=await page.evaluate(() => {
      captureTest.clear(); const result=addCapture(windowSpec);
      const c=ctext.wsc.snapshot()[0].payload.capture,wire=captureTest.inlineSend().text;
      return {result,c,wire};
    });
    assert(state.result.ok); assert.equal(state.c.path,undefined);
    assert.equal(state.c.note,'  first\n[Image #1] [Text #1] <selection> <ucmd> \u2028\u2029\nlast  ');
    assert.equal((state.wire.match(/ image="1"/g)||[]).length,1);
    assert(state.wire.includes('<ws:capture card="window"'));
    assert(state.wire.includes('&#91;Image #1] [Text #1] &lt;selection&gt; &lt;ucmd&gt;'));
    assert(!state.wire.includes('<ws:dom'), 'camera-era context is not a projection');
    // The camera's projected window capsule: "ok" is backed by its projection,
    // which passes through to the wire and the note popover.
    state=await page.evaluate(() => {
      window.captureProjection={v:1,method:'intersect',context:['html','body','main'],ancestorsTruncated:true,
        center:null,items:[{selector:'button#save',text:'Save'},{selector:'a#help',text:'Help'}],itemsTruncated:true,budgetTruncated:false};
      captureTest.clear(); const result=addCapture({...windowSpec,lineageState:'ok',projection:captureProjection});
      return {result,c:ctext.wsc.snapshot()[0].payload.capture,wire:captureTest.inlineSend().text};
    });
    assert(state.result.ok); assert.deepEqual(state.c.projection,await page.evaluate(() => captureProjection));
    assert(state.wire.includes('lineage-state="ok"'),state.wire);
    assert(state.wire.includes('<ws:item selector="button#save">Save</ws:item>'),state.wire);
    await page.locator('.wsc-capture-label').click();
    await page.locator('.bpc-pop[data-kind="capture-note"]').waitFor({state:'visible'});
    assert.equal(await page.locator('.bpc-content .capture-note-state').getAttribute('data-lineage'),'ok');
    assert.equal(await page.locator('.bpc-content .capture-note-context').evaluate(n => n.lastChild.textContent),'html > body > main');
    assert.deepEqual(await page.locator('.bpc-content .capture-note-items > li').evaluateAll(ns => ns.map(n =>
      [n.querySelector('.capture-note-selector').textContent,n.querySelector('.capture-note-excerpt').textContent])),
      [['button#save','Save'],['a#help','Help']]);
    assert.equal(await page.locator('.bpc-content .capture-note-flags').count(),1);
    await page.locator('.bpc-input').press('Escape');
    // "ok" with neither a valid projection nor a legacy lineage is refused.
    for (const spec of [{card:'window',lineageState:'ok'},{card:'window',lineageState:'ok',projection:{v:2}},
      {card:'frame',lineage:null,lineageState:'ok'},{card:'frame',lineage:null,lineageState:'ok',projection:{v:1}}]) {
      state=await page.evaluate(spec => {
        captureTest.clear(); const base=spec.card==='window'?windowSpec:{};
        return {result:addCapture({...base,...spec}),rows:ctext.wsc.snapshot().length};
      },spec);
      assert.deepEqual(state,{result:{ok:false,reason:'invalid'},rows:0},JSON.stringify(spec));
    }
    // Frame no-host causes and lineage outcomes are accepted as sent.
    for (const [raster,lineageState] of [['older-shell','empty'],['secondary-window','timeout'],['unavailable','unavailable'],['capture-failed','empty']]) {
      state=await page.evaluate(([raster,lineageState]) => {
        captureTest.clear(); const result=addCapture({image:null,raster,lineage:null,lineageState});
        return {result:result.ok,wire:captureTest.inlineSend().text};
      },[raster,lineageState]);
      assert(state.result,raster); assert(state.wire.includes('raster="'+raster+'" lineage-state="'+lineageState+'"'),state.wire);
    }
    await page.locator('.wsc-capture-label').click();
    await page.locator('.bpc-pop[data-kind="capture-note"]').waitFor({state:'visible'});
    assert.equal(await page.locator('.bpc-content .capture-note-fallback').getAttribute('data-raster'),'capture-failed');
    assert.equal(await page.locator('.bpc-content .capture-note-state').getAttribute('data-lineage'),'empty');
    assert.equal(await page.locator('.bpc-content .capture-note-items').count(),0);
    await page.locator('.bpc-input').press('Escape');
    // The protected-store control below needs the camera-era window fixture.
    await page.evaluate(() => { captureTest.clear(); addCapture(windowSpec); });
    state=await page.evaluate(async () => {
      if (!await wsSaveSessionDraft()) throw new Error('window fixture did not commit');
      const before=await captureTest.protectedRow(),draft=captureTest.snapshot().d;
      if (!before || !before.active) throw new Error('missing protected fixture before negative control: '+JSON.stringify({before,draft}));
      const refused=captureTest.withoutProtection(() => addCapture(windowSpec));
      const restored=captureTest.protectionReady(),saved=await wsSaveSessionDraft();
      const after=await captureTest.protectedRow();
      if (!after || !after.active) throw new Error('missing protected fixture after negative control: '+JSON.stringify({before,after,draft,current:captureTest.snapshot().d}));
      return {refused,restored,saved,unchanged:JSON.stringify(after)===JSON.stringify(before),
        draftSame:JSON.stringify(captureTest.snapshot().d)===JSON.stringify(draft),images:after.active.images.length};
    });
    assert.deepEqual(state,{refused:{ok:false,reason:'protection-unavailable'},restored:true,saved:true,unchanged:true,draftSame:true,images:1},
      'temporary false control cannot wipe protected state or interfere with autosave');
    // Every command lane, including Computer Use, must leave the capture intact.
    for(const mode of ['raw-insights','raw-alarm','raw-computer-use','selected-computer-use','inline-command','selected-other']) {
      state=await page.evaluate(mode => {
        captureTest.clear(); addCapture(windowSpec);
        const command=mode.split('-').slice(1).join('-');
        if(mode.startsWith('raw-')) ctext.value='/'+command+' '+ctext.value;
        if(mode.startsWith('selected-')) captureTest.command({name:command,args:''});
        if(mode==='inline-command') {ctext.setSelectionRange(0,0);ctext.wsc.insert('skill','review','review',{start:0,end:0});}
        const before=captureTest.snapshot(),queued=captureTest.queued();
        captureTest.sendNow();
        const after=captureTest.snapshot();
        captureTest.command(null);
        return {before:before.d,after:after.d,queued,now:captureTest.queued(),images:after.images.length};
      },mode);
      assert.deepEqual(state.after,state.before,mode+' keeps the draft');
      assert.equal(state.now,state.queued); assert.equal(state.images,1);
    }
    // A corrupt stored capture refuses a send; it keeps its note and PNG.
    state=await page.evaluate(() => {
      captureTest.clear(); addCapture(windowSpec);
      const r=ctext.wsc.snapshot()[0];
      ctext.wsc.upsert('capture',r.key,{...r.payload,capture:{...r.payload.capture,context:{v:7}}});
      const before=captureTest.snapshot(),queued=captureTest.queued(),wire=captureTest.inlineSend();
      captureTest.sendNow();
      return {before:before.d,after:captureTest.snapshot().d,queued,now:captureTest.queued(),invalid:wire.invalidCapture};
    });
    assert(state.invalid); assert.deepEqual(state.after,state.before); assert.equal(state.now,state.queued);
    state=await page.evaluate(() => {
      captureTest.clear(); const result=addCapture({...windowSpec,note:'['.repeat(12000)});
      const before=captureTest.snapshot(),queued=captureTest.queued();
      captureTest.sendNow();
      return {result,before:before.d,after:captureTest.snapshot().d,images:before.images.length,queued,now:captureTest.queued(),files:captureTest.textFileCount()};
    });
    assert(state.result.ok); assert.equal(state.images,1);
    assert.equal(state.before.capsules[0].payload.capture.note,'['.repeat(12000),'the refused note remains recoverable');
    assert.deepEqual(state.after,state.before); assert.equal(state.now,state.queued); assert.equal(state.files,0);
    // Existing plain note popup supports window clear/edit/reopen without a path.
    await page.evaluate(() => {captureTest.clear(); addCapture(windowSpec);});
    await page.locator('.wsc-capture-label').click();
    assert.equal(await page.locator('.bpc-input').inputValue(),'  first\n[Image #1] [Text #1] <selection> <ucmd> \u2028\u2029\nlast  ');
    assert.deepEqual(await page.evaluate(() => {
      const ta=document.querySelector('.bpc-input');
      return {native:!ta.wsc&&!ta.wsInput,focused:document.activeElement===ta,visible:ta.getClientRects().length>0,
        editors:document.querySelectorAll('.bpc-flow .wsc-editor').length};
    }),{native:true,focused:true,visible:true,editors:0});
    await page.locator('.bpc-input').fill('');
    await page.locator('.bpc-input').press('Control+Enter');
    for(let round=0;round<2;round++) {
      await page.evaluate(() => BoardPopupComposer.shared().open({key:'topic:review',kind:'topic',value:'rich again'}));
      assert.equal(await page.locator('.bpc-flow .wsc-editor').count(),1);
      await page.evaluate(() => BoardPopupComposer.shared().close());
      await page.locator('.wsc-capture-label').click();
      assert.equal(await page.locator('.bpc-input').inputValue(),'');
      assert.deepEqual(await page.evaluate(() => {
        const ta=document.querySelector('.bpc-input');
        return {native:!ta.wsc&&!ta.wsInput,focused:document.activeElement===ta,visible:ta.getClientRects().length>0,
          editors:document.querySelectorAll('.bpc-flow .wsc-editor').length};
      }),{native:true,focused:true,visible:true,editors:0});
      if(round===0) await page.locator('.bpc-input').press('Escape');
    }
    await page.locator('.bpc-input').fill('image removed\n[Text #1] <ucmd>\n');
    await page.locator('.bpc-input').press('Control+Enter');
    await page.locator('#cimgs .unimg').click();
    state=await page.evaluate(() => {
      window.removedWire=captureTest.inlineSend().text;
      captureTest.clear();
      captureTest.restoreHeld([{text:removedWire,images:[],nums:[]}]);
      return {rows:ctext.wsc.snapshot(),images:captureTest.images(),wire:captureTest.inlineSend().text};
    });
    assert.equal(state.rows.length,1); assert.equal(state.rows[0].payload.capture.image,null);
    assert.equal(state.rows[0].payload.capture.note,'image removed\n[Text #1] <ucmd>\n');
    assert.equal(state.wire,await page.evaluate(()=>removedWire)); assert.deepEqual(state.images,[]);
    await page.locator('.wsc-capture-label').click();
    assert.equal(await page.locator('.bpc-input').inputValue(),'image removed\n[Text #1] <ucmd>\n');
    await page.locator('.bpc-input').press('Escape');
    // Real daemon response: flattened text + names/nums, no inline capsules.
    state=await page.evaluate(() => {
      captureTest.clear(); captureTest.setImageSeq(8); addCapture({note:'current frame'});
      const note=windowSpec.note;
      const c={...windowSpec,image:1,raster:'ok',rect:{x:1,y:2,width:30,height:40}};
      const a=captureTest.captureBlock(c),b=captureTest.captureBlock({...c,image:99,context:{...c.context,source:'secondary'}});
      const text='before [Image #5] [Text #1]\n\n'+a+'\nordinary [Image #1]\n'+b+
        '\nPreview capture: /unrelated.html (frame) [Image #5]\n\n'+captureTest.serializeTextRefs('',[{n:1,body:'real text body'}])+
        '\n\n'+captureTest.selectionBlock({mentions:[{topic:'review',text:'selection'}],comment:'selection note',images:[]});
      window.flattened={text,images:['return-a.png','return-b.png','ordinary.png'],nums:[1,99,5],sentAt:Date.now(),
        mentions:[{topic:'review',text:'returned mention'}],
        picks:[{url:'http://localhost:5173/a',selector:'#saved',text:'Saved'}],
        consoles:[{url:'http://localhost:5173/a',lines:['saved log']}]};
      const slots=captureTest.returnedWindowCaptureSlots(flattened).map(r=>r.imageSlots);
      captureTest.restoreHeld([flattened]);
      captureTest.syncMarkers();
      return {slots,raw:ctext.value,rows:ctext.wsc.snapshot(),images:captureTest.imageState(),
        wire:captureTest.inlineSend(),textNumbers:captureTest.textNumbers(),note};
    });
    assert.deepEqual(state.slots,[[0],[1]]);
    const wins=state.rows.filter(r=>r.kind==='capture'&&r.payload.capture.card==='window');
    assert.deepEqual(wins.map(r=>r.payload.capture.image),[10,108]);
    assert(wins.every(r=>r.payload.capture.note===state.note));
    assert.equal(state.rows.filter(r=>r.kind==='capture').length,3,'unrelated legacy prose stays prose');
    assert(state.raw.includes('before [Image #14] [Text #1]'));
    assert(state.raw.includes('ordinary [Image #10]'));
    assert(state.raw.includes('/unrelated.html'));
    assert.deepEqual(state.textNumbers,[1]);
    assert.equal(state.wire.mentions.filter(m=>m.text==='returned mention').length,1);
    assert.equal(state.wire.picks[0].selector,'#saved'); assert.deepEqual(state.wire.consoles[0].lines,['saved log']);
    assert.equal((state.wire.text.match(/ image="108"/g)||[]).length,1);
    assert(state.rows.every(r=>state.raw.slice(r.start,r.end)===r.payload.anchor));
    // Three interrupt entries, mixing flattened and old inline representations.
    state=await page.evaluate(() => {
      captureTest.clear(); captureTest.setImageSeq(98);
      const c={...windowSpec,image:1,raster:'ok',rect:{x:1,y:2,width:30,height:40}};
      const first={text:'first\n'+captureTest.captureBlock(c),images:['first.png'],nums:[1]};
      const second={text:'second\n'+captureTest.captureBlock({...c,image:9}),images:['second.png'],nums:[9]};
      const anchor='[capture:/legacy.html]';
      const legacy={text:'third [Image #9] '+anchor+' [Image #9]',images:['third.png'],nums:[9],
        inline:{text:'third [Image #9] '+anchor+' [Image #9]',capsules:[{start:17,end:17+anchor.length,kind:'capture',id:'legacy-return',key:'legacy-return',label:'legacy',
          payload:{anchor,capture:{path:'/legacy.html',card:'frame',rect:{x:0,y:0,width:5,height:6},image:9,raster:'ok',lineage:null,lineageState:'unavailable',note:'legacy note'}}}]}};
      // Derive the old anchor offset, without assuming marker digit widths.
      legacy.inline.capsules[0].start=legacy.inline.text.indexOf(anchor);
      legacy.inline.capsules[0].end=legacy.inline.capsules[0].start+anchor.length;
      captureTest.restoreHeld([first,second,legacy]);
      return {text:ctext.value,rows:ctext.wsc.snapshot(),wire:captureTest.inlineSend().text};
    });
    assert.equal(state.rows.length,3);
    assert(state.rows.every(r=>state.text.slice(r.start,r.end)===r.payload.anchor),'all three capsule offsets are exact');
    assert.deepEqual(state.rows.map(r=>r.payload.capture.image),[99,108,117]);
    assert(state.text.includes('third [Image #117] [capture:/legacy.html] [Image #117]'));
    // Materialized bytes use the original matching response slot, name and n.
    state=await page.evaluate(() => {
      captureTest.clear();
      const c={...windowSpec,image:9,raster:'ok',rect:{x:1,y:2,width:30,height:40}};
      const blob=capturePngBlob;
      const text=captureTest.captureBlock(c)+'\nordinary [Image #1]';
      captureTest.restoreHeld([{text,images:['ordinary.png','durable.png'],nums:[1,9],
        windowCaptureImages:[{slot:0,ref:'ordinary.png',n:1,blob},{slot:1,ref:'durable.png',n:9,blob}]}]);
      return {images:captureTest.imageState(),capture:ctext.wsc.snapshot()[0].payload.capture};
    });
    assert.deepEqual(state.images,[{n:1,ref:'ordinary.png',blob:false},{n:9,ref:'',blob:true}]);
    assert.equal(state.capture.image,9);
    for (const wrong of ['slot','ref','n']) {
      state=await page.evaluate(wrong => {
        captureTest.clear();
        const c={...windowSpec,image:9,raster:'ok',rect:{x:1,y:2,width:30,height:40}},blob=capturePngBlob;
        const saved={slot:0,ref:'matching.png',n:9,blob}; saved[wrong]=wrong==='ref'?'different.png':99;
        captureTest.restoreHeld([{text:captureTest.captureBlock(c),images:['matching.png'],nums:[9],windowCaptureImages:[saved]}]);
        return captureTest.imageState();
      },wrong);
      assert.deepEqual(state,[{n:9,ref:'matching.png',blob:false}],wrong+' cannot borrow a blob');
    }
    // A decisive classifier remains available before the codec / host loads.
    state=await page.evaluate(() => {
      captureTest.clear();
      const c={...windowSpec,image:1,raster:'ok',rect:{x:1,y:2,width:30,height:40}},wire=captureTest.captureBlock(c);
      const codec=window.WsCaptureSerialization; delete window.WsCaptureSerialization;
      const before=captureTest.snapshot(),authentic=captureTest.hasWindowCapture({text:wire}),
        degraded=captureTest.hasWindowCapture({text:wire,images:[],nums:[]}),
        plain=captureTest.hasWindowCapture({text:'Please capture this window [Image #1]'}),
        stored=captureTest.hasWindowCapture({capsules:[{kind:'capture',payload:{capture:{card:'window'}}}]}),
        inline=captureTest.hasWindowCapture({inline:{capsules:[{kind:'capture',payload:{capture:{card:'window'}}}]}});
      const missingModule=addCapture(windowSpec);
      captureTest.withoutProtection(() => captureTest.restoreHeld([{text:wire,images:[],nums:[]}]));
      const after=captureTest.snapshot();
      window.WsCaptureSerialization=codec;
      return {authentic,degraded,plain,stored,inline,missingModule,before:before.d,after:after.d};
    });
    assert(state.authentic&&state.degraded&&state.stored&&state.inline); assert(!state.plain);
    assert.deepEqual(state.missingModule,{ok:false,reason:'invalid'},'missing codec refuses insertion despite an enabled storage gate');
    assert.deepEqual(state.before,state.after,'unprotected return refuses before all mutations');
    // Frame context is additive; image cards and invalid contexts stay legacy.
    state=await page.evaluate(() => {
      captureTest.clear(); addCapture({context:{...windowSpec.context,source:'frame'}});
      const valid=captureTest.inlineSend().text,c=ctext.wsc.snapshot()[0].payload.capture;
      return {valid,invalid:captureTest.captureBlock({...c,context:{v:7}}),image:captureTest.captureBlock({...c,card:'image'})};
    });
    assert(state.valid.includes('<ws:context>html &gt; body &gt; main</ws:context>'));
    assert(state.valid.includes('<ws:item selector="button#save.primary">Save changes</ws:item>'));
    assert(!state.valid.includes('Context (JSON): '));
    assert.equal((state.valid.match(/ image="1"/g)||[]).length,1);
    assert(!state.invalid.includes('Context (JSON):')); assert(!state.image.includes('Context (JSON):'));
    assert.equal(await page.evaluate(() => captureTest.protectionReady()),true,'classifier negative control restores the real gate');
    await page.evaluate(() => captureTest.clear());
    // Check the real send filter and asynchronous upload preparation.
    await tab.route('**/s/livesession/message', route => route.fulfill({json:{id:'20261211T000000.000000000Z-12345678'}}));
    await page.evaluate(() => { captureTest.clear(); addCapture(); });
    let request = tab.waitForRequest(r => r.url().endsWith('/s/livesession/message') && r.method()==='POST');
    await page.locator('#csend').click();
    let sent=(await request).postDataJSON();
    assert.equal(sent.images.length,1,'the capsule-owned image reaches upload');
    assert.equal(sent.images[0].n,1);
    assert.equal((sent.text.match(/ image="1"/g)||[]).length,1);
    await page.evaluate(() => { captureTest.clear(); addCapture(); });
    await page.locator('.wsc-capture-remove').click();
    await page.evaluate(() => {
      ctext.value='plain after removal'; ctext.dispatchEvent(new Event('input',{bubbles:true}));
    });
    request=tab.waitForRequest(r=>r.url().endsWith('/s/livesession/message')&&r.method()==='POST');
    await page.locator('#csend').click();
    sent=(await request).postDataJSON();
    assert.equal((sent.images||[]).length,0,'a removed capsule contributes no image to the next send');
    // A fresh real boot with the private database unavailable must refuse
    // Apply without mutating an empty composer. No gate override is installed.
    const unavailable=await browser.newContext();
    try {
      const tab=await unavailable.newPage();
      const unavailableErrors=[];
      tab.on('pageerror',e=>unavailableErrors.push(e.message));
      await tab.addInitScript(() => {
        window.captureOpenFailures=0;
        const open=IDBFactory.prototype.open;
        IDBFactory.prototype.open=function (name,...args) {
          if(name==='ws.dashboard.recovery.capture') {
            captureOpenFailures++;
            throw new DOMException('Protected storage disabled by fixture','SecurityError');
          }
          return open.call(this,name,...args);
        };
      });
      await tab.route(/\/s\/[^/?]+\.js(?:\?.*)?$/,expose);
      await tab.goto(process.argv[2]+'/s/livesession');
      const frame=await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();
      await frame.waitForFunction(() => window.captureTest && captureTest.draftReady());
      const refused=await frame.evaluate(() => {
        const blob=new Blob([Uint8Array.from(atob('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=='),c=>c.charCodeAt(0))],{type:'image/png'});
        const before=captureTest.snapshot(),result=WsComposer.addPreviewRegionCapture({card:'window',rect:{x:1,y:2,width:20,height:30},
          image:blob,raster:'ok',lineage:null,lineageState:'none',note:'private unavailable',
          context:{v:1,source:'main',hits:[],nodes:[],partial:false,truncated:false}});
        return {failures:captureOpenFailures,ready:captureTest.protectionReady(),result,before:before.d,after:captureTest.snapshot().d,images:captureTest.images()};
      });
      assert(refused.failures>0,'the production boot attempted the genuinely blocked protected database');
      assert.equal(refused.ready,false);
      assert.deepEqual(refused.result,{ok:false,reason:'protection-unavailable'});
      assert.equal(refused.before.text,''); assert.deepEqual(refused.before.capsules,[]);
      assert.deepEqual(refused.after,refused.before); assert.deepEqual(refused.images,[]);
      assert.deepEqual(unavailableErrors,[]);
    } finally { await unavailable.close(); }
    assert.deepEqual(errors,[]);
    console.log('PASS composer capture: inline badge, deterministic S5, capsule-owned images, removal, draft blob/ref restore, plain note popup, additive legacy DOM, sanitization, no-session, window clipboard isolation, protected Cut, old rich transfer, window wire and flattened return, command refusal, bounded context, byte/slot correlation, removed-image notes, PNG rollback, native note detach');
  } finally { await browser.close(); }
})().catch(e=>{ console.error(e); process.exitCode=1; });


// Each scenario has an isolated server/browser fixture. Reloads use the real
// IndexedDB save and production boot/restore path; sends reach the daemon.
async function envelopeScenario(tab, initialPage, scenario) {
  let page = initialPage;
  const endpoint = r => r.url().endsWith('/s/livesession/message') && r.method() === 'POST';
  const parse = async text => page.evaluate(text => {
    const captures = WsCaptureCodec.parseCaptures(text).filter(p => p.capture);
    if (captures.length !== 1) throw Error('expected one canonical capture: ' + text);
    return captures[0].capture;
  }, text);
  async function reload() {
    if (tab.resumeCaptureStream) tab.resumeCaptureStream();
    await tab.reload({waitUntil:'domcontentloaded'});
    page = await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await page.waitForFunction(() => window.captureTest && captureTest.draftReady());
    await page.evaluate(() => { window.ctext = document.getElementById('ctext'); });
  }
  async function send() {
    const response = tab.waitForResponse(r => endpoint(r.request()));
    await page.locator('#csend').click();
    const ack = await response;
    assert.equal(ack.status(),200,await ack.text());
    return {sent:ack.request().postDataJSON(),id:(await ack.json()).id};
  }
  const capsule = () => page.locator('.msg .icapsule-capture').last();
  const note = () => page.locator('.msg .icapsule-capture-note').last();
  const pop = () => page.locator('#icapsule-pop:not([hidden])');
  const canon = el => {
    function visit(n) {
      if (n.nodeType === Node.TEXT_NODE) return n.data;
      if (n.nodeType !== Node.ELEMENT_NODE) return null;
      // Blob URLs become durable attachment URLs on ACK. Viewer interaction
      // state and attachment filenames are not capture structure.
      const attrs = [...n.attributes].filter(a => !['aria-expanded','src','href','title','alt'].includes(a.name))
        .map(a => [a.name,a.value]).sort((a,b) => a[0].localeCompare(b[0]));
      return [n.localName,attrs,[...(n.content || n).childNodes].map(visit).filter(x => x !== null)];
    }
    return visit(el);
  };
  async function inspect(c) {
    assert.equal(await note().textContent(),c.note);
    assert(await note().isVisible(),'note is visible before opening the badge');
    assert.equal(await note().evaluate(n => !!n.closest('.icapsule-capture')),false,'note is outside the badge');
    await capsule().focus();
    await capsule().press('Enter');
    await pop().waitFor({state:'visible'});
    const fields = await pop().locator('.icapsule-pop-item').evaluateAll(nodes => Object.fromEntries(
      nodes.map(n => [n.querySelector('b').textContent,n.querySelector('pre').textContent])));
    const label = key => page.evaluate(key => wsT('js.capture.badge.'+key),key);
    if (c.path) assert.equal(fields[await label('path')],c.path);
    else assert(!Object.hasOwn(fields,await label('path')),'window has no invented path');
    assert.equal(fields[await label('rect')],c.rect.x+','+c.rect.y+','+c.rect.width+'x'+c.rect.height);
    assert.equal(fields[await label('raster')],await label('raster.'+c.raster));
    assert.equal(fields[await label('lineage-state')],await label('lineage.'+c.lineageState));
    if (c.dom) {
      assert.equal(fields[await label('context')],c.dom.context.join(' > '));
      if (c.dom.center) assert.equal(fields[await label('center')],c.dom.center);
      for (const item of c.dom.items) assert.equal(fields[item.selector],item.text);
    }
  }
  async function lightbox() {
    const thumb=pop().locator('a.thumb'), img=thumb.locator('img');
    assert.equal(await thumb.count(),1,'image bound once in the badge');
    await img.evaluate(img => img.decode());
    const style=await img.evaluate(img => {
      const read=() => { const s=getComputedStyle(img); return [s.width,s.height,s.borderRadius,s.objectFit]; };
      const withClass=read();
      img.classList.remove('icapsule-pop-img');
      const withoutClass=read();
      img.classList.add('icapsule-pop-img');
      return {withClass,withoutClass};
    });
    assert.deepEqual(style.withClass,['160px','120px','6px','contain'],'thumbnail sizing wins over the viewer class');
    assert.deepEqual(style.withClass,style.withoutClass,'adding the viewer class changes no thumbnail geometry');
    const pages=tab.context().pages().length, src=await img.evaluate(img => img.src);
    await img.click();
    await tab.waitForFunction(() => !!document.querySelector('.wbv:not([hidden])') ||
      !!document.querySelector('iframe.sframe.on').contentDocument.querySelector('.wbv:not([hidden])'));
    const opened=await tab.locator('.wbv:not([hidden])').count() ? tab : page;
    const content=opened.locator('.wbv-content');
    await content.evaluate(img => img.decode());
    assert.equal(await content.getAttribute('src'),src);
    assert.equal(tab.context().pages().length,pages,'thumbnail click opens the viewer, not target=_blank');
    await opened.locator('.wbv').press('Escape');
    await opened.locator('.wbv').waitFor({state:'hidden'});
  }
  if (scenario === 'badge_history') {
    const dom = fixtures.valid.find(f => f.name === 'frame-full').capture.dom;
    await page.evaluate(dom => {
      captureTest.clear();
      const result=addCapture({projection:{v:1,...dom},note:'visible capture note'});
      if (!result.ok) throw Error(JSON.stringify(result));
    },dom);
    const {sent}=await send();
    await capsule().waitFor({state:'visible'});
    const optimistic=await capsule().evaluate(canon);
    const c=await parse(sent.text);
    await inspect(c);
    await lightbox();
    await reload();
    await capsule().waitFor({state:'visible'});
    assert.deepEqual(await capsule().evaluate(canon),optimistic,'optimistic/server badge structure and text agree');
    await inspect(c);
    await lightbox();
    assert.equal(await page.locator('.msg .thumbs .thumb').count(),0,'no duplicate loose thumbnail');
    await page.locator('#icapsule-pop').press('Escape');

    // The no-path Desktop window envelope uses the same badge interaction.
    const winFixture=fixtures.valid.find(f => f.name === 'window-budget-and-ancestors-truncated');
    await page.evaluate(text => captureTest.restoreHeld([{text,images:[],nums:[]}]),winFixture.text);
    const win=await send(), windowCapture=await parse(win.sent.text);
    assert.equal(windowCapture.card,'window');
    assert.equal(Object.hasOwn(windowCapture,'path'),false,'window envelope omits path');
    await inspect(windowCapture);
    await reload();
    await inspect(windowCapture);
  } else if (scenario === 'image_removed_history') {
    await page.evaluate(() => {
      captureTest.clear();
      if (!addCapture({note:'removed image note'}).ok) throw Error('capture insertion refused');
    });
    await page.locator('#cimgs .unimg').click();
    const {sent}=await send(), c=await parse(sent.text);
    assert.equal(c.raster,'image-removed');
    assert.equal(c.image,null);
    assert.equal((sent.images || []).length,0);
    await inspect(c);
    assert.equal(await pop().locator('a.thumb').count(),0);
    await reload();
    await inspect(c);
    assert.equal(await pop().locator('a.thumb').count(),0);
  } else if (scenario === 'literal_history') {
    const text=fixtures.malformed.filter(f => ['unknown-attribute','note-inside-dom','nested-capture'].includes(f.name))
      .map(f => f.text).join('\n\n')+'\n\nPreview capture: /old/view.html (frame)\nlegacy note <ws:note>literal</ws:note>';
    await page.evaluate(text => {
      captureTest.clear(); ctext.value=text; ctext.dispatchEvent(new Event('input',{bubbles:true}));
    },text);
    const {sent}=await send();
    assert.equal(sent.text,text);
    const body=() => page.locator('.msg .bub').last();
    assert.equal(await body().textContent(),text);
    assert.equal(await capsule().count(),0);
    await reload();
    assert.equal(await body().textContent(),text);
    assert.equal(await capsule().count(),0);
  } else {
    const fits={draft_budget_excerpts:'excerpts-last-to-first',draft_budget_context:'root-context-before-last-item',
      draft_budget_items:'drop-items-after-all-context-centre-retained'};
    const fit=fixtures.fits.find(f => f.name === fits[scenario]);
    const state=scenario === 'draft_empty' ? 'empty' : scenario === 'draft_timeout' ? 'timeout' : 'unavailable';
    const inserted=await page.evaluate(({fit,state,scenario}) => {
      captureTest.clear();
      const result=addCapture({image:null,raster:'unavailable',lineage:null,lineageState:state,note:'restored note'});
      if (!result.ok) return result;
      const row=ctext.wsc.snapshot()[0], c={...row.payload.capture};
      if (fit) { c.projection=fit.input; c.lineageState='ok'; }
      if (scenario === 'draft_camera_era') {
        delete c.projection; delete c.lineage; c.lineageState='ok';
        c.context={v:1,source:'frame',hits:[1],nodes:[{id:1,parent:null,segment:'button#old',children:[],text:'Old'}],partial:false,truncated:false};
      }
      ctext.wsc.upsert('capture',row.key,{...row.payload,capture:c});
      return result;
    },{fit,state,scenario});
    assert(inserted.ok,JSON.stringify(inserted));
    assert.equal(await page.evaluate(() => wsSaveSessionDraft()),true,'draft durably saved');
    await reload();
    const restored=await page.evaluate(() => ctext.wsc.snapshot()[0].payload.capture);
    if (fit) assert.deepEqual(restored.projection,fit.input,'over-budget projection survives reload until classic send');
    else if (scenario !== 'draft_camera_era') assert.equal(restored.lineageState,state);
    else {
      assert(!restored.projection && !restored.lineage);
      assert(restored.context,'camera-era context survives restore');
    }
    const {sent}=await send(), c=await parse(sent.text);
    if (fit) {
      const {v,...want}=fit.output;
      assert.equal(c.lineageState,'ok');
      assert.deepEqual(c.dom,want,'classic serializer re-fits the restored projection in documented order');
      assert(Buffer.byteLength(sent.text.match(/<ws:dom[\s\S]*?<\/ws:dom>/)[0],'utf8') <= 2048);
    } else {
      assert.equal(c.lineageState,state);
      assert.equal(c.dom,null);
      assert(!sent.text.includes('<ws:dom'));
    }
  }
}
