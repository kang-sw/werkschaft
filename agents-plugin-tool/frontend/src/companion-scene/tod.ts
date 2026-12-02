import type { Vec3Tuple, Vector3 } from "./three-types.ts";
import type { SharedUniforms } from "./glsl.ts";
import type { PostSettings, Tod } from "./types.ts";
import { clamp, smoothstep } from "./geom.ts";

export interface TodPreset {
  sunEl: number; sunAz: number; sunColor: Vec3Tuple; sunI: number;
  zenith: Vec3Tuple; horizon: Vec3Tuple; glow: Vec3Tuple; glowI: number;
  ambSky: Vec3Tuple; ambSkyI: number; ambGround: Vec3Tuple; ambGroundI: number; shadowTint: Vec3Tuple;
  haze: Vec3Tuple; hazeDensity: number; hazeFalloff: number; hazeBase?: number;
  cloudLit: Vec3Tuple; cloudShadow: Vec3Tuple; cirrus: number; stars: number; night: number; lamp: number;
  exposure: number; bloom: number; threshold: number; rays: number; rayColor: Vec3Tuple; streak: number; ghost: number;
  sat: number; contrast: number; gradeShadow: Vec3Tuple; gradeHigh: Vec3Tuple; gain: Vec3Tuple; vignette: number;
}
export type TodPresets = Record<Exclude<Tod, "auto">, TodPreset>;
// Local-clock anchors match the approved daylight / evening capture times.
// Sunrise mirrors the evening transition; blue remains locked through the night.
export const TOD_ANCHORS = { dawnBlue: 5, dawnGolden: 6.5, day: 13 + 20 / 60, golden: 19.1, blue: 20 + 41 / 60 };
export const DEFAULT_PRESETS: TodPresets = {
    day: {
      sunEl: 55, sunAz: 160, sunColor: [1.0, 0.96, 0.88], sunI: 1.95,
      zenith: [0.09, 0.33, 0.84], horizon: [0.64, 0.84, 0.98], glow: [1.0, 0.95, 0.86], glowI: 0.25,
      ambSky: [0.55, 0.70, 0.98], ambSkyI: 0.55, ambGround: [0.62, 0.55, 0.45], ambGroundI: 0.34, shadowTint: [0.80, 0.86, 1.18],
      haze: [0.70, 0.80, 0.95], hazeDensity: 0.00024, hazeFalloff: 0.0012,
      cloudLit: [1.0, 0.98, 0.95], cloudShadow: [0.50, 0.58, 0.78], cirrus: 0.55, stars: 0, night: 0, lamp: 0,
      exposure: 0.82, bloom: 0.045, threshold: 1.25, rays: 0.3, rayColor: [1.0, 0.95, 0.85], streak: 0.025, ghost: 0.01,
      sat: 1.1, contrast: 1.05, gradeShadow: [-0.01, 0.0, 0.025], gradeHigh: [0.015, 0.008, -0.02], gain: [1, 1, 1], vignette: 0.2,
    },
    golden: {
      sunEl: 7, sunAz: -40, sunColor: [1.0, 0.70, 0.42], sunI: 2.6,
      zenith: [0.17, 0.30, 0.62], horizon: [1.0, 0.77, 0.54], glow: [1.0, 0.56, 0.26], glowI: 0.9,
      ambSky: [0.42, 0.58, 0.86], ambSkyI: 0.45, ambGround: [0.70, 0.46, 0.30], ambGroundI: 0.4, shadowTint: [0.80, 0.88, 1.22],
      haze: [1.0, 0.73, 0.52], hazeDensity: 0.0003, hazeFalloff: 0.001,
      cloudLit: [1.0, 0.82, 0.64], cloudShadow: [0.44, 0.41, 0.62], cirrus: 0.75, stars: 0, night: 0, lamp: 0,
      exposure: 1.0, bloom: 0.075, threshold: 1.1, rays: 1.0, rayColor: [1.0, 0.76, 0.46], streak: 0.055, ghost: 0.028,
      sat: 1.14, contrast: 1.06, gradeShadow: [0.0, -0.005, 0.04], gradeHigh: [0.03, 0.01, -0.03], gain: [1, 0.99, 0.97], vignette: 0.24,
    },
    blue: {
      sunEl: -5, sunAz: -60, sunColor: [1.0, 0.56, 0.52], sunI: 0.3,
      zenith: [0.06, 0.10, 0.31], horizon: [0.44, 0.42, 0.64], glow: [0.96, 0.52, 0.40], glowI: 0.65,
      ambSky: [0.40, 0.46, 0.80], ambSkyI: 0.42, ambGround: [0.32, 0.27, 0.32], ambGroundI: 0.24, shadowTint: [1, 1, 1],
      haze: [0.40, 0.42, 0.62], hazeDensity: 0.00034, hazeFalloff: 0.0011,
      cloudLit: [0.88, 0.62, 0.70], cloudShadow: [0.22, 0.24, 0.42], cirrus: 0.6, stars: 0.35, night: 1, lamp: 1,
      exposure: 1.2, bloom: 0.11, threshold: 0.9, rays: 0, rayColor: [0.8, 0.8, 1.0], streak: 0.07, ghost: 0.02,
      sat: 1.08, contrast: 1.04, gradeShadow: [-0.01, 0.0, 0.05], gradeHigh: [0.02, 0.0, -0.01], gain: [1, 1, 1], vignette: 0.26,
    },
  };

const scalarKeys = ["sunEl", "sunI", "glowI", "ambSkyI", "ambGroundI", "hazeDensity", "hazeFalloff", "cirrus", "stars", "night", "lamp", "exposure", "bloom", "threshold", "rays", "streak", "ghost", "sat", "contrast", "vignette"] as const;
const vectorKeys = ["sunColor", "zenith", "horizon", "glow", "ambSky", "ambGround", "shadowTint", "haze", "cloudLit", "cloudShadow", "rayColor", "gradeShadow", "gradeHigh", "gain"] as const;
export function clonePreset(p: TodPreset): TodPreset {
  const out = { ...p };
  for (const k of vectorKeys) out[k] = [...p[k]];
  return out;
}
export function blendPreset(a: TodPreset, b: TodPreset, t: number, out = clonePreset(a)): TodPreset {
  for (const k of scalarKeys) out[k] = a[k] + (b[k] - a[k]) * t;
  for (const k of vectorKeys) for (let i = 0; i < 3; i++) out[k][i] = a[k][i]! + (b[k][i]! - a[k][i]!) * t;
  const az = ((b.sunAz - a.sunAz + 540) % 360) - 180;
  out.sunAz = a.sunAz + az * t;
  out.hazeBase = (a.hazeBase ?? 0) + ((b.hazeBase ?? 0) - (a.hazeBase ?? 0)) * t;
  return out;
}
export function localHour(date = new Date()): number {
  return date.getHours() + date.getMinutes() / 60 + date.getSeconds() / 3600 + date.getMilliseconds() / 3600000;
}
export function sampleTod(mode: Tod, hour: number, presets = DEFAULT_PRESETS, out = clonePreset(presets.day)) {
  if (mode !== "auto") { blendPreset(presets[mode], presets[mode], 0, out); return { preset: out, blend: 0 }; }
  const h = ((Number.isFinite(hour) ? hour : 12) % 24 + 24) % 24;
  const A = TOD_ANCHORS;
  let a = presets.blue, b = presets.blue, t = 0;
  if (h >= A.dawnBlue && h < A.dawnGolden) { b = presets.golden; t = (h - A.dawnBlue) / (A.dawnGolden - A.dawnBlue); }
  else if (h >= A.dawnGolden && h < A.day) { a = presets.golden; b = presets.day; t = (h - A.dawnGolden) / (A.day - A.dawnGolden); }
  else if (h >= A.day && h < A.golden) { a = presets.day; b = presets.golden; t = (h - A.day) / (A.golden - A.day); }
  else if (h >= A.golden && h < A.blue) { a = presets.golden; b = presets.blue; t = (h - A.golden) / (A.blue - A.golden); }
  t = t * t * (3 - 2 * t);
  return { preset: blendPreset(a, b, t, out), blend: t };
}
export function sunDirection(p: TodPreset, out: Vector3): Vector3 {
  const el = p.sunEl * Math.PI / 180, az = p.sunAz * Math.PI / 180;
  return out.set(Math.cos(el) * Math.sin(az), Math.sin(el), -Math.cos(el) * Math.cos(az)).normalize();
}
export const s2l = (x: number) => x <= 0.04045 ? x / 12.92 : Math.pow((x + 0.055) / 1.055, 2.4);
export function linear(a: readonly number[], out: Vector3, k = 1): Vector3 { return out.set(s2l(a[0]!) * k, s2l(a[1]!) * k, s2l(a[2]!) * k); }
export function applyTod(p: TodPreset, u: SharedUniforms, post: PostSettings, hazeBase = 0): void {
  sunDirection(p, u.uSunDir.value);
  linear(p.sunColor, u.uSunColor.value, p.sunI);
  linear(p.zenith, u.uSkyZenith.value); linear(p.horizon, u.uSkyHorizon.value);
  linear(p.glow, u.uSkyGlow.value, p.glowI);
  linear(p.ambSky, u.uAmbientSky.value, p.ambSkyI); linear(p.ambGround, u.uAmbientGround.value, p.ambGroundI);
  u.uShadowTint.value.fromArray(p.shadowTint); linear(p.haze, u.uHazeColor.value);
  u.uHazeDensity.value = p.hazeDensity; u.uHazeFalloff.value = p.hazeFalloff; u.uHazeBase.value = p.hazeBase ?? hazeBase;
  linear(p.cloudLit, u.uCloudLit.value); linear(p.cloudShadow, u.uCloudShadow.value);
  u.uNight.value = p.night; u.uLamp.value = p.lamp;
  post.exposure = p.exposure; post.bloom = p.bloom; post.threshold = p.threshold; post.rays = p.rays;
  post.streak = p.streak; post.ghost = p.ghost; post.sat = p.sat; post.contrast = p.contrast; post.vignette = p.vignette;
  for (let i = 0; i < 3; i++) {
    post.rayColor[i] = s2l(p.rayColor[i]!); post.gradeShadow[i] = p.gradeShadow[i]!;
    post.gradeHigh[i] = p.gradeHigh[i]!; post.gradeGain[i] = p.gain[i]!;
  }
}
type Direction = Pick<Vector3, "x" | "y" | "z">;
export interface SceneLightingSnapshot {
  key: { color: number; intensity: number; pos: Vec3Tuple };
  fill: { color: number; intensity: number; pos: Vec3Tuple };
  rim: { color: number; intensity: number; pos: Vec3Tuple };
  hemi: { sky: number; ground: number; intensity: number };
}
export interface LightingInput {
  preset: TodPreset; sun: Direction; visibility: number;
  lamp?: { pos: Direction; color: Vec3Tuple; intensity: number } | null;
}
const finite = (v: number, fallback = 0) => Number.isFinite(v) ? v : fallback;
const safe = (v: number, lo: number, hi: number) => clamp(finite(v, lo), lo, hi);
function hex(a: readonly number[]): number {
  return (Math.round(safe(a[0]!, 0, 1) * 255) << 16) | (Math.round(safe(a[1]!, 0, 1) * 255) << 8) | Math.round(safe(a[2]!, 0, 1) * 255);
}
export function createLightingSnapshot(): SceneLightingSnapshot {
  return { key: { color: 0xffffff, intensity: 1, pos: [0, 3, 4] }, fill: { color: 0xffffff, intensity: 0.3, pos: [-3, 2, 3] }, rim: { color: 0xffffff, intensity: 0.4, pos: [3, 2, -4] }, hemi: { sky: 0xffffff, ground: 0x555555, intensity: 0.7 } };
}
// sun and lamp positions have already been converted to the studio/view frame:
// +X screen-right, +Y up, +Z toward viewer; never feed world coordinates here.
export function lightingSnapshot({ preset: p, sun, visibility, lamp }: LightingInput, out = createLightingSnapshot()): SceneLightingSnapshot {
  const lit = safe(visibility, 0, 1) * smoothstep(-0.03, 0.05, Math.sin(finite(p.sunEl) * Math.PI / 180));
  const night = safe(p.night, 0, 1);
  out.key.color = hex(p.sunColor);
  out.key.intensity = safe(p.sunI * lit * 0.62, 0.35, 1.6);
  out.key.pos[0] = safe(sun.x * 6, -8, 8); out.key.pos[1] = safe(1.4 + sun.y * 6, 0.4, 8); out.key.pos[2] = safe(sun.z * 6, -8, 8);
  out.fill.color = hex(lamp?.color ?? p.ambSky);
  out.fill.intensity = safe(lamp ? lamp.intensity * (0.16 + 0.9 * night + 0.42 * (1 - lit) * (1 - night)) : p.ambSkyI * 0.55, 0.12, 0.7);
  out.fill.pos[0] = safe(lamp?.pos.x ?? -3, -8, 8); out.fill.pos[1] = safe(lamp?.pos.y ?? 2, 0.4, 8); out.fill.pos[2] = safe(lamp?.pos.z ?? 3, -8, 8);
  out.rim.color = hex(p.glow);
  out.rim.intensity = safe(p.sunI * lit * 0.32 + p.glowI * 0.35 + night * 0.25, 0.15, 1.2);
  out.rim.pos[0] = safe(-sun.x * 4, -8, 8); out.rim.pos[1] = 2.8; out.rim.pos[2] = safe(-sun.z * 4 - 2, -8, 8);
  out.hemi.sky = hex(p.ambSky); out.hemi.ground = hex(p.ambGround);
  out.hemi.intensity = safe((p.ambSkyI + p.ambGroundI) * 1.5, 0.35, 1.3);
  return out;
}
