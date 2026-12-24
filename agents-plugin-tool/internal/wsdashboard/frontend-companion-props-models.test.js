const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { pathToFileURL } = require("node:url");
const { readAssetSource } = require("./testdata/asset-source.cjs");

// Werkschaft CI Field Hardware props: palette + authentic mark painters, 3D
// builders (mesh names, triangle budget), build-once textures, studio theme
// hooks (lazy light HUD), telemetry LEDs and leak-free disposal.

let runtimePromise = null;
function loadThree() {
  runtimePromise ||= import(pathToFileURL(path.join(__dirname, "assets", "companion-vrm-runtime.mjs")).href);
  return runtimePromise.then(rt => rt.THREE);
}

// Rich recording 2D context: every method is a no-op that bumps a counter;
// gradients record their color stops.
function makeRecordingCanvas(stats) {
  const canvas = { width: 0, height: 0, getContextCalls: 0 };
  const store = { stops: [], calls: {}, fillStyles: [], strokes: [] };
  const ctx = new Proxy(store, {
    get(target, prop) {
      if (prop in target) return target[prop];
      if (prop === "createLinearGradient" || prop === "createRadialGradient") {
        return () => ({ addColorStop: (o, c) => { target.stops.push(c); stats.stops.push(c); } });
      }
      return (...args) => {
        target.calls[prop] = (target.calls[prop] || 0) + 1;
        stats.calls[prop] = (stats.calls[prop] || 0) + 1;
        if (prop === "fill") stats.fills.push(target.fillStyle);
        if (prop === "stroke") stats.strokes.push({ style: target.strokeStyle, width: target.lineWidth, path2d: !!args[0] });
        if (prop === "fillText") stats.texts.push(args[0]);
      };
    },
    set(target, prop, value) {
      target[prop] = value;
      return true;
    }
  });
  canvas.getContext = kind => {
    canvas.getContextCalls++;
    stats.contexts++;
    return kind === "2d" ? ctx : null;
  };
  stats.canvases.push(canvas);
  return canvas;
}

function makeStats() {
  return { canvases: [], contexts: 0, calls: {}, stops: [], fills: [], strokes: [], texts: [] };
}

function loadModules({ canvas = true, extra = {} } = {}) {
  const stats = makeStats();
  const win = { WsCompanion: {} };
  const globals = { window: win, performance: { now: () => 0 }, ...extra };
  if (canvas) {
    globals.document = { createElement: () => makeRecordingCanvas(stats) };
    globals.Path2D = class { constructor(d) { this.d = d; } };
  }
  const ctx = vm.createContext(globals);
  for (const name of ["vrm-studio", "vrm-motion", "vrm-props-paint", "vrm-props-stickers", "vrm-props-models", "vrm-props-math", "vrm-props"]) {
    const file = `dashboard-companion-${name}.js`;
    vm.runInContext(readAssetSource("wsdashboard", file), ctx, { filename: file });
  }
  return { C: win.WsCompanion, stats };
}

function makeCamera(THREE) {
  const camera = new THREE.PerspectiveCamera(26, 280 / 240, 0.1, 20);
  camera.position.set(0, 1.38, 1.85);
  camera.lookAt(0, 1.3, 0);
  camera.updateMatrixWorld(true);
  return camera;
}

const FRAMING = { headY: 1.45, chestY: 1.18, bustSpan: 0.27, targetY: 1.38, headZ: 0, centerX: 0, cameraZ: 1.85 };

function frame(props, over = {}) {
  props.updateVisuals({
    dt: 1 / 60,
    elapsed: 1,
    accentHex: "#5b9eff",
    targetOffset: { dx: 0, dy: 0, dz: 0, rx: 0, ry: 0, rz: 0 },
    immediateOffset: false,
    phoneTarget: { x: 0.25, y: 1.1, z: 0.4, rx: -0.8, ry: -0.2, rz: -0.1 },
    targetPhoneGlow: 0.14,
    targetBuzzRingAlpha: 0,
    targetGlow: 0.13,
    emblemTarget: 0.88,
    ...over
  });
}

function collectGpu(roots) {
  const geos = new Set();
  const mats = new Set();
  const texs = new Set();
  for (const root of roots) {
    root.traverse(o => {
      if (!o.isMesh) return;
      geos.add(o.geometry);
      mats.add(o.material);
      for (const k of ["map", "emissiveMap"]) if (o.material[k]) texs.add(o.material[k]);
    });
  }
  return { geos, mats, texs };
}

test("CI palette and authentic Werkschaft mark trace the brand SVG", () => {
  const { C, stats } = loadModules();
  const P = C.vrmPropPaint;
  assert.deepEqual({ ...P.CI }, {
    navy: "#1e2235", cream: "#f2ebdd", amber: "#f3a712", vermilion: "#e4572e",
    ink: "#0d0f18", slate: "#2a3046", steel: "#8d94a7"
  });
  assert.equal(Object.isFrozen(P.CI), true);
  const svg = fs.readFileSync(path.join(__dirname, "..", "..", "..", "ai-docs", "ref", "brand", "werkschaft-mark.svg"), "utf8");
  for (const [, pts] of P.MARK_FILLS) assert.ok(svg.includes(`points="${pts.reduce((s, v, i) => s + (i ? (i % 2 ? "," : " ") : "") + v, "")}"`), "mark polygon matches brand SVG");
  for (const [w, d] of P.MARK_STROKES) assert.ok(svg.includes(`d="${d}" stroke-width="${w}"`), `mark stroke ${d} matches brand SVG`);

  const canvas = makeRecordingCanvas(stats);
  const ctx = canvas.getContext("2d");
  assert.equal(P.drawWerkschaftMark(ctx, 0, 0, 512), true);
  assert.equal(stats.calls.bezierCurveTo, 6, "three curved strokes x two cubic segments");
  assert.deepEqual(stats.fills.slice(0, 4), ["#1e2235", "#f3a712", "#e4572e", "#e4572e"], "navy badge, amber torso, vermilion head + collar");
  assert.equal(stats.strokes.length, 6);
  assert.ok(stats.strokes.every(s => s.style === "#f2ebdd"), "cream outline strokes");
  assert.deepEqual(stats.strokes.map(s => s.width), [25, 26, 25, 26, 25, 26]);
  assert.equal(P.drawWordmark(ctx, 0, 0, 920), true, "wordmark draws through Path2D");
  assert.equal(stats.strokes.filter(s => s.path2d).length, P.WORDMARK.length);
  assert.equal(P.drawWerkschaftMark(null, 0, 0, 10), false);
});

test("painters build high-DPI sRGB CanvasTextures and degrade without a canvas", async () => {
  const THREE = await loadThree();
  const { C, stats } = loadModules();
  const P = C.vrmPropPaint;
  const sizes = {
    makeLidTexture: [1024, 640], makeCrestTexture: [512, 512], makePhoneBackTexture: [384, 736], makeLensTexture: [256, 256],
    makeLedStripTexture: [256, 32], makeBuzzHaloTexture: [180, 320], makeGlowDotTexture: [64, 64], makeContactShadowTexture: [128, 128]
  };
  for (const [name, [w, h]] of Object.entries(sizes)) {
    const tex = P[name](THREE);
    assert.ok(tex?.isCanvasTexture, `${name} returns a CanvasTexture`);
    assert.equal(tex.image.width, w, `${name} width`);
    assert.equal(tex.image.height, h, `${name} height`);
    assert.equal(tex.colorSpace, THREE.SRGBColorSpace);
    assert.ok(tex.name.startsWith("ws-ci-"));
    tex.dispose();
  }
  stats.stops.length = 0;
  const dark = P.makePhoneScreenTexture(THREE, "dark");
  assert.equal(dark.name, "ws-ci-phone-screen-dark");
  assert.deepEqual([dark.image.width, dark.image.height], [384, 740]);
  assert.ok(stats.stops.includes("#1c2033"), "dark HUD uses the navy-ink ramp");
  stats.stops.length = 0;
  const light = P.makePhoneScreenTexture(THREE, "light");
  assert.equal(light.name, "ws-ci-phone-screen-light");
  assert.ok(stats.stops.includes("#f7f4ed"), "light HUD uses the warm cream ramp");
  assert.ok(stats.texts.includes("Werkschaft"), "header title painted");
  assert.ok(stats.stops.includes("#f3a712") && stats.stops.includes("#e4572e"), "amber to vermilion progress/waveform ramps");

  const bare = loadModules({ canvas: false }).C.vrmPropPaint;
  for (const name of Object.keys(sizes)) assert.equal(bare[name](THREE), null, `${name} without document`);
  assert.equal(bare.makePhoneScreenTexture(THREE, "dark"), null);
});

test("CI props keep every contract mesh name, the lid slab first, and a < 4000 triangle budget", async () => {
  const THREE = await loadThree();
  const { C } = loadModules();
  const scene = new THREE.Scene();
  const camera = makeCamera(THREE);
  const props = C.vrmCoLeadProps.createCoLeadProps({ THREE, scene, camera });
  props.layoutProp(FRAMING, camera, { accentHex: "#5b9eff" });
  const laptop = scene.getObjectByName("ws-colead-laptop");
  const phone = scene.getObjectByName("ws-colead-phone");
  assert.ok(laptop && phone);
  assert.equal(laptop.children[0].geometry.type, "ExtrudeGeometry", "lid slab stays children[0]");
  for (const name of ["ws-colead-lid-chamfer", "ws-colead-hinge", "ws-colead-hinge-accent", "ws-colead-crest", "ws-colead-crest-bezel", "ws-colead-hinge-knuckle", "ws-colead-pip"]) {
    assert.ok(laptop.getObjectByName(name), `laptop has ${name}`);
  }
  for (const name of ["ws-colead-phone-screen", "ws-colead-phone-camera", "ws-colead-contact-shadow", "ws-colead-phone-back", "ws-colead-phone-action", "ws-colead-phone-lens", "ws-colead-phone-status"]) {
    assert.ok(phone.getObjectByName(name), `phone has ${name}`);
  }
  assert.equal(phone.getObjectByName("ws-colead-phone-camera").geometry.type, "ExtrudeGeometry", "chamfered camera plateau");
  assert.equal(phone.children.filter(c => c.name === "ws-colead-phone-lens").length, 3, "triple optics");
  const shadow = phone.getObjectByName("ws-colead-contact-shadow");
  assert.equal(shadow.userData.contactShadow, true);
  assert.equal(shadow.material.userData.studioOpacity, 0.3);
  assert.equal(shadow.renderOrder, -1);
  assert.equal(scene.children.filter(c => c.isPointLight).length, 1, "single screen bounce light");

  const M = C.vrmPropModels;
  const tris = M.countTriangles(laptop).triangles + M.countTriangles(phone).triangles;
  const st = props.getMetrics().propStats;
  assert.equal(st.triangles, tris);
  assert.ok(tris > 1200 && tris < 4000, `triangle budget (got ${tris})`);
  assert.ok(st.drawCalls <= 48, `draw calls stay modest (got ${st.drawCalls})`);
  assert.equal(st.textures, 9, "lid, crest, LED, glow dot, dark HUD, back, lens, halo, contact shadow");

  // Lid CI materials: anodized navy metal (env-eligible), crest emissive inlay.
  const lid = laptop.children[0];
  assert.ok(lid.material.metalness >= 0.3, "lid metal receives the prop studio env");
  assert.equal(lid.material.map.name, "ws-ci-lid");
  assert.equal(laptop.getObjectByName("ws-colead-crest").material.emissiveMap.name, "ws-ci-crest");
  assert.equal(phone.getObjectByName("ws-colead-phone-action").material.color.getHex(), 0xe4572e, "vermilion action button");
  assert.equal(phone.getObjectByName("ws-colead-phone-screen").material.map.name, "ws-ci-phone-screen-dark");
  props.dispose();
});

test("textures and geometry are built once; frames only mutate uniforms", async () => {
  const THREE = await loadThree();
  const { C, stats } = loadModules();
  const scene = new THREE.Scene();
  const camera = makeCamera(THREE);
  const props = C.vrmCoLeadProps.createCoLeadProps({ THREE, scene, camera });
  props.layoutProp(FRAMING, camera, { accentHex: "#5b9eff" });
  const roots = props.getPropObjects();
  const before = collectGpu(roots);
  const contexts = stats.contexts;
  const canvases = stats.canvases.length;
  const objects = roots.reduce((n, r) => { r.traverse(() => n++); return n; }, 0);
  for (let i = 0; i < 240; i++) {
    const t = i / 60;
    frame(props, {
      emblemTarget: i < 60 ? 0.96 : (i < 120 ? 0.88 : (i < 180 ? 0.42 : 0.26)),
      targetPhoneGlow: i % 90 < 45 ? 1.2 : 0.14,
      targetBuzzRingAlpha: i % 90 < 45 ? 0.6 : 0,
      accentHex: i < 120 ? "#5b9eff" : "#34d399",
      elapsed: t
    });
    props.layoutProp(FRAMING, camera, { accentHex: "#5b9eff" });
  }
  const after = collectGpu(roots);
  assert.equal(stats.contexts, contexts, "no canvas repaint per frame");
  assert.equal(stats.canvases.length, canvases, "no canvas allocation per frame");
  assert.deepEqual([after.geos.size, after.mats.size, after.texs.size], [before.geos.size, before.mats.size, before.texs.size]);
  for (const g of after.geos) assert.ok(before.geos.has(g), "geometry identity stable");
  for (const t of after.texs) assert.ok(before.texs.has(t), "texture identity stable");
  assert.equal(roots.reduce((n, r) => { r.traverse(() => n++); return n; }, 0), objects, "scene graph unchanged");
  const screen = scene.getObjectByName("ws-colead-phone-screen");
  assert.ok(screen.material.emissiveIntensity <= 1.05 && screen.material.emissiveIntensity >= 0.3, "HUD glow stays below clipping");
  props.dispose();
});

test("telemetry LEDs follow working / idle / alert / sleepy without neon", async () => {
  const THREE = await loadThree();
  const { C } = loadModules();
  const M = C.vrmPropModels;
  assert.equal(M.classifyTelemetry(0.96), "working");
  assert.equal(M.classifyTelemetry(0.88), "idle");
  assert.equal(M.classifyTelemetry(0.7), "idle", "rig studio preview");
  assert.equal(M.classifyTelemetry(0.42), "alert");
  assert.equal(M.classifyTelemetry(0.26), "sleepy");
  assert.equal(M.classifyTelemetry(undefined), "idle");
  assert.equal(M.idleLedHex([91, 158, 255]), (Math.round(91 + (242 - 91) * 0.35) << 16) | (Math.round(158 + (235 - 158) * 0.35) << 8) | Math.round(255 + (221 - 255) * 0.35));

  const scene = new THREE.Scene();
  const camera = makeCamera(THREE);
  const props = C.vrmCoLeadProps.createCoLeadProps({ THREE, scene, camera });
  props.layoutProp(FRAMING, camera, { accentHex: "#5b9eff" });
  const strip = scene.getObjectByName("ws-colead-hinge-accent");
  const scan = scene.getObjectByName("ws-colead-hinge-scan");
  const pip = scene.getObjectByName("ws-colead-pip");
  for (let i = 0; i < 30; i++) frame(props, { emblemTarget: 0.96 });
  assert.equal(props.getMetrics().telemetry, "working");
  assert.equal(strip.material.color.getHex(), 0xf3a712, "working = CI amber");
  assert.equal(pip.material.color.getHex(), 0xf3a712);
  let maxScan = 0;
  for (let i = 0; i < 90; i++) { frame(props, { emblemTarget: 0.96 }); maxScan = Math.max(maxScan, scan.material.opacity); }
  assert.ok(maxScan > 0.5, "working scan glint sweeps the strip");
  for (let i = 0; i < 30; i++) frame(props, { emblemTarget: 0.88, accentHex: "#34d399" });
  props.applyAccentVisuals("#34d399");
  frame(props, { emblemTarget: 0.88, accentHex: "#34d399" });
  assert.equal(strip.material.color.getHex(), M.idleLedHex([0x34, 0xd3, 0x99]), "idle = session accent softened toward cream");
  assert.equal(scan.material.opacity, 0, "no scan while idle");
  assert.ok(strip.material.opacity <= 0.75, "idle breathes softly");
  frame(props, { emblemTarget: 0.42 });
  assert.equal(strip.material.color.getHex(), 0xe4572e, "dizzy alert = vermilion");
  for (let i = 0; i < 30; i++) frame(props, { emblemTarget: 0.26 });
  assert.equal(props.getMetrics().telemetry, "sleepy");
  assert.ok(strip.material.opacity < 0.25, "sleepy dims the strip");
  const crest = scene.getObjectByName("ws-colead-crest");
  assert.ok(crest.material.emissiveIntensity < M.THEME.dark.crestGlow * 0.7, "sleepy crest dims");
  const status = scene.getObjectByName("ws-colead-phone-status");
  const idleStatus = status.material.opacity;
  for (let i = 0; i < 40; i++) frame(props, { targetBuzzRingAlpha: 0.7, targetPhoneGlow: 1.2 });
  assert.ok(status.material.opacity > idleStatus, "rear vermilion status cue pulses with the buzz");
  props.dispose();
});

test("studio theme hooks swap the HUD lazily and prune after dispose", async () => {
  const THREE = await loadThree();
  const attrs = { "data-theme": "dark" };
  const observers = [];
  class FakeMO {
    constructor(cb) { this.cb = cb; observers.push(this); }
    observe() {}
    disconnect() {}
  }
  const doc = { documentElement: { getAttribute: k => attrs[k] ?? null, dataset: {} } };
  const win = { MutationObserver: FakeMO, matchMedia: () => ({ matches: true, addEventListener() {}, removeEventListener() {} }) };
  const { C, stats } = loadModules();
  const scene = new THREE.Scene();
  const camera = makeCamera(THREE);
  const studio = C.vrmStudio.createStudioLighting({ THREE, scene, renderer: {}, doc, win });
  const props = C.vrmCoLeadProps.createCoLeadProps({ THREE, scene, camera });
  props.layoutProp(FRAMING, camera, { accentHex: "#5b9eff" });
  studio.attachPropEnvironment(props.getPropObjects());
  studio.attachPropEnvironment(props.getPropObjects());
  assert.equal(studio.getState().themeHookCount, 2, "laptop + phone hooks registered once");
  const screen = scene.getObjectByName("ws-colead-phone-screen");
  const lid = scene.getObjectByName("ws-colead-laptop").children[0];
  const darkMap = screen.material.map;
  const darkLidGlow = lid.material.emissiveIntensity;
  const canvases = stats.canvases.length;
  assert.equal(props.getMetrics().phoneScreenTheme, "dark");

  const setTheme = v => { attrs["data-theme"] = v; for (const o of observers) o.cb([]); };
  setTheme("light");
  assert.equal(screen.material.map.name, "ws-ci-phone-screen-light");
  assert.equal(screen.material.emissiveMap, screen.material.map);
  assert.equal(stats.canvases.length, canvases + 1, "light HUD painted lazily once");
  assert.ok(lid.material.emissiveIntensity < darkLidGlow, "light theme drops the navy lift");
  const lightMap = screen.material.map;
  setTheme("dark");
  assert.equal(screen.material.map, darkMap);
  setTheme("light");
  assert.equal(screen.material.map, lightMap, "light HUD reused");
  assert.equal(stats.canvases.length, canvases + 1);
  assert.equal(props.getMetrics().propStats.textures, 10);

  const disposed = new Set();
  const { geos, mats, texs } = collectGpu(props.getPropObjects());
  texs.add(darkMap);
  for (const r of [...geos, ...mats, ...texs]) r.addEventListener("dispose", () => disposed.add(r));
  props.dispose();
  for (const r of [...geos, ...mats, ...texs]) assert.ok(disposed.has(r), `${r.type || r.name} disposed`);
  assert.equal(scene.getObjectByName("ws-colead-laptop"), undefined);
  assert.equal(scene.getObjectByName("ws-colead-phone"), undefined);
  assert.equal(scene.children.filter(c => c.isPointLight).length, 0);
  setTheme("dark");
  assert.equal(studio.getState().themeHookCount, 0, "disposed prop hooks are pruned");
  studio.dispose();
});

test("props without THREE or without the models module stay inert", async () => {
  const THREE = await loadThree();
  const { C } = loadModules({ canvas: false });
  const bare = C.vrmCoLeadProps.createCoLeadProps({});
  bare.layoutProp(FRAMING, null, {});
  assert.equal(bare.getMetrics().hasLaptopProp, false);
  bare.dispose();
  // Paint-free build still assembles all chassis with flat colorway materials.
  const scene = new THREE.Scene();
  const camera = makeCamera(THREE);
  const props = C.vrmCoLeadProps.createCoLeadProps({ THREE, scene, camera });
  props.layoutProp(FRAMING, camera, { accentHex: "#5b9eff" });
  const lid = scene.getObjectByName("ws-colead-laptop").children[0];
  assert.equal(lid.material.map, null);
  assert.equal(lid.material.color.getHex(), 0x5d5f64, "flat Space Gray hero without a canvas");
  props.applyLaptopVariant(0);
  assert.equal(props.getMetrics().laptopLook.variant, "pineapple-pro");
  assert.equal(scene.getObjectByName("ws-colead-contact-shadow"), undefined, "no shadow without its texture");
  assert.equal(props.getMetrics().propStats.textures, 0);
  for (let i = 0; i < 10; i++) frame(props, { emblemTarget: 0.96 });
  props.dispose();
  const saved = C.vrmPropModels;
  C.vrmPropModels = undefined;
  const scene2 = new THREE.Scene();
  const p2 = C.vrmCoLeadProps.createCoLeadProps({ THREE, scene: scene2, camera });
  p2.layoutProp(FRAMING, camera, {});
  assert.equal(p2.getMetrics().hasLaptopProp, false, "no models module, no 3D prop");
  assert.equal(scene2.children.filter(c => c.isPointLight).length, 1);
  p2.dispose();
  C.vrmPropModels = saved;
});

test("laptop top respects Studio masks and swap troughs; rest outputs stay reusable", async () => {
  const real = await loadThree();
  let allocations = 0;
  const THREE = { ...real, Vector3: class extends real.Vector3 { constructor(...args) { super(...args); allocations++; } },
    Quaternion: class extends real.Quaternion { constructor(...args) { super(...args); allocations++; } } };
  const { C } = loadModules();
  const scene = new THREE.Scene(), camera = makeCamera(THREE);
  const props = C.vrmCoLeadProps.createCoLeadProps({ THREE, scene, camera });
  const p = new THREE.Vector3(), q = new THREE.Quaternion();
  assert.equal(props.getPropAnchorWorld(THREE, "laptop", "top", p), null, "absent");
  props.layoutProp(FRAMING, camera, {});
  const laptop = scene.getObjectByName("ws-colead-laptop");
  assert.equal(props.isLaptopHidden(), false);
  assert.equal(props.getPropAnchorWorld(THREE, "laptop", "top", p), p);
  const lidTopLeft = laptop.localToWorld(new THREE.Vector3(-0.48, 0.346, 0.013));
  const lidTopCenter = laptop.localToWorld(new THREE.Vector3(0, 0.346, 0.013));
  assert.ok(p.x < lidTopCenter.x, "laptop#top stays on the lid's negative-X side");
  assert.ok(p.distanceTo(lidTopLeft) < 1e-9, "laptop#top uses the lid top-left anchor");
  assert.ok(p.y > laptop.localToWorld(new THREE.Vector3(0, 0.316, 0.013)).y);
  laptop.visible = false;
  assert.equal(props.getPropAnchorWorld(THREE, "laptop", "top", p), null, "Studio prop selector mask");
  laptop.visible = true;
  props.setCalibration({ laptop: { offset: [0, -2, 0] } });
  assert.equal(props.isLaptopHidden(), true);
  assert.equal(props.getPropAnchorWorld(THREE, "laptop", "top", p), null, "below-frame trough");
  props.setCalibration({ laptop: { offset: [0, 0, 0] } });
  const legacy = props.getPropRestWorld("laptop");
  const stable = props.getPropRestWorld("laptop", p, q);
  assert.deepEqual(p.toArray(), Array.from(legacy.pos));
  assert.deepEqual(q.toArray(), Array.from(legacy.quat));
  const before = allocations;
  for (let frame = 0; frame < 100; frame++) {
    assert.equal(props.getPropRestWorld("laptop", p, q), stable);
    assert.equal(props.getPropAnchorWorld(THREE, "laptop", "top", p), p);
  }
  assert.equal(allocations, before);
  assert.notEqual(props.getPropRestWorld("laptop"), legacy, "legacy callers keep fresh frames");
  props.dispose();
});
