'use strict';
const assert = require('node:assert/strict');

exports.latest = async ({page, section, scroll, update, idle}) => {
  const topic = section('T01');
  const bar = topic.locator('.wb-pg-bar');
  const button = bar.locator('.wb-pg-jump');
  const entry = () => topic.getAttribute('data-latest-message-entry');
  const boardTop = () => page.locator('#bcol').evaluate(n => n.scrollTop);
  const warnings = [];
  page.on('console', msg => {
    if (msg.type() === 'warning' && msg.text().includes('Latest message unavailable')) warnings.push(msg.text());
  });

  async function ask() {
    assert.equal(await bar.count(), 1);
    assert.equal(await bar.locator('.wb-pg-dot').count(), 1);
    assert(await bar.evaluate(n => n.nextElementSibling.matches('.wb-asks')));
  }
  async function latest() {
    assert.equal(await bar.count(), 1);
    assert.equal(await bar.locator('.wb-pg-strip,.wb-pg-prog').count(), 0);
    assert.equal(await button.getAttribute('aria-label'), '최신 메시지로 이동');
    assert.equal(await button.textContent(), '최신 메시지 보기↓');
    assert(await bar.evaluate(n => n.nextElementSibling.matches('.wb-treply')));
  }

  // The capture offset measures the midpoint of boardReadingBand. Check it
  // against the actual scrollport, independently of the pager's registry.
  async function geometry(surface, stuck = true) {
    await idle();
    const m = await bar.evaluate((n, surface) => __read(() => {
      const col = __holdScroller(), t = n.closest('section.topic'), pg = wbAskPager;
      const root = surface === 'inline' ? col : surface === 'preview' ? t : t.querySelector(':scope > .gal-pbody');
      const rec = pg.byEl.get(n), b = n.getBoundingClientRect(), r = root.getBoundingClientRect();
      const reply = col.querySelector('.reply')?.offsetHeight || 0;
      const capsule = col.querySelector('.wb-oq-bot .oq-pill:not([inert])')?.getBoundingClientRect();
      const point = surface !== 'preview' && WsBoardScroll.captureReading(root)?.chain[0];
      const mid = point && point.node.getBoundingClientRect().top + point.offset;
      const top = r.top + root.clientTop, bottom = top + root.clientHeight;
      const css = getComputedStyle(root);
      const inset = root === col ? parseFloat(css.paddingTop) + parseFloat(css.getPropertyValue('--board-toolbar')) : 0;
      const base = root === col ? 6 + (reply ? reply + 14 : 0) : 0;
      return {
        bound: rec?.root === root && rec.io?.root === root && pg.byEl.get(n.nextElementSibling) === rec,
        parent: n.parentElement === (surface === 'pane' ? root : t),
        height: b.height, clearance: parseFloat(getComputedStyle(n).bottom), reply,
        gap: bottom - b.bottom, slot: n.nextElementSibling.getBoundingClientRect().top - b.bottom,
        stuck: n.hasAttribute('data-wb-pg-stuck'), inside: rec?.anchorIn, reserve: pg.dockReserve(),
        capsule: capsule?.height && b.top - capsule.bottom,
        bandReserve: bottom - base - (2 * mid - top - inset),
      };
    }), surface);
    const label = surface + ' ' + JSON.stringify(m);
    const reserve = surface === 'inline' && stuck ? 36 : 0;
    assert(m.bound && m.parent, label);
    assert.equal(m.height, 36, label);
    assert.equal(m.stuck, stuck, label);
    assert.equal(m.inside, !stuck, label);
    assert.equal(m.reserve, reserve, label);
    assert.equal(m.clearance, surface === 'inline' && m.reply ? m.reply + 16 : 0, label);
    if (stuck) assert(m.slot > 0 && Math.abs(m.gap - m.clearance) <= 1, label);
    else assert(Math.abs(m.slot) <= 1 && m.gap > m.clearance, label);
    if (surface !== 'preview') assert(Math.abs(m.bandReserve - reserve) <= 1, label);
    if (reserve) assert(m.capsule >= 7, label);
  }

  await ask();
  await update('T01', 'answer');
  await latest();
  const first = await entry();
  await update('T01');
  const id = await entry();
  assert.match(id, /^e[1-9]\d*$/);
  assert.notEqual(id, first);
  await update('T01', 'ask');
  await ask();
  await update('T01', 'answer');
  assert.equal(await entry(), id, 'the answer event leaves the latest log as the destination');
  await latest();
  // Initial history admission can position the board at a recent reply.
  await scroll('T01', -120);
  await geometry('inline');

  // Observe the real routes without replacing their navigation behavior.
  await page.evaluate(() => {
    const trace = window.__routes = {jumps: [], gates: 0, loads: []};
    const jump = wbBoardJump, gate = wbPill.beforeNavigate, load = wbHistory.loadTarget;
    window.wbBoardJump = function (id, opts) {
      trace.jumps.push([id, typeof opts?.onMiss]);
      return jump.apply(this, arguments);
    };
    wbPill.beforeNavigate = function () {
      trace.gates++;
      return gate.apply(this, arguments);
    };
    wbHistory.loadTarget = function (root, id) {
      trace.loads.push([root === WsOverview.previewNode(), id]);
      return load.apply(this, arguments);
    };
  });
  const routes = () => page.evaluate(() => __routes);
  const target = topic.locator('#' + id);
  async function clickLatest(root) {
    assert(await target.evaluate((n, selector) => n.getBoundingClientRect().top > n.closest(selector).getBoundingClientRect().bottom, root));
    await button.click();
    await page.waitForFunction(({id, root}) => {
      const n = document.getElementById(id), s = n?.closest(root);
      if (!s || !n.classList.contains('flash') || !s.scrollTop) return false;
      const r = n.getBoundingClientRect(), clip = s.getBoundingClientRect();
      return r.height > 0 && r.top >= clip.top && r.bottom <= clip.bottom;
    }, {id, root});
    await idle();
    assert.match(await target.textContent(), /Live review update/);
  }

  // Open through the dashboard API so Playwright doesn't scroll the
  // sticky toolbar into view before dispatching its click.
  await page.evaluate(() => WsOverview.toggle());
  await page.locator('.d-ov-card[data-ov-topic="T01"]').hover();
  await page.locator('.overview-preview-stage > section[data-topic="T01"][data-overview-live]').waitFor();
  assert.equal(await page.locator('.d-ov-card .wb-pg-ui').count(), 0);
  async function localBottom(root) {
    await page.waitForFunction(selector => {
      const n = document.querySelector(selector);
      return n && n.scrollTop > 0 && !wbHistory.keeping(n);
    }, root);
    const m = await page.locator(root).evaluate(n => ({top: n.scrollTop, max: n.scrollHeight - n.clientHeight}));
    assert(m.max > 0 && Math.abs(m.top - m.max) <= 1, root + ' ' + JSON.stringify(m));
  }
  await localBottom('.overview-preview-stage > section[data-topic="T01"][data-overview-live]');
  await geometry('preview', false);
  await topic.evaluate(n => { n.scrollTop = 0; });
  await geometry('preview');
  const before = await boardTop();
  await page.evaluate(() => {
    __holdScroller().addEventListener('scroll', () => { __hold.boardMoved = true; }, {once: true});
  });
  await clickLatest('[data-overview-live]');
  assert(await page.evaluate(() => WsOverview.active() && WsOverview.previewNode() === __topic('T01')));
  assert.equal(await boardTop(), before);
  const local = {jumps: [], gates: 0, loads: [[true, id]]};
  assert.deepEqual(await routes(), local);
  await page.keyboard.press('Escape');
  await page.waitForFunction(() => !WsOverview.holding() && !document.querySelector('[data-overview-live]'));
  await geometry('inline');
  assert.deepEqual(await routes(), local, 'leaving Overview cannot replay the jump');
  assert.equal(await boardTop(), before);
  assert(!await page.evaluate(() => __hold.boardMoved), 'no transient column scroll on preview jump or exit');

  // Move the stuck bar to a different root without scrolling it into flow.
  const pin = topic.locator('.tophead .tpin');
  await pin.evaluate(n => n.click());
  const pane = topic.locator(':scope > .gal-pbody');
  await pane.waitFor();
  await geometry('pane');
  const paneBoard = await boardTop();
  await topic.evaluate(n => window.wbBoardJump(n.id));
  await localBottom('section[data-topic="T01"] > .gal-pbody');
  assert.equal(await boardTop(), paneBoard, 'a docked topic jump scrolls only its pane');
  await geometry('pane', false);
  await pane.evaluate(n => { n.scrollTop = 0; });
  await geometry('pane');
  await pin.evaluate(n => n.click());
  await pane.waitFor({state: 'detached'});
  await idle();
  assert(await topic.evaluate(n => n === document.querySelector('#r-board > section.topic')), 'undocked at the head of the board');
  await scroll('T01', -120);
  await geometry('inline');
  const beforeClick = await routes();
  await clickLatest('#bcol');
  assert.deepEqual((await routes()).jumps.slice(beforeClick.jumps.length), [[id, 'function']]);
  assert((await routes()).gates > beforeClick.gates);
  // Place the editor just inside the board so the next topic cannot
  // already be reserving the bottom edge when this footer releases.
  await topic.evaluate(n => {
    const s = __holdScroller();
    const clearance = parseFloat(getComputedStyle(n.querySelector('.wb-pg-bar')).bottom);
    s.scrollTop += n.querySelector('.wb-treply').getBoundingClientRect().top - s.getBoundingClientRect().bottom + clearance + 20;
  });
  await geometry('inline', false);

  // Hold one real footer click at admission while a websocket delta advances
  // the latest log. Its retry must resolve the new entry before history lookup.
  await scroll('T01', -120);
  await geometry('inline');
  const priorLoads = (await routes()).loads.length;
  await page.evaluate(() => {
    const admit = wbPill.beforeNavigate;
    wbPill.beforeNavigate = retry => {
      wbPill.beforeNavigate = admit;
      window.__resumeLatest = retry;
      return false;
    };
  });
  await button.click();
  assert.deepEqual((await routes()).jumps.at(-1), [id, 'function']);
  await update('T01');
  const admitted = await entry();
  assert.match(admitted, /^e[1-9]\d*$/);
  assert.notEqual(admitted, id);
  assert.equal((await routes()).loads.length, priorLoads);
  await page.evaluate(() => {
    const resume = window.__resumeLatest;
    delete window.__resumeLatest;
    resume();
  });
  const resolved = (await routes()).loads.slice(priorLoads);
  assert.deepEqual([...new Set(resolved.map(([, key]) => key))], [admitted], 'only the post-admission entry reaches history');
  await topic.locator('#' + admitted + '.flash').waitFor();
  await idle();
  assert.match(await topic.locator('#' + admitted).textContent(), /Live review update/);

  // Exercise the sticky board reply in the layout without a composer.
  // Give native scroll-into-view a nonzero margin so it cannot masquerade
  // as a reading-band jump. Keep the real toolbar padding and anchor CSS.
  await page.evaluate(() => {
    document.getElementById('grid').removeAttribute('data-has-composer');
    for (const name of ['T01', 'T02']) __topic(name).style.scrollMarginBottom = '83px';
  });
  await idle();

  async function landing(name, tall) {
    await idle();
    const m = await section(name).evaluate(n => __read(() => {
      const col = __holdScroller(), css = getComputedStyle(col), r = col.getBoundingClientRect();
      const reply = col.querySelector('.r-board > .reply'), rect = n.getBoundingClientRect();
      const footer = n.querySelector('.wb-pg-bar');
      const top = r.top + col.clientTop + parseFloat(css.paddingTop) + parseFloat(css.getPropertyValue('--board-toolbar'));
      const bottom = r.top + col.clientTop + col.clientHeight - 6 - (reply.offsetHeight + 14);
      return {
        scrollPad: parseFloat(css.scrollPaddingTop), margin: getComputedStyle(n).scrollMarginBottom,
        anchor: css.overflowAnchor, reply: reply.offsetHeight, replyTop: reply.getBoundingClientRect().top,
        top, bottom, cardTop: rect.top, cardBottom: rect.bottom,
        stuck: footer.hasAttribute('data-wb-pg-stuck'), reserve: wbAskPager.dockReserve(),
        bar: footer.offsetHeight, clearance: parseFloat(getComputedStyle(footer).bottom),
        slot: footer.nextElementSibling.getBoundingClientRect().top - footer.getBoundingClientRect().bottom,
      };
    }));
    const label = name + ' ' + JSON.stringify(m);
    assert(m.scrollPad > 0 && m.margin === '83px' && m.anchor === 'none', label);
    assert(m.reply > 0 && m.cardBottom <= m.replyTop && m.clearance === m.reply + 16, label);
    assert(m.bar === 36 && !m.stuck && m.reserve === 0 && Math.abs(m.slot) <= 1, label);
    assert(Math.abs(m.cardBottom - m.bottom) <= 1, label);
    assert(tall ? m.cardTop < m.top : m.cardTop >= m.top, label);
  }

  // T01's stuck 36px bar must not be charged again when T02's footer
  // lands in flow. Include the pager's subsequent measurement and commit.
  await scroll('T01', -120);
  await geometry('inline');
  const writes = await page.evaluate(() => {
    const from = [__hold.scrolls.length, __hold.setters.length];
    window.wbBoardJump(__topic('T02').id);
    return from;
  });
  await landing('T02', false);
  const moves = await page.evaluate(([a, b]) => [
    ...__hold.scrolls.slice(a).map(s => s.args[0].top),
    ...__hold.setters.slice(b).map(s => s.value),
  ], writes);
  assert.equal(moves.length, 1, 'no second pager-driven scroll ' + JSON.stringify(moves));
  assert(Math.abs(moves[0] - await boardTop()) <= 1);

  // Overview gives focus to the tall destination. Observe the native focus
  // operation itself so a corrective scroll cannot conceal a transient jump.
  await page.evaluate(() => WsOverview.toggle());
  await topic.evaluate(n => {
    const focus = n.focus;
    n.focus = function (options) {
      delete this.focus;
      const position = () => [__holdScroller().scrollTop, document.scrollingElement.scrollTop];
      const before = position();
      focus.call(this, options);
      window.__landingFocus = {preventScroll: options?.preventScroll, before, after: position()};
    };
  });
  await page.locator('.d-ov-card[data-ov-topic="T01"]').click();
  await page.waitForFunction(() => !WsOverview.holding());
  await landing('T01', true);
  const focus = await page.evaluate(() => __landingFocus);
  assert.equal(focus.preventScroll, true);
  assert.deepEqual(focus.after, focus.before);
  assert(await topic.evaluate(n => document.activeElement === n));

  // A virtual topic has no clickable footer. Jump by the server's new
  // target through the same dashboard route and verify the restored footer.
  const far = section('T21');
  const old = await far.getAttribute('data-latest-message-entry');
  await update('T21');
  const next = await far.getAttribute('data-latest-message-entry');
  assert.notEqual(next, old);
  assert(await far.evaluate(n => n.hasAttribute('data-wb-virtual') && !n.querySelector('.wb-pg-ui')));
  await page.evaluate(id => { window.wbBoardJump(id); }, next);
  await far.locator('#' + next + '.flash').waitFor();
  await idle();
  assert.match(await far.locator('#' + next).textContent(), /Live review update/);
  assert.equal(await far.locator(':scope > .wb-pg-bar + .wb-treply').count(), 1);
  assert.equal(await far.getAttribute('data-latest-message-entry'), next);
  assert.deepEqual(warnings, []);
};
