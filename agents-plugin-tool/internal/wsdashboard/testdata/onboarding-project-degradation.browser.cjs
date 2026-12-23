// Run by TestOnboardingProjectDegradationBrowser against a daemon with zero
// registered workspaces: verifies Home onboarding never fires target-less
// /api/config/snapshot?scope=project requests (zero 4xx responses) and renders
// Chapters 6 and 7 cleanly disabled.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [login] = process.argv.slice(2);
const origin = new URL(login).origin;
const { stubRoutes, homeFrame, toc, applyDefaultTimeouts } = require('./onboarding-browser-helpers.cjs')(origin, '');

(async () => {
  const browser = await chromium.launch({ headless: true });
  const problems = [];
  const projectRequests = [];
  try {
    const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: 'en-US', serviceWorkers: 'block' });
    await stubRoutes(context);
    const page = await context.newPage();
    applyDefaultTimeouts(page);
    page.on('pageerror', e => problems.push('pageerror: ' + (e.stack || e.message)));
    page.on('console', m => { if (m.type() === 'error') problems.push('console.error: ' + m.text()); });
    page.on('request', req => {
      const u = new URL(req.url());
      if (u.pathname.startsWith('/api/config/') && u.searchParams.get('scope') === 'project') {
        projectRequests.push(u.pathname + u.search);
      }
    });
    page.on('response', r => { if (r.status() >= 400) problems.push('http ' + r.status() + ' ' + r.url()); });

    await page.goto(login);
    await page.locator('#frames iframe.sframe.on').waitFor();
    const home = await homeFrame(page);
    await home.locator('.wob[data-onboarding="card"]').waitFor();

    await toc(home, 'worktree').click();
    await home.locator('.wob[data-chapter="worktree"]').waitFor();
    await home.locator('[data-wob-project-unavailable="1"]').waitFor();
    assert.equal(await home.locator('[data-wob-config="worktree_pool"]').isDisabled(), true, 'Ch.6 worktree input is disabled');

    await toc(home, 'review-gates').click();
    await home.locator('.wob[data-chapter="review-gates"]').waitFor();
    await home.locator('[data-wob-project-unavailable="1"]').waitFor();

    // Chapter 4 tier routing loads cleanly at global scope without target-less project calls.
    await toc(home, 'tier-routing').click();
    await home.locator('[data-wob-tr-host] .tr-card[data-tier-routing="1"] .stage-wrap').waitFor();

    assert.deepEqual(projectRequests, [], 'zero target-less scope=project requests fired');
    assert.deepEqual(problems, [], 'zero console/page/HTTP >= 400 errors');
    console.log('onboarding zero-workspace degradation passed');
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exit(1); });
