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
    { id: slotIDs.claude, harness: 'claude', label: 'default', resets: { five_hour: now + hour } },
    { id: slotIDs.idle, harness: 'claude', label: 'idle' },
    { id: slotIDs.unified, harness: 'codex', label: 'work', unified: true,
      resets: { five_hour: now + hour + 73215 } },
    { id: slotIDs.agy, harness: 'agy', label: 'default',
      resets: { gemini: now + 2 * hour + 17000, claude_gpt: now + 3 * hour + 41000 } },
    { id: slotIDs.router, harness: 'werk', label: 'OpenRouter' },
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

module.exports = { hour, roster, total, quotaFixture, tokenFixture, slotIDs, telemetrySlots, telemetryResult };
