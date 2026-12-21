import { test } from "node:test";
import assert from "node:assert/strict";
import vm from "node:vm";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { buildSync } from "esbuild";
import { buildContext } from "./dto.ts";
import { REPLAY_RNG_SEED, REPLAY_UTC_MS } from "../companion-rig-studio-author/layered-replay-session.ts";

// Regression (I-1): the promoted default pack draws Math.random() for its
// idle-beat timing (between(15000, 27000) at restore, chooseBeat picks), so
// an isolated layered replay that left the Worker random unseeded produced
// a different capture on every run. The replay host now forwards
// REPLAY_RNG_SEED in the init message and worker-main installs a seeded
// PRNG in the Worker realm before loading the pack; live loads send no
// seed and keep the native random. This harness bundles the real
// worker-main and evaluates the real promoted default-pack script in the
// same vm realm, then steps the replay's 50 ms grid to 28 s.

const directory = fileURLToPath(new URL(".", import.meta.url));
const workerSource = readFileSync(new URL("./worker-main.ts", import.meta.url), "utf8")
  .replace("=> import(url)", "=> Promise.resolve((globalThis as unknown as { __exports: { [key: string]: unknown } }).__exports)");
const bundled = buildSync({ stdin: { contents: workerSource, resolveDir: directory, loader: "ts" },
  bundle: true, platform: "browser", format: "iife", write: false }).outputFiles[0]!.text;
const assets = new URL("../../../../internal/wsdashboard/assets/", import.meta.url);
const scriptText = readFileSync(new URL("companion/default-pack/state-machine.js", assets), "utf8");

type Rec = { [key: string]: unknown };

/** Independent mulberry32 expectation for the worker's seeded Math.random. */
function seededSequence(seed: number, count: number): number[] {
  let state = seed >>> 0;
  const out: number[] = [];
  for (let i = 0; i < count; i++) {
    state = (state + 0x6d2b79f5) >>> 0;
    let t = state;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    out.push(((t ^ (t >>> 14)) >>> 0) / 4294967296);
  }
  return out;
}

function ctxAt(tMs: number) {
  return buildContext({
    lead: { phase: "idle" }, brain: { phase: "idle" },
    ui: { clockMs: REPLAY_UTC_MS + tMs, utcClock: true },
    catalog: { clips: ["idle", "idle_relaxed", "laptop_work", "laptop_thinking", "phone_browse"], expressions: [], gestures: [] },
  });
}

async function makeWorker(opts: { rngSeed?: number } = {}) {
  let clock = 0;
  let listener: ((event: unknown) => void) | undefined;
  const replies: Rec[] = [];
  const sandbox: Rec = {
    __exports: {},
    postMessage: (reply: Rec) => replies.push(structuredClone(reply) as Rec),
    console: { warn: () => {}, error: () => {}, log: () => {}, debug: () => {} },
    addEventListener: (_type: string, fn: (event: unknown) => void) => { listener = fn; },
    performance: { now: () => clock }, structuredClone,
    URL: { createObjectURL: () => "blob:test" }, Blob, TextEncoder, origin: "null",
  };
  const context = vm.createContext(sandbox);
  // Evaluate the actual promoted pack in this realm. Its top level draws no
  // Math.random (the first between() runs inside the first update), so the
  // seeded sequence still starts at the seed when worker-main installs it.
  const update = vm.runInContext(
    scriptText.replace(/^export function update/m, "function update") + "\n;update", context) as unknown;
  sandbox["__exports"] = { update };
  vm.runInContext(bundled, context);
  const send = (data: unknown) => listener!({ isTrusted: true, data });
  send({
    type: "init", generationId: 1, scriptText, builtinScenarios: {}, initialCtx: ctxAt(0),
    ...(opts.rngSeed !== undefined ? { rngSeed: opts.rngSeed } : {}),
  });
  for (let i = 0; i < 50 && !replies.some(r => r["type"] === "ready"); i++) await Promise.resolve();
  const ready = replies.find(r => r["type"] === "ready");
  assert.equal(ready?.["ok"], true, "worker init ready: " + JSON.stringify(replies));
  const probeRandom = (): number[] =>
    Array.from(vm.runInContext("[Math.random(), Math.random(), Math.random()]", context) as Iterable<number>);
  return { replies, send, context, probeRandom, setClock: (ms: number) => { clock = ms; } };
}

/** One daytime no-input replay run on the 50 ms grid: t=0 (dt 0) then 50 ms steps to 28 s. */
async function runDefaultPackTimeline(rngSeed?: number): Promise<unknown[]> {
  const w = await makeWorker(rngSeed !== undefined ? { rngSeed } : {});
  const states: unknown[] = [];
  let seq = 0;
  let current: unknown = null;
  const step = (tMs: number, dtMs: number) => {
    w.setClock(tMs);
    const mySeq = ++seq;
    w.send({ type: "update", generationId: 1, seq: mySeq, dtMs, events: [], ctx: ctxAt(tMs), ack: false });
    // A hold (no reply for this seq) leaves the mixer state unchanged.
    const reply = w.replies.find(r => r["type"] === "update-result" && r["seq"] === mySeq);
    if (reply) {
      assert.equal(reply["error"], undefined, "update at " + tMs + "ms: " + String(reply["error"]));
      if ("state" in reply) current = reply["state"] ?? null;
    }
    states.push(current);
  };
  step(0, 0);
  for (let t = 50; t <= 28_000; t += 50) step(t, 50);
  return states;
}

function clipsAt(state: unknown): string[] {
  const rec = state as { base?: { clip?: string } | null; overlays?: { clip?: string }[] } | null;
  if (!rec || typeof rec !== "object") return [];
  const clips: string[] = [];
  if (rec.base?.clip) clips.push(rec.base.clip);
  for (const overlay of rec.overlays ?? []) if (overlay.clip) clips.push(overlay.clip);
  return clips;
}

test("seeded replay of the promoted default pack is deterministic past the idle-beat window", async () => {
  const hostRandom = Math.random;
  const first = await runDefaultPackTimeline(REPLAY_RNG_SEED);
  const second = await runDefaultPackTimeline(REPLAY_RNG_SEED);
  assert.equal(Math.random, hostRandom, "the seeded worker never touches the main-thread Math.random");
  assert.equal(first.length, 561, "t=0 plus 560 50ms steps to 28s");
  assert.deepEqual(second, first, "repeated seeded replay runs produce identical timelines");
  // The sampled capture instants from the finding (0s, 16s) and the horizon end.
  assert.deepEqual(clipsAt(second[320]), clipsAt(first[320]), "identical clips at 16s");
  assert.deepEqual(clipsAt(second[560]), clipsAt(first[560]), "identical clips at 28s");
  // The run must actually exercise the random idle window (15-27s): some
  // post-15s sample carries a beat/gesture beyond the resting base clips.
  const resting = new Set(["idle", "idle_relaxed", "laptop_work", "laptop_thinking", "phone_browse"]);
  const beatSeen = first.slice(300).some(state => clipsAt(state).some(clip => !resting.has(clip)));
  assert.ok(beatSeen, "a non-resting beat clip appears after 15s: " + JSON.stringify(first.slice(300).map(clipsAt).filter(c => c.some(x => !resting.has(x))).slice(0, 3)));
});

test("worker installs the seeded PRNG only when the init carries rngSeed", async () => {
  const seeded = await makeWorker({ rngSeed: REPLAY_RNG_SEED });
  assert.deepEqual(seeded.probeRandom(), seededSequence(REPLAY_RNG_SEED, 3),
    "seeded worker Math.random follows mulberry32(REPLAY_RNG_SEED) from the first draw");
  const live = await makeWorker();
  assert.notDeepEqual(live.probeRandom(), seededSequence(REPLAY_RNG_SEED, 3),
    "an unseeded (live) worker is not locked to the replay seed");
});
