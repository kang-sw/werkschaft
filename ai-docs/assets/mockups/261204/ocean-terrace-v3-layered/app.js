// Ocean terrace v3 shell: presets, 60/30 FPS pacing, power states, lifecycle and the per-frame
// layered-cloud step + ocean pass. One frame = baker.stepBake(dt, now) (60 FPS UV sweeps of the
// four cloud layers plus the low-tick in-place morph bake) followed by renderer.render(view)
// (one fullscreen ocean/terrace draw, plus five small inspector draws when the layer maps are on).

// Ocean-only look per weather preset; sun / wind / cover come from clouds.js CLOUD_PRESETS.
const OCEAN_LOOK = Object.freeze({
  summer: { label: '여름 뭉게구름', foam: 0, exposure: 0.74 },
  sunset: { label: '노을 석양', foam: 0, exposure: 0.8 },
  breeze: { label: '오후 산들바람', foam: 0.5, exposure: 0.76 },
  storm: { label: '소나기 전', foam: 0.9, exposure: 0.7 },
});
// Stand-ins until clouds.js has loaded (or if it lacks a preset).
const FALLBACK_SKY = Object.freeze({
  summer: { sunElevationDeg: 50, sunAzimuthDeg: -52, windSpeed: 7, windAngleDeg: 18, coverage: 0.3 },
  sunset: { sunElevationDeg: 7, sunAzimuthDeg: -14, windSpeed: 5, windAngleDeg: 12, coverage: 0.3 },
  breeze: { sunElevationDeg: 58, sunAzimuthDeg: 128, windSpeed: 13, windAngleDeg: 24, coverage: 0.5 },
  storm: { sunElevationDeg: 28, sunAzimuthDeg: -30, windSpeed: 16, windAngleDeg: 30, coverage: 0.56 },
});
const PRESET_IDS = Object.keys(OCEAN_LOOK);
const FPS_CAPS = [60, 30];
const MORPH_MODES = ['slow', 'normal', 'off'];
const QUALITIES = ['balanced', 'high', 'lite'];
const RANGE = Object.freeze({ sun: [0, 75], wind: [0, 20], cover: [0.15, 0.9] });
const DPR_CAP = 1.25;
const PIXEL_BUDGET = 2_100_000;
const TERRACE_PAGE = 1;                       // Page 2 · 3D 테라스
const WIND_ANGLE = Math.atan2(0.95, 0.30);    // ocean swell heading (XZ), rolling in toward the terrace
const SETTLE_MAX_FRAMES = 240;                // reduced motion: hard cap on the post-change bake
const TELEMETRY_MS = 250;
const LAYER_ALPHA_CHANNEL = 3;                // layer textures keep the cloud alpha in .a

const $ = id => document.getElementById(id);
const canvas = $('ocean-canvas');
const shell = $('bgal');
const terracePage = $('page-terrace');
const pages = [$('page-1'), terracePage];
const dots = [...document.querySelectorAll('.gal-dot[data-page]')];
const switchButtons = [...document.querySelectorAll('.page-switch [data-goto]')];
const presetButtons = [...document.querySelectorAll('.seg-btn[data-preset]')];
const fpsButtons = [...document.querySelectorAll('button[data-fps-cap]')];
const morphButtons = [...document.querySelectorAll('button[data-morph]')];
const qualityButtons = [...document.querySelectorAll('button[data-quality]')];
const layerLabels = [...document.querySelectorAll('[data-layer-label]')];
const motionQuery = matchMedia('(prefers-reduced-motion: reduce)');

const state = {
  page: TERRACE_PAGE, inView: true, lost: false, failed: false, disposed: false,
  reduced: motionQuery.matches, power: 'active', fps: 0, frames: 0, benching: false,
};
const params = {
  preset: 'summer', time: 0, dt: 0,
  sunElevationDeg: 50, sunAzimuthDeg: -52, windSpeed: 7, windAngleDeg: 18, coverage: 0.3,
  quality: 'balanced', morphTickMode: 'slow', fpsCap: 60,
  foam: 0, exposure: 0.74, showLayerMaps: false, oceanLod: true,
};

let cloudModule = null, oceanModule = null;
let gl = null, baker = null, renderer = null;
let raf = 0, timer = 0, toastTimer = 0, initGeneration = 0;
let lastFrame = 0, sampleStart = 0, sampleFrames = 0, lastTelemetry = 0;
let cssWidth = 1, cssHeight = 1, deviceWidth = 1, deviceHeight = 1, dpr = 1;
let pointer = [0, 0], targetPointer = [0, 0];
let settle = { frames: 0 };
let paramsDirty = true;
let lastInfo = null;
let debugLayout = { layers: [], shadow: null };

const clamp = (v, lo, hi) => Math.min(hi, Math.max(lo, v));

/* ---------- Params ---------- */
// The one place UI state becomes baker input (degrees, m/s, 0..1 cover).
function bakeParams() {
  return {
    preset: params.preset,
    sunElevationDeg: params.sunElevationDeg, sunAzimuthDeg: params.sunAzimuthDeg,
    windSpeed: params.windSpeed, windAngleDeg: params.windAngleDeg, coverage: params.coverage,
    quality: params.quality, morphTickMode: params.morphTickMode,
  };
}
function markDirty() { paramsDirty = true; settle = { frames: 0 }; wake(); }
function oceanView(info) {
  const breathe = state.reduced ? [0, 0] : [Math.sin(params.time * 0.21) * 0.035, Math.sin(params.time * 0.137 + 1.3) * 0.022];
  const wind = params.windSpeed;
  return {
    width: deviceWidth, height: deviceHeight, time: params.time,
    eyeOffset: [pointer[0] * 0.22 + breathe[0], pointer[1] * 0.08 + breathe[1]],
    windAngle: WIND_ANGLE,
    waveScale: 0.55 + wind * 0.055,
    foam: params.foam * clamp((wind - 4) / 9, 0, 1.25),
    exposure: params.exposure,
    quality: params.quality,
    oceanLod: params.oceanLod,
    shadowGain: 1.35,
    showLayerMaps: params.showLayerMaps,
    debugLayout, debugInfo: info,
    layerAlphaChannel: LAYER_ALPHA_CHANNEL,
  };
}

/* ---------- Power ---------- */
function visible() {
  return !state.disposed && !state.failed && !state.lost && state.page === TERRACE_PAGE && state.inView && !document.hidden;
}
function cancelLoop() {
  clearTimeout(timer); cancelAnimationFrame(raf);
  timer = 0; raf = 0; lastFrame = 0; sampleStart = 0; sampleFrames = 0;
}
function setPower(mode) {
  if (mode === 'sleep') state.fps = 0;
  if (state.power === mode) return;
  state.power = mode;
  const pill = $('power-state');
  pill.dataset.state = mode;
  $('power-label').textContent = mode === 'sleep' ? 'SLEEP 0 FPS' : 'ACTIVE';
  $('hud-badge').dataset.state = mode;
  if (mode === 'sleep') { $('badge-fps').textContent = '0'; $('tm-fps').textContent = '0'; }
  shell.dataset.power = mode;
}
function sleep() { cancelLoop(); setPower('sleep'); }
function wake() {
  if (visible() && renderer && !raf && !timer) raf = requestAnimationFrame(frame);
}
function syncVisibility() {
  if (!visible()) sleep();
  else wake();
}
// 60 FPS rides requestAnimationFrame directly; a lower cap sleeps on a timer between frames
// so the browser is not woken at every vsync.
function scheduleNext() {
  if (!visible()) { sleep(); return; }
  const wait = lastFrame + 1000 / params.fpsCap - performance.now() - 6;
  if (wait > 4) timer = setTimeout(() => { timer = 0; if (visible()) raf = requestAnimationFrame(frame); else sleep(); }, wait);
  else raf = requestAnimationFrame(frame);
}
// Reduced motion renders until the layer bake has settled, then sleeps until the next change.
function settled(info) {
  settle.frames++;
  if (settle.frames >= SETTLE_MAX_FRAMES) return true;
  if (settle.frames < 3) return false;
  return info ? !info.isWarmingUp : settle.frames >= 30;
}

/* ---------- Frame ---------- */
function frame(timestamp) {
  raf = 0;
  if (!visible() || !baker || !renderer || gl?.isContextLost()) { sleep(); return; }
  if (state.benching) { raf = requestAnimationFrame(frame); return; }
  const interval = 1000 / params.fpsCap;
  if (lastFrame && timestamp - lastFrame < interval * 0.8) { scheduleNext(); return; }
  params.dt = state.reduced ? 0 : Math.min(0.1, lastFrame ? (timestamp - lastFrame) / 1000 : 1 / params.fpsCap);
  params.time += params.dt;
  const k = state.reduced ? 1 : 1 - Math.exp(-Math.max(1 / params.fpsCap, params.dt) * 4.5);
  for (let i = 0; i < 2; i++) pointer[i] = state.reduced ? 0 : pointer[i] + (targetPointer[i] - pointer[i]) * k;
  lastFrame = timestamp;
  const telemetryDue = timestamp - lastTelemetry > TELEMETRY_MS;
  let info = null;
  try {
    if (paramsDirty) { baker.setParams(bakeParams()); paramsDirty = false; }
    baker.stepBake(params.dt, params.time);
    if (params.showLayerMaps || state.reduced || telemetryDue) info = baker.getDebugInfo();
    renderer.render(oceanView(info));
  } catch (error) {
    if (state.lost || gl?.isContextLost()) { sleep(); return; }
    fail(error); return;
  }
  if (info) lastInfo = info;
  state.frames++;
  setPower('active');
  if (!sampleStart) { sampleStart = timestamp; sampleFrames = 0; }
  sampleFrames++;
  if (timestamp - sampleStart >= 500) {
    state.fps = Math.round((sampleFrames - 1) * 1000 / (timestamp - sampleStart));
    sampleStart = timestamp; sampleFrames = 1;
  }
  if (telemetryDue) { lastTelemetry = timestamp; updateTelemetry(); }
  if (state.reduced && settled(info)) { updateTelemetry(); sleep(); return; }
  scheduleNext();
}

const formatPx = v => !Number.isFinite(v) ? '—' : v >= 9950 ? `${(v / 1000).toFixed(v >= 99500 ? 0 : 1)}k` : String(Math.round(v));
function updateTelemetry() {
  const fps = state.power === 'active' ? state.fps : 0;
  $('badge-fps').textContent = String(fps);
  $('tm-fps').textContent = String(fps);
  const info = lastInfo;
  const layers = cloudModule?.LAYER_COUNT ?? 4;
  $('tm-layers').textContent = `${layers}L`;
  $('badge-mode').textContent = `${layers}L 스윕`;
  const bakePx = info ? Number(info.avgBakePxPerFrame ?? info.bakePxThisFrame) : NaN;
  $('tm-bake').textContent = params.morphTickMode === 'off' && info && !info.isWarmingUp ? formatPx(Number(info.bakePxThisFrame) || 0) : formatPx(bakePx);
  if (renderer?.lodStats && deviceWidth > 1) {
    const stats = renderer.lodStats(oceanView(null));
    $('tm-lod').textContent = `−${Math.round(stats.savings * 100)}%`;
    $('tm-lod').parentElement.title = `거리 LOD: 바다 픽셀당 스웰 밴드 ${stats.bandsFull.toFixed(1)} → ${stats.bandsLod.toFixed(1)}개 · 셰이더 연산 약 ${Math.round(stats.savings * 100)}% 절감 추정 (v2 경로 대비)`;
  }
  if (params.showLayerMaps && info) {
    const shifts = info.layerShifts || [];
    for (const label of layerLabels) {
      const key = label.dataset.layerLabel;
      if (key === 'shadow') {
        label.textContent = `그림자 ${info.shadowSize ?? 256}² · RGB 3채널 시차`;
        continue;
      }
      const i = Number(key);
      const active = info.activeBakeLayer === i && !(params.morphTickMode === 'off' && !info.isWarmingUp);
      const shift = Number(shifts[i]);
      label.toggleAttribute('data-active', active);
      label.textContent = `L${i} · u ${Number.isFinite(shift) ? (((shift % 1) + 1) % 1).toFixed(3) : '—'}${active ? ` · 굽기 ${info.tilesDone ?? 0}/${info.tileCount ?? 0}` : ''}`;
    }
  }
}

/* ---------- Size ---------- */
function resize() {
  const rect = terracePage.getBoundingClientRect();
  cssWidth = Math.max(1, rect.width); cssHeight = Math.max(1, rect.height);
  dpr = Math.min(devicePixelRatio || 1, DPR_CAP);
  dpr *= Math.min(1, Math.sqrt(PIXEL_BUDGET / Math.max(1, cssWidth * cssHeight * dpr * dpr)));
  deviceWidth = Math.max(1, Math.round(cssWidth * dpr));
  deviceHeight = Math.max(1, Math.round(cssHeight * dpr));
  if (canvas.width !== deviceWidth || canvas.height !== deviceHeight) { canvas.width = deviceWidth; canvas.height = deviceHeight; }
  layoutLayerMaps();
  wake();
}
// Inspector strips top-left (L0..L3 stacked, the shadow map beside them); they drop below
// the HUD bar when the bar has wrapped into their space.
function layoutLayerMaps() {
  const page = terracePage.getBoundingClientRect();
  const bar = document.querySelector('.hud-bar').getBoundingClientRect();
  const margin = 12, gap = 5;
  const texW = cloudModule?.CLOUD_TEX_WIDTH ?? 2048, texH = cloudModule?.CLOUD_TEX_HEIGHT ?? 512;
  const count = cloudModule?.LAYER_COUNT ?? 4;
  const stripW = Math.round(clamp(cssWidth * 0.3, 150, 300));
  const stripH = Math.max(24, Math.round(stripW * texH / texW));
  const side = Math.round(clamp(stripH * 2 + gap, 84, 150));
  const needW = margin + stripW + gap + side + margin;
  const barLeft = bar.left - page.left;
  const top = barLeft >= needW ? margin : Math.round(bar.bottom - page.top) + 10;
  const fitsRight = needW <= cssWidth;
  const sx = deviceWidth / cssWidth, sy = deviceHeight / cssHeight;
  const toDevice = (x, y, w, h) => [Math.round(x * sx), Math.round((cssHeight - y - h) * sy), Math.round(w * sx), Math.round(h * sy)];
  const layers = [];
  const placeLabel = (label, x, y, w) => {
    if (!label) return;
    label.style.setProperty('--x', `${x + 3}px`); label.style.setProperty('--y', `${y + 3}px`); label.style.setProperty('--w', `${Math.max(60, w - 6)}px`);
  };
  for (let i = 0; i < count; i++) {
    const y = top + i * (stripH + gap);
    layers.push(toDevice(margin, y, stripW, stripH));
    placeLabel(layerLabels.find(l => l.dataset.layerLabel === String(i)), margin, y, stripW);
  }
  const shadowX = fitsRight ? margin + stripW + gap : margin;
  const shadowY = fitsRight ? top : top + count * (stripH + gap);
  placeLabel(layerLabels.find(l => l.dataset.layerLabel === 'shadow'), shadowX, shadowY, Math.max(side, 150));
  debugLayout = { layers, shadow: toDevice(shadowX, shadowY, side, side) };
}

/* ---------- Setup / failure ---------- */
function fail(error) {
  state.failed = true;
  sleep();
  shell.dataset.fallback = '';
  $('fallback').hidden = false;
  $('fallback-message').textContent = error?.message || 'WebGL2를 사용할 수 없습니다. 브라우저의 하드웨어 가속 설정을 확인해 주세요.';
  console.error('[ocean-terrace-v3]', error);
}
async function initialize() {
  const generation = ++initGeneration;
  sleep();
  try {
    const [clouds, ocean] = await Promise.all([import('./clouds.js'), import('./ocean.js')]);
    if (state.disposed || generation !== initGeneration || state.lost) return;
    const firstLoad = !cloudModule;
    cloudModule = clouds; oceanModule = ocean;
    // low-power: the production posture for corporate / integrated GPUs.
    gl = canvas.getContext('webgl2', { alpha: false, antialias: false, depth: false, stencil: false, powerPreference: 'low-power', preserveDrawingBuffer: false });
    if (!gl) throw new Error('WebGL2를 사용할 수 없습니다. 브라우저의 하드웨어 가속 설정을 확인해 주세요.');
    renderer?.dispose(); baker?.dispose();
    renderer = null; baker = null; lastInfo = null;
    baker = clouds.createCloudBaker(gl, { quality: params.quality, morphTickMode: params.morphTickMode });
    renderer = ocean.createOceanRenderer(gl, baker);
    if (firstLoad) applyPreset(params.preset, { silent: true });
    paramsDirty = true;
    settle = { frames: 0 };
    state.failed = false;
    $('fallback').hidden = true;
    delete shell.dataset.fallback;
    resize();
  } catch (error) { if (generation === initGeneration && !state.lost) fail(error); }
}

/* ---------- Controls ---------- */
function skyPreset(name) {
  const fromClouds = cloudModule?.CLOUD_PRESETS?.[name];
  return { ...FALLBACK_SKY[name], ...(fromClouds || {}) };
}
function applyPreset(name, { silent = false } = {}) {
  const id = PRESET_IDS.includes(name) ? name : 'summer';
  const sky = skyPreset(id);
  const look = OCEAN_LOOK[id];
  params.preset = id;
  params.sunElevationDeg = clamp(Number(sky.sunElevationDeg), ...RANGE.sun);
  params.sunAzimuthDeg = Number(sky.sunAzimuthDeg) || 0;
  params.windSpeed = clamp(Number(sky.windSpeed), ...RANGE.wind);
  params.windAngleDeg = Number(sky.windAngleDeg) || 0;
  params.coverage = clamp(Number(sky.coverage), ...RANGE.cover);
  params.foam = look.foam; params.exposure = look.exposure;
  presetButtons.forEach(b => b.setAttribute('aria-pressed', String(b.dataset.preset === id)));
  $('preset-name').textContent = look.label;
  canvas.setAttribute('aria-label', `${look.label} 하늘 아래 반짝이는 바다가 내려다보이는 3D 테라스 창`);
  syncSliders();
  if (!silent) markDirty();
}
function syncSliders() {
  $('sun-elevation').value = String(params.sunElevationDeg);
  $('cloud-cover').value = String(params.coverage);
  $('wind-speed').value = String(params.windSpeed);
  $('sun-elevation-value').textContent = `${Math.round(params.sunElevationDeg)}°`;
  $('cloud-cover-value').textContent = `${Math.round(params.coverage * 100)}%`;
  $('wind-speed-value').textContent = `${Number(params.windSpeed).toFixed(params.windSpeed % 1 ? 1 : 0)} m/s`;
}
function pressOnly(buttons, attr, value) {
  buttons.forEach(b => b.setAttribute('aria-pressed', String(b.dataset[attr] === String(value))));
}
function setFpsCap(value) {
  params.fpsCap = FPS_CAPS.includes(value) ? value : 60;
  pressOnly(fpsButtons, 'fpsCap', params.fpsCap);
  sampleStart = 0;
  if (timer) { clearTimeout(timer); timer = 0; }
  wake();
}
function setMorphTick(mode) {
  params.morphTickMode = MORPH_MODES.includes(mode) ? mode : 'slow';
  pressOnly(morphButtons, 'morph', params.morphTickMode);
  markDirty();
}
function setQuality(quality) {
  params.quality = QUALITIES.includes(quality) ? quality : 'balanced';
  pressOnly(qualityButtons, 'quality', params.quality);
  markDirty();
  updateTelemetry();
}
function setLayerMaps(on) {
  params.showLayerMaps = !!on;
  $('layer-maps').checked = params.showLayerMaps;
  $('layer-labels').hidden = !params.showLayerMaps;
  terracePage.toggleAttribute('data-layer-maps', params.showLayerMaps);
  layoutLayerMaps();
  updateTelemetry();
  settle = { frames: 0 };
  wake();
}
function drawer(open) {
  $('settings-drawer').hidden = !open;
  $('settings-button').setAttribute('aria-expanded', String(open));
}
function toast(message) {
  $('toast').textContent = message;
  $('toast').hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { $('toast').hidden = true; }, 2400);
}
function showPage(index) {
  state.page = clamp(index, 0, pages.length - 1);
  // The GPU stops before the outgoing page starts its CSS slide.
  if (state.page !== TERRACE_PAGE) sleep();
  pages.forEach((page, i) => {
    page.style.setProperty('--gal-off', String(i - state.page));
    page.toggleAttribute('data-active', i === state.page);
    page.setAttribute('aria-hidden', String(i !== state.page));
    page.inert = i !== state.page;
  });
  dots.forEach((dot, i) => {
    dot.classList.toggle('active', i === state.page);
    dot.setAttribute('aria-selected', String(i === state.page));
    dot.tabIndex = i === state.page ? 0 : -1;
  });
  switchButtons.forEach(b => b.setAttribute('aria-pressed', String(Number(b.dataset.goto) === state.page)));
  drawer(false);
  if (state.page === TERRACE_PAGE) { settle = { frames: 0 }; syncVisibility(); }
}

for (const dot of dots) {
  dot.addEventListener('click', () => showPage(Number(dot.dataset.page)));
  dot.addEventListener('keydown', event => {
    if (!['ArrowUp', 'ArrowDown', 'Home', 'End'].includes(event.key)) return;
    event.preventDefault();
    const n = pages.length;
    const next = event.key === 'Home' ? 0 : event.key === 'End' ? n - 1 : (state.page + (event.key === 'ArrowUp' ? n - 1 : 1)) % n;
    showPage(next); dots[next].focus();
  });
}
document.querySelectorAll('.gal-rzone[data-step]').forEach(b => b.addEventListener('click', () => showPage((state.page + Number(b.dataset.step) + pages.length) % pages.length)));
switchButtons.forEach(b => b.addEventListener('click', () => showPage(Number(b.dataset.goto))));
document.querySelectorAll('[data-return]').forEach(b => b.addEventListener('click', () => showPage(TERRACE_PAGE)));
presetButtons.forEach(b => b.addEventListener('click', () => applyPreset(b.dataset.preset)));
fpsButtons.forEach(b => b.addEventListener('click', () => setFpsCap(Number(b.dataset.fpsCap))));
morphButtons.forEach(b => b.addEventListener('click', () => setMorphTick(b.dataset.morph)));
qualityButtons.forEach(b => b.addEventListener('click', () => setQuality(b.dataset.quality)));
$('layer-maps').addEventListener('change', event => setLayerMaps(event.target.checked));
$('settings-button').addEventListener('click', () => drawer($('settings-drawer').hidden));
$('sun-elevation').addEventListener('input', event => { params.sunElevationDeg = clamp(Number(event.target.value), ...RANGE.sun); syncSliders(); markDirty(); });
$('cloud-cover').addEventListener('input', event => { params.coverage = clamp(Number(event.target.value), ...RANGE.cover); syncSliders(); markDirty(); });
$('wind-speed').addEventListener('input', event => { params.windSpeed = clamp(Number(event.target.value), ...RANGE.wind); syncSliders(); markDirty(); });
document.addEventListener('pointerdown', event => { if (!$('hud').contains(event.target)) drawer(false); });
document.addEventListener('keydown', event => {
  if (event.key !== 'Escape' || $('settings-drawer').hidden) return;
  drawer(false); $('settings-button').focus();
});
terracePage.addEventListener('pointermove', event => {
  if (state.reduced) return;
  const rect = terracePage.getBoundingClientRect();
  targetPointer = [clamp((event.clientX - rect.left) / rect.width * 2 - 1, -1, 1), clamp(1 - (event.clientY - rect.top) / rect.height * 2, -1, 1)];
}, { passive: true });
terracePage.addEventListener('pointerleave', () => { targetPointer = [0, 0]; });
window.addEventListener('blur', () => { targetPointer = [0, 0]; });
document.addEventListener('visibilitychange', syncVisibility);
motionQuery.addEventListener('change', event => { state.reduced = event.matches; targetPointer = [0, 0]; pointer = [0, 0]; settle = { frames: 0 }; wake(); });

canvas.addEventListener('webglcontextlost', event => {
  event.preventDefault();
  state.lost = true; ++initGeneration;
  sleep();
  // Context-owned objects are already invalid; restoration creates fresh ones.
  baker = null; renderer = null; lastInfo = null;
  shell.dataset.fallback = '';
  $('fallback').hidden = false;
  $('fallback-message').textContent = '그래픽 연결이 잠시 끊겼어요. 연결이 돌아오면 장면을 자동으로 복원합니다.';
});
canvas.addEventListener('webglcontextrestored', () => { state.lost = false; initialize(); });
$('retry').addEventListener('click', () => {
  if (state.lost) toast('그래픽 연결 복원을 기다리는 중입니다.');
  else { state.failed = false; initialize(); }
});

const resizeObserver = new ResizeObserver(() => resize());
resizeObserver.observe(terracePage);
const intersectionObserver = new IntersectionObserver(entries => {
  state.inView = entries[0].isIntersecting;
  syncVisibility();
}, { threshold: 0 });
intersectionObserver.observe(terracePage);
window.addEventListener('pagehide', event => {
  sleep();
  if (event.persisted) return;
  state.disposed = true; ++initGeneration;
  clearTimeout(toastTimer);
  resizeObserver.disconnect(); intersectionObserver.disconnect();
  if (!state.lost) { renderer?.dispose(); baker?.dispose(); }
});
window.addEventListener('pageshow', event => { if (event.persisted) syncVisibility(); });

// Waits for the GPU to drain via a fence (Chrome's gl.finish() is only a flush, and
// readPixels stalls with a console warning); polls between tasks, so it resolves async.
async function gpuIdle() {
  const sync = gl.fenceSync(gl.SYNC_GPU_COMMANDS_COMPLETE, 0);
  gl.flush();
  for (;;) {
    const status = gl.clientWaitSync(sync, 0, 0);
    if (status !== gl.TIMEOUT_EXPIRED || gl.isContextLost()) break;
    await new Promise(resolve => setTimeout(resolve, 0));
  }
  gl.deleteSync(sync);
}

// Ocean-pass benchmark (inspection only): average ms per draw with the distance LOD on or off
// (off = the v2 sea path); oceanOnly scissors the draw to the visible sea rows. The frame loop
// skips rendering while it runs so only the benchmark draws reach the GPU.
async function bench(frames = 12, { lod = true, oceanOnly = true } = {}) {
  if (!renderer || !gl || gl.isContextLost() || state.benching) return null;
  state.benching = true;
  try {
    const view = oceanView(null);
    view.oceanLod = lod; view.showLayerMaps = false;
    if (oceanOnly && oceanModule?.oceanRowSpan) view.scissorRows = oceanModule.oceanRowSpan(deviceWidth, deviceHeight);
    await gpuIdle();
    renderer.render(view);
    await gpuIdle();
    const start = performance.now();
    for (let i = 0; i < frames; i++) { view.time += 1 / 60; renderer.render(view); }
    await gpuIdle();
    return { msPerDraw: (performance.now() - start) / frames, rows: view.scissorRows || [0, deviceHeight], size: [deviceWidth, deviceHeight] };
  } finally {
    state.benching = false;
  }
}

// Test/inspection hook (read-only snapshots plus live handles).
window.__oceanTerrace = {
  state, params, look: OCEAN_LOOK,
  gl: () => gl, baker: () => baker, renderer: () => renderer,
  debugInfo: () => baker?.getDebugInfo?.() ?? null,
  lodStats: () => (renderer && deviceWidth > 1 ? renderer.lodStats(oceanView(null)) : null),
  layout: () => debugLayout, size: () => [deviceWidth, deviceHeight],
  bench,
};

setFpsCap(60);
pressOnly(morphButtons, 'morph', params.morphTickMode);
pressOnly(qualityButtons, 'quality', params.quality);
applyPreset('summer', { silent: true });
initialize();
