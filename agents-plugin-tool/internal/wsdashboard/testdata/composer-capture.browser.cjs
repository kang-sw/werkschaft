const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const tab = await browser.newPage({ viewport: { width: 980, height: 900 } });
    const errors = [];
    tab.on('pageerror', e => errors.push(e.message));
    // Exercise the complete production bundle; only expose closure state to the fixture.
    const hooks = [
      'window.captureTest = {',
      ' inlineSend, captureBlock, boundedCapture, syncMarkers, readDraft, restoreDraft, restoreHeld, savedImage,',
      ' images: function () { return imgs.map(function (p) { return {n:p.n,name:p.name}; }); },',
      ' addWindow: function (blob) { holdSync=true; try { var n=addFiles([blob],ctext,{capsule:true})[0]; return ctext.wsc.insertCapsule("capture", {anchor:"[capture:private-window-marker]",plain:"private flattened window note",capture:{card:"window",rect:{x:1,y:2,width:20,height:30},image:n,raster:"ok",lineage:null,lineageState:"none",note:"private window note",context:{v:1,source:"main",hits:[1],nodes:[{id:1,parent:null,segment:"button#private-window-dom",children:[]}],partial:false,truncated:false}}}); } finally {holdSync=false; syncMarkers(); renderImgs();} },',
      ' draftReady: function () { return draftLoaded; },',
      ' setSession: function (s) { rid = s; },',
      ' clear: function () { holdSync=true; imgs.forEach(release); Object.keys(imgTrash).forEach(function(k){release(imgTrash[k]);}); imgs=[]; imgTrash={}; ctext.value=""; bselections=[]; imgSeq=0; holdSync=false; renderImgs(); },',
      ' snapshot: function () { return {d:JSON.parse(JSON.stringify(readDraft())),images:imgs.map(savedImage)}; },',
      ' restore: function (saved) { this.clear(); holdSync=true; try {restoreDraft(saved.d,saved.images);} finally {holdSync=false;} syncMarkers(); renderImgs(); },',
      ' refSnapshot: function () { var saved=readDraft(),n=imgs[0].n; saved.refs=[{n:n,name:"saved capture",ref:"0123456789abcdef-1.png"}]; saved.lost=[]; return {d:saved,images:[]}; }',
      '};'
    ].join('\n');
    await tab.route(/\/s\/[^/?]+\.js(?:\?.*)?$/, async route => {
      const response = await route.fetch();
      let body = await response.text();
      if (body.includes('  function inlineSend() {')) body=body.replace('  function inlineSend() {',hooks+'\n  function inlineSend() {');
      await route.fulfill({ response, body });
    });
    await tab.goto(process.argv[2] + '/s/livesession');
    const handle = await tab.locator('iframe.sframe.on[src^="/s/livesession?"]').elementHandle();
    const page = await handle.contentFrame();
    await page.waitForFunction(() => window.captureTest && captureTest.draftReady());
    await page.evaluate(() => {
      window.ctext = document.getElementById('ctext');
      window.addCapture = (extra = {}) => {
        const bytes = Uint8Array.from(atob('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+j6XkAAAAASUVORK5CYII='), c => c.charCodeAt(0));
        return WsComposer.addPreviewRegionCapture(Object.assign({
          path:'/proj/view.html', card:'frame', rect:{x:4,y:8,width:40,height:30},
          image:new Blob([bytes],{type:'image/png'}), raster:'ok',
          lineage:{chain:['html','body','main'],target:'button#save.primary',text:'Save changes'},
          lineageState:'ok', note:'  Please fix\r\nthis  '
        },extra));
      };
      captureTest.clear();
    });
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
    assert.equal((state.first.text.match(/\[Image #1\]/g)||[]).length,1);
    assert.equal(state.first.text,'before \n\nPreview capture: /proj/view.html (frame, 40x30 at 4,8 css px) [Image #1]\nDOM: html > body > main > button#save.primary "Save changes"\nNote: Please fix\nthis\n\n {{p1}} after');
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
    assert.equal(state.capture.note,'edited note'); assert(state.text.includes('[raster omitted: image removed]'));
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
      window.addWindow=() => captureTest.addWindow(new Blob([Uint8Array.from(atob('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+j6XkAAAAASUVORK5CYII='),c=>c.charCodeAt(0))],{type:'image/png'}));
      window.clipboardNotices=[];
      window.originalToast=WsToast.show;
      WsToast.show=(text,opts)=>{clipboardNotices.push({text,kind:opts.kind});};
      captureTest.clear(); ctext.value='ordinary before '; ctext.focus(); ctext.setSelectionRange(ctext.value.length,ctext.value.length);
      window.windowRow=addWindow();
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
    assert.equal(state.fallback,'Preview capture: /proj/view.html (frame, 40x30 at 4,8 css px) [raster omitted: browser fallback]\nDOM: (lineage unavailable)');
    assert.equal(state.image,'Preview capture: /proj/view.html (image, 40x30 at 4,8 px) [raster omitted: browser fallback]');
    assert(state.failed.includes('[raster omitted: capture failed]'));
    assert.equal(state.sanitized.path,'/proj/view.html'); assert.equal(state.sanitized.lineage.chain.length,12);
    assert(state.sanitized.lineage.chain.every(s=>s.length<=120&&!/[\n\u0000]/.test(s)));
    assert(state.sanitized.lineage.target.length<=120); assert(state.sanitized.lineage.text.length<=200);
    assert(!state.sanitized.lineage.target.includes('.d'));
    // Check the real send filter and asynchronous upload preparation.
    await tab.route('**/s/livesession/message', route => route.fulfill({json:{id:'20261211T000000.000000000Z-12345678'}}));
    await page.evaluate(() => { captureTest.clear(); addCapture(); });
    let request = tab.waitForRequest(r => r.url().endsWith('/s/livesession/message') && r.method()==='POST');
    await page.locator('#csend').click();
    let sent=(await request).postDataJSON();
    assert.equal(sent.images.length,1,'the capsule-owned image reaches upload');
    assert.equal(sent.images[0].n,1);
    assert.equal((JSON.stringify(sent).match(/\[Image #1\]/g)||[]).length,1);
    await page.evaluate(() => { captureTest.clear(); addCapture(); });
    await page.locator('.wsc-capture-remove').click();
    await page.evaluate(() => {
      ctext.value='plain after removal'; ctext.dispatchEvent(new Event('input',{bubbles:true}));
    });
    request=tab.waitForRequest(r=>r.url().endsWith('/s/livesession/message')&&r.method()==='POST');
    await page.locator('#csend').click();
    sent=(await request).postDataJSON();
    assert.equal((sent.images||[]).length,0,'a removed capsule contributes no image to the next send');
    assert.deepEqual(errors,[]);
    console.log('PASS composer capture: inline badge, deterministic S5, capsule-owned images, removal, draft blob/ref restore, plain note popup, additive legacy DOM, sanitization, no-session, window clipboard isolation, protected Cut, old rich transfer');
  } finally { await browser.close(); }
})().catch(e=>{ console.error(e); process.exitCode=1; });
