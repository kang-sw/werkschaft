// Ocean terrace v2 shell: presets, power states, lifecycle and the per-frame bake + ocean pass.
// One frame = baker.stepBake(...) (progressive cloud tiles) followed by renderer.render(...)
// (one fullscreen ocean/terrace draw, plus two picture-in-picture draws when the bake maps are shown).

// Sun / cover / wind mirror the clouds.js preset table (degrees; azimuth 0 = forward -Z, + toward +X).
const PRESETS = Object.freeze({
  summer: { label: '여름 뭉게구름', sunElevation: 50, sunAzimuth: -52, cloudCover: 0.30, windSpeed: 7, foam: 0, exposure: 0.74 },
  golden: { label: '노을 석양', sunElevation: 7, sunAzimuth: -14, cloudCover: 0.30, windSpeed: 5, foam: 0, exposure: 0.8 },
  breeze: { label: '오후 산들바람', sunElevation: 58, sunAzimuth: 128, cloudCover: 0.52, windSpeed: 13, foam: 0.5, exposure: 0.76 },
  storm: { label: '소나기 전', sunElevation: 28, sunAzimuth: -30, cloudCover: 0.56, windSpeed: 16, foam: 0.9, exposure: 0.7 },
});
const TILE_GRIDS = [64, 32, 16];
const FPS_CAP = 30;
const DPR_CAP = 1.25;
const PIXEL_BUDGET = 2100000;
const WIND_ANGLE = Math.atan2(0.95, 0.30);   // ocean swell heading (XZ), rolling in toward the terrace

const $ = id => document.getElementById(id);
const canvas = $('ocean-canvas');
const shell = $('bgal');
const plusPage = $('page-plus');
const pages = [...document.querySelectorAll('.gal-page')];
const dots = [...document.querySelectorAll('.gal-dot[data-page]')];
const presetButtons = [...document.querySelectorAll('.seg-btn[data-preset]')];
const tpfButtons = [...document.querySelectorAll('button[data-tiles-per-frame]')];
const cardButtons = [...document.querySelectorAll('button[data-card-style]')];
const motionQuery = matchMedia('(prefers-reduced-motion: reduce)');

const state = {
  page: 2, inView: true, lost: false, failed: false, disposed: false,
  reduced: motionQuery.matches, power: 'active', fps: 0, frames: 0, draws: 0,
};
const params = {
  preset: 'summer', time: 0, dt: 0,
  sunElevation: 50, sunAzimuth: -52, cloudCover: 0.30, windSpeed: 7,
  tileGrid: 64, tilesPerFrame: 1, foam: 0, exposure: 1.0,
  showDebugMaps: false, cardStyle: 'hidden',
};

let gl = null, baker = null, renderer = null, cloudState = null;
let raf = 0, timer = 0, toastTimer = 0, initGeneration = 0;
let lastFrame = 0, sampleStart = 0, sampleFrames = 0, lastTelemetry = 0;
let cssWidth = 1, cssHeight = 1, deviceWidth = 1, deviceHeight = 1, dpr = 1;
let pointer = [0, 0], targetPointer = [0, 0];
let settle = { frames: 0, cycle: 0 };
let debugLayout = { sky: [0, 0, 1, 1], shadow: [0, 0, 1, 1] };

const clamp = (v, lo, hi) => Math.min(hi, Math.max(lo, v));

// The one place UI state becomes baker input. Angles are degrees (elevation >= 3 keeps
// clouds.js on its degree branch); the cloud wind heading stays the preset's own.
function bakeParams() {
  return {
    preset: params.preset, time: params.time, dt: params.dt,
    sunElevation: params.sunElevation, sunAzimuth: params.sunAzimuth,
    cloudCover: params.cloudCover, windSpeed: params.windSpeed,
    tileGrid: params.tileGrid, tilesPerFrame: params.tilesPerFrame,
  };
}
function oceanView() {
  const breathe = state.reduced ? [0, 0] : [Math.sin(params.time * 0.21) * 0.035, Math.sin(params.time * 0.137 + 1.3) * 0.022];
  const wind = params.windSpeed;
  return {
    width: deviceWidth, height: deviceHeight, time: params.time,
    eyeOffset: [pointer[0] * 0.22 + breathe[0], pointer[1] * 0.08 + breathe[1]],
    windAngle: WIND_ANGLE,
    waveScale: 0.55 + wind * 0.055,
    foam: params.foam * clamp((wind - 4) / 9, 0, 1.25),
    exposure: params.exposure,
    showDebugMaps: params.showDebugMaps,
    debugLayout,
  };
}

/* ---------- Power ---------- */
function visible() {
  return !state.disposed && !state.failed && !state.lost && state.page === 2 && state.inView && !document.hidden;
}
function cancelLoop() {
  clearTimeout(timer); cancelAnimationFrame(raf);
  timer = 0; raf = 0; lastFrame = 0; sampleStart = 0; sampleFrames = 0;
}
function setPower(mode) {
  state.power = mode;
  if (mode === 'sleep') state.fps = 0;
  const pill = $('power-state');
  if (pill.dataset.state !== mode) {
    pill.dataset.state = mode;
    $('power-label').textContent = mode === 'sleep' ? 'SLEEP 0 FPS' : 'ACTIVE';
  }
  if (mode === 'sleep') $('fps').textContent = '0';
  shell.dataset.power = mode;
}
function sleep() { cancelLoop(); setPower('sleep'); }
function wake() {
  // Reduced motion renders only until the current bake settles, then sleeps again.
  settle = { frames: 0, cycle: cloudState?.cycleCount ?? 0 };
  if (visible() && renderer && !raf && !timer) raf = requestAnimationFrame(frame);
}
function syncVisibility() {
  if (!visible()) sleep();
  else wake();
}
function schedule(delay) {
  if (!visible()) { sleep(); return; }
  timer = setTimeout(() => { timer = 0; raf = requestAnimationFrame(frame); }, Math.max(0, delay));
}
function settled() {
  if (!cloudState) return false;
  settle.frames++;
  const budget = Math.ceil((cloudState.tileCount || params.tileGrid) / params.tilesPerFrame);
  if (settle.frames >= budget * 3 + 12) return true;
  if (settle.frames < 2 || cloudState.warmingUp) return false;
  return (cloudState.cycleCount ?? 0) > settle.cycle || settle.frames >= budget + 4;
}

/* ---------- Frame ---------- */
function frame(timestamp) {
  raf = 0;
  if (!visible() || !baker || !renderer || gl?.isContextLost()) { sleep(); return; }
  const interval = 1000 / FPS_CAP;
  if (lastFrame && timestamp - lastFrame < interval - 2) { schedule(interval - (timestamp - lastFrame) - 2); return; }
  params.dt = state.reduced ? 0 : Math.min(0.1, lastFrame ? (timestamp - lastFrame) / 1000 : 1 / FPS_CAP);
  params.time += params.dt;
  const k = state.reduced ? 1 : 1 - Math.exp(-Math.max(1 / FPS_CAP, params.dt) * 4.5);
  for (let i = 0; i < 2; i++) pointer[i] = state.reduced ? 0 : pointer[i] + (targetPointer[i] - pointer[i]) * k;
  lastFrame = timestamp;
  try {
    cloudState = baker.stepBake(bakeParams(), { tileGrid: params.tileGrid, tilesPerFrame: params.tilesPerFrame });
    renderer.render(oceanView(), cloudState);
  } catch (error) {
    if (state.lost || gl?.isContextLost()) { sleep(); return; }
    fail(error); return;
  }
  state.frames++;
  setPower('active');
  if (!sampleStart) { sampleStart = timestamp; sampleFrames = 0; }
  sampleFrames++;
  if (timestamp - sampleStart >= 500) {
    state.fps = Math.round((sampleFrames - 1) * 1000 / (timestamp - sampleStart));
    sampleStart = timestamp; sampleFrames = 1;
  }
  if (timestamp - lastTelemetry > 240) { lastTelemetry = timestamp; updateTelemetry(); }
  if (state.reduced && settled()) { updateTelemetry(); sleep(); return; }
  schedule(interval - (performance.now() - timestamp) - 2);
}
function updateTelemetry() {
  if (state.power === 'active') $('fps').textContent = String(state.fps);
  const total = cloudState?.tileCount || params.tileGrid;
  const index = clamp(cloudState?.tileIndex ?? 0, 0, total);
  $('tile-count').textContent = String(total);
  $('tile-progress').textContent = `${index}/${total}`;
  const ms = Number(cloudState?.bakeMs);
  $('bake-ms').textContent = Number.isFinite(ms) ? ms.toFixed(2) : '—';
  if (params.showDebugMaps) {
    const r = cloudState?.lastTileRect;
    const px = r && r.length >= 4 ? [Math.round(r[0] * 1024), Math.round(r[1] * 512), Math.round(r[2] * 1024), Math.round(r[3] * 512)] : null;
    $('debug-sky-label').textContent = `스테이징 하늘 · 1024×512 · 타일 ${index}/${total}${px ? ` · ${px[2]}×${px[3]} @${px[0]},${px[1]}` : ''}`;
  }
}

/* ---------- Size ---------- */
function resize() {
  const rect = plusPage.getBoundingClientRect();
  cssWidth = Math.max(1, rect.width); cssHeight = Math.max(1, rect.height);
  dpr = Math.min(devicePixelRatio || 1, DPR_CAP);
  dpr *= Math.min(1, Math.sqrt(PIXEL_BUDGET / Math.max(1, cssWidth * cssHeight * dpr * dpr)));
  deviceWidth = Math.max(1, Math.round(cssWidth * dpr));
  deviceHeight = Math.max(1, Math.round(cssHeight * dpr));
  if (canvas.width !== deviceWidth || canvas.height !== deviceHeight) { canvas.width = deviceWidth; canvas.height = deviceHeight; }
  layoutDebug();
  wake();
}
function layoutDebug() {
  const page = plusPage.getBoundingClientRect();
  const bar = document.querySelector('.ctrl-bar').getBoundingClientRect();
  const label = 18, gap = 10, margin = 12;
  const skyW = Math.round(clamp(cssWidth * 0.34, 170, 320)), skyH = Math.round(skyW / 2);
  const skyTop = Math.round(bar.bottom - page.top) + gap + label;
  const side = skyH;
  const fitsRight = margin + skyW + gap + side <= cssWidth - margin;
  const shadowX = fitsRight ? margin + skyW + gap : margin;
  const shadowTop = fitsRight ? skyTop : skyTop + skyH + gap + label;
  const toDevice = (x, y, w, h) => {
    const sx = deviceWidth / cssWidth, sy = deviceHeight / cssHeight;
    return [Math.round(x * sx), Math.round((cssHeight - y - h) * sy), Math.round(w * sx), Math.round(h * sy)];
  };
  debugLayout = { sky: toDevice(margin, skyTop, skyW, skyH), shadow: toDevice(shadowX, shadowTop, side, side) };
  const skyLabel = $('debug-sky-label'), shadowLabel = $('debug-shadow-label');
  skyLabel.style.setProperty('--x', `${margin}px`); skyLabel.style.setProperty('--y', `${skyTop - label}px`);
  skyLabel.style.maxWidth = `${skyW}px`;
  shadowLabel.style.setProperty('--x', `${shadowX}px`); shadowLabel.style.setProperty('--y', `${shadowTop - label}px`);
  shadowLabel.style.maxWidth = `${Math.max(side, 120)}px`;
}

/* ---------- Setup / failure ---------- */
function fail(error) {
  state.failed = true;
  sleep();
  shell.dataset.fallback = '';
  $('fallback').hidden = false;
  $('fallback-message').textContent = error?.message || 'WebGL2를 사용할 수 없습니다. 브라우저의 하드웨어 가속 설정을 확인해 주세요.';
  console.error('[ocean-terrace]', error);
}
async function initialize() {
  const generation = ++initGeneration;
  sleep();
  try {
    const [{ createCloudBaker }, { createOceanRenderer }] = await Promise.all([import('./clouds.js'), import('./ocean.js')]);
    if (state.disposed || generation !== initGeneration || state.lost) return;
    gl = canvas.getContext('webgl2', { alpha: false, antialias: false, depth: false, stencil: false, powerPreference: 'high-performance', preserveDrawingBuffer: false });
    if (!gl) throw new Error('WebGL2를 사용할 수 없습니다. 브라우저의 하드웨어 가속 설정을 확인해 주세요.');
    renderer?.dispose(); baker?.dispose();
    baker = createCloudBaker(gl);
    renderer = createOceanRenderer(gl, baker);
    cloudState = null;
    state.failed = false;
    $('fallback').hidden = true;
    delete shell.dataset.fallback;
    resize();
  } catch (error) { if (generation === initGeneration && !state.lost) fail(error); }
}

/* ---------- Controls ---------- */
function applyPreset(name) {
  const preset = PRESETS[name] || PRESETS.summer;
  params.preset = PRESETS[name] ? name : 'summer';
  Object.assign(params, {
    sunElevation: preset.sunElevation, sunAzimuth: preset.sunAzimuth, cloudCover: preset.cloudCover,
    windSpeed: preset.windSpeed, foam: preset.foam, exposure: preset.exposure,
  });
  presetButtons.forEach(b => b.setAttribute('aria-pressed', String(b.dataset.preset === params.preset)));
  $('preset-name').textContent = preset.label;
  canvas.setAttribute('aria-label', `${preset.label} 하늘 아래 반짝이는 바다가 내려다보이는 3D 테라스 창`);
  syncSliders();
  wake();
}
function syncSliders() {
  $('sun-elevation').value = String(params.sunElevation);
  $('cloud-cover').value = String(params.cloudCover);
  $('wind-speed').value = String(params.windSpeed);
  $('sun-elevation-value').textContent = `${Math.round(params.sunElevation)}°`;
  $('cloud-cover-value').textContent = `${Math.round(params.cloudCover * 100)}%`;
  $('wind-speed-value').textContent = `${Number(params.windSpeed).toFixed(params.windSpeed % 1 ? 1 : 0)} m/s`;
}
function setTileGrid(value) {
  params.tileGrid = TILE_GRIDS.includes(value) ? value : 64;
  $('tile-grid').value = String(params.tileGrid);
  $('tile-count').textContent = String(params.tileGrid);
  wake();
}
function setTilesPerFrame(value) {
  params.tilesPerFrame = value === 2 ? 2 : 1;
  tpfButtons.forEach(b => b.setAttribute('aria-pressed', String(Number(b.dataset.tilesPerFrame) === params.tilesPerFrame)));
  wake();
}
function setDebugMaps(on) {
  params.showDebugMaps = !!on;
  $('debug-maps').checked = params.showDebugMaps;
  $('debug-labels').hidden = !params.showDebugMaps;
  plusPage.toggleAttribute('data-debug', params.showDebugMaps);
  layoutDebug();
  updateTelemetry();
  wake();
}
function setCardStyle(style) {
  params.cardStyle = ['hidden', 'glass', 'solid'].includes(style) ? style : 'hidden';
  const launcher = $('launcher');
  launcher.dataset.cardStyle = params.cardStyle;
  launcher.inert = params.cardStyle === 'hidden';
  launcher.setAttribute('aria-hidden', String(params.cardStyle === 'hidden'));
  cardButtons.forEach(b => b.setAttribute('aria-pressed', String(b.dataset.cardStyle === params.cardStyle)));
}
function popover(open) {
  $('settings-popover').hidden = !open;
  $('settings-button').setAttribute('aria-expanded', String(open));
}
function toast(message) {
  $('toast').textContent = message;
  $('toast').hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { $('toast').hidden = true; }, 2400);
}
function showPage(index) {
  state.page = clamp(index, 0, 2);
  // The GPU stops before the outgoing page starts its CSS slide.
  if (state.page !== 2) sleep();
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
  popover(false);
  if (state.page === 2) syncVisibility();
}

for (const dot of dots) {
  dot.addEventListener('click', () => showPage(Number(dot.dataset.page)));
  dot.addEventListener('keydown', event => {
    if (!['ArrowUp', 'ArrowDown', 'Home', 'End'].includes(event.key)) return;
    event.preventDefault();
    const next = event.key === 'Home' ? 0 : event.key === 'End' ? 2 : (state.page + (event.key === 'ArrowUp' ? 2 : 1)) % 3;
    showPage(next); dots[next].focus();
  });
}
document.querySelectorAll('.gal-rzone[data-step]').forEach(b => b.addEventListener('click', () => showPage((state.page + Number(b.dataset.step) + 3) % 3)));
document.querySelectorAll('[data-return]').forEach(b => b.addEventListener('click', () => showPage(2)));
presetButtons.forEach(b => b.addEventListener('click', () => applyPreset(b.dataset.preset)));
tpfButtons.forEach(b => b.addEventListener('click', () => setTilesPerFrame(Number(b.dataset.tilesPerFrame))));
cardButtons.forEach(b => b.addEventListener('click', () => setCardStyle(b.dataset.cardStyle)));
$('tile-grid').addEventListener('change', event => setTileGrid(Number(event.target.value)));
$('debug-maps').addEventListener('change', event => setDebugMaps(event.target.checked));
$('settings-button').addEventListener('click', () => popover($('settings-popover').hidden));
$('sun-elevation').addEventListener('input', event => { params.sunElevation = Number(event.target.value); syncSliders(); wake(); });
$('cloud-cover').addEventListener('input', event => { params.cloudCover = Number(event.target.value); syncSliders(); wake(); });
$('wind-speed').addEventListener('input', event => { params.windSpeed = Number(event.target.value); syncSliders(); wake(); });
document.addEventListener('pointerdown', event => { if (!$('controls').contains(event.target)) popover(false); });
document.addEventListener('keydown', event => {
  if (event.key !== 'Escape' || $('settings-popover').hidden) return;
  popover(false); $('settings-button').focus();
});
document.querySelectorAll('.launch-card[data-launch]').forEach(b => b.addEventListener('click', () => {
  if (b.dataset.launch === 'terminal') showPage(0);
  else if (b.dataset.launch === 'files') showPage(1);
  else toast('웹 카드 데모 · 실제 작업 공간에서 페이지를 연결할 수 있어요.');
}));
plusPage.addEventListener('pointermove', event => {
  if (state.reduced) return;
  const rect = plusPage.getBoundingClientRect();
  targetPointer = [clamp((event.clientX - rect.left) / rect.width * 2 - 1, -1, 1), clamp(1 - (event.clientY - rect.top) / rect.height * 2, -1, 1)];
}, { passive: true });
plusPage.addEventListener('pointerleave', () => { targetPointer = [0, 0]; });
window.addEventListener('blur', () => { targetPointer = [0, 0]; });
document.addEventListener('visibilitychange', syncVisibility);
motionQuery.addEventListener('change', event => { state.reduced = event.matches; targetPointer = [0, 0]; pointer = [0, 0]; wake(); });

canvas.addEventListener('webglcontextlost', event => {
  event.preventDefault();
  state.lost = true; ++initGeneration;
  sleep();
  // Context-owned objects are already invalid; restoration creates fresh ones.
  baker = null; renderer = null; cloudState = null;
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
resizeObserver.observe(plusPage);
const intersectionObserver = new IntersectionObserver(entries => {
  state.inView = entries[0].isIntersecting;
  syncVisibility();
}, { threshold: 0 });
intersectionObserver.observe(plusPage);
window.addEventListener('pagehide', event => {
  sleep();
  if (event.persisted) return;
  state.disposed = true; ++initGeneration;
  clearTimeout(toastTimer);
  resizeObserver.disconnect(); intersectionObserver.disconnect();
  if (!state.lost) { renderer?.dispose(); baker?.dispose(); }
});
window.addEventListener('pageshow', event => { if (event.persisted) syncVisibility(); });

// Test/inspection hook (read-only snapshots plus live handles).
window.__oceanTerrace = { state, params, presets: PRESETS, cloudState: () => cloudState, gl: () => gl, debugLayout: () => debugLayout };

setCardStyle('hidden');
setTilesPerFrame(1);
applyPreset('summer');
initialize();
