import type { stageLighting } from "../companion-stage/sky-adapter.ts";
import type { SkyEnvironmentFrame } from "../scenery/types.ts";
import type { CameraUniforms } from "./camera.ts";
import type { ParamSpec } from "./manifest-types.ts";

export type ParamValue = number | boolean | readonly number[] | Float32Array;
export type StageLighting = ReturnType<typeof stageLighting>;

/** Sky slot adapter. Current samplers occupy firstUnit..firstUnit+4; previous
 * samplers occupy prevUnit..prevUnit+3 (default firstUnit+5).
 * getNoiseTexture exposes the existing bake volume; no new volume is created.
 */
export interface ShaderPackSkyBinding {
  bindSamplers(program: WebGLProgram, firstUnit?: number, prevUnit?: number): void | number;
  getNoiseTexture(): WebGLTexture | null;
}

/** Host-owned, reusable per-frame data, shared by every program.
 * lighting = stageLighting(environment), computed once per frame by the host;
 * without an environment it is the host's palette fallback. Its directions are
 * stage-space (+Z forward); environment directions remain sky-space (-Z forward).
 * The camera owns pointer, scroll and window vectors; binders force uWin.z = 0.
 */
export interface ShaderPackFrameData {
  time: number;
  dt: number;
  frame: number;
  timeOfDay: number;
  season: number;
  environment: SkyEnvironmentFrame | null;
  lighting: StageLighting;
  projection: Float32Array | readonly number[];
  width: number;
  height: number;
  dpr: number;
  quality: number;
  camera: CameraUniforms;
  params: Readonly<Record<string, ParamValue>>;
  /** Float vector lengths 1..4, matching sim declarations. Missing values bind 0. */
  simUniforms: Readonly<Record<string, Float32Array>>;
  /** null when no ws-sky slot is declared or the sky is not ready. */
  sky: ShaderPackSkyBinding | null;
}

export interface UniformLayout {
  params?: Readonly<Record<string, ParamSpec>>;
  /** SIM_PRESETS[*].uniforms names. GLSL sim types are supplied by the pack. */
  simUniforms?: readonly string[];
}
