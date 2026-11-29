// Chromium acceptance for the quick-launch cards on the empty pinned page
// (.gal-plus, gal-launch.js): the cards render and respect the page's
// gating, each card runs its toolbar flow and pins the card it makes,
// dragging a topic onto the page still pins, and no page or console error
// shows in either theme. The terminal list/create routes are answered here:
// no shell starts. Run by TestGalleryBrowser (same daemon fixture).
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base] = process.argv.slice(2);
const TID = 't-launch';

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
async function frameOf(tab) {
  const host = tab.locator('iframe.sframe.on');
  await host.waitFor({ state: 'visible' });
  return (await host.elementHandle()).contentFrame();
}
async function seed(context) {
  await context.addInitScript(() => {
    try {
      if (localStorage.getItem('launch-seeded')) return;
      localStorage.setItem('launch-seeded', '1');
      localStorage.setItem('ws.dashboard.cards.livesession', '{}');
      localStorage.removeItem('ws.dashboard.layout');
    } catch (e) { /* opaque-origin frames */ }
  });
}
// The daemon's terminal list is empty; a create answers one fresh terminal
// and its socket is a silent stub.
async function routeTerminal(context, posts) {
  await context.route(/\/s\/livesession\/terminals(\?.*)?$/, route => {
    if (route.request().method() === 'GET') return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ terminals: [] }) });
    posts.push(route.request().postDataJSON());
    return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ id: TID, cwd: '/tmp/launchterm', started_at: 2 }) });
  });
  await context.routeWebSocket(new RegExp('/terminals/' + TID + '/ws'), ws => { ws.onMessage(() => {}); ws.send(JSON.stringify({ t: 'hello' })); });
}
// The fixture daemon has no tracker store or ticket graph: those two 404s are
// its baseline, not this page's.
const BASELINE = /favicon|\/tracker\/stores|\/tickets\/graph/;
const bad = m => m.type() === 'error' && !BASELINE.test(m.text() + ' ' + m.location().url);
async function open(context, errors) {
  const tab = await context.newPage();
  tab.on('pageerror', e => errors.push('pageerror: ' + e.message));
  tab.on('console', m => { if (bad(m)) errors.push('console: ' + m.text() + ' ' + m.location().url); });
  await tab.goto(base + '/s/livesession');
  const page = await frameOf(tab);
  page.on('console', m => { if (bad(m)) errors.push('frame console: ' + m.text() + ' ' + m.location().url); });
  await page.locator('section.topic[data-topic="alpha"]').waitFor({ state: 'attached' });
  await page.waitForFunction(() => window.WsCards && window.WsCards.gallery && window.WsCards.gallery());
  return { tab, page };
}
const rec = page => page.evaluate(() => JSON.parse(localStorage.getItem('ws.dashboard.cards.livesession') || '{}'));
const leaves = page => page.evaluate(() => {
  const g = JSON.parse(localStorage.getItem('ws.dashboard.cards.livesession') || '{}').gallery;
  return g ? g.pages.map(p => window.WsGallery.leaves(p.root)) : [];
});
const plusDot = page => page.locator('#bgal .gal-dot.empty');
const launch = (page, id) => page.locator(`#bgal .gal-plus [data-launch="${id}"]`);

(async () => {
  const browser = await chromium.launch({ headless: true });
  const done = [];
  try {
    for (const theme of ['dark', 'light']) {
      // ---- wide: render, gating, styling, the three flows ----
      {
        const errors = [], posts = [];
        const context = await browser.newContext({ viewport: { width: 2560, height: 1000 }, colorScheme: theme, locale: 'en-US', reducedMotion: 'reduce' });
        await routeTerminal(context, posts);
        await seed(context);
        const { tab, page } = await open(context, errors);
        await plusDot(page).click();
        await until(() => page.evaluate(() => document.querySelector('#bgal .gal-plus').hasAttribute('data-active')), 'the + page shows');
        await until(() => launch(page, 'term').isVisible(), 'terminal card renders');
        for (const id of ['term', 'files', 'web']) assert.equal(await launch(page, id).isVisible(), true, id + ' card visible');
        const plusText = await page.locator('#bgal .gal-plus').innerText();
        assert.match(plusText, /Drop here to pin/, 'the drop text stays');
        assert.match(plusText, /drag a panel or card here/i, 'the drag hint shows');
        assert.equal(await page.locator('#bgal .gal-plus [data-launch]:visible').count(), 3, 'exactly the three kinds');

        if (process.env.WS_GALLERY_SHOTS) await tab.screenshot({ path: process.env.WS_GALLERY_SHOTS + '/launch-' + theme + '.png' });
        // Borderless tonal surface, a lift on hover, a focus ring from the keyboard.
        const look = () => launch(page, 'term').evaluate(el => {
          const s = getComputedStyle(el), p = getComputedStyle(el.closest('.gal-plus'));
          return { border: s.borderTopWidth, shadow: s.boxShadow, bg: s.backgroundColor, pageBg: p.backgroundColor, radius: s.borderRadius };
        });
        const rest = await look();
        assert.equal(rest.border, '0px', theme + ': borderless card');
        assert.notEqual(rest.shadow, 'none', theme + ': resting shadow');
        assert.notEqual(rest.bg, rest.pageBg, theme + ': the card is a tonal step off the page');
        assert.equal(rest.radius, '12px');
        await launch(page, 'term').hover();
        await until(async () => (await look()).bg !== rest.bg, theme + ': hover wash');
        await tab.mouse.move(5, 5);
        await launch(page, 'term').focus();
        await tab.keyboard.press('Tab');
        await tab.keyboard.press('Shift+Tab');
        assert.match(await launch(page, 'term').evaluate(el => getComputedStyle(el).outlineStyle), /solid|auto/, theme + ': focus ring');

        // Terminal: the toolbar's create route runs, the card is pinned.
        await launch(page, 'term').click();
        await until(async () => JSON.stringify(await leaves(page)).includes('"c:'), theme + ': terminal card pinned');
        assert.equal(posts.length, 1, 'one create request');
        assert.equal(posts[0].folder, 'worktree');
        const termRec = (await rec(page)).cards.find(c => c.kind === 'terminal');
        assert.ok(termRec && termRec.pinned, 'the terminal card is stored pinned');
        assert.equal(await page.locator('#bgal .gal-pane [data-card]').count() >= 1, true, 'the card stands in a pane');

        // Back on +: the cards are still there for the next one. Files, then web.
        await plusDot(page).click();
        await until(() => launch(page, 'files').isVisible(), 'cards stay after a pin');
        await launch(page, 'files').click();
        await until(async () => (await leaves(page)).length === 2, theme + ': explorer pinned on its own page');
        assert.ok((await rec(page)).cards.some(c => c.kind === 'explorer' && c.pinned), 'explorer stored pinned');

        await plusDot(page).click();
        await until(() => launch(page, 'web').isVisible(), 'web card after two pins');
        assert.equal(await page.locator('#bgal .gal-plus .gl-form').isVisible(), false, 'form closed at rest');
        await launch(page, 'web').click();
        await until(() => page.locator('#bgal .gal-plus .gl-in').isVisible(), 'inline URL form');
        await page.locator('#bgal .gal-plus .gl-in').fill('');
        await tab.keyboard.press('Enter');
        assert.equal((await leaves(page)).length, 2, 'an empty target opens nothing');
        await tab.keyboard.press('Escape');
        assert.equal(await page.locator('#bgal .gal-plus .gl-form').isVisible(), false, 'Escape closes the form');
        await launch(page, 'web').click();
        await page.locator('#bgal .gal-plus .gl-in').fill('http://localhost:1/launch.html');
        await tab.keyboard.press('Enter');
        await until(async () => (await leaves(page)).length === 3, theme + ': web card pinned');
        assert.ok((await rec(page)).cards.some(c => c.kind === 'web' && c.pinned), 'web card stored pinned');
        assert.deepEqual(errors, [], theme + ': no page or console errors');
        done.push(theme + ' wide: render, styling, terminal/files/web quick-launch and pin');
        await context.close();
      }

      // ---- gating: a page without the terminal capability hides only its card ----
      {
        const errors = [];
        const context = await browser.newContext({ viewport: { width: 2560, height: 1000 }, colorScheme: theme, locale: 'en-US', reducedMotion: 'reduce' });
        await seed(context);
        await context.route(/\/s\/livesession\/terminals(\?.*)?$/, route => route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ terminals: [] }) }));
        const { page } = await open(context, errors);
        await plusDot(page).click();
        await until(() => launch(page, 'files').isVisible(), 'files card renders');
        // A kind that is not mounted shows no card: take the terminal toolbar button away.
        await page.evaluate(() => {
          const b = document.querySelector('.board-action.tnew');
          window.__tnew = { b, parent: b.parentNode };
          b.remove();
          window.WsCards.refreshLaunch();
        });
        assert.equal(await launch(page, 'term').isVisible(), false, theme + ': no dead terminal button');
        assert.equal(await launch(page, 'files').isVisible(), true);
        await page.evaluate(() => { window.__tnew.parent.appendChild(window.__tnew.b); window.WsCards.refreshLaunch(); });
        assert.equal(await launch(page, 'term').isVisible(), true, theme + ': it returns when the capability does');
        assert.deepEqual(errors, [], theme + ': no errors while gating');
        done.push(theme + ' gating: capability toggles its own card');
        await context.close();
      }

      // ---- drag and drop onto + still pins; the cards dim while a drag runs ----
      {
        const errors = [];
        const context = await browser.newContext({ viewport: { width: 2560, height: 1000 }, colorScheme: theme, locale: 'en-US', reducedMotion: 'reduce' });
        await routeTerminal(context, []);
        await seed(context);
        const { tab, page } = await open(context, errors);
        await plusDot(page).click();
        await until(() => launch(page, 'term').isVisible(), 'cards on + before the drag');
        const from = await grip(page.locator('section.topic[data-topic="alpha"] > .tophead > .tbar'));
        await tab.mouse.move(from.x, from.y);
        await tab.mouse.down();
        await tab.mouse.move(from.x + 14, from.y + 14, { steps: 4 });
        await until(() => page.evaluate(() => document.documentElement.hasAttribute('data-bdrag')), 'drag running');
        const dim = await launch(page, 'term').evaluate(el => +getComputedStyle(el).opacity);
        assert.ok(dim < 1, theme + ': cards step back while dragging');
        const at = await center(page.locator('#bgal .gal-plus'));
        await tab.mouse.move(at.x, at.y, { steps: 8 });
        assert.equal(await page.evaluate(() => document.querySelector('#bgal .gal-plus').classList.contains('drop')), true, 'the page lights as the drop target');
        await tab.mouse.up();
        await until(async () => JSON.stringify(await leaves(page)) === '[["t:alpha"]]', theme + ': drop on the + page docks alpha');
        assert.deepEqual(errors, [], theme + ': no errors after the drop');
        done.push(theme + ' drag-and-drop onto the + page still pins');
        await context.close();
      }
    }
  } finally {
    await browser.close();
  }
  console.log(done.map(d => 'ok  ' + d).join('\n'));
})().catch(e => { console.error(e); process.exit(1); });
