import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import test from "node:test";
import { PACK_LIMITS } from "./manifest-types.ts";
import type { ValidationCode } from "./manifest-types.ts";
import { validateShaderPack } from "./validate.ts";
import type { ShaderPackFile, ShaderPackValidationInput } from "./validate.ts";

const corpusURL = new URL("../../../internal/wsdashboard/testdata/shader-pack/", import.meta.url);
const corpus = JSON.parse(readFileSync(new URL("corpus.json", corpusURL), "utf8")) as {
  cases: Array<{ dir: string; valid: boolean; code?: ValidationCode }>;
};
const known: ValidationCode[] = [
  "json", "schema", "id", "reserved_id", "name", "slots", "params", "camera", "targets", "textures",
  "signals", "cadence", "passes", "pass_type", "sim_preset", "lifecycle", "expr", "reference", "budget",
  "file_missing", "file_name", "file_type", "file_size", "file_count", "pack_size", "data_file",
];
function fixture(dir = "valid/minimal"): ShaderPackFile[] {
  const root = new URL(dir + "/", corpusURL);
  return readdirSync(root, { withFileTypes: true }).map(entry => {
    assert.ok(entry.isFile(), "corpus packs must be flat: " + entry.name);
    const data = readFileSync(new URL(entry.name, root));
    assert.ok(data.length < 40960, entry.name);
    assert.equal(data.includes(13), false, entry.name + " contains CR");
    return { name: entry.name, size: data.length, text: /\.(json|glsl)$/.test(entry.name) ? data.toString("utf8") : undefined };
  });
}
function input(files: ShaderPackFile[]): ShaderPackValidationInput {
  return { manifestText: files.find(f => f.name === "shader-pack.json")?.text ?? "", files };
}
function hasCode(files: ShaderPackFile[], code: ValidationCode): boolean {
  return validateShaderPack(input(files)).issues.some(issue => issue.code === code);
}
function changeManifest(files: ShaderPackFile[], change: (root: Record<string, unknown>) => void): void {
  const file = files.find(f => f.name === "shader-pack.json")!;
  const root = JSON.parse(file.text!) as Record<string, unknown>;
  change(root);
  file.text = JSON.stringify(root);
  file.size = Buffer.byteLength(file.text);
}

test("shared Go/TypeScript conformance corpus", async t => {
  assert.ok(corpus.cases.length);
  const covered = new Set<ValidationCode>();
  for (const c of corpus.cases) await t.test(c.dir, () => {
    const result = validateShaderPack(input(fixture(c.dir)));
    assert.equal(result.ok, c.valid, JSON.stringify(result.issues));
    if (!c.valid) assert.ok(result.issues.some(i => i.code === c.code), JSON.stringify(result.issues));
    for (const issue of result.issues) {
      assert.ok(known.includes(issue.code), JSON.stringify(issue));
      assert.ok(issue.file && issue.message, JSON.stringify(issue));
      assert.equal(typeof issue.path, "string");
    }
    if (c.code) covered.add(c.code);
  });
  for (const code of known) if (!["file_size", "file_count", "pack_size"].includes(code)) assert.ok(covered.has(code), code);
});

test("returns typed manifest, preserves unknown members, and leaves caller input untouched", () => {
  const data = input(fixture("valid/unknown-members")), before = JSON.stringify(data);
  const result = validateShaderPack(data);
  assert.equal(result.ok, true);
  if (result.ok) {
    assert.equal(result.manifest.id, "sample");
    assert.deepEqual(result.manifest.slots, ["companionStage"]);
    assert.deepEqual((result.manifest as unknown as Record<string, unknown>).future, { v: [1, 2] });
  }
  assert.equal(JSON.stringify(data), before);
  assert.deepEqual(validateShaderPack(data), result);
});

test("per-role byte limits and understated size metadata mirror Go", () => {
  for (const [name, cap] of [
    ["shader-pack.json", PACK_LIMITS.maxManifestBytes], ["main.glsl", PACK_LIMITS.maxGlslBytes],
    ["data.json", PACK_LIMITS.maxJsonDataBytes], ["image.png", PACK_LIMITS.maxImageBytes],
    ["image.webp", PACK_LIMITS.maxImageBytes],
  ] as const) for (const delta of [0, 1]) {
    const files = fixture();
    let file = files.find(f => f.name === name);
    if (!file) { file = { name, size: 0, text: name.endsWith(".json") ? "{}" : undefined }; files.push(file); }
    file.size = cap + delta;
    const result = validateShaderPack(input(files));
    if (!delta) assert.equal(result.ok, true, JSON.stringify(result.issues));
    else {
      assert.ok(result.issues.some(i => i.code === "file_size"), name);
      file.text = (file.text ?? "").padEnd(cap + 1, " ");
      file.size = 0;
      assert.ok(hasCode(files, "file_size"), name + " understated size bypass");
    }
  }
});

test("file-count and total-pack limits mirror Go at and above the cap", () => {
  for (const delta of [0, 1]) {
    const files = fixture();
    while (files.length < PACK_LIMITS.maxFiles + delta) files.push({ name: "extra" + files.length + ".glsl", size: 0 });
    assert.equal(hasCode(files, "file_count"), delta === 1);
    if (!delta) assert.equal(validateShaderPack(input(files)).ok, true);
    const sized = fixture();
    let remaining = PACK_LIMITS.maxPackBytes + delta - sized.reduce((total, f) => total + f.size, 0);
    while (remaining > 0) {
      const size = Math.min(remaining, PACK_LIMITS.maxImageBytes);
      sized.push({ name: "image" + sized.length + ".png", size });
      remaining -= size;
    }
    assert.equal(hasCode(sized, "pack_size"), delta === 1);
    if (!delta) assert.equal(validateShaderPack(input(sized)).ok, true);
  }
});

test("indexed vertex and instance record budgets mirror Go", () => {
  for (const [name, cap] of [["geometry.json", PACK_LIMITS.maxMeshVertices], ["instances.json", PACK_LIMITS.maxMeshInstances]] as const) {
    for (const delta of [0, 1]) {
      const files = fixture("valid/indexed"), file = files.find(f => f.name === name)!;
      file.text = JSON.stringify({ widths: [1], data: new Array<number>(cap + delta).fill(0), ...(name === "geometry.json" ? { indices: [0, 1, 2] } : {}) });
      file.size = Buffer.byteLength(file.text);
      assert.equal(hasCode(files, "budget"), delta === 1);
      if (!delta) assert.equal(validateShaderPack(input(files)).ok, true);
    }
  }
});

test("file presence, duplicate names, negative size, Unicode byte accounting and JSON overflow", () => {
  const missing = fixture().filter(f => f.name !== "shader-pack.json");
  assert.ok(hasCode(missing, "file_missing"));
  const duplicate = fixture(); duplicate.push({ ...duplicate[0]! });
  assert.ok(hasCode(duplicate, "file_name"));
  const negative = fixture(); negative[0]!.size = -1;
  assert.ok(hasCode(negative, "file_size"));
  const unicode = fixture(); unicode.push({ name: "extra.glsl", size: 0, text: "🌊".repeat(PACK_LIMITS.maxGlslBytes / 4 + 1) });
  assert.ok(hasCode(unicode, "file_size"));
  const overflow = fixture(), manifest = overflow.find(f => f.name === "shader-pack.json")!;
  manifest.text = manifest.text!.trimEnd().slice(0, -1) + ',"future":1e999}';
  assert.ok(hasCode(overflow, "json"));
  const unused = fixture(); unused.push({ name: "unused.json", size: 17, text: '{"future":1e999}' });
  assert.equal(validateShaderPack(input(unused)).ok, true, "json.Valid accepts an unused overflowing JSON number");
});

test("independent issues, Unicode character limits and namespace/reference edge cases", () => {
  const files = fixture();
  changeManifest(files, root => Object.assign(root, { schema: "wrong", id: "off", name: "", slots: [], passes: [] }));
  for (const code of ["schema", "reserved_id", "name", "slots", "passes"] as const) assert.ok(hasCode(files, code), code);
  const unicode = fixture();
  changeManifest(unicode, root => { root.name = "🌊".repeat(64); });
  assert.equal(validateShaderPack(input(unicode)).ok, true);
  changeManifest(unicode, root => { root.name = "🌊".repeat(65); });
  assert.ok(hasCode(unicode, "name"));
  for (const [key, value, code] of [
    ["id", "sample\n", "id"], ["params", { ["p\n"]: { type: "float", default: 1 } }, "name"],
    ["signals", [{ name: "a", type: "expr", expr: "b_epoch" }, { name: "b", type: "edge", input: "time", threshold: 0 }], "signals"],
    ["targets", { history: { size: "full", pingPong: true } }, null],
  ] as const) {
    const pack = fixture();
    changeManifest(pack, root => { root[key] = value; });
    if (code) assert.ok(hasCode(pack, code));
    else assert.equal(validateShaderPack(input(pack)).ok, true);
  }
  const builtin = fixture();
  changeManifest(builtin, root => { root.passes = [{ id: "out", type: "composite", frag: "main.glsl", inputs: { uTex: "texture:constructor" } }]; });
  assert.ok(hasCode(builtin, "reference"), "prototype properties are not declarations");
});
