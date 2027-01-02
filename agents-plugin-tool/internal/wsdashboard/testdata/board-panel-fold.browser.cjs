// Run by TestBoardPanelFoldPersistenceBrowser against real board region
// events. Panel folds are stored only for an explicit reader toggle.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, updates, idJSON] = process.argv.slice(2);
const ids = JSON.parse(idJSON);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const TOPIC = 'section.topic[data-topic="fold"]', A = '#' + ids.a, B = '#' + ids.b;
const A_OLD = `.wb-entry.historical[data-entry="${ids.aOld}"] .entry-panel`;
const V2 = 'ws.whiteboard.panels.v2', V1 = 'ws.whiteboard.panels', SHUT2 = 'ws.dashboard.panelshut.v2', SHUT1 = 'ws.dashboard.panelshut';

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const tab = await browser.newPage({ viewport: { width: 1440, height: 950 }, reducedMotion: 'reduce' });
    applyDefaultTimeouts(tab);
    const errors = [];
    tab.on('pageerror', e => { errors.push(e.message); console.error('pageerror:', e.message); });
    async function open(older = true) {
      await tab.goto(base + '/s/livesession');
      const active = tab.locator('iframe.sframe.on');
      await active.waitFor();
      const page = await (await active.elementHandle()).contentFrame();
      await page.waitForFunction(() => window.WsBoardAnchor?.free() && window.wbPanel && window.wbHistory?.restorePanel);
      await page.locator(TOPIC).evaluate(el => window.WsBoardAnchor.select(el, { smooth: false }));
      await page.locator(B).waitFor();
      // The history window keeps older rows behind its gap: load them all.
      // Auto-hydration on reveal/scroll can detach the gap while Playwright
      // prepares a locator.click(), so click in-page only if still present.
      for (let i = 0; older && await page.locator(TOPIC + ' .history-gap [data-load="up"]').count(); i++) {
        assert(i < 10, 'history gap ends');
        const before = await page.locator(TOPIC + ' .wb-entry').count();
        const clicked = await page.evaluate(sel => {
          const btn = document.querySelector(sel + ' .history-gap [data-load="up"]');
          if (!btn) return false;
          btn.click();
          return true;
        }, TOPIC);
        if (!clicked) break;
        await page.waitForFunction(([sel, n]) =>
          (document.querySelectorAll(sel + ' .wb-entry').length > n ||
            !document.querySelector(sel + ' .history-gap [data-load="up"]')) &&
          !document.querySelector(sel + ' .history-gap[data-loading]'), [TOPIC, before]);
      }
      if (older) await page.locator(A_OLD).waitFor({ state: 'attached' });
      await page.locator(TOPIC).evaluate(el => el.scrollIntoView({ block: 'start' }));
      return page;
    }
    async function update() {
      const response = await tab.request.post(updates + '/?action=log');
      assert.equal(response.status(), 204);
    }
    const state = page => page.evaluate(([a, b, aOld, c, keys]) => {
      const o = sel => { const d = document.querySelector(sel); return d ? window.wbPanel.isOpen(d) : null; };
      const store = {};
      keys.forEach(k => { store[k] = JSON.parse(localStorage.getItem(k)); });
      return { a: o(a), b: o(b), aOld: o(aOld), c: o(c), store, scope: document.documentElement.getAttribute('data-rid') || document.documentElement.getAttribute('data-wb-reply') };
    }, [A, B, A_OLD, '#' + ids.c, [V2, V1, SHUT2, SHUT1]]);
    const recorded = s => (s.store[V2] || []).map(r => [r.key.slice(r.key.lastIndexOf('/') + 1), r.folded]);
    // The toggle event (the writer) lands a task after the disclosure flips.
    const stored = (page, folded) => page.waitForFunction(([key, id, folded]) =>
      (JSON.parse(localStorage.getItem(key)) || []).some(r => r.key.endsWith('/' + id) && r.folded === folded), [V2, ids.b, folded]);

    // 1. Server defaults: latest panels open, the superseded version and a
    //    closed topic's panel folded; none of them is written.
    let page = await open();
    let s = await state(page);
    assert.deepEqual([s.a, s.b, s.aOld], [true, true, false], 'server defaults ' + JSON.stringify(s));
    assert.notEqual(s.c, true, 'closed topic panel stays folded ' + JSON.stringify(s));
    assert.deepEqual(recorded(s), [], 'server defaults are not recorded ' + JSON.stringify(s.store));
    assert.equal(s.store[SHUT2], null, 'no shut list for defaults');
    console.log('server defaults render and are not recorded');

    // 2. Legacy records (auto-captured folded:true under the v1 keys) are
    //    dropped on load and never fold the panel.
    await page.evaluate(([scope, ids, V1, SHUT1]) => {
      localStorage.setItem(V1, JSON.stringify([{ key: scope + '/' + ids.b, folded: true, read: ids.bEntry, seen: ids.bEntry }]));
      localStorage.setItem(SHUT1, JSON.stringify([scope + '/panel:' + ids.b]));
    }, [s.scope, ids, V1, SHUT1]);
    page = await open();
    s = await state(page);
    assert.equal(s.b, true, 'legacy fold records are ignored ' + JSON.stringify(s));
    assert.deepEqual([s.store[V1], s.store[SHUT1]], [null, null], 'legacy keys are removed ' + JSON.stringify(s.store));
    console.log('legacy v1 records ignored and removed');

    // 3. An explicit fold is written, and an explicit unfold of the
    //    superseded version opens it; both survive a live morph.
    await page.locator(B + ' > .entry-panel-tools > .pchev').click();
    await page.waitForFunction(sel => !window.wbPanel.isOpen(document.querySelector(sel)), B);
    await stored(page, true);
    await page.locator(A_OLD + ' > .entry-panel-tools > .pchev').click();
    await page.waitForFunction(sel => window.wbPanel.isOpen(document.querySelector(sel)), A_OLD);
    s = await state(page);
    assert.deepEqual(recorded(s), [[ids.b, true]], 'explicit fold recorded ' + JSON.stringify(s.store));
    await update();
    await page.waitForFunction(sel => /MORPH-LOG-MARKER/.test(document.querySelector(sel).innerHTML), TOPIC);
    s = await state(page);
    assert.deepEqual([s.a, s.b, s.aOld], [true, false, true], 'explicit choices survive a morph ' + JSON.stringify(s));
    console.log('explicit fold and superseded unfold survive a morph');

    // 4. The fold survives a reload; an explicit unfold clears it.
    page = await open(false);
    s = await state(page);
    assert.deepEqual([s.a !== false, s.b], [true, false], 'explicit fold survives a reload ' + JSON.stringify(s));
    await page.locator(B + ' > .entry-panel-tools > .pchev').click();
    await page.waitForFunction(sel => window.wbPanel.isOpen(document.querySelector(sel)), B);
    await stored(page, false);
    s = await state(page);
    assert.deepEqual(recorded(s), [[ids.b, false]], 'explicit unfold recorded ' + JSON.stringify(s.store));
    page = await open(false);
    s = await state(page);
    assert.equal(s.b, true, 'explicit unfold survives a reload ' + JSON.stringify(s));
    assert.deepEqual(errors, [], 'no browser errors');
    console.log('fold persistence: PASS');
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
