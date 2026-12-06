// Rig Studio state-machine session: the Event Simulator's controller and the
// hot-reload path for a pack's state-machine.js.
//
// One sandbox host per Studio page runs the opened pack's script (or the
// built-in engine alone when the pack has none). When the daemon reports a
// new script revision over the Studio SSE stream (an agent's file edit plus
// Notify, or a PUT), the session fetches that exact revision, hot-swaps the
// host (load() with the new etag clears a remembered fallback), runs the
// smoke sequence, posts the result to the daemon so the co-author sees it as
// binding validation, and tells the docked stage over BroadcastChannel to
// reload that pack's script. Everything outside the session (fetch, the
// host, the channel, the clock, the built-in table) is injected for tests.

import { buildContext, sanitizeEvent } from "../companion-state-machine/dto.ts";
import { createBuiltinEngine, mergeScenarioTable } from "../companion-state-machine/builtin.ts";
import { scriptCatalog } from "../companion-state-machine/catalog.ts";
import type { SandboxDiagnostic, SandboxHost, SandboxResult, SandboxState } from "../companion-state-machine/host.ts";
import type { BuiltinScenarioTable, CompanionIntent, StateMachineContext } from "../companion-state-machine/types.ts";
import { mergeCtx, runSequence, SMOKE_CLOCK_MS, SMOKE_SEQUENCE, summarizeIntent, validationPayload } from "./sm-smoke.ts";
import type { CtxPatch, SequenceReport, SequenceStep, SimEngine } from "./sm-smoke.ts";
import { clockAtHour, parseCustomEvent, presetEvent, SIM_TICK_MS } from "./sm-presets.ts";
import type { SimPreset, SimReason } from "./sm-presets.ts";
import type { IntentPlayer } from "./sm-stage-player.ts";

type Rec = { [key: string]: unknown };

export const STATE_MACHINE_CHANNEL = "ws-companion-state-machine";
export const REFERENCE_URL = "/api/companion/state-machine/reference.js";
export const VALIDATION_URL = "/api/companion/studio/state-machine-validation";
export const SIM_LOG_MAX = 200;
/** Script reads that follow a 409 X-Companion-Current-Rev before giving up. */
export const SCRIPT_FETCH_ATTEMPTS = 3;

export type SimCatalog = StateMachineContext["catalog"];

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
  /** Plays intents on the 3D stage; absent, the simulator only reports them. */
  player?: Pick<IntentPlayer, "play" | "stop">;
};

/** What is playing on the stage: one intent (row set when it is a sequence row), or the sequence walk. */
export type SimSkip = { row: number | null; count: number };

export type SimPlayback = { mode: "idle" | "intent" | "sequence"; row: number | null; step: number; total: number };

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
  /** Replays one sequence row's intent on the stage; false when the row has none. */
  playRow(index: number): boolean;
  /** Cancels whatever the simulator is playing on the stage. */
  stopPlayback(): void;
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
  return scriptCatalog({ clipCatalog, expressions: map !== null && typeof map === "object" ? Object.keys(map) : [] }, table);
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

const freshCtx = (): Rec => ({
  lead: { phase: "idle", openAsks: 0, runningSubagents: 0, inactive: false, lastToolKind: "none" },
  rail: { pendingApprovals: 0, failures: 0, completions: 0, activeSessions: 1 },
  ui: { composerTyping: false, scrollVelocity: 0, windowMode: "docked", hover: "none" },
  messenger: { unreadCount: 0 },
});

export function createSimSession(deps: SimDeps): SimSession {
  let host: SandboxHost | null = null;
  /** Set instead of a loaded host while the pack has no script. */
  let builtin: SimEngine | null = null;
  let pack: SimPack | null = null;
  let table: BuiltinScenarioTable = {};
  let catalog: SimCatalog = { clips: [], expressions: [], gestures: [] };
  let hasScript: boolean | null = null;
  /** The revision the loaded script was served at. */
  let loadedEtag = "";
  /** The announced revision the last load settled (loadedEtag may be newer after a followed 409). */
  let settledEtag = "";
  let wantedEtag = "";
  let generation = 0;
  let sim: Rec = freshCtx();
  let clockOverride: number | null = null;
  let log: SimLogEntry[] = [];
  let last: SimLast | null = null;
  let rejection: SimReason | null = null;
  let sequenceReport: SequenceReport | null = null;
  let playback: SimPlayback = { ...IDLE_PLAYBACK };
  let playGen = 0;
  let skips: SimSkip[] = [];
  let busy = 0;
  let work: Promise<unknown> = Promise.resolve();
  const listeners = new Set<(view: SimView) => void>();

  function rawCtx(): Rec {
    const ui = { ...(sim["ui"] as Rec), clockMs: clockOverride ?? deps.now() };
    return { ...sim, ui, catalog };
  }

  function view(): SimView {
    return {
      pack, hasScript, etag: loadedEtag, state: host?.state() ?? { status: "idle" }, log: [...log], last, rejection,
      sequence: sequenceReport, playback: { ...playback }, skips: skips.map(skip => ({ ...skip })), busy: busy > 0, ctx: buildContext(rawCtx()),
    };
  }

  /** Cancels stage playback and clears the playback state; every new run starts here. */
  function cancelPlayback(handBack = true): void {
    playGen++;
    // A new playback takes the stage over as it stands; only a plain stop hands it back.
    if (handBack) deps.player?.stop();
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
    void deps.player.play(intent).then(outcome => {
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
    const rows = report.rows.filter(row => row.intent);
    for (const [at, row] of rows.entries()) {
      if (gen !== playGen) return;
      playback = { mode: "sequence", row: row.index, step: at + 1, total: rows.length };
      changed();
      const outcome = await player.play(row.intent!, at < rows.length - 1);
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
    if (!pack || diagnostic.packId !== pack.id) return;
    if (diagnostic.kind === "fallback") note("fallback", "js.companion.rig_studio.author.sim.log_fallback", diagnostic.message);
    else if (diagnostic.kind === "strike") note("warning", "js.companion.rig_studio.author.sim.log_strike", String(diagnostic.strikes), diagnostic.message);
    else if (diagnostic.kind === "warning") noteText("warning", diagnostic.message);
    else if (diagnostic.kind === "ready") note("info", "js.companion.rig_studio.author.sim.log_ready", diagnostic.etag);
    changed();
  }

  function ensureHost(): SandboxHost {
    if (!host) {
      host = deps.createHost();
      host.onDiagnostic(onDiagnostic);
    }
    return host;
  }

  function dropHost(): void {
    host?.dispose();
    host = null;
  }

  /** The engine calls run against: the built-in engine, or the loaded sandbox host. */
  function engine(): SimEngine | null {
    return builtin ?? host;
  }

  /** Serializes session work so a hot swap never interleaves with a dispatch. */
  function queue<T>(fn: () => Promise<T>): Promise<T> {
    busy++;
    changed();
    const run = work.then(fn, fn);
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
   * The rev is pack-wide, so a clip or pack.json save answers 409 with the
   * current rev even though the script may be unchanged; the read follows it
   * a few times instead of dropping the update.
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

  /**
   * declared: the manifest names a script; otherwise the pack runs the
   * built-in engine without a fetch. Resolves the served digest ("" for none),
   * or null when nothing was loaded.
   */
  async function load(gen: number, etag: string, declared = true): Promise<string | null> {
    if (!pack) return null;
    const id = pack.id;
    const got = declared ? await fetchScript(id, etag) : { text: "", rev: etag, digest: "" };
    if (gen !== generation || !pack || pack.id !== id) return null;
    if (got === null) {
      // A newer revision superseded this one; its own update follows.
      note("info", "js.companion.rig_studio.author.sim.log_superseded", etag);
      return null;
    }
    // A followed 409 serves a newer pack revision: the next PUT matches it.
    if (got.rev !== pack.rev) pack.rev = got.rev;
    hasScript = got.text !== "";
    if (!hasScript) {
      // No script: no sandbox at all, the built-in engine answers alone.
      dropHost();
      builtin = builtinSimEngine(table, id, got.rev);
      loadedEtag = got.rev;
      settledEtag = etag;
      note("info", "js.companion.rig_studio.author.sim.log_builtin");
      return "";
    }
    builtin = null;
    const state = await ensureHost().load({ packId: id, etag: got.rev, scriptText: got.text, builtinScenarios: table, ctx: rawCtx() });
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
    last = { source, intent: result.intent, durationMs: result.durationMs, warnings: result.warnings, fallback: result.fallback };
    if (result.intent) {
      note("intent", "js.companion.rig_studio.author.sim.log_intent", source, result.durationMs.toFixed(2), summarizeIntent(result.intent));
      // Stop, close, tab switch, a manual pick, or a newer run since the click wins.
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
      clockOverride = null;
      log = [];
      last = null;
      rejection = null;
      sequenceReport = null;
      builtin = null;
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
        try {
          const digest = await load(gen, etag);
          if (digest === null) return;
          // Report and announce the revision actually served (a followed 409
          // may have moved past etag); the digest keys the report.
          await smoke(gen, loadedEtag, digest);
        } catch (error) {
          if (gen === generation) note("error", "js.companion.rig_studio.author.sim.log_load_failed", errorText(error));
        }
        if (gen === generation && pack) deps.broadcast({ type: "script", packId: pack.id, etag: loadedEtag || etag });
      });
    },

    scriptError(message, etag) {
      if (!pack) return;
      // The running script stays loaded; only the revision a PUT must match moves.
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
            // Clip saves and clip-v2 SSE move the pack rev outside this
            // session: the live rev is the one the PUT must match.
            headers: { "If-Match": "\"" + (target.liveRev?.() || target.rev) + "\"", "Content-Type": "application/javascript" },
            body: text,
          });
          if (!response.ok) throw new Error(await responseError(response));
          const data = await response.json() as Rec;
          note("info", "js.companion.rig_studio.author.sim.log_started", String(data["etag"] ?? ""));
          // The SSE update for this revision may land first or later; either
          // path hot-swaps once (scriptUpdated skips a revision it holds).
          if (typeof data["etag"] === "string") queueMicrotask(() => void session.scriptUpdated(data["etag"] as string));
        } catch (error) {
          note("error", "js.companion.rig_studio.author.sim.log_start_failed", errorText(error));
        }
      });
    },

    preset(preset) {
      cancelPlayback();
      const play = playGen;
      skips = skips.filter(skip => skip.row !== null);
      return queue(async () => {
        rejection = null;
        const prevBrain = sim["brain"] !== undefined ? buildContext({ brain: sim["brain"] }).brain?.phase : undefined;
        patch(preset.ctx);
        if (preset.clockHour !== undefined) {
          clockOverride = clockAtHour(deps.now(), preset.clockHour);
          await call(preset.id, play, (h, ctx) => h.tick(SIM_TICK_MS, ctx));
          return;
        }
        const raw = presetEvent(preset, deps.now());
        if (!raw) return;
        if (raw.kind === "brain:phase") {
          if (prevBrain === raw.payload["next"]) return;
          if (prevBrain) raw.payload["prev"] = prevBrain;
        }
        if (!sanitizeEvent(raw)) return;
        if (raw.kind === "user:typing_activity") patch({ input: { typing: raw.payload } });
        await call(preset.id, play, (h, ctx) => h.onEvent(raw, ctx));
      });
    },

    custom(text) {
      cancelPlayback();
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
        await call(checked.event.kind, play, (h, ctx) => h.onEvent(checked.event, ctx));
      });
    },

    retry() {
      return queue(async () => {
        if (!host || !pack) return;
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
        // Cooldowns live in the script's module state and the sequence stamps
        // virtual times: a preset's real clock or an earlier run would
        // suppress intents, so every run starts from a fresh engine.
        await resetEngine();
        const target = engine();
        if (!target || gen !== generation) return null;
        const report = await runSequence(target, steps, { catalog, ui: { clockMs: SMOKE_CLOCK_MS } });
        if (gen !== generation) return null;
        sequenceReport = report;
        if (report.ok) note("info", "js.companion.rig_studio.author.sim.log_smoke_ok", String(report.rows.length));
        else note("error", "js.companion.rig_studio.author.sim.log_smoke_failed", report.errors.join("; "));
        // The walk starts after the queue frees; a click since this run began wins.
        if (play === playGen) queueMicrotask(() => void playRows(report, play));
        return report;
      });
    },

    playRow(index) {
      const intent = sequenceReport?.rows.find(row => row.index === index)?.intent;
      if (!intent || !deps.player) return false;
      playIntent(intent, index);
      return true;
    },

    stopPlayback: cancelPlayback,

    view,

    onChange(listener) {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },

    dispose() {
      cancelPlayback();
      generation++;
      dropHost();
      builtin = null;
      pack = null;
      listeners.clear();
    },
  };
  return session;
}
