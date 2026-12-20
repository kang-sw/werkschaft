import type { StudioBridge, SpawnLifecycleEvent, SpawnReadyOptions, SpawnReadyResult } from "./bridge.ts";
import type { CompanionSpawn, MixerSpawn, MixerState } from "../companion-state-machine/types.ts";
import type { SimPack } from "./sm-session.ts";
import type { Beat } from "./sm-stage-player.ts";

type Pop = { id: string; at?: string; ttlMs?: number; scale?: number };
type CueRunner = { cue(event: string, now: number, state: Record<string, unknown>, onCue: (pop: Pop) => void): void };
type RunnerFactory = (overrides?: unknown) => CueRunner;
const CUE_EVENTS: Readonly<Record<string, string>> = {
  unread_mail: "mail.recv", subagent_spawn: "subagent.spawn", subagent_return: "subagent.done", mail_sent: "mail.send",
};

/** Legacy notification overlays yield to update scripts. */
export function createStudioCuePreview(factory: RunnerFactory, pop: (spec: Pop) => unknown, now: () => number) {
  let identity = "", runner: CueRunner | undefined;
  return (id: string, pack: SimPack, updateActive = false) => {
    if (updateActive) return;
    const event = CUE_EVENTS[id];
    if (!event) return;
    const notifications = pack.manifest["notifications"] as { auto_cues?: boolean } | undefined;
    if (notifications?.auto_cues === false) return;
    const next = pack.id + "@" + pack.rev;
    if (next !== identity) { identity = next; runner = factory(pack.manifest["scenarios"]); }
    runner?.cue(event, now(), {}, pop);
  };
}

/** Keeps Studio's renderer inputs host-owned and outside the sandbox DTO. */
export function createStudioSpawnPreview(S: StudioBridge) {
  let baseOwner: string | null = null, legacyOwner: object | null = null;
  // Dedicated replay owner getter: while set, owner resolution returns the
  // replay identity instead of the live base/legacy owners below, without
  // mutating either. Clearing it restores the live owner exactly.
  let replayOwner: (() => unknown) | null = null;
  const pack = { id: "", rev: "", manifest: {} as Record<string, unknown> };
  const liveOwner = () => baseOwner === null ? null : legacyOwner ?? baseOwner;
  const getOwner = () => replayOwner ? replayOwner() : liveOwner();
  S.stage?.setSpawnContext?.({
    getPack() {
      pack.id = S.state.packInfo?.id ?? "";
      pack.rev = S.state.rev; pack.manifest = S.state.manifest;
      return pack;
    },
    getOwner,
  });
  const globals = window as unknown as { WsCompanion?: { scenarioRunner?: RunnerFactory } };
  const cue = createStudioCuePreview(
    overrides => globals.WsCompanion!.scenarioRunner!(overrides),
    spec => S.stage?.pop?.(spec), () => Date.now(),
  );
  return {
    onState(state: MixerState) {
      const b = state.base;
      baseOwner = b ? [b.clip, b.section ?? "", b.startSec ?? "", b.endSec ?? "", b.seq ?? ""].join("|") : null;
    },
    onStop() { baseOwner = null; },
    onSpawn(entry: MixerSpawn) { S.stage?.spawnFromMixer?.(entry); },
    onIntent(active: boolean) { legacyOwner = active ? {} : null; if (!active) baseOwner = null; },
    onStep(beat: Beat, top?: CompanionSpawn | CompanionSpawn[]) {
      if (top) S.stage?.spawn?.(top, getOwner);
      if (beat.spawn) S.stage?.spawn?.(beat.spawn, getOwner);
    },
    clearSpawns() { S.stage?.clearSpawns?.("reset"); },
    cue,
    /** Installs (or clears with null) the dedicated replay owner getter.
     * Also forwards a stage-level replay context when the stage supports
     * it, so mixer spawns resolve replay ownership even though their
     * owner token comes from the stage. The live spawn context set at
     * construction is never replaced. Restore order for replay callers:
     * clearSpawns() first, then setReplayOwner(null). */
    setReplayOwner(getter: (() => unknown) | null) {
      replayOwner = getter;
      S.stage?.setReplaySpawnContext?.(getter ? { getOwner: getter } : null);
    },
    /** Forwards the actual renderer lifecycle callback registration. */
    setSpawnLifecycle(cb: ((event: SpawnLifecycleEvent) => void) | null) {
      S.stage?.setSpawnLifecycle?.(cb);
    },
    /** Replay spawn suspension forwarding (see bridge stage API). */
    setSpawnsSuspended(on: boolean) { S.stage?.setSpawnsSuspended?.(on); },
    frameSpawns(dtSec: number) { S.stage?.frameSpawns?.(dtSec); },
    setLiveRenderGuarded(on: boolean) { S.stage?.setLiveRenderGuarded?.(on); },
    spawnsReady(options?: SpawnReadyOptions): Promise<SpawnReadyResult> {
      return S.stage?.spawnsReady?.(options) ?? Promise.resolve({ ready: [], pending: [], failed: [] });
    },
  };
}
