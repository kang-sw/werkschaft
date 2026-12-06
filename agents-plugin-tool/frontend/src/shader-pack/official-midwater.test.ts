import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import test from "node:test";
import type { ShaderPackSource } from "./contract-types.ts";
import type { ShaderPackSkyHost } from "./engine-types.ts";
import type { MeshGeometryFile, MeshInstanceFile, ShaderPackManifest } from "./manifest-types.ts";
import { createShaderPackEngine } from "./engine.ts";
import { resolveShader } from "./glsl-include.ts";
import type { ShaderProgramIncludes } from "./glsl-include.ts";
import { validateShaderPack } from "./validate.ts";
import { fakeSky, hostFrame } from "./testing/engine-fixtures.ts";
import { recordingGL } from "./testing/recording-gl.ts";
// @ts-expect-error The independent ESM geometry/shader reference has no declarations.
import { fishGeometry, BREACH_SCENE_FRAG, FISH_VERT, FISH_FRAG, BREACH_OCCLUDER_FRAG, BREACH_UNIFORMS } from "../../../../ai-docs/assets/mockups/261206/midwater-breach/midwater-breach-shader.js";
// @ts-expect-error The independent ESM shader reference has no declarations.
import { BREACH_LENS_FRAG } from "../../../../ai-docs/assets/mockups/261206/midwater-breach/midwater-breach-lens.js";
// @ts-expect-error The independent ESM camera reference has no declarations.
import { camYFromElevation, cameraFor } from "../../../../ai-docs/assets/mockups/261206/midwater-breach/midwater-breach-state.js";

const root = new URL("../../../internal/wsdashboard/assets/scenery-packs/official/midwater/", import.meta.url);
const text = Object.fromEntries(readdirSync(root).map(name => [name, readFileSync(new URL(name, root), "utf8")]));
const manifestText = text["shader-pack.json"]!;
const manifest = JSON.parse(manifestText) as ShaderPackManifest;
const packText = { ...text };
delete packText["shader-pack.json"];
const source: ShaderPackSource = {
  id: "midwater", layer: "official", rev: "official-test", manifest, manifestText, text: packText, images: {},
};

test("official midwater validates and every drawing program resolves the intended stage chunks", () => {
  const result = validateShaderPack({ manifestText, files: Object.entries(text).map(([name, value]) =>
    ({ name, text: value, size: Buffer.byteLength(value) })) });
  assert.equal(result.ok, true, JSON.stringify(result.issues));
  assert.equal(manifest.passes.length, 7);
  assert.equal(Object.keys(manifest.targets!).length + 2, 3);
  for (const pass of manifest.passes) {
    if (!("frag" in pass)) continue;
    const program: ShaderProgramIncludes = {};
    if (pass.vert) {
      const vert = resolveShader(pass.vert, text, { stage: "vertex", program });
      assert.ok("source" in vert, JSON.stringify(vert));
      assert.equal(vert.stageCompat, "common");
      assert.doesNotMatch(vert.source, /gl_FragCoord/);
    }
    const frag = resolveShader(pass.frag, text, { stage: "fragment", program });
    assert.ok("source" in frag, JSON.stringify(frag));
    assert.equal(frag.stageCompat, ["world", "fish"].includes(pass.id) ? "terrestrial" : "common");
    assert.equal((frag.source.match(/#version/g) ?? []).length, 1);
    assert.doesNotMatch(frag.source, /#include|uniform vec4 uCam/);
    assert.match(frag.source, /#define uCam bwCamera\(\)/);
  }
});

test("official midwater retains the reference shader bodies after camera/include substitution", () => {
  const shaders: Record<string, string> = {
    "world.frag.glsl": BREACH_SCENE_FRAG, "fish.vert.glsl": FISH_VERT, "fish.frag.glsl": FISH_FRAG,
    "occluder.frag.glsl": BREACH_OCCLUDER_FRAG, "lens.frag.glsl": BREACH_LENS_FRAG,
  };
  const normalize = (value: string) => value.replace(/\/\*[\s\S]*?\*\/|\/\/[^\n]*/g, "").replace(/\s+/g, "");
  for (const [file, reference] of Object.entries(shaders)) {
    const resolved = resolveShader(file, text, { stage: file.includes(".vert.") ? "vertex" : "fragment" });
    assert.ok("source" in resolved);
    const lines = resolved.source.split("\n");
    const body = lines.filter((_, i) => !resolved.lineMap[i + 1]!.file.startsWith("<")).join("\n");
    const start = reference.indexOf(BREACH_UNIFORMS);
    assert.ok(start >= 0);
    const expected = reference.slice(start).replace(BREACH_UNIFORMS, text["camera.glsl"]!);
    assert.equal(normalize(body), normalize(expected), file);
  }
});

test("official fish JSON keeps nine decimal places within 5e-10 of the reference geometry", () => {
  const fish = fishGeometry() as { vertices: Float32Array; indices: Uint16Array; instances: Float32Array };
  const geometry = JSON.parse(text["fish-geometry.json"]!) as MeshGeometryFile;
  const instances = JSON.parse(text["fish-instances.json"]!) as MeshInstanceFile;
  assert.deepEqual(geometry.widths, [3]); assert.deepEqual(instances.widths, [4]);
  assert.equal(geometry.data.length / 3, 80); assert.equal(instances.data.length / 4, 53);
  assert.deepEqual(geometry.indices, [...fish.indices]);
  for (const [actual, expected] of [[geometry.data, fish.vertices], [instances.data, fish.instances]] as const) {
    assert.equal(actual.length, expected.length);
    const delta = Math.max(...actual.map((v, i) => Math.abs(v - expected[i]!)));
    assert.ok(delta <= 5e-10, "max absolute JSON delta: " + delta);
  }
  assert.deepEqual(new Float32Array(instances.data), fish.instances);
  const uploaded = new Float32Array(geometry.data);
  assert.ok(Math.max(...uploaded.map((v, i) => Math.abs(v - fish.vertices[i]!))) < 4e-17);
});

test("official midwater renders dry/wet poses with reference fish, occluder and precipitation gates", async () => {
  const r = recordingGL(), fake = fakeSky();
  // The stage binder consumes weather fields beyond the generic env ABI.
  Object.assign(fake.env, { fogColor: [0.4, 0.5, 0.6], fogDensity: 0.002,
    snowCover: 0, overcast: 0.3, seasonTint: [1, 1, 1], season: "summer" });
  let precip = false, busy = false;
  const sky: ShaderPackSkyHost = { ...fake.sky,
    precipitationActive: () => precip, busy: () => busy,
    drawPrecipitation(view, options) {
      // The engine must restore color after the depth-only occluder.
      const color = r.calls.filter(c => c.name === "colorMask").at(-1)!;
      assert.deepEqual(color.args, [true, true, true, true]);
      return precip && fake.sky.drawPrecipitation(view, options);
    },
  };
  const engine = createShaderPackEngine(r.gl, { slot: "companionStage", sky, now: () => 0 });
  try {
    assert.equal((await engine.setShaderPack(source)).ok, true);
    const frame = hostFrame();
    // Warm dimensions before measuring sim GL. Allocation happens on load/resize only.
    engine.render(frame);
    for (const elevation of [0, 0.06, 0.18, 0.28, 0.6]) for (const on of [false, true]) {
      precip = on;
      engine.pose({ elevation, time: 42 }); r.reset(); fake.calls.length = 0;
      assert.equal(engine.render(frame), true);
      const y = camYFromElevation(elevation);
      const occluder = on && y > -0.75 && y < 0.9;
      const rain = on && y > -0.75;
      assert.equal(r.calls.filter(c => c.name === "drawElementsInstanced").length, Number(y < 0.9));
      assert.equal(r.calls.filter(c => c.name === "colorMask" && c.args.every(v => v === false)).length, Number(occluder));
      const draws = fake.calls.filter(c => c.name === "precip");
      assert.equal(draws.length, Number(rain));
      if (rain) {
        const options = draws[0]!.value as { camera: number[]; lens: number[]; depth: boolean };
        assert.deepEqual(options.camera, [0, Math.max(0.4, y), 0]);
        assert.deepEqual(options.lens, [cameraFor(y)[2], 0.15, 90]);
        assert.equal(options.depth, true);
      }
      assert.equal(engine.stats().simPasses, 0); assert.equal(engine.stats().waterUploads, 0);
      assert.equal(r.calls.filter(c => c.name === "bufferSubData" || c.name === "drawArraysInstanced").length, 0);
      assert.equal(r.calls.filter(c => c.name === "generateMipmap").length, 0);
      // World, fish and lens; plus the occluder; sim and sky have no dry GL draws.
      assert.equal(engine.stats().drawCalls, 2 + Number(y < 0.9) + Number(occluder) + Number(rain));
      assert.equal(engine.cadence()!.fps, on ? 30 : 6);
    }
    precip = false;
    for (const emergeAge of [0.4, 1.5, 3.5]) {
      engine.pose({ elevation: 0.6, emergeAge, time: 42 }); r.reset();
      engine.render(frame);
      assert.ok(engine.stats().simPasses > 0); assert.ok(engine.stats().waterUploads > 0);
      assert.ok(r.calls.some(c => c.name === "bufferSubData"));
      assert.ok(r.calls.some(c => c.name === "generateMipmap"));
      assert.equal(engine.cadence()!.fps, 30);
      // A held wet frame still regenerates the live scene's mipmaps.
      r.reset(); engine.render(frame);
      assert.equal(r.calls.filter(c => c.name === "generateMipmap").length, 1);
    }
    engine.pose({ elevation: 0, plungeAge: 0.3, time: 42 }); r.reset(); engine.render(frame);
    assert.equal(engine.stats().simPasses, 0); assert.equal(engine.stats().waterUploads, 0);
    assert.equal(r.calls.filter(c => c.name === "generateMipmap").length, 0);
    assert.equal(engine.cadence()!.fps, 30);
    assert.ok(r.calls.some(c => c.name === "texParameteri" && c.args[1] === r.gl.TEXTURE_MIN_FILTER && c.args[2] === r.gl.LINEAR));
    engine.pose({ elevation: 0.6, time: 42 }); r.reset(); engine.render(frame);
    assert.equal(engine.cadence()!.fps, 6);
    assert.equal(engine.stats().simPasses, 0);
    assert.equal(r.calls.filter(c => c.name === "generateMipmap").length, 0);
    busy = true; engine.render(frame); assert.equal(engine.cadence()!.fps, 30);
  } finally { engine.dispose(); }
});
