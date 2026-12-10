import test from "node:test";
import assert from "node:assert/strict";
import {
  normalizeAgentStatus, formatElapsed, computeAgentElapsedMs, formatBytes, contextRingMetrics,
  shortRoleLabel, fitEndedRow, parseOverviewAgentsPayload,
} from "./overview-agents.ts";
import type { OverviewAgentItem } from "./overview-agents.ts";

const item = (extra: Partial<OverviewAgentItem> = {}): OverviewAgentItem =>
  ({ replyId: "worker", label: "Worker", status: "running", href: "/s/worker", ...extra });

test("status normalization follows live phases and terminal evidence wins", () => {
  for (const phase of ["running", "thinking", "replying"]) {
    const result = normalizeAgentStatus(item({ phase }));
    assert.equal(result.tone, "running"); assert.equal(result.active, true); assert.equal(result.spinning, true);
  }
  for (const phase of ["tool", "permission", "compacting", "holding", "idle"]) {
    const result = normalizeAgentStatus(item({ phase }));
    assert.equal(result.tone, phase); assert.equal(result.active, true);
    assert.equal(result.spinning, ["tool", "compacting"].includes(phase));
  }
  for (const status of ["done", "closed", "handed_off", "failed"]) {
    const result = normalizeAgentStatus(item({ status, phase: "tool" }));
    assert.equal(result.tone, status); assert.equal(result.active, false); assert.equal(result.spinning, false);
  }
  assert.equal(normalizeAgentStatus(item({ phase: "thinking" })).labelKey, "js.hud.state.thinking");
  assert.equal(normalizeAgentStatus(item({ phase: "replying" })).labelKey, "js.overview.agents.state.replying");
  assert.equal(normalizeAgentStatus(item({ status: "unknown" })).tone, "idle");
});
test("compact duration formatting at second, minute, hour and day boundaries", () => {
  for (const n of [undefined, 0, -2, Number.NaN, Infinity]) assert.equal(formatElapsed(n), "");
  assert.equal(formatElapsed(4000), "4s");
  assert.equal(formatElapsed(59_999), "59s");
  assert.equal(formatElapsed(60_000), "1m 00s");
  assert.equal(formatElapsed(134_000), "2m 14s");
  assert.equal(formatElapsed(4_080_000), "1h 08m");
  assert.equal(formatElapsed(90_000_000), "1d 01h");
});
test("active elapsed uses the turn clock; ended duration stays frozen", () => {
  assert.equal(computeAgentElapsedMs(item({ startedAtMs: 100, turnStartedAtMs: 500, activeMs: 7 }), 1500), 1000);
  assert.equal(computeAgentElapsedMs(item({ startedAtMs: 100 }), 1500), 1400);
  assert.equal(computeAgentElapsedMs(item({ activeMs: 42 }), 1500), 42);
  assert.equal(computeAgentElapsedMs(item({ startedAtMs: 2000 }), 1500), 0);
  for (const status of ["done", "closed", "failed", "handed_off"]) {
    assert.equal(computeAgentElapsedMs(item({ status, activeMs: 77, startedAtMs: 100, endedAtMs: 500 }), 9000), 77);
    assert.equal(computeAgentElapsedMs(item({ status, startedAtMs: 100, endedAtMs: 500 }), 9000), 400);
    assert.equal(computeAgentElapsedMs(item({ status }), 9000), 0);
    assert.equal(computeAgentElapsedMs(item({ status, startedAtMs: 500, endedAtMs: 100 }), 9000), 0);
  }
});
test("passive memory formatting omits absent values", () => {
  for (const n of [undefined, 0, -1, Number.NaN]) assert.equal(formatBytes(n), "");
  assert.equal(formatBytes(412 * 1024 ** 2), "412 MB");
  assert.equal(formatBytes(1.2 * 1024 ** 3), "1.2 GB");
  assert.equal(formatBytes(768), "768 B");
  assert.equal(formatBytes(2048), "2 KB");
});
test("context ring clamps values and changes at exact warm/hot thresholds", () => {
  assert.deepEqual(contextRingMetrics(-1), { pct: 0, tone: "normal", dashoffset: 37.7, circumference: 37.7 });
  assert.equal(contextRingMetrics(64.9).tone, "normal");
  assert.equal(contextRingMetrics(65).tone, "warm");
  assert.equal(contextRingMetrics(84.9).tone, "warm");
  assert.equal(contextRingMetrics(85).tone, "hot");
  assert.equal(contextRingMetrics(120).dashoffset, 0);
  assert.equal(contextRingMetrics(Number.NaN).pct, 0);
});
test("roles stay concise with readable fallback labels", () => {
  assert.equal(shortRoleLabel(item({ role: "implementation" })), "impl");
  assert.equal(shortRoleLabel(item({ role: "reviewer" })), "review");
  assert.equal(shortRoleLabel(item({ role: "exploration" })), "explore");
  assert.equal(shortRoleLabel(item({ label: "  CSS   audit  worker " })), "CSS audit");
  assert.equal(shortRoleLabel(item({ role: "", label: "" })), "worker");
  assert.ok(shortRoleLabel(item({ label: "a-very-long-worker-session-name" })).length <= 18);
});
test("V4-B fit reserves 132px hover expansion and accounts for overflow pill", () => {
  const params = { containerWidth: 400, summaryWidth: 70, pillWidths: [45, 45, 45, 45],
    moreWidth: 25, gap: 4, trayPad: 8 };
  assert.deepEqual(fitEndedRow(params), { visibleCount: 3, overflowCount: 1 });
  assert.deepEqual(fitEndedRow({ ...params, hoverHeadroom: 0 }), { visibleCount: 4, overflowCount: 0 });
  assert.deepEqual(fitEndedRow({ ...params, containerWidth: 500 }), { visibleCount: 4, overflowCount: 0 });
  assert.deepEqual(fitEndedRow({ ...params, containerWidth: 100 }), { visibleCount: 0, overflowCount: 4 });
  assert.deepEqual(fitEndedRow({ ...params, containerWidth: 0 }), { visibleCount: 0, overflowCount: 4 });
  assert.deepEqual(fitEndedRow({ ...params, pillWidths: [] }), { visibleCount: 0, overflowCount: 0 });
  assert.deepEqual(fitEndedRow({ ...params, containerWidth: 70 + 4 + 8 + 132 + 45, pillWidths: [45] }),
    { visibleCount: 1, overflowCount: 0 });
});
test("all pills fit even when the overflow badge would be wider than the final pill", () => {
  assert.deepEqual(fitEndedRow({ containerWidth: 300, summaryWidth: 70, pillWidths: [50, 20],
    moreWidth: 60, gap: 4, trayPad: 8 }), { visibleCount: 2, overflowCount: 0 });
});
test("fitting every width never overcommits the budget even with +N", () => {
  const pillWidths = [42, 63, 50, 72, 40], summaryWidth = 75, gap = 4, trayPad = 8, moreWidth = 30;
  for (let containerWidth = 0; containerWidth < 900; containerWidth++) {
    const { visibleCount, overflowCount } = fitEndedRow({ containerWidth, summaryWidth, gap, trayPad, moreWidth, pillWidths });
    assert.equal(visibleCount + overflowCount, pillWidths.length);
    if (!visibleCount) continue;
    const used = pillWidths.slice(0, visibleCount).reduce((a, b) => a + b, 0) + gap * (visibleCount - 1)
      + (overflowCount ? gap + moreWidth : 0);
    assert.ok(used <= containerWidth - summaryWidth - gap - trayPad - 132);
  }
});
test("payload parser accepts wire optional fields, terminal reports and children", () => {
  const raw = { owner: "owner", canControl: true, topics: { topic: {
    active: [item({ contextPct: 0, git: { dirty: 0, ahead: 1 }, children: [{ replyId: "child", label: "Explore", status: "running", href: "/s/child" }] })],
    ended: [item({ status: "failed", lastTurn: { error: "test failed", finished_at: "2026-12-05T00:00:00Z" } })],
  } } };
  assert.deepEqual(JSON.parse(JSON.stringify(parseOverviewAgentsPayload(raw))), raw);
});
test("legacy fixtures and malformed fields degrade without throwing or prototype lookup", () => {
  for (const raw of [{ panels: [] }, {}, { topics: null }, { topics: [] }, { topics: "invalid" }])
    assert.deepEqual(parseOverviewAgentsPayload(raw), { owner: "", canControl: false, topics: {} });
  for (const raw of [null, [], "x", 1]) assert.equal(parseOverviewAgentsPayload(raw), null);
  const parsed = parseOverviewAgentsPayload({ topics: JSON.parse('{"__proto__":{"active":null,"ended":[]},"constructor":{"active":[null,4,{"replyId":"x","status":"idle","contextPct":"bad"}],"ended":null}}') })!;
  assert.equal(parsed.topics["__proto__"]!.active.length, 0);
  assert.deepEqual(parsed.topics["constructor"]!.active[0], item({ replyId: "x", label: "x", status: "idle", href: "/s/x" }));
});

test("delayed SSE, changed telemetry focus and ended controls", { skip: !process.env.WS_PLAYWRIGHT_MODULE }, async () => {
  const { createRequire } = await import("node:module");
  const require = createRequire(import.meta.url);
  const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE!);
  const { buildSync } = require("esbuild");
  const bundle = buildSync({
    stdin: { contents: 'import { createController } from "./overview-agents.ts"; window.WsOverviewAgents = { createController };',
      resolveDir: import.meta.dirname, loader: "ts" },
    bundle: true, format: "iife", write: false,
  }).outputFiles[0].text;
  const { refreshRegressions } = require("../../internal/wsdashboard/testdata/overview-related-agents.browser.cjs");
  const browser = await chromium.launch({ headless: true });
  try { await refreshRegressions(browser, bundle); } finally { await browser.close(); }
});

test("overview payload keeps a valid usage summary and drops a malformed one", () => {
  const usage = { input: 1200, output: 300, cacheRead: 0, cacheWrite: 0, cacheHitPct: 0, usd: 0.02, priced: true };
  const raw = { owner: "o", canControl: false, topics: { a: { active: [
    { replyId: "w1", label: "W1", status: "running", usage }, { replyId: "w2", label: "W2", status: "running", usage: "bad" }, { replyId: "w3", label: "W3", status: "running" }], ended: [] } } };
  const parsed = parseOverviewAgentsPayload(raw)!.topics.a!.active;
  assert.deepEqual(parsed[0]!.usage, usage);
  assert.equal(parsed[1]!.usage, undefined);
  assert.equal(parsed[2]!.usage, undefined);
});
