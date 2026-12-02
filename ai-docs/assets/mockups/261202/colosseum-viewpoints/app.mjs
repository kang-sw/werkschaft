// Orchestrator for the multi-viewpoint scroll-ascent explorer: runtime
// bootstrap, one Colosseum world with one lift per candidate, time-of-day
// blending, shadow cascades, the live docked camera formula driven by a
// scroll curve, petal exclusion around the cabin, preferences. Geometry and
// shaders live in the scene modules; hud.mjs owns the DOM; mock-api.js owns
// persistence; viewpoints.mjs owns the candidate table.
import { createSharedUniforms } from './glsl.mjs';
import { createEngine } from './engine.mjs';
import { createColosseum } from './colosseum.mjs';
import { createParticles, FX_LAYER } from './particles.mjs';
import { VIEWPOINTS, DOCK, sample, liftDef } from './viewpoints.mjs';
import * as api from './mock-api.js';
import { createHud } from './hud.mjs';

const hud = createHud(document);
hud.boot('Loading three.js runtime…');

const runtime = await import('./companion-vrm-runtime.mjs').catch(() => import('../../../../../agents-plugin-tool/internal/wsdashboard/assets/companion-vrm-runtime.mjs'));
const { THREE } = runtime;

const V3 = THREE.Vector3;
const D2R = Math.PI / 180;
const clamp = (x, a, b) => Math.min(b, Math.max(a, x));
const smooth = (a, b, x) => { const t = clamp((x - a) / (b - a), 0, 1); return t * t * (3 - 2 * t); };
const easeInOut = (t) => (t < 0.5 ? 4 * t * t * t : 1 - Math.pow(-2 * t + 2, 3) / 2);
const s2l = (c) => (c <= 0.04045 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4));
const lin = (a, out, k = 1) => out.set(s2l(a[0]) * k, s2l(a[1]) * k, s2l(a[2]) * k);
const nextFrame = () => new Promise((r) => requestAnimationFrame(() => r()));
const fmt = (v, d = 1) => (Number.isFinite(v) ? v.toFixed(d) : '–');

// Capture / scouting overrides:
//   ?vp=C&scroll=40&tod=day&viewport=wide&overlay=off&guides=1&hud=0&pr=2
//   ?vp=A&x=16&z=-8&y0=14&y1=40&psi0=198&psi1=222&tilt0=8&tilt1=0&fov0=28&fov1=30&psiref=220
const Q = new URLSearchParams(location.search);
const qs = (k) => Q.get(k);
const qn = (k) => (Q.has(k) && Number.isFinite(Number(Q.get(k))) ? Number(Q.get(k)) : null);
if (qs('hud') === '0') document.body.dataset.hud = '0';

// --------------------------------------------------------- engine + canvas --
const canvas = document.createElement('canvas');
canvas.id = 'view';
let engine;
try {
  engine = createEngine(THREE, canvas);
  if (!engine.renderer.capabilities.isWebGL2) throw new Error('WebGL2 context not available');
} catch (e) {
  hud.fatal(`WebGL2 is required for this mockup (${e.message}).`);
  throw e;
}
const shared = createSharedUniforms(THREE);
const STYLIZE = 0.25;

// ----------------------------------------------------------- catalog/prefs --
hud.boot('Fetching preferences…');
const [catR, prefR] = await Promise.all([api.getCatalog(), api.getPrefs()]);
if (!catR.ok) { hud.fatal(`Catalog unavailable: ${catR.error.message}`); throw new Error(catR.error.message); }
const catalog = catR.data;
let rev = 0;
const S = { vp: 'A', tod: 'golden', viewport: 'docked', overlay: 'solid', direction: 'ascend', guides: false, autoSweep: false };
if (prefR.ok) { rev = prefR.data.rev; Object.assign(S, prefR.data.prefs); } else hud.toast(`Preferences unavailable (${prefR.error.message}); using defaults`, 'error');
const ids = (list) => list.map((x) => x.id);
const pick = (v, list) => (v && ids(list).includes(v) ? v : null);
{
  const v = (qs('vp') || '').toUpperCase();
  if (VIEWPOINTS.some((x) => x.id === v)) S.vp = v;
}
S.tod = pick(qs('tod'), catalog.tods) || S.tod;
S.viewport = pick(qs('viewport') || qs('mode'), catalog.viewports) || S.viewport;
S.overlay = pick(qs('overlay'), catalog.overlays) || S.overlay;
S.direction = pick(qs('dir'), catalog.directions) || S.direction;
if (qs('guides')) S.guides = qs('guides') === '1';
if (qs('sweep') === '1') S.autoSweep = true;

// Scouting: replace the URL-selected candidate's curves with a 2-key ramp.
{
  const vp = VIEWPOINTS.find((v) => v.id === S.vp);
  const ramp = (a, b, keys) => {
    const A = qn(a), B = qn(b);
    if (A === null && B === null) return keys;
    return [[0, A ?? keys[0][1]], [1, B ?? keys[keys.length - 1][1]]];
  };
  const k = vp.keys;
  const next = { y: ramp('y0', 'y1', k.y), psi: ramp('psi0', 'psi1', k.psi), tilt: ramp('tilt0', 'tilt1', k.tilt), fov: ramp('fov0', 'fov1', k.fov) };
  const changed = next.y !== k.y || next.psi !== k.psi || next.tilt !== k.tilt || next.fov !== k.fov || qn('x') !== null || qn('z') !== null || qn('psiref') !== null;
  if (changed) {
    vp.keys = next;
    if (qn('x') !== null) vp.shaft = { ...vp.shaft, x: qn('x') };
    if (qn('z') !== null) vp.shaft = { ...vp.shaft, z: qn('z') };
    vp.psiRef = qn('psiref') ?? (next.psi !== k.psi ? Math.max(...next.psi.map((p) => p[1])) - 2 : vp.psiRef);
    vp.scouted = true;
  }
}

let saveTimer = 0; let saving = false; let pending = {};
function persist(patch) {
  Object.assign(pending, patch);
  clearTimeout(saveTimer);
  saveTimer = setTimeout(flush, 320);
  hud.setSave('saving', rev);
}
async function flush() {
  if (saving) { saveTimer = setTimeout(flush, 200); return; }
  const patch = pending; pending = {};
  if (!Object.keys(patch).length) return;
  saving = true;
  let r = await api.putPrefs(patch, { rev });
  if (!r.ok && r.error.code === 'conflict') {
    rev = r.error.rev;
    r = await api.putPrefs(patch, { rev });
    if (r.ok) hud.toast('Preferences changed elsewhere — merged with your edit', 'info');
  }
  saving = false;
  if (r.ok) { rev = r.data.rev; hud.setSave('saved', rev); } else { hud.setSave('error', rev); hud.toast(`Could not save preferences: ${r.error.message}`, 'error'); }
}
hud.setSave('idle', rev);

// ----------------------------------------------------------------- world --
hud.boot('Building the Colosseum, the Arch and five lifts…');
await nextFrame();
const ordered = [VIEWPOINTS.find((v) => v.id === S.vp), ...VIEWPOINTS.filter((v) => v.id !== S.vp)];
const world = createColosseum(THREE, engine, shared, { lifts: ordered.map(liftDef) });
const fx = createParticles(THREE, shared);
world.scene.add(fx.group);
fx.setStyle({ petal: '#ffcfdc', tip: '#fff6f8', petals: 0.55, motes: 1 });
const camera = new THREE.PerspectiveCamera(30, DOCK.aspect, 0.05, world.far);
camera.layers.enable(FX_LAYER);
const vpById = Object.fromEntries(VIEWPOINTS.map((v) => [v.id, v]));
let VP = vpById[S.vp];

// ----------------------------------------------------------- time of day --
const sunDir = new V3(0, 1, 0);
let todCur = null; let todFrom = null; let todTo = null; let todT = 1; let todDirty = true;
const clonePreset = (p) => JSON.parse(JSON.stringify(p));
function lerpPreset(a, b, t, out) {
  for (const k of Object.keys(b)) {
    const bv = b[k]; const av = a[k] ?? bv;
    if (Array.isArray(bv)) out[k] = bv.map((v, i) => av[i] + (v - av[i]) * t);
    else if (typeof bv === 'number') {
      if (k === 'sunAz') { const d = ((bv - av + 540) % 360) - 180; out[k] = av + d * t; } else out[k] = av + (bv - av) * t;
    } else out[k] = t < 0.5 ? av : bv;
  }
  return out;
}
function setTodTarget(preset, instant) {
  if (instant || !todCur) { todCur = clonePreset(preset); todFrom = todCur; todTo = preset; todT = 1; }
  else { todFrom = clonePreset(todCur); todTo = preset; todT = 0; }
  todDirty = true;
}
const _c = new V3();
function applyTod(p) {
  const el = p.sunEl * D2R; const az = p.sunAz * D2R;
  sunDir.set(Math.cos(el) * Math.sin(az), Math.sin(el), -Math.cos(el) * Math.cos(az)).normalize();
  shared.uSunDir.value.copy(sunDir);
  lin(p.sunColor, shared.uSunColor.value, p.sunI);
  lin(p.zenith, shared.uSkyZenith.value);
  lin(p.horizon, shared.uSkyHorizon.value);
  lin(p.glow, shared.uSkyGlow.value, p.glowI);
  lin(p.ambSky, shared.uAmbientSky.value, p.ambSkyI);
  lin(p.ambGround, shared.uAmbientGround.value, p.ambGroundI);
  shared.uShadowTint.value.fromArray(p.shadowTint);
  lin(p.haze, shared.uHazeColor.value);
  shared.uHazeDensity.value = p.hazeDensity;
  shared.uHazeFalloff.value = p.hazeFalloff;
  shared.uHazeBase.value = p.hazeBase ?? world.hazeBase ?? 0;
  lin(p.cloudLit, shared.uCloudLit.value);
  lin(p.cloudShadow, shared.uCloudShadow.value);
  shared.uNight.value = p.night;
  shared.uLamp.value = p.lamp;
  if (world.sky?.uniforms) { world.sky.uniforms.uCirrus.value = p.cirrus; world.sky.uniforms.uStars.value = p.stars; }
  const P = engine.post;
  P.exposure = p.exposure; P.bloom = p.bloom; P.threshold = p.threshold; P.rays = p.rays;
  P.rayColor = lin(p.rayColor, _c).toArray(); P.streak = p.streak; P.ghost = p.ghost;
  P.sat = p.sat; P.contrast = p.contrast; P.gradeShadow = p.gradeShadow.slice(); P.gradeHigh = p.gradeHigh.slice();
  P.gradeGain = (p.gain || [1, 1, 1]).slice(); P.vignette = p.vignette;
}

// --------------------------------------------------------------- shadows --
let shadowDirty = true; let shadowFrame = 0;
const lastShadowSun = new V3(0, -1, 0);
function updateShadows(force) {
  const on = sunDir.y > Math.sin(1 * D2R);
  shared.uShadowOn.value = on ? 1 : 0;
  if (!on || !world.cascades?.length) return;
  shadowFrame++;
  const moved = lastShadowSun.angleTo(sunDir) > 0.002;
  if (!force && !shadowDirty && !moved) return;
  if (!force && !shadowDirty && todT < 1 && shadowFrame % 2) return; // halve cost while the sun sweeps
  const blank = engine.blankShadow.rt.depthTexture;
  shared.uShadowMap0.value = blank; shared.uShadowMap1.value = blank;
  const cs = world.cascades;
  for (const k of cs) { k.c.setup(k.center, k.radius, sunDir, k.range); engine.renderShadow(world.scene, k.c); }
  const c0 = cs[0]; const c1 = cs[1] || cs[0];
  shared.uShadowMap0.value = c0.c.rt.depthTexture; shared.uShadowMatrix0.value.copy(c0.c.matrix);
  shared.uShadowMap1.value = c1.c.rt.depthTexture; shared.uShadowMatrix1.value.copy(c1.c.matrix);
  shared.uShadowParams.value.set(c0.bias / c0.range, c1.bias / c1.range, 1 / c0.c.size, 1 / c1.c.size);
  shared.uShadowParams2.value.set(c0.c.worldTexel, c1.c.worldTexel, cs.length > 1 ? 2 : 1, 0);
  lastShadowSun.copy(sunDir);
  shadowDirty = false;
}

// ---------------------------------------------------------- scroll spring --
// target: where #rlist / the scrubber / the wheel put the list (0 top .. 1
// bottom). cur: critically damped follower that drives the lift, so a flick
// of the list glides the cabin instead of teleporting it.
const OMEGA = 7;
const scroll = { target: 0, cur: 0, vel: 0, dragging: false, sweepT: 0 };
{
  const s0 = qn('scroll');
  if (s0 !== null) { scroll.target = scroll.cur = clamp(s0 / 100, 0, 1); }
}
function stepScroll(dt) {
  if (S.autoSweep) {
    scroll.sweepT += dt;
    scroll.target = 0.5 - 0.5 * Math.cos((2 * Math.PI * scroll.sweepT) / 18);
  }
  // exact-ish integration with substeps (stable for any dt <= 50 ms)
  const n = 4; const h = dt / n;
  for (let i = 0; i < n; i++) {
    const a = -OMEGA * OMEGA * (scroll.cur - scroll.target) - 2 * OMEGA * scroll.vel;
    scroll.vel += a * h; scroll.cur += scroll.vel * h;
  }
  if (Math.abs(scroll.cur - scroll.target) < 1e-4 && Math.abs(scroll.vel) < 1e-4) { scroll.cur = scroll.target; scroll.vel = 0; }
  scroll.cur = clamp(scroll.cur, -0.02, 1.02);
}
function setTarget(v, { instant = false, user = true } = {}) {
  if (user && S.autoSweep) { S.autoSweep = false; syncHud(); }
  scroll.target = clamp(v, 0, 1);
  if (instant) { scroll.cur = scroll.target; scroll.vel = 0; }
}
function sweepOn(on) {
  S.autoSweep = on;
  if (on) scroll.sweepT = (18 * Math.acos(clamp(1 - 2 * scroll.cur, -1, 1))) / (2 * Math.PI);
  syncHud();
}

// ------------------------------------------------------------ camera rig --
const rig = { px: 0, py: 0, tx: 0, ty: 0 };
const _p = new V3(); const _t = new V3();
const live = { s: 0, y: 0, psi: 0, tilt: 0, fov: 30, yaw: 0, pitch: 0, lastY: null, dir: 0 };
function updateCamera(dt, t) {
  rig.px += (rig.tx - rig.px) * Math.min(1, dt * 2.5);
  rig.py += (rig.ty - rig.py) * Math.min(1, dt * 2.5);
  // subtle hand-held breathing + pointer parallax (kept tiny so the measured
  // composition is what ships)
  const hy = (Math.sin(t * 0.37) * 0.6 + Math.sin(t * 0.83) * 0.4) * 0.0022;
  const hp = (Math.sin(t * 0.29 + 1.3) * 0.6 + Math.sin(t * 0.71) * 0.4) * 0.0015;
  const yaw = live.yaw + rig.px * 0.02 + hy;
  const pitch = live.pitch + rig.py * 0.01 + hp;
  const d = DOCK.dist; const h = DOCK.height;
  const anchor = world.anchor;
  anchor.updateWorldMatrix(true, false);
  _p.set(Math.sin(yaw) * Math.cos(pitch) * d, h + Math.sin(pitch) * d, Math.cos(yaw) * Math.cos(pitch) * d);
  _t.set(0, h, 0);
  anchor.localToWorld(_p); anchor.localToWorld(_t);
  camera.position.copy(_p); camera.lookAt(_t);
  camera.fov = live.fov;
  camera.updateProjectionMatrix();
  camera.updateMatrixWorld();
}
function pointerTo(e, host) {
  const r = host.getBoundingClientRect();
  rig.tx = clamp(((e.clientX - r.left) / r.width) * 2 - 1, -1, 1);
  rig.ty = clamp(-(((e.clientY - r.top) / r.height) * 2 - 1), -1, 1);
}

// -------------------------------------------------------------- layout --
const els = {
  stage: document.getElementById('stage'), slot: document.getElementById('slot'),
  wideHost: document.getElementById('wideHost'), crop: document.getElementById('crop'),
  occ: document.getElementById('occ'), rlist: document.getElementById('rlist'),
};
const dpr = Math.min(window.devicePixelRatio || 1, 2);
const fixedPR = qn('pr') !== null ? clamp(qn('pr'), 0.5, 3) : 0;
let pr = 1;
function prCap() {
  if (fixedPR) return fixedPR;
  if (S.viewport === 'docked') return Math.min(3, dpr * 2);
  if (S.viewport === 'docked2') return Math.min(2, dpr * 1.25);
  return Math.min(dpr, 1.5);
}
function host() { return S.viewport === 'wide' ? els.wideHost : els.slot; }
function resize() {
  const hst = host();
  const w = Math.max(2, hst.clientWidth); const h = Math.max(2, hst.clientHeight);
  engine.setSize(w, h, pr);
  camera.aspect = w / h;
}
function applyViewport() {
  document.body.dataset.viewport = S.viewport;
  const hst = host();
  if (canvas.parentElement !== hst) hst.insertBefore(canvas, hst.firstChild);
  const occHost = S.viewport === 'wide' ? els.crop : els.slot;
  if (els.occ.parentElement !== occHost) occHost.appendChild(els.occ);
  pr = prCap();
  resize();
}
const ro = new ResizeObserver(() => resize());
ro.observe(els.slot); ro.observe(els.wideHost);

for (const h of [els.slot, els.wideHost]) {
  h.addEventListener('pointermove', (e) => pointerTo(e, h));
  h.addEventListener('pointerleave', () => { rig.tx = 0; rig.ty = 0; });
}
// Wheel anywhere on the stage (outside the real list) scrolls the mock list.
els.stage.addEventListener('wheel', (e) => {
  if (els.rlist.contains(e.target)) return; // native list scroll feeds onRlist
  e.preventDefault();
  const k = e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? 400 : 1;
  setTarget(scroll.target + e.deltaY * k * 0.0006);
}, { passive: false });

// --------------------------------------------------------- viewpoint switch --
const fade = { v: 0, target: 1, speed: 1.6, resolve: null };
function fadeTo(v, seconds) {
  fade.target = v; fade.speed = 1 / Math.max(0.05, seconds);
  return new Promise((r) => { fade.resolve = r; });
}
let switching = false; let queued = null;
async function switchVp(id) {
  if (!vpById[id]) return;
  if (switching) { queued = id; return; }
  if (id === S.vp && world.elevator.def.id === id) return;
  switching = true;
  S.vp = id; syncHud(); persist({ vp: id });
  await fadeTo(0, 0.22);
  VP = vpById[id];
  if (world.setLift(id)) shadowDirty = true;
  live.lastY = null;
  await nextFrame();
  fadeTo(1, 0.45);
  switching = false;
  if (queued) { const q = queued; queued = null; if (q !== S.vp) switchVp(q); }
}

// ------------------------------------------------------------------ HUD --
function syncHud() {
  const c = catalog.viewports.find((v) => v.id === S.viewport);
  hud.render(S, VP, c?.w ? { w: c.w, h: c.h } : { w: 240, h: 256 });
}
const TODS = ids(catalog.tods);
const VIEWS = ids(catalog.viewports);
const OVERLAYS = ids(catalog.overlays);
const handlers = {
  onVp: (id) => switchVp(id),
  onTod: (id) => { if (S.tod === id) return; S.tod = id; setTodTarget(world.tod[id], false); persist({ tod: id }); syncHud(); },
  onViewport: (id) => { if (S.viewport === id) return; S.viewport = id; syncHud(); applyViewport(); persist({ viewport: id }); },
  onOverlay: (id) => { S.overlay = id; persist({ overlay: id }); syncHud(); },
  onDir: (id) => { if (S.direction === id) return; S.direction = id; persist({ direction: id }); syncHud(); },
  onSweep: (on) => sweepOn(on),
  onGuides: (on) => { S.guides = on; persist({ guides: on }); syncHud(); },
  onScrub: (v, dragging) => { scroll.dragging = dragging; setTarget(v); },
  onRlist: (v) => setTarget(v),
};
hud.build(catalog, VIEWPOINTS, handlers);

window.addEventListener('keydown', (e) => {
  if (e.ctrlKey || e.metaKey || e.altKey) return;
  const tag = e.target?.tagName;
  if (tag === 'INPUT' && e.target.type !== 'checkbox') return;
  const inList = els.rlist.contains(e.target);
  const k = e.key.toLowerCase();
  const n = Number(k);
  if (n >= 1 && n <= VIEWPOINTS.length) handlers.onVp(VIEWPOINTS[n - 1].id);
  else if (k === 't') handlers.onTod(TODS[(TODS.indexOf(S.tod) + 1) % TODS.length]);
  else if (k === 'v') handlers.onViewport(VIEWS[(VIEWS.indexOf(S.viewport) + 1) % VIEWS.length]);
  else if (k === 'o') handlers.onOverlay(OVERLAYS[(OVERLAYS.indexOf(S.overlay) + 1) % OVERLAYS.length]);
  else if (k === 'd') handlers.onDir(S.direction === 'ascend' ? 'descend' : 'ascend');
  else if (k === 'a') sweepOn(!S.autoSweep);
  else if (k === 'g') handlers.onGuides(!S.guides);
  else if (inList) return; // the list scrolls itself; its scroll event drives the lift
  else if (e.key === 'Home') { e.preventDefault(); setTarget(0); }
  else if (e.key === 'End') { e.preventDefault(); setTarget(1); }
  else if (e.key === 'ArrowDown' || e.key === 'PageDown') { e.preventDefault(); setTarget(scroll.target + (e.key === 'PageDown' ? 0.2 : 0.05)); }
  else if (e.key === 'ArrowUp' || e.key === 'PageUp') { e.preventDefault(); setTarget(scroll.target - (e.key === 'PageUp' ? 0.2 : 0.05)); }
});

// --------------------------------------------------------------- frame --
const exclude = new THREE.Vector4(); const sunP = new V3(); const fwd = new V3();
function updateSunScreen() {
  const P = engine.post;
  camera.getWorldDirection(fwd);
  const facing = fwd.dot(sunDir);
  sunP.copy(camera.position).addScaledVector(sunDir, 1000).project(camera);
  P.sunUV = [sunP.x * 0.5 + 0.5, sunP.y * 0.5 + 0.5];
  const edge = 1 - smooth(1.0, 1.6, Math.max(Math.abs(sunP.x), Math.abs(sunP.y)));
  P.sunVis = facing > 0 ? edge * smooth(-0.02, 0.05, sunDir.y) * smooth(0.0, 0.25, facing) : 0;
}
function sampleLive(dt) {
  const s = clamp(S.direction === 'ascend' ? scroll.cur : 1 - scroll.cur, 0, 1);
  const sm = sample(VP, s);
  live.s = s; live.y = sm.y; live.psi = sm.psi; live.tilt = sm.tilt; live.fov = sm.fov;
  live.yaw = (VP.psiRef - sm.psi) * D2R;
  live.pitch = -sm.tilt * D2R;
  const vy = live.lastY === null || dt <= 0 ? 0 : (sm.y - live.lastY) / dt;
  live.dir = Math.abs(vy) > 0.03 ? Math.sign(vy) : 0;
  live.lastY = sm.y;
}
function telemetry() {
  const vf = live.fov; const hf = (2 * Math.atan(Math.tan((vf * D2R) / 2) * DOCK.aspect)) / D2R;
  return {
    vp: VP.id, scrollTarget: scroll.target, scrollCur: scroll.cur, s: live.s, cabinY: live.y, eyeY: camera.position.y,
    psi: live.psi, tilt: live.tilt, pitch: -live.tilt, vfov: vf, hfovDock: hf, fps: 1000 / ema, W: engine.size.W, H: engine.size.H, pr,
  };
}

let last = performance.now(); let t = 0; let frames = 0; let statT = 0; let ema = 16; let prT = 0;
function frame(now) {
  requestAnimationFrame(frame);
  const rawDt = (now - last) / 1000; last = now;
  const dt = Math.min(0.05, Math.max(0, rawDt));
  t += dt;
  shared.uTime.value = t;
  shared.uStylize.value = STYLIZE;
  engine.post.stylize = STYLIZE;

  if (fade.v !== fade.target) {
    const d = fade.target - fade.v; const s = fade.speed * dt;
    fade.v = Math.abs(d) <= s ? fade.target : fade.v + Math.sign(d) * s;
    if (fade.v === fade.target && fade.resolve) { const r = fade.resolve; fade.resolve = null; r(); }
  }
  engine.post.fade = easeInOut(fade.v);

  if (todT < 1) { todT = Math.min(1, todT + dt / 1.2); lerpPreset(todFrom, todTo, easeInOut(todT), todCur); todDirty = true; if (todT >= 1) shadowDirty = true; }
  if (todDirty) { applyTod(todCur); todDirty = false; }

  stepScroll(dt);
  sampleLive(dt);
  world.update(dt, t, { elevY: live.y, dir: live.dir });
  updateCamera(dt, t);
  world.sky?.update(camera);
  updateShadows(false);
  const cab = world.elevator.cabin; cab.updateWorldMatrix(true, false);
  cab.localToWorld(_p.set(0, 1.2, 0.1)); exclude.set(_p.x, _p.y, _p.z, 1.45);
  fx.update(camera, engine.size.H, exclude);
  updateSunScreen();
  world.beforeRender({ camera, engine, t });
  engine.render(world.scene, camera, t);

  hud.setScrub(scroll.target, clamp(scroll.cur, 0, 1));
  frames++; ema += (rawDt * 1000 - ema) * 0.05; statT += rawDt; prT += rawDt;
  if (statT > 0.25) {
    statT = 0;
    const T = telemetry();
    hud.setTelemetry([
      ['view', `${VP.id} · ${VP.short}${VP.scouted ? ' *' : ''}`, true],
      ['scroll', `${Math.round(T.scrollTarget * 100)}% → ${fmt(T.scrollCur * 100, 0)}%`],
      ['ascent s', fmt(T.s, 3)],
      ['cabin Y', `${fmt(T.cabinY, 2)} m`, true],
      ['eye Y', `${fmt(T.eyeY, 2)} m`],
      ['heading ψ', `${fmt(T.psi, 1)}°`],
      ['tilt ↑', `${fmt(T.tilt, 1)}°`, true],
      ['live pitch', `${fmt(-T.tilt * D2R, 3)} rad`],
      ['vfov / hfov', `${fmt(T.vfov, 1)}° / ${fmt(T.hfovDock, 1)}°`],
      ['fps', fmt(T.fps, 0)],
      ['render', `${T.W}×${T.H} @${fmt(pr, 2)}`],
    ]);
  }
  // dynamic resolution (wide only; the docked slot is tiny and supersampled)
  if (!fixedPR && S.viewport === 'wide' && prT > 1.6 && fade.v === 1) {
    prT = 0;
    const cap = prCap(); let np = pr;
    if (ema > 26 && pr > 0.6) np = Math.max(0.6, pr * 0.85);
    else if (ema < 12.5 && pr < cap) np = Math.min(cap, pr * 1.1);
    if (Math.abs(np - pr) > 0.02) { pr = np; resize(); }
  }
}

// ------------------------------------------------------------------ go --
syncHud();
applyViewport();
setTodTarget(world.tod[S.tod] || world.tod.golden, true);
applyTod(todCur); todDirty = false;
sampleLive(0);
world.update(0, 0, { elevY: live.y, dir: 0 });
updateCamera(0, 0);
updateShadows(true);
document.body.dataset.ready = '1';
hud.bootDone();
fadeTo(1, 0.8);
requestAnimationFrame((n) => { last = n; frame(n); });

// Small test surface for automation / the whiteboard console.
window.cv = {
  state: S, VIEWPOINTS, scroll, world, engine, camera,
  setVp: switchVp,
  setTod: (id, instant) => { S.tod = id; setTodTarget(world.tod[id], !!instant); syncHud(); },
  setScroll: (v, instant) => setTarget(v, { instant: !!instant, user: false }),
  setViewport: handlers.onViewport, setOverlay: handlers.onOverlay, setDirection: handlers.onDir,
  ready: () => fade.v === 1 && !switching && todT >= 1,
  telemetry,
};
