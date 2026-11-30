const hour = 3600000;
const roster = ['claude', 'codex', 'agy', 'werk', 'pi-rpc'];
const fields = ['input', 'output', 'cacheRead', 'cacheWrite', 'turns'];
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

function tokenFixture(now) {
  const hourlyCount = 840;
  const endMs = (Math.floor(now / hour) + 1) * hour;
  const hourlyStart = endMs - hourlyCount * hour;
  const harnesses = {};
  roster.forEach((harness, i) => {
    const rows = [];
    if (harness !== 'pi-rpc') {
      for (let offset = 0; offset < hourlyCount - 3; offset++) {
        if ((offset + i * 3) % (7 + i * 2) > 2 || (offset * offset + i) % 5 === 0) continue;
        const density = ((offset * 37) % 37 + (offset % 29) + 3) * (4 - i);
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
  return { bucketMs: hour, hourlyStart, hourlyCount, harnesses };
}

module.exports = { hour, roster, total, quotaFixture, tokenFixture };
