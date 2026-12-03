// Run by TestOnboardingReleaseNotesBrowser against a real daemon.
// argv: <loginLink> [shotsDir].
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [login, shots] = process.argv.slice(2);
const origin = new URL(login).origin;
if (shots) fs.mkdirSync(shots, { recursive: true });

function parseSemver(v) {
  const m = /^v?(\d+)\.(\d+)\.(\d+)$/.exec(String(v || '').trim());
  return m ? [Number(m[1]), Number(m[2]), Number(m[3])] : [0, 0, 0];
}

function compareSemverDesc(a, b) {
  const pa = parseSemver(a.version);
  const pb = parseSemver(b.version);
  for (let i = 0; i < 3; i++) {
    if (pb[i] !== pa[i]) return pb[i] - pa[i];
  }
  return 0;
}

function loadReleaseNoteFixtures() {
  const dir = path.resolve(__dirname, '..', 'release_notes');
  const files = fs.readdirSync(dir).filter(f => f.endsWith('.json'));
  const records = files.map(f => JSON.parse(fs.readFileSync(path.join(dir, f), 'utf8')));
  records.sort(compareSemverDesc);
  return records;
}

async function settle(...docs) {
  for (const d of docs) {
    await d.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
    await d.waitForFunction(() => document.getAnimations().every(a =>
      a.playState !== 'running' || a.effect.getComputedTiming().iterations === Infinity));
  }
}

const shot = async (page, name, ...docs) => {
  if (!shots) return;
  await settle(page, ...docs);
  await page.screenshot({ path: path.join(shots, name) });
};

async function stubRoutes(context) {
  await context.route(url => url.origin === origin && url.pathname === '/rail/usage', route =>
    route.fulfill({ json: { entries: [], warnPercent: 80, critPercent: 95 } }));
  await context.route(url => url.origin === origin && url.pathname === '/tracker/stores', route =>
    route.fulfill({ json: { rev: 1, stores: [] } }));
  await context.route(url => url.origin === origin && url.pathname === '/api/account/status', route =>
    route.fulfill({ json: { harness_auth: [], pi_runtime: { installed: false, installing: false } } }));
  await context.route(url => url.origin === origin && url.pathname === '/api/companion/brain', route =>
    route.fulfill({ json: { replyId: '', ready: false } }));
}

async function homeFrame(page) {
  const handle = await page.locator('#frames iframe.sframe.on').elementHandle();
  const frame = await handle.contentFrame();
  await frame.locator('#grid .dlanding .wob[data-onboarding="card"]').waitFor();
  return frame;
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  const problems = [];
  try {
    const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, colorScheme: 'dark', locale: 'en-US', serviceWorkers: 'block' });
    await stubRoutes(context);
    const page = await context.newPage();
    page.setDefaultTimeout(10000);
    page.on('pageerror', e => problems.push('pageerror: ' + (e.stack || e.message)));
    page.on('console', m => { if (m.type() === 'error') problems.push('console.error: ' + m.text()); });
    page.on('response', r => { if (r.status() >= 400) problems.push('http ' + r.status() + ' ' + r.url()); });

    const pinTheme = (pg, theme) => Promise.all(pg.frames().map(f => f.evaluate(t => document.documentElement.setAttribute('data-theme', t), theme)));

    await page.goto(login);
    await page.locator('#frames iframe.sframe.on').waitFor();
    let home = await homeFrame(page);

    // 1. Wide load ALWAYS starts collapsed (1440x900): badge visible, side card & popover hidden
    const side = home.locator('[data-wob-slot="release-notes"]');
    const badgeSlot = home.locator('[data-wob-slot="release-notes-badge"]');
    const badgeBtn = home.locator('[data-wob-rn="badge"]');
    const dot = home.locator('[data-wob-rn="unread"]');
    const pop = home.locator('[data-wob-rn="popover"]');
    await badgeBtn.waitFor();
    assert.equal(await side.isHidden(), true, 'side card starts collapsed on 1440px wide');
    assert.equal(await badgeSlot.isVisible(), true, 'badge visible on initial wide load');
    assert.equal(await pop.isHidden(), true, 'popover closed on initial wide load');
    assert.equal(await dot.isVisible(), true, 'unread dot visible before opening popover');
    await shot(page, 'rn-wide-collapsed-dark.png', home);

    // 2. Click badge -> opens popover, clears unread dot, persists readVersion, Pin expands side card
    const wobWidthCollapsed = await home.locator('.wob').evaluate(el => el.getBoundingClientRect().width);
    await badgeBtn.click();
    await pop.waitFor();

    const records = loadReleaseNoteFixtures();
    assert.ok(records.length >= 2, 'at least two embedded release note fixtures available');
    const latestVer = await pop.locator('[data-wob-rn="version"]').inputValue();
    const latestRecord = records.find(r => r.version === latestVer);
    assert.ok(latestRecord, 'selected version ' + latestVer + ' exists in embedded release_notes/*.json');
    const altRecord = records.find(r => r.version !== latestRecord.version);
    assert.ok(altRecord, 'alternate embedded release note version exists');
    const enLocale = latestRecord.locales.en;
    const koLocale = latestRecord.locales.ko;
    const jaLocale = latestRecord.locales.ja;
    assert.notEqual(koLocale.items[0].title, enLocale.items[0].title, 'ko fixture differs from en');
    assert.notEqual(jaLocale.items[0].title, enLocale.items[0].title, 'ja fixture differs from en');

    assert.equal(await dot.isHidden(), true, 'unread dot cleared on open');
    assert.equal(await home.evaluate(() => localStorage.getItem('ws.onboarding.releaseNotes.readVersion')), latestRecord.version);
    assert.equal(await pop.locator('[data-wob-rn="pin"]').isVisible(), true, 'Pin button visible on wide collapsed popover');

    const popRect = await home.evaluate(() => {
      const r = document.querySelector('[data-wob-rn="popover"]').getBoundingClientRect();
      return { left: r.left, top: r.top, right: r.right, bottom: r.bottom, vw: innerWidth, vh: innerHeight };
    });
    assert.ok(popRect.left >= 0 && popRect.right <= popRect.vw + 1, 'popover unclipped horizontally');
    assert.ok(popRect.top >= 0 && popRect.bottom <= popRect.vh + 1, 'popover unclipped vertically');

    await pop.locator('[data-wob-rn="pin"]').click();
    await side.locator('.wob-rn-card').waitFor();
    assert.equal(await side.isVisible(), true, 'Pin expands side card');
    assert.equal(await badgeSlot.isHidden(), true, 'badge hidden when side card expanded');

    const wideGeom = await home.evaluate(() => {
      const box = document.querySelector('.dlanding'), b = box.getBoundingClientRect();
      const stage = document.querySelector('.wob-stage').getBoundingClientRect();
      const wob = document.querySelector('.wob').getBoundingClientRect();
      const rn = document.querySelector('[data-wob-slot="release-notes"]').getBoundingClientRect();
      const mid = b.left + box.clientLeft + box.clientWidth / 2;
      return {
        wobWidth: wob.width,
        rnWidth: rn.width,
        off: Math.abs((stage.left + stage.right) / 2 - mid),
        overflowX: box.scrollWidth > box.clientWidth || document.documentElement.scrollWidth > document.documentElement.clientWidth
      };
    });
    assert.ok(wideGeom.rnWidth >= 260 && wideGeom.rnWidth <= 284, 'side card ~272px wide, got ' + wideGeom.rnWidth);
    assert.ok(wobWidthCollapsed > wideGeom.wobWidth + 100, '.wob reclaims width when Release Notes is collapsed');
    assert.ok(wideGeom.off < 2, '.wob-stage centered, off=' + wideGeom.off);
    assert.equal(wideGeom.overflowX, false, 'zero horizontal overflow on wide');

    const enText = await side.innerText();
    assert.match(enText, /What's New/);
    assert.ok(enText.includes(enLocale.subtitle), 'displays latest English release note subtitle');
    assert.ok(enText.includes(enLocale.items[0].title), 'displays latest English release note title');
    assert.ok(enText.includes(enLocale.items[0].body), 'displays latest English release note body');
    assert.equal(enText.includes('/settings?section='), false, 'no raw settings URL in release notes');

    await shot(page, 'rn-wide-expanded-dark.png', home);
    await pinTheme(page, 'light');
    await shot(page, 'rn-wide-expanded-light.png', home);
    await pinTheme(page, 'dark');

    // 3. Version switching (latest <-> alternate embedded version) + manual collapse
    const verSel = side.locator('[data-wob-rn="version"]');
    const altEnLocale = altRecord.locales.en;
    assert.equal(await verSel.inputValue(), latestRecord.version);
    await verSel.selectOption(altRecord.version);
    await side.locator('.wob-rn-item-title', { hasText: altEnLocale.items[0].title }).waitFor();
    const altText = await side.innerText();
    assert.ok(altText.includes(altRecord.date));
    assert.ok(altText.includes(altEnLocale.subtitle), 'displays alternate English release note subtitle');
    await side.locator('[data-wob-rn="version"]').selectOption(latestRecord.version);
    await side.locator('.wob-rn-item-title', { hasText: enLocale.items[0].title }).waitFor();

    await side.locator('[data-wob-rn="collapse"]').click();
    assert.equal(await side.isHidden(), true, 'side card hidden after collapse');
    assert.equal(await badgeSlot.isVisible(), true, 'badge visible in TOC head row');

    // Reload -> ALWAYS starts collapsed (even if storage had legacy "0" or was pinned prior)
    await home.evaluate(() => localStorage.setItem('ws.onboarding.releaseNotes.collapsed', '0'));
    await page.reload();
    home = await homeFrame(page);
    await home.locator('[data-wob-slot="release-notes-badge"] [data-wob-rn="badge"]').waitFor();
    assert.equal(await home.locator('[data-wob-slot="release-notes"]').isHidden(), true, 'reload always starts collapsed');
    assert.equal(await home.locator('[data-wob-rn="popover"]').isHidden(), true, 'reload keeps popover closed');

    // 3b. Ultra-wide (2000x900) verifies 1600px horizontal max-width (collapsed & expanded)
    await page.setViewportSize({ width: 2000, height: 900 });
    await settle(page, home);
    const ultrawideCollapsed = await home.evaluate(() => ({
      stage: document.querySelector('.wob-stage').getBoundingClientRect().width,
      wob: document.querySelector('.wob').getBoundingClientRect().width
    }));
    assert.ok(ultrawideCollapsed.stage >= 1598 && ultrawideCollapsed.stage <= 1602, '.wob-stage spans 1600px, got ' + ultrawideCollapsed.stage);
    assert.ok(ultrawideCollapsed.wob >= 1598 && ultrawideCollapsed.wob <= 1602, 'collapsed .wob expands to 1600px, got ' + ultrawideCollapsed.wob);
    await home.locator('[data-wob-rn="badge"]').click();
    await home.locator('[data-wob-rn="popover"] [data-wob-rn="pin"]').click();
    await home.locator('[data-wob-slot="release-notes"] .wob-rn-card').waitFor();
    const ultrawideExpanded = await home.evaluate(() => ({
      stage: document.querySelector('.wob-stage').getBoundingClientRect().width,
      wob: document.querySelector('.wob').getBoundingClientRect().width
    }));
    assert.ok(ultrawideExpanded.stage >= 1598 && ultrawideExpanded.stage <= 1602, 'expanded .wob-stage spans 1600px, got ' + ultrawideExpanded.stage);
    assert.ok(ultrawideExpanded.wob >= 1300 && ultrawideExpanded.wob <= 1320, 'expanded .wob shares 1600px stage cleanly, got ' + ultrawideExpanded.wob);

    // 4. Narrow viewport (1024x800): auto-hides side card, shows badge, popover hides Pin, Escape restores focus
    await page.setViewportSize({ width: 1024, height: 800 });
    await settle(page, home);
    assert.equal(await home.locator('[data-wob-slot="release-notes"]').isHidden(), true, 'narrow hides side card');
    assert.equal(await home.locator('[data-wob-slot="release-notes-badge"]').isVisible(), true, 'narrow shows badge');
    await home.locator('[data-wob-rn="badge"]').click();
    await home.locator('[data-wob-rn="popover"]').waitFor();
    assert.equal(await home.locator('[data-wob-rn="popover"] [data-wob-rn="pin"]').isHidden(), true, 'narrow hides Pin button');
    const narrowPop = await home.evaluate(() => {
      const r = document.querySelector('[data-wob-rn="popover"]').getBoundingClientRect();
      return { left: r.left, top: r.top, right: r.right, bottom: r.bottom, vw: innerWidth, vh: innerHeight };
    });
    assert.ok(narrowPop.left >= 0 && narrowPop.right <= narrowPop.vw + 1, 'narrow popover unclipped horizontally');
    assert.ok(narrowPop.top >= 0 && narrowPop.bottom <= narrowPop.vh + 1, 'narrow popover unclipped vertically');
    await shot(page, 'rn-narrow-popup-dark.png', home);

    await home.locator('[data-wob-rn="badge"]').press('Escape');
    assert.equal(await home.locator('[data-wob-rn="popover"]').isHidden(), true, 'Escape closes popover');
    assert.equal(await home.evaluate(() => document.activeElement && document.activeElement.getAttribute('data-wob-rn')), 'badge', 'Escape returns focus to badge');

    // 5. Dashboard language switch (ko, ja) + Ch. 2 workflow.lang independence (Decision (46)=a)
    await page.setViewportSize({ width: 1440, height: 900 });
    await context.addCookies([{ name: 'ws_dashboard_lang', value: 'ko', url: origin }]);
    await page.reload();
    home = await homeFrame(page);
    await home.locator('[data-wob-rn="badge"]').click();
    await home.locator('[data-wob-rn="popover"] [data-wob-rn="pin"]').click();
    await home.locator('[data-wob-slot="release-notes"] .wob-rn-card').waitFor();
    const koText = await home.locator('[data-wob-slot="release-notes"]').innerText();
    assert.match(koText, /새 소식/, 'Korean chrome title');
    assert.ok(koText.includes(koLocale.subtitle), 'Korean release note subtitle from fixture');
    assert.ok(koText.includes(koLocale.items[0].title), 'Korean release note title from fixture');
    assert.ok(koText.includes(koLocale.items[0].body), 'Korean release note body from fixture');
    assert.equal(koText.includes(enLocale.items[0].title), false, 'Korean view does not fall back to English title');

    await context.addCookies([{ name: 'ws_dashboard_lang', value: 'ja', url: origin }]);
    await page.reload();
    home = await homeFrame(page);
    await home.locator('[data-wob-rn="badge"]').click();
    await home.locator('[data-wob-rn="popover"] [data-wob-rn="pin"]').click();
    await home.locator('[data-wob-slot="release-notes"] .wob-rn-card').waitFor();
    const jaText = await home.locator('[data-wob-slot="release-notes"]').innerText();
    assert.match(jaText, /新着情報/, 'Japanese chrome title');
    assert.ok(jaText.includes(jaLocale.subtitle), 'Japanese release note subtitle from fixture');
    assert.ok(jaText.includes(jaLocale.items[0].title), 'Japanese release note title from fixture');
    assert.ok(jaText.includes(jaLocale.items[0].body), 'Japanese release note body from fixture');
    assert.equal(jaText.includes(enLocale.items[0].title), false, 'Japanese view does not fall back to English title');

    // Set ws_dashboard_lang=en, then change Ch. 2 workflow.lang to Korean -> Release Notes stays English!
    await context.addCookies([{ name: 'ws_dashboard_lang', value: 'en', url: origin }]);
    await page.reload();
    home = await homeFrame(page);
    await home.locator('[data-wob-rn="badge"]').click();
    await home.locator('[data-wob-rn="popover"] [data-wob-rn="pin"]').click();
    await home.locator('[data-wob-slot="release-notes"] .wob-rn-card').waitFor();
    await home.locator('.wob-toc-item[data-chapter="workflow"]').click();
    const wfLang = home.locator('[data-wob-config="workflow.lang"]');
    await wfLang.waitFor();
    await wfLang.selectOption('한국어');
    await home.locator('[data-wob-row="workflow.lang"] .wob-row-status[data-kind="ok"]').waitFor();
    const stillEn = await home.locator('[data-wob-slot="release-notes"]').innerText();
    assert.match(stillEn, /What's New/, 'Release Notes chrome remains English after Ch. 2 workflow.lang change');
    assert.ok(stillEn.includes(enLocale.subtitle), 'Release Notes subtitle remains English after Ch. 2 workflow.lang change');
    assert.ok(stillEn.includes(enLocale.items[0].title), 'Release Notes content remains English after Ch. 2 workflow.lang change');
    assert.equal(stillEn.includes(koLocale.items[0].title), false, 'Release Notes content does not switch to Korean');

    assert.deepEqual(problems, [], 'zero console/HTTP/page errors');
    console.log('release notes browser: ok');
  } catch (err) {
    if (problems.length) console.error('BROWSER PROBLEMS:\n' + problems.join('\n'));
    throw err;
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err && err.stack || err);
  process.exit(1);
});
