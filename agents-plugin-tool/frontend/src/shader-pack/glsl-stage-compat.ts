import { GL3_COMMON_HEADER, GL3_FRAG_HELPERS } from "../companion-stage/shader-common.ts";
import { TERRESTRIAL_SKY_HEADER, TERRESTRIAL_SKY_HELPERS, stageWeatherBinder } from "../companion-stage/sky-adapter.ts";
import type { ShaderPackFrameData, UniformLayout } from "./frame-data.ts";
import { createParamSimBinder, paramDeclarations, uniformLocations } from "./glsl-uniforms.ts";
import { createSkySamplerBinder } from "./sky-samplers.ts";

export { FS_QUAD_VERT } from "../companion-stage/shader-common.ts";
export type StageCompatMode = "common" | "terrestrial";
export type ShaderStage = "vertex" | "fragment";
const stripVersion = (s: string) => s.replace(/^#version 300 es\n/, "");
const ABI = `
uniform vec4 uScroll;
uniform float uAltitude, uAltitudeVel, uQuality, uFrame, uDt;
`;

/** Default fragment expansion, exact imported production text minus #version. */
export const STAGE_COMPAT = stripVersion(TERRESTRIAL_SKY_HEADER) + TERRESTRIAL_SKY_HELPERS + ABI;

/** A pack selects plain common semantics with this line BEFORE its include:
 *   #pragma ws stage_compat(common)
 *   #include <ws/stage-compat.glsl>
 * Default fragments use terrestrial header+helpers (world/fish fragment).
 * common fragments use common header+helpers (occluder/lens).
 * Every vertex uses ONLY the common header (fish vertex); neither fragment
 * helpers nor SKY_BASE_GLSL's gl_FragCoord functions enter a vertex shader.
 * Fullscreen passes use the separately exported production FS_QUAD_VERT.
 */
export function stageCompatGlsl(layout: UniformLayout = {}, stage: ShaderStage = "fragment",
  mode: StageCompatMode = "terrestrial"): string {
  const base = stage === "vertex" ? stripVersion(GL3_COMMON_HEADER) + ABI :
    mode === "common" ? stripVersion(GL3_COMMON_HEADER) + GL3_FRAG_HELPERS + ABI : STAGE_COMPAT;
  return base + paramDeclarations(layout.params);
}

export interface StageCompatLayout extends UniformLayout {
  /** true iff the linked program's FRAGMENT includes terrestrial stage-compat.
   * This is program-wide: fish vertex is common but its fragment is terrestrial.
   */
  bakedSky?: boolean;
}
const NAMES = ["uRes", "uDpr", "uTime", "uWin", "uProjection", "uSunDir", "uSunCol",
  "uMoonDir", "uMoonCol", "uKeyDir", "uKeyCol", "uZen", "uHor", "uGlow", "uAmb", "uMisc",
  "uScroll", "uAltitude", "uAltitudeVel", "uQuality", "uFrame", "uDt"];

/** Program must be current; host computes stageLighting(environment) once per
 * frame for data.lighting, or supplies its palette fallback with no environment.
 * Location lookup and all binder-owned allocation happen at construction.
 */
export function createStageCompatBinder(gl: WebGL2RenderingContext, program: WebGLProgram, layout: StageCompatLayout = {}) {
  const u = uniformLocations(gl, program, NAMES);
  const samplers = createSkySamplerBinder(gl, program);
  const extras = createParamSimBinder(gl, program, layout);
  const bakedSky = layout.bakedSky ?? true;
  // Production binder is shared unchanged. WebGL accepts null, but skip those
  // calls too so a program with no weather uniforms pays no upload cost.
  const weather = stageWeatherBinder({
    getUniformLocation: (p: WebGLProgram, n: string) => gl.getUniformLocation(p, n),
    uniform4f: (loc: WebGLUniformLocation | null, x: number, y: number, z: number, w: number) => {
      if (loc !== null) gl.uniform4f(loc, x, y, z, w);
    },
  } as WebGL2RenderingContext, program);
  const scalar = (name: string, v: number) => { if (u[name] != null) gl.uniform1f(u[name]!, v); };
  const vec3 = (name: string, v: ArrayLike<number>) => {
    if (u[name] != null) gl.uniform3f(u[name]!, v[0]!, v[1]!, v[2]!);
  };
  return (data: ShaderPackFrameData): void => {
    samplers(bakedSky ? data.sky : null);
    if (data.environment) weather(data.environment);
    const tp = data.lighting, c = data.camera;
    if (u.uRes != null) gl.uniform2f(u.uRes, data.width, data.height);
    scalar("uDpr", data.dpr); scalar("uTime", data.time);
    if (u.uWin != null) gl.uniform4f(u.uWin, c.uWin[0]!, c.uWin[1]!, 0, c.uWin[3]!);
    if (u.uProjection != null) gl.uniform4f(u.uProjection, data.projection[0]!, data.projection[1]!, data.projection[2]!, data.projection[3]!);
    if (!bakedSky) { vec3("uSunDir", tp.sunDir); vec3("uMoonDir", tp.moonDir); }
    else if (!data.sky) {
      // No callback can populate the raw sky directions in this case.
      const e = data.environment;
      if (u.uSunDir != null) gl.uniform3f(u.uSunDir, e?.sunDir[0] ?? tp.sunDir[0], e?.sunDir[1] ?? tp.sunDir[1], e?.sunDir[2] ?? -tp.sunDir[2]);
      if (u.uMoonDir != null) gl.uniform3f(u.uMoonDir, e?.moonDir[0] ?? tp.moonDir[0], e?.moonDir[1] ?? tp.moonDir[1], e?.moonDir[2] ?? -tp.moonDir[2]);
    }
    vec3("uSunCol", tp.sunCol); vec3("uMoonCol", tp.moonCol);
    vec3("uKeyDir", tp.keyDir); vec3("uKeyCol", tp.keyCol);
    vec3("uZen", tp.zen); vec3("uHor", tp.hor); vec3("uGlow", tp.glow); vec3("uAmb", tp.amb);
    if (u.uMisc != null) gl.uniform4f(u.uMisc, tp.stars, tp.night, data.timeOfDay, tp.mist);
    if (u.uScroll != null) gl.uniform4fv(u.uScroll, c.uScroll);
    scalar("uAltitude", c.uAltitude); scalar("uAltitudeVel", c.uAltitudeVel);
    scalar("uQuality", data.quality); scalar("uFrame", data.frame); scalar("uDt", data.dt);
    extras(data);
  };
}
