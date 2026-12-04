// Modular Sky & Cloud Base + Swappable Ground Scenario Shell (v4).
// Enforces iGPU-friendly caps (DPR_CAP=1.25, PIXEL_BUDGET=2.1M), 60/30 FPS pacing,
// instant 0 FPS sleep on hidden/out-of-view/reduced-motion, smooth camera drag + parallax,
// and live per-layer toggle telemetry.

import { clamp, DEG, buildCamera } from './math-utils.js';
import {
  createSkyBase, SKY_PRESETS, SKY_STYLES, SKY_ARCHETYPES, defaultDailySeed,
  WEATHER_MODES, SEASONS, TOD_MODES, wmoToWeatherState,
  CLOUD_TEX_WIDTH, CLOUD_TEX_HEIGHT, LAYER_COUNT,
} from './sky-base.js';
import { createMeadowGround, GRASS_COUNTS } from './ground-meadow.js';
import { createNeutralGround } from './ground-neutral.js';

const DPR_CAP = 1.25;
const PIXEL_BUDGET = 2_100_000;
const TELEMETRY_MS = 220;
const SETTLE_MAX_FRAMES = 220;
const YAW_LIMIT = 68 * DEG;
const PITCH_MIN = -14 * DEG;
const PITCH_MAX = 28 * DEG;

const $ = (id) => document.getElementById(id);
const stage = $('stage');
const canvas = $('scene-canvas');
const layerLabels = [...document.querySelectorAll('[data-layer-label]')];
const groundButtons = [...document.querySelectorAll('button[data-ground]')];
const styleButtons = [...document.querySelectorAll('button[data-style]')];
const weatherButtons = [...document.querySelectorAll('button[data-weather]')];
const seasonButtons = [...document.querySelectorAll('button[data-season]')];
const todButtons = [...document.querySelectorAll('button[data-tod]')];
const archetypeButtons = [...document.querySelectorAll('button[data-archetype]')];
const qualityButtons = [...document.querySelectorAll('button[data-quality]')];
const fpsButtons = [...document.querySelectorAll('button[data-fps-cap]')];
const morphButtons = [...document.querySelectorAll('button[data-morph]')];
const motionQuery = matchMedia('(prefers-reduced-motion: reduce)');

const state = {
  inView: true,
  lost: false,
  failed: false,
  disposed: false,
  reduced: motionQuery.matches,
  power: 'active',
  fps: 0,
  frameMs: 0,
  drawCalls: 0,
  grassInstances: 0,
  heroInstances: 0,
  ribbonInstances: 0,
  precipDrawCalls: 0,
  frames: 0,
  errors: [],
};

const params = {
  ground: 'meadow',
  style: 'realistic',
  preset: 'summer',
  weather: 'partly_cloudy',
  season: 'summer',
  tod: 'day',
  seed: defaultDailySeed(),
  archetype: 'auto',
  resolvedArchetype: 'cumulus_street',
  sunElevationDeg: 44,
  sunAzimuthDeg: -48,
  coverage: 0.38,
  cloudBaseM: 1250,
  windSpeed: 7.5,
  windAngleDeg: 64,
  haze: 1.0,
  quality: 'balanced',
  fpsCap: 60,
  morphTickMode: 'slow',
  showLayerMaps: false,
  layers: {
    clouds: true,
    precip: true,
    terrain: true,
    grass: true,
    ribbons: true,
    lake: true,
    birds: true,
  },
  time: 0,
  dt: 0,
};

// Camera interactive state (hover parallax + drag look-around, safely clamped).
const camCtrl = {
  yaw: 0,
  pitch: 0,
  targetYaw: 0,
  targetPitch: 0,
  pointerX: 0,
  pointerY: 0,
  targetPointerX: 0,
  targetPointerY: 0,
  dragging: false,
  lastX: 0,
  lastY: 0,
  pointerId: null,
};

let gl = null;
let skyBase = null;
let grounds = {};
let activeGround = null;
let raf = 0, timer = 0, toastTimer = 0;
let lastFrame = 0, sampleStart = 0, sampleFrames = 0, lastTelemetry = 0;
let frameMsSmooth = 8.0;
let cssWidth = 1, cssHeight = 1, deviceWidth = 1, deviceHeight = 1, dpr = 1;
let settleFrames = 0;
let skyDirty = true;
let lastInfo = null;
let debugLayout = { layers: [], shadow: null };

/* ---------- Helpers ---------- */
function pressOnly(buttons, attr, value) {
  buttons.forEach(b => b.setAttribute('aria-pressed', String(b.dataset[attr] === String(value))));
}

function formatCount(n) {
  if (!n) return '0';
  return n >= 1000 ? `${(n / 1000).toFixed(n >= 10000 ? 0 : 1)}k` : String(n);
}

function toast(message) {
  $('toast').textContent = message;
  $('toast').hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { $('toast').hidden = true; }, 2200);
}

function markSkyDirty() {
  skyDirty = true;
  settleFrames = 0;
  wake();
}

function syncSubtitle() {
  const gLabel = params.ground === 'meadow' ? '고산 초원' : '캘리브레이션';
  const wLabel = WEATHER_MODES[params.weather]?.label || params.weather;
  const snLabel = SEASONS[params.season]?.label || params.season;
  const tLabel = TOD_MODES[params.tod]?.label || params.tod;
  const aLabel = SKY_ARCHETYPES[params.resolvedArchetype]?.label || params.resolvedArchetype;
  $('drawer-subtitle').textContent = `${gLabel} · ${wLabel} · ${snLabel} · ${tLabel} · ${aLabel}`;
  $('tm-ground').textContent = `${gLabel} · ${wLabel} · ${aLabel}`;
  const seedEl = $('sky-seed-val');
  if (seedEl) seedEl.textContent = `#${params.seed}`;
  const resEl = $('archetype-resolved');
  if (resEl) resEl.textContent = params.archetype === 'auto' ? `자동 → ${aLabel}` : aLabel;
}

function syncSliders() {
  $('sun-elevation').value = String(params.sunElevationDeg);
  $('sun-elevation-val').textContent = `${Math.round(params.sunElevationDeg)}°`;
  $('sun-azimuth').value = String(params.sunAzimuthDeg);
  $('sun-azimuth-val').textContent = `${Math.round(params.sunAzimuthDeg)}°`;
  $('cloud-cover').value = String(params.coverage);
  $('cloud-cover-val').textContent = `${Math.round(params.coverage * 100)}%`;
  $('cloud-base').value = String(params.cloudBaseM);
  $('cloud-base-val').textContent = `${Math.round(params.cloudBaseM)} m`;
  $('wind-speed').value = String(params.windSpeed);
  $('wind-speed-val').textContent = `${Number(params.windSpeed).toFixed(params.windSpeed % 1 ? 1 : 0)} m/s`;
  $('wind-dir').value = String(params.windAngleDeg);
  $('wind-dir-val').textContent = `${Math.round(params.windAngleDeg)}°`;
  $('atmos-haze').value = String(params.haze);
  $('atmos-haze-val').textContent = `${Number(params.haze).toFixed(2)}×`;
}

function syncResetPill() {
  const moved = Math.abs(camCtrl.targetYaw) > 0.015 || Math.abs(camCtrl.targetPitch) > 0.015;
  $('reset-view-pill').hidden = !moved;
}

/* ---------- Power Management ---------- */
function isVisible() {
  return !state.disposed && !state.failed && !state.lost && state.inView && !document.hidden;
}

function cancelLoop() {
  clearTimeout(timer);
  cancelAnimationFrame(raf);
  timer = 0;
  raf = 0;
  lastFrame = 0;
  sampleStart = 0;
  sampleFrames = 0;
}

function setPower(mode) {
  if (mode === 'sleep') state.fps = 0;
  if (state.power === mode) return;
  state.power = mode;
  $('telemetry-pill').dataset.state = mode;
  if (mode === 'sleep') $('tm-fps').textContent = '0';
}

function sleep() {
  cancelLoop();
  setPower('sleep');
}

function wake() {
  if (isVisible() && skyBase && activeGround && !raf && !timer) {
    raf = requestAnimationFrame(frame);
  }
}

function syncVisibility() {
  if (!isVisible()) sleep();
  else wake();
}

function scheduleNext() {
  if (!isVisible()) { sleep(); return; }
  const wait = lastFrame + 1000 / params.fpsCap - performance.now() - 5;
  if (wait > 4) {
    timer = setTimeout(() => {
      timer = 0;
      if (isVisible()) raf = requestAnimationFrame(frame);
      else sleep();
    }, wait);
  } else {
    raf = requestAnimationFrame(frame);
  }
}

function isSettled(info) {
  settleFrames++;
  if (settleFrames >= SETTLE_MAX_FRAMES) return true;
  if (settleFrames < 4) return false;
  return info ? !info.isWarmingUp : settleFrames >= 24;
}

/* ---------- Size & Debug Overlay Layout ---------- */
function resize() {
  const rect = stage.getBoundingClientRect();
  cssWidth = Math.max(1, rect.width);
  cssHeight = Math.max(1, rect.height);
  dpr = Math.min(window.devicePixelRatio || 1, DPR_CAP);
  dpr *= Math.min(1, Math.sqrt(PIXEL_BUDGET / Math.max(1, cssWidth * cssHeight * dpr * dpr)));
  deviceWidth = Math.max(1, Math.round(cssWidth * dpr));
  deviceHeight = Math.max(1, Math.round(cssHeight * dpr));
  if (canvas.width !== deviceWidth || canvas.height !== deviceHeight) {
    canvas.width = deviceWidth;
    canvas.height = deviceHeight;
  }
  layoutLayerMaps();
  updateTelemetry();
  wake();
}

function layoutLayerMaps() {
  const margin = 12, gap = 5;
  const stripW = Math.round(clamp(cssWidth * 0.25, 140, 260));
  const stripH = Math.max(24, Math.round(stripW * CLOUD_TEX_HEIGHT / CLOUD_TEX_WIDTH));
  const side = Math.round(clamp(stripH * 2 + gap, 82, 136));
  const fitsRight = margin + stripW + gap + side + margin <= cssWidth * 0.56;
  const sx = deviceWidth / cssWidth, sy = deviceHeight / cssHeight;
  const toDevice = (x, y, w, h) => [
    Math.round(x * sx),
    Math.round((cssHeight - y - h) * sy),
    Math.round(w * sx),
    Math.round(h * sy),
  ];
  const placeLabel = (label, x, y, w) => {
    if (!label) return;
    label.style.setProperty('--x', `${x + 3}px`);
    label.style.setProperty('--y', `${y + 3}px`);
    label.style.setProperty('--w', `${Math.max(60, w - 6)}px`);
  };
  const layers = [];
  for (let i = 0; i < LAYER_COUNT; i++) {
    const y = margin + i * (stripH + gap);
    layers.push(toDevice(margin, y, stripW, stripH));
    placeLabel(layerLabels.find(l => l.dataset.layerLabel === String(i)), margin, y, stripW);
  }
  const shadowX = fitsRight ? margin + stripW + gap : margin;
  const shadowY = fitsRight ? margin : margin + LAYER_COUNT * (stripH + gap);
  placeLabel(layerLabels.find(l => l.dataset.layerLabel === 'shadow'), shadowX, shadowY, Math.max(side, 136));
  debugLayout = { layers, shadow: toDevice(shadowX, shadowY, side, side) };
}

/* ---------- Frame Loop ---------- */
function applySkyParams() {
  if (!skyBase) return;
  skyBase.setParams({
    style: params.style,
    seed: params.seed,
    archetype: params.archetype,
    sunElevationDeg: params.sunElevationDeg,
    sunAzimuthDeg: params.sunAzimuthDeg,
    coverage: params.coverage,
    cloudBaseM: params.cloudBaseM,
    windSpeed: params.windSpeed,
    windAngleDeg: params.windAngleDeg,
    haze: params.haze,
    quality: params.quality,
    morphTickMode: params.morphTickMode,
    cloudsEnabled: params.layers.clouds,
    precipEnabled: params.layers.precip,
  });
  const env = skyBase.getEnvironmentState();
  params.seed = env.seed;
  params.archetype = env.archetype;
  params.resolvedArchetype = env.resolvedArchetype;
  skyDirty = false;
}

function buildFrameCamera() {
  const base = activeGround.getDefaultCamera();
  const parallaxYaw = state.reduced ? 0 : camCtrl.pointerX * 0.045;
  const parallaxPitch = state.reduced ? 0 : camCtrl.pointerY * 0.022;
  const breatheY = state.reduced ? 0 : Math.sin(params.time * 0.42) * 0.025;
  return buildCamera({
    eye: [base.eye[0], base.eye[1] + breatheY, base.eye[2]],
    yaw: clamp(base.yaw + camCtrl.yaw + parallaxYaw, -YAW_LIMIT, YAW_LIMIT),
    pitch: clamp(base.pitch + camCtrl.pitch + parallaxPitch, PITCH_MIN, PITCH_MAX),
    fovYDeg: base.fovYDeg,
    width: deviceWidth,
    height: deviceHeight,
    near: 0.35,
    far: 20000,
  });
}

function renderOneFrame(dt) {
  const t0 = performance.now();
  if (skyDirty) applySkyParams();
  skyBase.stepBake(dt, params.time);

  const camera = buildFrameCamera();
  gl.bindFramebuffer(gl.FRAMEBUFFER, null);
  gl.viewport(0, 0, deviceWidth, deviceHeight);
  gl.clearColor(0.05, 0.07, 0.11, 1.0);
  gl.clearDepth(1.0);
  gl.depthMask(true);
  gl.clear(gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT);

  // 1. Active swappable ground scenario (opaque depth-writing geometry).
  const groundStats = activeGround.render(camera, skyBase, params.layers);
  let drawCalls = groundStats.drawCalls;

  // 2. Sky & 4-layer dynamic cloud backdrop (far-plane Early-Z pass).
  drawCalls += skyBase.drawSkyBackdrop(camera);

  // 3. Instanced 3D rain/snow pass (1 DC only when raining/snowing; 0 DC when dry).
  const precipDC = skyBase.drawPrecipitation(camera, params.layers.precip);
  drawCalls += precipDC;

  // 4. Optional debug layer map strips + 3-channel shadow map.
  if (params.showLayerMaps) {
    drawCalls += skyBase.drawLayerMapsDebug(debugLayout, params.time);
  }

  const elapsed = performance.now() - t0;
  frameMsSmooth += (elapsed - frameMsSmooth) * 0.18;
  state.frameMs = frameMsSmooth;
  state.drawCalls = drawCalls;
  state.grassInstances = groundStats.grassInstances || 0;
  state.heroInstances = groundStats.heroInstances || 0;
  state.ribbonInstances = groundStats.ribbonInstances || 0;
  state.precipDrawCalls = precipDC;
}

function frame(timestamp) {
  raf = 0;
  if (!isVisible() || !skyBase || !activeGround || gl?.isContextLost()) {
    sleep();
    return;
  }
  const interval = 1000 / params.fpsCap;
  if (lastFrame && timestamp - lastFrame < interval * 0.8) {
    scheduleNext();
    return;
  }
  params.dt = state.reduced ? 0 : Math.min(0.1, lastFrame ? (timestamp - lastFrame) / 1000 : 1 / params.fpsCap);
  params.time += params.dt;

  // Smooth camera & parallax damping.
  const damp = state.reduced ? 1 : 1 - Math.exp(-Math.max(1 / 60, params.dt) * 8.5);
  camCtrl.yaw += (camCtrl.targetYaw - camCtrl.yaw) * damp;
  camCtrl.pitch += (camCtrl.targetPitch - camCtrl.pitch) * damp;
  const pDamp = state.reduced ? 1 : 1 - Math.exp(-Math.max(1 / 60, params.dt) * 4.5);
  camCtrl.pointerX += ((state.reduced ? 0 : camCtrl.targetPointerX) - camCtrl.pointerX) * pDamp;
  camCtrl.pointerY += ((state.reduced ? 0 : camCtrl.targetPointerY) - camCtrl.pointerY) * pDamp;

  lastFrame = timestamp;
  const telemetryDue = timestamp - lastTelemetry > TELEMETRY_MS;
  let info = null;
  try {
    renderOneFrame(params.dt);
    if (params.showLayerMaps || state.reduced || telemetryDue) {
      info = skyBase.getDebugInfo();
    }
  } catch (err) {
    if (state.lost || gl?.isContextLost()) { sleep(); return; }
    fail(err);
    return;
  }

  if (info) lastInfo = info;
  state.frames++;
  setPower('active');
  if (!sampleStart) { sampleStart = timestamp; sampleFrames = 0; }
  sampleFrames++;
  if (timestamp - sampleStart >= 500) {
    state.fps = Math.round((sampleFrames - 1) * 1000 / (timestamp - sampleStart));
    sampleStart = timestamp;
    sampleFrames = 1;
  }
  if (telemetryDue) {
    lastTelemetry = timestamp;
    updateTelemetry();
  }
  if (state.reduced && isSettled(info)) {
    updateTelemetry();
    sleep();
    return;
  }
  scheduleNext();
}

function updateTelemetry() {
  const fps = state.power === 'active' ? state.fps : 0;
  $('tm-fps').textContent = String(fps);
  $('tm-ms').textContent = state.frameMs.toFixed(1);
  $('tm-dc').textContent = String(state.drawCalls);
  $('tm-grass').textContent = formatCount(state.grassInstances);
  $('tm-res').textContent = `${deviceWidth}×${deviceHeight} @${dpr.toFixed(2)}×`;

  if (params.showLayerMaps && lastInfo) {
    const shifts = lastInfo.layerShifts || [];
    for (const label of layerLabels) {
      const key = label.dataset.layerLabel;
      if (key === 'shadow') {
        label.textContent = `그림자 ${lastInfo.shadowSize ?? 256}² · RGB 3채널`;
        continue;
      }
      const i = Number(key);
      const active = lastInfo.activeBakeLayer === i && !(params.morphTickMode === 'off' && !lastInfo.isWarmingUp);
      const sh = Number(shifts[i]);
      label.toggleAttribute('data-active', active);
      label.textContent = `L${i} · u ${Number.isFinite(sh) ? (((sh % 1) + 1) % 1).toFixed(3) : '—'}${active ? ` · 굽기 ${lastInfo.tilesDone ?? 0}/${lastInfo.tileCount ?? 0}` : ''}`;
    }
  }
}

/* ---------- Lifecycle & Setup ---------- */
function fail(error) {
  state.failed = true;
  state.errors.push(String(error?.message || error));
  sleep();
  $('fallback').hidden = false;
  $('fallback-message').textContent = error?.message || 'WebGL2 초기화 중 오류가 발생했습니다.';
  console.error('[sky-base-meadow-v4]', error);
}

function disposeGLObjects() {
  for (const g of Object.values(grounds)) g?.dispose?.();
  grounds = {};
  activeGround = null;
  skyBase?.dispose?.();
  skyBase = null;
  lastInfo = null;
}

function initialize() {
  sleep();
  try {
    gl = canvas.getContext('webgl2', {
      alpha: false,
      antialias: true,
      depth: true,
      stencil: false,
      powerPreference: 'low-power',
      preserveDrawingBuffer: false,
    });
    if (!gl) throw new Error('WebGL2를 사용할 수 없습니다. 브라우저의 하드웨어 가속을 확인해 주세요.');

    disposeGLObjects();
    skyBase = createSkyBase(gl, {
      weather: params.weather,
      season: params.season,
      tod: params.tod,
      style: params.style,
      seed: params.seed,
      archetype: params.archetype,
      quality: params.quality,
      morphTickMode: params.morphTickMode,
      cloudsEnabled: params.layers.clouds,
      precipEnabled: params.layers.precip,
    });
    grounds.meadow = createMeadowGround(gl, { quality: params.quality });
    grounds.neutral = createNeutralGround(gl);
    activeGround = grounds[params.ground] || grounds.meadow;

    syncFromSkyEnv(skyBase.getEnvironmentState());
    skyDirty = false;
    settleFrames = 0;
    state.failed = false;
    $('fallback').hidden = true;
    syncSubtitle();
    syncSliders();
    resize();
    // Kick one immediate warm-up frame so the canvas is never blank on load.
    renderOneFrame(0);
    lastInfo = skyBase.getDebugInfo();
    updateTelemetry();
    wake();
  } catch (err) {
    if (!state.lost) fail(err);
  }
}

/* ---------- Control Actions ---------- */
function setGround(mode) {
  const id = mode === 'neutral' ? 'neutral' : 'meadow';
  params.ground = id;
  if (grounds[id]) activeGround = grounds[id];
  pressOnly(groundButtons, 'ground', id);
  syncSubtitle();
  resetView({ silent: true });
  settleFrames = 0;
  updateTelemetry();
  wake();
}

function setStyle(styleId) {
  const id = SKY_STYLES[styleId] ? styleId : 'realistic';
  params.style = id;
  pressOnly(styleButtons, 'style', id);
  syncSubtitle();
  markSkyDirty();
}

function syncFromSkyEnv(env) {
  if (!env) return;
  params.preset = env.preset;
  params.weather = env.weather;
  params.season = env.season;
  params.tod = env.tod;
  params.style = env.style;
  if (env.seed !== undefined) params.seed = env.seed;
  if (env.archetype) params.archetype = env.archetype;
  if (env.resolvedArchetype) params.resolvedArchetype = env.resolvedArchetype;
  params.coverage = env.coverage;
  params.cloudBaseM = env.cloudBaseM;
  params.windSpeed = env.windSpeed;
  params.windAngleDeg = env.windAngleDeg;
  params.haze = env.haze;
  const sun = env.sunDir;
  if (sun) {
    params.sunElevationDeg = Math.round(Math.asin(clamp(sun[1], -1, 1)) / DEG);
    params.sunAzimuthDeg = Math.round(Math.atan2(sun[0], -sun[2]) / DEG);
  }
  pressOnly(weatherButtons, 'weather', params.weather);
  pressOnly(seasonButtons, 'season', params.season);
  pressOnly(todButtons, 'tod', params.tod);
  pressOnly(styleButtons, 'style', params.style);
  pressOnly(archetypeButtons, 'archetype', params.archetype);
  syncSubtitle();
  syncSliders();
}

function setSeed(nextSeed, { silent = false } = {}) {
  if (skyBase) {
    skyBase.setSeed(nextSeed);
    syncFromSkyEnv(skyBase.getEnvironmentState());
    skyDirty = false;
    settleFrames = 0;
    wake();
  } else {
    params.seed = Math.abs(Math.trunc(Number(nextSeed))) || defaultDailySeed();
    syncSubtitle();
    markSkyDirty();
  }
  if (!silent) {
    const aLabel = SKY_ARCHETYPES[params.resolvedArchetype]?.label || params.resolvedArchetype;
    toast(`하늘 시드 #${params.seed} · ${aLabel}`);
  }
  return params.seed;
}

function randomizeSeed({ silent = false } = {}) {
  if (skyBase) {
    skyBase.randomizeSeed();
    syncFromSkyEnv(skyBase.getEnvironmentState());
    skyDirty = false;
    settleFrames = 0;
    wake();
  } else {
    params.seed = Math.floor(100000 + Math.random() * 899999);
    syncSubtitle();
    markSkyDirty();
  }
  if (!silent) {
    const aLabel = SKY_ARCHETYPES[params.resolvedArchetype]?.label || params.resolvedArchetype;
    toast(`새 하늘 #${params.seed} · ${aLabel}`);
  }
  return params.seed;
}

function setArchetype(archetypeId) {
  const id = SKY_ARCHETYPES[archetypeId] ? archetypeId : 'auto';
  params.archetype = id;
  if (skyBase) {
    skyBase.setParams({ archetype: id });
    syncFromSkyEnv(skyBase.getEnvironmentState());
    skyDirty = false;
    settleFrames = 0;
    wake();
  } else {
    pressOnly(archetypeButtons, 'archetype', id);
    syncSubtitle();
    markSkyDirty();
  }
}

function setCoverage(cov) {
  const v = clamp(Number(cov) > 1.001 ? Number(cov) / 100 : Number(cov), 0, 1);
  if (!Number.isFinite(v)) return;
  params.coverage = v;
  syncSliders();
  markSkyDirty();
}

function applyWeatherState(payload) {
  if (!payload || typeof payload !== 'object') return;
  if (skyBase) {
    const env = skyBase.applyWeatherState(payload);
    syncFromSkyEnv(env);
    skyDirty = false;
    settleFrames = 0;
    wake();
    return env;
  }
  const src = payload.wmoCode !== undefined ? wmoToWeatherState(payload.wmoCode, payload) : payload;
  if (src.weather && WEATHER_MODES[src.weather]) params.weather = src.weather;
  if (src.season && SEASONS[src.season]) params.season = src.season;
  if (src.tod && TOD_MODES[src.tod]) params.tod = src.tod;
  if (src.style && SKY_STYLES[src.style]) params.style = src.style;
  pressOnly(weatherButtons, 'weather', params.weather);
  pressOnly(seasonButtons, 'season', params.season);
  pressOnly(todButtons, 'tod', params.tod);
  pressOnly(styleButtons, 'style', params.style);
  syncSubtitle();
  return null;
}

function setWeather(weatherId) {
  if (!WEATHER_MODES[weatherId]) return;
  applyWeatherState({ weather: weatherId });
}

function setSeason(seasonId) {
  if (!SEASONS[seasonId]) return;
  applyWeatherState({ season: seasonId });
}

function setTod(todId) {
  if (!TOD_MODES[todId]) return;
  applyWeatherState({ tod: todId });
}

function setPreset(presetId) {
  const P = SKY_PRESETS[presetId];
  if (!P) return;
  if (skyBase) {
    skyBase.setParams({ preset: P.id });
    syncFromSkyEnv(skyBase.getEnvironmentState());
    skyDirty = false;
    settleFrames = 0;
    wake();
  } else {
    params.preset = P.id;
    params.sunElevationDeg = P.sunElevationDeg;
    params.sunAzimuthDeg = P.sunAzimuthDeg;
    params.coverage = P.coverage;
    params.cloudBaseM = P.cloudBaseM;
    params.windSpeed = P.windSpeed;
    params.windAngleDeg = P.windAngleDeg;
    params.haze = P.haze;
    syncSubtitle();
    syncSliders();
    markSkyDirty();
  }
}

function setQuality(q) {
  const id = GRASS_COUNTS[q] ? q : 'balanced';
  params.quality = id;
  pressOnly(qualityButtons, 'quality', id);
  grounds.meadow?.setQuality(id);
  markSkyDirty();
  updateTelemetry();
}

function setFpsCap(cap) {
  params.fpsCap = cap === 30 ? 30 : 60;
  pressOnly(fpsButtons, 'fpsCap', params.fpsCap);
  sampleStart = 0;
  if (timer) { clearTimeout(timer); timer = 0; }
  wake();
}

function setMorph(mode) {
  params.morphTickMode = ['slow', 'normal', 'off'].includes(mode) ? mode : 'slow';
  pressOnly(morphButtons, 'morph', params.morphTickMode);
  markSkyDirty();
}

function setLayer(name, on) {
  if (!(name in params.layers)) return;
  params.layers[name] = !!on;
  const el = $(`layer-${name}`);
  if (el) el.checked = params.layers[name];
  if (name === 'clouds' || name === 'precip') markSkyDirty();
  else { settleFrames = 0; wake(); }
}

function setLayerMaps(on) {
  params.showLayerMaps = !!on;
  $('layer-debug').checked = params.showLayerMaps;
  $('layer-labels').hidden = !params.showLayerMaps;
  layoutLayerMaps();
  settleFrames = 0;
  updateTelemetry();
  wake();
}

function setDrawer(open) {
  $('settings-drawer').hidden = !open;
  $('settings-button').setAttribute('aria-expanded', String(open));
}

function resetView({ silent = false } = {}) {
  camCtrl.targetYaw = 0;
  camCtrl.targetPitch = 0;
  syncResetPill();
  settleFrames = 0;
  if (!silent) toast('시점을 기본 구도로 복원했습니다.');
  wake();
}

/* ---------- Event Wiring ---------- */
groundButtons.forEach(b => b.addEventListener('click', () => setGround(b.dataset.ground)));
styleButtons.forEach(b => b.addEventListener('click', () => setStyle(b.dataset.style)));
weatherButtons.forEach(b => b.addEventListener('click', () => setWeather(b.dataset.weather)));
seasonButtons.forEach(b => b.addEventListener('click', () => setSeason(b.dataset.season)));
todButtons.forEach(b => b.addEventListener('click', () => setTod(b.dataset.tod)));
archetypeButtons.forEach(b => b.addEventListener('click', () => setArchetype(b.dataset.archetype)));
qualityButtons.forEach(b => b.addEventListener('click', () => setQuality(b.dataset.quality)));
fpsButtons.forEach(b => b.addEventListener('click', () => setFpsCap(Number(b.dataset.fpsCap))));
morphButtons.forEach(b => b.addEventListener('click', () => setMorph(b.dataset.morph)));

$('new-sky-btn').addEventListener('click', () => randomizeSeed());
$('drawer-new-sky-btn').addEventListener('click', () => randomizeSeed());
$('today-seed-btn').addEventListener('click', () => setSeed(defaultDailySeed()));
$('settings-button').addEventListener('click', () => setDrawer($('settings-drawer').hidden));
$('drawer-close').addEventListener('click', () => setDrawer(false));
$('reset-view-btn').addEventListener('click', () => resetView());
$('reset-view-pill').addEventListener('click', () => resetView());

$('sun-elevation').addEventListener('input', e => { params.sunElevationDeg = Number(e.target.value); syncSliders(); markSkyDirty(); });
$('sun-azimuth').addEventListener('input', e => { params.sunAzimuthDeg = Number(e.target.value); syncSliders(); markSkyDirty(); });
$('cloud-cover').addEventListener('input', e => { params.coverage = Number(e.target.value); syncSliders(); markSkyDirty(); });
$('cloud-base').addEventListener('input', e => { params.cloudBaseM = Number(e.target.value); syncSliders(); markSkyDirty(); });
$('wind-speed').addEventListener('input', e => { params.windSpeed = Number(e.target.value); syncSliders(); markSkyDirty(); });
$('wind-dir').addEventListener('input', e => { params.windAngleDeg = Number(e.target.value); syncSliders(); markSkyDirty(); });
$('atmos-haze').addEventListener('input', e => { params.haze = Number(e.target.value); syncSliders(); markSkyDirty(); });

for (const name of ['clouds', 'precip', 'terrain', 'grass', 'ribbons', 'lake', 'birds']) {
  $(`layer-${name}`).addEventListener('change', e => setLayer(name, e.target.checked));
}
$('layer-debug').addEventListener('change', e => setLayerMaps(e.target.checked));

// Close drawer when clicking canvas outside HUD.
document.addEventListener('pointerdown', e => {
  if (!$('hud').contains(e.target) && !$('settings-drawer').hidden) {
    setDrawer(false);
  }
});

// Keyboard shortcuts: H drawer, N new sky, R reset view, G switch ground, 1-7 weather modes, Esc close drawer.
document.addEventListener('keydown', e => {
  if (e.target && ['INPUT', 'TEXTAREA', 'SELECT'].includes(e.target.tagName)) return;
  const k = e.key.toLowerCase();
  if (k === 'escape' && !$('settings-drawer').hidden) { setDrawer(false); $('settings-button').focus(); }
  else if (k === 'h') setDrawer($('settings-drawer').hidden);
  else if (k === 'n') randomizeSeed();
  else if (k === 'r') resetView();
  else if (k === 'g') setGround(params.ground === 'meadow' ? 'neutral' : 'meadow');
  else if (['1', '2', '3', '4', '5', '6', '7'].includes(k)) {
    const ids = Object.keys(WEATHER_MODES);
    if (ids[Number(k) - 1]) setWeather(ids[Number(k) - 1]);
  }
});

// Smooth pointer hover parallax + drag look-around.
canvas.addEventListener('pointerdown', e => {
  if (e.button !== 0) return;
  camCtrl.dragging = true;
  camCtrl.pointerId = e.pointerId;
  camCtrl.lastX = e.clientX;
  camCtrl.lastY = e.clientY;
  canvas.classList.add('dragging');
  canvas.setPointerCapture(e.pointerId);
});
canvas.addEventListener('pointermove', e => {
  const rect = stage.getBoundingClientRect();
  if (!state.reduced) {
    camCtrl.targetPointerX = clamp((e.clientX - rect.left) / rect.width * 2 - 1, -1, 1);
    camCtrl.targetPointerY = clamp(1 - (e.clientY - rect.top) / rect.height * 2, -1, 1);
  }
  if (!camCtrl.dragging || e.pointerId !== camCtrl.pointerId) return;
  const dx = e.clientX - camCtrl.lastX;
  const dy = e.clientY - camCtrl.lastY;
  camCtrl.lastX = e.clientX;
  camCtrl.lastY = e.clientY;
  camCtrl.targetYaw = clamp(camCtrl.targetYaw - dx * 0.0032, -YAW_LIMIT, YAW_LIMIT);
  camCtrl.targetPitch = clamp(camCtrl.targetPitch - dy * 0.0026, PITCH_MIN, PITCH_MAX);
  syncResetPill();
  settleFrames = 0;
  wake();
});
const endDrag = e => {
  if (!camCtrl.dragging || e.pointerId !== camCtrl.pointerId) return;
  camCtrl.dragging = false;
  camCtrl.pointerId = null;
  canvas.classList.remove('dragging');
};
canvas.addEventListener('pointerup', endDrag);
canvas.addEventListener('pointercancel', endDrag);
canvas.addEventListener('dblclick', () => resetView());
stage.addEventListener('pointerleave', () => { camCtrl.targetPointerX = 0; camCtrl.targetPointerY = 0; });
window.addEventListener('blur', () => { camCtrl.targetPointerX = 0; camCtrl.targetPointerY = 0; });

document.addEventListener('visibilitychange', syncVisibility);
motionQuery.addEventListener('change', e => {
  state.reduced = e.matches;
  camCtrl.targetPointerX = 0; camCtrl.targetPointerY = 0;
  camCtrl.pointerX = 0; camCtrl.pointerY = 0;
  settleFrames = 0;
  wake();
});

canvas.addEventListener('webglcontextlost', e => {
  e.preventDefault();
  state.lost = true;
  sleep();
  skyBase = null;
  grounds = {};
  activeGround = null;
  $('fallback').hidden = false;
  $('fallback-message').textContent = 'WebGL 컨텍스트가 잠시 중단되었습니다. 복원 시 자동으로 재개됩니다.';
});
canvas.addEventListener('webglcontextrestored', () => {
  state.lost = false;
  initialize();
});
$('retry').addEventListener('click', () => {
  if (state.lost) toast('그래픽 연결 복원을 기다리는 중입니다.');
  else { state.failed = false; initialize(); }
});

const resizeObserver = new ResizeObserver(() => resize());
resizeObserver.observe(stage);
const intersectionObserver = new IntersectionObserver(entries => {
  state.inView = entries[0].isIntersecting;
  syncVisibility();
}, { threshold: 0 });
intersectionObserver.observe(stage);

window.addEventListener('pagehide', e => {
  sleep();
  if (e.persisted) return;
  state.disposed = true;
  clearTimeout(toastTimer);
  resizeObserver.disconnect();
  intersectionObserver.disconnect();
  if (!state.lost) disposeGLObjects();
});
window.addEventListener('pageshow', e => { if (e.persisted) syncVisibility(); });

// Inspection & automated verification handle (exposed on both __meadowV4 and __skyMeadow).
const apiHandle = {
  state,
  params,
  gl: () => gl,
  skyBase: () => skyBase,
  ground: () => activeGround,
  defaultDailySeed,
  SKY_ARCHETYPES,
  wmoToWeatherState,
  applyWeatherState,
  setWeather,
  setSeason,
  setTod,
  setSeed,
  randomizeSeed,
  setArchetype,
  setCoverage,
  setParams: (partial) => {
    if (!partial || typeof partial !== 'object') return;
    if (skyBase) {
      skyBase.setParams(partial);
      syncFromSkyEnv(skyBase.getEnvironmentState());
      skyDirty = false;
      settleFrames = 0;
      wake();
    }
  },
  setGround,
  setStyle,
  setPreset,
  setLayer,
  setLayerMaps,
  setQuality,
  setDrawer,
  resetView,
  renderOnce: (dt = 1 / 60) => { renderOneFrame(dt); updateTelemetry(); return gl ? gl.getError() : -1; },
  getTelemetry: () => ({
    fps: state.fps,
    frameMs: state.frameMs,
    drawCalls: state.drawCalls,
    precipDrawCalls: state.precipDrawCalls,
    grassInstances: state.grassInstances,
    heroInstances: state.heroInstances,
    ribbonInstances: state.ribbonInstances,
    resolution: [deviceWidth, deviceHeight],
    dpr,
    ground: params.ground,
    style: params.style,
    weather: params.weather,
    season: params.season,
    tod: params.tod,
    preset: params.preset,
    seed: params.seed,
    archetype: params.archetype,
    resolvedArchetype: params.resolvedArchetype,
    coverage: params.coverage,
    glError: gl ? gl.getError() : -1,
    errors: state.errors.slice(),
  }),
};
window.__skyMeadow = apiHandle;
window.__meadowV4 = apiHandle;

setStyle('realistic');
setQuality('balanced');
setFpsCap(60);
setMorph('slow');
initialize();
