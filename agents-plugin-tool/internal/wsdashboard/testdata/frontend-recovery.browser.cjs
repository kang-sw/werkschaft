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
  const [error, boot] = await Promise.all([accepted('error'), accepted('boot'), page.goto(base + '/')]);
  for (const response of [error, boot]) {
    assert.equal(response.status(), 204);
    assert.equal(response.request().method(), 'POST');
    assert.doesNotMatch(response.request().postData(), /recovery-canary/);
  }
  assert.equal(error.request().postDataJSON().message, '[redacted]');
  assert.ok(boot.request().postDataJSON().breadcrumbs.some(e => e.kind === 'error' && e.message === '[redacted]'));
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

  await Promise.all([
    page.waitForEvent('framenavigated', frame => frame === page.mainFrame()),
    page.locator(action('reload')).click()
  ]);
  await healthy(page);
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

async function themedRecovery(page, theme) {
  await page.context().addCookies([
    { name: 'ws_dashboard_theme', value: theme, url: base },
    { name: 'ws_dashboard_lang', value: 'ko', url: base }
  ]);
  await page.goto(base + '/s/livesession');
  await healthy(page);
  await page.reload();
  await healthy(page);

  const frame = page.frames().find(f => f.url().startsWith(base + '/s/livesession?frame=1'));
  assert.ok(frame, 'live session iframe');
  assert.equal(await frame.locator('html[data-sysopen]').count(), 1);
  assert.equal(await frame.locator(banner).count(), 0);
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

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1280, height: 820 }, serviceWorkers: 'block' });
    applyDefaultTimeouts(context);
    await context.route('**/*', route => new URL(route.request().url()).origin === base ? route.continue() : route.abort());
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
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
