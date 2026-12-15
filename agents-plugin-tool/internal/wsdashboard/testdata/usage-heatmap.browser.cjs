// Isolated Korean/Seoul page in TestUsageTokenMatrixBrowser's disposable context.
const assert = require('node:assert/strict');
const path = require('node:path');
const { heatmapFixture, quotaFixture, sharedModel, roster } = require('./usage-token-fixture.cjs');

async function checkMenu(pop, compact) {
  const menu = pop.locator('.up-tv-c-menu[role="listbox"]');
  await menu.waitFor();
  const report = await menu.evaluate((node, sibling) => {
    const parent = node.closest('.usage-pop');
    const bounds = parent.getBoundingClientRect();
    const select = parent.querySelector('.up-tv-c-harness').getBoundingClientRect();
    const input = parent.querySelector('.up-tv-c-model').getBoundingClientRect();
    const box = node.getBoundingClientRect();
    const samples = [];
    // Probe actual intersections with the underlying grid or scrolled cards.
    // A high z-index alone cannot prove that an ancestor did not clip the menu.
    for (const option of node.querySelectorAll('[role="option"]')) {
      const rect = option.getBoundingClientRect();
      const y = rect.top + rect.height / 2;
      if (y < box.top + 4 || y > box.bottom - 4) continue;
      for (const x of [rect.left + 12, rect.left + rect.width / 2, rect.right - 12]) {
        const top = document.elementFromPoint(x, y);
        samples.push({
          model: option.dataset.model, hit: option.contains(top),
          over: document.elementsFromPoint(x, y).some(el => el.closest(sibling))
        });
      }
    }
    return {
      width: bounds.width, spans: input.width > select.width && input.left >= select.right &&
        Math.abs(input.top - select.top) <= 1 && Math.abs(input.width - box.width) <= 1,
      inside: box.top >= input.bottom && box.bottom <= bounds.bottom && box.left >= bounds.left && box.right <= bounds.right,
      samples
    };
  }, compact ? '.up-tv-c-card' : '.up-tv-c-grid');
  assert.equal(report.width, compact ? 420 : 1000);
  assert.ok(report.spans && report.inside, JSON.stringify(report));
  assert.ok(report.samples.some(s => s.over), 'no sibling overlap: ' + JSON.stringify(report));
  assert.ok(report.samples.every(s => s.hit), 'menu obscured: ' + JSON.stringify(report));
}

async function checkSummaries(pop, primary, filtered = false) {
  const pin = pop.locator('.up-tv-c-pin');
  const cards = pop.locator('.up-tv-c-cards');
  assert.equal(await pin.getAttribute('data-primary'), primary);
  assert.equal(await cards.getAttribute('data-primary'), primary);
  assert.deepEqual(await cards.locator('.up-tv-c-card').evaluateAll(els => els.map(el => el.dataset.harness)), roster);
  const blocks = pop.locator('.up-tv-c-pin, .up-tv-c-card [data-range]');
  assert.equal(await blocks.count(), 11);
  const actual = [];
  for (const block of await blocks.all()) {
    // At compact widths the last row is below the fold. Bring each pair
    // into the scroll viewport and test both rendered labels for occlusion.
    await block.scrollIntoViewIfNeeded();
    const result = await block.evaluate(el => {
      const price = el.querySelector('.up-tv-c-price');
      const tokens = el.querySelector('.up-tv-c-tokens');
      const visible = [tokens, price].every(label => {
        const rect = label.getBoundingClientRect();
        const style = getComputedStyle(label);
        const hit = document.elementFromPoint(rect.left + rect.width / 2, rect.top + rect.height / 2);
        return rect.width > 0 && rect.height > 0 && label.textContent.length > 0 &&
          style.visibility === 'visible' && Number(style.opacity) > 0 && label.contains(hit);
      });
      const p = price.getBoundingClientRect(), t = tokens.getBoundingClientRect();
      const usdFirst = el.dataset.range ? p.top < t.top : Number(getComputedStyle(price).order) < Number(getComputedStyle(tokens).order);
      return { visible, usdFirst, tokens: tokens.title, price: price.textContent, state: price.dataset.state };
    });
    assert.ok(result.visible, JSON.stringify(result));
    assert.equal(result.usdFirst, primary === 'usd', JSON.stringify(result));
    actual.push([result.tokens, result.price, result.state]);
  }
  const zero = ['0', '$0.00', 'full'];
  const partial = ['200', '$1.25 · 일부 반영', 'partial'];
  const shared = ['100', '$1.25', 'full'];
  assert.deepEqual(actual, filtered ? [
    ['200', '$2.50', 'full'], shared, ['300', '$3.75', 'full'], shared, shared, zero, zero, zero, zero, zero, zero
  ] : [
    ['500', '$3.70 · 일부 반영', 'partial'],
    ['140', '$1.65', 'full'], ['340', '$4.15', 'full'], partial, partial,
    ['80', 'USD — · 가격 미상', 'unpriced'], ['240', 'USD — · 가격 미상', 'unpriced'],
    ['60', '$0.60', 'full'], ['130', '$1.30', 'full'], ['20', '$0.20', 'full'], ['20', '$0.20', 'full']
  ]);
}

async function exerciseHeatmap(ctx, base, out) {
  const page = await ctx.newPage();
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  try {
    const now = Date.UTC(2026, 10, 30, 3, 45); // 12:45 in Seoul.
    const { history, project } = heatmapFixture(now);
    const payload = { entries: quotaFixture(now), history: { samples: [] }, tokenMatrix: history };
    const requests = [];
    await page.addInitScript(clock => { Date.now = () => clock; }, now);
    await page.route('**/tracker/stores', route => route.fulfill({ json: { stores: [] } }));
    await page.route('**/rail/usage*', route => route.fulfill({ json: payload }));
    await page.route('**/rail/usage/heatmap*', route => {
      const req = route.request();
      const url = new URL(req.url());
      requests.push([req.method(), url.pathname + url.search]);
      return route.fulfill({ json: project(url.searchParams.get('model') || '') });
    });
    await page.goto(base + '/s/livesession');
    await page.locator('.usage-toggle').click();
    const pop = page.locator('.usage-pop');
    const harness = pop.locator('select.up-tv-c-harness');
    const input = pop.locator('input.up-tv-c-model[role="combobox"]');
    const menu = pop.locator('.up-tv-c-menu');
    const options = menu.locator('[role="option"]');
    const scroll = pop.locator('.up-scroll');
    const ready = async (query = '') => {
      await pop.locator('.up-tv-c-status[data-state="ready"]').waitFor({ state: 'attached' });
      assert.deepEqual(requests.at(-1), ['GET', '/rail/usage/heatmap' + query]);
    };
    const capture = async name => {
      if (out) await pop.screenshot({ path: path.join(out, 'heatmap-' + name + '.png') });
    };
    await pop.locator('.up-as-opt[data-v="heatmap"]').click();
    await ready();
    await checkSummaries(pop, 'tokens');
    await capture('tokens');
    await scroll.evaluate(node => { node.scrollTop = 0; });
    await input.click();
    await checkMenu(pop, false);
    await capture('menu');
    await input.fill('Ap5');
    assert.deepEqual(await options.allTextContents(), ['Alpha-5-mini', sharedModel, 'openai/Alpha-5']);
    await input.press('Escape');
    assert.equal(await menu.isVisible(), false);
    assert.ok(await pop.isVisible());
    await harness.selectOption('claude');
    await input.click();
    await input.fill('Ap5');
    assert.deepEqual(await options.allTextContents(), ['Alpha-5-mini', sharedModel]);
    await options.filter({ hasText: sharedModel }).click();
    await ready('?model=Lab%2FAlpha%2B5%20%26%20Pro');
    assert.equal(await input.inputValue(), sharedModel);
    assert.equal(await pop.locator('.up-tv-c-pin-stats').getAttribute('title'), '100');
    await harness.selectOption({ value: '' });
    await checkSummaries(pop, 'tokens', true);
    await pop.locator('button.up-tv-c-clear').click();
    await ready();
    await pop.locator('[data-metric="pricedUSD"]').click();
    await ready();
    await checkSummaries(pop, 'usd');
    await capture('usd');
    await pop.locator('.up-tv-c-cell[data-day="33"][data-hour="12"]').click();
    assert.equal(await pop.locator('.up-tv-c-pin .up-tv-c-price').textContent(), '$3.20 · 일부 반영');
    await pop.locator('.up-tv-c-cell[data-current="true"]').click();

    // A short compact viewport puts the scrolled cards directly under the menu.
    await page.setViewportSize({ width: 436, height: 500 });
    await page.waitForFunction(() => {
      const box = document.querySelector('.usage-pop').getBoundingClientRect();
      return box.width === 420 && box.left >= 0 && box.right <= innerWidth && box.top >= 0 && box.bottom <= innerHeight;
    });
    await checkSummaries(pop, 'usd');
    await pop.locator('[data-metric="total"]').click();
    await checkSummaries(pop, 'tokens');
    await scroll.evaluate(node => { node.scrollTop = node.scrollHeight; });
    await input.click();
    await checkMenu(pop, true);
    await capture('menu-compact');
    await input.fill('Ap5');
    await input.press('ArrowDown');
    await input.press('Enter');
    await ready('?model=Lab%2FAlpha%2B5%20%26%20Pro');
    assert.equal(await input.inputValue(), sharedModel);
    await checkSummaries(pop, 'tokens', true);
    assert.deepEqual(errors, []);
  } finally {
    await page.close();
  }
}

module.exports = { exerciseHeatmap };
