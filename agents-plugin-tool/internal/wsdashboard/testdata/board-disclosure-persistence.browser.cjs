// Run by TestBoardDisclosurePersistenceBrowser against real board JSON/SSE
// updates, BoardDB lazy hydration, in-place swapSession, reload, and
// offscreen virtualization/eviction.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const [base, updates, idJSON] = process.argv.slice(2);
const ids = JSON.parse(idJSON);

const DISC_KEY = 'ws.wb.disclosure.v1';
const V2_KEY = 'ws.whiteboard.panels.v2';
const SHUT_KEY = 'ws.dashboard.panelshut.v2';

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1440, height: 1200 }, reducedMotion: 'reduce' });
    const tab = await context.newPage();
    applyDefaultTimeouts(tab);
    const errors = [];
    tab.on('pageerror', e => { errors.push('pageerror: ' + e.message); console.error('pageerror:', e.message); });
    tab.on('console', msg => {
      if (msg.type() === 'error') {
        const text = msg.text();
        errors.push('console.error: ' + text);
        console.error('console.error:', text);
      }
    });

    // Stub unrelated background endpoints that startPageFixture does not serve.
    await tab.route('**/api/config/snapshot*', route => route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ entries: [] }),
    }));
    await tab.route('**/tracker/stores', route => route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ stores: [] }),
    }));
    await tab.route('**/__host', route => route.fulfill({
      contentType: 'text/html',
      body: '<!doctype html><title>host</title><body style="margin:0"></body>',
    }));
    await tab.goto(base + '/__host');
    await tab.evaluate(() => {
      window.msgs = [];
      window.addEventListener('message', e => { if (e.data && e.data.wsShell) window.msgs.push(e.data); });
      const f = document.createElement('iframe');
      f.id = 'f';
      f.style.cssText = 'position:absolute;inset:0;width:100%;height:100%;border:0';
      f.src = '/s/livesession?frame=1';
      document.body.append(f);
    });

    async function frameReady(expectedRid) {
      await tab.waitForFunction(rid => {
        const el = document.getElementById('f');
        const doc = el && el.contentDocument;
        return !!(doc && doc.readyState === 'complete' && doc.getElementById('bcol') &&
          doc.documentElement.getAttribute('data-rid') === rid);
      }, expectedRid);
      const frame = await (await tab.locator('#f').elementHandle()).contentFrame();
      await frame.waitForFunction(rid =>
        document.documentElement.getAttribute('data-rid') === rid &&
        !!document.getElementById('bcol') &&
        !!(window.WsBoardAnchor && window.WsBoardAnchor.free && window.WsBoardAnchor.free()) &&
        !!window.wbPanel &&
        !!(window.wbHistory && window.wbHistory.disclosure && window.wbHistory.restorePanel),
      expectedRid);
      return frame;
    }

    async function showFrame() {
      await tab.evaluate(() => {
        document.getElementById('f').contentWindow.postMessage({ wsShell: 'shown', shown: true }, location.origin);
      });
    }

    async function postAction(action) {
      const res = await tab.request.post(`${updates}/?action=${action}`);
      assert.equal(res.status(), 204, `action ${action} failed`);
    }

    async function readStores(frame) {
      return frame.evaluate(({ DISC_KEY, V2_KEY, SHUT_KEY }) => ({
        disc: JSON.parse(sessionStorage.getItem(DISC_KEY) || '[]'),
        v2: JSON.parse(localStorage.getItem(V2_KEY) || '[]'),
        shut: JSON.parse(localStorage.getItem(SHUT_KEY) || '[]'),
        rid: document.documentElement.getAttribute('data-rid'),
      }), { DISC_KEY, V2_KEY, SHUT_KEY });
    }

    async function swapTo(frame, rid) {
      const before = await tab.evaluate(() => window.msgs.length);
      await tab.evaluate(target => {
        document.getElementById('f').contentWindow.postMessage(
          { wsShell: 'swap', rid: target, path: '/s/' + target, hash: '', anchor: '' },
          location.origin
        );
      }, rid);
      await tab.waitForFunction(({ before, rid }) =>
        window.msgs.slice(before).some(m => m.wsShell === 'swapped' && m.rid === rid && m.ok === true),
      { before, rid });
      const next = await frameReady(rid);
      await next.waitForFunction(() => !!(window.WsBoardViewport && window.WsBoardViewport.ready && window.WsBoardViewport.ready()));
      return next;
    }

    function discHas(stores, key, value) {
      const hit = stores.disc.find(pair => pair[0] === key);
      return value === undefined ? !!hit : (!!hit && hit[1] === value);
    }

    async function waitForDocFrameMarker(frame, sel, marker) {
      await frame.waitForFunction(s => {
        const body = document.querySelector(s + ' > .entry-body');
        return !!body && !body.hasAttribute('data-lazy') && !!body.querySelector('.doc-frame');
      }, sel);
      const found = await frame.evaluate(({ s, m }) => {
        const f = document.querySelector(s + ' .doc-frame');
        if (!f) return false;
        const src = f.getAttribute('srcdoc') || f.getAttribute('data-srcdoc') || '';
        return src.includes(m) || (f.textContent || '').includes(m);
      }, { s: sel, m: marker });
      assert.equal(found, true, `expected .doc-frame at ${sel} to contain ${marker}`);
    }

    let page = await frameReady('livesession');
    await showFrame();
    await page.waitForFunction(() => !!(window.WsBoardViewport && window.WsBoardViewport.ready && window.WsBoardViewport.ready()));
    await page.locator('section.topic[data-topic="live-md"]').waitFor({ state: 'attached' });
    await page.locator('section.topic[data-topic="live-md"]').evaluate(el => {
      window.WsBoardAnchor.select(el, { smooth: false });
    });
    await page.locator(`#${ids.aMdPanel}`).waitFor({ state: 'visible' });
    await page.locator(`#${ids.aDocPanel}`).waitFor({ state: 'visible' });

    // Confirm server defaults were NOT persisted on initial load.
    let stores = await readStores(page);
    assert.deepEqual(stores.disc, [], 'initial server defaults must not write ws.wb.disclosure.v1');
    assert.deepEqual(stores.v2, [], 'initial server defaults must not write ws.whiteboard.panels.v2');
    assert.deepEqual(stores.shut, [], 'initial server defaults must not write ws.dashboard.panelshut.v2');

    // === SCENARIO 1: Live same-panel update keeps BOTH viewport-visible eOld:history open ===
    await page.waitForFunction(({ md, doc }) => {
      const col = document.getElementById('bcol').getBoundingClientRect();
      const rm = document.getElementById(md)?.getBoundingClientRect();
      const rd = document.getElementById(doc)?.getBoundingClientRect();
      return rm && rd && rm.height > 0 && rm.bottom > col.top && rm.top < col.bottom &&
        rd.height > 0 && rd.bottom > col.top && rd.top < col.bottom;
    }, { md: ids.aMdPanel, doc: ids.aDocPanel });

    await postAction('update-s1');

    const aMdHistSel = `.wb-entry.historical[data-entry="${ids.aMdV1}"] > .entry-panel`;
    const aDocHistSel = `.wb-entry.historical[data-entry="${ids.aDocV1}"] > .entry-panel`;
    await page.waitForFunction(({ mdPanel, docPanel, mdHist, docHist }) => {
      const mp = document.getElementById(mdPanel);
      const dp = document.getElementById(docPanel);
      return mp && /MD v2/.test(mp.textContent) &&
        dp && /Doc v2/.test(dp.textContent) &&
        !!document.querySelector(mdHist) &&
        !!document.querySelector(docHist);
    }, { mdPanel: ids.aMdPanel, docPanel: ids.aDocPanel, mdHist: aMdHistSel, docHist: aDocHistSel });

    const s1 = await page.evaluate(({ mdPanel, docPanel, mdHist, docHist }) => ({
      mdHistOpen: window.wbPanel.isOpen(document.querySelector(mdHist)),
      mdNewOpen: window.wbPanel.isOpen(document.getElementById(mdPanel)),
      docHistOpen: window.wbPanel.isOpen(document.querySelector(docHist)),
      docNewOpen: window.wbPanel.isOpen(document.getElementById(docPanel)),
    }), { mdPanel: ids.aMdPanel, docPanel: ids.aDocPanel, mdHist: aMdHistSel, docHist: aDocHistSel });

    assert.equal(s1.mdHistOpen, true, 'Scenario 1: visible live-md eOld:history stays open');
    assert.equal(s1.mdNewOpen, true, 'Scenario 1: new live-md eNew opens below');
    assert.equal(s1.docHistOpen, true, 'Scenario 1: visible non-readingIndex live-doc eOld:history stays open');
    assert.equal(s1.docNewOpen, true, 'Scenario 1: new live-doc eNew opens below');

    // All <wb:panel> bodies render as .doc-frame (render.go:348), so LazyHistory
    // demotions hydrate via onHistoricalOpen -> loadEntry.
    await waitForDocFrameMarker(page, aMdHistSel, 'MD-V1-BODY-MARKER');
    await waitForDocFrameMarker(page, `#${ids.aMdPanel}`, 'MD-V2-BODY-MARKER');
    await waitForDocFrameMarker(page, aDocHistSel, 'DocFrameV1');
    await waitForDocFrameMarker(page, `#${ids.aDocPanel}`, 'DocFrameV2');

    stores = await readStores(page);
    const mdHistKey = `livesession/entry:${ids.aMdV1}:history`;
    const docHistKey = `livesession/entry:${ids.aDocV1}:history`;
    assert.equal(discHas(stores, mdHistKey, true), true, 'Scenario 1: ws.wb.disclosure.v1 records live-md eOld:history=true');
    assert.equal(discHas(stores, docHistKey, true), true, 'Scenario 1: ws.wb.disclosure.v1 records live-doc eOld:history=true');
    assert.equal(stores.v2.some(r => r.key.includes(ids.aMdV1) || r.key.includes(ids.aDocV1)), false, 'Scenario 1: panels.v2 must NOT record historical demotion');
    assert.equal(stores.shut.some(k => k.includes(ids.aMdV1) || k.includes(ids.aDocV1)), false, 'Scenario 1: panelshut.v2 must NOT record historical demotion');
    console.log('Scenario 1: PASS');

    // === SCENARIO 2: Offscreen default collapses; offscreen explicitly-opened stays open ===
    await page.locator('section.topic[data-topic="offscreen-exp"]').evaluate(el => {
      window.WsBoardAnchor.select(el, { smooth: false });
    });
    await page.waitForFunction(() => {
      const sec = document.querySelector('section.topic[data-topic="offscreen-exp"]');
      return !!sec && !sec.hasAttribute('data-wb-virtual');
    });
    await page.locator(`#${ids.aOexpPanel} > .entry-panel-tools > .pchev`).waitFor({ state: 'visible' });
    await page.locator(`#${ids.aOexpPanel} > .entry-panel-tools > .pchev`).click();
    await page.waitForFunction(id => !window.wbPanel.isOpen(document.getElementById(id)), ids.aOexpPanel);
    await page.locator(`#${ids.aOexpPanel} > .entry-panel-tools > .pchev`).click();
    await page.waitForFunction(id => window.wbPanel.isOpen(document.getElementById(id)), ids.aOexpPanel);
    await page.waitForFunction(({ key, pkey }) => {
      const entries = JSON.parse(sessionStorage.getItem(key) || '[]');
      return entries.some(pair => pair[0] === pkey && pair[1] === true);
    }, { key: DISC_KEY, pkey: `livesession/panel:${ids.aOexpPanel}` });
    // Release focus from the chevron so defaultIsProtected does not hold #p12
    // against live updates after scrolling away.
    await page.evaluate(() => { if (document.activeElement && document.activeElement.blur) document.activeElement.blur(); });

    // Scroll down just past offscreen-def so both offscreen-def and offscreen-exp
    // sit completely above the viewport while remaining mounted (not virtualized).
    await page.evaluate(({ odef }) => {
      const col = document.getElementById('bcol');
      const colRect = col.getBoundingClientRect();
      const defRect = document.getElementById(odef).getBoundingClientRect();
      const delta = defRect.bottom - colRect.top + 80;
      col.scrollTop += delta;
      col.dispatchEvent(new Event('scroll'));
    }, { odef: ids.aOdefPanel });
    await page.waitForFunction(({ odef, oexp }) => {
      const col = document.getElementById('bcol').getBoundingClientRect();
      const sDef = document.querySelector('section.topic[data-topic="offscreen-def"]');
      const sExp = document.querySelector('section.topic[data-topic="offscreen-exp"]');
      const pDef = document.getElementById(odef);
      const pExp = document.getElementById(oexp);
      if (!sDef || !sExp || !pDef || !pExp) return false;
      const rDef = pDef.getBoundingClientRect();
      const rExp = pExp.getBoundingClientRect();
      const off = r => r.bottom <= col.top || r.top >= col.bottom;
      return !sDef.hasAttribute('data-wb-virtual') && !sExp.hasAttribute('data-wb-virtual') && off(rDef) && off(rExp);
    }, { odef: ids.aOdefPanel, oexp: ids.aOexpPanel });
    await postAction('update-s2');
    const aOdefHistSel = `.wb-entry.historical[data-entry="${ids.aOdefV1}"] > .entry-panel`;
    const aOexpHistSel = `.wb-entry.historical[data-entry="${ids.aOexpV1}"] > .entry-panel`;
    await page.waitForFunction(({ odef, oexp, hDef, hExp }) => {
      const pd = document.getElementById(odef);
      const pe = document.getElementById(oexp);
      return pd && /ODef v2/.test(pd.textContent) &&
        pe && /OExp v2/.test(pe.textContent) &&
        !!document.querySelector(hDef) && !!document.querySelector(hExp);
    }, { odef: ids.aOdefPanel, oexp: ids.aOexpPanel, hDef: aOdefHistSel, hExp: aOexpHistSel });

    const s2 = await page.evaluate(({ hDef, hExp }) => ({
      defHistOpen: window.wbPanel.isOpen(document.querySelector(hDef)),
      expHistOpen: window.wbPanel.isOpen(document.querySelector(hExp)),
    }), { hDef: aOdefHistSel, hExp: aOexpHistSel });
    assert.equal(s2.defHistOpen, false, 'Scenario 2: offscreen default eOld:history collapses cleanly');
    assert.equal(s2.expHistOpen, true, 'Scenario 2: offscreen explicitly-opened eOld:history stays expanded');
    console.log('Scenario 2: PASS');

    async function openParentFold(frame, detSel) {
      const info = await frame.evaluate(sel => {
        const d = document.querySelector(sel);
        if (!d) return null;
        const p = d.parentElement && d.parentElement.closest('details.system-run');
        if (!p) return null;
        const entry = d.closest('.wb-entry.system');
        return { key: p.getAttribute('data-key'), open: p.open, needSys: !!entry };
      }, detSel);
      if (!info || !info.key) return;
      const foldSel = `details.system-run[data-key="${info.key}"]`;
      if (!info.open) {
        const sumLoc = frame.locator(foldSel + ' > summary');
        await sumLoc.waitFor({ state: 'visible' });
        await sumLoc.click();
        await frame.waitForFunction(sel => !!document.querySelector(sel)?.open, foldSel);
      }
      if (info.needSys) {
        const hasHiddenSys = await frame.evaluate(sel => {
          const p = document.querySelector(sel);
          return !!(p && !p.classList.contains('wb-show-sys') && p.querySelector(':scope > .wb-ftools > .wb-fsys'));
        }, foldSel);
        if (hasHiddenSys) {
          await frame.locator(foldSel + ' > .wb-ftools > .wb-fsys').click();
          await frame.waitForFunction(sel => !!document.querySelector(sel)?.classList.contains('wb-show-sys'), foldSel);
        }
      }
    }

    // === SCENARIO 3: swapSession A -> B -> A + reload + closed-topic <details> ===
    await page.locator('section.topic[data-topic="swap-details"]').evaluate(el => {
      window.WsBoardAnchor.select(el, { smooth: false });
    });
    const aSwapDetSel = `section.topic[data-topic="swap-details"] details.sx[data-key="${ids.aSwapItem}"]`;
    await page.locator(aSwapDetSel).waitFor({ state: 'attached' });
    await openParentFold(page, aSwapDetSel);
    await page.locator(aSwapDetSel + ' > summary').waitFor({ state: 'visible' });
    await page.locator(aSwapDetSel + ' > summary').click();
    await page.waitForFunction(sel => !!document.querySelector(sel)?.open, aSwapDetSel);
    await page.waitForFunction(({ key, dkey }) => {
      const entries = JSON.parse(sessionStorage.getItem(key) || '[]');
      return entries.some(pair => pair[0] === dkey && pair[1] === true);
    }, { key: DISC_KEY, dkey: `livesession/${ids.aSwapItem}` });

    await page.locator('section.topic[data-topic="closing-a"]').evaluate(el => {
      window.WsBoardAnchor.select(el, { smooth: false });
    });
    const aCloseDetSel = `section.topic[data-topic="closing-a"] details.sx[data-key="${ids.aCloseItem}"]`;
    await page.locator(aCloseDetSel).waitFor({ state: 'attached' });
    await openParentFold(page, aCloseDetSel);
    await page.locator(aCloseDetSel + ' > summary').waitFor({ state: 'visible' });
    await page.locator(aCloseDetSel + ' > summary').click();
    await page.waitForFunction(sel => !!document.querySelector(sel)?.open, aCloseDetSel);
    await page.waitForFunction(({ key, dkey }) => {
      const entries = JSON.parse(sessionStorage.getItem(key) || '[]');
      return entries.some(pair => pair[0] === dkey && pair[1] === true);
    }, { key: DISC_KEY, dkey: `livesession/${ids.aCloseItem}` });
    await page.evaluate(() => { if (document.activeElement && document.activeElement.blur) document.activeElement.blur(); });

    // Scroll away so closing-a is not in captureOrder() (otherwise boardOrderClose
    // holds a visible newly-closed topic open with data-wb-delay-fold until departure).
    await page.locator('section.topic[data-topic="offscreen-exp"]').evaluate(el => {
      window.WsBoardAnchor.select(el, { smooth: false });
    });
    await page.waitForFunction(() => {
      const vis = window.WsBoardAnchor && window.WsBoardAnchor.captureOrder ? window.WsBoardAnchor.captureOrder() : null;
      return !!vis && !vis.has('closing-a');
    });

    await postAction('close-topic');
    await page.waitForFunction(() => {
      const sec = document.querySelector('section.topic[data-topic="closing-a"]');
      return !!sec && sec.classList.contains('closed');
    });
    await page.waitForFunction(({ key, dkey }) => {
      const entries = JSON.parse(sessionStorage.getItem(key) || '[]');
      return !entries.some(pair => pair[0] === dkey);
    }, { key: DISC_KEY, dkey: `livesession/${ids.aCloseItem}` });

    // Swap in place A -> B.
    page = await swapTo(page, 'livepeer');
    const bSwapDetSel = `section.topic[data-topic="swap-details"] details.sx[data-key="${ids.bSwapItem}"]`;
    await page.locator(bSwapDetSel).waitFor({ state: 'attached' });
    assert.equal(await page.locator(bSwapDetSel).evaluate(el => el.open), false, 'Scenario 3: Session B does not inherit Session A <details> state');

    // Open Session B's historical panel bMdV1.
    const bMdHistSel = `.wb-entry.historical[data-entry="${ids.bMdV1}"] > .entry-panel`;
    await page.locator(bMdHistSel + ' > .entry-panel-tools > .pchev').waitFor({ state: 'visible' });
    await page.locator(bMdHistSel + ' > .entry-panel-tools > .pchev').click();
    await page.waitForFunction(sel => window.wbPanel.isOpen(document.querySelector(sel)), bMdHistSel);
    await page.waitForFunction(({ key, hkey }) => {
      const entries = JSON.parse(sessionStorage.getItem(key) || '[]');
      return entries.some(pair => pair[0] === hkey && pair[1] === true);
    }, { key: DISC_KEY, hkey: `livepeer/entry:${ids.bMdV1}:history` });
    await page.evaluate(() => { if (document.activeElement && document.activeElement.blur) document.activeElement.blur(); });

    // Swap back in place B -> A.
    page = await swapTo(page, 'livesession');
    await page.locator('section.topic[data-topic="swap-details"]').evaluate(el => {
      window.WsBoardAnchor.select(el, { smooth: false });
    });
    await page.locator(aSwapDetSel).waitFor({ state: 'attached' });
    await page.locator('section.topic[data-topic="live-md"]').evaluate(el => {
      window.WsBoardAnchor.select(el, { smooth: false });
    });
    await page.waitForFunction(({ mdHist, swapDet }) => {
      const mh = document.querySelector(mdHist);
      const sd = document.querySelector(swapDet);
      return mh && window.wbPanel.isOpen(mh) && sd && sd.open;
    }, { mdHist: aMdHistSel, swapDet: aSwapDetSel });

    async function assertClosingTopicFolded(frame, phaseLabel) {
      await frame.locator('section.topic[data-topic="closing-a"]').evaluate(el => {
        window.WsBoardAnchor.select(el, { smooth: false });
      });
      await frame.waitForFunction(closeDet => {
        const sec = document.querySelector('section.topic[data-topic="closing-a"]');
        return !!sec && !sec.hasAttribute('data-wb-virtual') && !!document.querySelector(closeDet);
      }, aCloseDetSel);
      const state = await frame.evaluate(closeDet => {
        const sec = document.querySelector('section.topic[data-topic="closing-a"]');
        const cd = document.querySelector(closeDet);
        const allDetails = sec ? Array.from(sec.querySelectorAll('details')) : [];
        return {
          closed: !!(sec && sec.classList.contains('closed')),
          hasItem: !!cd,
          closeItemOpen: cd ? cd.open : null,
          detailsCount: allDetails.length,
          openDetails: allDetails.filter(d => d.open).map(d => d.getAttribute('data-key') || d.className),
        };
      }, aCloseDetSel);
      assert.equal(state.closed, true, `Scenario 3: closing-a is closed after ${phaseLabel}`);
      assert.equal(state.hasItem, true, `Scenario 3: closed-topic .sx exists after ${phaseLabel}`);
      assert.equal(state.closeItemOpen, false, `Scenario 3: closed-topic .sx stays closed after ${phaseLabel}`);
      assert(state.detailsCount >= 1, `Scenario 3: closed-topic has hydrated <details> after ${phaseLabel}`);
      assert.deepEqual(state.openDetails, [], `Scenario 3: all closed-topic <details> stay closed after ${phaseLabel}`);
    }

    const s3Back = await page.evaluate(({ mdHist, swapDet }) => ({
      mdHistOpen: window.wbPanel.isOpen(document.querySelector(mdHist)),
      swapOpen: !!document.querySelector(swapDet)?.open,
    }), { mdHist: aMdHistSel, swapDet: aSwapDetSel });
    assert.equal(s3Back.mdHistOpen, true, 'Scenario 3: Session A :history stays open after A -> B -> A');
    assert.equal(s3Back.swapOpen, true, 'Scenario 3: Session A <details class="sx"> stays open after A -> B -> A');
    await assertClosingTopicFolded(page, 'swap');

    stores = await readStores(page);
    assert.equal(discHas(stores, `livepeer/entry:${ids.bMdV1}:history`, true), true, 'Scenario 3: Session B key retained alongside Session A');
    assert.equal(discHas(stores, `livesession/panel:${ids.aUnvPanel}`), false, 'Scenario 3: unviewed server default panel never written to disclosure');
    assert.equal(stores.v2.some(r => r.key.endsWith('/' + ids.aUnvPanel)), false, 'Scenario 3: unviewed server default panel never written to panels.v2');
    assert.equal(stores.shut.some(k => k.endsWith('panel:' + ids.aUnvPanel)), false, 'Scenario 3: unviewed server default panel never written to panelshut.v2');

    // Same-tab reload preserves sessionStorage disclosures.
    await tab.evaluate(() => { document.getElementById('f').contentWindow.location.reload(); });
    page = await frameReady('livesession');
    await showFrame();
    await page.waitForFunction(() => !!(window.WsBoardViewport && window.WsBoardViewport.ready && window.WsBoardViewport.ready()));
    await page.locator('section.topic[data-topic="live-md"]').evaluate(el => {
      window.WsBoardAnchor.select(el, { smooth: false });
    });
    await page.waitForFunction(({ mdHist, swapDet }) => {
      const mh = document.querySelector(mdHist);
      const sd = document.querySelector(swapDet);
      return mh && window.wbPanel.isOpen(mh) && sd && sd.open;
    }, { mdHist: aMdHistSel, swapDet: aSwapDetSel });
    await assertClosingTopicFolded(page, 'reload');
    console.log('Scenario 3: PASS');

    // === SCENARIO 4: Eviction guard on visible open panel & virtualize/restore preserves open state ===
    await page.locator('section.topic[data-topic="live-md"]').evaluate(el => {
      window.WsBoardAnchor.select(el, { smooth: false });
    });
    await page.waitForFunction(sel => {
      const p = document.querySelector(sel);
      if (!p) return false;
      const col = document.getElementById('bcol').getBoundingClientRect();
      const r = p.getBoundingClientRect();
      return r.height > 0 && r.bottom > col.top && r.top < col.bottom;
    }, aMdHistSel);

    // Attempt forced offscreen eviction while visible -> must NOT evict visible open panel.
    await page.evaluate(() => {
      const topic = document.querySelector('section.topic[data-topic="live-md"]');
      window.wbHistory.evictOffscreen(topic, { offscreenTopic: true, force: true });
    });
    await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
    assert.equal(await page.locator(aMdHistSel).count(), 1, 'Scenario 4: visible open panel is never evicted');
    assert.equal(await page.locator(aMdHistSel).evaluate(el => window.wbPanel.isOpen(el)), true, 'Scenario 4: visible open panel stays open after forced eviction attempt');

    // Scroll far down so live-md is offscreen and gets virtualized.
    await page.locator('section.topic[data-topic="tail-13"]').evaluate(el => {
      window.WsBoardAnchor.select(el, { smooth: false });
    });
    await page.evaluate(() => {
      if (window.WsBoardVirtual && window.WsBoardVirtual.reconcile) window.WsBoardVirtual.reconcile({ full: true });
    });
    await page.waitForFunction(() => {
      const sec = document.querySelector('section.topic[data-topic="live-md"]');
      return !!sec && sec.hasAttribute('data-wb-virtual');
    });
    stores = await readStores(page);
    assert.equal(discHas(stores, mdHistKey, true), true, 'Scenario 4: disclosure keeps eOld:history=true while virtualized');

    // Scroll back up to live-md and verify eOld:history rehydrates expanded.
    await page.locator('section.topic[data-topic="live-md"]').evaluate(el => {
      window.WsBoardAnchor.select(el, { smooth: false });
    });
    await page.waitForFunction(sel => {
      const sec = document.querySelector('section.topic[data-topic="live-md"]');
      const p = document.querySelector(sel);
      return !!sec && !sec.hasAttribute('data-wb-virtual') && !!p && window.wbPanel.isOpen(p);
    }, aMdHistSel);
    await waitForDocFrameMarker(page, aMdHistSel, 'MD-V1-BODY-MARKER');
    console.log('Scenario 4: PASS');

    assert.deepEqual(errors, [], 'expected zero pageerror/console.error');
    console.log('disclosure persistence 4-scenario browser suite: PASS');
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exitCode = 1; });
