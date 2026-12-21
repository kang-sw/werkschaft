// Replay-only session helpers for the Rig Studio state-machine session:
// the fixed replay UTC epoch, the deterministic reset context, snapshot
// cloning, and fresh replay host creation. Kept out of sm-session.ts so
// that file stays under its size discipline; sm-session re-exports the
// public types/epoch and wires these into its closure.

import { isRecord } from "../companion-state-machine/dto.ts";
import type { SandboxHost, SandboxState } from "../companion-state-machine/host.ts";
import type {
  BuiltinScenarioTable, StateMachineContext,
} from "../companion-state-machine/types.ts";
import type { SimEngine } from "./sm-smoke.ts";

type Rec = { [key: string]: unknown };

export type ReplayCatalog = StateMachineContext["catalog"];

/** Replay-only fixed UTC epoch (2026-01-15T10:00:00Z); ordinary smoke runs keep the local-time SMOKE_CLOCK_MS. */
export const REPLAY_UTC_MS = Date.UTC(2026, 0, 15, 10, 0, 0);

/**
 * Replay-only seed for the isolated replay Worker's Math.random (installed
 * by worker-main at pack load; never sent for live loads). Derived from the
 * fixed replay epoch so both constants pin the same deterministic replay.
 */
export const REPLAY_RNG_SEED = Math.floor(REPLAY_UTC_MS / 1000) >>> 0;

/** Loaded-source snapshot for an isolated layered replay (see SimSession.replaySource). */
export type SimReplaySource =
  | { kind: "host"; packId: string; etag: string; scriptText: string; builtinScenarios: BuiltinScenarioTable; catalog: ReplayCatalog; baseCtx: Rec }
  | { kind: "builtin"; packId: string; etag: string; builtinScenarios: BuiltinScenarioTable; catalog: ReplayCatalog; baseCtx: Rec };

/** A fresh replay-only engine (host or builtin) with a dispose; never the live engine. */
export type SimReplayEngine = SimEngine & { dispose(): void };

/** The pack's notification cues: auto-cues unless disabled, plus the scenario-disabled cue ids. */
export function studioNotifications(manifest: Rec) {
  const scenarios = manifest["scenarios"] as Record<string, { disabled?: boolean }> | undefined;
  const notifications = manifest["notifications"] as { auto_cues?: boolean } | undefined;
  const cues = { subagent_dispatch: "agent_spawn", subagent_return: "agent_done", mail_send: "mail_sent", mailbox_bonk: "mail_new" };
  return { autoCues: notifications?.auto_cues !== false,
    disabled: Object.entries(cues).filter(([id]) => scenarios?.[id]?.disabled === true).map(([, id]) => id) };
}

export const freshCtx = (): Rec => ({
  lead: { phase: "idle", openAsks: 0, runningSubagents: 0, inactive: false, lastToolKind: "none" },
  rail: { pendingApprovals: 0, failures: 0, completions: 0, activeSessions: 1 },
  ui: { composerTyping: false, scrollVelocity: 0, windowMode: "docked", hover: "none" },
  messenger: { unreadCount: 0 },
  notifications: { autoCues: true, disabled: [] },
  pendingLaptopSwap: false,
});

function cloneRec(value: Rec): Rec {
  try { return structuredClone(value); } catch { return JSON.parse(JSON.stringify(value)) as Rec; }
}

/** The deterministic reset context a replay starts from: freshCtx plus the pack's own notifications; never the live sim's patches. */
export function resetReplayBaseCtx(manifest: Rec): Rec {
  const base = freshCtx();
  base["notifications"] = studioNotifications(manifest);
  return cloneRec(base);
}

export function cloneReplayCatalog(catalog: ReplayCatalog): ReplayCatalog {
  const out: ReplayCatalog = { ...catalog, clips: [...catalog.clips], expressions: [...catalog.expressions], gestures: [...catalog.gestures] };
  if (catalog.stickers) out.stickers = [...catalog.stickers];
  if (catalog.particles) out.particles = [...catalog.particles];
  return out;
}

export function cloneScenarioTable(table: BuiltinScenarioTable): BuiltinScenarioTable {
  try { return structuredClone(table); } catch { return { ...table }; }
}

/**
 * Loads a fresh replay host (the Studio factory, with NO memory sink, so
 * replay memory writes are dropped, never mirrored) seeded with the reset
 * context at the fixed replay UTC clock and the fixed replay RNG seed, so
 * pack Math.random draws (for example the default pack's idle-beat timing)
 * replay deterministically. `signal` aborts a stalled initial
 * load promptly, disposing the fresh host exactly once; a load settling
 * after an abort win never surfaces as an unhandled rejection.
 */
export async function loadReplayHostEngine(
  createHost: () => SandboxHost,
  src: Extract<SimReplaySource, { kind: "host" }>,
  signal?: AbortSignal,
): Promise<SimReplayEngine | null> {
  if (signal?.aborted) return null;
  const fresh = createHost();
  let disposed = false;
  const disposeOnce = () => {
    if (disposed) return;
    disposed = true;
    try { fresh.dispose(); } catch { /* already gone */ }
  };
  const baseUi: Rec = isRecord(src.baseCtx["ui"]) ? src.baseCtx["ui"] : {};
  let loadPromise: Promise<SandboxState>;
  try {
    loadPromise = fresh.load({ packId: src.packId, etag: src.etag, scriptText: src.scriptText,
      builtinScenarios: src.builtinScenarios, rngSeed: REPLAY_RNG_SEED,
      ctx: { ...src.baseCtx, catalog: src.catalog, pendingLaptopSwap: false,
        ui: { ...baseUi, clockMs: REPLAY_UTC_MS, utcClock: true } } });
  } catch {
    disposeOnce();
    return null;
  }
  loadPromise.catch(() => undefined);
  let onAbort: (() => void) | null = null;
  try {
    let state: SandboxState;
    if (signal && typeof signal.addEventListener === "function") {
      const aborted = new Promise<never>((_resolve, reject) => {
        onAbort = () => { disposeOnce(); reject(new Error("layered replay engine creation aborted")); };
        signal.addEventListener("abort", onAbort, { once: true });
      });
      aborted.catch(() => undefined);
      state = await Promise.race([loadPromise, aborted]);
    } else {
      state = await loadPromise;
    }
    if (signal?.aborted) { disposeOnce(); return null; }
    if (state.status !== "active") { disposeOnce(); return null; }
    return fresh;
  } catch {
    disposeOnce();
    return null;
  } finally {
    if (signal && onAbort) {
      try { signal.removeEventListener?.("abort", onAbort); } catch { /* fake signals */ }
    }
  }
}
