// Run by TestUsageTokenMatrixBrowser against a disposable fixture session.
const assert = require('node:assert/strict');
const { mkdirSync } = require('node:fs');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const { costFixture, assertVisibleCosts, slotIDs, roster, total, quotaFixture, tokenFixture, telemetrySlots, pricedHistory } = require('./usage-token-fixture.cjs');
const { openRouterPayload, openRouterMatrix, deepseek } = require('./usage-werk-fixture.cjs');
const { exerciseHeatmap } = require('./usage-heatmap.browser.cjs');
const { exerciseTelemetry } = require('./usage-telemetry.browser.cjs');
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

async function exerciseOpenRouter(ctx, now, out, errors) {
  const page = await ctx.newPage();
  page.on('pageerror', error => errors.push(error.message));
  try {
    await page.addInitScript(clock => { Date.now = () => clock; }, now);
    const payload = { ...openRouterPayload(now), tokenMatrix: openRouterMatrix(now) };
    await page.route('**/rail/usage*', route => route.fulfill({ json: payload }));
    await page.route('**/tracker/stores', route => route.fulfill({ json: { stores: [] } }));
    await page.goto(base + '/s/livesession');
    await page.locator('.usage-toggle').click();
    const pop = page.locator('.usage-pop');
    const card = pop.locator('.up-grp2');
    const chart = card.locator('.up-w-chart');
    const table = card.locator('table.up-w-models');
    const filter = card.locator('.up-w-filter');
    const clear = filter.locator('button.up-w-clear');
    const row = id => table.locator('tbody.up-w-model[data-model="' + id + '"]');
    const button = id => row(id).locator('button.up-w-select[data-model="' + id + '"]');
    const snapshot = () => table.locator('.up-w-values').evaluateAll(rows => rows.map(tr => [
      tr.parentElement.dataset.model || 'total',
      ...['cost', 'tokens', 'requests', 'share'].map(key => tr.querySelector('.up-w-' + key).textContent)
    ]));
    const kpi = card.locator('.up-w-kpi');
    const focus = async id => assert.ok(await button(id).evaluate(el => el === document.activeElement), 'focus on ' + id);
    await chart.locator('.up-w-bar').first().waitFor();
    assert.equal(await card.locator('.up-w-estrip .nm').innerText(), 'Werk (OpenAI)');
    assert.equal(await kpi.locator('.up-w-delta').textContent(), '−$10.00 / 7일 · 일부 산정');
    const fullKPI = await kpi.textContent();
    const costRows = await snapshot();
    assert.deepEqual(costRows, [
      [deepseek, '$4.00', '4K', '4', '40.0%'],
      ['vendor-a/shared', '$2.50', '1K', '1', '25.0%'],
      ['old/model', '$2.00', '1K', '1', '20.0%'],
      ['example/catalog', '$1.00', '1K', '1', '10.0%'],
      ['vendor-b/shared', '$0.50', '500', '1', '5.0%'],
      ['example/unknown', '—', '2K', '1', '—'],
      ['example/free', '$0.00', '500', '1', '0.0%'],
      ['total', '$10.00', '10K', '10', '100.0%']
    ]);
    assert.deepEqual(await table.locator('thead th').allTextContents(), ['모델', '비용', '토큰', '요청', '비용 · 비중']);
    assert.equal(await button(deepseek).getAttribute('aria-label'), deepseek + ' 기준으로 차트 필터');
    const mixed = row(deepseek).locator('.up-w-detail');
    assert.equal(await mixed.locator('[data-harness="pi"]').textContent(), 'Pi $2.50 (62.5%) · 2K 토큰 (50.0%)');
    assert.equal(await mixed.locator('[data-harness="werk"]').textContent(), 'Werk $1.50 (37.5%) · 2K 토큰 (50.0%)');
    const sources = table.locator('tfoot.up-w-total .up-w-detail [data-source]');
    assert.deepEqual(await sources.evaluateAll(els => els.map(el => [el.dataset.source, el.innerText])), [
      ['provider_actual', '제공자 실비용 $5.50 · 4K 토큰'], ['pi_estimate', 'Pi 추정치 $1.00 · 1K 토큰'],
      ['pricing_catalog_estimate', '가격표 추정치 $1.50 · 2K 토큰'],
      ['legacy', '과거 지출 (출처 알 수 없음) $2.00 · 1K 토큰'], ['unmatched', '미산정 2K 토큰']
    ]);
    const assertSelection = async (id, expectedRows = costRows) => {
      const pressed = table.locator('button.up-w-select[aria-pressed="true"]');
      assert.deepEqual(await pressed.evaluateAll(els => els.map(el => el.dataset.model)), id ? [id] : []);
      assert.equal(await table.locator('button.up-w-select[aria-pressed="false"]').count(), id ? 6 : 7);
      assert.equal(await filter.evaluate(el => el.hidden), !id);
      assert.equal(await clear.isVisible(), !!id);
      if (id) {
        assert.equal(await filter.locator('b').textContent(), id);
        assert.equal(await clear.innerText(), '모든 모델 보기');
      }
      assert.deepEqual(await snapshot(), expectedRows);
      assert.equal(await kpi.textContent(), fullKPI);
    };
    await assertSelection(null);
    assert.equal(await chart.locator('.up-w-lr .n').last().innerText(), '기타');
    const balanceCurve = () => chart.locator('.up-w-svg path[stroke-linejoin="round"]').evaluateAll(
      paths => paths.map(path => path.getAttribute('d')));
    const unfilteredCurve = await balanceCurve();
    assert.ok(unfilteredCurve.length);
    if (out) {
      await card.evaluate(node => node.scrollIntoView({ block: 'start' }));
      await pop.screenshot({ path: path.join(out, 'actual-openrouter-1000.png') });
      await table.locator('tfoot').scrollIntoViewIfNeeded();
      await pop.screenshot({ path: path.join(out, 'actual-openrouter-models-1000.png') });
    }

    // A click outside the button must also select the row, including an Other member.
    const other = 'vendor-b/shared';
    await row(other).locator('.up-w-cost').click();
    await assertSelection(other);
    await focus(other);
    assert.equal(await chart.locator('.up-w-bar').count(), 1);
    assert.deepEqual(await balanceCurve(), unfilteredCurve);
    assert.equal(await chart.locator('.up-w-dslice').count(), 1);
    assert.deepEqual(await chart.locator('.up-w-lr .n').allTextContents(), [other]);
    await button(other).click();
    await assertSelection(null);
    assert.equal(await chart.locator('.up-w-dslice').count(), 5);

    await button(deepseek).focus();
    await page.keyboard.press('Enter');
    await assertSelection(deepseek);
    await focus(deepseek);
    assert.equal(await chart.locator('.up-w-bar').count(), 2);
    await card.locator('.up-w-tab[data-wt="tab2"]').click();
    await assertSelection(deepseek);
    assert.equal(await chart.locator('.up-w-strata-band').count(), 1);
    assert.deepEqual(await chart.locator('.up-w-fchip .v').allTextContents(), ['$4.00']);
    await button(other).press('Space');
    await assertSelection(other);
    await focus(other);
    assert.deepEqual(await chart.locator('.up-w-fchip .v').allTextContents(), ['$0.50']);
    await clear.click();
    await assertSelection(null);
    await focus(other);
    assert.equal(await chart.locator('.up-w-strata-band').count(), 5);

    await button('example/free').click();
    assert.equal(await chart.locator('.up-w-empty').innerText(), '비용 $0.00');
    await button('example/unknown').click();
    assert.equal(await chart.locator('.up-w-empty').innerText(), '비용 —');
    await card.locator('[data-wm="tok"]').click();
    const tokenRows = await snapshot();
    assert.equal(await table.locator('thead th').last().textContent(), '토큰 · 비중');
    assert.equal(await row('example/unknown').locator('.up-w-share').textContent(), '20.0%');
    assert.equal(await row('example/free').locator('.up-w-share').textContent(), '5.0%');
    assert.deepEqual(tokenRows.at(-1), ['total', '$10.00', '10K', '10', '100.0%']);
    assert.deepEqual(await chart.locator('.up-w-fchip .v').allTextContents(), ['2K']);
    // Keep a real backward text selection and keyboard focus on a different
    // model from the active filter. Fresh locators alone would hide replacements.
    const retained = await row(other).evaluateHandle(group => ({
      group, table: group.closest('table'), button: group.querySelector('.up-w-select'),
      cost: group.querySelector('.up-w-cost').firstChild,
      source: group.querySelector('[data-source="provider_actual"] b').firstChild
    }));
    const selectAmount = async () => {
      await button(other).focus();
      await retained.evaluate(({ cost }) => document.getSelection().setBaseAndExtent(cost, 5, cost, 1));
    };
    const assertRetained = async () => {
      const state = await row(other).evaluate((group, saved) => {
        const selection = document.getSelection();
        return {
          table: group.closest('table') === saved.table, row: group === saved.group,
          button: group.querySelector('.up-w-select') === saved.button,
          focused: document.activeElement === saved.button,
          cost: saved.cost.nodeType === Node.TEXT_NODE && group.querySelector('.up-w-cost').firstChild === saved.cost,
          source: saved.source.nodeType === Node.TEXT_NODE &&
            group.querySelector('[data-source="provider_actual"] b').firstChild === saved.source,
          anchor: selection.anchorNode === saved.cost && selection.anchorOffset === 5,
          focus: selection.focusNode === saved.cost && selection.focusOffset === 1,
          text: selection.toString()
        };
      }, retained);
      assert.deepEqual(state, { table: true, row: true, button: true, focused: true,
        cost: true, source: true, anchor: true, focus: true, text: '0.50' });
    };
    const refresh = async () => {
      const oldSVG = await chart.locator('.up-w-svg').elementHandle();
      const response = page.waitForResponse(r => r.url().endsWith('/rail/usage?history=1'));
      await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
      assert.ok((await response).ok());
      // The response precedes JSON parsing and the chart redraw.
      await page.waitForFunction(svg => !svg.isConnected && !!document.querySelector('.up-w-chart .up-w-svg'), oldSVG);
      await oldSVG.dispose();
    };
    await selectAmount();
    await assertRetained();
    await refresh();
    await assertRetained();
    await assertSelection('example/unknown', tokenRows);

    const wide = await chart.locator('.up-w-svg').evaluate(svg => svg.viewBox.baseVal.width);
    await page.setViewportSize({ width: 420, height: 800 });
    await page.waitForFunction(previousWidth => {
      const svg = document.querySelector('.up-w-chart .up-w-svg');
      return svg && svg.viewBox.baseVal.width !== previousWidth &&
        svg.viewBox.baseVal.width === svg.closest('.up-w-cp-body').clientWidth;
    }, wide);
    await assertRetained();
    await assertSelection('example/unknown', tokenRows);
    await button(deepseek).press('Enter');
    await assertSelection(deepseek, tokenRows);
    await assertFitsViewport(pop);
    await assertNoHorizontalOverflow(page, 'OpenRouter', 404);
    for (const element of [card, chart, table, filter]) {
      const [width, scroll] = await element.evaluate(el => [el.clientWidth, el.scrollWidth]);
      assert.ok(width > 0 && scroll <= width + 1, element + ' overflows ' + width + ' with ' + scroll);
    }
    await clear.press('Space');
    await assertSelection(null, tokenRows);
    await focus(deepseek);

    // The extra unpriced bucket changes token rank and adds a source, but
    // the selected cost and the provider-actual value still belong to this row.
    await selectAmount();
    await assertRetained();
    payload.werkHistory.modelBuckets.find(b => b.model === 'example/unknown').model = other;
    await refresh();
    assert.equal(await row(other).locator('[data-source="unmatched"]').textContent(), '미산정 2K 토큰');
    assert.deepEqual((await snapshot())[1], [other, '$0.50', '2.5K', '2', '25.0%']);
    assert.equal(await row('example/unknown').count(), 0);
    await assertRetained();
    await retained.dispose();

    await pop.locator('[data-v="telemetry"]').click();
    const pinned = pop.locator('.up-pinned');
    assert.equal(await pinned.locator('.d-price-source').textContent(), 'models.dev · OpenRouter');
    assert.equal(await pinned.locator('.d-price-value').innerText(), '$3.00 · 일부 산정');
    assert.deepEqual(await pinned.locator('.d-price-rate').allInnerTexts(), ['10.0%', '20.0%', '50.0%', '20.0%']);
    const catalog = pop.locator('.up-tv-d-model[data-model="openrouter/' + deepseek + '"]');
    assert.equal(await catalog.locator('.d-price-coverage').textContent(), '100.0%');
    const title = await catalog.locator('.d-price-value').getAttribute('title');
    assert.match(title, /입력 · 가격표: OpenRouter.*openrouter\.ai/);
    assert.match(title, /출력 · 가격표: models\.dev/);
  } finally {
    await page.close();
  }
}

async function captureReference(browser, mode, width, out) {
  const variants = { matrix: 'A', heatmap: 'C', telemetry: 'D' };
  const page = await browser.newPage({ viewport: { width: 1400, height: 1000 } });
  try {
    const index = path.resolve(__dirname, '../../../../ai-docs/assets/mockups/261201/usage-token-matrix/index.html');
    await page.goto(pathToFileURL(index).href);
    await page.locator('.mk-vbtn[data-variant="' + variants[mode] + '"]').click();
    await page.locator('.mk-wbtn[data-width="' + (width === 1000 ? 'wide' : 'compact') + '"]').click();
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
      timezoneId: 'Asia/Seoul',
      colorScheme: 'dark',
      extraHTTPHeaders: { 'Accept-Language': 'ko-KR,ko;q=0.9' },
    });
    applyDefaultTimeouts(ctx);
    await ctx.addCookies([{ name: 'ws_dashboard_lang', value: 'ko', url: base }]);
    const page = await ctx.newPage();
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));

    const now = Date.now();
    await page.addInitScript(clock => { Date.now = () => clock; }, now);
    let payload = { entries: quotaFixture(now), history: { samples: [] },
      tokenMatrix: { ...tokenFixture(now), slots: telemetrySlots(now) } };
    await page.route('**/rail/usage*', route => route.fulfill({ json: payload }));
    await page.route('**/rail/usage/heatmap*', route => route.fulfill({ json: pricedHistory(payload.tokenMatrix) }));
    await page.route('**/tracker/stores', route => route.fulfill({ json: { stores: [] } }));
    // Live host telemetry resizes the bottom bar and moves the popover's anchor mid-assertion.
    await page.route('**/api/locks/metrics*', route => route.fulfill({ status: 404 }));
    await page.goto(base + '/s/livesession');
    await page.locator('.usage-toggle').click();

    const pop = page.locator('.usage-pop');
    const host = pop.locator('.up-token-view');
    const pinned = pop.locator('.up-pinned');
    const modes = ['progress', 'timeline', 'matrix', 'heatmap', 'telemetry'];
    const select = async mode => {
      await pop.locator('.up-as-opt[data-v="' + mode + '"]').click();
      assert.deepEqual(await pop.locator('.up-as-opt[aria-selected="true"]').evaluateAll(els => els.map(el => el.dataset.v)), [mode]);
      assert.equal(await pop.locator('.up-tm').count(), 0);
      if (mode === 'heatmap') await pinned.locator('.up-tv-c-status[data-state="ready"]').waitFor({ state: 'attached' });
    };
    await pop.locator('.up-token-seg').waitFor();
    assert.deepEqual(await pop.locator('.up-as-opt').evaluateAll(els => els.map(el => el.dataset.v)), modes);
    assert.equal(await host.isVisible(), false);
    assert.equal(await host.locator(':scope > *').count(), 0);
    await select('matrix');
    assert.equal(await pop.locator('.up-col1').isVisible(), false);
    assert.equal(await pop.locator('.up-col2').isVisible(), false);
    assert.equal(await pinned.locator('.up-tv-a-kpi').count(), 4);
    assert.deepEqual(await host.locator('.up-tv-a-row').evaluateAll(els => els.map(el => el.dataset.harness)), roster);
    const expected = total(payload.tokenMatrix.harnesses.claude.rolling['7d'].totals).toLocaleString('ko');
    assert.equal(await host.locator('.up-tv-a-row').first().locator('.up-tv-a-week .up-tv-a-num').getAttribute('title'), expected);
    const expand = host.locator('.up-tv-a-row').first().locator('button');
    assert.equal(await host.locator('.up-tv-a-row button[aria-expanded="true"]').count(), 1);
    const topHarness = roster.filter(id => total(payload.tokenMatrix.harnesses[id].rolling['35d'].totals) > 0).sort((a, b) => total(payload.tokenMatrix.harnesses[b].rolling['7d'].totals) - total(payload.tokenMatrix.harnesses[a].rolling['7d'].totals))[0];
    assert.equal(await host.locator('.up-tv-a-row').filter({ has: page.locator('button[aria-expanded="true"]') }).getAttribute('data-harness'), topHarness);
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
    assert.equal(await pinned.locator('.up-tv-c-toolbar').count(), 1);
    assert.deepEqual(await pinned.locator('select.up-tv-c-harness option').evaluateAll(els => els.map(el => el.value)), ['', ...roster]);
    assert.equal(await pinned.locator('input.up-tv-c-model[role="combobox"]').count(), 1);
    assert.equal(await pinned.locator('.up-tv-control').count(), 4);
    assert.equal(await pinned.locator('.up-tv-c-swatch').count(), 5);
    assert.deepEqual(await pinned.locator('[data-metric]').evaluateAll(els => els.map(el => el.dataset.metric)), ['total', 'output', 'cacheRead', 'pricedUSD']);
    assert.equal(await host.locator('.up-tv-c-toolbar').count(), 0);
    const heatmap = host.locator('.up-tv-c-grid');
    assert.equal(await heatmap.locator('.up-tv-c-cell').count(), 840);
    const current = heatmap.locator('[data-current="true"]');
    assert.equal(await current.count(), 1);
    assert.equal(await current.getAttribute('data-day'), '34');
    assert.equal(await current.getAttribute('data-hour'), String(await page.evaluate(clock => new Date(clock).getHours(), now)));
    assert.notEqual(await current.getAttribute('data-state'), 'uncovered');
    for (const theme of ['light', 'dark']) {
      await page.evaluate(value => document.documentElement.setAttribute('data-theme', value), theme);
      const report = await current.evaluate(cell => {
        const originalClass = cell.className, originalStyle = cell.getAttribute('style');
        const bounds = () => {
          const b = cell.getBoundingClientRect();
          return [b.x, b.y, b.width, b.height];
        };
        const before = bounds();
        const probe = document.createElement('span');
        probe.style.color = 'var(--wb-ok)';
        cell.appendChild(probe);
        const green = getComputedStyle(probe).color;
        probe.remove();
        const samples = [0, 48, 100].map(level => {
          cell.style.setProperty('--up-tv-level', level + '%');
          cell.classList.toggle('is-peak', level === 100);
          const style = getComputedStyle(cell);
          const shadow = style.boxShadow;
          cell.removeAttribute('data-current');
          const without = bounds();
          cell.setAttribute('data-current', 'true');
          return { shadow, background: style.backgroundColor, without, with: bounds() };
        });
        const b = cell.getBoundingClientRect();
        let clipped = false;
        for (let node = cell.parentElement; node; node = node.parentElement) {
          const style = getComputedStyle(node);
          if (style.overflow === 'hidden' || style.contain.includes('paint')) {
            const outer = node.getBoundingClientRect();
            clipped ||= b.left < outer.left || b.right > outer.right || b.top < outer.top || b.bottom > outer.bottom;
          }
        }
        cell.className = originalClass;
        if (originalStyle === null) cell.removeAttribute('style');
        else cell.setAttribute('style', originalStyle);
        return { green, samples, before, after: bounds(), clipped };
      });
      assert.equal(report.green, theme === 'light' ? 'rgb(29, 115, 72)' : 'rgb(108, 195, 154)');
      for (const sample of report.samples) {
        assert.ok(sample.shadow.includes(report.green), JSON.stringify(sample));
        assert.match(sample.shadow, /inset/);
        assert.match(sample.shadow, /0px 0px 0px 2px/);
        assert.deepEqual(sample.with, sample.without, 'marker changes no geometry');
      }
      assert.deepEqual(report.before, report.after);
      assert.equal(report.clipped, false, theme + ': current cell is inside clipping ancestors');
      await current.hover();
      assert.equal(await current.evaluate(cell => getComputedStyle(cell).outlineStyle), 'solid');
      assert.ok((await current.evaluate(cell => getComputedStyle(cell).boxShadow)).includes(report.green));
    }
    await page.mouse.move(0, 0);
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
    await pop.waitFor({ state: 'hidden' });
    await page.locator('.usage-toggle').click();
    await select('telemetry');
    assert.equal(await pinned.locator('.up-tv-d-bar').count(), 7);
    assert.equal(await host.locator('.up-tv-d-row').count(), 5);
    await pinned.locator('.up-tv-d-showZero').uncheck();
    assert.equal(await host.locator('.up-tv-d-row').count(), 4);
    await pinned.locator('.up-tv-d-showZero').check();
    await assertFitsViewport(pop);
    const models = pinned.locator('.up-tv-d-models');
    await models.uncheck();
    await models.check();
    await assertFitsViewport(pop);

    const out = process.env.WS_USAGE_CAPTURE_DIR;
    if (out) mkdirSync(out, { recursive: true });
    await exerciseTelemetry(page, pop, now, out);
    await assertFitsViewport(pop);

    assert.equal(await page.locator('.usage-toggle').evaluate(node => !!node.closest('#shell-bottom')), true, 'geometry suite exercises the production bottom-bar anchor');
    // Frame size and y stay invariant; x follows the live bottom-bar anchor.
    for (const [width, height] of [[1440, 900], [1120, 800], [720, 800], [420, 800], [1280, 560]]) {
      await page.setViewportSize({ width, height });
      let reference;
      for (const mode of modes) {
        await select(mode);
        // Bottom-bar siblings can move the toggle between modes. Sample both
        // rectangles together so stale placement still fails against the live anchor.
        const { box, toggle } = await pop.evaluate(node => ({
          box: node.getBoundingClientRect().toJSON(),
          toggle: node.ownerDocument.querySelector('.usage-toggle').getBoundingClientRect().toJSON(),
        }));
        const expectedX = Math.max(8, Math.min(toggle.right - box.width, width - box.width - 8));
        assert.ok(Math.abs(box.x - expectedX) <= 1, mode + '/' + width + '/x: ' + JSON.stringify({ box, toggle, expectedX }));
        assert.ok(Math.abs(box.width - Math.min(1000, width - 16)) <= 1);
        assert.ok(Math.abs(box.height - Math.min(620, height - 84)) <= 1);
        if (reference) for (const key of ['width', 'height', 'y']) {
          if (Math.abs(box[key] - reference[key]) <= 1) continue;
          assert.fail(mode + '/' + width + '/' + key + ': ' + JSON.stringify({ box, reference, toggle }));
        }
        reference = box;
        if (width === 1440 && ['matrix', 'telemetry'].includes(mode)) {
          const metrics = await pop.locator('.up-scroll').evaluate(node => ({ scroll: node.scrollHeight, client: node.clientHeight, overflow: getComputedStyle(node).overflowY }));
          assert.ok(metrics.scroll <= metrics.client + 1, mode + ': outer scroll overflow');
          assert.equal(metrics.overflow, 'hidden');
        }
        await assertFitsViewport(pop);
        assert.ok(box.x >= 0 && box.x + box.width <= width);
        const anchor = await page.locator('#shell-bottom').boundingBox();
        assert.ok(box.y + box.height <= anchor.y + 1);
        await assertNoHorizontalOverflow(page, mode, Math.min(1000, width - 16));
        assert.equal(await pop.locator('.up-hd').evaluate(node => getComputedStyle(node).flexWrap), 'nowrap');
        const centers = await pop.locator('.up-hd').evaluate(node => [...node.children].filter(el => el.getBoundingClientRect().height).map(el => { const b = el.getBoundingClientRect(); return b.top + b.height / 2; }));
        assert.ok(Math.max(...centers) - Math.min(...centers) <= 1);
        assert.equal(await pinned.isVisible(), modes.indexOf(mode) >= 2);
        if (mode === 'telemetry' && width === 420) assert.ok(await host.locator('.up-tv-d-table-wrap').evaluate(node => node.scrollWidth > node.clientWidth));
      }
    }

    for (const width of [1000, 720, 420]) {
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
          // Only predecessor A/C layouts have an approved reference. Pricing D
          // is captured independently; the old token-only mockup is not its oracle.
          if (mode !== 'telemetry') await captureReference(browser, mode, width, out);
        }
        if (mode === 'matrix') await expand.click();
      }
    }
    payload = { entries: quotaFixture(now).filter(e => e.harness !== 'openrouter'), history: { samples: [] }, tokenMatrix: tokenFixture(now) };
    await page.setViewportSize({ width: 1440, height: 1000 });
    await select('progress');
    await pop.locator('.up-refresh-btn').click();
    await page.waitForFunction(() => document.querySelector('.usage-pop')?.getAttribute('data-layout') === 'single');
    assert.equal(await pop.getAttribute('data-layout'), 'single');
    assert.equal(await pop.locator('.up-col2').isVisible(), false);
    assert.equal(await pop.locator('.up-grp2').isVisible(), true);
    assert.equal(await pop.locator('.up-bottom-split').getAttribute('data-split'), '1');
    const setupCta = pop.locator('.up-grp2.is-werk-slim .up-w-slim .up-w-ghost');
    assert.equal(await setupCta.isVisible(), true);
    await setupCta.click();
    assert.equal(await pop.isVisible(), false);
    const settingsFrame = page.locator('#workflow-settings-card iframe');
    await settingsFrame.waitFor({ state: 'attached' });
    assert.match(await settingsFrame.getAttribute('src'), /\/settings\?section=account/);
    for (const lang of ['en', 'ko']) for (const theme of ['dark', 'light']) {
      const pricingCtx = await browser.newContext({ viewport: { width: 1096, height: 1000 }, locale: lang, colorScheme: theme });
      applyDefaultTimeouts(pricingCtx);
      await pricingCtx.addCookies([{ name: 'ws_dashboard_lang', value: lang, url: base }]);
      const pricingPage = await pricingCtx.newPage();
      pricingPage.on('pageerror', e => errors.push(e.message));
      let pricingPayload;
      let requests = 0;
      await pricingPage.route('**/rail/usage*', route => { requests++; return route.fulfill({ json: pricingPayload }); });
      await pricingPage.route('**/tracker/stores', route => route.fulfill({ json: { stores: [] } }));
      await pricingPage.route('**/api/locks/metrics*', route => route.fulfill({ status: 404 }));
      for (const variant of ['known', 'partial', 'fallback']) {
        pricingPayload = { entries: [], tokenMatrix: tokenFixture(now, variant) };
        await pricingPage.goto(base + '/s/livesession');
        await pricingPage.locator('.usage-toggle').click();
        const pricingPop = pricingPage.locator('.usage-pop');
        await pricingPop.locator('[data-v="telemetry"]').click();
        const view = pricingPop.locator('.up-token-view');
        const controls = pricingPop.locator('.up-pinned');
        assert.equal(await controls.locator('.d-price-note').count(), 1);
        assert.match(await controls.locator('.d-price-source').getAttribute('title'), /2026.*https:\/\/models.dev\/api.json/);
        assert.equal(await controls.locator('.up-tv-d-stat').count(), 6);
        const subtotal = pricingPayload.tokenMatrix.harnesses.claude.rolling['7d'].totals;
        const amount = new Intl.NumberFormat(lang, { style: 'currency', currency: 'USD', currencyDisplay: 'narrowSymbol' }).format(subtotal.pricedUSD);
        assert.equal(await view.locator('.up-tv-d-row[data-harness="claude"] .d-price-value').textContent(), amount);
        if (variant !== 'known') {
          assert.equal(await view.locator('tfoot .d-price-unmatched').textContent(), lang === 'en' ? '4 unmatched rows' : '미일치 행 4개');
          assert.equal(await view.locator('[data-model="unknown-shared-model"] .d-price-value').first().textContent(), '—');
        }
        const beforeRequests = requests;
        const report = await view.evaluate(node => {
          const body = node.querySelector('tbody');
          const rows = [...body.children];
          const started = performance.now();
          node.querySelector('[data-sort="pricedUSD"]').click();
          return { retained: [...body.children].every(row => rows.includes(row)), elapsed: performance.now() - started,
            animations: node.getAnimations({ subtree: true }).length };
        });
        assert.equal(report.retained, true);
        assert.equal(report.animations, 0);
        assert.equal(requests, beforeRequests, 'local sort makes no usage requests');
        console.log('Telemetry ' + lang + '/' + variant + ': keyed rows retained; sort=' + report.elapsed.toFixed(2) + 'ms; usage requests=0; animations=0');
        for (const width of [1000, 720, 420]) {
          await pricingPage.setViewportSize({ width: width + 16, height: 1000 });
          await assertNoHorizontalOverflow(pricingPage, 'telemetry-' + variant, width);
          await assertFitsViewport(pricingPop);
          const shares = await view.evaluate(node => [...node.querySelectorAll('.up-tv-d-share-layout')].map(cell => {
            const label = cell.querySelector('.up-tv-d-share-text');
            const range = document.createRange();
            range.selectNodeContents(label);
            const text = range.getBoundingClientRect(), bar = cell.querySelector('.up-tv-d-share').getBoundingClientRect();
            return { right: text.right, gap: bar.left - text.right, track: bar.left, width: bar.width, text: label.textContent };
          }));
          assert.ok(shares.length > 5);
          assert.ok(shares.some(share => share.text === '100.0%'));
          for (const share of shares) {
            assert.ok(share.gap >= 7, JSON.stringify({ lang, theme, width, share }));
            assert.ok(Math.abs(share.right - shares[0].right) <= 1, 'percentage right edges align');
            assert.ok(Math.abs(share.track - shares[0].track) <= 1, 'track slots align');
            assert.equal(share.width, 36);
          }

          if (out) {
            await pricingPop.screenshot({ path: path.join(out, 'pricing-' + lang + '-' + variant + '-' + width + '.png') });
            if (width === 420) {
              await view.locator('.up-tv-d-table-wrap').evaluate(node => { node.scrollLeft = node.scrollWidth; });
              await pricingPop.screenshot({ path: path.join(out, 'pricing-' + lang + '-' + variant + '-420-cost.png') });
            }
          }
        }
      }
      await pricingCtx.close();
    }
    // The Pi slot has both reported sources and no catalog or unmatched tokens.
    const costs = await ctx.newPage();
    costs.on('pageerror', e => errors.push(e.message));
    const { tokenMatrix } = costFixture(now);
    await costs.route('**/rail/usage*', route => route.fulfill({ json: { entries: [], tokenMatrix } }));
    const queries = [];
    await costs.route('**/rail/usage/telemetry?*', route => {
      queries.push(Object.fromEntries(new URL(route.request().url()).searchParams));
      const pi = tokenMatrix.harnesses['pi-rpc'].rolling['7d'];
      return route.fulfill({ json: { startMs: pi.startMs, endMs: pi.endMs, pricing: tokenMatrix.pricing,
        harnesses: { 'pi-rpc': pi } } });
    });
    await costs.route('**/api/locks/metrics*', route => route.fulfill({ status: 404 }));
    await costs.goto(base + '/s/livesession');
    await costs.locator('.usage-toggle').click();
    const costPop = costs.locator('.usage-pop');
    await costPop.locator('[data-v="telemetry"]').click();
    const controls = costPop.locator('.up-pinned');
    await controls.locator('[data-range="7d"]').click();
    for (const width of [1000, 420]) {
      await costs.setViewportSize({ width: width + 16, height: 1000 });
      await assertNoHorizontalOverflow(costs, 'cost sources', width);
      await costs.mouse.move(0, 0);
      await assertVisibleCosts(controls);
      assert.equal(await controls.locator('.d-price-coverage').innerText(), '60.0%');
      if (out) await costPop.screenshot({ path: path.join(out, 'telemetry-cost-sources-' + width + '.png') });
    }
    await controls.locator('[data-range="3h"]').click();
    assert.equal(await controls.locator('.d-price-value').innerText(), '$0.00');
    assert.equal(await controls.locator('.d-price-coverage').innerText(), '—');
    await controls.locator('[data-range="7d"]').click();
    const slot = controls.locator('select.up-tv-d-slot');
    await slot.selectOption(slotIDs.pi);
    await controls.locator('.up-tv-d-status[data-state="ready"]').waitFor();
    assert.deepEqual(queries, [{ preset: '7d', slot: slotIDs.pi }]);
    assert.equal(await controls.locator('.d-price-value').innerText(), '$0.025');
    assert.deepEqual(await controls.locator('.d-price-rate').allInnerTexts(), ['33.3%', '66.6%', '0.0%', '0.0%']);
    await slot.selectOption('');
    await costs.mouse.move(0, 0);
    await assertVisibleCosts(controls);
    await costs.close();
    await exerciseOpenRouter(ctx, now, out, errors);
    await exerciseHeatmap(ctx, base, out);
    assert.deepEqual(errors, []);
    console.log('PASS: OpenRouter model filters and provenance, five exclusive usage modes, quota lock and Escape, matrix expansion, heatmap hover and pin, telemetry controls, and 1000/720/420px layout');
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
