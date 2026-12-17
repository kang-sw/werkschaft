import test from "node:test";
import assert from "node:assert/strict";
import {
  HOUR_MS,
  blankTotals,
  cacheHitPercent,
  classifyResponse,
  coveragePercent,
  harnessOrder,
  rangeKpis,
  selectRange,
  sparkBins,
  type HourlyRow,
  type SessionUsageMatrix,
  type SessionUsagePayload,
  type UsageTotals,
} from "./session-usage-modal-model.ts";

const KNOWN = ["claude", "codex", "agy", "werk", "pi-rpc"];

function totals(p: Partial<UsageTotals>): UsageTotals {
  return { ...blankTotals(), ...p };
}

function payload(over: Partial<SessionUsageMatrix> = {}, descendants = 2): SessionUsagePayload {
  const claudeAll = totals({ input: 100, output: 50, cacheRead: 800, cacheWrite: 100, turns: 4, pricedUSD: 1.25, pricedTokens: 1050 });
  const claude5h = totals({ input: 10, output: 5, cacheRead: 80, cacheWrite: 5, turns: 1, pricedUSD: 0.1, pricedTokens: 100 });
  const codexAll = totals({ input: 300, output: 60, turns: 3, unpricedTokens: 360, unmatchedModelRows: 1 });
  return {
    schemaVersion: 1, scope: "session_tree", rootReplyId: "root", descendantCount: descendants,
    treeMatrix: {
      schemaVersion: 1, scope: "session_tree", pricing: { source: "models.dev", asOf: "2026-12-01", url: "" },
      activeSessionsAll: 3, activeSessionsRolling: { "5h": 1, "24h": 2, "7d": 3 },
      hourlyStart: 0, hourlyCount: 840, hourly: [],
      harnesses: {
        claude: {
          harness: "claude", totalsAll: claudeAll, modelsAll: [{ ...claudeAll, model: "claude-opus-5-5" }],
          rolling: {
            "5h": { startMs: 0, endMs: 1, totals: claude5h, models: [{ ...claude5h, model: "claude-opus-5-5" }], activeSessions: 1 },
            "24h": { startMs: 0, endMs: 1, totals: claudeAll, models: [], activeSessions: 2 },
            "7d": { startMs: 0, endMs: 1, totals: claudeAll, models: [], activeSessions: 2 },
          },
        },
        codex: {
          harness: "codex", totalsAll: codexAll, modelsAll: [{ ...codexAll, model: "gpt-x" }],
          rolling: {
            "5h": { startMs: 0, endMs: 1, totals: blankTotals(), models: [], activeSessions: 0 },
            "24h": { startMs: 0, endMs: 1, totals: codexAll, models: [], activeSessions: 1 },
          },
        },
        mystery: { harness: "mystery", totalsAll: totals({ input: 7, turns: 1 }), modelsAll: [], rolling: {} },
      },
      ...over,
    },
  };
}

test("classifyResponse maps 404, failures, wrong scope, empty, and data", () => {
  assert.deepEqual(classifyResponse(404, { error: "unknown session" }), { kind: "unavailable" });
  assert.deepEqual(classifyResponse(null, undefined), { kind: "error", status: null });
  assert.deepEqual(classifyResponse(500, { error: "x" }), { kind: "error", status: 500 });
  assert.deepEqual(classifyResponse(200, "nope"), { kind: "error", status: 200 });
  // A global /rail/usage-shaped body is never accepted as session telemetry.
  assert.deepEqual(classifyResponse(200, { scope: "global", treeMatrix: { scope: "global" } }), { kind: "unavailable" });
  const empty = payload({ harnesses: {} });
  assert.equal(classifyResponse(200, empty).kind, "empty");
  const zeroRows = payload({ harnesses: { claude: { harness: "claude", totalsAll: blankTotals(), modelsAll: [], rolling: {} } } });
  assert.equal(classifyResponse(200, zeroRows).kind, "empty");
  const data = classifyResponse(200, payload());
  assert.equal(data.kind, "data");
});

test("selectRange reads totalsAll for all and rolling windows otherwise", () => {
  const p = payload();
  assert.deepEqual(harnessOrder(p, KNOWN), [...KNOWN, "mystery"]);
  const all = selectRange(p, "all", KNOWN);
  assert.equal(all.rows.length, 6);
  assert.equal(all.totals.input, 407);
  assert.equal(all.rows[0]?.window.models[0]?.model, "claude-opus-5-5");
  assert.equal(all.active, 3);
  assert.equal(all.roster, 3);
  const five = selectRange(p, "5h", KNOWN);
  assert.equal(five.totals.input, 10);
  assert.equal(five.active, 1);
  assert.equal(five.rows.find((r) => r.id === "codex")?.window.totals.input, 0);
  // A harness without a window for the range reads as zero, not as its total.
  const week = selectRange(p, "7d", KNOWN);
  assert.equal(week.totals.input, 100);
  assert.equal(week.rows.find((r) => r.id === "mystery")?.window.totals.input, 0);
  assert.equal(selectRange(p, "24h", KNOWN).totals.input, 400);
});

test("KPI math: cache hit, active over roster, and roster with no descendants", () => {
  const k = rangeKpis(selectRange(payload(), "all", KNOWN));
  assert.equal(k.total, 100 + 50 + 800 + 100 + 300 + 60 + 7);
  assert.equal(k.turns, 8);
  assert.equal(k.cacheHit, (800 / (800 + 100 + 407)) * 100);
  assert.equal(`${k.active}/${k.roster}`, "3/3");
  assert.equal(cacheHitPercent(blankTotals()), null);
  const solo = rangeKpis(selectRange(payload({}, 0), "5h", KNOWN));
  assert.equal(`${solo.active}/${solo.roster}`, "1/1");
});

test("coverage counts unpriced tokens and never prices an all-unpriced range", () => {
  const k = rangeKpis(selectRange(payload(), "all", KNOWN));
  assert.equal(k.priced, true);
  assert.equal(k.pricedUSD, 1.25);
  // Mystery contributes seven more unmatched tokens, so 1050 / 1417 floors to 74.1%.
  assert.equal(k.coverage, 74.1);
  assert.equal(coveragePercent(totals({ pricedTokens: 999, unpricedTokens: 1 })), 99.9);
  assert.equal(coveragePercent(blankTotals()), null);
  const codexOnly = payload({ harnesses: { codex: payload().treeMatrix.harnesses["codex"]! } });
  const unpriced = rangeKpis(selectRange(codexOnly, "all", KNOWN));
  assert.equal(unpriced.priced, false);
  assert.equal(unpriced.coverage, 0);
});

test("reported and legacy cost sources partition the full token denominator once", () => {
  const p = payload();
  const mixed = totals({
    input: 20, output: 40, cacheRead: 50, cacheWrite: 10, pricedTokens: 110, unpricedTokens: 10, pricedUSD: 0.75,
    costSources: {
      provider_actual: { usd: 0, tokens: 20, events: 1 },
      pi_estimate: { usd: 0.5, tokens: 40, events: 2 },
      pricing_catalog_estimate: { usd: 0.25, tokens: 50 },
    },
  });
  p.treeMatrix.harnesses["pi-rpc"] = { harness: "pi-rpc", totalsAll: mixed, modelsAll: [], rolling: {} };
  const all = selectRange(p, "all", KNOWN);
  assert.deepEqual(all.totals.costSources, {
    provider_actual: { usd: 0, tokens: 20, events: 1 },
    pi_estimate: { usd: 0.5, tokens: 40, events: 2 },
    pricing_catalog_estimate: { usd: 1.5, tokens: 1100, events: 0 },
  });
  const parts = Object.values(all.totals.costSources!);
  assert.equal(all.totals.unpricedTokens, 377);
  assert.equal(parts.reduce((sum, part) => sum + part.tokens, 0), all.totals.pricedTokens);
  assert.equal(all.totals.pricedTokens + all.totals.unpricedTokens, rangeKpis(all).total);
  assert.equal(parts.reduce((sum, part) => sum + part.usd, 0), rangeKpis(all).pricedUSD);
  assert.deepEqual(selectRange(p, "5h", KNOWN).totals.costSources,
    { pricing_catalog_estimate: { usd: 0.1, tokens: 100, events: 0 } });
});

test("cost-only reports remain data with unavailable token coverage, even when free", () => {
  for (const usd of [0, 0.00001126]) {
    const totalsAll = totals({ pricedUSD: usd, costSources: { provider_actual: { usd, tokens: 0, events: 1 } } });
    const p = payload({ harnesses: { "pi-rpc": { harness: "pi-rpc", totalsAll, modelsAll: [], rolling: {} } } });
    assert.equal(classifyResponse(200, p).kind, "data");
    const k = rangeKpis(selectRange(p, "all", KNOWN));
    assert.equal(k.priced, true);
    assert.equal(k.pricedUSD, usd);
    assert.equal(k.coverage, null);
    assert.equal(k.total, 0);
  }
});

test("sparkBins bins each range against the current hour", () => {
  const row = (offset: number, input: number): HourlyRow => [offset, input, 0, 0, 0, 1];
  const start = 1_000 * HOUR_MS;
  const m = payload({ hourlyStart: start, hourlyCount: 840, hourly: [row(839, 1), row(838, 2), row(835, 4), row(834, 8), row(816, 16), row(672, 32), row(671, 64)] }).treeMatrix;
  const five = sparkBins(m, "5h");
  assert.deepEqual(five.values, [4, 0, 0, 2, 1]);
  assert.equal(five.unit, "hour");
  assert.equal(five.starts[0], start + 835 * HOUR_MS);
  const day = sparkBins(m, "24h");
  assert.equal(day.values.length, 24);
  assert.equal(day.values[0], 16);
  assert.equal(day.values.reduce((a, b) => a + b, 0), 31);
  const week = sparkBins(m, "7d");
  assert.equal(week.unit, "day");
  assert.equal(week.values.length, 7);
  // 672 is exactly 7×24 hours before the grid end, the oldest hour in range.
  assert.deepEqual(week.values, [32, 0, 0, 0, 0, 0, 31]);
  const all = sparkBins(m, "all");
  assert.equal(all.unit, "day");
  assert.equal(all.spanHours, 840 - 671);
  assert.equal(all.values.length, 8);
  assert.equal(all.values[0], 64);
  assert.equal(all.values.at(-1), 31);
  const young = sparkBins({ ...m, hourly: [row(836, 5), row(839, 1)] }, "all");
  assert.deepEqual(young, { values: [5, 0, 0, 1], starts: [836, 837, 838, 839].map((h) => start + h * HOUR_MS), unit: "hour", spanHours: 4 });
  const none = sparkBins({ ...m, hourly: [] }, "all");
  assert.deepEqual(none.values, [0]);
  // An older server without hourlyCount uses the 35-day grid.
  const legacy = { ...m };
  delete legacy.hourlyCount;
  assert.deepEqual(sparkBins(legacy, "5h").values, [4, 0, 0, 2, 1]);
});
