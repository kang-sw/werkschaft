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

async function assertFitsViewport(pop) {
  const { top, bottom, height } = await pop.evaluate(node => {
    const bounds = node.getBoundingClientRect();
    return { top: bounds.top, bottom: bounds.bottom, height: window.innerHeight };
  });
  assert.ok(top >= 0 && bottom <= height, 'popover extends beyond viewport: ' + top + '–' + bottom + ' of ' + height);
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
    const modes = ['progress', 'timeline', 'matrix', 'heatmap', 'telemetry'];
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
    await assertFitsViewport(pop);
    assert.equal(await host.locator('.up-tv-a-models tbody tr').count(), 2);
    assert.equal(await host.locator('.up-tv-a-bar').count(), 5);
    await expand.click();
    await select('timeline');
    assert.equal(await pop.locator('.up-col1').isVisible(), true);
    assert.equal(await host.isVisible(), false);
    const lockQuotaPin = async () => {
      const pin = pop.locator('.up-pin[data-k="claude"]').first();
      await pin.click();
      await page.mouse.move(0, 0);
      assert.equal(await pop.locator('.up-hr.is-focus[data-k="claude"]').count(), 1);
    };
    await lockQuotaPin();
    await select('heatmap');
    const heatmap = host.locator('.up-tv-c-grid');
    assert.equal(await heatmap.locator('.up-tv-c-cell').count(), 840);
    const used = heatmap.locator('[data-state="used"]').last();
    await used.hover();
    const tip = host.locator('.up-tv-c-tip');
    await tip.waitFor();
    assert.match(await tip.textContent(), /캐시 읽기|Cache Read/);
    assert.match(await tip.evaluate(node => node.style.transform), /^translate3d/);
    await used.click();
    assert.equal(await heatmap.locator('.is-pinned').count(), 1);
    await select('timeline');
    assert.equal(await pop.locator('.up-hr.is-focus').count(), 0);
    await lockQuotaPin();
    await select('heatmap');
    await page.keyboard.press('Escape');
    await pop.waitFor({ state: 'hidden', timeout: 2000 });
    await page.locator('.usage-toggle').click();
    await select('telemetry');
    assert.equal(await host.locator('.up-tv-d-bar').count(), 7);
    assert.equal(await host.locator('.up-tv-d-row').count(), 5);
    await host.locator('.up-tv-d-showZero').uncheck();
    assert.equal(await host.locator('.up-tv-d-row').count(), 4);
    await host.locator('.up-tv-d-showZero').check();
    await assertFitsViewport(pop);
    const models = host.locator('.up-tv-d-models');
    await models.uncheck();
    await models.check();
    await assertFitsViewport(pop);

    const out = process.env.WS_USAGE_CAPTURE_DIR;
    if (out) mkdirSync(out, { recursive: true });
    for (const width of [1080, 720, 420]) {
      await page.setViewportSize({ width: width + 16, height: 1000 });
      for (const mode of modes.slice(2)) {
        await select(mode);
        await assertNoHorizontalOverflow(page, mode, width);
        if (mode === 'telemetry' && width === 420) {
          assert.ok(await host.locator('.up-tv-d-table-wrap').evaluate(node => node.scrollWidth > node.clientWidth));
        }
        if (mode === 'matrix') await expand.click();
        await assertFitsViewport(pop);
        if (out && width !== 420) {
          await pop.screenshot({ path: path.join(out, 'actual-' + mode + '-' + width + '.png') });
          await captureReference(browser, mode, width, out);
        }
        if (mode === 'matrix') await expand.click();
      }
    }
    assert.deepEqual(errors, []);
    console.log('PASS: five exclusive usage modes, quota lock and Escape, matrix expansion, heatmap hover and pin, telemetry controls, and 1080/720/420px layout');
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
