// Run only through TestCardOpenBrowser: argv = base, control URL that opens a
// card as the session's agent, optional shot dir.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts, waitUntil } = require('../../wstestutil/js/testwait.cjs');
const [base, control, shots] = process.argv.slice(2);
const LINE_TEXT = n => `line ${n} of the file`;

// Runs in every frame before its scripts. sockets keeps the session streams;
// a test can end one, or hand the page a frame as the server would. early is
// delivered as soon as the handler exists, before the cards mount: the argument
// on every load, sessionStorage.earlyCards on the next one only.
function instrument(early) {
  const Native = window.WebSocket;
  const streams = window.__streams = [];
  window.WebSocket = class extends Native {
    constructor(url, ...rest) {
      super(url, ...rest);
      if (!String(url).includes('/s/livesession/events')) return;
      const stream = { socket: this, url: String(url), cards: [] };
      streams.push(stream);
      this.addEventListener('message', e => {
        const m = JSON.parse(e.data);
        if (m.event === 'card-open') stream.cards.push(e.data);
      });
    }
  };
  window.__inject = data => streams.at(-1).socket.onmessage({ data });
  early = early ? [early] : [];
  // A sandboxed frame has no storage.
  if (window !== top && window.origin !== 'null' && sessionStorage.earlyCards) {
    early = JSON.parse(sessionStorage.earlyCards);
    delete sessionStorage.earlyCards;
  }
  if (!early.length) return;
  let handler;
  Object.defineProperty(window, 'WsCardOpen', {
    configurable: true, get: () => handler,
    set: value => {
      handler = { receive: value.receive, flush(...args) {
        window.__waiting ||= window.WsCards.list().filter(c => c._deferredOpen).map(c => c.kind);
        return value.flush(...args);
      } };
      window.__earlyBound = window.WsCards.bound();
      for (const event of early) value.receive('livesession', event, false);
    },
  });
}

(async () => {
  if (shots) fs.mkdirSync(shots, { recursive: true });
  const browser = await chromium.launch({ headless: true });
  const errors = [], dialogs = [];
  try {
    async function newPage(viewport, early) {
      const context = await browser.newContext({ viewport, locale: 'en-US', reducedMotion: 'reduce' });
      applyDefaultTimeouts(context);
      await context.addInitScript(instrument, early);
      const page = await context.newPage();
      page.on('pageerror', e => errors.push(e.stack));
      page.on('dialog', d => { dialogs.push(d.message()); d.accept().catch(() => {}); });
      return page;
    }
    // where describes the board's scroll and the place of everything on it.
    const where = frame => frame.evaluate(() => {
      const col = document.getElementById('bcol');
      return JSON.stringify({ scroll: Math.round(col.scrollTop), height: col.scrollHeight, items: [...col.querySelectorAll('.bcard, section.topic')].map(el => {
        const r = el.getBoundingClientRect();
        return [el.dataset.topic || el.dataset.kind + ':' + el.querySelector('.bc-hd').textContent.slice(0, 24), Math.round(r.left), Math.round(r.top), Math.round(r.height)];
      }) });
    });
    const settled = frame => frame.waitForFunction(() => {
      const p = window.wsLayoutScheduler.pending();
      return !window.WsBoardScroll.keeping() && !p.reads && !p.writes && !p.postReads && !p.trailingWrites && !p.frame && !p.holds && !p.flushing;
    });
    // streamServed waits until the daemon serves the page's newest stream, and
    // only that one: from then on an open is live.
    const streamServed = () => waitUntil('the new session stream', async () => (await (await fetch(control + '/?stream=new')).text()) === 'true');
    // session loads a session page and returns its frame.
    async function session(page, load) {
      await load();
      await page.waitForFunction(() => document.querySelector('iframe.sframe.on')?.contentDocument?.documentElement?.dataset.rid === 'livesession');
      const frame = await (await page.locator('iframe.sframe.on').elementHandle()).contentFrame();
      await frame.waitForFunction(() => window.WsCards?.bound());
      await streamServed();
      return frame;
    }
    async function agentOpen(kind, target, { line = 0, focus, status = 'delivered' }) {
      const res = await fetch(`${control}/?${new URLSearchParams({ kind, path: target, line, focus })}`);
      const text = await res.text();
      assert.equal(res.status, 200, text);
      const got = JSON.parse(text);
      assert.equal(got.status, status, `${kind} ${target}`);
      return got.id;
    }
    const preview = (frame, file) => frame.locator('.bcard[data-kind="preview"]', { has: frame.locator('.bc-hd', { hasText: path.basename(file) }) });
    const explorers = frame => frame.locator('.bcard[data-kind="explorer"]');
    const served = (frame, id) => frame.waitForFunction(want => window.__streams.some(s => s.cards.some(c => JSON.parse(c).data.request_id === want)), id);
    const cards = frame => frame.evaluate(() => window.WsCards.list().map(c => c.kind + ':' + (c.data.path || c.data.dir || '')).sort());
    // atLine checks that the marked line is the wanted one and in sight.
    async function atLine(card, n) {
      await card.locator('.pv-mark').waitFor({ state: 'attached' });
      const got = await card.evaluate((el, text) => {
        const box = el.querySelector('.bc-body').getBoundingClientRect(), mark = el.querySelector('.pv-mark').getBoundingClientRect();
        const walk = document.createTreeWalker(el.querySelector('.pv-txt'), NodeFilter.SHOW_TEXT), range = document.createRange();
        let node, at = -1;
        while ((node = walk.nextNode()) && (at = node.data.indexOf(text)) < 0);
        if (node) { range.setStart(node, at); range.setEnd(node, at + text.length); }
        const line = range.getBoundingClientRect();
        return { seen: mark.top >= box.top && mark.bottom <= box.bottom + 1, off: Math.abs(mark.top + mark.height / 2 - (line.top + line.height / 2)), scroll: el.querySelector('.bc-body').scrollTop };
      }, LINE_TEXT(n) + '\n');
      assert.ok(got.seen && got.off < 6, `line ${n} is not marked in sight: ${JSON.stringify(got)}`);
    }

    // Requests queued with no page open drain once, when the page connects.
    await agentOpen('preview', 'queued.txt', { line: 120, focus: false, status: 'queued' });
    await agentOpen('explorer', 'sub', { focus: true, status: 'queued' });
    const page = await newPage({ width: 1600, height: 900 });
    let frame = await session(page, () => page.goto(base + '/s/livesession'));
    await preview(frame, 'queued.txt').waitFor();
    await explorers(frame).waitFor();
    assert.deepEqual(await cards(frame), ['explorer:sub', 'preview:queued.txt']);
    assert.equal(await preview(frame, 'queued.txt').getAttribute('data-file-state'), 'open', 'an agent preview is kept');
    await atLine(preview(frame, 'queued.txt'), 120);
    const opened = new URL(await frame.evaluate(() => window.__streams[0].url)).searchParams;
    assert.ok(opened.get('cardopen') && !opened.has('cardboot'), 'the first stream names its assets and no unknown boot');
    assert.deepEqual(await page.evaluate(() => window.__streams.filter(s => s.url.includes('cardopen')).length), 0, 'the outer shell takes no card opens');
    frame = await session(page, () => page.reload());
    // The live open below follows anything the queue still held.
    // A restored card is reused although it may not have opened yet.
    await served(frame, await agentOpen('explorer', 'sub', { focus: false }));
    assert.deepEqual(await cards(frame), ['explorer:sub', 'preview:queued.txt'], 'a reload opens nothing again, and the explorer is reused');

    // So is a restored preview; the new line wins over its restored scroll.
    await served(frame, await agentOpen('preview', 'queued.txt', { line: 60, focus: false }));
    await preview(frame, 'queued.txt').scrollIntoViewIfNeeded();
    await frame.waitForFunction(() => window.WsCards.list('preview')[0].el.querySelectorAll('.pv-mark').length === 1);
    await atLine(preview(frame, 'queued.txt'), 60);

    // Requests that came before the cards mounted find restored cards that have
    // not opened yet, as folded ones do: those are reused too, and the new line
    // counts.
    await frame.evaluate(() => {
      window.WsCards.list().forEach(c => c.fold(true));
      sessionStorage.earlyCards = JSON.stringify([
        { request_id: 'waiting-explorer', kind: 'explorer', dir: 'sub', focus: false },
        { request_id: 'waiting-preview', kind: 'preview', path: 'queued.txt', line: 150, focus: false },
      ]);
    });
    frame = await session(page, () => page.reload());
    assert.deepEqual(await frame.evaluate(() => [window.__earlyBound, window.__waiting.sort()]), [false, ['explorer', 'preview']], 'both restored cards still waited');
    await frame.waitForFunction(() => window.WsCards.list().every(c => !c._deferredOpen));
    await settled(frame);
    assert.deepEqual(await cards(frame), ['explorer:sub', 'preview:queued.txt'], 'a waiting explorer is reused');
    await frame.evaluate(() => window.WsCards.list().forEach(c => c.fold(false)));
    await preview(frame, 'queued.txt').scrollIntoViewIfNeeded();
    await frame.waitForFunction(() => window.WsCards.list('preview')[0].el.querySelectorAll('.pv-mark').length === 1);
    await atLine(preview(frame, 'queued.txt'), 150);
    assert.equal(await preview(frame, 'queued.txt').getAttribute('data-file-state'), 'open');

    // Live opens with focus.
    await agentOpen('preview', 'sub/live.txt', { line: 90, focus: true });
    const live = preview(frame, 'live.txt');
    await live.waitFor();
    await atLine(live, 90);
    const inView = card => card.evaluate(el => {
      const r = el.getBoundingClientRect(), b = document.getElementById('bcol').getBoundingClientRect();
      return r.bottom > b.top && r.top < b.bottom;
    });
    assert.ok(await inView(live), 'a focused preview is shown');
    if (shots) await page.screenshot({ path: path.join(shots, 'card-open-preview-line.png') });
    await agentOpen('preview', 'sub/live.txt', { line: 30, focus: true });
    await frame.waitForFunction(() => window.WsCards.list('preview').some(c => c.data.path === 'sub/live.txt' && c.data.line === 30 && c.el.querySelectorAll('.pv-mark').length === 1));
    await atLine(live, 30);
    await agentOpen('explorer', '', { focus: true });
    await waitUntil('the session root explorer', async () => await explorers(frame).count() === 2);
    const rootCard = explorers(frame).filter({ hasText: 'queued.txt' });
    await rootCard.waitFor();
    assert.ok(await inView(rootCard), 'a focused explorer is shown');
    if (shots) await page.screenshot({ path: path.join(shots, 'card-open-explorer.png') });

    // An unfocused open right after a focused one, with no scroll by the user.
    // A board at its very top stays there: a new card joins above the others.
    // Further down, the card just shown keeps its place.
    const scroll = () => frame.evaluate(() => document.getElementById('bcol').scrollTop);
    await settled(frame);
    assert.equal(await scroll(), 0);
    await agentOpen('preview', 'sub/deep/b.txt', { focus: false });
    await preview(frame, 'b.txt').locator('.bc-body', { hasText: 'b.txt' }).waitFor({ state: 'attached' });
    await settled(frame);
    assert.equal(await scroll(), 0, 'an unfocused open scrolls a board at its top');
    await served(frame, await agentOpen('explorer', 'sub', { focus: true }));
    await settled(frame);
    const shown = frame.locator('.bcard[data-kind="explorer"]').filter({ hasText: 'live.txt' });
    const shownTop = () => shown.evaluate(el => Math.round(el.getBoundingClientRect().top));
    const shownAt = await shownTop(), shownLayout = await where(frame);
    assert.ok(await scroll() > 0 && await inView(shown), 'a focused open scrolls to the reused explorer');
    await agentOpen('preview', 'near.txt', { focus: false });
    await preview(frame, 'near.txt').locator('.bc-body').waitFor({ state: 'attached' });
    await settled(frame);
    assert.ok(Math.abs(await shownTop() - shownAt) <= 1, `the shown card moved from ${shownAt} to ${await shownTop()}: ${shownLayout} -> ${await where(frame)}`);

    // focus: false changes no scroll, keyboard focus, fold or tab.
    // The board holds the place the user scrolled to, so this scrolls by wheel.
    await frame.evaluate(() => {
      const input = document.querySelector('#composer .wsc-editor');
      window.WsCards.list('explorer').forEach(c => c.fold(true));
      input.focus();
      window.__third = () => document.querySelector('section.topic[data-topic="Topic3"]').getBoundingClientRect();
      window.__still = () => ({ top: Math.round(window.__third().top), focus: document.activeElement === input, tab: document.getElementById('grid').dataset.tab, page: document.getElementById('conv-gal').dataset.cvActive });
    });
    await settled(frame);
    // wheel turns the wheel where the board itself scrolls: not over a card's own
    // scroller, a frame, or the rail strip at the left edge.
    const wheel = async dy => {
      const at = await frame.evaluate(() => {
        const col = document.getElementById('bcol'), box = col.getBoundingClientRect(), x = box.left + box.width / 2;
        for (let y = box.top + 60; y < box.bottom - 20; y += 6) {
          const hit = document.elementFromPoint(x, y);
          let el = hit;
          while (el && el !== col && el.tagName !== 'IFRAME' && !(el.scrollHeight > el.clientHeight && /auto|scroll/.test(getComputedStyle(el).overflowY))) el = el.parentElement;
          if (el === col) return { x, y, over: hit.tagName + '.' + hit.className };
        }
        return null;
      });
      assert.ok(at, 'no place on the board takes the wheel');
      const outer = await (await frame.frameElement()).boundingBox();
      await page.mouse.move(outer.x + at.x, outer.y + at.y);
      await page.mouse.wheel(0, dy);
      return at.over;
    };
    const topOver = await wheel(-1e5);
    await waitUntil('the top of the board, over ' + topOver, async () => await scroll() === 0);
    // Small steps from the top, each one landed before the next: the board lays
    // out no topic far out of sight, so an overshoot could not be told apart.
    const steps = [];
    for (;;) {
      await settled(frame);
      const at = await frame.evaluate(() => {
        const col = document.getElementById('bcol'), r = window.__third();
        return { scroll: Math.round(col.scrollTop), max: col.scrollHeight - col.clientHeight, top: r.height ? Math.round(r.top - col.getBoundingClientRect().top) : null };
      });
      steps.push(at);
      if (at.scroll > 0 && at.top !== null && at.top < 300) break;
      assert.ok(at.scroll < at.max - 1, `the third topic is not in reach: ${JSON.stringify(steps)}`);
      const over = await wheel(150);
      await waitUntil(`a wheel step over ${over} from ${JSON.stringify(at)}`, async () => await scroll() > at.scroll);
    }
    assert.ok(steps.at(-1).top > 0, `the third topic was passed: ${JSON.stringify(steps)}`);
    const board = await frame.evaluate(() => window.__still()), layout = await where(frame);
    assert.equal(board.focus, true);
    assert.ok(board.tab && board.page, 'the page names its active tab and conversation page');
    await agentOpen('preview', 'notes.md', { focus: false });
    const quiet = preview(frame, 'notes.md');
    await quiet.locator('.bc-body', { hasText: 'notes.md' }).waitFor({ state: 'attached' });
    await served(frame, await agentOpen('explorer', 'sub', { focus: false }));
    await served(frame, await agentOpen('explorer', 'other', { focus: false }));
    await settled(frame);
    const after = await frame.evaluate(() => window.__still());
    assert.ok(Math.abs(after.top - board.top) <= 1, `the board moved from ${board.top} to ${after.top}: ${layout} -> ${await where(frame)}`);
    assert.deepEqual({ ...after, top: 0 }, { ...board, top: 0 });
    assert.equal(await quiet.evaluate(el => el.classList.contains('flash')), false, 'an unfocused open does not flash its card');
    const folded = () => frame.evaluate(() => window.WsCards.list('explorer').filter(c => c.explorer.location().dir === 'sub').map(c => !!c.folded));
    assert.deepEqual(await folded(), [true], 'an unfocused open leaves the reused card folded');
    await served(frame, await agentOpen('explorer', 'sub', { focus: true }));
    assert.deepEqual(await folded(), [false], 'a focused open unfolds the reused card');

    // A preview in edit mode, clean or edited, keeps its content; no prompt.
    await agentOpen('preview', 'edit.txt', { focus: true });
    const edit = preview(frame, 'edit.txt');
    await edit.locator('[data-pv-eye]').click();
    const editor = edit.locator('textarea.pv-editor');
    await editor.waitFor();
    await editor.evaluate(el => { window.__editor = el; el.blur(); });
    const untouched = async (what, text) => {
      assert.equal(await editor.evaluate(el => el === window.__editor && el.isConnected), true, what + ': editor replaced');
      if (text !== undefined) assert.equal(await editor.inputValue(), text, what);
      assert.equal(await edit.evaluate(el => el.querySelectorAll('[data-pv-guard]').length), 0, what + ': prompt');
      assert.equal(await frame.evaluate(() => window.WsPreview.isDirty(window.WsCards.list('preview').find(c => c.data.path === 'edit.txt'))), text !== undefined, what);
      assert.equal(await frame.evaluate(() => window.WsCards.list('preview').find(c => c.data.path === 'edit.txt').data.line), undefined, what + ': line');
    };
    await served(frame, await agentOpen('preview', 'edit.txt', { line: 50, focus: false }));
    await untouched('clean edit mode');
    await editor.fill('my unsaved words');
    await frame.evaluate(() => { document.getElementById('bcol').scrollTop = 1e6; });
    await settled(frame);
    assert.equal(await inView(edit), false, 'the edited card starts out of sight');
    await served(frame, await agentOpen('preview', 'edit.txt', { line: 60, focus: false }));
    await untouched('edited, unfocused', 'my unsaved words');
    await settled(frame);
    assert.equal(await inView(edit), false, 'an unfocused open does not show the edited card');
    await served(frame, await agentOpen('preview', 'edit.txt', { line: 70, focus: true }));
    await untouched('edited, focused', 'my unsaved words');
    await settled(frame);
    assert.ok(await inView(edit), 'a focused open shows the edited card');

    // Nor does an open interrupt a preview that is about to be edited.
    await agentOpen('preview', 'slow.txt', { focus: true });
    let release;
    const held = new Promise(done => { release = done; });
    await page.route(url => url.pathname.endsWith('/fs/source') && url.searchParams.get('path') === 'slow.txt', async route => { await held; await route.continue(); });
    const slow = preview(frame, 'slow.txt');
    const asked = page.waitForRequest(r => r.url().includes('/fs/source') && r.url().includes('slow.txt'));
    await slow.locator('[data-pv-eye]').click();
    await asked;
    await served(frame, await agentOpen('preview', 'slow.txt', { line: 40, focus: false }));
    release();
    await slow.locator('textarea.pv-editor').waitFor();

    // A reconnected stream repeats a request: it counts once. Malformed
    // events are ignored, and text stays text.
    const [ended, repeat] = await frame.evaluate(() => {
      const s = window.__streams.at(-1), last = s.cards.find(c => JSON.parse(c).data.path === 'sub/live.txt');
      window.WsCards.list('preview').find(c => c.data.path === 'sub/live.txt').close();
      s.socket.close();
      return [window.__streams.length, last];
    });
    await frame.waitForFunction(n => window.__streams.length > n, ended);
    await streamServed();
    const again = new URL(await frame.evaluate(() => window.__streams.at(-1).url)).searchParams;
    assert.equal(again.get('cardopen'), opened.get('cardopen'));
    assert.ok(again.get('cardboot'), 'a reconnect names the boot it knows');
    const before = await cards(frame);
    await frame.evaluate(raw => {
      window.__inject(raw);
      for (const data of [null, 7, 'x', {}, { request_id: 'bad', kind: 'preview', path: '../x', focus: true }]) window.__inject(JSON.stringify({ event: 'card-open', data }));
    }, repeat);
    assert.deepEqual(await cards(frame), before, 'a repeated or malformed event opens nothing');
    const markup = '<img src=x onerror=window.__xss=1>.txt';
    await frame.evaluate(p => window.__inject(JSON.stringify({ event: 'card-open', data: { request_id: 'markup', kind: 'preview', path: p, focus: true } })), markup);
    await preview(frame, markup).waitFor();
    assert.equal(await preview(frame, markup).locator('img').count(), 0);
    assert.equal(await frame.evaluate(() => window.__xss), undefined);
    await agentOpen('preview', 'sub/a.txt', { focus: true });
    await preview(frame, 'a.txt').waitFor();
    await page.context().close();

    // One column at a time: focus: false stays on the conversation, and the
    // line is in sight once the board shows. The event that arrived before
    // the cards mounted opened with them.
    const phone = await newPage({ width: 420, height: 800 }, { request_id: 'early', kind: 'preview', path: 'other/a.txt', focus: false });
    const small = await session(phone, () => phone.goto(base + '/s/livesession'));
    assert.equal(await small.evaluate(() => window.__earlyBound), false, 'the early event came before the mount');
    assert.deepEqual(await cards(small), ['preview:other/a.txt']);
    const tab = () => small.evaluate(() => document.getElementById('grid').dataset.tab);
    const toTab = async (button, name) => {
      await small.locator(button).click();
      await small.waitForFunction(want => document.getElementById('grid').dataset.tab === want, name);
    };
    const convoTab = '#conv-sys-group [data-tab-id="main"]', boardTab = '#conv-right-group [data-cv-right="board"]';
    await toTab(convoTab, 'convo');
    await agentOpen('preview', 'narrow.txt', { line: 150, focus: false });
    const narrow = preview(small, 'narrow.txt');
    await narrow.locator('.pv-mark').waitFor({ state: 'attached' });
    assert.equal(await tab(), 'convo', 'an unfocused open keeps the active tab');
    await toTab(boardTab, 'board');
    await small.waitForFunction(() => window.WsCards.list('preview').find(c => c.data.path === 'narrow.txt').body.scrollTop > 0);
    await atLine(narrow, 150);
    await toTab(convoTab, 'convo');
    await served(small, await agentOpen('preview', 'narrow.txt', { line: 20, focus: true }));
    assert.equal(await tab(), 'board', 'a focused open shows the board');
    const kept = await cards(small);
    await small.evaluate(() => {
      window.wsMarkAssetsSkewed();
      window.__inject(JSON.stringify({ event: 'card-open', data: { request_id: 'skewed', kind: 'preview', path: 'sub/a.txt', focus: true } }));
    });
    assert.deepEqual(await cards(small), kept, 'a page that waits to reload opens nothing');

    assert.deepEqual(dialogs, []);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exit(1); });
