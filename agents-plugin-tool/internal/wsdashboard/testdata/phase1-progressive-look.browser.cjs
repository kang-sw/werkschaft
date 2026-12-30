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
  let lookFrame, servedBoardHTML, shell;
  const routeErrors = [];
  try {
    const context = await browser.newContext({ viewport: { width: 1600, height: 1000 } });
    await context.addInitScript(() => {
      const Socket = window.WebSocket;
      window.pageSockets = [];
      window.WebSocket = class extends Socket {
        constructor(...args) {
          super(...args);
          window.pageSockets.push(this);
          if (new URL(this.url).pathname === '/rail/events') {
            this.addEventListener('message', event => {
              const { event: kind, data } = JSON.parse(event.data);
              if (kind === 'region' && data.name === 'rail' || kind === 'rail-rows') this.railHash = data.hash;
            });
          }
        }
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
    lookFrame = f;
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
        servedBoardHTML = fragment.regions.board.html;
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
    stage = 'session board burst';
    assert.equal(await f.locator('#r-rail').count(), 0, 'session frames leave the rail to their shell');
    assert.equal(typeof servedBoardHTML, 'string', 'burst starts from the canonical served fragment');
    // Eight board updates in one task through the real session stream. The
    // shell-owned rail is exercised separately below, in its actual document.
    const boardDelivered = await f.evaluate(boardHTML => {
      const socket = window.pageSockets.filter(socket => socket.url.includes('/events') && socket.readyState === 1).pop();
      const board = document.getElementById('r-board');
      if (!board) throw Error('session frame has no board region');
      // Server placeholders are canonical input; mounted iframes and other
      // client marks must never become the next incoming board snapshot.
      for (let i = 0; i < 8; i++) {
        const b = document.createElement('template'); b.innerHTML = boardHTML;
        b.content.querySelector('section.topic').setAttribute('data-th', 'look-' + i);
        b.content.querySelector('#look-anchor').textContent = 'board burst ' + i;
        window.lookBurst = { count: i + 1, hash: 'look-board-' + i, bytes: b.innerHTML.length };
        socket.onmessage({ data: JSON.stringify({ event: 'region', data: { name: 'board', hash: 'look-board-' + i, html: b.innerHTML } }) });
      }
      return 8;
    }, servedBoardHTML);
    assert.equal(boardDelivered, 8);
    await f.waitForFunction(() => document.querySelector('#look-anchor')?.textContent === 'board burst 7' &&
      document.querySelector('#look-diagram[data-loading] > .spin'));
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
    stage = 'shell rail burst';
    shell = await context.newPage();
    shell.on('pageerror', error => errors.push(error.message));
    await shell.goto(base + '/s/livepeer');
    // The opening stream sends a full rail even when SSR has the same hash.
    // Wait for that delivery and its applied rows before injecting the burst.
    const railSocket = await shell.waitForFunction(() => {
      const rail = document.getElementById('r-rail');
      const frame = document.querySelector('iframe.sframe.on');
      if (!frame || frame.inert || !rail?.querySelector('.rs[data-rid="livepeer"]')) return false;
      return window.pageSockets.find(socket => socket.readyState === WebSocket.OPEN &&
        socket.railHash && socket.railHash === rail.dataset.h);
    });
    const railDelivered = await railSocket.evaluate(socket => {
      const rail = document.getElementById('r-rail');
      const railHTML = rail.innerHTML;
      for (let i = 0; i < 8; i++) {
        const r = document.createElement('template'); r.innerHTML = railHTML;
        const row = r.content.querySelector('.rs[data-rid="livepeer"]');
        if (!row) throw Error('shell fixture has no rail row');
        const marker = document.createElement('span'); marker.id = 'look-rail'; marker.textContent = 'rail burst ' + i;
        row.append(marker);
        socket.onmessage({ data: JSON.stringify({ event: 'region', data: { name: 'rail', hash: 'look-rail-' + i, html: r.innerHTML } }) });
      }
      return 8;
    });
    assert.equal(railDelivered, 8);
    await shell.waitForFunction(() => document.querySelector('#r-rail')?.dataset.h === 'look-rail-7' &&
      document.querySelector('#r-rail .rs[data-rid="livepeer"] #look-rail')?.textContent === 'rail burst 7');
    assert.equal(boardDelivered + railDelivered, 16);
    assert.equal(await f.locator('#look-anchor').textContent(), 'board burst 7');
    assert.equal(await shell.locator('#r-rail #look-rail').textContent(), 'rail burst 7');
    assert.deepEqual(routeErrors, []);
    assert.deepEqual(errors, []);
    console.log('PASS Phase1 LOOK: swapped frame keeps final board after 8 messages; actual shell keeps final rail after 8 messages; real Mermaid spinner -> SVG with reserved box, visible marker and board scroll stable across ' + samples.length + ' frames');
  } catch (error) {
    console.error('Phase1 LOOK failed during ' + stage + (routeErrors.length ? '\nfragment route errors:\n' + routeErrors.join('\n') : ''));
    if (shell) {
      console.error('LOOK rail state', await shell.evaluate(() => ({
        hash: document.getElementById('r-rail')?.dataset.h,
        marker: document.getElementById('look-rail')?.textContent,
        sockets: window.pageSockets.filter(socket => new URL(socket.url).pathname === '/rail/events')
          .map(socket => ({ state: socket.readyState, wireHash: socket.railHash })),
      })).catch(String));
    }
    if (lookFrame) {
      const state = await lookFrame.evaluate(() => {
        const board = document.getElementById('r-board'), pre = document.getElementById('look-diagram');
        return { rid: document.documentElement.getAttribute('data-rid'), hidden: document.hidden,
          boardHash: board?.getAttribute('data-h'), markerCount: document.querySelectorAll('#look-anchor').length,
          marker: document.getElementById('look-anchor')?.textContent?.slice(0, 120),
          diagram: pre && { loading: pre.hasAttribute('data-loading'), spinner: !!pre.querySelector('.spin'),
            processed: pre.getAttribute('data-processed'), reserved: pre.style.minHeight, source: pre.getAttribute('data-wb-src')?.slice(0, 120) },
          boardState: window.WsBoardState?.(), burst: window.lookBurst,
          topics: [...(board?.querySelectorAll('section.topic') || [])].slice(0, 3).map(topic => ({
            hash: topic.getAttribute('data-th'), virtual: topic.hasAttribute('data-wb-virtual') })) };
      }).catch(diagnosticError => ({ diagnosticError: String(diagnosticError) }));
      console.error('LOOK state ' + JSON.stringify({ servedBoardBytes: servedBoardHTML?.length, ...state }));
    }
    throw error;
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
