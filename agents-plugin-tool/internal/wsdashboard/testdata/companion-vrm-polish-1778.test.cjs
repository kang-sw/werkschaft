const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { pathToFileURL } = require("node:url");
const { readAssetSource } = require("./asset-source.cjs");

// (1778) visual polish: phone_hold off-hand clearance, grounded desk phone, and
// livelier typing/working shoulders + head, all bounded and jitter-free.

const DEG = Math.PI / 180;
const ASSETS = path.join(__dirname, "..", "assets");
const MODULES = ["vrm-fx", "vrm-studio", "vrm-motion", "vrm-actuators", "vrm-props-paint", "vrm-props-stickers", "vrm-props-models", "vrm-props-math", "vrm-props", "vrm-variants", "vrm-pose-beats", "vrm-pose", "vrm-colead"];

function loadModules(names = MODULES) {
  const win = { WsCompanion: {} };
  const globals = { window: win, performance: { now: () => 0 } };
  globals.document = {
    createElement: () => ({
      width: 0, height: 0,
      getContext(kind) {
        // Only the 128-pixel contact shadow needs a texture in this fixture.
        if (kind !== "2d" || this.width !== 128 || this.height !== 128) return null;
        const gradient = () => ({ addColorStop() {} });
        return {
          createLinearGradient: gradient, createRadialGradient: gradient,
          fillRect() {}, beginPath() {}, fill() {}, quadraticCurveTo() {}
        };
      }
    })
  };
  globals.Path2D = class { constructor(d) { this.d = d; } };
  const ctx = vm.createContext(globals);
  for (const name of names) {
    const file = `dashboard-companion-${name}.js`;
    vm.runInContext(readAssetSource("wsdashboard", file), ctx, { filename: file });
  }
  return win.WsCompanion;
}

const num = a => Array.from(a, v => v + 0);











test("module size budgets hold", () => {
  const pose = fs.statSync(path.join(ASSETS, "dashboard-companion-vrm-pose.js")).size;
  const props = fs.statSync(path.join(ASSETS, "dashboard-companion-vrm-props.js")).size;
  assert.ok(pose < 40960, `pose ${pose} B < 40960`);
  assert.ok(props <= 49152, `props ${props} B <= 49152`);
});
