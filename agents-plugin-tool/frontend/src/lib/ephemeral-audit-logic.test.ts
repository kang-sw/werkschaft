import assert from "node:assert/strict";
import { test } from "node:test";

import {
  computeDurations,
  filterCalls,
  formatBytes,
  formatClock,
  formatCompactToken,
  formatDuration,
  formatField,
  formatModeLabel,
  formatModelEffort,
  formatTokensCell,
  formatUsageMeta,
  isErrStatus,
  isOnStatus,
  pickDefaultTab,
  statusMeta,
  truncationOmission,
  truncationSplitLineIndex,
  utf8ByteLength,
  type EphemeralCallDetail,
  type EphemeralCallSummary,
} from "./ephemeral-audit-logic.ts";

function makeCall(overrides: Partial<EphemeralCallSummary> = {}): EphemeralCallSummary {
  return {
    id: "ep_1",
    seq: 1,
    status: "succeeded",
    role: "tier-router",
    tier: "classifier",
    session: "r-main",
    harness: "codex",
    model: "gpt-5.4-mini",
    effort: "low",
    mode: "pure_one_shot",
    created_at: 1000,
    started_at: 1200,
    ended_at: 2600,
    usage: { input: 1250, output: 340 },
    error_code: null,
    flags: { redacted: false, truncated: false, rejected: false },
    ...overrides,
  };
}

test("statusMeta classifies all 8 lifecycle states including resetting", () => {
  for (const st of ["queued", "starting", "resetting", "running"]) {
    assert.equal(isOnStatus(st), true, st);
    assert.equal(isErrStatus(st), false, st);
    const meta = statusMeta(st);
    assert.equal(meta.code, "ON");
    assert.equal(meta.cls, "ep-st-on");
    assert.equal(meta.on, true);
  }
  assert.deepEqual(statusMeta("succeeded"), {
    code: "OK",
    cls: "ep-st-ok",
    on: false,
    err: false,
  });
  assert.deepEqual(statusMeta("failed"), {
    code: "ERR",
    cls: "ep-st-err",
    on: false,
    err: true,
  });
  assert.deepEqual(statusMeta("timed_out"), {
    code: "T/O",
    cls: "ep-st-to",
    on: false,
    err: true,
  });
  assert.deepEqual(statusMeta("cancelled"), {
    code: "CNCL",
    cls: "ep-st-cncl",
    on: false,
    err: false,
  });
  assert.equal(isErrStatus("failed"), true);
  assert.equal(isErrStatus("timed_out"), true);
  assert.equal(isErrStatus("cancelled"), false);
});

test("filterCalls filters all, on, and err without mutating source", () => {
  const calls = [
    makeCall({ id: "a", status: "queued" }),
    makeCall({ id: "b", status: "resetting" }),
    makeCall({ id: "c", status: "succeeded" }),
    makeCall({ id: "d", status: "failed" }),
    makeCall({ id: "e", status: "timed_out" }),
    makeCall({ id: "f", status: "cancelled" }),
  ];
  assert.deepEqual(
    filterCalls(calls, "all").map((c) => c.id),
    ["a", "b", "c", "d", "e", "f"],
  );
  assert.deepEqual(
    filterCalls(calls, "on").map((c) => c.id),
    ["a", "b"],
  );
  assert.deepEqual(
    filterCalls(calls, "err").map((c) => c.id),
    ["d", "e"],
  );
});

test("computeDurations handles running, queued, completed, and pre-gate failures", () => {
  // Completed after running: queue=200ms, exec=1400ms
  assert.deepEqual(
    computeDurations({ created_at: 1000, started_at: 1200, ended_at: 2600 }, 9999),
    { queueMs: 200, execMs: 1400, displayMs: 1400 },
  );
  // Active running: exec ticks with nowMs
  assert.deepEqual(
    computeDurations({ created_at: 1000, started_at: 1500, ended_at: null }, 3750),
    { queueMs: 500, execMs: 2250, displayMs: 2250 },
  );
  // Queued/resetting (not yet started): display tracks wait time
  assert.deepEqual(
    computeDurations({ created_at: 1000, started_at: null, ended_at: null }, 1450),
    { queueMs: 450, execMs: null, displayMs: 450 },
  );
  // Pre-gate failure (ended before started)
  assert.deepEqual(
    computeDurations({ created_at: 1000, started_at: null, ended_at: 1025 }, 5000),
    { queueMs: 25, execMs: null, displayMs: 25 },
  );
});

test("formatDuration formats ms, seconds, and missing values", () => {
  assert.equal(formatDuration(null), "—");
  assert.equal(formatDuration(undefined), "—");
  assert.equal(formatDuration(-5), "—");
  assert.equal(formatDuration(0), "0ms");
  assert.equal(formatDuration(420), "420ms");
  assert.equal(formatDuration(1000), "1.0s");
  assert.equal(formatDuration(2460), "2.5s");
});

test("token formatters handle compact cells and Meta N/A fallback", () => {
  assert.equal(formatCompactToken(0), "0");
  assert.equal(formatCompactToken(999), "999");
  assert.equal(formatCompactToken(1250), "1.3k");
  assert.equal(formatTokensCell(null), "—");
  assert.equal(formatTokensCell({}), "—");
  assert.equal(formatTokensCell({ input: 850, output: 120 }), "850 / 120");
  assert.equal(formatTokensCell({ input: 2400, output: 1500 }), "2.4k / 1.5k");
  assert.equal(formatUsageMeta(null), "N/A");
  assert.equal(formatUsageMeta(null, "N/A (unavailable)"), "N/A (unavailable)");
  assert.equal(
    formatUsageMeta({ input: 1200, output: 300, cache_read: 500, cache_write: 40 }),
    "in 1,200 · out 300 · cache_read 500 · cache_write 40",
  );
});

test("formatTokensCell sums input and cache counters before compact rounding and handles cache-only usage", () => {
  assert.equal(formatTokensCell(undefined), "—");
  assert.equal(formatTokensCell({ output: 300 }), "0 / 300");
  // Each input-side counter is below 1000, but their sum crosses the 1000 compact threshold before rounding.
  assert.equal(
    formatTokensCell({ input: 500, cache_read: 499, output: 50 }),
    "999 / 50",
  );
  assert.equal(
    formatTokensCell({ input: 500, cache_read: 500, output: 50 }),
    "1.0k / 50",
  );
  assert.equal(
    formatTokensCell({ input: 600, cache_read: 300, cache_write: 150, output: 120 }),
    "1.1k / 120",
  );
  // Cache-only cases with omitted input (and omitted output).
  assert.equal(formatTokensCell({ cache_read: 850, output: 40 }), "850 / 40");
  assert.equal(formatTokensCell({ cache_write: 1250 }), "1.3k / 0");
  assert.equal(
    formatTokensCell({ cache_read: 400, cache_write: 700, output: 200 }),
    "1.1k / 200",
  );
  assert.equal(formatTokensCell({ cache_read: 0 }), "0 / 0");
});

test("formatUsageMeta tooltip mode returns empty fallback and raw breakdown with both caches", () => {
  assert.equal(formatUsageMeta(null, ""), "");
  assert.equal(formatUsageMeta(undefined, ""), "");
  assert.equal(formatUsageMeta({}, ""), "");
  assert.equal(
    formatUsageMeta({ input: 600, output: 120, cache_read: 300, cache_write: 150 }, ""),
    "in 600 · out 120 · cache_read 300 · cache_write 150",
  );
  assert.equal(
    formatUsageMeta({ cache_read: 1250, cache_write: 40 }, ""),
    "in 0 · out 0 · cache_read 1,250 · cache_write 40",
  );
  assert.equal(
    formatUsageMeta({ input: 500, output: 50, cache_read: 0, cache_write: 0 }, ""),
    "in 500 · out 50",
  );
});

test("truncationOmission computes omitted bytes from original_bytes and UTF-8 text length", () => {
  assert.equal(truncationOmission(null), null);
  assert.equal(
    truncationOmission({ text: "hello", original_bytes: 5, truncated: false, redactions: 0 }),
    null,
  );
  // Multi-byte Korean chars: 2 chars = 6 UTF-8 bytes
  assert.equal(utf8ByteLength("가나"), 6);
  const om = truncationOmission({
    text: "가나\nabc",
    original_bytes: 70000,
    truncated: true,
    redactions: 1,
  });
  assert.deepEqual(om, {
    originalBytes: 70000,
    keptBytes: 10,
    omittedBytes: 69990,
  });
  assert.equal(truncationSplitLineIndex(["aaaa", "bbbb", "cccc", "dddd"], 19), 1);
  assert.equal(truncationSplitLineIndex(["single"], 6), 0);
});

test("formatBytes, formatModelEffort, formatField, formatModeLabel, formatClock", () => {
  assert.equal(formatBytes(0), "0 B");
  assert.equal(formatBytes(512), "512 B");
  assert.equal(formatBytes(2048), "2.0 KB");
  assert.equal(formatBytes(2 * 1024 * 1024), "2.0 MB");
  assert.equal(formatModelEffort("gpt-5.4-mini", "low"), "gpt-5.4-mini · low");
  assert.equal(formatModelEffort("gpt-5.4-mini", ""), "gpt-5.4-mini");
  assert.equal(formatModelEffort("", ""), "—");
  assert.equal(formatField(""), "—");
  assert.equal(formatField("small"), "small");
  assert.equal(formatModeLabel("pure_one_shot"), "PureOneShot");
  assert.equal(formatModeLabel("bounded_rotation"), "BoundedRotation");
  assert.equal(formatClock(null), "—");
  assert.match(formatClock(Date.now()), /^\d{2}:\d{2}:\d{2}$/);
});

test("pickDefaultTab picks output on rejected reply and succeeded output, meta on timeout/cancel/error", () => {
  const baseDetail = (overrides: Partial<EphemeralCallDetail>): EphemeralCallDetail => ({
    ...makeCall(),
    system_prompt: { text: "sys", original_bytes: 3, truncated: false, redactions: 0 },
    prompt: { text: "prm", original_bytes: 3, truncated: false, redactions: 0 },
    output: { text: "out", original_bytes: 3, truncated: false, redactions: 0 },
    error: null,
    ...overrides,
  });
  assert.equal(
    pickDefaultTab(
      baseDetail({
        status: "failed",
        flags: { redacted: false, truncated: false, rejected: true },
        output: { text: "bad json", original_bytes: 8, truncated: false, redactions: 0 },
      }),
    ),
    "output",
  );
  assert.equal(
    pickDefaultTab(
      baseDetail({
        status: "failed",
        flags: { redacted: false, truncated: false, rejected: false },
        output: { text: "", original_bytes: 0, truncated: false, redactions: 0 },
      }),
    ),
    "meta",
  );
  assert.equal(pickDefaultTab(baseDetail({ status: "timed_out" })), "meta");
  assert.equal(pickDefaultTab(baseDetail({ status: "cancelled" })), "meta");
  assert.equal(pickDefaultTab(baseDetail({ status: "succeeded" })), "output");
  assert.equal(pickDefaultTab(baseDetail({ status: "succeeded", output: null })), "prompt");
  assert.equal(pickDefaultTab(baseDetail({
    status: "succeeded",
    role: "user-message-router",
    output: null,
    router_verdict: { route: "lead", confidence: "high", mixed: false },
  })), "output");
  assert.equal(pickDefaultTab(baseDetail({ status: "running", output: null })), "prompt");
});
