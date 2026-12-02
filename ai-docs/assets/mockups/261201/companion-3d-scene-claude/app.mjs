// Orchestrator: runtime bootstrap, world switching, time-of-day blending,
// shadow cascades, camera rig, elevator ride, companion + VRM, preferences.
// Scene modules own geometry/shaders; hud.mjs owns the DOM; mock-api.js owns
// persistence. This file only wires them together.
import { createSharedUniforms } from './glsl.mjs';
import { createEngine } from './engine.mjs';
import { createColosseum } from './colosseum.mjs';
import { createAvatar, AVATAR_LAYER } from './avatar.mjs';
import { createParticles, FX_LAYER } from './particles.mjs';
import * as api from './mock-api.js';
import { createHud } from './hud.mjs';

const hud = createHud(document);
hud.boot('Loading three.js + VRM runtime…');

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

// Debug / capture overrides: ?scene=moraine&tod=day&layout=docked&preset=exterior&pr=1&elev=0.5&hud=0
const Q = new URLSearchParams(location.search);

// ---------------------------------------------------------------- engine --
const canvas = document.getElementById('view');
let engine;
try {
  engine = createEngine(THREE, canvas);
  if (!engine.renderer.capabilities.isWebGL2) throw new Error('WebGL2 context not available');
} catch (e) {
  hud.fatal(`WebGL2 is required for this mockup (${e.message}).`);
  throw e;
}
const shared = createSharedUniforms(THREE);

// ------------------------------------------------------------ catalog/prefs --
hud.boot('Fetching preferences…');
const [catR, prefR] = await Promise.all([api.getCatalog(), api.getPrefs()]);
if (!catR.ok) { hud.fatal(`Catalog unavailable: ${catR.error.message}`); throw new Error(catR.error.message); }
const catalog = catR.data;
let rev = 0;
const S = {
  scene: 'colosseum', tod: 'golden', stylize: 0.25, layout: 'wide', companion: 'auto', autoRide: true,
  elevation: 0, cameraPreset: null, parallax: 0.6, hudOpen: true,
};
if (prefR.ok) { rev = prefR.data.rev; Object.assign(S, prefR.data.prefs); } else hud.toast(`Preferences unavailable (${prefR.error.message}); using defaults`, 'error');
const qs = (k) => Q.get(k);
if (qs('scene')) S.scene = qs('scene');
if (qs('tod')) S.tod = qs('tod');
if (qs('layout')) S.layout = qs('layout');
if (qs('companion')) S.companion = qs('companion');
if (qs('preset')) S.cameraPreset = qs('preset');
if (qs('stylize')) S.stylize = clamp(Number(qs('stylize')), 0, 1);
if (qs('elev')) { S.elevation = clamp(Number(qs('elev')), 0, 1); S.autoRide = false; }
if (qs('autoride') === '0') S.autoRide = false;
if (qs('hud') === '0') S.hudOpen = false;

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

// ---------------------------------------------------------------- worlds --
const worlds = {};
let moraineP = null;
function loadMoraine() {
  if (!moraineP) {
    moraineP = import('./moraine.mjs')
      .then((m) => m.createMoraine(THREE, engine, shared))
      .then((w) => { worlds.moraine = w; return w; })
      .catch((e) => { moraineP = null; throw e; });
  }
  return moraineP;
}
hud.boot(S.scene === 'moraine' ? 'Raising the Ten Peaks…' : 'Building the Colosseum…');
await nextFrame();
if (S.scene === 'moraine') { try { await loadMoraine(); } catch (e) { hud.toast(`Moraine failed to build: ${e.message}`, 'error'); S.scene = 'colosseum'; } }
if (S.scene === 'colosseum') worlds.colosseum = createColosseum(THREE, engine, shared);

const avatar = createAvatar(THREE, shared, runtime);
const fx = createParticles(THREE, shared);
const camera = new THREE.PerspectiveCamera(50, 1, 0.1, 9000);
camera.layers.enable(AVATAR_LAYER);
camera.layers.enable(FX_LAYER);

const SCENE_TITLE = { colosseum: 'Colosseo · Roma — panoramic lift', moraine: 'Moraine Lake · Valley of the Ten Peaks' };
const TOD_LABEL = { day: 'Daylight · 13:20', golden: 'Golden hour · 19:06', blue: 'Blue hour · 20:41' };
const DEFAULT_FX = { petal: '#ffcfdc', tip: '#fff6f8', petals: 0.55, motes: 1 };

// ----------------------------------------------------------- time of day --
const sunDir = new V3(0, 1, 0);
let todCur = null; let todFrom = null; let todTo = null; let todT = 1; let todDirty = true;
const clonePreset = (p) => JSON.parse(JSON.stringify(p));
function lerpPreset(a, b, t, out) {
  for (const k of Object.keys(b)) {
    const bv = b[k]; const av = a[k] ?? bv;
    if (Array.isArray(bv)) out[k] = bv.map((v, i) => av[i] + (v - av[i]) * t);
    else if (typeof bv === 'number') {
      if (k === 'sunAz') { let d = ((bv - av + 540) % 360) - 180; out[k] = av + d * t; } else out[k] = av + (bv - av) * t;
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

// ---------------------------------------------------------- elevator ride --
const ride = { y: 0, v: 0, target: 0, idx: 0, step: 1, dwell: 1.2, dragging: false };
function levels() { return world.elevator.levels; }
function nearestLevel(y) { let li = 0; let best = Infinity; levels().forEach((L, i) => { const d = Math.abs(L - y); if (d < best) { best = d; li = i; } }); return li; }
function elevFrac(y) { const L = levels(); return (y - L[0]) / (L[L.length - 1] - L[0]); }
function elevFromFrac(f) { const L = levels(); return L[0] + (L[L.length - 1] - L[0]) * clamp(f, 0, 1); }
function rideInit() {
  ride.y = elevFromFrac(S.elevation); ride.v = 0;
  ride.idx = nearestLevel(ride.y);
  if (S.autoRide) ride.y = levels()[ride.idx];
  ride.target = ride.y; ride.dwell = 2.2; ride.step = ride.idx >= levels().length - 1 ? -1 : 1;
}
function rideStep(dt) {
  const L = levels();
  if (S.autoRide && !ride.dragging) {
    const arrived = Math.abs(ride.target - ride.y) < 0.004 && Math.abs(ride.v) < 0.02;
    if (arrived) {
      ride.dwell -= dt;
      if (ride.dwell <= 0) {
        let n = ride.idx + ride.step;
        if (n < 0 || n >= L.length) { ride.step = -ride.step; n = ride.idx + ride.step; }
        ride.idx = n; ride.target = L[n]; ride.dwell = 3.4;
      }
    }
  }
  // Trapezoidal motion profile: limited acceleration + braking curve.
  const VMAX = 2.5; const ACC = 0.9;
  const d = ride.target - ride.y;
  const want = Math.sign(d) * Math.min(VMAX, Math.sqrt(2 * ACC * Math.abs(d) * 0.9));
  const dv = want - ride.v;
  ride.v += Math.sign(dv) * Math.min(Math.abs(dv), ACC * 1.25 * dt);
  ride.y += ride.v * dt;
  if (Math.abs(ride.target - ride.y) < 0.004 && Math.abs(ride.v) < 0.06) { ride.y = ride.target; ride.v = 0; }
}

// ------------------------------------------------------------ camera rig --
const rig = {
  base: { pos: new V3(), target: new V3(), yaw: 0, pitch: 0, fov: 50, dist: 10 },
  yaw: 0, pitch: 0, zoom: 1, px: 0, py: 0, tx: 0, ty: 0,
  blend: 1, fromPos: new V3(), fromQuat: new THREE.Quaternion(), fromFov: 50,
};
const _p = new V3(); const _t = new V3(); const _q = new THREE.Quaternion();
function presetId() {
  const ps = world.cameraPresets;
  return (ps.find((p) => p.id === S.cameraPreset) || ps[0]).id;
}
function startCamBlend() {
  rig.fromPos.copy(camera.position); rig.fromQuat.copy(camera.quaternion); rig.fromFov = camera.fov; rig.blend = 0;
}
function resetUserCam() { rig.yaw = 0; rig.pitch = 0; rig.zoom = 1; }
function updateCamera(dt, t) {
  rig.px += (rig.tx - rig.px) * Math.min(1, dt * 2.5);
  rig.py += (rig.ty - rig.py) * Math.min(1, dt * 2.5);
  const par = S.parallax;
  const drift = par * 0.6; // subtle hand-held breathing
  const hy = (Math.sin(t * 0.37) * 0.6 + Math.sin(t * 0.83) * 0.4) * 0.006 * drift;
  const hp = (Math.sin(t * 0.29 + 1.3) * 0.6 + Math.sin(t * 0.71) * 0.4) * 0.004 * drift;
  let fov;
  if (S.layout === 'docked') {
    const d = world.dock || { dist: 1.85, height: 1.38, fov: 26 };
    const h = avatar.hasVRM() ? avatar.headHeightLocal() - 0.09 : d.height;
    const yaw = clamp(rig.yaw, -0.55, 0.55) + rig.px * 0.06 * par + hy;
    const pitch = clamp(rig.pitch, -0.18, 0.3) + rig.py * 0.03 * par + hp;
    const dist = d.dist * clamp(rig.zoom, 0.8, 1.15);
    world.anchor.updateWorldMatrix(true, false);
    _p.set(Math.sin(yaw) * Math.cos(pitch) * dist, h + Math.sin(pitch) * dist, Math.cos(yaw) * Math.cos(pitch) * dist);
    _t.set(0, h, 0);
    world.anchor.localToWorld(_p); world.anchor.localToWorld(_t);
    camera.position.copy(_p); camera.lookAt(_t);
    fov = d.fov;
  } else {
    const def = world.cameraPresets.find((p) => p.id === presetId());
    const b = world.getCameraBase(def.id, rig.base);
    if (def.kind === 'orbit') {
      const yaw = b.yaw + rig.yaw + rig.px * 0.12 * par + hy * 2;
      const pitch = clamp(b.pitch + rig.pitch + rig.py * 0.05 * par + hp, -0.05, 1.35);
      const dist = b.dist * clamp(rig.zoom, 0.35, 3);
      _p.set(Math.sin(yaw) * Math.cos(pitch), Math.sin(pitch), Math.cos(yaw) * Math.cos(pitch)).multiplyScalar(dist).add(b.target);
      if (world.groundHeight) _p.y = Math.max(_p.y, world.groundHeight(_p.x, _p.z) + 0.6);
      camera.position.copy(_p); camera.lookAt(b.target);
      fov = b.fov;
    } else {
      const yaw = b.yaw + rig.yaw + rig.px * 0.05 * par + hy;
      const pitch = clamp(b.pitch + rig.pitch + rig.py * 0.03 * par + hp, -1.3, 1.3);
      _t.set(Math.sin(yaw) * Math.cos(pitch), Math.sin(pitch), -Math.cos(yaw) * Math.cos(pitch));
      // small positional parallax so near mullions slide against the vista
      _p.set(Math.cos(yaw), 0, Math.sin(yaw)).multiplyScalar(rig.px * 0.05 * par);
      camera.position.copy(b.pos).add(_p); camera.position.y += rig.py * 0.025 * par;
      camera.lookAt(_t.add(camera.position));
      fov = clamp(b.fov * rig.zoom, 24, 80);
    }
  }
  camera.fov = fov;
  if (rig.blend < 1) {
    rig.blend = Math.min(1, rig.blend + dt / 0.9);
    const e = easeInOut(rig.blend);
    _q.copy(camera.quaternion);
    camera.position.lerpVectors(rig.fromPos, camera.position, e);
    camera.quaternion.slerpQuaternions(rig.fromQuat, _q, e);
    camera.fov = rig.fromFov + (fov - rig.fromFov) * e;
  }
  const near = S.layout === 'docked' ? 0.05 : world.near;
  if (camera.near !== near || camera.far !== world.far) { camera.near = near; camera.far = world.far; }
  camera.updateProjectionMatrix();
  camera.updateMatrixWorld();
}

// pointer: drag = look/orbit, hover = parallax, wheel = zoom, dblclick = reset
let drag = null;
canvas.addEventListener('pointerdown', (e) => { drag = { x: e.clientX, y: e.clientY, id: e.pointerId }; canvas.setPointerCapture(e.pointerId); canvas.classList.add('dragging'); });
canvas.addEventListener('pointermove', (e) => {
  const r = canvas.getBoundingClientRect();
  rig.tx = clamp(((e.clientX - r.left) / r.width) * 2 - 1, -1, 1);
  rig.ty = clamp(-(((e.clientY - r.top) / r.height) * 2 - 1), -1, 1);
  if (!drag) return;
  const k = S.layout === 'docked' ? 0.008 : 0.0042;
  rig.yaw -= (e.clientX - drag.x) * k;
  rig.pitch += (e.clientY - drag.y) * k * 0.8;
  rig.pitch = clamp(rig.pitch, -1.2, 1.2);
  drag.x = e.clientX; drag.y = e.clientY;
});
const endDrag = () => { drag = null; canvas.classList.remove('dragging'); };
canvas.addEventListener('pointerup', endDrag);
canvas.addEventListener('pointercancel', endDrag);
canvas.addEventListener('pointerleave', () => { rig.tx = 0; rig.ty = 0; });
canvas.addEventListener('wheel', (e) => { e.preventDefault(); rig.zoom = clamp(rig.zoom * Math.exp(e.deltaY * 0.0011), 0.35, 3); }, { passive: false });
canvas.addEventListener('dblclick', () => { startCamBlend(); resetUserCam(); });

// --------------------------------------------------------- scene switching --
let world = null;
const fade = { v: 0, target: 1, speed: 1.6, resolve: null };
function fadeTo(v, seconds) {
  fade.target = v; fade.speed = 1 / Math.max(0.05, seconds);
  return new Promise((r) => { fade.resolve = r; });
}
function companionOn() { return S.companion === 'on' || (S.companion === 'auto' && S.layout === 'docked'); }
function activate(w) {
  if (world) { avatar.detach(); world.scene.remove(fx.group); }
  world = w;
  avatar.attach(w);
  w.scene.add(fx.group);
  fx.setStyle(w.fx || DEFAULT_FX);
  if (!w.cameraPresets.some((p) => p.id === S.cameraPreset)) S.cameraPreset = null;
  hud.setPresets(w.cameraPresets, presetId());
  if (w.elevator) rideInit(); else hud.clearElevator();
  setTodTarget(w.tod[S.tod] || w.tod.golden, true);
  applyTod(todCur); todDirty = false;
  shadowDirty = true;
  resetUserCam(); rig.blend = 1;
  syncHud();
}
let switching = false;
async function switchScene(id) {
  if (switching || world?.id === id) return;
  switching = true;
  const prev = S.scene;
  S.scene = id; syncHud();
  try {
    if (!worlds[id]) {
      hud.setBusy(id, true);
      if (id === 'moraine') await loadMoraine(); else worlds.colosseum = createColosseum(THREE, engine, shared);
      hud.setBusy(id, false);
    }
    await fadeTo(0, 0.35);
    activate(worlds[id]);
    persist({ scene: id, cameraPreset: S.cameraPreset });
    await nextFrame(); // first frame of the new world compiles while black
    fadeTo(1, 0.7);
  } catch (e) {
    hud.setBusy(id, false);
    S.scene = prev; syncHud();
    hud.toast(`Could not open ${id}: ${e.message}`, 'error');
    fadeTo(1, 0.3);
  } finally { switching = false; }
}

// -------------------------------------------------------------- layout --
const hosts = { wide: document.getElementById('stage-host'), docked: document.getElementById('dock-slot') };
const dpr = Math.min(window.devicePixelRatio || 1, 2);
const fixedPR = qs('pr') ? clamp(Number(qs('pr')), 0.5, 3) : 0;
let pr = fixedPR || Math.min(dpr, 1.5);
function prCap() { return fixedPR || (S.layout === 'docked' ? Math.min(3, dpr * 2) : Math.min(dpr, 1.75)); }
function resize() {
  const host = canvas.parentElement;
  const w = Math.max(2, host.clientWidth); const h = Math.max(2, host.clientHeight);
  engine.setSize(w, h, pr);
  camera.aspect = w / h;
}
function applyLayout() {
  const host = hosts[S.layout] || hosts.wide;
  if (canvas.parentElement !== host) host.appendChild(canvas);
  pr = fixedPR || (S.layout === 'docked' ? prCap() : Math.min(dpr, 1.5));
  resize();
  resetUserCam(); rig.blend = 1;
}
const ro = new ResizeObserver(() => resize());
ro.observe(hosts.wide); ro.observe(hosts.docked);

// ------------------------------------------------------------ companion --
async function loadVrmFile(file) {
  hud.setVrm({ state: 'loading', name: file.name });
  const reg = await api.registerCompanionModel({ name: file.name, size: file.size });
  if (!reg.ok) { hud.setVrm({ state: avatar.hasVRM() ? 'loaded' : 'none', name: avatar.vrmName() }); hud.toast(reg.error.message, 'error'); return; }
  try {
    const buf = await file.arrayBuffer();
    const info = await avatar.loadVRM(buf, file.name);
    hud.setVrm({ state: 'loaded', name: info.name });
    if (!companionOn()) { S.companion = 'on'; persist({ companion: 'on' }); syncHud(); }
    hud.toast(`Loaded ${info.name} · ${info.height.toFixed(2)} m`, 'ok');
  } catch (e) {
    hud.setVrm({ state: 'error', name: file.name });
    hud.toast(`VRM load failed: ${e.message}`, 'error', 5200);
    setTimeout(() => hud.setVrm({ state: avatar.hasVRM() ? 'loaded' : 'none', name: avatar.vrmName() }), 2600);
  }
}

// ------------------------------------------------------------------ HUD --
function syncHud() {
  hud.render({ ...S, cameraPreset: world ? presetId() : S.cameraPreset, hasElevator: !!world?.elevator, sceneTitle: SCENE_TITLE[S.scene], todLabel: TOD_LABEL[S.tod] });
  avatar.setVisible(companionOn());
  hud.setDockState(S.scene === 'colosseum' ? 'riding · glass lift' : 'outlook · lakeshore');
}
const TODS = catalog.timesOfDay.map((t) => t.id);
const handlers = {
  onScene: (id) => switchScene(id),
  onTod: (id) => { if (S.tod === id) return; S.tod = id; setTodTarget(world.tod[id], false); persist({ tod: id }); syncHud(); },
  onStylize: (v) => { S.stylize = v; persist({ stylize: v }); syncHud(); },
  onAutoRide: () => {
    S.autoRide = !S.autoRide;
    if (S.autoRide && world.elevator) {
      ride.idx = nearestLevel(ride.y); ride.target = levels()[ride.idx]; ride.dwell = 0.6;
      ride.step = ride.idx >= levels().length - 1 ? -1 : ride.idx === 0 ? 1 : ride.step;
    }
    persist({ autoRide: S.autoRide }); syncHud();
  },
  onLevel: (i) => {
    if (!world.elevator) return;
    if (S.autoRide) { S.autoRide = false; persist({ autoRide: false }); }
    ride.idx = i; ride.target = levels()[i];
    S.elevation = elevFrac(ride.target); persist({ elevation: S.elevation }); syncHud();
  },
  onElevation: (f, dragging) => {
    if (!world.elevator) return;
    ride.dragging = dragging;
    if (S.autoRide) { S.autoRide = false; persist({ autoRide: false }); syncHud(); }
    ride.target = elevFromFrac(f); ride.idx = nearestLevel(ride.target);
    S.elevation = f;
    if (!dragging) persist({ elevation: f });
  },
  onPreset: (id) => {
    if (S.layout === 'docked') { S.layout = 'wide'; applyLayout(); persist({ layout: 'wide' }); }
    startCamBlend(); S.cameraPreset = id; resetUserCam(); persist({ cameraPreset: id }); syncHud();
  },
  onParallax: (v) => { S.parallax = v; persist({ parallax: v }); syncHud(); },
  onResetCam: () => { startCamBlend(); resetUserCam(); },
  onLayout: (id) => { if (S.layout === id) return; S.layout = id; applyLayout(); persist({ layout: id }); syncHud(); },
  onCompanion: (id) => { S.companion = id; persist({ companion: id }); syncHud(); },
  onVrmFile: (f) => loadVrmFile(f),
  onVrmClear: () => { avatar.clearVRM(); hud.setVrm({ state: 'none' }); hud.toast('Back to the stand-in bust', 'info'); },
  onHud: (open) => { S.hudOpen = open; persist({ hudOpen: open }); syncHud(); },
};
hud.build(catalog, handlers);
hud.setVrm({ state: 'none' });

window.addEventListener('keydown', (e) => {
  if (e.ctrlKey || e.metaKey || e.altKey) return;
  const tag = e.target?.tagName;
  if (tag === 'INPUT' && e.target.type !== 'range') return;
  const k = e.key.toLowerCase();
  if (k === '1') handlers.onScene('colosseum');
  else if (k === '2') handlers.onScene('moraine');
  else if (k === 't') handlers.onTod(TODS[(TODS.indexOf(S.tod) + 1) % TODS.length]);
  else if (k === ' ') { if (tag === 'BUTTON') return; e.preventDefault(); handlers.onAutoRide(); }
  else if (k === 'l') handlers.onLayout(S.layout === 'wide' ? 'docked' : 'wide');
  else if (k === 'h') handlers.onHud(!S.hudOpen);
  else if (k === 'r') handlers.onResetCam();
  else if (k === 'c') { const m = catalog.companionModes; handlers.onCompanion(m[(m.indexOf(S.companion) + 1) % m.length]); }
});

// --------------------------------------------------------------- frame --
const headW = new V3(); const intPos = new V3(); const intCol = new V3(); const rimCol = new V3();
const exclude = new THREE.Vector4(); const sunP = new V3(); const fwd = new V3();
let litSm = 1;
function updateCompanion(dt, t) {
  avatar.update(dt, t, camera);
  avatar.getHeadWorld(headW);
  const sunUp = smooth(-0.03, 0.05, sunDir.y);
  const lit = (world.sunVisibility ? world.sunVisibility(headW, sunDir) : 1) * sunUp;
  litSm += (lit - litSm) * Math.min(1, dt * 5);
  const night = shared.uNight.value;
  let ip = null; let ic = null;
  if (world.interiorLight) {
    const L = world.interiorLight;
    L.parent.updateWorldMatrix(true, false);
    ip = L.parent.localToWorld(intPos.fromArray(L.local));
    // the practical becomes the key light whenever terrain or roof shades the sun
    ic = lin(L.color, intCol, 0.16 + 0.9 * night + 0.42 * (1 - litSm) * (1 - night));
  }
  rimCol.copy(shared.uSunColor.value).multiplyScalar(0.32).addScaledVector(shared.uSkyGlow.value, 0.35).addScaledVector(shared.uAmbientSky.value, 0.25 * night);
  avatar.setLighting({ sunDir, sunColor: shared.uSunColor.value, lit: litSm, ambSky: shared.uAmbientSky.value, ambGround: shared.uAmbientGround.value, interiorPos: ip, interiorColor: ic, rimColor: rimCol });
}
function updateSunScreen() {
  const P = engine.post;
  camera.getWorldDirection(fwd);
  const facing = fwd.dot(sunDir);
  sunP.copy(camera.position).addScaledVector(sunDir, 1000).project(camera);
  P.sunUV = [sunP.x * 0.5 + 0.5, sunP.y * 0.5 + 0.5];
  const edge = 1 - smooth(1.0, 1.6, Math.max(Math.abs(sunP.x), Math.abs(sunP.y)));
  P.sunVis = facing > 0 ? edge * smooth(-0.02, 0.05, sunDir.y) * smooth(0.0, 0.25, facing) : 0;
}

let last = performance.now(); let t = 0; let frames = 0; let statT = 0; let ema = 16; let prT = 0;
function frame(now) {
  requestAnimationFrame(frame);
  const rawDt = (now - last) / 1000; last = now;
  const dt = Math.min(0.05, Math.max(0, rawDt));
  t += dt;
  shared.uTime.value = t;
  shared.uStylize.value = S.stylize;
  engine.post.stylize = S.stylize;

  if (fade.v !== fade.target) {
    const d = fade.target - fade.v; const s = fade.speed * dt;
    fade.v = Math.abs(d) <= s ? fade.target : fade.v + Math.sign(d) * s;
    if (fade.v === fade.target && fade.resolve) { const r = fade.resolve; fade.resolve = null; r(); }
  }
  engine.post.fade = easeInOut(fade.v);

  if (todT < 1) { todT = Math.min(1, todT + dt / 1.2); lerpPreset(todFrom, todTo, easeInOut(todT), todCur); todDirty = true; if (todT >= 1) shadowDirty = true; }
  if (todDirty) { applyTod(todCur); todDirty = false; }

  let ctx = {};
  if (world.elevator) {
    rideStep(dt);
    const dir = Math.abs(ride.v) > 0.03 ? Math.sign(ride.v) : 0;
    ctx = { elevY: ride.y, dir, targetLevel: nearestLevel(ride.target) };
    if (!ride.dragging) S.elevation = elevFrac(ride.y);
  }
  world.update(dt, t, ctx);
  updateCamera(dt, t);
  world.sky?.update(camera);
  updateShadows(false);
  updateCompanion(dt, t);
  if (world.elevator) {
    const c = world.elevator.cabin; c.updateWorldMatrix(true, false);
    c.localToWorld(_p.set(0, 1.2, 0.1)); exclude.set(_p.x, _p.y, _p.z, 1.45);
    fx.update(camera, engine.size.H, exclude);
    const L = levels(); const li = nearestLevel(ride.y); const ti = nearestLevel(ride.target);
    if ((frames & 3) === 0) hud.setElevator({ frac: elevFrac(ride.y), y: ride.y, levelId: catalog.elevator.levels[li].id, levelLabel: catalog.elevator.levels[li].label, dir: ctx.dir, target: ti, L });
  } else fx.update(camera, engine.size.H, null);
  updateSunScreen();
  world.beforeRender({ camera, engine, t });
  engine.render(world.scene, camera, t);

  // stats + dynamic resolution
  frames++; ema += (rawDt * 1000 - ema) * 0.05; statT += rawDt; prT += rawDt;
  if (statT > 0.5) { hud.setStats({ fps: 1000 / ema, w: engine.size.W, h: engine.size.H, pr }); statT = 0; }
  if (!fixedPR && prT > 1.6 && fade.v === 1) {
    prT = 0;
    const cap = prCap(); let np = pr;
    if (ema > 26 && pr > 0.6) np = Math.max(0.6, pr * 0.85);
    else if (ema < 12.5 && pr < cap) np = Math.min(cap, pr * 1.1);
    if (Math.abs(np - pr) > 0.02) { pr = np; resize(); }
  }
}

// ------------------------------------------------------------------ go --
applyLayout();
activate(worlds[S.scene]);
camera.aspect = engine.size.w / engine.size.h;
updateCamera(0, 0);
updateShadows(true);
document.body.dataset.ready = '1';
hud.bootDone();
fadeTo(1, 0.9);
requestAnimationFrame((n) => { last = n; frame(n); });

// Build the other world in the background once the first frames are on screen.
setTimeout(() => {
  if (!worlds.moraine) loadMoraine().catch((e) => hud.toast(`Moraine prebuild failed: ${e.message}`, 'error'));
  if (!worlds.colosseum) worlds.colosseum = createColosseum(THREE, engine, shared);
}, 2500);

// Small test surface for automation / the whiteboard console.
window.companionScene = {
  state: S, api, rig, get world() { return world.id; },
  setTod: handlers.onTod, setScene: switchScene, setLayout: handlers.onLayout, setPreset: handlers.onPreset,
  ready: () => !!world && fade.v === 1, moraineReady: () => !!worlds.moraine,
};
