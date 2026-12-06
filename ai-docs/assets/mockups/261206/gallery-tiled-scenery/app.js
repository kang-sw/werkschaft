// Gallery tiled scenery mockup — UI shell. The unmodified production
// scenery-host mount() owns sky, clouds, lighting, cadence and pointer damping;
// the tiled ray-march ground (tiled-ground.js) is registered as a ground id.
// UI state lives here; persistence + environment come from mock-api.js.
//
// PORT: the corner switcher maps onto dashboard-scenery-manager.js (variant
// setting) and gal-launch.js (.gl-scenery-bar pills); the HUD is mockup-only.
import { mount } from "./engine/scenery/scenery-host.js";
import { createGroundRegistry } from "./engine/scenery/ground-registry.js";
import { createTiledSceneryGround } from "./tiled-ground.js";
import { DRONE_PEAKS } from "./scene-drone-peaks.js";
import { SEOUL_RIVER } from "./scene-seoul-river.js";
import { CANYON_GORGE } from "./scene-canyon-gorge.js";
import * as api from "./mock-api.js";

const TILED = [DRONE_PEAKS, SEOUL_RIVER, CANYON_GORGE];
const TITLES = Object.fromEntries([...TILED.map((d) => [d.id, d.title]), ["meadow", "초원 호수 (현행)"]]);
const IDLE_AFTER_MS = 2500;
const qs = new URLSearchParams(location.search);
const $ = (id) => document.getElementById(id);
const el = (tag, cls, text) => { const n = document.createElement(tag); if (cls) n.className = cls; if (text != null) n.textContent = text; return n; };

const state = {
  scene: qs.get("scene") ?? "drone-peaks",
  preset: qs.get("preset") ?? "day",
  framing: qs.get("framing") === "pane" ? "pane" : "wide",
  parallax: qs.get("parallax") !== "0",
  cadence: qs.get("cadence") !== "0",
  vis: qs.get("vis") === "1",
  hud: qs.get("hud") === "1",
  target: "session",
};
let scenes = [], presets = [];
let adapter = null, handle = null;
let presetDate = new Date(2026, 6, 15, 13, 0, 0);
let lastActivity = performance.now();
const bump = () => { lastActivity = performance.now(); };

// ------------------------------------------------------------------ errors
const errBox = $("err"), errors = [];
function showError(msg) {
  const line = String(msg?.message ?? msg);
  if (errors.includes(line)) return;
  errors.push(line);
  console.error(line);
  errBox.textContent = errors.join("\n\n");
  errBox.hidden = false;
}
window.addEventListener("error", (e) => showError(e.message));
window.addEventListener("unhandledrejection", (e) => showError(e.reason));

// ------------------------------------------------------------- scenery host
const stage = $("stage"), gal = $("gal"), canvas = $("scenery");
const registry = createGroundRegistry();
registry.register("tiled-scenery", (gl) => {
  // Recreated on context restore: re-apply the current mockup settings.
  adapter = createTiledSceneryGround(gl, { scenes: TILED, initial: state.scene, onError: showError });
  adapter.setVisualize(state.vis);
  return adapter;
});
handle = mount({
  host: canvas,
  externalPresentation: true,
  registry,
  groundId: "tiled-scenery",
  now: () => presetDate,
  isIdle: () => state.cadence && !!adapter && !adapter.busy() && performance.now() - lastActivity >= IDLE_AFTER_MS,
  onFallback: (reason) => showError(`scenery fallback: ${reason}`),
});
new ResizeObserver(([entry]) => {
  const r = entry.contentRect;
  handle.setPresentation({ visible: r.width > 0 && r.height > 0, width: r.width, height: r.height });
  placeBar();
  bump();
}).observe(gal);
// Production rule: the corner bar lifts above the dock (data-chip-above) when
// the centered 720px dock would collide with it.
function placeBar() {
  const bar = $("bar"), dock = document.querySelector(".gl-dock");
  if (!bar.childElementCount) return;
  gal.removeAttribute("data-chip-above");
  const a = bar.getBoundingClientRect(), b = dock.getBoundingClientRect();
  if (a.left < b.right + 8 && a.top < b.bottom && a.bottom > b.top - 8) gal.setAttribute("data-chip-above", "");
}
gal.addEventListener("pointermove", (e) => {
  bump();
  if (!state.parallax) return;
  const r = gal.getBoundingClientRect();
  handle.setPointer((e.clientX - r.left) / r.width * 2 - 1, 1 - (e.clientY - r.top) / r.height * 2);
});
gal.addEventListener("pointerleave", () => handle.setPointer(null, null));
for (const ev of ["pointerdown", "wheel", "keydown"]) gal.addEventListener(ev, bump, { passive: true });

// --------------------------------------------------------------- controls
async function selectScene(id) {
  const r = await api.saveSceneSetting({ variant: id });
  if (!r.ok) { showError(r.error); return false; }
  state.scene = id;
  gal.dataset.scenery = id;
  try { adapter?.setScene(id); } catch (err) { showError(err); }
  bump();
  syncControls();
  return true;
}
async function applyPreset(id) {
  const r = await api.getEnvironment({ preset: id });
  if (!r.ok) { showError(r.error); return false; }
  state.preset = id;
  presetDate = r.data.date;
  handle.applyWeatherState(r.data.payload);
  bump();
  syncControls();
  return true;
}
function setFraming(f) { state.framing = f; stage.dataset.framing = f; bump(); syncControls(); }
function setHud(open) {
  state.hud = !!open;
  $("hud").dataset.collapsed = String(!state.hud);
  $("collapse").setAttribute("aria-expanded", String(state.hud));
}
function setVis(on) { state.vis = !!on; adapter?.setVisualize(state.vis); $("vis").checked = state.vis; bump(); }
function setParallax(on) { state.parallax = !!on; $("parallax").checked = state.parallax; if (!on) handle.setPointer(null, null); }
function setCadence(on) { state.cadence = !!on; $("cadence").checked = state.cadence; bump(); }

const ICONS = {
  term: '<path d="M4 6l4 4-4 4M10 15h6"/>',
  web: '<circle cx="10" cy="10" r="7"/><path d="M3 10h14M10 3c2.2 2 2.2 12 0 14M10 3c-2.2 2-2.2 12 0 14"/>',
  file: '<path d="M5 3h6l4 4v10H5zM11 3v4h4"/>',
  note: '<path d="M4 4h12v9l-4 4H4zM12 17v-4h4M7 8h6M7 11h4"/>',
};
const CARDS = [
  { ic: "term", t: "터미널", d: "셸 세션 고정" },
  { ic: "web", t: "웹 페이지", d: "URL 미리보기" },
  { ic: "file", t: "파일", d: "작업 트리 열람" },
  { ic: "note", t: "메모", d: "세션 노트 패드" },
];
function buildDock() {
  const cards = $("cards");
  for (const c of CARDS) {
    const b = el("button", "gl-card");
    b.type = "button";
    const ic = el("span", "gl-ic");
    ic.innerHTML = `<svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">${ICONS[c.ic]}</svg>`;
    b.append(ic, el("span", "gl-t", c.t), el("span", "gl-d", c.d));
    cards.append(b);
  }
  const dock = document.querySelector(".gl-dock");
  for (const b of dock.querySelectorAll(".gl-target-btn")) {
    b.addEventListener("click", () => {
      state.target = b.dataset.target;
      dock.dataset.target = state.target;
      for (const x of dock.querySelectorAll(".gl-target-btn")) x.setAttribute("aria-checked", String(x === b));
      $("scopeNote").textContent = state.target === "session" ? "이 세션 갤러리에 고정됩니다" : "모든 세션 갤러리에 고정됩니다";
    });
  }
}

function buildControls() {
  const bar = $("bar"), seg = $("sceneSeg"), chips = $("presets");
  for (const s of scenes) {
    const p = el("button", "gl-scenery-pill");
    p.type = "button";
    p.setAttribute("role", "radio");
    p.dataset.scene = s.id;
    p.title = `${s.label} — ${s.note}`;
    p.append(el("span", null, s.label));
    if (s.kind === "reference") p.append(el("span", "ref", "현행"));
    p.addEventListener("click", () => selectScene(s.id));
    bar.append(p);
    const b = el("button", null, s.kind === "reference" ? `${s.label} (현행)` : s.label);
    b.type = "button";
    b.dataset.scene = s.id;
    b.addEventListener("click", () => selectScene(s.id));
    seg.append(b);
  }
  bar.addEventListener("keydown", (e) => {
    if (e.key !== "ArrowLeft" && e.key !== "ArrowRight") return;
    const i = scenes.findIndex((s) => s.id === state.scene), n = scenes.length;
    const next = scenes[(i + (e.key === "ArrowRight" ? 1 : n - 1)) % n].id;
    selectScene(next).then(() => bar.querySelector(`[data-scene="${next}"]`)?.focus());
    e.preventDefault();
  });
  for (const p of presets) {
    const c = el("button", "chip", p.label);
    c.type = "button";
    c.dataset.preset = p.id;
    c.addEventListener("click", () => applyPreset(p.id));
    chips.append(c);
  }
  for (const b of $("framing").querySelectorAll("button")) b.addEventListener("click", () => setFraming(b.dataset.framing));
  $("vis").addEventListener("change", (e) => setVis(e.target.checked));
  $("parallax").addEventListener("change", (e) => setParallax(e.target.checked));
  $("cadence").addEventListener("change", (e) => setCadence(e.target.checked));
  $("rebake").addEventListener("click", () => { adapter?.retrigger(); bump(); });
  $("collapse").addEventListener("click", () => setHud(!state.hud));
}
function syncControls() {
  for (const b of $("sceneSeg").querySelectorAll("button")) b.setAttribute("aria-pressed", String(b.dataset.scene === state.scene));
  for (const c of $("presets").querySelectorAll(".chip")) c.setAttribute("aria-pressed", String(c.dataset.preset === state.preset));
  for (const b of $("framing").querySelectorAll("button")) b.setAttribute("aria-pressed", String(b.dataset.framing === state.framing));
}

// ------------------------------------------------------ telemetry + pills
const fpsWin = { t: performance.now(), frames: 0, rate: 0 };
function shownScene(s) { return s.view === "meadow" ? "meadow" : s.front; }
const fmtMs = (v, d = 1) => (v == null ? "—" : `${v.toFixed(d)} ms`);
function tickUi() {
  if (!adapter || !handle) return;
  const s = adapter.stats(), h = handle.getStats();
  const now = performance.now();
  if (now - fpsWin.t >= 1000) {
    fpsWin.rate = (h.frames - fpsWin.frames) * 1000 / (now - fpsWin.t);
    fpsWin.t = now; fpsWin.frames = h.frames;
  }
  const shown = shownScene(s);
  // Pills: aria-checked follows what is actually on screen, so it moves at the
  // atomic swap (with the GL crossfade), never at click time.
  for (const p of $("bar").children) {
    const id = p.dataset.scene, pending = id === state.scene && id !== shown;
    p.setAttribute("aria-checked", String(id === shown));
    p.tabIndex = id === state.scene ? 0 : -1;
    if (pending) {
      p.dataset.pending = "";
      p.style.setProperty("--p", id === "meadow" ? "1" : String(s.baking && s.scene === id ? s.tilesDone / s.tiles : 0));
    } else { delete p.dataset.pending; p.style.removeProperty("--p"); }
  }
  const tiled = s.scene !== "meadow";
  $("tScene").textContent = TITLES[state.scene] ?? state.scene;
  $("tTiles").textContent = tiled ? `${s.tilesDone}/${s.tiles}` : "—";
  $("tBar").style.width = `${tiled ? (s.tilesDone / s.tiles) * 100 : 0}%`;
  document.querySelector(".t-tiles").toggleAttribute("data-done", tiled && !s.baking);
  $("tBake").textContent = s.baking ? "진행 중" : s.lastBakeMs ? `${s.lastBakeMs} ms` : "—";
  const fps = $("tFps");
  if (!state.cadence) { fps.dataset.mode = "free"; fps.textContent = "30 FPS 고정"; }
  else if (h.fpsMode === 6) { fps.dataset.mode = "idle"; fps.textContent = "Idle 6 FPS"; }
  else if (h.fpsMode === 30) { fps.dataset.mode = "active"; fps.textContent = "Active 30 FPS"; }
  else { fps.dataset.mode = "free"; fps.textContent = "정지"; }
  $("tComp").textContent = s.gpuCompMs != null ? `GPU ${fmtMs(s.gpuCompMs, 2)}` : `CPU ${fmtMs(s.cpuMs, 2)}`;
  $("tRate").textContent = fpsWin.rate.toFixed(1);
  $("rebake").classList.toggle("running", s.baking);
  if (state.hud) {
    const rows = [
      ["화면", shown ? TITLES[shown] : "하늘만 (첫 베이크)"],
      ["베이크 사유", s.bakeReason ?? "—"],
      ["타일/프레임", `${s.tilesPerFrame} · 4×4`],
      ["베이크 크기", s.bakeSize ? `${s.bakeSize[0]}×${s.bakeSize[1]} (±8%)` : "—"],
      ["직전 베이크", s.lastBakeMs ? `${s.lastBakeMs} ms / ${s.lastBakeFrames} f` : "—"],
      ["GPU 베이크(2타일)", fmtMs(s.gpuBakeMs, 2)],
      ["GPU 합성", fmtMs(s.gpuCompMs, 2)],
      ["CPU 프레임", fmtMs(s.cpuMs, 2)],
      ["스왑", String(s.swaps)],
      ["컴파일", Object.entries(s.compileMs).map(([k, v]) => `${k.replace(/-(bake|composite)$/, (m, x) => (x === "bake" ? "·B" : "·C"))} ${v}`).join(" ") || "—"],
    ];
    const dl = $("detail");
    if (dl.childElementCount !== rows.length * 2) dl.replaceChildren(...rows.flatMap(() => [el("dt"), el("dd")]));
    rows.forEach(([k, v], i) => { dl.children[i * 2].textContent = k; dl.children[i * 2 + 1].textContent = v; dl.children[i * 2 + 1].title = v; });
  }
}
setInterval(tickUi, 120);

// ---------------------------------------------------------- automation API
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
function settledNow() {
  const s = adapter.stats();
  const onScreen = state.scene === "meadow" ? s.view === "meadow" : s.front === state.scene;
  return !adapter.busy() && s.camSettled && onScreen;
}
// Resolves once the requested scene is on screen, no bake/fade is in flight and
// the camera damping has converged for `frames` consecutive host frames (sky
// preset transitions re-dirty the bake, so a single settled frame is not enough).
async function waitSettled({ frames = 14, minMs = 700, timeoutMs = 30000 } = {}) {
  const t0 = performance.now();
  let run = 0, last = handle.getStats().frames;
  while (performance.now() - t0 < timeoutMs) {
    await sleep(40);
    if (!adapter) continue;
    const f = handle.getStats().frames;
    if (f !== last) { run = settledNow() ? run + (f - last) : 0; last = f; }
    if (run >= frames && performance.now() - t0 >= minMs) return true;
  }
  return false;
}
async function waitMidBake(minTiles, timeoutMs = 20000) {
  const t0 = performance.now();
  while (performance.now() - t0 < timeoutMs) {
    const s = adapter?.stats();
    if (s?.baking && s.tilesDone >= minTiles) return true;
    await new Promise((r) => requestAnimationFrame(r));
  }
  return false;
}
window.__galleryMockup = {
  async pose(p = {}) {
    if (p.framing) setFraming(p.framing);
    if (p.showHud !== undefined) setHud(p.showHud);
    if (p.cadence !== undefined) setCadence(p.cadence);
    if (p.preset && p.preset !== state.preset) await applyPreset(p.preset);
    if (p.scene && p.scene !== state.scene) await selectScene(p.scene);
    if (p.parallaxX !== undefined || p.parallaxY !== undefined) handle.setPointer(p.parallaxX ?? 0, p.parallaxY ?? 0);
    let ok;
    if (p.showBakeGrid) {
      // Settle first, then restart a visualized bake and stop mid-way.
      ok = await waitSettled();
      setVis(true);
      ok = (await waitMidBake(p.midTiles ?? 8)) && ok;
    } else {
      if (p.showBakeGrid === false) setVis(false);
      ok = await waitSettled();
    }
    tickUi();
    return { settled: ok, ...this.stats() };
  },
  stats() {
    return { ...(adapter?.stats() ?? {}), host: handle.getStats(), ui: { ...state }, fps: Number(fpsWin.rate.toFixed(1)), errors: errors.slice() };
  },
};

// ------------------------------------------------------------------ boot
(async () => {
  const [sr, pr] = await Promise.all([api.listScenes(), api.listPresets()]);
  if (!sr.ok || !pr.ok) { showError(sr.error ?? pr.error); return; }
  scenes = sr.data; presets = pr.data;
  buildDock();
  buildControls();
  setFraming(state.framing);
  setHud(state.hud);
  setVis(state.vis);
  setParallax(state.parallax);
  setCadence(state.cadence);
  gal.dataset.scenery = state.scene;
  placeBar();
  await applyPreset(state.preset);
  syncControls();
})();
