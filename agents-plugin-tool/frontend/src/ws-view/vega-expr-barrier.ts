// Runtime barrier for <v:chart> Vega expressions. chart.ts rejects generator
// and regex calls statically, but static matching can be bypassed (escaped
// identifiers, interpreter-only builtins), so the lazy chart bundle also
// re-registers the risky expression functions with bounded or rejecting
// wrappers before any view parses. vega-interpreter resolves calls through
// the registered function context before its builtin table, so these entries
// take precedence over Vega's own sequence/pad/regexp/test/replace/split.
// Vega-Lite 5.23 emits only sequence() internally (interpolated size ranges,
// impute keyvals); both stay well under CHART_MAX_ROWS.
import * as vega from "vega";
import { CHART_MAX_ROWS } from "./chart.ts";

/** Longest pad() result length (and pad character string) a chart may request. */
export const CHART_MAX_PAD_LENGTH = 256;

/** Vega's expressionFunction registrar: one argument reads, two register. */
export type ExpressionFunctionRegistrar = (name: string, fn?: unknown, visitor?: unknown) => unknown;

type AnyFn = (...args: unknown[]) => unknown;

// Vega 5 exports the d3-time interval factories but omits them from its types.
type IntervalFactory = (unit: string) => {
  ceil(start: number): Date;
  offset(date: Date, step: number): Date;
  floor(date: Date): Date;
};
type VegaIntervals = { timeInterval: IntervalFactory; utcInterval: IntervalFactory };

const DAY = 864e5;
// Conservative calendar estimates in ms. Local offset changes can shorten
// steps further, so the elapsed-time bound alone cannot prove the item cap.
const TIME_UNIT_MIN_MS: Record<string, number> = {
  year: 365 * DAY, quarter: 89 * DAY, month: 27 * DAY, week: 6 * DAY,
  date: DAY - 36e5, day: DAY - 36e5, dayofyear: DAY - 36e5,
  hours: 36e5, minutes: 6e4, seconds: 1e3, milliseconds: 1
};

const installed = new WeakSet<ExpressionFunctionRegistrar>();

function isRegExpValue(v: unknown): boolean {
  return Object.prototype.toString.call(v) === "[object RegExp]";
}

function validateRange(fn: string, start: number, stop: number, step: number): void {
  if (!Number.isFinite(start) || !Number.isFinite(stop) || !Number.isFinite(step)) {
    throw new Error(fn + "() start, stop and step must be finite numbers");
  }
  if (step === 0) throw new Error(fn + "() step must not be 0");
  if (stop !== start && (stop > start) !== (step > 0)) throw new Error(fn + "() step never reaches stop");
}

function tooManyItems(fn: string): never {
  throw new Error(fn + "() generates more than " + CHART_MAX_ROWS + " items");
}

function checkLinearCount(fn: string, start: number, stop: number, step: number, unitMs: number): void {
  const n = Math.ceil(Math.abs(stop - start) / (Math.abs(step) * unitMs));
  if (!(n <= CHART_MAX_ROWS)) tooManyItems(fn);
}

function boundedSequence(orig: AnyFn): AnyFn {
  return function (this: unknown, ...args: unknown[]) {
    // d3-array range(): (stop), (start, stop) or (start, stop, step).
    const start = args.length < 2 ? 0 : Number(args[0]);
    const stop = Number(args.length < 2 ? args[0] : args[1]);
    const step = args.length < 3 ? 1 : Number(args[2]);
    validateRange("sequence", start, stop, step);
    checkLinearCount("sequence", start, stop, step, 1);
    return orig.apply(this, args);
  };
}

function effectiveTimeStep(fn: string, value: unknown): number {
  const step = value == null ? 1 : Math.floor(Number(value));
  if (!Number.isFinite(step) || Math.abs(step) > CHART_MAX_ROWS) {
    throw new Error(fn + "() step must be finite and at most " + CHART_MAX_ROWS + " in magnitude");
  }
  return step;
}

function checkQuarterDate(fn: string, value: unknown, step: number): void {
  const date = Number(value);
  // A filtered month offset keeps searching on Invalid Date. Reserve an
  // upper bound of 32 days per month, plus two quarters for range ceil and
  // the final offset, with extra room for local timezone/DST adjustments.
  const headroom = (Math.abs(step) + 2) * 3 * 32 * DAY + 2 * DAY;
  if (!Number.isFinite(date) || Math.abs(date) > 8.64e15 - headroom) {
    throw new Error(fn + "() quarter date is invalid or too close to the Date limit");
  }
}

function boundedTimeOffset(fn: string, orig: AnyFn): AnyFn {
  return function (this: unknown, ...args: unknown[]) {
    const unit = String(args[0]);
    if (Object.hasOwn(TIME_UNIT_MIN_MS, unit)) {
      if (unit === "quarter") {
        const step = effectiveTimeStep(fn, args[2]);
        checkQuarterDate(fn, args[1], step);
      } else if (!Number.isFinite(Number(args[2] ?? 1))) {
        throw new Error(fn + "() step must be finite");
      }
    }
    return orig.apply(this, args);
  };
}

function checkTimeCount(
  fn: string, unit: string, unitMs: number, start: number, stop: number, step: number
): void {
  if (step < 0) return checkLinearCount(fn, start, stop, step, unitMs);

  const local = fn === "timeSequence";
  const interval = local
    ? (vega as unknown as VegaIntervals).timeInterval(unit)
    : (vega as unknown as VegaIntervals).utcInterval(unit);
  const first = interval.ceil(start);
  if (!(+first < stop)) return; // Empty range, including an invalid first date.
  // Subtracting first from stop can round away a fractional excess.
  if (stop > +first + CHART_MAX_ROWS * step * unitMs) tooManyItems(fn);
  if (!local || unit === "milliseconds" || unit === "seconds") return;

  // Mirror d3-time's offset then floor, including historical sub-minute
  // zone changes. A further timestamp after the last allowed item overflows.
  let current = first;
  for (let i = 0; i < CHART_MAX_ROWS; i++) {
    const next = interval.floor(interval.offset(current, step));
    if (!(current < next && +next < stop)) return;
    current = next;
  }
  tooManyItems(fn);
}

function boundedTimeSequence(fn: string, orig: AnyFn): AnyFn {
  return function (this: unknown, ...args: unknown[]) {
    const unit = String(args[0]);
    const unitMs = Object.hasOwn(TIME_UNIT_MIN_MS, unit) ? TIME_UNIT_MIN_MS[unit] : undefined;
    // Unknown units make Vega return undefined without allocating.
    if (unitMs !== undefined) {
      // d3-time interval.range() floors the step and defaults it to 1.
      const step = effectiveTimeStep(fn, args[3]);
      if (unit === "quarter") {
        checkQuarterDate(fn, args[1], step);
        checkQuarterDate(fn, args[2], step);
      }
      const start = Number(args[1]);
      const stop = Number(args[2]);
      validateRange(fn, start, stop, step);
      checkTimeCount(fn, unit, unitMs, start, stop, step);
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
    const characterLength = args[2] == null ? 1 : String(args[2]).length;
    if (characterLength > CHART_MAX_PAD_LENGTH) {
      throw new Error("pad() character must be at most " + CHART_MAX_PAD_LENGTH + " characters");
    }
    if (length * characterLength > CHART_MAX_PAD_LENGTH) {
      throw new Error("pad() length times character length must be at most " + CHART_MAX_PAD_LENGTH);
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
  return String(args[0]).split(args[1] as string, args[2] === undefined ? undefined : Number(args[2]));
}

/**
 * Re-registers Vega's generator and regular-expression functions with bounded
 * wrappers. Idempotent per registrar; call once before any chart view parses.
 * - sequence/timeSequence/utcSequence: finite non-zero step reaching stop, at
 *   most CHART_MAX_ROWS items.
 * - timeOffset/utcOffset: finite steps; bounded effective step and safe dates for quarters.
 * - pad: length, pad character and their product at most CHART_MAX_PAD_LENGTH.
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
  expressionFunction("timeOffset", boundedTimeOffset("timeOffset", current("timeOffset", missing("timeOffset"))));
  expressionFunction("utcOffset", boundedTimeOffset("utcOffset", current("utcOffset", missing("utcOffset"))));
  expressionFunction("pad", boundedPad(current("pad", missing("pad"))));
  expressionFunction("regexp", rejectCall("regexp"));
  expressionFunction("test", rejectCall("test"));
  // split is an interpreter/codegen builtin with no function-context entry.
  expressionFunction("replace", rejectRegExpArgs("replace", current("replace", missing("replace"))));
  expressionFunction("split", rejectRegExpArgs("split", current("split", stringSplit)));
}
