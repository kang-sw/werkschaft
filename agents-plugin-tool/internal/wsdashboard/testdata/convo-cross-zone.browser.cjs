// Chromium acceptance for cross-zone drags between the board gallery (#bgal)
// and the conversation gallery (#conv-gal), run by TestConvoCrossZoneBrowser
// on the gallery fixture. Two columns (1440x900): a docked topic dragged onto
// the strip opens a new conversation tab there (the insert line shows while
// it hovers), onto a conversation pane's edge splits that pane, a
// conversation topic dragged onto the rail's + docks back on the board side,
// and a drop on Page 0 is refused with its toast. One column (900x900): the
// strip's right group mirrors the rail (board, pages, system pages; the rail
// itself hidden) and its system dot shows that page on the board side.
// WS_L4_SHOTS=<dir> also writes the live and mockup captures at 900x900.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, mockup] = process.argv.slice(2);
const shots = process.env.WS_L4_SHOTS;

async function until(fn, what, ms = 8000) {
  const limit = Date.now() + ms;
  for (;;) {
    let v;
    try { v = await fn(); } catch (e) { v = false; }
    if (v) return v;
    if (Date.now() > limit) throw new Error('timed out: ' + what);
    await new Promise(r => setTimeout(r, 40));
  }
}
async function center(loc) {
  const b = await loc.boundingBox();
  assert(b, 'no box');
  return { x: b.x + b.width / 2, y: b.y + b.height / 2 };
}
// grip is a stable point on a header that starts a drag (no control under it).
async function grip(loc) {
  await loc.scrollIntoViewIfNeeded();
  let last = '';
  return until(async () => {
    const found = await loc.evaluate(el => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(() => {
      const r = el.getBoundingClientRect(), y = r.top + r.height / 2, good = [];
      for (let x = r.left + 4; x < r.right - 4; x += 4) {
        const hit = document.elementFromPoint(x, y);
        if (hit && el.contains(hit) && !hit.closest('button, a, input, textarea, select, summary, label, .topic-state')) good.push(x);
      }
      const want = r.left + Math.min(24, r.width / 4);
      good.sort((a, b) => Math.abs(a - want) - Math.abs(b - want));
      done(good.length ? { dx: good[0] - r.left, dy: r.height / 2 } : null);
    }))));
    const b = await loc.boundingBox();
    if (!found || !b) { last = ''; return false; }
    const pt = { x: b.x + found.dx, y: b.y + found.dy }, key = JSON.stringify([pt.x, pt.y, b.width, b.height]);
    if (key !== last) { last = key; return false; }
    return pt;
  }, 'a stable non-control header grip');
}
// Clean checkouts without the optional text-file frontend asset render its
// empty script slot as /s/. The init fallback below keeps that optional asset
// from affecting dashboard behavior; ignore only this known empty-slot noise.
const BASELINE = /favicon|\/tracker\/stores|\/tickets\/graph|\/s\/(?:$|['"\s])/;
const bad = m => m.type() === 'error' && !BASELINE.test(m.text() + ' ' + m.location().url);
const tbar = (scope, name) => `${scope} section.topic[data-topic="${name}"] > .tophead > .tbar`;
const galLeaves = page => page.evaluate(() => {
  const g = JSON.parse(localStorage.getItem('ws.dashboard.cards.livesession') || '{}').gallery;
  return g ? g.pages.map(p => window.WsGallery.leaves(p.root)) : [];
});
const convo = page => page.evaluate(() => {
  const C = window.WsCards.convo;
  return { active: C.active(), tabs: C.tabs().map(t => t.id === 'main' ? ['main'] : window.WsGallery.leaves(t.root)) };
});

(async () => {
  if (shots) fs.mkdirSync(shots, { recursive: true });
  const browser = await chromium.launch({ headless: true });
  const done = [];
  try {
    const errors = [];
    const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, colorScheme: 'dark', locale: 'en-US', reducedMotion: 'reduce' });
    await context.addCookies([{ name: 'ws_dashboard_theme', value: 'dark', url: base }]);
    await context.addInitScript(() => {
      window.WsTextFile = window.WsTextFile || {
        isValidTextAttachmentName: () => false,
        textAttachmentBaseName: s => s,
        cleanTextFileName: s => s,
        countTextFileLines: () => 0,
        decodeUtf8PrefixTrimmed: () => '',
        decodeUtf8Fatal: () => '',
        skipTextFile: () => -1
      };
    });
    await context.addInitScript(() => {
      try {
        if (localStorage.getItem('xz-seeded')) return;
        localStorage.setItem('xz-seeded', '1');
        localStorage.setItem('ws.dashboard.cards.livesession', JSON.stringify({
          cards: [{ id: 'convo-cross-zone-card', kind: 'explorer', pinned: 0, data: {} }],
          topics: [], gallery: { v: 1, active: null, pages: [], rev: 1 }
        }));
        localStorage.removeItem('ws.dashboard.layout');
      } catch (e) { /* opaque-origin frames */ }
    });
    const tab = await context.newPage();
    tab.on('pageerror', e => errors.push('pageerror: ' + e.message));
    tab.on('console', m => { if (bad(m)) errors.push('console: ' + m.text() + ' ' + m.location().url); });
    tab.on('response', r => { if (r.status() >= 400) console.log('HTTP ' + r.status() + ' ' + r.url()); });
    await tab.goto(base + '/s/livesession');
    const host = tab.locator('iframe.sframe.on');
    await host.waitFor({ state: 'visible' });
    const page = await (await host.elementHandle()).contentFrame();
    page.on('console', m => { if (bad(m)) errors.push('frame console: ' + m.text() + ' ' + m.location().url); });
    await page.locator('section.topic[data-topic="alpha"]').waitFor({ state: 'attached' });
    await page.waitForFunction(() => window.WsCards && window.WsCards.gallery && window.WsCards.gallery() && window.WsCards.convo);
    assert.equal(await page.locator('#grid').getAttribute('data-cv-unified'), null, '1440: two columns');
    assert.equal(await page.locator('#conv-right-group').isHidden(), true, 'two columns hide the right group');

    // Selecting + never creates a blank user page and keeps one launcher DOM.
    await page.locator('#conv-tab-add').click();
    await page.locator('#conv-pages > #conv-plus.gal-plus').waitFor({ state: 'visible' });
    await page.evaluate(() => { window.__launcherNode = document.querySelector('#conv-plus'); });
    assert.deepEqual((await convo(page)).tabs, [['main']]);
    assert.equal((await convo(page)).active, '+');

    // The conversation + page owns the whole conversation viewport, including
    // its launcher wrapper. The same dimensions and rail-sized dots
    // are asserted against the vertical pinned gallery before cross-zone work.
    await page.locator('#bgal .gal-dot.empty').click();
    await tab.mouse.move(1, 1);
    await until(() => page.evaluate(() => getComputedStyle(document.querySelector('#conv-tab-add')).transform === 'none'), 'conversation + hover transform clears');
    await until(() => page.evaluate(() => document.querySelector('#conv-tab-add').getBoundingClientRect().height >= 23.5), 'active conversation + height settles');
    const launchAndDots = await page.evaluate(() => {
      const railMain = document.querySelector('#bgal .gal-dot.main');
      const mainWasActive = railMain.classList.contains('active');
      // Compare the ordinary 22px dot state; the pinned rail's active Main
      // Board intentionally grows to its separate active treatment.
      railMain.classList.remove('active');
      const dots = [...document.querySelectorAll('#conv-tab-add, #bgal .gal-dot.empty, #conv-sys-group [data-tab-id="main"], #bgal .gal-dot.main')];
      const transforms = dots.map(el => el.style.getPropertyValue('transform'));
      dots.forEach(el => el.style.setProperty('transform', 'none', 'important'));
      const box = selector => {
        const el = document.querySelector(selector), r = el && el.getBoundingClientRect();
        return r && { width: r.width, height: r.height };
      };
      const viewport = box('#conv-viewport');
      const result = {
        viewport,
        plus: box('#conv-plus'),
        wrap: box('#conv-plus > .gl-wrap'),
        convPlus: box('#conv-tab-add'),
        railPlus: box('#bgal .gal-dot.empty'),
        convMain: box('#conv-sys-group [data-tab-id="main"]'),
        railMain: box('#bgal .gal-dot.main')
      };
      dots.forEach((el, i) => {
        if (transforms[i]) el.style.setProperty('transform', transforms[i]);
        else el.style.removeProperty('transform');
      });
      if (mainWasActive) railMain.classList.add('active');
      return result;
    });
    assert.ok(launchAndDots.plus.height >= launchAndDots.viewport.height * 0.95,
      'conversation + spans the conversation viewport: ' + JSON.stringify(launchAndDots));
    assert.ok(launchAndDots.wrap.height >= launchAndDots.viewport.height * 0.95,
      'conversation launcher wrapper spans the conversation viewport: ' + JSON.stringify(launchAndDots));
    assert.ok(launchAndDots.convPlus.height >= 23.5 && launchAndDots.convPlus.height <= 24.5,
      'active conversation + keeps the rail active height: ' + JSON.stringify(launchAndDots));
    await page.locator('#bgal .gal-dot.main').click();
    await tab.setViewportSize({ width: 460, height: 900 });
    await until(() => page.evaluate(() => {
      const plus = document.querySelector('#conv-plus'), wrap = plus.querySelector('.gl-wrap');
      const viewport = document.querySelector('#conv-viewport').getBoundingClientRect();
      const cards = [...plus.querySelectorAll('.gl-card')].filter(el => !el.hidden).map(el => el.getBoundingClientRect());
      return plus.getBoundingClientRect().width < 520 &&
        plus.getBoundingClientRect().height >= viewport.height * 0.95 &&
        wrap.getBoundingClientRect().height >= viewport.height * 0.95 &&
        cards.length === 4 && Math.abs(cards[0].top - cards[1].top) < 1 &&
        Math.abs(cards[2].top - cards[3].top) < 1 && cards[2].top > cards[0].bottom &&
        cards[1].left > cards[0].left;
    }), 'narrow conversation launcher fills viewport with a 2x2 dock');
    if (shots) await tab.screenshot({ path: shots + '/live-dark-convo-launcher-460.png' });
    await tab.setViewportSize({ width: 1440, height: 900 });
    await page.locator('#conv-sys-group [data-tab-id="main"]').click();
    await until(() => page.evaluate(() => document.querySelector('#conv-tab-add').getBoundingClientRect().height <= 22.1), 'conversation + inactive height settles');
    const inactivePlus = await page.evaluate(() => {
      const railPlus = document.querySelector('#bgal .gal-dot.empty');
      const wasActive = railPlus.classList.contains('active');
      railPlus.classList.remove('active');
      const box = selector => {
        const r = document.querySelector(selector).getBoundingClientRect();
        return { width: r.width, height: r.height };
      };
      const result = { conv: box('#conv-tab-add'), rail: box('#bgal .gal-dot.empty') };
      if (wasActive) railPlus.classList.add('active');
      return result;
    });
    assert.ok(Math.abs(inactivePlus.conv.width - inactivePlus.rail.width) <= 0.1,
      'conversation + matches the vertical rail + width: ' + JSON.stringify(inactivePlus));
    assert.ok(Math.abs(inactivePlus.conv.width - 22) <= 0.1 && Math.abs(inactivePlus.conv.height - 22) <= 0.1,
      'conversation + uses the vertical rail standard-dot geometry: ' + JSON.stringify(inactivePlus));

    await page.locator('#conv-tab-add').click();
    assert.equal(await page.evaluate(() => window.__launcherNode === document.querySelector('#conv-plus')), true);
    assert.equal(await page.locator('#conv-add-pop').count(), 0);
    await page.locator('#conv-sys-group [data-tab-id="main"]').click();
    // History scroll must never feed the neighboring gallery's page gate.
    const historyBefore = await page.locator('#bgal').getAttribute('data-pos');
    await page.locator('#convo').evaluate(el => {
      for (let i = 0; i < 8; i++) el.dispatchEvent(new WheelEvent('wheel', { deltaY: 125, bubbles: true, cancelable: true }));
    });
    assert.equal(await page.locator('#bgal').getAttribute('data-pos'), historyBefore);
    done.push('Conversation + persists without creating a blank user tab; history wheel stays local');

    // Dock alpha and beta on the board gallery.
    // The snap deck may hold a topic out of view: its pin button is pressed directly.
    for (const name of ['alpha', 'beta']) await page.locator(tbar('#bcol', name) + ' .tpin').evaluate(b => b.click());
    await until(async () => JSON.stringify(await galLeaves(page)) === '[["t:alpha"],["t:beta"]]', 'alpha and beta docked');
    const showPage = async pos => {
      await page.locator(`#bgal .gal-rail .gal-dot[data-pos="${pos}"]`).click();
      await until(() => page.evaluate(p => +document.querySelector('#bgal').getAttribute('data-pos') === p, pos), 'board gallery page ' + pos);
    };
    // settle waits out the strip's color transitions before a capture.
    const settle = () => until(() => page.evaluate(() => document.getAnimations().every(a => a.playState !== 'running' || a.effect.getTiming().iterations === Infinity)), 'transitions settled');
    const drag = async (from, to, during) => {
      await tab.mouse.move(from.x, from.y);
      await tab.mouse.down();
      await tab.mouse.move(from.x + 14, from.y + 14, { steps: 4 });
      await until(() => page.evaluate(() => document.documentElement.hasAttribute('data-bdrag')), 'drag running');
      await tab.mouse.move(to.x, to.y, { steps: 10 });
      if (during) await during();
      await tab.mouse.up();
      await until(() => page.evaluate(() => !document.documentElement.hasAttribute('data-bdrag')), 'drag ended');
    };

    // 1. A board gallery topic onto the strip: a new tab, the insert line drawn.
    await showPage(0);
    const scroll = await page.locator('#conv-tabs-scroll').boundingBox();
    await drag(await grip(page.locator(tbar('#bgal', 'alpha'))), { x: scroll.x + scroll.width - 10, y: scroll.y + scroll.height / 2 }, async () => {
      await until(() => page.evaluate(() => {
        const l = document.querySelector('#conv-strip .conv-tab-drop-line');
        return !!l && getComputedStyle(l).display !== 'none';
      }), 'the insert line shows');
    });
    let cv = await convo(page);
    assert.deepEqual(cv.tabs, [['main'], ['t:alpha']], 'alpha in a new conversation tab');
    assert.notEqual(cv.active, 'main', 'the new tab shows');
    assert.deepEqual(await galLeaves(page), [['t:beta']], 'alpha left the board gallery');
    assert.equal(await page.locator('#conv-pages section.topic[data-topic="alpha"]').count(), 1);
    assert.equal(await page.evaluate(() => getComputedStyle(document.querySelector('#conv-strip .conv-tab-drop-line')).display), 'none', 'the line hides on drop');
    const stored = await page.evaluate(() => Object.keys(localStorage).filter(k => k.endsWith('.convo')).map(k => localStorage.getItem(k)).join(''));
    assert.match(stored, /"topic":"alpha"/, 'the companion record holds alpha');
    done.push('bgal topic -> strip opens a new tab with the insert line');

    // 2. A board gallery topic onto a conversation pane's edge splits it.
    await showPage(0);
    const pane = await page.locator('#conv-pages .conv-page-panel:not([data-cv-off]) .gal-pane[data-ref="t:alpha"]').boundingBox();
    await drag(await grip(page.locator(tbar('#bgal', 'beta'))), { x: pane.x + pane.width - 10, y: pane.y + pane.height / 2 }, async () => {
      await until(() => page.evaluate(() => {
        const z = document.querySelector('#conv-pages > .gal-overlay');
        return !!z && !z.hidden && z.getAttribute('data-dz') === 'right';
      }), 'the right-zone preview over the conversation pane');
    });
    cv = await convo(page);
    assert.deepEqual(cv.tabs, [['main'], ['t:alpha', 't:beta']], 'beta split beside alpha');
    assert.deepEqual(await galLeaves(page), [], 'the board gallery is empty');
    done.push('bgal topic -> conversation pane edge splits it');

    // Dot drags transfer the entire split, including its authored ratio.
    const rootBefore = await page.evaluate(() => window.WsCards.convo.tabs()[1].root);
    await drag(await center(page.locator('#conv-user-dots button[data-tab-id]').first()), await center(page.locator('#bgal .gal-rail .gal-dot.empty')));
    await until(async () => JSON.stringify(await galLeaves(page)) === '[["t:alpha","t:beta"]]', 'whole Conversation page moves to board');
    assert.deepEqual((await convo(page)).tabs, [['main']]);
    assert.deepEqual(await page.evaluate(() => JSON.parse(localStorage.getItem('ws.dashboard.cards.livesession')).gallery.pages[0].root), rootBefore);
    await page.locator('#conv-tab-add').click();
    // The frame keeps the native drag target; the shell owns the live canvas.
    await page.locator('#conv-plus .gl-scenery-toggle').click();
    const portal = tab.locator('#ws-scenery-portal');
    await portal.waitFor({state:'visible'});
    assert.equal(await page.locator('#conv-plus canvas').count(), 0, 'Conversation keeps no framed WebGL canvas');
    const launcher = page.locator('#conv-plus[data-scenery-portal="1"]');
    await launcher.waitFor();
    const backdrop = await portal.locator('.gl-scenery-bg').boundingBox();
    const viewport = await page.locator('#conv-viewport').boundingBox();
    assert.ok(backdrop.height >= viewport.height * 0.95, 'shell scenery backdrop spans the conversation viewport');
    const dockDrop = await center(launcher.locator('.gl-dock'));
    await drag(await center(page.locator('#bgal .gal-rail .gal-dot[data-pos="0"]')), dockDrop, async () => {
      const highlight = launcher.locator('.gl-drop');
      await highlight.waitFor();
      for (const control of ['.gl-dock', '.gl-scenery-bar']) {
        assert.equal(await launcher.locator(control).evaluate(el => getComputedStyle(el).pointerEvents), 'none', control+' yields to the drop target');
      }
      assert.ok(await launcher.evaluate(el => el.classList.contains('drop')), 'frame launcher receives drag over its dock');
      assert.equal(await highlight.evaluate(el => getComputedStyle(el).outlineStyle), 'dashed', 'frame draws the drop target');
      await tab.locator('#ws-scenery-portal.drop').waitFor();
      for (const kind of ['dock', 'bar']) assert.ok(await portal.locator('[data-plate="'+kind+'"]').evaluate(el =>
        el.inert && getComputedStyle(el).pointerEvents === 'none' && +getComputedStyle(el).opacity < 1
      ), kind + ' glass dims and leaves the drag to the frame');
    });
    await portal.waitFor({state:'hidden'});
    await page.locator('#conv-plus .gl-scenery-toggle').evaluate(el => el.click());
    await until(async () => JSON.stringify((await convo(page)).tabs) === '[["main"],["t:alpha","t:beta"]]', 'whole board page moves to Conversation +');
    assert.deepEqual(await galLeaves(page), []);
    assert.deepEqual(await page.evaluate(() => window.WsCards.convo.tabs()[1].root), rootBefore);
    assert.equal(await page.evaluate(() => window.__launcherNode === document.querySelector('#conv-plus')), true);
    done.push('whole split page round-trips between strips and + without losing a pane or geometry');

    // 3. A conversation topic onto the rail's + docks it on the board side.
    await drag(await grip(page.locator(tbar('#conv-pages', 'alpha'))), await center(page.locator('#bgal .gal-rail .gal-dot.empty')));
    await until(async () => JSON.stringify(await galLeaves(page)) === '[["t:alpha"]]', 'alpha docked back on the board gallery');
    cv = await convo(page);
    assert.deepEqual(cv.tabs, [['main'], ['t:beta']], 'alpha left its conversation tab');
    done.push('conversation topic -> rail + docks on the board gallery');

    // Shared navigation honors each strip's orientation and dominant wheel axis.
    const mainDot = page.locator('#conv-sys-group [data-tab-id="main"]');
    const userDot = page.locator('#conv-user-dots button[data-tab-id]').first();
    const userId = await userDot.getAttribute('data-tab-id');
    await mainDot.focus();
    await mainDot.press('ArrowDown');
    assert.equal((await convo(page)).active, userId, 'perpendicular arrow leaves selection alone');
    await mainDot.press('Home');
    assert.equal((await convo(page)).active, 'main');
    await mainDot.press('ArrowRight');
    assert.equal((await convo(page)).active, userId);
    await userDot.press('End');
    assert.equal((await convo(page)).active, '+');
    await page.locator('#conv-tab-add').press('Home');
    assert.equal((await convo(page)).active, 'main');
    await userDot.focus();
    await userDot.press('Enter');
    assert.equal((await convo(page)).active, userId);
    await mainDot.click();
    await page.locator('#conv-strip').evaluate(el => el.dispatchEvent(new WheelEvent('wheel', { deltaX: 3, deltaY: -1, deltaMode: 1, bubbles: true, cancelable: true })));
    assert.equal((await convo(page)).active, userId, 'horizontal dominant delta wins');
    const rail = page.locator('#bgal > .gal-rail');
    const boardDot = rail.locator('.gal-dot[data-pos="0"]');
    await boardDot.focus();
    await boardDot.press('ArrowRight');
    assert.equal(await page.locator('#bgal').getAttribute('data-pos'), '0');
    await boardDot.press('End');
    const finalPos = await page.locator('#bgal').getAttribute('data-pos');
    assert.notEqual(finalPos, '0');
    const focused = page.locator('#bgal > .gal-rail .gal-dot:focus');
    await focused.press('Home');
    await page.locator('#bgal > .gal-rail .gal-dot:focus').press('ArrowDown');
    assert.equal(await page.locator('#bgal').getAttribute('data-pos'), '0');
    await rail.evaluate(el => el.dispatchEvent(new WheelEvent('wheel', { deltaX: -1, deltaY: 3, deltaMode: 1, bubbles: true, cancelable: true })));
    assert.notEqual(await page.locator('#bgal').getAttribute('data-pos'), '0', 'vertical dominant delta wins');
    await boardDot.focus();
    await boardDot.press('Enter');
    assert.equal(await page.locator('#bgal').getAttribute('data-pos'), '0');
    // Bound the actual scroll containers to exercise reveal under overflow.
    const visibleInside = (dot, scroller) => page.evaluate(([d, s]) => {
      const item = document.querySelector(d), scroll = document.querySelector(s);
      if (!item || !scroll) return false;
      const a = item.getBoundingClientRect(), b = scroll.getBoundingClientRect();
      return a.left >= b.left - 1 && a.right <= b.right + 1 && a.top >= b.top - 1 && a.bottom <= b.bottom + 1;
    }, [dot, scroller]);
    await page.locator('#conv-tabs-scroll').evaluate(el => { el.style.cssText += ';flex:none;width:42px;max-width:42px'; el.scrollLeft = 0; });
    assert.equal(await page.locator('#conv-tabs-scroll').evaluate(el => el.scrollWidth > el.clientWidth), true);
    await mainDot.focus();
    await mainDot.press('End');
    await until(() => visibleInside('#conv-tab-add', '#conv-tabs-scroll'), 'horizontal active + auto-revealed');
    await page.locator('#conv-tabs-scroll').evaluate(el => el.removeAttribute('style'));
    await rail.locator('.gal-dots').evaluate(el => { el.style.cssText += ';flex:none;max-height:80px;overflow-y:auto'; el.scrollTop = 0; });
    assert.equal(await rail.locator('.gal-dots').evaluate(el => el.scrollHeight > el.clientHeight), true);
    await boardDot.focus();
    await boardDot.press('End');
    await until(() => visibleInside('#bgal .gal-dot:focus', '#bgal .gal-dots'), 'vertical active system dot auto-revealed');
    await rail.locator('.gal-dot:focus').press('Home');
    await until(() => visibleInside('#bgal .gal-dot:focus', '#bgal .gal-dots'), 'vertical Home auto-revealed');
    await rail.locator('.gal-dots').evaluate(el => el.removeAttribute('style'));
    // Conversation dots and their mirrored board dots are navigation-only;
    // card close remains available on the card itself.
    const userClose = page.locator('#conv-user-dots .conv-dot-close');
    const mirrorClose = page.locator('#conv-right-group .conv-dot-close');
    await userDot.focus();
    await userDot.hover();
    assert.equal(await userClose.count(), 0, 'conversation user dots have no close control');
    assert.equal(await mirrorClose.count(), 0, 'mirrored dots have no close control');
    assert.equal(await rail.locator('.gal-dot-close').count(), 0, 'pinned board strip has no close control');
    await userDot.click();
    done.push('both strips: dominant-axis wheel, orientation keys, Home/End/Enter and navigation-only dots');

    // 4. Page 0 refuses: the main dot is no target, the toast says why.
    await drag(await grip(page.locator(tbar('#conv-pages', 'beta'))), await center(page.locator('#conv-sys-group [data-tab-id="main"]')));
    await until(() => page.evaluate(() => [...document.querySelectorAll('.wstoast')].some(t => /Page 0/.test(t.textContent))), 'the Page 0 toast');
    assert.deepEqual((await convo(page)).tabs, [['main'], ['t:beta']], 'the refused drop moves nothing');
    done.push('Page 0 refuses a drop with its toast');

    // 5. One column at 900x900: the strip mirrors the rail.
    await tab.setViewportSize({ width: 900, height: 900 });
    await until(() => page.evaluate(() => document.querySelector('#grid').hasAttribute('data-cv-unified')), 'one column');
    await until(() => page.locator('#conv-right-group').isVisible(), 'the right group shows');
    const kinds = await page.$$eval('#conv-right-group [data-cv-right]', bs => bs.map(b => b.getAttribute('data-cv-right') + (b.getAttribute('data-sys') ? ':' + b.getAttribute('data-sys') : '')));
    assert.deepEqual(kinds, ['board', 'page', 'sys:workpanel', 'sys:ticketmap', 'sys:git'], 'board, pages and system pages in strip order');
    assert.equal(await page.evaluate(() => getComputedStyle(document.querySelector('#bgal > .gal-rail')).display), 'none', 'the rail is hidden');

    // The narrow strip mirrors the rail. Temporarily expose the source rail
    // for rectangle parity while keeping the production layout unchanged.
    const mirrorSizes = await page.evaluate(() => {
      const rail = document.querySelector('#bgal > .gal-rail');
      const oldDisplay = rail.style.display;
      rail.style.display = 'flex';
      const rect = selector => {
        const el = document.querySelector(selector), r = el && el.getBoundingClientRect();
        return r && { width: r.width, height: r.height };
      };
      const result = {
        convSys: rect('#conv-right-group .gal-dot.sys[data-sys="git"]'),
        railSys: rect('#bgal .gal-dot.sys[data-sys="git"]'),
        convGlobal: rect('#conv-right-group .gal-dot.global'),
        railGlobal: rect('#bgal .gal-dot.global')
      };
      rail.style.display = oldDisplay;
      return result;
    });
    assert.deepEqual(mirrorSizes.convSys, mirrorSizes.railSys,
      'conversation system dot matches the vertical rail system dot geometry');
    if (mirrorSizes.convGlobal && mirrorSizes.railGlobal) {
      assert.deepEqual(mirrorSizes.convGlobal, mirrorSizes.railGlobal,
        'conversation global dot matches the vertical rail global dot geometry');
    }
    if (shots) { await settle(); await tab.screenshot({ path: shots + '/live-dark-convo.png' }); }
    await page.locator('#conv-right-group [data-cv-right="sys"][data-sys="git"]').click();
    await until(() => page.evaluate(() => document.querySelector('#grid').getAttribute('data-tab') === 'board'), 'the board side shows');
    await until(() => page.evaluate(() => document.querySelector('#bgal').getAttribute('data-sys-active') === 'git'), 'the git page shows');
    assert.equal(await page.locator('#conv-right-group [data-sys="git"]').getAttribute('aria-selected'), 'true');
    assert.equal(await page.locator('#conv-sys-group [data-tab-id="main"]').getAttribute('aria-selected'), 'false');
    assert.equal(await page.locator('#bgal').isVisible(), true, 'the board side is in view');
    if (shots) { await settle(); await tab.screenshot({ path: shots + '/live-dark-board.png' }); }
    await page.locator('#conv-sys-group [data-tab-id="main"]').click();
    await until(() => page.evaluate(() => document.querySelector('#grid').getAttribute('data-tab') === 'convo'), 'back to the conversation');
    assert.equal(await page.locator('#conv-right-group [data-sys="git"]').getAttribute('aria-selected'), 'false');
    done.push('900x900: the strip mirrors the rail; a system dot shows its page');

    if (shots) {
      await tab.evaluate(() => document.querySelector('[data-theme-set="light"]').click());
      await until(() => page.evaluate(() => document.documentElement.getAttribute('data-theme') === 'light'), 'light theme');
      await settle();
      await tab.screenshot({ path: shots + '/live-light-convo.png' });
      await page.locator('#conv-right-group [data-cv-right="sys"][data-sys="git"]').click();
      await until(() => page.evaluate(() => document.querySelector('#grid').getAttribute('data-tab') === 'board'), 'light board side');
      await settle();
      await tab.screenshot({ path: shots + '/live-light-board.png' });
      if (mockup) {
        const ref = await context.newPage();
        await ref.setViewportSize({ width: 900, height: 900 });
        await ref.goto('file://' + mockup);
        await ref.locator('[data-vp="narrow"]').click();
        for (const theme of ['dark', 'light']) {
          await ref.locator(`[data-theme-btn="${theme}"]`).click();
          await ref.locator('#conv-strip [data-tab-id]').first().click();
          await ref.screenshot({ path: shots + `/mockup-${theme}-convo.png` });
          await ref.locator('#conv-strip [data-narrow-id*="git"]').first().click();
          await ref.screenshot({ path: shots + `/mockup-${theme}-board.png` });
        }
      }
    }
    // The seeded board card remains available for the preserved in-card close
    // assertion after the strip navigation checks above.
    await page.locator('#bcol .bcard[data-card="convo-cross-zone-card"] .bc-pin').evaluate(b => b.click());
    await until(async () => (await page.locator('#bgal .bcard[data-card="convo-cross-zone-card"] .bc-close').count()) === 1,
      'pinned card shows its in-card close');
    assert.equal(await page.locator('#conv-right-group .conv-dot-close').count(), 0,
      'mirrored pinned-gallery items have no conversation close button');
    const mirroredCardClose = page.locator('#bgal .bcard[data-card="convo-cross-zone-card"] .bc-close');
    await mirroredCardClose.evaluate(b => b.click());
    await until(async () => (await page.locator('#bgal .bcard[data-card="convo-cross-zone-card"] .bc-close').count()) === 0,
      'in-card close removes the pinned card');
    assert.equal(await page.locator('section.topic[data-topic="alpha"]').count(), 1,
      'closing the pinned card preserves its topic');
    done.push('mirrored pinned-gallery cards close through their in-card button while strip dots remain navigation-only');
    assert.deepEqual(errors, [], 'no page or console errors');
    await context.close();
  } finally {
    await browser.close();
  }
  console.log(done.map(d => 'ok - ' + d).join('\n'));
})().catch(e => { console.error(e); process.exit(1); });
