import assert from "node:assert/strict";
import { test } from "node:test";
import { sanitizeEvent } from "../companion-state-machine/dto.ts";
import type { SandboxDiagnostic, SandboxResult, SandboxState } from "../companion-state-machine/host.ts";
import { EVENT_PAYLOAD_KEYS } from "../companion-state-machine/types.ts";
import {
  runSequence, SEQUENCE_ERRORS_MAX, SMOKE_AT_START_MS, SMOKE_AT_STEP_MS, SMOKE_CLOCK_MS, SMOKE_SEQUENCE,
  summarizeIntent, summarizeMixerUpdate, VALIDATION_MAX_BYTES, validationPayload,
} from "./sm-smoke.ts";
import type { SequenceReport, SimEngine } from "./sm-smoke.ts";

type Call = { type: "event" | "tick"; arg: unknown; ctx: unknown };

/** A scripted engine: answer(call) decides each result; diagnostics can be pushed by the answer. */
function fakeEngine(answer: (call: Call, emit: (d: Partial<SandboxDiagnostic>) => void) => SandboxResult,
  state: SandboxState = { status: "active", packId: "p", etag: "e", generationId: 1 }) {
  const calls: Call[] = [];
  const listeners = new Set<(d: SandboxDiagnostic) => void>();
  let current = state;
  const emit = (d: Partial<SandboxDiagnostic>) => {
    const full = { kind: "warning", packId: "p", etag: "e", generationId: 1, message: "", strikes: 0, ...d } as SandboxDiagnostic;
    if (full.kind === "fallback") current = { status: "fallback", packId: "p", etag: "e", reason: full.message };
    for (const listener of listeners) listener(full);
  };
  const engine: SimEngine = {
    state: () => current,
    onDiagnostic(listener) {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    async onEvent(event, ctx) {
      const call: Call = { type: "event", arg: event, ctx };
      calls.push(call);
      return answer(call, emit);
    },
    async tick(dtMs, ctx) {
      const call: Call = { type: "tick", arg: dtMs, ctx };
      calls.push(call);
      return answer(call, emit);
    },
  };
  return { engine, calls, listeners };
}

const intentFor = (call: Call): SandboxResult => ({
  intent: call.type === "tick" ? null : { id: (call.arg as { kind: string }).kind, expression: "happy", durationMs: 800, priority: 30 },
  durationMs: 0.25, warnings: [], fallback: false,
});

test("the smoke sequence covers every event kind plus ticks and every step sanitizes", () => {
  const kinds = new Set(SMOKE_SEQUENCE.flatMap(step => step.event ? [step.event.kind] : []));
  assert.deepEqual([...kinds].sort(), Object.keys(EVENT_PAYLOAD_KEYS).sort());
  assert.ok(SMOKE_SEQUENCE.filter(step => step.event === undefined && (step.tickMs ?? 0) > 0).length >= 2, "timer ticks");
  for (const step of SMOKE_SEQUENCE) {
    if (step.event) assert.ok(sanitizeEvent({ ...step.event, atMs: 0 }), step.label + " passes the allowlist");
  }
  assert.ok(Object.isFrozen(SMOKE_SEQUENCE) && Object.isFrozen(SMOKE_SEQUENCE[0]));
  assert.equal(new Date(SMOKE_CLOCK_MS).getHours(), 10);
});

test("runSequence is deterministic: same events, atMs, ctx and rows on every run", async () => {
  const runs: { calls: Call[]; report: SequenceReport }[] = [];
  for (let i = 0; i < 2; i++) {
    const fake = fakeEngine(intentFor);
    const report = await runSequence(fake.engine, SMOKE_SEQUENCE, { ui: { clockMs: SMOKE_CLOCK_MS }, catalog: { clips: ["wave"] } });
    runs.push({ calls: fake.calls, report });
    assert.equal(fake.listeners.size, 0, "the diagnostic subscription is released");
  }
  assert.deepEqual(runs[0]!.calls, runs[1]!.calls);
  assert.deepEqual(runs[0]!.report, runs[1]!.report);
  const { calls, report } = runs[0]!;
  assert.equal(report.ok, true);
  assert.deepEqual(report.errors, []);
  assert.equal(report.rows.length, SMOKE_SEQUENCE.length);
  const first = calls[0]!.arg as { kind: string; atMs: number };
  assert.equal(first.atMs, SMOKE_AT_START_MS);
  assert.equal((calls[2]!.arg as { atMs: number }).atMs, SMOKE_AT_START_MS + 2 * SMOKE_AT_STEP_MS);
  const ctx = calls[0]!.ctx as { lead: { phase: string }; ui: { clockMs: number }; catalog: unknown };
  assert.equal(ctx.lead.phase, "thinking", "the step's ctx patch is merged");
  assert.equal(ctx.ui.clockMs, SMOKE_CLOCK_MS, "the base ctx passes through");
  assert.deepEqual(ctx.catalog, { clips: ["wave"] });
  const row = report.rows[0]!;
  assert.equal(row.kind, "lead:state_change");
  assert.equal(row.summary, "#lead:state_change expression=happy 800ms p30");
  assert.equal(report.rows[1]!.kind, "tick");
  assert.equal(report.rows[1]!.summary, "");
});

test("ok is false on init failure, fallback, a throwing handler, or a rejected call", async () => {
  const notRunning = fakeEngine(intentFor, { status: "loading", packId: "p", etag: "e", generationId: 1 });
  const initial = await runSequence(notRunning.engine, SMOKE_SEQUENCE.slice(0, 1), {});
  assert.equal(initial.ok, false);
  assert.match(initial.errors[0]!, /^init: .*loading/);

  const failedInit = fakeEngine(intentFor, { status: "fallback", packId: "p", etag: "e", reason: "the state machine did not initialize within 200 ms" });
  const failed = await runSequence(failedInit.engine, SMOKE_SEQUENCE.slice(0, 2), {});
  assert.equal(failed.ok, false);
  assert.deepEqual(failed.errors, ["init: the state machine did not initialize within 200 ms"], "one error, not one per step");

  let n = 0;
  const stalls = fakeEngine((call, emit) => {
    if (++n === 3) emit({ kind: "fallback", message: "the state machine stalled for 250 ms" });
    return n >= 3 ? { intent: null, durationMs: 0, warnings: [], fallback: true } : intentFor(call);
  });
  const stalled = await runSequence(stalls.engine, SMOKE_SEQUENCE, {});
  assert.equal(stalled.ok, false);
  assert.deepEqual(stalled.errors, ["fallback: the state machine stalled for 250 ms"]);
  assert.equal(stalled.rows[2]!.fallback, true);
  assert.equal(stalled.state.status, "fallback");

  const throws = fakeEngine((call, emit) => {
    if (call.type === "event") emit({ kind: "strike", strikes: 1, message: "handler threw: TypeError: boom" });
    return { intent: null, durationMs: 0.1, warnings: ["the state machine threw: TypeError: boom"], fallback: false };
  });
  const thrown = await runSequence(throws.engine, SMOKE_SEQUENCE.slice(0, 1), {});
  assert.equal(thrown.ok, false);
  assert.deepEqual(thrown.errors, ["handler threw: TypeError: boom"]);
  assert.deepEqual(thrown.rows[0]!.warnings, ["the state machine threw: TypeError: boom"]);

  const budget = fakeEngine((call, emit) => {
    emit({ kind: "strike", strikes: 1, message: "the handler ran 60 ms (budget 50 ms)" });
    return intentFor(call);
  });
  assert.equal((await runSequence(budget.engine, SMOKE_SEQUENCE.slice(0, 1), {})).ok, true, "a lone budget strike is a warning");

  const rejects = fakeEngine(() => { throw new Error("frame gone"); });
  const rejected = await runSequence(rejects.engine, SMOKE_SEQUENCE.slice(0, 1), {});
  assert.equal(rejected.ok, false);
  assert.deepEqual(rejected.errors, ["step 1 (lead:state_change): frame gone"]);
});

test("errors are bounded in count and length", async () => {
  const noisy = fakeEngine((call, emit) => {
    emit({ kind: "strike", strikes: 1, message: "handler threw: " + "x".repeat(500) });
    return intentFor(call);
  });
  const steps = Array.from({ length: 40 }, () => SMOKE_SEQUENCE[0]!);
  const report = await runSequence(noisy.engine, steps, {});
  assert.equal(report.errors.length, SEQUENCE_ERRORS_MAX);
  assert.ok(report.errors.every(text => text.length <= 200));
});

test("validationPayload stays within the daemon's 16 KiB report cap", async () => {
  const small = await runSequence(fakeEngine(intentFor).engine, SMOKE_SEQUENCE, {});
  const payload = validationPayload("pack", "rev1", small);
  assert.equal(payload.truncated, undefined);
  assert.deepEqual(payload.steps[0], { kind: "lead:state_change", intent: summarizeIntent(small.rows[0]!.intent), durationMs: 0.25, fallback: false });
  assert.equal(payload.packId, "pack");
  assert.equal(payload.etag, "rev1");

  const huge = fakeEngine(call => ({
    intent: { id: "x".repeat(200), speech: "y".repeat(200) }, durationMs: 1, warnings: [], fallback: call.type === "tick",
  }));
  const big = await runSequence(huge.engine, Array.from({ length: 400 }, (_, i) => SMOKE_SEQUENCE[i % SMOKE_SEQUENCE.length]!), {});
  const capped = validationPayload("pack", "rev1", big);
  assert.equal(capped.truncated, true);
  assert.ok(new TextEncoder().encode(JSON.stringify(capped)).length <= VALIDATION_MAX_BYTES);
  assert.ok(capped.steps.length > 0 && capped.steps.length < 400);
  assert.equal(capped.ok, false, "the verdict survives truncation");
});

test("smoke input events carry the same bounded state in ctx.input", async () => {
  const fake = fakeEngine(intentFor);
  await runSequence(fake.engine, SMOKE_SEQUENCE, {});
  for (const call of fake.calls) {
    const event = call.arg as { kind?: string; payload?: unknown };
    if (event.kind !== "user:voice_activity" && event.kind !== "user:typing_activity") continue;
    const channel = event.kind === "user:voice_activity" ? "voice" : "typing";
    const ctx = call.ctx as { input: Record<string, unknown> };
    assert.deepEqual(ctx.input[channel], event.payload);
  }
});

test("smoke brain:phase step carries matching ctx.brain and leaves ctx.lead untouched", async () => {
  const fake = fakeEngine(intentFor);
  await runSequence(fake.engine, SMOKE_SEQUENCE, { lead: { phase: "idle", runningSubagents: 3 } });
  const brainCall = fake.calls.find(call => (call.arg as { kind?: string }).kind === "brain:phase");
  assert.ok(brainCall);
  const event = brainCall.arg as { kind: string; payload: { prev: string; next: string; runningSubagents: number; runningExecJobs: number } };
  const ctx = brainCall.ctx as { brain: { phase: string; runningSubagents: number; runningExecJobs: number }; lead: { phase: string; runningSubagents: number } };
  assert.deepEqual(ctx.brain, {
    phase: event.payload.next,
    runningSubagents: event.payload.runningSubagents,
    runningExecJobs: event.payload.runningExecJobs,
  });
  assert.deepEqual(ctx.lead, { phase: "idle", runningSubagents: 3 });
});

test("runSequence runs update-contract hosts deterministically through stepUpdate and handles missing stepUpdate", async () => {
  const calls: Array<{ dtMs: number; events: unknown[]; ctx: Record<string, unknown>; pendingEpoch?: number }> = [];
  const updateHost: SimEngine = {
    state: () => ({ status: "active", packId: "p", etag: "u1", generationId: 1 }),
    onDiagnostic: () => () => undefined,
    contract: () => "update",
    async onEvent() { throw new Error("legacy onEvent must not run on update host"); },
    async tick() { throw new Error("legacy tick must not run on update host"); },
    async stepUpdate(dtMs, events, ctx, pendingEpoch) {
      calls.push({ dtMs, events, ctx: ctx as Record<string, unknown>, pendingEpoch });
      const first = (events[0] as { kind?: string } | undefined)?.kind;
      if (first === "session:switch") {
        return {
          state: { base: { clip: "idle", section: "loop" }, overlays: [{ id: "wave", clip: "wave", seq: 2 }], expression: "happy" },
          durationMs: 0.4, warnings: [], fallback: false, swapLaptop: true, pendingEpoch,
        };
      }
      return { state: null, durationMs: 0.1, warnings: [], fallback: false, swapLaptop: false };
    },
  };
  const report = await runSequence(updateHost, SMOKE_SEQUENCE, { ui: { clockMs: SMOKE_CLOCK_MS } });
  assert.equal(report.ok, true);
  assert.equal(report.rows.length, SMOKE_SEQUENCE.length);
  assert.equal(calls.length, SMOKE_SEQUENCE.length);
  const swRow = report.rows.find(row => row.kind === "session:switch")!;
  assert.equal(swRow.swapLaptop, true);
  assert.match(swRow.summary, /base=idle#loop overlays=wave:wave@2 expr=happy swapLaptop/);
  assert.equal(summarizeMixerUpdate({ fallback: true }), "fallback");

  // Explicit unsupported error when an external update host lacks stepUpdate.
  const noStep: SimEngine = {
    state: () => ({ status: "active", packId: "p", etag: "u2", generationId: 1 }),
    onDiagnostic: () => () => undefined,
    contract: () => "update",
    async onEvent() { return { intent: null, durationMs: 0, warnings: [], fallback: false }; },
    async tick() { return { intent: null, durationMs: 0, warnings: [], fallback: false }; },
  };
  const unsupported = await runSequence(noStep, SMOKE_SEQUENCE.slice(0, 1), {});
  assert.equal(unsupported.ok, false);
  assert.match(unsupported.errors[0]!, /stepUpdate/);
});
