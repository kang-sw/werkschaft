'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const testwait = require('./testwait.cjs');

const {
  LOCAL_WAIT_BUDGET_MS,
  CI_WAIT_BUDGET_MS,
  LOCAL_SUITE_BUDGET_MS,
  CI_SUITE_BUDGET_MS,
  SHORT_TIMEOUT_MAX_MS,
  waitBudgetMs,
  suiteBudgetMs,
  waitMode,
  applyDefaultTimeouts,
  shortTimeoutMs,
  waitUntil,
} = testwait;

test('waitBudgetMs, suiteBudgetMs, and waitMode mirror Go CI truthiness', () => {
  for (const env of [{}, { CI: '' }, { CI: '0' }, { CI: 'false' }, { CI: 'FALSE' }, { CI: 'False' }]) {
    assert.equal(waitMode(env), 'local', JSON.stringify(env));
    assert.equal(waitBudgetMs(env), LOCAL_WAIT_BUDGET_MS, JSON.stringify(env));
    assert.equal(suiteBudgetMs(env), LOCAL_SUITE_BUDGET_MS, JSON.stringify(env));
  }
  for (const env of [{ CI: '1' }, { CI: 'true' }, { CI: 'TRUE' }, { CI: 'yes' }, { CI: 'github' }, { CI: ' ' }]) {
    assert.equal(waitMode(env), 'ci', JSON.stringify(env));
    assert.equal(waitBudgetMs(env), CI_WAIT_BUDGET_MS, JSON.stringify(env));
    assert.equal(suiteBudgetMs(env), CI_SUITE_BUDGET_MS, JSON.stringify(env));
  }
});

test('WS_TEST_WAIT_TIMEOUT parses Go durations and positive integer ms, overriding local and CI budgets', () => {
  const cases = [
    ['500', 500],
    ['500ms', 500],
    ['1.5s', 1500],
    ['0.14s', 140],
    ['90s', 90_000],
    ['2m', 120_000],
    ['1m30s', 90_000],
    ['1h2m3s', 3_723_000],
    ['+45s', 45_000],
    ['500us', 1],
    ['500\u00b5s', 1],
    ['500\u03bcs', 1],
    ['2500000ns', 3],
  ];
  for (const [raw, want] of cases) {
    const env = { CI: 'true', WS_TEST_WAIT_TIMEOUT: raw };
    assert.equal(waitMode(env), 'override', raw);
    assert.equal(waitBudgetMs(env), want, raw);
    assert.equal(suiteBudgetMs(env), want, raw);
  }
});

test('WS_TEST_WAIT_TIMEOUT fails fast on invalid or non-positive values', () => {
  for (const bad of ['0', '-1', '-5s', '0s', '0ms', '0m0s', 'abc', '10d', '5 sec', ' 10s', '10s ', '.', '+']) {
    const env = { WS_TEST_WAIT_TIMEOUT: bad };
    assert.throws(() => waitBudgetMs(env), /WS_TEST_WAIT_TIMEOUT/, `waitBudgetMs(${bad})`);
    assert.throws(() => suiteBudgetMs(env), /WS_TEST_WAIT_TIMEOUT/, `suiteBudgetMs(${bad})`);
    assert.throws(() => waitMode(env), /WS_TEST_WAIT_TIMEOUT/, `waitMode(${bad})`);
  }
});

test('budget helpers reject non-object env arguments so numeric overrides cannot sneak in', () => {
  for (const bad of [5000, 'ci', null, [], true]) {
    assert.throws(() => waitBudgetMs(bad), TypeError);
    assert.throws(() => suiteBudgetMs(bad), TypeError);
    assert.throws(() => waitMode(bad), TypeError);
  }
});

test('applyDefaultTimeouts applies waitBudgetMs to available timeout setters', () => {
  const calls = [];
  const both = {
    setDefaultTimeout(ms) { calls.push(['default', ms]); },
    setDefaultNavigationTimeout(ms) { calls.push(['nav', ms]); },
  };
  assert.equal(applyDefaultTimeouts(both, {}), LOCAL_WAIT_BUDGET_MS);
  assert.equal(applyDefaultTimeouts(both, { CI: '1' }), CI_WAIT_BUDGET_MS);
  assert.equal(applyDefaultTimeouts(both, { WS_TEST_WAIT_TIMEOUT: '75s' }), 75_000);
  assert.deepEqual(calls, [
    ['default', LOCAL_WAIT_BUDGET_MS],
    ['nav', LOCAL_WAIT_BUDGET_MS],
    ['default', CI_WAIT_BUDGET_MS],
    ['nav', CI_WAIT_BUDGET_MS],
    ['default', 75_000],
    ['nav', 75_000],
  ]);

  const onlyDefault = [];
  applyDefaultTimeouts({ setDefaultTimeout(ms) { onlyDefault.push(ms); } }, {});
  assert.deepEqual(onlyDefault, [LOCAL_WAIT_BUDGET_MS]);

  assert.throws(() => applyDefaultTimeouts(null), TypeError);
});

test('shortTimeoutMs enforces (0, 2000] ms cap', () => {
  assert.equal(shortTimeoutMs(1), 1);
  assert.equal(shortTimeoutMs(250), 250);
  assert.equal(shortTimeoutMs(SHORT_TIMEOUT_MAX_MS), 2000);
  for (const bad of [0, -1, -100, 2001, 5000, Number.NaN, Number.POSITIVE_INFINITY, '100']) {
    assert.throws(() => shortTimeoutMs(bad), RangeError, String(bad));
  }
});

test('waitUntil evaluates immediately, supports async/detail predicates, logs 30s stall breadcrumbs, and fails with diagnostics', async () => {
  let immediateCalls = 0;
  await waitUntil('immediate ready', () => {
    immediateCalls++;
    return true;
  }, { env: {} });
  assert.equal(immediateCalls, 1);

  let fakeNow = 1000;
  const logs = [];
  let attempts = 0;
  await waitUntil(
    'eventual async readiness',
    async () => {
      attempts++;
      if (attempts < 5) {
        return { ok: false, detail: `attempt=${attempts}` };
      }
      return { ok: true };
    },
    {
      env: {},
      intervalMs: 15_000,
      now: () => fakeNow,
      sleep: async ms => { fakeNow += ms; },
      log: msg => logs.push(msg),
    }
  );
  assert.equal(attempts, 5);
  assert.equal(logs.length, 1);
  assert.match(logs[0], /still waiting for eventual async readiness: elapsed 30000ms of effective budget 60000ms \(local\); latest state: attempt=3/);

  // Timeout failure includes condition, budget, mode, and latest detail.
  fakeNow = 0;
  const timeoutLogs = [];
  await assert.rejects(
    () => waitUntil(
      'never satisfied',
      () => ({ ok: false, detail: 'queue=3' }),
      {
        env: { CI: '1' },
        intervalMs: 60_000,
        now: () => fakeNow,
        sleep: async ms => { fakeNow += ms; },
        log: msg => timeoutLogs.push(msg),
      }
    ),
    /waiting for never satisfied: effective budget 180000ms \(ci\); last observed: queue=3/
  );
  assert.equal(timeoutLogs.length, 2);

  // Rejects per-call timeout overrides and invalid arguments.
  await assert.rejects(() => waitUntil('x', () => true, { timeoutMs: 500 }), TypeError);
  await assert.rejects(() => waitUntil('x', () => true, { timeout: 500 }), TypeError);
  await assert.rejects(() => waitUntil('', () => true), TypeError);
  await assert.rejects(() => waitUntil('x', null), TypeError);
});
