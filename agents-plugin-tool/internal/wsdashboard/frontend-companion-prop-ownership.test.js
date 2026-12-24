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

test("clip prop ownership preserves phone/laptop placement while telemetry stays live", async () => {
  const THREE = await loadThree();
  const { C } = loadModules();
  const scene = new THREE.Scene(), camera = makeCamera(THREE);
  const props = C.vrmCoLeadProps.createCoLeadProps({ THREE, scene, camera });
  props.layoutProp(FRAMING, camera, { accentHex: "#5b9eff" });
  const laptop = scene.getObjectByName("ws-colead-laptop"), phone = scene.getObjectByName("ws-colead-phone");
  for (const object of [phone, laptop]) {
    object.userData.wsClipOwned = true;
    object.position.set(4, 5, 6); object.rotation.set(.3, .4, .5); object.scale.setScalar(.7);
  }
  phone.visible = false;
  const snapshot = object => [object.position.toArray(), object.quaternion.toArray(), object.scale.toArray()];
  const before = [snapshot(phone), snapshot(laptop)];
  const screen = phone.getObjectByName("ws-colead-phone-screen");
  const intensity = screen.material.emissiveIntensity;
  for (let i = 0; i < 8; i++) {
    frame(props, { targetPhoneGlow: 1, accentHex: "#ff0000" });
    props.syncPhoneToHand(new THREE.Vector3(8, 9, 10), 1);
    props.offsetHeldPhone(2);
  }
  assert.deepEqual([snapshot(phone), snapshot(laptop)], before);
  assert.equal(phone.visible, false, "explicit hidden prop stays hidden");
  assert.notEqual(screen.material.emissiveIntensity, intensity, "additive screen glow updates");
  for (const object of [phone, laptop]) object.userData.wsClipOwned = false;
  frame(props);
  assert.notDeepEqual(snapshot(phone), before[0]); assert.notDeepEqual(snapshot(laptop), before[1]);
  props.dispose();
});
