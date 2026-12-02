// Real framed swaps retain per-session state and shell slots without leaking
// resources. The viewport matrix covers hidden/free reading restoration and
// empty fetch gaps at both sizes and all three board lengths.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base] = process.argv.slice(2);
const wait = ms => new Promise(r => setTimeout(r, ms));

// probe counts, in a framed page only, what outlives a session.
const probe = () => {
  if (window === window.top) return;
  const L = new Map(), O = new Map(), I = new Set();
  let nid = 0;
  const ids = new WeakMap(), idOf = o => { if (o === null || (typeof o !== 'object' && typeof o !== 'function')) return String(o); let v = ids.get(o); if (!v) ids.set(o, v = ++nid); return v; };
  const cap = o => typeof o === 'boolean' ? o : !!(o && o.capture);
  const ET = EventTarget.prototype, add = ET.addEventListener, rem = ET.removeEventListener;
  ET.addEventListener = function (type, fn, o) {
    if (fn && !(o && o.once)) {
      const k = idOf(this) + '|' + type + '|' + idOf(fn) + '|' + cap(o);
      L.set(k, this);
      if (o && o.signal) o.signal.addEventListener('abort', () => L.delete(k));
    }
    return add.call(this, type, fn, o);
  };
  ET.removeEventListener = function (type, fn, o) { L.delete(idOf(this) + '|' + type + '|' + idOf(fn) + '|' + cap(o)); return rem.call(this, type, fn, o); };
  for (const name of ['ResizeObserver', 'MutationObserver', 'IntersectionObserver']) {
    const C = window[name];
    if (!C) continue;
    const P = C.prototype, observe = P.observe, unobserve = P.unobserve, disconnect = P.disconnect;
    P.observe = function (t, o) { let s = O.get(this); if (!s) O.set(this, s = new Set()); s.add(t); return observe.call(this, t, o); };
    if (unobserve) P.unobserve = function (t) { const s = O.get(this); if (s) s.delete(t); return unobserve.call(this, t); };
    P.disconnect = function () { O.delete(this); return disconnect.call(this); };
  }
  const si = window.setInterval, ci = window.clearInterval;
  window.setInterval = function () { const id = si.apply(window, arguments); I.add(id); return id; };
  window.clearInterval = function (id) { I.delete(id); return ci.call(window, id); };
  const live = t => t === window || t === document || (t && t.isConnected === true);
  window.__leak = () => {
    let listeners = 0, observed = 0;
    L.forEach(t => { if (live(t)) listeners++; });
    O.forEach(s => s.forEach(t => { if (live(t)) observed++; }));
    return { listeners, observed, intervals: I.size, elements: document.getElementsByTagName('*').length, docFrames: document.querySelectorAll('iframe.doc-frame').length };
  };
};

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1600, height: 1000 } });
    await context.addInitScript(probe);
    const tab = await context.newPage();
    const errors = [];
    tab.on('pageerror', e => errors.push(e.message));
    const fileRequests = [], heldListings = [];
    let holdListings = false;
    tab.on('request', request => {
      const u = new URL(request.url());
      if (/^\/s\/(livesession|livepeer)\/fs\//.test(u.pathname)) fileRequests.push(u.pathname + u.search);
    });
    const answerListing = route => {
      const u = new URL(route.request().url()), id = u.pathname.split('/')[2];
      return route.fulfill({ json: { root: '/fixture/' + id, name: id, abs: '/fixture/' + id, sep: '/',
        dir: u.searchParams.get('dir') || '', session: true,
        entries: [{ name: id + '-only.txt', dir: false, size: 1 }] } });
    };
    // Distinct listings expose the explorer's captured route and directory cache.
    await tab.route(/\/s\/(livesession|livepeer)\/fs\/list(?:\?|$)/, route => {
      if (holdListings) heldListings.push(route);
      else return answerListing(route);
    });
    await tab.route('**/__host', route => route.fulfill({ contentType: 'text/html', body: '<!doctype html><title>host</title><body></body>' }));
    await tab.goto(base + '/__host');
    await tab.evaluate(() => {
      window.msgs = [];
      window.addEventListener('message', e => { if (e.data && e.data.wsShell) window.msgs.push(e.data); });
      const f = document.createElement('iframe');
      f.id = 'f'; f.style.cssText = 'position:absolute;inset:0;width:100%;height:100%;border:0';
      f.src = '/s/livesession?frame=1';
      document.body.append(f);
    });
    const frame = async () => (await (await tab.locator('#f').elementHandle()).contentFrame());
    for (let i = 0; i < 200; i++) { try { if (await (await frame()).evaluate(() => document.readyState === 'complete')) break; } catch (e) { /* loading */ } await wait(25); }
    const f = await frame();
    await f.waitForSelector('#bcol');
    await tab.evaluate(() => document.getElementById('f').contentWindow.postMessage({ wsShell: 'shown', shown: true }, location.origin));
    const ready = await tab.evaluate(() => window.msgs.find(m => m.wsShell === 'ready'));
    assert.equal(ready && ready.swap, 1, 'a swap-capable page says swap in ready');
    assert.equal(await f.evaluate(() => typeof window.wsCanSwapSession === 'function' && window.wsCanSwapSession()), true);
    await wait(2000);
    const snap = async () => {
      const state = await f.evaluate(() => Object.assign(window.__leak(), {
        state: window.WsSessionState(), path: location.pathname, title: document.title,
        harness: document.querySelector('#r-head .tph-id')?.getAttribute('data-h'),
        harnessControls: document.querySelectorAll('#r-head .tph-hs, #r-head .host, #r-head .pmhead').length
      }));
      assert.equal(state.harnessControls, 0, 'no removed header controls after boot or warm swap');
      assert.equal(state.harness, state.state.rid === 'livepeer' ? 'pi' : 'claude',
        'session harness metadata follows A/B/A warm swaps');
      return state;
    };
    await f.evaluate(() => {
      window.__cardInfrastructure = [window.WsCards.toolbar(), window.WsCards.gallery(),
        document.querySelector('.dcv-edge'), ...document.querySelectorAll('#bgal .gal-page[data-page-panel]')].filter(Boolean);
    });
    const cardKey = id => 'ws.dashboard.cards.' + id;
    const cardStore = id => f.evaluate(key => localStorage.getItem(key), cardKey(id));
    const panelCards = () => f.evaluate(() => window.WsCards.list('panel').map(c => ({
      id: c.id, kind: c.kind, data: c.data, pinned: c.pinned, h: c.h,
      docked: window.WsCards.isDocked(c.el),
      source: c.body.querySelector('iframe.doc-frame')?.getAttribute('data-srcdoc') || ''
    })));
    async function pinPanel(text) {
      const button = f.locator('#r-board .wb-entry.panel:not(.historical) details.entry-panel > summary > .ppin').first();
      await button.click();
      await f.waitForFunction(text => {
        const cards = window.WsCards.list('panel'), c = cards[0];
        return cards.length === 1 && c.pinned && window.WsCards.isDocked(c.el) &&
          c.body.querySelector('iframe.doc-frame')?.getAttribute('data-srcdoc')?.includes(text);
      }, text);
      assert.equal(await button.getAttribute('aria-pressed'), 'true', 'the served panel pin is active');
      const cards = await panelCards();
      const raw = await cardStore(await f.evaluate(() => document.documentElement.getAttribute('data-rid')));
      assert.ok(raw, 'pinning writes the current session card key');
      const stored = JSON.parse(raw).cards;
      assert.equal(stored.length, 1, 'only one panel card is persisted');
      assert.deepEqual(stored.map(c => ({ id: c.id, kind: c.kind, data: c.data, pinned: c.pinned, h: c.h })),
        cards.map(({ id, kind, data, pinned, h }) => ({ id, kind, data, pinned, h })));
      await wait(1000);
      return cards;
    }
    async function checkExplorer(id) {
      const before = fileRequests.length, other = id === 'livesession' ? 'livepeer' : 'livesession';
      const sheet = f.locator('#toolbar-files'), button = f.locator('.board-files');
      holdListings = true;
      await button.focus(); // Ctrl+E deliberately ignores editable targets.
      await tab.keyboard.press('Control+e');
      await sheet.waitFor({ state: 'visible' });
      for (let i = 0; i < 200 && !heldListings.length; i++) await wait(25);
      assert.ok(heldListings.length, 'Ctrl+E loads the current explorer for ' + id);
      assert.equal(await sheet.locator('.fentry[data-entry="' + other + '-only.txt"]').count(), 0,
        'the previous session directory cache is absent while ' + id + ' is loading');
      holdListings = false;
      for (const route of heldListings.splice(0)) {
        assert.equal(new URL(route.request().url()).pathname, '/s/' + id + '/fs/list', 'the explorer loads the current session route');
        await answerListing(route);
      }
      await sheet.locator('.fentry[data-entry="' + id + '-only.txt"]').waitFor({ state: 'visible' });
      const refreshed = tab.waitForResponse(response => new URL(response.url()).pathname === '/s/' + id + '/fs/list');
      await sheet.locator('.fhd > button').nth(1).click(); // Refresh the active directory.
      assert.equal((await refreshed).status(), 200, 'the explorer refresh loads the current filesystem route');
      await sheet.locator('.fentry[data-entry="' + id + '-only.txt"]').waitFor({ state: 'visible' });
      assert.ok(fileRequests.slice(before).every(path => path.startsWith('/s/' + id + '/fs/')),
        'Ctrl+E and refresh use only ' + id + ': ' + JSON.stringify(fileRequests.slice(before)));
      assert.equal(await sheet.locator('.fentry[data-entry="' + other + '-only.txt"]').count(), 0,
        'the explorer never shows the previous session listing');
      await button.focus();
      await tab.keyboard.press('Control+e');
      await sheet.waitFor({ state: 'hidden' });
      await wait(100);
    }
    // Hold the real fragment response so assertions see reset's entire fetch gap.
    let heldFragment = null;
    await tab.route(/\/fragment\?.*&kind=/, route => { heldFragment = route; });
    const slot = () => f.evaluate(() => {
      const g = document.getElementById('bgal'), root = document.documentElement;
      return { width: document.getElementById('grid').getBoundingClientRect().width,
        galleryWidth: g.getBoundingClientRect().width, mode: root.getAttribute('data-gal'),
        pincol: root.hasAttribute('data-pincol'), eff: root.style.getPropertyValue('--bgal-eff-w'),
        hidden: g.hidden, display: getComputedStyle(g).display,
        identity: g === window.__cardInfrastructure[1], held: g.hasAttribute('data-session-hold'), inert: g.inert,
        concealed: [...g.children].every(n => getComputedStyle(n).visibility === 'hidden' && getComputedStyle(n).pointerEvents === 'none') };
    });
    async function swap(id, ok = true, transition = null, layoutOnly = false) {
      if (ok) {
        await f.evaluate(() => {
          window.__oldCardChrome = [...window.WsCards.list().map(c => c.el),
            ...document.querySelectorAll('#bgal .gal-page:not(.gal-plus):not([data-page-panel]), #bgal .gal-pane, #bgal .gal-dot.page')];
          window.wbPill.pending = 3; window.wbPill.update();
        });
        await f.waitForFunction(() => !!document.querySelector('.oq-updates:not([hidden])'));
      }
      const beforeSlot = await slot();
      heldFragment = null;
      const n = await tab.evaluate(() => window.msgs.length);
      await tab.evaluate(id => document.getElementById('f').contentWindow.postMessage({ wsShell: 'swap', rid: id, path: '/s/' + id, hash: '', anchor: '' }, location.origin), id);
      for (let i = 0; i < 200 && !heldFragment; i++) await wait(25);
      assert.ok(heldFragment, 'fragment is held after reset for ' + id);
      for (let sample = 0; sample < 3; sample++) {
        await wait(75);
        const gap = await slot();
        assert.ok(gap.identity && gap.held && gap.inert && gap.concealed, 'retained shell is concealed and inert during fetch: ' + JSON.stringify(gap));
        for (const key of ['width', 'galleryWidth', 'mode', 'pincol', 'eff', 'hidden', 'display'])
          assert.equal(gap[key], beforeSlot[key], 'reset preserves outer ' + key + ' during delayed fetch to ' + id);
        if (ok) assert.equal(await f.evaluate(() => window.__oldCardChrome.every(n => !n.isConnected)), true, 'old session DOM is detached before fragment arrives');
      }
      if (transition?.width) {
        await tab.setViewportSize({ width: transition.width, height: 1000 });
        await f.waitForFunction(width => innerWidth === width, transition.width);
        await wait(150);
        const resized = await slot();
        assert.equal(resized.mode, beforeSlot.mode, 'unbound resize retains old gallery mode until mount');
        assert.equal(resized.eff, beforeSlot.eff, 'unbound resize retains effective width until mount');
        assert.ok(resized.held && resized.inert && resized.concealed);
      }
      const endGap = await slot();
      await heldFragment.continue(); heldFragment = null;
      let m = null;
      for (let i = 0; i < 400 && !m; i++) { m = await tab.evaluate(n => window.msgs.slice(n).find(x => x.wsShell === 'swapped'), n); if (!m) await wait(25); }
      assert.ok(m, 'swapped arrives for ' + id);
      assert.deepEqual({ ok: m.ok, rid: m.rid }, { ok, rid: id }, 'the swap to ' + id + (ok ? ' lands in place' : ' falls back to a load'));
      await wait(layoutOnly ? 500 : 2000);
      if (ok) {
        const bound = await slot();
        assert.ok(bound.identity && !bound.held && !bound.inert && !bound.hidden, 'incoming mount releases hold on the same always-open shell');
        assert.equal(bound.mode, transition?.mode || beforeSlot.mode, 'incoming layout reconciles viewport/mode');
        if (!transition || bound.mode === endGap.mode)
          assert.equal(bound.width, endGap.width, 'main pane does not expand/shrink after bind');
        if (transition?.mode === 'col') assert.ok(bound.pincol && bound.galleryWidth > 0 && bound.width < transition.width, 'wide boot restores reserved column');
        if (transition?.mode === 'narrow') assert.equal(bound.pincol, false, 'narrow boot uses overlay');
        console.log('SLOT ' + id + ' ' + JSON.stringify({ before: beforeSlot.width, gap: endGap.width, bound: bound.width, mode: bound.mode }));
        assert.equal(await f.evaluate(() => window.__oldCardChrome.every(n => !n.isConnected)), true, 'old session cards, user pages, panes and dots are detached');
        assert.equal(await f.evaluate(() => window.__cardInfrastructure.every(n => n.isConnected) &&
          window.WsCards.toolbar() === window.__cardInfrastructure[0] &&
          window.WsCards.gallery() === window.__cardInfrastructure[1]), true, 'the original toolbar, gallery, split and system pages stay mounted');
        assert.equal(await f.locator('#bgal').count(), 1, 'one gallery after every swap');
        assert.equal(await f.locator('.board-toolbar').count(), 1, 'one board toolbar after every swap');
        assert.equal(await f.locator('.dcv-edge').count(), 1, 'one conversation split handle after every swap');
        assert.equal(await f.evaluate(() => window.wbPill.pending), 0, 'session reset clears pending updates');
        assert.equal(await f.locator('#bcol > .oq-wrap').count(), 2, 'one wrapper per edge after every swap');
        assert.equal(await f.locator('.oq-updates:not([hidden])').count(), 0, 'old pending pill is gone');
        await f.evaluate(() => {
          document.getElementById('bcol').dispatchEvent(new Event('scroll'));
          document.dispatchEvent(new Event('visibilitychange'));
          window.wbPill.update();
        });
      }
      if (ok && !layoutOnly) await checkExplorer(id);
      return ok ? snap() : null;
    }
    const identity = await f.evaluate(() => (window.__identity = 'original'));
    assert.equal(await cardStore('livesession'), null, 'A starts without stored cards');
    assert.equal(await cardStore('livepeer'), null, 'B starts without stored cards');
    const aCards = await pinPanel('live board text');
    const aStored = await cardStore('livesession');
    assert.equal(await cardStore('livepeer'), null, 'pinning A never writes B');
    await checkExplorer('livesession');
    // Prime the same persistent resize infrastructure that B exercises below.
    for (const width of [1500, 1600]) {
      await tab.setViewportSize({ width, height: 1000 });
      await f.waitForFunction(width => innerWidth === width, width);
      await wait(500);
    }
    const a1 = await snap();
    await f.evaluate(() => {
      // A's per-session state a swap must not carry: a held region, an open key.
      const d = document.querySelector('details[data-k]') || document.querySelector('details');
      if (d) { d.open = !d.open; d.dispatchEvent(new Event('toggle')); }
    });
    const aOpen = (await snap()).state.open;
    let b1 = await swap('livepeer');
    assert.deepEqual(await panelCards(), [], 'A panel cards do not follow the swap to B');
    assert.equal(await f.locator('.bcard[data-kind="panel"]').count(), 0, 'A panel chrome is absent in B');
    assert.equal(await cardStore('livesession'), aStored, 'leaving A preserves its exact stored record');
    const bCards = await pinPanel('peer board text');
    assert.notEqual(bCards[0].id, aCards[0].id, 'B owns its own panel card');
    assert.equal(await cardStore('livesession'), aStored, 'pinning B preserves A byte for byte');
    for (const width of [1500, 1600]) {
      await tab.setViewportSize({ width, height: 1000 });
      await f.waitForFunction(width => innerWidth === width, width);
      await wait(500);
      assert.equal(await cardStore('livesession'), aStored, 'resizing B preserves A byte for byte at width ' + width);
      assert.deepEqual(JSON.parse(await cardStore('livepeer')).cards.map(c => c.id), [bCards[0].id], 'resizing B persists only B cards');
    }
    const bStored = await cardStore('livepeer');
    assert.deepEqual(await panelCards(), bCards, 'resizing keeps B panel content and pin');
    b1 = await snap();
    assert.equal(b1.path, '/s/livepeer');
    assert.equal(b1.state.rid, 'livepeer');
    assert.equal(b1.state.epoch, 1);
    assert.deepEqual(b1.state.held, []);
    assert.deepEqual(b1.state.tl.held, []);
    assert.equal(await f.evaluate(() => document.documentElement.getAttribute('data-rid')), 'livepeer');
    // A draft typed in B is saved on the way out and restored on the way back.
    await f.evaluate(() => { const t = document.getElementById('ctext'); t.value = 'draft for B'; t.dispatchEvent(new Event('input', { bubbles: true })); });
    await wait(400);
    assert.equal(await f.evaluate(() => window.wsCanSwapSession()), false, 'a page holding a draft is not offered a swap');
    const a2 = await swap('livesession');
    assert.deepEqual(await panelCards(), aCards, 'returning to A restores its panel card, content and pin');
    assert.equal(await cardStore('livesession'), aStored, 'restoring A preserves its exact record');
    assert.equal(await cardStore('livepeer'), bStored, 'leaving B preserves its exact record');
    assert.equal(await f.evaluate(() => document.getElementById('ctext').value), '', 'B\'s draft never shows in A');
    assert.equal(a2.state.rid, 'livesession');
    let b2 = await swap('livepeer');
    assert.deepEqual(await panelCards(), bCards, 'returning to B restores its own panel card, content and pin');
    assert.equal(await cardStore('livesession'), aStored, 'revisiting B leaves A untouched');
    assert.equal(await cardStore('livepeer'), bStored, 'restoring B preserves its exact record');
    let restored = '';
    for (let i = 0; i < 80 && restored !== 'draft for B'; i++) { restored = await f.evaluate(() => document.getElementById('ctext').value); if (restored !== 'draft for B') await wait(25); }
    assert.equal(restored, 'draft for B', 'B\'s draft comes back with B');
    await f.evaluate(() => { const t = document.getElementById('ctext'); t.value = ''; t.dispatchEvent(new Event('input', { bubbles: true })); });
    await wait(400);
    b2 = await snap(); // Compare B visits with the same empty composer.
    const a3 = await swap('livesession');
    assert.deepEqual(await panelCards(), aCards, 'a second return to A restores only A cards');
    assert.equal(await cardStore('livesession'), aStored, 'A stays byte for byte intact across A B A B A');
    assert.equal(await cardStore('livepeer'), bStored, 'B stays byte for byte intact across A B A B A');
    assert.equal(await f.evaluate(() => window.__identity), identity, 'every swap kept the frame\'s document');
    const keys = ['listeners', 'observed', 'intervals', 'elements', 'docFrames'];
    const pick = s => Object.fromEntries(keys.map(k => [k, s[k]]));
    console.log('A1 ' + JSON.stringify(pick(a1)) + '\nB1 ' + JSON.stringify(pick(b1)) + '\nA2 ' + JSON.stringify(pick(a2)) + '\nB2 ' + JSON.stringify(pick(b2)) + '\nA3 ' + JSON.stringify(pick(a3)));
    // Transient controls can expire during the first cycle. Cleanup is
    // allowed; resource growth is not, and subsequent A visits stay exact.
    for (const k of ['listeners', 'elements']) assert.ok(b2[k] <= b1[k], 'a second visit to B grows no ' + k + ' (' + b1[k] + ' -> ' + b2[k] + ')');
    for (const k of ['observed', 'intervals', 'docFrames']) assert.equal(b2[k], b1[k], 'a second visit to B keeps its ' + k);
    assert.deepEqual(pick(a3), pick(a2), 'a second A -> B -> A cycle leaks nothing');
    for (const k of ['listeners', 'observed', 'intervals', 'docFrames']) assert.ok(a2[k] <= a1[k], 'A -> B -> A leaks no ' + k + ' (' + a1[k] + ' -> ' + a2[k] + ')');
    assert.ok(a2.elements <= a1.elements, 'A -> B -> A grows no elements (' + a1.elements + ' -> ' + a2.elements + ')');
    assert.deepEqual(a2.state.open.slice().sort(), aOpen.slice().sort(), 'A\'s open state, as A left it, is A\'s again');
    assert.deepEqual(a3.state.open.slice().sort(), aOpen.slice().sort(), 'and stays A\'s after another visit to B');
    // These layout-only cycles need a rendered frame, without repeating the
    // desktop explorer/leak stabilization waits exercised by the cycles above.
    const swapLayout = (id, transition = null) => swap(id, true, transition, true);
    // Narrow boot, then a return to a wide column while the fragment is held.
    await swapLayout('livepeer', { width: 1000, mode: 'narrow' });
    await swapLayout('livesession');
    await swapLayout('livepeer', { width: 2560, mode: 'col' });
    // A tabs source uses the narrow gallery even on a wide viewport. Boot's
    // existing auto-layout policy reconciles it to a column on the next session.
    await f.evaluate(() => {
      document.getElementById('grid').setAttribute('data-layout', 'tabs');
      window.WsCards.relayout();
    });
    await wait(500);
    assert.equal((await slot()).mode, 'narrow');
    await swapLayout('livesession', { width: 2560, mode: 'col' });
    await swapLayout('livepeer'); // Pinned -> pinned, wide column, no mode/viewport change.
    assert.equal(await cardStore('livesession'), aStored, 'viewport/mode transitions preserve exact A storage');
    assert.equal(await cardStore('livepeer'), bStored, 'viewport/mode transitions preserve exact B storage');
    // Close B's pin as a user action, then exercise a pinned -> empty wide
    // swap without changing the viewport. An empty gallery still owns its column.
    await f.evaluate(() => window.WsCards.list('panel')[0].close());
    await wait(500);
    assert.deepEqual(await panelCards(), []);
    const bEmptyStored = await cardStore('livepeer');
    await swapLayout('livesession');
    await swapLayout('livepeer');
    assert.deepEqual(await panelCards(), [], 'empty B remains empty after wide pinned -> empty swap');
    assert.equal((await slot()).mode, 'col', 'empty gallery keeps its wide column');
    assert.equal(await cardStore('livesession'), aStored, 'wide pinned -> empty swap preserves A byte for byte');
    assert.equal(await cardStore('livepeer'), bEmptyStored, 'wide empty B preserves its own exact record');
    // A session of another kind (409) loads in the same frame instead.
    await swap('boardsession', false);
    const g = await frame();
    for (let i = 0; i < 200; i++) { try { if (await g.evaluate(() => location.pathname === '/s/boardsession' && document.readyState === 'complete')) break; } catch (e) { /* loading */ } await wait(25); }
    assert.equal(await g.evaluate(() => location.pathname + '|' + String(window.__identity)), '/s/boardsession|undefined', 'the fallback loaded the page in the same frame');
    assert.equal(await tab.evaluate(() => document.querySelectorAll('iframe').length), 1);
    assert.deepEqual(errors, []);

    for (const viewport of [{ width: 390, height: 844 }, { width: 1440, height: 900 }]) await viewportSwaps(browser, viewport);

    // The real shell: a session switch swaps in its one frame.
    const shell = await context.newPage();
    await shell.addInitScript(() => {
      if (window !== window.top) return;
      window.__swapReady = false;
      window.addEventListener('message', e => {
        if (e.data?.wsShell === 'ready' && e.data.swap === 1) window.__swapReady = true;
      });
    });
    shell.on('pageerror', e => errors.push(e.message));
    await shell.goto(base + '/s/livesession');
    const active = () => shell.evaluate(() => { const f = document.querySelector('#frames > iframe.on'); try { return f && f.contentWindow.location.pathname + '|' + f.contentDocument.readyState + '|' + (typeof f.contentWindow.wsCanSwapSession); } catch (e) { return ''; } });
    for (let i = 0; i < 400 && await active() !== '/s/livesession|complete|function'; i++) await wait(25);
    await shell.waitForFunction(() => {
      const on = window.WsShellState?.().on;
      return window.__swapReady && on?.ready && on.shownSent && on.el.contentWindow.wsCanSwapSession?.();
    });
    await wait(1500);
    await shell.evaluate(() => {
      window.__maxFrames = 0;
      const count = () => { window.__maxFrames = Math.max(window.__maxFrames, document.querySelectorAll('iframe.sframe').length); };
      count();
      new MutationObserver(count).observe(document.getElementById('frames'), { childList: true, subtree: true, attributes: true });
      document.querySelector('#frames > iframe.on').contentWindow.__identity = 'shell-original';
    });
    const go = id => shell.evaluate(id => { const a = document.createElement('a'); a.href = '/s/' + id; document.body.append(a); a.click(); a.remove(); }, id);
    let seen = false;
    for (const id of ['livepeer', 'livesession', 'livepeer', 'boardsession', 'livesession']) {
      await go(id);
      for (let i = 0; i < 400 && !(await active()).startsWith('/s/' + id + '|complete'); i++) await wait(25);
      assert.ok((await active()).startsWith('/s/' + id + '|complete'), 'the shell shows ' + id);
      await wait(800);
      assert.equal(await shell.evaluate(() => location.pathname), '/s/' + id);
      assert.equal(await shell.evaluate(() => document.documentElement.getAttribute('data-rid')), id, 'the rail marks ' + id);
      if (id === 'boardsession') { seen = true; continue; }
      assert.equal(await shell.evaluate(() => document.querySelector('#frames > iframe.on').contentWindow.__identity), seen ? undefined : 'shell-original', id + (seen ? ' loaded after the fallback' : ' swapped in place, no reload'));
    }
    assert.equal(await shell.evaluate(() => window.__maxFrames), 1, 'never two session frames');
    assert.deepEqual(errors, []);

    // Late answers. The lazy agents region's first read fails: the page reads
    // it again by itself. An older history page asked for A lands after the
    // swap to B: B starts its history over (its own page goes out while A's
    // is still held) and A's page never joins B's conversation.
    const late = await context.newPage();
    late.on('pageerror', e => errors.push(e.message));
    // No stream: its first frame's full tree would fill the region with no read.
    await late.addInitScript(() => { if (window !== window.top) window.WebSocket = undefined; });
    let treeReads = 0, heldA = null;
    const hist = [];
    await late.route('**/__host', route => route.fulfill({ contentType: 'text/html', body: '<!doctype html><title>host</title><body></body>' }));
    await late.route(/\/fragment\?.*regions=tree/, route => { if (++treeReads === 1) route.fulfill({ status: 503, body: 'down' }); else route.continue(); });
    await late.route(/\/history\?/, route => {
      const u = new URL(route.request().url());
      hist.push(u.pathname + u.search);
      if (!heldA && u.pathname === '/s/livesession/history') { heldA = route; return; }
      route.continue();
    });
    await late.goto(base + '/__host');
    await late.evaluate(() => {
      window.msgs = [];
      window.addEventListener('message', e => { if (e.data && e.data.wsShell) window.msgs.push(e.data); });
      const f = document.createElement('iframe');
      f.id = 'f'; f.style.cssText = 'position:absolute;inset:0;width:100%;height:100%;border:0';
      f.src = '/s/livesession?frame=1';
      document.body.append(f);
    });
    const lateFrame = async () => (await (await late.locator('#f').elementHandle()).contentFrame());
    for (let i = 0; i < 200; i++) { try { if (await (await lateFrame()).evaluate(() => document.readyState === 'complete')) break; } catch (e) { /* loading */ } await wait(25); }
    const lf = await lateFrame();
    await lf.waitForSelector('#bcol');
    await late.evaluate(() => document.getElementById('f').contentWindow.postMessage({ wsShell: 'shown', shown: true }, location.origin));
    let filled = false;
    for (let i = 0; i < 400 && !filled; i++) { filled = await lf.evaluate(() => !!document.querySelector('#r-tree') && !document.querySelector('#r-tree [data-lazy-tree]')); if (!filled) await wait(25); }
    assert.ok(treeReads >= 2 && filled, 'a failed agents read is tried again and fills the region (' + treeReads + ' reads)');
    const toTop = () => lf.evaluate(() => { const c = document.getElementById('convo'); c.scrollTop = 0; c.dispatchEvent(new Event('scroll')); });
    await toTop();
    for (let i = 0; i < 200 && !heldA; i++) await wait(25);
    assert.ok(heldA, 'A asks for an older page');
    const n = await late.evaluate(() => window.msgs.length), before = hist.length;
    await late.evaluate(() => document.getElementById('f').contentWindow.postMessage({ wsShell: 'swap', rid: 'livepeer', path: '/s/livepeer', hash: '', anchor: '' }, location.origin));
    let swapped = null;
    for (let i = 0; i < 400 && !swapped; i++) { swapped = await late.evaluate(n => window.msgs.slice(n).find(x => x.wsShell === 'swapped'), n); if (!swapped) await wait(25); }
    assert.deepEqual(swapped && { ok: swapped.ok, rid: swapped.rid }, { ok: true, rid: 'livepeer' });
    await wait(600);
    await toTop();
    for (let i = 0; i < 200 && !hist.slice(before).some(u => u.startsWith('/s/livepeer/history')); i++) await wait(25);
    assert.ok(hist.slice(before).some(u => u.startsWith('/s/livepeer/history?n=50')), 'B asks for its own older page while A\'s is in flight: ' + JSON.stringify(hist));
    await heldA.fulfill({ contentType: 'application/json', body: JSON.stringify({ html: '<div class="centry" data-entry="late-from-a" data-at="1">late page of A</div>', before: 'late-cursor', end: false }) });
    await wait(600);
    assert.equal(await lf.evaluate(() => !!document.querySelector('[data-entry="late-from-a"]')), false, 'A\'s late page never joins B\'s conversation');
    await toTop();
    await wait(400);
    assert.ok(!hist.some(u => u.includes('late-cursor')), 'nor does its cursor page B\'s history');
    assert.deepEqual(errors, []);
    console.log('PASS A -> B -> A swaps in place leak nothing; the shell keeps one session frame; late answers land nowhere');
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exitCode = 1; });

// A separate real-page matrix keeps the large-board load out of the leak counts.
async function viewportSwaps(browser, viewport) {
  const ctx = await browser.newContext({ viewport });
  await ctx.addInitScript(() => { window.WebSocket = undefined; });
  const page = await ctx.newPage(), errors = [];
  page.on('pageerror', e => errors.push(e.message));
  await page.route('**/__viewport', r => r.fulfill({ contentType: 'text/html', body: '<body></body>' }));
  try {
    for (const count of [1, 280, 1000]) {
      await page.goto(base + '/__viewport');
      const a = 'viewporta' + count, b = 'viewportb' + count;
      await page.evaluate(a => {
        const frame = document.createElement('iframe'); frame.id = 'viewport';
        frame.style.cssText = 'display:none;width:100vw;height:100vh;border:0';
        frame.src = '/s/' + a + '?frame=1'; document.body.append(frame);
      }, a);
      const f = await (await page.locator('#viewport').elementHandle()).contentFrame();
      await f.waitForFunction(() => !!window.WsBoardViewport && document.readyState === 'complete');
      assert.equal(await f.evaluate(() => window.WsBoardViewport.phase()), 'SUSPENDED', 'hidden cold boot');
      const shown = async show => {
        await page.evaluate(show => {
          const frame = document.getElementById('viewport'); frame.style.display = show ? 'block' : 'none';
          frame.contentWindow.postMessage({ wsShell: 'shown', shown: show }, location.origin);
        }, show);
        if (show) await f.evaluate(() => document.querySelector('#tabbar [data-tab="board"]').click());
      };
      await shown(true);
      await f.waitForFunction(() => window.WsBoardAnchor.free() && window.WsBoardViewport.phase() === 'READY');
      if (process.env.WS_VIEWPORT_DIAGNOSTIC) await f.evaluate(require('./board-viewport-swap-probe.cjs'));
      const target = Math.min(count - 1, Math.floor(count / 2));
      const saveReading = async index => {
        await f.evaluate(index => {
          const anchor = window.WsBoardAnchor, col = document.getElementById('bcol'), node = anchor.cards()[index];
          anchor.select(node, { smooth: false, pin: false });
          window.WsBoardScroll.jump(col.scrollTop + 180, { knownTop: col.scrollTop, max: col.scrollHeight - col.clientHeight, pin: false });
          window.wsSaveSessionView();
        }, index);
        return f.evaluate(() => {
          const a = window.WsBoardAnchor, col = document.getElementById('bcol'), n = a.owner(document.querySelector('[data-current]'));
          const host = window.parent.WsShell || window.WsShell;
          return { cardH: n.getBoundingClientRect().height, key: a.key(), offset: n.getBoundingClientRect().top - col.getBoundingClientRect().top - col.clientTop,
            origin: window.WsBoardViewport.geometry()?.boardOriginY, raw: host?.memo('ws.board-offset', 32, 0).get(location.pathname) };
        });
      };
      const origins = await f.evaluate(() => {
        const col = document.getElementById('bcol'), board = document.getElementById('r-board');
        return [col.getBoundingClientRect().top + col.clientTop, board.getBoundingClientRect().top - col.getBoundingClientRect().top - col.clientTop + col.scrollTop];
      });
      assert.ok(origins.every(n => n > 0), 'real nonzero scrollport and board origins ' + origins);
      const shell = () => f.evaluate(() => ['bcol', 'bgal'].map(id => {
        const r = document.getElementById(id).getBoundingClientRect(); return [r.x, r.y, r.width, r.height];
      }));
      const savedA = await saveReading(target);
      const held = [];
      await page.route(/\/fragment\?.*&kind=/, route => { held.push(route); });
      const request = async id => {
        const n = held.length, before = await shell();
        await page.evaluate(id => document.getElementById('viewport').contentWindow.postMessage({ wsShell: 'swap', rid: id, path: '/s/' + id, anchor: '', hash: '' }, location.origin), id);
        await page.waitForFunction(() => {
          const w = document.getElementById('viewport').contentWindow;
          return w.WsBoardViewport.phase() === 'RESET';
        });
        while (held.length === n) await wait(10);
        held[n].shellBefore = before; return held[n];
      };
      const mounted = async id => {
        await f.waitForFunction(id => document.documentElement.getAttribute('data-rid') === id &&
          ['READY', 'SUSPENDED'].includes(window.WsBoardViewport.phase()), id);
        if (await page.locator('#viewport').evaluate(n => n.style.display !== 'none')) {
          await f.evaluate(() => document.querySelector('#tabbar [data-tab="board"]').click());
          await f.waitForFunction(() => window.WsBoardViewport.phase() === 'READY');
          await f.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
        } else assert.equal(await f.evaluate(() => window.WsBoardViewport.phase()), 'SUSPENDED', 'hidden warm boot');
      };
      const gap = async route => {
        const before = route.shellBefore, after = await shell(), state = await f.evaluate(() => [document.documentElement.dataset.rid, document.querySelector(".dgrid")?.dataset.tab, window.WsBoardViewport.phase()]);
        after.forEach((r, i) => r.forEach((n, j) => assert.ok(Math.abs(n - before[i][j]) <= 0.5, JSON.stringify({ count, viewport, i, j, before, after, state }))));
        const sample = await f.evaluate(async () => {
          const board = document.getElementById('r-board'), col = document.getElementById('bcol'), toolbar = window.WsCards.toolbar();
          const stale = [...board.childNodes].filter(n => n !== toolbar).length;
          const times = [];
          for (let i = 0; i < 3; i++) {
            const start = performance.now();
            await new Promise(window.parent.requestAnimationFrame.bind(window.parent)); times.push(performance.now() - start);
            if ([...board.childNodes].some(n => n !== toolbar)) throw Error('stale session node painted');
          }
          return { stale, free: col.hasAttribute('data-board-free'), runway: board.style.minHeight, top: col.scrollTop,
            toolbar: toolbar.isConnected, held: document.getElementById('bgal').hasAttribute('data-session-hold'), times };
        });
        assert.deepEqual([sample.stale, sample.free, sample.runway, sample.top, sample.toolbar, sample.held], [0, false, '', 0, true, true]);
        console.log('VIEWPORT GAP ' + count + ' ' + JSON.stringify(sample.times));
        await route.continue();
      };
      let r = await request(b); await gap(r); await mounted(b);
      const savedB = await saveReading(Math.min(count - 1, target + 1));
      r = await request(a); await gap(r); await mounted(a);
      const restored = async saved => {
        await f.waitForFunction(saved => window.WsBoardAnchor.key() === saved.key, saved);
        const current = await f.evaluate(() => {
          const a = window.WsBoardAnchor, col = document.getElementById('bcol'), n = document.querySelector('[data-current]');
          return { cardH: n.getBoundingClientRect().height, writes: window.__viewportWrites, offset: n.getBoundingClientRect().top - col.getBoundingClientRect().top - col.clientTop,
            origin: window.WsBoardViewport.geometry()?.boardOriginY, reading: window.WsBoardScroll.hasReading(), visible: n.getClientRects().length > 0, phase: window.WsBoardViewport.phase(), h: col.clientHeight, free: a.free() };
        });
        assert.ok(Math.abs(current.offset - saved.offset) <= 0.5, JSON.stringify({ saved, current }));
        assert.ok(current.reading && current.visible, 'first mounted pass publishes an eligible reading reference');
      };
      await restored(savedA);
      await shown(false);
      r = await request(b); await gap(r); await mounted(b);
      await shown(true);
      await f.waitForFunction(() => window.WsBoardViewport.phase() === 'READY');
      await restored(savedB);
      // Supersede A while its fragment is held; B is the newest mount.
      const stale = await request(a), latest = await request(b);
      await stale.continue(); await latest.continue(); await mounted(b);
      assert.deepEqual(await f.locator('#r-board section.topic[data-topic]').evaluateAll(ns => ns.map(n => n.getAttribute('data-topic'))),
        Array.from({ length: count }, (_, i) => 'Viewport b ' + i), 'only the newest B topic shells survive supersession');
      await page.unroute(/\/fragment\?.*&kind=/);
      console.log('PASS VIEWPORT A/B/A ' + count + ' ' + viewport.width + 'x' + viewport.height + ' origins=' + origins);
    }
    assert.deepEqual(errors, []);
  } finally { await ctx.close(); }
}
