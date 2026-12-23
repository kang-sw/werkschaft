import test from "node:test";
import assert from "node:assert/strict";
import { VisibleNeighbors } from "./lib/conv-continuation.ts";

test("visible neighbors preserve ordering across append, prepend, replacement and removal", () => {
  const index = new VisibleNeighbors<number>();
  const expected = new Map<string, number>();
  // Includes both steady-state append and arbitrary history insertion.
  for (let i = 0; i < 1600; i++) {
    const n = (i * 997) % 1601;
    const key = String(n).padStart(4, "0");
    index.set(key, n); expected.set(key, n);
  }
  const check = () => {
    const keys = [...expected.keys()].sort();
    assert.equal(index.size, keys.length);
    keys.forEach((key, i) => {
      assert.equal(index.get(key), expected.get(key));
      assert.deepEqual(index.neighbors(key), {
        previous: i ? expected.get(keys[i - 1]!) : undefined,
        next: expected.get(keys[i + 1] ?? ""),
      });
    });
  };
  check();
  for (const key of [...expected.keys()].filter((_, i) => i % 3 === 0)) {
    index.delete(key); expected.delete(key);
  }
  check();
  for (const key of expected.keys()) {
    index.set(key, -1); expected.set(key, -1);
  }
  check();
  index.clear();
  assert.equal(index.size, 0);
  assert.equal(index.get("0001"), undefined);
  assert.deepEqual(index.neighbors("0001"), { previous: undefined, next: undefined });
  index.set("new", 1);
  assert.deepEqual(index.neighbors("new"), { previous: undefined, next: undefined });
});

test("tail and head updates do not search or shift the mounted feed", () => {
  const index = new VisibleNeighbors<number>();
  const tailProbe = new VisibleNeighbors<number>();
  tailProbe.set("0000", 0);
  Object.defineProperty(tailProbe, "before", { value: () => { throw Error("tail append searched the ordered index"); } });
  for (let i = 1; i < 150; i++) tailProbe.set(String(i).padStart(4, "0"), i);
  // Index members scale only with visible rows; hidden records have no slots.
  for (let i = 0; i < 150; i++) index.set(String(i).padStart(4, "0"), i);
  assert.deepEqual(index.neighbors("0149"), { previous: 148, next: undefined });
  index.delete("0000");
  index.delete("0149");
  index.set("0000", 7);
  index.set("0150", 150);
  assert.deepEqual(index.neighbors("0001"), { previous: 7, next: 2 });
  assert.deepEqual(index.neighbors("0148"), { previous: 147, next: 150 });
});
