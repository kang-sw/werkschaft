import { test } from "node:test";
import assert from "node:assert/strict";
import vm from "node:vm";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { buildSync } from "esbuild";
import { buildContext } from "./dto.ts";
import { MEMORY_INVALID_WARNING } from "./memory.ts";
import { SELF_BUDGET_MS } from "./types.ts";

const directory = fileURLToPath(new URL(".", import.meta.url));
const source = readFileSync(new URL("./worker-main.ts", import.meta.url), "utf8")
  .replace("=> import(url)", "=> Promise.resolve((globalThis as unknown as { __exports: { [key: string]: unknown } }).__exports)");
const bundled = buildSync({ stdin: { contents: source, resolveDir: directory, loader: "ts" },
  bundle: true, platform: "browser", format: "iife", write: false }).outputFiles[0]!.text;

async function worker(exports: Record<string, unknown>, opts: { throwWarn?: boolean } = {}) {
  let clock = 0;
  let listener: ((event: unknown) => void) | undefined;
  const replies: Record<string, unknown>[] = [];
  const warnings: string[] = [];
  const context = vm.createContext({
    __exports: exports, postMessage: (reply: Record<string, unknown>) => replies.push(structuredClone(reply)),
    console: { warn: (...args: unknown[]) => { warnings.push(args.join(" ")); if (opts.throwWarn) throw new Error("console broke"); }, error: () => {}, log: () => {}, debug: () => {} },
    addEventListener: (_type: string, fn: (event: unknown) => void) => { listener = fn; },
    performance: { now: () => clock }, structuredClone, URL: { createObjectURL: () => "blob:test" }, Blob, TextEncoder,
    origin: "null",
  });
  vm.runInContext(bundled, context);
  const send = (data: unknown) => listener!({ isTrusted: true, data });
  send({ type: "init", generationId: 1, scriptText: "test", builtinScenarios: {}, initialCtx: buildContext({}) });
  await Promise.resolve(); await Promise.resolve();
  return { replies, warnings, send, advance: (ms: number) => { clock += ms; },
    update: (extra = {}, rawCtx: Record<string, unknown> = { pendingLaptopSwap: true }) => send({ type: "update", generationId: 1, seq: 1, dtMs: 50,
      events: [], ctx: buildContext(rawCtx), pendingEpoch: 7, ack: false, ...extra }) };
}

test("Worker prefers update, supplies no builtin, and hold emits no reply", async () => {
  let seen: unknown;
  const w = await worker({ update: (_dt: number, _ev: unknown, ctx: unknown) => { seen = ctx; },
    onEvent: () => { throw new Error("legacy called"); } });
  assert.equal(w.replies.at(-1)!["contract"], "update");
  const before = w.replies.length;
  w.update();
  assert.equal(w.replies.length, before);
  assert.equal("builtin" in (seen as object), false);
  assert.equal(typeof (seen as { swapLaptop: unknown }).swapLaptop, "function");
});

test("Worker state, fallback and hold acknowledgement produce distinct replies", async () => {
  let value: unknown = { base: null };
  const w = await worker({ update: () => value });
  w.update();
  assert.deepEqual(w.replies.at(-1)!["state"], { base: null });
  value = { fallback: true };
  w.update({ seq: 2 });
  assert.deepEqual(w.replies.at(-1)!["state"], { fallback: true });
  value = null;
  w.update({ seq: 3, ack: true });
  assert.equal(w.replies.at(-1)!["type"], "alive");
  assert.equal(w.replies.at(-1)!["seq"], 3);
});

test("Worker echoes clean swap epoch even on hold; throws and clone errors discard it", async () => {
  let failure = 0;
  const w = await worker({ update: (_dt: number, _ev: unknown, ctx: { swapLaptop(): void }) => {
    ctx.swapLaptop(); ctx.swapLaptop();
    if (failure === 1) throw new Error("failed");
    return failure === 2 ? () => {} : undefined;
  } });
  w.update();
  assert.equal(w.replies.at(-1)!["swapLaptop"], true);
  assert.equal(w.replies.at(-1)!["pendingEpoch"], 7);
  assert.equal("state" in w.replies.at(-1)!, false);
  failure = 1; w.update({ seq: 2 });
  assert.ok(w.replies.at(-1)!["error"]);
  assert.equal("swapLaptop" in w.replies.at(-1)!, false);
  failure = 2; w.update({ seq: 3 });
  assert.ok(w.replies.at(-1)!["protocolError"]);
  assert.equal("swapLaptop" in w.replies.at(-1)!, false);
});

test("Worker reports over-budget holds and longest duration since ack", async () => {
  let elapsed = 0;
  const w = await worker({ update: () => { w.advance(elapsed); } });
  // Boundary: exactly SELF_BUDGET_MS is within budget, so a non-ack hold
  // stays silent (no reply) but still feeds the since-ack aggregate.
  const beforeBoundary = w.replies.length;
  elapsed = SELF_BUDGET_MS; w.update({ seq: 1 });
  assert.equal(w.replies.length, beforeBoundary, "at-budget hold emits no reply");
  elapsed = 2; w.update({ seq: 2, ack: true });
  assert.equal(w.replies.at(-1)!["type"], "alive");
  assert.equal(w.replies.at(-1)!["durationMs"], SELF_BUDGET_MS, "ack aggregates the at-budget hold");
  // Over budget: the hold is reported as an update-result with no state.
  elapsed = SELF_BUDGET_MS + 1; w.update({ seq: 3 });
  assert.equal(w.replies.at(-1)!["type"], "update-result");
  assert.equal(w.replies.at(-1)!["durationMs"], SELF_BUDGET_MS + 1);
  assert.equal("state" in w.replies.at(-1)!, false);
  elapsed = 2; w.update({ seq: 4, ack: true });
  assert.equal(w.replies.at(-1)!["type"], "alive");
  assert.equal(w.replies.at(-1)!["durationMs"], SELF_BUDGET_MS + 1, "ack aggregates the longest duration since ack");
  w.update({ seq: 5, ack: true });
  assert.equal(w.replies.at(-1)!["durationMs"], 2);
});

test("legacy Worker keeps builtin and result replies, with no swap helper", async () => {
  let seen: unknown;
  const w = await worker({ tick: (_dt: number, ctx: unknown) => { seen = ctx; return null; } });
  assert.equal(w.replies.at(-1)!["contract"], "legacy");
  w.send({ type: "tick", generationId: 1, seq: 1, dtMs: 250, ctx: buildContext({}) });
  assert.equal(w.replies.at(-1)!["type"], "result");
  assert.equal(typeof (seen as { builtin: unknown }).builtin, "object");
  assert.equal("swapLaptop" in (seen as object), false);
});

test("Worker resets ack max duration when ack coincides with state or swap reply", async () => {
  let step = 0;
  const w = await worker({
    update: (_dt: number, _ev: unknown, ctx: { swapLaptop(): void }) => {
      step++;
      if (step === 1) { w.advance(SELF_BUDGET_MS + 1); return undefined; }
      if (step === 2) { w.advance(1); ctx.swapLaptop(); return undefined; }
      w.advance(2);
      return undefined;
    },
  });
  w.update({ seq: 1, ack: false });
  assert.equal(w.replies.at(-1)!["durationMs"], SELF_BUDGET_MS + 1);
  w.update({ seq: 2, ack: true });
  assert.equal(w.replies.at(-1)!["type"], "update-result");
  assert.equal(w.replies.at(-1)!["swapLaptop"], true);
  assert.equal(w.replies.at(-1)!["pendingEpoch"], 7);
  w.update({ seq: 3, ack: true });
  assert.equal(w.replies.at(-1)!["type"], "alive");
  assert.equal(w.replies.at(-1)!["durationMs"], 2);
});

type MemoryCtx = { setMemory(payload?: unknown): void; memory?: unknown };
const WRITE = { schema: 1, value: { n: 1 }, ttlMs: 60000 };

test("Worker relays a validated write on clean state and emits update-result for memory-only holds and clears", async () => {
  let mode = "state";
  const w = await worker({ update: (_dt: number, _ev: unknown, ctx: MemoryCtx) => {
    if (mode === "state") { ctx.setMemory(WRITE); return { base: null }; }
    if (mode === "clear") { ctx.setMemory(null); return undefined; }
    if (mode === "hold") { ctx.setMemory(WRITE); return null; }
    return { base: null };
  } });
  w.update({ seq: 1 });
  assert.deepEqual(w.replies.at(-1)!["memory"], WRITE);
  assert.deepEqual(w.replies.at(-1)!["state"], { base: null });
  mode = "hold";
  w.update({ seq: 2, ack: true });
  assert.equal(w.replies.at(-1)!["type"], "update-result", "memory-only hold is not an alive/no-op");
  assert.deepEqual(w.replies.at(-1)!["memory"], WRITE);
  assert.equal("state" in w.replies.at(-1)!, false);
  mode = "clear";
  w.update({ seq: 3 });
  assert.equal("memory" in w.replies.at(-1)!, true);
  assert.equal(w.replies.at(-1)!["memory"], null);
  mode = "plain";
  w.update({ seq: 4 });
  assert.equal("memory" in w.replies.at(-1)!, false, "no setMemory call means no memory key at all");
  assert.deepEqual(w.warnings, []);
});

test("Worker captures the write synchronously: later script mutation cannot change the relayed clone", async () => {
  const w = await worker({ update: (_dt: number, _ev: unknown, ctx: MemoryCtx) => {
    const payload = { schema: 1, value: { n: 1 } };
    ctx.setMemory(payload);
    payload.value.n = 99;
    return { base: null };
  } });
  w.update();
  assert.deepEqual(w.replies.at(-1)!["memory"], { schema: 1, value: { n: 1 } });
});

test("Worker last-call-wins per tick; an invalid call warns via console only and leaves an earlier valid write pending", async () => {
  const calls: unknown[] = [WRITE, { schema: 1, value: { n: 2 } }];
  const w = await worker({ update: (_dt: number, _ev: unknown, ctx: MemoryCtx) => {
    for (const payload of calls) ctx.setMemory(payload);
    return { base: null };
  } });
  w.update();
  assert.deepEqual(w.replies.at(-1)!["memory"], { schema: 1, value: { n: 2 } });
  calls.splice(0, calls.length, WRITE, { schema: 9, value: {} }, null);
  w.update({ seq: 2 });
  assert.equal(w.replies.at(-1)!["memory"], null, "valid-then-invalid-then-clear ends in clear");
  calls.splice(0, calls.length, WRITE, { schema: 9, value: {} });
  w.update({ seq: 3 });
  assert.deepEqual(w.replies.at(-1)!["memory"], WRITE, "invalid call does not cancel the earlier valid write");
  assert.deepEqual(w.warnings, [MEMORY_INVALID_WARNING]);
  assert.equal("warning" in w.replies.at(-1)!, false);
  assert.equal("warnings" in w.replies.at(-1)!, false);
});

test("Worker warn-drops every malformed setMemory without a reply flag or strike and warns once per generation", async () => {
  const writeOverhead = new TextEncoder().encode(JSON.stringify({ schema: 1, value: { s: "" } })).length;
  const snapshotOverflow = { schema: 1, value: { s: "x".repeat(1024 - writeOverhead) } };
  let payload: unknown;
  let getterCalls = 0;
  const accessor: Record<string, unknown> = {};
  Object.defineProperty(accessor, "a", { enumerable: true, get: () => { getterCalls++; return 1; } });
  const malformed: unknown[] = [
    undefined, [], { schema: 2, value: {} }, { schema: 1, value: [] },
    { schema: 1, value: { n: NaN } }, { schema: 1, value: { n: Infinity } },
    { schema: 1, value: { fn: () => 1 } }, { schema: 1, value: accessor },
    { schema: 1, value: JSON.parse('{"__proto__":{}}') as unknown },
    { schema: 1, value: { a: { b: { c: { d: {} } } } } },
    { schema: 1, value: {}, ttlMs: 0 }, { schema: 1, value: {}, ttlMs: 1800001 },
    { schema: 1, value: {}, ttlMs: NaN }, { schema: 1, value: {}, ttlMs: "500" },
    { schema: 1, value: {}, ttlMs: null }, { schema: 1, value: {}, extra: 1 }, snapshotOverflow,
    { schema: 1, value: { s: "x".repeat(1100) } },
  ];
  const w = await worker({ update: (_dt: number, _ev: unknown, ctx: MemoryCtx) => { ctx.setMemory(payload); return { base: null }; } });
  malformed.forEach((bad, index) => {
    payload = bad;
    w.update({ seq: index + 1 });
    const reply = w.replies.at(-1)!;
    assert.equal(reply["type"], "update-result", `case ${index}`);
    assert.deepEqual(reply["state"], { base: null }, `case ${index}: state survives`);
    assert.equal("memory" in reply, false, `case ${index}`);
    assert.equal("warning" in reply, false, `case ${index}: no extra reply flag`);
    assert.equal("error" in reply, false, `case ${index}: no strike-shaped reply`);
  });
  assert.deepEqual(w.warnings, [MEMORY_INVALID_WARNING], "constant console warning, once per generation, payload-free");
  assert.equal(getterCalls, 0);
});

test("Worker never commits memory on error, protocol-error or over-budget returns", async () => {
  let mode = "error";
  const w = await worker({ update: (_dt: number, _ev: unknown, ctx: MemoryCtx) => {
    ctx.setMemory(WRITE);
    if (mode === "error") throw new Error("boom");
    if (mode === "protocol") return () => {};
    if (mode === "boundary-state") { w.advance(SELF_BUDGET_MS); return { base: null }; }
    if (mode === "boundary-hold") { w.advance(SELF_BUDGET_MS); return undefined; }
    if (mode === "budget-state") { w.advance(SELF_BUDGET_MS + 1); return { base: null }; }
    w.advance(SELF_BUDGET_MS + 1); return undefined;
  } });
  w.update({ seq: 1 });
  assert.ok(w.replies.at(-1)!["error"]);
  assert.equal("memory" in w.replies.at(-1)!, false);
  mode = "protocol";
  w.update({ seq: 2 });
  assert.ok(w.replies.at(-1)!["protocolError"]);
  assert.equal("memory" in w.replies.at(-1)!, false);
  // Boundary: exactly SELF_BUDGET_MS still commits memory on state and hold.
  mode = "boundary-state";
  w.update({ seq: 3 });
  assert.deepEqual(w.replies.at(-1)!["state"], { base: null });
  assert.deepEqual(w.replies.at(-1)!["memory"], WRITE, "at-budget state commits the write");
  mode = "boundary-hold";
  w.update({ seq: 4, ack: true });
  assert.equal(w.replies.at(-1)!["type"], "update-result", "at-budget memory hold replies");
  assert.deepEqual(w.replies.at(-1)!["memory"], WRITE, "at-budget hold commits the write");
  assert.equal("state" in w.replies.at(-1)!, false);
  // Over budget drops the write on both state and hold replies.
  mode = "budget-state";
  w.update({ seq: 5 });
  assert.deepEqual(w.replies.at(-1)!["state"], { base: null });
  assert.equal("memory" in w.replies.at(-1)!, false, "over-budget state drops the write");
  mode = "budget-hold";
  w.update({ seq: 6 });
  assert.equal(w.replies.at(-1)!["type"], "update-result");
  assert.equal("memory" in w.replies.at(-1)!, false, "over-budget hold drops the write");
});

test("Worker memory handling survives a throwing console.warn", async () => {
  const w = await worker({ update: (_dt: number, _ev: unknown, ctx: MemoryCtx) => {
    ctx.setMemory({ schema: 9, value: {} });
    return { base: null };
  } }, { throwWarn: true });
  w.update();
  assert.deepEqual(w.replies.at(-1)!["state"], { base: null });
  assert.equal("memory" in w.replies.at(-1)!, false);
  assert.deepEqual(w.warnings, [MEMORY_INVALID_WARNING]);
});

test("Worker exposes ctx.memory synchronously when seeded and omits it when unset; setMemory is always offered to update scripts", async () => {
  const snapshot = { schema: 1, value: { n: 7 }, savedAtMs: 1700000000000 };
  const w = await worker({ update: (_dt: number, _ev: unknown, ctx: MemoryCtx) => ({
    seen: ctx.memory ?? null, hasKey: "memory" in ctx, setType: typeof ctx.setMemory,
  }) });
  w.update({ seq: 1 }, { memory: snapshot });
  assert.deepEqual(w.replies.at(-1)!["state"], { seen: snapshot, hasKey: true, setType: "function" });
  w.update({ seq: 2 }, {});
  assert.deepEqual(w.replies.at(-1)!["state"], { seen: null, hasKey: false, setType: "function" });
});
