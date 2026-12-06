import { createShaderPackGround } from './ground-shader-pack.ts';
import type { ShaderPackGround } from './ground-shader-pack.ts';
import type { ShaderPackSource } from '../shader-pack/contract-types.ts';
import type { ShaderPackEngineEvent, ShaderPackLoadOutcome } from '../shader-pack/engine-types.ts';
import type { GallerySky } from '../shader-pack/sky-host-gallery.ts';

/** Keeps queued loads and quarantine across gallery sky/context rebuilds. */
export function createSceneryPackHost(changed: () => void, frameCostHook?: () => number) {
  let ground: ShaderPackGround | null = null, sky: GallerySky | null = null;
  let context: WebGL2RenderingContext | null = null;
  let requested: ShaderPackSource | null = null;
  let committed: { id: string; layer: ShaderPackSource['layer']; rev: string } | null = null;
  let queued: { source: ShaderPackSource | null; resolve: (outcome: ShaderPackLoadOutcome | null) => void } | null = null;
  let disposed = false, restoring = false;
  const listeners = new Set<(event: ShaderPackEngineEvent) => void>();
  // The host replaces its sky on context restoration, keeping this forwarding
  // view alive so the engine also keeps its per-revision watchdog history.
  const view: GallerySky = {
    getEnvironmentFrame: () => sky!.getEnvironmentFrame(),
    isTransitioning: () => sky!.isTransitioning(),
    bindSamplers: (...args) => sky!.bindSamplers(...args),
    getPackNoiseTexture: () => sky!.getPackNoiseTexture(),
    drawSkyBackdrop: (...args) => sky!.drawSkyBackdrop(...args),
    drawPrecipitation: (...args) => sky!.drawPrecipitation(...args),
  };
  function load(source: ShaderPackSource | null) {
    requested = source;
    if (!source) committed = null;
    const result = ground!.setShaderPack(source);
    changed();
    return result;
  }
  function ensureGround() {
    if (ground || restoring || !context || !sky || !requested) return;
    ground = createShaderPackGround(context, view, undefined, frameCostHook);
    ground.onShaderPackEvent(event => {
      if (event.type === 'committed') committed = { id: event.id, layer: event.layer, rev: event.rev };
      changed();
      for (const listener of listeners) listener(event);
    });
  }
  return {
    ensure(gl: WebGL2RenderingContext, nextSky: GallerySky) {
      sky = nextSky; context = gl;
      if (restoring) { restoring = false; ground?.onContextRestored(gl); }
      ensureGround();
      if (queued) { const q = queued; queued = null; load(q.source).then(q.resolve); }
    },
    setShaderPack(source: ShaderPackSource | null): Promise<ShaderPackLoadOutcome | null> {
      if (disposed) return Promise.resolve(null);
      requested = source;
      if (!source) committed = null;
      ensureGround();
      if (!source && !ground) { queued?.resolve({ ok: false, superseded: true }); queued = null; return Promise.resolve(null); }
      if (ground && !restoring) return load(source);
      queued?.resolve({ ok: false, superseded: true });
      requested = source;
      return new Promise(resolve => { queued = { source, resolve }; });
    },
    ground: () => requested && ground && !ground.stats().quarantined && (ground.stats().pending || committed) ? ground : null,
    pack: () => ground?.stats().quarantined ? null : committed,
    pending: () => ground?.stats().pending ?? false,
    cadence: () => ground?.stats().quarantined ? null : ground?.cadence() ?? null,
    subscribe(listener: (event: ShaderPackEngineEvent) => void) { listeners.add(listener); return () => { listeners.delete(listener); }; },
    clearQuarantine() { ground?.clearQuarantine(); changed(); },
    onContextLost() { restoring = true; ground?.onContextLost(); },
    dispose() {
      disposed = true; queued?.resolve({ ok: false, superseded: true }); queued = null;
      ground?.dispose(); ground = null; sky = null; committed = null; listeners.clear();
    },
  };
}
