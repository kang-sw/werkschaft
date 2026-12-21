// Worker bootstrap of the companion state-machine sandbox.
//
// build.mjs bundles this file (with the built-in engine) into a classic-script
// string the bridge iframe starts as a blob: Worker. It runs inside the
// bridge's opaque origin, so self.origin is "null" and origin-bound storage is
// gone.
//
// Order matters: everything the wrapper itself needs (its reply port, the
// clock, structured clone, blob URLs, the message listener) is captured
// first; then the network, timer, nested-worker, channel and storage globals
// are neutered; only then, on "init", is the pack script imported from a
// second blob: URL. The script therefore never sees the originals. Each
// handler call is timed with the captured clock and its result is cloned
// inside the timed region, so getters on a returned object count against the
// script's budget and the posted intent is plain data.

import { createBuiltinEngine } from "./builtin.ts";
import { MEMORY_INVALID_WARNING, stampMemoryWrite } from "./memory.ts";
import { SELF_BUDGET_MS } from "./types.ts";
import type {
  BuiltinScenarioTable, HostToBridge, StateMachineContext, StateMachineContract, StateMachineEvent,
  StateMachineModule, StateMachineUpdate, UpdateContext, WorkerProbe, MemoryWrite,
} from "./types.ts";

type WorkerApi = {
  postMessage(message: unknown): void;
  addEventListener(type: "message", listener: (event: MessageEvent) => void): void;
};
type Scope = { [name: string]: unknown };

/** Globals replaced by undefined before any pack code runs. */
const NEUTERED_GLOBALS = [
  "setTimeout", "setInterval", "fetch", "XMLHttpRequest", "WebSocket", "EventSource", "importScripts", "Worker",
  "SharedWorker", "MessageChannel", "BroadcastChannel", "indexedDB", "caches", "requestAnimationFrame", "scheduler",
  "WebTransport", "WebSocketStream", "postMessage",
] as const;

/** Globals the probe reports (neutered ones plus those the opaque origin must lack). */
const PROBED_GLOBALS =[...NEUTERED_GLOBALS, "localStorage", "sessionStorage", "document", "window"] as const;

const scope = globalThis as unknown as Scope;
const api = globalThis as unknown as WorkerApi;
const post = api.postMessage.bind(api);
const listen = api.addEventListener.bind(api);
const now = performance.now.bind(performance);
const dateNow = Date.now.bind(Date);
const clone = structuredClone;
// Captured before any pack code runs, so a script cannot suppress the warning.
const workerConsole = (globalThis as unknown as { console?: { warn?: unknown } }).console;
const warnInvalidMemory: ((message: string) => void) | null =
  typeof workerConsole?.warn === "function"
    ? (workerConsole.warn as (message: string) => void).bind(workerConsole)
    : null;
const createUrl = URL.createObjectURL;
const BlobCtor = Blob;
const load = (url: string): Promise<{ [name: string]: unknown }> => import(url);

for (const name of NEUTERED_GLOBALS) {
  try {
    Object.defineProperty(scope, name, { value: undefined, writable: false, configurable: false, enumerable: false });
  } catch {
    try {
      scope[name] = undefined;
    } catch {
      // The probe reports whatever stayed reachable.
    }
  }
}

let generationId = 0;
let memoryWarned = false;
let module: StateMachineModule | null = null;
let updateFn: StateMachineUpdate | null = null;
let builtin: StateMachineModule | null = null;
let maxDurationSinceAck = 0;

function message(err: unknown): string {
  try {
    if (err instanceof Error) return (err.name ? err.name + ": " : "") + err.message;
    return String(err);
  } catch {
    return "unreadable error";
  }
}

function probe(): WorkerProbe {
  const globals: { [name: string]: string } = {};
  for (const name of PROBED_GLOBALS) {
    try {
      globals[name] = typeof scope[name];
    } catch {
      globals[name] = "throws";
    }
  }
  return { origin: String(scope["origin"]), globals };
}

/**
 * Replay-only: replace this Worker realm's Math.random with a mulberry32
 * PRNG seeded by the host's init rngSeed. The host sends a seed only for an
 * isolated layered replay (a fresh, dedicated Worker), so live workers and
 * the main thread keep the native random untouched. Installed immediately
 * before the pack script loads, so pack top-level draws and every later
 * update draw in this realm follow the one seeded sequence.
 */
function installSeededRandom(seed: number): void {
  let state = seed >>> 0;
  const imul = Math.imul;
  const random = (): number => {
    state = (state + 0x6d2b79f5) >>> 0;
    let t = state;
    t = imul(t ^ (t >>> 15), t | 1);
    t ^= t + imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
  try {
    Math.random = random;
  } catch {
    // A realm that refuses the override keeps its native random rather
    // than failing init; replay determinism is best-effort there.
  }
}

async function init(msg: Extract<HostToBridge, { type: "init" }>): Promise<void> {
  generationId = msg.generationId;
  memoryWarned = false;
  maxDurationSinceAck = 0;
  // The script's init window starts now: startup up to here is the host's.
  post({ type: "booted", generationId });
  const started = now();
  const engine = createBuiltinEngine(msg.builtinScenarios ?? ({} as BuiltinScenarioTable));
  builtin = { onEvent: (event, ctx) => engine.onEvent(event, ctx), tick: (dtMs, ctx) => engine.tick(dtMs, ctx) };
  try {
    let contract: StateMachineContract = "legacy";
    if (!msg.scriptText) {
      module = engine;
      updateFn = null;
    } else {
      if (typeof msg.rngSeed === "number" && Number.isFinite(msg.rngSeed)) installSeededRandom(msg.rngSeed);
      const url = createUrl(new BlobCtor([msg.scriptText], { type: "text/javascript" }));
      const exports = await load(url);
      const update = exports["update"], onEvent = exports["onEvent"], tick = exports["tick"];
      if (typeof update === "function") {
        updateFn = update as StateMachineUpdate;
        module = null;
        contract = "update";
      } else if (typeof onEvent === "function" || typeof tick === "function") {
        updateFn = null;
        module = {
          onEvent: typeof onEvent === "function" ? onEvent as StateMachineModule["onEvent"] : () => null,
          tick: typeof tick === "function" ? tick as StateMachineModule["tick"] : () => null,
        };
      } else {
        throw new Error("the script exports neither update, onEvent nor tick");
      }
    }
    post({ type: "ready", generationId, ok: true, durationMs: now() - started, contract });
  } catch (err) {
    module = null;
    updateFn = null;
    post({ type: "ready", generationId, ok: false, error: message(err), durationMs: now() - started });
  }
}

function callUpdate(msg: Extract<HostToBridge, { type: "update" }>): void {
  if (!updateFn) return;
  let swapRequested = false;
  // Last valid setMemory call in the tick wins; an invalid call is
  // warn-dropped (constant warning, once per generation, no strike) and
  // leaves any earlier valid call pending. Stamping here checks both the
  // write envelope and the host-stamped snapshot size with a representative
  // current timestamp; only the write is relayed and the host restamps.
  let hasMemory = false;
  let memoryPayload: MemoryWrite | null = null;
  const setMemory = (payload: unknown): void => {
    if (payload === null) {
      hasMemory = true;
      memoryPayload = null;
      return;
    }
    const stamped = stampMemoryWrite(payload, dateNow());
    if (!stamped) {
      if (!memoryWarned) {
        memoryWarned = true;
        try {
          warnInvalidMemory?.(MEMORY_INVALID_WARNING);
        } catch {
          // A failing console must not affect the tick.
        }
      }
      return;
    }
    hasMemory = true;
    memoryPayload = stamped.write;
  };
  const viewObj: { [key: string]: unknown } = { ...msg.ctx, swapLaptop: () => { swapRequested = true; }, setMemory };
  delete viewObj["builtin"];
  const view = viewObj as unknown as UpdateContext;
  let cloned: unknown = undefined;
  let hasState = false;
  let error: string | undefined;
  let protocolError: string | undefined;
  const started = now();
  try {
    const raw = updateFn(msg.dtMs, msg.events, view);
    if (raw !== undefined && raw !== null) {
      try {
        cloned = clone(raw);
        hasState = true;
      } catch (err) {
        protocolError = "the returned state is not structured-cloneable (" + message(err) + ")";
      }
    }
  } catch (err) {
    error = message(err);
  }
  const durationMs = Math.max(0, now() - started);
  if (durationMs > maxDurationSinceAck) maxDurationSinceAck = durationMs;
  const clean = error === undefined && protocolError === undefined;
  const swap = clean && swapRequested;
  const overBudget = durationMs > SELF_BUDGET_MS;
  if (error !== undefined || protocolError !== undefined || hasState || overBudget || swap || (clean && hasMemory)) {
    if (msg.ack) maxDurationSinceAck = 0;
    const reply: { [key: string]: unknown } = {
      type: "update-result", generationId, seq: msg.seq, durationMs,
    };
    if (hasState && protocolError === undefined) reply["state"] = cloned;
    if (error !== undefined) reply["error"] = error;
    if (protocolError !== undefined) reply["protocolError"] = protocolError;
    if (swap) {
      reply["swapLaptop"] = true;
      if (typeof msg.pendingEpoch === "number" && Number.isFinite(msg.pendingEpoch)) {
        reply["pendingEpoch"] = msg.pendingEpoch;
      }
    }
    // Memory commits only on a clean, in-budget return: never on error,
    // protocol-error, or over-budget (strike) paths.
    if (clean && !overBudget && hasMemory) reply["memory"] = memoryPayload;
    post(reply);
    return;
  }
  if (msg.ack) {
    const longest = maxDurationSinceAck;
    maxDurationSinceAck = 0;
    post({ type: "alive", generationId, seq: msg.seq, durationMs: longest });
  }
}

function call(seq: number, run: (mod: StateMachineModule, ctx: StateMachineContext) => unknown, ctx: StateMachineContext): void {
  if (!module) {
    post({ type: "result", generationId, seq, intent: null, durationMs: 0, error: "the state machine is not loaded" });
    return;
  }
  const view = { ...ctx, builtin: builtin ?? undefined } as StateMachineContext;
  let intent: unknown = null, error: string | undefined, protocolError: string | undefined;
  const started = now();
  try {
    const raw = run(module, view);
    try {
      intent = clone(raw);
    } catch (err) {
      protocolError = "the returned intent is not structured-cloneable (" + message(err) + ")";
    }
  } catch (err) {
    error = message(err);
  }
  const durationMs = now() - started;
  const reply: { [key: string]: unknown } = { type: "result", generationId, seq, intent: protocolError ? null : intent, durationMs };
  if (error !== undefined) reply["error"] = error;
  if (protocolError !== undefined) reply["protocolError"] = protocolError;
  post(reply);
}

listen("message", (event: MessageEvent) => {
  // A script can dispatch synthetic MessageEvents on self; only the bridge's
  // real messages are trusted.
  if (!event.isTrusted) return;
  const msg = event.data as HostToBridge;
  if (!msg || typeof msg !== "object") return;
  switch (msg.type) {
    case "init":
      if (module === null && updateFn === null && generationId === 0) void init(msg);
      return;
    case "event":
      if (msg.generationId === generationId) {
        const ev: StateMachineEvent = msg.event;
        call(msg.seq, (mod, ctx) => mod.onEvent(ev, ctx), msg.ctx);
      }
      return;
    case "tick":
      if (msg.generationId === generationId) {
        const dt = msg.dtMs;
        call(msg.seq, (mod, ctx) => mod.tick(dt, ctx), msg.ctx);
      }
      return;
    case "update":
      if (msg.generationId === generationId) callUpdate(msg);
      return;
    case "probe":
      if (msg.generationId === generationId) post({ type: "probe", generationId, seq: msg.seq, probe: probe() });
      return;
    default:
      return;
  }
});
