'use strict';

const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts, waitUntil } = require('../../wstestutil/js/testwait.cjs');
const [base] = process.argv.slice(2);

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1600, height: 1000 } });
    const page = await context.newPage();
    applyDefaultTimeouts(page);
    const errors = [];
    const fragments = [];
    page.on('response', response => {
      const url = new URL(response.url());
      if (url.pathname === '/s/livepeer/fragment' && url.searchParams.has('kind')) fragments.push(response.status());
    });
    page.on('pageerror', error => errors.push(error.message));
    // Measure dispatch through real body settlement even when a fetch is
    // cancelled before the HTTP server sees it.
    await context.addInitScript(() => {
      if (window === top || !location.pathname.startsWith('/s/')) return;
      const trace = window.relayTrace = {
        starts: [], headers: [], blobs: [], aborted: [], active: 0, peak: 0, accepted: null
      };
      // Install before the dashboard bridge. Both listeners target window.
      window.addEventListener('message', event => {
        if (event.source === parent && event.origin === location.origin && event.data?.wsShell === 'swap') {
          trace.delivered = event.data.rid;
        }
      }, true);
      const original = window.fetch;
      window.fetch = function(href, options) {
        const url = new URL(href instanceof Request ? href.url : href, location.href);
        if (!url.pathname.endsWith('/image')) return original.call(this, href, options);
        const path = url.searchParams.get('path');
        trace.starts.push({ route: url.pathname, accepted: !!trace.accepted });
        trace.peak = Math.max(trace.peak, ++trace.active);
        return original.call(this, href, options).then(response => {
          trace.headers.push({ path, status: response.status, type: response.headers.get('Content-Type') });
          const blob = response.blob.bind(response);
          response.blob = async () => {
            try {
              const value = await blob();
              trace.blobs.push(path);
              // Only defer the first retry consumer after its real PNG arrived.
              if (path === 'boardsession-retry.png' && !trace.staleHeld) {
                trace.staleHeld = true;
                await new Promise(resolve => { trace.finishStale = resolve; });
              }
              return value;
            } catch (error) {
              if (error.name === 'AbortError') trace.aborted.push(path);
              throw error;
            } finally {
              trace.active--;
            }
          };
          return response;
        }, error => { trace.active--; throw error; });
      };
    });
    const state = async () => {
      const response = await context.request.get(base + '/__relay/state');
      assert.equal(response.status(), 200);
      return response.json();
    };
    const release = async group => {
      const response = await context.request.post(base + '/__relay/release?group=' + group);
      assert.equal(response.status(), 204);
    };
    const bodySelector = '.tdoc iframe.doc-frame:not(.doc-frame-next)';
    const panelSelector = '#p1 > .entry-body > iframe.doc-frame:not(.doc-frame-next)';
    async function loadSession(rid) {
      await page.goto(base + '/s/' + rid);
      await page.waitForFunction(id => {
        const on = window.WsShellState?.().on;
        return on?.rid === id && on.ready && on.shownSent && !on.el.inert &&
          on.el.contentWindow.WsImageRelayState?.().paused === false;
      }, rid);
      return (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
    }
    const host = await loadSession('livesession');
    // target is the session document under test; startsBefore is how many of
    // this group's requests earlier documents already sent to the fixture.
    async function heldBurst(group, target = host, startsBefore = 0) {
      const topic = target.locator('section.topic[data-topic="Relay"]');
      await topic.evaluate(el => {
        el.querySelectorAll('details:not(.panel-versions)').forEach(d => { d.open = true; });
        window.wbPanel.setOpen(el.querySelector('#p1'), true);
        el.querySelector('#p1').scrollIntoView({ block: 'center' });
      });
      for (const selector of [bodySelector, panelSelector]) await topic.locator(selector).waitFor({ state: 'visible' });
      const offset = group === 'outgoing' ? 0 : 3;
      await waitUntil(group + ' PNG bodies held with both subscribers mounted', async () => {
        const info = await target.evaluate(() => ({
          state: window.WsImageRelayState(), headers: window.relayTrace.headers, peak: window.relayTrace.peak
        }));
        for (const header of info.headers) {
          assert.equal(header.status, 200, header.path);
          assert.equal(header.type, 'image/png', header.path);
        }
        assert(info.peak <= 3, 'page-wide relay peak ' + info.peak);
        const counts = await state();
        const s = info.state;
        return { ok: !s.paused && s.active === 3 && s.queued === 3 && s.subscribers === 7 &&
          info.headers.length === offset + 3 && counts.Held[group] === 3, detail: JSON.stringify({ info, counts }) };
      });
      const counts = await state();
      assert.equal(counts.Starts[group], startsBefore + 3);
      assert.equal(counts.Max[group], 3);
      assert.equal(await target.evaluate(() => window.relayTrace.blobs.length), 0,
        'headers alone do not complete the three body slots');
      console.log(group, 'HTTP 200 image/png, held after signature', JSON.stringify(counts));
    }
    await heldBurst('outgoing');

    // Separate the trusted DOM click from the asynchronous accepted swap.
    const railLink = '#rail .rs[data-rid="livepeer"] a.rl[href="/s/livepeer"]';
    await page.evaluate(selector => {
      window.railClicks = [];
      document.addEventListener('click', event => {
        if (event.target.closest?.(selector)) window.railClicks.push({ trusted: event.isTrusted });
      }, true);
      window.addEventListener('message', event => {
        if (event.source === window.WsShellState().on?.el.contentWindow && event.origin === location.origin &&
            event.data?.wsShell === 'swapped' && event.data.rid === 'livepeer') window.swapAck = event.data;
      });
    }, railLink);
    await host.evaluate(() => {
      const trace = window.relayTrace;
      trace.oldFrames = [...document.querySelectorAll('iframe.doc-frame[data-relay]')].filter(f => !f.wbNext)
        .map(f => ({ frame: f, win: f.contentWindow, docKey: f.getAttribute('data-doc-key'),
          href: f.getAttribute('data-relay').split(' ').find(h =>
            new URL(h, location.href).searchParams.get('path') === 'livesession-shared.png') }));
      trace.oldGeneration = window.WsImageRelayState().generation;
      trace.late = () => {
        for (const f of trace.oldFrames) {
          window.dispatchEvent(new MessageEvent('message', {
            source: f.win, data: { wbDoc: 'img', docKey: f.docKey, id: 700, href: f.href }
          }));
        }
      };
      const crumb = window.WsJank.crumb;
      window.WsJank.crumb = function(scope, op, ...args) {
        if (scope === 'session-swap' && op === 'start') {
          trace.accepted = { state: window.WsImageRelayState(), clicks: parent.railClicks.slice(),
            delivered: trace.delivered, starts: trace.starts.length };
          // This is after the pause, before reset/draft completion, with the
          // outgoing frames still mounted and independently allowlisted.
          trace.late();
          trace.afterLate = window.WsImageRelayState();
        }
        return crumb.call(this, scope, op, ...args);
      };
      trace.originalDocument = document;
    });
    await host.waitForFunction(() => window.wsCanSwapSession?.());
    await page.locator(railLink).click();
    await page.waitForFunction(() => !!window.swapAck);
    assert.equal(await page.evaluate(() => window.swapAck.ok), true, 'shell received successful swap acknowledgement');
    const accepted = await host.evaluate(() => ({
      ...window.relayTrace.accepted, afterLate: window.relayTrace.afterLate,
      oldGeneration: window.relayTrace.oldGeneration
    }));
    console.log('fragment', fragments, 'accepted', JSON.stringify(accepted));
    assert.deepEqual(fragments, [200], 'the full switch fragment reached Chromium');
    assert.deepEqual(accepted.clicks, [{ trusted: true }], 'real rail click precedes accepted delivery');
    assert.equal(accepted.delivered, 'livepeer');
    assert.equal(accepted.starts, 3);
    assert.equal(accepted.state.paused, true);
    assert.equal(accepted.state.generation, accepted.oldGeneration + 1);
    assert.equal(accepted.state.active, 3, 'aborted requests retain slots until promise settlement');
    assert.equal(accepted.state.queued, 0);
    assert.equal(accepted.state.subscribers, 0);
    assert.equal(accepted.state.aborts, 3);
    assert.equal(accepted.afterLate.drops - accepted.state.drops, 2, 'both mounted messages reach the paused gate');

    await page.waitForFunction(() => {
      const on = window.WsShellState().on;
      return on?.rid === 'livepeer' && !on.el.inert &&
        on.el.contentDocument.documentElement.getAttribute('data-rid') === 'livepeer';
    });
    assert.equal(await host.evaluate(() => document === window.relayTrace.originalDocument), true,
      'the incoming fragment completes in the same document');
    await waitUntil('outgoing HTTP requests cancelled', async () => (await state()).Cancelled.outgoing === 3);
    const switched = await state();
    assert.equal(switched.Released.outgoing, undefined, 'fragment completed without releasing outgoing bodies');
    assert.equal(switched.Starts.outgoing, 3, 'no additional outgoing request reached the HTTP handler');
    assert.equal(switched.Held.outgoing, 0, 'aborted outgoing handlers settled');
    assert.equal(await host.evaluate(() => window.relayTrace.oldFrames.every(f => !f.frame.isConnected)), true,
      'late messages retain the actual evicted Window sources');
    await host.evaluate(() => window.relayTrace.late());
    await heldBurst('incoming');
    assert.equal(await host.evaluate(() => window.relayTrace.aborted.length), 3, 'all three old Blob reads aborted');
    await release('incoming');
    const images = [];
    for (const selector of [bodySelector, panelSelector]) {
      const frame = await (await host.locator(selector).elementHandle()).contentFrame();
      await frame.waitForFunction(() => [...document.images].every(i => i.complete && i.naturalWidth > 0));
      const paths = await frame.evaluate(async () => {
        const images = [...document.images];
        await Promise.all(images.map(image => image.decode()));
        return images.map(image => image.getAttribute('data-relay'));
      });
      assert.equal(paths.length, selector === bodySelector ? 6 : 1);
      images.push(...paths);
    }
    assert.equal(new Set(images).size, 6);
    assert.equal(images.filter(h => new URL(h, base).searchParams.get('path') === 'livepeer-shared.png').length, 2);
    await host.waitForFunction(() => {
      const s = window.WsImageRelayState();
      return s.active === 0 && s.queued === 0 && s.subscribers === 0;
    });
    const decoded = await state();
    assert.equal(decoded.Starts.incoming, 6, 'six distinct URLs serve seven decoded images');
    assert.equal(decoded.Max.incoming, 3, 'body-held requests never exceed three');

    assert.equal(decoded.Paths['livepeer-shared.png'], 1, 'duplicate image fetched once');
    assert.deepEqual(await host.evaluate(() => window.relayTrace.starts.filter(s =>
      s.accepted && s.route === '/s/livesession/image')), [], 'zero outgoing starts from accepted delivery onward');
    assert.deepEqual(await host.evaluate(() => {
      const { peak, active, blobs } = window.relayTrace;
      return { peak, active, completed: blobs.length };
    }), { peak: 3, active: 0, completed: 6 });
    console.log('decoded', JSON.stringify(images));

    // Use a separate, single-image board so doc-frame.js itself retries
    // the same ID on resume, without altering any frame allowlist.
    const retry = await loadSession('boardsession');
    const body = retry.locator(bodySelector);
    await body.waitFor({ state: 'visible' });
    const survivor = await (await body.elementHandle()).contentFrame();
    await retry.waitForFunction(() => window.relayTrace.staleHeld && window.WsImageRelayState().active === 1);
    await survivor.evaluate(() => {
      window.retryDeliveries = 0;
      window.addEventListener('message', e => {
        if (e.source !== parent) return;
        if (e.data?.wbDoc === 'img' && e.data.id === 0) window.retryDeliveries++;
        if (e.data?.retryBarrier) window.retryBarrierSeen = true;
      });
    });
    const cancelled = await body.evaluate(frame => {
      const trace = window.relayTrace;
      trace.survivorWindow = frame.contentWindow;
      const asked = !!frame.wbRelayAsked[0];
      window.wsHideFrame();
      return { state: window.WsImageRelayState(), asked, cleared: !frame.wbRelayAsked[0], connected: frame.isConnected };
    });
    assert(cancelled.connected && cancelled.asked && cancelled.cleared, 'cancelled surviving-frame ID becomes retryable');
    assert.equal(cancelled.state.active, 1, 'cancellation retains the unsettled continuation slot');
    assert.equal(cancelled.state.paused, true);
    await page.evaluate(() => window.WsShellState().on.el.contentWindow.postMessage(
      { wsShell: 'shown', shown: true }, location.origin));
    await retry.waitForFunction(() => window.WsImageRelayState().active === 2 &&
      window.relayTrace.headers.length === 2);
    await waitUntil('retry HTTP body held', async () => (await state()).Held.retry === 1);
    assert.equal((await state()).Starts.retry, 2);
    await retry.evaluate(() => window.relayTrace.finishStale());
    await retry.waitForFunction(() => window.WsImageRelayState().active === 1);
    assert.equal(await body.evaluate(f => !!f.wbRelayAsked[0]), true, 'stale finalizer leaves replacement pending');
    assert.equal(await retry.evaluate(() => window.WsImageRelayState().subscribers), 1);
    // A message sent after settlement follows any stale Blob from this host.
    await retry.evaluate(() => window.relayTrace.survivorWindow.postMessage({ retryBarrier: true }, '*'));
    await survivor.waitForFunction(() => window.retryBarrierSeen);
    assert.equal(await survivor.evaluate(() => window.retryDeliveries), 0, 'stale completion is ignored');
    await release('retry');
    await survivor.waitForFunction(() => window.retryDeliveries === 1 && document.images[0]?.naturalWidth > 0);
    await retry.waitForFunction(() => {
      const s = window.WsImageRelayState();
      return s.active === 0 && s.queued === 0 && s.subscribers === 0;
    });
    assert.equal(await body.evaluate(f => f.contentWindow === window.relayTrace.survivorWindow), true);
    assert.deepEqual(errors, []);
    const final = await state();
    assert.deepEqual(final.Starts, { outgoing: 3, incoming: 6, retry: 2 });
    assert.deepEqual(final.Held, { outgoing: 0, incoming: 0, retry: 0 });
    assert.deepEqual(final.Cancelled, { outgoing: 3 });
    console.log('surviving frame decoded retry after stale completion', JSON.stringify(final));

    // Direct DOM removal bypasses unmountFrame: only the frame cap's mutation
    // delivery can release the removed frame's requests. The outgoing gate has
    // never been released, and no-store keeps the bodies off the HTTP cache.
    const direct = await loadSession('livesession');
    await heldBurst('outgoing', direct, final.Starts.outgoing);
    const held = await state();
    const count = (counts, name) => counts.Paths['livesession-' + name + '.png'] || 0;
    const fetched = name => count(held, name) - count(final, name);
    assert.deepEqual(['shared', 'one', 'two', 'three', 'four', 'five'].map(fetched), [1, 1, 1, 0, 0, 0],
      'the shared first URL is one of the three held bodies');
    const bodyFrame = await direct.locator(bodySelector).elementHandle();
    const panelFrame = await direct.locator(panelSelector).elementHandle();
    const asked = frame => Object.keys(frame.wbRelayAsked).length;
    assert.deepEqual([await bodyFrame.evaluate(asked), await panelFrame.evaluate(asked)], [6, 1],
      'both frames subscribe');

    await bodyFrame.evaluate(frame => frame.remove());
    await waitUntil('removed frame HTTP requests cancelled', async () => {
      const counts = await state();
      return { ok: counts.Cancelled.outgoing === final.Cancelled.outgoing + 2 && counts.Held.outgoing === 1,
        detail: JSON.stringify(counts) };
    });
    // Active falls to one only after both aborted finalizers ran their drain.
    await direct.waitForFunction(() => {
      const s = window.WsImageRelayState();
      return s.active === 1 && s.queued === 0 && s.subscribers === 1 && window.relayTrace.aborted.length === 2;
    });
    assert.equal(await bodyFrame.evaluate(f => f.isConnected), false, 'the removed frame stays removed');
    assert.equal(await direct.evaluate(() => window.WsImageRelayState().aborts), 2);
    assert.deepEqual(await direct.evaluate(() => [...window.relayTrace.aborted].sort()),
      ['livesession-one.png', 'livesession-two.png'], 'the shared URL survives its other subscriber');
    assert.equal(await direct.evaluate(() => window.relayTrace.starts.length), 3, 'no fetch after removal');

    await release('outgoing');
    const panel = await panelFrame.contentFrame();
    await panel.waitForFunction(() => document.images[0]?.complete && document.images[0].naturalWidth > 0);
    const survived = await panel.evaluate(async () => {
      const images = [...document.images];
      await Promise.all(images.map(image => image.decode()));
      return images.map(image => image.getAttribute('data-relay'));
    });
    assert.deepEqual(survived.map(h => new URL(h, base).searchParams.get('path')), ['livesession-shared.png']);
    await direct.waitForFunction(() => {
      const s = window.WsImageRelayState();
      return s.active === 0 && s.queued === 0 && s.subscribers === 0;
    });
    assert.deepEqual(await direct.evaluate(() => {
      const { starts, blobs } = window.relayTrace;
      return { starts: starts.length, blobs };
    }), { starts: 3, blobs: ['livesession-shared.png'] });
    const removed = await state();
    assert.equal(removed.Starts.outgoing, final.Starts.outgoing + 3, 'no extra request reached the HTTP handler');
    assert.equal(removed.Cancelled.outgoing, final.Cancelled.outgoing + 2);
    assert.equal(removed.Held.outgoing, 0);
    assert.deepEqual(errors, []);
    console.log('surviving panel decoded after direct removal', JSON.stringify(removed));
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exit(1); });
