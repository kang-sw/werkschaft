import { SKY_BASE_GLSL } from "../scenery/sky-shaders.ts";
import type { ShaderPackFrameData, UniformLayout } from "./frame-data.ts";
import { createParamSimBinder, paramDeclarations, uniformLocations } from "./glsl-uniforms.ts";
import { createSkySamplerBinder } from "./sky-samplers.ts";

// skyGrade is the only fragment-only function in the otherwise stage-neutral
// production sky snippet. Keep its body intact and omit it for vertex shaders.
const sky = SKY_BASE_GLSL
  .replace("vec3 skyGrade(vec3 hdr) {", "#ifndef WS_VERTEX_SHADER\nvec3 skyGrade(vec3 hdr) {")
  .replace("// ---- end sky-base.js ----", "#endif\n// ---- end sky-base.js ----");

export const ENV_GLSL = `precision highp float;
${sky}
uniform float uTime, uDt, uFrame, uTimeOfDay, uSeason;
uniform vec3 uSunColor, uKeyDir, uKeyColor;
uniform vec4 uWeather, uAtmos;
uniform vec2 uWind, uResolution;
uniform float uDpr, uQuality;
uniform vec4 uPointer, uScroll, uWin;
uniform float uAltitude, uAltitudeVel;
uniform vec3 uCamPos, uCamForward;
uniform float uCamYaw, uCamPitch, uFovY;
uniform mat4 uViewProj, uInvViewProj;
#define uWsSkyAtlas uCloudLayer0
#define uWsCloudShadow uCloudShadowMap
uniform sampler2D uWsBlueNoise;
uniform highp sampler3D uWsNoise3D;
uniform float uWsSkyEnabled;
vec3 sampleWsSky(vec3 dir) {
  if (uWsSkyEnabled < 0.5) return vec3(0.0);
  return sampleBakedSky(dir);
}
`;

export function envGlsl(layout: UniformLayout = {}, stage: "vertex" | "fragment" = "fragment"): string {
  return (stage === "vertex" ? "#define WS_VERTEX_SHADER\n" : "") + ENV_GLSL + paramDeclarations(layout.params);
}

const NAMES = ["uTime", "uDt", "uFrame", "uTimeOfDay", "uSeason", "uSunDir", "uSunColor",
  "uMoonDir", "uMoonColor", "uKeyDir", "uKeyColor", "uWeather", "uAtmos", "uWind",
  "uResolution", "uDpr", "uQuality", "uPointer", "uScroll", "uAltitude", "uAltitudeVel",
  "uCamPos", "uCamForward", "uCamYaw", "uCamPitch", "uFovY", "uViewProj", "uInvViewProj", "uWin"];

/** Program must be current. Locations are cached at creation, data arrays reused.
 * Weather units: rain/snow intensity, fogBoost, visibility in km; exposure linear.
 * With no environment, directions/colors come from the supplied stage palette,
 * converting its +Z forward directions into the env ABI's -Z forward convention.
 */
export function createEnvBinder(gl: WebGL2RenderingContext, program: WebGLProgram, layout: UniformLayout = {}) {
  const u = uniformLocations(gl, program, NAMES);
  const extras = createParamSimBinder(gl, program, layout);
  const samplers = createSkySamplerBinder(gl, program);
  const scalar = (name: string, v: number) => { if (u[name] != null) gl.uniform1f(u[name]!, v); };
  const vec3 = (name: string, v: ArrayLike<number>, flip = false) => {
    if (u[name] != null) gl.uniform3f(u[name]!, v[0]!, v[1]!, flip ? -v[2]! : v[2]!);
  };
  return (data: ShaderPackFrameData): void => {
    samplers(data.sky);
    const e = data.environment, p = data.lighting, c = data.camera;
    scalar("uTime", data.time); scalar("uDt", data.dt); scalar("uFrame", data.frame);
    scalar("uTimeOfDay", data.timeOfDay); scalar("uSeason", data.season);
    vec3("uSunDir", e?.sunDir ?? p.sunDir, !e); vec3("uSunColor", e?.sunColor ?? p.sunCol);
    vec3("uMoonDir", e?.moonDir ?? p.moonDir, !e); vec3("uMoonColor", e?.moonColor ?? p.moonCol);
    vec3("uKeyDir", e?.keyDir ?? p.keyDir, !e); vec3("uKeyColor", e?.keyCol ?? p.keyCol);
    if (u.uWeather != null) gl.uniform4f(u.uWeather, e?.rainIntensity ?? 0,
      e?.precipType === 2 ? e.precipIntensity : 0, e?.wetness ?? 0, e?.lightning ?? 0);
    if (u.uAtmos != null) gl.uniform4f(u.uAtmos, e?.coverage ?? 0, e?.fogBoost ?? 0, e?.visibilityKm ?? 50, e?.exposure ?? 1);
    if (u.uWind != null) gl.uniform2f(u.uWind, e?.windVec[0] ?? 0, e?.windVec[1] ?? 0);
    if (u.uResolution != null) gl.uniform2f(u.uResolution, data.width, data.height);
    scalar("uDpr", data.dpr); scalar("uQuality", data.quality);
    if (u.uPointer != null) gl.uniform4fv(u.uPointer, c.uPointer);
    if (u.uScroll != null) gl.uniform4fv(u.uScroll, c.uScroll);
    scalar("uAltitude", c.uAltitude); scalar("uAltitudeVel", c.uAltitudeVel);
    vec3("uCamPos", c.uCamPos); vec3("uCamForward", c.uCamForward);
    scalar("uCamYaw", c.uCamYaw); scalar("uCamPitch", c.uCamPitch); scalar("uFovY", c.uFovY);
    if (u.uViewProj != null) gl.uniformMatrix4fv(u.uViewProj, false, c.uViewProj);
    if (u.uInvViewProj != null) gl.uniformMatrix4fv(u.uInvViewProj, false, c.uInvViewProj);
    if (u.uWin != null) gl.uniform4f(u.uWin, c.uWin[0]!, c.uWin[1]!, 0, c.uWin[3]!);
    extras(data);
  };
}
