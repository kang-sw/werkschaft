// Rig Studio state-machine session: the Event Simulator's controller and the
// hot-reload path for a pack's state-machine.js.
//
// One sandbox host per Studio page runs the opened pack's script (or the
// built-in engine alone when the pack has none), supporting both declarative
// 20 Hz `update` scripts and legacy `onEvent`/`tick` scripts through the
// shared layered clip mixer. Everything outside the session (fetch, host,
// channel, clock, built-in table, mixer/player) is injected for pure tests.

import type { LayeredMixerState } from "../companion-clip-v2/layered-mixer.ts";
import { buildContext, sanitizeEvent } from "../companion-state-machine/dto.ts";
import { createBuiltinEngine, mergeScenarioTable } from "../companion-state-machine/builtin.ts";
import { scriptCatalog } from "../companion-state-machine/catalog.ts";
import { createLiveSignals } from "../companion-state-machine/live-signals.ts";
import type { SandboxDiagnostic, SandboxHost, SandboxResult, SandboxState } from "../companion-state-machine/host.ts";
import type {
  BuiltinScenarioTable, CompanionIntent, MixerState, MixerUpdate, StateMachineContext, StateMachineContract,
} from "../companion-state-machine/types.ts";
import {
  mergeCtx, runSequence, SMOKE_CLOCK_MS, SMOKE_SEQUENCE, summarizeIntent, summarizeMixerUpdate, validationPayload,
} from "./sm-smoke.ts";
import type { CtxPatch, SequenceReport, SequenceStep, SimEngine } from "./sm-smoke.ts";
import { clockAtHour, parseCustomEvent, presetEvent, SIM_TICK_MS } from "./sm-presets.ts";
import type { SimPreset, SimReason } from "./sm-presets.ts";
import type { IntentPlayer } from "./sm-stage-player.ts";
import {
  cloneReplayCatalog, cloneScenarioTable, freshCtx, loadReplayHostEngine, resetReplayBaseCtx, studioNotifications,
} from "./layered-replay-session.ts";
import type { SimReplayEngine, SimReplaySource } from "./layered-replay-session.ts";

type Rec = { [key: string]: unknown };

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

function errorText(error: unknown): string {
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

async function responseError(response: Response): Promise<string> {
  try {
    const data = await response.json() as Rec;
    if (typeof data["error"] === "string" && data["error"]) return data["error"] + " (HTTP " + response.status + ")";
  } catch {
    // Not JSON; the status says enough.
  }
  return "HTTP " + response.status;
}

const IDLE_PLAYBACK: SimPlayback = { mode: "idle", row: null, step: 0, total: 0 };

export function createSimSession(deps: SimDeps): SimSession {
  let host: SandboxHost | null = null;
  let stopTicker: (() => void) | null = null;
  let unsubMixer: (() => void) | null = null;
  let unsubSwap: (() => void) | null = null;
  /** Set instead of a loaded host while the pack has no script. */
  let builtin: SimEngine | null = null;
  let pack: SimPack | null = null;
  let table: BuiltinScenarioTable = {};
  let catalog: SimCatalog = { clips: [], expressions: [], gestures: [] };
  let hasScript: boolean | null = null;
  /** The revision the loaded script was served at. */
  let loadedEtag = "";
  /** Text of the currently loaded script ("" for builtin); replay source stash. */
  let loadedScript = "";
  /** The announced revision the last load settled (loadedEtag may be newer after a followed 409). */
  let settledEtag = "";
  let wantedEtag = "";
  let generation = 0;
  let sim: Rec = freshCtx();
  let clockOverride: number | null = null;
  let pendingLaptopSwap = false;
  let pendingSwapEpoch = 0;
  let panelActive = false;
  let log: SimLogEntry[] = [];
  let last: SimLast | null = null;
  let rejection: SimReason | null = null;
  let sequenceReport: SequenceReport | null = null;
  let playback: SimPlayback = { ...IDLE_PLAYBACK };
  let playGen = 0;
  let skips: SimSkip[] = [];
  let busy = 0;
  let fallbackMarkFrame = 0;
  let replayHolds = 0;
  /** Dry-run sections (smoke/sequence validation) suppress live writes; replay holds overlay them instead of replacing the flag. */
  let dryCount = 0;
  /** The ticker-paused desire session commands intend outside dry/hold overlays (a stopped host stays paused across a hold even while the panel is active). */
  let desiredPaused = true;
  let replayGate: Promise<void> | null = null;
  let replayGateOpen: (() => void) | null = null;
  let work: Promise<unknown> = Promise.resolve();
  const listeners = new Set<(view: SimView) => void>();

  /** Dry sections plus replay holds suppress live writes (mixer updates, swaps, marks). */
  function isDry(): boolean { return dryCount > 0 || replayHolds > 0; }

  function decDry(): void { dryCount = Math.max(0, dryCount - 1); }

  /** Records the intended ticker-paused desire and applies it under any dry/hold overlay. */
  function applyPaused(paused: boolean): void {
    desiredPaused = paused;
    try { host?.setPaused(paused || isDry()); } catch { /* the recorded desire still drives resume */ }
  }

  /** Waits out any replay hold; continuations of live work await this before writing live state. */
  async function fenceReplay(): Promise<void> {
    while (replayHolds > 0 && replayGate) await replayGate;
  }

  function newMarkSignals() {
    return createLiveSignals(event => {
      if (!host) return;
      const queued = host.contract() === "update" ? host.queueEvent(event) : true;
      if (host.contract() !== "update") {
        const gen = generation;
        void queue(async () => {
          if (gen !== generation || !panelActive || isDry()) return;
          await call("clip:mark", playGen, (h, ctx) => h.onEvent(event, ctx));
        });
      }
      if (queued) {
        const p = event.payload as { clip: string; mark: string; timeSec: number };
        noteText("info", "clip:mark " + p.clip + ":" + p.mark + " @" + p.timeSec.toFixed(2) + "s");
        changed();
      }
    }, deps.now);
  }
  let markSignals = newMarkSignals();

  function rawCtx(): Rec {
    const ui = { ...(sim["ui"] as Rec), clockMs: clockOverride ?? deps.now() };
    return { ...sim, ui, catalog, pendingLaptopSwap };
  }

  function view(): SimView {
    return {
      pack, hasScript, etag: loadedEtag, state: host?.state() ?? { status: "idle" },
      contract: host?.contract() ?? null, pendingLaptopSwap,
      log: [...log], last, rejection, sequence: sequenceReport,
      playback: { ...playback }, skips: skips.map(skip => ({ ...skip })),
      busy: busy > 0, ctx: buildContext(rawCtx()),
    };
  }

  function isUpdateHost(): boolean {
    return host !== null && host.contract() === "update";
  }

  /** Cancels stage playback, pauses live update ticks, and clears playback state. */
  function cancelPlayback(handBack = true): void {
    playGen++;
    if (handBack) {
      applyPaused(true);
      deps.player?.stop();
      deps.mixer?.stop();
      deps.clearSpawns?.();
    }
    if (playback.mode !== "idle") {
      playback = { ...IDLE_PLAYBACK };
      changed();
    }
  }

  function playIntent(intent: CompanionIntent, row: number | null): void {
    if (!deps.player) return;
    cancelPlayback(false);
    const gen = playGen;
    skips = skips.filter(skip => skip.row !== row);
    playback = { mode: "intent", row, step: row ?? 0, total: row === null ? 1 : sequenceReport?.rows.length ?? 1 };
    changed();
    void deps.player.play(intent).then(async outcome => {
      await fenceReplay();
      if (gen !== playGen) return;
      if (outcome.skipped > 0) skips.push({ row, count: outcome.skipped });
      playback = { ...IDLE_PLAYBACK };
      changed();
    });
  }

  /** Walks the rows that have an intent, one at a time, until done or cancelled. */
  async function playRows(report: SequenceReport, gen: number): Promise<void> {
    const player = deps.player;
    if (!player || gen !== playGen) return;
    await fenceReplay();
    if (gen !== playGen) return;
    const rows = report.rows.filter(row => row.intent);
    for (const [at, row] of rows.entries()) {
      await fenceReplay();
      if (gen !== playGen) return;
      playback = { mode: "sequence", row: row.index, step: at + 1, total: rows.length };
      changed();
      const outcome = await player.play(row.intent!, at < rows.length - 1);
      await fenceReplay();
      if (gen !== playGen) return;
      if (outcome.skipped > 0) skips.push({ row: row.index, count: outcome.skipped });
      changed();
    }
    if (gen !== playGen) return;
    playback = { ...IDLE_PLAYBACK };
    changed();
  }

  function changed(): void {
    const snapshot = view();
    for (const listener of [...listeners]) {
      try {
        listener(snapshot);
      } catch {
        // A rendering failure must not stop the session.
      }
    }
  }

  function note(kind: SimLogKind, key: string, ...args: string[]): void {
    log.push({ kind, key, args, at: deps.now() });
    if (log.length > SIM_LOG_MAX) log = log.slice(-SIM_LOG_MAX);
  }

  function noteText(kind: SimLogKind, text: string): void {
    log.push({ kind, key: text, args: [], literal: true, at: deps.now() });
    if (log.length > SIM_LOG_MAX) log = log.slice(-SIM_LOG_MAX);
  }

  function onDiagnostic(diagnostic: SandboxDiagnostic): void {
    // A diagnostic from a round trip already in flight when a replay hold
    // engages is fenced until resume, then re-evaluated against live state.
    if (replayHolds > 0) {
      const pending = diagnostic;
      void fenceReplay().then(() => onDiagnostic(pending));
      return;
    }
    if (!pack || diagnostic.packId !== pack.id) return;
    if (diagnostic.kind === "fallback") {
      deps.clearSpawns?.();
      note("fallback", "js.companion.rig_studio.author.sim.log_fallback", diagnostic.message);
      if (playback.mode === "update") {
        deps.mixer?.stop();
        playback = { ...IDLE_PLAYBACK };
      }
    }
    else if (diagnostic.kind === "strike") note("warning", "js.companion.rig_studio.author.sim.log_strike", String(diagnostic.strikes), diagnostic.message);
    else if (diagnostic.kind === "warning") noteText("warning", diagnostic.message);
    else if (diagnostic.kind === "ready") note("info", "js.companion.rig_studio.author.sim.log_ready", diagnostic.etag);
    changed();
  }

  function onMixerUpdate(update: MixerUpdate): void {
    if (isDry() || !pack || !host) return;
    const active = host.isUpdateActive();
    if ("fallback" in update || !active) {
      last = { source: "update", intent: null, mixer: update, durationMs: 0, warnings: [], fallback: true };
      deps.mixer?.stop();
      deps.clearSpawns?.();
      if (playback.mode === "update") playback = { ...IDLE_PLAYBACK };
      note("fallback", "js.companion.rig_studio.author.sim.log_fallback", "reversible fallback");
      changed();
      return;
    }
    last = { source: "update", intent: null, mixer: update, durationMs: 0, warnings: [], fallback: false };
    deps.mixer?.setMixerState(update);
    playback = { mode: "update", row: null, step: 0, total: 0 };
    noteText("intent", "update: " + summarizeMixerUpdate(update));
    changed();
  }

  function onSwapLaptop(epoch: number): void {
    if (isDry() || !pack) return;
    pendingLaptopSwap = false;
    sim["pendingLaptopSwap"] = false;
    noteText("info", "swapLaptop (epoch " + epoch + ")");
    changed();
  }

  function ensureHost(): SandboxHost {
    if (!host) {
      host = deps.createHost();
      host.onDiagnostic(onDiagnostic);
      unsubMixer = host.onMixerState(onMixerUpdate);
      unsubSwap = host.onSwapLaptop(onSwapLaptop);
      applyPaused(!panelActive);
      stopTicker = host.startUpdateTicker(rawCtx, undefined, () => (pendingLaptopSwap ? pendingSwapEpoch : undefined));
    }
    return host;
  }

  function dropHost(): void {
    stopTicker?.(); stopTicker = null;
    unsubMixer?.(); unsubMixer = null;
    unsubSwap?.(); unsubSwap = null;
    host?.dispose();
    host = null;
  }

  /** The engine calls run against: the built-in engine, or the loaded sandbox host. */
  function engine(): SimEngine | null {
    return builtin ?? host;
  }

  function replaySource(): SimReplaySource | null {
    // Busy queued work (a load/smoke still running), an unknown or still-
    // loading script, a non-active host, or a loaded revision that no
    // longer matches the pack revision all mean the snapshot would be
    // stale or half-loaded; replay fails cleanly on null instead.
    if (!pack || busy > 0 || hasScript === null) return null;
    if (!loadedEtag || loadedEtag !== pack.rev) return null;
    const common = { packId: pack.id, etag: loadedEtag, builtinScenarios: cloneScenarioTable(table),
      catalog: cloneReplayCatalog(catalog), baseCtx: resetReplayBaseCtx(pack.manifest) };
    if (builtin) return { kind: "builtin", ...common };
    if (!host || !loadedScript || host.state().status !== "active") return null;
    return { kind: "host", scriptText: loadedScript, ...common };
  }

  function replaySourceCurrent(source: SimReplaySource): () => boolean {
    const gen = generation, currentPack = pack, rev = pack?.rev ?? "", etag = loadedEtag;
    if (!currentPack || source.packId !== currentPack.id || source.etag !== etag || etag !== rev) return () => false;
    return () => generation === gen && pack === currentPack && pack.rev === rev && loadedEtag === etag;
  }

  async function createReplayEngine(options?: { source?: SimReplaySource | null; signal?: AbortSignal }): Promise<SimReplayEngine | null> {
    const src = options && "source" in options ? options.source : replaySource();
    if (!src) return null;
    const signal = options?.signal;
    if (signal?.aborted) return null;
    if (src.kind === "builtin") {
      const eng = builtinSimEngine(src.builtinScenarios, src.packId, src.etag);
      return { ...eng, dispose: () => undefined };
    }
    // Fresh host via the Studio factory (no memory sink), seeded by
    // loadReplayHostEngine with the reset context at the replay UTC clock.
    return loadReplayHostEngine(deps.createHost, src, signal);
  }

  function holdForReplay(): () => void {
    if (replayHolds === 0) {
      replayGate = new Promise<void>(resolve => { replayGateOpen = resolve; });
    }
    replayHolds++;
    // Pause the ticker without touching the recorded desire, the playback
    // generation, or the playback state: resume restores exactly the
    // prior paused-vs-running state and in-flight intents continue.
    try { host?.setPaused(true); } catch { /* resume still restores the desire */ }
    let releasePlayer: (() => void) | undefined;
    try { releasePlayer = deps.player?.hold?.(); } catch { releasePlayer = undefined; }
    let released = false;
    return () => {
      if (released) return;
      released = true;
      try { releasePlayer?.(); } catch { /* resume is best-effort */ }
      replayHolds = Math.max(0, replayHolds - 1);
      if (replayHolds === 0) {
        const open = replayGateOpen;
        replayGate = null;
        replayGateOpen = null;
        try { host?.setPaused(desiredPaused || isDry()); } catch { /* desire remains recorded */ }
        open?.();
      }
    };
  }

  /** Serializes session work so a hot swap never interleaves with a dispatch. Work queued while a replay holds the session waits at the gate until resume. */
  function queue<T>(fn: () => Promise<T>): Promise<T> {
    busy++;
    changed();
    const gated = async () => { if (replayGate) await replayGate; return fn(); };
    const run = work.then(gated, gated);
    work = run.catch(() => undefined);
    return run.finally(() => {
      busy--;
      changed();
    });
  }

  function packURL(id: string): string {
    return "/api/companion/packs/" + encodeURIComponent(id);
  }

  /**
   * The script served at revision etag, with the rev and digest actually
   * served: text "" when the pack has none, null when the revision is gone.
   */
  async function fetchScript(id: string, etag: string): Promise<{ text: string; rev: string; digest: string } | null> {
    let want = etag;
    for (let attempt = 0; attempt < SCRIPT_FETCH_ATTEMPTS; attempt++) {
      const response = await deps.fetch(packURL(id) + "/state-machine?rev=" + encodeURIComponent(want), {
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

  async function load(gen: number, etag: string, declared = true): Promise<string | null> {
    if (!pack) return null;
    deps.clearSpawns?.();
    const id = pack.id;
    const got = declared ? await fetchScript(id, etag) : { text: "", rev: etag, digest: "" };
    if (gen !== generation || !pack || pack.id !== id) return null;
    if (got === null) {
      note("info", "js.companion.rig_studio.author.sim.log_superseded", etag);
      return null;
    }
    if (got.rev !== pack.rev) pack.rev = got.rev;
    hasScript = got.text !== "";
    loadedScript = got.text;
    if (!hasScript) {
      dropHost();
      builtin = builtinSimEngine(table, id, got.rev);
      loadedEtag = got.rev;
      settledEtag = etag;
      note("info", "js.companion.rig_studio.author.sim.log_builtin");
      return "";
    }
    builtin = null;
    const h = ensureHost();
    applyPaused(!panelActive);
    const state = await h.load({ packId: id, etag: got.rev, scriptText: got.text, builtinScenarios: table, ctx: rawCtx() });
    if (gen !== generation) return null;
    loadedEtag = got.rev;
    settledEtag = etag;
    if (state.status === "fallback") note("fallback", "js.companion.rig_studio.author.sim.log_fallback", state.reason);
    return got.digest;
  }

  async function smoke(gen: number, etag: string, digest: string): Promise<void> {
    const target = engine();
    if (!pack || !target) return;
    const id = pack.id;
    const report = await runSequence(target, SMOKE_SEQUENCE, { catalog, ui: { clockMs: SMOKE_CLOCK_MS } });
    if (gen !== generation) return;
    sequenceReport = report;
    if (report.ok) note("info", "js.companion.rig_studio.author.sim.log_smoke_ok", String(report.rows.length));
    else note("error", "js.companion.rig_studio.author.sim.log_smoke_failed", report.errors.join("; "));
    try {
      const response = await deps.fetch(VALIDATION_URL, {
        method: "POST", credentials: "same-origin", cache: "no-store",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(validationPayload(id, etag, report, digest)),
      });
      if (!response.ok) note("warning", "js.companion.rig_studio.author.sim.log_report_failed", await responseError(response));
    } catch (error) {
      note("warning", "js.companion.rig_studio.author.sim.log_report_failed", errorText(error));
    }
  }

  async function call(source: string, play: number, run: (target: SimEngine, ctx: Rec) => Promise<SandboxResult>): Promise<void> {
    const target = engine();
    if (!pack || !target) return;
    const gen = generation;
    const result = await run(target, rawCtx());
    // A result landing during a replay hold is fenced: its writes and any
    // intent playback apply only after resume, against current state.
    await fenceReplay();
    if (gen !== generation || !pack) return;
    last = { source, intent: result.intent, durationMs: result.durationMs, warnings: result.warnings, fallback: result.fallback };
    if (result.intent) {
      note("intent", "js.companion.rig_studio.author.sim.log_intent", source, result.durationMs.toFixed(2), summarizeIntent(result.intent));
      if (play === playGen && gen === generation) playIntent(result.intent, null);
    }
    else if (result.fallback) note("fallback", "js.companion.rig_studio.author.sim.log_no_opinion", source);
    for (const warning of result.warnings) noteText("warning", warning);
  }

  /** A fresh worker generation for a script, a new engine for a script-less pack. */
  async function resetEngine(): Promise<void> {
    if (!pack) return;
    if (builtin) {
      builtin = builtinSimEngine(table, pack.id, loadedEtag);
      return;
    }
    if (!host) return;
    const state = await host.retry();
    if (state.status === "fallback") note("fallback", "js.companion.rig_studio.author.sim.log_fallback", state.reason);
  }

  function patch(extra?: CtxPatch): void {
    if (extra) sim = mergeCtx(sim, extra);
    if (extra?.pendingLaptopSwap !== undefined) pendingLaptopSwap = extra.pendingLaptopSwap;
  }

  function applySessionSwitch(payload: Rec): void {
    if (payload["changed"] === true) {
      pendingLaptopSwap = true;
      pendingSwapEpoch++;
      sim["pendingLaptopSwap"] = true;
    } else if (payload["changed"] === false) {
      pendingLaptopSwap = false;
      sim["pendingLaptopSwap"] = false;
    }
  }

  function dispatchUpdateEvent(event: unknown): void {
    if (!host || !isUpdateHost()) return;
    host.queueEvent(event);
    if (panelActive && !isDry()) {
      applyPaused(false);
      playback = { mode: "update", row: null, step: 0, total: 0 };
    }
  }

  const session: SimSession = {
    pack(info) {
      cancelPlayback();
      const gen = ++generation;
      pack = info ? { ...info } : null;
      hasScript = null;
      loadedEtag = "";
      settledEtag = "";
      wantedEtag = info?.rev ?? "";
      sim = freshCtx();
      sim["notifications"] = studioNotifications(info?.manifest ?? {});
      clockOverride = null;
      pendingLaptopSwap = false;
      pendingSwapEpoch = 0;
      fallbackMarkFrame = 0;
      markSignals = newMarkSignals();
      log = [];
      last = null;
      rejection = null;
      sequenceReport = null;
      builtin = null;
      loadedScript = "";
      if (!info) {
        dropHost();
        changed();
        return Promise.resolve();
      }
      const overrides = info.manifest["scenarios"];
      table = mergeScenarioTable(deps.builtins(),
        overrides !== null && typeof overrides === "object" && !Array.isArray(overrides) ? overrides as BuiltinScenarioTable : null);
      catalog = deps.catalogOf(info.manifest, table);
      return queue(async () => {
        if (gen !== generation) return;
        try {
          await load(gen, info.rev, typeof info.manifest["stateMachine"] === "string");
        } catch (error) {
          if (gen === generation) note("error", "js.companion.rig_studio.author.sim.log_load_failed", errorText(error));
        }
      });
    },

    scriptUpdated(etag) {
      if (!pack || !etag || etag === wantedEtag && (settledEtag === etag || busy > 0)) return Promise.resolve();
      const gen = generation;
      wantedEtag = etag;
      pack.rev = etag;
      return queue(async () => {
        if (gen !== generation || !pack || wantedEtag !== etag) return;
        note("info", "js.companion.rig_studio.author.sim.log_updated", etag);
        dryCount++;
        applyPaused(true);
        try {
          const digest = await load(gen, etag);
          if (digest === null) return;
          await smoke(gen, loadedEtag, digest);
        } catch (error) {
          if (gen === generation) note("error", "js.companion.rig_studio.author.sim.log_load_failed", errorText(error));
        } finally {
          decDry();
          applyPaused(!panelActive);
        }
        if (gen === generation && pack) deps.broadcast({ type: "script", packId: pack.id, etag: loadedEtag || etag });
      });
    },

    scriptError(message, etag) {
      if (!pack) return;
      if (etag) pack.rev = etag;
      note("error", "js.companion.rig_studio.author.sim.log_script_error", message);
      changed();
    },

    startFromBuiltin() {
      const target = pack;
      if (!target) return Promise.resolve();
      return queue(async () => {
        if (pack !== target) return;
        try {
          const reference = await deps.fetch(REFERENCE_URL, { credentials: "same-origin", cache: "no-store" });
          if (!reference.ok) throw new Error(await responseError(reference));
          const text = await reference.text();
          const response = await deps.fetch(packURL(target.id) + "/state-machine", {
            method: "PUT", credentials: "same-origin", cache: "no-store",
            headers: { "If-Match": "\"" + (target.liveRev?.() || target.rev) + "\"", "Content-Type": "application/javascript" },
            body: text,
          });
          if (!response.ok) throw new Error(await responseError(response));
          const data = await response.json() as Rec;
          note("info", "js.companion.rig_studio.author.sim.log_started", String(data["etag"] ?? ""));
          if (typeof data["etag"] === "string") queueMicrotask(() => void session.scriptUpdated(data["etag"] as string));
        } catch (error) {
          note("error", "js.companion.rig_studio.author.sim.log_start_failed", errorText(error));
        }
      });
    },

    preset(preset) {
      if (!isUpdateHost()) cancelPlayback();
      const play = playGen;
      skips = skips.filter(skip => skip.row !== null);
      return queue(async () => {
        rejection = null;
        const prevBrain = sim["brain"] !== undefined ? buildContext({ brain: sim["brain"] }).brain?.phase : undefined;
        patch(preset.ctx);
        if (pack) deps.cue?.(preset.id, pack, isUpdateHost());
        if (preset.clockHour !== undefined) {
          clockOverride = clockAtHour(deps.now(), preset.clockHour);
          if (isUpdateHost()) {
            dispatchUpdateEvent({ kind: "timer:tick", atMs: deps.now(), payload: { dtMs: SIM_TICK_MS } });
            return;
          }
          await call(preset.id, play, (h, ctx) => h.tick(SIM_TICK_MS, ctx));
          return;
        }
        const raw = presetEvent(preset, deps.now());
        if (!raw) return;
        if (raw.kind === "brain:phase") {
          if (prevBrain === raw.payload["next"]) return;
          if (prevBrain) raw.payload["prev"] = prevBrain;
        }
        if (raw.kind === "session:switch") applySessionSwitch(raw.payload);
        if (!sanitizeEvent(raw)) return;
        if (raw.kind === "user:typing_activity") patch({ input: { typing: raw.payload } });
        if (isUpdateHost()) {
          dispatchUpdateEvent(raw);
          return;
        }
        await call(preset.id, play, (h, ctx) => h.onEvent(raw, ctx));
      });
    },

    custom(text) {
      if (!isUpdateHost()) cancelPlayback();
      const play = playGen;
      skips = skips.filter(skip => skip.row !== null);
      return queue(async () => {
        const checked = parseCustomEvent(text, deps.now());
        if (!checked.ok) {
          rejection = checked.reason;
          note("warning", "js.companion.rig_studio.author.sim.log_rejected");
          return;
        }
        rejection = null;
        if (checked.stripped.length) note("warning", "js.companion.rig_studio.author.sim.log_stripped", checked.stripped.join(", "));
        if (checked.event.kind === "session:switch") applySessionSwitch(checked.event.payload);
        if (isUpdateHost()) {
          dispatchUpdateEvent(checked.event);
          return;
        }
        await call(checked.event.kind, play, (h, ctx) => h.onEvent(checked.event, ctx));
      });
    },

    retry() {
      return queue(async () => {
        if (!host || !pack) return;
        deps.clearSpawns?.();
        note("info", "js.companion.rig_studio.author.sim.log_retry");
        const state = await host.retry();
        if (state.status === "fallback") note("fallback", "js.companion.rig_studio.author.sim.log_fallback", state.reason);
      });
    },

    sequence(steps = SMOKE_SEQUENCE) {
      cancelPlayback();
      skips = [];
      const play = playGen;
      return queue(async () => {
        if (!engine() || !pack) return null;
        const gen = generation;
        dryCount++;
        applyPaused(true);
        try {
          await resetEngine();
          const target = engine();
          if (!target || gen !== generation) return null;
          const report = await runSequence(target, steps, { catalog, ui: { clockMs: SMOKE_CLOCK_MS } });
          if (gen !== generation) return null;
          sequenceReport = report;
          if (report.ok) note("info", "js.companion.rig_studio.author.sim.log_smoke_ok", String(report.rows.length));
          else note("error", "js.companion.rig_studio.author.sim.log_smoke_failed", report.errors.join("; "));
          if (play === playGen && target.contract?.() !== "update") {
            queueMicrotask(() => void playRows(report, play));
          }
          return report;
        } finally {
          decDry();
        }
      });
    },

    playRow(index) {
      const row = sequenceReport?.rows.find(entry => entry.index === index);
      if (!row) return false;
      // Synchronous row playback has no queue gate of its own: fence it
      // behind a replay hold instead of letting it cancel/replace the
      // held live playback mid-capture.
      if (replayHolds > 0) {
        void fenceReplay().then(() => session.playRow(index));
        return true;
      }
      if (row.intent && deps.player) {
        playIntent(row.intent, index);
        return true;
      }
      if (row.mixer && !("fallback" in row.mixer) && deps.mixer) {
        cancelPlayback(false);
        applyPaused(true);
        deps.mixer.setMixerState(row.mixer);
        last = { source: row.kind, intent: null, mixer: row.mixer, durationMs: row.durationMs, warnings: row.warnings, fallback: row.fallback };
        playback = { mode: "intent", row: index, step: index, total: sequenceReport?.rows.length ?? 1 };
        changed();
        return true;
      }
      return false;
    },

    stopPlayback: cancelPlayback,

    setActive(on) {
      panelActive = on;
      if (!on) {
        cancelPlayback(true);
        return;
      }
      if (isUpdateHost()) {
        applyPaused(false);
      }
    },

    clipMark(name, clipKey, timeSec, frameToken) {
      if (isDry() || !panelActive || !pack || !host) return;
      const token = frameToken ?? ++fallbackMarkFrame;
      const prevDropped = markSignals.diagnostics().droppedMarks;
      markSignals.clipMark({ clip: clipKey, mark: name, timeSec }, token);
      const nextDropped = markSignals.diagnostics().droppedMarks;
      if (nextDropped > prevDropped) {
        noteText("warning", `clip:mark dropped (${nextDropped} total; 4/frame, 16/sec limit)`);
        changed();
      }
    },

    mixerDiagnostic(message) {
      if (!message) return;
      noteText("warning", message);
      changed();
    },

    replaySource,
    replaySourceCurrent,
    createReplayEngine,
    holdForReplay,

    view,

    onChange(listener) {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },

    dispose() {
      cancelPlayback();
      generation++;
      loadedScript = "";
      replayHolds = 0;
      const open = replayGateOpen;
      replayGate = null;
      replayGateOpen = null;
      open?.();
      dropHost();
      builtin = null;
      pack = null;
      listeners.clear();
    },
  };
  return session;
}
