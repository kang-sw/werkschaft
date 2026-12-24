import { createSkyBase } from "../scenery/sky-base.ts";
import { ABOVE_CLOUD_SEA_ENABLED_LAYERS, GROUND_ENABLED_LAYERS } from "../scenery/sky-profile.ts";
import type { SkyQualityProfileId } from "../scenery/sky-profile.ts";
import { SKY_BASE_GLSL } from "../scenery/sky-shaders.ts";
import type { RuntimeBlendFrame, SkyEnvironmentFrame, WeatherStatePayload, Vec3 } from "../scenery/types.ts";
import { GL3_COMMON_HEADER, GL3_FRAG_HELPERS } from "./shader-common.ts";
import type { Frame, Preset } from "./renderer.ts";

export type SkyProfileKey = "ground" | "cirrus" | null;
export function skyProfileKey(preset: Preset): SkyProfileKey {
  return preset === "earth" ? null : preset === "cloud" ? "cirrus" : "ground";
}
export const precipitationActive = (e: SkyEnvironmentFrame | null) =>
  !!e && e.precipEnabled && e.precipType > 0 && e.precipIntensity > 0.01;

export function stageLighting(e: SkyEnvironmentFrame): Frame["tp"] {
  const flip = (v: Vec3): Vec3 => [v[0], v[1], -v[2]];
  return { sunDir: flip(e.sunDir), moonDir: flip(e.moonDir), keyDir: flip(e.keyDir),
    sunElDeg: Math.asin(e.sunDir[1]) * 180 / Math.PI, sunCol: e.sunColor, moonCol: e.moonColor, keyCol: e.keyCol, zen: e.zenith,
    hor: e.horizon, glow: e.sunGlow, amb: e.ambientColor,
    stars: e.starAmt, night: e.nightFactor, mist: e.fogBoost + Math.max(0, e.haze - 0.85) };
}

export function createStageSky(gl: WebGL2RenderingContext) {
  let sky: ReturnType<typeof createSkyBase> | null = null;
  let profileKey: SkyProfileKey = null;
  let qualityProfile: SkyQualityProfileId | null = null;
  let payload: WeatherStatePayload | null = null;
  let runtime: RuntimeBlendFrame | undefined;
  let previousTime: number | undefined, ambientPaused = false;
  function restoreState() {
    sky?.applyWeatherState(payload);
    sky?.setRuntimeBlend(runtime);
    sky?.setAmbientPaused(ambientPaused);
  }
  /** Direct pack selection; the returned core remains owned by this adapter. */
  function selectProfile(spec: { profile: SkyQualityProfileId; layers: "ground" | "cirrus" } | null) {
    const next = spec?.layers ?? null, profile = spec?.profile ?? null;
    if (next === profileKey && profile === qualityProfile) return sky;
    sky?.dispose();
    sky = null; profileKey = null; qualityProfile = null; previousTime = undefined;
    if (spec) {
      sky = createSkyBase(gl, { profile: spec.profile,
        enabledLayers: next === "cirrus" ? ABOVE_CLOUD_SEA_ENABLED_LAYERS : GROUND_ENABLED_LAYERS });
      profileKey = next; qualityProfile = profile;
      restoreState();
    }
    return sky;
  }
  return {
    selectProfile,
    setPreset(preset: Preset) {
      const next = skyProfileKey(preset);
      selectProfile(next ? { profile: "rail-compact", layers: next } : null);
    },
    applyWeatherState(next: WeatherStatePayload | null) {
      payload = next === null ? null : { ...next };
      restoreState();
    },
    setRuntimeBlend(next: RuntimeBlendFrame) { runtime = next; sky?.setRuntimeBlend(next); },
    setAmbientPaused(paused: boolean) { ambientPaused = !!paused; sky?.setAmbientPaused(ambientPaused); },
    update(time: number) {
      if (!sky) return null;
      const dt = previousTime === undefined ? 0 : Math.min(0.2, Math.max(0, time - previousTime));
      previousTime = time;
      sky.stepBake(dt, time);
      return sky.getEnvironmentFrame();
    },
    bind(program: WebGLProgram) { sky?.bindSamplers(gl, program, 0); },
    getProfileKey: () => profileKey,
    getPrecipCount: () => sky?.getProfile().precipCount ?? 0,
    /** Bounded work only: a requested sky is baking or crossfading. */
    isTransitioning: () => !!sky && sky.isTransitioning(),
    needsActiveCadence: () => !!sky && (sky.isTransitioning() || (profileKey === "ground" && precipitationActive(sky.getEnvironmentFrame()))),
    dispose() { sky?.dispose(); sky = null; profileKey = null; qualityProfile = null; previousTime = undefined; },
  };
}

// Only terrestrial consumers use these declarations. Excluded shaders keep the
// original common header and helpers byte-for-byte.
export const STAGE_WEATHER_UNIFORMS = `
uniform vec4 uStageFog;
uniform vec4 uWeatherEnv;
uniform vec4 uAtmosphereExt;
uniform vec4 uSeasonTint;
`;
export const STAGE_WEATHER_HELPERS = `
vec3 stageHaze(vec3 rd) { return uStageFog.rgb; }
vec3 stageSurface(vec3 albedo, float up) {
  vec3 tinted = albedo * uSeasonTint.rgb * (1.0 - 0.27 * uWeatherEnv.x);
  return mix(tinted, vec3(0.76, 0.83, 0.88), clamp(uWeatherEnv.y * up, 0.0, 0.88));
}
vec3 stageWeather(vec3 col, float distanceToCamera) {
  float fog = 1.0 - exp(-distanceToCamera * (uStageFog.w + 0.003 * max(uAtmosphereExt.x, 0.0)));
  return mix(col, uStageFog.rgb, fog) + vec3(0.42, 0.52, 0.76) * uWeatherEnv.w * 0.55;
}
`;

export const TERRESTRIAL_SKY_HEADER = GL3_COMMON_HEADER
  .replace("uniform vec3 uSunDir;\n", "")
  .replace("uniform vec3 uMoonDir;\n", "") + SKY_BASE_GLSL + `
uniform vec4 uStageFog;
vec3 stageSunDir() { return vec3(uSunDir.x, uSunDir.y, -uSunDir.z); }
vec3 stageMoonDir() { return vec3(uMoonDir.x, uMoonDir.y, -uMoonDir.z); }
vec3 sampleStageSkyLinear(vec3 rd) {
  vec4 s = sampleBakedSkyRGBA(vec3(rd.x, rd.y, -rd.z));
  return max(s.rgb, vec3(0.0)) * max(uSkyTint.w, 0.25);
}
`;
export const TERRESTRIAL_SKY_HELPERS = GL3_FRAG_HELPERS
  .replaceAll("uSunDir", "stageSunDir()")
  .replaceAll("uMoonDir", "stageMoonDir()")
  + STAGE_WEATHER_HELPERS + `
vec2 glassUv(){ return gl_FragCoord.xy / uDpr / uWin.y; }
float pxWorld(float t){ return t / (F * uWin.y * uDpr); }
`;

export function stageWeatherBinder(gl: WebGL2RenderingContext, program: WebGLProgram) {
  const fog = gl.getUniformLocation(program, "uStageFog");
  const weather = gl.getUniformLocation(program, "uWeatherEnv");
  const atmosphere = gl.getUniformLocation(program, "uAtmosphereExt");
  const season = gl.getUniformLocation(program, "uSeasonTint");
  return (e: SkyEnvironmentFrame) => {
    gl.uniform4f(fog, ...e.fogColor, e.fogDensity * 30);
    gl.uniform4f(weather, e.wetness, e.snowCover, e.rainIntensity, e.lightning);
    gl.uniform4f(atmosphere, e.fogBoost, e.overcast, e.nightFactor, e.precipType);
    gl.uniform4f(season, ...e.seasonTint, e.season === "spring" ? 0 : e.season === "summer" ? 1 : e.season === "autumn" ? 2 : 3);
  };
}
