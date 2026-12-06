import { createShaderPackEngine } from '../shader-pack/engine.ts';
import { reusableLighting, updateLighting } from '../shader-pack/engine-frame.ts';
import { createGallerySkyHost } from '../shader-pack/sky-host-gallery.ts';
import type { GallerySky } from '../shader-pack/sky-host-gallery.ts';
import type { ShaderPackSource } from '../shader-pack/contract-types.ts';
import type { ShaderPackEngine, ShaderPackEngineEvent, ShaderPackHostFrame } from '../shader-pack/engine-types.ts';
import type { GroundAdapter, GroundFrameInput, GroundRenderStats } from './types.ts';

const seasons = ['spring', 'summer', 'autumn', 'winter'];

export interface ShaderPackGround extends GroundAdapter {
  onContextLost(): void;
  onContextRestored(gl: WebGL2RenderingContext): void;
  renderFrame: NonNullable<GroundAdapter['renderFrame']>;
  setShaderPack: ShaderPackEngine['setShaderPack'];
  onShaderPackEvent(listener: (event: ShaderPackEngineEvent) => void): () => void;
  clearQuarantine: ShaderPackEngine['clearQuarantine'];
  cadence: ShaderPackEngine['cadence'];
  stats: ShaderPackEngine['stats'];
}

/** The host owns the sky and its clock; the engine owns every pack pass. */
export function createShaderPackGround(gl: WebGL2RenderingContext, sky: GallerySky, source?: ShaderPackSource, frameCostHook?: () => number): ShaderPackGround {
  const engine = createShaderPackEngine(gl, { slot: 'gallery', sky: createGallerySkyHost(sky, gl), frameCostHook });
  let requested: ShaderPackSource | null = null, committed: ShaderPackSource | null = null;
  let resizedWidth: number | undefined, resizedHeight: number | undefined;
  const frame: ShaderPackHostFrame = {
    width: 1, height: 1, dpr: 1, y: 0, rows: 1, time: 0, timeOfDay: .5, season: 0,
    projection: [0, 0, 0, 0], fallbackLighting: reusableLighting(),
    camera: { distancePx: 0, maxScrollPx: 0, frameHeightPx: 1, offsetPx: 0 },
  };
  const stats = { drawCalls: 0, grassInstances: 0 };
  engine.subscribe(event => {
    if (event.type === 'committed' && requested?.id === event.id && requested.layer === event.layer && requested.rev === event.rev) committed = requested;
  });
  function setShaderPack(next: ShaderPackSource | null) {
    requested = next;
    if (!next) committed = null;
    return engine.setShaderPack(next);
  }
  const ground: ShaderPackGround = {
    id: 'shader-pack',
    getCameraDefaults() {
      const c = (committed ?? requested)?.manifest.camera?.gallery;
      return { eye: [...(c?.eye ?? [0, 0, 0])] as [number, number, number],
        yaw: (c?.yawDeg ?? 0) * Math.PI / 180, pitch: (c?.pitchDeg ?? 0) * Math.PI / 180, fovYDeg: c?.fovYDeg ?? 50 };
    },
    getGrassCount: () => 0,
    setQuality() { /* The engine's measured governor owns pack quality. */ },
    render(camera, skyBase): GroundRenderStats { return ground.renderFrame(camera, skyBase); },
    renderFrame(camera, skyBase, input?: GroundFrameInput) {
      const env = skyBase.getEnvironmentFrame();
      frame.width = input?.width ?? resizedWidth ?? camera.width; frame.height = input?.height ?? resizedHeight ?? camera.height;
      frame.rows = frame.height; frame.time = input?.elapsed ?? env.time;
      frame.camera.frameHeightPx = frame.height;
      frame.camera.pointerX = input?.pointerX ?? .5; frame.camera.pointerY = input?.pointerY ?? .5;
      frame.camera.pointerActive = input?.pointerActive ?? false;
      frame.camera.dragging = input?.dragging ?? false; frame.camera.reducedMotion = input?.reducedMotion ?? false;
      frame.season = seasons.indexOf(env.season);
      updateLighting(frame.fallbackLighting, env);
      engine.render(frame);
      stats.drawCalls = engine.stats().drawCalls;
      return stats;
    },
    // Engine resources resize transactionally on the next render(frame).
    resize(width: number, height: number) { resizedWidth = width; resizedHeight = height; },
    onContextLost() { engine.onContextLost(); },
    onContextRestored(_gl: WebGL2RenderingContext) { engine.onContextRestored(); },
    setShaderPack,
    onShaderPackEvent: (listener: (event: ShaderPackEngineEvent) => void) => engine.subscribe(listener),
    clearQuarantine: () => engine.clearQuarantine(),
    cadence: () => engine.cadence(),
    stats: () => engine.stats(),
    dispose: () => engine.dispose(),
  };
  if (source) void setShaderPack(source);
  return ground;
}
