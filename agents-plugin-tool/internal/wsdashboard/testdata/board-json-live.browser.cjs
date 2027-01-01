const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, controls, transport, unsupportedBase] = process.argv.slice(2);

// The product uses WebSocket. The fixture also exercises its decoded handlers
// through the real SSE endpoint without adding another production transport.
function transportProbe(kind) {
  const Native = window.WebSocket;
  // Catch even a badge added and removed in the same render.
  const badge = '.oq-updates, .oq-pull, .board-hold-tag, .board-updated';
  new MutationObserver((records, observer) => {
    for (const record of records) for (const node of record.addedNodes) {
      if (node.nodeType !== 1 || !(node.matches(badge) || node.querySelector(badge))) continue;
      observer.disconnect();
      throw new Error('Board update badge mounted');
    }
  }).observe(document, {childList:true, subtree:true});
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

// Injected as source at the listener marker, so every name below resolves in the
// dashboard bundle's own closure. Each wrapper observes one shipped function and
// always delegates to it.
function focusedHooks() {
  const probe = window.__jsonTest;
  const CARD_INDEX = '.card.policy[data-id], .arow[data-id], .ckrow[data-id]:not([data-assumed]), .ckrow[data-item]';

  // Which events reach the retry listener, and which of them queue a retry.
  probe.retryEvents = {};
  const retry = boardJsonRetry;
  boardJsonRetry = function (event) {
    const key = event ? event.type : 'direct', before = boardJsonRetryPending;
    const row = probe.retryEvents[key] || (probe.retryEvents[key] = {seen: 0, composed: [], owned: 0, queued: 0});
    row.seen++;
    // Only the browser's own composition events carry text; the shipped editor
    // re-dispatches plain ones. Chromium marks its compositionend untrusted.
    if (event instanceof CompositionEvent) row.composed.push(event.data);
    if (event && boardJsonEditorTarget(event.target)) row.owned++;
    const result = retry.apply(this, arguments);
    if (!before && boardJsonRetryPending) row.queued++;
    return result;
  };
  probe.boardQueued = 0;
  probe.swaps = 0;
  probe.morphs = 0;
  const swapFn = swap;
  swap = function () {
    if (arguments[0] === "board") probe.swaps++;
    return swapFn.apply(this, arguments);
  };
  const morphFn = morphBoard;
  morphBoard = function () {
    probe.morphs++;
    return morphFn.apply(this, arguments);
  };
  const queue = queueRegionApply;
  queueRegionApply = function (ev) {
    if (ev && ev.name === 'board') probe.boardQueued++;
    return queue.apply(this, arguments);
  };

  // One sweep is one resumed wbUpdateSyncSteps cursor; one slice is one resume.
  let slice = null;
  probe.resetSweeps = () => {
    probe.sweeps = {started: 0, completed: 0, slices: 0, lookupSlices: 0, chips: 0, boardIndexes: 0, leakedPasses: 0};
  };
  probe.resetSweeps();
  const hydrate = hydrateWbUpdateChip;
  hydrateWbUpdateChip = function () {
    if (slice) slice.chips++;
    return hydrate.apply(this, arguments);
  };
  const syncSteps = wbUpdateSyncSteps;
  wbUpdateSyncSteps = function (scope, hasTime) {
    const steps = syncSteps(scope, hasTime), board = region('board');
    let started = false;
    return {
      next() {
        const stats = probe.sweeps, native = board.querySelectorAll;
        if (!started) { started = true; stats.started++; }
        slice = {chips: 0};
        stats.slices++;
        board.querySelectorAll = function (sel) {
          if (sel.startsWith(CARD_INDEX)) stats.boardIndexes++;
          return native.call(this, sel);
        };
        try {
          const next = steps.next();
          if (next.done) stats.completed++;
          return next;
        } finally {
          delete board.querySelectorAll;
          stats.chips += slice.chips;
          if (slice.chips) stats.lookupSlices++;
          if (wbUpdateQueryBoard().getPass()) stats.leakedPasses++;
          slice = null;
        }
      },
      return(value) { return steps.return(value); },
      [Symbol.iterator]() { return this; },
    };
  };
  probe.sweep = (scope, everyNth) => {
    let checks = 0;
    const steps = everyNth ? wbUpdateSyncSteps(scope, () => ++checks % everyNth !== 0) : wbUpdateSyncSteps(scope);
    while (!steps.next().done);
  };
  probe.entriesRoot = () => entriesBox() || doc.body;
  probe.search = () => boardStubSearch();
  probe.stubs = () => {
    const st = stubSt();
    return {searches: st.searches, owed: st.chips,
      idle: !st.settle && !st.drain && !st.tail && !st.reconcile && !st.load && !st.queue.length && !st.mount.length};
  };

  // Wrap the real lazy descriptors once, even when a delta reuses them.
  probe.extraReads = [];
  const observed = new WeakSet();
  const receive = boardJsonReceive;
  boardJsonReceive = function () {
    const input = receive.apply(this, arguments);
    if (!input) return input;
    for (const name of input.order) {
      if (!name.startsWith('untouched-')) continue;
      const descriptor = Object.getOwnPropertyDescriptor(input.topics, name);
      const get = descriptor.get;
      if (observed.has(get)) continue;
      descriptor.get = function () { probe.extraReads.push(name); return get.call(this); };
      observed.add(descriptor.get);
      Object.defineProperty(input.topics, name, descriptor);
    }
    return input;
  };
  probe.displayed = () => ({
    shown:boardRendered.hashes.alpha, canonical:boardJsonInput.hashes.alpha,
    lazy:boardRendered.order.filter(name => name.startsWith('untouched-') &&
      observed.has(Object.getOwnPropertyDescriptor(boardRendered.topics,name).get)).length,
    reads:probe.extraReads.slice(),
  });

  // Forced whole-board sent passes only; hydration's scoped calls are separate.
  probe.sentRuns = [];
  let run = null;
  const sent = applySent, query = boardQ, item = boardItem;
  applySent = function (force, scope) {
    if (!force || scope) return sent.apply(this, arguments);
    run = {selectors: [], itemLookups: 0};
    probe.sentRuns.push(run);
    try { return sent.apply(this, arguments); } finally { run = null; }
  };
  boardQ = function (sel) { if (run) run.selectors.push(sel); return query.apply(this, arguments); };
  boardItem = function () { if (run) run.itemLookups++; return item.apply(this, arguments); };
  probe.focused = true;
}

(async () => {
  const browser = await chromium.launch({headless:true});
  try {
    const submissions=[], injections=[], errors=[];
    async function boardContext(viewport) {
      const context = await browser.newContext({viewport:viewport||{width:1440,height:1000},locale:'en-US',reducedMotion:'reduce'});
      require('../../wstestutil/js/testwait.cjs').applyDefaultTimeouts(context);
      context.on('page', page=>page.on('pageerror', e=>errors.push(e.stack||e.message)));
      context.on('request', req=>{
        const path=new URL(req.url()).pathname;
        if (req.method()==='POST' && /\/(message|steer|steer-all|answer|reply)$/.test(path)) submissions.push(path);
      });
      await context.addInitScript(transportProbe, transport);
      await context.route('**/s/**', instrument);
      return context;
    }
    // Expose closure state only in this fixture. Scheduling, patching and legacy
    // fallback remain the shipped implementations; wrappers only count calls.
    async function instrument(route) {
      if (route.request().resourceType() !== 'script') return route.continue();
      const response = await route.fetch();
      let body = await response.text();
      const marker = '  doc.addEventListener("focusout", boardJsonRetry);';
      const found = body.split(marker).length - 1;
      if (found) injections.push(found);
      if (found) body = body.replace(marker, () => `
        window.__jsonTest = {
          state: () => ({pending:Object.keys(boardPending), retry:boardJsonRetryPending,
            queued:pendingRegions.has("board"), dirty:boardJsonReconcileDirty,
            th:boardJsonInput?.hashes.alpha}),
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
        boardApplied = track("boardApplied", boardApplied);
        queueRegionApply = track("queueRegionApply", queueRegionApply);
        (${focusedHooks})();
      ` + marker);
      await route.fulfill({response, body});
    }
    const context = await boardContext();
    const tab = await context.newPage();
    async function open(tab, origin=base) {
      await tab.goto(origin+'/s/boardsession');
      const host=tab.locator('iframe.sframe.on'); await host.waitFor({state:'visible'});
      return (await host.elementHandle()).contentFrame();
    }
    const update=async op=>{ const res=await fetch(controls+'?op='+op); assert.equal(res.status,204); };
    async function drained(frame) {
      await frame.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))));
    }
    async function draft(page) {
      await page.locator('section.topic[data-topic="alpha"] iframe.doc-frame').first().waitFor({state:'attached'});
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
        window.__identity={section,card,input,option,frame:section.querySelector('iframe.doc-frame'),
          entries:section.querySelectorAll('.wb-entry').length};
      });
    }
    async function closeDraft(tab, frame, kind) {
      // Escape saves the note and uncovers the conflict actions behind the popup.
      await frame.evaluate(()=>__identity.input.focus());
      await tab.keyboard.press('Escape');
      await frame.waitForFunction(()=>!BoardPopupComposer.shared().isOpen() &&
        !__jsonTest.state().queued && !__jsonTest.state().retry);
      assert.deepEqual(await frame.evaluate(()=>{
        const card=__identity.card;
        return [document.querySelector('.card.policy')===card, WsBoardNotes.get('item:'+card.dataset.id)?.text,
          card.querySelector('.wb-csr-conflict')?.dataset.wbCsrConflictKind, __jsonTest.state().pending];
      }),[true,'unsent IME draft',kind,['alpha']],'closing the editor retains the original card, note and conflict');
    }
    // A renamed or duplicated listener line must fail here, not as a later
    // timeout or as counters that silently never move.
    async function assertInjected(frame) {
      await frame.waitForFunction(()=>document.readyState==='complete');
      assert(injections.length>0,'the retry listener marker is present in a served script');
      assert(injections.every(n=>n===1),'each dashboard bundle carries the marker exactly once: '+injections);
      assert.equal(await frame.evaluate(()=>window.__jsonTest?.focused),true,'instrumentation ran to completion');
    }
    // Opt-in visual evidence: BOARD_JSON_CAPTURE=1 with `go test -v` prints cropped
    // JPEGs from the ws subtest as "WS_CAPTURE <name> data:image/jpeg;base64,...",
    // one per line. No WS_ prefix: the package's TestMain unsets those.
    const captures = process.env.BOARD_JSON_CAPTURE==='1' && transport==='ws';
    let captured = 0;
    // Protocol-driven composition paints a yellow span behind the light text.
    const READABLE='.wsc-editor{color:#111!important}';
    async function capture(tab, frame, name, selectors, {width=520, height=340, style}={}) {
      if (!captures) return;
      const host = await tab.locator('iframe.sframe.on').boundingBox();
      const box = await frame.evaluate(list=>{
        const rects=list.map(sel=>document.querySelector(sel)).filter(Boolean).map(el=>el.getBoundingClientRect()).filter(r=>r.width&&r.height);
        if (!rects.length) return null;
        const x=Math.max(0,Math.min(...rects.map(r=>r.left))-8), y=Math.max(0,Math.min(...rects.map(r=>r.top))-8);
        return {x,y,width:Math.min(innerWidth,Math.max(...rects.map(r=>r.right))+8)-x,height:Math.min(innerHeight,Math.max(...rects.map(r=>r.bottom))+8)-y};
      },selectors);
      assert(box,'capture '+name+' has a visible region');
      const image = await tab.screenshot({type:'jpeg',quality:40,scale:'css',style,
        clip:{x:host.x+box.x,y:host.y+box.y,width:Math.min(box.width,width),height:Math.min(box.height,height)}});
      const text = image.toString('base64');
      captured += text.length;
      console.log('WS_CAPTURE '+name+' data:image/jpeg;base64,'+text);
      assert(captured<40*1024,'captures stay under 40 KiB encoded: '+captured);
    }
    async function shot(tab, name) {
      const dir=process.env.WS_BOARD_HOLD_SHOTS;
      if (dir && transport==='ws') await tab.screenshot({path:require('node:path').join(dir,'board-'+name+'.png')});
    }
    const summary = {};
    async function focusedBoardChecks() {
      await update('reset');
      // A new tab alone can restore a prior scenario's saved pick for the same item.
      const focusContext=await boardContext();
      const focusTab=await focusContext.newPage();
      const batches=[];
      await focusTab.route(/\/board\/topics\?/, async route=>{
        const names=new URL(route.request().url()).searchParams.getAll('name');
        batches.push(names);
        await route.fulfill({json:{topics:names.map(name=>({name,hash:'h-'+name,
          html:'<section class="topic" data-topic="'+name+'" data-th="h-'+name+'"><header class="tophead"><span class="tname">'+name+'</span></header><p>filled</p></section>'}))}});
      });
      const focus=await open(focusTab);
      await assertInjected(focus);
      await focus.waitForFunction(()=>window.__wsBoardJsonStats?.snapshots===1);
      await drained(focus);
      const cdp=await focusContext.newCDPSession(focusTab);
      // Native composition: Chromium itself raises the events.
      async function compose(text, steps, during) {
        for (const step of steps) await cdp.send('Input.imeSetComposition',{text:step,selectionStart:step.length,selectionEnd:step.length});
        if (during) await during();
        await cdp.send('Input.insertText',{text});
      }
      const retryState=()=>focus.evaluate(()=>({
        events:structuredClone(window.__jsonTest.retryEvents), queued:window.__jsonTest.boardQueued,
        retries:window.__wsBoardJsonStats.retries, pending:window.__jsonTest.state().pending,
        shown:document.querySelector('section.topic[data-topic="alpha"]').getAttribute('data-th')}));
      const row=(state,type)=>state.events[type]||{seen:0,composed:[],owned:0,queued:0};

      // A focused option is client-only state, not a draft. A real board JSON
      // delta must replace its canonical choice without submitting, holding,
      // or moving focus, and must leave one bounded item-local status line.
      const choiceCard=focus.locator('section.topic[data-topic="alpha"] .card.policy');
      const choiceA=choiceCard.locator('.opt[data-opt="a"]');
      await choiceA.focus();
      await choiceA.click();
      const submissionsBeforeChoice=submissions.length;
      await focus.evaluate(() => {
        window.__choiceCard=document.querySelector('section.topic[data-topic="alpha"] .card.policy');
        window.__choiceOption=window.__choiceCard.querySelector('.opt[data-opt="a"]');
      });
      assert.equal(await choiceA.getAttribute('aria-pressed'),'true','the test starts from a genuinely focused pressed choice');
      await update('revise-X');
      await focus.waitForFunction(() => {
        const card=document.querySelector('section.topic[data-topic="alpha"] .card.policy');
        const state=window.__jsonTest.state();
        const notice=card?.querySelector(':scope > .wb-csr-choice-notice');
        return card?.querySelector('.cbar .title')?.textContent.includes('Revised choice X') &&
          card?.querySelector('.opt[data-opt="a"]')?.getAttribute('aria-pressed')==='false' &&
          notice?.textContent==='Item updated. Selection cleared.' &&
          state.pending.length===0 && !state.queued && !state.retry;
      });
      const choiceAfter=await focus.evaluate(() => {
        const card=window.__choiceCard;
        const notice=card.querySelector(':scope > .wb-csr-choice-notice');
        const rect=notice.getBoundingClientRect();
        return {
          sameCard:card===document.querySelector('section.topic[data-topic="alpha"] .card.policy'),
          focused:document.activeElement===window.__choiceOption,
          pressed:card.querySelector('.opt[data-opt="a"]').getAttribute('aria-pressed'),
          options:[...card.querySelectorAll('.opt')].map(el=>el.textContent.trim()),
          notices:card.querySelectorAll(':scope > .wb-csr-choice-notice').length,
          role:notice.getAttribute('role'), text:notice.textContent,
          oneLine:notice.scrollHeight<=notice.clientHeight && rect.height>0,
          conflicts:card.querySelectorAll('.wb-csr-conflict,.wb-csr-conflict-copy,.wb-csr-conflict-dismiss').length,
          state:window.__jsonTest.state(),
        };
      });
      assert.deepEqual(choiceAfter.options,['aCanonical X','bB'],'the changed choice updates while the unchanged option survives');
      assert.deepEqual(choiceAfter.pressed,'false');
      assert.equal(choiceAfter.sameCard,true);
      assert.equal(choiceAfter.focused,true,'canonical replacement keeps the focused option control');
      assert.deepEqual([choiceAfter.notices,choiceAfter.role,choiceAfter.text,choiceAfter.oneLine],[1,'status','Item updated. Selection cleared.',true]);
      assert.equal(choiceAfter.conflicts,0,'draft-free choice reset owns no conflict actions or hold');
      assert.equal(choiceAfter.state.pending.length,0);
      assert.equal(submissions.length,submissionsBeforeChoice,'choice reconciliation never submits');
      const choiceShotDir=process.env.WS_BOARD_HOLD_SHOTS;
      if (choiceShotDir && transport==='ws') {
        await choiceCard.screenshot({path:require('node:path').join(choiceShotDir,'choice-notice.png')});
      }

      // Replaying the same canonical update replaces no second notice and a
      // real local interaction clears the existing one.
      await update('revise-X');
      await focus.waitForFunction(() => document.querySelectorAll('section.topic[data-topic="alpha"] .card.policy > .wb-csr-choice-notice').length===1);
      await focus.locator('section.topic[data-topic="alpha"] .card.policy .opt[data-opt="b"]').click();
      await focus.waitForFunction(() => document.querySelectorAll('section.topic[data-topic="alpha"] .card.policy > .wb-csr-choice-notice').length===0);
      await focus.evaluate(() => {
        // Keep the next pre-existing editor case independent of this explicit
        // interaction-clear assertion; no server round trip is needed to
        // remove the test-only pressed bit.
        document.querySelector('section.topic[data-topic="alpha"] .card.policy .opt[data-opt="b"]')?.setAttribute('aria-pressed','false');
      });

      // An open empty editor holds its own revision, without inventing a
      // draft. The unrelated chat composer must not retry that pending work.
      await focus.evaluate(()=>{
        window.__boardCard=document.querySelector('section.topic[data-topic="alpha"] .card.policy');
        __boardCard.querySelector('.note-toggle').click();
        const popup=BoardPopupComposer.shared();
        window.__boardEditor=popup.getEditorElement();
        window.__noteKey=popup.currentTarget().key;
      });
      assert.deepEqual(await focus.evaluate(()=>[BoardPopupComposer.shared().getValue(),
        __boardCard.querySelector('.opt[aria-pressed="true"]')?.dataset.opt]),['',undefined],'no prior answer or note');
      await update('revise-empty');
      await focus.waitForFunction(()=>window.__jsonTest.state().pending.includes('alpha'));
      assert.equal(await focus.locator('.wb-csr-conflict').count(),0,'an open empty pen has no draft to resolve');
      // This session has no adapter, so its page renders no chat composer. Mount
      // the template's composer markup outside the board with the shipped input.
      const COMPOSER='#ctext + .wsc-editor';
      await focus.evaluate(()=>{
        if (document.getElementById('ctext')) throw new Error('the page now has its own composer: use it');
        const box=document.createElement('div');
        box.id='composer'; box.className='composer';
        box.innerHTML='<div class="crow"><div class="cfield"><textarea id="ctext" rows="1"></textarea></div></div>';
        document.getElementById('grid').append(box);
        window.WsInput.attach(document.getElementById('ctext'),{managedKeydown:true,features:{markdown:true,capsules:true,autoGrow:true}});
      });
      await focus.locator(COMPOSER).focus();
      await focus.waitForFunction(()=>!__jsonTest.state().retry && !__jsonTest.state().queued);
      const idleBoard=await retryState();
      await compose('한글 입력',['ㅎ','하','한','한ㄱ','한그','한글','한글 이','한글 입','한글 입려','한글 입력'],
        ()=>capture(focusTab,focus,'composer-composing',['#composer'],{style:READABLE}));
      await focus.evaluate(()=>document.activeElement.blur());
      await drained(focus);
      const typed=await retryState();
      assert(await focus.evaluate(sel=>{const el=document.querySelector(sel);return (el.value??el.textContent).includes('한글 입력');},COMPOSER),'the chat composer holds the composed text');
      assert.deepEqual(row(typed,'compositionend').composed.slice(row(idleBoard,'compositionend').composed.length),['한글 입력'],'one native compositionend reached the listener');
      assert(row(typed,'focusout').seen>row(idleBoard,'focusout').seen,'the composer blur reached the listener');
      for (const type of ['compositionend','focusout']) assert.deepEqual([row(typed,type).owned,row(typed,type).queued],[row(idleBoard,type).owned,row(idleBoard,type).queued],'chat composer '+type+' is not board-owned and queues no retry');
      assert.equal(typed.queued,idleBoard.queued,'chat composition queues no board apply');
      assert.equal(typed.retries,idleBoard.retries,'chat composition runs no board retry');
      assert.deepEqual([typed.shown,typed.pending],[idleBoard.shown,idleBoard.pending],'pending edit is untouched');

      // A real remote same-item edit lands before Chromium commits the Korean text.
      await focus.evaluate(()=>window.__boardEditor.focus());
      const beforeBoard=await retryState();
      let uncommitted=null;
      await compose('보드 메모',['ㅂ','보','보드','보드 메','보드 메모'],async()=>{
        const before=await focus.evaluate(()=>__wsBoardJsonStats.deferred);
        await update('revise-composing');
        await focus.waitForFunction(n=>__wsBoardJsonStats.deferred>n && !__jsonTest.state().queued,before);
        assert.deepEqual(await focus.evaluate(()=>[
          document.activeElement===__boardEditor, BoardPopupComposer.shared().getEditorElement()===__boardEditor,
          __boardEditor.value??__boardEditor.textContent, __boardCard===document.querySelector('.card.policy'),
          __jsonTest.state().pending
        ]),[true,true,'보드 메모',true,['alpha']]);
        await shot(focusTab,'korean-ime');
        uncommitted=await retryState();
        assert.equal(row(uncommitted,'compositionend').seen,row(beforeBoard,'compositionend').seen,'composition is still open');
        await focus.evaluate(()=>window.BoardPopupComposer.shared().getElement().setAttribute('data-capture','popup'));
        await capture(focusTab,focus,'composing-with-pending',['[data-capture="popup"]'],{style:READABLE});
      });
      await focus.waitForFunction(n=>window.__wsBoardJsonStats.retries>n && !window.__jsonTest.state().retry,uncommitted.retries);
      const noted=await retryState();
      assert.deepEqual(row(noted,'compositionend').composed.slice(row(beforeBoard,'compositionend').composed.length),['보드 메모'],'one native board compositionend reached the listener');
      // Ordinary note input stays local. Composition completion retries once.
      assert(row(noted,'compositionend').owned>row(uncommitted,'compositionend').owned,'the board editor owns its compositionend');
      assert.equal(noted.retries-uncommitted.retries,1,'the commit runs one board retry');
      assert.equal(await focus.evaluate(()=>window.BoardPopupComposer.shared().getValue()),'보드 메모');
      assert.deepEqual([noted.shown,noted.pending],[beforeBoard.shown,['alpha']],'commit retains the conflicting external draft');
      await focus.locator('[data-wb-csr-conflict-kind="changed"]').waitFor();
      assert.deepEqual(await focus.evaluate(()=>[window.BoardPopupComposer.shared().getValue(),
        window.BoardPopupComposer.shared().getEditorElement()===window.__boardEditor,
        document.querySelector('.card.policy')===window.__boardCard,
        window.__jsonTest.state().pending]),['보드 메모',true,true,['alpha']],'the real conflict retains the editor and draft');
      await capture(focusTab,focus,'released-draft',['[data-capture="popup"]']);

      // Closing the popup leaves the note in its real external store. Control
      // only the clipboard boundary, including an outstanding permission prompt.
      await focusTab.keyboard.press('Escape');
      const copy=focus.locator('.wb-csr-conflict-copy');
      await focus.waitForFunction(()=>!BoardPopupComposer.shared().isOpen() && !__jsonTest.state().retry);
      const saved=()=>focus.evaluate(()=>[
        WsBoardNotes.get(window.__noteKey)?.text, window.__boardCard===document.querySelector('.card.policy'),
        document.querySelectorAll('.wb-csr-conflict').length, __jsonTest.state().pending
      ]);
      assert.deepEqual(await saved(),['보드 메모',true,1,['alpha']]);
      await shot(focusTab,'conflict');
      await focus.evaluate(()=>{
        window.writes=[];
        Object.defineProperty(navigator,'clipboard',{configurable:true,value:{
          writeText(text) {
            writes.push(text);
            if (writes.length===1) return Promise.reject(new Error('denied'));
            if (writes.length===2) return new Promise(resolve=>{window.finishCopy=resolve;});
            return Promise.resolve();
          }
        }});
      });
      await copy.click();
      await focus.locator('.wb-csr-conflict-error').waitFor({state:'visible'});
      assert.deepEqual(await saved(),['보드 메모',true,1,['alpha']],'denied clipboard retains the note');
      await shot(focusTab,'copy-denied');

      await copy.click();
      await focus.locator('.card.policy .note-toggle').click();
      const edited='수정한 보드 메모';
      const editor=await focus.evaluateHandle(()=>BoardPopupComposer.shared().getEditorElement());
      await editor.fill(edited);
      await focusTab.keyboard.press('Escape');
      await focus.waitForFunction(text=>!BoardPopupComposer.shared().isOpen() &&
        WsBoardNotes.get(window.__noteKey)?.text===text && !__jsonTest.state().retry,edited);
      await focus.evaluate(()=>window.finishCopy());
      await drained(focus);
      assert.deepEqual(await saved(),[edited,true,1,['alpha']],'a stale clipboard completion cannot discard a later edit');
      await copy.click();
      await focus.waitForFunction(()=>{
        const s=window.__jsonTest.state();
        return !s.pending.length && !s.queued && !s.retry &&
          document.querySelector('section.topic[data-topic="alpha"]').dataset.th===s.th;
      });
      assert.deepEqual(await focus.evaluate(()=>writes),['보드 메모','보드 메모',edited],'each click copies the exact current note');
      assert.deepEqual(await saved(),[undefined,false,0,[]],'successful copy releases the exact saved draft');
      assert.equal(await focus.locator('.card.policy .cbar .title').textContent(),'Revised choice composing');
      await shot(focusTab,'copy-applied');
      await capture(focusTab,focus,'released-topic',['section.topic[data-topic="alpha"]'],{width:420,height:280});
      summary.ime={composer:{compositionend:row(typed,'compositionend').seen-row(idleBoard,'compositionend').seen,boardQueued:typed.queued-idleBoard.queued},
        board:{compositionend:row(noted,'compositionend').seen-row(beforeBoard,'compositionend').seen,commitRetries:noted.retries-uncommitted.retries}};

      // The inline topic reply and the body-mounted panel popup each own a
      // backing textarea and a focused editor throughout native composition.
      const alpha='section.topic[data-topic="alpha"]';
      for (const panel of [false,true]) {
        if (panel) {
          await update('panel');
          await focus.locator(alpha+' #p1 .pfmention').waitFor({state:'attached'});
        }
        await focus.locator(alpha+(panel?' #p1 .pfmention':' .wb-treply-trigger')).evaluate(el=>el.click());
        await focus.waitForFunction(panel=>{
          const host=panel?BoardPopupComposer.shared().getElement():WsTopicReply.activeBar();
          return host?.contains(document.activeElement);
        },panel);
        await focusTab.keyboard.insertText('typed ');
        await focus.evaluate(panel=>{
          const host=panel?BoardPopupComposer.shared().getElement():WsTopicReply.activeBar();
          const input=host.querySelector(panel?'.bpc-input':'.wb-treply-input');
          if (!input) throw new Error('missing backing editor');
          const editor=document.activeElement;
          const island=window.__island={host,input,editor,blur:0,ended:0,
            entry:document.querySelector('#p1')?.closest('.wb-entry'),
            section:document.querySelector('section.topic[data-topic="alpha"]')};
          editor.addEventListener('blur',()=>island.blur++);
          editor.addEventListener('compositionend',()=>island.ended++);
        },panel);
        const state=()=>focus.evaluate(panel=>{
          const x=__island, popup=BoardPopupComposer.shared();
          const host=panel?popup.getElement():WsTopicReply.activeBar();
          const target=panel?popup.currentTarget():null;
          return {same:host===x.host && host.isConnected && x.section.isConnected &&
            host.querySelector(panel?'.bpc-input':'.wb-treply-input')===x.input &&
            document.activeElement===x.editor && host.contains(x.editor),
            value:x.editor.value??x.editor.textContent, blur:x.blur, ended:x.ended,
            anchored:panel?host.parentElement===document.body && target?.key==='panel:alpha:p1' &&
              target.anchorEl===document.querySelector('#p1 .pfmention') && target.anchorEl.isConnected &&
              target.anchorEl.getAttribute('aria-expanded')==='true':x.section.contains(host)};
        },panel);
        const expected={same:true,value:'typed 한글',blur:0,ended:0,anchored:true};
        await compose('한글',['ㅎ','한','한그','한글'],async()=>{
          await update(panel?'transfer':'revise-inline');
          await focus.waitForFunction(panel=>{
            const s=__jsonTest.state();
            if (s.queued || s.pending.length || __island.section.dataset.th!==s.th) return false;
            if (!panel) return __island.section.querySelector('.card.policy .title')?.textContent.includes('Revised choice inline');
            const current=document.getElementById('p1');
            return current?.closest('.wb-entry')!==__island.entry &&
              current?.querySelector('.entry-recap')?.textContent==='transfer';
          },panel);
          assert.deepEqual(await state(),expected,(panel?'panel':'topic')+' update keeps native composition and the logical anchor');
        });
        assert.deepEqual(await state(),{...expected,ended:1},'native IME commits once without blur');
        assert.equal(await focus.evaluate(panel=>(panel?BoardPopupComposer.shared():WsTopicReply).getValue(),panel),expected.value);
        if (panel) {
          await focus.waitForFunction(value=>WsBoardNotes.get('panel:alpha:p1')?.text===value,expected.value);
          assert.deepEqual(await focus.evaluate(()=>{
            const note=WsBoardNotes.get('panel:alpha:p1');
            return [note.topic,note.id,note.text];
          }),['alpha','p1',expected.value],'the transferred panel saves committed text under its original logical ID');
        }
        await focus.evaluate(panel=>(panel?BoardPopupComposer.shared():WsTopicReply).discard(),panel);
      }

      // Item 5: hold only a selected title. The same delta appends a new
      // entry, with no parsing of the three unchanged canonical topics.
      await update('extras');
      await focus.waitForFunction(()=>document.querySelectorAll('section.topic[data-topic^="untouched-"]').length===3 &&
        !__jsonTest.state().queued);
      const prior=await focus.evaluate(()=>{
        window.__untouched=[...document.querySelectorAll('section.topic[data-topic^="untouched-"]')];
        const section=document.querySelector('section.topic[data-topic="alpha"]');
        const title=section.querySelector('.card.policy .title');
        const selection=getSelection();
        selection.selectAllChildren(title);
        window.__selected={section,title,text:selection.toString(),entries:section.querySelectorAll('.wb-entry').length};
        __jsonTest.extraReads.length=0;
        return section.dataset.th;
      });
      await update('revise-selected');
      await focus.waitForFunction(()=>__jsonTest.state().pending.includes('alpha') &&
        __selected.section.querySelectorAll('.wb-entry').length>__selected.entries);
      const held=await focus.evaluate(()=>({...__jsonTest.displayed(),
        selection:__selected.title.isConnected && getSelection().toString()===__selected.text &&
          __selected.text.includes('Revised choice inline')}));
      assert.deepEqual(held.reads,[],'the protected patch parses no untouched topic');
      assert.equal(held.lazy,3);
      assert.equal(held.selection,true,'the selected title stays mounted and selected');
      assert.equal(held.shown,prior);
      assert.notEqual(held.canonical,prior);
      await focus.evaluate(()=>getSelection().removeAllRanges());
      await focus.waitForFunction(th=>!__jsonTest.state().pending.length && __selected.section.dataset.th===th &&
        __selected.section.querySelector('.card.policy .title').textContent.includes('Revised choice selected'),held.canonical);
      const released=await focus.evaluate(()=>({...__jsonTest.displayed(),
        same:__untouched.every(el=>el.isConnected && el===document.querySelector('section.topic[data-topic="'+el.dataset.topic+'"]'))}));
      assert.deepEqual(released,{reads:[],same:true,lazy:3,shown:held.canonical,canonical:held.canonical},
        'selection release applies automatically without parsing or replacing untouched siblings');
      summary.selection={untouchedTopics:3,heldReads:held.reads.length,releaseReads:released.reads.length};

      // Item 6: replace every marked row, then count the forced pass that marks it again.
      const ITEMS='.card[data-id], .arow[data-id], .ckrow[data-id], .srow[data-id]';
      const policy=await focus.evaluate(()=>document.querySelector('section.topic[data-topic="alpha"] .card.policy').getAttribute('data-id'));
      const rows=[['card','9001'],['arow','9002'],['ckrow','9003'],['srow','9004'],['card','9001']];
      const forced=async(tag,records)=>{
        await focus.evaluate(({rows,tag,records})=>{
          let box=document.getElementById('fixture-sent');
          if (!box) { box=document.createElement('div'); box.id='fixture-sent'; box.className='sentdata'; box.hidden=true; document.body.append(box); }
          box.replaceChildren(...records.map(([id,state])=>{ const n=document.createElement('i'); n.dataset.id=id; n.dataset.state=state; n.dataset.answer='a'; return n; }));
          const section=document.querySelector('section.topic[data-topic="untouched-1"]');
          let host=section.querySelector('.fixture-rows');
          if (!host) { host=document.createElement('div'); host.className='fixture-rows'; section.append(host); }
          window.__oldRows=[...host.children];
          host.innerHTML=rows.map(([cls,id])=>'<'+tag+' class="'+cls+'" data-id="'+id+'"><div class="head"><span class="id">('+id+')</span><span class="title">'+cls+'</span></div></'+tag+'>').join('');
          window.__jsonTest.sentRuns.length=0;
        },{rows,tag,records});
        await update('append');
        await focus.waitForFunction(()=>__jsonTest.sentRuns.length && !__jsonTest.state().queued);
        return focus.evaluate(()=>({runs:window.__jsonTest.sentRuns,
          replaced:window.__oldRows.every(el=>!el.isConnected),
          rows:[...document.querySelectorAll('section.topic[data-topic="untouched-1"] [data-id]')].map(el=>[el.classList[0],el.dataset.id,
            el.classList.contains('sent-sent')?'sent':el.classList.contains('sent-held')?'held':'',el.querySelectorAll('.sentmark').length]),
          policy:document.querySelectorAll('section.topic[data-topic="alpha"] .card.policy .sentmark').length}));
      };
      const singlePass=(result,label)=>{
        assert(result.runs.length>0,label+' ran a forced sent pass');
        for (const run of result.runs) {
          assert.equal(run.selectors.filter(sel=>sel===ITEMS).length,1,label+' indexes the items once');
          assert(!run.selectors.some(sel=>/data-id="/.test(sel)),label+' makes no per-ID board query');
          assert.equal(run.itemLookups,0,label+' makes no per-ID item lookup');
        }
      };
      const marked=await forced('article',[[policy,'sent'],['9001','sent'],['9002','held'],['9003','sent'],['9004','sent']]);
      singlePass(marked,'marking swap');
      assert.equal(marked.rows.length,rows.length);
      assert.deepEqual(marked.rows,[['card','9001','sent',1],['arow','9002','held',1],['ckrow','9003','sent',1],['srow','9004','sent',1],['card','9001','',0]],'all four classes are marked, first match only');
      assert.equal(marked.policy,1,'the real card is marked');
      await focus.evaluate(()=>document.querySelector('section.topic[data-topic="alpha"] .card.policy').scrollIntoView({block:'center'}));
      await drained(focus);
      await capture(focusTab,focus,'sent-marks-after-forced-swap',['section.topic[data-topic="alpha"] .card.policy']);
      const again=await forced('div',[[policy,'sent'],['9001','sent'],['9003','held']]);
      singlePass(again,'repeated swap');
      assert.equal(again.replaced,true,'the second pass marks fresh replacement rows');
      assert.deepEqual(again.rows,[['card','9001','sent',1],['arow','9002','',0],['ckrow','9003','held',1],['srow','9004','',0],['card','9001','',0]],'replacement reapplies current marks and clears removed ones');
      const sentRuns=[...marked.runs,...again.runs];
      summary.sent={ids:5,forcedRuns:sentRuns.length,itemIndexes:sentRuns.reduce((n,run)=>n+run.selectors.filter(sel=>sel===ITEMS).length,0),
        perIdLookups:sentRuns.reduce((n,run)=>n+run.itemLookups,0)};

      // Item 4: 24 chips in three groups, first as one unbounded slice, then cut
      // after every eighth budget check.
      const sweeps=await focus.evaluate(()=>{
        const probe=window.__jsonTest, host=document.createElement('div');
        host.id='fixture-chips';
        host.innerHTML=[0,1,2].map(g=>'<div class="wbupdate-items">'+Array.from({length:8},(_,i)=>'<span class="wbupdate-item-id">('+(g*8+i+1)+')</span>').join('')+'</div>').join('');
        probe.entriesRoot().append(host);
        const out={};
        for (const [name,every] of [['unbounded',0],['sliced',8]]) { probe.resetSweeps(); probe.sweep(host,every); out[name]={...probe.sweeps}; }
        return out;
      });
      assert.deepEqual(sweeps.unbounded,{started:1,completed:1,slices:1,lookupSlices:1,chips:24,boardIndexes:1,leakedPasses:0},'an unbounded sweep indexes the board once for 24 chips');
      assert.deepEqual(sweeps.sliced,{started:1,completed:1,slices:4,lookupSlices:4,chips:24,boardIndexes:4,leakedPasses:0},'a sliced sweep indexes once per slice and releases before each yield');

      // Three or more stub batches under one search owe a single final sweep,
      // which ordinary settlement runs only after the search has resolved.
      const names=Array.from({length:36},(_,i)=>'bulk-'+i);
      batches.length=0;
      const searched=await focus.evaluate(async names=>{
        const probe=window.__jsonTest, board=document.getElementById('r-board');
        const anchor=board.querySelector('section.topic[data-topic="untouched-3"]');
        anchor.insertAdjacentHTML('afterend',names.map(name=>'<section class="topic" data-topic="'+name+'" data-th="h-'+name+'" data-wb-virtual data-wb-stub><header class="tophead"><span class="tname">'+name+'</span></header></section>').join(''));
        probe.resetSweeps();
        const filled=await probe.search();
        return {filled,left:board.querySelectorAll('[data-wb-stub]').length,atResolve:{...probe.sweeps},stubs:probe.stubs()};
      },names);
      assert(batches.length>=3,'the search needed several batches: '+batches.length);
      assert.deepEqual([...new Set(batches.flat())].sort(),names.slice().sort());
      assert.equal(searched.left,0,'the search filled every stub');
      assert.deepEqual([searched.atResolve.started,searched.stubs.searches,searched.stubs.owed],[0,0,true],'batches leave one sweep owed at resolution');
      await focus.waitForFunction(()=>window.__jsonTest.sweeps.completed>0 && window.__jsonTest.stubs().idle);
      await drained(focus);
      const settled=await focus.evaluate(()=>({sweeps:{...window.__jsonTest.sweeps},stubs:window.__jsonTest.stubs()}));
      assert.deepEqual([settled.sweeps.started,settled.sweeps.completed,settled.stubs.owed],[1,1,false],'one final sweep follows the search');
      assert(settled.sweeps.chips>=24,'the final sweep reaches every fixture chip');
      assert.equal(settled.sweeps.boardIndexes,settled.sweeps.lookupSlices,'the final sweep indexes once per lookup slice');
      assert.equal(settled.sweeps.leakedPasses,0);
      summary.chips={unbounded:sweeps.unbounded,sliced:sweeps.sliced,search:{batches:batches.length,sweepsAtResolve:searched.atResolve.started,final:settled.sweeps}};
      await focusContext.close();
      if (captures) summary.captureBytes=captured;
      console.log('focused '+JSON.stringify(summary));
    }
    async function overviewChecks() {
      await update('ov-base');
      const ovContext=await boardContext({width:2560,height:1080});
      const ovTab=await ovContext.newPage();
      const ranges=new Set();
      ovTab.on('response',response=>{
        const url=new URL(response.url());
        if (response.ok() && url.pathname.endsWith('/topic') && (url.searchParams.has('before') || url.searchParams.has('after'))) {
          ranges.add(url.searchParams.get('name'));
        }
      });
      try {
        const frame=await open(ovTab);
        await assertInjected(frame);
        await frame.waitForFunction(()=>window.__wsBoardJsonStats?.snapshots===1);
        await frame.waitForFunction(()=>window.WsOverview && window.WsOverview.toggle && window.WsCards && window.WsCards.isFourCol && window.WsCards.isFourCol());
        await frame.evaluate(()=>{
          const style=document.createElement('style');
          style.textContent='#bgal section.topic[data-overview-live]{max-height:140px;overflow-y:auto}';
          document.head.append(style);
        });
        await frame.waitForFunction(()=>{
          if (document.documentElement.hasAttribute('data-overview')) return true;
          window.WsOverview.toggle();
          return document.documentElement.hasAttribute('data-overview');
        });
        await frame.locator('.d-ov-card[data-ov-topic="alpha"]').waitFor({state:'visible'});
        await frame.locator('.d-ov-card[data-ov-topic="alpha"]').hover();
        await frame.waitForFunction(()=>{
          const p=window.WsOverview.previewNode(), ph=window.WsOverview.placeholderNode();
          return p?.getAttribute('data-topic')==='alpha' && p.isConnected && p.hasAttribute('data-overview-live') &&
            window.WsOverview.inPreview(p) && ph?.isConnected && ph.hasAttribute('data-overview-placeholder');
        });
        await drained(frame);
        // A gap may already be loading from viewport admission.
        for (const name of ['alpha','beta']) {
          await frame.evaluate(name=>{
            const section=document.querySelector('section.topic[data-topic="'+name+'"]');
            section.querySelector('.history-gap [data-load="up"]')?.click();
          },name);
          await frame.waitForFunction(name=>{
            const section=document.querySelector('section.topic[data-topic="'+name+'"]');
            return section.textContent.includes(name+' older reply') && section.textContent.includes(name+' newer reply') &&
              !section.querySelector('.history-gap');
          },name);
          assert(ranges.has(name),'a real history page loaded for '+name);
        }
        // Wait for explicit preview navigation to settle before setting the reading offset.
        await frame.waitForFunction(()=>{
          const p=window.WsOverview.previewNode();
          return p?.isConnected && p.hasAttribute('data-overview-live') && !window.wbHistory.keeping(p);
        });
        const initialScroll=await frame.evaluate(()=>{
          window.__ovRefs={
            preview:window.WsOverview.previewNode(),
            placeholder:window.WsOverview.placeholderNode(),
            beta:document.querySelector('#r-board section.topic[data-topic="beta"]'),
            gamma:document.querySelector('#r-board section.topic[data-topic="gamma"]'),
            bcol:document.getElementById('bcol'),
          };
          const p=window.__ovRefs.preview;
          __ovRefs.previewFrame=p.querySelector('iframe.doc-frame');
          __ovRefs.history=[p,__ovRefs.beta].flatMap(section=>
            [...section.querySelectorAll('.wb-entry .wb-rbody')].map(body=>{
              const entry=body.closest('.wb-entry');
              return {section,entry,body,id:entry.id,text:body.textContent};
            }));
          if (__ovRefs.history.length!==6 || __ovRefs.history.some(x=>!/^e[0-9]+$/.test(x.id))) {
            throw new Error('expected six mounted historical replies');
          }
          p.scrollTop=64;
          window.__ovRefs.bcol.scrollTop=120;
          return {previewScroll:p.scrollTop,bcolScroll:window.__ovRefs.bcol.scrollTop};
        });
        assert.ok(initialScroll.previewScroll>0,'preview node scrolls for scroll preservation checks');
        const ovStats=()=>frame.evaluate(()=>({
          fallback:window.__wsBoardJsonStats.fallback,
          swaps:window.__jsonTest.swaps,
          morphs:window.__jsonTest.morphs,
          patched:window.__wsBoardJsonStats.patched,
          pending:window.__jsonTest.state().pending,
        }));
        const idle=()=>frame.waitForFunction(()=>{
          const s=window.__jsonTest.state();
          return !s.pending.length && !s.queued && !s.retry;
        });
        const delta=async(op,predicate,arg)=>{
          const before=await frame.evaluate(()=>window.__wsBoardJsonStats.deltas);
          await update(op);
          await frame.waitForFunction(n=>window.__wsBoardJsonStats.deltas>n,before);
          await frame.waitForFunction(predicate,arg);
          await drained(frame);
          assert.deepEqual(await frame.evaluate(()=>__ovRefs.history.filter(x=>
            !x.section.isConnected || !x.section.contains(x.entry) || document.getElementById(x.id)!==x.entry ||
            x.entry.querySelector('.wb-rbody')!==x.body || x.body.textContent!==x.text ||
            x.body.closest('.history-gap, details:not([open])')).map(x=>x.id)),[],op+' keeps each historical eN and body');
          assert.equal((await ovStats()).fallback,0,op+' has no keyed patch failure');
        };
        const identities=()=>frame.evaluate(()=>({
          previewSame:window.WsOverview.previewNode()===window.__ovRefs.preview,
          previewLive:window.WsOverview.previewNode()?.isConnected && window.WsOverview.previewNode().hasAttribute('data-overview-live') && window.WsOverview.inPreview(window.WsOverview.previewNode()),
          placeholderSame:window.WsOverview.placeholderNode()===window.__ovRefs.placeholder,
          placeholderInert:window.__ovRefs.placeholder?.isConnected && window.__ovRefs.placeholder.hasAttribute('data-overview-placeholder') && window.__ovRefs.placeholder.hasAttribute('data-overview-target-topic'),
          betaSame:window.__ovRefs.beta===document.querySelector('#r-board section.topic[data-topic="beta"]'),
          gammaSame:window.__ovRefs.gamma===document.querySelector('#r-board section.topic[data-topic="gamma"]'),
          previewScroll:window.WsOverview.previewNode()?.scrollTop,
          bcolScroll:document.getElementById('bcol')?.scrollTop,
        }));

        // Normal keyed delta: preview patches in place, non-preview tile refreshes.
        let beforeStats=await ovStats();
        await delta('ov-alpha-beta',()=>{
          const p=window.WsOverview.previewNode();
          const tile=document.querySelector('.d-ov-card[data-ov-topic="beta"]');
          return p?.textContent.includes('Alpha Live') && p.textContent.includes('Alpha live delta') &&
            tile?.textContent.includes('Beta Live');
        });
        await idle();
        let ids=await identities();
        let stats=await ovStats();
        assert.equal(ids.previewSame,true,'normal keyed delta patches preview live node in place');
        assert.equal(ids.previewLive,true,'preview node stays live in Quick Look host');
        assert.equal(ids.placeholderSame,true,'normal keyed delta preserves inert placeholder');
        assert.equal(ids.placeholderInert,true,'placeholder stays inert and keyed to the preview topic');
        assert.equal(ids.betaSame,true);
        assert.equal(ids.gammaSame,true);
        assert.equal(ids.previewScroll,initialScroll.previewScroll,'normal keyed delta preserves preview scroll');
        assert.equal(ids.bcolScroll,initialScroll.bcolScroll,'normal keyed delta preserves board scroll');
        assert.equal(stats.swaps,beforeStats.swaps,'normal keyed delta does not swap the board');
        assert.equal(stats.morphs,beforeStats.morphs,'normal keyed delta does not morph the board');

        // Topic-order permutation while Quick Look holds the placeholder slot.
        beforeStats=await ovStats();
        await delta('ov-permute',()=>{
          const slots=[...document.querySelector('#r-board').children].map(el=>el.getAttribute('data-topic')||el.getAttribute('data-overview-target-topic')).filter(Boolean);
          return slots.join(',')==='gamma,alpha,beta';
        });
        await idle();
        ids=await identities();
        stats=await ovStats();
        assert.equal(ids.previewSame,true,'permutation keeps the moved live preview node');
        assert.equal(ids.previewLive,true);
        assert.equal(ids.placeholderSame,true,'permutation orders by the same inert placeholder identity');
        assert.equal(ids.placeholderInert,true);
        assert.equal(stats.swaps,beforeStats.swaps,'permutation does not swap the board');
        assert.equal(stats.morphs,beforeStats.morphs,'permutation does not morph the board');

        // Shell structural reconciliation keeps preview and placeholder identities.
        beforeStats=await ovStats();
        await delta('ov-shell',()=>!!document.getElementById('ack-all') && document.querySelector('#r-board section.topic[data-topic="gamma"]')?.textContent.includes('Gamma ack shell'));
        await idle();
        ids=await identities();
        stats=await ovStats();
        assert.equal(ids.previewSame,true,'shell reconciliation keeps preview node');
        assert.equal(ids.placeholderSame,true,'shell reconciliation keeps placeholder node');
        assert.equal(ids.gammaSame,true,'shell change patches sibling gamma in place');
        assert.equal(stats.swaps,beforeStats.swaps);
        assert.equal(stats.morphs,beforeStats.morphs);

        // Focused pressed choice in the preview: canonical update keeps focus and node.
        const choiceBefore=await frame.evaluate(()=>{
          const p=window.WsOverview.previewNode();
          const card=p.querySelector('.card.policy');
          const opt=card.querySelector('.opt[data-opt="a"]');
          const title=card.querySelector('.cbar .title')?.textContent||'';
          opt.focus(); opt.click();
          window.__ovChoice={card,opt,title};
          p.scrollTop=64;
          return {title,scroll:p.scrollTop};
        });
        beforeStats=await ovStats();
        await delta('ov-alpha-card',()=>{
          const card=window.WsOverview.previewNode()?.querySelector('.card.policy');
          const title=card?.querySelector('.cbar .title')?.textContent||'';
          return title!==window.__ovChoice.title && title.startsWith('Alpha choice') &&
            card?.querySelector('.opt[data-opt="a"]')?.textContent.includes('Canonical');
        });
        await idle();
        const choice=await frame.evaluate(()=>{
          const p=window.WsOverview.previewNode();
          const card=p.querySelector('.card.policy');
          const notice=card.querySelector(':scope > .wb-csr-choice-notice');
          return {
            samePreview:p===window.__ovRefs.preview,
            samePlaceholder:window.WsOverview.placeholderNode()===window.__ovRefs.placeholder,
            sameCard:card===window.__ovChoice.card,
            focused:document.activeElement===window.__ovChoice.opt,
            pressed:card.querySelector('.opt[data-opt="a"]')?.getAttribute('aria-pressed'),
            title:card.querySelector('.cbar .title')?.textContent||'',
            noticeCount:card.querySelectorAll(':scope > .wb-csr-choice-notice').length,
            noticeText:notice?.textContent||'',
            scroll:p.scrollTop,
          };
        });
        stats=await ovStats();
        assert.equal(choice.samePreview,true);
        assert.equal(choice.samePlaceholder,true);
        assert.equal(choice.sameCard,true,'preview card node is reused under focused choice');
        assert.equal(choice.focused,true,'preview focus stays on the pressed option control');
        assert.equal(choice.pressed,'false');
        assert.equal(choice.noticeCount,1);
        assert.equal(choice.noticeText,'Item updated. Selection cleared.');
        assert.equal(choice.scroll,choiceBefore.scroll,'focused preview update preserves preview scroll');
        assert.equal(stats.swaps,beforeStats.swaps);
        assert.equal(stats.morphs,beforeStats.morphs);

        // Transient preview hold delays the next edit until focus releases.
        const heldBefore=await frame.evaluate(()=>{
          const p=window.WsOverview.previewNode();
          const card=p.querySelector('.card.policy');
          const btn=card.querySelector('.note-toggle');
          btn.focus();
          p.scrollTop=64;
          window.__ovHold={card,btn,title:card.querySelector('.cbar .title')?.textContent||''};
          return {title:window.__ovHold.title,scroll:p.scrollTop};
        });
        beforeStats=await ovStats();
        const heldDelta=await frame.evaluate(()=>window.__wsBoardJsonStats.deltas);
        await update('ov-alpha-card');
        await frame.waitForFunction(n=>window.__wsBoardJsonStats.deltas>n,heldDelta);
        await frame.waitForFunction(()=>window.__jsonTest.state().pending.includes('alpha'));
        await drained(frame);
        const held=await frame.evaluate(()=>({
          samePreview:window.WsOverview.previewNode()===window.__ovRefs.preview,
          samePlaceholder:window.WsOverview.placeholderNode()===window.__ovRefs.placeholder,
          sameCard:window.WsOverview.previewNode().querySelector('.card.policy')===window.__ovHold.card,
          title:window.__ovHold.card.querySelector('.cbar .title')?.textContent||'',
          pending:window.__jsonTest.state().pending,
          conflicts:document.querySelectorAll('.wb-csr-conflict').length,
          scroll:window.WsOverview.previewNode().scrollTop,
        }));
        assert.equal(held.samePreview,true);
        assert.equal(held.samePlaceholder,true);
        assert.equal(held.sameCard,true);
        assert.equal(held.title,heldBefore.title,'held preview card keeps old content');
        assert.deepEqual(held.pending,['alpha'],'held preview topic stays pending');
        assert.equal(held.conflicts,0,'transient focus is not a draft conflict');
        assert.equal(held.scroll,heldBefore.scroll);
        await frame.evaluate(()=>{
          window.__ovHold.btn.blur();
          getSelection().removeAllRanges();
          const s=window.__jsonTest.state();
          if (!s.retry && !s.queued) document.dispatchEvent(new Event('wb:note-change',{bubbles:true}));
        });
        await frame.waitForFunction(()=>{
          const card=window.__ovHold.card;
          const title=card.querySelector('.cbar .title')?.textContent||'';
          const s=window.__jsonTest.state();
          return !s.pending.length && !s.queued && !s.retry && title!==window.__ovHold.title && title.startsWith('Alpha choice');
        });
        await drained(frame);
        const released=await frame.evaluate(()=>({
          previewSame:window.WsOverview.previewNode()===window.__ovRefs.preview,
          placeholderSame:window.WsOverview.placeholderNode()===window.__ovRefs.placeholder,
          sameCard:window.WsOverview.previewNode().querySelector('.card.policy')===window.__ovHold.card,
          title:window.__ovHold.card.querySelector('.cbar .title')?.textContent||'',
          scroll:window.WsOverview.previewNode().scrollTop,
        }));
        stats=await ovStats();
        assert.equal(released.previewSame,true);
        assert.equal(released.placeholderSame,true);
        assert.equal(released.sameCard,true,'delayed preview edit patches the held card in place');
        assert.notEqual(released.title,heldBefore.title,'delayed preview edit converges after release');
        assert.equal(released.scroll,heldBefore.scroll);
        assert.equal(stats.swaps,beforeStats.swaps);
        assert.equal(stats.morphs,beforeStats.morphs);

        // Later batches slide the server window for each topic. Both admitted
        // ranges and the original Quick Look frame must survive every delta.
        for (const [op,name,label,body] of [
          ['ov-history-beta','beta','Beta History','Beta history delta'],
          ['ov-beta','beta','Beta Only','Beta only delta'],
          ['ov-history-alpha','alpha','Alpha History','Alpha history delta'],
          ['ov-alpha','alpha','Alpha Only','Alpha only delta'],
        ]) {
          beforeStats=await ovStats();
          const scroll=await frame.evaluate(()=>__ovRefs.preview.scrollTop);
          await delta(op,({name,label,body})=>{
            const node=name==='alpha'?WsOverview.previewNode():__ovRefs.beta;
            const tile=document.querySelector('.d-ov-card[data-ov-topic="'+name+'"]');
            return node?.textContent.includes(label) && node.textContent.includes(body) && tile?.textContent.includes(label);
          },{name,label,body});
          await idle();
          ids=await identities();
          assert(ids.previewSame && ids.previewLive && ids.placeholderSame && ids.placeholderInert,op+' keeps the live preview and slot');
          assert(ids.betaSame && ids.gammaSame,op+' keeps sibling sections');
          assert.equal(ids.previewScroll,scroll,op+' preserves preview scroll');
          assert(await frame.evaluate(()=>!!__ovRefs.previewFrame && __ovRefs.preview.querySelector('iframe.doc-frame')===__ovRefs.previewFrame),
            op+' preserves the preview document');
          stats=await ovStats();
          assert(stats.patched>beforeStats.patched,op+' patches by key');
          assert.equal(stats.swaps,beforeStats.swaps);
          assert.equal(stats.morphs,beforeStats.morphs);
        }

        // Membership addition converges tiles and board while preview survives.
        await frame.evaluate(()=>{
          window.__ovRefs.preview=window.WsOverview.previewNode();
          window.__ovRefs.placeholder=window.WsOverview.placeholderNode();
          window.__ovRefs.beta=document.querySelector('#r-board section.topic[data-topic="beta"]');
          window.__ovRefs.gamma=document.querySelector('#r-board section.topic[data-topic="gamma"]');
        });
        beforeStats=await ovStats();
        await delta('ov-add-delta',()=>{
          const deltaSec=document.querySelector('#r-board section.topic[data-topic="delta"]');
          const tile=document.querySelector('.d-ov-card[data-ov-topic="delta"]');
          return deltaSec?.textContent.includes('Delta arrived') && tile?.textContent.includes('Delta Added');
        });
        await idle();
        const added=await frame.evaluate(()=>({
          previewSame:window.WsOverview.previewNode()===window.__ovRefs.preview,
          previewLive:window.WsOverview.previewNode()?.hasAttribute('data-overview-live') && window.WsOverview.inPreview(window.WsOverview.previewNode()),
          placeholderSame:window.WsOverview.placeholderNode()===window.__ovRefs.placeholder,
          placeholderConnected:window.__ovRefs.placeholder.isConnected,
          betaSame:window.__ovRefs.beta===document.querySelector('#r-board section.topic[data-topic="beta"]'),
          gammaSame:window.__ovRefs.gamma===document.querySelector('#r-board section.topic[data-topic="gamma"]'),
          deltaConnected:!!document.querySelector('#r-board section.topic[data-topic="delta"]'),
          tiles:[...document.querySelectorAll('.d-ov-card')].map(n=>n.getAttribute('data-ov-topic')),
        }));
        stats=await ovStats();
        assert.equal(added.previewSame,true,'membership reconciliation keeps preview live node');
        assert.equal(added.previewLive,true);
        assert.equal(added.placeholderSame,true,'membership reconciliation keeps inert placeholder');
        assert.equal(added.placeholderConnected,true);
        assert.equal(added.betaSame,true,'membership reconciliation keeps sibling beta DOM');
        assert.equal(added.gammaSame,true,'membership reconciliation keeps sibling gamma DOM');
        assert.equal(added.deltaConnected,true);
        assert(added.tiles.includes('delta'),'Overview tile list converges to new membership: '+added.tiles);
        assert.equal(stats.swaps,beforeStats.swaps);
        assert.equal(stats.morphs,beforeStats.morphs);
        console.log('overview '+JSON.stringify({initialScroll,tiles:added.tiles,loaded:[...ranges],fallback:stats.fallback,swaps:stats.swaps,morphs:stats.morphs}));
      } finally {
        await ovContext.close();
      }
    }
    const page=await open(tab);
    await assertInjected(page);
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
    // Independent protected leaves retry once on release without a new event.
    for (const protection of ['ime', 'field']) {
      const before = await page.evaluate(kind=>{
        const head=document.querySelector('section.topic[data-topic="alpha"] .tophead');
        const control=document.createElement(kind==='ime'?'button':'input');
        head.append(control); control.focus(); window.__heldControl=control;
        if(kind==='ime') control.dispatchEvent(new CompositionEvent('compositionstart',{bubbles:true}));
        return document.querySelector('section.topic[data-topic="alpha"]').getAttribute('data-th');
      }, protection);
      await update('append');
      await page.waitForFunction(()=>window.__jsonTest.state().pending.includes('alpha'));
      assert.equal(await page.locator('.wb-csr-conflict').count(),0,'transient focus and composition are not drafts');
      assert.equal(await page.evaluate(()=>document.querySelector('section.topic[data-topic="alpha"]').getAttribute('data-th')),before);
      const gated=await page.evaluate(kind=>{
        const queuedBefore=window.__jsonTest.calls.queueRegionApply||0;
        const c=window.__heldControl;
        if(kind==='ime') c.dispatchEvent(new CompositionEvent('compositionend',{bubbles:true}));
        c.blur(); c.remove(); getSelection().removeAllRanges();
        // The first event queues a real retry; later events hit the pending gate.
        document.dispatchEvent(new Event('wb:note-change'));
        const first=window.__jsonTest.state();
        document.dispatchEvent(new Event('wb:note-change'));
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
      const stable=await page.evaluate(()=>[window.__wsBoardJsonStats.retries,window.__jsonTest.calls.boardApplied||0]);
      await page.evaluate(()=>{
        for(const name of ['focusout','compositionend','wb:note-change']) document.dispatchEvent(new Event(name));
      });
      assert.deepEqual(await page.evaluate(()=>window.__jsonTest.state().queued),false,'idle events queue nothing');
      await drained(page);
      assert.deepEqual(await page.evaluate(()=>[window.__wsBoardJsonStats.retries,window.__jsonTest.calls.boardApplied||0]),stable);
    }
    await draft(page);
    for(let i=1;i<=3;i++) {
      await update('append');
      await page.waitForFunction(n=>window.__wsBoardJsonStats.deltas>=n && !__jsonTest.state().queued &&
        __identity.section.querySelectorAll('.wb-entry').length>__identity.entries,i+2);
      await page.evaluate(()=>{__identity.entries=__identity.section.querySelectorAll('.wb-entry').length;});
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
    await page.locator('[data-wb-csr-conflict-kind="settled"]').waitFor({state:'attached'});
    const heldAnchor=()=>page.evaluate(()=>[
      document.querySelectorAll('#item-1').length, document.getElementById('item-1')===__identity.card
    ]);
    assert.deepEqual(await heldAnchor(),[1,true],'the protected card owns the only item anchor');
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
    await closeDraft(tab,page,'settled');
    assert.deepEqual(await heldAnchor(),[1,true],'retries preserve the original navigation target');
    const dismissCalls=await page.evaluate(()=>({...window.__jsonTest.calls}));
    await page.locator('.wb-csr-conflict-dismiss').click();
    await page.waitForFunction(()=>!document.querySelector('.wb-csr-conflict') && !window.__jsonTest.state().retry);
    assert.deepEqual(await page.evaluate(()=>{
      const question=__identity.section.querySelector('.timeline-ask[data-history-item="1"] .original-question.policy');
      return [document.querySelectorAll('#item-1').length, document.getElementById('item-1')===question,
        __identity.card.isConnected];
    }),[1,true,false],'Discard transfers the unique item anchor to the settled history question');
    assert.equal(await page.evaluate(()=>WsBoardNotes.has('item:'+__identity.card.dataset.id)),false,'Discard clears the saved note');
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

    // Neither stray topic patches nor a non-HTML region may switch an
    // active JSON connection. Exercise the same decoder as the live events.
    await page.waitForFunction(()=>!__jsonTest.state().queued);
    assert.deepEqual(await page.evaluate(()=>{
      const socket=__streams.at(-1);
      socket.onmessage({data:JSON.stringify({event:'board-topics',data:{}})});
      socket.onmessage({data:JSON.stringify({event:'region',data:{name:'board',html:null}})});
      return [__wsBoardJsonStats.downgrades,socket.readyState,__jsonTest.state().queued];
    }),[0,1,false],'JSON updates, retries and stray legacy events keep JSON active');

    // A genuine source failure sends a full HTML region. Its edit guard must
    // retain the reply until explicit release, then apply without another event.
    const reply=page.locator('section.topic[data-topic="alpha"] .wb-treply-trigger');
    await reply.evaluate(el=>el.click());
    await page.waitForFunction(()=>WsTopicReply.activeBar()?.contains(document.activeElement));
    await tab.keyboard.insertText('keep during downgrade');
    const start=await page.evaluate(()=>{
      const section=document.querySelector('section.topic[data-topic="alpha"]');
      window.__legacy={section,editor:document.activeElement,th:section.dataset.th};
      return __messages.length;
    });
    await update('fail');
    await page.waitForFunction(n=>__messages.slice(n).some(m=>m.event==='region' && m.data.name==='board' &&
      typeof m.data.html==='string') && __jsonTest.state().pending.includes('alpha'),start);
    assert.deepEqual(await page.evaluate(()=>[__wsBoardJsonStats.downgrades,__legacy.section.isConnected,
      __legacy.section.dataset.th===__legacy.th,document.activeElement===__legacy.editor,WsTopicReply.getValue()]),
      [1,true,true,true,'keep during downgrade'],'authoritative downgrade preserves the active edit');
    await page.evaluate(()=>WsTopicReply.discard());
    await page.waitForFunction(()=>!__jsonTest.state().pending.length &&
      document.querySelector('section.topic[data-topic="alpha"]')?.dataset.th!==__legacy.th);
    // Every log lands in a closed 1-line fold run, which is not exposed. The
    // reader expands the runs so the reset rewrites exposed log rows.
    const strips=page.locator('section.topic[data-topic="alpha"] details.wb-lfold:not([open]) > summary');
    while (await strips.count()) await strips.first().click();
    await page.waitForFunction(()=>[...document.querySelectorAll('section.topic[data-topic="alpha"] details.wb-lfold')].every(d=>d.open));
    const resetMessages=await page.evaluate(()=>window.__messages.length);
    await update('reset');
    // Reset brings back the open ask and changes the shell. The next
    // append shares that shell and must be a sticky HTML topic patch.
    await page.waitForFunction(n=>__messages.slice(n).some(m=>m.event==='region' && m.data.name==='board') &&
      document.querySelector('.card.policy'),resetMessages);
    const baseline=await page.evaluate(()=>({start:__messages.length,th:document.querySelector('section.topic[data-topic="alpha"]').dataset.th}));
    await update('append');
    await page.waitForFunction(({start,th})=>__messages.slice(start).some(m=>m.event==='board-topics') &&
      document.querySelector('section.topic[data-topic="alpha"]').dataset.th!==th,baseline);
    assert.equal(await page.evaluate(()=>__wsBoardJsonStats.downgrades),1,'the connection stays on HTML after recovery');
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
    // A keyed deletion must expose the conflict without user intervention.
    await deletion.locator('[data-wb-csr-conflict-kind="deleted"]').waitFor({state:'attached'}).catch(async error=>{
      console.error('deletion diagnostics',await deletion.evaluate(()=>({
        stats:window.__wsBoardJsonStats, messages:window.__messages.slice(-6),
        card:document.getElementById(window.__identity.card.id)?.outerHTML
      })));
      throw error;
    });
    assert.equal(await deletion.evaluate(()=>window.BoardPopupComposer.shared().getValue()),'unsent IME draft');
    await deletion.evaluate(()=>{
      window.__identity.input.dispatchEvent(new CompositionEvent('compositionend',{bubbles:true}));
    });
    await closeDraft(deletionTab,deletion,'deleted');
    await deletion.locator('.wb-csr-conflict-dismiss').click();
    await deletion.waitForFunction(()=>!document.getElementById(window.__identity.card.id));
    assert.equal(await deletion.evaluate(()=>WsBoardNotes.has('item:'+__identity.card.dataset.id)),false);
    await deletionTab.close();

    await focusedBoardChecks();

    await overviewChecks();

    await update('reset');
    const old=await context.newPage();
    await old.addInitScript(origin=>{
      if (location.origin===origin) localStorage.setItem('ws.boardJson','0');
    },new URL(base).origin);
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
    const legacyChoice=unsupported.locator('section.topic[data-topic="alpha"] .opt[data-opt="a"]');
    await legacyChoice.focus();
    await legacyChoice.click();
    await update('legacy');
    await unsupported.waitForFunction(()=>window.__messages.some(m=>m.event==='board-topics'||m.event==='region'&&m.data.name==='board'));
    await unsupported.waitForFunction(()=>document.querySelector('section.topic[data-topic="alpha"] .tname')?.textContent.includes('Alpha '));
    await unsupported.waitForFunction(() => {
      const card=document.querySelector('section.topic[data-topic="alpha"] .card.policy');
      return card?.querySelector('.opt[data-opt="a"]')?.textContent.includes('Legacy X') &&
        card?.querySelector('.opt[data-opt="b"]')?.textContent.trim()==='bB' &&
        card?.querySelector('.opt[data-opt="a"]')?.getAttribute('aria-pressed')==='false';
    });
    assert.equal(await unsupported.locator('.wb-csr-conflict').count(),0,'legacy changed choice does not retain a blocking edit guard');
    assert.equal(await unsupported.locator('.wb-csr-choice-notice').count(),1,'legacy changed choice keeps one bounded item-local notice');
    assert.equal(await unsupported.evaluate(()=>window.__queries.some(v=>new URL(v).searchParams.has('board_json_v1'))),true);
    assert.equal(await unsupported.evaluate(()=>window.__messages.some(m=>m.event==='board-topics'||m.event==='region'&&m.data.name==='board')),true);
    assert.equal(await unsupported.evaluate(()=>window.__wsBoardJsonStats.snapshots),0);
    assert.deepEqual(submissions,[],'conflict retries, Copy and Discard never submit');
    assert.deepEqual(errors,[]);
    console.log(transport+': live input/IME/frame identities; settle/delete conflicts; deferred retry; atomic recovery; matching/mismatched resume; legacy downgrade, opt-out, unsupported source passed');
  } finally {await browser.close();}
})().catch(e=>{console.error(e);process.exit(1);});
