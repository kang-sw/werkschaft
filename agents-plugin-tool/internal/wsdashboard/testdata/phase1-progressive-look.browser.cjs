// A real swap and stream burst, with only the Mermaid script response held.
// Production scheduling, visibility observation and the Mermaid renderer run
// unchanged. The fixture serves a known-height diagram, so its placeholder
// and final SVG must leave the visible board marker and scroll position still.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base] = process.argv.slice(2);

(async () => {
  const browser = await chromium.launch({ headless: true });
  let stage = 'initial frame';
  const routeErrors = [];
  try {
    const context = await browser.newContext({ viewport: { width: 1600, height: 1000 } });
    await context.addInitScript(() => {
      const Socket = window.WebSocket;
      window.pageSockets = [];
      window.WebSocket = class extends Socket {
        constructor(...args) { super(...args); window.pageSockets.push(this); }
      };
    });
    const tab = await context.newPage(), errors = [];
    tab.on('pageerror', error => errors.push(error.message));
    await tab.route('**/__host', route => route.fulfill({ contentType: 'text/html', body: '<!doctype html><body></body>' }));
    await tab.goto(base + '/__host');
    await tab.evaluate(() => {
      window.messages = [];
      window.addEventListener('message', event => { if (event.data?.wsShell) window.messages.push(event.data); });
      const frame = document.createElement('iframe');
      frame.id = 'f'; frame.style.cssText = 'position:absolute;inset:0;width:100%;height:100%;border:0';
      frame.src = '/s/livesession?frame=1'; document.body.append(frame);
    });
    const f = await (await tab.locator('#f').elementHandle()).contentFrame();
    await f.waitForFunction(() => document.readyState === 'complete' && window.wsCanSwapSession);
    await tab.evaluate(() => document.getElementById('f').contentWindow.postMessage({ wsShell: 'shown', shown: true }, location.origin));
    const rendererURL = await f.evaluate(() => new URL(window.wbMermaidFile, document.baseURI).href);
    let rendererRoute;
    // Observe rejection immediately: closing the browser after another failure
    // must not replace that failure with an unhandled TargetClosed rejection.
    const rendererRequested = tab.waitForRequest(rendererURL).then(request => ({ request }), error => ({ error }));
    await tab.route(rendererURL, route => { rendererRoute = route; });
    await tab.route(/\/s\/livepeer\/fragment\?/, async route => {
      const query = new URL(route.request().url()).searchParams;
      // Lazy agents reads use this same endpoint but return only regions.tree.
      if (query.has('regions') || !query.has('kind')) return route.continue();
      try {
        const response = await route.fetch(), fragment = await response.json();
        assert.equal(response.status(), 200, 'full swap fragment succeeds');
        assert.equal(fragment.v, 1);
        assert.equal(fragment.boot?.rid, 'livepeer');
        assert.equal(typeof fragment.regions?.board?.html, 'string', 'full swap fragment contains board HTML');
        fragment.regions.board.html = await f.evaluate(html => {
          const template = document.createElement('template'); template.innerHTML = html;
          const topic = template.content.querySelector('section.topic');
          if (!topic) throw Error('fixture has no board topic');
          const pre = document.createElement('pre');
          pre.id = 'look-diagram'; pre.className = 'mermaid';
          // A served height, not a measured scheduler stub: keep the eventual
          // small graph within the same real CSS box throughout the observation.
          pre.style.cssText = 'box-sizing:border-box;height:320px;margin:0;overflow:hidden';
          pre.textContent = 'graph TD; A[Phase one]-->B[Rendered content]';
          const marker = document.createElement('div'); marker.id = 'look-anchor';
          marker.style.height = '24px'; marker.textContent = 'board swap content';
          topic.prepend(pre, marker);
          return template.innerHTML;
        }, fragment.regions.board.html);
        await route.fulfill({ response, json: fragment });
      } catch (error) {
        routeErrors.push(String(error.stack || error));
        await route.abort().catch(() => {});
      }
    });
    stage = 'swap fragment and placeholder';
    await tab.evaluate(() => document.getElementById('f').contentWindow.postMessage({ wsShell: 'swap', rid: 'livepeer', path: '/s/livepeer', hash: '', anchor: '' }, location.origin));
    await tab.waitForFunction(() => window.messages.some(message => message.wsShell === 'swapped' && message.rid === 'livepeer' && message.ok));
    await f.waitForFunction(() => document.querySelector('#look-diagram[data-loading] > .spin') &&
      window.pageSockets.some(socket => socket.url.includes('/events') && socket.readyState === 1));
    assert.equal(await f.locator('#look-anchor').textContent(), 'board swap content');
    stage = 'board and rail burst';
    // Deliver eight updates per region in one task through the real stream
    // handlers. Every baseline advances; the final board and rail must land.
    const delivered = await f.evaluate(() => {
      const socket = window.pageSockets.filter(socket => socket.url.includes('/events') && socket.readyState === 1).pop();
      const board = document.querySelector('[data-region="board"]'), rail = document.querySelector('[data-region="rail"]');
      const boardHTML = board.innerHTML, railHTML = rail.innerHTML;
      for (let i = 0; i < 8; i++) {
        const b = document.createElement('template'); b.innerHTML = boardHTML;
        b.content.querySelector('section.topic').setAttribute('data-th', 'look-' + i);
        b.content.querySelector('#look-anchor').textContent = 'board burst ' + i;
        const r = document.createElement('template'); r.innerHTML = railHTML;
        const row = r.content.querySelector('.rs');
        if (!row) throw Error('fixture has no rail row');
        const marker = document.createElement('span'); marker.id = 'look-rail'; marker.textContent = 'rail burst ' + i;
        row.append(marker);
        for (const [name, html] of [['board', b.innerHTML], ['rail', r.innerHTML]])
          socket.onmessage({ data: JSON.stringify({ event: 'region', data: { name, hash: 'look-' + name + '-' + i, html } }) });
      }
      return 16;
    });
    assert.equal(delivered, 16);
    await f.waitForFunction(() => document.querySelector('#look-anchor')?.textContent === 'board burst 7' &&
      document.querySelector('#look-rail')?.textContent === 'rail burst 7' && document.querySelector('#look-diagram[data-loading] > .spin'));
    // Start after the burst has mounted the final nodes. Sample actual frame
    // geometry while loading and across the real renderer's asynchronous fill.
    await f.evaluate(() => {
      window.lookSamples = []; window.lookSampling = true;
      function sample() {
        const pre = document.getElementById('look-diagram'), anchor = document.getElementById('look-anchor');
        const rect = anchor.getBoundingClientRect(), board = document.getElementById('bcol');
        window.lookSamples.push({ top: rect.top, height: pre.getBoundingClientRect().height,
          reserved: parseFloat(pre.style.minHeight), scroll: board.scrollTop,
          loading: pre.hasAttribute('data-loading'), spinner: !!pre.querySelector('.spin'), svg: !!pre.querySelector('svg') });
        if (window.lookSampling) requestAnimationFrame(sample);
      }
      requestAnimationFrame(sample);
    });
    await f.waitForFunction(() => window.lookSamples.length >= 3);
    stage = 'held renderer and loading geometry';
    const renderer = await rendererRequested;
    if (renderer.error) throw renderer.error;
    assert.ok(rendererRoute, 'the actual renderer request is held');
    const loading = await f.evaluate(() => window.lookSamples[0]);
    assert.ok(loading.loading && loading.spinner && !loading.svg, 'real spinner is visible while the renderer response is held');
    assert.equal(await f.locator('#look-diagram > .spin').isVisible(), true);
    assert.ok(loading.reserved >= 320 && loading.top >= 0 && loading.top < 1000, 'served diagram height is reserved beside a visible board marker');
    stage = 'real renderer fill';
    await rendererRoute.continue();
    await f.waitForFunction(() => document.querySelector('#look-diagram[data-processed="true"] svg') &&
      !document.querySelector('#look-diagram').hasAttribute('data-loading') && window.lookSamples.filter(sample => sample.svg).length >= 3);
    const samples = await f.evaluate(() => { window.lookSampling = false; return window.lookSamples; });
    assert.ok(samples.at(-1).svg && !samples.at(-1).spinner && !samples.at(-1).loading, 'spinner becomes real rendered content');
    assert.match(await f.locator('#look-diagram svg').textContent(), /Rendered content/);
    for (const sample of samples) {
      assert.ok(Math.abs(sample.top - loading.top) <= 1, 'visible board marker does not shift during deferred fill');
      assert.ok(Math.abs(sample.scroll - loading.scroll) <= 1, 'board scroll position does not jump during deferred fill');
      assert.ok(Math.abs(sample.height - loading.height) <= 1, 'reserved diagram box stays stable');
    }
    assert.equal(await f.locator('#look-anchor').textContent(), 'board burst 7');
    assert.equal(await f.locator('#look-rail').textContent(), 'rail burst 7');
    assert.deepEqual(routeErrors, []);
    assert.deepEqual(errors, []);
    console.log('PASS Phase1 LOOK: swap + 16 region messages retain final board/rail content; real Mermaid spinner -> SVG with reserved box, visible marker and board scroll stable across ' + samples.length + ' frames');
  } catch (error) {
    console.error('Phase1 LOOK failed during ' + stage + (routeErrors.length ? '\nfragment route errors:\n' + routeErrors.join('\n') : ''));
    throw error;
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
