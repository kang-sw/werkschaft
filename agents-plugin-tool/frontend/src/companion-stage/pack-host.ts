import { createShaderPackEngine } from "../shader-pack/engine.ts";
import { createStageSkyHost } from "../shader-pack/sky-host-stage.ts";
import type { ShaderPackSource } from "../shader-pack/contract-types.ts";
import type { ShaderPackEngineEvent, ShaderPackHostFrame, ShaderPackLoadOutcome, ShaderPackPose } from "../shader-pack/engine-types.ts";
import type { Frame } from "./renderer.ts";

/** Owns the pack lifecycle without acquiring GL until the stage is visible. */
export function createPackHost(state: Frame, fallback: (enabled: boolean) => void,
  changed: (event: ShaderPackEngineEvent) => void, frameCostHook?: () => number) {
  let engine: ReturnType<typeof createShaderPackEngine> | null = null;
  let sky: ReturnType<typeof createStageSkyHost> | null = null;
  let source: ShaderPackSource | null = null, committed: ShaderPackSource | null = null;
  let queued: { source: ShaderPackSource | null; resolve: (outcome: ShaderPackLoadOutcome | null) => void } | null = null;
  let pose: ShaderPackPose | null = null, disposed = false;
  const listeners = new Set<(event: ShaderPackEngineEvent) => void>();
  const frame: ShaderPackHostFrame = {
    width: 1, height: 1, dpr: 1, y: 0, rows: 0, time: 0, timeOfDay: 0, season: 0,
    projection: state.projection, fallbackLighting: state.tp,
    camera: { distancePx: 0, maxScrollPx: 0, frameHeightPx: 1, offsetPx: 0, reducedMotion: false, win: state.win },
  };
  function receive(event: ShaderPackEngineEvent) {
    if (event.type === "committed") {
      // A quarantine rebuild can commit the retained revision after a failed reload.
      if (source?.id === event.id && source.layer === event.layer && source.rev === event.rev) committed = source;
      // Quarantine survives a new load; only clearQuarantine lets the pack draw again.
      if (!engine?.stats().quarantined) fallback(false);
    } else if (event.type === "quarantine" || event.type === "error" && !committed) fallback(true);
    changed(event);
    for (const listener of listeners) listener(event);
  }
  function load(next: ShaderPackSource | null) {
    source = next;
    if (next === null) committed = null;
    return engine!.setShaderPack(next);
  }
  return {
    frame,
    ensure(gl: WebGL2RenderingContext) {
      if (engine) return;
      sky = createStageSkyHost(gl);
      engine = createShaderPackEngine(gl, { slot: "companionStage", sky, frameCostHook });
      engine.subscribe(receive);
      if (queued) {
        const pending = queued; queued = null;
        load(pending.source).then(pending.resolve);
      }
      if (pose) engine.pose(pose);
    },
    setShaderPack(next: ShaderPackSource | null): Promise<ShaderPackLoadOutcome | null> {
      if (disposed) return Promise.resolve(null);
      if (engine) return load(next);
      queued?.resolve({ ok: false, superseded: true });
      return new Promise(resolve => { queued = { source: next, resolve }; });
    },
    subscribe(listener: (event: ShaderPackEngineEvent) => void) {
      listeners.add(listener);
      return () => { listeners.delete(listener); };
    },
    usesWeather: () => !!committed?.manifest.passes.some(p => p.type === "ws-sky" || p.type === "ws-precip"),
    sky: () => sky,
    cadence: () => engine?.cadence() ?? null,
    quarantined: () => engine?.stats().quarantined ?? false,
    stats: () => engine?.stats() ?? null,
    pack: () => committed ? { id: committed.id, layer: committed.layer, rev: committed.rev } : null,
    render() {
      frame.width = state.w; frame.height = state.h; frame.dpr = state.dpr;
      frame.y = state.y; frame.rows = state.rows; frame.time = state.time; frame.timeOfDay = state.timeOfDay;
      frame.projection = state.projection; frame.fallbackLighting = state.tp;
      return engine!.render(frame);
    },
    pose(next: ShaderPackPose | null) {
      pose = next;
      if (next) engine?.pose(next);
      else engine?.releasePose();
    },
    // The rebuild is synchronous: success emits committed (which clears the fallback); a
    // failure re-quarantines and only reports an error, so the fallback must stay.
    clearQuarantine() { engine?.clearQuarantine(); },
    onContextLost() { engine?.onContextLost(); },
    onContextRestored() { engine?.onContextRestored(); },
    dispose() {
      disposed = true;
      queued?.resolve({ ok: false, superseded: true }); queued = null;
      engine?.dispose(); sky?.dispose();
      engine = null; sky = null; committed = null; listeners.clear();
    },
  };
}
