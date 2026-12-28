import assert from "node:assert/strict";
import test from "node:test";
import type { AggregatePoint, Host, LivePoint, Snapshot } from "./contract.ts";
import { MAX_POINTS, TaskHistory, WINDOW_MS } from "./history.ts";

const T = 1_700_000_000_000; // a multiple of 5000, like a bucket start

function host(ts: number, over: Partial<Host> = {}): Host {
  return {
    ts, os: "linux", core_count: 2, daemon_pid: 1, daemon_threads: 1, daemon_handles: 1, uptime_s: 1,
    cpu_pct: 50, mem_pct: 40, mem_used_bytes: 4, mem_total_bytes: 10, swap_used_bytes: 0, swap_total_bytes: 0,
    disk_read_bps: 100, disk_write_bps: 200, core_pct: [10, 20], net_rx_bps: 1, net_tx_bps: 2, ...over,
    status: {
      cpu: "ok", cores: "ok", memory: "ok", swap: "ok", disk: "ok", network: "ok",
      uptime: "ok", threads: "ok", handles: "ok", ...over.status,
    },
  };
}

const bucket = (ts: number, over: Partial<AggregatePoint> = {}): AggregatePoint =>
  ({ ts, cpu_pct: 5, mem_pct: 6, disk_read_bps: 7, disk_write_bps: 8, ...over });
const live = (ts: number, over: Partial<LivePoint> = {}): LivePoint =>
  ({ ts, core_pct: [1, 2], net_rx_bps: 3, net_tx_bps: 4, ...over });

function snap(ts: number, over: Partial<Host> = {}, history?: Partial<NonNullable<Snapshot["history"]>>, disk = true): Snapshot {
  const snapshot: Snapshot = {
    capabilities: { disk, gpu: false, vram: false, handles: "fd" },
    host: host(ts, over),
  };
  if (history) {
    snapshot.history = { aggregate: [], aggregate_step_ms: 5_000, disk_validity_known: false, live: [], ...history };
  }
  return snapshot;
}

const times = (points: readonly { ts: number }[]): number[] => points.map(point => point.ts - T);
const gaps = (points: readonly { ts: number; gap: boolean }[]): number[] => times(points.filter(point => point.gap));

test("starts empty and keeps instances apart", () => {
  const one = new TaskHistory(), two = new TaskHistory();
  one.append(snap(T));
  assert.deepEqual([two.aggregate.length, two.live.length, two.latestTs, two.peak("cpu_pct")], [0, 0, null, null]);
  assert.deepEqual([one.aggregate.length, one.live.length, one.latestTs], [1, 1, T]);
});

test("joins native 5s history to 2s samples without a gap", () => {
  const series = new TaskHistory();
  series.append(snap(T + 14_500, {}, { aggregate: [bucket(T), bucket(T + 5_000), bucket(T + 10_000)] }));
  series.append(snap(T + 16_500));
  series.append(snap(T + 18_500));
  assert.deepEqual(times(series.aggregate), [0, 5_000, 10_000, 14_500, 16_500, 18_500]);
  assert.deepEqual(gaps(series.aggregate), []);
  // Cores and network have no older history and stay blank before open.
  assert.deepEqual(times(series.live), [14_500, 16_500, 18_500]);
});

test("breaks at a missing bucket, a missing sample and a reported gap", () => {
  const series = new TaskHistory();
  series.append(snap(T + 41_000, {}, {
    aggregate: [bucket(T), bucket(T + 10_000), bucket(T + 15_000), bucket(T + 40_000, { gap_before: true })],
    live: [live(T + 34_000), live(T + 36_000), live(T + 40_000)],
  }));
  assert.deepEqual(gaps(series.aggregate), [10_000, 40_000]);
  assert.deepEqual(gaps(series.live), [40_000]);
  series.append(snap(T + 45_000));
  assert.deepEqual(gaps(series.aggregate), [10_000, 40_000, 45_000]);
  assert.deepEqual(gaps(series.live), [40_000, 45_000]);
});

test("tolerates a sample served from the 1s cache", () => {
  const series = new TaskHistory();
  for (const ts of [0, 1_050, 4_200, 6_200]) series.append(snap(T + ts));
  assert.deepEqual(gaps(series.live), []);
});

test("downsampled history uses its own step and honors reported gaps", () => {
  const series = new TaskHistory();
  series.append(snap(T + 58_000, {}, {
    aggregate_step_ms: 15_000,
    aggregate: [bucket(T), bucket(T + 15_000), bucket(T + 40_000, { gap_before: true }), bucket(T + 55_000)],
  }));
  assert.deepEqual(gaps(series.aggregate), [40_000]);
});

test("a later hydration can change the step", () => {
  const series = new TaskHistory();
  series.append(snap(T + 11_000, {}, { aggregate_step_ms: 10_000, aggregate: [bucket(T), bucket(T + 10_000)] }));
  series.append(snap(T + 31_000, {}, { aggregate: [bucket(T + 15_000), bucket(T + 20_000), bucket(T + 30_000)] }));
  assert.deepEqual(times(series.aggregate), [0, 10_000, 11_000, 15_000, 20_000, 30_000, 31_000]);
  assert.deepEqual(gaps(series.aggregate), [30_000]);
});

test("hydration after a pause fills the aggregate and leaves live broken", () => {
  const series = new TaskHistory();
  series.append(snap(T + 1_000));
  series.append(snap(T + 21_000));
  assert.deepEqual([gaps(series.aggregate), gaps(series.live)], [[21_000], [21_000]]);
  series.append(snap(T + 23_000, {}, {
    aggregate: [bucket(T + 5_000), bucket(T + 10_000), bucket(T + 15_000), bucket(T + 20_000)],
  }));
  assert.deepEqual(gaps(series.aggregate), []);
  assert.deepEqual(gaps(series.live), [21_000]);
});

test("samples win over history at the same time, and new history over old", () => {
  const series = new TaskHistory();
  series.append(snap(T + 5_000, {}, {
    aggregate: [bucket(T), bucket(T + 5_000)], live: [live(T + 3_000), live(T + 5_000)],
  }));
  assert.deepEqual(series.aggregate.map(point => point.cpu_pct), [5, 50]);
  assert.deepEqual(series.live.map(point => point.net_rx_bps), [3, 1]);
  series.append(snap(T + 7_000, {}, {
    aggregate: [bucket(T, { cpu_pct: 9 }), bucket(T + 5_000)], live: [live(T + 5_000)],
  }));
  assert.deepEqual(series.aggregate.map(point => point.cpu_pct), [9, 50, 50]);
  assert.deepEqual(series.live.map(point => point.net_rx_bps), [3, 1, 1]);
  series.append(snap(T + 7_000, { cpu_pct: 60 }));
  assert.deepEqual(series.aggregate.map(point => point.cpu_pct), [9, 50, 60]);
  assert.equal(series.live.length, 3);
});

test("unavailable measurements are null and measured zeros stay", () => {
  const series = new TaskHistory();
  const status = host(T).status;
  series.append(snap(T, { cpu_pct: 0, net_rx_bps: 0, core_pct: [0, null] }));
  series.append(snap(T + 2_000, {
    cpu_pct: null, status: { ...status, cpu: "warming", memory: "failed", cores: "warming", network: "failed" },
  }));
  const [zero, none] = series.aggregate;
  assert.deepEqual([zero!.cpu_pct, none!.cpu_pct, none!.mem_pct, none!.disk_read_bps], [0, null, null, 100]);
  assert.deepEqual(series.live.map(point => point.core_pct), [[0, null], [null, null]]);
  assert.deepEqual(series.live.map(point => point.net_rx_bps), [0, null]);
});

test("disk history marks ambiguous zeros and excludes them from the peak", () => {
  const series = new TaskHistory();
  const idle = { disk_read_bps: 0, disk_write_bps: 0 };
  const failed = { disk_read_bps: null, disk_write_bps: null, status: { ...host(T).status, disk: "failed" as const } };
  series.append(snap(T + 11_000, failed, { aggregate: [bucket(T, idle)] }));
  assert.equal(series.peak("disk_read_bps"), null);
  series.append(snap(T + 13_000, idle, {
    aggregate: [bucket(T, idle), bucket(T + 5_000, { disk_read_bps: 0 }), bucket(T + 10_000)],
  }));
  assert.deepEqual(series.aggregate.map(point => point.disk_unverified), [true, false, false, false, false]);
  assert.deepEqual([series.peak("disk_read_bps"), series.peak("disk_write_bps")], [7, 8]);

  const known = new TaskHistory();
  known.append(snap(T + 1_000, failed, { aggregate: [bucket(T, idle)], disk_validity_known: true }));
  assert.equal(known.aggregate[0]!.disk_unverified, false);
  assert.equal(known.peak("disk_read_bps"), 0);
});

test("disk history is unavailable where the platform cannot measure it", () => {
  const series = new TaskHistory();
  const status = { ...host(T).status, disk: "unsupported" as const };
  series.append(snap(T + 1_000, { disk_read_bps: null, disk_write_bps: null, status }, { aggregate: [bucket(T)] }, false));
  assert.deepEqual(series.aggregate.map(point => [point.disk_read_bps, point.disk_write_bps, point.disk_unverified]),
    [[null, null, false], [null, null, false]]);
  assert.equal(series.peak("disk_write_bps"), null);
});

test("evicts by age and by count", () => {
  const series = new TaskHistory();
  const dense = Array.from({ length: 70 }, (_, i) => T + i * 1_000);
  series.append(snap(T + 69_500, {}, { aggregate: dense.map(ts => bucket(ts)), live: dense.map(ts => live(ts)) }));
  assert.equal(series.aggregate.length, MAX_POINTS);
  assert.equal(series.live.length, MAX_POINTS);
  for (let i = 1; i <= 100; i++) series.append(snap(T + 69_500 + i * 2_000));
  const end = series.latestTs!;
  for (const points of [series.aggregate, series.live]) {
    assert.equal(points.length, WINDOW_MS / 2_000);
    assert.ok(points.every(point => point.ts > end - WINDOW_MS && point.ts <= end));
  }
  series.append(snap(end + 2 * WINDOW_MS));
  assert.deepEqual([series.aggregate.length, series.live.length, series.live[0]!.gap], [1, 1, false]);
});

test("drops history points later than the sample", () => {
  const series = new TaskHistory();
  series.append(snap(T + 4_900, {}, { aggregate: [bucket(T), bucket(T + 5_000)], live: [live(T + 5_000)] }));
  assert.deepEqual(times(series.aggregate), [0, 4_900]);
  assert.deepEqual(times(series.live), [4_900]);
});

test("starts again when the wall clock goes back", () => {
  const series = new TaskHistory();
  series.append(snap(T));
  series.append(snap(T + 2_000));
  series.append(snap(T - 8_000, {}, { aggregate: [bucket(T - 10_000), bucket(T)] }));
  assert.deepEqual(times(series.aggregate), [-10_000, -8_000]);
  assert.deepEqual(times(series.live), [-8_000]);
  assert.equal(series.latestTs, T - 8_000);
});

test("ages and positions follow time, not the index", () => {
  const series = new TaskHistory();
  series.append(snap(T + 31_000, {}, { aggregate: [bucket(T + 1_000), bucket(T + 30_000)] }));
  assert.deepEqual(series.aggregate.map(point => series.age(point.ts)), [30_000, 1_000, 0]);
  assert.deepEqual(series.aggregate.map(point => series.x(point.ts, 120)), [60, 118, 120]);
  series.append(snap(T + 33_000));
  assert.deepEqual(series.aggregate.map(point => series.age(point.ts)), [32_000, 3_000, 2_000, 0]);
  assert.equal(series.age(T + 34_000), 0);
});
