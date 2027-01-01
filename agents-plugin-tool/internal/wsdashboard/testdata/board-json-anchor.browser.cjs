'use strict';
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const [base, controls] = process.argv.slice(2);
const shots = process.env.WS_BOARD_HOLD_SHOTS;

async function exercise(browser, legacy) {
  const tab = await browser.newPage({ viewport: { width: 1440, height: 900 }, reducedMotion: 'no-preference' });
  applyDefaultTimeouts(tab);
  let page;
  const errors = [], sockets = [];
  tab.on('pageerror', e => errors.push(e.message));
  tab.on('websocket', ws => sockets.push(ws.url().includes('board_json_v1')));
  const publish = async op => assert.equal((await fetch(controls + '?op=' + op)).status, 204);
  async function settled() {
    await page.evaluate(() => { window.quietFrames = 0; });
    await page.waitForFunction(() => {
      const p = wsLayoutScheduler.pending(), s = WsBoardScroll;
      const idle = s.ready() && !s.active() && !s.scrolling() && !s.keeping() &&
        !p.reads && !p.writes && !p.postReads && !p.trailingWrites && !p.frame && !p.holds && !p.flushing;
      window.quietFrames = idle ? window.quietFrames + 1 : 0;
      return window.quietFrames >= 3;
    });
  }
  const measure = () => page.evaluate(() => probe.read(() => {
    const col = document.querySelector('#bcol'), s = WsBoardScroll, stats = __wsBoardJsonStats;
    const pill = document.querySelector('.wb-oq-bot button.oq-unread');
    const row = document.getElementById(probe.id);
    const mid = probe.mid(), anchor = s.captureReading(col), point = anchor?.chain[0];
    return {
      id: row?.id, y: row?.getBoundingClientRect().top - mid,
      centered: !!point && !!row?.contains(point.node),
      line: point && point.node.getBoundingClientRect().top + point.offset,
      mid, free: s.free(),
      top: col.scrollTop, max: col.scrollHeight - col.clientHeight, model: s.model().maxScroll(),
      unread: wbPill.unread, label: pill?.getClientRects().length ? pill.textContent : '',
      pending: WsBoardState().pending, badge: !!document.querySelector('.oq-updates,.oq-pull,[data-board-held]'), active: s.active(), keeping: !!s.keeping(), state: s.state(),
      starts: probe.starts, commits: probe.commits, smooth: probe.smooth,
      deltas: stats.deltas, patched: stats.patched, fallback: stats.fallback, slow: stats.slow,
    };
  }));
  async function update(op, count) {
    const before = await measure();
    await publish(op);
    await page.waitForFunction(n => probe.commits.length > n, before.starts);
    await settled();
    const after = await measure();
    console.log(legacy ? 'legacy' : 'json', op, JSON.stringify(after), 'drift', after.y - before.y);
    assert.equal(after.starts - before.starts, 1, 'single board capture including fallback');
    assert.deepEqual(after.commits.slice(before.starts).map(c => c.arrivals), [count]);
    assert.equal(after.deltas - before.deltas, legacy ? 0 : 1);
    assert.deepEqual(after.pending, []);
    assert.equal(after.badge, false);
    assert.equal(after.keeping || after.active, false);
    assert(Math.abs(after.max - after.model) <= 1);
    return after;
  }
  try {
    if (legacy) {
      await publish('anchor');
      await tab.goto(base);
      await tab.evaluate(() => localStorage.setItem('ws.boardJson', '0'));
    }
    await tab.goto(base + '/s/boardsession');
    const host = tab.locator('iframe.sframe.on');
    await host.waitFor();
    page = await (await host.elementHandle()).contentFrame();
    await page.waitForFunction(legacy => window.WsBoardAnchor?.select &&
      (legacy || window.__wsBoardJsonStats?.snapshots === 1), legacy);
    const alpha = page.locator('section.topic[data-topic="alpha"]');
    await alpha.evaluate(n => WsBoardAnchor.select(n, { smooth: false }));
    console.log('session', await page.evaluate(() => [document.body.className, WsBoardScroll.state(), document.getElementById('bcol').clientHeight, !!window.wbPill?.tail]));
    const frame = alpha.locator('#p1 iframe.doc-frame');
    await frame.waitFor();
    const panel = await (await frame.elementHandle()).contentFrame();
    await panel.getByText('Reading notes.').waitFor();
    await settled();
    assert.equal(sockets.includes(true), !legacy);
    assert(sockets.length > 0);
    const row = alpha.locator('.wb-entry').filter({ hasText: 'Reading row 06.' });
    await row.waitFor();
    await row.evaluate(async el => {
      const col = document.querySelector('#bcol'), s = WsBoardScroll;
      const begin = s.beginUpdate, commit = s.commitUpdate, scroll = col.scrollTo;
      const probe = window.probe = { id: el.id, starts: 0, commits: [], smooth: [] };
      probe.read = fn => new Promise((resolve, reject) => wsReadPhase(() => {
        try { resolve(fn()); } catch (error) { reject(error); }
      }));
      // Independently measure the toolbar, reply and any stuck topic footer
      // (an open-question bar or a latest-message footer).
      // The board leaves 6px at each edge and 14px around the reply.
      probe.mid = () => {
        const r = col.getBoundingClientRect(), toolbar = WsCards.toolbar();
        const face = toolbar.firstElementChild || toolbar;
        const reply = col.querySelector('#r-board > .reply')?.getBoundingClientRect().height;
        const top = r.top + col.clientTop + parseFloat(getComputedStyle(col).paddingTop) + face.getBoundingClientRect().height + 6;
        const bottom = r.bottom - 6 - (reply ? reply + 14 : 0) - wbAskPager.dockReserve();
        return (top + bottom) / 2;
      };
      s.beginUpdate = function(reason) {
        if (reason === 'board') probe.starts++;
        return begin.apply(this, arguments);
      };
      s.commitUpdate = function(token) {
        if (token?.reason === 'board') {
          probe.commits.push({ arrivals: token.arrivals });
          // The board has applied the WS patch, but its scheduled scroll
          // correction has not run. Inject the competing gesture now.
          if (probe.interrupt === 'wheel') {
            col.dispatchEvent(new WheelEvent('wheel', { deltaY: -110, bubbles: true }));
            col.scrollTop = probe.target;
          } else if (probe.interrupt === 'drag') {
            col.dispatchEvent(new PointerEvent('pointerdown', { pointerId: 42, bubbles: true }));
            probe.dragged = s.drag({ on: true, id: 42, scr: col }, -110);
            col.dispatchEvent(new PointerEvent('pointerup', { pointerId: 42, bubbles: true }));
          }
          probe.interrupt = null;
        }
        return commit.apply(this, arguments);
      };
      col.scrollTo = function(options) {
        if (options.behavior === 'smooth') probe.smooth.push(options.top);
        return scroll.apply(this, arguments);
      };
      const target = await probe.read(() => {
        const box = el.getBoundingClientRect();
        return col.scrollTop + box.top + box.height / 2 - probe.mid();
      });
      wsWritePhase(() => { col.scrollTop = target; });
    });
    await settled();
    const initial = await measure();
    console.log('reading', JSON.stringify(initial));
    assert(initial.id && initial.y < 0 && initial.top > 0 && initial.max - initial.top > 300);
    const history = (result, unread) => {
      assert.equal(result.id, initial.id);
      assert(result.free && result.centered, 'the reading row straddles the free board center');
      assert(Math.abs(result.line - result.mid) <= 1, 'captured line excludes fixed bars');
      assert(Math.abs(result.y - initial.y) <= 1, 'reading row drifted ' + (result.y - initial.y) + 'px');
      assert.equal(result.unread, unread);
      assert.equal(Number(result.label.match(/\d+/)?.[0] || 0), unread);
      assert.deepEqual(result.smooth, []);
    };
    history(initial, 0);
    const grown = await update('anchor-grow', 1);
    history(grown, 1);
    assert.equal(await page.locator('section.topic[data-topic="beta"] .wb-entry').filter({hasText: 'Expanded above.'}).count(), 1);
    assert(grown.top > initial.top + 30, 'mutation above the row required compensation');
    assert.equal(grown.patched - initial.patched, legacy ? 0 : 1);

    const oldHeight = await frame.evaluate(n => n.offsetHeight);
    // An off-screen document suspends its own size observer. Deliver the
    // late height from its real browsing context through the host bridge.
    const current = await (await frame.elementHandle()).contentFrame();
    await current.evaluate(height => {
      const docKey = document.querySelector('meta[name="wb-doc-key"]').content;
      parent.postMessage({ wbDoc: 'height', docKey, height }, '*');
    }, oldHeight + 154);
    await page.waitForFunction(h => document.querySelector('#p1 iframe').offsetHeight === h, oldHeight + 154);
    await settled();
    const resized = await measure();
    console.log('late panel', resized.top - grown.top, 'drift', resized.y - initial.y);
    history(resized, 1);
    assert(resized.top > grown.top + 50);
    const burst = await update('anchor-burst', 2);
    history(burst, 3);
    assert(burst.max > resized.max && Math.abs(burst.top - resized.top) <= 1, 'append below the line extends only the tail');
    if (!legacy) {
      assert.equal(burst.slow, 0);
      const order = await update('anchor-reorder', 0);
      history(order, 3);
      assert(order.top < burst.top - 30);
      assert.equal(await page.locator('#r-board > section.topic').first().getAttribute('data-topic'), 'alpha');
      history(await update('anchor-reorder', 0), 3);
      // A missing keyed surface requires a resync. Return the missing
      // header on the failure signal, as in the rich-board recovery fixture.
      await page.evaluate(() => {
        const beta = document.querySelector('section.topic[data-topic="beta"]');
        const header = beta.querySelector(':scope > .tophead');
        header.remove();
        const report = console.error;
        console.error = function(...args) {
          report.apply(this, args);
          if (!__wsBoardJsonStats.fallback) return;
          console.error = report;
          beta.prepend(header);
        };
      });
      await settled();
      const previous = await measure();
      await publish('anchor-mixed');
      await page.waitForFunction(() => ['alpha', 'beta'].every(name =>
        document.querySelector('section.topic[data-topic="' + name + '"] > .tophead')?.textContent.includes('Revised ' + name)));
      await settled();
      const mixed = await measure();
      history(mixed, 3);
      assert.deepEqual([mixed.slow - previous.slow, mixed.fallback - previous.fallback], [0, 1]);
      assert.equal(mixed.deltas - previous.deltas, 1);
      assert.deepEqual(mixed.pending, []);
      assert.equal(mixed.badge, false);
      if (shots) await tab.screenshot({ path: path.join(shots, 'board-history-unread.png') });
    }
    // Unified bottom capsule: the new-arrival segment shares the single 28px
    // row with the below-fold question segments, separated by a divider. An
    // ask-free runway topic leads the board, so at the top beta's asks and
    // their open-question jump bar (pill-pager.js) sit wholly below the fold
    // and that bar is not stuck. Runway's own latest-message footer is stuck
    // there instead, and its height is the board's bottom reserve.
    await publish('anchor-runway');
    await page.waitForFunction(() => document.querySelector('#r-board > section.topic')?.getAttribute('data-topic') === 'runway');
    await settled();
    await page.evaluate(() => { document.querySelector('#bcol').scrollTop = 0; });
    await settled();
    await page.waitForFunction(() => {
      const p = document.querySelector('.wb-oq-bot .oq-pill');
      return !!p && p.getAnimations({ subtree: true }).every(a => a.playState !== 'running');
    });
    const probeCapsule = () => page.evaluate(() => {
      const wrap = document.querySelector('.wb-oq-bot');
      const pill = wrap?.querySelector('.oq-pill');
      const unread = pill?.querySelector('.oq-unread');
      const divider = pill?.querySelector('.oq-div');
      const arrow = pill?.querySelector('.oq-arr');
      const unreadArr = pill?.querySelector('.oq-unread-arr');
      const unreadLbl = pill?.querySelector('.oq-unread-label');
      const col = document.querySelector('#bcol');
      const bar = document.querySelector('section.topic[data-topic="beta"] > .wb-pg-bar');
      const rect = el => {
        if (!el || el.hidden) return null;
        const r = el.getBoundingClientRect();
        return { x: r.x, y: r.y, w: r.width, h: r.height, right: r.right, bottom: r.bottom, mid: r.y + r.height / 2 };
      };
      const visible = el => !!rect(el) && el.getClientRects().length > 0;
      const px = name => parseFloat(col.style.getPropertyValue(name));
      const reply = col.querySelector('#r-board > .reply')?.getBoundingClientRect().height || 0;
      return {
        wrapVisibility: wrap ? getComputedStyle(wrap).visibility : '',
        pill: rect(pill),
        pillVisible: visible(pill),
        unread: rect(unread),
        unreadText: visible(unread) ? unread.textContent : '',
        unreadArrow: rect(unreadArr),
        unreadArrowVisible: visible(unreadArr),
        unreadLabel: rect(unreadLbl),
        unreadLabelVisible: visible(unreadLbl),
        divider: rect(divider),
        dividerVisible: visible(divider),
        arrow: rect(arrow),
        arrowVisible: visible(arrow),
        segments: [...(pill?.querySelectorAll('.oq-seg') || [])].filter(visible).map(seg => ({ k: seg.dataset.k, text: seg.textContent, rect: rect(seg) })),
        directSibling: !!document.querySelector('.wb-oq-bot > .oq-unread'),
        bar: rect(bar),
        barNext: !!bar && bar.nextElementSibling === document.querySelector('section.topic[data-topic="beta"] > .wb-asks'),
        stuck: !!bar && bar.hasAttribute('data-wb-pg-stuck'),
        pgBot: bar ? parseFloat(bar.style.getPropertyValue('--wb-pg-bot')) || 0 : 0,
        free: col.hasAttribute('data-board-free'),
        // A residency collapse/hydrate must never leave a bar its pager does not own.
        betaBars: document.querySelectorAll('section.topic[data-topic="beta"] > .wb-pg-bar').length,
        unowned: [...document.querySelectorAll('.wb-pg-bar')].filter(b => !wbAskPager.bars.some(r => r.bar === b)).length,
        col: rect(col),
        // The scrollport's bottom edge (the bar's sticky line before the reply clearance).
        port: col.getBoundingClientRect().top + col.clientTop + col.clientHeight,
        reserve: wbAskPager.dockReserve(),
        bars: wbAskPager.bars.filter(r => !r.stopped).map(r => ({ topic: r.topic.dataset.topic, stuck: r.stuck, height: r.height, board: !r.root || r.root.id === 'bcol' })),
        usable: px('--board-usable'),
        // --board-usable = h - toolbar - (6 + reply clearance + dock): the dock term is what remains.
        dockTerm: px('--board-h') - px('--board-toolbar') - px('--board-usable') - 6 - (reply ? reply + 14 : 0),
      };
    });
    const capsule = await probeCapsule();
    console.log('capsule jump bar', JSON.stringify({ bar: capsule.bar, stuck: capsule.stuck, bars: capsule.bars, reserve: capsule.reserve, free: capsule.free }));
    // The fixture board lays out in free mode (absolute topics), the
    // sticky path the residency collapse/hydrate guard below covers.
    assert.equal(capsule.free, true, 'the fixture board is in free mode');
    const unreadNow = await page.evaluate(() => wbPill.unread);
    assert(unreadNow > 0, 'unread arrivals present before capsule geometry probe');
    assert.equal(capsule.pillVisible, true, 'bottom capsule visible with unread arrivals and below-fold questions');
    assert.equal(capsule.pill.h, 28, 'bottom capsule retains one 28px row');
    assert.equal(capsule.directSibling, false, 'unread control is integrated, not a floating sibling');
    assert.equal(capsule.unread.h, 22, 'unread segment fills the 28px capsule content row');
    assert.match(capsule.unreadText, new RegExp('^↓\\s*new items ' + unreadNow + '$'), 'dedicated new-arrivals copy with separate arrow');
    assert.equal(capsule.unreadArrowVisible, true, 'unread arrow renders as its own span');
    assert.equal(capsule.unreadLabelVisible, true, 'unread label renders as its own span');
    assert(capsule.unreadLabel.x - capsule.unreadArrow.right >= 3, 'unread arrow and label separated by the 4px gap');
    assert.equal(capsule.dividerVisible, true, 'subtle divider separates unread and question segments');
    assert.equal(capsule.divider.w, 1);
    assert.equal(capsule.divider.h, 14);
    assert.equal(capsule.arrowVisible, false, 'question arrow yields to the unread segment arrow');
    assert(capsule.segments.map(s => s.k).includes('open'), 'below-fold open question segment visible');
    assert(capsule.segments.map(s => s.k).includes('held'), 'below-fold held question segment visible');
    assert(capsule.divider.x >= capsule.unread.right - 0.5 && capsule.divider.right <= capsule.segments[0].rect.x + 0.5, 'divider sits between unread and question segments');
    for (const part of [capsule.unread, ...capsule.segments.map(s => s.rect)]) {
      assert(Math.abs(part.mid - capsule.pill.mid) <= 0.6, 'capsule parts share one row');
      assert(part.y >= capsule.pill.y - 0.5 && part.bottom <= capsule.pill.bottom + 0.5, 'capsule part stays inside 28px row');
    }
    // Beta's bar is bound right before its asks but off screen: below the
    // fold, or zero-size while its topic sits outside the rendered window.
    assert(capsule.bar && capsule.barNext, 'beta\'s jump bar sits right before its asks: ' + JSON.stringify(capsule.bar));
    assert(capsule.bar.h === 0 || capsule.bar.y >= capsule.col.bottom, 'beta\'s jump bar is off screen: ' + JSON.stringify(capsule.bar));
    assert.equal(capsule.stuck, false, 'an off-screen jump bar is not stuck');
    assert.deepEqual(capsule.bars.filter(b => b.stuck).map(b => [b.topic, b.board]), [['runway', true]], 'only runway\'s footer is stuck on the board: ' + JSON.stringify(capsule.bars));
    assert(Math.abs(capsule.bars.find(b => b.stuck).height - 36) <= 0.5, 'a 36px latest-message footer: ' + JSON.stringify(capsule.bars));
    assert(Math.abs(capsule.reserve - 36) <= 0.5, 'runway\'s stuck footer alone sets the bottom reserve: ' + JSON.stringify([capsule.reserve, capsule.bars]));
    assert(capsule.usable > 0, 'bounded board publishes its usable height');
    if (shots) {
      await tab.screenshot({ path: path.join(shots, 'board-bottom-capsule-merged.png') });
      await page.locator('.wb-oq-bot .oq-pill').screenshot({ path: path.join(shots, 'board-bottom-capsule-pill.png') });
    }

    // Overview suppresses the whole shared capsule; leaving restores it.
    await page.evaluate(() => document.documentElement.setAttribute('data-overview', ''));
    await page.waitForFunction(() => getComputedStyle(document.querySelector('.wb-oq-bot')).visibility === 'hidden');
    assert.equal(await page.locator('.wb-oq-bot .oq-pill').isVisible(), false, 'overview suppresses the merged bottom capsule');
    await page.evaluate(() => document.documentElement.removeAttribute('data-overview'));
    await page.waitForFunction(() => getComputedStyle(document.querySelector('.wb-oq-bot')).visibility === 'visible');
    assert.equal(await page.locator('.wb-oq-bot .oq-pill').isVisible(), true, 'leaving overview restores the merged bottom capsule');

    // Reduced motion keeps the capsule readable and clickable with no motion.
    await tab.emulateMedia({ reducedMotion: 'reduce' });
    await page.waitForFunction(() => matchMedia('(prefers-reduced-motion: reduce)').matches);
    await settled();
    const reduced = await page.evaluate(() => {
      const pill = document.querySelector('.wb-oq-bot .oq-pill');
      const seg = pill?.querySelector('.oq-seg[data-k="open"]');
      const unread = pill?.querySelector('.oq-unread');
      return {
        visible: !!pill && !pill.hidden && pill.getClientRects().length > 0,
        running: pill ? pill.getAnimations({ subtree: true }).filter(a => a.playState === 'running').length : -1,
        pillTransition: getComputedStyle(pill).transitionDuration,
        unreadTransition: getComputedStyle(unread).transitionDuration,
        segText: seg && !seg.hidden ? seg.textContent : '',
        unreadText: unread && !unread.hidden ? unread.textContent : '',
        segRect: seg ? { w: seg.getBoundingClientRect().width, h: seg.getBoundingClientRect().height } : null,
      };
    });
    assert.equal(reduced.visible, true, 'reduced-motion capsule remains visible');
    assert.equal(reduced.running, 0, 'reduced-motion capsule has no running animations');
    assert.equal(reduced.pillTransition, '0s');
    assert.equal(reduced.unreadTransition, '0s');
    assert(reduced.segText.includes('open') && reduced.segRect.w > 0 && reduced.segRect.h === 22, 'reduced-motion question segment is readable');
    assert(reduced.unreadText.includes('new items ' + unreadNow), 'reduced-motion unread segment is readable');
    async function waitLanded(selector) {
      await page.waitForFunction(sel => {
        const el = document.querySelector(sel), col = document.querySelector('#bcol');
        if (!el || !col) return false;
        const r = el.getBoundingClientRect(), cr = col.getBoundingClientRect();
        return r.height > 0 && r.bottom > cr.top && r.top < cr.bottom;
      }, selector);
    }
    await page.locator('.wb-oq-bot .oq-seg[data-k="open"]').click();
    await waitLanded('#item-1');
    await settled();
    assert.equal(await page.evaluate(() => wbPill.unread), unreadNow, 'question segment click preserves unread count');
    await tab.emulateMedia({ reducedMotion: 'no-preference' });
    await page.waitForFunction(() => !matchMedia('(prefers-reduced-motion: reduce)').matches);
    await settled();

    // Beta's head at the top: its body fills the board, so its jump bar
    // takes over the stuck footer slot from runway's latest-message footer.
    // It sticks to the board's scrollport bottom above the reply clearance,
    // the capsule rides above it, and its 36px height is the anchor's bottom
    // reserve.
    await page.evaluate(() => {
      const col = document.querySelector('#bcol'), t = document.querySelector('section.topic[data-topic="beta"]');
      col.scrollTop += t.getBoundingClientRect().top - col.getBoundingClientRect().top;
    });
    await settled();
    await page.waitForFunction(() => {
      const bar = document.querySelector('section.topic[data-topic="beta"] > .wb-pg-bar[data-wb-pg-stuck]');
      if (!bar) return false;
      const r = bar.getBoundingClientRect(), col = document.querySelector('#bcol');
      const line = col.getBoundingClientRect().top + col.clientTop + col.clientHeight - (parseFloat(bar.style.getPropertyValue('--wb-pg-bot')) || 0);
      return Math.abs(r.bottom - line) <= 1.5 && wbAskPager.dockReserve() > 0;
    });
    await settled();
    await page.waitForFunction(() => {
      const bar = document.querySelector('section.topic[data-topic="beta"] > .wb-pg-bar'), pill = document.querySelector('.wb-oq-bot .oq-pill');
      return !!pill && !pill.hidden && pill.getClientRects().length > 0 && pill.getBoundingClientRect().bottom <= bar.getBoundingClientRect().top + 0.5;
    });
    const stuck = await probeCapsule();
    console.log('stuck jump bar', JSON.stringify({ bar: stuck.bar, port: stuck.port, pgBot: stuck.pgBot, pill: stuck.pill, reserve: stuck.reserve, bars: stuck.bars, free: stuck.free }));
    assert.equal(stuck.free, true, 'the board stays in free mode while the bar sticks');
    assert.deepEqual([stuck.betaBars, stuck.unowned], [1, 0], 'one owned jump bar per open-ask stack (no hydrated clone)');
    assert(stuck.bar && stuck.stuck, 'the jump bar sticks at the bottom while beta\'s body is read');
    assert(Math.abs(stuck.bar.h - 36) <= 0.5, 'a 36px jump bar: ' + stuck.bar.h);
    assert(Math.abs(stuck.bar.bottom - (stuck.port - stuck.pgBot)) <= 1.5, 'the bar sticks to the board scrollport bottom above the reply clearance: ' + JSON.stringify([stuck.bar, stuck.port, stuck.pgBot]));
    // Beta's asks sit below the fold behind the stuck bar, so the capsule
    // shows them and rides above the bar.
    assert.equal(stuck.pillVisible, true, 'the capsule shows the asks below the stuck bar');
    assert(stuck.segments.map(s => s.k).includes('open'), 'the capsule names the below-fold open question: ' + JSON.stringify(stuck.segments));
    assert(stuck.pill.bottom <= stuck.bar.y + 0.5, 'the capsule sits above the stuck bar: ' + JSON.stringify([stuck.pill, stuck.bar]));
    assert.deepEqual(stuck.bars.filter(b => b.stuck), [{ topic: 'beta', stuck: true, height: stuck.bar.h, board: true }], 'one bar stuck on the board scroller');
    assert(Math.abs(stuck.reserve - stuck.bar.h) <= 0.5, 'the stuck bar reserves its height: ' + JSON.stringify([stuck.reserve, stuck.bar.h]));
    for (const state of [capsule, stuck]) {
      assert(Math.abs(state.dockTerm - state.reserve) <= 1, 'the anchor band clears the stuck footer: ' + JSON.stringify([state.dockTerm, state.reserve, state.usable]));
    }
    if (shots) await tab.screenshot({ path: path.join(shots, 'board-bottom-capsule-jump-bar.png') });
    // Maximized, beta is its own scroll sheet even while it holds a jump
    // bar: the bar topic's clip must not override the sheet's overflow, so
    // tall content scrolls and the bar sticks to the sheet's own bottom edge
    // (no reply clearance: only the board scroller carries the reply bar)
    // without reserving the board's bottom edge.
    const betaSel = 'section.topic[data-topic="beta"]';
    await page.evaluate(sel => {
      const t = document.querySelector(sel), pad = document.createElement('div');
      pad.id = 'max-pad'; pad.style.height = '2400px';
      t.insertBefore(pad, t.querySelector(':scope > .wb-asks'));
    }, betaSel);
    assert.equal(await page.locator(betaSel + ' > .tophead .tbar .d-max').count(), 1, 'beta carries its maximize button');
    // The sheet's scroll is under test, not the button's hit target: fire the
    // delegated maximize action the way board-panel-fullscreen-mermaid does.
    await page.locator(betaSel + ' > .tophead .tbar .d-max').dispatchEvent('click');
    await page.waitForFunction(sel => document.querySelector(sel).hasAttribute('data-max'), betaSel);
    const sheet = await page.evaluate(sel => {
      const t = document.querySelector(sel);
      t.scrollTop = 600;
      return { overflow: getComputedStyle(t).overflowY, sh: t.scrollHeight, ch: t.clientHeight, top: t.scrollTop };
    }, betaSel);
    console.log('maximized jump bar sheet', JSON.stringify(sheet));
    assert(sheet.sh > sheet.ch, 'the maximized sheet overflows: ' + JSON.stringify(sheet));
    assert.equal(sheet.overflow, 'auto', 'the maximized sheet stays a scroller while it holds a jump bar');
    assert(sheet.top > 0, 'the maximized sheet scrolls its overflow: ' + JSON.stringify(sheet));
    // The registry records the sheet as the bar's scroller only once it
    // measured there, so this wait cannot pass on the board-time stuck state.
    await page.waitForFunction(sel => {
      const t = document.querySelector(sel), bar = t.querySelector(':scope > .wb-pg-bar[data-wb-pg-stuck]');
      return !!bar && wbAskPager.bars.some(r => r.bar === bar && !r.stopped && r.stuck && r.root === t);
    }, betaSel);
    const sheetBar = await page.evaluate(sel => {
      const t = document.querySelector(sel), bar = t.querySelector(':scope > .wb-pg-bar');
      return {
        pgBot: parseFloat(bar.style.getPropertyValue('--wb-pg-bot')),
        bottom: bar.getBoundingClientRect().bottom,
        sheetBottom: t.getBoundingClientRect().top + t.clientTop + t.clientHeight,
      };
    }, betaSel);
    assert.equal(sheetBar.pgBot, 0, 'a bar in the maximized sheet keeps no reply clearance: ' + JSON.stringify(sheetBar));
    assert(Math.abs(sheetBar.bottom - sheetBar.sheetBottom) <= 1.5, 'the bar sticks to the maximized sheet\'s bottom edge: ' + JSON.stringify(sheetBar));
    const sheetBars = await page.evaluate(() => ({ reserve: wbAskPager.dockReserve(), bars: wbAskPager.bars.filter(r => !r.stopped).map(r => ({ stuck: r.stuck, sheet: !!r.root && r.root.hasAttribute('data-max') })) }));
    assert.deepEqual(sheetBars.bars.filter(b => b.stuck), [{ stuck: true, sheet: true }], 'the bar is stuck to the maximized sheet: ' + JSON.stringify(sheetBars));
    assert.equal(sheetBars.reserve, 0, 'a bar stuck in the maximized sheet reserves nothing on the board');
    await page.locator(betaSel + ' > .tophead .tbar .d-min').dispatchEvent('click');
    await page.waitForFunction(sel => !document.querySelector(sel).hasAttribute('data-max'), betaSel);
    await page.evaluate(() => document.getElementById('max-pad').remove());
    await settled();

    // Return to the top so the held question is below the fold again.
    await page.evaluate(() => { document.querySelector('#bcol').scrollTop = 0; });
    await settled();
    await page.locator('.wb-oq-bot .oq-seg[data-k="held"]').click();
    await waitLanded('#item-2');
    await settled();
    assert.equal(await page.evaluate(() => wbPill.unread), unreadNow, 'held question segment click preserves unread count');

    await page.locator('.wb-oq-bot button.oq-unread').click();
    await settled();
    const bottom = await measure();
    console.log('pill landing', JSON.stringify(bottom));
    assert(Math.abs(bottom.max - bottom.top) <= 1);
    assert.equal(bottom.unread, 0);
    assert.equal(bottom.label, '');
    assert.deepEqual(bottom.smooth, []);
    const live = await update('append', 1);
    assert(live.max > bottom.max && live.top < live.max - 1);
    assert(Math.abs(live.top - bottom.top) <= 1, 'arrival at exact bottom preserves the reading position');
    assert.deepEqual(live.smooth, bottom.smooth);
    assert.equal(live.unread, 1);
    assert.match(live.label, /new items 1$/);
    await page.locator('.wb-oq-bot button.oq-unread').click();
    await settled();
    const jumped = await measure();
    assert(Math.abs(jumped.top - live.max) <= 1 && jumped.unread === 0 && !jumped.label, 'explicit jump reaches the new tail');
    if (!legacy && shots) await tab.screenshot({ path: path.join(shots, 'board-live-tail.png') });
    if (!legacy) {
      for (const gesture of ['wheel', 'drag']) {
        const before = await measure();
        const target = before.top - 110;
        await page.evaluate(args => Object.assign(probe, args), { interrupt: gesture, target });
        const result = await update('anchor-burst', 2);
        assert(Math.abs(before.top - before.max) <= 1, 'the interrupted update began at the tail');
        if (gesture === 'drag') assert.equal(await page.evaluate(() => probe.dragged), true);
        assert(Math.abs(result.top - target) <= 1, gesture + ' lost its chosen position');
        assert.deepEqual(result.smooth, before.smooth, 'interrupted update cannot glide');
        assert.equal(result.unread, 2);
        await page.locator('.wb-oq-bot button.oq-unread').click();
        await settled();
        const landed = await measure();
        assert.equal(landed.unread, 0);
        assert(Math.abs(landed.top - landed.max) <= 1);
      }
    }

    // Guard: with a jump bar stuck at the bottom, no reserve follows a swap
    // to an ask-free board. The drop ordering (teardown reports reaching a
    // dead viewport) is not reproduced in this fixture: here they land after
    // the new board binds.
    await page.evaluate(() => {
      const col = document.querySelector('#bcol'), t = document.querySelector('section.topic[data-topic="beta"]');
      col.scrollTop += t.getBoundingClientRect().top - col.getBoundingClientRect().top;
    });
    await settled();
    await page.waitForFunction(() => wbAskPager.dockReserve() > 0 && !!document.querySelector('section.topic[data-topic="beta"] > .wb-pg-bar[data-wb-pg-stuck]'));
    // A bar click glides to beta's first open question through the board's
    // own navigation; the bar then docks above the asks and stops being
    // stuck (the following topic's footer may take the reserve). It runs
    // after the unread checks: the glide reads arrivals.
    const glides = await page.evaluate(() => probe.smooth.length);
    await page.locator('section.topic[data-topic="beta"] > .wb-pg-bar .wb-pg-t').click();
    await waitLanded('#item-1');
    await settled();
    assert.equal(await page.evaluate(() => document.activeElement && document.activeElement.id), 'item-1', 'the bar click focuses the first open question');
    assert(await page.evaluate(n => probe.smooth.length > n, glides), 'the bar click scrolls smoothly');
    await page.waitForFunction(() => {
      const bar = document.querySelector('section.topic[data-topic="beta"] > .wb-pg-bar'), asks = bar && bar.nextElementSibling;
      return !!bar && !bar.hasAttribute('data-wb-pg-stuck') && Math.abs(bar.getBoundingClientRect().bottom - asks.getBoundingClientRect().top) <= 1 &&
        !wbAskPager.bars.some(r => r.stuck && r.topic.dataset.topic === 'beta');
    });
    // Back to beta's head so the swap below leaves a stuck bar behind.
    await page.evaluate(() => {
      const col = document.querySelector('#bcol'), t = document.querySelector('section.topic[data-topic="beta"]');
      col.scrollTop += t.getBoundingClientRect().top - col.getBoundingClientRect().top;
    });
    await settled();
    await page.waitForFunction(() => wbAskPager.dockReserve() > 0 && !!document.querySelector('section.topic[data-topic="beta"] > .wb-pg-bar[data-wb-pg-stuck]'));
    await tab.evaluate(() => document.querySelector('iframe.sframe.on').contentWindow.postMessage({ wsShell: 'swap', rid: 'livesession', path: '/s/livesession', hash: '', anchor: '' }, location.origin));
    await page.waitForFunction(() => location.pathname === '/s/livesession' && !!document.querySelector('#bcol section.topic[data-topic="calm"]') && !document.querySelector('.wb-asks') && !document.querySelector('.wb-pg-bar'));
    await settled();
    const swapped = await page.evaluate(() => {
      const col = document.querySelector('#bcol'), s = col.style, reply = col.querySelector('.reply');
      return { reserve: wbAskPager.dockReserve(), bars: wbAskPager.bars.length, h: parseFloat(s.getPropertyValue('--board-h')), ins: parseFloat(s.getPropertyValue('--board-toolbar')),
        usable: parseFloat(s.getPropertyValue('--board-usable')), reply: reply ? reply.getBoundingClientRect().height : 0 };
    });
    // --board-usable = h - toolbar - (6 + reply clearance + dock): the dock term is what remains.
    const dockTerm = swapped.h - swapped.ins - swapped.usable - 6 - (swapped.reply ? swapped.reply + 14 : 0);
    console.log('swap reserve', JSON.stringify({ ...swapped, dockTerm }));
    assert.equal(swapped.reserve, 0, 'the swapped-in board has no jump bar reserve');
    assert.equal(swapped.bars, 0, 'no jump bar survives the session swap');
    assert(Math.abs(dockTerm) <= 1, 'no dock reserve survives the session swap: ' + JSON.stringify({ ...swapped, dockTerm }));
    assert.deepEqual(errors, []);
  } catch (error) {
    console.error('anchor diagnostics', { legacy, errors, sockets }, await page?.evaluate(() => ({
      stats: window.__wsBoardJsonStats, state: window.WsBoardScroll?.state(), probe: window.probe,
      topics: [...document.querySelectorAll('section.topic')].map(t => [t.dataset.topic, t.querySelectorAll('.wb-entry').length]),
    })));
    throw error;
  } finally { await tab.close(); }
}

(async () => {
  const browser = await chromium.launch();
  try {
    console.log('Chromium', browser.version());
    await exercise(browser, false);
    await exercise(browser, true);
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
