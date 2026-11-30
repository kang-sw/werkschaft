import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { validateClipV2 } from "./validate.ts";
import { inferValueType } from "./validate-value.ts";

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

assert.ok(standalone.length > 0);
for (const fixture of standalone) {
  test(fixture.name, () => {
    const padding = fixture.padToBytes === undefined ? 0 : fixture.padToBytes - Buffer.byteLength(fixture.json);
    assert.ok(padding >= 0, "fixture already exceeds its padding target");
    const raw = fixture.json + " ".repeat(padding);
    if (fixture.error) {
      assert.throws(() => validateClipV2(raw, fixture.key), (error: unknown) =>
        error instanceof Error && error.message.includes(fixture.error!));
    } else {
      const { document, refs } = validateClipV2(raw, fixture.key);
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
  assert.throws(
    () => validateClipV2('{"schema":"ws-companion-clip/v2","key":"point","steps":[["bone","head",0,0,0,{"__proto__":{}}]]}'),
    /unknown option "__proto__"/,
  );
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
