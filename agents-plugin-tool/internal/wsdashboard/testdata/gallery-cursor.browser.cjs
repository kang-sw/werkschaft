// Phase 1 cursor/hold acceptance. Every wait follows a DOM or network event.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const base = process.argv[2];
const key = 'ws.dashboard.bgal.cursor', prefix = 'ws.dashboard.cards.';
const snapshot = { rev: 10, writable: true, presets: [], panels: [
  { id: 'g1', kind: 'scratchpad', title: 'Global sentinel', data: { text: 'Global stays visible' } }
] };
function record(id, active = id) {
  return { cards: [{ id: 'card-' + id, kind: 'scratchpad', pinned: 1, data: { title: id, text: id } }], topics: [],
    gallery: { v: 1, rev: 1, active, pages: [{ id, root: { card: 'card-' + id } }] } };
}
async function context(browser, width, cursor = { scope: 'global', id: 'g1' }) {
  const ctx = await browser.newContext({ viewport: { width, height: 1000 }, reducedMotion: 'reduce' });
  await ctx.addInitScript(({ key, prefix, cursor, a, b }) => {
    if (!localStorage.getItem(key)) localStorage.setItem(key, JSON.stringify(cursor));
    for (const [rid, rec] of [['livesession', a], ['livepeer', b]]) {
      if (!localStorage.getItem(prefix + rid)) localStorage.setItem(prefix + rid, JSON.stringify(rec));
    }
    window.__cursorProbe = { layouts: 0, writes: [], activations: [], hidden: [], tabs: [] };
    const probe = window.__cursorProbe;
    const save = Storage.prototype.setItem;
    Storage.prototype.setItem = function(k, v) {
      if (k === key || k.startsWith(prefix) && !k.endsWith('.state-filter')) probe.writes.push([k, v, new Error().stack]);
      return save.call(this, k, v);
    };
    const set = Element.prototype.setAttribute;
    Element.prototype.setAttribute = function(k, v) {
      if (this.id === 'grid' && k === 'data-tab') probe.tabs.push([v, new Error().stack]);
      if (this.id === 'bgal' && (k === 'data-sys-active' || k === 'data-global-active')) probe.activations.push([k, v]);
      return set.call(this, k, v);
    };
    let cards;
    Object.defineProperty(window, 'WsCards', { configurable: true, get: () => cards, set(value) {
      cards = value;
      const mount = value.mount;
      value.mount = function(el, opts) {
        const layout = opts.layout;
        opts.layout = function(s) { probe.layouts++; return layout && layout(s); };
        return mount.call(this, el, opts);
      };
    } });
  }, { key, prefix, cursor, a: record('page-a'), b: record('page-b') });
  return ctx;
}
async function frame(tab) {
  const loc = tab.locator('iframe.sframe.on');
  await loc.waitFor({ state: 'attached' });
  const f = await (await loc.elementHandle()).contentFrame();
  await f.waitForFunction(() => window.WsCards && WsCards.bound() && WsCards.gallery() && !WsCards.gallery().hasAttribute('data-session-hold'));
  return f;
}
async function open(ctx) {
  const tab = await ctx.newPage();
  await tab.goto(base + '/s/livesession', { waitUntil: 'domcontentloaded' });
  return { tab, f: await frame(tab) };
}
async function routeSnapshot(ctx) {
  await ctx.route('**/api/gallery/global-panels', r => r.fulfill({ json: snapshot }));
}
async function settled(f, rid) {
  await f.waitForFunction(id => window.WsSessionState && WsSessionState().rid === id && WsCards.bound() && !WsCards.gallery().hasAttribute('data-session-hold'), rid);
}
async function navigate(f, rid, hash = '') {
  await f.evaluate(({ rid, hash }) => parent.postMessage({ wsShell: 'nav', href: '/s/' + rid + hash }, location.origin), { rid, hash });
}
async function active(f, scope, id) {
  try { await f.waitForFunction(({ scope, id }) => scope === 'global' ? WsCards.activeGlobal() === id : scope === 'sys' ? WsCards.activeSys() === id : WsCards.gallery().getAttribute('data-pos') === String(id), { scope, id }); } catch (e) { console.log('active-timeout', JSON.stringify(await f.evaluate(() => ({ cursor: WsCards.cursor(), panels: WsCards.globalPanels(), active: WsCards.activeGlobal(), probe: window.__cursorProbe })))); throw e; }
}
async function board(f) {
  await f.evaluate(() => document.querySelector('#conv-right-group [data-cv-right="board"], #tabbar [data-tab="board"]').click());
}
async function heldSwap(tab, f, rid) {
  assert.deepEqual(await f.evaluate(() => WsCards.cursor()), { scope: 'global', id: 'g1' }, 'swap precondition: global cursor is active');
  let release, entered;
  const gate = new Promise(r => { release = r; }), request = new Promise(r => { entered = r; });
  const pattern = '**/s/' + rid + '/fragment?*';
  await tab.route(pattern, async route => { entered(); await gate; await route.continue(); });
  await f.evaluate(() => {
    const g = WsCards.gallery(), p = window.__cursorProbe;
    p.layouts = 0; p.writes = []; p.hidden = []; p.holdSamples = [];
    let seen = false;
    function sample() {
      if (!g.hasAttribute('data-session-hold')) return !seen;
      seen = true;
      const rail = document.querySelector('#grid[data-cv-unified]') ? document.querySelector('#conv-strip') : g.querySelector('.gal-rail');
      const panel = g.querySelector('.gal-global-page[data-global="g1"]');
      const visible = el => { const r = el.getBoundingClientRect(); return getComputedStyle(el).visibility === 'visible' && r.width > 0 && r.height > 0; };
      p.holdSamples.push(visible(rail) && visible(panel) && !g.hidden && g.inert && g.getAttribute('data-global-active') === 'g1');
      return true;
    }
    const watch = new MutationObserver(() => { if (!sample()) watch.disconnect(); });
    watch.observe(g, { attributes: true, subtree: true });
    function rendered() { if (sample()) requestAnimationFrame(rendered); else watch.disconnect(); }
    requestAnimationFrame(rendered);
    new MutationObserver(rows => { for (const row of rows) if (row.attributeName === 'hidden') p.hidden.push(g.hidden); }).observe(g, { attributes: true, attributeFilter: ['hidden'] });
  });
  await navigate(f, rid);
  await request;
  await f.waitForFunction(() => WsCards.gallery().hasAttribute('data-session-hold'));
  const hold = await f.evaluate(() => {
    const g = WsCards.gallery();
    const visible = el => { const r = el.getBoundingClientRect(); return getComputedStyle(el).visibility === 'visible' && r.width > 0 && r.height > 0; };
    return { inert: g.inert, hidden: g.hidden, rail: visible(document.querySelector('#grid[data-cv-unified]') ? document.querySelector('#conv-strip') : g.querySelector('.gal-rail')), global: visible(g.querySelector('.gal-global-page[data-global="g1"]')),
      active: g.getAttribute('data-global-active'),
      dots: [...g.querySelectorAll('.gal-dot.page')].map(x => x.getAttribute('data-page-id')) };
  });
  assert.equal(hold.inert, true); assert.equal(hold.hidden, false);
  assert.equal(hold.active, 'g1'); assert.equal(hold.rail, true); assert.equal(hold.global, true); assert.ok(hold.dots.length);
  release(); await settled(f, rid); await tab.unroute(pattern);
  const after = await f.evaluate(() => window.__cursorProbe);
  assert.ok(after.holdSamples.length && after.holdSamples.every(Boolean), '(d) rail/global stay visible throughout every held frame');
  assert.equal(after.layouts, 0, '(d) unchanged geometry skips opt.layout');
  assert.deepEqual(after.hidden, [], '(d) gallery.hidden never changes');
  assert.deepEqual(after.writes, [], '(a) warm mount never persists gallery/cursor');
  assert.equal(await f.locator('.gal-dot.page[data-page-id="page-a"]').count(), 0, 'outgoing dots swept');
}
(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const width of [2560, 700]) {
      const ctx = await context(browser, width);
      await routeSnapshot(ctx);
      const { tab, f } = await open(ctx);
      await board(f);
      await f.evaluate(() => WsCards.showGlobal('g1'));
      await active(f, 'global', 'g1');
      await heldSwap(tab, f, 'livepeer');
      await active(f, 'global', 'g1');
      assert.equal(await f.evaluate(() => JSON.parse(localStorage.getItem('ws.dashboard.cards.livepeer')).gallery.active), 'page-b', '(a) B remembers its session page');
      assert.equal(await f.locator('#grid').getAttribute('data-tab'), 'board', '(e) warm board tab remains');
      console.log('PASS (a,d,e) global warm swap, hold and stable layout width=' + width);

      // (h) The remembered page empties, without taking over the cursor.
      await f.evaluate(() => WsCards.list('scratchpad')[0].pin(false));
      await active(f, 'global', 'g1');
      await f.evaluate(() => {
        const c = WsCards.list('scratchpad')[0];
        WsCards.move(c.el, { pin: true });
      });
      await active(f, 'session', 0);
      assert.deepEqual(await f.evaluate(() => WsCards.cursor()), { scope: 'session' });
      await f.evaluate(() => WsCards.showGlobal('g1'));
      await f.evaluate(() => WsCards.move(WsCards.list('scratchpad')[0].el, { pin: false }));
      await active(f, 'global', 'g1');
      console.log('PASS (h) pin-off/undock retain global; dock navigates width=' + width);

      if (width === 700) {
        await board(f);
        await f.evaluate(() => WsCards.showSys('git'));
        assert.deepEqual(await f.evaluate(() => WsCards.cursor()), { scope: 'sys', id: 'git' });
        await navigate(f, 'livesession'); await settled(f, 'livesession');
        await active(f, 'sys', 'git');
        assert.equal(await f.locator('#grid').getAttribute('data-tab'), 'board');
        console.log('PASS (b) narrow system cursor survives warm swap');
      } else {
        await navigate(f, 'livesession'); await settled(f, 'livesession');
      }
      // (c) Select a session page, then restore a different session's memory.
      await f.locator('.gal-dot.page[data-page-id="page-a"]').evaluate(el => el.click());
      await f.evaluate(() => localStorage.setItem('ws.dashboard.cards.livepeer', JSON.stringify({ cards: [], topics: [], gallery: { v: 1, active: null, pages: [], rev: 1 } })));
      await navigate(f, 'livepeer'); await settled(f, 'livepeer');
      await active(f, width === 700 ? 'session' : 'sys', width === 700 ? -1 : 'ticketmap');
      await navigate(f, 'livesession'); await settled(f, 'livesession');
      await active(f, 'session', 0);
      console.log('PASS (c) session memory and empty-session fallback width=' + width);

      // (f) Force the shell's shLoadIn path while retaining its JSON memo. The
      // shell asks the async safe-to-swap gate first (wsPrepareSessionSwap);
      // the sync predicate is only the older-page fallback.
      await f.evaluate(() => {
        WsCards.showGlobal('g1');
        window.wsPrepareSessionSwap = () => Promise.resolve(false);
        window.wsCanSwapSession = () => false;
      });
      assert.equal(await tab.evaluate(() => typeof WsShell.memo('ws.gallery.global-panels', 1, 0).get('snapshot')), 'string');
      const navigated = tab.waitForEvent('framenavigated', frame => frame !== tab.mainFrame() && frame.url().includes('/s/livepeer'));
      await navigate(f, 'livepeer'); await navigated;
      const cold = await frame(tab);
      await active(cold, 'global', 'g1');
      const trace = await cold.evaluate(() => window.__cursorProbe.activations);
      assert.equal(trace[0][0], 'data-global-active', '(f) first paint uses shell snapshot');
      assert.equal(trace.some(([name]) => name === 'data-sys-active'), false, '(f) no transient default-system activation');
      console.log('PASS (f) cold shLoadIn frame-0 global restore width=' + width);
      if (width === 700) {
        await board(cold);
        await cold.evaluate(() => { window.__cursorProbe.tabs = []; });
        await navigate(cold, 'livesession', '#entry=missing'); await settled(cold, 'livesession');
        const tabs = await cold.evaluate(() => window.__cursorProbe.tabs);
        assert.ok(tabs.some(([tab, stack]) => tab === 'convo' && stack.includes('bootSession')), 'bootPanes selects conversation for a destination hash before saved-draft recovery');
      }
      await ctx.close();
    }
    // (g) A fresh shell paints before its held initial fetch resolves.
    for (const width of [2560, 700]) {
      const ctx = await context(browser, width);
      let release, entered;
      const gate = new Promise(r => { release = r; }), requested = new Promise(r => { entered = r; });
      await ctx.route('**/api/gallery/global-panels', async r => { entered(); await gate; await r.fulfill({ json: snapshot }); });
      const { tab, f } = await open(ctx);
      await requested;
      assert.equal(await f.locator('#grid').getAttribute('data-tab'), 'convo', 'cold boot without a board draft selects conversation');
      assert.equal(await f.evaluate(() => WsCards.globalPanels().length), 0);
      assert.ok(await f.locator('#bgal').getAttribute('data-pos'), '(g) first paint completed without fetch');
      release(); await active(f, 'global', 'g1');
      assert.equal(await f.evaluate(() => JSON.parse(localStorage.getItem('ws.dashboard.cards.livesession')).gallery.active), 'page-a');
      console.log('PASS (g) no-snapshot deferred initial activation width=' + width);
      await tab.close(); await ctx.close();
    }
    console.log('PASS GalleryCursorBrowser (a)-(h); skipped=0');
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
