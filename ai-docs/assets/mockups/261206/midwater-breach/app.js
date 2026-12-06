// UI controller: owns the control state (elevation spring, wheel input,
// choreography, presets, framing), asks mock-api for the environment payload,
// and drives the visible stage view at the production cadence.
import { listPresets, getStageEnvironment } from "./mock-api.js";
import { createStageView } from "./stage-host.js";
import { zoneOf } from "./midwater-breach-state.js";

const $ = (sel, root = document) => root.querySelector(sel);
const params = new URLSearchParams(location.search);
const clamp01 = (x) => Math.min(1, Math.max(0, x));
const num = (key, fallback) => {
  const v = Number(params.get(key));
  return params.has(key) && Number.isFinite(v) ? v : fallback;
};
const ZONE_LABEL = { underwater: "수중", meniscus: "반잠김 돌파", ocean: "3D 바다" };

const state = {
  view: params.get("view") === "before" ? "before" : "after",
  frame: params.get("frame") === "rail" ? "rail" : "wide",
  preset: params.get("preset") || "day",
  elev: clamp01(num("elev", 0)),
  target: clamp01(num("elev", 0)),
  vel: 0,
  spring: params.get("spring") !== "0",
  cadence: params.get("cadence") !== "0",
  anim: params.get("anim") !== "0",
  hud: params.get("hud") === "0" ? "collapsed" : "open",
  loop: false,
  hold: false,
};

const stage = $("#stage"), pane = $("#pane");
const views = new Map();
const errors = [];
let env = null, envDirty = true, lastEnvSec = -1;
let time = num("t", 6), last = 0, slot = -Infinity, lastActivity = -1e9;
let demo = null;

// cadence.ts dueSlot(), verbatim: keeps the cadence phase without catch-up bursts.
function dueSlot(s, now, interval) {
  if (!Number.isFinite(now) || !(interval > 0) || !Number.isFinite(interval)) return null;
  if (!Number.isFinite(s)) return now;
  if (now - s + 0.01 < interval) return null;
  return s + Math.max(1, Math.floor((now - s + 0.01) / interval)) * interval;
}

const current = () => views.get(state.view);
const breach = () => views.get("after")?.breach ?? null;
const markActivity = () => { lastActivity = performance.now(); };
// companion-stage-window: needsActiveCadence() ? 30 : isIdle() ? 6 : 30.
function cadenceMode(now) {
  const v = current();
  if (v?.busy()) return { fps: 30, reason: v.breach?.isActive() ? "breach decay" : "sky transition" };
  const idle = now - lastActivity > 2500 && !demo && Math.abs(state.vel) < 1e-3;
  return idle ? { fps: 6, reason: "user idle" } : { fps: 30, reason: "input" };
}

function pressed(group, attr, value) {
  for (const b of group.querySelectorAll("button")) if (b.dataset[attr]) b.setAttribute("aria-pressed", String(b.dataset[attr] === String(value)));
}

function syncUI() {
  stage.dataset.frame = state.frame;
  stage.dataset.view = state.view;
  pressed($("#frame"), "frame", state.frame);
  pressed($("#view"), "view", state.view);
  pressed($("#presets"), "preset", state.preset);
  $("#spring").checked = state.spring;
  $("#cadence").checked = state.cadence;
  $("#anim").checked = state.anim;
  const hud = $("#hud");
  hud.dataset.collapsed = String(state.hud === "collapsed");
  $("#collapse").setAttribute("aria-expanded", String(state.hud !== "collapsed"));
  $('#demo [data-demo="loop"]').setAttribute("aria-pressed", String(state.loop));
  for (const b of document.querySelectorAll("#demo [data-demo]")) {
    b.classList.toggle("running", !!demo && demo.kind === b.dataset.demo && !state.loop);
  }
}

async function refreshEnv() {
  const res = await getStageEnvironment({ preset: state.preset });
  if (!res.ok) { console.warn("[mock-api]", res.error); return; }
  env = res.data;
  envDirty = true;
}

function set(patch) {
  Object.assign(state, patch);
  if ("elev" in patch) { state.elev = state.target = clamp01(patch.elev); state.vel = 0; }
  syncUI();
  if ("preset" in patch) refreshEnv();
  markActivity();
}

function showError(kind, error) {
  const msg = `${kind}: ${error?.message ?? error}`;
  errors.push(msg);
  console.error("[midwater-breach]", msg);
  const box = $("#err");
  box.textContent = errors.join("\n");
  box.hidden = false;
}

// ---- choreography ----
const ease = (k) => 0.5 - 0.5 * Math.cos(Math.PI * k);
function leg(kind) {
  const up = kind === "emerge";
  const from = up ? 0 : 0.72, to = up ? 0.72 : 0;
  state.elev = state.target = from;
  state.vel = 0;
  breach()?.reset(from);
  demo = { kind, from, to, t: 0, dur: up ? 3.4 : 2.6, pause: state.loop ? 2.2 : 0 };
}
function startDemo(kind) {
  state.hold = false;
  if (kind === "loop") {
    state.loop = !state.loop;
    if (state.loop) leg(state.elev > 0.36 ? "plunge" : "emerge"); else demo = null;
  } else {
    state.loop = false;
    leg(kind);
  }
  syncUI();
  markActivity();
}
function advanceDemo(dt) {
  if (!demo) return;
  demo.t += dt;
  const k = Math.min(1, demo.t / demo.dur);
  state.target = demo.from + (demo.to - demo.from) * ease(k);
  if (!state.spring) state.elev = state.target;
  if (demo.t >= demo.dur + demo.pause) {
    if (state.loop) {
      const next = demo.kind === "emerge" ? "plunge" : "emerge";
      demo = { kind: next, from: demo.to, to: demo.from, t: 0, dur: next === "emerge" ? 3.4 : 2.6, pause: 2.2 };
    } else demo = null;
    syncUI();
  }
}
// Critically damped spring toward the target (scroll smoothing option).
function advanceSpring(dt) {
  if (!state.spring) { state.elev = state.target; state.vel = 0; return; }
  const w = 9;
  let x = state.elev, v = state.vel;
  const steps = Math.max(1, Math.ceil(dt / (1 / 120)));
  const h = dt / steps;
  for (let i = 0; i < steps; i++) { v += (w * w * (state.target - x) - 2 * w * v) * h; x += v * h; }
  if (Math.abs(state.target - x) < 1e-4 && Math.abs(v) < 1e-3) { x = state.target; v = 0; }
  state.elev = clamp01(x);
  state.vel = v;
}

// ---- telemetry ----
const perf = { frames: 0, since: performance.now(), fps: 0, lastTele: 0 };
function updateTelemetry(now, mode) {
  if (now - perf.since >= 500) { perf.fps = perf.frames * 1000 / (now - perf.since); perf.frames = 0; perf.since = now; }
  if (now - perf.lastTele < 80) return;
  perf.lastTele = now;
  const snap = breach()?.snapshot();
  const camY = snap?.camY ?? 0;
  const zone = zoneOf(camY);
  const z = $("#tZone");
  z.textContent = ZONE_LABEL[zone];
  z.dataset.z = zone;
  $("#tElev").textContent = state.elev.toFixed(2);
  $("#tCam").textContent = (camY >= 0 ? "+" : "") + camY.toFixed(2);
  $("#tEm").style.width = `${Math.round((snap?.breach[1] ?? 0) * 100)}%`;
  $("#tPl").style.width = `${Math.round((snap?.breach[2] ?? 0) * 100)}%`;
  const fps = $("#tFps");
  if (state.cadence) {
    fps.dataset.mode = mode.fps === 30 ? "active" : "idle";
    fps.textContent = mode.fps === 30 ? "Active 30 FPS" : "Idle 6 FPS";
  } else {
    fps.dataset.mode = "free";
    fps.textContent = `rAF · prod ${mode.fps}`;
  }
  fps.title = `production cadence: ${mode.fps} FPS (${mode.reason})`;
  const v = current();
  $("#tMs").textContent = v ? `${perf.fps.toFixed(0)}fps ${v.lastMs.toFixed(1)}ms` : "";
  $("#elevOut").textContent = state.elev.toFixed(2);
  if (document.activeElement !== $("#elev")) $("#elev").value = state.elev;
}

let drawWaiters = [];
function tick(now) {
  requestAnimationFrame(tick);
  const dt = last ? Math.min(0.2, Math.max(0, (now - last) / 1000)) : 0;
  last = now;
  if (state.anim) time += dt;
  advanceDemo(dt);
  advanceSpring(dt);
  const mode = cadenceMode(now);
  updateTelemetry(now, mode);
  if (!env) return;
  if (state.cadence && !drawWaiters.length) {
    const due = dueSlot(slot, now, 1000 / mode.fps);
    if (due === null) return;
    slot = due;
  }
  const sec = Math.floor(now / 1000);
  const refresh = envDirty || sec !== lastEnvSec;
  envDirty = false;
  lastEnvSec = sec;
  const v = current();
  if (v && v.render(env, time, state.elev, refresh, state.hold)) perf.frames++;
  if (drawWaiters.length) { const w = drawWaiters; drawWaiters = []; for (const r of w) r(); }
}
const nextDraw = () => new Promise((resolve) => drawWaiters.push(resolve));

async function init() {
  const presets = await listPresets();
  $("#presets").innerHTML = presets.ok ? presets.data.map((p) => `<button type="button" class="chip" data-preset="${p.id}">${p.label}</button>`).join("") : "";

  $("#frame").addEventListener("click", (e) => { const b = e.target.closest("button"); if (b) set({ frame: b.dataset.frame }); });
  $("#view").addEventListener("click", (e) => { const b = e.target.closest("button"); if (b) set({ view: b.dataset.view }); });
  $("#presets").addEventListener("click", (e) => { const b = e.target.closest("button"); if (b) set({ preset: b.dataset.preset }); });
  $("#demo").addEventListener("click", (e) => { const b = e.target.closest("button"); if (b) startDemo(b.dataset.demo); });
  $("#elev").addEventListener("input", (e) => { demo = null; state.loop = false; state.hold = false; set({ elev: Number(e.target.value) }); });
  $("#spring").addEventListener("change", (e) => set({ spring: e.target.checked }));
  $("#cadence").addEventListener("change", (e) => set({ cadence: e.target.checked }));
  $("#anim").addEventListener("change", (e) => set({ anim: e.target.checked }));
  $("#collapse").addEventListener("click", () => set({ hud: state.hud === "collapsed" ? "open" : "collapsed" }));
  // Direct wheel / trackpad over the stage: wheel up (deltaY < 0) = scroll up = ascend.
  pane.addEventListener("wheel", (e) => {
    e.preventDefault();
    const unit = e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? 400 : 1;
    demo = null; state.loop = false; state.hold = false;
    state.target = clamp01(state.target - e.deltaY * unit * 0.0011);
    if (!state.spring) { state.elev = state.target; state.vel = 0; }
    syncUI();
    markActivity();
  }, { passive: false });

  syncUI();
  for (const canvas of pane.querySelectorAll("canvas")) {
    const kind = canvas.dataset.kind;
    try { views.set(kind, createStageView({ canvas, pane, kind, onError: showError })); }
    catch (error) { showError(kind, error); }
  }
  const b = breach();
  if (b) b.reset(state.elev);
  await refreshEnv();
  requestAnimationFrame(tick);
}

// Hooks for automated verification (headless capture).
window.__breach = {
  state, errors, set, startDemo,
  // Deterministic pose: camera at `elev`, last breach aged emergeAge / plungeAge s.
  async pose({ elev = state.elev, emergeAge, plungeAge, preset, frame, view, t } = {}) {
    demo = null; state.loop = false;
    if (t !== undefined) time = t;
    const patch = { elev };
    if (preset) patch.preset = preset;
    if (frame) patch.frame = frame;
    if (view) patch.view = view;
    set(patch);
    if (preset) await refreshEnv();
    breach()?.pose({ elevation: state.elev, emergeAge, plungeAge });
    state.hold = true;
    for (let i = 0; i < 4; i++) await nextDraw();
    // Let the sky finish its full-quality bake (preview tiles are blocky).
    for (let i = 0; i < 600 && current()?.skyBusy(); i++) await nextDraw();
    return this.stats();
  },
  release() { state.hold = false; },
  nextDraw,
  stats() {
    const v = current(), snap = breach()?.snapshot();
    return { view: state.view, frame: state.frame, preset: state.preset, elev: state.elev, camY: snap?.camY, zone: snap?.zone,
      breach: snap ? [...snap.breach] : null, timers: snap ? [...snap.timers] : null, camera: snap ? [...snap.camera] : null,
      frames: v?.frames, size: v?.size, dpr: v?.dpr, lastMs: v?.lastMs, glErrors: v?.glErrors, failed: v?.failed,
      active: breach()?.isActive() ?? false, busy: v?.busy() ?? false, water: v?.water?.stats() ?? null,
      skyBusy: v?.skyBusy() ?? false, errors: [...errors] };
  },
};
// Same hooks under the mockup-wide name: pose({ emergeAge }) replays the lens
// water physics from the crossing (t = 0) to emergeAge in fixed 16 ms steps.
window.__midwaterMockup = window.__breach;

init().catch((error) => { errors.push(String(error)); console.error("[midwater-breach] init failed", error); });
