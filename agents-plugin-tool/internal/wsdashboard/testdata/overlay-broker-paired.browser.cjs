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
  for (const kind of ['shell']) {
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
   await tab.route(/\/api\/locks(\?.*)?$/, route => route.fulfill({json: {hosts: [], active: [], recent: []}}));
   await tab.route('**/api/alerts/history**', route => route.fulfill({json: {rev: 0, entries: [], total_unread: 0, alarm_unread: 0, armed: []}}));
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
    if (!(await session.locator('#bcol').isVisible())) await session.locator('[data-cv-right="board"], #tabbar [data-tab="board"]').first().click();
    await session.evaluate(() => { window.brokerLive = {}; window.brokerSavedLive = window.brokerLive; });
    const panel = session.locator('div.entry-panel[data-key]').filter({ has: session.locator('.d-max') }).first();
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
      await tab.waitForFunction(() => {
        const frame = document.querySelector('.wsv-fullscreen-frame:not([data-wsv-staged])');
        return frame && frame.srcdoc.includes('AppendedVersion') && !document.querySelector('[data-wsv-staged]');
      });
      const rebound = await content(tab.locator('.wsv-fullscreen-frame:not([data-wsv-staged])'));
      await rebound.getByText('AppendedVersion', {exact: true}).waitFor();
      await tab.locator('.wsv-fullscreen-close').click();
      await tab.locator('.wsv-fullscreen').waitFor({state: 'detached'});
      console.log('PASS Shell live append source-replaced retains top fullscreen');
    }

   // Focusing the outer iframe preserves its nested iframe focus. Choose a
   // session control so this key exercises the panel controller's Escape path.
   await session.locator('#p1 .d-min').focus();
   await tab.keyboard.press('Escape');
   await tab.waitForFunction(() => !document.querySelector('[data-ws-overlay-expanded]'));
   await session.waitForFunction(() => !document.querySelector('#p1').hasAttribute('data-max'));
   assert.equal((await tab.locator('#frames').getAttribute('style')) || '', shellStyles || '');
   assert.deepEqual(errors, [], kind + ' console/page errors');
   assert.deepEqual(requests, [], kind + ' failed requests');
   await tab.close();
  }
 } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
