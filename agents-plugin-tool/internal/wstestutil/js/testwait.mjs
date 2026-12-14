import testwait from './testwait.cjs';

export const {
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

export default testwait;
