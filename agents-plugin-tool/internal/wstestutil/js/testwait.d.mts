export type TestWaitMode = 'local' | 'ci' | 'override';

export type TestWaitEnv = Readonly<Record<string, string | undefined>>;

export interface TimeoutTarget {
  setDefaultTimeout?(timeout: number): void;
  setDefaultNavigationTimeout?(timeout: number): void;
}

export type WaitUntilResult = boolean | { readonly ok: boolean; readonly detail?: string };

export interface WaitUntilOptions {
  readonly env?: TestWaitEnv;
  readonly intervalMs?: number;
  readonly breadcrumbMs?: number;
  readonly log?: (message: string) => void;
  readonly now?: () => number;
  readonly sleep?: (ms: number) => Promise<void>;
}

export declare const LOCAL_WAIT_BUDGET_MS: 60000;
export declare const CI_WAIT_BUDGET_MS: 180000;
export declare const LOCAL_SUITE_BUDGET_MS: 240000;
export declare const CI_SUITE_BUDGET_MS: 480000;
export declare const SHORT_TIMEOUT_MAX_MS: 2000;

export declare function waitMode(env?: TestWaitEnv): TestWaitMode;
export declare function waitBudgetMs(env?: TestWaitEnv): number;
export declare function suiteBudgetMs(env?: TestWaitEnv): number;
export declare function applyDefaultTimeouts(target: TimeoutTarget, env?: TestWaitEnv): number;
export declare function shortTimeoutMs(ms: number): number;
export declare function waitUntil(
  condition: string,
  predicate: () => WaitUntilResult | Promise<WaitUntilResult>,
  opts?: WaitUntilOptions,
): Promise<void>;

declare const testwait: {
  readonly LOCAL_WAIT_BUDGET_MS: typeof LOCAL_WAIT_BUDGET_MS;
  readonly CI_WAIT_BUDGET_MS: typeof CI_WAIT_BUDGET_MS;
  readonly LOCAL_SUITE_BUDGET_MS: typeof LOCAL_SUITE_BUDGET_MS;
  readonly CI_SUITE_BUDGET_MS: typeof CI_SUITE_BUDGET_MS;
  readonly SHORT_TIMEOUT_MAX_MS: typeof SHORT_TIMEOUT_MAX_MS;
  readonly waitMode: typeof waitMode;
  readonly waitBudgetMs: typeof waitBudgetMs;
  readonly suiteBudgetMs: typeof suiteBudgetMs;
  readonly applyDefaultTimeouts: typeof applyDefaultTimeouts;
  readonly shortTimeoutMs: typeof shortTimeoutMs;
  readonly waitUntil: typeof waitUntil;
};

export default testwait;
