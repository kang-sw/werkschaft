const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, updates] = process.argv.slice(2);
const pixel = 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII=';
const viewport = { width: 1680, height: 960 };
async function content(locator) { return (await locator.elementHandle()).contentFrame(); }
async function whole(locator) {
  assert.deepEqual(await locator.boundingBox(), { x: 0, y: 0, ...viewport });
}
(async () => {
 const browser = await chromium.launch({ headless: true });
 try {
  for (const kind of ['studio', 'messenger', 'shell']) {
   const tab = await browser.newPage({ viewport, reducedMotion: 'reduce' });
   tab.setDefaultTimeout(20000);
   const errors = [], requests = [];
   tab.on('response', r => { if (r.status() >= 400) console.error('HTTP', kind, r.status(), r.url()); });
   tab.on('pageerror', e => errors.push(e.message));
   tab.on('console', m => { if (m.type() === 'error') { errors.push(m.text()); console.error('BROWSER', kind, m.text(), m.location()); } });
   tab.on('requestfailed', r => { if (r.failure()?.errorText !== 'net::ERR_ABORTED') requests.push(r.url() + ': ' + r.failure()?.errorText); });
   // No agent host is configured in this fixture; supply the normal empty
   // Studio chat state instead of deliberately hitting its 503 unavailable path.
   await tab.route('**/api/companion/studio/session**', route => route.fulfill({json: {frame_url: '/s/livesession?frame=1&compact=1', events_url: '/api/companion/studio/events'}}));
   await tab.route('**/api/config/snapshot?**', route => route.fulfill({json: {entries: [], scope: new URL(route.request().url()).searchParams.get('scope')}}));
   await tab.route('**/support/choices', route => route.fulfill({json: {choices: []}}));
   await tab.route('**/tracker/stores', route => route.fulfill({json: {stores: []}}));
   await tab.route('**/api/companion/studio/context', route => route.fulfill({json: {}}));
   await tab.route('**/api/companion/studio/events', route => route.fulfill({contentType: 'text/event-stream', body: ': ready\n\n'}));
   await tab.goto(base + (kind === 'studio' ? '/companion/studio?pack=overlay-broker-no-pack' : kind === 'shell' ? '/s/livesession' : '/'));
   await tab.waitForFunction(() => !!window.WsOverlayBroker && !!window.WsWhiteboardViewer);
   let shellStyles;
   if (kind === 'shell') {
     await tab.locator('#rail').waitFor({state: 'visible'});
     const rail = await tab.locator('#rail').boundingBox();
     assert(rail.x >= 0 && rail.x < 40 && rail.width >= 200 && rail.x + rail.width > 120 && rail.y < 200 && rail.y + rail.height > 200, JSON.stringify(rail));
     assert(await tab.evaluate(() => !!document.elementFromPoint(120, 200)?.closest('#rail')), 'wide rail is docked and painted');
     shellStyles = await tab.locator('#frames').getAttribute('style');
   }
   let hostFrame;
   if (kind === 'shell') hostFrame = tab.locator('iframe.sframe.on');
   else {
    // Use the actual host page/bundle. Mount a conversation as the production
    // host controller does; the fixture has no hosted Brain/Studio agent.
    await tab.evaluate(({ kind }) => {
      const frame = document.createElement('iframe');
      frame.id = 'broker-fixture-child';
      frame.className = kind === 'studio' ? 'rsa-chat-frame' : 'ws-cm-frame';
      Object.assign(frame.style, { position: 'fixed', left: '30px', top: '80px', width: '330px', height: '630px', zIndex: '100' });
      frame.src = '/s/livesession?frame=1&compact=1';
      document.body.append(frame); window.WsOverlayBroker.registerFrame(frame);
    }, { kind });
    hostFrame = tab.locator('#broker-fixture-child');
   }
   let session = await content(hostFrame);
   await session.waitForURL(url => url.pathname === '/s/livesession');
   try { await session.waitForFunction(() => !!window.WsOverlayBroker && !!window.WsCards, null, {polling: 100}); }
   catch (e) { console.error('INIT', kind, session.url(), errors, await session.locator('body').innerText()); throw e; }
   await session.evaluate(src => {
     const box = document.createElement('div'); box.className = 'bub'; box.id = 'broker-image';
     const image = document.createElement('img'); image.src = src; image.tabIndex = 0;
     Object.assign(image.style, { width: '60px', height: '60px' }); const link = document.createElement('a'); link.href = location.origin + '/original.png'; link.append(image); box.append(link);
     Object.assign(box.style, { position: 'fixed', left: '8px', top: '50px', zIndex: '100' }); document.body.append(box);
   }, pixel);
   if (kind === 'shell') await session.locator('#broker-image').evaluate(el => { el.style.left = '340px'; });
   await session.locator('#broker-image img').evaluate(async img => { await img.decode(); });
   await session.locator('#broker-image img').click();
   await tab.locator('.wbv:not([hidden])').waitFor(); await whole(tab.locator('.wbv'));
   assert.equal(await session.locator('.wbv:visible').count(), 0);
   assert.equal(await tab.locator('.wbv a').getAttribute('href'), base + '/original.png', 'linked thumbnail keeps original target');
   await tab.keyboard.press('Escape'); await tab.locator('.wbv:visible').waitFor({ state: 'hidden' });
   await session.waitForFunction(() => document.activeElement === document.querySelector('#broker-image a'));
   // Actual opaque ws:view document -> framed conversation -> host viewport.
   if (kind === 'shell' && !(await session.locator('#convo').isVisible())) await session.locator('#conv-sys-group [data-tab-id="main"], #tabbar [data-tab="convo"]').first().click();
   const inlineLocator = session.locator('#r-entries iframe.doc-frame').first();
   const inline = await content(inlineLocator);
   await inline.locator('[data-cam="zoom"]').waitFor();
   await inline.evaluate(() => { window.brokerSentinel = {}; window.brokerSavedSentinel = window.brokerSentinel; });
   await inline.locator('[data-wsv-target="Alice"]').dispatchEvent('click');
   await inline.locator('[data-cam="zoom"]').click();
   const overlay = tab.locator('.wsv-fullscreen');
   await overlay.waitFor(); await whole(overlay);
   assert.equal(await session.locator('.wsv-fullscreen').count(), 0);
   const modalLocator = overlay.locator('iframe'), modal = await content(modalLocator);
   assert.equal(await modalLocator.getAttribute('sandbox'), 'allow-scripts allow-popups allow-popups-to-escape-sandbox');
   assert.equal(await modalLocator.getAttribute('allow'), 'focus-without-user-activation');
   try { await modal.waitForFunction(() => document.documentElement.classList.contains('wsv-focused')); }
   catch (e) {
     console.error('MODAL', kind, errors, requests, await modal.evaluate(() => ({url: location.href, base: document.baseURI, state: document.readyState, wsView: !!window.WsView, classes: document.documentElement.className, html: document.documentElement.outerHTML.slice(0, 3000)})));
     throw e;
   }
   await modal.locator('.wsv-side-sheet').filter({ hasText: 'Full viewport detail.' }).waitFor();
   const world = modal.locator('.wsv-cam-world').first();
   const initial = await world.getAttribute('style');
   await modal.locator('[data-cam="in"]').click();
   await modal.waitForFunction(before => document.querySelector('.wsv-cam-world').getAttribute('style') !== before, initial);
   const rect = await modal.locator('.wsv-canvas-shell:visible').boundingBox();
   assert(rect.width > 1200 && rect.height > 700, JSON.stringify(rect));
   const canvas = modal.locator('.wsv-cam-viewport:visible').first();
   const beforePan = await world.getAttribute('style');
   await canvas.dispatchEvent('wheel', {deltaY: 50, deltaX: 40, bubbles: true, cancelable: true});
   await modal.waitForFunction(before => document.querySelector('.wsv-cam-world').getAttribute('style') !== before, beforePan);
   assert(await inline.evaluate(() => window.brokerSentinel === window.brokerSavedSentinel), 'inline context survives');
   await overlay.locator('.wsv-fullscreen-close').click(); await overlay.waitFor({ state: 'detached' });
   await inline.waitForFunction(() => document.activeElement.matches('[data-cam="zoom"]'));
   console.log('PASS', kind, 'L2->L1->Top image + live sequence, detail, zoom, focus, cleanup');
   if (kind !== 'messenger') {
    // Legacy SVG follows the safe image renderer, including an attempted script.
    await inline.evaluate(() => parent.postMessage({ wbDoc: 'view', kind: 'svg', svg: '<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100"><script>top.__unsafeSVG=true</script><rect width="100" height="100" fill="red"/></svg>' }, '*'));
    await tab.locator('.wbv:not([hidden])').waitFor();
    await whole(tab.locator('.wbv'));
    assert.equal(await tab.evaluate(() => window.__unsafeSVG), undefined);
    await tab.keyboard.press('Escape');
    await tab.locator('.wbv:visible').waitFor({ state: 'hidden' });
    // Use a noncompact live session for board/file/card owners.
    if (kind === 'studio') {
      await hostFrame.evaluate(el => { el.src = '/s/livesession?frame=1'; });
      session = await content(hostFrame);
      await session.waitForURL(url => url.search === '?frame=1');
      await session.waitForFunction(() => !!window.WsCards && !!window.WsOverlayBroker);
    }
    if (!(await session.locator('#bcol').isVisible())) await session.locator('[data-cv-right="board"], #tabbar [data-tab="board"]').first().click();
    await session.evaluate(() => { window.brokerLive = {}; window.brokerSavedLive = window.brokerLive; });
    const panel = session.locator('details.entry-panel[data-key]').filter({ has: session.locator('.d-max') }).first();
    await panel.locator('.d-max').evaluate(b => b.click());
    await hostFrame.waitFor({ state: 'visible' });
    await tab.waitForFunction(() => document.querySelector('[data-ws-overlay-expanded]'));
    await whole(hostFrame);
    if (kind === 'shell') {
      assert(await hostFrame.evaluate(el => document.elementFromPoint(120, 200) === el), 'fullscreen paints above docked rail');
      assert.equal(await tab.locator('#frames').evaluate(el => getComputedStyle(el).zIndex), '70');
    }
    assert(await session.evaluate(() => window.brokerLive === window.brokerSavedLive), 'maximize preserves L1 context');
    if (kind === 'shell') {
      const source = await content(panel.locator('iframe.doc-frame:not(.doc-frame-next)').first());
      await source.locator('[data-cam="zoom"]').click();
      await tab.locator('.wsv-fullscreen').waitFor();
      assert.equal((await fetch(updates)).status, 204);
      await session.waitForFunction(() => document.querySelector('#p1')?.dataset.key === 'entry:e2' ||
        [...document.querySelectorAll('.wb-oq-top .oq-updates')].some(b => !b.hidden));
      await session.locator('.wb-oq-top .oq-updates:visible').evaluateAll(buttons => buttons.forEach(b => b.click()));
      await session.waitForFunction(() => document.querySelector('#p1')?.dataset.key === 'entry:e2' && !document.querySelector('.doc-frame-next'));
      // ac512ac563 double-buffers replacements: take the promoted frame, not the staged or outgoing one.
      const rebound = await content(tab.locator('.wsv-fullscreen-frame:not([data-wsv-staged])[srcdoc*=\'content="entry:e2"\']'));
      await rebound.getByText('AppendedVersion', {exact: true}).waitFor();
      await tab.locator('.wsv-fullscreen-close').click();
      await tab.locator('.wsv-fullscreen').waitFor({state: 'detached'});
      console.log('PASS Shell live append source-replaced retains top fullscreen');
    }
    await tab.route('**/fs/preview?**', route => {
      const diff = new URL(route.request().url()).searchParams.get('path').endsWith('.diff');
      return route.fulfill({json: diff ? {kind: 'diff', diff: [{path: 'live.js', hunks: []}]} : {kind: 'text', text: 'const live = true;', lang: 'js'}});
    });
    // Maximize real preview cards. The first transition replaces the panel
    // owner synchronously and must keep the outer frame expanded throughout.
    for (const type of ['code', 'diff']) {
      await session.evaluate(type => window.WsCards.open('preview', {path: type === 'code' ? 'live.js' : 'live.diff'}), type);
      const card = session.locator('.bcard[data-preview-kind="' + type + '"]');
      await card.waitFor({state: 'attached'});
      await card.locator('.bc-max').evaluate(b => { b.focus(); b.click(); });
      if (type === 'code') assert.equal(await hostFrame.getAttribute('data-ws-overlay-expanded'), '', 'panel to card continuity');
      await tab.waitForFunction(() => document.querySelector('[data-ws-overlay-expanded]'));
      await whole(hostFrame);
      assert(await session.evaluate(() => window.brokerLive === window.brokerSavedLive));
      await tab.locator('[data-ws-overlay-expanded]').focus();
      await tab.keyboard.press('Escape');
      await tab.waitForFunction(() => !document.querySelector('[data-ws-overlay-expanded]'));
      if (kind === 'shell') {
        await tab.waitForFunction(() => !!document.elementFromPoint(120, 200)?.closest('#rail'));
        assert.equal((await tab.locator('#frames').getAttribute('style')) || '', shellStyles || '');
        assert.equal(await tab.locator('#frames').evaluate(el => getComputedStyle(el).zIndex), '0');
        console.log('PASS wide 1680px docked rail: fullscreen hit-test and collapse restoration');
      }
      try { await session.waitForFunction(() => document.activeElement.matches('.bc-max')); } catch(e) {console.error('CARD FOCUS',type,await session.evaluate(()=>({active:document.activeElement.outerHTML.slice(0,400),max:document.querySelector('[data-max]')?.className,buttons:[...document.querySelectorAll('.bc-max')].map(b=>({rect:b.getBoundingClientRect().toJSON(),hidden:b.hidden,html:b.outerHTML.slice(0,200)}))})));throw e;}
    }
    console.log('PASS', kind, 'legacy SVG, panel/code/diff in-place maximize, continuity, collapse');
   }
   // The remaining locality fixture places controls at the narrow layout's left edge.
   await tab.setViewportSize({width: 1440, height: viewport.height});
   const narrowWhole = async locator => assert.deepEqual(await locator.boundingBox(), {x: 0, y: 0, width: 1440, height: viewport.height});
   await require('./overlay-broker-maximize.cjs')({tab,session,hostFrame,whole: narrowWhole,content,kind});
   assert.deepEqual(errors, [], kind + ' console/page errors');
   assert.deepEqual(requests, [], kind + ' failed network requests');
   await tab.close();
  }
 } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
