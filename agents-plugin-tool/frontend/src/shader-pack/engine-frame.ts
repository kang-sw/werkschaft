import type { CameraFrame } from "./camera.ts";
import type { ShaderPackHostFrame, ShaderPackSkyHost } from "./engine-types.ts";
import type { ShaderPackFrameData, StageLighting } from "./frame-data.ts";
import type { SignalBank } from "./signals.ts";
import type { SkyEnvironmentFrame } from "../scenery/types.ts";

export function cameraInput(): CameraFrame {
  return { distancePx: 0, maxScrollPx: 0, frameHeightPx: 1, offsetPx: 0,
    dtSeconds: 0, timeSeconds: 0, width: 1, height: 1 };
}

export function reusableLighting(): StageLighting {
  return { sunDir: [0, 0, 0], moonDir: [0, 0, 0], keyDir: [0, 0, 0], sunElDeg: 0,
    sunCol: [0, 0, 0], moonCol: [0, 0, 0], keyCol: [0, 0, 0], zen: [0, 0, 0],
    hor: [0, 0, 0], glow: [0, 0, 0], amb: [0, 0, 0], stars: 0, night: 0, mist: 0 };
}

/** Same conversion as stageLighting, with retained direction arrays so a live
 * sky does not allocate an object and three tuples on every frame. */
export function updateLighting(out: StageLighting, e: SkyEnvironmentFrame): void {
  for (let i = 0; i < 3; i++) {
    const sign = i === 2 ? -1 : 1;
    out.sunDir[i] = e.sunDir[i]! * sign;
    out.moonDir[i] = e.moonDir[i]! * sign;
    out.keyDir[i] = e.keyDir[i]! * sign;
  }
  out.sunElDeg = Math.asin(e.sunDir[1]) * 180 / Math.PI;
  out.sunCol = e.sunColor; out.moonCol = e.moonColor; out.keyCol = e.keyCol;
  out.zen = e.zenith; out.hor = e.horizon; out.glow = e.sunGlow; out.amb = e.ambientColor;
  out.stars = e.starAmt; out.night = e.nightFactor;
  out.mist = e.fogBoost + Math.max(0, e.haze - 0.85);
}

/** Slots are the canonical ENGINE_IDENTIFIERS order; no temporary map/array. */
export function publishFrame(bank: SignalBank, data: ShaderPackFrameData,
  frame: ShaderPackHostFrame, sky: ShaderPackSkyHost | null): void {
  const c = data.camera, e = data.environment, v = bank.values;
  v[0] = data.time; v[1] = data.dt; v[2] = data.frame; v[3] = data.timeOfDay; v[4] = data.season;
  v[5] = c.uAltitude; v[6] = c.uAltitudeVel;
  v[7] = c.uScroll[0]!; v[8] = c.uScroll[1]!; v[9] = c.uScroll[2]!; v[10] = c.uScroll[3]!;
  v[11] = data.quality; v[12] = Number(sky?.busy() ?? false); v[13] = Number(sky?.precipitationActive() ?? false);
  v[14] = Number(!!frame.camera.reducedMotion); v[15] = Number(!!frame.camera.dragging);
  v[16] = e?.rainIntensity ?? 0; v[17] = e?.precipType === 2 ? e.precipIntensity : 0;
  v[18] = e?.wetness ?? 0; v[19] = e?.lightning ?? 0; v[20] = e?.coverage ?? 0;
  v[21] = e?.fogBoost ?? 0; v[22] = e?.visibilityKm ?? 50; v[23] = e?.nightFactor ?? data.lighting.night;
  v[24] = frame.width; v[25] = frame.height;
}
