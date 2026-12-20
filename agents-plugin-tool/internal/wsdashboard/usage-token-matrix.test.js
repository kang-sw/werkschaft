const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { makeEnv, flush, nodes, open, modeButtons, modeButton } = require('./testdata/usage-token-env.cjs');
const { roster, total, quotaFixture, tokenFixture, telemetrySlots, costFixture } = require('./testdata/usage-token-fixture.cjs');
const { openRouterMatrix, deepseek } = require('./testdata/usage-werk-fixture.cjs');
const now = Date.UTC(2026, 10, 30, 12);

function selected(pop) {
  return modeButtons(pop).filter(b => b.getAttribute('aria-selected') === 'true' && !b.parentNode.hidden)
    .map(b => b.getAttribute('data-v'));
}
function hidden(pop, cls) { return pop.el.querySelector(cls).hidden; }

test('five exclusive header choices and rolling matrix values', async () => {
  const env = makeEnv({ now });
  const payload = tokenFixture(now);
  const pop = await open(env, quotaFixture(now).slice(0, 1), payload);
  assert.deepEqual(modeButtons(pop).map(b => b.getAttribute('data-v')), ['progress', 'timeline', 'matrix', 'heatmap', 'telemetry']);
  assert.equal(nodes(pop.el.querySelector('.up-axis-seg'), '.up-as-opt').length, 2);
  assert.equal(nodes(pop.el.querySelector('.up-token-seg'), '.up-as-opt').length, 3);
  assert.equal(pop.el.querySelector('.up-tm'), null);
  assert.equal(pop.el.querySelector('.up-token-view').children.length, 0);

  modeButton(pop, 'matrix').emit('click');
  assert.deepEqual(selected(pop), ['matrix']);
  assert.ok(hidden(pop, '.up-body-grid') && hidden(pop, '.up-col1') && hidden(pop, '.up-col2'));
  const row = nodes(pop.el, '.up-tv-a-row')[0];
  assert.deepEqual(nodes(pop.el, '.up-tv-a-row').map(el => el.getAttribute('data-harness')), roster);
  assert.deepEqual(nodes(row, '.up-tv-a-num').map(el => el.title),
    ['3h', '24h', '7d', '35d'].map(range => total(payload.harnesses.claude.rolling[range].totals).toLocaleString('en')));
  const kpis = nodes(pop.el, '.up-tv-kpi-value');
  const grand = range => roster.reduce((sum, id) => sum + total(payload.harnesses[id].rolling[range].totals), 0);
  assert.equal(kpis.length, 4);
  assert.equal(kpis[0].title, grand('35d').toLocaleString('en'));
  assert.equal(kpis[2].title, grand('3h').toLocaleString('en'));
  assert.equal(nodes(pop.el, '.up-tv-a-models').length, 1);
  assert.equal(nodes(pop.el, '.up-tv-a-bar').length, 5);
  row.emit('click');
  assert.equal(nodes(pop.el, '.up-tv-a-models').length, 0);
  assert.equal(nodes(pop.el, '.up-tv-a-bar').length, 0);
  nodes(pop.el, '.up-tv-a-row').at(-1).emit('click');
  assert.match(pop.el.textContent, /No token usage in selected harness/);
  for (const name of ['timeline', 'progress']) {
    modeButton(pop, name).emit('click');
    assert.deepEqual(selected(pop), [name]);
    assert.equal(hidden(pop, '.up-body-grid'), false);
    assert.equal(pop.el.querySelector('.up-token-view').children.length, 0);
    assert.equal(pop.el.querySelector('.up-tm'), null);
  }
});

test('token group visibility and return to the preceding group tab across layouts', async () => {
  const base = quotaFixture(now);
  const token = tokenFixture(now);
  for (const [viewport, entries, quotaLayout, initial] of [
    [1440, base, 'wide', true],
    [1100, base, 'wide', true],
    [1100, [base[0]], 'single', true],
    [1100, [base[1]], 'werk-only', false],
    [1100, [], 'token', false]
  ]) {
    const pop = await open(makeEnv({ now, innerWidth: viewport }), entries, token);
    assert.equal(pop.el.getAttribute('data-layout'), quotaLayout);
    assert.equal(hidden(pop, '.up-axis-seg'), !initial);
    assert.equal(hidden(pop, '.up-token-seg'), false);
    modeButton(pop, 'matrix').emit('click');
    assert.deepEqual(selected(pop), ['matrix']);
    assert.equal(pop.el.querySelector('.up-gtabs'), null);
    assert.equal(hidden(pop, '.up-axis-seg'), !entries.length);
    if (entries.length) {
      modeButton(pop, 'timeline').emit('click');
      assert.equal(pop.el.getAttribute('data-layout'), quotaLayout);
      assert.equal(hidden(pop, '.up-axis-seg'), quotaLayout === 'werk-only');

    }
  }
  const pop = await open(makeEnv({ now }), [], undefined);
  assert.equal(pop.el.getAttribute('data-layout'), 'empty');
  assert.ok(hidden(pop, '.up-axis-seg') && hidden(pop, '.up-token-seg'));
});

test('token refresh and resize skip quota draws; absent data restores the stored mode', async () => {
  const env = makeEnv({ now, withPerfHooks: true });
  const entries = [quotaFixture(now)[0]];
  const tokenMatrix = tokenFixture(now);
  const pop = await open(env, entries, tokenMatrix);
  env.fireResize(680);
  pop.el.querySelector('.up-legend-btn').emit('click');
  assert.equal(env.draws.legend, 1);
  assert.ok(env.draws.charts > 0);
  const before = { ...env.draws };
  modeButton(pop, 'matrix').emit('click');
  assert.deepEqual(env.draws, before);
  assert.equal(pop.el.querySelector('.up-legend-btn').getAttribute('aria-expanded'), 'false');
  assert.ok(hidden(pop, '.up-legend-btn') && hidden(pop, '.up-legend'));
  const refresh = async data => {
    env.set(data);
    pop.el.querySelector('.up-refresh-btn').emit('click');
    await flush();
  };
  env.fireResize(1080);
  env.fireResize(720);
  env.flushResize();
  await refresh({ entries });
  assert.equal(pop.el.querySelector('.up-tv-empty').textContent, 'No token usage recorded yet');
  assert.deepEqual(selected(pop), ['matrix']);
  await refresh({ entries: [] });
  assert.equal(pop.el.getAttribute('data-layout'), 'empty');
  assert.deepEqual(selected(pop), []);
  await refresh({ entries, tokenMatrix });
  assert.deepEqual(selected(pop), ['matrix']);
  assert.deepEqual(env.draws, before);
  pop.close();
  pop.el.hidden = true;
  await refresh({ entries, tokenMatrix });
  assert.equal(pop.el.querySelector('.up-token-view').children.length, 0);
  pop.open();
  assert.equal(pop.el.querySelector('.up-token-view').children.length, 0);
  pop.el.hidden = false;
  pop.focus();
  assert.equal(nodes(pop.el, '.up-tv-a-kpi').length, 4);
});

test('heatmap metric, click pin, deduplicated pointer frames, and rolling cards', async () => {
  const env = makeEnv({ now, withPerfHooks: true });
  const payload = tokenFixture(now);
  const pop = await open(env, quotaFixture(now), payload);
  const { el } = pop;
  modeButton(pop, 'heatmap').emit('click');
  assert.deepEqual(selected(pop), ['heatmap']);
  const pinned = el.querySelector('.up-pinned'), host = el.querySelector('.up-token-view');
  assert.equal(pinned.hidden, false);
  assert.ok(pinned.querySelector('.up-tv-c-toolbar'));
  const harness = pinned.querySelector('.up-tv-c-harness');
  assert.equal(harness.tagName, 'select');
  assert.deepEqual(nodes(harness, 'option').map(option => option.value), ['', ...roster]);
  assert.equal(pinned.querySelector('.up-tv-c-model').getAttribute('role'), 'combobox');
  await flush();
  assert.equal(pinned.querySelector('.up-tv-c-status').getAttribute('data-state'), 'ready');
  assert.equal(nodes(pinned, '.up-tv-c-swatch').length, 5);
  assert.deepEqual(nodes(pinned, '.up-tv-control').map(b => b.getAttribute('data-metric')), ['total', 'output', 'cacheRead', 'pricedUSD']);
  assert.equal(host.querySelector('.up-tv-c-toolbar'), null);
  assert.ok(host.querySelector('.up-tv-c-grid'));
  const grid = el.querySelector('.up-tv-c-grid');
  const cells = nodes(grid, '.up-tv-c-cell');
  assert.equal(cells.length, 840);
  const findCell = (day, hour) => cells.find(cell => +cell.getAttribute('data-day') === day && +cell.getAttribute('data-hour') === hour);
  const currentHour = new Date(now).getHours();
  const cell = findCell(34, currentHour);
  assert.equal(cell.getAttribute('data-state'), 'used');
  const totalLevel = cell.style['--up-tv-level'];
  const metric = key => nodes(el, '.up-tv-control').find(button => button.getAttribute('data-metric') === key);
  metric('output').emit('click');
  assert.equal(metric('output').getAttribute('aria-pressed'), 'true');
  assert.notEqual(cell.style['--up-tv-level'], totalLevel);
  grid.emit('click', { target: findCell(33, 0) });
  assert.equal(nodes(grid, '.is-pinned')[0], nodes(grid, '.up-tv-c-day')[33]);
  const card = nodes(el, '.up-tv-c-card')[0];
  const claude = payload.harnesses.claude.rolling;
  assert.deepEqual(nodes(card, 'b').map(b => b.title), ['3h', '7d'].map(key => total(claude[key].totals).toLocaleString('en')));
  assert.match(card.textContent, /Savings \d+%/);
  card.emit('click');
  assert.equal(harness.value, 'claude');
  grid.emit('click', { target: cell });
  const day = new Date(now).toDateString();
  const claudeToday = payload.harnesses.claude.hourly.filter(([offset]) =>
    new Date(payload.hourlyStart + offset * payload.bucketMs).toDateString() === day);
  const expected = claudeToday.reduce((sum, [, input, output, read, write]) => sum + input + output + read + write, 0);
  const turns = claudeToday.reduce((sum, row) => sum + row[5], 0);
  assert.equal(el.querySelector('.up-tv-c-pin-stats').title, expected.toLocaleString('en'));
  const peak = claudeToday.reduce((best, row) => row[2] > best[2] ? row : best);
  const peakHour = new Date(payload.hourlyStart + peak[0] * payload.bucketMs).getHours();
  assert.match(el.querySelector('.up-tv-c-pin').textContent, new RegExp(turns.toLocaleString('en') + ' turns.*Peak ' +
    String(peakHour).padStart(2, '0') + ':00'));
  card.emit('click');
  assert.equal(card.getAttribute('aria-pressed'), 'false');
  assert.equal(harness.value, '');
  for (let i = 0; i < 5; i++) grid.emit('pointermove', { target: cell, clientX: i, clientY: 10 });
  assert.equal(env.rafQueue.length, 1);
  env.flushRaf();
  assert.equal(el.querySelector('.up-tv-c-tip').hidden, false);
  assert.match(el.querySelector('.up-tv-c-tip').style.transform, /^translate3d/);
  grid.emit('pointerleave');
  assert.equal(el.querySelector('.up-tv-c-tip').hidden, true);
});

test('heatmap current marker moves on hour and day refresh and survives local controls', async () => {
  const start = new Date(2026, 10, 30, 22, 30).getTime();
  const env = makeEnv({ now: start });
  const pop = await open(env, [], tokenFixture(start));
  modeButton(pop, 'heatmap').emit('click');
  for (const clock of [start, start + 3600000, start + 7200000]) {
    env.setNow(clock);
    env.set({ entries: [], tokenMatrix: tokenFixture(clock) });
    pop.el.querySelector('.up-refresh-btn').emit('click');
    await flush();
    const check = () => {
      const cells = nodes(pop.el, '.up-tv-c-cell');
      const marked = cells.filter(cell => cell.getAttribute('data-current') === 'true');
      assert.equal(marked.length, 1);
      assert.equal(marked[0].getAttribute('data-day'), '34');
      assert.equal(marked[0].getAttribute('data-hour'), String(new Date(clock).getHours()));
      assert.notEqual(marked[0].getAttribute('data-state'), 'uncovered');
      assert.ok(cells.every(cell => cell === marked[0] || cell.getAttribute('data-current') === null));
    };
    check();
    nodes(pop.el, '.up-tv-control').find(button => button.getAttribute('data-metric') === 'output').emit('click');
    check();
  }
});

test('local day and hour placement in UTC, half-hour timezones, and New York DST', async () => {
  const saved = process.env.TZ;
  try {
    const cases = [
      ['UTC', Date.UTC(2026, 2, 8, 16), [6, 7], [6, 7], 2, 17],
      ['Asia/Kolkata', Date.UTC(2026, 2, 8, 16), [6, 7], [11, 12], 2, 22],
      ['America/New_York', Date.UTC(2026, 2, 8, 16), [6, 7], [1, 3], 1, 2],
      ['America/New_York', Date.UTC(2026, 10, 1, 16), [5, 6], [1], 1, 12]
    ];
    for (const [zone, clock, utcHours, localHours, zeroOffset, uncovered] of cases) {
      process.env.TZ = zone;
      const payload = tokenFixture(clock);
      const h = payload.harnesses.claude;
      payload.harnesses = { claude: h };
      const midnight = Date.UTC(2026, new Date(clock).getUTCMonth(), new Date(clock).getUTCDate());
      h.hourly = utcHours.map((hour, i) => [(midnight + hour * payload.bucketMs - payload.hourlyStart) / payload.bucketMs, 20 * (i + 1), 0, 0, 0, i + 1]);
      const pop = await open(makeEnv({ now: clock }), [], payload);
      modeButton(pop, 'heatmap').emit('click');
      await flush();
      assert.equal(pop.el.querySelector('.up-tv-c-status').getAttribute('data-state'), 'ready', zone);
      const today = nodes(pop.el, '.up-tv-c-day')[34];
      const cells = nodes(today, '.up-tv-c-cell');
      assert.deepEqual(cells.filter(c => c.getAttribute('data-state') === 'used').map(c => +c.getAttribute('data-hour')), localHours, zone);
      assert.equal(cells[localHours.at(-1) + zeroOffset].getAttribute('data-state'), 'zero', zone);
      assert.equal(cells[uncovered].getAttribute('data-state'), 'uncovered', zone);
      const marked = nodes(pop.el, '.up-tv-c-cell').filter(c => c.getAttribute('data-current') === 'true');
      assert.equal(marked.length, 1, zone);
      assert.equal(marked[0], cells[new Date(clock).getHours()], zone);
      assert.equal(pop.el.querySelector('.up-tv-c-pin-stats').title, '60', zone);
      assert.match(pop.el.querySelector('.up-tv-c-pin-stats').textContent, /3 turns/, zone);
      nodes(pop.el, '.up-tv-control').find(b => b.getAttribute('data-metric') === 'pricedUSD').emit('click');
      await flush();
      assert.equal(pop.el.querySelector('.up-tv-c-price').textContent, '<$0.01', zone);
      assert.deepEqual(cells.filter(c => c.getAttribute('data-state') === 'used').map(c => +c.getAttribute('data-hour')), localHours, zone);
      assert.equal(cells[uncovered].getAttribute('data-state'), 'uncovered', zone);
      const grid = pop.el.querySelector('.up-tv-c-grid');
      grid.emit('pointermove', { target: cells[localHours[0]], clientX: 12, clientY: 20 });
      const tip = pop.el.querySelector('.up-tv-c-tip');
      assert.ok(tip.textContent.includes((localHours.length === 1 ? '60' : '20') + ' priced tokens'), zone);
      assert.match(tip.textContent, /<\$0\.01/, zone);
      modeButton(pop, 'telemetry').emit('click');
      assert.equal(nodes(pop.el, '.up-tv-d-bar').at(-1).title, '60', zone);
    }
  } finally {
    if (saved === undefined) delete process.env.TZ;
    else process.env.TZ = saved;
  }
});

test('telemetry sorting, model expansion, zero filter, ranges, and daily ribbon', async () => {
  const payload = tokenFixture(now);
  const pop = await open(makeEnv({ now }), quotaFixture(now), payload);
  modeButton(pop, 'telemetry').emit('click');
  assert.deepEqual(selected(pop), ['telemetry']);
  const { el } = pop;
  const rows = () => nodes(el, '.up-tv-d-row');
  const countModels = () => nodes(el, '.up-tv-d-model').filter(row => !row.hidden).length;
  const order = () => rows().map(row => row.getAttribute('data-harness'));
  const value = (id, key) => {
    const row = payload.harnesses[id].rolling['7d'].totals;
    return key === 'total' ? total(row) : row[key];
  };
  const sorted = (key, dir) => roster.slice().sort((a, b) => dir * (value(a, key) - value(b, key)));
  const sort = key => nodes(el, '.up-tv-sort').find(btn => btn.getAttribute('data-sort') === key);
  assert.deepEqual(order(), sorted('total', -1));
  const all = el.querySelector('.up-tv-d-models');
  assert.equal(all.checked, true);
  assert.equal(countModels(), 8);
  all.checked = false; all.emit('change');
  sort('total').emit('click');
  assert.deepEqual(order(), sorted('total', 1));
  sort('input').emit('click');
  assert.deepEqual(order(), sorted('input', -1));
  assert.equal(countModels(), 0);
  const claudeRow = rows().find(row => row.getAttribute('data-harness') === 'claude');
  claudeRow.emit('click');
  assert.equal(countModels(), 2);
  const claudeModels = () => nodes(el, '.up-tv-d-model')
    .filter(row => !row.hidden && row.getAttribute('data-harness') === 'claude').map(row => nodes(row, 'td')[0].title);
  assert.deepEqual(claudeModels(), ['claude-sonnet-4-5-mini', 'claude-sonnet-4-5']);
  sort('input').emit('click');
  assert.deepEqual(order(), sorted('input', 1));
  assert.deepEqual(claudeModels(), ['claude-sonnet-4-5', 'claude-sonnet-4-5-mini']);

  assert.equal(all.indeterminate, true);
  all.checked = true; all.emit('change');
  assert.equal(countModels(), 8);
  all.checked = false; all.emit('change');
  assert.equal(countModels(), 0);
  const zero = el.querySelector('.up-tv-d-showZero');
  assert.equal(zero.checked, true);
  zero.checked = false; zero.emit('change');
  assert.equal(rows().length, 4);
  const bars = nodes(el, '.up-tv-d-bar');
  assert.equal(bars.length, 7);
  assert.ok(bars.some(bar => parseFloat(bar.style.height) > 2));
  for (const key of ['3h', '24h', '7d', '35d']) {
    nodes(el, '.up-tv-control').find(btn => btn.getAttribute('data-range') === key).emit('click');
    const grand = roster.reduce((sum, id) => sum + total(payload.harnesses[id].rolling[key].totals), 0);
    assert.equal(el.querySelector('.up-tv-d-stat').querySelector('b').title, grand.toLocaleString('en'));
    assert.equal(nodes(el, '.up-tv-d-bar')[0], bars[0], 'range changes leave the daily ribbon intact');
  }
});

test('all eleven locales render all token views and headers', async () => {
  for (const locale of fs.readdirSync(path.join(__dirname, '../wsi18n/tables')).map(file => file.replace('.json', ''))) {
    const pop = await open(makeEnv({ now, locale }), quotaFixture(now), { ...tokenFixture(now), slots: telemetrySlots(now) });
    for (const key of ['matrix', 'heatmap', 'telemetry']) {
      modeButton(pop, key).emit('click');
      assert.deepEqual(selected(pop), [key]);
      if (key === 'heatmap') {
        await flush();
        assert.equal(pop.el.querySelector('.up-tv-c-status').getAttribute('data-state'), 'ready', locale);
        assert.doesNotMatch(pop.el.querySelector('.up-pinned').textContent, /js\.usage\.|\{\d+\}/);
      }
      if (key === 'telemetry') {
        pop.el.querySelector('.up-tv-d-custom').emit('click');
        const dialog = pop.el.querySelector('.up-tv-d-dialog');
        assert.doesNotMatch(pop.el.querySelector('.up-pinned').textContent, /js\.usage\.|\{\d+\}/);
        dialog.querySelector('.up-tv-d-cancel').emit('click');
      }
      assert.doesNotMatch(pop.el.querySelector('.up-token-view').textContent, /js\.usage\.|\{\d+\}/);
    }
  }
});

const usd = (locale, value, exact = false) => new Intl.NumberFormat(locale, {
  style: 'currency', currency: 'USD', currencyDisplay: 'narrowSymbol', maximumFractionDigits: exact ? 12 : 2
}).format(value);
const usd3 = (locale, value) => new Intl.NumberFormat(locale, {
  style: 'currency', currency: 'USD', currencyDisplay: 'narrowSymbol',
  minimumFractionDigits: 2, maximumFractionDigits: 3
}).format(value);
const usdDisplay = (locale, value) => value > 0 && value < 0.001 ? '<' + usd3(locale, 0.001) : usd3(locale, value);
const coverage = (locale, totals) => new Intl.NumberFormat(locale, {
  style: 'percent', minimumFractionDigits: 1, maximumFractionDigits: 1
}).format(Math.floor(totals.pricedTokens / (totals.pricedTokens + totals.unpricedTokens) * 1000) / 1000);

for (const locale of ['en', 'ko']) {
  test('telemetry pricing states, source, ranges and tokens: ' + locale, async () => {
    for (const variant of ['known', 'partial', 'unmatched', 'fallback', 'legacy', 'free', 'tiny', 'empty']) {
      const payload = tokenFixture(now, variant);
      if (variant === 'empty') {
        for (const usage of Object.values(payload.harnesses)) {
          for (const window of Object.values(usage.rolling)) {
            for (const key of Object.keys(window.totals)) window.totals[key] = 0;
            window.models = [];
          }
          usage.hourly = [[839, 0, 0, 0, 0, 0]];
        }
      }
      const env = makeEnv({ now, locale });
      const pop = await open(env, [], payload);
      modeButton(pop, 'telemetry').emit('click');
      const host = pop.el.querySelector('.up-token-view');
      const pinned = pop.el.querySelector('.up-pinned');
      const source = pinned.querySelector('.d-price-source');
      const translated = key => env.window.wsT('js.usage.tm_d_' + key);
      assert.equal(nodes(pinned, '.up-tv-d-stat')[4].querySelector('span').textContent, translated('combined') + ' ($)');
      assert.ok(pinned.textContent.includes(translated('price_explanation')));
      assert.equal(source.textContent, variant === 'legacy' ? translated('price_unavailable') :
        variant === 'fallback' ? translated('price_fallback') : 'models.dev');
      if (variant !== 'legacy') {
        assert.match(source.title, /2026/);
        assert.match(source.title, /https:\/\/models.dev\/api.json/);
      }
      for (const range of ['3h', '24h', '7d', '35d']) {
        nodes(pop.el.querySelector('.up-pinned'), '.up-tv-control').find(button => button.getAttribute('data-range') === range).emit('click');
        const windows = roster.map(id => payload.harnesses[id].rolling[range]);
        const totals = windows.reduce((sum, window) => {
          for (const key of ['pricedUSD', 'pricedTokens', 'unpricedTokens', 'unmatchedModelRows']) sum[key] += window.totals[key] || 0;
          return sum;
        }, { pricedUSD: 0, pricedTokens: 0, unpricedTokens: 0, unmatchedModelRows: 0 });
        const foot = host.querySelector('tfoot');
        const price = foot.querySelector('.d-price-value');
        const expectedPrice = !totals.pricedTokens || variant === 'legacy' ? '—' :
          variant === 'tiny' ? '<' + usd(locale, 0.01) : usd(locale, totals.pricedUSD);
        assert.equal(price.textContent, expectedPrice, variant + ' ' + range);
        const expectedSummary = expectedPrice === '—' ? '—' : usdDisplay(locale, totals.pricedUSD) +
          (totals.unpricedTokens ? ' · ' + translated('partial') : '');
        assert.equal(pinned.querySelector('.d-price-value').textContent, expectedSummary);
        if (expectedPrice !== '—') {
          assert.ok(pinned.querySelector('.d-price-value').title.includes(usd(locale, totals.pricedUSD, true)),
            variant + ' ' + range + ' exact summary title');
        }
        const expectedCoverage = variant === 'legacy' || variant === 'empty' ? '—' : coverage(locale, totals);
        const split = nodes(pinned.querySelector('.d-price-breakdown'), '.d-price-row');
        const available = variant !== 'legacy' && variant !== 'empty';
        assert.deepEqual(split.map(row => row.querySelector('.d-price-amount').textContent),
          ['—', '—', totals.pricedTokens ? usdDisplay(locale, totals.pricedUSD) : '—',
            variant === 'legacy' ? '—' : totals.unpricedTokens.toLocaleString(locale)]);
        assert.deepEqual(split.map(row => row.querySelector('.d-price-amount').title),
          ['', '', totals.pricedTokens ? usd(locale, totals.pricedUSD, true) : '', '']);
        assert.deepEqual(split.map(row => row.querySelector('.d-price-rate').textContent), available ?
          ['0.0%', '0.0%', expectedCoverage, coverage(locale, { pricedTokens: totals.unpricedTokens, unpricedTokens: totals.pricedTokens })] :
          ['—', '—', '—', '—']);
        const footCoverage = foot.querySelector('.d-price-coverage');
        assert.ok(footCoverage.textContent.startsWith(expectedCoverage));
        assert.equal(nodes(pop.el.querySelector('.up-pinned'), '.up-tv-d-stat')[5].querySelector('b').textContent, footCoverage.textContent);
        assert.equal(nodes(foot, '.d-price-unmatched').length, totals.unmatchedModelRows ? 1 : 0);
        for (const row of nodes(host, '.up-tv-d-row')) {
          const window = payload.harnesses[row.getAttribute('data-harness')].rolling[range];
          assert.deepEqual(nodes(row, 'td').slice(1, 6).map(cell => cell.title),
            ['input', 'output', 'cacheRead', 'cacheWrite', 'total'].map(key =>
              (key === 'total' ? total(window.totals) : window.totals[key]).toLocaleString(locale)));
          assert.equal(row.querySelector('.d-price-value').textContent,
            variant === 'legacy' || !window.totals.pricedTokens ? '—' :
              variant === 'tiny' ? '<' + usd(locale, 0.01) : usd(locale, window.totals.pricedUSD));
        }
        for (const row of nodes(host, '.up-tv-d-model')) {
          const window = payload.harnesses[row.getAttribute('data-harness')].rolling[range];
          const model = window.models.find(model => model.model === row.getAttribute('data-model'));
          const expected = variant === 'legacy' || !model.pricedTokens ? '—' :
            variant === 'tiny' ? '<' + usd(locale, 0.01) : usd(locale, model.pricedUSD);
          assert.equal(row.querySelector('.d-price-value').textContent, expected);
          assert.equal(nodes(row, '.d-price-unmatched').length, model.unmatchedModelRows ? 1 : 0);
          if (variant === 'tiny') assert.ok(row.querySelector('.d-price-value').title.includes(usd(locale, model.pricedUSD, true)));
        }
      }
      assert.equal(env.rafQueue.length, 0, 'no idle animation');
    }
  });
}

test('OpenRouter telemetry separates catalog metadata, dimension sources and reported coverage', async t => {
  const pop = await open(makeEnv({ now }), [], openRouterMatrix(now));
  t.after(() => pop.close());
  modeButton(pop, 'telemetry').emit('click');
  const pinned = pop.el.querySelector('.up-pinned');
  const source = pinned.querySelector('.d-price-source');
  assert.equal(source.textContent, 'models.dev · OpenRouter');
  assert.match(source.title, /models\.dev.*Nov 1, 2026.*https:\/\/models\.dev\/api\.json/);
  assert.match(source.title, /OpenRouter.*Dec 2, 2026.*https:\/\/openrouter\.ai\/api\/v1\/models/);
  assert.equal(pinned.querySelector('.d-price-value').textContent, '$3.00 · Partial');
  assert.equal(pinned.querySelector('.d-price-coverage').title, '8,000 priced tokens · 2,000 unpriced tokens');
  assert.deepEqual(nodes(pinned, '.d-price-row').map(row => [
    row.getAttribute('data-source'), row.querySelector('.d-price-amount').textContent, row.querySelector('.d-price-rate').textContent
  ]), [
    ['provider_actual', '$1.50', '10.0%'], ['pi_estimate', '$1.00', '20.0%'],
    ['pricing_catalog_estimate', '$0.50', '50.0%'], ['unmatched', '2,000', '20.0%']
  ]);
  const model = id => nodes(pop.el, '.up-tv-d-model').find(row => row.getAttribute('data-model') === 'openrouter/' + id);
  const priced = model(deepseek);
  const cost = priced.querySelector('.d-price-value');
  assert.equal(cost.textContent, '$0.50');
  assert.match(cost.title, /Pricing-catalog estimate.*Input · Pricing: OpenRouter.*openrouter\.ai/);
  assert.match(cost.title, /Output · Pricing: models\.dev.*models\.dev\/api\.json/);
  assert.equal(priced.querySelector('.d-price-coverage').textContent, '100.0%');
  assert.equal(priced.querySelector('.d-price-unmatched'), null);
  const reported = model('vendor-a/shared').querySelector('.d-price-value');
  assert.equal(reported.textContent, '$2.50');
  assert.doesNotMatch(reported.title, /catalog|OpenRouter|models\.dev/);
  assert.equal(model('example/unknown').querySelector('.d-price-value').textContent, '—');
  assert.ok(model('example/unknown').querySelector('.d-price-unmatched'));
});

test('telemetry partitions cost and token coverage as the range changes', async () => {
  const { tokenMatrix } = costFixture(now);
  const pop = await open(makeEnv({ now }), [], tokenMatrix);
  modeButton(pop, 'telemetry').emit('click');
  const pinned = pop.el.querySelector('.up-pinned');
  const rows = nodes(pinned.querySelector('.d-price-breakdown'), '.d-price-row');
  const range = key => nodes(pinned, '.up-tv-control').find(b => b.getAttribute('data-range') === key).emit('click');
  const summary = () => pinned.querySelector('.d-price-value').textContent;
  const amountTitles = () => rows.map(row => row.querySelector('.d-price-amount').title);
  const values = cls => rows.map(row => row.querySelector(cls).textContent);
  assert.deepEqual(rows.map(row => row.getAttribute('data-source')),
    ['provider_actual', 'pi_estimate', 'pricing_catalog_estimate', 'unmatched']);
  assert.deepEqual(values('.d-price-label'), ['Provider actual', 'Pi estimate', 'Pricing-catalog estimate', 'Unmatched · Tokens']);
  assert.equal(summary(), '$0.525 · Partial');
  assert.ok(pinned.querySelector('.d-price-value').title.includes('$0.525011261234 · Partial'));
  assert.equal(pinned.querySelector('.d-price-coverage').textContent, '60.0%');
  assert.deepEqual(values('.d-price-amount'), ['<$0.001', '$0.025', '$0.50', '4,000']);
  assert.deepEqual(amountTitles(), ['$0.000011261234', '$0.025', '$0.50', '']);
  assert.deepEqual(values('.d-price-rate'), ['10.0%', '20.0%', '30.0%', '40.0%']);

  range('24h');
  assert.equal(summary(), '$0.025');
  assert.ok(pinned.querySelector('.d-price-value').title.includes('$0.025011261234'));
  assert.deepEqual(amountTitles(), ['$0.000011261234', '$0.025', '', '']);
  assert.deepEqual(values('.d-price-rate'), ['33.3%', '66.6%', '0.0%', '0.0%']);
  range('3h');
  assert.equal(summary(), '$0.00');
  assert.equal(pinned.querySelector('.d-price-coverage').textContent, '—');
  assert.deepEqual(values('.d-price-amount'), ['$0.00', '—', '—', '0']);
  assert.deepEqual(amountTitles(), ['$0.00', '', '', '']);
  assert.deepEqual(values('.d-price-rate'), ['—', '—', '—', '—']);
  const zero = pinned.querySelector('.up-tv-d-showZero');
  zero.checked = false;
  zero.emit('change');
  assert.deepEqual(nodes(pop.el, '.up-tv-d-row').map(row => row.getAttribute('data-harness')), ['pi-rpc']);
  range('7d');
  assert.equal(summary(), '$0.525 · Partial');
  assert.deepEqual(amountTitles(), ['$0.000011261234', '$0.025', '$0.50', '']);
});

test('telemetry opens on cost-only history with unavailable coverage', async () => {
  for (const [usd, visible, exact] of [
    [0, '$0.00', '$0.00'], [0.00001126, '<$0.001', '$0.00001126'], [28.72297814964, '$28.723', '$28.72297814964']
  ]) {
    const { tokenMatrix } = costFixture(now);
    const pi = tokenMatrix.harnesses['pi-rpc'];
    const totals = { ...pi.rolling['3h'].totals, pricedUSD: usd,
      costSources: { provider_actual: { usd, tokens: 0, events: 1 } } };
    tokenMatrix.harnesses = { 'pi-rpc': { hourly: [], rolling: { '7d': { totals, models: [] } } } };
    const pop = await open(makeEnv({ now }), [], tokenMatrix);
    modeButton(pop, 'telemetry').emit('click');
    const pinned = pop.el.querySelector('.up-pinned');
    assert.equal(pinned.querySelector('.d-price-value').textContent, visible);
    assert.ok(pinned.querySelector('.d-price-value').title.includes(exact));
    assert.equal(nodes(pinned, '.d-price-row')[0].querySelector('.d-price-amount').textContent, visible);
    assert.equal(nodes(pinned, '.d-price-row')[0].querySelector('.d-price-amount').title, exact);
    assert.equal(pinned.querySelector('.d-price-coverage').textContent, '—');
    assert.deepEqual(nodes(pinned, '.d-price-rate').map(rate => rate.textContent), ['—', '—', '—', '—']);
  }
});

test('coverage weights tokens across harness rows and preserves legacy token mass', async () => {
  const payload = tokenFixture(now, 'partial');
  const values = [
    { input: 100, pricedTokens: 90, unpricedTokens: 10, pricedUSD: 2, unmatchedModelRows: 1 },
    { input: 900, pricedTokens: 90, unpricedTokens: 810, pricedUSD: 3, unmatchedModelRows: 1 },
    { input: 1000 }
  ];
  payload.harnesses = Object.fromEntries(['claude', 'codex', 'agy'].map((id, i) => {
    const totals = { output: 0, cacheRead: 0, cacheWrite: 0, turns: 1, ...values[i] };
    const window = { totals, models: [{ ...totals, model: 'same-model' }] };
    return [id, { ...payload.harnesses[id], rolling: Object.fromEntries(['3h', '24h', '7d', '35d'].map(range => [range, window])) }];
  }));
  const pop = await open(makeEnv({ now }), [], payload);
  modeButton(pop, 'telemetry').emit('click');
  const foot = pop.el.querySelector('tfoot');
  assert.equal(foot.querySelector('.d-price-value').textContent, '$5.00');
  assert.equal(foot.querySelector('.d-price-coverage').textContent, '9.0%2 unmatched rows');
  assert.equal(foot.querySelector('.d-price-coverage').title, '180 priced tokens · 1,820 unpriced tokens');
  const legacy = nodes(pop.el, '.up-tv-d-row').find(row => row.getAttribute('data-harness') === 'agy');
  assert.equal(legacy.querySelector('.d-price-value').textContent, '—');
  assert.equal(legacy.querySelector('.d-price-coverage').textContent, '—');
});

test('telemetry local controls reuse keyed rows with bounded DOM and layout work', async () => {
  const env = makeEnv({ now, withPerfHooks: true });
  const pop = await open(env, [], tokenFixture(now, 'partial'));
  modeButton(pop, 'telemetry').emit('click');
  const host = pop.el.querySelector('.up-token-view');
  const body = host.querySelector('tbody');
  const original = [...body.children];
  const before = { ...env.ops };
  nodes(host, '.up-tv-sort').find(button => button.getAttribute('data-sort') === 'pricedUSD').emit('click');
  assert.equal(env.ops.created - before.created, 0);
  assert.equal(env.ops.texts - before.texts, 2, 'only affected sort header labels change');
  assert.ok(body.children.every(row => original.includes(row)));
  assert.ok(env.ops.moves - before.moves <= original.length);
  const sorted = nodes(host, '.up-tv-d-row').filter(row => !row.className.includes('is-zero'));
  const prices = sorted.map(row => +row.querySelector('.d-price-value').textContent.replace(/[^0-9.]/g, ''));
  assert.deepEqual(prices, [...prices].sort((a, b) => b - a));
  const filteredBefore = { ...env.ops };
  const zero = pop.el.querySelector('.up-pinned').querySelector('.up-tv-d-showZero');
  zero.checked = false; zero.emit('change');
  assert.equal(env.ops.created - filteredBefore.created, 0);
  assert.equal(env.ops.texts - filteredBefore.texts, 0);
  assert.equal(env.ops.removed - filteredBefore.removed, 1);
  assert.equal(env.ops.moves - filteredBefore.moves, 0);
  const toggleBefore = { ...env.ops };
  nodes(host, '.up-tv-d-row')[0].emit('click');
  assert.equal(env.ops.created - toggleBefore.created, 0);
  assert.equal(env.ops.texts - toggleBefore.texts, 0);
  assert.equal(env.ops.moves - toggleBefore.moves, 0);
  assert.equal(env.ops.layouts - before.layouts, 0, 'fixture placement has no forced layout');
  assert.equal(env.rafQueue.length, 0);
  console.log('Telemetry DOM costs: sort creates 0, zero filter removes 1 row, expansion creates/moves 0; forced layouts 0; idle frames 0');
});

test('telemetry retains one share meter across repeated range switches', async () => {
  for (const single of [true, false]) {
    const payload = tokenFixture(now);
    if (single) {
      for (const id of roster.slice(1)) delete payload.harnesses[id];
    }
    const env = makeEnv({ now });
    const pop = await open(env, [], payload);
    modeButton(pop, 'telemetry').emit('click');
    const rows = nodes(pop.el, '.up-tv-d-row');
    const meters = rows.map(row => row.querySelector('.up-tv-d-share'));
    const fills = meters.map(meter => meter.children[0]);
    const colors = ['var(--k-claude)', 'var(--k-codex)', 'var(--k-agyg)', 'var(--m1)', 'var(--m4)'];
    for (const row of nodes(pop.el, '.up-tv-d-model')) {
      const slot = row.querySelector('.up-tv-d-share');
      assert.ok(slot, 'detail rows reserve a track slot');
      assert.equal(slot.getAttribute('aria-hidden'), 'true');
      assert.ok(slot.className.includes('is-reserved'));
    }
    const before = { ...env.ops };
    for (const range of ['3h', '24h', '7d', '35d', '3h']) {
      nodes(pop.el, '.up-tv-control').find(button => button.getAttribute('data-range') === range).emit('click');
      const grand = Object.values(payload.harnesses).reduce((sum, h) => sum + total(h.rolling[range].totals), 0);
      rows.forEach((row, index) => {
        const id = row.getAttribute('data-harness');
        const share = payload.harnesses[id] ? total(payload.harnesses[id].rolling[range].totals) / grand * 100 : 0;
        assert.equal(nodes(row, '.up-tv-d-share').length, 1, id + '/' + range);
        assert.equal(row.querySelector('.up-tv-d-share'), meters[index]);
        assert.equal(meters[index].children[0], fills[index]);
        assert.equal(fills[index].style.width, share + '%');
        assert.equal(fills[index].style.background, colors[roster.indexOf(id)]);
        assert.equal(meters[index].parentNode.textContent, share.toFixed(1) + '%');
      });
    }
    assert.equal(env.ops.created, before.created, 'range changes create no elements');
    assert.equal(env.ops.layouts, before.layouts, 'range changes read no layout');
  }
});

for (const values of [[0, 0, 0], [10, 0, 0], [10, 30, 20], [20, 20, 20]]) {
  test('matrix auto-expansion and lifetime persistence: ' + values, async () => {
    const payload = tokenFixture(now);
    roster.forEach((id, i) => {
      const totals = payload.harnesses[id].rolling['7d'].totals;
      for (const key of ['input', 'output', 'cacheRead', 'cacheWrite']) totals[key] = 0;
      totals.input = values[i] || 0;
      const active = payload.harnesses[id].rolling['35d'].totals;
      for (const key of ['input', 'output', 'cacheRead', 'cacheWrite']) active[key] = 0;
      active.input = values[i] || 0;
    });
    const pop = await open(makeEnv({ now }), quotaFixture(now), payload);
    modeButton(pop, 'matrix').emit('click');
    const expanded = () => nodes(pop.el, '.up-tv-a-row').filter(row => row.querySelector('button').getAttribute('aria-expanded') === 'true').map(row => row.getAttribute('data-harness'));
    const expected = roster.filter((id, i) => values[i] > 0).sort((a, b) => values[roster.indexOf(b)] - values[roster.indexOf(a)]).slice(0, 1);
    assert.deepEqual(expanded(), expected);
    assert.equal(hidden(pop, '.up-pinned'), false);
    assert.equal(nodes(pop.el.querySelector('.up-pinned'), '.up-tv-a-kpi').length, 4);
    assert.equal(nodes(pop.el.querySelector('.up-token-view'), '.up-tv-a-kpi').length, 0);
    if (expected.length) nodes(pop.el, '.up-tv-a-row').find(row => row.getAttribute('data-harness') === expected[0]).emit('click');
    const retained = expanded();
    modeButton(pop, 'progress').emit('click');
    assert.equal(hidden(pop, '.up-pinned'), true);
    modeButton(pop, 'matrix').emit('click');
    assert.deepEqual(expanded(), retained);
    pop.close(); pop.open(); pop.el.hidden = false; pop.focus(); await flush();
    assert.deepEqual(expanded(), retained);
  });
}

test('token view attributes follow active mode and clear on close', async () => {
  const pop = await open(makeEnv({ now }), quotaFixture(now), tokenFixture(now));
  const targets = ['.up-scroll', '.up-pinned'].map(cls => pop.el.querySelector(cls));
  for (const view of ['matrix', 'heatmap', 'telemetry']) {
    modeButton(pop, view).emit('click');
    targets.forEach(node => assert.equal(node.getAttribute('data-token-view'), view));
    for (const mode of ['progress', 'timeline']) {
      modeButton(pop, mode).emit('click');
      targets.forEach(node => assert.equal(node.getAttribute('data-token-view'), null));
      modeButton(pop, view).emit('click');
    }
    pop.close();
    targets.forEach(node => assert.equal(node.getAttribute('data-token-view'), null));
    pop.open(); await flush();
  }
});

test('hostless tokenViewD hands out View D without fetch, timers, or document listeners', async () => {
  const env = makeEnv({ now });
  let fetches = 0, intervals = 0;
  env.window.fetch = () => { fetches++; return Promise.resolve({ ok: true, json: () => Promise.resolve({}) }); };
  env.window.setInterval = () => { intervals++; };
  const kit = env.window.WsUsage.tokenViewD(env.doc);
  await flush();
  assert.equal(fetches, 0);
  assert.equal(intervals, 0);
  assert.deepEqual(Object.keys(env.doc.events), []);
  assert.deepEqual([...kit.harnesses.map(def => def.id).slice(0, 2)], ['claude', 'codex']);

  const host = env.doc.createElement('div'), checks = env.doc.createElement('div');
  const defs = kit.harnesses.slice(0, 2);
  const table = kit.table({ host, checks, defs, pricing: { source: 'models.dev', asOf: '2026-11-01T00:00:00Z' },
    state: { sortKey: 'total', descending: true, showZero: true, expanded: new Set() } });
  const priced = { input: 100, output: 50, cacheRead: 300, cacheWrite: 50, turns: 2,
    pricedUSD: 0.5, pricedTokens: 500, unpricedTokens: 0, unmatchedModelRows: 0 };
  const unpriced = { input: 40, output: 10, cacheRead: 0, cacheWrite: 0, turns: 1,
    pricedUSD: 0, pricedTokens: 0, unpricedTokens: 50, unmatchedModelRows: 1 };
  const totals = kit.blankTotals();
  kit.addTotals(totals, priced);
  kit.addTotals(totals, unpriced);
  table.paint([
    { def: defs[0], window: { totals: priced, models: [] } },
    { def: defs[1], window: { totals: unpriced, models: [] } }
  ], totals, 'Total');
  assert.equal(nodes(host, 'th').length, 10);
  assert.equal(nodes(checks, '.up-tv-d-checks').length, 1);
  for (const control of ['custom', 'slot', 'reset', 'dialog', 'status']) {
    for (const root of [host, checks]) assert.equal(root.querySelector('.up-tv-d-' + control), null);
  }
  assert.deepEqual(nodes(host, '.up-tv-d-row').map(row => row.getAttribute('data-harness')), ['claude', 'codex']);
  assert.equal(table.priceText(unpriced, false), '—');
  assert.equal(table.priceText(priced, false), '$0.50');
  assert.equal(table.coverageText(totals), '90.9%');
  const note = kit.priceNote(host, { source: 'models.dev', asOf: '2026-11-01T00:00:00Z' });
  assert.equal(note.className, 'd-price-note');
});
