const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const [base, controls] = process.argv.slice(2);
const measured = process.env.WS_BOARD_JSON_METRICS === '1';
const N = 12, CHURN = 300;
const topic = 'section.topic[data-topic="metrics-00"]';

// SSE uses the real endpoint and the product's existing decoded WS handlers,
// just as board-json-live.browser.cjs does. Keep only counters and the latest
// hash; retaining raw messages here would contaminate the heap measurement.
function install({transport, mode}) {
  if (!/^\/s\/[^/]+$/.test(location.pathname)) return;
  localStorage.setItem('ws.boardJson', mode === 'legacy' ? '0' : '1');
  const Native = window.WebSocket;
  const probe = window.__metricStream = {board:0, json:0, legacy:0, hash:null, ready:false};
  function deliver(socket, raw) {
    const m = JSON.parse(raw), d = m.data;
    if (m.event === 'resumed' || m.event === 'region' && d.name === 'panels') probe.ready = true;
    if (m.event.startsWith('board-json-')) {
      probe.board++; probe.json++;
      probe.hash = (d.topic_upserts || d.topics)?.['metrics-00']?.th || null;
    } else if (m.event === 'board-topics') {
      probe.board++; probe.legacy++;
      probe.hash = d.topics.find(t => t.key === 'metrics-00')?.hash || null;
    } else if (m.event === 'region' && d.name === 'board') {
      probe.board++; probe.legacy++;
      probe.hash = null;
    }
    socket.onmessage?.({data:raw});
  }
  window.WebSocket = class {
    static OPEN = 1; static CLOSED = 3;
    readyState = 0;
    constructor(url) {
      if (transport === 'sse') {
        this.native = new EventSource(url.replace(/^ws/, 'http'));
        for (const event of ['region','resumed','board-topics','board-json-snapshot','board-json-delta','rail-rows','tree-rows','entry-rows','panel-rows','tracker','wb-items','companion']) {
          this.native.addEventListener(event, ev => deliver(this, JSON.stringify({event,data:JSON.parse(ev.data)})));
        }
      } else {
        this.native = new Native(url);
        this.native.onmessage = ev => deliver(this, ev.data);
        this.native.onclose = () => { this.readyState = 3; this.onclose?.(); };
      }
      this.native.onopen = () => { this.readyState = 1; this.onopen?.(); };
      this.native.onerror = () => this.onerror?.();
    }
    send(raw) { if (transport === 'ws' && this.native.readyState === 1) this.native.send(raw); }
    close() { this.readyState = 3; this.native.close(); }
  };
}
const rows = [];
const add = (name, old, json) => rows.push('| '+name+' | '+old+' | '+json+' |');
const avg = (list, key) => list.reduce((n,x)=>n+(x[key] || 0),0)/list.length;
const fmt = n => Number(n).toFixed(1);

async function run(browser, transport, mode) {
  const reset = await fetch(controls+'?op=reset&mode='+mode);
  assert.equal(reset.status,200,await reset.text());
  const context = await browser.newContext({viewport:{width:1440,height:1000},locale:'en-US',reducedMotion:'reduce'});
  await context.addInitScript(install,{transport,mode});
  const tab = await context.newPage(), errors = [];
  applyDefaultTimeouts(tab);
  tab.on('pageerror', e => errors.push(e.message));
  const cdp = await context.newCDPSession(tab);
  await cdp.send('Network.enable');
  await cdp.send('Network.setCacheDisabled',{cacheDisabled:true});
  let wireBytes=0, boardEvents=0, transferred=0;
  const onPayload = (event, data, bytes) => {
    if (event.startsWith('board-json-') || event==='board-topics' || event==='region' && data.name==='board') {
      wireBytes+=bytes; boardEvents++;
    }
  };
  cdp.on('Network.webSocketFrameReceived', ev => {
    const raw=ev.response.payloadData, m=JSON.parse(raw);
    onPayload(m.event,m.data,Buffer.byteLength(raw));
  });
  cdp.on('Network.eventSourceMessageReceived', ev => onPayload(ev.eventName,JSON.parse(ev.data),Buffer.byteLength(ev.data)));
  cdp.on('Network.loadingFinished', ev => { transferred+=ev.encodedDataLength; });
  const started = measured ? performance.now() : 0;
  let page;
  try {
    await tab.goto(base+'/s/boardsession');
    const host = tab.locator('iframe.sframe.on');
    await host.waitFor({state:'visible'});
    page = await (await host.elementHandle()).contentFrame();
    await page.waitForFunction(() => window.__metricStream?.ready && document.querySelectorAll('section.topic').length===10);
    if (mode==='json') {
      await page.waitForFunction(() => window.__wsBoardJsonStats?.snapshots===1 && window.__wsBoardJsonStats.adopted>0);
    }
    const first = {ms:measured ? performance.now()-started : 0, bytes:transferred+wireBytes};
    assert(first.bytes>0 && first.bytes<64*1024*1024,'bounded first-load transfer');
    await page.waitForFunction(() => window.WsBoardAnchor?.select);
    await page.locator(topic).evaluate(el=>window.WsBoardAnchor.select(el,{smooth:false}));
    await page.locator(topic+' iframe.doc-frame').first().waitFor({state:'attached'});
    // Set up an actual popup note editor, including an active IME composition
    // and a non-collapsed selection. The reading anchor is before new entries.
    const openDraft = () => page.evaluate(() => {
      const section=document.querySelector('section.topic[data-topic="metrics-00"]');
      const card=section.querySelector('#item-13');
      card.querySelector('.note-toggle').click();
      const popup=window.BoardPopupComposer.shared(), input=popup.getEditorElement();
      input.focus();
      if (input.tagName==='TEXTAREA') input.value='unsent IME draft';
      else input.textContent='unsent IME draft';
      input.dispatchEvent(new InputEvent('input',{bubbles:true,inputType:'insertText',data:'unsent IME draft'}));
      if (input.tagName==='TEXTAREA') input.setSelectionRange(2,8);
      else {
        const range=document.createRange();range.setStart(input.firstChild,2);range.setEnd(input.firstChild,8);
        const s=getSelection();s.removeAllRanges();s.addRange(range);
      }
      input.dispatchEvent(new CompositionEvent('compositionstart',{bubbles:true,data:'draft'}));
      input.dispatchEvent(new CompositionEvent('compositionupdate',{bubbles:true,data:'draft'}));
      window.__metricInput=input;
    });
    await openDraft();
    const landingFrames=await page.evaluate(()=>Array.from(document.querySelectorAll('#bcol iframe.doc-frame'),
      frame=>frame.closest('section.topic').dataset.topic));
    // Selection and focus move the viewport. Let the board finish mounting
    // near topics and releasing distant frames before measuring patch churn.
    await page.waitForFunction(() => {
      const frame=document.querySelector('section.topic[data-topic="metrics-00"] iframe.doc-frame');
      if (!frame?.wbMeasureGen || frame.wbMeasured!==frame.wbMeasureGen) return false;
      const topology=Array.from(document.querySelectorAll('#bcol section.topic'),section=>
        [section.dataset.topic,section.hasAttribute('data-wb-virtual'),section.querySelector('iframe.doc-frame')?.wbMeasureGen]);
      const signature=JSON.stringify(topology);
      window.__metricStable=window.__metricTopology===signature ? window.__metricStable+1 : 1;
      window.__metricTopology=signature;
      return window.__metricStable>=3;
    });
    const initial=await page.evaluate(() => {
      const sections=Array.from(document.querySelectorAll('#bcol section.topic'),section=>({
        section,key:section.dataset.topic,th:section.dataset.th
      }));
      const frames=Array.from(document.querySelectorAll('#bcol iframe.doc-frame'),frame=>({
        frame,owner:frame.closest('section.topic'),key:frame.dataset.docKey
      }));
      const virtuals=sections.filter(x=>x.section.hasAttribute('data-wb-virtual'));
      window.__metricIdentity={
        frames,sections,virtuals,
        bcol:document.getElementById('bcol'),
        marker:document.querySelector('template[data-history-images][data-board-incarnation]')
      };
      window.__metricDOM={inserted:0,records:0};
      const count=n=>{let total=1;for(const c of n.childNodes) total+=count(c);return total;};
      window.__metricObserver=new MutationObserver(records=>{
        window.__metricDOM.records+=records.length;
        for(const r of records) for(const n of r.addedNodes) window.__metricDOM.inserted+=count(n);
      });
      window.__metricObserver.observe(document.getElementById('bcol'),{subtree:true,childList:true,attributes:true,characterData:true});
      return {frames:frames.map(x=>x.owner.dataset.topic),virtuals:virtuals.map(x=>x.key),topics:sections.length};
    });
    console.log(transport,mode,'initial identities',{landingFrames,...initial});
    const frames=initial.frames.length;
    assert.equal(initial.topics,10,'all keyed sections present');
    assert(initial.frames.includes('metrics-00'),'measured topic must own a real mounted frame');
    assert(await page.locator('.history-gap[data-lazy]').count()>0,'history-heavy fixture has lazy gaps');
    assert(await page.locator('details.system-run').count()>0,'history-heavy fixture has folded system runs');
    // Post-GC samples back the structural churn-flatness check below, so they
    // are taken in every run; only their table row is opt-in.
    const heap = async () => {
      await cdp.send('HeapProfiler.collectGarbage');
      return (await cdp.send('Runtime.getHeapUsage')).usedSize;
    };
    const heaps=[await heap()];
    const samples={log:[],metadata:[],item:[]}, caches=[];
    const stability={frames:true,focus:true,selection:true,draft:true,scroll:0,anchor:0};
    async function snapshot() {
      return page.evaluate(() => new Promise((resolve,reject)=>wsReadPhase(()=>{
        try { resolve(measure()); } catch(error) { reject(error); }
        function measure() {
          const x=window.__metricIdentity, input=window.__metricInput, s=getSelection(), stats=window.__wsBoardJsonStats;
          const section=document.querySelector('section.topic[data-topic="metrics-00"]');
          return {
            top:x.bcol.scrollTop,offset:section.querySelector('.tophead').getBoundingClientRect().top-x.bcol.getBoundingClientRect().top,
            dom:{...window.__metricDOM}, stream:window.__metricStream.board,
            hash:section.getAttribute('data-th'),
            sections:x.sections.every(({section,key,th})=>x.bcol.contains(section) && section.dataset.topic===key &&
              (key==='metrics-00' || section.dataset.th===th)),
            frames:x.frames.every(({frame,owner,key})=>x.bcol.contains(frame) && frame.matches('iframe.doc-frame') &&
              frame.closest('section.topic')===owner && frame.dataset.docKey===key),
            virtualRetained:x.virtuals.every(({section})=>section.hasAttribute('data-wb-virtual')),
            marker:x.marker?.isConnected && x.marker===document.querySelector('template[data-history-images][data-board-incarnation]'),
            focus:document.activeElement===input,
            selection:(input.selectionStart??s.anchorOffset)===2 && (input.selectionEnd??s.focusOffset)===8,
            draft:window.BoardPopupComposer.shared().getValue()==='unsent IME draft',
            stats:{patched:stats.patched,slow:stats.slow,inserted:stats.inserted,mutations:stats.mutations,slowReasons:{...stats.slowReasons}},
            cache:stats.cache?.()
          };
        }
      })));
    }
    async function mutate(kind, record=true) {
      const before=await snapshot(), bytes=wireBytes, events=boardEvents;
      const response=await fetch(controls+'?op='+kind);
      assert.equal(response.status,200);
      const server=await response.json();
      await page.waitForFunction(n=>window.__metricStream.board>n,before.stream);
      // HTML replacement must wait for the active note. JSON patches keep
      // the same composition alive across the entire run.
      let protectedDraft;
      if (mode==='legacy') {
        await page.waitForFunction(()=>window.WsBoardState().pending.some(p=>p.key==='metrics-00' && p.reason==='edit'));
        protectedDraft=await snapshot();
        assert.equal(protectedDraft.hash,before.hash,'HTML remains unchanged during composition');
        assert(protectedDraft.focus && protectedDraft.selection && protectedDraft.draft,'HTML protects the active note until release');
        await page.evaluate(()=>{
          window.__metricInput.dispatchEvent(new CompositionEvent('compositionend',{bubbles:true,data:'draft'}));
          window.BoardPopupComposer.shared().discard();
        });
      }
      await page.waitForFunction(old=>{
        const section=document.querySelector('section.topic[data-topic="metrics-00"]');
        return section?.dataset.th && section.dataset.th!==old && !window.WsBoardState().pending.some(p=>p.key==='metrics-00');
      },before.hash);
      // The next scheduler read observes the applied DOM after observer delivery.
      const after=await snapshot();
      assert.equal(boardEvents-events,1,transport+' exactly one board update');
      assert(wireBytes>bytes,'wire payload observed by CDP');
      if (mode==='json') {
        assert.equal(server.counts['render/topic-html']||0,0,kind+' bypasses renderTopicHTML');
        assert.equal(after.stats.slow,0,JSON.stringify(after.stats.slowReasons));
        assert(after.sections,'all keyed sections and unchanged sibling revisions survive');
        assert(after.frames,'every mounted iframe retains identity under its original topic and document key');
        assert(after.marker,'production history-image marker retains identity through shell changes');
        assert(after.virtualRetained,'unchanged virtual topics stay collapsed without fallback or hidden materialization');
        assert(after.focus && after.selection && after.draft,'active note focus, selection and IME draft retained');
        assert(after.cache.unprotectedBytes<=4*1024*1024,'unprotected byte cap');
        assert(after.cache.unprotectedEntries<=512,'unprotected entry cap');
        assert(after.cache.dictEntries<=after.cache.protectedEntries+512,'total dictionary is active refs plus bounded LRU');
        caches.push(after.cache);
      }
      const editor=protectedDraft || after;
      stability.frames &&= after.frames;
      stability.focus &&= editor.focus;
      stability.selection &&= editor.selection;
      stability.draft &&= editor.draft;
      stability.scroll=Math.max(stability.scroll,Math.abs(after.top-before.top));
      stability.anchor=Math.max(stability.anchor,Math.abs(after.offset-before.offset));
      if (record) samples[kind].push({
        bytes:wireBytes-bytes, inserted:after.dom.inserted-before.dom.inserted, mutations:after.dom.records-before.dom.records,
        renders:server.counts['render/topic-html']||0, ns:server.topic_ns,
        nodes:server.counts['render/node']||0, panels:server.counts['render/panel-body']||0,
        patched:after.stats.patched-before.stats.patched, slow:after.stats.slow-before.stats.slow, guarded:protectedDraft?1:0,
        statsInserted:after.stats.inserted-before.stats.inserted,statsMutations:after.stats.mutations-before.stats.mutations
      });
      if (mode==='legacy') await openDraft();
    }
    for(const kind of ['log','metadata','item']) for(let i=0;i<N;i++) await mutate(kind);
    for(let i=0;i<CHURN;i++) {
      await mutate('metadata',false);
      if (i===CHURN/2-1) heaps.push(await heap());
    }
    heaps.push(await heap());
    if (measured) assert(heaps[2]<heaps[0]+128*1024*1024,'generous post-GC heap growth bound (128 MiB)');
    if (mode==='json') {
      assert(caches.at(-1).evictions>0,'sustained churn reaches real LRU eviction');
      const mid=caches[N*3+CHURN/2-1], end=caches.at(-1);
      assert(end.dictBytes<=mid.dictBytes+1024*1024,'steady active set stays bounded after LRU fills');
    }
    assert.deepEqual(errors,[],mode+' page errors');
    return {first,samples,stability,heaps,frames,cache:caches.at(-1),cachePeak:caches.length?{
      bytes:Math.max(...caches.map(c=>c.dictBytes)),entries:Math.max(...caches.map(c=>c.dictEntries)),
      unprotectedBytes:Math.max(...caches.map(c=>c.unprotectedBytes)),unprotectedEntries:Math.max(...caches.map(c=>c.unprotectedEntries))
    }:null};
  } catch(error) {
    if (page) console.error('metrics diagnostics',transport,mode,await page.evaluate(()=>({
      stream:window.__metricStream,stats:window.__wsBoardJsonStats,pending:window.WsBoardState?.().pending,
      topics:document.querySelectorAll('section.topic').length,
      frames:window.__metricIdentity?.frames.map(({frame,owner})=>[owner.dataset.topic,frame.isConnected]),
      virtuals:window.__metricIdentity?.virtuals.map(({key,section})=>[key,section.hasAttribute('data-wb-virtual')]),
      gaps:Array.from(document.querySelectorAll('[class*="gap"]')).slice(0,4).map(x=>x.outerHTML.slice(0,200)),
      text:document.querySelector('#bcol')?.textContent.slice(-1200)
    })));
    throw error;
  } finally { await context.close(); }
}

(async()=>{
  const browser=await chromium.launch({headless:true});
  try {
    for(const transport of ['ws','sse']) {
      const json=await run(browser,transport,'json'), legacy=await run(browser,transport,'legacy');
      // A retained input chain grows the JSON heap by about one topic per
      // update. The same sustained churn must stay about as flat as legacy.
      const churnGrowth=x=>x.heaps[2]-x.heaps[1];
      assert(churnGrowth(json)<=Math.max(churnGrowth(legacy),0)+1.5*1024*1024,
        transport+' JSON post-GC heap stays flat under sustained churn: '+json.heaps.join('/')+' vs legacy '+legacy.heaps.join('/'));
      for(const kind of ['log','metadata','item']) {
        const a=legacy.samples[kind],b=json.samples[kind],prefix=transport+' '+kind+' (N='+N+')';
        assert(avg(b,'bytes')<avg(a,'bytes'),prefix+' JSON delta bytes < legacy');
        add(prefix+' topic HTML calls/update',fmt(avg(a,'renders')),fmt(avg(b,'renders')));
        if(measured) {
          add(prefix+' topic HTML total ms',fmt(a.reduce((n,x)=>n+x.ns,0)/1e6),fmt(b.reduce((n,x)=>n+x.ns,0)/1e6));
          add(prefix+' topic HTML avg ms/update',fmt(avg(a,'ns')/1e6),fmt(avg(b,'ns')/1e6));
        }
        add(prefix+' delta payload B/update',fmt(avg(a,'bytes')),fmt(avg(b,'bytes')));
        add(prefix+' observed inserted nodes/update',fmt(avg(a,'inserted')),fmt(avg(b,'inserted')));
        add(prefix+' DOM records/update',fmt(avg(a,'mutations')),fmt(avg(b,'mutations')));
        add(prefix+' render/node; panel-body calls/update',fmt(avg(a,'nodes'))+'; '+fmt(avg(a,'panels')),fmt(avg(b,'nodes'))+'; '+fmt(avg(b,'panels')));
        add(prefix+' updates deferred for editing',String(a.reduce((n,x)=>n+x.guarded,0)),String(b.reduce((n,x)=>n+x.guarded,0)));
        add(prefix+' stats patched/slow/inserted/mutations per update',
          ['patched','slow','statsInserted','statsMutations'].map(k=>fmt(avg(a,k))).join('/'),
          ['patched','slow','statsInserted','statsMutations'].map(k=>fmt(avg(b,k))).join('/'));
      }
      const retained=x=>[x.frames,x.focus,x.selection,x.draft].map(v=>v?'yes':'no').join('/');
      add(transport+' iframe/focus/selection/IME retained (336 updates, legacy editor sampled before release)',retained(legacy.stability),retained(json.stability));
      add(transport+' max scrollTop / reading-anchor delta px',fmt(legacy.stability.scroll)+' / '+fmt(legacy.stability.anchor),fmt(json.stability.scroll)+' / '+fmt(json.stability.anchor));
      add(transport+' initial transferred B (cold browser cache)',legacy.first.bytes,json.first.bytes);
      if(measured) {
        add(transport+' navigation to populated + initial stream ms',fmt(legacy.first.ms),fmt(json.first.ms));
        add(transport+' post-GC JS heap start/mid/end B',legacy.heaps.join('/'),json.heaps.join('/'));
      }
      add(transport+' cache peak total B / entries','n/a',json.cachePeak.bytes+' / '+json.cachePeak.entries);
      add(transport+' cache peak unprotected B / entries (caps 4194304 / 512)','n/a',json.cachePeak.unprotectedBytes+' / '+json.cachePeak.unprotectedEntries);
      add(transport+' cache end protected / unprotected entries / evictions','n/a',json.cache.protectedEntries+' / '+json.cache.unprotectedEntries+' / '+json.cache.evictions);
      add(transport+' slowReasons','n/a','all zero');
    }
    console.log('| metric | legacy | board_json_v1 |\n| --- | --- | --- |\n'+rows.join('\n'));
    console.log('Wire measurement: CDP received board event payload UTF-8 bytes; WS includes JSON envelope, SSE counts event data (transport framing excluded). First-load bytes: CDP loadingFinished encodedDataLength plus initial board event payload. Active fragments are protected; 4 MiB/512 caps apply to the unprotected LRU.');
  } finally {await browser.close();}
})().catch(error=>{console.error(error);process.exit(1);});
