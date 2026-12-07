import assert from "node:assert/strict";
import test from "node:test";
import { palette } from "../companion-stage/palette.ts";
import { PackCamera } from "./camera.ts";
import { createPassExecutor } from "./engine-passes.ts";
import type { PassExecutionContext } from "./engine-passes.ts";
import type { ShaderPackSkyHost } from "./engine-types.ts";
import type { ResolvedShader } from "./glsl-include.ts";
import type { PassSpec, ShaderPackManifest } from "./manifest-types.ts";
import { compileRevision } from "./programs.ts";
import { SignalBank } from "./signals.ts";
import { createTargetSet, planTargets } from "./targets.ts";
import { recordingGL } from "./testing/recording-gl.ts";
import { buildTopology, createMeshBuffers } from "./topology.ts";

function fixture() {
  const recording = recordingGL(), gl = recording.gl;
  const manifest: ShaderPackManifest = {
    schema: "ws-shader-pack/v1", id: "executor", name: "Executor", slots: ["gallery"],
    targets: { history: { size: [7, 5], pingPong: true, depth: true }, plain: { size: [3, 2] } }, passes: [],
  };
  const bank = new SignalBank(manifest);
  const targets = createTargetSet(gl, planTargets(manifest,
    { width: 100, height: 80, quality: "balanced", floatColorSupported: true }));
  const camera = new PackCamera("gallery").uniforms, lighting = palette(12);
  const ctx: PassExecutionContext = {
    frame: { width: 100, height: 80, dpr: 2, y: 17, rows: 21, time: 0, timeOfDay: 12, season: 1,
      projection: [0, 0, 0, 0], fallbackLighting: lighting,
      camera: { distancePx: 0, maxScrollPx: 1, frameHeightPx: 80, offsetPx: 0 } },
    data: { time: 0, dt: .016, frame: 1, timeOfDay: 12, season: 1, environment: null, lighting,
      projection: [0, 0, 0, 0], width: 100, height: 80, dpr: 2, quality: 1,
      camera, params: {}, simUniforms: {}, sky: null },
    targets, textures: new Map(), sim: null, sky: null, now: () => 0, view: null,
  };
  const mesh = createMeshBuffers(gl, buildTopology("billboard"));
  function shader(source: string, include: ResolvedShader["engineInclude"] = null,
    mode: ResolvedShader["stageCompat"] = null): ResolvedShader {
    return { source, lineMap: [], engineInclude: include, stageCompat: mode };
  }
  function executor(spec: PassSpec, frag = shader("void main() {}"), vert?: ResolvedShader) {
    if (!("frag" in spec)) return createPassExecutor(gl, spec, bank, { layout: {} });
    const transaction = compileRevision(gl, [{ key: "pass", frag, vert }]);
    assert.equal(transaction.poll(), "ready");
    const program = transaction.commit().get("pass")!;
    return createPassExecutor(gl, spec, bank, { program, mesh, frag, vert, layout: {} });
  }
  return { recording, gl, bank, ctx, mesh, executor, shader };
}

test("offscreen and screen destinations use full viewport; only screen clips host rows", () => {
  const f = fixture(), { gl, ctx, recording } = f;
  for (const type of ["init", "bake", "buffer", "composite"] as const) {
    const pass = f.executor({ id: type, type, frag: "draw.glsl", target: type === "composite" ? undefined : "plain" },
      f.shader("uniform vec2 uResolution; void main() {}", "ws/env.glsl"));
    recording.reset();
    const result = pass.execute(ctx);
    assert.deepEqual(result, { drawCalls: 1, complete: true });
    const screen = type === "composite", width = screen ? 100 : 3, height = screen ? 80 : 2;
    assert.deepEqual(recording.calls.find(c => c.name === "viewport")!.args, [0, 0, width, height]);
    assert.deepEqual(recording.calls.find(c => c.name === "uniform2f" && (c.args[0] as { name: string }).name === "uResolution")!.args.slice(1), [width, height]);
    assert.equal(recording.calls.some(c => c.name === "scissor"), screen);
    if (screen) assert.deepEqual(recording.calls.find(c => c.name === "scissor")!.args, [0, 17, 100, 21]);
    else assert.ok(recording.calls.some(c => c.name === "disable" && c.args[0] === gl.SCISSOR_TEST));
    assert.deepEqual(recording.calls.find(c => c.name === "drawArrays")!.args, [gl.TRIANGLES, 0, 3]);
    assert.deepEqual(recording.calls.find(c => c.name === "bindVertexArray")!.args, [f.mesh.vao]);
    assert.equal(ctx.data.width, 100); assert.equal(ctx.data.height, 80);
    assert.equal(result, pass.execute(ctx), "execution result is reused");
    assert.ok(!recording.calls.some(c => /^(create|getUniformLocation|texImage|bufferData|generateMipmap)/.test(c.name)));
  }
});

test("self-feedback buffer reads its last promotion for both spellings and publishes each write", () => {
  const f = fixture(), target = f.ctx.targets.targets.get("history")!;
  const texture = f.gl.createTexture()!;
  f.ctx.textures = new Map([["noise", texture]]);
  const pass = f.executor({ id: "buffer", type: "buffer", frag: "draw.glsl", target: "history",
    inputs: { uPrev: "target:history:prev", uCurrent: "target:history", uNoise: "texture:noise" } },
    f.shader("uniform sampler2D uPrev, uCurrent, uNoise; void main() {}"));
  const previous = target.previous, back = target.current;
  f.recording.reset(); pass.execute(f.ctx);
  assert.equal(target.previous, back); assert.equal(target.current, previous);
  assert.deepEqual(f.recording.calls.find(c => c.name === "bindFramebuffer")!.args, [f.gl.FRAMEBUFFER, back.framebuffer]);
  const textures = f.recording.calls.filter(c => c.name === "bindTexture").map(c => c.args[1]);
  assert.deepEqual(textures, [previous.texture, texture, previous.texture]);
  assert.deepEqual(f.recording.calls.filter(c => c.name === "uniform1i").map(c => c.args[1]), [11, 12, 13]);
  assert.deepEqual(JSON.parse(pass.inputSignature), [["uCurrent", "target:history"], ["uNoise", "texture:noise"], ["uPrev", "target:history:prev"]]);
  f.recording.reset(); pass.execute(f.ctx);
  assert.equal(f.recording.calls.find(c => c.name === "bindTexture")!.args[1], back.texture);
  assert.equal(target.previous, previous);
});

test("tiled budget advances exact scissors, clears once, and promotes only a completed bake", () => {
  const f = fixture(), { ctx, recording, gl } = f, target = ctx.targets.targets.get("history")!;
  let clock = 0;
  ctx.now = () => clock++;
  ctx.data.camera.uViewProj.fill(2);
  const pass = f.executor({ id: "tiles", type: "tiled", frag: "draw.glsl", target: "history",
    tiles: [2, 2], budgetMs: .25, reproject: true, clear: { color: [0, 0, 0, 1], depth: true } },
    f.shader("uniform mat4 uTiledPrevViewProj; void main() {}"));
  const previous = target.previous, back = target.current;
  const scissors = [[0, 0, 3, 2], [3, 0, 4, 2], [0, 2, 3, 3], [3, 2, 4, 3]];
  const identity = [1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1];
  for (let i = 0; i < 4; i++) {
    recording.reset(); const result = pass.execute(ctx);
    assert.deepEqual(result, { drawCalls: 1, complete: i === 3 });
    assert.deepEqual(recording.calls.find(c => c.name === "scissor")!.args, scissors[i]);
    assert.equal(recording.calls.filter(c => c.name === "clear").length, i === 0 ? 1 : 0);
    assert.deepEqual(recording.calls.find(c => c.name === "uniformMatrix4fv")!.args.slice(1), [false, identity]);
    assert.equal(target.previous, i === 3 ? back : previous);
    assert.ok(recording.calls.some(c => c.name === "disable" && c.args[0] === gl.SCISSOR_TEST));
    ctx.data.camera.uViewProj.fill(9);
  }
  recording.reset(); pass.execute(ctx);
  assert.deepEqual(recording.calls.find(c => c.name === "uniformMatrix4fv")!.args[2], Array(16).fill(2));
  pass.reset(); recording.reset(); pass.execute(ctx);
  assert.deepEqual(recording.calls.find(c => c.name === "scissor")!.args, scissors[0]);
  assert.equal(recording.calls.filter(c => c.name === "clear").length, 1);
  assert.deepEqual(recording.calls.find(c => c.name === "uniformMatrix4fv")!.args[2], identity);
});

test("tiled work consumes multiple tiles while within budget", () => {
  const f = fixture();
  const pass = f.executor({ id: "tiles", type: "tiled", frag: "draw.glsl", target: "history", tiles: [2, 2] });
  f.recording.reset(); assert.deepEqual(pass.execute(f.ctx), { drawCalls: 4, complete: true });
});

test("tiled snapshots carry partial cursor and promoted/baking matrices across executors", () => {
  const f = fixture(), { ctx, gl, recording } = f, target = ctx.targets.targets.get("history")!;
  const spec: PassSpec = { id: "tiles", type: "tiled", frag: "draw.glsl", target: "history",
    tiles: [2, 2], budgetMs: .25, reproject: true, clear: { color: [0, 0, 0, 1] } };
  const frag = f.shader("uniform mat4 uTiledPrevViewProj; void main() {}"), tx = compileRevision(gl, [{ key: "tiles", frag }]);
  assert.equal(tx.poll(), "ready");
  const options = { program: tx.commit().get("tiles")!, mesh: f.mesh, frag, layout: {} };
  const original = createPassExecutor(gl, spec, f.bank, options);
  ctx.data.camera.uViewProj.fill(2);
  assert.equal(original.execute(ctx).complete, true);
  const promoted = target.previous, back = target.current;
  let clock = 0; ctx.now = () => clock++;
  ctx.data.camera.uViewProj.fill(9);
  assert.equal(original.execute(ctx).complete, false);
  const saved = original.snapshotState();
  assert.equal(saved.tile, 1);
  assert.deepEqual(Array.from(saved.previousMatrix), Array(16).fill(2));
  assert.deepEqual(Array.from(saved.bakingMatrix), Array(16).fill(9));
  original.reset();
  assert.equal(saved.tile, 1);
  assert.deepEqual(Array.from(saved.previousMatrix), Array(16).fill(2), "snapshot owns its arrays");
  const resumed = createPassExecutor(gl, spec, f.bank, options);
  resumed.restoreState(saved);
  saved.previousMatrix.fill(55); saved.bakingMatrix.fill(66);
  ctx.data.camera.uViewProj.fill(7);
  for (let i = 1; i < 4; i++) {
    recording.reset();
    assert.deepEqual(resumed.execute(ctx), { drawCalls: 1, complete: i === 3 });
    assert.deepEqual(recording.calls.find(c => c.name === "scissor")!.args,
      i === 1 ? [3, 0, 4, 2] : i === 2 ? [0, 2, 3, 3] : [3, 2, 4, 3]);
    assert.equal(recording.calls.some(c => c.name === "clear"), false, "partial bake is not cleared on transfer");
    assert.deepEqual(recording.calls.find(c => c.name === "uniformMatrix4fv")!.args[2], Array(16).fill(2));
    assert.equal(target.previous, i === 3 ? back : promoted);
  }
  recording.reset(); resumed.execute(ctx);
  assert.deepEqual(recording.calls.find(c => c.name === "scissor")!.args, [0, 0, 3, 2]);
  assert.deepEqual(recording.calls.find(c => c.name === "uniformMatrix4fv")!.args[2], Array(16).fill(9),
    "completed transferred bake promotes its saved start matrix");
});

test("draw state covers depth, masks, clear, all blend modes and culling", () => {
  const f = fixture(), { gl, recording } = f;
  for (const [depth, func] of [["off", null], ["always", gl.ALWAYS], ["less", gl.LESS], ["lequal", gl.LEQUAL]] as const) {
    for (const blend of ["none", "alpha", "additive", "max"] as const) {
      for (const cull of ["none", "front", "back"] as const) {
        const pass = f.executor({ id: "state", type: "buffer", target: "history", frag: "draw.glsl", depth,
          depthWrite: false, colorWrite: false, blend, cull, clear: { color: [.1, .2, .3, 1], depth: true } });
        recording.reset(); pass.execute(f.ctx);
        assert.deepEqual(recording.calls.filter(c => c.name === "depthMask").map(c => c.args), [[true], [false]]);
        assert.deepEqual(recording.calls.filter(c => c.name === "colorMask").map(c => c.args),
          [[true, true, true, true], [false, false, false, false]]);
        assert.deepEqual(recording.calls.find(c => c.name === "clear")!.args, [gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT]);
        if (func !== null) assert.deepEqual(recording.calls.find(c => c.name === "depthFunc")!.args, [func]);
        else assert.ok(recording.calls.some(c => c.name === "disable" && c.args[0] === gl.DEPTH_TEST));
        if (blend !== "none") {
          assert.deepEqual(recording.calls.find(c => c.name === "blendEquation")!.args, [blend === "max" ? gl.MAX : gl.FUNC_ADD]);
          assert.deepEqual(recording.calls.find(c => c.name === "blendFunc")!.args,
            blend === "alpha" ? [gl.SRC_ALPHA, gl.ONE_MINUS_SRC_ALPHA] : [gl.ONE, gl.ONE]);
        }
        if (cull !== "none") assert.deepEqual(recording.calls.find(c => c.name === "cullFace")!.args, [cull === "front" ? gl.FRONT : gl.BACK]);
      }
    }
  }
});

test("mesh dispatch uses actual indexed/nonindexed modes and current instance counts", () => {
  const f = fixture(), { gl, recording } = f;
  for (const topology of ["billboard", "points"] as const) {
    const mesh = createMeshBuffers(gl, buildTopology(topology, topology === "points" ? { count: 3 } : {}, { instances: 2 }));
    const frag = f.shader("void main() {}"), tx = compileRevision(gl, [{ key: "mesh", frag }]);
    assert.equal(tx.poll(), "ready");
    const pass = createPassExecutor(gl, { id: "mesh", type: "mesh", topology, vert: "v.glsl", frag: "f.glsl", target: "plain" },
      f.bank, { program: tx.commit().get("mesh")!, frag, mesh, layout: {} });
    recording.reset(); pass.execute(f.ctx);
    const name = topology === "points" ? "drawArraysInstanced" : "drawElementsInstanced";
    assert.deepEqual(recording.calls.find(c => c.name === name)!.args, topology === "points"
      ? [gl.POINTS, 0, 3, 2] : [gl.TRIANGLES, mesh.count, mesh.indexType, 0, 2]);
  }
});

test("mesh and host overlays append to a buffer's promoted surface without further swaps", () => {
  const f = fixture(), { ctx, gl, recording } = f;
  const target = ctx.targets.targets.get("history")!;
  const buffer = f.executor({ id: "buffer", type: "buffer", frag: "draw.glsl", target: "history" });
  buffer.execute(ctx);
  const promoted = target.previous, back = target.current;
  ctx.sky = {
    select() {}, update: () => null, binding: () => null, drawBackdrop() {},
    drawPrecipitation: () => true, precipitationActive: () => true, busy: () => false,
  };
  ctx.view = { frame: ctx.frame, camera: ctx.data.camera, environment: {} as NonNullable<typeof ctx.data.environment> };
  for (const spec of [
    { id: "mesh", type: "mesh", topology: "billboard", vert: "v.glsl", frag: "f.glsl", target: "history" },
    { id: "sky", type: "ws-sky", profile: "full", layers: "ground", draw: true, target: "history" },
    { id: "precip", type: "ws-precip", target: "history" },
  ] satisfies PassSpec[]) {
    const pass = f.executor(spec);
    recording.reset(); assert.equal(pass.execute(ctx).drawCalls, 1);
    assert.deepEqual(recording.calls.find(c => c.name === "bindFramebuffer")!.args, [gl.FRAMEBUFFER, promoted.framebuffer]);
    assert.equal(target.previous, promoted); assert.equal(target.current, back);
  }
});

test("sky binding reaches later programs; precipitation reuses compiled expressions, triples and options", () => {
  const f = fixture(), { ctx, recording } = f;
  let binds = 0, backdrop = 0, precip = 0;
  const binding = { bindSamplers: () => { binds++; }, getNoiseTexture: () => null };
  let lastOptions: Parameters<ShaderPackSkyHost["drawPrecipitation"]>[1] | undefined;
  const sky: ShaderPackSkyHost = {
    select() {}, update: () => null, binding: () => binding,
    drawBackdrop() { backdrop++; }, drawPrecipitation(_view, options) {
      if (lastOptions) { assert.equal(options, lastOptions); assert.equal(options.camera, lastOptions.camera); assert.equal(options.lens, lastOptions.lens); }
      lastOptions = options; precip++; return true;
    }, precipitationActive: () => true, busy: () => false,
  };
  ctx.sky = sky;
  // The adapters only consume this reference in this test.
  ctx.view = { frame: ctx.frame, camera: ctx.data.camera, environment: {} as NonNullable<typeof ctx.data.environment> };
  const bindSky = f.executor({ id: "sky", type: "ws-sky", profile: "full", layers: "ground" });
  recording.reset(); assert.deepEqual(bindSky.execute(ctx), { drawCalls: 0, complete: true });
  assert.equal(ctx.data.sky, binding); assert.equal(recording.calls.length, 0);
  const drawSky = f.executor({ id: "skyDraw", type: "ws-sky", profile: "full", layers: "ground", draw: true, target: "plain" });
  assert.equal(drawSky.execute(ctx).drawCalls, 1); assert.equal(backdrop, 1);
  const frag = f.shader("uniform float uWsSkyEnabled; void main() {}", "ws/stage-compat.glsl", "terrestrial");
  const env = f.executor({ id: "env", type: "composite", frag: "draw.glsl" }, frag);
  env.execute(ctx); assert.equal(binds, 1);
  for (const mode of ["common", null] as const) {
    const common = f.executor({ id: "common", type: "composite", frag: "draw.glsl" },
      f.shader("void main() {}", mode ? "ws/stage-compat.glsl" : null, mode),
      f.shader("void main() {}", "ws/stage-compat.glsl", "common"));
    common.execute(ctx); assert.equal(binds, 1, "only terrestrial fragments bind baked sky");
  }
  const pass = f.executor({ id: "precip", type: "ws-precip", target: "plain", depth: true,
    camera: ["uAltitude + 1", 2, 3], lens: ["time / 2", .2, 100] });
  const compile = f.bank.compile;
  f.bank.compile = () => { throw new Error("expressions must be compiled at setup"); };
  f.bank.set("uAltitude", 4); f.bank.set("time", 6);
  recording.reset(); pass.execute(ctx);
  assert.deepEqual(lastOptions, { depth: true, camera: [5, 2, 3], lens: [3, .2, 100] });
  f.bank.set("uAltitude", 7); f.bank.set("time", 8); pass.execute(ctx);
  assert.deepEqual(lastOptions!.camera, [8, 2, 3]); assert.deepEqual(lastOptions!.lens, [4, .2, 100]);
  assert.equal(precip, 2); f.bank.compile = compile;
  assert.ok(!recording.calls.some(c => c.name === "getUniformLocation"));
  ctx.sky = null; recording.reset(); assert.equal(pass.execute(ctx).drawCalls, 0); assert.equal(recording.calls.length, 0);
  bindSky.execute(ctx); assert.equal(ctx.data.sky, null);
});

test("sim is a no-op; lifecycle is parent-gated and marked by the parent", () => {
  const f = fixture(), { recording } = f;
  const sim = f.executor({ id: "sim", type: "sim", preset: "lens-water-v3" });
  recording.reset(); assert.deepEqual(sim.execute(f.ctx), { drawCalls: 0, complete: true });
  assert.equal(recording.calls.length, 0);
  const pass = f.executor({ id: "once", type: "bake", frag: "draw.glsl", target: "plain" });
  assert.equal(pass.lifecycle.shouldRun(0), true); pass.execute(f.ctx);
  assert.equal(pass.lifecycle.shouldRun(1), true, "execute does not mark lifecycle");
  pass.lifecycle.markRan(1); recording.reset();
  if (pass.lifecycle.shouldRun(2)) pass.execute(f.ctx);
  assert.equal(recording.calls.length, 0); pass.reset();
  assert.equal(pass.lifecycle.shouldRun(3), true);
});

test("separate consumer sees distinct current and history textures across two frames", () => {
  const f = fixture(), target = f.ctx.targets.targets.get("history")!;
  const producer = f.executor({id:"producer", type:"buffer", target:"history", frag:"f.glsl"});
  const consumer = f.executor({id:"consumer", type:"composite", frag:"f.glsl",
    inputs:{uCur:"target:history", uPrev:"target:history:prev"}});
  const initial = target.previous.texture;
  let last = initial;
  for (let frame = 0; frame < 2; frame++) {
    producer.execute(f.ctx);
    f.recording.reset(); consumer.execute(f.ctx);
    const textures = f.recording.calls.filter(c => c.name === "bindTexture").map(c => c.args[1]);
    assert.deepEqual(textures, [target.previous.texture, last]);
    assert.notEqual(textures[0], textures[1]);
    last = target.previous.texture;
  }
});

test("tiled history hides partial back surface through executor replacement and promotion", () => {
  const f = fixture(), target = f.ctx.targets.targets.get("history")!;
  const spec: PassSpec = {id:"tiles", type:"tiled", target:"history", frag:"f.glsl", tiles:[2,2], budgetMs:.25};
  let clock = 0; f.ctx.now = () => clock++;
  const writer = f.executor(spec);
  const consumer = f.executor({id:"consumer", type:"composite", frag:"f.glsl",
    inputs:{uCur:"target:history", uPrev:"target:history:prev"}});
  const promoted = target.previous.texture;
  writer.execute(f.ctx);
  f.recording.reset(); consumer.execute(f.ctx);
  assert.deepEqual(f.recording.calls.filter(c => c.name === "bindTexture").map(c => c.args[1]), [promoted, promoted]);
  const replacement = f.executor(spec); replacement.restoreState(writer.snapshotState());
  for (let i = 0; i < 3; i++) replacement.execute(f.ctx);
  f.recording.reset(); consumer.execute(f.ctx);
  assert.deepEqual(f.recording.calls.filter(c => c.name === "bindTexture").map(c => c.args[1]),
    [target.previous.texture, promoted]);
});

test("self-feedback mesh samples back instead of its promoted framebuffer", () => {
  const f = fixture(), target = f.ctx.targets.targets.get("history")!;
  const pass = f.executor({id:"mesh", type:"mesh", target:"history", topology:"billboard",
    vert:"v.glsl", frag:"f.glsl", inputs:{uCur:"target:history", uPrev:"target:history:prev"}});
  f.recording.reset(); pass.execute(f.ctx);
  assert.deepEqual(f.recording.calls.filter(c => c.name === "bindTexture").map(c => c.args[1]),
    [target.current.texture, target.current.texture]);
});


test("overflow executor is a no-op without a program, uniforms or texture bindings", () => {
  const f = fixture();
  const spec: PassSpec = { id: "overflow", type: "buffer", target: "plain", frag: "f.glsl",
    inputs: Object.fromEntries(Array.from({ length: 6 }, (_, i) => ["uInput" + i, "target:history"])) };
  const pass = createPassExecutor(f.gl, spec, f.bank, { layout: {} });
  f.recording.reset();
  assert.deepEqual(pass.execute(f.ctx), { drawCalls: 0, complete: true });
  pass.reset(); pass.restoreState(pass.snapshotState());
  assert.deepEqual(pass.execute(f.ctx), { drawCalls: 0, complete: true });
  assert.equal(f.recording.calls.length, 0);
  const valid = f.executor({ id: "valid", type: "composite", frag: "f.glsl",
    inputs: { uA: "target:history", uB: "target:plain" } });
  f.recording.reset();
  assert.equal(valid.execute(f.ctx).drawCalls, 1);
  assert.deepEqual(f.recording.calls.filter(c => c.name === "uniform1i").map(c => c.args[1]), [11, 12]);
});
