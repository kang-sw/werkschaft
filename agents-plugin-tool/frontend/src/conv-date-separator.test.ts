import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  DATE_ONLY_OPTIONS,
  localDayKey,
  parseTimestamp,
  planDateHeaders,
  validTimestamp,
  type DateRowInput,
} from './conv-date-separator.ts';

const ms = (y: number, m: number, d: number, h = 12, min = 0, s = 0) =>
  new Date(y, m - 1, d, h, min, s).getTime();
const at = (t: number) => new Date(t).toISOString();
const rows = (list: Array<[string, unknown, boolean?]>, times: Record<string, unknown> = {}): DateRowInput[] =>
  list.map(([key, atValue, hidden]) => ({ key, at: atValue, timeMs: times[key], hidden }));
const fmt = (t: number) => 'label:' + localDayKey(t);

test('date-only options are numeric year/day, long month, short weekday, and no timezone override', () => {
  assert.deepEqual({ ...DATE_ONLY_OPTIONS }, { year: 'numeric', month: 'long', day: 'numeric', weekday: 'short' });
  assert.equal('timeZone' in DATE_ONLY_OPTIONS, false);
  assert.match(new Intl.DateTimeFormat('ko', DATE_ONLY_OPTIONS).format(ms(2026, 12, 20)), /2026년\s*12월\s*20일.*일/);
  assert.match(new Intl.DateTimeFormat('en', DATE_ONLY_OPTIONS).format(ms(2026, 12, 20)), /^Sun,\s*December\s*20,\s*2026$/);
});

test('timestamps parse data-at then fallback time data-ms; invalid, zero and out-of-range values fail safe', () => {
  const t = ms(2026, 12, 20, 9, 30);
  assert.equal(parseTimestamp(at(t), undefined), t);
  assert.equal(parseTimestamp('', String(t)), t);
  assert.equal(parseTimestamp('not-a-date', String(t)), t);
  assert.equal(parseTimestamp('not-a-date', 0), null);
  assert.equal(parseTimestamp('', ''), null);
  assert.equal(parseTimestamp(null, null), null);
  assert.equal(parseTimestamp(undefined, 'NaN'), null);
  assert.equal(parseTimestamp('', -1), null);
  assert.equal(parseTimestamp('', 9e15), null);
  assert.equal(validTimestamp(Infinity), null);
  assert.equal(validTimestamp({}), null);
});

test('local day keys follow local calendar dates across UTC midnight and year boundaries', () => {
  for (const t of [
    ms(2026, 12, 20, 0, 0, 1),
    ms(2026, 12, 20, 23, 59, 59),
    Date.UTC(2026, 11, 20, 15, 30),
    ms(2026, 12, 31, 23, 59),
    ms(2027, 1, 1, 0, 1),
  ]) {
    const d = new Date(t);
    const want = `${String(d.getFullYear()).padStart(4, '0')}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
    assert.equal(localDayKey(t), want);
  }
  assert.equal(localDayKey(ms(2026, 12, 20, 0, 0, 0)), '2026-12-20');
  assert.equal(localDayKey(ms(2026, 12, 20, 23, 59, 59)), '2026-12-20');
  assert.equal(localDayKey(ms(2026, 12, 21, 0, 0, 0)), '2026-12-21');
  assert.equal(localDayKey(ms(2027, 1, 1, 0, 0, 0)), '2027-01-01');
  assert.equal(localDayKey(Number.NaN), '');
});

test('first eligible row and each local day transition own a header; same-day rows do not', () => {
  const d12 = ms(2026, 12, 12, 10), d13 = ms(2026, 12, 13, 10), d20 = ms(2026, 12, 20, 10);
  const plan = planDateHeaders(rows([['k1', at(d12)], ['k2', at(d12 + 3600000)], ['k3', at(d13)], ['k4', at(d13 + 60000)], ['k5', at(d20)]]), fmt);
  assert.deepEqual(plan.map(h => h.key), ['k1', 'k3', 'k5']);
  assert.deepEqual(plan.map(h => h.day), ['2026-12-12', '2026-12-13', '2026-12-20']);
  assert.equal(plan[0]?.label, 'label:2026-12-12');
});

test('timestamp-less, invalid and hidden rows neither emit nor reset day continuity', () => {
  const day = ms(2026, 12, 20, 8), next = ms(2026, 12, 21, 8);
  const input = rows([
    ['a', at(day)],
    ['blank', ''],
    ['invalid', 'garbage'],
    ['hidden', at(next), true],
    ['b', at(day + 60000)],
    ['time-only', ''],
    ['c', at(next)],
  ], { 'time-only': String(day + 120000) });
  const plan = planDateHeaders(input, fmt);
  assert.deepEqual(plan.map(h => h.key), ['a', 'c']);
  assert.deepEqual(plan.map(h => h.day), ['2026-12-20', '2026-12-21']);
  assert.equal(planDateHeaders([{ key: 'blank', at: '', timeMs: 0 }], fmt).length, 0);
  // A leading timestamp-less row does not consume the first header.
  assert.equal(planDateHeaders(rows([['blank', ''], ['a', at(day)]]), fmt)[0]?.key, 'a');
});

test('restored adjacency after eviction gives the first resident row a header even when an earlier same-day row was evicted', () => {
  const day = ms(2026, 12, 20, 8);
  const plan = planDateHeaders(rows([['e3', at(day)], ['e4', at(day + 3600000)], ['e5', at(ms(2026, 12, 21, 8))]]), fmt);
  assert.deepEqual(plan.map(h => h.key), ['e3', 'e5']);
});

test('invalid timestamp for a later row is skipped and next valid row decides its own transition', () => {
  const day = ms(2026, 12, 20, 8), other = ms(2026, 12, 22, 8);
  const plan = planDateHeaders(rows([['a', at(day)], ['bad', 'x'], ['b', at(other)], ['c', at(other + 1000)]]), fmt);
  assert.deepEqual(plan.map(h => h.key), ['a', 'b']);
});
