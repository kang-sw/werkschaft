// Run by TestSessionSwapBrowser/board-restore-<n>: a framed session page
// swaps its board A -> B -> A in place (dashboard-session-swap.js) and the
// swap back restores A's reading card at the offset A left it at, on its
// own: nothing but the swap message drives the page. Each board has
// WS_BOARD_TOPICS topics. B never inherits A's place, BoardViewport binds
// each session's stores after its URL is final, and no card is re-parented.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base] = process.argv.slice(2);
const topics = Number(process.env.WS_BOARD_TOPICS);
const wait = ms => new Promise(r => setTimeout(r, ms));
const TOLERANCE = 0.5;

(async () => {
  assert.ok(topics > 0, 'WS_BOARD_TOPICS names the board size');
  const browser = await chromium.launch({ headless: true });
  try {
    const tab = await (await browser.newContext({ viewport: { width: 1600, height: 1000 } })).newPage();
    const errors = [];
    tab.on('pageerror', e => errors.push(e.message));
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
    const frameOf = async () => (await (await tab.locator('#f').elementHandle()).contentFrame());
    for (let i = 0; i < 200; i++) { try { if (await (await frameOf()).evaluate(() => document.readyState === 'complete')) break; } catch (e) { /* loading */ } await wait(25); }
    const f = await frameOf();
    await f.waitForSelector('#bcol');
    await tab.evaluate(() => document.getElementById('f').contentWindow.postMessage({ wsShell: 'shown', shown: true }, location.origin));

    // Awaits `count` real animation frames inside the page.
    const frames = count => f.evaluate(n => new Promise(done => {
      let left = n;
      const tick = () => { if (--left <= 0) done(); else requestAnimationFrame(tick); };
      requestAnimationFrame(tick);
    }), count);
    // The board is settled once the controller is ready, reading, idle, and
    // the reading card's offset holds across two frames.
    const read = () => f.evaluate(() => {
      const col = document.getElementById('bcol'), vp = window.WsBoardViewport, board = document.querySelector('[data-region="board"]');
      // A snapshot key is the card's anchor id: "t:" + its data-topic.
      const snap = vp.snapshot(), cards = window.WsBoardAnchor.cards(true);
      const card = snap && cards.find(n => 't:' + n.getAttribute('data-topic') === snap.key);
      const mounted = Array.from(vp.mountedSet());
      return {
        path: location.pathname, gen: vp.generation(), ready: vp.ready(), idle: window.WsBoardScroll.state() === 'READING' && !vp.scrolling(),
        topics: document.querySelectorAll('section.topic[data-topic]').length, key: snap && snap.key,
        topic: card ? card.getAttribute('data-topic') : '', scrollTop: col.scrollTop,
        max: col.scrollHeight - col.clientHeight,
        offset: card ? card.getBoundingClientRect().top - col.getBoundingClientRect().top - col.clientTop : NaN,
        slotHosts: document.querySelectorAll('[data-wb-slot-host]').length,
        reparented: mounted.filter(n => n.parentElement !== board && !n.parentElement?.closest('[data-region="board"]')).length
      };
    });
    async function settled(path) {
      let last = null;
      for (let i = 0; i < 240; i++) {
        await frames(2);
        const now = await read();
        if (now.path === path && now.ready && now.idle && now.topics === topics && now.key &&
            last && last.key === now.key && Math.abs(last.offset - now.offset) < 0.01 && last.scrollTop === now.scrollTop) return now;
        last = now;
        await wait(25);
      }
      throw new Error('board never settled on ' + path + ': ' + JSON.stringify(last));
    }
    // resetSession() runs in the task that starts the fragment fetch, so the
    // board as fetch() sees it is what every fetch-gap frame paints.
    const armGap = () => f.evaluate(() => {
      window.__gap = null;
      const fetch0 = window.__fetch0 || (window.__fetch0 = window.fetch);
      window.fetch = function (url) {
        if (!window.__gap && /\/fragment\?/.test(String(url))) {
          const col = document.getElementById('bcol'), board = document.querySelector('[data-region="board"]'), bar = window.WsCards && window.WsCards.toolbar();
          window.__gap = { stale: [...board.childNodes].filter(n => n !== bar).length, toolbar: bar ? bar.parentNode === board : null, top: col.scrollTop, free: col.hasAttribute('data-board-free') };
        }
        return fetch0.apply(this, arguments);
      };
    });
    async function swap(id) {
      await armGap();
      const n = await tab.evaluate(() => window.msgs.length);
      await tab.evaluate(id => document.getElementById('f').contentWindow.postMessage({ wsShell: 'swap', rid: id, path: '/s/' + id, hash: '', anchor: '' }, location.origin), id);
      let done = null;
      for (let i = 0; i < 400 && !done; i++) { done = await tab.evaluate(n => window.msgs.slice(n).find(m => m.wsShell === 'swapped'), n); if (!done) await wait(25); }
      assert.deepEqual(done && { ok: done.ok, rid: done.rid }, { ok: true, rid: id }, 'swap to ' + id);
      const gap = await f.evaluate(() => window.__gap);
      assert.ok(gap && gap.stale === 0 && gap.top === 0 && !gap.free && gap.toolbar !== false, 'fetch gap holds no stale board, #bcol at 0: ' + JSON.stringify(gap));
      return settled('/s/' + id);
    }
    const noReparenting = (s, label) => {
      assert.equal(s.slotHosts, 0, label + ': no slot hosts');
      assert.equal(s.reparented, 0, label + ': every mounted card stays in the board');
    };

    // A: read from mid-board, between card edges.
    const a0 = await settled('/s/livesession');
    await f.evaluate(() => {
      const col = document.getElementById('bcol');
      col.scrollTop = Math.round((col.scrollHeight - col.clientHeight) * 0.43) + 0.5;
      col.dispatchEvent(new Event('scroll'));
    });
    const a1 = await settled('/s/livesession');
    assert.ok(a1.topic.startsWith('livesession topic '), 'A reads its own card: ' + a1.key);
    if (a0.max > 0) assert.ok(Math.abs(a1.scrollTop - a0.scrollTop) > 1, 'A scrolled away from its first card');
    noReparenting(a1, 'A');

    // B starts on its own board, never at A's place.
    const b = await swap('livepeer');
    assert.ok(b.gen > a1.gen, 'the swap to B starts a new generation');
    assert.ok(b.topic.startsWith('livepeer topic '), 'B reads its own card: ' + b.key);
    noReparenting(b, 'B');

    // Back to A: the reading card returns to A's offset with no select call.
    // The raw scrollTop is not part of the contract: cards above the reading
    // card that were never mounted carry estimated heights, so the same place
    // can sit at a different scrollTop on a fresh board.
    const a2 = await swap('livesession');
    assert.ok(a2.gen > b.gen, 'the swap back to A starts a new generation');
    assert.equal(a2.key, a1.key, 'A restores its reading card');
    assert.ok(Math.abs(a2.offset - a1.offset) <= TOLERANCE, 'A restores its offset within ' + TOLERANCE + 'px: ' + a1.offset + ' -> ' + a2.offset);
    noReparenting(a2, 'A again');
    assert.deepEqual(errors, []);
    console.log('board-restore', topics, JSON.stringify({ a1, b, a2 }));
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exit(1); });
