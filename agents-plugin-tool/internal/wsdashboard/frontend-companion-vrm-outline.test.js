
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const test = require("node:test");

for (const dpr of [1, 2]) test("outline normalization at DPR " + dpr, () => {
  const C = {};
  vm.runInNewContext(fs.readFileSync(__dirname + "/assets/dashboard-companion-vrm-studio.js", "utf8"),
    { window: { WsCompanion: C, devicePixelRatio: dpr } });
  function material(width, mode = "worldCoordinates", extra = {}) {
    let updates = 0;
    return {
      isOutline: true, outlineWidthFactor: width, outlineLightingMixFactor: 0,
      outlineColorFactor: { r: 0, g: 0, b: 0 }, visible: true, ...extra,
      get outlineWidthMode() { return mode; },
      set outlineWidthMode(value) { mode = value; this.needsUpdate = true; },
      set needsUpdate(value) { if (value) updates++; },
      get updates() { return updates; }
    };
  }
  const mats = [material(.000427), material(.0008), material(.0007), material(.00001),
    material(.08), material(.0008, "none"), material(.0008, "screenCoordinates"),
    material(NaN, "worldCoordinates", { visible: false }),
    material(.0008, "worldCoordinates", { visible: false, outlineLightingMixFactor: .95, outlineColorFactor: { r: .5, g: .4, b: .3 } })];
  const root = { traverse(fn) { for (const m of mats) fn({ material: [m, m] }); } };
  const normalize = () => C.vrmStudio.normalizeDockedVrmMaterials({}, root, null);
  normalize();
  const px = m => m.outlineWidthFactor * 140 * dpr;
  assert.equal(px(mats[0]), 1.1);
  assert.equal(px(mats[1]), 1.5);
  assert.ok(Math.abs(px(mats[2]) / px(mats[1]) - .0007 / .0008) < 1e-10);
  assert.equal(px(mats[3]), 1.1);
  assert.equal(px(mats[4]), 1.5);
  assert.equal(mats[5].outlineWidthMode, "none");
  assert.equal(mats[5].outlineWidthFactor, .0008);
  assert.equal(mats[5].outlineLightingMixFactor, 0);
  assert.equal(mats[5].updates, 0);
  assert.equal(mats[6].updates, 0);
  assert.equal(px(mats[7]), 1.5, "a NaN authored width falls back to the 1.5px ratio");
  assert.equal(px(mats[8]), 1.5);
  const active = [...mats.slice(0, 5), mats[7], mats[8]];
  for (const m of active) {
    assert.equal(m.outlineWidthMode, "screenCoordinates");
    assert.equal(m.visible, true, "hidden outlines are restored");
    assert.equal(m.updates, 1);
  }
  for (const m of [...mats.slice(0, 5), mats[7]]) {
    assert.equal(m.outlineLightingMixFactor, .8);
    assert.deepEqual({ ...m.outlineColorFactor }, { r: .04, g: .03, b: .025 }, "near-black channels hit their per-channel floors");
  }
  assert.equal(mats[8].outlineLightingMixFactor, .95, "a higher authored lighting mix is kept");
  assert.deepEqual({ ...mats[8].outlineColorFactor }, { r: .5, g: .4, b: .3 }, "bright channels are untouched");
  assert.equal(mats[5].visible, true);
  assert.equal(mats[5].outlineColorFactor.g, 0, "outlineWidthMode none keeps its authored color");
  assert.equal(normalize().outlinesNormalized, 0);
  for (const m of active) assert.equal(m.updates, 1);
});
