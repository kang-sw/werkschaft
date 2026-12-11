import assert from "node:assert/strict";
import test from "node:test";
import { unchangedBranches } from "./unchanged.ts";
import type { TopicProjection } from "./types.ts";

test("changed metadata skips untouched hydrated history but not changed descendants", () => {
  const prev = { nodes: {
    topic: { kind: "topic", ref: "topic", match: "section", children: ["head", "history"] },
    head: { kind: "head", ref: "head", match: ".head" },
    history: { kind: "stream", ref: "history", match: ".history", children: ["e1"] },
    e1: { kind: "entry", ref: "entry", match: "#e1", slots: ["rich"] },
  } } as unknown as TopicProjection;
  const next = structuredClone(prev);
  next.nodes.head!.ref = "new-head";
  assert.deepEqual([...unchangedBranches(prev, next)].sort(), ["e1", "history"]);
  next.nodes.e1!.slots = ["changed-rich"];
  assert.deepEqual([...unchangedBranches(prev, next)], []);
  delete next.nodes.e1;
  assert.deepEqual([...unchangedBranches(prev, next)], []);
});
