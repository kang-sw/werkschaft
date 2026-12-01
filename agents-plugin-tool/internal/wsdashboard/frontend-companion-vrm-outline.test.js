
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const test = require("node:test");

for (const dpr of [1, 2]) test("outline normalization at DPR " + dpr, () => {
  const C = {};
  vm.runInNewContext(fs.readFileSync(__dirname + "/assets/dashboard-companion-vrm-studio.js", "utf8"),
    { window: { WsCompanion: C, devicePixelRatio: dpr } });
  function material(width, mode = "worldCoordinates") {
    let updates = 0;
    return {
      isOutline: true, outlineWidthFactor: width, outlineLightingMixFactor: 0,
      outlineColorFactor: { r: 0, g: 0, b: 0 }, visible: true,
      get outlineWidthMode() { return mode; },
      set outlineWidthMode(value) { mode = value; this.needsUpdate = true; },
      set needsUpdate(value) { if (value) updates++; },
      get updates() { return updates; }
    };
  }
  const mats = [material(.000427), material(.0008), material(.0007), material(.00001),
    material(.08), material(.0008, "none"), material(.0008, "screenCoordinates")];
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
  for (const m of mats.slice(0, 5)) {
    assert.equal(m.outlineWidthMode, "screenCoordinates");
    assert.equal(m.outlineLightingMixFactor, .8);
    assert.equal(m.outlineColorFactor.r, .04);
    assert.equal(m.updates, 1);
  }
  assert.equal(normalize().outlinesNormalized, 0);
  for (const m of mats.slice(0, 5)) assert.equal(m.updates, 1);
});
