// Run by TestLandingGuideBrowser against disposable fixture sessions.
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const [base, shots] = process.argv.slice(2);

const WHEEL_QUIESCENCE_MS = 2000;

const host = new URL(base).hostname;
const on = '#frames iframe.on';
const clear = 'rgba(0, 0, 0, 0)';

async function shot(page, name) {
  if (shots) await page.screenshot({ path: path.join(shots, name) });
}

// settle waits for two animation frames in the shell and in the shown
// frame, so a layout change has painted.
async function settle(page) {
  const frames = () => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r)));
  await page.evaluate(frames);
  await page.frameLocator(on).locator('body').evaluate(frames);
}

// fullShot saves the viewport: the viewport-fitted card needs no taller
// capture than the window.
async function fullShot(page, name) {
  if (!shots) return;
  await settle(page);
  await page.screenshot({ path: path.join(shots, name) });
}

// landing reads the shown frame's landing: which lockup variant shows, the
// card in place of the landing's own guide, the lockup's and the card's
// centres against the scroll box's visible area (its client box, the whole
// main area), their order, whether the landing scrolls down or across, which
// and whether anything paints a background
// behind them.
async function landing(page) {
  const frame = page.frameLocator(on);
  await frame.locator('.dlanding[data-onboarding="card"] .wob[data-view="hub"]').waitFor();
  await settle(page);
  return frame.locator('body').evaluate(() => {
    const vis = el => !!el && el.getClientRects().length > 0 && getComputedStyle(el).display !== 'none';
    const box = document.querySelector('.dlanding');
    const g = document.querySelector('#grid').getBoundingClientRect();
    const bx = box.getBoundingClientRect().left + box.clientLeft + box.clientWidth / 2;
    const l = document.querySelector('.dlogo').getBoundingClientRect();
    const card = document.querySelector('.wob');
    const cr = card.getBoundingClientRect();
    const bb = box.getBoundingClientRect();
    return {
      dark: vis(document.querySelector('.dlogo-d')), light: vis(document.querySelector('.dlogo-l')),
      card: vis(card), noGuide: !document.querySelector('.dguide'),
      chapters: [...document.querySelectorAll('.wob-toc-item')].map(b => b.dataset.chapter),
      dx: Math.abs((l.left + l.right) / 2 - bx), gx: Math.abs((cr.left + cr.right) / 2 - bx),
      order: l.bottom <= cr.top, scrolls: box.scrollHeight > box.clientHeight + 1, across: box.scrollWidth > box.clientWidth,
      inside: cr.bottom <= bb.bottom + 1 && l.top >= bb.top - 1,
      width: l.width, gridWidth: g.width, cardWidth: cr.width,
      bg: ['.dlanding', '.dlogo'].map(s => getComputedStyle(document.querySelector(s)).backgroundColor)
    };
  });
}

// root: the lockup over the setup card with nothing behind them, both
// centred across the scroll box's visible area; the card in place of the
// landing's own guide, holding the seven Tutorial Hub chapters; and, from
// tablet width up, a landing that never scrolls (the card fits it and scrolls
// its own chapter body), never across.
function root(r, what, wide = true) {
  assert.equal(r.card, true, what + ': no setup card');
  assert.equal(r.noGuide, true, what + ': deprecated landing guide is absent');
  assert.deepEqual(r.chapters, ['harness', 'workflow', 'vrm', 'tier-routing', 'compaction', 'worktree', 'review-gates'], what + ': chapters');
  assert.ok(r.dx < 2, what + ': lockup off centre horizontally by ' + r.dx);
  assert.ok(r.gx < 2, what + ': card off centre horizontally by ' + r.gx);
  assert.ok(r.order, what + ': the lockup is not above the card');
  if (wide) { assert.ok(!r.scrolls, what + ': the landing scrolls as a page'); assert.ok(r.inside, what + ': the card leaves the landing'); }
  assert.ok(!r.across, what + ': the landing scrolls across');
  assert.ok(r.cardWidth <= 1600.5, what + ': card width ' + r.cardWidth);
  assert.deepEqual(r.bg, [clear, clear], what + ': a background behind the landing');
  assert.ok(r.width <= 420.5 && r.width >= Math.min(220, r.gridWidth) - 0.5, what + ': lockup width ' + r.width);
}

// span reads the landing's scroll box against the window (the shown frame
// fills it): its edges, the window's size, and the right edge of the
// standing rail's placeholder (0 while the rail overlays), with the box
// scrolled partway so a screenshot shows the scrollbar's thumb.
async function span(page) {
  return page.frameLocator(on).locator('body').evaluate(() => {
    const box = document.querySelector('.dlanding');
    box.scrollTop = Math.round((box.scrollHeight - box.clientHeight) / 3);
    const b = box.getBoundingClientRect();
    const ph = document.querySelector('.rail-ph');
    const rail = ph && getComputedStyle(ph).position !== 'fixed' ? ph.getBoundingClientRect().right : 0;
    return { left: b.left, right: b.right, bottom: b.bottom, vw: document.documentElement.clientWidth, vh: innerHeight, rail, sbar: box.offsetWidth - box.clientWidth };
  });
}

// spans: Home keeps the rail standing at every width, so the scroll box
// runs from the rail's right edge to the window's right and bottom edges,
// and its scrollbar sits at the window's right edge.
function spans(s, what) {
  assert.ok(s.rail > 0, what + ': the rail does not stand on Home');
  assert.ok(Math.abs(s.right - s.vw) < 0.5, what + ': scroll box right edge ' + s.right + ' vs window ' + s.vw);
  assert.ok(Math.abs(s.bottom - s.vh) < 0.5, what + ': scroll box bottom edge ' + s.bottom + ' vs window ' + s.vh);
  assert.ok(s.left > s.rail - 0.5 && s.left - s.rail < 20, what + ': scroll box left edge ' + s.left + ' vs rail ' + s.rail);
}

// wheel turns the wheel over the main area at x, away from the column, and
// reports whether the landing scrolled (its scroll event, or none in 2s).
async function wheel(page, x) {
  const box = page.frameLocator(on).locator('.dlanding');
  const before = await box.evaluate(el => el.scrollTop);
  await page.mouse.move(x, 600);
  await page.mouse.wheel(0, 400);
  return box.evaluate((el, [b, ms]) => new Promise(r => {
    if (el.scrollTop > b) return r(true);
    let t = 0;
    const done = v => { el.removeEventListener('scroll', seen); clearTimeout(t); r(v); };
    const seen = () => { if (el.scrollTop > b) done(true); };
    el.addEventListener('scroll', seen);
    // testwait:allow-negative wait for absence of scroll event after wheel over viewport-fitted landing
    t = setTimeout(() => done(el.scrollTop > b), ms);
  }), [before, WHEEL_QUIESCENCE_MS]);
}

// barShot saves the landing scrolled partway with its scrollbar shown,
// which headless Chromium hides by default, in a browser of its own so the
// checks measure the same layout with or without shots.
async function barShot(scheme, width, name) {
  if (!shots) return;
  const b = await chromium.launch({ headless: true, ignoreDefaultArgs: ['--hide-scrollbars'] });
  try {
    const c = await b.newContext({ viewport: { width, height: 900 }, colorScheme: scheme, locale: 'ko-KR' });
    if (scheme === 'light') await c.addCookies([{ name: 'ws_dashboard_theme', value: 'light', domain: host, path: '/' }]);
    const page = await c.newPage();
    applyDefaultTimeouts(page);
    await page.goto(base + '/');
    const frame = page.frameLocator(on);
    await frame.locator('.dlanding[data-onboarding="card"] .wob[data-view="hub"]').waitFor();
    await span(page);
    await settle(page);
    await page.screenshot({ path: path.join(shots, name) });
  } finally {
    await b.close();
  }
}

// openRail shows the session rail: Home keeps it standing, and on a session
// page below 1600px the rail button slides the drawer in. It first waits
// out any slide still running, then for the rail to rest at the left edge.
async function openRail(page) {
  const still = () => page.waitForFunction(() => document.querySelector('#rail').getAnimations().length === 0);
  const open = () => document.querySelector('#rail') && getComputedStyle(document.querySelector('#rail')).visibility === 'visible' && document.querySelector('#rail').getBoundingClientRect().left >= -0.5;
  await still();
  if (!(await page.evaluate(open))) await page.locator('#railbtn').click();
  await page.waitForFunction(open);
  await still();
}

// shows waits for the shell to show the page at pathname (and hash) in its
// shown frame, its address bar naming it.
async function shows(page, pathname, hash = '') {
  await page.waitForFunction(([p, h]) => {
    const el = document.querySelector('#frames iframe.on');
    if (location.pathname !== p || location.hash !== h || !el) return false;
    try { return el.contentWindow.location.pathname === p && el.contentWindow.location.hash === h; } catch (e) { return false; }
  }, [pathname, hash]);
}

// marked waits for the rail row's open-session mark to read want.
const marked = (page, id, want) => page.waitForFunction(([id, want]) => {
  const el = document.querySelector('#rail .rs[data-rid="' + id + '"]');
  return !!el && el.classList.contains('cur') === want;
}, [id, want]);

(async () => {
  const browser = await chromium.launch({ headless: true });
  const errors = [];
  try {
    const ctx = async (scheme, width, cookies) => {
      const c = await browser.newContext({ viewport: { width, height: 900 }, colorScheme: scheme, locale: 'ko-KR' });
      if (cookies) await c.addCookies(cookies.map(([name, value]) => ({ name, value, domain: host, path: '/' })));
      const page = await c.newPage();
      applyDefaultTimeouts(page);
      page.on('pageerror', e => errors.push(e.message));
      return { c, page };
    };

    // The root, dark: the light-ink lockup over the card at the panel's centre.
    let { c, page } = await ctx('dark', 1440);
    await page.goto(base + '/');
    let r = await landing(page);
    assert.deepEqual([r.dark, r.light], [true, false], 'dark theme shows the light-ink lockup');
    root(r, 'root dark');
    await fullShot(page, 'root-dark-1440.png');
    let s = await span(page);
    await barShot('dark', 1440, 'landing-dark-1440.png');
    spans(s, 'root dark 1440');
    assert.ok(!(await wheel(page, 1420)), 'root dark 1440: the viewport-fitted landing never scrolls');

    // Picking a session opens it; picking it again keeps its view open.
    // The explicit Home button shows the landing and clears the row mark.
    await openRail(page);
    await page.locator('#rail .rs[data-rid="livesession"] .rl').click();
    await shows(page, '/s/livesession');
    await openRail(page);
    await marked(page, 'livesession', true);
    await shot(page, 'selected-row.png');
    await page.locator('#rail .rs[data-rid="livesession"] .rl').click();
    await shows(page, '/s/livesession');
    await marked(page, 'livesession', true);
    await page.locator('.rail-home').click();
    await shows(page, '/');
    r = await landing(page);
    root(r, 'after Home');
    await marked(page, 'livesession', false);
    await settle(page);
    await shot(page, 'after-home.png');

    // Another row still opens as before; Enter on the open row keeps it
    // open. Home returns to /; Back returns to the session, then to /.
    await openRail(page);
    await page.locator('#rail .rs[data-rid="boardsession"] .rl').click();
    await shows(page, '/s/boardsession');
    await openRail(page);
    await page.locator('#rail .rs[data-rid="boardsession"] .rl').focus();
    await page.keyboard.press('Enter');
    await shows(page, '/s/boardsession');
    await page.locator('.rail-home').focus();
    await page.keyboard.press('Enter');
    await shows(page, '/');
    await page.goBack();
    await shows(page, '/s/boardsession');
    await page.goBack();
    await shows(page, '/');
    root(await landing(page), 'back to the landing');
    await c.close();

    // Light: the dark-ink lockup, at the root and after Home (theme is pinned
    // by ws_dashboard_theme cookie; missing cookie defaults to dark).
    ({ c, page } = await ctx('light', 1440, [['ws_dashboard_theme', 'light']]));
    await page.goto(base + '/');
    r = await landing(page);
    assert.deepEqual([r.dark, r.light], [false, true], 'light theme shows the dark-ink lockup');
    root(r, 'root light');
    await fullShot(page, 'root-light-1440.png');
    await openRail(page);
    await page.locator('#rail .rs[data-rid="livesession"] .rl').click();
    await shows(page, '/s/livesession');
    await openRail(page);
    await page.locator('#rail .rs[data-rid="livesession"] .rl').click();
    await shows(page, '/s/livesession');
    await page.locator('.rail-home').click();
    await shows(page, '/');
    root(await landing(page), 'landing light after Home');
    await c.close();

    // A picked theme wins over the OS: light picked on a dark OS, and dark
    // picked on a light one.
    ({ c, page } = await ctx('dark', 1440, [['ws_dashboard_theme', 'light']]));
    await page.goto(base + '/');
    r = await landing(page);
    assert.deepEqual([r.dark, r.light], [false, true], 'picked light on a dark OS shows the dark-ink lockup');
    root(r, 'picked light');
    await c.close();
    ({ c, page } = await ctx('light', 1440, [['ws_dashboard_theme', 'dark']]));
    await page.goto(base + '/');
    r = await landing(page);
    assert.deepEqual([r.dark, r.light], [true, false], 'picked dark on a light OS shows the light-ink lockup');
    root(r, 'picked dark');
    await c.close();

    // Narrow: the rail still stands, and the card beside it clips nothing and
    // never scrolls across.
    ({ c, page } = await ctx('dark', 700));
    await page.goto(base + '/');
    root(await landing(page), 'root dark 700', false);
    await fullShot(page, 'root-dark-700.png');
    s = await span(page);
    await barShot('dark', 700, 'landing-dark-700.png');
    spans(s, 'root dark 700');
    await c.close();

    // Wide, the rail standing: the scroll box spans the main area to the
    // window's right edge, so the wheel scrolls the landing right of the
    // card too, and the card keeps its width and centres in that whole
    // area, not in the 1680px page (root's checks).
    for (const theme of ['dark', 'light']) {
      ({ c, page } = await ctx(theme, 2560, [['ws_dashboard_theme', theme]]));
      await page.goto(base + '/');
      r = await landing(page);
      s = await span(page);
      await barShot(theme, 2560, 'landing-' + theme + '-2560.png');
      root(r, 'root ' + theme + ' 2560');
      spans(s, 'root ' + theme + ' 2560');
      assert.ok(!(await wheel(page, 2500)), 'root ' + theme + ' 2560: the viewport-fitted landing never scrolls');
      await c.close();
    }

    assert.deepEqual(errors, []);
    console.log('PASS: viewport-fitted setup card per theme at / and 700px, the rail standing on Home and the scroll box spanning the main area to the window edge at 700, 1440 and 2560; reselect keeps the view open; Home returns to /; other rows open as before');
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exitCode = 1; });
