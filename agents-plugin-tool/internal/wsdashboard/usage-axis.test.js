const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { execFileSync } = require('node:child_process');
const { readAssetSource } = require('./testdata/asset-source.cjs');
const window = {};
vm.runInNewContext(readAssetSource('wsdashboard', 'usage.js'), { window });
const axis = window.WsUsage.weeklyAxis;

test('weekly calendar grid follows local midnights across both DST transitions', () => {
  // A separate process makes the timezone explicit without mutating the runner.
  const script = `
    const assert = require('node:assert/strict');
    const vm = require('node:vm'), window = {};
    const { readAssetSource } = require(process.argv[1]);
    vm.runInNewContext(readAssetSource('wsdashboard', 'usage.js'), { window });
    for (const month of [2, 10]) {
      const reset = new Date(2026, month, month === 2 ? 12 : 5, 17, 30).getTime();
      const start = reset - 7 * 86400000;
      const result = window.WsUsage.weeklyAxis(start, reset, 'en', () => 20);
      assert.equal(result.grid.length, 7);
      const times = result.grid.map(x => Math.round(start + (x - 24) / 246 * (reset - start)));
      times.forEach(at => {
        const date = new Date(at);
        assert.equal(date.getHours(), 0); assert.equal(date.getMinutes(), 0);
        assert.ok(at > start && at < reset);
      });
      const gaps = times.slice(1).map((at, i) => (at - times[i]) / 3600000);
      assert.ok(gaps.includes(month === 2 ? 23 : 25));
      assert.ok(result.labels.every(label => {
        const at = Math.round(start + (label.x - 24) / 246 * (reset - start));
        return label.text === new Intl.DateTimeFormat('en', { weekday: 'short' }).format(at);
      }));
    }
  `;
  execFileSync(process.execPath, ['-e', script, __dirname + '/testdata/asset-source.cjs'], { env: { ...process.env, TZ: 'America/New_York' } });
});

test('midnight-aligned windows label each full day without duplicate edge labels', () => {
  const reset = new Date(2026, 10, 15).getTime(), start = reset - 7 * 86400000;
  const result = axis(start, reset, 'en', () => 20);
  assert.equal(result.grid.length, 6);
  assert.equal(result.labels.length, 7);
  assert.ok(result.grid.every(x => x > 24 && x < 270));
});

test('day centers stay natural while clipped and colliding labels are omitted', () => {
  const reset = new Date(2026, 10, 15, 17, 30).getTime(), start = reset - 7 * 86400000;
  for (const width of [18, 30, 60, 300]) {
    const result = axis(start, reset, 'ko', () => width);
    let right = -Infinity;
    for (const label of result.labels) {
      const left = label.x - width / 2;
      assert.ok(left >= 24 && label.x + width / 2 <= 270);
      assert.ok(left >= right + 3);
      right = label.x + width / 2;
      const at = Math.round(start + (label.x - 24) / 246 * (reset - start));
      assert.equal(new Date(at).getHours(), 12);
      assert.equal(label.text, new Intl.DateTimeFormat('ko', { weekday: 'short' }).format(at));
    }
    // The first center precedes the window; the final label's right half clips.
    if (width === 18) assert.equal(result.labels.length, 6);
    if (width === 300) assert.equal(result.labels.length, 0);
  }
  const css = readAssetSource('wsdashboard', 'usage.css');
  assert.match(css, /\.usage-day-grid \{ stroke: var\(--wb-line\); stroke-width: \.5; opacity: \.35; \}/);
});

test('7D progress axis maps each reset window from its local start-of-day offset', () => {
  const resetA = new Date(2026, 10, 15, 3, 0).getTime();
  const resetB = new Date(2026, 10, 15, 17, 30).getTime();
  for (const reset of [resetA, resetB]) {
    const start = reset - 7 * 86400000;
    const midnight = new Date(start); midnight.setHours(0, 0, 0, 0);
    const axis7 = window.WsUsage.sevenDayProgressAxis(start, reset);
    const expected = Math.max(0, Math.min(8, (start - midnight.getTime()) / 86400000));
    assert.ok(Math.abs(axis7.offsetDays - expected) < 1e-9);
    assert.equal(axis7.xDays(start), axis7.offsetDays);
    assert.equal(axis7.xDays(reset), axis7.pace.end);
    assert.deepEqual(Array.from(axis7.ticks), [1, 2, 3, 4, 5, 6, 7]);
    assert.deepEqual(Array.from(axis7.labels, label => label.text), ['1D', '2D', '3D', '4D', '5D', '6D', '7D', '8D']);
  }
  assert.notEqual(
    window.WsUsage.sevenDayProgressAxis(resetA - 7 * 86400000, resetA).offsetDays,
    window.WsUsage.sevenDayProgressAxis(resetB - 7 * 86400000, resetB).offsetDays
  );
});

test('7D progress maps exact local midnights before and after both DST transitions', () => {
  const script = `
    const assert = require('node:assert/strict');
    const vm = require('node:vm'), window = {};
    const { readAssetSource } = require(process.argv[1]);
    vm.runInNewContext(readAssetSource('wsdashboard', 'usage.js'), { window });
    for (const [month, day, endHour] of [[2, 7, 13], [9, 31, 11]]) {
      const start = new Date(2026, month, day, 12, 0).getTime();
      const reset = start + 7 * 86400000;
      const axis = window.WsUsage.sevenDayProgressAxis(start, reset);
      assert.ok(axis.offsetDays >= 0 && axis.offsetDays < 1);
      for (let i = 0; i <= 7; i++) {
        const midnight = new Date(start);
        midnight.setDate(midnight.getDate() + i);
        midnight.setHours(0, 0, 0, 0);
        assert.equal(axis.xDays(midnight.getTime()), i, 'local midnight ' + i);
      }
      assert.equal(axis.xDays(start), 0.5);
      assert.equal(axis.pace.end, 7 + endHour / 24);
    }
  `;
  execFileSync(process.execPath, ['-e', script, __dirname + '/testdata/asset-source.cjs'], { env: { ...process.env, TZ: 'America/New_York' } });
});
