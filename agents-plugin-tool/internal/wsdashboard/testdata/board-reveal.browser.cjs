// Run by TestBoardRevealBrowser: a framed whiteboard page the shell loads
// hidden (visibility:hidden), then shows with
// shown:true, must fill the middle of #bcol with topic cards without any user
// scroll, also when a board swap was held while it was hidden.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base] = process.argv.slice(2);
const wait = ms => new Promise(r => setTimeout(r, ms));
// A reveal must land within a few frames of the show, not whenever a later trigger happens.
const frames = (page, n = 4) => page.evaluate(n => new Promise(r => { const step = () => (--n > 0 ? requestAnimationFrame(step) : r()); requestAnimationFrame(step); }), n);
async function until(fn, label, ms = 8000) {
  const end = Date.now() + ms;
  while (Date.now() < end) { if (await fn()) return; await wait(25); }
  throw new Error('timeout: ' + label);
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1500, height: 900 } });
    const tab = await context.newPage();
    const errors = [];
    tab.on('pageerror', e => errors.push(e.message));
    await context.addInitScript(() => {
      const Socket = window.WebSocket;
      window.pageSockets = [];
      window.WebSocket = class extends Socket { constructor(...a) { super(...a); window.pageSockets.push(this); } };
      // Only user input counts as a manual scroll; the page's own layout may set scrollTop.
      window.userScroll = 0;
      for (const t of ['wheel', 'touchmove', 'keydown', 'pointerdown']) addEventListener(t, () => { window.userScroll++; }, true);
    });
    await tab.route('**/__host', route => route.fulfill({ contentType: 'text/html', body: '<!doctype html><title>host</title><body style="margin:0"></body>' }));
    await tab.goto(base + '/__host');
    await tab.evaluate(() => {
      const f = document.createElement('iframe');
      f.id = 'f'; f.style.cssText = 'position:absolute;inset:0;width:100%;height:100%;border:0;visibility:hidden';
      f.src = '/s/wbreveal?frame=1';
      document.body.append(f);
    });
    const frame = async () => (await (await tab.locator('#f').elementHandle()).contentFrame());
    await until(async () => (await frame()).evaluate(() => document.readyState === 'complete').catch(() => false), 'hidden frame load');
    const f = await frame();
    await wait(600); // the hidden page's own init and ResizeObserver reports have run

    const show = visible => tab.evaluate(v => {
      const el = document.getElementById('f');
      el.style.visibility = v ? 'visible' : 'hidden';
      el.contentWindow.postMessage({ wsShell: 'shown', shown: v }, location.origin);
    }, visible);
    // The middle viewport is filled when the point at the center of #bcol's
    // box lands inside a laid-out topic card that really has height.
    const middle = () => f.evaluate(() => {
      const col = document.getElementById('bcol'), r = col.getBoundingClientRect();
      const x = r.left + r.width / 2, y = r.top + r.height / 2;
      const hit = document.elementFromPoint(x, y);
      const card = hit && hit.closest('[data-topic]');
      const cr = card && card.getBoundingClientRect();
      const visibleCards = [...col.querySelectorAll('[data-topic]')].filter(n => {
        const b = n.getBoundingClientRect();
        return n.getClientRects().length > 0 && b.height > 0 && b.bottom > r.top && b.top < r.bottom && getComputedStyle(n).visibility !== 'hidden';
      }).length;
      return { h: col.clientHeight, card: card ? card.getAttribute('data-topic') : null, cardH: cr ? cr.height : 0, visibleCards, userScroll: window.userScroll };
    });

    // 1. First show of a page loaded hidden.
    await show(true);
    await frames(f);
    assert.ok((await middle()).card, 'middle viewport cards after the first show: ' + JSON.stringify(await middle()));
    let m = await middle();
    assert.ok(m.h > 0 && m.cardH > 0 && m.visibleCards >= 1, 'first show fills the middle viewport: ' + JSON.stringify(m));
    assert.equal(m.userScroll, 0, 'no manual scroll was needed');

    // 2. Switch away, a board swap arrives while hidden (held), then switch back.
    await show(false);
    await wait(200);
    const held = await f.evaluate(() => {
      const sock = window.pageSockets.filter(s => s.url.includes('/events') && s.readyState === 1).pop();
      const el = document.querySelector('[data-region="board"]');
      const first = el.querySelector('[data-topic]');
      const html = el.innerHTML + first.outerHTML.split(first.getAttribute('data-topic')).join('reveal-held-new');
      sock.onmessage({ data: JSON.stringify({ event: 'region', data: { name: 'board', hash: 'held-swap', html } }) });
      return !!sock;
    });
    assert.ok(held, 'the held board swap was delivered');
    await wait(200);
    await show(true);
    await frames(f);
    assert.ok((await middle()).card, 'middle viewport cards after a held swap: ' + JSON.stringify(await middle()));
    m = await middle();
    assert.ok(await f.evaluate(() => document.querySelector('[data-region="board"]').getAttribute('data-h') === 'held-swap'), 'the held swap applied at the show');
    assert.ok(m.h > 0 && m.cardH > 0 && m.visibleCards >= 1, 'a held swap still fills the middle viewport: ' + JSON.stringify(m));

    // 3. Cached frame returning with stale scroll: scroll, hide, show again.
    // The reader scrolls once before leaving (real wheel input); the hide/show
    // round trip itself then needs no input.
    const target = await f.evaluate(() => {
      const col = document.getElementById('bcol'), r = col.getBoundingClientRect();
      for (const dx of [0.5, 0.25, 0.75, 0.02, 0.98]) for (const dy of [0.5, 0.3, 0.7, 0.1, 0.9]) {
        const x = r.left + r.width * dx, y = r.top + r.height * dy, hit = document.elementFromPoint(x, y);
        if (!hit || !col.contains(hit) || hit.closest('iframe')) continue;
        let inner = false;
        for (let n = hit; n && n !== col; n = n.parentElement) {
          if (/auto|scroll/.test(getComputedStyle(n).overflowY) && n.scrollHeight > n.clientHeight + 1) inner = true;
        }
        if (!inner) return { x, y, hit: hit.tagName + '.' + hit.className, top: col.scrollTop };
      }
      return null;
    });
    assert.ok(target, 'a hit-tested outer-board wheel target exists');
    const host = await tab.locator('#f').boundingBox();
    await tab.mouse.move(host.x + target.x, host.y + target.y);
    await tab.mouse.wheel(0, 1500);
    try {
      await f.waitForFunction(() => window.userScroll > 0 && document.getElementById('bcol').scrollTop > 0);
    } catch (error) {
      console.error('wheel diagnostics', target, await f.evaluate(() => ({ top: document.getElementById('bcol').scrollTop, input: window.userScroll, phase: window.WsBoardViewport.phase(), owner: window.WsBoardScroll.state() })));
      throw error;
    }
    await frames(f);
    if (process.env.WS_VIEWPORT_DIAGNOSTIC) console.log('DIAGNOSTIC Reveal geometry', await f.evaluate(() => {
      const col = document.getElementById('bcol'), r = col.getBoundingClientRect(), x = r.left + r.width / 2, y = r.top + r.height / 2;
      const hit = document.elementFromPoint(x, y), a = window.WsBoardAnchor;
      return { center: [x, y], hit: hit && [hit.tagName, hit.id, hit.className], top: col.scrollTop, runway: document.getElementById('r-board').style.minHeight,
        key: a.key(), window: a.windowInfo(), reading: window.WsBoardScroll.hasReading(), owner: window.WsBoardScroll.state(),
        cards: a.cards().map((n, i) => { const b = n.getBoundingClientRect(); return { i, key: n.getAttribute('data-topic'), top: b.top, bottom: b.bottom, h: b.height, model: n.style.top, off: n.getAttribute('data-wb-offwindow') }; }).filter(n => n.off !== 'hidden') };
    }));
    if (!(await middle()).card) {
      const gap = await f.evaluate(() => {
        const col = document.getElementById('bcol'), box = col.getBoundingClientRect(), y = box.top + box.height / 2;
        const cards = window.WsBoardAnchor.cards().map((n, i) => ({ i, r: n.getBoundingClientRect(), off: n.getAttribute('data-wb-offwindow') })).filter(n => !n.off);
        const before = cards.filter(n => n.r.bottom <= y).pop(), after = cards.find(n => n.r.top > y);
        return before && after ? { adjacent: after.i === before.i + 1, h: after.r.top - before.r.bottom, wheel: after.r.top + Math.min(64, after.r.height / 2) - y } : null;
      });
      assert.ok(gap && gap.adjacent && gap.h <= 16.5 && gap.wheel > 0 && gap.wheel <= 81, 'the center may only miss in the normal adjacent card gap: ' + JSON.stringify(gap));
      await tab.mouse.wheel(0, gap.wheel);
      await frames(f);
    }
    assert.ok((await middle()).card, 'middle viewport cards after the reader scrolled: ' + JSON.stringify(await middle()));
    const reading = await middle(), scrolled = reading.userScroll;
    const readingOffset = () => f.evaluate(key => {
      const col = document.getElementById('bcol');
      const n = [...col.querySelectorAll('[data-topic]')].find(n => n.getAttribute('data-topic') === key);
      return n.getBoundingClientRect().top - col.getBoundingClientRect().top - col.clientTop;
    }, reading.card);
    const beforeHide = await readingOffset();
    await show(false);
    await wait(200);
    await show(true);
    await frames(f);
    assert.ok((await middle()).card, 'middle viewport cards after a cached return: ' + JSON.stringify(await middle()));
    m = await middle();
    assert.ok(m.h > 0 && m.cardH > 0 && m.visibleCards >= 1, 'a cached return fills the middle viewport: ' + JSON.stringify(m));
    assert.equal(m.userScroll, scrolled, 'no user input across the hide/show round trip');
    assert.ok(Math.abs(await readingOffset() - beforeHide) <= 0.5, 'the wheel reading reference survives the cached return');
    assert.deepEqual(errors, []);
    console.log('PASS board reveal: middle viewport filled after hidden load, held swap and cached return with no extra user input: ' + JSON.stringify(m));
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exitCode = 1; });
