import test from 'node:test';
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import testwaitDefault, {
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
} from './testwait.mjs';

const require = createRequire(import.meta.url);
const testwaitCjs = require('./testwait.cjs');

test('ESM wrapper exports match CJS module exports with exact reference parity', () => {
  assert.deepEqual(Object.keys(testwaitDefault).sort(), Object.keys(testwaitCjs).sort());
  assert.equal(LOCAL_WAIT_BUDGET_MS, testwaitCjs.LOCAL_WAIT_BUDGET_MS);
  assert.equal(CI_WAIT_BUDGET_MS, testwaitCjs.CI_WAIT_BUDGET_MS);
  assert.equal(LOCAL_SUITE_BUDGET_MS, testwaitCjs.LOCAL_SUITE_BUDGET_MS);
  assert.equal(CI_SUITE_BUDGET_MS, testwaitCjs.CI_SUITE_BUDGET_MS);
  assert.equal(SHORT_TIMEOUT_MAX_MS, testwaitCjs.SHORT_TIMEOUT_MAX_MS);
  assert.equal(waitBudgetMs, testwaitCjs.waitBudgetMs);
  assert.equal(suiteBudgetMs, testwaitCjs.suiteBudgetMs);
  assert.equal(waitMode, testwaitCjs.waitMode);
  assert.equal(applyDefaultTimeouts, testwaitCjs.applyDefaultTimeouts);
  assert.equal(shortTimeoutMs, testwaitCjs.shortTimeoutMs);
  assert.equal(waitUntil, testwaitCjs.waitUntil);
});

test('ESM named imports enforce local, CI, override, shortTimeoutMs, and waitUntil contracts', async () => {
  assert.equal(waitBudgetMs({}), 60_000);
  assert.equal(waitBudgetMs({ CI: 'true' }), 180_000);
  assert.equal(suiteBudgetMs({}), 240_000);
  assert.equal(suiteBudgetMs({ CI: 'true' }), 480_000);
  assert.equal(waitBudgetMs({ WS_TEST_WAIT_TIMEOUT: '2m' }), 120_000);
  assert.equal(waitMode({ WS_TEST_WAIT_TIMEOUT: '2m' }), 'override');
  assert.throws(() => waitBudgetMs({ WS_TEST_WAIT_TIMEOUT: 'bad' }), /WS_TEST_WAIT_TIMEOUT/);
  assert.equal(shortTimeoutMs(500), 500);
  assert.throws(() => shortTimeoutMs(2500), RangeError);

  const applied = [];
  applyDefaultTimeouts({
    setDefaultTimeout: ms => applied.push(['default', ms]),
    setDefaultNavigationTimeout: ms => applied.push(['nav', ms]),
  }, { WS_TEST_WAIT_TIMEOUT: '45s' });
  assert.deepEqual(applied, [['default', 45_000], ['nav', 45_000]]);

  let clock = 0;
  const breadcrumbs = [];
  let ready = false;
  await waitUntil('esm poll', () => {
    if (clock >= 30_000) {
      ready = true;
      return true;
    }
    return { ok: false, detail: `t=${clock}` };
  }, {
    env: {},
    intervalMs: 15_000,
    now: () => clock,
    sleep: async ms => { clock += ms; },
    log: msg => breadcrumbs.push(msg),
  });
  assert.equal(ready, true);
  assert.equal(breadcrumbs.length, 0);
});
