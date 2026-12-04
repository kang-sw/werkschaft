// Shared linear-HDR lighting parameters feed both the cloud baker and ocean pass.
export const PRESETS = {
  'golden-hour': { elev: 14, az: -20, sunColor: [7.2, 3.9, 1.8], skyZenith: [0.16, 0.34, 0.72], skyHorizon: [1.45, 0.78, 0.42], ambientColor: [0.34, 0.46, 0.68], cloudCover: 0.52, waveChop: 0.55, caption: 'GOLDEN HOUR' },
  'clear-noon': { elev: 40, az: 18, sunColor: [5.8, 5.5, 5.0], skyZenith: [0.12, 0.36, 0.88], skyHorizon: [0.72, 0.88, 1.05], ambientColor: [0.38, 0.56, 0.84], cloudCover: 0.46, waveChop: 0.48, caption: 'MEDITERRANEAN BLUE' },
  'sunset-swell': { elev: 5.5, az: -8, sunColor: [7.8, 2.5, 0.95], skyZenith: [0.11, 0.14, 0.36], skyHorizon: [1.75, 0.56, 0.28], ambientColor: [0.32, 0.24, 0.38], cloudCover: 0.60, waveChop: 0.68, caption: 'THE LAST LIGHT' },
  'moonlit-sea': { elev: 24, az: 15, sunColor: [0.85, 1.08, 1.65], skyZenith: [0.015, 0.028, 0.07], skyHorizon: [0.055, 0.09, 0.16], ambientColor: [0.045, 0.075, 0.14], cloudCover: 0.44, waveChop: 0.42, caption: 'UNDER THE SILVER MOON' },
};
const $ = id => document.getElementById(id);
const canvas = $('ocean-canvas');
const shell = $('bgal');
const viewport = $('viewport');
const plusPage = $('page-plus');
const pages = [...document.querySelectorAll('.gal-page')];
const dots = [...document.querySelectorAll('.gal-dot[data-page]')];
const motionQuery = matchMedia('(prefers-reduced-motion: reduce)');
const quality = {
  lite: { scale: 0.70, dpr: 1, fps: 30, tiles: 1, pixels: 1100000 },
  balanced: { scale: 1, dpr: 1.25, fps: 30, tiles: 1, pixels: 2100000 },
  high: { scale: 1, dpr: 1.5, fps: 60, tiles: 2, pixels: 3500000 },
};
const state = { page: 2, quality: 'balanced', saving: true, cardStyle: 'tint', reduced: motionQuery.matches, inView: true, lost: false, failed: false };
const params = {
  time: 18, dt: 0, width: 1, height: 1, pointer: [0, 0], sunDir: [0, 1, 0],
  sunColor: [], skyZenith: [], skyHorizon: [], ambientColor: [], cloudCover: 0.52,
  windSpeed: 18.0, windDir: [0.86 / Math.hypot(0.86, 0.51), 0.51 / Math.hypot(0.86, 0.51)], waveChop: 0.55,
  preset: 'golden-hour', tileGrid: 16, tilesPerFrame: 1, quality: 'balanced',
  showTerrace: true, showDebugMaps: false,
};
let gl, baker, renderer;
let raf = 0, timer = 0, toastTimer = 0;
let lastFrame = 0, lastInput = performance.now(), sampleStart = 0, frames = 0;
let reducedFrames = 40;
let cssWidth = 1, cssHeight = 1, actualDpr = 1;
let targetPointer = [0, 0];
let cloudState = null;
let oceanTiming = { cpuMs: 0, gpuMs: null };
let initGeneration = 0;
let disposed = false;

function applyPreset(name) {
  const p = PRESETS[name];
  const el = p.elev * Math.PI / 180, az = p.az * Math.PI / 180;
  params.preset = name;
  params.sunDir = [Math.sin(az) * Math.cos(el), Math.sin(el), -Math.cos(az) * Math.cos(el)];
  for (const key of ['sunColor', 'skyZenith', 'skyHorizon', 'ambientColor']) params[key] = [...p[key]];
  params.cloudCover = p.cloudCover;
  params.waveChop = p.waveChop;
  $('cloud-cover').value = String(p.cloudCover);
  $('wave-chop').value = String(p.waveChop);
  $('cloud-cover-value').textContent = `${Math.round(p.cloudCover * 100)}%`;
  $('wave-chop-value').textContent = `${Math.round(p.waveChop * 100)}%`;
  $('preset-caption').textContent = p.caption;
  document.querySelectorAll('[data-preset]').forEach(b => b.setAttribute('aria-pressed', String(b.dataset.preset === name)));
  baker?.invalidate();
  interact();
}
function visible() {
  return !disposed && !state.failed && !state.lost && state.page === 2 && state.inView && !document.hidden;
}
function cancelLoop() {
  clearTimeout(timer);
  cancelAnimationFrame(raf);
  timer = 0;
  raf = 0;
  lastFrame = 0;
  frames = 0;
  sampleStart = 0;
}
function power(mode) {
  const pill = $('power-state');
  if (pill.dataset.state === mode && pill.childNodes.length > 1) return;
  pill.dataset.state = mode;
  // Preserve the status dot while replacing its textual label.
  pill.replaceChildren(Object.assign(document.createElement('i'), { ariaHidden: 'true' }), document.createTextNode(mode === 'sleep' ? 'SLEEP 0 FPS' : mode.toUpperCase()));
  if (mode === 'sleep') $('fps').textContent = '0';
  shell.dataset.power = mode;
}
function sleep() { cancelLoop(); power('sleep'); }
function interact() {
  lastInput = performance.now();
  reducedFrames = Math.ceil(params.tileGrid * 2 / params.tilesPerFrame) + 8;
  if (visible() && renderer && !raf && !timer) raf = requestAnimationFrame(frame);
}
function syncVisibility() {
  if (!visible()) sleep();
  else { cancelLoop(); interact(); }
}
function resize() {
  const q = quality[state.quality];
  actualDpr = Math.min(devicePixelRatio || 1, q.dpr) * q.scale;
  actualDpr *= Math.min(1, Math.sqrt(q.pixels / Math.max(1, cssWidth * cssHeight * actualDpr * actualDpr)));
  const w = Math.max(1, Math.round(cssWidth * actualDpr));
  const h = Math.max(1, Math.round(cssHeight * actualDpr));
  if (canvas.width !== w || canvas.height !== h) { canvas.width = w; canvas.height = h; }
  params.width = w; params.height = h;
  plusPage.style.setProperty('--debug-h', `${Math.min(0.30, 230 / w) * cssWidth * 0.5}px`);
  $('resolution').textContent = `${w}×${h} (${actualDpr.toFixed(2)} DPR)`;
  interact();
}
function updateMetrics() {
  if (!cloudState) return;
  $('bake-ms').textContent = `${Number(cloudState.bakeMs || 0).toFixed(2)} ms`;
  $('bake-progress').textContent = `타일 ${cloudState.tilesDone}/${cloudState.tilesTotal} · 사이클 #${cloudState.cycleCount}`;
  const gpu = Number.isFinite(oceanTiming.gpuMs);
  $('ocean-ms').textContent = `${(gpu ? oceanTiming.gpuMs : oceanTiming.cpuMs).toFixed(2)} ms`;
  $('pass-label').textContent = gpu ? '1-pass · GPU 시간' : '1-pass · CPU 제출 시간';
  $('bake-ms').title = '구름 베이커가 보고한 프레임별 베이킹 시간';
}
function schedule(delay) {
  if (!visible()) { sleep(); return; }
  timer = setTimeout(() => { timer = 0; raf = requestAnimationFrame(frame); }, Math.max(0, delay));
}
function frame(timestamp) {
  raf = 0;
  if (!visible() || !baker || !renderer || gl?.isContextLost()) { sleep(); return; }
  const idle = state.saving && timestamp - lastInput > 2500;
  const fpsTarget = idle ? 6 : quality[state.quality].fps;
  const interval = 1000 / fpsTarget;
  if (lastFrame && timestamp - lastFrame < interval - 2) { schedule(interval - (timestamp - lastFrame) - 2); return; }
  params.dt = state.reduced ? 0 : Math.min(0.2, lastFrame ? (timestamp - lastFrame) / 1000 : 1 / fpsTarget);
  params.time += params.dt;
  const smooth = 1 - Math.exp(-Math.max(0.016, params.dt) * 5.5);
  for (let i = 0; i < 2; i++) params.pointer[i] = state.reduced ? 0 : params.pointer[i] + (targetPointer[i] - params.pointer[i]) * smooth;
  lastFrame = timestamp;
  try {
    cloudState = baker.stepBake(params, { forceAll: false });
    oceanTiming = renderer.render(params, cloudState);
  } catch (error) {
    if (state.lost || gl?.isContextLost()) { sleep(); return; }
    fail(error); return;
  }
  power(idle ? 'idle' : 'active');
  if (!sampleStart) sampleStart = timestamp;
  frames++;
  if (timestamp - sampleStart >= 600) {
    $('fps').textContent = String(Math.round((frames - 1) * 1000 / (timestamp - sampleStart)));
    sampleStart = timestamp; frames = 1;
  }
  updateMetrics();
  if (state.reduced && --reducedFrames <= 0) { sleep(); return; }
  schedule(interval - (performance.now() - timestamp) - 2);
}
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
    if (disposed || generation !== initGeneration || state.lost) return;
    gl = canvas.getContext('webgl2', { alpha: false, antialias: false, depth: false, stencil: false, powerPreference: 'low-power', preserveDrawingBuffer: false });
    if (!gl) throw new Error('WebGL2를 사용할 수 없습니다. 브라우저의 하드웨어 가속 설정을 확인해 주세요.');
    baker?.dispose(); renderer?.dispose();
    baker = createCloudBaker(gl);
    renderer = createOceanRenderer(gl);
    state.failed = false;
    cloudState = null;
    $('fallback').hidden = true;
    delete shell.dataset.fallback;
    resize();
    interact();
  } catch (error) { if (generation === initGeneration && !state.lost) fail(error); }
}
function showPage(index) {
  state.page = Math.max(0, Math.min(2, index));
  // The GPU is stopped before the outgoing page starts its CSS slide.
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
  $('controls').hidden = state.page !== 2;
  popover(false);
  if (state.page === 2) syncVisibility();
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
for (const dot of dots) {
  dot.addEventListener('click', () => showPage(Number(dot.dataset.page)));
  dot.addEventListener('keydown', event => {
    if (!['ArrowUp', 'ArrowDown', 'Home', 'End'].includes(event.key)) return;
    event.preventDefault();
    const next = event.key === 'Home' ? 0 : event.key === 'End' ? 2 : (state.page + (event.key === 'ArrowUp' ? 2 : 1)) % 3;
    showPage(next); dots[next].focus();
  });
}
document.querySelectorAll('[data-step]').forEach(button => button.addEventListener('click', () => showPage((state.page + Number(button.dataset.step) + 3) % 3)));
document.querySelectorAll('[data-return]').forEach(button => button.addEventListener('click', () => showPage(2)));
document.querySelectorAll('[data-preset]').forEach(button => button.addEventListener('click', () => applyPreset(button.dataset.preset)));
document.querySelectorAll('[data-quality]').forEach(button => button.addEventListener('click', () => {
  state.quality = button.dataset.quality;
  params.quality = state.quality;
  params.tilesPerFrame = quality[state.quality].tiles;
  document.querySelectorAll('[data-quality]').forEach(b => b.setAttribute('aria-pressed', String(b === button)));
  resize();
}));
$('settings-button').addEventListener('click', () => popover($('settings-popover').hidden));
document.addEventListener('pointerdown', event => {
  if (!$('controls').contains(event.target)) popover(false);
  interact();
});
document.addEventListener('keydown', event => {
  if (event.key === 'Escape') { popover(false); $('settings-button').focus(); }
  interact();
});
$('cloud-cover').addEventListener('input', event => {
  const next = Number(event.target.value);
  if (Math.abs(next - params.cloudCover) > 0.12) baker?.invalidate();
  params.cloudCover = next;
  $('cloud-cover-value').textContent = `${Math.round(next * 100)}%`;
  interact();
});
$('cloud-cover').addEventListener('change', () => { baker?.invalidate(); interact(); });
$('wave-chop').addEventListener('input', event => {
  params.waveChop = Number(event.target.value);
  $('wave-chop-value').textContent = `${Math.round(params.waveChop * 100)}%`;
  interact();
});
$('tile-grid').addEventListener('change', event => { params.tileGrid = Number(event.target.value); baker?.invalidate(); interact(); });
$('debug-maps').addEventListener('change', event => {
  params.showDebugMaps = event.target.checked;
  $('debug-labels').hidden = !params.showDebugMaps;
  plusPage.toggleAttribute('data-debug', params.showDebugMaps);
  interact();
});
$('show-terrace').addEventListener('change', event => { params.showTerrace = event.target.checked; interact(); });
$('idle-saving').addEventListener('change', event => { state.saving = event.target.checked; interact(); });
$('card-style').addEventListener('change', event => {
  state.cardStyle = event.target.value;
  $('launcher').dataset.cardStyle = state.cardStyle;
  $('launcher').inert = state.cardStyle === 'hidden';
  interact();
});
document.querySelectorAll('[data-launch]').forEach(button => button.addEventListener('click', () => {
  if (button.dataset.launch === 'terminal') showPage(0);
  else if (button.dataset.launch === 'files') showPage(1);
  else if (button.dataset.launch === 'web') toast('웹 카드 데모 · 실제 작업 공간에서 페이지를 연결할 수 있어요.');
}));
plusPage.addEventListener('pointermove', event => {
  if (state.reduced) return;
  const rect = plusPage.getBoundingClientRect();
  targetPointer = [Math.max(-1, Math.min(1, (event.clientX - rect.left) / rect.width * 2 - 1)), Math.max(-1, Math.min(1, 1 - (event.clientY - rect.top) / rect.height * 2))];
  interact();
}, { passive: true });
plusPage.addEventListener('pointerleave', () => { targetPointer = [0, 0]; interact(); });
document.addEventListener('visibilitychange', syncVisibility);
window.addEventListener('blur', () => { targetPointer = [0, 0]; lastInput = 0; });
window.addEventListener('resize', resize, { passive: true });
motionQuery.addEventListener('change', event => { state.reduced = event.matches; targetPointer = [0, 0]; interact(); });
canvas.addEventListener('webglcontextlost', event => {
  event.preventDefault();
  state.lost = true; ++initGeneration;
  sleep();
  // Context-owned objects are invalid already; restoration creates fresh ones.
  baker = null; renderer = null; gl = null;
  shell.dataset.fallback = '';
  $('fallback').hidden = false;
  $('fallback-message').textContent = '그래픽 연결이 잠시 끊겼어요. 연결이 돌아오면 장면을 자동으로 복원합니다.';
});
canvas.addEventListener('webglcontextrestored', () => { state.lost = false; initialize(); });
$('retry').addEventListener('click', () => {
  if (state.lost) toast('그래픽 연결 복원을 기다리는 중입니다.');
  else initialize();
});
const resizeObserver = new ResizeObserver(entries => {
  const box = entries[0].contentRect;
  cssWidth = Math.max(1, box.width); cssHeight = Math.max(1, box.height);
  resize();
});
resizeObserver.observe(viewport);
const intersectionObserver = new IntersectionObserver(entries => {
  state.inView = entries[0].isIntersecting;
  syncVisibility();
}, { threshold: 0 });
intersectionObserver.observe(viewport);
window.addEventListener('pagehide', event => {
  sleep();
  if (event.persisted) return;
  disposed = true; ++initGeneration;
  clearTimeout(toastTimer);
  resizeObserver.disconnect(); intersectionObserver.disconnect();
  if (!state.lost) { baker?.dispose(); renderer?.dispose(); }
});
window.addEventListener('pageshow', event => { if (event.persisted) syncVisibility(); });
applyPreset('golden-hour');
initialize();
