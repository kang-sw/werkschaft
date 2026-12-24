// Rig Studio state-machine session catalog, types, constants, built-in
// engine adapter, and stateless script HTTP helpers. Split from sm-session.ts
// to keep both modules acyclic and under 30 KiB; sm-session.ts explicitly
// re-exports the public symbols only.

import type { LayeredMixerState } from "../companion-clip-v2/layered-mixer.ts";
import { buildContext, sanitizeEvent } from "../companion-state-machine/dto.ts";
import { createBuiltinEngine } from "../companion-state-machine/builtin.ts";
import { scriptCatalog } from "../companion-state-machine/catalog.ts";
import type { SandboxHost, SandboxResult, SandboxState } from "../companion-state-machine/host.ts";
import type {
  BuiltinScenarioTable, CompanionIntent, MixerState, MixerUpdate, StateMachineContext, StateMachineContract,
} from "../companion-state-machine/types.ts";
import type { SequenceReport, SequenceStep, SimEngine } from "./sm-smoke.ts";
import type { SimPreset, SimReason } from "./sm-presets.ts";
import type { IntentPlayer } from "./sm-stage-player.ts";
import type { SimReplayEngine, SimReplaySource } from "./layered-replay-session.ts";

export type Rec = { [key: string]: unknown };

export const STATE_MACHINE_CHANNEL = "ws-companion-state-machine";
export const REFERENCE_URL = "/api/companion/state-machine/reference.js";
export const VALIDATION_URL = "/api/companion/studio/state-machine-validation";
export const SIM_LOG_MAX = 200;
/** Script reads that follow a 409 X-Companion-Current-Rev before giving up. */
export const SCRIPT_FETCH_ATTEMPTS = 3;

export type SimCatalog = StateMachineContext["catalog"];

/** Shared layered mixer preview sink used by update-contract scripts and row replays. */
export type SimMixer = {
  setMixerState(state: MixerState): void;
  stop(): void;
  active(): boolean;
  mixerState(): LayeredMixerState | null;
};

export type SimDeps = {
  fetch(url: string, init?: RequestInit): Promise<Response>;
  createHost(): SandboxHost;
  /** Posts to the docked stage's BroadcastChannel. */
  broadcast(message: { type: "script"; packId: string; etag: string }): void;
  /** Wall clock (epoch ms) for ctx.ui.clockMs and event atMs. */
  now(): number;
  /** The built-in scenario table (window.WsCompanionBuiltins.scenarios). */
  builtins(): BuiltinScenarioTable;
  catalogOf(manifest: Rec, table: BuiltinScenarioTable): SimCatalog;
  /** Plays legacy intents on the 3D stage through the shared mixer; absent, only reports them. */
  player?: Pick<IntentPlayer, "play" | "stop"> & Partial<Pick<IntentPlayer, "hold">>;
  /** Applies declarative MixerStates to the shared layered mixer preview; absent, only reports them. */
  mixer?: SimMixer;
  cue?(presetId: string, pack: SimPack, updateActive: boolean): void;
  clearSpawns?(): void;
};

/** What is playing on the stage: one intent, a sequence walk, or a live update script. */
export type SimSkip = { row: number | null; count: number };

export type SimPlayback = { mode: "idle" | "intent" | "sequence" | "update"; row: number | null; step: number; total: number };

/**
 * liveRev reads the workspace's current pack rev (clip saves and clip-v2 SSE
 * advance it without telling the session); rev is the fallback.
 */
export type SimPack = { id: string; rev: string; manifest: Rec; editable: boolean; liveRev?: () => string };

export type SimLogKind = "info" | "intent" | "warning" | "error" | "fallback";
/** text is an i18n key with args, or literal text (args empty, literal true). */
export type SimLogEntry = { kind: SimLogKind; key: string; args: string[]; literal?: boolean; at: number };

export type SimLast = {
  source: string;
  intent: SandboxResult["intent"];
  mixer?: MixerUpdate | null;
  durationMs: number;
  warnings: string[];
  fallback: boolean;
};

export type SimView = {
  pack: SimPack | null;
  /** null while unknown (loading or the fetch failed). */
  hasScript: boolean | null;
  etag: string;
  /** The sandbox host's state; idle while the built-in engine answers alone (hasScript false). */
  state: SandboxState;
  /** Active script contract ("update" | "legacy"), or null when idle / builtin / fallen back. */
  contract: StateMachineContract | null;
  pendingLaptopSwap: boolean;
  log: SimLogEntry[];
  last: SimLast | null;
  rejection: SimReason | null;
  sequence: SequenceReport | null;
  playback: SimPlayback;
  /** Intents (row null: the last preset or custom event) with beats that named no playable clip. */
  skips: SimSkip[];
  busy: boolean;
  /** The ctx the next call sees, after buildContext. */
  ctx: StateMachineContext;
};

export { REPLAY_RNG_SEED, REPLAY_UTC_MS } from "./layered-replay-session.ts";
export type { SimReplayEngine, SimReplaySource } from "./layered-replay-session.ts";

export type SimSession = {
  pack(info: SimPack | null): Promise<void>;
  /** SSE state-machine-updated: hot-swap to etag, smoke it, report it, tell the stage. */
  scriptUpdated(etag: string): Promise<void>;
  /** SSE state-machine-error; etag is the pack revision it carried (the next PUT's If-Match). */
  scriptError(message: string, etag?: string): void;
  startFromBuiltin(): Promise<void>;
  preset(preset: SimPreset): Promise<void>;
  custom(text: string): Promise<void>;
  retry(): Promise<void>;
  /**
   * Resets the engine to a clean state, dry-runs steps, then walks the rows
   * that produced an intent on the stage (not awaited: the report resolves first).
   */
  sequence(steps?: readonly SequenceStep[]): Promise<SequenceReport | null>;
  /** Replays one sequence row's intent or mixer state on the stage; false when none. */
  playRow(index: number): boolean;
  /** Cancels whatever the simulator is playing on the stage and pauses live update ticks. */
  stopPlayback(): void;
  /** Mode D panel visibility: enables the live 20 Hz update ticker only while active. */
  setActive(on: boolean): void;
  /** Forwards a clip mark fired by the simulator's layered mixer into its script contract (4/frame, 16/sec bounded). */
  clipMark(name: string, clipKey: string, timeSec: number, frameToken?: number): void;
  /** Surfaces a layered mixer diagnostic (spawn fallback, budget, VRMA suspend) in the simulator log. */
  mixerDiagnostic(message: string): void;
  /** Cloned snapshot of the loaded source for isolated replay (reset baseCtx, catalog separate; mutating it never touches live sim), or null while busy/loading/unavailable/stale. */
  replaySource(): SimReplaySource | null;
  /** O(1) staleness predicate for a captured source: captures generation/pack/rev/loaded-etag once (no cloning); false when any moves, on disposal, or if the source was never current. */
  replaySourceCurrent(source: SimReplaySource): () => boolean;
  /** Fresh replay engine from the given source snapshot (default: replaySource()): a new sandbox host with NO memory sink (the Studio factory wiring) seeded with the reset context at the fixed replay UTC clock, or a fresh builtin engine; null when unavailable, fallen back, or aborted. `signal` aborts a stalled initial load promptly, disposing the fresh host exactly once. */
  createReplayEngine(options?: { source?: SimReplaySource | null; signal?: AbortSignal }): Promise<SimReplayEngine | null>;
  /** Holds live execution for replay without resetting it: pauses the update ticker, gates queued session work, fences late update/diagnostic/continuation writes, and holds the legacy player (beat timers pause with their remaining time). The live playback generation, playback state and prior ticker-paused desire are preserved (no playGen bump, no reset), so in-progress intents and queued playback continue on resume. Returns an idempotent resume restoring exactly that prior paused desire. */
  holdForReplay(): () => void;
  view(): SimView;
  onChange(listener: (view: SimView) => void): () => void;
  dispose(): void;
};

/**
 * The intent catalog through the stage's own builder (scriptCatalog): the
 * pack's clip-v2 keys, its expression map, and the scenario table's names.
 */
export function studioCatalog(clipCatalog: unknown, manifest: Rec, table: BuiltinScenarioTable): SimCatalog {
  const map = manifest["expressionMap"];
  return scriptCatalog({ clipCatalog, stickers: manifest["stickers"], expressions: map !== null && typeof map === "object" ? Object.keys(map) : [] }, table);
}

export function errorText(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

/**
 * The built-in engine alone, for a pack without state-machine.js: the same
 * scenario table the docked stage's classic runner plays, called in-page
 * (it is Werkschaft's own code, so no sandbox), behind the host's interface.
 */
export function builtinSimEngine(table: BuiltinScenarioTable, packId: string, etag: string): SimEngine {
  const engine = createBuiltinEngine(table);
  const run = (fn: () => CompanionIntent | null): SandboxResult => {
    const started = performance.now();
    try {
      return { intent: fn(), durationMs: performance.now() - started, warnings: [], fallback: false };
    } catch (error) {
      return { intent: null, durationMs: performance.now() - started, warnings: ["the built-in engine threw: " + errorText(error)], fallback: false };
    }
  };
  return {
    state: () => ({ status: "active", packId, etag, generationId: 0 }),
    onDiagnostic: () => () => undefined,
    contract: () => "legacy",
    async onEvent(event, ctx) {
      const clean = sanitizeEvent(event);
      if (!clean) return { intent: null, durationMs: 0, warnings: ["the event was rejected by the allowlist"], fallback: false };
      return run(() => engine.onEvent(clean, buildContext(ctx)));
    },
    async tick(dtMs, ctx) {
      return run(() => engine.tick(dtMs, buildContext(ctx)));
    },
  };
}

export async function responseError(response: Response): Promise<string> {
  try {
    const data = await response.json() as Rec;
    if (typeof data["error"] === "string" && data["error"]) return data["error"] + " (HTTP " + response.status + ")";
  } catch {
    // Not JSON; the status says enough.
  }
  return "HTTP " + response.status;
}

export const IDLE_PLAYBACK: SimPlayback = { mode: "idle", row: null, step: 0, total: 0 };

export function packURL(id: string): string {
  return "/api/companion/packs/" + encodeURIComponent(id);
}

/**
 * The script served at revision etag, with the rev and digest actually
 * served: text "" when the pack has none, null when the revision is gone.
 */
export async function fetchScript(
  fetchFn: SimDeps["fetch"],
  id: string,
  etag: string,
): Promise<{ text: string; rev: string; digest: string } | null> {
  let want = etag;
  for (let attempt = 0; attempt < SCRIPT_FETCH_ATTEMPTS; attempt++) {
    const response = await fetchFn(packURL(id) + "/state-machine?rev=" + encodeURIComponent(want), {
      credentials: "same-origin", cache: "no-store",
    });
    if (response.status === 404) return { text: "", rev: want, digest: "" };
    if (response.status === 409) {
      const next = response.headers.get("X-Companion-Current-Rev") ?? "";
      if (!next || next === want) return null;
      want = next;
      continue;
    }
    if (!response.ok) throw new Error(await responseError(response));
    return { text: await response.text(), rev: want, digest: response.headers.get("X-Companion-Script-Digest") ?? "" };
  }
  return null;
}
