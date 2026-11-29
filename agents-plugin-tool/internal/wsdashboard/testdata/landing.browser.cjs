// Run by TestLandingGuideBrowser against disposable fixture sessions.
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, shots] = process.argv.slice(2);

const host = new URL(base).hostname;
const on = '#frames iframe.on';
const clear = 'rgba(0, 0, 0, 0)';
// The Home card's Guide chapters, and the landing's eight steps in order.
const CHAPTERS = ['guide-sessions', 'guide-board', 'guide-files'];
const STEPS = ['open', 'workspace', 'new', 'ask', 'board', 'answer', 'files', 'settings'];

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

// shown loads the open chapter's screenshots of the shown theme (the other
// theme's stay lazy and unfetched) and waits for them.
async function shown(frame) {
  await frame.locator('body').evaluate(() => Promise.all([...document.querySelectorAll('.wob-guide .dshot img')]
    .filter(img => getComputedStyle(img).display !== 'none')
    .map(img => { img.loading = 'eager'; return img.complete && img.naturalWidth ? null : img.decode().catch(() => {}); })));
}

// chapter opens a Guide chapter from the card's table of contents.
async function chapter(frame, id) {
  await frame.locator('.wob-toc-item[data-chapter="' + id + '"]').click();
  await frame.locator('.wob-guide[data-onboarding-step="' + id + '"]').waitFor();
  await shown(frame);
}

// fullShot saves the whole landing: the viewport grows to the landing's
// scroll height (its inner scroll otherwise clips it), the open chapter's
// screenshots load, and the viewport returns.
async function fullShot(page, name) {
  if (!shots) return;
  const size = page.viewportSize();
  const extra = await page.frameLocator(on).locator('.dlanding').evaluate(el => el.scrollHeight - el.clientHeight);
  await page.setViewportSize({ width: size.width, height: size.height + extra });
  await settle(page);
  await shown(page.frameLocator(on));
  await page.screenshot({ path: path.join(shots, name) });
  await page.setViewportSize(size);
  await settle(page);
}

// landing reads the shown frame's landing: which lockup variant shows, the
// card in place of the landing's own guide, every Guide chapter's steps
// (title, the screenshots shown, their theme, whether they loaded and fit
// the card's content column), then, with the first chapter open again, the
// lockup's and the card's centres against the scroll box's visible area (its
// client box, the whole main area), their order, whether the page scrolls
// (down, never across), which guide images the frame fetched, and whether
// anything paints a background behind them.
async function landing(page) {
  const frame = page.frameLocator(on);
  await frame.locator('.dlanding[data-onboarding="card"] .wob').waitFor();
  const rows = [];
  for (const id of CHAPTERS) {
    await chapter(frame, id);
    rows.push(...await frame.locator('body').evaluate(() => {
      const vis = el => !!el && el.getClientRects().length > 0 && getComputedStyle(el).display !== 'none';
      const col = document.querySelector('.wob-main').getBoundingClientRect();
      return [...document.querySelectorAll('.wob-guide .wob-gstep')].map(li => {
        const imgs = [...li.querySelectorAll('.dshot img')].filter(vis);
        const t = li.querySelector('.wob-gstep-title');
        return {
          id: li.dataset.step, title: vis(t) && t.textContent.trim() !== '', shown: imgs.length,
          themes: imgs.map(img => /-(dark|light)-/.exec(img.currentSrc || img.src)[1]),
          loaded: imgs.every(img => img.complete && img.naturalWidth > 0),
          fits: imgs.every(img => img.getBoundingClientRect().right <= col.right + 0.5 && img.getBoundingClientRect().width > 0)
        };
      });
    }));
  }
  await chapter(frame, CHAPTERS[0]);
  const geo = await frame.locator('body').evaluate(() => {
    const vis = el => !!el && el.getClientRects().length > 0 && getComputedStyle(el).display !== 'none';
    const box = document.querySelector('.dlanding');
    const g = document.querySelector('#grid').getBoundingClientRect();
    const bx = box.getBoundingClientRect().left + box.clientLeft + box.clientWidth / 2;
    const l = document.querySelector('.dlogo').getBoundingClientRect();
    const card = document.querySelector('.wob');
    const cr = card.getBoundingClientRect();
    return {
      dark: vis(document.querySelector('.dlogo-d')), light: vis(document.querySelector('.dlogo-l')),
      card: vis(card), guide: vis(document.querySelector('#guide .dguide')),
      dx: Math.abs((l.left + l.right) / 2 - bx), gx: Math.abs((cr.left + cr.right) / 2 - bx),
      order: l.bottom <= cr.top, scrolls: box.scrollHeight > box.clientHeight && box.clientHeight <= innerHeight, across: box.scrollWidth > box.clientWidth,
      width: l.width, gridWidth: g.width, cardWidth: cr.width,
      bg: ['.dlanding', '.dlogo'].map(s => getComputedStyle(document.querySelector(s)).backgroundColor),
      fetched: performance.getEntriesByType('resource').map(e => new URL(e.name).pathname).filter(p => p.startsWith('/s/guide-'))
    };
  });
  return { ...geo, rows };
}

// root: the lockup over the setup and guide card with nothing behind them,
// both centred across the scroll box's visible area; the card in place of
// the landing's own guide; its Guide chapters holding all eight steps in
// order, each titled with one loaded screenshot of the theme shown (the
// other theme's never fetched) that fits the column; and a page that
// scrolls down but never across.
function root(r, what, theme) {
  assert.equal(r.card, true, what + ': no setup and guide card');
  assert.equal(r.guide, false, what + ': the landing\'s own guide shows beside the card');
  assert.deepEqual(r.rows.map(s => s.id), STEPS, what + ': guide steps');
  assert.deepEqual(r.rows.map(s => s.title), Array(8).fill(true), what + ': untitled step');
  assert.deepEqual(r.rows.map(s => s.shown), Array(8).fill(1), what + ': screenshots shown per step');
  assert.deepEqual([...new Set(r.rows.flatMap(s => s.themes))], [theme], what + ': screenshot theme');
  assert.ok(r.rows.every(s => s.loaded), what + ': a screenshot did not load');
  assert.ok(r.rows.every(s => s.fits), what + ': a screenshot overflows the column');
  assert.ok(r.fetched.length > 0 && r.fetched.every(p => p.includes('-' + theme + '-')), what + ': fetched ' + r.fetched.join(' '));
  assert.ok(r.dx < 2, what + ': lockup off centre horizontally by ' + r.dx);
  assert.ok(r.gx < 2, what + ': card off centre horizontally by ' + r.gx);
  assert.ok(r.order, what + ': the lockup is not above the card');
  assert.ok(r.scrolls, what + ': the landing does not scroll as a page');
  assert.ok(!r.across, what + ': the landing scrolls across');
  assert.ok(r.cardWidth <= 1040.5, what + ': card width ' + r.cardWidth);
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
  return box.evaluate((el, b) => new Promise(r => {
    if (el.scrollTop > b) return r(true);
    let t = 0;
    const done = v => { el.removeEventListener('scroll', seen); clearTimeout(t); r(v); };
    const seen = () => { if (el.scrollTop > b) done(true); };
    el.addEventListener('scroll', seen);
    t = setTimeout(() => done(el.scrollTop > b), 2000);
  }), before);
}

// barShot saves the landing scrolled partway with its scrollbar shown,
// which headless Chromium hides by default, in a browser of its own so the
// checks measure the same layout with or without shots.
async function barShot(scheme, width, name) {
  if (!shots) return;
  const b = await chromium.launch({ headless: true, ignoreDefaultArgs: ['--hide-scrollbars'] });
  try {
    const c = await b.newContext({ viewport: { width, height: 900 }, colorScheme: scheme, locale: 'ko-KR' });
    const page = await c.newPage();
    await page.goto(base + '/');
    const frame = page.frameLocator(on);
    await frame.locator('.dlanding[data-onboarding="card"] .wob').waitFor();
    await chapter(frame, CHAPTERS[0]);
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
      page.setDefaultTimeout(10000);
      page.on('pageerror', e => errors.push(e.message));
      return { c, page };
    };

    // The root, dark: the light-ink lockup over the card at the panel's centre.
    let { c, page } = await ctx('dark', 1440);
    await page.goto(base + '/');
    let r = await landing(page);
    assert.deepEqual([r.dark, r.light], [true, false], 'dark theme shows the light-ink lockup');
    root(r, 'root dark', 'dark');
    await fullShot(page, 'root-dark-1440.png');
    if (shots) await page.frameLocator(on).locator('.wob-gstep[data-step="workspace"]').screenshot({ path: path.join(shots, 'step-workspace-dark.png') });
    let s = await span(page);
    await barShot('dark', 1440, 'landing-dark-1440.png');
    spans(s, 'root dark 1440');
    assert.ok(await wheel(page, 1420), 'root dark 1440: the wheel at the right edge does not scroll the landing');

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
    root(r, 'after Home', 'dark');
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
    root(await landing(page), 'back to the landing', 'dark');
    await c.close();

    // Light: the dark-ink lockup, at the root and after Home.
    ({ c, page } = await ctx('light', 1440));
    await page.goto(base + '/');
    r = await landing(page);
    assert.deepEqual([r.dark, r.light], [false, true], 'light theme shows the dark-ink lockup');
    root(r, 'root light', 'light');
    await fullShot(page, 'root-light-1440.png');
    if (shots) await page.frameLocator(on).locator('.wob-gstep[data-step="workspace"]').screenshot({ path: path.join(shots, 'step-workspace-light.png') });
    await openRail(page);
    await page.locator('#rail .rs[data-rid="livesession"] .rl').click();
    await shows(page, '/s/livesession');
    await openRail(page);
    await page.locator('#rail .rs[data-rid="livesession"] .rl').click();
    await shows(page, '/s/livesession');
    await page.locator('.rail-home').click();
    await shows(page, '/');
    root(await landing(page), 'landing light after Home', 'light');
    await c.close();

    // A picked theme wins over the OS: light picked on a dark OS, and dark
    // picked on a light one.
    ({ c, page } = await ctx('dark', 1440, [['ws_dashboard_theme', 'light']]));
    await page.goto(base + '/');
    r = await landing(page);
    assert.deepEqual([r.dark, r.light], [false, true], 'picked light on a dark OS shows the dark-ink lockup');
    root(r, 'picked light', 'light');
    await c.close();
    ({ c, page } = await ctx('light', 1440, [['ws_dashboard_theme', 'dark']]));
    await page.goto(base + '/');
    r = await landing(page);
    assert.deepEqual([r.dark, r.light], [true, false], 'picked dark on a light OS shows the light-ink lockup');
    root(r, 'picked dark', 'dark');
    await c.close();

    // Narrow: the rail still stands, and the card beside it clips nothing and
    // never scrolls across.
    ({ c, page } = await ctx('dark', 700));
    await page.goto(base + '/');
    root(await landing(page), 'root dark 700', 'dark');
    await fullShot(page, 'root-dark-700.png');
    s = await span(page);
    await barShot('dark', 700, 'landing-dark-700.png');
    spans(s, 'root dark 700');
    // An earlier /#guide address lands on the same page.
    await page.goto(base + '/#guide');
    await shows(page, '/', '#guide');
    root(await landing(page), '/#guide', 'dark');
    await c.close();

    // Wide, the rail standing: the scroll box spans the main area to the
    // window's right edge, so the wheel scrolls the landing right of the
    // card too, and the card keeps its width and centres in that whole
    // area, not in the 1680px page (root's checks).
    for (const theme of ['dark', 'light']) {
      ({ c, page } = await ctx(theme, 2560));
      await page.goto(base + '/');
      r = await landing(page);
      s = await span(page);
      await barShot(theme, 2560, 'landing-' + theme + '-2560.png');
      root(r, 'root ' + theme + ' 2560', theme);
      spans(s, 'root ' + theme + ' 2560');
      assert.ok(await wheel(page, 2500), 'root ' + theme + ' 2560: the wheel near the right edge does not scroll the landing');
      await c.close();
    }

    assert.deepEqual(errors, []);
    console.log('PASS: setup and guide card per theme at / and 700px with all eight guide steps, the rail standing on Home and the scroll box spanning the main area to the window edge at 700, 1440 and 2560, only the shown theme fetched; reselect keeps the view open; Home returns to /; other rows open as before');
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exitCode = 1; });
