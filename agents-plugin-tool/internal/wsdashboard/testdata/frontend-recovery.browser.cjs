// Run by TestFrontendRecoveryBrowser with a disposable loopback dashboard.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts, waitUntil } = require('../../wstestutil/js/testwait.cjs');
const [base, downloads] = process.argv.slice(2);
assert.match(base, /^http:\/\/127\.0\.0\.1:\d+$/);
const endpoint = base + '/api/frontend-errors';
const banner = '#ws-recovery-banner';
const action = name => '[data-ws-recovery-action="' + name + '"]';
const marker = 'ws.dashboard.recovery.pending';

async function healthy(page) {
  await page.waitForLoadState('load');
  assert.equal(await page.locator('[data-live-source-chip]').count(), 1);
  assert.equal(await page.locator(banner).count(), 0);
  await page.evaluate(key => {
    if (window.wsDashboardBooting !== false || !window.WsFrontendLog?.documentId ||
        sessionStorage.getItem(key) !== '1' || WsFrontendLog.snapshot().entries.some(e => e.kind === 'unclean-exit')) {
      throw new Error('dashboard did not boot cleanly with browser recovery armed');
    }
  }, marker);
}

async function dismiss(page) {
  await page.locator(action('dismiss')).click();
  await page.locator(banner).waitFor({ state: 'detached' });
}

async function brokenBoot(page, authorized) {
  // Preserve the server's root and complete first script. Interrupt the response
  // before any styles, dashboard code, localization or #dash-banner can load.
  await page.route(base + '/', async route => {
    const response = await route.fetch();
    const html = await response.text();
    const head = html.slice(0, html.indexOf('</script>') + '</script>'.length);
    assert.match(head, /<script>\/\* Frontend capture/);
    assert.match(head, / data-sysopen="1"/);
    const prefix = authorized ? head : head.replace(' data-sysopen="1"', '');
    await route.fulfill({ response, body: prefix +
      '<script>throw new Error("interrupted fixture token=recovery-canary")</script></head><body></body></html>' });
  }, { times: 1 });
  const accepted = kind => page.waitForResponse(r => r.url() === endpoint && r.request().postDataJSON().kind === kind);
  if (authorized) {
    const [error, boot] = await Promise.all([accepted('error'), accepted('boot'), page.goto(base + '/')]);
    for (const response of [error, boot]) {
      assert.equal(response.status(), 204);
      assert.equal(response.request().method(), 'POST');
      assert.doesNotMatch(response.request().postData(), /recovery-canary/);
    }
    assert.equal(error.request().postDataJSON().message, '[redacted]');
    assert.ok(boot.request().postDataJSON().breadcrumbs.some(e => e.kind === 'error' && e.message === '[redacted]'));
  } else {
    const unauthorizedPosts = [];
    const onReq = r => { if (r.url() === endpoint) unauthorizedPosts.push(r.postData()); };
    page.on('request', onReq);
    try {
      await page.goto(base + '/');
      await page.locator(banner).waitFor();
      await page.waitForLoadState('load');
      assert.deepEqual(unauthorizedPosts, [], 'non-local page without data-sysopen must not POST to /api/frontend-errors');
    } finally {
      page.off('request', onReq);
    }
  }
  assert.equal(await page.evaluate(() => !!(window.wsI18n || window.frontendDumpTrigger || window.WsRecoveryDump)), false);
  const card = page.locator(banner);
  await card.waitFor();
  assert.match(await card.innerText(), /A display error interrupted the page\./);
  assert.deepEqual(await card.locator('button').allTextContents(),
    authorized ? ['Dump', 'Reload', 'Dismiss'] : ['Reload', 'Dismiss']);
}

async function earlyRecovery(page) {
  await brokenBoot(page, true);
  const [response] = await Promise.all([
    page.waitForResponse(r => r.url().startsWith(base + '/api/frontend-dump?save=1') && r.request().method() === 'POST'),
    page.locator(action('dump')).click()
  ]);
  assert.equal(response.status(), 200);
  const saved = await response.json();
  assert.equal(fs.realpathSync(path.dirname(saved.path)), fs.realpathSync(downloads));
  assert.equal(fs.statSync(saved.path).size, saved.bytes);
  const status = page.locator('[data-ws-recovery-status]');
  await waitUntil('standalone dump completed', async () => (await status.innerText()).includes(saved.name));
  assert.match(await status.innerText(), /^Saved: /);
  assert.equal(await page.evaluate(() => typeof window.WsRecoveryDump?.run), 'function');

  await cleanDeparture(page, () => page.locator(action('reload')).click());
  await brokenBoot(page, false);
  await dismiss(page);
  console.log('broken boot, redacted error and boot POSTs, standalone dump, reload and unauthorized fallback passed');
}

async function burst(frame) {
  await frame.evaluate(() => {
    for (let i = 0; i < 3; i++) window.reportError(new Error('fixture burst ' + i));
  });
  assert.equal(await frame.locator(banner).isVisible(), true, 'uncaught burst in ' + frame.url());
}

const manualReload = '#dash-banner .dash-banner-btn';

async function concurrentNotices(page, { theme, keepRecovery = false } = {}) {
  // Set the loop guard before there are any drafts. Only the manual action can reload.
  await page.evaluate(() => {
    const current = document.documentElement.getAttribute('data-assets');
    if (!current) throw new Error('missing dashboard asset identity');
    const id = current + '-next';
    sessionStorage.setItem('ws.dashboard.assetsreload', id);
    window.wsShellAssetsSwap({ id });
  });
  const manual = page.locator(manualReload);
  await manual.waitFor();
  const original = await manual.elementHandle();
  const notice = page.locator('#dash-banner .dash-banner-text');
  assert.equal(await notice.innerText(), await page.evaluate(() => wsT('js.banner.updated')));
  const spacing = () => page.locator('html[data-dash-banner]').evaluate(root =>
    root.style.getPropertyValue('--dash-banner-height'));
  const height = await spacing();
  assert.ok(parseFloat(height) > 0);
  await burst(page);
  const card = page.locator('#ws-recovery-banner-host.ws-rb-host ' + banner);
  await card.waitFor();
  assert.equal(await spacing(), height);
  assert.equal(await manual.evaluate((el, button) => el === button, original), true);
  for (const selector of [manualReload, action('dump'), action('reload'), action('dismiss')]) {
    await page.locator(selector).click({ trial: true });
  }
  const update = await page.locator('#dash-banner').boundingBox();
  const recovery = await card.boundingBox();
  assert.ok(update.y + update.height <= recovery.y, 'both notices fit without overlap');
  if (theme) {
    assert.equal(await page.locator('html').getAttribute('data-theme'), theme);
    if (process.env.WS_LOOK_SHOTS) {
      const file = path.join(process.env.WS_LOOK_SHOTS, 'recovery-both-' + theme + '.png');
      await page.screenshot({ path: file, clip: {
        x: 0, y: 0, width: page.viewportSize().width, height: Math.ceil(recovery.y + recovery.height + 65)
      } });
      console.log(file);
    }
  }
  if (!keepRecovery) {
    await dismiss(page);
    assert.equal(await page.locator('#ws-recovery-banner-host').count(), 0);
    assert.equal(await notice.isVisible(), true);
    assert.equal(await spacing(), height);
    assert.equal(await manual.evaluate((el, button) => el === button, original), true);
  }
  await original.dispose();
}

async function cleanDeparture(page, leave) {
  const prior = await page.evaluate(key => {
    // This listener runs after the reporter. Record what the departing document left behind.
    window.addEventListener('pagehide', () => {
      sessionStorage.setItem('fixture.departure', JSON.stringify(sessionStorage.getItem(key)));
    }, { once: true });
    sessionStorage.removeItem('fixture.departure');
    return WsFrontendLog.documentId;
  }, marker);
  await Promise.all([
    page.waitForEvent('framenavigated', frame => frame === page.mainFrame()),
    leave()
  ]);
  await healthy(page);
  assert.notEqual(await page.evaluate(() => WsFrontendLog.documentId), prior);
  assert.equal(await page.evaluate(() => sessionStorage.getItem('fixture.departure')), 'null');
}

async function themedRecovery(page, theme) {
  await page.context().addCookies([
    { name: 'ws_dashboard_theme', value: theme, url: base },
    { name: 'ws_dashboard_lang', value: 'ko', url: base }
  ]);
  await page.goto(base + '/');
  await healthy(page);
  await concurrentNotices(page, { theme });
  await cleanDeparture(page, () => page.locator(manualReload).click());
  await cleanDeparture(page, () => page.goto(base + '/s/livesession'));
  await page.reload();
  await healthy(page);

  const frame = page.frames().find(f => f.url().startsWith(base + '/s/livesession?frame=1'));
  assert.ok(frame, 'live session iframe');
  assert.equal(await frame.locator('html[data-sysopen]').count(), 1);
  assert.equal(await frame.locator(banner).count(), 0);
  assert.equal(await frame.evaluate(() => typeof WsFrontendLog.beforeReload), 'undefined');
  assert.equal(await frame.evaluate(() => WsFrontendLog.snapshot().entries.some(e => e.kind === 'unclean-exit')), false);
  console.log(theme, 'clean load and reload');

  const attempts = [];
  const offline = theme === 'dark';
  await page.route(endpoint, route => {
    const request = route.request();
    const report = request.postDataJSON();
    if (request.frame() !== page.mainFrame()) {
      console.log('independent session report', report.kind, report.message);
      return route.continue();
    }
    attempts.push(report.kind);
    return offline ? route.abort('failed') : route.fulfill({ status: 404 });
  });
  const failed = offline ? page.waitForEvent('requestfailed', r => r.url() === endpoint && r.frame() === page.mainFrame())
    : page.waitForResponse(r => r.url() === endpoint && r.status() === 404);
  await Promise.all([failed, burst(page)]);
  const card = page.locator('#dash-banner ' + banner);
  assert.equal(await card.isVisible(), true);
  const labels = await page.evaluate(() => ['title', 'dump', 'reload', 'dismiss'].map(k => wsI18n.t['js.recovery.banner.' + k]));
  assert.equal(await page.evaluate(() => wsI18n.lang), 'ko');
  assert.ok(labels.every(Boolean));
  assert.ok((await card.innerText()).includes(labels[0]));
  assert.deepEqual(await card.locator('button').allTextContents(), labels.slice(1));
  assert.equal(await page.locator('html').getAttribute('data-theme'), theme);
  const color = await card.evaluate(el => getComputedStyle(el).getPropertyValue('--wb-card').trim());
  assert.ok(color, 'dashboard stylesheet tokens loaded');
  if (process.env.WS_LOOK_SHOTS) {
    const box = await card.boundingBox();
    const file = path.join(process.env.WS_LOOK_SHOTS, 'recovery-' + theme + '.png');
    await page.screenshot({ path: file, clip: {
      x: 0, y: 0, width: page.viewportSize().width, height: Math.ceil(box.y + box.height + 115)
    } });
    console.log(file);
  }

  await page.evaluate(() => document.documentElement.removeAttribute('data-sysopen'));
  const dump = card.locator(action('dump'));
  await dump.click();
  assert.equal(await dump.isDisabled(), true);
  assert.equal(await card.locator('[data-ws-recovery-status]').getAttribute('data-tone'), 'error');
  assert.equal(await dump.isVisible(), false, 'revoked Dump must be hidden');
  await dismiss(page);
  await frame.locator('#composer .wsc-editor').fill('composer still usable');
  assert.equal(await frame.locator('#ctext').inputValue(), 'composer still usable');
  assert.deepEqual(attempts, ['error'], 'no retries or recursive reporting');
  await page.unroute(endpoint);
  await burst(frame);
  assert.equal(await frame.locator(action('dump')).count(), 0);
  assert.equal(await page.locator(banner).count(), 0);
  console.log(theme, color, offline ? 'network abort' : '404', 'localized banner, frame and revoked Dump denial passed');
}

async function stayWithSettingsDraft(page, pathName) {
  await page.goto(base + '/');
  await healthy(page);
  // Keep the real Settings frame attached so its parent guard stays live while
  // the closed dialog leaves the dashboard controls reachable.
  await page.evaluate(() => window.wsOpenSettings('/settings?scope=global'));
  await page.waitForFunction(() => window.wsSettingsRepoDraftGuard === true);
  await page.locator('#workflow-settings[open]').evaluate(dialog => dialog.close());

  if (pathName !== 'navigation') {
    await concurrentNotices(page, { keepRecovery: pathName === 'recovery' });
  }
  const before = await page.evaluate(() => {
    window.wsSettingsRepoDrafts.set('fixture', new Map([['workflow.lang', { value: 'ko' }]]));
    return WsFrontendLog.documentId;
  });
  await page.keyboard.press('Tab'); // Chromium requires sticky user activation for the prompt.
  const stay = page.waitForEvent('dialog').then(async dialog => {
    await dialog.dismiss();
    assert.equal(dialog.type(), 'beforeunload', pathName);
  });
  await Promise.all([stay, pathName === 'navigation'
    ? page.evaluate(() => { location.assign('/s/livesession'); })
    : page.locator(pathName === 'stream' ? manualReload : action('reload')).click({ noWaitAfter: true })]);
  const after = await page.evaluate(key => ({
    id: WsFrontendLog.documentId,
    pending: sessionStorage.getItem(key),
    hid: WsFrontendLog.snapshot().entries.some(e => e.kind === 'lifecycle' && e.name.startsWith('pagehide'))
  }), marker);
  assert.deepEqual(after, { id: before, pending: '1', hid: false }, pathName);
  return after.pending;
}

async function stayThenCrash(browser, pathName) {
  const context = await dashboardContext(browser);
  try {
    let inferredPosts = 0;
    await context.route(endpoint, route => {
      const request = route.request();
      if (request.postDataJSON().kind === 'unclean-exit') inferredPosts++;
      return route.fulfill({ status: 204 });
    });
    const survivor = await context.newPage();
    const pending = await stayWithSettingsDraft(survivor, pathName);
    assert.equal(inferredPosts, 0);

    // Model losing the renderer without pagehide. Only its verified session marker
    // crosses into a fresh tab, once, before the next top-level capture script.
    const next = await context.newPage();
    await next.addInitScript(({ origin, key, value }) => {
      if (window !== top || location.origin !== origin || sessionStorage.getItem('fixture.restored')) return;
      sessionStorage.setItem('fixture.restored', '1');
      sessionStorage.setItem(key, value);
    }, { origin: base, key: marker, value: pending });
    const [response] = await Promise.all([
      next.waitForResponse(r => r.url() === endpoint && r.request().postDataJSON().kind === 'unclean-exit'),
      next.goto(base + '/')
    ]);
    assert.equal(response.status(), 204);
    assert.equal(response.request().method(), 'POST');
    assert.equal(response.request().frame(), next.mainFrame());
    const incidents = await next.evaluate(key => {
      if (sessionStorage.getItem(key) !== '1') throw new Error('next document was not armed');
      return WsFrontendLog.snapshot().entries.filter(e => e.kind === 'unclean-exit');
    }, marker);
    assert.equal(incidents.length, 1, pathName);
    assert.equal(response.request().postDataJSON().message, incidents[0].msg);
    await cleanDeparture(next, () => next.reload());
    assert.equal(inferredPosts, 1, pathName);
    console.log(pathName, 'Stay kept the same document armed, one inferred incident and POST, clean reload passed');
  } finally {
    await context.close();
  }
}

async function dashboardContext(browser) {
  const context = await browser.newContext({ viewport: { width: 1280, height: 820 }, serviceWorkers: 'block' });
  applyDefaultTimeouts(context);
  await context.route('**/*', route => new URL(route.request().url()).origin === base ? route.continue() : route.abort());
  return context;
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await dashboardContext(browser);
    const errors = [], dumps = [], reports = [];
    context.on('page', page => page.on('pageerror', error => {
      if (!/interrupted fixture|fixture burst/.test(error.message)) errors.push(error.message);
    }));
    context.on('request', r => {
      if (r.url().startsWith(base + '/api/frontend-dump')) dumps.push(r.url());
      if (r.url() === endpoint) reports.push(r.postDataJSON().kind);
    });
    const early = await context.newPage();
    await earlyRecovery(early);
    await early.close();
    for (const theme of ['light', 'dark']) {
      const page = await context.newPage();
      await themedRecovery(page, theme);
      await page.close();
    }
    assert.deepEqual(errors, []);
    assert.equal(dumps.length, 1);
    assert.ok(!reports.includes('unclean-exit'), 'no inferred crash across intentional and browser reloads');
    await context.close();
    for (const pathName of ['navigation', 'recovery', 'stream']) await stayThenCrash(browser, pathName);
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
