const hour = 3600000;
const roster = ['claude', 'codex', 'agy', 'werk', 'pi-rpc'];
const fields = ['input', 'output', 'cacheRead', 'cacheWrite', 'turns'];
const pricingFields = ['pricedUSD', 'pricedTokens', 'unpricedTokens', 'unmatchedModelRows'];
const blank = () => Object.fromEntries(fields.map(key => [key, 0]));
const total = t => t.input + t.output + t.cacheRead + t.cacheWrite;

function quotaFixture(now) {
  const windows = [
    { kind: 'five_hour', percent: 34, asOf: now, resetsAt: now + hour },
    { kind: 'seven_day', percent: 48, asOf: now, resetsAt: now + 2 * 24 * hour }
  ];
  return [
    { harness: 'claude', label: 'Claude', status: 'ok', asOf: now, source: 'local', windows },
    { harness: 'openrouter', label: 'OpenRouter', asOf: now, openrouter: { balance: 22, totalCredits: 50, totalUsage: 28 } }
  ];
}

function tokenFixture(now, pricingMode = 'known') {
  const hourlyCount = 840;
  const endMs = (Math.floor(now / hour) + 1) * hour;
  const hourlyStart = endMs - hourlyCount * hour;
  const harnesses = {};
  roster.forEach((harness, i) => {
    const rows = [];
    if (harness !== 'pi-rpc') {
      for (let offset = 0; offset < hourlyCount - 3; offset++) {
        if ((offset + i * 3) % (7 + i * 2) > 2 || (offset * offset + i) % 5 === 0) continue;
        const density = (offset % 29 + 3) * (4 - i);
        rows.push([offset, 10000 * density, 2000 * density, 120000 * density, 5000 * density, density]);
      }
      rows.push([839, 100 + i * 1500, 600 - i * 150, (5 - i) * 100000, 20, i + 1]);
    }
    const model = ['claude-sonnet-4-5', 'gpt-5-codex', 'gemini-2.5-pro', 'openai/gpt-5', 'claude-opus-4-1'][i];
    function window(startMs, endMs) {
      const totals = blank();
      for (const [offset, ...values] of rows) {
        const time = hourlyStart + offset * hour;
        if (time >= startMs && time < endMs) fields.forEach((key, index) => { totals[key] += values[index]; });
      }
      const models = [];
      if (total(totals)) {
        const primary = { model }, secondary = { model: model + '-mini' };
        fields.forEach(key => {
          primary[key] = Math.floor(totals[key] * (key === 'input' ? 0.3 : 0.7));
          secondary[key] = totals[key] - primary[key];
        });
        models.push(primary, secondary);
      }
      if (pricingMode !== 'legacy') {
        for (const [index, row] of models.entries()) {
          const unmatched = pricingMode === 'unmatched' || ((pricingMode === 'partial' || pricingMode === 'fallback') && index === 1);
          if (unmatched) row.model = 'unknown-shared-model';
          const missing = (pricingMode === 'partial' || pricingMode === 'fallback') && index === 0 ? row.output : 0;
          row.pricedTokens = unmatched ? 0 : total(row) - missing;
          row.unpricedTokens = unmatched ? total(row) : missing;
          row.unmatchedModelRows = unmatched ? 1 : 0;
          row.pricedUSD = pricingMode === 'free' ? 0 : pricingMode === 'tiny' ? 0.000001 : row.pricedTokens * 0.000003;
          if (!row.pricedTokens) row.pricedUSD = 0;
        }
        for (const key of pricingFields) totals[key] = models.reduce((sum, row) => sum + row[key], 0);
      }
      return { startMs, endMs, totals, models };
    }
    const rolling = Object.fromEntries(Object.entries({ '3h': 3, '24h': 24, '7d': 168, '35d': 840 })
      .map(([key, width]) => [key, window(endMs - width * hour, endMs)]));
    const weeklyWindows = Array.from({ length: 5 }, (_, week) => {
      const start = endMs - (5 - week) * 168 * hour;
      return { ...window(start, start + 168 * hour), current: week === 4 };
    });
    harnesses[harness] = {
      harness, rolling, hourly: rows, resetAnchor: i < 3 ? 'seven_day' : 'utc_week',
      weeklyWindows, totals35d: rolling['35d'].totals, totals7d: rolling['7d'].totals
    };
  });
  return { bucketMs: hour, hourlyStart, hourlyCount, harnesses,
    ...(pricingMode === 'legacy' ? {} : { pricing: { source: pricingMode === 'fallback' ? 'builtin' : 'models.dev',
      asOf: pricingMode === 'fallback' ? '2026-12-01' : '2026-12-01T01:00:00Z', url: 'https://models.dev/api.json' } }) };
}

// Deliberately unrelated to the account labels and model names.
const slotIDs = {
  claude: '55b30c', idle: 'd43201', unified: 'cf3298', agy: 'e21552',
  router: 'a10191', pi: 'b707f6', historical: 'f9cfe3'
};

function telemetrySlots(now) {
  return [
    { id: slotIDs.claude, harness: 'claude', label: 'default', resets: { five_hour: now + hour },
      resetWindows: [{ window: 'five_hour', resetsAt: now + hour }] },
    { id: slotIDs.idle, harness: 'claude', label: 'idle' },
    { id: slotIDs.unified, harness: 'codex', label: 'work', unified: true,
      resets: { five_hour: now + hour + 73215 },
      resetWindows: [{ window: 'five_hour', resetsAt: now + hour + 73215 },
        { window: 'seven_day', resetsAt: now + 3 * 24 * hour + 73215 }] },
    { id: slotIDs.agy, harness: 'agy', label: 'default',
      resets: { gemini: now + 2 * hour + 17000, claude_gpt: now + 3 * hour + 41000 },
      resetWindows: [{ window: 'five_hour', group: 'gemini', resetsAt: now + 2 * hour + 17000 },
        { window: 'five_hour', group: 'claude_gpt', resetsAt: now + 3 * hour + 41000 },
        { window: 'seven_day', group: 'gemini', resetsAt: now + 3 * 24 * hour + 17000 },
        { window: 'seven_day', group: 'claude_gpt', resetsAt: now + 4 * 24 * hour + 41000 }] },
    { id: slotIDs.router, harness: 'werk', label: 'OpenRouter',
      resetWindows: [{ window: 'seven_day', resetsAt: now + 2 * 24 * hour }] },
    { id: slotIDs.pi, harness: 'pi-rpc', label: 'default' },
    { id: slotIDs.historical, harness: 'werk', label: '#f9cfe3f8', historical: true }
  ];
}

// Use models absent from rolling history so a fallback to a preset is visible.
function telemetryResult(startMs, endMs, models = { codex: 'gpt-5.2', werk: 'openai/gpt-5.2' }) {
  const harnesses = {};
  for (const [index, [id, model]] of Object.entries(models).entries()) {
    const n = index + 1;
    const totals = { input: 300 * n, output: 400 * n, cacheRead: 200 * n, cacheWrite: 100 * n,
      turns: n, pricedTokens: 1000 * n, unpricedTokens: 0, pricedUSD: n * 0.25, unmatchedModelRows: 0 };
    harnesses[id] = { startMs, endMs, totals, models: [{ model, ...totals }] };
  }
  return { startMs, endMs, pricing: { source: 'builtin', asOf: '2026-01-01' }, harnesses };
}

// Default unfiltered response for the original matrix and timezone fixtures.
// Their six-field history tuples stay intact even when the view requests USD.
function pricedHistory({ hourlyStart, bucketMs, hourlyCount, pricing, harnesses }) {
  const result = { hourlyStart, bucketMs, hourlyCount, pricing, harnesses: {} };
  for (const [id, usage] of Object.entries(harnesses)) {
    const hourly = usage.hourly.map(([offset, input, output, cacheRead, cacheWrite, turns]) => {
      const pricedTokens = input + output + cacheRead + cacheWrite;
      return { offset, input, output, cacheRead, cacheWrite, turns, pricedTokens,
        pricedUSD: pricedTokens * 0.000003, unpricedTokens: 0, unmatchedModelRows: 0 };
    });
    result.harnesses[id] = { hourly, rolling: { '3h': usage.rolling['3h'], '7d': usage.rolling['7d'] } };
  }
  return result;
}

// Test clocks place offset 839 at local noon. The shared model occurs in two
// harnesses, while a model seen only before the last week is still selectable.
const sharedModel = 'Lab/Alpha+5 & Pro';
function heatmapFixture(now) {
  const { hourlyStart, bucketMs, hourlyCount, pricing } = tokenFixture(now);
  const endMs = hourlyStart + hourlyCount * hour;
  const rows = [
    ['claude', sharedModel, 839, 100, 1.25],
    ['claude', sharedModel, 815, 200, 2.5],
    ['claude', 'Alpha-5-mini', 838, 40, 0.4],
    ['codex', sharedModel, 839, 100, 1.25],
    ['codex', '(unknown)', 839, 50, null],
    ['codex', '(unknown)', 837, 50, null],
    ['agy', 'gemini', 839, 80, null],
    ['agy', 'gemini', 815, 160, null],
    ['werk', 'openai/Alpha-5', 838, 60, 0.6],
    ['werk', 'openai/Alpha-5', 815, 70, 0.7],
    ['pi-rpc', 'local', 839, 20, 0.2],
    ['pi-rpc', 'archive', 400, 10, 0.01]
  ];
  // Give the older calendar columns some variation without changing 7D.
  for (let i = 2; i < 672; i += 7) rows.push(['claude', 'Alpha-5-mini', i, 10 * (i % 23 + 1), (i % 23 + 1) / 10]);

  function sum(group) {
    const totals = { ...blank(), pricedTokens: 0, unpricedTokens: 0, pricedUSD: 0 };
    const unmatched = new Set();
    for (const [, model, , tokens, price] of group) {
      totals.input += tokens * 0.4;
      totals.output += tokens * 0.2;
      totals.cacheRead += tokens * 0.3;
      totals.cacheWrite += tokens * 0.1;
      totals.turns++;
      if (price === null) {
        totals.unpricedTokens += tokens;
        unmatched.add(model);
      } else {
        totals.pricedTokens += tokens;
        totals.pricedUSD += price;
      }
    }
    return { ...totals, unmatchedModelRows: unmatched.size };
  }
  function project(model = '', history = false) {
    const harnesses = {};
    for (const id of roster) {
      const selected = rows.filter(([h, name]) => h === id && (!model || model === name));
      if (!selected.length) continue;
      const offsets = [...new Set(selected.map(row => row[2]))].sort((a, b) => a - b);
      const hourly = offsets.map(offset => {
        const totals = sum(selected.filter(row => row[2] === offset));
        return history ? [offset, ...fields.map(key => totals[key])] : { offset, ...totals };
      });
      const rolling = {};
      for (const [key, width] of Object.entries(history ? { '3h': 3, '24h': 24, '7d': 168, '35d': 840 } : { '3h': 3, '7d': 168 })) {
        const group = selected.filter(row => row[2] >= hourlyCount - width);
        const models = [...new Set(group.map(row => row[1]))].map(model =>
          ({ model, ...sum(group.filter(row => row[1] === model)) }));
        rolling[key] = { startMs: endMs - width * hour, endMs, totals: sum(group), models };
      }
      harnesses[id] = { hourly, rolling };
    }
    return { hourlyStart, bucketMs, hourlyCount, pricing, harnesses };
  }
  return { history: project('', true), project };
}

// Both surfaces see the same 10,000 tokens. The catalog covers the input
// dimension only, leaving the 4,000 cache writes unmatched.
function costFixture(now) {
  const endMs = (Math.floor(now / hour) + 1) * hour;
  const pricing = { source: 'models.dev', asOf: '2026-12-01', url: 'https://models.dev/api.json' };
  const free = { ...blank(), pricedTokens: 0, unpricedTokens: 0, pricedUSD: 0, unmatchedModelRows: 0,
    costSources: { provider_actual: { usd: 0, tokens: 0, events: 1 } } };
  const reported = { ...free, input: 1000, output: 2000, turns: 2, pricedTokens: 3000, pricedUSD: 0.025011261234,
    costSources: {
      provider_actual: { usd: 0.000011261234, tokens: 1000, events: 2 },
      pi_estimate: { usd: 0.025, tokens: 2000, events: 1 }
    } };
  const catalog = { ...blank(), input: 3000, cacheWrite: 4000, turns: 1,
    pricedTokens: 3000, unpricedTokens: 4000, pricedUSD: 0.5, unmatchedModelRows: 0,
    costSources: { pricing_catalog_estimate: { usd: 0.5, tokens: 3000 } } };
  const harnesses = {};
  for (const [harness, model, totals, offset] of [
    ['pi-rpc', 'openrouter/example/model', reported, 828],
    ['claude', 'claude-sonnet-4-5', catalog, 810]
  ]) {
    const rolling = {};
    for (const [range, hours] of Object.entries({ '3h': 3, '5h': 5, '24h': 24, '7d': 168, '35d': 840 })) {
      const current = offset >= 840 - hours ? totals : harness === 'pi-rpc' ? free : null;
      if (current) rolling[range] = { startMs: endMs - hours * hour, endMs, totals: current,
        models: [{ ...current, model }], activeSessions: 1 };
    }
    harnesses[harness] = { harness, rolling, hourly: [[offset, ...fields.map(key => totals[key])]],
      totalsAll: totals, modelsAll: rolling['7d'].models, totals7d: totals, totals35d: totals };
  }
  const matrix = { bucketMs: hour, hourlyStart: endMs - 840 * hour, hourlyCount: 840, pricing, harnesses };
  const session = { schemaVersion: 1, scope: 'session_tree', rootReplyId: 'livesession', descendantCount: 1,
    treeMatrix: { ...matrix, schemaVersion: 1, scope: 'session_tree', activeSessionsAll: 2,
      activeSessionsRolling: { '5h': 1, '24h': 1, '7d': 2 },
      hourly: Object.values(harnesses).flatMap(h => h.hourly) } };
  return { tokenMatrix: { ...matrix, slots: telemetrySlots(now) }, session };
}

// Read the painted labels and numbers before any hover. The two browser
// drivers use this same check at wide and narrow widths.
async function assertVisibleCosts(root) {
  const assert = require('node:assert/strict');
  const rows = root.locator('.d-price-breakdown .d-price-row[data-source]');
  const actual = await rows.evaluateAll(elements => elements.map(row => {
    const read = selector => {
      const node = row.querySelector(selector);
      if (!node.checkVisibility({ opacityProperty: true, visibilityProperty: true })) return null;
      return node.innerText;
    };
    return [row.dataset.source, read('.d-price-label'), read('.d-price-amount'), read('.d-price-rate')];
  }));
  assert.deepEqual(actual, [
    ['provider_actual', '제공자 실비용', '<$0.001', '10.0%'],
    ['pi_estimate', 'Pi 추정치', '$0.025', '20.0%'],
    ['pricing_catalog_estimate', '가격표 추정치', '$0.50', '30.0%'],
    ['unmatched', '미산정 · 토큰', '4,000', '40.0%']
  ]);
  const price = root.locator('.up-tv-d-ribbon .d-price-value');
  assert.ok(await price.isVisible());
  assert.equal(await price.innerText(), '$0.525 · 일부 산정');
  assert.equal(await rows.nth(0).locator('.d-price-amount').getAttribute('title'), '$0.000011261234');
  assert.equal(await rows.nth(3).locator('.d-price-amount').getAttribute('title'), '');
}

module.exports = { costFixture, assertVisibleCosts, hour, roster, total, quotaFixture, tokenFixture, slotIDs, telemetrySlots, telemetryResult,
  pricedHistory, heatmapFixture, sharedModel };
