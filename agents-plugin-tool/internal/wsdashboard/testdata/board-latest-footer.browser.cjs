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
  await pane.evaluate(n => { n.scrollTop = n.scrollHeight; });
  await geometry('pane', false);
  await pane.evaluate(n => { n.scrollTop = 0; });
  await geometry('pane');
  await pin.evaluate(n => n.click());
  await pane.waitFor({state: 'detached'});
  await idle();
  assert(await topic.evaluate(n => n === document.querySelector('#r-board > section.topic')), 'undocked at the head of the board');
  await scroll('T01', -120);
  await geometry('inline');
  await clickLatest('#bcol');
  assert.deepEqual((await routes()).jumps, [[id, 'function']]);
  assert((await routes()).gates > 0);
  // Place the editor just inside the board so the next topic cannot
  // already be reserving the bottom edge when this footer releases.
  await topic.evaluate(n => {
    const s = __holdScroller();
    const clearance = parseFloat(getComputedStyle(n.querySelector('.wb-pg-bar')).bottom);
    s.scrollTop += n.querySelector('.wb-treply').getBoundingClientRect().top - s.getBoundingClientRect().bottom + clearance + 20;
  });
  await geometry('inline', false);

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
