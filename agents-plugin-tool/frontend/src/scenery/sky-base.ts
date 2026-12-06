import { compileProgramSteps } from './math-utils.ts';
import { runInitSync, runInitAsync, trackInitResources } from './init-tasks.ts';
import type { InitTasks } from './init-tasks.ts';
import {createSkyBakeSetup} from './sky-bake-setup.ts';
import {clamp, lerp, mod, smoothstep, DEG, mulberry32} from './math-utils.ts';
import {LAYER_COUNT, SHADOW_SCALES, SHADOW_FACTORS, FULLSCREEN_VERTEX, SKY_BACKDROP_VERTEX, SKY_BACKDROP_FRAGMENT, HERO_FRAGMENT, PUFF_FRAGMENT, CIRRUS_FRAGMENT, SHADOW_FRAGMENT, MIX_FRAGMENT, DEBUG_LAYER_FRAGMENT, PRECIP_VERTEX, PRECIP_FRAGMENT, } from './sky-shaders.ts';

import {SKY_STYLES, SKY_ARCHETYPES, defaultDailySeed, normalizeSeed, hashSeed, resolveArchetype, seedOffsetsFor, archetypeTraits, WEATHER_MODES, SEASONS, TOD_MODES, wmoToWeatherState, PRESET_DATA, QUALITY, PREVIEW_QUALITY, MORPH_MODES, TILE_W, TILE_H, SHADOW_UNIT, BURST_ORDER, ROUND_ROBIN, MORPH_FADE, BURST_FADE, SWEEP_REF_M, RISE_SPEED, SUN_REBAKE_RAD, STATS_WINDOW, computeSunDirection, computeMoonLighting, gradePalette} from './sky-presets.ts';
import {buildSeededComposition} from './sky-composition.ts';
import type {RuntimeBlendFrame, WeatherStatePayload, SkyPalette, Vec3, EnvironmentState, SkyEnvironmentFrame, ConcreteSkyArchetypeId, WeatherModeId, SeasonId, TodId, SkyStyleId, SkyArchetypeId, PrecipType} from './types.ts';
import {makeTarget, makeSolid, buildNoiseSteps, saveGL, restoreGL, SAVE_CAPS} from './sky-gl.ts';
import {createSkyDraw} from './sky-draw.ts';
import type {SkyOptions, SkyParams, SkyResources, SkySnapshot, SkyUnit} from './sky-engine-types.ts';
import {resolveSkyProfile} from './sky-profile.ts';
const nowMs = () => performance.now();
function angleBetween(a: number[], b: number[]) {
  return Math.acos(clamp(a[0]! * b[0]! + a[1]! * b[1]! + a[2]! * b[2]!, -1, 1));
}



function* buildSkyResources(context: WebGL2RenderingContext, profile: ReturnType<typeof resolveSkyProfile>, tasks: InitTasks): Generator<string, SkyResources, void> {
  if (!context || typeof context.texStorage3D !== 'function') {
    throw new Error('sky-base.js requires a WebGL2 context');
  }
  const resources = trackInitResources(context), gl = resources.gl;
  const saved = saveGL(gl);
  const made = { targets: [], programs: [], units: [], profile, noiseSize: profile.noiseSize, precipCount: profile.precipCount } as unknown as SkyResources;
  let complete = false;
  try {
    gl.activeTexture(gl.TEXTURE0);
    made.vao = gl.createVertexArray();
    made.fallbackLayer = makeSolid(gl, [0, 0, 0, 0], gl.CLAMP_TO_EDGE);
    made.fallbackShadow = makeSolid(gl, [255, 255, 255, 255], gl.REPEAT);
    yield 'sky context prep';
    for (const [key, vs, fs] of [
      ['hero', FULLSCREEN_VERTEX, HERO_FRAGMENT],
      ['puff', FULLSCREEN_VERTEX, PUFF_FRAGMENT],
      ['cirrus', FULLSCREEN_VERTEX, CIRRUS_FRAGMENT],
      ['shadow', FULLSCREEN_VERTEX, SHADOW_FRAGMENT],
      ['mix', FULLSCREEN_VERTEX, MIX_FRAGMENT],
      ['backdrop', SKY_BACKDROP_VERTEX, SKY_BACKDROP_FRAGMENT],
      ['debug', FULLSCREEN_VERTEX, DEBUG_LAYER_FRAGMENT],
      ['precip', PRECIP_VERTEX, PRECIP_FRAGMENT],
    ] as const) {
      made[key]! = yield* compileProgramSteps(gl, vs, fs, 'sky ' + key, tasks.parallelCompile);
      made.programs.push(made[key]!);
    }

    made.noise = yield* buildNoiseSteps(gl, made.vao, tasks.parallelCompile, profile.noiseSize);
    const quad = new Float32Array([
      -1, -1, 1, -1, 1, 1,
      -1, -1, 1, 1, -1, 1,
    ]);
    const drops = new Float32Array(profile.precipCount * 4);
    const prng = mulberry32(9021);
    for (let i = 0; i < profile.precipCount; i++) {
      drops[i * 4 + 0]! = prng();
      drops[i * 4 + 1]! = prng();
      drops[i * 4 + 2]! = prng();

      drops[i * 4 + 3]! = (i + prng()) / profile.precipCount;
    }
    made.precipVao = gl.createVertexArray();
    gl.bindVertexArray(made.precipVao);
    made.precipQuadBuf = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, made.precipQuadBuf);
    gl.bufferData(gl.ARRAY_BUFFER, quad, gl.STATIC_DRAW);
    gl.enableVertexAttribArray(0);
    gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 0, 0);
    made.precipInstBuf = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, made.precipInstBuf);
    gl.bufferData(gl.ARRAY_BUFFER, drops, gl.STATIC_DRAW);
    gl.enableVertexAttribArray(1);
    gl.vertexAttribPointer(1, 4, gl.FLOAT, false, 0, 0);
    gl.vertexAttribDivisor(1, 1);
    gl.bindVertexArray(null);
    yield 'sky precipitation geometry';
    for (let i = 0; i <= SHADOW_UNIT; i++) {
      if (i === 2 || !profile.enabledMask[i]) { made.units.push(null); continue; }
      const isShadow = i === SHADOW_UNIT;
      const spec = isShadow ? undefined : profile.layers[i]!;
      const w = isShadow ? profile.shadowSize : spec!.w;
      const h = isShadow ? profile.shadowSize : spec!.h;
      const wrapT = isShadow ? gl.REPEAT : gl.CLAMP_TO_EDGE;
      const target = () => {
        const t = makeTarget(gl, w, h, gl.REPEAT, wrapT);
        made.targets.push(t);
        return t;
      };
      const cols = Math.ceil(w / TILE_W), rows = Math.ceil(h / TILE_H);
      made.units.push({
        index: i, spec, w, h, cols, rows, tiles: cols * rows,
        A: target(), B: target(), S: target(), D: target(),
        fade: 1, fadeDur: 1, stage: null, snap: null,
      });
      yield 'sky render targets';
    }
    complete = true;
    return made;
  } finally {
    if (complete) resources.release(); else resources.dispose();
    restoreGL(gl, saved);
  }
}

function destroySkyResources(gl: WebGL2RenderingContext, res: SkyResources) {
  for (const t of res.targets) { gl.deleteFramebuffer(t.fbo); gl.deleteTexture(t.tex); }
  for (const p of res.programs) gl.deleteProgram(p.program);
  for (const tex of [res.noise, res.fallbackLayer, res.fallbackShadow]) if (tex) gl.deleteTexture(tex);
  for (const vao of [res.vao, res.precipVao]) if (vao) gl.deleteVertexArray(vao);
  for (const buf of [res.precipQuadBuf, res.precipInstBuf]) if (buf) gl.deleteBuffer(buf);
}

export function createSkyBase(gl: WebGL2RenderingContext, options: SkyOptions = {}, tasks: InitTasks = {}) {
  const profile = resolveSkyProfile(options.profile, options.enabledLayers);
  return assembleSkyBase(gl, options, profile, runInitSync(buildSkyResources(gl, profile, tasks), tasks));
}
export async function createSkyBaseAsync(gl: WebGL2RenderingContext, options: SkyOptions = {}, tasks: InitTasks = {}) {
  const profile = resolveSkyProfile(options.profile, options.enabledLayers);
  return assembleSkyBase(gl, options, profile, await runInitAsync(buildSkyResources(gl, profile, tasks), tasks));
}

function assembleSkyBase(gl: WebGL2RenderingContext, options: SkyOptions, profile: ReturnType<typeof resolveSkyProfile>, initialResources: SkyResources) {
  const morphOrder = ROUND_ROBIN.filter(i => i !== 2 && profile.enabledMask[i]);
  let pendingPreviews: number[] = [];
  let fadeCursor = 0;
  const fadeDebt = [0, 0, 0, 0, 0];
  const burstFade = [false, false, false, false, false];
  let res: SkyResources | null = initialResources;
  let contextDirty = false;
  let disposed = false;
  let cold = true;
  let ready = false;
  const locCache = new WeakMap<WebGLProgram, Record<string, WebGLUniformLocation | null>>();

  const params: SkyParams = {
    preset: 'summer',
    weather: 'partly_cloudy',
    season: 'summer',
    tod: 'day',
    style: 'realistic',
    seed: defaultDailySeed(),
    archetype: 'auto',
    sunElevationDeg: 44,
    sunAzimuthDeg: -48,
    windSpeed: 7.5,
    windAngleDeg: 64,
    coverage: 0.38,
    cloudBaseM: 1250,
    haze: 1.0,
    overcast: 0.0,
    fogBoost: 0.0,
    wetness: 0.0,
    snowCover: 0.0,
    precipType: 0,
    precipIntensity: 0.0,
    visibilityKm: 20,
    nightFactor: 0.0,
    refAltitudeM: 0,
    quality: 'balanced',
    morphTickMode: 'slow',
    cloudsEnabled: true,
    precipEnabled: true,
  };

  const defaults = {...params};
  let userSeed = options.seed !== undefined ? normalizeSeed(options.seed) : params.seed;
  let runtimeFrame: RuntimeBlendFrame | undefined;
  let todOverride = false, seasonOverride = false;
  function resolvedSeason() {
    const fixed = SEASONS[params.season] || SEASONS.summer!;
    return runtimeFrame && !seasonOverride ? {tint: runtimeFrame.seasonTintRgb, numId: runtimeFrame.seasonNumId, baseSnow: runtimeFrame.baseSnow} : fixed;
  }
  const effectiveWindSpeed = () => Math.max(0, params.windSpeed + (runtimeFrame?.windSpeedDelta ?? 0));
  const effectiveCloudBase = () => params.cloudBaseM + (runtimeFrame?.cloudBaseDeltaM ?? 0);
  function setRuntimeBlend(frame?: RuntimeBlendFrame) {
    runtimeFrame = frame;
    if (frame && !todOverride) {
      sunW = computeSunDirection(frame.sunElevationDeg, frame.sunAzimuthDeg);
      params.nightFactor = frame.nightFactor;
    } else { sunW = computeSunDirection(params.sunElevationDeg, params.sunAzimuthDeg); params.nightFactor = TOD_MODES[params.tod]!.nightFactor; }
    palette = null;
    updateWind();
  }
  let presetChanged = true;
  let compositionDirty = true;
  let sunW = computeSunDirection(params.sunElevationDeg, params.sunAzimuthDeg);
  let palette: SkyPalette | null = null;

  const styleWeights = [1, 0, 0];
  let targetStyleWeights = [1, 0, 0];

  const theta = [0, 0, 0, 0];
  const omega = [0, 0, 0, 0];
  const shadowShift = [[0, 0], [0, 0], [0, 0]];
  let windVec = [0, 0];
  let evo = 0;
  let simTime = 0;
  let lightning = 0;
  let nextLightningAt = 3.2;
  let lightningAge = 99;
  let lastDt = 1 / 60;
  let lastNow: number | null = null;
  let frameDt = 1 / 60;

  let rr = 0;
  let morphTick = 0;
  let morphCycleCount = 0;
  let activeBakeLayer = -1;
  let bakePxThisFrame = 0;
  let compositePxThisFrame = 0;
  let bakeMs = 0;
  const pxHistory = new Float64Array(STATS_WINDOW);
  let pxHead = 0, pxFilled = 0, pxSum = 0;
  const compCache = new Map<string, ReturnType<typeof buildSeededComposition>>();

  const canvas = gl.canvas;
  const onLost = (event: Event) => { event.preventDefault(); contextDirty = true; };
  if (canvas && typeof canvas.addEventListener === 'function') {
    canvas.addEventListener('webglcontextlost', onLost);
  }

  function destroyResources() {
    if (!res) return;
    if (!contextDirty && !gl.isContextLost()) {
      destroySkyResources(gl, res);
    }
    res = null;
  }

  function build() {
    res = runInitSync(buildSkyResources(gl, profile, {}));
    contextDirty = false;
    cold = true;
    ready = false;
    pendingPreviews = [];
    fadeDebt.fill(0);
    burstFade.fill(false);
    fadeCursor = 0;
  }

  const num = (v: unknown) => (v === null || v === undefined || v === '' ? null : (Number.isFinite(Number(v)) ? Number(v) : null));

  function updateWind() {
    const wa = params.windAngleDeg * DEG;
    const wx = Math.sin(wa) * effectiveWindSpeed();
    const wz = -Math.cos(wa) * effectiveWindSpeed();
    windVec = [wx, wz];
    const lateral = wx;
    for (let i = 0; i < LAYER_COUNT; i++) {
      omega[i]! = lateral * profile.layers[i]!.sweep / SWEEP_REF_M;
    }
  }

  function effectiveSnowCover() {
    const S = resolvedSeason();
    return clamp(Math.max(params.snowCover, S.baseSnow) + (params.season === 'winter' && params.weather === 'snow' ? 0.12 : 0), 0, 1);
  }

  function resolvedArchetype() {
    return resolveArchetype(params.seed, params.archetype, params.weather);
  }

  function setSeed(nextSeed: unknown) {
    const s = normalizeSeed(nextSeed);
    userSeed = s;
    if (s !== params.seed) {
      params.seed = s;
      compositionDirty = true;
    }
    return params.seed;
  }

  function randomizeSeed() {

    const prevArch = resolvedArchetype();
    const raw = (Math.floor(Date.now() % 100000000) ^ Math.imul(params.seed, 1664525) ^ Math.floor(Math.random() * 0x7fffffff)) >>> 0;
    let next = normalizeSeed(hashSeed(raw, params.seed));
    if (params.archetype === 'auto') {

      for (let attempt = 0; attempt < 6; attempt++) {
        if (resolveArchetype(next, 'auto', params.weather) !== prevArch) break;
        next = normalizeSeed(hashSeed(next, attempt + 17));
      }
    }
    params.seed = next;
    userSeed = next;
    compositionDirty = true;
    return params.seed;
  }

  function applyWeatherState(payload: WeatherStatePayload | null) {
    const {quality,morphTickMode,cloudsEnabled,precipEnabled,refAltitudeM} = params;
    Object.assign(params, defaults, {seed:userSeed,quality,morphTickMode,cloudsEnabled,precipEnabled,refAltitudeM});
    palette = null; presetChanged = true; compositionDirty = true;
    lightning = 0; lightningAge = 99;
    todOverride = payload?.tod !== undefined;
    seasonOverride = payload?.season !== undefined;
    payload = payload ?? {};

    const src = payload.wmoCode != null ? wmoToWeatherState(payload.wmoCode, payload) : payload;
    const patch: SkyOptions = {};
    const prevArch = resolvedArchetype();

    if (typeof src.weather === 'string') {
      const wid = src.weather.trim().toLowerCase();
      const W = WEATHER_MODES[wid]!;
      if (W) {
        params.weather = W.id;
        params.overcast = W.overcast;
        params.fogBoost = W.fogBoost;
        params.wetness = W.wetness;
        params.snowCover = W.snowCover;
        params.precipType = W.precipType;
        params.precipIntensity = W.precipIntensity;
        params.visibilityKm = W.visibilityKm;
        patch.coverage = W.coverage;
        patch.cloudBaseM = W.cloudBaseM;
        patch.windSpeed = W.windSpeed;
        patch.windAngleDeg = W.windAngleDeg;
        patch.haze = W.haze;
        if (W.id === 'thunderstorm') {
          nextLightningAt = simTime + 1.8;
          lightningAge = 99;
        } else {
          lightning = 0;
          lightningAge = 99;
        }
      }
    }

    if (typeof src.season === 'string') {
      const sid = src.season.trim().toLowerCase();
      if (SEASONS[sid]!) params.season = sid;
    }

    if (typeof src.tod === 'string') {
      const tid = src.tod.trim().toLowerCase();
      const T = TOD_MODES[tid]!;
      if (T) {
        params.tod = T.id;
        params.nightFactor = T.nightFactor;
        patch.sunElevationDeg = T.sunElevationDeg;
        patch.sunAzimuthDeg = T.sunAzimuthDeg;
        if (PRESET_DATA[T.basePreset]! && T.basePreset !== params.preset) {
          params.preset = T.basePreset;
          presetChanged = true;
        }
      }
    }

    if (typeof src.style === 'string') patch.style = src.style;
    if (src.instantStyle) patch.instantStyle = true;
    if (src.seed !== undefined) patch.seed = src.seed;
    if (typeof src.archetype === 'string') patch.archetype = src.archetype;

    const vis = num(src.visibilityKm);
    if (vis !== null) {
      params.visibilityKm = clamp(vis, 0.2, 50);
      params.fogBoost = clamp(smoothstep(10, 0.6, params.visibilityKm), 0, 1);
      if (src.haze === undefined) patch.haze = clamp(lerp(0.85, 2.2, params.fogBoost), 0.2, 2.5);
    }
    const pi = num(src.precipitationIntensity ?? src.precipIntensity);
    if (pi !== null) params.precipIntensity = clamp(pi, 0, 1);
    const wet = num(src.wetness);
    if (wet !== null) params.wetness = clamp(wet, 0, 1);
    const snw = num(src.snowCover);
    if (snw !== null) params.snowCover = clamp(snw, 0, 1);
    const ovc = num(src.overcast);
    if (ovc !== null) params.overcast = clamp(ovc, 0, 1);
    const fb = num(src.fogBoost);
    if (fb !== null) params.fogBoost = clamp(fb, 0, 1);

    for (const key of ['sunElevationDeg', 'sunAzimuthDeg', 'windSpeed', 'windAngleDeg', 'coverage', 'cloudBaseM', 'haze'] as const) {
      if (src[key]! !== undefined) patch[key]! = src[key]!;
    }

    if (src.precipType !== undefined) params.precipType = src.precipType;
    setParams(patch);
    setRuntimeBlend(runtimeFrame);
    if (resolvedArchetype() !== prevArch) compositionDirty = true;
    return getEnvironmentState();
  }

  function setParams(partial: SkyOptions) {
    if (!partial || typeof partial !== 'object') return;
    const p = partial;
    if (typeof p.preset === 'string') {
      const id = p.preset.trim().toLowerCase();
      if (PRESET_DATA[id]! && id !== params.preset) {
        const P = PRESET_DATA[id]!;
        Object.assign(params, {
          preset: id,
          sunElevationDeg: P.sunElev,
          sunAzimuthDeg: P.sunAz,
          windSpeed: P.windSpeed,
          windAngleDeg: P.windAngle,
          coverage: P.coverage,
          cloudBaseM: P.base,
          haze: P.haze,
        });

        if (id === 'sunset') { params.tod = 'golden'; params.nightFactor = TOD_MODES.golden!.nightFactor; }
        else if (id === 'alpine-dawn') { params.tod = 'dawn'; params.nightFactor = TOD_MODES.dawn!.nightFactor; }
        else if (id === 'blue') { params.tod = 'blue'; params.nightFactor = 1.0; }
        else { params.tod = 'day'; params.nightFactor = 0.0; }
        if (id === 'storm') {
          params.weather = 'overcast';
          params.overcast = 0.72;
          params.fogBoost = 0.16;
          params.wetness = 0.18;
          params.precipType = 0;
          params.precipIntensity = 0;
        } else if (id === 'summer' || id === 'breeze' || id === 'sunset' || id === 'alpine-dawn') {
          params.weather = 'partly_cloudy';
          params.overcast = 0;
          params.fogBoost = 0;
          params.wetness = 0;
          params.snowCover = 0;
          params.precipType = 0;
          params.precipIntensity = 0;
        }
        presetChanged = true;
      }
    }
    if (typeof p.style === 'string') {
      const sid = p.style.trim().toLowerCase();
      if (SKY_STYLES[sid]!) {
        params.style = sid;
        targetStyleWeights = SKY_STYLES[sid]!.weights.slice();
        if (p.instantStyle) {
          styleWeights[0]! = targetStyleWeights[0]!;
          styleWeights[1]! = targetStyleWeights[1]!;
          styleWeights[2]! = targetStyleWeights[2]!;
        }
      }
    }
    if (p.seed !== undefined && p.seed !== null && p.seed !== '') {
      const nextSeed = normalizeSeed(p.seed);
      if (nextSeed !== params.seed) {
        params.seed = nextSeed;
        compositionDirty = true;
      }
    }
    if (typeof p.archetype === 'string') {
      const aid = p.archetype.trim().toLowerCase();
      if (SKY_ARCHETYPES[aid]! && aid !== params.archetype) {
        params.archetype = aid;
        compositionDirty = true;
      }
    }
    const el = num(p.sunElevationDeg);
    const az = num(p.sunAzimuthDeg);
    if (el !== null) params.sunElevationDeg = clamp(el, 1, 80);
    if (az !== null) params.sunAzimuthDeg = mod(az + 180, 360) - 180;
    const ws = num(p.windSpeed);
    if (ws !== null) params.windSpeed = clamp(ws, 0, 30);
    const wa = num(p.windAngleDeg);
    if (wa !== null) params.windAngleDeg = mod(wa + 180, 360) - 180;
    let cov = num(p.coverage);
    if (cov !== null) {
      if (cov > 1.001) cov /= 100;
      params.coverage = clamp(cov, 0, 1);
    }
    const base = num(p.cloudBaseM);
    if (base !== null && base > 0) params.cloudBaseM = clamp(base, 600, 2800);
    const hz = num(p.haze);
    if (hz !== null) params.haze = clamp(hz, 0.2, 2.5);
    const alt = num(p.refAltitudeM);
    if (alt !== null) params.refAltitudeM = clamp(alt, -100, 3000);
    if (typeof p.quality === 'string' && (QUALITY as Record<string, number[]>)[p.quality.toLowerCase()]!) {
      params.quality = p.quality.toLowerCase();
    }
    if (typeof p.morphTickMode === 'string' && MORPH_MODES.includes(p.morphTickMode)) {
      params.morphTickMode = p.morphTickMode;
    }
    if (typeof p.cloudsEnabled === 'boolean') {
      params.cloudsEnabled = p.cloudsEnabled;
    }
    if (typeof p.precipEnabled === 'boolean') {
      params.precipEnabled = p.precipEnabled;
    }
    sunW = computeSunDirection(params.sunElevationDeg, params.sunAzimuthDeg);
    palette = null;
    updateWind();
  }

  function currentPalette() {
    if (runtimeFrame && !todOverride) return runtimeFrame.palette;
    if (!palette) {
      const todBase = TOD_MODES[params.tod]!?.basePreset;
      const baseKey = (todBase && PRESET_DATA[todBase]!) ? todBase : params.preset;
      palette = gradePalette(PRESET_DATA[baseKey]! || PRESET_DATA.summer!, params.sunElevationDeg, {
        weather: params.weather as WeatherModeId,
        season: params.season as SeasonId,
        tod: params.tod as TodId,
        overcast: params.overcast,
        fogBoost: params.fogBoost,
        nightFactor: params.nightFactor,
      });
    }
    return palette;
  }

  setParams({ ...options, instantStyle: true });
  if (options.weather || options.season || options.tod || options.wmoCode !== undefined) {
    const {seed: optionSeed, ...weatherOptions} = options;
    applyWeatherState({ ...weatherOptions, ...(optionSeed !== undefined ? {seed: normalizeSeed(optionSeed)} : {}), instantStyle: true });
  }
  updateWind();

  function frameDelta(dtSec: number, nowSec: number) {
    const n = Number(nowSec);
    let dt = Number(dtSec);
    if (!Number.isFinite(dt)) dt = Number.isFinite(n) && lastNow !== null ? n - lastNow : 1 / 60;
    if (Number.isFinite(n)) lastNow = n;
    dt = clamp(Number.isFinite(dt) ? dt : 0, 0, 0.25);
    if (dt > 0) frameDt += (clamp(dt, 1 / 144, 1 / 8) - frameDt) * 0.08;
    return dt;
  }

  function advanceClocks(dt: number) {
    lastDt = dt;
    simTime += dt;

    const blend = dt > 0 ? 1 - Math.exp(-dt * 12) : 1;
    let sum = 0;
    for (let i = 0; i < 3; i++) {
      styleWeights[i]! += (targetStyleWeights[i]! - styleWeights[i]!) * blend;
      sum += styleWeights[i]!;
    }
    if (sum > 1e-6) {
      styleWeights[0]! /= sum; styleWeights[1]! /= sum; styleWeights[2]! /= sum;
    }

    for (let i = 0; i < LAYER_COUNT; i++) {
      theta[i]! = mod(theta[i]! + omega[i]! * dt, profile.layers[i]!.period);
    }
    const wx = windVec[0]!, wz = windVec[1]!;
    for (let c = 0; c < 3; c++) {
      const k = SHADOW_FACTORS[c]! * dt / SHADOW_SCALES[c]!;
      shadowShift[c]![0]! = mod(shadowShift[c]![0]! - wx * k, 1);
      shadowShift[c]![1]! = mod(shadowShift[c]![1]! - wz * k, 1);
    }
    evo = mod(evo + dt * (runtimeFrame?.evolutionRateScale ?? 1), 1e6);

    if (params.weather === 'thunderstorm') {
      if (simTime >= nextLightningAt) {
        lightningAge = 0;
        const jitter = 4.2 + ((Math.sin(simTime * 12.7) * 0.5 + 0.5) * 4.4);
        nextLightningAt = simTime + jitter;
      }
      lightningAge += dt;
      if (lightningAge < 0.72) {
        const p1 = Math.exp(-Math.pow((lightningAge - 0.05) / 0.045, 2));
        const p2 = 0.72 * Math.exp(-Math.pow((lightningAge - 0.20) / 0.075, 2));
        const tail = 0.22 * Math.exp(-Math.max(0, lightningAge - 0.24) * 5.2);
        lightning = clamp(p1 + p2 + tail, 0, 1);
      } else {
        lightning = 0;
      }
    } else {
      lightning = 0;
    }
  }

  const layerShift = (i: number) => mod(-theta[i]! / profile.layers[i]!.period, 1);

  function compFor(snap: SkySnapshot) {
    const covBucket = Math.round(clamp(snap.coverage, 0, 1) * 12);
    const key = `${snap.seed}|${snap.resolvedArchetype}|${Math.round(snap.base / 50)}|${covBucket}|${snap.preset}`;
    let c = compCache.get(key);
    if (!c) {
      c = buildSeededComposition(snap.seed, snap.resolvedArchetype as ConcreteSkyArchetypeId, snap.base, snap.coverage, PRESET_DATA[snap.preset]! || PRESET_DATA.summer!);
      compCache.set(key, c);
      if (compCache.size > 48) {
        const oldest = compCache.keys().next().value;
        compCache.delete(oldest!);
      }
    }
    return c;
  }

  function makeSnap(index: number, quality: string, lead: number) {
    const thetaAt = index < LAYER_COUNT ? mod(theta[index]! + omega[index]! * lead, profile.layers[index]!.period) : 0;
    const rArch = resolvedArchetype();
    return {
      preset: params.preset,
      weather: params.weather as WeatherModeId,
      seed: params.seed,
      archetype: params.archetype as SkyArchetypeId,
      resolvedArchetype: rArch,
      seedOff: seedOffsetsFor(params.seed),
      traits: archetypeTraits(rArch, params.coverage, params.weather),
      sunW: sunW.slice() as Vec3,
      coverage: params.coverage,
      base: effectiveCloudBase(),
      quality,
      scroll: mod((evo + lead) * RISE_SPEED, 8000),
      theta: thetaAt,
    };
  }

  const {setupUnit,bindNoise} = createSkyBakeSetup(gl, {get res(){return res;}, params, compFor});
  function drawTiles(unit: SkyUnit, target: import("./sky-engine-types.ts").SkyTarget, first: number, count: number) {
    gl.bindFramebuffer(gl.FRAMEBUFFER, target.fbo);
    gl.viewport(0, 0, unit.w, unit.h);
    gl.enable(gl.SCISSOR_TEST);
    for (let k = first; k < first + count; k++) {
      const x = (k % unit.cols) * TILE_W, y = Math.floor(k / unit.cols) * TILE_H;
      const w = Math.min(TILE_W, unit.w - x), h = Math.min(TILE_H, unit.h - y);
      gl.scissor(x, y, w, h);
      gl.drawArrays(gl.TRIANGLES, 0, 3);
      bakePxThisFrame += w * h;
    }
    gl.disable(gl.SCISSOR_TEST);
  }

  function startStage(unit: SkyUnit, burst: boolean) {
    const q = (QUALITY as Record<string, number[]>)[params.quality]! || QUALITY.balanced;
    const mode = params.morphTickMode;
    const frames = burst ? Math.ceil(unit.tiles / profile.burstTiles) : unit.tiles * (mode === 'slow' ? 3 : 1);
    const lead = frames * frameDt + (burst ? BURST_FADE : (MORPH_FADE as Record<string, number>)[mode]!) * 0.5;
    unit.stage = { snap: makeSnap(unit.index, params.quality, lead), q, done: 0, burst };
  }

  function bakeStage(unit: SkyUnit, count: number) {
    const st = unit.stage!;
    const n = Math.min(count, unit.tiles - st.done);
    if (n <= 0) return 0;
    setupUnit(unit, st.snap, st.q);
    drawTiles(unit, unit.S, st.done, n);
    st.done += n;
    activeBakeLayer = unit.index;
    return n;
  }

  function promote(unit: SkyUnit, dur: number) {
    if (unit.fade === 0) {
      [unit.B, unit.S] = [unit.S, unit.B];
    } else if (unit.fade < 1) {
      [unit.A, unit.B, unit.S, unit.D] = [unit.D, unit.S, unit.A, unit.B];
    } else {
      [unit.A, unit.B, unit.S] = [unit.B, unit.S, unit.A];
    }
    const wasBurst = !!unit.stage!.burst;
    unit.snap = unit.stage!.snap;
    unit.stage = null;
    unit.fade = 0;
    fadeDebt[unit.index] = 0;
    burstFade[unit.index] = wasBurst;
    unit.fadeDur = dur;
  }

  function previewUnit(unit: SkyUnit) {
    const snap = makeSnap(unit.index, params.quality, 0);
    setupUnit(unit, snap, PREVIEW_QUALITY);
    gl.bindFramebuffer(gl.FRAMEBUFFER, unit.B.fbo);
    gl.viewport(0, 0, unit.w, unit.h);
    gl.enable(gl.SCISSOR_TEST);
    for (let y = 0; y < unit.h; y += TILE_H) {
      gl.scissor(0, y, unit.w, Math.min(TILE_H, unit.h - y));
      gl.drawArrays(gl.TRIANGLES, 0, 3);
    }
    gl.disable(gl.SCISSOR_TEST);
    bakePxThisFrame += unit.w * unit.h;
    unit.snap = { ...snap, quality: 'preview' };
    unit.fade = 1;
    fadeDebt[unit.index] = 0;
    burstFade[unit.index] = false;
    startStage(unit, true);
    activeBakeLayer = unit.index;
  }

  function previewAll() {
    pendingPreviews = res!.units.flatMap(unit => unit ? [unit.index] : []);
    // Populate every enabled layer on the cold frame; later compact refreshes retain the old sky.
    if (cold || !profile.amortizePreview) {
      for (const index of pendingPreviews) previewUnit(res!.units[index]!);
      pendingPreviews = [];
    } else if (pendingPreviews.length) {
      previewUnit(res!.units[pendingPreviews.shift()!]!);
    }
    ready = true;
  }

  function differs(unit: SkyUnit, snap: SkySnapshot) {
    if (snap.preset !== params.preset || snap.quality !== params.quality) return true;
    if (snap.seed !== params.seed || snap.resolvedArchetype !== resolvedArchetype()) return true;
    if (Math.abs(snap.coverage - params.coverage) > 0.02) return true;
    if (Math.abs(snap.base - effectiveCloudBase()) > 25) return true;
    return unit.index !== 0 && angleBetween(snap.sunW, sunW) > SUN_REBAKE_RAD;
  }

  function scheduleChanges() {
    for (const unit of res!.units) {
      if (!unit) continue;
      const ref = unit.stage ? unit.stage!.snap : unit.snap;
      if (!ref || !differs(unit, ref)) continue;
      if (!unit.stage || !unit.stage!.burst) startStage(unit, true);
    }
  }

  function runBakes() {
    let budget = profile.burstTiles;
    let bursting = false;
    for (const index of BURST_ORDER) {
      const unit = res!.units[index];
      if (!unit || !unit.stage || !unit.stage!.burst) continue;
      bursting = true;
      if (budget <= 0) continue;
      budget -= bakeStage(unit, budget);
      if (unit.stage!.done >= unit.tiles) promote(unit, BURST_FADE);
    }
    if (bursting) return;
    const mode = params.morphTickMode;
    if (mode === 'off' || !morphOrder.length) return;
    if (mode === 'slow' && (morphTick++ % 3) !== 0) return;
    const unit = res!.units[morphOrder[rr]!]!;
    if (!unit.stage) startStage(unit, false);
    bakeStage(unit, 1);
    if (unit.stage!.done >= unit.tiles) {
      promote(unit, (MORPH_FADE as Record<string, number>)[mode]!);
      morphCycleCount++;
      rr = (rr + 1) % morphOrder.length;
    }
  }

  function updateFades(dt: number) {
    const prog = res!.mix, u = prog.u;
    let bound = false;
    for (const unit of res!.units) {
      if (unit && unit.fade < 1) fadeDebt[unit.index]! += dt;
    }
    let budget = profile.maxFadesPerFrame;
    const first = fadeCursor;
    for (let offset = 0; offset <= SHADOW_UNIT; offset++) {
      const index = (first + offset) % (SHADOW_UNIT + 1);
      const unit = res!.units[index];
      if (!unit || unit.fade >= 1) continue;
      if (budget-- <= 0) break;
      fadeCursor = (index + 1) % (SHADOW_UNIT + 1);
      unit.fade = Math.min(1, unit.fade + fadeDebt[index]! / unit.fadeDur);
      fadeDebt[index] = 0;
      if (unit.fade >= 1) { burstFade[index] = false; continue; }
      if (!bound) {
        gl.useProgram(prog.program);
        if (u.uA!) gl.uniform1i(u.uA!, 0);
        if (u.uB!) gl.uniform1i(u.uB!, 1);
        bound = true;
      }
      const f = unit.fade;
      if (u.uMix!) gl.uniform1f(u.uMix!, f * f * (3 - 2 * f));
      gl.activeTexture(gl.TEXTURE0);
      gl.bindTexture(gl.TEXTURE_2D, unit.A.tex);
      gl.activeTexture(gl.TEXTURE1);
      gl.bindTexture(gl.TEXTURE_2D, unit.B.tex);
      gl.bindFramebuffer(gl.FRAMEBUFFER, unit.D.fbo);
      gl.viewport(0, 0, unit.w, unit.h);
      gl.drawArrays(gl.TRIANGLES, 0, 3);
      compositePxThisFrame += unit.w * unit.h;
    }
    if (bound) {
      gl.activeTexture(gl.TEXTURE1);
      gl.bindTexture(gl.TEXTURE_2D, null);
      gl.activeTexture(gl.TEXTURE0);
      gl.bindTexture(gl.TEXTURE_2D, null);
    }
  }

  function recordStats() {
    pxSum -= pxHistory[pxHead]!;
    pxHistory[pxHead]! = bakePxThisFrame;
    pxSum += bakePxThisFrame;
    pxHead = (pxHead + 1) % STATS_WINDOW;
    pxFilled = Math.min(pxFilled + 1, STATS_WINDOW);
  }

  function stepBake(dtSec: number, nowSec: number) {
    const started = nowMs();
    bakePxThisFrame = 0;
    compositePxThisFrame = 0;
    activeBakeLayer = -1;
    if (disposed) return;
    if (gl.isContextLost()) {
      contextDirty = true;
      return;
    }
    if (contextDirty || !res) {
      destroyResources();
      try {
        build();
      } catch (error) {
        if (gl.isContextLost()) { contextDirty = true; return; }
        throw error;
      }
    }
    const dt = frameDelta(dtSec, nowSec);
    advanceClocks(dt);
    if (!params.cloudsEnabled && ready) {
      recordStats();
      bakeMs = nowMs() - started;
      return;
    }
    let saved = null;
    try {
      saved = saveGL(gl);
      for (const c of SAVE_CAPS) gl.disable(gl[c]!);
      gl.colorMask(true, true, true, true);
      gl.bindVertexArray(res!.vao);
      gl.activeTexture(gl.TEXTURE1);
      gl.bindTexture(gl.TEXTURE_2D, null);
      bindNoise();
      if (cold || presetChanged || compositionDirty) {
        if (compositionDirty) {
          theta[0]! = 0; theta[1]! = 0; theta[2]! = 0; theta[3]! = 0;
        }
        previewAll();
        cold = false;
        presetChanged = false;
        compositionDirty = false;
      } else if (pendingPreviews.length) {
        previewUnit(res!.units[pendingPreviews.shift()!]!);
      } else {
        scheduleChanges();
        runBakes();
      }
      updateFades(dt);
    } finally {
      restoreGL(gl, saved);
    }
    recordStats();
    bakeMs = nowMs() - started;
  }

  const {displayTexture, bindSamplers, drawSkyBackdrop, drawPrecipitation, drawLayerMapsDebug} = createSkyDraw(gl, {
get res() { return res; },
profile,
get moonDir() { return moonLighting().moonDir; },
get moonColor() { return moonLighting().moonColor; },
precipCount: profile.precipCount,
get disposed() { return disposed; },
get params() { return params; },
get styleWeights() { return styleWeights; },
get sunW() { return sunW; },
get simTime() { return simTime; },
get windVec() { return windVec; },
get shadowShift() { return shadowShift; },
get lightning() { return lightning; },
get locCache() { return locCache; },
get currentPalette() { return currentPalette; },
get effectiveSnowCover() { return effectiveSnowCover; },
get resolvedArchetype() { return resolvedArchetype; },
get ready() {return ready;}, get contextDirty() {return contextDirty;}, get layerShift() { return layerShift; }, getDebugInfo, resolvedSeason, effectiveWindSpeed
});
  function getSunDirection() {
    return sunW.slice();
  }

  function getPaletteColors() {
    const pal = currentPalette();
    return {
      zenith: pal.zenith.slice() as Vec3,
      mid: pal.mid.slice() as Vec3,
      horizon: pal.horizon.slice() as Vec3,
      fogColor: pal.hazeColor.slice() as Vec3,
      sunColor: pal.sunColor.slice() as Vec3,
      ambientColor: pal.ambientSky.slice() as Vec3,
      sunGlow: pal.sunGlow.slice() as Vec3,
      exposure: pal.exposure,
      fogDensity: pal.fogDensity,
    };
  }

  function moonLighting() {
    return computeMoonLighting(sunW, currentPalette().sunColor, params.nightFactor, params.overcast, params.fogBoost);
  }

  function getEnvironmentFrame(): SkyEnvironmentFrame {
    return getEnvironmentState();
  }

  function isTransitioning() {
    return !disposed && (cold || presetChanged || compositionDirty || pendingPreviews.length > 0
      || (!!res && res.units.some(unit => unit && (unit.stage?.burst || (burstFade[unit.index] && unit.fade < 1))))
      || styleWeights.some((weight, i) => Math.abs(weight - targetStyleWeights[i]!) > 1e-4));
  }

  function getEnvironmentState(): EnvironmentState {
    const pal = currentPalette();
    const seasonObj = resolvedSeason();
    return {
      time: simTime,
      dt: lastDt,
      preset: params.preset,
      weather: params.weather as WeatherModeId,
      season: runtimeFrame && !seasonOverride ? runtimeFrame.seasonLabel : params.season as SeasonId,
      tod: runtimeFrame && !todOverride ? runtimeFrame.todLabel : params.tod as TodId,
      style: params.style as SkyStyleId,
      seed: params.seed,
      archetype: params.archetype as SkyArchetypeId,
      resolvedArchetype: resolvedArchetype() as ConcreteSkyArchetypeId,
      styleWeights: styleWeights.slice() as Vec3,
      sunDir: sunW.slice() as Vec3,
      sunColor: pal.sunColor.slice() as Vec3,
      ...moonLighting(),
      mid: pal.mid.slice() as Vec3,
      sunGlow: pal.sunGlow.slice() as Vec3,
      starAmt: runtimeFrame && !todOverride ? runtimeFrame.starAmt : params.nightFactor,
      profileId: profile.id,
      enabledLayers: profile.enabledLayers.slice(),
      ambientColor: pal.ambientSky.slice() as Vec3,
      fogColor: pal.hazeColor.slice() as Vec3,
      fogDensity: pal.fogDensity,
      zenith: pal.zenith.slice() as Vec3,
      horizon: pal.horizon.slice() as Vec3,
      haze: params.haze,
      exposure: pal.exposure,
      windVec: windVec.slice() as [number, number],
      windSpeed: effectiveWindSpeed(),
      windAngleDeg: params.windAngleDeg,
      coverage: params.coverage,
      cloudBaseM: effectiveCloudBase(),
      cloudsEnabled: params.cloudsEnabled,
      precipEnabled: params.precipEnabled,
      wetness: params.wetness,
      snowCover: effectiveSnowCover(),
      rainIntensity: params.precipType === 1 ? params.precipIntensity : 0,
      precipType: params.precipType as PrecipType,
      precipIntensity: params.precipIntensity,
      overcast: params.overcast,
      fogBoost: params.fogBoost,
      nightFactor: params.nightFactor,
      visibilityKm: params.visibilityKm,
      lightning,
      seasonTint: seasonObj.tint.slice() as Vec3,
    };
  }

  function getDebugInfo() {
    const unit = res ? res!.units[activeBakeLayer >= 0 ? activeBakeLayer : morphOrder[rr] ?? -1] : null;
    const warming = cold || presetChanged || compositionDirty || (!!res && res!.units.some(u => u?.stage?.burst));
    return {
      layerTextures: [0, 1, 2, 3].map(displayTexture),
      shadowTexture: displayTexture(SHADOW_UNIT),
      layerShifts: [0, 1, 2, 3].map(layerShift),
      activeBakeLayer,
      tilesDone: unit && unit.stage ? unit.stage!.done : 0,
      tileCount: unit ? unit.tiles : 0,
      bakePxThisFrame,
      avgBakePxPerFrame: pxFilled ? pxSum / pxFilled : 0,
      isWarmingUp: warming,
      morphCycleCount,
      morphTickMode: params.morphTickMode,
      quality: params.quality,
      style: params.style as SkyStyleId,
      preset: params.preset,
      seed: params.seed,
      archetype: params.archetype as SkyArchetypeId,
      resolvedArchetype: resolvedArchetype() as ConcreteSkyArchetypeId,
      skySize: [profile.layers[1]!.w, profile.layers[1]!.h],
      shadowSize: profile.shadowSize,
      compositePxThisFrame,
      bakeMs,
    };
  }

  function dispose() {
    if (disposed) return;
    destroyResources();
    if (canvas && typeof canvas.removeEventListener === 'function') {
      canvas.removeEventListener('webglcontextlost', onLost);
    }
    disposed = true;
  }

  return {
    setRuntimeBlend,
    setParams,
    applyWeatherState,
    setSeed,
    randomizeSeed,
    stepBake,
    bindSamplers,
    // Read-only access to the existing bake volume for shared pack samplers.
    getPackNoiseTexture: () => !disposed && !contextDirty && res ? res.noise : null,
    drawSkyBackdrop,
    drawPrecipitation,
    drawLayerMapsDebug,
    getEnvironmentState,
    getEnvironmentFrame,
    getProfile: () => profile,
    isTransitioning,
    getSunDirection,
    getPaletteColors,
    getDebugInfo,
    dispose,
  };
}
