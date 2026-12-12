const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, controls, transport, unsupportedBase] = process.argv.slice(2);

// The product uses WebSocket. The fixture also exercises its decoded handlers
// through the real SSE endpoint without adding another production transport.
function transportProbe(kind) {
  const Native = window.WebSocket;
  window.__streams = [];
  window.__messages = [];
  window.__queries = [];
  window.__tamper = null;
  function deliver(socket, raw) {
    const m = JSON.parse(raw);
    window.__messages.push(m);
    if (m.event === 'board-json-delta' && window.__tamper) {
      if (window.__tamper === 'base') m.data.base_rev = 'bj1:stale';
      if (window.__tamper === 'fragment') {
        const t = Object.values(m.data.topic_upserts)[0];
        t.nodes[t.root].ref = 'missing-fragment';
      }
      window.__tamper = null;
      window.__rejectedSection = document.querySelector('section.topic[data-topic="alpha"]');
      window.__rejectedHTML = window.__rejectedSection.outerHTML;
    }
    if (m.event === 'board-json-snapshot' && window.__rejectedSection) {
      window.__atomicPreserved = window.__rejectedSection === document.querySelector('section.topic[data-topic="alpha"]') &&
        window.__rejectedHTML === window.__rejectedSection.outerHTML;
    }
    socket.onmessage?.({ data: JSON.stringify(m) });
  }
  class Probe {
    static OPEN = 1; static CLOSED = 3;
    readyState = 0;
    constructor(url) {
      if (window.__mismatchNext) {
        const parsed = new URL(url); parsed.searchParams.set('board_json_rev', 'bj1:mismatch');
        url = parsed.href; window.__mismatchNext = false;
      }
      window.__queries.push(url);
      window.__streams.push(this);
      if (kind === 'sse') {
        this.native = new EventSource(url.replace(/^ws/, 'http'));
        for (const event of ['region','resumed','board-topics','board-json-snapshot','board-json-delta','rail-rows','tree-rows','entry-rows','panel-rows','tracker','wb-items','companion']) {
          this.native.addEventListener(event, ev => deliver(this, JSON.stringify({event, data: JSON.parse(ev.data)})));
        }
        this.native.onopen = () => { this.readyState = 1; this.onopen?.(); };
        this.native.onerror = () => this.onerror?.();
      } else {
        this.native = new Native(url);
        this.native.onopen = () => { this.readyState = 1; this.onopen?.(); };
        this.native.onmessage = ev => deliver(this, ev.data);
        this.native.onclose = () => { this.readyState = 3; this.onclose?.(); };
        this.native.onerror = () => this.onerror?.();
      }
    }
    send(raw) { if (kind === 'ws' && this.native.readyState === 1) this.native.send(raw); }
    close() { this.readyState = 3; this.native.close(); }
    drop() { this.close(); this.onclose?.(); }
  }
  window.WebSocket = Probe;
}

(async () => {
  const browser = await chromium.launch({headless:true});
  try {
    const context = await browser.newContext({viewport:{width:1440,height:1000},locale:'en-US',reducedMotion:'reduce'});
    await context.addInitScript(transportProbe, transport);
    // Expose closure state only in this fixture. Scheduling, patching and legacy
    // fallback remain the shipped implementations; wrappers only count calls.
    await context.route('**/s/**', async route => {
      if (route.request().resourceType() !== 'script') return route.continue();
      const response = await route.fetch();
      let body = await response.text();
      const marker = '  doc.addEventListener("focusout", boardJsonRetry);';
      if (body.includes(marker)) body = body.replace(marker, `
        window.__jsonTest = {
          state: () => ({pending:Object.keys(boardPending), retry:boardJsonRetryPending,
            queued:pendingRegions.has("board"), dirty:boardJsonReconcileDirty,
            th:boardJsonInput?.hashes.alpha}),
          slow: () => { boardJsonSlow = true; },
          calls: {},
        };
        const track = (name, fn) => function (...args) {
          const calls = window.__jsonTest.calls;
          calls[name] = (calls[name] || 0) + 1;
          return fn.apply(this, args);
        };
        bindCapsuleNotes = track("bindCapsuleNotes", bindCapsuleNotes);
        applySent = track("applySent", applySent);
        syncChips = track("syncChips", syncChips);
        syncWbUpdateItems = track("syncWbUpdateItems", syncWbUpdateItems);
        boardJsonApplied = track("boardJsonApplied", boardJsonApplied);
        queueRegionApply = track("queueRegionApply", queueRegionApply);
      ` + marker);
      await route.fulfill({response, body});
    });
    const tab = await context.newPage(), errors=[];
    tab.on('pageerror', e=>errors.push(e.message));
    async function open(tab, origin=base) {
      await tab.goto(origin+'/s/boardsession');
      const host=tab.locator('iframe.sframe.on'); await host.waitFor({state:'visible'});
      return (await host.elementHandle()).contentFrame();
    }
    async function draft(page) {
      await page.locator('section.topic[data-topic="alpha"] iframe.doc-frame').first().waitFor({state:'attached'});
      // Legacy read staging also holds appends when their old current marker
      // is exposed. Keep the live editor and frame in view with the timeline
      // below the viewport, so this fixture exercises editor protection alone.
      await page.addStyleTag({content:'section.topic[data-topic="alpha"] .wb-history { margin-top: 1500px; }'});
      await page.locator('section.topic[data-topic="alpha"]').evaluate(el => window.WsBoardAnchor.select(el,{smooth:false}));
      await page.evaluate(()=>{
        const section=document.querySelector('section.topic[data-topic="alpha"]');
        const card=section.querySelector('.card.policy');
        card.querySelector('.note-toggle').click();
        const popup=window.BoardPopupComposer.shared(), input=popup.getEditorElement();
        input.focus();
        if (input.tagName === 'TEXTAREA') input.value='unsent IME draft';
        else input.textContent='unsent IME draft';
        input.dispatchEvent(new InputEvent('input',{bubbles:true,inputType:'insertText',data:'unsent IME draft'}));
        if (input.tagName === 'TEXTAREA') input.setSelectionRange(2,8);
        else {
          const node=input.firstChild, range=document.createRange();
          range.setStart(node,2);range.setEnd(node,8);
          const selection=getSelection();selection.removeAllRanges();selection.addRange(range);
        }
        input.dispatchEvent(new CompositionEvent('compositionstart',{bubbles:true,data:'draft'}));
        input.dispatchEvent(new CompositionEvent('compositionupdate',{bubbles:true,data:'draft'}));
        const option=card.querySelector('.opt[data-opt="a"]'); option.setAttribute('aria-pressed','true');
        window.__identity={section,card,input,option,frame:section.querySelector('iframe.doc-frame')};
      });
    }
    const page=await open(tab);
    await page.waitForFunction(()=>window.__wsBoardJsonStats?.snapshots===1);
    // Establish the initial adopted apply, then deliver idle edit events in one
    // task. Two frame boundaries drain the region scheduler deterministically.
    await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))));
    const idle = await page.evaluate(async ()=>{
      const stats=window.__wsBoardJsonStats;
      const before=[stats.retries,stats.patched,stats.mutations];
      for (const name of ['compositionend','focusout','wb:note-change']) document.dispatchEvent(new Event(name,{bubbles:true}));
      await new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)));
      return [before,[stats.retries,stats.patched,stats.mutations]];
    });
    assert.deepEqual(idle[0],idle[1],'idle IME/blur/note events perform no board pass');
    const update=async op=>{ const res=await fetch(controls+'?op='+op); assert.equal(res.status,204); };
    async function drained(frame) {
      await frame.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))));
    }
    // Two independent deferrals, then a slow/legacy retry, with no new server
    // message after protection ends. Each cycle must return to a truly idle queue.
    for (const protection of ['ime', 'field', 'fallback']) {
      await page.addStyleTag({content:'section.topic[data-topic="alpha"] .wb-history { margin-top:1500px; }'});
      const before = await page.evaluate(kind=>{
        const head=document.querySelector('section.topic[data-topic="alpha"] .tophead');
        const control=document.createElement(kind==='ime'?'button':'input');
        head.append(control); control.focus(); window.__heldControl=control;
        if(kind==='ime') control.dispatchEvent(new CompositionEvent('compositionstart',{bubbles:true}));
        return document.querySelector('section.topic[data-topic="alpha"]').getAttribute('data-th');
      }, protection);
      await update('append');
      await page.waitForFunction(()=>window.__jsonTest.state().pending.includes('alpha'));
      assert.equal(await page.evaluate(()=>document.querySelector('section.topic[data-topic="alpha"]').getAttribute('data-th')),before);
      const fallbackBefore=await page.evaluate(()=>window.__jsonTest.calls.boardJsonApplied||0);
      const gated=await page.evaluate(kind=>{
        const queuedBefore=window.__jsonTest.calls.queueRegionApply||0;
        const c=window.__heldControl;
        if(kind==='ime') c.dispatchEvent(new CompositionEvent('compositionend',{bubbles:true}));
        c.blur(); c.remove(); getSelection().removeAllRanges();
        // The first event queues a real retry; later events hit the pending gate.
        document.dispatchEvent(new Event('wb:note-change'));
        const first=window.__jsonTest.state();
        document.dispatchEvent(new Event('wb:note-change'));
        if(kind==='fallback') window.__jsonTest.slow();
        return [first,window.__jsonTest.state(),(window.__jsonTest.calls.queueRegionApply||0)-queuedBefore];
      }, protection);
      assert.equal(gated[0].retry,true); assert.equal(gated[0].queued,true);
      assert.deepEqual(gated[0],gated[1],'duplicate triggers preserve one pending retry');
      assert.equal(gated[2],1,'pending retry suppresses additional scheduler calls');
      await page.waitForFunction(()=>{
        const s=window.__jsonTest.state();
        return !s.pending.length && !s.retry && !s.queued &&
          document.querySelector('section.topic[data-topic="alpha"]').getAttribute('data-th')===s.th;
      });
      if(protection==='fallback') assert(await page.evaluate(n=>(window.__jsonTest.calls.boardJsonApplied||0)>n,fallbackBefore),'legacy apply clears retry gate');
      const stable=await page.evaluate(()=>[window.__wsBoardJsonStats.retries,window.__jsonTest.calls.boardJsonApplied||0]);
      await page.evaluate(()=>{
        for(const name of ['focusout','compositionend','wb:note-change']) document.dispatchEvent(new Event(name));
      });
      assert.deepEqual(await page.evaluate(()=>window.__jsonTest.state().queued),false,'idle events queue nothing');
      await drained(page);
      assert.deepEqual(await page.evaluate(()=>[window.__wsBoardJsonStats.retries,window.__jsonTest.calls.boardJsonApplied||0]),stable);
    }
    await draft(page);
    for(let i=1;i<=3;i++) {
      await update('append');
      await page.waitForFunction(n=>window.__wsBoardJsonStats.deltas>=n,i+3);
      await page.evaluate(()=>new Promise(requestAnimationFrame));
      assert.deepEqual(await page.evaluate(()=>{
        const x=window.__identity;
        return [x.section===document.querySelector('section.topic[data-topic="alpha"]'),x.card===document.getElementById(x.card.id),
          x.input===window.BoardPopupComposer.shared().getEditorElement(),x.frame===x.section.querySelector('iframe.doc-frame'),document.activeElement===x.input,
          window.BoardPopupComposer.shared().getValue(),x.input.selectionStart??getSelection().anchorOffset,
          x.input.selectionEnd??getSelection().focusOffset,x.option.getAttribute('aria-pressed')];
      }),[true,true,true,true,true,'unsent IME draft',2,8,'true']);
    }
    const probe=await (await fetch(controls+'?op=probe')).json(); assert.equal(probe['render/topic-html']||0,0);

    assert(await page.evaluate(()=>window.__wsBoardJsonStats.patched>0),'gate reached fast patching');

    await update('settle');
    await page.locator('.wb-csr-conflict').waitFor({state:'attached'});
    assert.equal(await page.evaluate(()=>window.BoardPopupComposer.shared().getValue()),'unsent IME draft');
    // Blur/compositionend retries must preserve a remaining pressed draft.
    const retries=await page.evaluate(()=>window.__wsBoardJsonStats.retries);
    await page.evaluate(()=>{
      window.__identity.input.dispatchEvent(new CompositionEvent('compositionend',{bubbles:true}));
      window.__identity.input.blur();
    });
    await page.waitForFunction(n=>window.__wsBoardJsonStats.retries>n,retries);
    assert.equal(await page.evaluate(()=>window.BoardPopupComposer.shared().getValue()),'unsent IME draft');
    const noteRetries=await page.evaluate(()=>window.__wsBoardJsonStats.retries);
    await page.evaluate(()=>document.dispatchEvent(new Event('wb:note-change',{bubbles:true})));
    await page.waitForFunction(n=>window.__wsBoardJsonStats.retries>n,noteRetries);
    const dismissCalls=await page.evaluate(()=>({...window.__jsonTest.calls}));
    await page.locator('.wb-csr-conflict-dismiss').click();
    await page.waitForFunction(()=>!document.querySelector('.wb-csr-conflict') && !window.__jsonTest.state().retry);
    for(const name of ['bindCapsuleNotes','applySent','syncChips','syncWbUpdateItems']) {
      assert(await page.evaluate(({name,before})=>(window.__jsonTest.calls[name]||0)>(before[name]||0),{name,before:dismissCalls}),name+' reconciles after synchronous dismissal');
    }
    const correction=page.locator('section.topic[data-topic="alpha"] button[data-bpc-trigger]').first();
    await correction.evaluate(el=>{ if(!el.wbBound) throw new Error('dismissed control is unbound'); el.click(); });
    assert.equal(await page.evaluate(()=>window.BoardPopupComposer.shared().isOpen()),true,'new correction control opens editor');
    await page.evaluate(()=>window.BoardPopupComposer.shared().discard());

    for(const tamper of ['base','fragment']) {
      const before=await page.evaluate(()=>window.__wsBoardJsonStats.snapshots);
      await page.evaluate(mode=>window.__tamper=mode,tamper);
      await update('append');
      await page.waitForFunction(n=>window.__wsBoardJsonStats.snapshots>n,before);
      assert.equal(await page.evaluate(()=>window.__atomicPreserved),true,'rejection leaves DOM untouched until snapshot');
      assert.equal(await page.evaluate(()=>new URL(window.__queries.at(-1)).searchParams.has('board_json_rev')),false,'recovery requests full snapshot');
    }
    await page.evaluate(()=>{window.__messages.length=0;window.__streams.at(-1).drop();});
    await page.waitForFunction(()=>window.__messages.some(m=>m.event==='resumed'&&m.data.regions.includes('board-json')));
    assert.equal(await page.evaluate(()=>window.__messages.some(m=>m.event==='board-json-snapshot')),false);
    assert.equal(await page.evaluate(()=>new URL(window.__queries.at(-1)).searchParams.get('h').split(',').some(v=>v.startsWith('board.'))),false);
    const snapshots=await page.evaluate(()=>window.__wsBoardJsonStats.snapshots);
    await page.evaluate(()=>{window.__mismatchNext=true;window.__streams.at(-1).drop();});
    await page.waitForFunction(n=>window.__wsBoardJsonStats.snapshots>n,snapshots);

    // The protected-editor checks are complete. Release the test draft before
    // switching to legacy mode, whose whole-topic hold deliberately keeps it.
    await page.evaluate(()=>{
      window.BoardPopupComposer.shared().discard();
      getSelection().removeAllRanges();
      document.activeElement?.blur();
    });
    await update('fail');
    await page.waitForFunction(()=>window.__wsBoardJsonStats.downgrades>0);
    const resetMessages=await page.evaluate(()=>window.__messages.length);
    await update('reset');
    await page.waitForFunction(n=>window.__messages.slice(n).some(m=>
      m.event.startsWith('board-json-') || m.event==='board-topics' || m.event==='region' && m.data.name==='board'),resetMessages);
    // Legacy mode correctly stages the reset's changed exposed bytes even
    // after editor cleanup. Acknowledge that snapshot through the public pill.
    await page.waitForFunction(()=>window.wbPill?.pending>0);
    assert.equal(await page.evaluate(()=>window.wbPill.pending>0),true,'legacy reset is staged behind the pill');
    await page.evaluate(()=>window.wbPill.apply());
    await page.waitForFunction(()=>document.querySelector('.card.policy'));
    await tab.close();

    const deletionTab=await context.newPage();
    const deletion=await open(deletionTab);
    await deletion.waitForFunction(()=>window.__wsBoardJsonStats?.snapshots===1);
    // Exercise the shipped controller with a mounted, adopted real topic and
    // protected patch, then remove it through each canonical input path.
    await deletion.evaluate(async () => {
      const mod = await import(document.querySelector('[data-board-json-module]').dataset.boardJsonModule);
      const snapshot = window.__messages.find(m => m.event === 'board-json-snapshot').data;
      for (const kind of ['delta', 'snapshot']) {
        const ctrl = mod.createBoardJson({wsT:key=>key, isProtected:()=>true,
          caps:{maxUnprotectedEntries:0,maxUnprotectedBytes:0}});
        if (!ctrl.applySnapshot(snapshot).ok) throw new Error('baseline rejected');
        const holder = document.createElement('div');
        holder.innerHTML = ctrl.assembleTopic('alpha');
        const section = holder.firstElementChild;
        document.body.append(holder);
        try {
          if (!ctrl.adopt(section) || ctrl.stats().appliedCount !== 1) throw new Error('adoption failed');
          const changed = structuredClone(snapshot.topics.alpha);
          changed.th = 'aaaaaaaaaaaaaaaa';
          const head = Object.values(changed.nodes).find(n => n.kind === 'head');
          head.ref = 'release-test-head';
          if (!ctrl.applyDelta({base_rev:ctrl.rev(),rev:'changed',topic_upserts:{alpha:changed},
            content_dict:{'release-test-head':{hash:'release-test-head',kind:'node',html:'<header class="tophead">changed</header>'}}}).ok)
            throw new Error('update rejected');
          if (ctrl.patchTopic(section,'alpha').status !== 'deferred') throw new Error('patch must defer');
          if (kind === 'delta') {
            if (!ctrl.applyDelta({base_rev:ctrl.rev(),rev:'removed',topic_order:[],
              topic_removes:ctrl.order()}).ok) throw new Error('removal rejected');
          } else {
            if (!ctrl.applySnapshot({...snapshot,rev:'removed',topics:{},topic_order:[]}).ok)
              throw new Error('snapshot rejected');
          }
          if (ctrl.applied('alpha') || ctrl.stats().appliedCount !== 0 || ctrl.stats().protectedEntries !== 1)
            throw new Error('removed topic retains applied pins');
          // Reintroduce the name before retry: stale deferred work must not
          // resurrect a patch against the old mounted section.
          if (!ctrl.applySnapshot(snapshot).ok) throw new Error('reintroduction rejected');
          if (Object.keys(ctrl.retryDeferred()).length) throw new Error('stale deferred section retained');
          ctrl.applyDelta({base_rev:ctrl.rev(),rev:'gone-again',topic_order:[],topic_removes:ctrl.order()});
          if (ctrl.patchTopic(section,'alpha').status !== 'fallback') throw new Error('missing-topic fallback');
          if (Object.keys(ctrl.retryDeferred()).length || ctrl.stats().appliedCount) throw new Error('retry retains removed topic');
        } finally { holder.remove(); }
      }
    });
    await draft(deletion);
    await update('delete');
    // The shared read guard may stage this deletion behind the pill when its
    // changed rows are exposed (observed in this fresh tab: pending=1,
    // data-board-held=moved, old bytes kept). The draft must survive the hold,
    // and the user's pill release must still reach keyed conflict deferral.
    await deletion.waitForFunction(()=>window.__wsBoardJsonStats.deltas>=1 &&
      (window.wbPill?.pending>0 || document.querySelector('.wb-csr-conflict')));
    if (await deletion.evaluate(()=>!document.querySelector('.wb-csr-conflict') && window.wbPill.pending>0)) {
      assert.equal(await deletion.evaluate(()=>window.BoardPopupComposer.shared().getValue()),'unsent IME draft','draft survives the staged deletion');
      await deletion.evaluate(()=>window.wbPill.apply());
    }
    await deletion.locator('.wb-csr-conflict').waitFor({state:'attached'}).catch(async error=>{
      console.error('deletion diagnostics',await deletion.evaluate(()=>({
        stats:window.__wsBoardJsonStats, messages:window.__messages.slice(-6),
        card:document.getElementById(window.__identity.card.id)?.outerHTML
      })));
      throw error;
    });
    assert.equal(await deletion.evaluate(()=>window.BoardPopupComposer.shared().getValue()),'unsent IME draft');
    await deletion.locator('.wb-csr-conflict-dismiss').click();
    await deletion.waitForFunction(()=>!document.getElementById(window.__identity.card.id));
    await deletionTab.close();

    await update('reset');
    const old=await context.newPage(); await old.addInitScript(()=>localStorage.setItem('ws.boardJson','0'));
    const oldPage=await open(old);
    await oldPage.waitForFunction(()=>window.__messages.some(m=>m.event==='region'&&m.data.name==='panels'));
    await update('append');
    await oldPage.waitForFunction(()=>window.__messages.some(m=>m.event==='board-topics'));
    assert.equal(await oldPage.evaluate(()=>window.__queries.filter(v=>v.includes('/s/boardsession/events')).every(v=>!new URL(v).searchParams.has('board_json_v1'))),true);
    assert.equal(await oldPage.evaluate(()=>window.__messages.some(m=>m.event.startsWith('board-json-'))),false);
    await old.close();

    const unsupportedTab=await context.newPage();
    const unsupported=await open(unsupportedTab,unsupportedBase);
    await unsupported.waitForFunction(()=>window.__messages.some(m=>m.event==='region'&&m.data.name==='panels'));
    await update('legacy');
    await unsupported.waitForFunction(()=>window.__messages.some(m=>m.event==='board-topics'||m.event==='region'&&m.data.name==='board'));
    await unsupported.waitForFunction(()=>{
      if (document.querySelector('section.topic[data-topic="alpha"] .tname')?.textContent.includes('Alpha ')) return true;
      return Array.from(document.querySelectorAll('.wb-oq-top .oq-updates')).some(el=>el.getClientRects().length>0);
    });
    const release=unsupported.locator('.wb-oq-top .oq-updates');
    if (await release.isVisible()) await release.click();
    await unsupported.waitForFunction(()=>document.querySelector('section.topic[data-topic="alpha"] .tname')?.textContent.includes('Alpha '));
    assert.equal(await unsupported.evaluate(()=>window.__queries.some(v=>new URL(v).searchParams.has('board_json_v1'))),true);
    assert.equal(await unsupported.evaluate(()=>window.__messages.some(m=>m.event==='board-topics'||m.event==='region'&&m.data.name==='board')),true);
    assert.equal(await unsupported.evaluate(()=>window.__wsBoardJsonStats.snapshots),0);
    assert.deepEqual(errors,[]);
    console.log(transport+': live input/IME/frame identities; settle/delete conflicts; deferred retry; atomic recovery; matching/mismatched resume; legacy downgrade, opt-out, unsupported source passed');
  } finally {await browser.close();}
})().catch(e=>{console.error(e);process.exit(1);});
