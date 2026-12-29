// Every settings gear opens with the active view's context where it is
// compatible and with its own alone where it is not. Run through
// TestSettingsGearScopeBrowser, which serves two projects, a linked worktree,
// two live sessions and an archived one.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, p1, p2, w1, w2, s1, s2, archived] = process.argv.slice(2);
const KEYS = ['scope', 'target', 'worktree', 'session'];
const flat = o => KEYS.map(k => k + '=' + (o[k] || '')).join('&');

(async () => {
  const browser = await chromium.launch({ headless: true });
  const context = await browser.newContext({ viewport: { width: 1440, height: 960 }, locale: 'ko-KR', reducedMotion: 'reduce' });
  try {
    const page = await context.newPage();
    const errors = [];
    page.setDefaultTimeout(10000);
    page.on('pageerror', error => errors.push(error.message));
    const frame = () => page.frameLocator('#workflow-settings[open] #workflow-settings-card > iframe');
    const gear = (scope, target) => page.locator('[data-scope-entry=' + scope + ']' + (target ? '[data-settings-target=' + JSON.stringify(target) + ']' : '') + ':visible').first();
    const scopeButton = name => frame().locator('[data-settings-precedence] [data-settings-scope=' + name + ']');
    const modalParams = async () => {
      const handle = await page.locator('#workflow-settings-card > iframe').elementHandle();
      const url = new URL((await handle.contentFrame()).url());
      const got = { scope: url.searchParams.get('scope') || 'global' };
      for (const key of KEYS.slice(1)) got[key] = url.searchParams.get(key);
      return url.pathname === '/settings' ? got : {};
    };
    // modal waits for the settings dialog to show exactly the wanted context.
    const modal = async (want, label) => {
      want = { scope: want.scope, target: want.target, worktree: want.worktree, session: want.session };
      let got = {};
      for (let i = 0; i < 100; i++) {
        got = await modalParams();
        if (flat(got) === flat(want)) break;
        await page.waitForTimeout(100);
      }
      assert.equal(flat(got), flat(want), label);
      await frame().locator('[data-config-key="workflow.lang"]').waitFor();
    };
    const closeDialog = async () => {
      if (await page.locator('#workflow-settings[open]').count()) {
        await frame().locator('[data-settings-close]').click();
        await page.locator('#workflow-settings').waitFor({ state: 'hidden' });
      }
    };
    const ensureRailOpen = async () => {
      await closeDialog();
      const opened = await page.locator('html').evaluate(el => el.classList.contains('rail-open'));
      if (await page.locator('#railbtn').isVisible() && !opened) {
        await page.locator('#railbtn').click();
        await page.locator('html.rail-open').waitFor();
      }
    };
    const visit = async (url, ready) => {
      await closeDialog();
      await page.goto(base + url);
      await page.locator(ready).first().waitFor({ state: 'attached' });
      await page.locator('.rwt').first().waitFor({ state: 'attached' });
      await ensureRailOpen();
    };
    const session = async rid => visit('/s/' + rid, 'iframe.sframe.on');
    // A gear opens on the machine-wide account section, which hides the scope
    // precedence controls and config rows; the workflow tab shows both.
    const click = async (scope, target) => {
      await ensureRailOpen();
      // A session row lays its gear out only while the row is hovered.
      if (scope === 'session') await page.locator('.rail .rs[data-rid=' + JSON.stringify(target) + ']:visible').first().hover();
      if (scope === 'project') await gear(scope, target).locator('xpath=ancestor::div[@class="wsbar"]').hover();
      await gear(scope, target).click();
      if (scope === 'project') await page.locator('.rmi[data-scope-entry=project]').click();
      await frame().locator('[data-settings-section=account][aria-current=true]').waitFor();
      await frame().locator('[data-settings-section=workflow]').click();
    };

    // 1. A live session: the global gear carries its worktree and session and
    // every scope tab is reachable.
    await session(s1);
    await click('global');
    await modal({ scope: 'global', worktree: w1, session: s1 }, 'global gear in a live session');
    for (const name of ['global', 'project', 'repo', 'session']) {
      assert(await scopeButton(name).isEnabled(), 'scope tab enabled: ' + name);
    }
    await scopeButton('project').click();
    await modal({ scope: 'project', target: p1, worktree: w1, session: s1 }, 'project tab');
    await scopeButton('repo').click();
    await modal({ scope: 'repo', target: w1, worktree: w1, session: s1 }, 'repo tab');
    await scopeButton('session').click();
    await modal({ scope: 'session', target: s1, worktree: w1, session: s1 }, 'session tab');
    await scopeButton('global').click();
    await modal({ scope: 'global', worktree: w1, session: s1 }, 'global tab');

    // 2. The viewed project's gear keeps the session.
    await session(s1);
    await click('project', p1);
    await modal({ scope: 'project', target: p1, worktree: w1, session: s1 }, 'own project gear');

    await closeDialog();
    await gear('project', p1).and(page.locator(':focus')).waitFor();

    // 3. Another project's gear keeps nothing of the session.
    await session(s1);
    await click('project', p2);
    await modal({ scope: 'project', target: p2 }, 'other project gear');

    // 4. Another worktree of the same project: its own worktree alone.
    await session(s1);
    await click('repo', w2);
    await modal({ scope: 'repo', target: w2, worktree: w2 }, 'other worktree gear');

    // 5. Another session: its own worktree and session.
    await session(s1);
    await click('session', s2);
    await modal({ scope: 'session', target: s2, worktree: w2, session: s2 }, 'other session gear');

    // 6. A worktree view carries its worktree and no session.
    const data = await page.locator('.rwt:has([data-scope-entry=repo][data-settings-target=' + JSON.stringify(w1) + '])').first().getAttribute('data-g');
    await visit('/w/' + data.replace(/\\/g, '/').replace(/^\//, ''), '.rail-session-panel');
    await click('global');
    await modal({ scope: 'global', worktree: w1 }, 'global gear in a worktree view');
    await click('project', p1);
    await modal({ scope: 'project', target: p1, worktree: w1 }, 'project gear in a worktree view');

    // 7. Home has no context.
    await visit('/', '.rail-session-panel');
    await click('global');
    await modal({ scope: 'global' }, 'global gear at home');
    await click('project', p1);
    await modal({ scope: 'project', target: p1 }, 'project gear at home');

    // 8. An archived session keeps its worktree, never a session.
    await session(archived);
    await click('global');
    await modal({ scope: 'global', worktree: w1 }, 'global gear in an archived session');

    // 9. Navigating inside the open dialog keeps the dialog's own context; the
    // session is seen again once it is closed.
    await session(s1);
    await click('repo', w2);
    await modal({ scope: 'repo', target: w2, worktree: w2 }, 'dialog opened on another worktree');
    await scopeButton('global').click();
    await modal({ scope: 'global', worktree: w2 }, 'global tab of the other worktree');
    await closeDialog();
    assert.equal(new URL(page.url()).pathname, '/s/' + s1);
    await click('global');
    await modal({ scope: 'global', worktree: w1, session: s1 }, 'global gear after the dialog closed');

    assert.deepEqual(errors, []);
    console.log('Verified settings gear scope in a live session, worktree, home and archived views and in an open dialog.');
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exit(1); });
