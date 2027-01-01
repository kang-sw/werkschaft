#!/usr/bin/env node
'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const Module = require('node:module');
const { test } = require('node:test');
const { applyDefaultTimeouts, suiteBudgetMs } = require('../../wstestutil/js/testwait.cjs');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE || 'playwright');

// Reuse P2's production asset/bootstrap fixture without registering its tests.
// P2's assertion body and frozen legacy wait sites remain owned by that suite.
const fixtureFile = path.join(__dirname, 'board-snap-deck-p2.browser.cjs');
const fixtureSource = fs.readFileSync(fixtureFile, 'utf8');
const fixtureEnd = fixtureSource.indexOf("test('Phase 2");
assert.ok(fixtureEnd > 0, 'P2 fixture builders precede its tests');
const fixtureModule = new Module(fixtureFile, module);
fixtureModule.filename = fixtureFile;
fixtureModule.paths = Module._nodeModulePaths(__dirname);
fixtureModule._compile(fixtureSource.slice(0, fixtureEnd) + '\nmodule.exports = { buildFixtureHtml, buildBootstrapScript };', fixtureFile);
const { buildFixtureHtml, buildBootstrapScript } = fixtureModule.exports;

const ROW = '.d-board-dial-fly-row';
const DOT = '.d-board-dial-dot';
const FLY = '.d-board-dial-fly';
const LONG_TITLE = 'An intentionally very long board title that must stay on one line and visibly ellipsize rather than wrapping into the next row';

async function openFixture(browser, { count = 30, height = 900, theme = 'light', items, active = 0, reducedMotion = 'reduce' } = {}) {
  const ctx = await browser.newContext({ viewport: { width: 1280, height }, deviceScaleFactor: 2, hasTouch: true, reducedMotion });
  const page = await ctx.newPage();
  applyDefaultTimeouts(page);
  const errors = [];
  page.on('pageerror', error => errors.push(String(error)));
  const opts = { topicCount: count, gridClass: 'live', layout: 'split' };
  let html = buildFixtureHtml(opts).replace('data-theme="light"', theme === 'default' ? '' : `data-theme="${theme}"`);
  html = html.replace('class="r-board" data-region="board">', 'class="r-board" data-region="board"><button class="closed-more" data-closed-more="12">More closed topics</button>');
  await page.setContent(html, { waitUntil: 'load' });
  await page.evaluate(({ items, longTitle }) => {
    document.querySelectorAll('section.topic').forEach((card, i) => {
      const item = items && items[i];
      card.querySelector('.tname').textContent = item ? item.title : i === 4 ? longTitle : `Topic ${i + 1}`;
      if (item) {
        card.setAttribute('data-state', item.state || '');
        card.setAttribute('data-open-asks', String(!!item.openAsks));

      }
      if (item ? item.state === 'closed' : i === 2) card.classList.add('closed');
    });
    // Count only application rAFs; the bounded observation pump uses the native
    // function and cannot conceal a production requestAnimationFrame loop.
    window.__nativeRAF = window.requestAnimationFrame.bind(window);
    window.__rafRequests = 0;
    window.requestAnimationFrame = callback => { window.__rafRequests++; return window.__nativeRAF(callback); };
    window.__moreClicks = 0;
    document.querySelector('button.closed-more').addEventListener('click', () => window.__moreClicks++);
    window.__fetches = [];
    window.fetch = url => { window.__fetches.push({ url: String(url), stack: new Error().stack }); return Promise.reject(new Error('unexpected fixture fetch')); };
  }, { items, longTitle: LONG_TITLE });
  for (let script of buildBootstrapScript(opts)) {
    // Closed rows are part of this fixture. Persist the toolbar's All filter
    // before mount so it neither removes them nor changes the item ordinals.
    script = script.replace('var mem = { "p2-fixture":', 'var mem = { "p2-fixture.state-filter": "all", "p2-fixture":');
    // Observation seams only: real pointer/keyboard input still drives the dial.
    // mark/scroll model external selection and reading changes during a scrub.
    script = script.replace('window.__dialSync = boardDialSync;', `
      window.__dialSync = boardDialSync;
      window.__legendMark = i => boardDialMark(dialCards[i]);
      window.__legendScroll = boardDialScroll;
      window.__legendBusy = () => dialQueued || dialOpening || !!(dialScrub && dialScrub.raf);
      window.__picks = [];
      var originalPick = anchorPick;
      anchorPick = function (card, keep) {
        window.__picks.push(card.getAttribute('data-topic') || card.getAttribute('data-card'));
        return originalPick(card, keep);
      };
    `);
    await page.addScriptTag({ content: script });
  }
  await page.waitForFunction(n => document.querySelectorAll('#bdial .d-board-dial-dot').length === Math.min(18, n) && !document.getElementById('bdial').hidden, count);
  // The cards toolbar can filter this control during mount. Make its state an
  // explicit fixture input instead of assuming closed-more is initially shown.
  await page.evaluate(() => {
    const more = document.querySelector('button.closed-more');
    more.hidden = false;
    more.removeAttribute('data-state-filtered');
  });
  if (items) await page.evaluate(items => {
    document.querySelectorAll('#r-board > section').forEach((card, i) => {
      if (items[i].type !== 'card') return;
      card.className = 'bcard'; card.removeAttribute('data-topic');
      card.setAttribute('data-card', items[i].id); card.setAttribute('data-kind', items[i].kind);
      card.querySelector('.tophead').className = 'bc-hd'; card.querySelector('.tname').className = 'bc-nm';
    });
    window.WsBoardAnchor.settle();
  }, items);
  if (active) {
    await page.evaluate(i => window.WsBoardAnchor.select(document.querySelectorAll('#r-board > section')[i]), active);
  }
  await settled(page);
  await page.evaluate(() => { window.__expectedDialTitles = window.WsBoardAnchor.cards().map(card => ({ title: card.querySelector('.tname, .bc-nm').textContent, key: card.getAttribute('data-topic') || card.getAttribute('data-card') })); });
  return { ctx, page, errors };
}

async function settled(page) {
  await page.waitForFunction(() => {
    const s = window.wsLayoutScheduler.pending();
    return !window.__legendBusy() && !window.WsBoardAnchor.scrolling() &&
      !s.reads && !s.writes && !s.postReads && !s.trailingWrites && !s.frame && !s.holds && !s.flushing &&
      !document.getElementById('bdial').getAnimations({ subtree: true }).length;
  });
}

async function enter(page, slot) {
  const box = await page.locator('#bdial').boundingBox();
  await page.mouse.move(box.x + box.width - 5, box.y + box.height / 2);
  await page.waitForFunction(() => document.getElementById('bdial').hasAttribute('data-open'));
  await settled(page);
  if (slot !== undefined) {
    const row = await page.locator(ROW).nth(slot).boundingBox();
    const nav = await page.locator('#bdial').boundingBox();
    await page.mouse.move(nav.x + nav.width - 5, row.y + row.height / 2);
    await page.waitForFunction(i => document.querySelectorAll('.d-board-dial-fly-row')[i].hasAttribute('data-hover'), slot);
  }
}

async function leave(page) {
  await page.mouse.move(400, 25);
  await page.waitForFunction(() => !document.getElementById('bdial').hasAttribute('data-open'));
  await settled(page);
}

async function geometry(page, count) {
  const g = await page.evaluate(() => {
    const nav = document.getElementById('bdial'), fly = nav.querySelector('.d-board-dial-fly');
    const box = e => { const r = e.getBoundingClientRect(); return { top: r.top, bottom: r.bottom, height: r.height, cy: r.top + r.height / 2 }; };
    const rows = [...nav.querySelectorAll('.d-board-dial-fly-row')], dots = [...nav.querySelectorAll('.d-board-dial-dot')];
    const overflow = e => ({ x: e.scrollWidth - e.clientWidth, y: e.scrollHeight - e.clientHeight, mode: getComputedStyle(e).overflow });
    return {
      nav: box(nav), tight: nav.hasAttribute('data-tight'), height: window.innerHeight, pane: box(document.getElementById('bcol')), fly: box(fly), toolbar: box(window.WsCards.toolbar()),
      rows: rows.map((row, i) => ({ ...box(row), idx: row.dataset.idx, expectedTitle: window.__expectedDialTitles[+row.dataset.idx].title, dot: box(dots[i]), hit: document.elementFromPoint(dots[i].getBoundingClientRect().left + dots[i].getBoundingClientRect().width / 2, box(dots[i]).cy)?.closest('.d-board-dial-dot') === dots[i], dotIdx: dots[i].dataset.idx, title: row.textContent, label: dots[i].getAttribute('aria-label'), text: box(row.firstChild) })),
      cues: [...nav.querySelectorAll('.d-board-dial-fly-cue')].filter(e => e.textContent && getComputedStyle(e).display !== 'none').map(e => ({ ...box(e), text: e.textContent })),
      overflow: [fly, fly.querySelector('.d-board-dial-fly-rows')].map(overflow),
      decorative: fly.getAttribute('aria-hidden') === 'true' && [fly, ...fly.querySelectorAll('*')].every(e => getComputedStyle(e).pointerEvents === 'none'),
    };
  });
  assert.equal(g.rows.length, Math.min(18, count), JSON.stringify(g));
  assert.equal(g.decorative, true);
  console.log('legend geometry', JSON.stringify({count, pane:g.pane, nav:g.nav, tight:g.tight, toolbar:g.toolbar, first:g.rows[0], last:g.rows.at(-1), cues:g.cues}));
  assert.equal(g.tight, g.height === 100, 'tight mode only in the extreme 100px fixture');
  assert.equal(g.cues.length === 0, g.tight, 'tight mode hides every cue; other panes show footer');
  assert.ok(g.rows[0].top >= g.toolbar.bottom - 0.1, 'first row below toolbar: ' + JSON.stringify(g));
  for (const row of g.rows) {
    assert.ok(row.dot.top >= g.nav.top - 0.1 && row.dot.bottom <= g.nav.bottom + 0.1, 'dot inside nav hit box: ' + JSON.stringify(row));
    assert.equal(row.hit, true, 'dot centre hit-tests to the same dot: ' + JSON.stringify(row));
    assert.equal(row.idx, row.dotIdx);
    assert.equal(row.title, row.label);
    assert.equal(row.title, row.expectedTitle, 'row title matches independent fixture source by ordinal');
    assert.ok(Math.abs(row.cy - row.dot.cy) <= 1, `dot/row alignment: ${JSON.stringify(row)}`);
    for (const bounds of [g.fly, g.pane]) {
      assert.ok(row.top >= bounds.top - 0.1 && row.bottom <= bounds.bottom + 0.1, `row clipped: ${JSON.stringify({ row, bounds })}`);
      assert.ok(row.text.top >= row.top - 0.1 && row.text.bottom <= row.bottom + 0.1, `text clipped: ${JSON.stringify(row)}`);
    }
  }
  for (const cue of g.cues) {
    if (g.rows[0].height > 1.01) assert.ok(cue.top >= g.toolbar.bottom - 0.1, 'cue below toolbar: ' + JSON.stringify({cue, toolbar:g.toolbar}));
    assert.ok(cue.top >= g.pane.top && cue.bottom <= g.pane.bottom, `cue outside pane: ${JSON.stringify(cue)}`);
  }
  for (const overflow of g.overflow) assert.deepEqual(overflow, { x: 0, y: 0, mode: 'hidden' }, 'legend has no scrollable overflow');
  return g;
}

async function indices(page) { return page.locator(ROW).evaluateAll(rows => rows.map(row => +row.dataset.idx)); }

async function idleFrames(page) {
  await settled(page);
  return page.evaluate(() => new Promise(resolve => {
    const before = window.__rafRequests;
    let frames = 0;
    // Bounded frame-count quiescence probe, not an elapsed-time sleep.
    function observe() {
      if (++frames === 12) resolve({ frames, requests: window.__rafRequests - before });
      else window.__nativeRAF(observe);
    }
    window.__nativeRAF(observe);
  }));
}

async function holdFrames(page) {
  await page.evaluate(() => {
    window.__savedRAF = window.requestAnimationFrame;
    window.__savedCancelRAF = window.cancelAnimationFrame;
    window.__heldFrames = new Map();
    let id = 100000;
    window.requestAnimationFrame = callback => { const key = ++id; window.__heldFrames.set(key, callback); return key; };
    window.cancelAnimationFrame = key => window.__heldFrames.delete(key);
  });
}

async function releaseFrames(page) {
  await page.evaluate(() => {
    window.requestAnimationFrame = window.__savedRAF;
    window.cancelAnimationFrame = window.__savedCancelRAF;
    const pending = [...window.__heldFrames.values()];
    window.__heldFrames.clear();
    pending.forEach(fn => window.requestAnimationFrame(fn));
  });
}

async function capture(page, name) {
  if (!process.env.WS_DIAL_SHOTS_DIR) return;
  fs.mkdirSync(process.env.WS_DIAL_SHOTS_DIR, { recursive: true });
  await page.screenshot({ path: path.join(process.env.WS_DIAL_SHOTS_DIR, `${name}.png`) });
}

module.exports = { openFixture, enter, settled, capture };

if (require.main === module) test('Option A board dial legend: browser contracts', { timeout: suiteBudgetMs() }, async t => {
  const browser = await chromium.launch({ headless: true });
  async function fixture(options, body) {
    const f = await openFixture(browser, options);
    try { await body(f.page); assert.deepEqual(f.errors, [], 'no page errors'); }
    catch (error) { console.error(error); throw error; }
    finally { await f.ctx.close(); }
  }
  try {
    if (process.env.WS_DIAL_SHOTS_DIR) {
      const sandbox = {window:{}};
      require('node:vm').runInNewContext(fs.readFileSync(path.resolve(__dirname, '../../../../ai-docs/assets/mockups/270101/wb-board-dial-hover/fixtures.js'), 'utf8'), sandbox);
      for (const theme of ['dark', 'light']) await fixture({count:24, items:sandbox.window.__WB_FIXTURES.items, active:11, theme}, async page => {
        await enter(page, 6); await capture(page, `legend-${theme}`);
      });
    }
    for (const theme of ['light', 'dark', 'default']) await t.test(`${theme}: resolved Option A styles, footer clearance and stable obstacle`, () => fixture({ theme }, async page => {
      const rest = await page.evaluate(() => {
        const r = document.getElementById('bdial').getBoundingClientRect(), c = getComputedStyle(document.getElementById('bcol'));
        return { top: r.top, bottom: r.bottom, height: r.height, padding: [c.paddingTop, c.paddingRight, c.paddingBottom, c.paddingLeft] };
      });
      await enter(page, 5);
      const g = await geometry(page, 30);
      const [down, more] = await page.locator(`${FLY} .down, ${FLY} .more`).evaluateAll(nodes => nodes.map(e => { const r = e.getBoundingClientRect(); return { top: r.top, bottom: r.bottom }; }));
      assert.ok(g.rows.at(-1).bottom <= down.top && down.bottom <= more.top, JSON.stringify({ last: g.rows.at(-1), down, more }));
      const styles = await page.evaluate(() => {
        const nav = document.getElementById('bdial'), r = nav.getBoundingClientRect(), col = getComputedStyle(document.getElementById('bcol'));
        const rows = [...nav.querySelectorAll('.d-board-dial-fly-row')];
        const style = e => { const c = getComputedStyle(e); return { opacity: +c.opacity, weight: c.fontWeight, italic: c.fontStyle }; };
        const hover = nav.querySelector('.d-board-dial-fly-row[data-hover]');
        const title = rows[4].firstChild, titleStyle = getComputedStyle(title);
        const mist = nav.querySelector('.d-board-dial-fly-mist'), mr = mist.getBoundingClientRect(), footer = nav.querySelector('.more').getBoundingClientRect();
        return {
          obstacle: { top: r.top, bottom: r.bottom, height: r.height, padding: [col.paddingTop, col.paddingRight, col.paddingBottom, col.paddingLeft] },
          ambient: style(rows[1]), active: style(nav.querySelector('.d-board-dial-fly-row[aria-current]')), hover: style(hover), closed: style(rows[2]), hairline: getComputedStyle(hover, '::after').width,
          ellipsis: [titleStyle.textOverflow, titleStyle.whiteSpace, titleStyle.overflow, title.scrollWidth > title.clientWidth],
          mist: { mask: getComputedStyle(mist).maskImage, background: getComputedStyle(mist).backgroundImage, top: mr.top, bottom: mr.bottom, footerTop: footer.top, footerBottom: footer.bottom, centre: mr.top + mr.height / 2, band: parseFloat(nav.style.getPropertyValue('--dial-band')) },
          mask: getComputedStyle(nav.querySelector('.d-board-dial-mask')).maskImage,
          icons: [...nav.querySelectorAll('.d-board-dial-ic')].every(e => getComputedStyle(e).display !== 'none'),
          legacy: [...document.querySelectorAll('.d-board-dial-tip')].every(e => e.hidden || getComputedStyle(e).display === 'none'),
        };
      });
      assert.deepEqual(styles.obstacle, rest, 'opening preserves top/bottom/height and every #bcol padding');
      assert.deepEqual(styles.ambient, { opacity: theme === 'light' ? 0.46 : 0.42, weight: '500', italic: 'normal' });
      assert.equal(styles.active.opacity, 0.82); assert.equal(styles.active.weight, '700');
      assert.equal(styles.hover.opacity, 0.97); assert.equal(styles.hover.weight, '700'); assert.equal(styles.hairline, '10px');
      assert.equal(styles.closed.italic, 'italic');
      assert.deepEqual(styles.ellipsis, ['ellipsis', 'nowrap', 'hidden', true]);
      assert.equal(styles.mask, 'none'); assert.equal(styles.icons, true); assert.equal(styles.legacy, true);
      // Inspect the resolved mask's opaque stops and the footer coordinates;
      // the veil gradient itself is translucent by design, its vertical mask is not.
      const stops = [...styles.mist.mask.matchAll(/rgb\(0, 0, 0\) calc\(50% ([+-]) ([\d.]+)px\)/g)];
      assert.equal(stops.length, 2, 'resolved mask has two opaque black stops');
      const opaqueTop = styles.mist.centre - Number(stops[0][2]);
      const opaqueBottom = styles.mist.centre + Number(stops[1][2]);
      assert.equal(stops[0][1], '-'); assert.equal(stops[1][1], '+');
      for (const box of [g.rows[0], g.rows.at(-1), down, more, ...g.cues]) assert.ok(box.top >= opaqueTop && box.bottom <= opaqueBottom, 'rows/cues inside actual resolved opaque mask: ' + JSON.stringify({box, opaqueTop, opaqueBottom, mask:styles.mist.mask}));
      assert.match(styles.mist.background, /200px/); assert.match(styles.mist.background, /270px/);
      assert.deepEqual(await idleFrames(page), { frames: 12, requests: 0 }, 'open dial is idle');
      await leave(page);
      assert.deepEqual(await idleFrames(page), { frames: 12, requests: 0 }, 'closed dial is idle');
    }));

    for (const count of [6, 18, 42]) await t.test(`${count} items: first/middle/last windows`, () => fixture({ count }, async page => {
      await enter(page);
      // Use real keyboard navigation to move the window to both ends and middle.
      await page.mouse.click(...await page.locator('#bdial').evaluate(e => { const r = e.getBoundingClientRect(); return [r.right - 5, r.top + r.height / 2]; }));
      for (const [key, steps, expectedStart] of [['Home', 0, 0], ['ArrowDown', Math.floor(count / 2), Math.max(0, Math.min(count - 18, Math.floor(count / 2) - 9))], ['End', 0, Math.max(0, count - 18)]]) {
        if (steps) for (let i = 0; i < steps; i++) await page.keyboard.press(key);
        else await page.keyboard.press(key);
        await settled(page);
        const g = await geometry(page, count);
        assert.equal(+g.rows[0].idx, expectedStart);
        assert.equal(await page.locator(`${FLY} .up`).textContent(), expectedStart ? `▲ ${expectedStart}` : '');
        const below = count - expectedStart - Math.min(18, count);
        assert.equal(await page.locator(`${FLY} .down`).textContent(), below ? `▼ ${below}` : '');
      }
    }));

    for (const height of [400, 300, 240, 160, 100]) for (const count of [12, 30]) await t.test(`short pane ${height}px / ${count} items`, () => fixture({ count, height }, async page => {
      await enter(page);
      await geometry(page, count);
      if (height === 160 && count === 30) await capture(page, 'legend-short');
    }));

    await t.test('hover Escape/re-entry, keyboard focus-visible, mouse focus does not trap', () => fixture({}, async page => {
      await enter(page, 5);
      assert.equal(await page.locator('#bdial').evaluate(e => e.contains(document.activeElement)), false, 'hover-only activation');
      await page.keyboard.press('Escape');
      await page.waitForFunction(() => !document.getElementById('bdial').hasAttribute('data-open'));
      await leave(page); await enter(page, 5);
      const p = await page.locator(`${DOT}`).nth(5).boundingBox();
      await page.mouse.click(p.x + p.width / 2, p.y + p.height / 2);
      assert.equal(await page.locator('#bdial').evaluate(e => e.contains(document.activeElement) && !document.activeElement.matches(':focus-visible')), true);
      await leave(page);
      assert.equal(await page.locator('#bdial').evaluate(e => e.contains(document.activeElement)), true, 'mouse focus stays after close');
      await page.keyboard.press('Tab');
      await page.waitForFunction(() => !!document.querySelector('#bdial .d-board-dial-dot:focus-visible') && document.getElementById('bdial').hasAttribute('data-open'));
      await page.keyboard.press('Escape');
      await page.waitForFunction(() => !document.getElementById('bdial').hasAttribute('data-open'));
      await page.keyboard.press('ArrowDown');
      await page.waitForFunction(() => document.getElementById('bdial').hasAttribute('data-open'));
    }));

    for (const cancel of [false, true]) await t.test(`captured drag outside dial until ${cancel ? 'pointercancel' : 'pointerup'}`, () => fixture({ count: 42 }, async page => {
      await enter(page, 6);
      const before = await indices(page), box = await page.locator('#bdial').boundingBox();
      const x = box.x + box.width - 5, y = box.y + box.height / 2;
      await page.mouse.move(x, y); await page.mouse.down(); await page.mouse.move(x, y + 50);
      await page.waitForFunction(() => document.getElementById('bdial').hasAttribute('data-scrub'));
      await page.mouse.move(x - 200, y + 70);
      assert.equal(await page.locator('#bdial').getAttribute('data-open'), '1');
      assert.deepEqual(await indices(page), before, 'drag window stays frozen outside the hit box');
      if (cancel) {
        // CDP touch cancellation is a real browser pointercancel, unlike dispatchEvent.
        await page.mouse.up();
        await enter(page, 6);
        const cdp = await page.context().newCDPSession(page);
        await cdp.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: [{ x, y }] });
        await cdp.send('Input.dispatchTouchEvent', { type: 'touchMove', touchPoints: [{ x: x - 200, y: y + 70 }] });
        await page.waitForFunction(() => document.getElementById('bdial').hasAttribute('data-scrub'));
        assert.equal(await page.locator('#bdial').getAttribute('data-open'), '1');
        const picks = await page.evaluate(() => window.__picks.length);
        await cdp.send('Input.dispatchTouchEvent', { type: 'touchCancel', touchPoints: [] });
        assert.equal(await page.evaluate(() => window.__picks.length), picks, 'cancel adds no commit');
        await cdp.detach();
      } else await page.mouse.up();
      await page.waitForFunction(() => !document.getElementById('bdial').hasAttribute('data-open') && !document.getElementById('bdial').hasAttribute('data-scrub'));
    }));

    for (const count of [18, 42]) await t.test(`fresh touch geometry and clamped pitch / ${count} items, final move before a frame`, () => fixture({ count, height: 160 }, async page => {
      const nav = await page.locator('#bdial').boundingBox(), x = nav.x + nav.width - 5, cy = nav.y + nav.height / 2;
      const cdp = await page.context().newCDPSession(page);
      await holdFrames(page);
      await cdp.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: [{ x, y: cy - 30 }] });
      await cdp.send('Input.dispatchTouchEvent', { type: 'touchMove', touchPoints: [{ x, y: cy + 24 }] });
      assert.equal(await page.evaluate(() => window.__picks.length), 0, 'no opening/scrub frame has run');
      // End before the queued frame: pointerup must synchronously resolve the
      // latest input through fresh open geometry, not stale resting centers.
      await cdp.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] });
      const picked = await page.evaluate(() => window.__picks.slice());
      assert.equal(picked.length, 1, 'exactly one selection before any queued frame');
      await releaseFrames(page);
      await enter(page);
      const agreement = await page.evaluate(y => {
        const rows = [...document.querySelectorAll('.d-board-dial-fly-row')];
        const row = rows.find(e => { const r = e.getBoundingClientRect(); return r.top <= y && r.bottom > y; });
        return { row: row && `topic-${rows.indexOf(row) + 1}`, key: window.WsBoardAnchor.key(), pitch: rows[0].getBoundingClientRect().height };
      }, cy + 24);
      assert.ok(agreement.pitch < 11, JSON.stringify(agreement));
      assert.equal(picked[0], agreement.row, 'touch release commits the row under the final pointer');
      assert.equal(agreement.key, `t:${agreement.row}`);
      await geometry(page, count);
      await cdp.detach();
    }));

    await t.test('active outside frozen window hides reticle and aria-current, then recovers', () => fixture({ count: 42 }, async page => {
      await enter(page, 5);
      const b = await page.locator('#bdial').boundingBox(), x = b.x + b.width - 5, y = b.y + b.height / 2;
      await page.mouse.move(x, y); await page.mouse.down(); await page.mouse.move(x, y + 24);
      await settled(page);
      const frozen = await indices(page);
      await page.evaluate(() => window.__legendMark(41));
      assert.deepEqual(await indices(page), frozen);
      assert.equal(await page.locator(`${ROW}[aria-current]`).count(), 0);
      assert.equal(await page.locator('.d-board-dial-reticle').evaluate(e => getComputedStyle(e).display), 'none');
      await page.evaluate(() => window.__legendMark(5));
      assert.equal(await page.locator(`${ROW}[aria-current]`).getAttribute('data-idx'), '5');
      assert.notEqual(await page.locator('.d-board-dial-reticle').evaluate(e => getComputedStyle(e).display), 'none');
      await page.mouse.up();
    }));

    for (const release of ['wheel', 'leave']) await t.test(`click hold survives its own settling, released by ${release}`, () => fixture({ count: 42 }, async page => {
      await enter(page, 16);
      const frozen = await indices(page), r = await page.locator(ROW).nth(16).boundingBox(), d = await page.locator('#bdial').boundingBox();
      await page.evaluate(() => { window.__pickScrollEnd = false; document.getElementById('bcol').addEventListener('scrollend', () => { window.__pickScrollEnd = true; }, { once: true }); });
      await page.mouse.click(d.x + d.width - 5, r.y + r.height / 2);
      await page.waitForFunction(() => window.__pickScrollEnd && !window.WsBoardAnchor.scrolling());
      await settled(page);
      assert.equal(await page.locator(`${ROW}[aria-current]`).getAttribute('data-idx'), '16');
      assert.deepEqual(await indices(page), frozen, 'own settling does not release the picked window');
      // A reported reading position is retained while held, then consumed by
      // external input. Dispatch on #bcol without moving the mouse off #bdial.
      await page.evaluate(() => window.__legendScroll(28));
      assert.equal(await page.locator(`${ROW}[aria-current]`).getAttribute('data-idx'), '16');
      if (release === 'wheel') {
        await page.locator('#bcol').dispatchEvent('wheel', { deltaY: 1, bubbles: true });
        assert.equal(await page.locator('#bdial').evaluate(e => e.matches(':hover')), true);
        assert.equal(await page.locator(`${ROW}[aria-current]`).getAttribute('data-idx'), '28');
        assert.notDeepEqual(await indices(page), frozen);
      } else {
        await leave(page); await enter(page);
        assert.notDeepEqual(await indices(page), frozen);
      }
    }));

    await t.test('veil passes click and wheel; cues refresh without activating Load More', () => fixture({ count: 42 }, async page => {
      await enter(page);
      const area = await page.locator(FLY).boundingBox(), x = area.x + area.width - 70, y = area.y + area.height / 2;
      await page.evaluate(() => {
        window.__boardClicks = 0; window.__boardWheels = 0;
        const col = document.getElementById('bcol');
        col.addEventListener('click', () => window.__boardClicks++);
        col.addEventListener('wheel', () => window.__boardWheels++, { passive: true });
      });
      assert.equal(await page.evaluate(({ x, y }) => document.getElementById('bcol').contains(document.elementFromPoint(x, y)), { x, y }), true);
      await page.mouse.click(x, y);
      assert.equal(await page.evaluate(() => window.__boardClicks), 1);
      await enter(page);
      await page.mouse.move(x, y); await page.mouse.wheel(0, 90);
      await page.waitForFunction(() => window.__boardWheels > 0);
      await enter(page);
      const fetchBaseline = await page.evaluate(() => window.__fetches.length);
      console.log('fetch baseline after board input', await page.evaluate(() => window.__fetches));
      const cueText = () => page.locator(`${FLY} .more`).textContent();
      assert.equal(await cueText(), '+12 종료');
      const overflowCues = await page.locator(`${FLY} .up, ${FLY} .down`).allTextContents();
      await page.locator('button.closed-more').evaluate(e => e.setAttribute('data-closed-more', '37'));
      await page.waitForFunction(() => document.querySelector('.d-board-dial-fly-cue.more').textContent === '+37 종료');
      assert.deepEqual(await page.locator(`${FLY} .up, ${FLY} .down`).allTextContents(), overflowCues, '+N is distinct from window overflow');
      for (const attr of ['data-state-filtered', 'hidden']) {
        await page.locator('button.closed-more').evaluate((e, a) => e.setAttribute(a, ''), attr);
        await page.waitForFunction(() => document.querySelector('.d-board-dial-fly-cue.more').textContent === '');
        await page.locator('button.closed-more').evaluate((e, a) => e.removeAttribute(a), attr);
        await page.waitForFunction(() => document.querySelector('.d-board-dial-fly-cue.more').textContent === '+37 종료');
      }
      assert.deepEqual(await page.evaluate(() => [window.__moreClicks, window.__fetches.length]), [0, fetchBaseline]);
    }));

    await t.test('already open legend closes through every hide state without reopening itself', () => fixture({}, async page => {
      for (const attr of ['data-overview', 'data-gal-away', 'data-file-preview', 'data-board-max', 'data-compact']) {
        await enter(page);
        await page.evaluate(a => document.documentElement.setAttribute(a, a === 'data-compact' ? '1' : ''), attr);
        await page.waitForFunction(() => !document.getElementById('bdial').hasAttribute('data-open'));
        assert.equal(await page.locator(FLY).isVisible(), false, attr);
        await page.mouse.move(400, 25);
        await page.evaluate(a => document.documentElement.removeAttribute(a), attr);
        await settled(page);
        assert.equal(await page.locator('#bdial').getAttribute('data-open'), null, `${attr} lifting does not reopen`);
      }
    }));

    await t.test('reduced motion disables transitions including pseudo-elements', () => fixture({}, async page => {
      await enter(page);
      const transitions = await page.locator('#bdial').evaluate(nav => [nav, ...nav.querySelectorAll('*')].flatMap(e => [null, '::before', '::after'].map(p => getComputedStyle(e, p).transitionDuration)));
      assert.ok(transitions.every(v => v.split(',').every(x => parseFloat(x) === 0)), JSON.stringify(transitions));
    }));
  } finally { await browser.close(); }
});
