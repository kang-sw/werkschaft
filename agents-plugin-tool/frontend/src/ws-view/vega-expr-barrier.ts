// Runtime barrier for <v:chart> Vega expressions. chart.ts rejects generator
// and regex calls statically, but static matching can be bypassed (escaped
// identifiers, interpreter-only builtins), so the lazy chart bundle also
// re-registers the risky expression functions with bounded or rejecting
// wrappers before any view parses. vega-interpreter resolves calls through
// the registered function context before its builtin table, so these entries
// take precedence over Vega's own sequence/pad/regexp/test/replace/split.
// Vega-Lite 5.23 emits only sequence() internally (interpolated size ranges,
// impute keyvals); both stay well under CHART_MAX_ROWS.
import { CHART_MAX_ROWS } from "./chart.ts";

/** Longest pad() result length (and pad character string) a chart may request. */
export const CHART_MAX_PAD_LENGTH = 256;

/** Vega's expressionFunction registrar: one argument reads, two register. */
export type ExpressionFunctionRegistrar = (name: string, fn?: unknown, visitor?: unknown) => unknown;

type AnyFn = (...args: unknown[]) => unknown;

const DAY = 864e5;
// Lower bounds (ms) per Vega time unit, so length estimates never undercount
// across DST shifts or short months.
const TIME_UNIT_MIN_MS: Record<string, number> = {
  year: 365 * DAY, quarter: 89 * DAY, month: 27 * DAY, week: 6 * DAY,
  date: DAY - 36e5, day: DAY - 36e5, dayofyear: DAY - 36e5,
  hours: 36e5, minutes: 6e4, seconds: 1e3, milliseconds: 1
};

const installed = new WeakSet<ExpressionFunctionRegistrar>();

function isRegExpValue(v: unknown): boolean {
  return Object.prototype.toString.call(v) === "[object RegExp]";
}

/**
 * Throws unless start..stop by step is a finite, non-zero step that reaches
 * stop within CHART_MAX_ROWS items. unitMs scales the step for time units.
 */
function checkRange(fn: string, start: number, stop: number, step: number, unitMs: number): void {
  if (!Number.isFinite(start) || !Number.isFinite(stop) || !Number.isFinite(step)) {
    throw new Error(fn + "() start, stop and step must be finite numbers");
  }
  if (step === 0) throw new Error(fn + "() step must not be 0");
  if (stop !== start && (stop > start) !== (step > 0)) throw new Error(fn + "() step never reaches stop");
  const n = Math.ceil(Math.abs(stop - start) / (Math.abs(step) * unitMs));
  if (!(n <= CHART_MAX_ROWS)) throw new Error(fn + "() generates more than " + CHART_MAX_ROWS + " items");
}

function boundedSequence(orig: AnyFn): AnyFn {
  return function (this: unknown, ...args: unknown[]) {
    // d3-array range(): (stop), (start, stop) or (start, stop, step).
    const start = args.length < 2 ? 0 : Number(args[0]);
    const stop = Number(args.length < 2 ? args[0] : args[1]);
    const step = args.length < 3 ? 1 : Number(args[2]);
    checkRange("sequence", start, stop, step, 1);
    return orig.apply(this, args);
  };
}

function boundedTimeSequence(fn: string, orig: AnyFn): AnyFn {
  return function (this: unknown, ...args: unknown[]) {
    const unit = String(args[0]);
    const unitMs = Object.hasOwn(TIME_UNIT_MIN_MS, unit) ? TIME_UNIT_MIN_MS[unit] : undefined;
    // Unknown units make Vega return undefined without allocating.
    if (unitMs !== undefined) {
      // d3-time interval.range() floors the step and defaults it to 1.
      const step = args[3] == null ? 1 : Math.floor(Number(args[3]));
      checkRange(fn, Number(args[1]), Number(args[2]), step, unitMs);
    }
    return orig.apply(this, args);
  };
}

function boundedPad(orig: AnyFn): AnyFn {
  return function (this: unknown, ...args: unknown[]) {
    const length = Number(args[1]);
    if (!Number.isFinite(length) || length > CHART_MAX_PAD_LENGTH) {
      throw new Error("pad() length must be a finite number of at most " + CHART_MAX_PAD_LENGTH);
    }
    if (args[2] != null && String(args[2]).length > CHART_MAX_PAD_LENGTH) {
      throw new Error("pad() character must be at most " + CHART_MAX_PAD_LENGTH + " characters");
    }
    return orig.apply(this, args);
  };
}

function rejectRegExpArgs(fn: string, orig: AnyFn): AnyFn {
  return function (this: unknown, ...args: unknown[]) {
    if (args.some(isRegExpValue)) throw new Error(fn + "() does not accept regular expressions");
    return orig.apply(this, args);
  };
}

function rejectCall(fn: string): AnyFn {
  return () => { throw new Error(fn + "() expressions are not allowed"); };
}

/** The builtin split(str, separator, limit) the interpreter would otherwise call. */
function stringSplit(...args: unknown[]): unknown {
  return String(args[0]).split(args[1] as string, args[2] == null ? undefined : Number(args[2]));
}

/**
 * Re-registers Vega's generator and regular-expression functions with bounded
 * wrappers. Idempotent per registrar; call once before any chart view parses.
 * - sequence/timeSequence/utcSequence: finite non-zero step reaching stop, at
 *   most CHART_MAX_ROWS items.
 * - pad: length and pad character at most CHART_MAX_PAD_LENGTH.
 * - regexp and test (whose pattern argument is always compiled): rejected.
 * - replace and split: RegExp-valued arguments (regex literals) rejected.
 */
export function installExpressionBarrier(expressionFunction: ExpressionFunctionRegistrar): void {
  if (installed.has(expressionFunction)) return;
  installed.add(expressionFunction);
  const current = (name: string, fallback: AnyFn): AnyFn => {
    const fn = expressionFunction(name);
    return typeof fn === "function" ? fn as AnyFn : fallback;
  };
  const missing = (name: string): AnyFn => () => { throw new Error(name + "() is unavailable"); };
  expressionFunction("sequence", boundedSequence(current("sequence", missing("sequence"))));
  expressionFunction("timeSequence", boundedTimeSequence("timeSequence", current("timeSequence", missing("timeSequence"))));
  expressionFunction("utcSequence", boundedTimeSequence("utcSequence", current("utcSequence", missing("utcSequence"))));
  expressionFunction("pad", boundedPad(current("pad", missing("pad"))));
  expressionFunction("regexp", rejectCall("regexp"));
  expressionFunction("test", rejectCall("test"));
  // split is an interpreter/codegen builtin with no function-context entry.
  expressionFunction("replace", rejectRegExpArgs("replace", current("replace", missing("replace"))));
  expressionFunction("split", rejectRegExpArgs("split", current("split", stringSplit)));
}
