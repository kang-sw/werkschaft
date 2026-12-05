// UI controller: owns the control state, asks mock-api for the environment
// payload, and drives one stage view per visible frame.
import { listWeatherModes, listTimePresets, getStageEnvironment } from "./mock-api.js";
import { createStageView } from "./stage-host.js";

const $ = (sel, root = document) => root.querySelector(sel);
const params = new URLSearchParams(location.search);
const num = (key, fallback, lo, hi) => {
  const v = Number(params.get(key));
  return params.has(key) && Number.isFinite(v) ? Math.min(hi, Math.max(lo, v)) : fallback;
};

const state = {
  view: ["after", "compare", "before"].includes(params.get("view")) ? params.get("view") : "compare",
  hour: num("hour", 23, 0, 24),
  weather: params.get("weather") || "clear",
  elev: num("elev", 0, 0, 1),
  sil: params.get("sil") !== "0",
  feather: params.get("feather") === "1",
  anim: params.get("anim") !== "0",
  size: params.get("size") === "480" ? 480 : 320,
  theme: params.get("theme") === "light" ? "light" : "dark",
};

const frames = $("#frames");
const views = new Map();      // kind -> stage view
const errors = [];
let env = null, envDirty = true, time = num("t", 4, 0, 1e6), last = 0, lastEnvSec = -1;

function fmtHour(h) {
  const m = Math.round(h * 60) % (24 * 60);
  return `${String(Math.floor(m / 60)).padStart(2, "0")}:${String(m % 60).padStart(2, "0")}`;
}

function pressed(group, attr, value) {
  for (const b of group.querySelectorAll("button")) b.setAttribute("aria-pressed", String(b.dataset[attr] === String(value)));
}

function syncUI() {
  document.documentElement.dataset.theme = state.theme;
  pressed($("#view"), "view", state.view);
  pressed($("#size"), "size", state.size);
  pressed($("#weather"), "weather", state.weather);
  pressed($("#timePresets"), "hour", state.hour);
  $("#hour").value = state.hour;
  $("#hourOut").textContent = fmtHour(state.hour);
  $("#elev").value = state.elev;
  $("#elevOut").textContent = state.elev.toFixed(2);
  $("#sil").checked = state.sil;
  $("#feather").checked = state.feather;
  $("#anim").checked = state.anim;
  frames.dataset.sil = state.sil ? "1" : "0";
  frames.dataset.feather = state.feather ? "1" : "0";
  document.documentElement.style.setProperty("--pane", `${state.size}px`);
  for (const fig of frames.querySelectorAll(".frame")) {
    fig.hidden = !(state.view === "compare" || state.view === fig.dataset.kind);
  }
  const label = $(`#weather button[data-weather="${state.weather}"]`);
  $("#weatherOut").textContent = label ? label.textContent : state.weather;
}

async function refreshEnv() {
  const res = await getStageEnvironment({ hour: state.hour, weather: state.weather });
  if (!res.ok) { console.warn("[mock-api]", res.error); return; }
  env = res.data;
  envDirty = true;
}

function set(patch) {
  Object.assign(state, patch);
  syncUI();
  if ("hour" in patch || "weather" in patch) refreshEnv();
}

function showError(kind, error) {
  const msg = `${kind}: ${error?.message ?? error}`;
  errors.push(msg);
  console.error("[midwater-mockup]", msg);
  const box = $(`.frame[data-kind="${kind}"] .err`);
  box.textContent = msg;
  box.hidden = false;
}

function mountViews() {
  const tpl = $("#silhouette");
  for (const fig of frames.querySelectorAll(".frame")) {
    const kind = fig.dataset.kind;
    const pane = $(".pane", fig);
    pane.insertBefore(tpl.content.cloneNode(true), $(".err", pane));
    try {
      views.set(kind, createStageView({ canvas: $("canvas", pane), pane, kind, onError: showError }));
    } catch (error) {
      showError(kind, error);
    }
  }
}

const perf = { frames: 0, since: performance.now(), fps: 0 };
function updatePerf(now) {
  perf.frames++;
  if (now - perf.since < 500) return;
  perf.fps = perf.frames * 1000 / (now - perf.since);
  perf.frames = 0;
  perf.since = now;
  const parts = [`<span><b>${perf.fps.toFixed(0)}</b> fps</span>`];
  for (const [kind, v] of views) {
    const fig = $(`.frame[data-kind="${kind}"]`);
    if (fig.hidden) continue;
    const [w, h] = v.size;
    parts.push(`<span>${kind} <b>${v.lastMs.toFixed(1)}</b> ms</span>`);
    $(".tag", fig).textContent = `${w}×${h} · DPR ${v.dpr.toFixed(2)}`;
  }
  const any = [...views].find(([kind]) => !$(`.frame[data-kind="${kind}"]`).hidden)?.[1];
  if (any) parts.push(`<span>DPR <b>${any.dpr.toFixed(2)}</b></span>`);
  $("#perf").innerHTML = parts.join("");
}

let sampleWaiters = [];
function tick(now) {
  requestAnimationFrame(tick);
  const dt = last ? Math.min(0.2, Math.max(0, (now - last) / 1000)) : 0;
  last = now;
  if (state.anim) time += dt;
  if (!env) return;
  // companion-stage-window re-evaluates the runtime blend on 1 s buckets.
  const sec = Math.floor(now / 1000);
  const refresh = envDirty || sec !== lastEnvSec;
  envDirty = false;
  lastEnvSec = sec;
  const samples = {};
  const want = sampleWaiters.length > 0;
  for (const [kind, v] of views) {
    if ($(`.frame[data-kind="${kind}"]`).hidden) continue;
    v.render(env, time, state.elev, refresh);
    if (want && !v.failed) samples[kind] = v.sample();
  }
  if (want) { const w = sampleWaiters; sampleWaiters = []; for (const r of w) r(samples); }
  updatePerf(now);
}

async function init() {
  const [modes, presets] = await Promise.all([listWeatherModes(), listTimePresets()]);
  $("#weather").innerHTML = modes.ok ? modes.data.map((m) => `<button type="button" class="chip" data-weather="${m.id}">${m.label}</button>`).join("") : "";
  $("#timePresets").innerHTML = presets.ok ? presets.data.map((p) => `<button type="button" class="chip" data-hour="${p.hour}">${p.label}</button>`).join("") : "";

  $("#view").addEventListener("click", (e) => { const b = e.target.closest("button"); if (b) set({ view: b.dataset.view }); });
  $("#size").addEventListener("click", (e) => { const b = e.target.closest("button"); if (b) set({ size: Number(b.dataset.size) }); });
  $("#weather").addEventListener("click", (e) => { const b = e.target.closest("button"); if (b) set({ weather: b.dataset.weather }); });
  $("#timePresets").addEventListener("click", (e) => { const b = e.target.closest("button"); if (b) set({ hour: Number(b.dataset.hour) }); });
  $("#hour").addEventListener("input", (e) => set({ hour: Number(e.target.value) }));
  $("#elev").addEventListener("input", (e) => set({ elev: Number(e.target.value) }));
  $("#sil").addEventListener("change", (e) => set({ sil: e.target.checked }));
  $("#feather").addEventListener("change", (e) => set({ feather: e.target.checked }));
  $("#anim").addEventListener("change", (e) => set({ anim: e.target.checked }));
  $("#theme").addEventListener("click", () => set({ theme: state.theme === "dark" ? "light" : "dark" }));

  syncUI();
  mountViews();
  await refreshEnv();
  requestAnimationFrame(tick);
}

// Hooks for automated verification (headless capture).
window.__midwater = {
  state,
  errors,
  set,
  busy: () => [...views.values()].some((v) => v.busy()),
  frames: () => Object.fromEntries([...views].map(([k, v]) => [k, v.frames])),
  environment: () => views.get("after")?.environment() ?? null,
  sample: () => new Promise((resolve) => sampleWaiters.push(resolve)),
};

init().catch((error) => { errors.push(String(error)); console.error("[midwater-mockup] init failed", error); });
