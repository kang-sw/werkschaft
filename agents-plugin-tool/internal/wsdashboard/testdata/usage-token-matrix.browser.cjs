// Run by TestUsageTokenMatrixBrowser against a disposable fixture session.
const assert = require('node:assert/strict');
const { mkdirSync } = require('node:fs');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { roster, total, quotaFixture, tokenFixture } = require('./usage-token-fixture.cjs');
const [base] = process.argv.slice(2);

async function assertNoHorizontalOverflow(page, mode, width) {
  const report = await page.locator('.usage-pop, .usage-pop .up-scroll, .up-token-view').evaluateAll(elements =>
    elements.map(el => [el.className, el.scrollWidth, el.clientWidth]));
  assert.equal(report.length, 3);
  for (const [cls, scroll, client] of report) {
    assert.ok(scroll <= client + 1, mode + ' ' + width + ': ' + cls + ' overflows (' + scroll + ' > ' + client + ')');
  }
  assert.equal(report[0][2], width);
}

async function captureReference(browser, mode, width, out) {
  const variants = { matrix: 'A', heatmap: 'C', telemetry: 'D' };
  const page = await browser.newPage({ viewport: { width: 1400, height: 1000 } });
  try {
    const index = path.resolve(__dirname, '../../../../ai-docs/assets/mockups/261201/usage-token-matrix/index.html');
    await page.goto(pathToFileURL(index).href);
    await page.locator('.mk-vbtn[data-variant="' + variants[mode] + '"]').click();
    await page.locator('.mk-wbtn[data-width="' + (width === 1080 ? 'wide' : 'compact') + '"]').click();
    await page.locator('#usagePop').screenshot({ path: path.join(out, 'mockup-' + mode + '-' + width + '.png') });
  } finally {
    await page.close();
  }
}

(async () => {
  const channel = process.env.WS_USAGE_CHROMIUM_CHANNEL;
  const browser = await chromium.launch({ headless: true, ...(channel ? { channel } : {}) });
  try {
    const ctx = await browser.newContext({
      viewport: { width: 1440, height: 1000 },
      locale: 'ko-KR',
      colorScheme: 'dark',
      extraHTTPHeaders: { 'Accept-Language': 'ko-KR,ko;q=0.9' },
    });
    await ctx.addCookies([{ name: 'ws_dashboard_lang', value: 'ko', url: base }]);
    const page = await ctx.newPage();
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));

    const now = Date.now();
    const payload = { entries: quotaFixture(now), history: { samples: [] }, tokenMatrix: tokenFixture(now) };
    await page.route('**/rail/usage*', route => route.fulfill({ json: payload }));
    await page.route('**/tracker/stores', route => route.fulfill({ json: { stores: [] } }));
    await page.goto(base + '/s/livesession');
    await page.locator('.usage-toggle').click();

    const pop = page.locator('.usage-pop');
    const host = pop.locator('.up-token-view');
    const modes = ['progress', 'timeline', 'matrix'];
    const select = async mode => {
      await pop.locator('.up-as-opt[data-v="' + mode + '"]').click();
      assert.deepEqual(await pop.locator('.up-as-opt[aria-selected="true"]').evaluateAll(els => els.map(el => el.dataset.v)), [mode]);
      assert.equal(await pop.locator('.up-tm').count(), 0);
    };
    await pop.locator('.up-token-seg').waitFor();
    assert.deepEqual(await pop.locator('.up-as-opt').evaluateAll(els => els.map(el => el.dataset.v)), modes);
    assert.equal(await host.isVisible(), false);
    assert.equal(await host.locator(':scope > *').count(), 0);
    await select('matrix');
    assert.equal(await pop.locator('.up-col1').isVisible(), false);
    assert.equal(await pop.locator('.up-col2').isVisible(), false);
    assert.equal(await host.locator('.up-tv-a-kpi').count(), 4);
    assert.deepEqual(await host.locator('.up-tv-a-row').evaluateAll(els => els.map(el => el.dataset.harness)), roster);
    const expected = total(payload.tokenMatrix.harnesses.claude.rolling['7d'].totals).toLocaleString('ko');
    assert.equal(await host.locator('.up-tv-a-row').first().locator('.up-tv-a-week .up-tv-a-num').getAttribute('title'), expected);
    const expand = host.locator('.up-tv-a-row').first().locator('button');
    await expand.click();
    assert.equal(await host.locator('.up-tv-a-models tbody tr').count(), 2);
    assert.equal(await host.locator('.up-tv-a-bar').count(), 5);
    await expand.click();
    await select('timeline');
    assert.equal(await pop.locator('.up-col1').isVisible(), true);
    assert.equal(await host.isVisible(), false);
    await select('matrix');

    const out = process.env.WS_USAGE_CAPTURE_DIR;
    if (out) mkdirSync(out, { recursive: true });
    for (const width of [1080, 720, 420]) {
      await page.setViewportSize({ width: width + 16, height: 1000 });
      await assertNoHorizontalOverflow(page, 'matrix', width);
      if (out && width !== 420) {
        await pop.screenshot({ path: path.join(out, 'actual-matrix-' + width + '.png') });
        await captureReference(browser, 'matrix', width, out);
      }
    }
    assert.deepEqual(errors, []);
    console.log('PASS: exclusive usage modes, matrix rolling totals and expansion, and 1080/720/420px layout');
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
