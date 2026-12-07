import assert from "node:assert/strict";
import test from "node:test";
import { createShaderPackEngine, shaderPackEngineInternals } from "./engine.ts";
import { recordingGL } from "./testing/recording-gl.ts";
import type { RecordingGL } from "./testing/recording-gl.ts";
import { fakeSky, hostFrame, midwater, pack } from "./testing/engine-fixtures.ts";
import type { ShaderPackEngineEvent } from "./engine-types.ts";
import type { ShaderPackSource } from "./contract-types.ts";

const count = (r: RecordingGL, name: string) => r.calls.filter(c => c.name === name).length;
const lastProgram = (r: RecordingGL) => r.calls.filter(c => c.name === "useProgram").at(-1)?.args[0];
function reload(source: ShaderPackSource, patch: Record<string, string> = {}): ShaderPackSource {
  return { ...source, rev: source.rev + "-next", text: { ...source.text, ...patch } };
}

test("empty, false when, lost, disposed and quarantined renders make zero GL calls", async () => {
  const r = recordingGL(), engine = createShaderPackEngine(r.gl, { slot: "gallery" });
  const f = hostFrame(); r.reset(); assert.equal(engine.render(f), false); assert.deepEqual(r.calls, []);
  const source = pack({ passes: [{ id: "out", type: "composite", frag: "out.glsl", lifecycle: { when: "width < 0" } }] });
  assert.equal((await engine.setShaderPack(source)).ok, true);
  engine.render(f); r.reset(); engine.render(f); assert.deepEqual(r.calls, []);
  shaderPackEngineInternals(engine).quarantine("slow-frames");
  r.reset(); assert.equal(engine.render(f), false); assert.deepEqual(r.calls, []);
  engine.clearQuarantine(); assert.equal(engine.stats().quarantined, false);
  r.reset(); engine.onContextLost(); assert.deepEqual(r.calls, []);
  assert.equal(engine.render(f), false); assert.deepEqual(r.calls, []);
  assert.equal(shaderPackEngineInternals(engine).contextLosses, 1);
  engine.dispose(); r.reset(); assert.equal(engine.render(f), false); assert.deepEqual(r.calls, []);
});

test("broken reload deletes every candidate program, maps file+line and keeps drawing the old program", async () => {
  const r = recordingGL(), engine = createShaderPackEngine(r.gl, { slot: "gallery" });
  const events: ShaderPackEngineEvent[] = []; engine.subscribe(e => events.push(e));
  const source = pack(); assert.equal((await engine.setShaderPack(source)).ok, true);
  engine.render(hostFrame()); const old = lastProgram(r);
  r.options.failCompile = "BROKEN"; r.options.compileLog = "ERROR: 0:3: bad fragment"; r.reset();
  const result = await engine.setShaderPack(reload(source, { "out.glsl": "precision highp float;\nBROKEN\nvoid main(){}" }));
  assert.equal(result.ok, false); assert.ok("issues" in result);
  assert.equal(result.issues[0]!.file, "out.glsl"); assert.equal(result.issues[0]!.line, 2);
  assert.equal(count(r, "createProgram"), 1); assert.equal(count(r, "deleteProgram"), 1);
  assert.equal(r.calls.some(c => c.name === "deleteProgram" && c.args[0] === old), false);
  assert.equal(events.at(-1)!.type, "error");
  r.reset(); assert.equal(engine.render(hostFrame()), true); assert.equal(lastProgram(r), old);
  assert.equal(count(r, "drawArrays"), 1); assert.equal(engine.stats().rev, "one"); engine.dispose();
});

test("parallel compilation polls across renders, retains old draws and swaps atomically", async () => {
  const r = recordingGL({ parallel: true }), engine = createShaderPackEngine(r.gl, { slot: "gallery" });
  const source = pack(); const first = engine.setShaderPack(source);
  assert.deepEqual(engine.cadence(), { active: true, fps: 30 });
  r.reset(); engine.render(hostFrame()); assert.equal(count(r, "drawArrays"), 0); assert.equal(count(r, "getShaderParameter"), 0);
  r.parallelComplete = true; engine.render(hostFrame()); assert.equal((await first).ok, true);
  const old = lastProgram(r); r.parallelComplete = false; r.reset();
  let settled = false;
  const next = engine.setShaderPack(reload(source, { "out.glsl": source.text["out.glsl"]! + "\n// changed" })).then(value => { settled = true; return value; });
  for (let i = 0; i < 3; i++) engine.render(hostFrame());
  assert.equal(settled, false); assert.equal(lastProgram(r), old);
  assert.equal(count(r, "getShaderParameter"), 0); assert.equal(count(r, "deleteProgram"), 0);
  r.parallelComplete = true; engine.render(hostFrame()); assert.equal((await next).ok, true);
  assert.notEqual(lastProgram(r), old); assert.equal(count(r, "deleteProgram"), 1); engine.dispose();
});

test("new load supersedes a pending load and null unloads pending/active revisions", async () => {
  const r = recordingGL({ parallel: true }), engine = createShaderPackEngine(r.gl, { slot: "gallery" });
  const first = engine.setShaderPack(pack()); const second = engine.setShaderPack(reload(pack()));
  assert.deepEqual(await first, { ok: false, superseded: true }); assert.equal(count(r, "deleteProgram"), 1);
  r.parallelComplete = true; engine.render(hostFrame()); assert.equal((await second).ok, true);
  assert.equal((await engine.setShaderPack(null)).ok, true);
  r.reset(); assert.equal(engine.render(hostFrame()), false); assert.equal(r.calls.length, 0);
  r.parallelComplete = false; const third = engine.setShaderPack(pack());
  await engine.setShaderPack(null); assert.deepEqual(await third, { ok: false, superseded: true }); engine.dispose();
});

test("budget refusal includes byte totals; running overBudget quality plan keeps every handle", async () => {
  const r = recordingGL(), engine = createShaderPackEngine(r.gl, { slot: "gallery" });
  const huge = pack({ targets: { scene: { size: [4096, 4096], format: "rgba16f" } } });
  const failed = await engine.setShaderPack(huge);
  assert.ok(!failed.ok && "issues" in failed); assert.equal(failed.issues[0]!.code, "budget");
  assert.match(failed.issues[0]!.message, /fixed \d+ \+ sim 0 \+ viewport 0 = \d+ bytes exceeds budget/);
  assert.equal(count(r, "createProgram"), 0);
  const fixed = pack({ targets: { lut: { size: [2048, 2048], mipmap: true } }, passes: [
    { id: "bake", type: "bake", frag: "out.glsl", target: "lut" },
    { id: "out", type: "composite", frag: "out.glsl", inputs: { uLut: "target:lut" } },
  ] });
  assert.equal((await engine.setShaderPack(fixed)).ok, true); const bytes = engine.stats().bytes;
  r.reset(); const plan = shaderPackEngineInternals(engine).setQuality("low");
  assert.equal(plan!.overBudget, true); assert.equal(engine.stats().bytes, bytes);
  assert.equal(count(r, "createTexture"), 0); assert.equal(count(r, "deleteTexture"), 0);
  assert.equal(engine.stats().quality, "low"); engine.dispose();
});

test("identical hot reload carries programs, target history and completed once lifecycles", async () => {
  const r = recordingGL(), engine = createShaderPackEngine(r.gl, { slot: "gallery" });
  const source = pack({ targets: { lut: { size: [32, 32], pingPong: true } }, passes: [
    { id: "bake", type: "bake", frag: "out.glsl", target: "lut" },
    { id: "out", type: "composite", frag: "out.glsl", inputs: { uLut: "target:lut" } },
  ] });
  await engine.setShaderPack(source); engine.render(hostFrame());
  const oldPrograms = r.calls.filter(c => c.name === "useProgram").map(c => c.args[0]);
  r.reset(); assert.equal((await engine.setShaderPack(reload(source))).ok, true);
  assert.equal(count(r, "createProgram"), 0); assert.equal(count(r, "createTexture"), 0);
  assert.equal(count(r, "createFramebuffer"), 0); assert.equal(count(r, "deleteProgram"), 0);
  r.reset(); engine.render(hostFrame()); assert.equal(count(r, "drawArrays"), 1); assert.equal(lastProgram(r), oldPrograms.at(-1));
  const changed = reload(source, { "out.glsl": source.text["out.glsl"]! + "\n// new shader" });
  await engine.setShaderPack(changed); r.reset(); engine.render(hostFrame()); assert.equal(count(r, "drawArrays"), 2); engine.dispose();
});

test("composite keeps the full aperture viewport and scissors partial rows", async () => {
  const r = recordingGL(), engine = createShaderPackEngine(r.gl, { slot: "gallery" });
  await engine.setShaderPack(pack()); const f = hostFrame(); f.y = 73; f.rows = 42;
  r.reset(); engine.render(f);
  assert.ok(r.calls.some(c => c.name === "viewport" && JSON.stringify(c.args) === "[0,0,320,180]"));
  assert.ok(r.calls.some(c => c.name === "scissor" && JSON.stringify(c.args) === "[0,73,320,42]"));
  assert.ok(r.calls.some(c => c.name === "enable" && c.args[0] === r.gl.SCISSOR_TEST)); engine.dispose();
});

test("context restore recompiles synchronously, rebuilds resources and reruns once passes", async () => {
  const r = recordingGL({ parallel: true }), fake = fakeSky(), engine = createShaderPackEngine(r.gl, { slot: "gallery", sky: fake.sky });
  const source = pack({ targets: { lut: { size: [8, 8] } }, passes: [
    { id: "sky", type: "ws-sky", profile: "rail-compact", layers: "ground", draw: true, target: "screen" },
    { id: "bake", type: "bake", target: "lut", frag: "out.glsl" }, { id: "out", type: "composite", frag: "out.glsl" },
  ] });
  const load = engine.setShaderPack(source); r.parallelComplete = true; engine.render(hostFrame()); await load;
  r.reset(); engine.render(hostFrame()); assert.equal(count(r, "drawArrays"), 1);
  r.reset(); engine.onContextLost(); assert.equal(r.calls.length, 0); assert.equal(engine.render(hostFrame()), false);
  r.parallelComplete = false; engine.onContextRestored(); assert.equal(count(r, "createProgram"), 2);
  assert.equal(count(r, "deleteProgram"), 0); assert.equal(engine.stats().quarantined, false);
  r.reset(); engine.render(hostFrame()); assert.equal(count(r, "drawArrays"), 2);
  assert.ok(fake.calls.some(c => c.name === "restored")); engine.dispose();
});

test("clearQuarantine after failed restore rebuilds programs instead of using lost handles", async () => {
  const r = recordingGL(), engine = createShaderPackEngine(r.gl, { slot: "gallery" });
  await engine.setShaderPack(pack()); engine.render(hostFrame()); const old = lastProgram(r);
  engine.onContextLost(); r.options.failCompile = "void main"; engine.onContextRestored();
  assert.equal(engine.stats().quarantined, true);
  delete r.options.failCompile; r.reset(); engine.clearQuarantine(); assert.equal(engine.stats().quarantined, false);
  assert.equal(count(r, "createProgram"), 1); engine.render(hostFrame()); assert.notEqual(lastProgram(r), old); engine.dispose();
});

test("seven-pass midwater fixture, expressions, dry/wet counters, clock hold and reload state", async () => {
  const r = recordingGL(), fake = fakeSky(), engine = createShaderPackEngine(r.gl, { slot: "companionStage", sky: fake.sky });
  const source = midwater(), f = hostFrame(); assert.equal((await engine.setShaderPack(source)).ok, true);
  r.reset(); engine.render(f);
  assert.equal(count(r, "drawElementsInstanced"), 1); assert.equal(engine.stats().passesRun, 7);
  assert.equal(engine.stats().simPasses, 0); assert.equal(engine.stats().waterUploads, 0);
  const meshDraw = r.calls.find(c => c.name === "drawElementsInstanced")!;
  assert.equal(meshDraw.args[2], r.gl.UNSIGNED_SHORT); assert.equal(meshDraw.args[4], 2);
  assert.ok(r.calls.some(c => c.name === "colorMask" && c.args.every(a => a === false)));
  assert.ok(fake.calls.some(c => c.name === "samplers"));
  assert.ok(fake.calls.some(c => c.name === "precip" && (c.value as { camera: number[] }).camera[1] === .4));
  assert.ok(r.calls.some(c => c.name === "uniform1i" && c.args[1] === 7));
  engine.pose({ elevation: .28, emergeAge: .4, time: 42 }); f.time = 100; r.reset(); engine.render(f);
  assert.ok(engine.stats().simPasses > 0); assert.ok(engine.stats().waterUploads > 0);
  assert.equal(count(r, "generateMipmap") > 0, true);
  const water = r.calls.filter(c => c.name === "uniform4fv" && (c.args[0] as { name: string }).name === "uWater").at(-1)!.args[1];
  const yaw = r.calls.filter(c => c.name === "uniform1f" && (c.args[0] as { name: string }).name === "uCamYaw").at(-1)!.args[1];
  const simTextures = r.calls.filter(c => c.name === "bindTexture").map(c => c.args[1]);
  r.reset(); await engine.setShaderPack(reload(source));
  assert.equal(count(r, "createProgram"), 0); assert.equal(count(r, "createFramebuffer"), 0);
  r.reset(); f.time = 200; engine.render(f);
  assert.deepEqual(r.calls.filter(c => c.name === "uniform4fv" && (c.args[0] as { name: string }).name === "uWater").at(-1)!.args[1], water);
  assert.equal(r.calls.filter(c => c.name === "uniform1f" && (c.args[0] as { name: string }).name === "uCamYaw").at(-1)!.args[1], yaw);
  assert.ok(r.calls.some(c => c.name === "uniform1f" && (c.args[0] as { name: string }).name === "uTime" && c.args[1] === 42));
  assert.ok(r.calls.some(c => c.name === "bindTexture" && simTextures.includes(c.args[1])));
  engine.releasePose(); f.time = 201; f.camera.distancePx = 0; engine.render(f);
  assert.equal(engine.stats().simPasses, 0); assert.equal(engine.stats().waterUploads, 0); engine.dispose();
});

test("pingPong publishes completed writes and regenerates mipmaps only when truthy", async () => {
  const r = recordingGL(), engine = createShaderPackEngine(r.gl, { slot: "gallery" });
  const source = pack({ targets: { history: { size: "full", pingPong: true, mipmap: "dragging" } }, passes: [
    { id: "step", type: "buffer", target: "history", frag: "out.glsl", inputs: { uOld: "target:history:prev" } },
    { id: "out", type: "composite", frag: "out.glsl", inputs: { uHistory: "target:history" } },
  ] });
  await engine.setShaderPack(source); const f = hostFrame(); engine.render(f);
  r.reset(); engine.render(f); assert.equal(count(r, "generateMipmap"), 0);
  const first = r.calls.find(c => c.name === "bindFramebuffer" && c.args[1] !== null)!.args[1];
  f.camera.dragging = true; r.reset(); engine.render(f);
  const second = r.calls.find(c => c.name === "bindFramebuffer" && c.args[1] !== null)!.args[1];
  assert.notEqual(first, second); assert.equal(count(r, "generateMipmap"), 3);
  r.reset(); engine.render(f); assert.equal(count(r, "generateMipmap"), 1);
  f.camera.dragging = false; r.reset(); engine.render(f); assert.equal(count(r, "generateMipmap"), 0); engine.dispose();
});

test("zero-draw final precipitation cannot suppress an earlier producer's mipmaps", async () => {
  const r = recordingGL(), engine = createShaderPackEngine(r.gl, { slot: "gallery" });
  await engine.setShaderPack(pack({ targets: { scene: { size: [8, 8], pingPong: true, mipmap: true } }, passes: [
    { id: "sky", type: "ws-sky", profile: "rail-compact", layers: "ground" },
    { id: "world", type: "buffer", frag: "out.glsl", target: "scene" },
    { id: "rain", type: "ws-precip", target: "scene" }, { id: "out", type: "composite", frag: "out.glsl" },
  ] }));
  engine.render(hostFrame()); r.reset(); engine.render(hostFrame()); assert.equal(count(r, "generateMipmap"), 1); engine.dispose();
});

test("interval uses options.now while held shader time stays constant; observers cannot roll back commits", async () => {
  const r = recordingGL(); let clock = 0;
  const engine = createShaderPackEngine(r.gl, { slot: "gallery", now: () => clock });
  engine.subscribe(() => { throw new Error("observer failure"); });
  assert.equal((await engine.setShaderPack(pack({ passes: [
    { id: "out", type: "composite", frag: "out.glsl", lifecycle: { mode: "interval", intervalMs: 100 } },
  ] }))).ok, true);
  const f = hostFrame(); f.camera.reducedMotion = true; engine.pose({ elevation: 0, time: 0 });
  engine.render(f); r.reset(); clock = 50; engine.render(f); assert.equal(count(r, "drawArrays"), 0);
  clock = 100; engine.render(f); assert.equal(count(r, "drawArrays"), 1); engine.dispose();
});

test("steady dry and wet frames allocate no typed arrays or GPU storage", async () => {
  const r = recordingGL(), fake = fakeSky(), engine = createShaderPackEngine(r.gl, { slot: "companionStage", sky: fake.sky });
  await engine.setShaderPack(midwater()); const f = hostFrame(); engine.render(f);
  const Original = globalThis.Float32Array; let allocations = 0;
  globalThis.Float32Array = new Proxy(Original, { construct(target, args) { allocations++; return Reflect.construct(target, args); } });
  r.reset();
  try {
    for (let i = 0; i < 5; i++) { f.time += .03; engine.render(f); }
    f.camera.distancePx = .3 * f.camera.frameHeightPx;
    for (let i = 0; i < 15; i++) { f.time += .03; engine.render(f); }
  } finally { globalThis.Float32Array = Original; }
  assert.equal(allocations, 0);
  assert.equal(r.calls.filter(c => c.name.startsWith("create") || c.name === "texImage2D" || c.name === "bufferData").length, 0);
  engine.dispose();
});

test("texture upload and sim allocation failures delete every new resource and preserve old draws", async () => {
  for (const failure of ["texture", "sim"] as const) {
    const r = recordingGL();
    const gl = new Proxy(r.gl, { get(target, key) {
      const value = Reflect.get(target, key);
      if (key !== "texImage2D") return value;
      return (...args: unknown[]) => {
        if (args.length === 6 && args[5] === image) throw new Error("image upload rejected");
        return Reflect.apply(value as (...a: unknown[]) => unknown, target, args);
      };
    } });
    const image = {} as ImageBitmap, engine = createShaderPackEngine(gl, { slot: "gallery" });
    await engine.setShaderPack(pack()); engine.render(hostFrame()); const old = lastProgram(r);
    const candidate = pack({ targets: { scene: { size: "half", depth: true } },
      textures: failure === "texture" ? { image: { file: "image.png" } } : undefined,
      passes: [
        ...(failure === "sim" ? [{ id: "sim", type: "sim" as const, preset: "lens-water-v3" as const }] : []),
        { id: "world", type: "buffer", target: "scene", frag: "next.glsl" },
        { id: "out", type: "composite", frag: "next.glsl" },
      ] }, { "next.glsl": "precision highp float; out vec4 o; void main(){o=vec4(0.);}" });
    if (failure === "texture") candidate.images["image.png"] = image;
    else r.options.failCompile = "vQ";
    r.reset(); const outcome = await engine.setShaderPack(candidate); assert.equal(outcome.ok, false);
    for (const kind of ["Program", "Shader", "Texture", "Framebuffer", "Renderbuffer", "Buffer", "VertexArray"]) {
      assert.equal(count(r, "create" + kind), count(r, "delete" + kind), failure + " cleanup " + kind);
    }
    r.reset(); engine.render(hostFrame()); assert.equal(lastProgram(r), old); assert.equal(count(r, "drawArrays"), 1); engine.dispose();
  }
});

test("sky once bindings survive subsequent frames and same-id reload", async () => {
  const r = recordingGL(), fake = fakeSky(), engine = createShaderPackEngine(r.gl, { slot: "gallery", sky: fake.sky });
  const source = pack({ passes: [
    { id: "sky", type: "ws-sky", profile: "rail-compact", layers: "ground", lifecycle: { mode: "once" } },
    { id: "out", type: "composite", frag: "sky.glsl" },
  ] }, { "sky.glsl": "#include <ws/env.glsl>\nout vec4 o; void main(){o=vec4(sampleWsSky(vec3(0.,1.,0.)),1.);}" });
  await engine.setShaderPack(source); engine.render(hostFrame()); fake.calls.length = 0;
  engine.render(hostFrame()); assert.equal(fake.calls.filter(c => c.name === "samplers").length, 1);
  await engine.setShaderPack(reload(source)); fake.calls.length = 0;
  engine.render(hostFrame()); assert.equal(fake.calls.filter(c => c.name === "samplers").length, 1); engine.dispose();
});

test("changed input invalidates an otherwise identical bake and signal state survives reload", async () => {
  const r = recordingGL(), fake = fakeSky(), engine = createShaderPackEngine(r.gl, { slot: "companionStage", sky: fake.sky });
  const source = midwater(), f = hostFrame(); await engine.setShaderPack(source);
  engine.render(f); f.camera.distancePx = .2 * f.camera.frameHeightPx;
  for (let i = 0; i < 4; i++) { f.time += .03; engine.render(f); }
  const before = fake.calls.filter(c => c.name === "precip").at(-1)!.value as { camera: number[] };
  await engine.setShaderPack(reload(source)); engine.render(f);
  const after = fake.calls.filter(c => c.name === "precip").at(-1)!.value as { camera: number[] };
  assert.equal(after.camera[2], before.camera[2]); assert.notEqual(after.camera[2], 0); engine.dispose();
  const e = createShaderPackEngine(r.gl, { slot: "gallery" });
  const a = pack({ targets: { a: { size: [8, 8] }, b: { size: [8, 8] } }, passes: [
    { id: "a", type: "bake", target: "a", frag: "a.glsl" },
    { id: "b", type: "bake", target: "b", frag: "out.glsl", inputs: { uA: "target:a" } },
    { id: "out", type: "composite", frag: "out.glsl" },
  ] }, { "a.glsl": "precision highp float; void main(){}" });
  await e.setShaderPack(a); e.render(f); r.reset(); e.render(f); assert.equal(count(r, "drawArrays"), 1);
  await e.setShaderPack(reload(a, { "a.glsl": a.text["a.glsl"]! + "\n// producer changed" }));
  r.reset(); e.render(f); assert.equal(count(r, "drawArrays"), 3); e.dispose();
});


test("overflow quarantines only the offending pass before compilation", async () => {
  for (const maxTextureImageUnits of [16, 20, 12, 0, NaN]) {
    const r = recordingGL({ maxTextureImageUnits }), engine = createShaderPackEngine(r.gl, { slot: "gallery" });
    const slots = Number.isFinite(maxTextureImageUnits) && maxTextureImageUnits > 0 ? Math.max(0, maxTextureImageUnits - 11) : 5;
    const inputs = Object.fromEntries(Array.from({ length: slots + 1 }, (_, i) => ["uInput" + i, "target:scene"]));
    const validInputs = Object.fromEntries(Array.from({ length: Math.min(2, slots) }, (_, i) => ["uValid" + i, "target:scene"]));
    const source = pack({ targets: { scene: { size: [2, 2] } }, passes: [
      { id: "overflow", type: "buffer", target: "scene", frag: "bad.glsl", inputs },
      { id: "valid", type: "composite", frag: "out.glsl", inputs: validInputs },
    ] }, { "bad.glsl": "#include <missing.glsl>" });
    assert.equal((await engine.setShaderPack(source)).ok, true);
    assert.equal(engine.stats().quarantined, false);
    assert.equal(engine.stats().issues.length, 1);
    assert.equal(engine.stats().issues[0]!.pass, "overflow");
    r.reset(); engine.render(hostFrame());
    assert.equal(engine.stats().drawCalls, 1);
    assert.equal(r.calls.filter(c => c.name === "drawArrays").length, 1);
    assert.ok(!r.calls.some(c => c.name === "activeTexture" && Number(c.args[0]) >= r.gl.TEXTURE0 + (maxTextureImageUnits > 0 ? maxTextureImageUnits : 16)));
    engine.dispose();
  }
});
