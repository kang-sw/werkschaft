import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { Harness, VectorRunner } from "./harness.js";

const vectors = JSON.parse(readFileSync(new URL("../../../internal/wsremoterelay/testdata/protocol_vectors_v2.json", import.meta.url)));
assert.equal(vectors.version, 2);
assert.equal(vectors.cases.length, 19);
for (const scenario of vectors.cases) {
  test("canonical v2 vector: " + scenario.name, async t => {
    const h = new Harness(t, vectors.initial_time, { ...vectors.config, ...scenario.config });
    await new VectorRunner(h, vectors.variables, vectors.keys).steps(scenario.steps);
  });
}
