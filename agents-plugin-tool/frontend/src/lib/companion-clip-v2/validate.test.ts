import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { validateClipV2 } from "./validate.ts";
import { inferValueType } from "./validate-value.ts";
import { compileClip, compileClosure } from "./compile.ts";
import { loadClipClosure } from "./closure.ts";
import type { ResolvedClip } from "./closure.ts";
import { createGizmoDrag } from "../companion-rig-studio-author/gizmo.ts";
import { recompileStudioAsset } from "../companion-rig-studio-author/asset.ts";
import * as engine from "../../companion-clip-v2.ts";

interface Fixture {
  name: string;
  json: string;
  key?: string;
  error?: string;
  refs?: string[];
  padToBytes?: number;
}

const { standalone } = JSON.parse(readFileSync(new URL(
  "../../../../internal/wsdashboard/testdata/companion-clip-v2-conformance.json", import.meta.url,
), "utf8")) as { standalone: Fixture[] };

// Temporary legacy-corpus bridge until the Go parity leaf updates the shared
// conformance expectations. Keep every changed expectation together here.
const relaxedLegacyWarnings = new Map<string, string[]>([
  ["unknown header", ['unknown header field "duration_s"; ignored']],
  ["mask member must be known", ['unknown mask member "wing_root"; ignored']],
  ["relative at rejected", ['steps[0]: unknown opcode "+"; step ignored']],
  ["IK foot effector reserved", ['steps[0]: effector "foot_l" is reserved; step ignored']],
  ["unknown option", ['steps[0]: unknown option "w" for bone; ignored']],
  ["prototype property is an unknown own option", ['steps[0]: unknown option "__proto__" for expr; ignored']],
  ["reflex channel must be known", ['steps[0]: unknown reflex channel "wind"; step ignored']],
]);

assert.ok(standalone.length > 0);
for (const fixture of standalone) {
  test(fixture.name, () => {
    const padding = fixture.padToBytes === undefined ? 0 : fixture.padToBytes - Buffer.byteLength(fixture.json);
    assert.ok(padding >= 0, "fixture already exceeds its padding target");
    const raw = fixture.json + " ".repeat(padding);
    const relaxedWarnings = relaxedLegacyWarnings.get(fixture.name);
    if (fixture.error && !relaxedWarnings) {
      assert.throws(() => validateClipV2(raw, fixture.key), (error: unknown) =>
        error instanceof Error && error.message.includes(fixture.error!));
    } else {
      const { document, refs, warnings } = validateClipV2(raw, fixture.key);
      assert.deepEqual(warnings, relaxedWarnings ?? []);
      assert.deepEqual(refs, fixture.refs ?? []);
      assert.deepEqual(JSON.parse(JSON.stringify(document)), JSON.parse(raw));
    }
  });
}

test("header and nested object maps contain only own keys", () => {
  const { document } = validateClipV2(String.raw`{
    "schema":"ws-companion-clip/v2", "key":"point",
    "steps":[["pose",{"head":[0,0,0]},{"ease":"linear"}]]
  }`);
  assert.equal(document.key, "point");
  const [step] = document.steps;
  for (const object of [document, step?.[1], step?.[2]]) {
    assert.equal(Object.getPrototypeOf(object), null);
    assert.equal(Reflect.get(object as object, "constructor"), undefined);
  }
  const own = validateClipV2('{"schema":"ws-companion-clip/v2","key":"point","steps":[["bone","head",0,0,0,{"__proto__":{}}]]}');
  assert.deepEqual(own.warnings, ['steps[0]: unknown option "__proto__" for bone; ignored']);
  const options = own.document.steps[0]![5] as object;
  assert.equal(Object.getPrototypeOf(options), null);
  assert.ok(Object.hasOwn(options, "__proto__"));
  assert.equal(Reflect.get(options, "constructor"), undefined);
});

test("JSON limits and duplicate keys use decoded UTF-8 text", () => {
  const raw = '{"schema":"ws-companion-clip/v2","key":"point","steps":[["mark","' + "🦴".repeat(65_536) + '"]]}';
  assert.ok(raw.length < (256 << 10));
  assert.throws(() => validateClipV2(raw), /256 KiB/);
  assert.throws(() => validateClipV2('{"key":"point","k\\u0065y":"walk"}'), /duplicate key "key"/);
  assert.throws(() => validateClipV2('{"\uD800":0}'), /UTF-8/);
  assert.throws(() => validateClipV2('{"\\uD800":0,"�":1}'), /duplicate key/);
});

test("value type inference for dynamic compiler slots", () => {
  assert.equal(inferValueType(["x", ["pos_of", "hand_l"]]), "Scalar");
  assert.equal(inferValueType(["sub", ["pos_of", "hand_l"], ["pos_of", "hand_r"]]), "Vec3");
  assert.equal(inferValueType(["add", ["pos_of", "hand_l"], [0, ["sig", "speech.amp"], 0]]), "Point");
  assert.throws(() => inferValueType(["mul", [1e200, 0, 0], 1e200]), /non-finite constant expression/);
  assert.throws(() => inferValueType(Array(3)), /expected a number/);
});

interface RelaxationFixture {
  name: string;
  clip: unknown;
  expect: { warnings: string[]; error: string | null; duration: number | null };
}

const relaxation = JSON.parse(readFileSync(new URL(
  "../../../../internal/wsdashboard/testdata/companion-clip-v2-relaxation.json", import.meta.url,
), "utf8")) as RelaxationFixture[];
assert.ok(relaxation.length > 0);

function assetMap(refs: readonly string[]): Map<string, ResolvedClip> {
  const document = validateClipV2('{"schema":"ws-companion-clip/v2","key":"fixture","dur":0.1,"steps":[]}').document;
  return new Map(refs.map(ref => [ref, { source: ref.startsWith("std:") ? "std" : "v2", document, refs: [] }]));
}

for (const fixture of relaxation) {
  test("relaxation parity: " + fixture.name, () => {
    const raw = JSON.stringify(fixture.clip);
    if (fixture.expect.error !== null) {
      assert.equal(fixture.expect.duration, null);
      assert.throws(() => validateClipV2(raw), (error: unknown) =>
        error instanceof Error && error.message.includes(fixture.expect.error!));
      return;
    }
    const { document, refs, warnings } = validateClipV2(raw);
    assert.deepEqual(warnings, fixture.expect.warnings);
    assert.deepEqual(JSON.parse(JSON.stringify(document)), fixture.clip);
    const before = JSON.stringify(document);
    assert.equal(compileClip(document, assetMap(refs)).duration, fixture.expect.duration);
    assert.equal(JSON.stringify(document), before, "compilation preserves raw AST");
  });
}

test("relaxed options compile to defaults and masks narrow without widening", () => {
  const { document } = validateClipV2(JSON.stringify({
    schema: "ws-companion-clip/v2", key: "defaults", mask: ["head", "wing"],
    steps: [["ik", "hand_l", ["pos_of", "desk"], {
      tip: "future", solver: "future", ease: "future", pos: { malformed: true }, dur: 0.1,
    }]],
  }));
  const compiled = compileClip(document, new Map());
  assert.deepEqual(compiled.mask, ["head"]);
  const cue = compiled.tracks.get("ik:hand_l")![0]!;
  assert.equal(cue.kind, "ik");
  if (cue.kind !== "ik") return;
  assert.equal(cue.tip, "wrist");
  assert.equal(cue.solver, "two_bone");
  assert.equal(cue.ease, undefined);
  assert.deepEqual(compileClip({ ...document, mask: "future" as "touched" }, new Map()).mask, []);
});

test("ignored steps cannot change time, create tracks, marks or duration", () => {
  const { document } = validateClipV2(JSON.stringify({
    schema: "ws-companion-clip/v2", key: "skip",
    steps: [["at", 0.1], ["future_at", 500, { dur: 500 }],
      ["ik", "tail", ["pin"], { dur: 500 }], ["bone", "head", 0, 0, 0]],
  }));
  const compiled = compileClip(document, new Map());
  assert.equal(compiled.duration, 100);
  assert.equal(compiled.tracks.size, 1);
  assert.equal(compiled.tracks.get("bone:head")![0]!.tick, 100);
  assert.deepEqual(compiled.marks, []);
});

test("blend loop true uses relaxed direct duration of its referenced clip", async () => {
  const clips = {
    root: { schema: "ws-companion-clip/v2", key: "root", dur: 1, steps: [["blend", "child", { loop: true }]] },
    child: { schema: "ws-companion-clip/v2", key: "child", steps: [
      ["bone", "head", 0, 0, 0, { dur: 0.1 }],
      ["future_move", { dur: 500 }], ["ik", "tail", ["pin"], { dur: 500 }],
    ] },
  };
  const closure = await loadClipClosure("root", (_source, ref) => JSON.stringify(clips[ref as keyof typeof clips]));
  const program = compileClosure(closure);
  assert.equal(program.clips.get("child")!.duration, 100);
  assert.deepEqual(program.clips.get("root")!.blends[0]!.loop, [0, 100]);
});

test("palm-only anchors join stage dependencies and stay separately identifiable", () => {
  const { document } = validateClipV2(JSON.stringify({
    schema: "ws-companion-clip/v2", key: "palm",
    steps: [["ik", "hand_l", ["pos_of", "desk#wrist"], {
      pole: ["pos_of", "desk#elbow"], palm_index: ["rel", "phone#index", 0, 0, 0],
      palm_little: ["add", ["pos_of", "phone#little"], [0, ["sig", "speech.amp"], 0]], dur: 0.1,
    }]],
  }));
  const compiled = compileClip(document, new Map());
  const cue = compiled.tracks.get("ik:hand_l")![0]!;
  assert.equal(cue.kind, "ik");
  if (cue.kind !== "ik") return;
  assert.ok(cue.palmIndex);
  assert.ok(cue.palmLittle);
  assert.deepEqual(cue.palmAnchors?.map(anchor => anchor.name), ["phone#index", "phone#little"]);
  assert.deepEqual(cue.anchors.map(anchor => anchor.name), ["desk#wrist", "desk#elbow", "phone#index", "phone#little"]);
  assert.equal(compiled.reactive, true);
});

test("palm anchors participate in compile-time multi-cue cycle guard", () => {
  const { document } = validateClipV2(JSON.stringify({
    schema: "ws-companion-clip/v2", key: "cycle",
    steps: [["prop", "phone", ["attach", "palm_l"]],
      ["ik", "hand_l", ["pos_of", "desk"], {
        palm_index: ["pos_of", "phone#index"], palm_little: ["pos_of", "phone#little"],
      }]],
  }));
  assert.throws(() => compileClip(document, new Map()), /cyclic IK\/prop anchors/);
});

test("supported Rig Studio rewrite preserves unknown header, opcode and option", async () => {
  const raw = {
    schema: "ws-companion-clip/v2", key: "rewrite", future_header: { retained: [1, 2, 3] },
    steps: [["future_move", "payload", { dur: 500 }],
      ["ik", "hand_l", ["pos_of", "desk"], { future_option: { retained: true }, dur: 0.1 }]],
  };
  const checked = validateClipV2(JSON.stringify(raw));
  const before = JSON.stringify(checked.document);
  const drag = createGizmoDrag(checked.document, 1, "target", { rotation: [0, 0, 0, 1] });
  const result = drag.finish({ kind: "world-delta", delta: [0.1, 0.2, 0.3] });
  assert.equal(result.ok, true);
  assert.equal(JSON.stringify(checked.document), before);
  const rewritten = JSON.parse(JSON.stringify(result.document)) as typeof raw;
  assert.deepEqual(Reflect.get(rewritten, "future_header"), raw.future_header);
  assert.deepEqual(rewritten.steps[0], raw.steps[0]);
  assert.deepEqual(Reflect.get(rewritten.steps[1]![3] as object, "future_option"), { retained: true });
  assert.deepEqual(Reflect.get(rewritten.steps[1]![3] as object, "offset"), [0.1, 0.2, 0.3]);
  const rechecked = validateClipV2(JSON.stringify(result.document));
  assert.deepEqual(rechecked.warnings, checked.warnings);
  assert.equal(compileClip(rechecked.document, new Map()).duration, 100);
  const closure = await loadClipClosure("rewrite", () => JSON.stringify(raw));
  const asset = recompileStudioAsset({
    engine, document: checked.document, program: compileClosure(closure), duration: 0.1, loop: null,
  }, result.document);
  assert.deepEqual(JSON.parse(asset.raw!), rewritten);
  assert.deepEqual(JSON.parse(JSON.stringify(asset.document)), rewritten);
  assert.equal(asset.duration, 0.1);
});
