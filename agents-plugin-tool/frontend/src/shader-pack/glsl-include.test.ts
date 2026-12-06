import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { resolveShader, mapCompileLog } from "./glsl-include.ts";
import type { ResolvedShader, ShaderIncludeError, ShaderProgramIncludes } from "./glsl-include.ts";
import { ENV_GLSL, envGlsl } from "./glsl-env.ts";
import { STAGE_COMPAT, stageCompatGlsl } from "./glsl-stage-compat.ts";
import { GL3_COMMON_HEADER, GL3_FRAG_HELPERS, FS_QUAD_VERT } from "../companion-stage/shader-common.ts";
import { TERRESTRIAL_SKY_HEADER, TERRESTRIAL_SKY_HELPERS } from "../companion-stage/sky-adapter.ts";
import type { ParamSpec } from "./manifest-types.ts";

function resolved(result: ResolvedShader | ShaderIncludeError): ResolvedShader {
  assert.ok("source" in result, JSON.stringify(result));
  return result;
}
function error(result: ResolvedShader | ShaderIncludeError, file: string, line: number, pattern: RegExp) {
  assert.ok("message" in result);
  assert.equal(result.file, file); assert.equal(result.line, line); assert.match(result.message, pattern);
}

test("engine and pack includes expand once, with exact physical line maps", () => {
  const r = resolved(resolveShader("world.glsl", {
    "world.glsl": '#include "math.glsl"\n#include "math.glsl"\n#include <ws/env.glsl>\nvoid main(){}',
    "math.glsl": '#include <ws/env.glsl>\nfloat localMath(){return 1.;}',
  }));
  assert.ok(r.source.startsWith("#version 300 es\n"));
  assert.equal(r.source.match(/#version/g)?.length, 1);
  assert.equal(r.source.match(/float localMath/g)?.length, 1);
  assert.equal(r.source.match(/vec3 sampleWsSky/g)?.length, 1);
  assert.equal(r.source.split("\n").length, r.lineMap.length - 1);
  const at = r.source.split("\n").findIndex(l => l.includes("float localMath")) + 1;
  assert.deepEqual(r.lineMap[at], { file: "math.glsl", line: 2 });
  assert.equal(r.engineInclude, "ws/env.glsl");
});

test("include errors carry the offending file, line and chain", () => {
  error(resolveShader("a.glsl", { "a.glsl": '\n#include "b.glsl"', "b.glsl": '#include "a.glsl"' }),
    "b.glsl", 1, /a.glsl -> b.glsl -> a.glsl/);
  error(resolveShader("a.glsl", { "a.glsl": '\n#include "missing.glsl"' }), "a.glsl", 2, /missing.glsl/);
  error(resolveShader("missing.glsl", {}), "missing.glsl", 1, /missing/);
  error(resolveShader("a.glsl", { "a.glsl": '#include "../bad.glsl"' }), "a.glsl", 1, /Invalid/);
  error(resolveShader("a.glsl", { "a.glsl": '#include <ws/missing.glsl>' }), "a.glsl", 1, /Unknown/);
  error(resolveShader("a.glsl", { "a.glsl": "#include broken" }), "a.glsl", 1, /Malformed/);
  const files: Record<string, string> = {};
  for (let i = 0; i < 4; i++) files[i + ".glsl"] = '#include "' + (i + 1) + '.glsl"';
  files["4.glsl"] = "void main(){}";
  resolved(resolveShader("0.glsl", files)); // Four nested pack includes are allowed.
  files["4.glsl"] = '#include "5.glsl"'; files["5.glsl"] = "";
  error(resolveShader("0.glsl", files), "4.glsl", 1, /depth exceeds 4.*0.glsl -> 1.glsl -> 2.glsl -> 3.glsl -> 4.glsl -> 5.glsl/);
});

test("engine ABI exclusion names the second include, including across shader stages", () => {
  for (const [first, second] of [["env", "stage-compat"], ["stage-compat", "env"]]) {
    error(resolveShader("world.glsl", {
      "world.glsl": '#include <ws/' + first + '.glsl>\n#include "inner.glsl"',
      "inner.glsl": '\n\n#include <ws/' + second + '.glsl>',
    }), "inner.glsl", 3, /mutually exclusive/);
  }
  const program: ShaderProgramIncludes = {};
  resolved(resolveShader("vert.glsl", { "vert.glsl": "#include <ws/env.glsl>" }, { stage: "vertex", program }));
  error(resolveShader("frag.glsl", { "frag.glsl": "\n#include <ws/stage-compat.glsl>" }, { program }),
    "frag.glsl", 2, /mutually exclusive/);
  assert.equal(program.engineInclude, "ws/env.glsl");
  resolved(resolveShader("frag.glsl", { "frag.glsl": "#include <ws/env.glsl>" }, { program }));
});

test("pack #version is refused; comment directives are inert", () => {
  error(resolveShader("world.glsl", { "world.glsl": '// header\n # version 300 es' }), "world.glsl", 2, /#version/);
  error(resolveShader("world.glsl", { "world.glsl": '#include "nested.glsl"', "nested.glsl": "\n#version 300 es" }),
    "nested.glsl", 2, /#version/);
  const r = resolved(resolveShader("a.glsl", {
    "a.glsl": '/*\n#version 300 es\n#include <ws/env.glsl>\n*/ #include "b.glsl"\nvoid main(){}',
    "b.glsl": "// #version 300 es\nfloat b = 1.;",
  }));
  assert.equal(r.engineInclude, null);
  assert.match(r.source, /float b = 1/);
  assert.equal(r.source.includes("/*"), false); // Comments stripped without changing source line ownership.
});

test("driver compile logs map nested files and lines after multi-line engine expansion", () => {
  const r = resolved(resolveShader("world.glsl", {
    "world.glsl": '// header\n#include <ws/stage-compat.glsl>\n#include "math.glsl"\nvoid main(){bad();}',
    "math.glsl": "\nfloat x = broken();",
  }));
  const lines = r.source.split("\n");
  const world = lines.findIndex(l => l.includes("void main")) + 1;
  const math = lines.findIndex(l => l.startsWith("float x = broken")) + 1;
  for (const log of [
    `ERROR: 0:${world}: bad call`,       // ANGLE / Chrome / WebKit
    `ERROR: 0:${world}:12: bad call`,    // WebKit with column
    `ERROR: 0:${world}(12): bad call`,
    `0:${world}(12): bad call`,         // Firefox / Mesa
    `0(${world}) : bad call`,           // Desktop GL
  ]) assert.equal(mapCompileLog(log, r.lineMap), "world.glsl:4: bad call");
  assert.equal(mapCompileLog(`ERROR: 0:${math}: broken\nunknown driver message`, r.lineMap),
    "math.glsl:2: broken\nunknown driver message");
  assert.equal(mapCompileLog("ERROR: 0:99999: untouched", r.lineMap), "ERROR: 0:99999: untouched");
  const engine = r.lineMap.findIndex(l => l?.file === "<ws/stage-compat.glsl>" && l.line === 10);
  assert.equal(mapCompileLog(`ERROR: 0:${engine}: engine error`, r.lineMap), "<ws/stage-compat.glsl>:10: engine error");
});

test("stage selector preserves exact production chunks and vertex safety", () => {
  const strip = (s: string) => s.replace(/^#version 300 es\n/, "");
  assert.ok(STAGE_COMPAT.includes(strip(TERRESTRIAL_SKY_HEADER) + TERRESTRIAL_SKY_HELPERS));
  const common = resolved(resolveShader("lens.glsl", {
    "lens.glsl": "#pragma ws stage_compat(common)\n#include <ws/stage-compat.glsl>\nvoid main(){}",
  }));
  assert.equal(common.stageCompat, "common");
  assert.ok(common.source.includes(strip(GL3_COMMON_HEADER) + GL3_FRAG_HELPERS));
  assert.equal(common.source.includes("sampleBakedSkyRGBA"), false);
  assert.deepEqual(common.lineMap.at(-1), { file: "lens.glsl", line: 3 });
  const terrestrial = resolved(resolveShader("world.glsl", { "world.glsl": "#include <ws/stage-compat.glsl>" }));
  assert.equal(terrestrial.stageCompat, "terrestrial");
  const vertex = stageCompatGlsl({}, "vertex");
  assert.ok(vertex.startsWith(strip(GL3_COMMON_HEADER)));
  assert.equal(vertex.includes("gl_FragCoord"), false);
  assert.equal(vertex.includes("sampleBakedSkyRGBA"), false);
  assert.ok(FS_QUAD_VERT.startsWith("#version 300 es"));
  error(resolveShader("a.glsl", { "a.glsl": "#include <ws/stage-compat.glsl>\n#pragma ws stage_compat(common)" }),
    "a.glsl", 2, /must precede/);
  error(resolveShader("a.glsl", { "a.glsl": "#pragma ws stage_compat(unknown)" }), "a.glsl", 1, /Unknown/);
  for (const [file, imports] of [
    ["glsl-stage-compat.ts", ["../companion-stage/shader-common.ts", "../companion-stage/sky-adapter.ts"]],
    ["glsl-env.ts", ["../scenery/sky-shaders.ts"]],
  ] as const) {
    const source = readFileSync(new URL(file, import.meta.url), "utf8");
    for (const name of imports) assert.ok(source.includes('from "' + name + '"'));
    assert.equal(source.includes("float hash21("), false, "production functions must be imported");
  }
});

test("env params follow manifest types, with bool uniforms and color vec3", () => {
  const params: Record<string, ParamSpec> = {
    amount: { type: "float", default: 1 }, count: { type: "int", default: 2 },
    enabled: { type: "bool", default: true }, offset: { type: "vec2", default: [0, 0] },
    axis: { type: "vec3", default: [0, 0, 0] }, color: { type: "color", default: [1, 1, 1] },
    rect: { type: "vec4", default: [0, 0, 0, 0] },
  };
  const r = resolved(resolveShader("env.glsl", { "env.glsl": "#include <ws/env.glsl>" }, { params }));
  for (const [name, p] of Object.entries(params)) {
    assert.ok(r.source.includes(`uniform ${p.type === "color" ? "vec3" : p.type} uParam_${name};`));
  }
  assert.match(ENV_GLSL, /uWsSkyEnabled < 0.5\) return vec3\(0.0\)/);
  assert.match(envGlsl({}, "vertex"), /^#define WS_VERTEX_SHADER\n/);
  assert.match(ENV_GLSL, /#ifndef WS_VERTEX_SHADER\nvec3 skyGrade/);
});
