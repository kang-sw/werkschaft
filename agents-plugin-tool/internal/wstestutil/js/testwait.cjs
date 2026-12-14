'use strict';

// Shared Local/CI test wait budget helper for JS, TS, and Playwright suites.
// Mirrors agents-plugin-tool/internal/wstestutil/wait.go:
//   - Local default: 60s (1m) wait / 240s (4m) whole-suite acceptance
//   - CI default (CI non-empty except "0"/"false" case-insensitively): 180s (3m) / 480s (8m)
//   - WS_TEST_WAIT_TIMEOUT override: Go duration ("2m", "90s", "500ms") or positive integer ms;
//     invalid or <= 0 fails fast immediately.

const LOCAL_WAIT_BUDGET_MS = 60_000;
const CI_WAIT_BUDGET_MS = 180_000;
const LOCAL_SUITE_BUDGET_MS = 240_000;
const CI_SUITE_BUDGET_MS = 480_000;
const SHORT_TIMEOUT_MAX_MS = 2_000;
const DEFAULT_POLL_INTERVAL_MS = 10;
const DEFAULT_BREADCRUMB_INTERVAL_MS = 30_000;
const WAIT_TIMEOUT_ENV = 'WS_TEST_WAIT_TIMEOUT';

const DURATION_UNITS_NS = new Map([
  ['ns', 1n],
  ['us', 1_000n],
  ['\u00b5s', 1_000n], // U+00B5 micro sign
  ['\u03bcs', 1_000n], // U+03BC Greek small letter mu
  ['ms', 1_000_000n],
  ['s', 1_000_000_000n],
  ['m', 60_000_000_000n],
  ['h', 3_600_000_000_000n],
]);

function normalizeEnv(env, caller) {
  if (env === undefined) {
    return process.env;
  }
  if (env === null || typeof env !== 'object' || Array.isArray(env)) {
    throw new TypeError(`${caller}(env?): env must be an environment object or omitted`);
  }
  return env;
}

function isCIEnv(env) {
  const raw = env && env.CI != null ? String(env.CI) : '';
  const lower = raw.toLowerCase();
  return lower !== '' && lower !== 'false' && lower !== '0';
}

function parseDurationMs(raw) {
  if (typeof raw !== 'string' || raw.length === 0) {
    throw new Error(`${WAIT_TIMEOUT_ENV}=${JSON.stringify(raw)} is not a valid duration`);
  }
  if (/^\d+$/.test(raw)) {
    const ms = BigInt(raw);
    if (ms <= 0n) {
      throw new Error(`${WAIT_TIMEOUT_ENV}=${JSON.stringify(raw)} must be positive`);
    }
    if (ms > BigInt(Number.MAX_SAFE_INTEGER)) {
      throw new Error(`${WAIT_TIMEOUT_ENV}=${JSON.stringify(raw)} exceeds maximum safe integer milliseconds`);
    }
    return Number(ms);
  }

  let s = raw;
  if (s.startsWith('-')) {
    throw new Error(`${WAIT_TIMEOUT_ENV}=${JSON.stringify(raw)} must be positive`);
  }
  if (s.startsWith('+')) {
    s = s.slice(1);
  }
  if (s.length === 0) {
    throw new Error(`${WAIT_TIMEOUT_ENV}=${JSON.stringify(raw)} is not a valid duration`);
  }

  const tokenRe = /^(?:(\d+)(?:\.(\d*))?|\.(\d+))(ns|us|\u00b5s|\u03bcs|ms|s|m|h)/;
  let totalNs = 0n;
  let consumed = 0;
  while (consumed < s.length) {
    const match = tokenRe.exec(s.slice(consumed));
    if (!match) {
      throw new Error(`${WAIT_TIMEOUT_ENV}=${JSON.stringify(raw)} is not a valid duration`);
    }
    const intPart = match[1] || '0';
    const fracPart = match[2] ?? match[3] ?? '';
    const unitNs = DURATION_UNITS_NS.get(match[4]);
    let partNs = BigInt(intPart) * unitNs;
    if (fracPart.length > 0) {
      const denom = 10n ** BigInt(fracPart.length);
      partNs += (BigInt(fracPart) * unitNs) / denom;
    }
    totalNs += partNs;
    consumed += match[0].length;
  }

  if (totalNs <= 0n) {
    throw new Error(`${WAIT_TIMEOUT_ENV}=${JSON.stringify(raw)} must be positive`);
  }
  const totalMs = (totalNs + 999_999n) / 1_000_000n;
  if (totalMs > BigInt(Number.MAX_SAFE_INTEGER)) {
    throw new Error(`${WAIT_TIMEOUT_ENV}=${JSON.stringify(raw)} exceeds maximum safe integer milliseconds`);
  }
  return Number(totalMs);
}

function readOverrideMs(env) {
  const raw = env[WAIT_TIMEOUT_ENV];
  if (raw === undefined || raw === '') {
    return null;
  }
  return parseDurationMs(String(raw));
}

function waitMode(env) {
  const resolved = normalizeEnv(env, 'waitMode');
  if (readOverrideMs(resolved) !== null) {
    return 'override';
  }
  return isCIEnv(resolved) ? 'ci' : 'local';
}

function waitBudgetMs(env) {
  const resolved = normalizeEnv(env, 'waitBudgetMs');
  const override = readOverrideMs(resolved);
  if (override !== null) {
    return override;
  }
  return isCIEnv(resolved) ? CI_WAIT_BUDGET_MS : LOCAL_WAIT_BUDGET_MS;
}

function suiteBudgetMs(env) {
  const resolved = normalizeEnv(env, 'suiteBudgetMs');
  const override = readOverrideMs(resolved);
  if (override !== null) {
    return override;
  }
  return isCIEnv(resolved) ? CI_SUITE_BUDGET_MS : LOCAL_SUITE_BUDGET_MS;
}

function applyDefaultTimeouts(target, env) {
  if (target === null || (typeof target !== 'object' && typeof target !== 'function')) {
    throw new TypeError('applyDefaultTimeouts(target, env?): target must be an object');
  }
  const budget = waitBudgetMs(env);
  if (typeof target.setDefaultTimeout === 'function') {
    target.setDefaultTimeout(budget);
  }
  if (typeof target.setDefaultNavigationTimeout === 'function') {
    target.setDefaultNavigationTimeout(budget);
  }
  return budget;
}

function shortTimeoutMs(ms) {
  if (typeof ms !== 'number' || !Number.isFinite(ms) || ms <= 0 || ms > SHORT_TIMEOUT_MAX_MS) {
    throw new RangeError(
      `shortTimeoutMs(${ms}): duration must be in (0, ${SHORT_TIMEOUT_MAX_MS}] ms; ` +
      'it only asserts intentional timeout-error paths, positive waits use waitBudgetMs()/waitUntil()'
    );
  }
  return ms;
}

async function waitUntil(condition, predicate, opts) {
  if (typeof condition !== 'string' || condition.trim().length === 0) {
    throw new TypeError('waitUntil(condition, predicate, opts?): condition must be a non-empty string');
  }
  if (typeof predicate !== 'function') {
    throw new TypeError('waitUntil(condition, predicate, opts?): predicate must be a function');
  }
  if (opts !== undefined && (opts === null || typeof opts !== 'object' || Array.isArray(opts))) {
    throw new TypeError('waitUntil(condition, predicate, opts?): opts must be an object');
  }
  const options = opts || {};
  if ('timeout' in options || 'timeoutMs' in options) {
    throw new TypeError(
      'waitUntil(condition, predicate, opts?): per-call timeout overrides are forbidden; ' +
      'use waitBudgetMs()/WS_TEST_WAIT_TIMEOUT or inject now/sleep'
    );
  }

  const env = normalizeEnv(options.env, 'waitUntil');
  const budget = waitBudgetMs(env);
  const mode = waitMode(env);

  const intervalMs = options.intervalMs === undefined ? DEFAULT_POLL_INTERVAL_MS : options.intervalMs;
  if (typeof intervalMs !== 'number' || !Number.isFinite(intervalMs) || intervalMs <= 0) {
    throw new RangeError(`waitUntil: intervalMs must be a positive finite number, got ${intervalMs}`);
  }
  const breadcrumbMs = options.breadcrumbMs === undefined ? DEFAULT_BREADCRUMB_INTERVAL_MS : options.breadcrumbMs;
  if (typeof breadcrumbMs !== 'number' || !Number.isFinite(breadcrumbMs) || breadcrumbMs <= 0) {
    throw new RangeError(`waitUntil: breadcrumbMs must be a positive finite number, got ${breadcrumbMs}`);
  }
  const log = options.log === undefined ? (msg => console.error(msg)) : options.log;
  const now = options.now === undefined ? (() => Date.now()) : options.now;
  const sleep = options.sleep === undefined ? (ms => new Promise(resolve => setTimeout(resolve, ms))) : options.sleep;

  const start = now();
  const deadline = start + budget;
  let nextBreadcrumb = start + breadcrumbMs;

  while (true) {
    const result = await predicate();
    let lastDetail = '';
    if (result !== null && typeof result === 'object' && typeof result.ok === 'boolean') {
      if (result.ok) {
        return;
      }
      if (typeof result.detail === 'string') {
        lastDetail = result.detail;
      }
    } else if (result) {
      return;
    }

    const current = now();
    const remaining = deadline - current;
    if (remaining <= 0) {
      throw new Error(
        `waiting for ${condition}: effective budget ${budget}ms (${mode}); last observed: ${lastDetail || 'condition not satisfied'}`
      );
    }

    if (current >= nextBreadcrumb) {
      const elapsed = current - start;
      const suffix = lastDetail ? `; latest state: ${lastDetail}` : '';
      log(`still waiting for ${condition}: elapsed ${elapsed}ms of effective budget ${budget}ms (${mode})${suffix}`);
      while (nextBreadcrumb <= current) {
        nextBreadcrumb += breadcrumbMs;
      }
    }

    await sleep(Math.min(intervalMs, remaining));
  }
}

module.exports = {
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
};
