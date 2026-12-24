const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const test = require("node:test");
const { readAssetSource } = require("./testdata/asset-source.cjs");

function loadStudio(dpr = 1) {
  const C = {};
  vm.runInNewContext(
    readAssetSource("wsdashboard", "dashboard-companion-vrm-studio.js"),
    { window: { WsCompanion: C, devicePixelRatio: dpr } }
  );
  return C.vrmStudio;
}

function makeOutlineMaterial(width, mode = "worldCoordinates", extra = {}) {
  let updates = 0;
  return {
    isOutline: true,
    outlineWidthFactor: width,
    outlineLightingMixFactor: 0,
    outlineColorFactor: { r: 0.0612, g: 0.0086, b: 0.0144 },
    visible: true,
    ...extra,
    get outlineWidthMode() { return mode; },
    set outlineWidthMode(value) { mode = value; this.needsUpdate = true; },
    set needsUpdate(value) { if (value) updates++; },
    get updates() { return updates; }
  };
}

for (const dpr of [1, 1.5, 2]) {
  test("authored outline preservation across DPR " + dpr, () => {
    const S = loadStudio(dpr);
    const mats = [
      makeOutlineMaterial(0.0008, "worldCoordinates"),
      makeOutlineMaterial(0.000427, "worldCoordinates"),
      makeOutlineMaterial(0.0007, "worldCoordinates", {
        outlineLightingMixFactor: 0.35,
        outlineColorFactor: { r: 0, g: 0, b: 0 }
      }),
      makeOutlineMaterial(0.02, "worldCoordinates", {
        visible: false,
        outlineLightingMixFactor: 0.95,
        outlineColorFactor: { r: 0.5, g: 0.4, b: 0.3 }
      }),
      makeOutlineMaterial(0.003, "screenCoordinates", {
        outlineLightingMixFactor: 0,
        outlineColorFactor: { r: 0.02, g: 0.01, b: 0.015 }
      }),
      makeOutlineMaterial(0.0008, "none", {
        visible: false,
        outlineLightingMixFactor: 0,
        outlineColorFactor: { r: 0, g: 0, b: 0 }
      })
    ];
    const root = { traverse(fn) { for (const m of mats) fn({ material: [m, m] }); } };
    const renderer = { getPixelRatio: () => dpr };

    const first = S.normalizeDockedVrmMaterials({}, root, renderer);
    assert.equal(first.outlinesNormalized, 5);

    // Hana-style authored worldCoordinates outline: 0.0008, lightingMix 0, deep burgundy ink.
    assert.equal(mats[0].outlineWidthMode, "worldCoordinates");
    assert.equal(mats[0].outlineWidthFactor, 0.0008);
    assert.equal(mats[0].outlineLightingMixFactor, 0);
    assert.deepEqual({ ...mats[0].outlineColorFactor }, { r: 0.0612, g: 0.0086, b: 0.0144 });
    assert.equal(mats[0].updates, 0);

    // Other valid worldCoordinates widths, zero/intermediate lightingMix, and pure black ink stay intact.
    assert.equal(mats[1].outlineWidthMode, "worldCoordinates");
    assert.equal(mats[1].outlineWidthFactor, 0.000427);
    assert.equal(mats[2].outlineWidthMode, "worldCoordinates");
    assert.equal(mats[2].outlineWidthFactor, 0.0007);
    assert.equal(mats[2].outlineLightingMixFactor, 0.35);
    assert.deepEqual({ ...mats[2].outlineColorFactor }, { r: 0, g: 0, b: 0 });

    // Hidden active outline is restored without diluting width, lightingMix, or color.
    assert.equal(mats[3].visible, true);
    assert.equal(mats[3].outlineWidthFactor, 0.02);
    assert.equal(mats[3].outlineLightingMixFactor, 0.95);
    assert.deepEqual({ ...mats[3].outlineColorFactor }, { r: 0.5, g: 0.4, b: 0.3 });

    // Authored screenCoordinates outlines are also preserved intact.
    assert.equal(mats[4].outlineWidthMode, "screenCoordinates");
    assert.equal(mats[4].outlineWidthFactor, 0.003);
    assert.equal(mats[4].outlineLightingMixFactor, 0);
    assert.deepEqual({ ...mats[4].outlineColorFactor }, { r: 0.02, g: 0.01, b: 0.015 });
    assert.equal(mats[4].updates, 0);

    // outlineWidthMode "none" is left completely untouched.
    assert.equal(mats[5].outlineWidthMode, "none");
    assert.equal(mats[5].outlineWidthFactor, 0.0008);
    assert.equal(mats[5].visible, false);
    assert.equal(mats[5].updates, 0);

    // Idempotent across repeated calls.
    assert.equal(S.normalizeDockedVrmMaterials({}, root, renderer).outlinesNormalized, 0);
  });
}

test("outline normalization safety guard clamps NaN, negative, and extreme widths without altering mode or color", () => {
  const S = loadStudio(1.5);
  const mats = [
    makeOutlineMaterial(NaN, "worldCoordinates"),
    makeOutlineMaterial(-0.002, "worldCoordinates"),
    makeOutlineMaterial(0.08, "worldCoordinates"),
    makeOutlineMaterial(NaN, "screenCoordinates"),
    makeOutlineMaterial(0.25, "screenCoordinates")
  ];
  const root = { traverse(fn) { fn({ material: mats }); } };
  const stats = S.normalizeDockedVrmMaterials({}, root, null);
  assert.equal(stats.outlinesNormalized, 5);

  assert.equal(mats[0].outlineWidthMode, "worldCoordinates");
  assert.equal(mats[0].outlineWidthFactor, 0.0008);
  assert.equal(mats[1].outlineWidthMode, "worldCoordinates");
  assert.equal(mats[1].outlineWidthFactor, 0.0008);
  assert.equal(mats[2].outlineWidthMode, "worldCoordinates");
  assert.equal(mats[2].outlineWidthFactor, 0.02);
  assert.equal(mats[3].outlineWidthMode, "screenCoordinates");
  assert.equal(mats[3].outlineWidthFactor, 0.005);
  assert.equal(mats[4].outlineWidthMode, "screenCoordinates");
  assert.equal(mats[4].outlineWidthFactor, 0.05);

  for (const m of mats) {
    assert.equal(m.outlineLightingMixFactor, 0);
    assert.deepEqual({ ...m.outlineColorFactor }, { r: 0.0612, g: 0.0086, b: 0.0144 });
    assert.equal(m.visible, true);
    assert.equal(m.updates, 0);
  }
});
