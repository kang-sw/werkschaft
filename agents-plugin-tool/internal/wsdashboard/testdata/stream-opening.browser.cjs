const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base] = process.argv.slice(2);
(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1600, height: 1000 } });
    await context.addInitScript(() => {
      window.wsStreamAttribution = true;
      window.openings = [];
      const Socket = window.WebSocket;
      window.WebSocket = class extends Socket {
        constructor(...args) {
          super(...args);
          const opening = { url: String(args[0]), events: [] };
          window.openings.push(opening);
          this.addEventListener('message', e => {
            const m = JSON.parse(e.data);
            opening.events.push({ event: m.event, bytes: new TextEncoder().encode(e.data).length,
              name: m.data?.name, hash: m.data?.hash, regions: m.data?.regions });
          });
        }
      };
    });
    const tab = await context.newPage();
    const errors = [];
    tab.on('pageerror', e => errors.push(e.message));
    await tab.route('**/__host', route => route.fulfill({ contentType: 'text/html', body: '<!doctype html><body></body>' }));
    await tab.goto(base + '/__host');
    await tab.evaluate(() => {
      window.swaps = [];
      addEventListener('message', e => { if (e.data?.wsShell === 'swapped') window.swaps.push(e.data); });
      const f = document.createElement('iframe'); f.id = 'f'; f.src = '/s/livesession?frame=1';
      f.style.cssText = 'width:1500px;height:900px'; document.body.append(f);
    });
    const f = await (await tab.locator('#f').elementHandle()).contentFrame();
    await f.waitForFunction(() => typeof window.wsCanSwapSession === 'function');
    await tab.evaluate(() => document.getElementById('f').contentWindow.postMessage({ wsShell: 'shown', shown: true }, location.origin));
    await f.waitForFunction(() => window.openings.some(o => o.events.some(e => e.event === 'region')));
    await f.evaluate(() => { window.originalDocument = document; window.WsJank.clear(); });
    await tab.evaluate(() => document.getElementById('f').contentWindow.postMessage({ wsShell: 'swap', rid: 'livepeer', path: '/s/livepeer', hash: '', anchor: '' }, location.origin));
    await tab.waitForFunction(() => window.swaps.some(s => s.ok && s.rid === 'livepeer'));
    await f.waitForFunction(() => window.openings.some(o => o.url.includes('/s/livepeer/events') && o.events.some(e => e.name === 'panels' || e.event === 'panel-rows' || e.event === 'resumed')));
    const result = await f.evaluate(() => ({ same: document === window.originalDocument,
      opening: window.openings.find(o => o.url.includes('/s/livepeer/events')),
      crumbs: window.WsJank.getCrumbs().filter(c => c.op.startsWith('opening-')) }));
    assert.equal(result.same, true, 'CSR preserves document');
    assert.ok(result.crumbs.some(c => c.op === 'opening-first-wire'));
    assert.ok(result.crumbs.some(c => c.region === 'panels'));
    const u = new URL(result.opening.url);
    assert.equal(u.searchParams.get('rowresume'), 'entries,panels');
    assert.ok(result.opening.events.some(e => e.event === 'resumed' && e.regions.includes('entries') && e.regions.includes('panels')));
    assert.equal(result.opening.events.some(e => e.name === 'entries' || e.name === 'panels'), false, 'complete fragment regions are not resent');
    assert.ok(result.opening.events.some(e => e.name === 'tree'), 'lazy fragment tree still receives canonical full input');
    console.log(JSON.stringify({ held: u.searchParams.get('h'), rowresume: u.searchParams.get('rowresume'), ...result }));
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
