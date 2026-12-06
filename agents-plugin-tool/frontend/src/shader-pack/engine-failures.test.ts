import assert from "node:assert/strict";
import test from "node:test";
import { createShaderPackEngine } from "./engine.ts";
import { createSkySamplerBinder, skySamplerCacheMarker, releaseSkySamplerTexturesSince } from "./sky-samplers.ts";
import { recordingGL } from "./testing/recording-gl.ts";
import { fakeSky, hostFrame, pack } from "./testing/engine-fixtures.ts";

test("fallback sampler allocation/setup failures delete every partially allocated handle", () => {
  for (const failure of [1, 2, 3, 4]) {
    const r = recordingGL(); let creates = 0;
    const gl = new Proxy(r.gl, { get(target, key) {
      const value = Reflect.get(target, key);
      if (key === "createTexture") return () => { creates++; return creates === failure ? null : target.createTexture(); };
      if (key === "texImage3D" && failure === 4) return () => { throw new Error("fallback upload failed"); };
      return value;
    } });
    assert.throws(() => createSkySamplerBinder(gl, {} as WebGLProgram), /allocation|upload/);
    assert.equal(r.calls.filter(c => c.name === "createTexture").length, r.calls.filter(c => c.name === "deleteTexture").length);
    assert.equal(skySamplerCacheMarker(gl), null);
  }
});

test("sampler rollback markers release a new trio and preserve an active trio", () => {
  const r = recordingGL();
  const before = skySamplerCacheMarker(r.gl); createSkySamplerBinder(r.gl, {} as WebGLProgram);
  const active = skySamplerCacheMarker(r.gl); assert.ok(active);
  r.reset(); createSkySamplerBinder(r.gl, {} as WebGLProgram); releaseSkySamplerTexturesSince(r.gl, active);
  assert.equal(r.calls.filter(c => c.name === "deleteTexture").length, 0);
  releaseSkySamplerTexturesSince(r.gl, before); assert.equal(r.calls.filter(c => c.name === "deleteTexture").length, 3);
});

test("link errors use a structured code when the driver message does not say link", async () => {
  const r = recordingGL({ failLink: "MISMATCH", linkLog: "varying precision does not match" });
  const engine = createShaderPackEngine(r.gl, { slot: "gallery" });
  const source = pack({}, { "out.glsl": "precision highp float; float MISMATCH;\nvoid main(){}" });
  const outcome = await engine.setShaderPack(source);
  assert.ok(!outcome.ok && "issues" in outcome); assert.equal(outcome.issues[0]!.code, "link");
  assert.equal(r.calls.filter(c => c.name === "createProgram").length, r.calls.filter(c => c.name === "deleteProgram").length);
  engine.dispose();
});

test("an empty host precipitation draw still restores the GL state it touched", async () => {
  const r = recordingGL(), fake = fakeSky(); fake.sky.drawPrecipitation = () => false;
  const engine = createShaderPackEngine(r.gl, { slot: "gallery", sky: fake.sky });
  const source = pack({ passes: [
    { id: "sky", type: "ws-sky", profile: "full", layers: "ground" },
    { id: "rain", type: "ws-precip", target: "screen" },
  ] });
  assert.equal((await engine.setShaderPack(source)).ok, true);
  r.reset(); engine.render(hostFrame());
  assert.equal(engine.stats().drawCalls, 0);
  assert.equal(r.calls.filter(c => c.name === "depthMask").at(-1)!.args[0], true);
  assert.ok(r.calls.some(c => c.name === "disable" && c.args[0] === r.gl.SCISSOR_TEST)); engine.dispose();
});
