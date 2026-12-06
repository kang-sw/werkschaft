import assert from "node:assert/strict";
import test from "node:test";
import { compileRevision } from "./programs.ts";
import type { ProgramUnit } from "./programs.ts";
import { resolveShader } from "./glsl-include.ts";
import type { ResolvedShader } from "./glsl-include.ts";
import { recordingGL } from "./testing/recording-gl.ts";

function resolved(source = "void main() {}", name = "main.glsl"): ResolvedShader {
  const result = resolveShader(name, { [name]: source });
  if (!("source" in result)) throw new Error(result.message);
  return result;
}
function unit(key: string, source?: string): ProgramUnit { return { key, frag: resolved(source) }; }

for (const failure of ["compile", "link"] as const) test(`${failure} failure in program 3 rolls back all four programs, preserving the bound old revision`, () => {
  const r = recordingGL(), gl = r.gl;
  const old = compileRevision(gl, [unit("oldA"), unit("oldB")]);
  assert.equal(old.poll(), "ready");
  const table = old.commit(); gl.useProgram(table.get("oldB")!);
  const current = r.currentProgram;
  if (failure === "compile") r.options.failCompile = "BROKEN"; else r.options.failLink = "BROKEN";
  r.reset();
  const revision = compileRevision(gl, [unit("a"), unit("b"), unit("c", "void main() { BROKEN; }"), unit("d")]);
  const createdPrograms = r.calls.filter(c => c.name === "createProgram").length;
  const createdShaders = r.calls.filter(c => c.name === "createShader").length;
  assert.equal(createdPrograms, 4); assert.equal(createdShaders, 8);
  const status = revision.poll();
  assert.equal(typeof status, "object");
  assert.equal(typeof status === "object" && status.code, failure);
  assert.throws(() => revision.commit(), /not ready/);
  assert.equal(r.calls.filter(c => c.name === "deleteProgram").length, 4);
  assert.equal(r.calls.filter(c => c.name === "deleteShader").length, 8);
  for (const p of table.values()) assert.ok(!r.calls.some(c => c.name === "deleteProgram" && c.args[0] === p));
  assert.equal(r.currentProgram, current);
  assert.equal(r.calls.filter(c => c.name === "useProgram").length, 0);
  const deleted = r.calls.filter(c => c.name.startsWith("delete")).length;
  revision.abort(); assert.deepEqual(revision.poll(), status);
  assert.equal(r.calls.filter(c => c.name.startsWith("delete")).length, deleted);
});

test("parallel path polls completion on every program without blocking status queries", () => {
  const r = recordingGL({ parallel: true }), gl = r.gl;
  const revision = compileRevision(gl, [unit("a"), unit("b")], { parallel: gl.getExtension("KHR_parallel_shader_compile") });
  assert.throws(() => revision.commit(), /not ready/);
  for (let i = 0; i < 2; i++) assert.equal(revision.poll(), "pending");
  assert.equal(r.calls.filter(c => c.name === "getShaderParameter").length, 0);
  assert.equal(r.calls.filter(c => c.name === "getProgramParameter" && c.args[1] === gl.LINK_STATUS).length, 0);
  assert.equal(r.calls.filter(c => c.name === "getProgramParameter" && c.args[1] !== gl.LINK_STATUS).length, 4);
  r.parallelComplete = true; assert.equal(revision.poll(), "ready");
  const table = revision.commit(); assert.equal(table.size, 2);
  assert.equal(r.calls.filter(c => c.name === "deleteShader").length, 4);
  assert.equal(r.calls.filter(c => c.name === "deleteProgram").length, 0);
  revision.abort(); assert.equal(r.calls.filter(c => c.name === "deleteProgram").length, 0);
  assert.throws(() => revision.commit(), /not ready/);
  assert.equal(r.calls.filter(c => c.name === "useProgram").length, 0);
  const vertexSource = r.calls.find(c => c.name === "shaderSource")!.args[1] as string;
  assert.match(vertexSource, /layout\s*\(location\s*=\s*0\)\s*in vec2 aPos/);
  assert.doesNotMatch(vertexSource, /\bout\s+vec/);
});

test("compile log maps generated lines to included pack file and line", () => {
  const source = resolveShader("world.glsl", { "world.glsl": "void main() {\n#include \"body.glsl\"\n}", "body.glsl": "BROKEN;" });
  assert.ok("source" in source);
  const r = recordingGL({ failCompile: "BROKEN", compileLog: "ERROR: 0:3: invalid token" });
  const revision = compileRevision(r.gl, [{ key: "world", frag: source }]);
  const status = revision.poll();
  assert.ok(typeof status === "object");
  assert.equal(status.error.file, "body.glsl"); assert.equal(status.error.line, 1);
  assert.match(status.error.message, /body.glsl:1: invalid token/);
});

test("custom vertex failure uses vertex map; abort and context loss delete pending resources", () => {
  const r = recordingGL({ failCompile: "BAD_VERTEX" }), gl = r.gl;
  const tx = compileRevision(gl, [{ key: "mesh", vert: resolved("BAD_VERTEX", "mesh.vert.glsl"), frag: resolved() }]);
  const result = tx.poll(); assert.ok(typeof result === "object"); assert.equal(result.error.file, "mesh.vert.glsl");
  for (const lost of [false, true]) {
    r.reset(); r.contextLost = false;
    const pending = compileRevision(gl, [unit("a"), unit("b")], { parallel: { COMPLETION_STATUS_KHR: 1234 } });
    if (lost) { r.contextLost = true; assert.ok(typeof pending.poll() === "object"); } else pending.abort();
    assert.equal(r.calls.filter(c => c.name === "deleteProgram").length, 2);
    assert.equal(r.calls.filter(c => c.name === "deleteShader").length, 4);
    assert.throws(() => pending.commit(), /not ready/);
  }
});

test("shared stub rejects unsupported calls and reports extension toggles", () => {
  const r = recordingGL({ float: false });
  assert.equal(r.gl.getExtension("EXT_color_buffer_float"), null);
  assert.equal(r.gl.getExtension("KHR_parallel_shader_compile"), null);
  assert.throws(() => r.gl.finish(), /unsupported recording GL/);
});
