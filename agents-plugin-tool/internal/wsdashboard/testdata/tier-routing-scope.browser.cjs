// Run by TestTierRoutingScopeBrowser against the production settings backend:
// verifies page-scope unity (no per-card scope bar, header workspace/machine
// identity + save path), unsupported repo/session banner with zero tier-routing
// requests and working links, two-workspace project isolation + global worktree
// shadow context (Decision 2165), and legacy-copy notice Clear/Keep across sections.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const { createTierRoutingHelpers } = require('./tier-routing-browser-helpers.cjs');
const [login, projectPath, project2Path, ws1ID, ws2ID, wt1ID, wt2ID] = process.argv.slice(2);
const nextFrames = target => target.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1440, height: 1400 }, locale: 'en-US', serviceWorkers: 'block' });
    const page = await context.newPage();
    applyDefaultTimeouts(page);
    const errors = [];
    page.on('pageerror', e => { if (!/serviceWorker/.test(e.message)) errors.push(e.stack || e.message); });
    page.on('console', m => { if (m.type() === 'error' && !/Failed to load resource|serviceWorker/.test(m.text())) errors.push('console: ' + m.text()); });
    await page.route('**/support/choices', route => route.fulfill({ json: { harnesses: [
      { harness: 'claude', available: true, models: [{ id: 'haiku' }, { id: 'claude-sonnet-4-6' }], efforts: ['low', 'medium', 'high'] },
      { harness: 'codex', available: true, models: [{ id: 'gpt-5.6-luna' }], efforts: ['medium'] }
    ] } }));

    await page.goto(login);
    await page.waitForURL(url => url.pathname === '/settings' && !url.searchParams.has('login'));
    const origin = new URL(page.url()).origin;
    const frame = page.frameLocator('#workflow-settings[open] #workflow-settings-card > iframe');
    const card = frame.locator('[data-tier-routing]');
    const { badge, setScope, drag, save } = createTierRoutingHelpers(page, origin, frame, card, ws1ID, wt1ID);

    // 1. Page-scope unity: no per-card scope bar; header shows identity + save path on Global and Project.
    await frame.locator('[data-settings-section=tier_routing]').click();
    await card.locator('.node').first().waitFor();
    assert.equal(await card.locator('.scope-box').count(), 0, 'per-card scope bar is removed on global');
    assert.match(await card.locator('[data-tier-scope-ident=global]').textContent(), /Global/);
    assert.match(await card.locator('[data-tier-save-path]').textContent(), /config\.json$/);

    await setScope('project');
    assert.equal(await card.locator('.scope-box').count(), 0, 'per-card scope bar is removed on project');
    assert.equal(await badge(), null);
    assert.match(await card.locator('[data-tier-scope-ident=project]').textContent(), /devenv/);
    assert.equal(await card.locator('[data-tier-save-path]').textContent(), projectPath);
    assert.match(await card.locator('[data-tier-scope-ident]').getAttribute('title'), /Project.*Global.*Package defaults/);
    assert.equal(await card.locator('.scope-bar, .prec, .scope-badge.glob, [data-tier-caller], [data-tier-lead]').count(), 0);
    assert.equal(await card.locator('.status').textContent(), '', 'valid inheriting scope has no status badge');

    // 2. Unsupported repo/session scopes render read-only banner with zero tier-routing requests and links back to Global/Project.
    const unsupportedReqs = [];
    const trackTierReqs = req => {
      const u = new URL(req.url());
      if (u.pathname.startsWith('/api/config/tier-routing')) unsupportedReqs.push(u.pathname + u.search);
    };
    page.on('request', trackTierReqs);
    await frame.locator('[data-settings-precedence] [data-settings-scope=repo]').click();
    await card.locator('[data-tier-unsupported=repo]').waitFor();
    await nextFrames(card);
    assert.deepEqual(unsupportedReqs, [], 'repo scope issues zero tier-routing API requests');
    assert.equal(await card.locator('[data-tier-unsupported=repo] [data-tier-open-scope=global]').count(), 1);
    assert.equal(await card.locator('[data-tier-unsupported=repo] [data-tier-open-scope=project]').count(), 1);
    await frame.locator('[data-settings-precedence] [data-settings-scope=session]').click();
    await card.locator('[data-tier-unsupported=session]').waitFor();
    await nextFrames(card);
    assert.deepEqual(unsupportedReqs, [], 'session scope issues zero tier-routing API requests');
    page.off('request', trackTierReqs);
    await card.locator('[data-tier-unsupported=session] [data-tier-open-scope=global]').click();
    await card.locator('[data-tier-scope-ident=global]').waitFor();
    await card.locator('.node').first().waitFor();
    console.log('unsupported: repo and session scopes show banner with zero tier-routing requests and working links');

    // 3. Two-workspace Project isolation & Global worktree context (Decision 2165).
    await setScope('project');
    await drag(card.locator('[data-node=review]'), card.locator('[data-drop="harness:claude:*"]'));
    await save();
    assert.equal(await badge(), 'override');

    await page.goto(`${origin}/settings?scope=project&target=${encodeURIComponent(ws2ID)}&worktree=${encodeURIComponent(wt2ID)}&section=tier_routing`);
    await card.locator('[data-tier-scope-ident=project]').waitFor();
    await card.locator('.node').first().waitFor();
    assert.equal(await badge(), null, 'second workspace does not inherit first workspace project override');
    assert.match(await card.locator('[data-tier-scope-ident=project]').textContent(), /second-app/);
    assert.equal(await card.locator('[data-tier-save-path]').textContent(), project2Path);

    const globalReqs = [];
    const trackGlobal = req => {
      const u = new URL(req.url());
      if (u.pathname === '/api/config/tier-routing') globalReqs.push({ scope: u.searchParams.get('scope'), target: u.searchParams.get('target'), worktree: u.searchParams.get('worktree') });
    };
    page.on('request', trackGlobal);
    await page.goto(`${origin}/settings?scope=global&worktree=${encodeURIComponent(wt2ID)}&section=tier_routing`);
    await card.locator('[data-tier-scope-ident=global]').waitFor();
    await card.locator('.node').first().waitFor();
    assert.equal(await card.locator('[data-tier-shadowed]').count(), 0, 'global with second-app worktree is not shadowed');
    assert.ok(globalReqs.some(r => r.scope === 'global' && r.target === null && r.worktree === wt2ID), 'global carries worktree without target: ' + JSON.stringify(globalReqs));

    await page.goto(`${origin}/settings?scope=global&worktree=${encodeURIComponent(wt1ID)}&section=tier_routing`);
    await card.locator('[data-tier-scope-ident=global]').waitFor();
    await card.locator('.node').first().waitFor();
    assert.equal(await card.locator('[data-tier-shadowed]').count(), 1, 'global with devenv worktree shows workspace-scoped shadow');
    assert.match(await card.locator('[data-tier-shadowed]').textContent(), /devenv/);
    page.off('request', trackGlobal);
    console.log('isolation: two workspaces keep isolated project overrides, paths, and global shadow context');

    // 4. Legacy-copy notice at project scope across sections: Clear (cancel + confirm) and Keep.
    const writeLegacy = (p, lang) => {
      fs.mkdirSync(path.dirname(p), { recursive: true });
      fs.writeFileSync(p, JSON.stringify({
        schema_version: 1,
        overrides: { 'workflow.lang': lang },
        legacy_copy: { source: '/legacy/machine-project.json', copied_at: '2026-11-15T12:00:00Z' }
      }));
    };
    writeLegacy(projectPath, 'Korean');
    writeLegacy(project2Path, 'Japanese');

    await page.goto(`${origin}/settings?scope=project&target=${encodeURIComponent(ws1ID)}&worktree=${encodeURIComponent(wt1ID)}&section=workflow`);
    const legacyNotice = frame.locator('[data-settings-legacy-notice]:not([hidden])');
    await legacyNotice.waitFor();
    assert.match(await legacyNotice.textContent(), /\/legacy\/machine-project\.json/);
    assert.match(await legacyNotice.textContent(), /2026-11-15/);
    await frame.locator('[data-settings-section=tier_routing]').click();
    await card.locator('.node').first().waitFor();
    assert.equal(await legacyNotice.isVisible(), true, 'legacy-copy notice renders on Tier Routing section too');
    await legacyNotice.locator('[data-legacy-copy-clear]').click();
    await legacyNotice.locator('[data-legacy-copy-confirm-text]').waitFor();
    await legacyNotice.locator('[data-legacy-copy-clear-cancel]').click();
    assert.equal(await legacyNotice.locator('[data-legacy-copy-confirm-text]').count(), 0, 'Cancel closes confirm box');
    assert.equal(await legacyNotice.isVisible(), true, 'Cancel leaves notice visible');
    await legacyNotice.locator('[data-legacy-copy-clear]').click();
    const clearResp = page.waitForResponse(r => new URL(r.url()).pathname === '/api/config/project/clear');
    await legacyNotice.locator('[data-legacy-copy-clear-confirm]').click();
    assert.equal((await clearResp).status(), 200);
    await frame.locator('[data-settings-legacy-notice]').waitFor({ state: 'hidden' });
    const clearedFile = JSON.parse(fs.readFileSync(projectPath, 'utf8'));
    assert.equal(clearedFile.legacy_copy, undefined, 'Clear removes legacy_copy');
    assert.equal(clearedFile.overrides?.['workflow.lang'], undefined, 'Clear wipes project overrides');

    await page.goto(`${origin}/settings?scope=project&target=${encodeURIComponent(ws2ID)}&worktree=${encodeURIComponent(wt2ID)}&section=workflow`);
    await legacyNotice.waitFor();
    const keepResp = page.waitForResponse(r => new URL(r.url()).pathname === '/api/config/project/keep');
    await legacyNotice.locator('[data-legacy-copy-keep]').click();
    assert.equal((await keepResp).status(), 200);
    await frame.locator('[data-settings-legacy-notice]').waitFor({ state: 'hidden' });
    const keptFile = JSON.parse(fs.readFileSync(project2Path, 'utf8'));
    assert.equal(keptFile.legacy_copy, undefined, 'Keep clears legacy_copy marker');
    assert.equal(keptFile.overrides?.['workflow.lang'], 'Japanese', 'Keep preserves existing project overrides');
    console.log('legacy-copy notice: visible across sections, Clear (cancel + confirm) and Keep verified');

    assert.deepEqual(errors, []);
    console.log('tier routing scope UI cases passed');
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exit(1); });
