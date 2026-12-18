import { createStageSky, precipitationActive } from "../companion-stage/sky-adapter.ts";
import { createStagePrecip } from "../companion-stage/sky-precip.ts";
import type { Frame } from "../companion-stage/renderer.ts";
import type { RuntimeBlendFrame, SkyEnvironmentFrame, WeatherStatePayload } from "../scenery/types.ts";
import type { ShaderPackSkyHost, ShaderPackSkySpec } from "./engine-types.ts";
import { reusableLighting, updateLighting } from "./engine-frame.ts";
import { createSkyCamera, updateSkyCamera } from "./sky-camera.ts";

export interface StageSkyHost extends ShaderPackSkyHost {
  applyWeatherState(state: WeatherStatePayload | null): void;
  setRuntimeBlend(frame: RuntimeBlendFrame): void;
  setAmbientPaused(paused: boolean): void;
  dispose(): void;
}

export function createStageSkyHost(gl: WebGL2RenderingContext): StageSkyHost {
  const stage = createStageSky(gl), camera = createSkyCamera(), lighting = reusableLighting();
  let core: ReturnType<typeof stage.selectProfile> = null, precip: ReturnType<typeof createStagePrecip> | null = null;
  let selected: ShaderPackSkySpec | null = null, environment: SkyEnvironmentFrame | null = null, lost = false;
  const frame: Frame = { w: 1, h: 1, dpr: 1, y: 0, rows: 1, win: [0, 0, 0, 0],
    projection: [0, 0, 0, 0], time: 0, timeOfDay: 0, tp: lighting };
  const eye: [number, number, number] = [0, 0, 0], lens: [number, number, number] = [0, 0, 0];
  const binding = {
    bindSamplers: (program: WebGLProgram, firstUnit = 0, prevUnit?: number) => core?.bindSamplers(gl, program, firstUnit, prevUnit),
    getNoiseTexture: () => core?.getPackNoiseTexture() ?? null,
  };
  return {
    select(spec) {
      selected = spec;
      core = stage.selectProfile(spec?.sky ?? (spec?.precip ? { profile: "rail-compact", layers: "ground" } : null));
      if (!core) environment = null;
      if (!spec?.precip && precip) { if (!lost) precip.dispose(); precip = null; }
    },
    update(time) { environment = lost ? null : stage.update(time); return environment; },
    binding: () => core && !lost ? binding : null,
    drawBackdrop(view) { if (selected?.sky && !lost) core?.drawSkyBackdrop(updateSkyCamera(camera, view)); },
    drawPrecipitation(view, options) {
      if (lost || !selected?.precip || !core || !precipitationActive(view.environment)) return false;
      precip ??= createStagePrecip(gl);
      const f = view.frame;
      frame.w = f.width; frame.h = f.height; frame.dpr = f.dpr; frame.y = f.y; frame.rows = f.rows;
      frame.time = f.time; frame.timeOfDay = f.timeOfDay;
      for (let i = 0; i < 4; i++) { frame.win[i] = view.camera.uWin[i]!; frame.projection[i] = f.projection[i]!; }
      frame.win[2] = 0;
      for (let i = 0; i < 3; i++) { eye[i] = options.camera[i]!; lens[i] = options.lens[i]!; }
      updateLighting(lighting, view.environment);
      precip.render(frame, view.environment, stage.getPrecipCount(), options.depth, eye, lens);
      return true;
    },
    precipitationActive: () => !lost && !!selected?.precip && precipitationActive(environment),
    // needsActiveCadence also includes ground precipitation. Keep only its
    // transition/rebake branch here; precipitation has its own engine signal.
    busy: () => !lost && !!core && core.isTransitioning(),
    applyWeatherState: stage.applyWeatherState,
    setRuntimeBlend: stage.setRuntimeBlend,
    setAmbientPaused: stage.setAmbientPaused,
    // SkyBase listens for loss itself and lazily rebuilds at the next update.
    onContextLost() { lost = true; precip = null; environment = null; },
    onContextRestored() { lost = false; },
    dispose() { stage.dispose(); if (!lost) precip?.dispose(); precip = null; core = null; selected = null; environment = null; },
  };
}
