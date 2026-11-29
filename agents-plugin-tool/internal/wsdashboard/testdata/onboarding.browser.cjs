// Run by TestHomeOnboardingWizardBrowser against a fresh real daemon.
// argv: <loginLink> [shotsDir]. Drives the Home first-launch wizard in
// headless Chromium: auto-open over the guide, Step 1 readiness chips, the
// empty VRM step and Skip, the live tour over the shell (title card, HUD
// Previous/Next, finish), persisted completion, Replay after reload, and zero
// console errors. Waits are Playwright's event-driven locator waits only.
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
}

async function homeFrame(page) {
  const handle = await page.locator('#frames iframe.sframe.on').elementHandle();
  const frame = await handle.contentFrame();
  await frame.locator('#grid .dlanding').waitFor();
  return frame;
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  const problems = [];
  try {
    const context = await browser.newContext({ viewport: { width: 1360, height: 900 }, colorScheme: 'dark', locale: 'en-US', serviceWorkers: 'block' });
    await stubRoutes(context);
    const page = await context.newPage();
    page.setDefaultTimeout(10000);
    page.on('pageerror', e => problems.push('pageerror: ' + (e.stack || e.message)));
    page.on('console', m => { if (m.type() === 'error') problems.push('console.error: ' + m.text()); });
    page.on('response', r => { if (r.status() >= 400) problems.push('http ' + r.status() + ' ' + r.url()); });
    await page.goto(login);
    await page.locator('#frames iframe.sframe.on').waitFor();
    let home = await homeFrame(page);

    // --- auto-open on first launch, Step 1 readiness ----------------------------
    const wizard = home.locator('.wob[data-onboarding="wizard"]');
    await wizard.waitFor();
    assert.equal(await home.locator('.dlanding').getAttribute('data-onboarding'), 'wizard');
    assert.equal(await home.locator('#guide .dguide').count(), 1, '#guide stays in the DOM');
    assert.equal(await home.locator('#guide .dguide').isHidden(), true, 'the guide steps hide under the wizard');
    await home.locator('.wob-card[data-harness="claude"][data-state="ready"]').waitFor();
    assert.equal(await home.locator('.wob-card[data-harness="codex"]').getAttribute('data-state'), 'missing');
    assert.equal(await home.locator('.wob-card[data-harness="agy"]').getAttribute('data-state'), 'signin');
    assert.equal((await home.locator('.wob-card[data-harness="claude"] .wob-chip').textContent()).trim(), 'Ready');
    assert.equal((await home.locator('.wob-card[data-harness="agy"] .wob-chip').textContent()).trim(), 'Sign in required');
    assert.equal((await home.locator('.wob-card[data-harness="codex"] .wob-chip').textContent()).trim(), 'Not installed');
    assert.equal(await home.locator('[data-onboarding-pi="missing"]').count(), 1, 'Pi is an optional row');
    assert.equal(await home.locator('.wob-next').isEnabled(), true, 'one ready harness enables Next');
    assert.equal(await home.locator('[data-onboarding-skip]').isVisible(), true);
    assert.equal(await home.locator('[data-onboarding-continue]').isVisible(), true);
    await shot(page, 'step1-harness-dark.png', home);
    await page.emulateMedia({ colorScheme: 'light' });
    await home.waitForFunction(() => matchMedia('(prefers-color-scheme: light)').matches);
    await shot(page, 'step1-harness-light.png', home);
    await page.emulateMedia({ colorScheme: 'dark' });
    await home.waitForFunction(() => matchMedia('(prefers-color-scheme: dark)').matches);

    // --- Step 2: empty VRM state, Skip --------------------------------------------
    await home.locator('.wob-next').click();
    await home.locator('.wob-vrm[data-state="empty"]').waitFor();
    assert.equal(await home.locator('[data-onboarding-drop="empty"]').isVisible(), true);
    assert.equal(await home.locator('[data-onboarding-file]').getAttribute('accept'), '.vrm');
    await shot(page, 'step2-vrm-empty-dark.png', home);
    await home.locator('[data-onboarding-vrm-skip]').click();

    // --- Step 3: live tour over the shell -----------------------------------------
    await home.locator('.wob-tour[data-phase="intro"]').waitFor();
    await home.locator('[data-onboarding-tour-start]').click();
    const intro = page.locator('.dg-intro');
    await intro.waitFor();
    assert.match(await intro.textContent(), /Welcome to Werkschaft/, 'the Game Intro title card plays');
    // Unsettled on purpose: settling would run into the card's own fade-out.
    if (shots) await page.screenshot({ path: path.join(shots, 'step3-tour-intro-dark.png') });
    await home.locator('.wob-tour[data-phase="running"]').waitFor();
    const badge = page.locator('.dg-hud-badge');
    await badge.waitFor();
    const total = Number((await badge.textContent()).match(/(\d+)\s*$/)[1]);
    // A fresh daemon's rail is collapsed: the header rail button, search,
    // Settings, and Home remain.
    assert.ok(total >= 4, 'at least four shell targets are visible, got ' + total);
    assert.match(await badge.textContent(), /^1\b/);
    assert.equal(await page.locator('.dg-hud-prev').isHidden(), true);
    await intro.waitFor({ state: 'detached' });
    await shot(page, 'step3-tour-live-dark.png', home);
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
    await home.waitForFunction(() => localStorage.getItem('ws.onboarding.done') === '1');
    const stored = await home.evaluate(async () => {
      const r = await fetch('/api/config/snapshot?scope=global', { credentials: 'same-origin' });
      const snap = await r.json();
      const e = (snap.entries || []).find(x => x.key === 'dashboard.onboarding_completed');
      return e ? e.value : null;
    });
    assert.ok(stored === true || stored === 'true', 'completion is persisted globally, got ' + JSON.stringify(stored));
    assert.equal(await page.locator('.dg-hud').count() === 0 || await page.locator('.dg-hud').isHidden(), true, 'the guide HUD is gone');
    await home.locator('[data-onboarding-home]').click();
    await home.locator('[data-onboarding-replay]').waitFor();

    // --- reload: Replay from the server value, then reopen --------------------------
    await home.evaluate(() => localStorage.removeItem('ws.onboarding.done'));
    await page.reload();
    home = await homeFrame(page);
    await home.locator('[data-onboarding-replay]').waitFor();
    assert.equal(await home.locator('.wob').count(), 0, 'a completed Home shows no wizard');
    assert.equal(await home.locator('#guide .dguide').isVisible(), true, 'the guide is back');
    assert.equal((await home.locator('[data-onboarding-replay]').textContent()).trim(), 'Replay setup');
    await shot(page, 'home-replay-dark.png', home);
    await home.locator('[data-onboarding-replay]').click();
    await home.locator('.wob[data-onboarding="wizard"][data-step="harness"]').waitFor();
    await home.locator('[data-onboarding-skip]').click();
    await home.locator('[data-onboarding-replay]').waitFor();

    assert.deepEqual(problems, [], 'zero console errors');
    console.log('onboarding wizard: ok (' + total + ' tour steps)');
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err && err.stack || err);
  process.exit(1);
});
