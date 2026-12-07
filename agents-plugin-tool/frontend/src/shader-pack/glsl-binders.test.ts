import assert from "node:assert/strict";
import test from "node:test";
import { PackCamera } from "./camera.ts";
import { createEnvBinder } from "./glsl-env.ts";
import { createStageCompatBinder } from "./glsl-stage-compat.ts";
import { createSkySamplerBinder, disposeSkySamplerTextures, WS_SKY_UNITS } from "./sky-samplers.ts";
import { stageLighting } from "../companion-stage/sky-adapter.ts";
import { evaluateRuntimeBlend } from "../scenery/runtime-blend.ts";
import type { SkyEnvironmentFrame } from "../scenery/types.ts";
import type { ShaderPackFrameData, UniformLayout } from "./frame-data.ts";

function recordingGl(missing = new Set<string>()) {
  const lookups = new Map<string, number>();
  const values = new Map<string, { method: string; args: unknown[] }>();
  const calls: string[] = [];
  const textures = new Set<object>();
  const bound = new Map<string, unknown>();
  let active = 100, id = 0, uploads = 0;
  const g: Record<string, unknown> = {
    TEXTURE0: 100, TEXTURE_2D: 2, TEXTURE_3D: 3, ACTIVE_TEXTURE: 4,
    TEXTURE_BINDING_2D: 5, TEXTURE_BINDING_3D: 6, TEXTURE_MIN_FILTER: 7, TEXTURE_MAG_FILTER: 8,
    TEXTURE_WRAP_S: 9, TEXTURE_WRAP_T: 10, TEXTURE_WRAP_R: 11,
    NEAREST: 12, REPEAT: 13, RGBA8: 14, RGBA: 15, RED: 16, R8: 17, UNSIGNED_BYTE: 18,
    getUniformLocation: (_: unknown, name: string) => {
      lookups.set(name, (lookups.get(name) ?? 0) + 1);
      return missing.has(name) ? null : { name };
    },
    createTexture: () => { const texture = { id: ++id }; textures.add(texture); return texture; },
    deleteTexture: (texture: object) => { textures.delete(texture); },
    isTexture: (texture: object) => textures.has(texture),
    activeTexture: (unit: number) => { active = unit; },
    bindTexture: (target: number, texture: unknown) => { bound.set(active - 100 + ":" + target, texture); },
    getParameter: (name: number) => name === 4 ? active : bound.get(active - 100 + ":" + (name === 5 ? 2 : 3)) ?? null,
    texParameteri: () => {},
    texImage2D: () => { uploads++; },
    texImage3D: () => { uploads++; },
  };
  for (const method of ["uniform1f", "uniform1i", "uniform2f", "uniform3f", "uniform4f",
    "uniform1fv", "uniform2fv", "uniform3fv", "uniform4fv", "uniformMatrix4fv"]) {
    g[method] = (location: { name: string } | null, ...args: unknown[]) => {
      assert.notEqual(location, null, "binders must skip null locations");
      const name = location!.name;
      calls.push(name);
      values.set(name, { method, args: args.map(a => ArrayBuffer.isView(a) ? Array.from(a as Float32Array) : a) });
    };
  }
  return { gl: g as unknown as WebGL2RenderingContext, lookups, values, calls, bound, textures,
    uploads: () => uploads, active: () => active };
}
const program = {} as WebGLProgram;
const environment: SkyEnvironmentFrame = {
  time: 3, dt: .016, preset: "summer", weather: "rain", season: "summer", tod: "day",
  style: "realistic", seed: 1, archetype: "auto", resolvedArchetype: "cumulus_street",
  styleWeights: [1, 0, 0], sunDir: [.1, .8, -.6], sunColor: [1, .9, .8],
  moonDir: [-.1, -.8, .6], moonColor: [.1, .2, .3], keyDir: [.3, .6, -.4], keyCol: [.9, .7, .5],
  mid: [.4, .5, .6], sunGlow: [.8, .5, .2], starAmt: .13, profileId: "rail-compact",
  enabledLayers: ["cirrus"], ambientColor: [.2, .3, .4], fogColor: [.4, .5, .6],
  fogDensity: .002, zenith: [.1, .2, .4], horizon: [.5, .6, .7], haze: 1.1,
  exposure: 1.3, windVec: [2, 3], windSpeed: 3.6, windAngleDeg: 0, coverage: .7, cloudBaseM: 1000,
  cloudsEnabled: true, precipEnabled: true, wetness: .8, snowCover: .1, rainIntensity: .6,
  precipType: 1, precipIntensity: .6, overcast: .7, fogBoost: .2, nightFactor: .3,
  visibilityKm: 20, lightning: .4, seasonTint: [.9, 1, .8],
};
function frame(): ShaderPackFrameData {
  const camera = new PackCamera("companionStage").uniforms;
  camera.uWin.set([640, 480, 111, .5]);
  camera.uScroll.set([.25, .5, .75, 111]);
  camera.uAltitude = 2; camera.uAltitudeVel = 3;
  return { time: 5, dt: .02, frame: 12, timeOfDay: 14, season: 1, environment,
    lighting: stageLighting(environment), projection: new Float32Array([1, 2, 3, 4]),
    width: 1280, height: 960, dpr: 2, quality: 1, camera, params: {}, simUniforms: {}, sky: null };
}
const layout: UniformLayout = {
  params: {
    gain: { type: "float", default: .75 }, count: { type: "int", default: 3 },
    enabled: { type: "bool", default: false }, offset: { type: "vec2", default: [1, 2] },
    color: { type: "color", default: [.5, .6, .7] }, axis: { type: "vec3", default: [1, 0, 0] },
    rect: { type: "vec4", default: [1, 2, 3, 4] },
  },
  simUniforms: ["uBreach", "uBreachT", "uWater", "uWaterTex"],
};

test("env binds the ABI, typed params, sim vectors, sky flag and cached locations", () => {
  const s = recordingGl(), data = frame();
  data.params = { gain: .9, count: 4, enabled: true, offset: [4, 5], color: [.2, .3, .4] };
  data.simUniforms = { uBreach: new Float32Array([1, 2, 3, 4]), uBreachT: new Float32Array([5, 6, 7, 8]),
    uWater: new Float32Array([9, 10, 11, 12]), uWaterTex: new Float32Array([13, 14, 15, 16]) };
  const bind = createEnvBinder(s.gl, program, layout);
  const lookedUp = [...s.lookups];
  bind(data);
  const value = (name: string) => s.values.get(name)!.args;
  assert.deepEqual(value("uTime"), [5]); assert.deepEqual(value("uDt"), [.02]);
  assert.deepEqual(value("uFrame"), [12]); assert.deepEqual(value("uTimeOfDay"), [14]); assert.deepEqual(value("uSeason"), [1]);
  assert.deepEqual(value("uResolution"), [1280, 960]); assert.deepEqual(value("uWin"), [640, 480, 0, .5]);
  assert.deepEqual(value("uSunDir"), environment.sunDir); assert.deepEqual(value("uMoonDir"), environment.moonDir);
  assert.deepEqual(value("uSunColor"), environment.sunColor); assert.deepEqual(value("uMoonColor"), environment.moonColor);
  assert.deepEqual(value("uKeyDir"), environment.keyDir); assert.deepEqual(value("uKeyColor"), environment.keyCol);
  assert.deepEqual(value("uWeather"), [.6, 0, .8, .4]); assert.deepEqual(value("uAtmos"), [.7, .2, 20, 1.3]);
  assert.deepEqual(value("uWind"), [2, 3]); assert.deepEqual(value("uScroll"), [[.25, .5, .75, 111]]);
  assert.deepEqual(value("uViewProj"), [false, Array.from(data.camera.uViewProj)]);
  assert.deepEqual(value("uInvViewProj"), [false, Array.from(data.camera.uInvViewProj)]);
  assert.deepEqual(s.values.get("uParam_gain"), { method: "uniform1f", args: [.9] });
  assert.deepEqual(s.values.get("uParam_count"), { method: "uniform1i", args: [4] });
  assert.deepEqual(s.values.get("uParam_enabled"), { method: "uniform1i", args: [1] });
  assert.deepEqual(value("uParam_offset"), [[4, 5]]);
  assert.deepEqual(value("uParam_color"), [[.2, .3, .4]]);
  assert.deepEqual(value("uParam_axis"), [[1, 0, 0]]);
  assert.deepEqual(value("uParam_rect"), [[1, 2, 3, 4]]);
  assert.deepEqual(value("uBreach"), [[1, 2, 3, 4]]);
  assert.deepEqual(value("uWaterTex"), [[13, 14, 15, 16]]);
  assert.deepEqual(value("uWsSkyEnabled"), [0]);
  assert.equal(data.camera.uWin[2], 111, "binding must not mutate camera data");
  data.environment = { ...environment, precipType: 2, precipIntensity: .9 };
  bind(data); assert.deepEqual(value("uWeather"), [.6, .9, .8, .4]);
  data.environment = null; bind(data);
  assert.deepEqual(value("uSunDir"), environment.sunDir);
  assert.deepEqual(value("uWeather"), [0, 0, 0, 0]); assert.deepEqual(value("uAtmos"), [0, 0, 50, 1]);
  assert.deepEqual([...s.lookups], lookedUp);
  assert.ok([...s.lookups.values()].every(n => n === 1));
});

test("env receives the canonical rain coverage floor", () => {
  const s = recordingGl(), data = frame();
  const weather = evaluateRuntimeBlend(new Date(2024, 6, 15, 12), 0,
    { weather: "rain", coverage: .2, precipitationIntensity: .38 }).weatherState;
  data.environment = { ...environment, coverage: weather.coverage!, precipType: weather.precipType!,
    precipIntensity: weather.precipIntensity!, rainIntensity: weather.precipType === 1 ? weather.precipIntensity! : 0 };
  const bind = createEnvBinder(s.gl, program);
  bind(data);
  const floor = .84 + (.98 - .84) * .38;
  assert.equal(s.values.get("uAtmos")!.args[0], floor);
});

test("stage binder matches production lighting/weather uploads and leaves baked directions to sky", () => {
  const s = recordingGl(), data = frame();
  let skyBinds = 0;
  data.sky = {
    bindSamplers: (p, first) => {
      assert.equal(p, program); assert.equal(first, 0); skyBinds++;
      // The production callback owns raw sky-space directions.
      s.values.set("uSunDir", { method: "sky", args: environment.sunDir });
      s.values.set("uMoonDir", { method: "sky", args: environment.moonDir });
    }, getNoiseTexture: () => null,
  };
  const bind = createStageCompatBinder(s.gl, program, { ...layout, bakedSky: true });
  const before = [...s.lookups], tp = data.lighting;
  bind(data);
  const value = (name: string) => s.values.get(name)!.args;
  assert.deepEqual(value("uRes"), [1280, 960]); assert.deepEqual(value("uWin"), [640, 480, 0, .5]);
  assert.deepEqual(value("uProjection"), [1, 2, 3, 4]);
  for (const [name, expected] of [
    ["uSunCol", tp.sunCol], ["uMoonCol", tp.moonCol], ["uKeyDir", tp.keyDir], ["uKeyCol", tp.keyCol],
    ["uZen", tp.zen], ["uHor", tp.hor], ["uGlow", tp.glow], ["uAmb", tp.amb],
  ] as const) assert.deepEqual(value(name), expected);
  assert.equal(s.values.get("uSunDir")!.method, "sky"); assert.equal(s.values.get("uMoonDir")!.method, "sky");
  assert.deepEqual(value("uMisc"), [tp.stars, tp.night, 14, tp.mist]);
  assert.deepEqual(value("uStageFog"), [.4, .5, .6, .002 * 30]);
  assert.deepEqual(value("uWeatherEnv"), [.8, .1, .6, .4]);
  assert.deepEqual(value("uAtmosphereExt"), [.2, .7, .3, 1]);
  assert.deepEqual(value("uSeasonTint"), [.9, 1, .8, 1]);
  assert.deepEqual(value("uAltitude"), [2]); assert.deepEqual(value("uAltitudeVel"), [3]);
  bind(data);
  assert.equal(skyBinds, 2); assert.deepEqual([...s.lookups], before);
  assert.ok([...s.lookups.values()].every(n => n === 1));

  const common = recordingGl(), plain = createStageCompatBinder(common.gl, program, { bakedSky: false });
  plain(data);
  assert.equal(skyBinds, 2, "common shaders must not invoke sky binding");
  assert.deepEqual(common.values.get("uSunDir")!.args, tp.sunDir);
  assert.deepEqual(common.values.get("uMoonDir")!.args, tp.moonDir);
  data.sky = null; data.environment = null; bind(data);
  assert.deepEqual(value("uSunDir"), environment.sunDir);
  assert.deepEqual(value("uMoonDir"), environment.moonDir);
});

test("null uniform locations are skipped by both binders, including production weather binder", () => {
  // Discover the actual locations at setup, then model a program optimizing all out.
  const probe = recordingGl();
  createEnvBinder(probe.gl, program, layout);
  createStageCompatBinder(probe.gl, program, layout);
  const s = recordingGl(new Set(probe.lookups.keys()));
  const env = createEnvBinder(s.gl, program, layout), stage = createStageCompatBinder(s.gl, program, layout);
  const before = [...s.lookups];
  env(frame()); stage(frame()); env(frame()); stage(frame());
  assert.deepEqual(s.calls, []);
  assert.deepEqual([...s.lookups], before);
});

test("sky sampler units always have correctly typed textures, reuse setup and rebuild after loss", () => {
  const s = recordingGl(), bind = createSkySamplerBinder(s.gl, program);
  assert.equal(WS_SKY_UNITS.count, 11);
  assert.equal(WS_SKY_UNITS.prevFirst, 7);
  const uploads = s.uploads();
  assert.equal(uploads, 3, "two fallback textures and one blue noise tile");
  bind(null);
  for (const [i, name] of ["uCloudPrev0", "uCloudPrev1", "uCloudPrev3", "uCloudShadowPrev"].entries()) {
    assert.deepEqual(s.values.get(name)!.args, [7 + i]);
    assert.equal(s.bound.get(`${7 + i}:2`), s.bound.get("0:2"));
  }
  assert.deepEqual(s.values.get("uCloudFade")!.args, [1, 1, 1, 1]);
  for (let unit = 0; unit < 6; unit++) assert.ok(s.bound.get(unit + ":2"));
  assert.ok(s.bound.get("6:3"));
  assert.deepEqual(s.values.get("uWsNoise3D")!.args, [6]);
  assert.deepEqual(s.values.get("uWsBlueNoise")!.args, [5]);
  assert.deepEqual(s.values.get("uCloudShadowMap")!.args, [4]);
  assert.notEqual(s.values.get("uWsNoise3D")!.args[0], s.values.get("uWsBlueNoise")!.args[0]);
  const noise = s.gl.createTexture()!;
  const cloud = s.gl.createTexture()!;
  bind({
    bindSamplers: (_, first, prev) => {
      assert.equal(prev, 7);
      for (let i = 0; i < 4; i++) { s.gl.activeTexture(s.gl.TEXTURE0 + prev! + i); s.gl.bindTexture(s.gl.TEXTURE_2D, cloud); }
      s.gl.uniform4f(s.gl.getUniformLocation(program, "uCloudFade"), .1, .2, .3, .4);
      for (let i = 0; i < 5; i++) { s.gl.activeTexture(s.gl.TEXTURE0 + (first ?? 0) + i); s.gl.bindTexture(s.gl.TEXTURE_2D, cloud); }
    }, getNoiseTexture: () => noise,
  });
  assert.equal(s.bound.get("0:2"), cloud); assert.equal(s.bound.get("4:2"), cloud);
  assert.equal(s.bound.get("10:2"), cloud);
  assert.deepEqual(s.values.get("uCloudFade")!.args, [.1, .2, .3, .4]);
  assert.equal(s.bound.get("6:3"), noise); assert.deepEqual(s.values.get("uWsSkyEnabled")!.args, [1]);
  bind(null);
  assert.notEqual(s.bound.get("0:2"), cloud); assert.notEqual(s.bound.get("6:3"), noise);
  assert.equal(s.active(), s.gl.TEXTURE0);
  createSkySamplerBinder(s.gl, {} as WebGLProgram);
  assert.equal(s.uploads(), uploads);
  s.textures.clear(); // Context restoration invalidates texture objects.
  const restored = createSkySamplerBinder(s.gl, program);
  assert.equal(s.uploads(), uploads * 2); restored(null);
  disposeSkySamplerTextures(s.gl);
  assert.equal(s.textures.size, 0);
});
