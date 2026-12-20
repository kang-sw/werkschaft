import { test } from "node:test";
import assert from "node:assert/strict";
import vm from "node:vm";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { buildSync } from "esbuild";
import { buildContext } from "./dto.ts";

const directory = fileURLToPath(new URL(".", import.meta.url));
const source = readFileSync(new URL("./worker-main.ts", import.meta.url), "utf8")
  .replace("=> import(url)", "=> Promise.resolve((globalThis as unknown as { __exports: { [key: string]: unknown } }).__exports)");
const bundled = buildSync({ stdin: { contents: source, resolveDir: directory, loader: "ts" },
  bundle: true, platform: "browser", format: "iife", write: false }).outputFiles[0]!.text;

async function worker(exports: Record<string, unknown>) {
  let clock = 0;
  let listener: ((event: unknown) => void) | undefined;
  const replies: Record<string, unknown>[] = [];
  const context = vm.createContext({
    __exports: exports, postMessage: (reply: Record<string, unknown>) => replies.push(structuredClone(reply)),
    addEventListener: (_type: string, fn: (event: unknown) => void) => { listener = fn; },
    performance: { now: () => clock }, structuredClone, URL: { createObjectURL: () => "blob:test" }, Blob, TextEncoder,
    origin: "null",
  });
  vm.runInContext(bundled, context);
  const send = (data: unknown) => listener!({ isTrusted: true, data });
  send({ type: "init", generationId: 1, scriptText: "test", builtinScenarios: {}, initialCtx: buildContext({}) });
  await Promise.resolve(); await Promise.resolve();
  return { replies, send, advance: (ms: number) => { clock += ms; },
    update: (extra = {}) => send({ type: "update", generationId: 1, seq: 1, dtMs: 50,
      events: [], ctx: buildContext({ pendingLaptopSwap: true }), pendingEpoch: 7, ack: false, ...extra }) };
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
  elapsed = 7; w.update();
  assert.equal(w.replies.at(-1)!["durationMs"], 7);
  assert.equal("state" in w.replies.at(-1)!, false);
  elapsed = 2; w.update({ seq: 2, ack: true });
  assert.equal(w.replies.at(-1)!["type"], "alive");
  assert.equal(w.replies.at(-1)!["durationMs"], 7);
  w.update({ seq: 3, ack: true });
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
      if (step === 1) { w.advance(8); return undefined; }
      if (step === 2) { w.advance(1); ctx.swapLaptop(); return undefined; }
      w.advance(2);
      return undefined;
    },
  });
  w.update({ seq: 1, ack: false });
  assert.equal(w.replies.at(-1)!["durationMs"], 8);
  w.update({ seq: 2, ack: true });
  assert.equal(w.replies.at(-1)!["type"], "update-result");
  assert.equal(w.replies.at(-1)!["swapLaptop"], true);
  assert.equal(w.replies.at(-1)!["pendingEpoch"], 7);
  w.update({ seq: 3, ack: true });
  assert.equal(w.replies.at(-1)!["type"], "alive");
  assert.equal(w.replies.at(-1)!["durationMs"], 2);
});
