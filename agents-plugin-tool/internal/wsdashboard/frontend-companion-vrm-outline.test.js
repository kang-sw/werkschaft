
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const test = require("node:test");

for (const dpr of [1, 1.5, 2, 3]) test("outline normalization at DPR " + dpr, () => {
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
  const stageDpr = Math.min(1.5, dpr);
  const px = m => m.outlineWidthFactor * 140 * stageDpr;
  assert.equal(px(mats[0]), 1.1);
  assert.equal(px(mats[1]), 1.5);
  assert.ok(px(mats[0]) >= 1.1 && px(mats[1]) >= 1.5, "HiDPI outlines stay above the 1.0px dropout floor at capped stage DPR");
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

function normalizeWith({ windowDpr, maxStageDpr, rendererDpr }) {
  const C = maxStageDpr === undefined ? {} : { MAX_STAGE_DPR: maxStageDpr };
  vm.runInNewContext(fs.readFileSync(__dirname + "/assets/dashboard-companion-vrm-studio.js", "utf8"),
    { window: { WsCompanion: C, devicePixelRatio: windowDpr } });
  const minMat = { isOutline: true, outlineWidthFactor: 0.00001, outlineWidthMode: "worldCoordinates", visible: true };
  const maxMat = { isOutline: true, outlineWidthFactor: 0.08, outlineWidthMode: "worldCoordinates", visible: true };
  const root = { traverse(fn) { fn({ material: [minMat, maxMat] }); } };
  const renderer = rendererDpr === undefined ? null : { getPixelRatio: () => rendererDpr };
  C.vrmStudio.normalizeDockedVrmMaterials({}, root, renderer);
  return { minMat, maxMat };
}

test("outline normalization follows a capped companion-stage renderer pixel ratio of 1.5 on a DPR-3 window", () => {
  const { minMat, maxMat } = normalizeWith({ windowDpr: 3, maxStageDpr: 1.5, rendererDpr: 1.5 });
  assert.equal(minMat.outlineWidthFactor * 140 * 1.5, 1.1);
  assert.equal(maxMat.outlineWidthFactor * 140 * 1.5, 1.5);
});

test("outline normalization honors an explicit DPR-2 renderer pixel ratio", () => {
  const { minMat, maxMat } = normalizeWith({ windowDpr: 2, maxStageDpr: 1.5, rendererDpr: 2 });
  assert.equal(minMat.outlineWidthFactor * 140 * 2, 1.1);
  assert.equal(maxMat.outlineWidthFactor * 140 * 2, 1.5);
  assert.equal(minMat.outlineWidthFactor, 1.1 / (140 * 2), "the renderer ratio, not the window DPR, sizes the outline");
});

test("outline normalization reads C.MAX_STAGE_DPR as the fallback when the renderer reports no pixel ratio", () => {
  for (const cap of [1.25, 1.5]) {
    const { minMat, maxMat } = normalizeWith({ windowDpr: 3, maxStageDpr: cap, rendererDpr: NaN });
    assert.equal(minMat.outlineWidthFactor, 1.1 / (140 * cap), `cap ${cap}: min width uses the explicit cap`);
    assert.equal(maxMat.outlineWidthFactor, 1.5 / (140 * cap), `cap ${cap}: max width uses the explicit cap`);
  }
  const at125 = normalizeWith({ windowDpr: 3, maxStageDpr: 1.25, rendererDpr: NaN }).minMat.outlineWidthFactor;
  const at15 = normalizeWith({ windowDpr: 3, maxStageDpr: 1.5, rendererDpr: NaN }).minMat.outlineWidthFactor;
  assert.notEqual(at125, at15, "a custom MAX_STAGE_DPR changes the result instead of a hardcoded 1.5");
});

test("outline normalization without MAX_STAGE_DPR falls back to a 1.5 cap on a DPR-3 window", () => {
  const { minMat } = normalizeWith({ windowDpr: 3, maxStageDpr: undefined, rendererDpr: undefined });
  assert.equal(minMat.outlineWidthFactor, 1.1 / (140 * 1.5));
});
