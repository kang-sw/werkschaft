// Run by TestHomeOnboardingWizardBrowser against a fresh real daemon.
// argv: <loginLink> [shotsDir]. Drives the permanent Home setup and guide
// card in headless Chromium: the card on Home with its table of contents and
// live marks, opening on the first unfinished Setup step; the session rail
// docked open on Home at 1440, 1024, and 1700 with a collapsed preference,
// which stays stored, Ctrl+` included; Harnesses readiness; the Companion tiers (on/off, the
// stubbed-empty official catalog, the coming-soon placeholder, bring your own); the
// live tour over the real rail (title card, HUD Previous/Next, finish);
// persisted completion; the Guide chapters with every step's screenshot; a
// reload opening on the Guide; and zero console errors. Waits are
// Playwright's event-driven locator and function waits only.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [login, shots] = process.argv.slice(2);
const origin = new URL(login).origin;
if (shots) fs.mkdirSync(shots, { recursive: true });
// settle waits, in each document, two animation frames (so a just-changed
// media query or class has started its transitions) and then for every
// finite CSS animation or transition to finish. A screenshot taken after it
// shows the resting state instead of a mid-fade frame.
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

// accountStatus is the fixture account read: Antigravity needs a sign-in, Pi
// is not installed. Claude Code and Codex come from the daemon's support stub.
const accountStatus = {
  harness_auth: [{ harness: 'agy', label: 'Antigravity', probed: true, available: true, auth_required: true, sign_in: { state: 'idle' } }],
  pi_runtime: { installed: false, installing: false }
};

async function stubRoutes(context) {
  await context.route(url => url.origin === origin && url.pathname === '/rail/usage', route =>
    route.fulfill({ json: { entries: [], warnPercent: 80, critPercent: 95 } }));
  await context.route(url => url.origin === origin && url.pathname === '/tracker/stores', route =>
    route.fulfill({ json: { rev: 1, stores: [] } }));
  await context.route(url => url.origin === origin && url.pathname === '/api/account/status', route =>
    route.fulfill({ json: accountStatus }));
  // The shipped official catalog lists real packs hosted on GitHub; this test
  // stays offline, so the official fetch answers an empty catalog and an
  // install (which the empty state never offers) fails loudly.
  await context.route(url => url.origin === origin && url.pathname === '/api/companion/sources/fetch', route =>
    route.fulfill({ json: { listing: { source: 'official', kind: 'zip', official: true, name: 'Werkschaft official packs', packs: [], errors: [] } } }));
  await context.route(url => url.origin === origin && url.pathname === '/api/companion/sources/install', route =>
    route.fulfill({ status: 500, json: { error: 'the offline onboarding test must not install' } }));
}

async function homeFrame(page) {
  const handle = await page.locator('#frames iframe.sframe.on').elementHandle();
  const frame = await handle.contentFrame();
  await frame.locator('#grid .dlanding .wob[data-onboarding="card"]').waitFor();
  return frame;
}

// layout reads the shell's session rail and the shown Home frame's card
// against the window (the frame fills it), the Home rail mark, and the
// stored rail preference.
async function layout(page, home) {
  const shell = await page.evaluate(() => {
    const el = document.querySelector('#rail'), r = el.getBoundingClientRect(), cs = getComputedStyle(el);
    return {
      mark: document.documentElement.hasAttribute('data-home-rail'),
      collapsed: document.documentElement.getAttribute('data-rail-collapsed'),
      pref: localStorage.getItem('ws.dashboard.railCollapsed'),
      shown: cs.display !== 'none' && cs.visibility === 'visible' && r.width > 0,
      left: r.left, right: r.right, top: r.top, bottom: r.bottom, vw: innerWidth, vh: innerHeight,
      scrim: (() => { const s = document.querySelector('.rscrim'); return !!s && getComputedStyle(s).display !== 'none' && s.getBoundingClientRect().width > 0; })()
    };
  });
  const frame = await home.evaluate(() => {
    const box = document.querySelector('.dlanding'), b = box.getBoundingClientRect();
    const card = document.querySelector('.wob').getBoundingClientRect();
    const toc = document.querySelector('.wob-toc').getBoundingClientRect();
    const mid = b.left + box.clientLeft + box.clientWidth / 2;
    return {
      cardLeft: card.left, cardRight: card.right, cardWidth: card.width, tocWidth: toc.width, tocTop: toc.top, mainTop: document.querySelector('.wob-main').getBoundingClientRect().top,
      off: Math.abs((card.left + card.right) / 2 - mid), across: box.scrollWidth > box.clientWidth || document.documentElement.scrollWidth > document.documentElement.clientWidth,
      // the landing stays its own window-tall scroll box; the document never scrolls
      own: b.bottom <= innerHeight + 0.5 && document.documentElement.scrollHeight <= document.documentElement.clientHeight + 0.5
    };
  });
  return Object.assign(shell, frame);
}
function docked(l, what) {
  assert.equal(l.mark, true, what + ': Home marks the rail docked');
  assert.equal(l.shown, true, what + ': the rail is hidden');
  assert.equal(l.scrim, false, what + ': a scrim covers Home');
  assert.ok(Math.abs(l.left) < 0.5, what + ': rail left ' + l.left);
  assert.ok(l.right >= 200, what + ': rail right ' + l.right);
  assert.ok(l.bottom <= l.vh + 0.5 && l.bottom > l.vh - 60, what + ': rail bottom ' + l.bottom + ' of ' + l.vh);
  assert.ok(l.cardLeft >= l.right, what + ': the card slips under the rail (' + l.cardLeft + ' < ' + l.right + ')');
  assert.ok(l.cardRight <= l.vw, what + ': the card runs off the window');
  assert.ok(l.off < 2, what + ': the card is off centre by ' + l.off);
  assert.equal(l.across, false, what + ': Home scrolls across');
  assert.equal(l.own, true, what + ': the landing is not its own scroll box');
}

const chip = async (home, id) => (await home.locator(`.wob-card[data-harness="${id}"] .wob-chip`).textContent()).trim();
const toc = (home, id) => home.locator(`.wob-toc-item[data-chapter="${id}"]`);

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
    await page.goto(login);
    await page.locator('#frames iframe.sframe.on').waitFor();
    let home = await homeFrame(page);
    const pref = await page.evaluate(() => localStorage.getItem('ws.dashboard.railCollapsed'));

    // --- the card opens on the first unfinished step --------------------------------
    await home.locator('.wob[data-chapter="vrm"]').waitFor();
    assert.equal(await home.locator('.dlanding').getAttribute('data-onboarding'), 'card');
    assert.equal(await home.locator('#guide .dguide').count(), 1, 'the guide stays in the DOM');
    assert.equal(await home.locator('#guide .dguide').isHidden(), true, 'the card replaces the guide');
    assert.deepEqual(await home.locator('.wob-toc-item').evaluateAll(n => n.map(b => b.dataset.chapter)),
      ['harness', 'vrm', 'tour', 'guide-sessions', 'guide-board', 'guide-files']);
    assert.equal(await toc(home, 'harness').getAttribute('data-status'), 'done', 'a ready harness checks Harnesses');
    assert.equal(await toc(home, 'vrm').getAttribute('aria-current'), 'step');
    assert.equal((await home.locator('[data-onboarding-badge]').textContent()).trim(), '1 of 3 done');
    assert.equal(await home.locator('[data-onboarding-skip], [data-onboarding-replay]').count(), 0, 'no Skip, no Replay');
    docked(await layout(page, home), '1440');
    const tour = await page.evaluate(() => WsOnboarding.tour.filterSteps(WsOnboarding.tour.messages(wsT), [document], 'x').map(s => s.target.selector));
    assert.equal(tour[0], '#rail .rail-session-panel', 'the tour frames the docked session list, not the rail button: ' + tour.join(' '));
    assert.ok(tour.includes('#rail .radd[data-add="ws"]') || tour.includes('#rail .rail-empty-add'), 'the tour frames + Add workspace: ' + tour.join(' '));

    // --- Harnesses ------------------------------------------------------------------
    await toc(home, 'harness').click();
    await home.locator('.wob-card[data-harness="claude"][data-state="ready"]').waitFor();
    assert.equal(await home.locator('.wob-card[data-harness="codex"]').getAttribute('data-state'), 'missing');
    assert.equal(await home.locator('.wob-card[data-harness="agy"]').getAttribute('data-state'), 'signin');
    assert.deepEqual([await chip(home, 'claude'), await chip(home, 'agy'), await chip(home, 'codex')], ['Ready', 'Sign in required', 'Not installed']);
    assert.equal(await home.locator('[data-onboarding-pi="missing"]').count(), 1, 'Pi is an optional row');
    assert.equal(await home.locator('.wob-back').isHidden(), true);
    await shot(page, 'v2-step1-harness-dark-1440.png', home);
    await page.emulateMedia({ colorScheme: 'light' });
    await home.waitForFunction(() => matchMedia('(prefers-color-scheme: light)').matches);
    await shot(page, 'v2-step1-harness-light-1440.png', home);
    await page.emulateMedia({ colorScheme: 'dark' });
    await home.waitForFunction(() => matchMedia('(prefers-color-scheme: dark)').matches);

    // --- Companion: on/off, the official cast, bring your own ----------------------------
    await home.locator('.wob-next').click();
    const vrm = home.locator('.wob-vrm[data-state="empty"]');
    await vrm.waitFor();
    assert.deepEqual(await home.locator('.wob-feat').evaluateAll(n => n.map(f => f.dataset.feature)), ['avatar', 'chat', 'guide']);
    if (await vrm.getAttribute('data-enabled') === 'on') {
      await home.locator('[data-onboarding-enabled="off"]').click();
      await home.locator('.wob-vrm[data-enabled="off"]').waitFor();
    }
    assert.equal(await home.locator('.wob-tier[data-tier="byo"]').getAttribute('data-dim'), '1', 'off dims the avatar tiers');
    assert.equal(await home.locator('[data-onboarding-official]').isDisabled(), true, 'off makes the avatar tiers inert');
    await home.locator('[data-onboarding-enabled="on"]').click();
    await home.locator('.wob-vrm[data-enabled="on"] .wob-tier[data-tier="official"]:not([data-dim])').waitFor();
    assert.equal(await home.locator('[data-onboarding-enabled="on"]').getAttribute('aria-checked'), 'true');
    assert.equal(await home.locator('[data-onboarding-official]').isEnabled(), true);
    await home.locator('[data-onboarding-official]').click();
    const note = home.locator('[data-onboarding-official-note="empty"]');
    await note.waitFor();
    assert.match(await note.textContent(), /publishing soon/i, 'an empty catalog gets the honest note');
    assert.equal(await home.locator('[data-onboarding-official]').isDisabled(), true);
    assert.equal((await home.locator('.wob-castcard[data-cast="male"] .wob-pill').textContent()).trim(), 'Coming soon');
    assert.equal(await home.locator('.wob-castcard[data-cast="male"] button').count(), 0);
    assert.equal(await home.locator('[data-onboarding-drop="empty"]').isVisible(), true);
    assert.equal(await home.locator('[data-onboarding-file]').getAttribute('accept'), '.vrm');
    assert.equal(await home.locator('[data-onboarding-settings="companion"]').isVisible(), true);
    assert.equal(await toc(home, 'vrm').getAttribute('data-status'), 'todo', 'on without an avatar is not done');
    await home.locator('.wob-main').evaluate(el => el.scrollIntoView({ block: 'start' }));
    await shot(page, 'v2-step2-companion-dark.png', home);

    // --- Live tour over the shell ----------------------------------------------------
    await home.locator('.wob-next').click();
    await home.locator('.wob-tour[data-phase="intro"]').waitFor();
    await home.locator('[data-onboarding-tour-start]').click();
    const intro = page.locator('.dg-intro');
    await intro.waitFor();
    assert.match(await intro.textContent(), /Welcome to Werkschaft/, 'the Game Intro title card plays');
    await home.locator('.wob-tour[data-phase="running"]').waitFor();
    const badge = page.locator('.dg-hud-badge');
    await badge.waitFor();
    const total = Number((await badge.textContent()).match(/(\d+)\s*$/)[1]);
    assert.ok(total >= 5, 'the docked rail, search, Settings, and Home are framed, got ' + total);
    assert.match(await badge.textContent(), /^1\b/);
    assert.equal(await page.locator('.dg-hud-prev').isHidden(), true);
    await intro.waitFor({ state: 'detached' });
    await shot(page, 'v2-step3-tour-live-dark.png', home);
    await page.locator('.dg-hud-next').click();
    await page.locator('.dg-hud-badge', { hasText: new RegExp('^2\\b') }).waitFor();
    await home.locator('.wob-tour-status', { hasText: '2 / ' + total }).waitFor();
    await page.locator('.dg-hud-prev').click();
    await page.locator('.dg-hud-badge', { hasText: new RegExp('^1\\b') }).waitFor();
    for (let i = 1; i < total; i++) await page.locator('.dg-hud-next').click();
    const finish = page.locator('.dg-hud-finish');
    await finish.waitFor();
    assert.equal((await finish.textContent()).trim(), 'Done');
    await finish.click();
    await home.locator('[data-onboarding-done]').waitFor();
    await home.locator('[data-onboarding-badge][data-state="done"]').waitFor();
    assert.equal(await toc(home, 'tour').getAttribute('data-status'), 'done');
    assert.equal(await home.evaluate(() => localStorage.getItem('ws.onboarding.done')), '1');
    const stored = await home.evaluate(async () => {
      const r = await fetch('/api/config/snapshot?scope=global', { credentials: 'same-origin' });
      const e = ((await r.json()).entries || []).find(x => x.key === 'dashboard.onboarding_completed');
      return e ? e.value : null;
    });
    assert.ok(stored === true || stored === 'true', 'completion is persisted globally, got ' + JSON.stringify(stored));
    assert.equal(await page.locator('.dg-hud').count() === 0 || await page.locator('.dg-hud').isHidden(), true, 'the guide HUD is gone');

    // --- the Guide chapters ------------------------------------------------------------
    await home.locator('[data-onboarding-guide]').click();
    await home.locator('.wob[data-chapter="guide-sessions"] .wob-gstep').first().waitFor();
    const seen = [];
    for (const id of ['guide-sessions', 'guide-board', 'guide-files']) {
      await toc(home, id).click();
      await home.locator(`.wob-guide[data-onboarding-step="${id}"]`).waitFor();
      const rows = await home.locator('.wob-gstep').evaluateAll(n => n.map(li => ({
        step: li.dataset.step, title: li.querySelector('.wob-gstep-title').textContent.trim(),
        shown: [...li.querySelectorAll('.dshot img')].filter(i => getComputedStyle(i).display !== 'none').map(i => i.className)
      })));
      seen.push(...rows);
      if (id === 'guide-sessions') {
        await home.waitForFunction(() => { const i = [...document.querySelectorAll('.wob-gstep .dshot img')].find(x => getComputedStyle(x).display !== 'none'); return i && i.complete && i.naturalWidth > 0; });
        await shot(page, 'v2-step4-guide-dark.png', home);
      }
    }
    assert.deepEqual(seen.map(r => r.step), ['open', 'workspace', 'new', 'ask', 'board', 'answer', 'files', 'settings'], 'every guide step is kept');
    assert.ok(seen.every(r => r.title), 'every step keeps its title');
    assert.deepEqual(seen.map(r => r.shown.join()), Array(8).fill('dshot-d'), 'each step shows its dark screenshot');

    // --- reload: the server value opens the Guide --------------------------------------
    await home.evaluate(() => localStorage.removeItem('ws.onboarding.done'));
    await page.reload();
    home = await homeFrame(page);
    await home.locator('.wob[data-chapter="guide-sessions"]').waitFor();
    await home.locator('[data-onboarding-badge][data-state="done"]').waitFor();
    assert.equal((await home.locator('[data-onboarding-badge]').textContent()).trim(), 'Setup complete');

    // --- narrow: the rail stays docked and the card fits ----------------------------------
    await page.setViewportSize({ width: 1024, height: 768 });
    await settle(page, home);
    let l = await layout(page, home);
    docked(l, '1024');
    assert.ok(l.tocWidth <= 200.5, '1024: the contents column narrows, got ' + l.tocWidth);
    await toc(home, 'harness').click();
    await home.locator('.wob-card[data-harness="claude"]').waitFor();
    await shot(page, 'v2-step1-narrow-1024.png', home);
    // Ctrl+` on Home (from the frame, then from the shell) leaves the docked
    // rail and the stored preference alone: no overlay class, no write.
    for (const from of ['frame', 'shell']) {
      if (from === 'shell') await page.locator('.rail-home').focus();
      await page.keyboard.press('Control+Backquote');
      await settle(page, home);
      l = await layout(page, home);
      docked(l, '1024 Ctrl+` from the ' + from);
      assert.equal(await page.evaluate(() => document.documentElement.classList.contains('rail-open')), false, '1024 Ctrl+` from the ' + from + ' opens no rail overlay');
      assert.equal(l.pref, pref, '1024 Ctrl+` from the ' + from + ' keeps the rail preference');
    }
    await page.setViewportSize({ width: 560, height: 800 });
    await settle(page, home);
    l = await layout(page, home);
    assert.ok(l.mainTop > l.tocTop, '560: the contents stack above the chapter');
    assert.equal(l.across, false, '560: Home scrolls across');

    // --- wide with a collapsed preference: Home docks the rail, the preference stays -------
    assert.equal(await page.evaluate(() => localStorage.getItem('ws.dashboard.railCollapsed')), pref, 'Home never writes the rail preference');
    await page.evaluate(() => localStorage.setItem('ws.dashboard.railCollapsed', '1'));
    await page.setViewportSize({ width: 1700, height: 900 });
    await page.reload();
    home = await homeFrame(page);
    await settle(page, home);
    l = await layout(page, home);
    assert.equal(l.collapsed, 'true', '1700: the collapsed preference applies');
    docked(l, '1700 collapsed');
    assert.equal(l.pref, '1', '1700: the preference stays stored');
    await page.locator('.rail-home').focus();
    await page.keyboard.press('Control+Backquote');
    await settle(page, home);
    l = await layout(page, home);
    assert.equal(l.collapsed, 'true', '1700: Ctrl+` on Home keeps the collapsed state');
    assert.equal(l.pref, '1', '1700: Ctrl+` on Home keeps the stored preference');
    docked(l, '1700 collapsed after Ctrl+`');

    // --- Settings loaded at /settings over Home, then closed ------------------------------
    // Closing names the Home route (the rail docks at 1440), and Home reads the
    // config again: a completion reset while the modal was open shows at once.
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto(origin + '/settings?section=dashboard');
    await page.locator('#workflow-settings[open] iframe').waitFor();
    home = await homeFrame(page);
    assert.equal(await page.evaluate(() => document.documentElement.hasAttribute('data-home-rail')), false, '/settings is not Home yet');
    await home.locator('[data-onboarding-badge][data-state="done"]').waitFor();
    const reset = await page.evaluate(() => fetch('/api/config/set', { method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ scope: 'global', key: 'dashboard.onboarding_completed', value: false }) }).then(r => r.ok));
    assert.equal(reset, true, 'the completion reset is saved');
    await page.evaluate(() => document.getElementById('workflow-settings').dispatchEvent(new Event('cancel', { cancelable: true })));
    await page.waitForFunction(() => location.pathname === '/' && document.documentElement.hasAttribute('data-home-rail'));
    await home.locator('[data-onboarding-badge][data-state="progress"]').waitFor();
    assert.equal(await home.evaluate(() => localStorage.getItem('ws.onboarding.done')), null, 'the completion cache follows the reset');
    await settle(page, home);
    docked(await layout(page, home), '1440 after closing /settings');

    assert.deepEqual(problems, [], 'zero console errors');
    console.log('onboarding card: ok (' + total + ' tour steps)');
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err && err.stack || err);
  process.exit(1);
});
