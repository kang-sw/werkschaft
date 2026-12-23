import { InitCancelled, runInitSync, runInitAsync } from './init-tasks.ts';
import type { InitTasks } from './init-tasks.ts';
import {buildSkyResources, destroySkyResources} from './sky-resources.ts';
import {createSkyBakeSetup, createSkySnapshots, withSkyBake} from './sky-bake-setup.ts';
import {clamp, lerp, mod, smoothstep, DEG} from './math-utils.ts';
import {createSkyDisplayEase, matchesAtmosphere, updateAtmosphere} from './sky-atmosphere.ts';
import type {SkyDisplay} from './sky-atmosphere.ts';
import {LAYER_COUNT} from './sky-shaders.ts';

import {SKY_STYLES, SKY_ARCHETYPES, defaultDailySeed, normalizeSeed, hashSeed, resolveArchetype, WEATHER_MODES, SEASONS, TOD_MODES, wmoToWeatherState, PRESET_DATA, QUALITY, MORPH_MODES, SHADOW_UNIT, RISE_SPEED, SWEEP_REF_M, SUN_REBAKE_RAD, WINDOW_DRIFT_RAD, isForwardWindow, STATS_WINDOW, TRANSITION_FADE, archetypeTraits, computeSunDirection, computeMoonLighting, gradePalette} from './sky-presets.ts';
import type {RuntimeBlendFrame, WeatherStatePayload, SkyPalette, Vec3, EnvironmentState, SkyEnvironmentFrame, ConcreteSkyArchetypeId, WeatherModeId, SeasonId, TodId, SkyStyleId, SkyArchetypeId, PrecipType} from './types.ts';
import {saveGL, restoreGL, dropDeletedTextureBindings} from './sky-gl.ts';
import {createSkyDraw, phaseDelta} from './sky-draw.ts';
import type {SkyOptions, SkyParams, SkyResources, SkySnapshot, SkyUnit} from './sky-engine-types.ts';
import {resolveSkyProfile} from './sky-profile.ts';
import type {SkyTier} from './sky-profile.ts';
import {allocatedProfile, carryUnit, createTierBank, deleteUnitTargets, reallocateUnitTargets, warmUpUnit, warmUpUpscales} from './sky-tier.ts';
import {createSkyFade, createSkyFrameClock} from './sky-fade.ts';
import type {SkyStageContext} from './sky-fade.ts';
const nowMs = () => performance.now();
function angleBetween(a: number[], b: number[]) {
  return Math.acos(clamp(a[0]! * b[0]! + a[1]! * b[1]! + a[2]! * b[2]!, -1, 1));
}

export function createSkyBase(gl: WebGL2RenderingContext, options: SkyOptions = {}, tasks: InitTasks = {}) {
  const profile = resolveSkyProfile(options.profile, options.tier ?? 1, options.enabledLayers);
  return assembleSkyBase(gl, options, profile, runInitSync(buildSkyResources(gl, profile, tasks, options.display), tasks));
}
export async function createSkyBaseAsync(gl: WebGL2RenderingContext, options: SkyOptions = {}, tasks: InitTasks = {}) {
  const profile = resolveSkyProfile(options.profile, options.tier ?? 1, options.enabledLayers);
  return assembleSkyBase(gl, options, profile, await runInitAsync(buildSkyResources(gl, profile, tasks, options.display), tasks));
}

function assembleSkyBase(gl: WebGL2RenderingContext, options: SkyOptions, profile: ReturnType<typeof resolveSkyProfile>, initialResources: SkyResources) {
  let pendingTier: SkyResources | null = null;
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
  // Ambient cloud morph changes through both wind-driven layer phase (theta)
  // and vertical evolution (evo). Normalize each to its nominal rate (7.5 m/s
  // wind, 1x evolution), clamp both to 0..1, and multiply: either zero freezes
  // ambient work, lower positive motion slows it, and higher motion caps at the
  // compact 6/7 tiles/s profile rate.
  const AMBIENT_NOMINAL_WIND = 7.5;
  function ambientMotionScale() {
    const wind = effectiveWindSpeed();
    const evolution = runtimeFrame?.evolutionRateScale ?? 1;
    if (!Number.isFinite(wind) || !Number.isFinite(evolution) || wind <= 0 || evolution <= 0) return 0;
    return clamp(Math.min(wind / AMBIENT_NOMINAL_WIND, 1) * Math.min(evolution, 1), 0, 1);
  }
  function setRuntimeBlend(frame?: RuntimeBlendFrame) {
    runtimeFrame = frame;
    if (frame && !todOverride) {
      sunW = computeSunDirection(frame.sunElevationDeg, frame.sunAzimuthDeg);
      params.nightFactor = frame.nightFactor;
    } else { sunW = computeSunDirection(params.sunElevationDeg, params.sunAzimuthDeg); params.nightFactor = TOD_MODES[params.tod]!.nightFactor; }
    palette = null;
    updateWind();
  }
  let sunW = computeSunDirection(params.sunElevationDeg, params.sunAzimuthDeg);
  let palette: SkyPalette | null = null;

  const styleWeights = [1, 0, 0];
  let targetStyleWeights = [1, 0, 0];

  const theta = [0, 0, 0, 0];
  const omega = [0, 0, 0, 0];

  let windVec = [0, 0];
  let evo = 0;
  let simTime = 0;
  let lightning = 0;
  let nextLightningAt = 3.2;
  let lightningAge = 99;
  let lastDt = 1 / 60;
  const frameClock = createSkyFrameClock();

  let activeBakeLayer = -1;
  let bakePxThisFrame = 0;
  let compositePxThisFrame = 0;
  let bakeMs = 0;
  const pxHistory = new Float64Array(STATS_WINDOW);
  let pxHead = 0, pxFilled = 0, pxSum = 0;

  const canvas = gl.canvas;
  const onLost = (event: Event) => {
    event.preventDefault();
    // A synthetic loss can leave a valid context. Release its resources now,
    // before a later restore makes the old handles unsafe to touch.
    destroyResources();
    contextDirty = true;
  };
  if (canvas && typeof canvas.addEventListener === 'function') {
    canvas.addEventListener('webglcontextlost', onLost);
  }

  function discardTier() {
    if (pendingTier) deleteUnitTargets(gl, pendingTier.targets);
    pendingTier = null;
  }

  function destroyResources() {
    discardTier();
    if (!res) return;
    if (!contextDirty && !gl.isContextLost()) {
      destroySkyResources(gl, res);
    }
    res = null;
  }

  function build() {
    res = runInitSync(buildSkyResources(gl, profile, {}, options.display));
    contextDirty = false;
    cold = true;
    ready = false;
    fades.reset();
    ease.reset();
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
    params.seed = s;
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
    return params.seed;
  }

  function applyWeatherState(payload: WeatherStatePayload | null) {
    const {quality,morphTickMode,cloudsEnabled,precipEnabled,refAltitudeM} = params;
    Object.assign(params, defaults, {seed:userSeed,quality,morphTickMode,cloudsEnabled,precipEnabled,refAltitudeM});
    palette = null;
    lightning = 0; lightningAge = 99;
    todOverride = payload?.tod !== undefined;
    seasonOverride = payload?.season !== undefined;
    payload = payload ?? {};

    const src = payload.wmoCode != null ? wmoToWeatherState(payload.wmoCode, payload) : payload;
    const patch: SkyOptions = {};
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
    return targetEnvironment();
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
      params.seed = normalizeSeed(p.seed);
    }
    if (typeof p.archetype === 'string') {
      const aid = p.archetype.trim().toLowerCase();
      if (SKY_ARCHETYPES[aid]!) params.archetype = aid;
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
      theta[i]! = mod(theta[i]! + omega[i]! * dt, 2 * Math.PI);
    }
    // Wrap on a common period of all vertical erosion and cirrus octaves.
    evo = mod(evo + dt * (runtimeFrame?.evolutionRateScale ?? 1), 8000 / RISE_SPEED);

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

  const layerShift = (i: number) => mod(-theta[i]!, 2 * Math.PI) / profile.layers[i]!.period;

  const {compFor, makeSnap, capture} = createSkySnapshots({
    params, theta, omega,
    get timestamp() { return simTime; },
    get light() { return moonLighting().keyDir; },
    get profile() { return profile; },
    get sunW() { return sunW; },
    get evo() { return evo; },
    effectiveCloudBase, resolvedArchetype,
  });

  const bake = createSkyBakeSetup(gl, {get res(){return res;}, compFor});
  const {setupUnit} = bake;
  function bakeStage(unit: SkyUnit, count: number) {
    const before = unit.stage!.done;
    bakePxThisFrame += bake.bakeStage(unit, count);
    if (unit.stage!.done > before) activeBakeLayer = unit.index;
    return unit.stage!.done - before;
  }

  const liveFrame = {
    get profile() { return profile; },
    get frameDt() { return frameClock.frameDt; },
    get ambientMotionScale() { return ambientMotionScale(); },
    get units() { return res?.units ?? []; },
    params, makeSnap, differs, supersedes, bakeStage,
  };

  function warmPreview(unit: SkyUnit, source: SkyStageContext = liveFrame, setup = setupUnit) {
    const snap = source.makeSnap(unit.index, source.params.quality, 0);
    const pixels = warmUpUnit(gl, unit, snap, setup);
    unit.snap = { ...snap, quality: 'preview' };
    unit.fade = 1;
    unit.burstFade = false;
    fades.startStage(unit, true, source);
    return pixels;
  }

  function previewUnit(unit: SkyUnit) {
    bakePxThisFrame += warmPreview(unit);
    activeBakeLayer = unit.index;
  }

  // Cold start only: there is no completed sky to protect yet. Every later
  // change bakes at full quality into S while the visible pair stays put.
  function previewAll() {
    for (const unit of res!.units) if (unit) previewUnit(unit);
    markPreviewReady();
  }

  function markPreviewReady() {
    ready = true;
    cold = false;
  }

  /** The drift goes on while ambient bakes are paused, so a forward window can fall behind. */
  function outran(i: number, snap: SkySnapshot) {
    const layer = profile.layers[i];
    if (!layer || !isForwardWindow(layer)) return false;
    const period = layer.period;
    const behind = -phaseDelta(layerShift(i), snap.bakedPhase, 2 * Math.PI / period) * period * Math.sign(omega[i]!);
    return behind > WINDOW_DRIFT_RAD;
  }

  function differs(unit: SkyUnit, snap: SkySnapshot) {
    if (outran(unit.index, snap)) return true;
    if (snap.preset !== params.preset || snap.quality !== params.quality || snap.weather !== params.weather) return true;
    if (snap.seed !== params.seed || snap.resolvedArchetype !== resolvedArchetype()) return true;
    if (Math.abs(snap.coverage - params.coverage) > 0.02) return true;
    // The runtime blend drifts the base through a 36 m range by design.
    if (Math.abs(snap.base - effectiveCloudBase()) > 45) return true;
    return angleBetween(snap.sunW, sunW) > SUN_REBAKE_RAD || snap.refAltitude !== params.refAltitudeM
      || Math.abs(snap.atmosphere[2] - params.nightFactor) > 0.03
      || Math.abs(snap.atmosphere[1] - params.overcast) > 0.02
      || Math.abs(snap.atmosphere[0] - (params.haze + 2 * params.fogBoost)) > 0.02;
  }

  /** A bake this far from the request would only show a scene nobody asked for. */
  function supersedes(snap: SkySnapshot) {
    return snap.preset !== params.preset || snap.weather !== params.weather || snap.seed !== params.seed
      || snap.resolvedArchetype !== resolvedArchetype() || Math.abs(snap.coverage - params.coverage) > 0.05
      || Math.abs(snap.base - effectiveCloudBase()) > 90 || angleBetween(snap.sunW, sunW) > 1.5 * SUN_REBAKE_RAD
      || Math.abs(snap.atmosphere[2] - params.nightFactor) > 0.06
      || Math.abs(snap.atmosphere[1] - params.overcast) > 0.04
      || Math.abs(snap.atmosphere[0] - (params.haze + 2 * params.fogBoost)) > 0.06;
  }

  const fades = createSkyFade(liveFrame);
  const ease = createSkyDisplayEase(TRANSITION_FADE);

  function targetDisplay(): SkyDisplay {
    const season = resolvedSeason();
    return {
      sunW: sunW.slice() as Vec3, palette: currentPalette(), tint: season.tint, seasonNumId: season.numId,
      haze: params.haze, overcast: params.overcast, fogBoost: params.fogBoost, nightFactor: params.nightFactor,
      wetness: params.wetness, snowCover: effectiveSnowCover(), precipType: params.precipType,
      precipIntensity: params.precipIntensity, coverage: params.coverage,
      deckBoost: archetypeTraits(resolvedArchetype(), params.coverage, params.weather).deckBoost,
      visibilityKm: params.visibilityKm, starAmt: runtimeFrame && !todOverride ? runtimeFrame.starAmt : params.nightFactor,
    };
  }
  const shownDisplay = () => ease.shown ?? targetDisplay();

  function checkBank(bank: SkyResources) {
    if (disposed || contextDirty || (bank !== res && bank !== pendingTier) || gl.isContextLost()) {
      throw new InitCancelled();
    }
  }

  function* previewBank(bank: SkyResources) {
    checkBank(bank);
    const source = {...capture(bank.profile), frameDt: frameClock.frameDt};
    const setup = createSkyBakeSetup(gl, {res: bank, compFor});
    let pixels = 0, lastLayer = -1, ms = 0;
    const air = source.makeSnap(0, source.params.quality, 0);
    {
      const start = nowMs();
      // A replacement can use the scratch LUT without changing the displayed sky.
      withSkyBake(gl, bank, () => updateAtmosphere(gl, bank, air, bank !== res && ready));
      ms += nowMs() - start;
    }
    yield 'sky preview atmosphere';
    for (const unit of bank.units) {
      if (!unit) continue;
      checkBank(bank);
      const start = nowMs();
      // setupUnit's updateAtmosphere(..., true) refreshes a displaced scratch LUT atomically before drawing.
      pixels += withSkyBake(gl, bank, () => warmPreview(unit, source, setup.setupUnit), {readFb: warmUpUpscales(unit)});
      ms += nowMs() - start;
      lastLayer = unit.index;
      yield 'sky preview unit ' + unit.index;
    }
    // The final resume is a separate task, after the last warm-up and GL restore.
    checkBank(bank);
    return {pixels, lastLayer, ms};
  }

  function finishPreview(stats: {pixels: number; lastLayer: number; ms: number}) {
    fades.reset();
    ease.reset();
    ease.step(targetDisplay(), 0, false, fades.sceneCount, true);
    markPreviewReady();
    activeBakeLayer = stats.lastLayer;
    bakePxThisFrame = stats.pixels;
    compositePxThisFrame = 0;
    bakeMs = stats.ms;
    recordStats();
  }

  function* previewSteps(): Generator<string, void, void> {
    if (!res) throw new InitCancelled();
    ready = false;
    cold = true;
    updateWind();
    advanceClocks(frameClock.frameDelta(0, 0));
    finishPreview(yield* previewBank(res));
  }

  function* tierSteps(tier: SkyTier): Generator<string, void, void> {
    if (!res || disposed) return;
    const next = resolveSkyProfile(options.profile, tier, options.enabledLayers);
    discardTier();
    if (next.tier === profile.tier) return;
    const live = res;
    checkBank(live);
    const {bank, allocate} = createTierBank(gl, live, next);
    pendingTier = bank;
    try {
      for (const unit of live.units) {
        if (!unit) continue;
        checkBank(bank);
        allocate(unit.index, true);
        yield 'sky tier targets ' + unit.index;
      }
      bank.profile = allocatedProfile(next, bank);
      checkBank(live);
      const first = cold;
      if (first) finishPreview(yield* previewBank(bank));
      // Live frames kept promoting banks between tasks, so copy and publish in one task.
      else withSkyBake(gl, bank, () => carryBank(live, bank), {readFb: true});
      res = bank;
      profile = bank.profile;
      pendingTier = null;
      updateWind();
      if (!first) fades.rebakeAll();
      // No saved bindings cross publication. Deleting a bound target unbinds it.
      deleteUnitTargets(gl, live.targets);
    } finally {
      if (pendingTier === bank) discardTier();
    }
  }

  /** Keep showing the same sky at the new resolution; the sharper bake follows off-screen. */
  function carryBank(live: SkyResources, bank: SkyResources) {
    for (const unit of live.units) {
      const next = unit && bank.units[unit.index];
      if (!next || carryUnit(gl, unit, next)) continue;
      // Half-float allocation failed, so the old texels cannot be copied verbatim.
      const setup = createSkyBakeSetup(gl, {res: bank, compFor});
      warmPreview(next, {...capture(bank.profile), frameDt: frameClock.frameDt}, setup.setupUnit);
    }
  }

  function setTier(tier: SkyTier) {
    if (disposed) return;
    const next = resolveSkyProfile(options.profile, tier, options.enabledLayers);
    discardTier();
    if (next.tier === profile.tier) return;
    if (res && !contextDirty && !gl.isContextLost()) {
      const saved = saveGL(gl);
      // Only a successful replacement invalidates saved bindings.
      const retired = res.targets;
      try {
        gl.activeTexture(gl.TEXTURE0);
        const live = res;
        reallocateUnitTargets(gl, res, next, bank => { if (!cold) carryBank(live, bank); });
        dropDeletedTextureBindings(saved, new Set(retired.map(t => t.tex)));
        for (const target of retired) {
          if (saved.drawFb === target.fbo) saved.drawFb = null;
          if (saved.readFb === target.fbo) saved.readFb = null;
        }
      } finally { restoreGL(gl, saved); }
    }
    profile = next;
    updateWind();
    if (cold) stepBake(0, Number.NaN);
    else fades.rebakeAll();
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
    const dt = frameClock.frameDelta(dtSec, nowSec);
    advanceClocks(dt);

    const previewing = cold;
    if (!previewing) {
      // CPU-only fade progression and change scheduling stay outside the GL gate.
      fades.updateFades(dt);
      fades.scheduleChanges();
    }
    // Light follows the clouds: it holds until they are baked, then eases with their crossfade.
    ease.step(targetDisplay(), dt, !previewing && fades.isBaking(), fades.sceneCount,
      previewing || fades.reducedMotion || !res!.units.some(Boolean));
    const lit = ease.lut!, litHaze = lit.haze + 2 * lit.fogBoost;
    const atmosphereDirty = !matchesAtmosphere(res!.air.view, lit.sunW[1], litHaze, lit.overcast, lit.nightFactor);
    const burstWork = !previewing && fades.hasBurstWork();
    const ambientWork = !previewing && fades.hasAmbientWork(dt);
    const hasWork = previewing || atmosphereDirty || burstWork || ambientWork;
    if (hasWork) {
      const readFb = previewing && res!.units.some(unit => !!unit && warmUpUpscales(unit));
      withSkyBake(gl, res!, () => {
        if (atmosphereDirty) {
          updateAtmosphere(gl, res!, {...makeSnap(0, params.quality, 0), sunW: lit.sunW,
            atmosphere: [litHaze, lit.overcast, lit.nightFactor]}, false);
        }
        if (previewing) previewAll();
        else fades.runBakes(dt);
      }, {readFb});
    } else if (!previewing) {
      // Zero-GL tick: still advance ambient debt/stage exactly once so future work
      // is not starved while runBakes stays draw-free under the same predicates.
      fades.runBakes(dt);
    }
    recordStats();
    bakeMs = nowMs() - started;
  }


  const {displayTexture, bindSamplers, drawSkyBackdrop, drawPrecipitation, drawLayerMapsDebug} = createSkyDraw(gl, {
get res() { return res; },
get profile() { return profile; },
get moonDir() { return moonLighting(shownDisplay()).moonDir; },
get moonColor() { return moonLighting(shownDisplay()).moonColor; },
get shown() { return shownDisplay(); },
precipCount: profile.precipCount,
get disposed() { return disposed; },
get params() { return params; },
get styleWeights() { return styleWeights; },
get simTime() { return simTime; },
get windVec() { return windVec; },
get lightning() { return lightning; },
get locCache() { return locCache; },

get resolvedArchetype() { return resolvedArchetype; },
get ready() {return ready;}, get contextDirty() {return contextDirty;}, get layerShift() { return layerShift; }, getDebugInfo, effectiveWindSpeed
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

  function moonLighting(d?: SkyDisplay) {
    return computeMoonLighting(d?.sunW ?? sunW, (d?.palette ?? currentPalette()).sunColor, d?.nightFactor ?? params.nightFactor,
      d?.overcast ?? params.overcast, d?.fogBoost ?? params.fogBoost);
  }

  /** The environment on screen: requested labels, with light and weather eased in alongside the clouds. */
  function getEnvironmentState(): EnvironmentState {
    const state = targetEnvironment();
    if (!ease.active) return state;
    const d = ease.shown!, pal = d.palette;
    return {...state, ...moonLighting(d),
      sunDir: d.sunW.slice() as Vec3, sunColor: pal.sunColor.slice() as Vec3, mid: pal.mid.slice() as Vec3,
      sunGlow: pal.sunGlow.slice() as Vec3, starAmt: d.starAmt, ambientColor: pal.ambientSky.slice() as Vec3,
      fogColor: pal.hazeColor.slice() as Vec3, fogDensity: pal.fogDensity, zenith: pal.zenith.slice() as Vec3,
      horizon: pal.horizon.slice() as Vec3, haze: d.haze, exposure: pal.exposure, coverage: d.coverage,
      wetness: d.wetness, snowCover: d.snowCover, rainIntensity: d.precipType === 1 ? d.precipIntensity : 0,
      precipType: d.precipType as PrecipType, precipIntensity: d.precipIntensity, overcast: d.overcast,
      fogBoost: d.fogBoost, nightFactor: d.nightFactor, visibilityKm: d.visibilityKm, seasonTint: d.tint.slice() as Vec3};
  }

  function isTransitioning() {
    return !disposed && (cold || fades.isTransitioning() || ease.active
      || styleWeights.some((weight, i) => Math.abs(weight - targetStyleWeights[i]!) > 1e-4));
  }

  function targetEnvironment(): EnvironmentState {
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
    const unit = res ? res!.units[activeBakeLayer >= 0 ? activeBakeLayer : fades.currentMorphUnit] : null;
    const warming = cold || (!!res && res!.units.some(u => u?.stage?.burst));
    return {
      layerTextures: [0, 1, 2, 3].map(i => displayTexture(i)),
      shadowTexture: displayTexture(SHADOW_UNIT),
      layerShifts: [0, 1, 2, 3].map(layerShift),
      banks: res?.units.map(u => u && ({fade: u.fade, previous: u.A.snapshot?.bakedPhase,
        current: u.B.snapshot?.bakedPhase, timestamp: u.B.snapshot?.timestamp})),
      activeBakeLayer,
      tilesDone: unit && unit.stage ? unit.stage!.done : 0,
      tileCount: unit ? unit.totalTiles : 0,
      bakePxThisFrame,
      avgBakePxPerFrame: pxFilled ? pxSum / pxFilled : 0,
      isWarmingUp: warming,
      morphCycleCount: fades.morphCycleCount,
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
    previewSteps,
    tierSteps,
    setTier,
    setReducedMotion: fades.setReducedMotion,
    setAmbientPaused(paused: boolean) { fades.setAmbientPaused(paused); },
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
    getEnvironmentFrame: getEnvironmentState as () => SkyEnvironmentFrame,
    getProfile: () => res?.profile ?? profile,
    isTransitioning,
    getSunDirection,
    getPaletteColors,
    getDebugInfo,
    dispose,
  };
}
