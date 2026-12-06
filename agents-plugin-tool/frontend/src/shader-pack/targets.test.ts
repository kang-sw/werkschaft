import assert from "node:assert/strict";
import test from "node:test";
import { createTargetSet, planTargets, TARGET_BUDGET_BYTES } from "./targets.ts";
import type { TargetPlanOptions } from "./targets.ts";
import type { ShaderPackManifest, TargetSpec } from "./manifest-types.ts";
import { estimateLensWaterBytes } from "./sim/lens-water-gl.ts";
import { recordingGL } from "./testing/recording-gl.ts";

function manifest(targets: Record<string, TargetSpec>): ShaderPackManifest {
  return { schema: "ws-shader-pack/v1", id: "test", name: "Test", slots: ["gallery"], passes: [], targets };
}
const options: TargetPlanOptions = { width: 1500, height: 1400, quality: "low", floatColorSupported: true };

test("context loss drops target handles with zero GL calls and rebuild keeps the allocation plan", () => {
  const r = recordingGL(), set = createTargetSet(r.gl, planTargets(manifest({ scene: { size: "full" } }), options));
  const plan = set.plan; r.reset(); set.onContextLost();
  assert.equal(r.calls.length, 0); assert.equal(set.targets.size, 0); assert.equal(set.plan, plan);
  set.rebuild(); assert.equal(set.targets.size, 1); assert.equal(r.calls.filter(c => c.name.startsWith("delete")).length, 0);
  set.dispose();
});

test("2.1M-pixel midwater scene includes color mips, depth and sim; low selects half", () => {
  const m = manifest({ scene: { size: "full", depth: true, mipmap: "lensWet" } });
  const high = planTargets(m, { ...options, quality: "high", simBytes: estimateLensWaterBytes });
  assert.equal(high.scale, "full");
  assert.equal(high.viewportBytes, 19_600_000); // 2.1M * (4 * 4/3 + 4)
  assert.equal(high.simBytes, 3_915_776); // 512 * 478 * 8 * 2
  assert.equal(high.bytes, 23_515_776);
  const low = planTargets(m, { ...options, simBytes: estimateLensWaterBytes });
  assert.equal(low.scale, "half");
  assert.equal(low.bytes, 7_000_000); // 4.9M color+depth plus 2.1M sim
  assert.equal(low.simWidth, 750); assert.equal(low.simHeight, 700);
  assert.equal(low.overBudget, false); assert.equal(low.refused, undefined);
  assert.equal(TARGET_BUDGET_BYTES.low, 16_777_216);
});

test("planner tries full, half, quarter before refusing, with pair and format costs", () => {
  const m = manifest({ scene: { size: "full", format: "rgba16f", depth: true, pingPong: true, mipmap: true } });
  const p = planTargets(m, { ...options, width: 2000, height: 2000 });
  assert.equal(p.scale, "quarter");
  assert.equal(p.bytes, 7_333_334); // ceil(250k*(8*4/3+4)) * 2
  assert.equal(p.targets[0]!.width, 500);
  const small = planTargets(manifest({ a: { size: "half" }, b: { size: "quarter", format: "r16f" } }), { ...options, width: 400, height: 200 });
  assert.equal(small.bytes, 200 * 100 * 4 + 100 * 50 * 2);
});

test("fixed overflow refuses at load with breakdown; running governor plan stays inspectable", () => {
  const m = manifest({ lut: { size: [4096, 4096], format: "rgba16f" } });
  const p = planTargets(m, options);
  assert.equal(p.scale, "quarter"); assert.equal(p.fixedBytes, 134_217_728);
  assert.match(p.refused!, /fixed 134217728 \+ sim 0 \+ viewport 0/);
  assert.match(p.refused!, /budget 16777216/);
  const recording = recordingGL();
  assert.throws(() => createTargetSet(recording.gl, p), /VRAM/);
  assert.equal(recording.calls.filter(c => c.name === "createTexture").length, 0);
  const running = planTargets(m, { ...options, running: true });
  assert.equal(running.overBudget, true); assert.equal(running.refused, undefined);
  // Fixed targets can fit by themselves yet be pushed over by quarter viewport allocations.
  const near = planTargets(manifest({ lut: { size: [2048, 2047] }, scene: { size: "full" } }), options);
  assert.equal(near.overBudget, true); assert.ok(near.fixedBytes < near.budget);
});

test("float fallback replans RGBA16F and R16F as RGBA8 on missing extension or incomplete FBO", () => {
  const m = manifest({ a: { size: [64, 32], format: "rgba16f" }, b: { size: [64, 32], format: "r16f" } });
  assert.equal(planTargets(m, options).bytes, 64 * 32 * 10);
  for (const flags of [{ float: false }, { rejectHalf: true }]) {
    const r = recordingGL(flags), set = createTargetSet(r.gl, planTargets(m, options));
    assert.equal(set.targets.get("a")!.current.format, "rgba8");
    assert.equal(set.targets.get("b")!.current.format, "rgba8");
    assert.equal(set.bytes, 64 * 32 * 8);
    assert.ok(r.calls.some(c => c.name === "texImage2D" && c.args[2] === r.gl.RGBA8));
    set.dispose();
    assert.equal(r.calls.filter(c => c.name === "deleteTexture").length, r.calls.filter(c => c.name === "createTexture").length);
  }
});

test("resize touches viewport targets only; fixed textures and depth buffers stay untouched", () => {
  const r = recordingGL(), gl = r.gl;
  const set = createTargetSet(gl, planTargets(manifest({ scene: { size: "full", depth: true }, lut: { size: [64, 32], depth: true } }), options));
  const lut = set.targets.get("lut")!, scene = set.targets.get("scene")!;
  const fixed = lut.current;
  r.reset(); set.resize(800, 600);
  assert.equal(set.targets.get("lut"), lut); assert.equal(lut.current, fixed);
  assert.equal(set.targets.get("scene")!.current.width, 800);
  assert.equal(r.calls.filter(c => c.name === "texImage2D").length, 1);
  assert.equal(r.calls.filter(c => c.name === "renderbufferStorage").length, 1);
  assert.ok(!r.calls.some(c => ["bindTexture", "deleteTexture"].includes(c.name) && c.args.includes(fixed.texture)));
  assert.ok(!r.calls.some(c => c.name === "deleteRenderbuffer" && c.args.includes(fixed.depth)));
  assert.ok(r.calls.some(c => c.name === "deleteTexture" && c.args[0] === scene.current.texture));
  r.reset(); set.resize(800, 600); assert.equal(r.calls.filter(c => c.name === "texImage2D").length, 0);
  const restored = recordingGL(); set.rebuild(restored.gl);
  assert.notEqual(set.targets.get("lut")!.current, fixed);
  assert.equal(restored.calls.filter(c => c.name === "texImage2D").length, 2);
  assert.equal(restored.calls.filter(c => c.name.startsWith("delete")).length, 0);
  set.dispose(); set.dispose();
  assert.equal(restored.calls.filter(c => c.name === "deleteTexture").length, 2);
});

test("ping-pong swap and mipmap transition calls; writes regenerate only while enabled", () => {
  const r = recordingGL(), gl = r.gl;
  const set = createTargetSet(gl, planTargets(manifest({ water: { size: "half", pingPong: true, mipmap: "wet", filter: "nearest", wrap: "repeat" } }), options));
  const t = set.targets.get("water")!, a = t.current, b = t.previous;
  t.swap(); assert.equal(t.current, b); assert.equal(t.previous, a); t.swap(); assert.equal(t.current, a);
  assert.ok(r.calls.some(c => c.name === "texParameteri" && c.args[1] === gl.TEXTURE_WRAP_S && c.args[2] === gl.REPEAT));
  r.reset(); t.setMipmap(false); t.regenerateMipmap(); assert.equal(r.calls.length, 0);
  t.setMipmap(true);
  assert.equal(r.calls.filter(c => c.name === "generateMipmap").length, 2);
  assert.equal(r.calls.filter(c => c.name === "texParameteri").length, 2);
  assert.ok(r.calls.some(c => c.name === "texParameteri" && c.args[2] === gl.NEAREST_MIPMAP_NEAREST));
  r.reset(); t.setMipmap(true); assert.equal(r.calls.length, 0);
  t.regenerateMipmap(); assert.equal(r.calls.filter(c => c.name === "generateMipmap").length, 1);
  r.reset(); t.setMipmap(false); t.setMipmap(false); t.regenerateMipmap();
  assert.equal(r.calls.filter(c => c.name === "generateMipmap").length, 0);
  assert.equal(r.calls.filter(c => c.name === "texParameteri").length, 2);
  set.dispose();
});

test("over-budget running reconfiguration keeps existing target handles and stats", () => {
  const r = recordingGL();
  const m = manifest({ scene: { size: "full" } }), set = createTargetSet(r.gl, planTargets(m, options));
  const scene = set.targets.get("scene"), bytes = set.bytes;
  const next = planTargets(m, { ...options, width: 20000, height: 20000, running: true });
  r.reset(); assert.equal(set.reconfigure(next), next);
  assert.equal(set.targets.get("scene"), scene); assert.equal(set.bytes, bytes); assert.equal(r.calls.length, 0);
  set.dispose();
});

test("resize float fallback budgets retained fixed float targets at their actual format", () => {
  const r = recordingGL();
  const m = manifest({ lut: { size: [1024, 1024], format: "rgba16f" }, field: { size: "full", format: "r16f" } });
  const set = createTargetSet(r.gl, planTargets(m, { ...options, width: 2000, height: 2000 }));
  const fixed = set.targets.get("lut")!;
  r.options.rejectHalf = true; r.reset(); set.resize(2100, 2100);
  assert.equal(set.plan.scale, "half"); assert.equal(set.targets.get("lut"), fixed);
  assert.equal(set.targets.get("field")!.current.format, "rgba8");
  assert.equal(set.plan.targets.find(t => t.name === "lut")!.format, "rgba16f");
  assert.equal(set.bytes, 8_388_608 + 4_410_000);
  assert.ok(!r.calls.some(c => c.name === "deleteTexture" && c.args[0] === fixed.current.texture));
  set.dispose();
});
