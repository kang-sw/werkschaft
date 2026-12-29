// The Settings section tab is written into the URL in place (no reload, no
// history entry) and survives a layer switch; an unknown section falls back to
// the default account tab, which the URL does not name. Run through TestSettingsSectionTabBrowser.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, p1, w1, s1] = process.argv.slice(2);

(async () => {
  const browser = await chromium.launch({ headless: true });
  const context = await browser.newContext({ viewport: { width: 1440, height: 960 }, locale: 'ko-KR', reducedMotion: 'reduce' });
  try {
    const page = await context.newPage();
    const errors = [];
    page.setDefaultTimeout(10000);
    page.on('pageerror', error => errors.push(error.message));
    const frame = () => page.frameLocator('#workflow-settings[open] #workflow-settings-card > iframe');
    const scopeButton = name => frame().locator('[data-settings-precedence] [data-settings-scope=' + name + ']');
    const tab = name => frame().locator('[data-settings-section=' + name + ']');
    const frameUrl = async () => {
      const handle = await page.locator('#workflow-settings-card > iframe').elementHandle();
      return new URL((await handle.contentFrame()).url());
    };
    const frameHandle = async () => (await (await page.locator('#workflow-settings-card > iframe').elementHandle()).contentFrame());
    const until = async (read, want, label) => {
      let got;
      for (let i = 0; i < 100; i++) {
        got = await read();
        if (got === want) return;
        await page.waitForTimeout(100);
      }
      assert.equal(got, want, label);
    };
    // shows waits for the frame to show the given scope and section tab: the
    // frame URL, the active tab and the rendered heading all agree.
    const shows = async (scope, section, label) => {
      await until(async () => {
        const u = await frameUrl();
        return u.pathname === '/settings' ? (u.searchParams.get('scope') || 'global') + ' ' + (u.searchParams.get('section') || 'account') : '';
      }, scope + ' ' + section, label + ' url');
      await frame().locator('[data-settings-section=' + section + '][aria-current=true]').waitFor();
      assert.equal(await frame().locator('[data-settings-section][aria-current=true]').count(), 1, label + ' one active tab');
      assert.equal(await frame().locator('.sec-head h2').first().textContent(),
        await tab(section).locator('span').nth(1).textContent(), label + ' heading');
    };
    const ensureRailOpen = async () => {
      const opened = await page.locator('html').evaluate(el => el.classList.contains('rail-open'));
      if (await page.locator('#railbtn').isVisible() && !opened) {
        await page.locator('#railbtn').click();
        await page.locator('html.rail-open').waitFor();
      }
    };
    const closeDialog = async () => {
      if (await page.locator('#workflow-settings[open]').count()) {
        await frame().locator('[data-settings-close]').click();
        await page.locator('#workflow-settings').waitFor({ state: 'hidden' });
      }
    };
    const openGear = async () => {
      await closeDialog();
      await page.goto(base + '/s/' + s1);
      await page.locator('iframe.sframe.on').first().waitFor({ state: 'attached' });
      await page.locator('.rwt').first().waitFor({ state: 'attached' });
      await ensureRailOpen();
      await page.locator('[data-scope-entry=global]:visible').first().click();
      await frame().locator('[data-settings-section=account][aria-current=true]').waitFor();
    };
    const histLen = () => page.evaluate(() => history.length);

    // 1. Selecting a tab rewrites ?section= in place: same document, same
    // history length, and the shell's own entry follows.
    await openGear();
    await shows('global', 'account', 'default tab');
    assert.equal((await frameUrl()).searchParams.get('section'), null, 'default tab is not named');
    const len = await histLen();
    await (await frameHandle()).evaluate(() => { window.__sectionMark = 'same-document'; });
    for (const section of ['tiers', 'agents']) {
      await tab(section).click();
      await shows('global', section, section + ' standalone tab');
      if (section === 'agents') assert.equal(await frame().locator('.tier-group').count(), 0);
    }
    await tab('tier_routing').click();
    await shows('global', 'tier_routing', 'tier_routing tab');
    assert.equal(await (await frameHandle()).evaluate(() => window.__sectionMark), 'same-document', 'tab select did not reload the frame');
    assert.equal(await histLen(), len, 'tab select adds no history entry');
    await tab('workflow').click();
    await shows('global', 'workflow', 'back to workflow');
    assert.equal((await frameUrl()).searchParams.get('section'), 'workflow', 'workflow keeps an explicit section');

    // 2. A non-default tab survives global <-> project <-> repo <-> session.
    await tab('tier_routing').click();
    await shows('global', 'tier_routing', 'tier_routing before switching');
    for (const scope of ['project', 'repo', 'session', 'global', 'project']) {
      await scopeButton(scope).click();
      await shows(scope, 'tier_routing', 'switch to ' + scope);
    }
    await tab('prompts').click();
    await shows('project', 'prompts', 'prompts on project');
    for (const scope of ['session', 'global']) {
      await scopeButton(scope).click();
      await shows(scope, 'prompts', 'prompts survives ' + scope);
    }
    // The active layer's own button keeps the tab in use.
    await scopeButton('global').click();
    await shows('global', 'prompts', 'same layer click');

    // 3. A rail gear is a fresh entry: after the dialog closes it opens at the
    // default tab, whatever tab the previous entry used.
    await closeDialog();
    await page.locator('[data-scope-entry=global]:visible').first().click();
    await frame().locator('[data-settings-section=account][aria-current=true]').waitFor();
    await shows('global', 'account', 'gear after close opens the default tab');
    await tab('compaction').click();
    await shows('global', 'compaction', 'compaction tab');
    await closeDialog();
    const project = page.locator('.wsbar .rmore[data-settings-target=' + JSON.stringify(p1) + ']:visible').first();
    await project.press('Enter');
    await page.locator('.rmi[data-scope-entry=project]').click();
    await shows('project', 'account', 'project gear is a fresh entry');

    // 4. Deep links: an explicit section opens that tab; a different explicit
    // section on the open layer switches to it; the page URL follows in place.
    await closeDialog();
    await page.goto(base + '/settings?scope=global&worktree=' + w1 + '&session=' + s1 + '&section=prompts');
    await tab('workflow').waitFor();
    await shows('global', 'prompts', 'deep link');
    assert.equal(new URL(page.url()).searchParams.get('section'), 'prompts', 'page URL keeps the deep-linked section');
    await tab('compaction').click();
    await shows('global', 'compaction', 'tab after deep link');
    await until(async () => new URL(page.url()).searchParams.get('section'), 'compaction', 'page URL follows the tab');
    const pageLen = await histLen();
    await tab('tier_routing').click();
    await shows('global', 'tier_routing', 'second tab after deep link');
    await until(async () => new URL(page.url()).searchParams.get('section'), 'tier_routing', 'page URL follows again');
    assert.equal(await histLen(), pageLen, 'page URL follows in place');
    await scopeButton('project').click();
    await shows('project', 'tier_routing', 'deep-link page switch keeps the tab');
    await until(async () => {
      const u = new URL(page.url());
      return u.searchParams.get('scope') + ' ' + u.searchParams.get('section');
    }, 'project tier_routing', 'page URL carries layer and tab');

    // 5. An unknown section falls back to the default tab without a blank
    // panel, and the URL stops naming it. Every section the real daemon
    // offers is available, so voice opens as itself.
    await closeDialog();
    await page.goto(base + '/settings?scope=global&worktree=' + w1 + '&session=' + s1 + '&section=voice');
    await tab('workflow').waitFor();
    await shows('global', 'voice', 'deep link to voice');
    assert((await frame().locator('[data-settings-content] > *').count()) > 0, 'panel not blank for voice');
    assert.equal(new URL(page.url()).searchParams.get('section'), 'voice', 'page URL keeps voice');
    for (const section of ['nonsense']) {
      await closeDialog();
      await page.goto(base + '/settings?scope=global&worktree=' + w1 + '&session=' + s1 + '&section=' + section);
      await tab('workflow').waitFor();
      await shows('global', 'account', 'fallback for ' + section);
      assert((await frame().locator('[data-settings-content] > *').count()) > 0, 'panel not blank for ' + section);
      await until(async () => new URL(page.url()).searchParams.get('section'), null, 'page URL replaces ' + section);
      await tab('workflow').click();
      await scopeButton('project').click();
      await shows('project', 'workflow', 'switch after fallback for ' + section);
    }

    assert.deepEqual(errors, []);
    console.log('Verified the settings section tab: in-place URL, kept across layers, deep links and fallback.');
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exit(1); });
