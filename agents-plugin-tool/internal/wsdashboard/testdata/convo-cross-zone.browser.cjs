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
const BASELINE = /favicon|\/tracker\/stores|\/tickets\/graph/;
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
      try {
        if (localStorage.getItem('xz-seeded')) return;
        localStorage.setItem('xz-seeded', '1');
        localStorage.setItem('ws.dashboard.cards.livesession', '{}');
        localStorage.removeItem('ws.dashboard.layout');
      } catch (e) { /* opaque-origin frames */ }
    });
    const tab = await context.newPage();
    tab.on('pageerror', e => errors.push('pageerror: ' + e.message));
    tab.on('console', m => { if (bad(m)) errors.push('console: ' + m.text()); });
    await tab.goto(base + '/s/livesession');
    const host = tab.locator('iframe.sframe.on');
    await host.waitFor({ state: 'visible' });
    const page = await (await host.elementHandle()).contentFrame();
    page.on('console', m => { if (bad(m)) errors.push('frame console: ' + m.text() + ' ' + m.location().url); });
    await page.locator('section.topic[data-topic="alpha"]').waitFor({ state: 'attached' });
    await page.waitForFunction(() => window.WsCards && window.WsCards.gallery && window.WsCards.gallery() && window.WsCards.convo);
    assert.equal(await page.locator('#grid').getAttribute('data-cv-unified'), null, '1440: two columns');
    assert.equal(await page.locator('#conv-right-group').isHidden(), true, 'two columns hide the right group');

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
    await drag(await grip(page.locator(tbar('#bgal', 'alpha'))), { x: scroll.x + 10, y: scroll.y + scroll.height / 2 }, async () => {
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

    // 3. A conversation topic onto the rail's + docks it on the board side.
    await drag(await grip(page.locator(tbar('#conv-pages', 'alpha'))), await center(page.locator('#bgal .gal-rail .gal-dot.empty')));
    await until(async () => JSON.stringify(await galLeaves(page)) === '[["t:alpha"]]', 'alpha docked back on the board gallery');
    cv = await convo(page);
    assert.deepEqual(cv.tabs, [['main'], ['t:beta']], 'alpha left its conversation tab');
    done.push('conversation topic -> rail + docks on the board gallery');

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
    assert.deepEqual(errors, [], 'no page or console errors');
    await context.close();
  } finally {
    await browser.close();
  }
  console.log(done.map(d => 'ok - ' + d).join('\n'));
})().catch(e => { console.error(e); process.exit(1); });
