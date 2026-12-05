import test from "node:test";
import assert from "node:assert/strict";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import {
  createKeyframeLocks, keyframeLockStorageKey, LockedKeyframeError, type LockStorage,
} from "./locks.ts";
import {
  insertKeyframe, deleteKeyframe, retimeKeyframe, duplicateKeyframe, setKeyframeEasing, matchSeam, readKeyframes,
} from "./timeline-ops.ts";

function doc(): ClipV2Document {
  return {
    schema: "ws-companion-clip/v2", key: "wave", dur: 5, loop: [1, 3],
    steps: [["at", 1], ["pose", { head: [10, 20, 30], leftHand: [1, 2, 3] }],
      ["at", 2], ["bone", "head", 4, 5, 6], ["at", 3], ["expr", "happy", 0.5]],
  };
}
function storage(): LockStorage & { values: Map<string, string>; writes: number } {
  const values = new Map<string, string>();
  return { values, writes: 0, getItem: key => values.get(key) ?? null, setItem(key, value) { values.set(key, value); this.writes++; } };
}
function setup() {
  const memory = storage(), document = doc(), locks = createKeyframeLocks("pack", "wave", memory);
  const id = locks.sync(document).find(key => key.atS === 1)!.id;
  locks.setLocked(document, id, true);
  return { memory, document, locks, id };
}
function key(document: ClipV2Document, atS: number) { return readKeyframes(document).find(frame => frame.atS === atS); }

test("storage namespaces cannot collide across packs, clips or delimiter-containing names", () => {
  assert.notEqual(keyframeLockStorageKey("a:b", "c"), keyframeLockStorageKey("a", "b:c"));
  const memory = storage();
  const a = createKeyframeLocks("pack_a", "wave", memory), b = createKeyframeLocks("pack_b", "wave", memory);
  const id = a.sync(doc())[0]!.id;
  a.setLocked(doc(), id, true);
  b.sync(doc());
  assert.equal(b.isLocked(b.list()[0]!.id), false);
  assert.equal(createKeyframeLocks("pack_a", "wave", memory).isLocked(id), true);
  assert.equal(createKeyframeLocks("pack_a", "other", memory).list().length, 0);
});

test("key IDs follow explicit retimes and survive a new controller in the same session", () => {
  const memory = storage(), original = doc(), locks = createKeyframeLocks("pack", "wave", memory);
  const id = locks.sync(original).find(frame => frame.atS === 2)!.id;
  const changed = retimeKeyframe(original, 2, 2.25);
  locks.guard(original, changed);
  const identities = locks.sync(changed, [{ fromS: 2, toS: 2.25 }]);
  assert.equal(identities.find(frame => frame.atS === 2.25)!.id, id);
  const duplicate = duplicateKeyframe(changed, 2.25, 2.5);
  const duplicateId = locks.sync(duplicate).find(frame => frame.atS === 2.5)!.id;
  assert.notEqual(duplicateId, id);
  const resumed = createKeyframeLocks("pack", "wave", memory);
  assert.equal(resumed.sync(duplicate).find(frame => frame.atS === 2.25)!.id, id);
  resumed.setLocked(duplicate, id, true);
  assert.equal(resumed.detectDrift(duplicate).length, 0);
});

test("all committed mutation categories are blocked on locked keys with actionable IDs", () => {
  const { document, locks, id } = setup();
  const mutations = [
    insertKeyframe(document, 1, [["bone", "head", 90, 0, 0]]),
    deleteKeyframe(document, 1),
    retimeKeyframe(document, 1, 1.25),
    setKeyframeEasing(document, 1, "step"),
    matchSeam(document, 2, 1),
  ];
  for (const after of mutations) {
    assert.throws(() => locks.guard(document, after), error =>
      error instanceof LockedKeyframeError && error.keyIds.length === 1 && error.keyIds[0] === id);
  }
  locks.guard(document, duplicateKeyframe(document, 1, 1.5)); // Reading/copying an anchor is allowed.
  locks.guard(document, insertKeyframe(document, 2, [["bone", "jaw", 1, 2, 3]]));
  assert.throws(() => locks.sync(retimeKeyframe(document, 1, 1.25), [{ fromS: 1, toS: 1.25 }]), LockedKeyframeError);
});

test("unlock permits mutation and repeated locking never adopts drifted AI bytes", () => {
  const { document, locks, id } = setup();
  const changed = insertKeyframe(document, 1, [["bone", "head", 90, 0, 0]]);
  locks.setLocked(changed, id, true);
  assert.equal(locks.detectDrift(changed)[0]!.reason, "changed");
  assert.deepEqual(key(locks.restore(changed, id), 1), key(document, 1));
  locks.setLocked(changed, id, false);
  locks.guard(document, changed);
  assert.equal(locks.isLocked(id), false);
  assert.equal(locks.detectDrift(changed).length, 0);
});

test("external changed/deleted/retimed anchor drift retains stable identity and baseline snapshots", () => {
  const { document, locks, id } = setup();
  const changed = insertKeyframe(document, 1, [["bone", "head", 90, 0, 0]]);
  locks.sync(changed);
  assert.deepEqual(locks.detectDrift(changed), [{ id, atS: 1, reason: "changed" }]);
  for (const external of [deleteKeyframe(document, 1), retimeKeyframe(document, 1, 1.25)]) {
    assert.equal(locks.sync(external).find(frame => frame.id === id)?.atS, 1);
    assert.deepEqual(locks.detectDrift(external), [{ id, atS: 1, reason: "missing" }]);
    const restored = locks.restore(external, id);
    assert.deepEqual(key(restored, 1), key(document, 1));
    assert.deepEqual(restored.loop, [1, 3]);
    assert.equal(locks.detectDrift(restored).length, 0);
  }
});

test("restoration preserves unrelated AI keys/header changes and leaves input and snapshot unchanged", () => {
  const { document, locks, id } = setup();
  let changed = insertKeyframe(document, 1, [["bone", "head", 90, 0, 0]]);
  changed = insertKeyframe(changed, 2.5, [["expr", "surprised", 0.75]]);
  changed = { ...changed, dur: 6, fade: [0.2, "hold"] };
  const before = JSON.stringify(changed);
  const restored = locks.restore(changed, id);
  assert.equal(restored.dur, 6);
  assert.deepEqual(restored.fade, [0.2, "hold"]);
  assert.deepEqual(restored.loop, [1, 3]);
  assert.deepEqual(key(restored, 2.5), key(changed, 2.5));
  assert.deepEqual(key(restored, 1), key(document, 1));
  assert.equal(JSON.stringify(changed), before);
  assert.deepEqual(Object.keys(restored).sort(), ["dur", "fade", "key", "loop", "schema", "steps"]);
  assert.equal(locks.detectDrift(changed).length, 1);
});

test("restoration validates the completed replacement without invalidating a temporary intermediate clip", () => {
  const document: ClipV2Document = { schema: "ws-companion-clip/v2", key: "wave",
    steps: [["at", 1], ["bone", "head", 0, 0, 0, { dur: 1 }], ["blend", "std:fx/nod"]] };
  const locks = createKeyframeLocks("pack", "wave", storage()), id = locks.sync(document)[0]!.id;
  locks.setLocked(document, id, true);
  const changed: ClipV2Document = { ...document, steps: [["at", 1], ["bone", "head", 90, 0, 0, { dur: 1 }], ["blend", "std:fx/nod"]] };
  assert.deepEqual(key(locks.restore(changed, id), 1), key(document, 1));
});

test("object property reordering causes no drift or mutation block", () => {
  const { document, locks } = setup();
  const reordered: ClipV2Document = { ...document, steps: [["at", 1], ["pose", { leftHand: [1, 2, 3], head: [10, 20, 30] }], ...document.steps.slice(2)] };
  assert.deepEqual(locks.detectDrift(reordered), []);
  locks.guard(document, reordered);
});

test("unrelated local edits remain possible while external anchor drift is flagged", () => {
  const { document, locks } = setup();
  const drifted = insertKeyframe(document, 1, [["bone", "head", 90, 0, 0]]);
  const edited = insertKeyframe(drifted, 2, [["bone", "jaw", 1, 2, 3]]);
  locks.guard(drifted, edited);
  assert.equal(locks.detectDrift(edited).length, 1);
});

test("persisted locks retain snapshots through reload and unchanged sync writes nothing", () => {
  const { memory, document, locks, id } = setup();
  const writes = memory.writes;
  locks.sync(document); locks.setLocked(document, id, true);
  assert.equal(memory.writes, writes);
  const resumed = createKeyframeLocks("pack", "wave", memory);
  const changed = insertKeyframe(document, 1, [["bone", "head", 90, 0, 0]]);
  resumed.sync(changed);
  assert.equal(resumed.isLocked(id), true);
  assert.deepEqual(resumed.detectDrift(changed), [{ id, atS: 1, reason: "changed" }]);
  assert.deepEqual(key(resumed.restore(changed, id), 1), key(document, 1));
});

test("snapshot ownership and public identity views cannot be mutated by callers", () => {
  const { document, locks, id } = setup();
  (locks.list()[0] as { atS: number }).atS = 4;
  const pose = document.steps[1]![1] as Record<string, number[]>;
  pose.head![0] = 999;
  assert.equal(locks.list().find(frame => frame.id === id)!.atS, 1);
  assert.equal(locks.detectDrift(document).length, 1);
  assert.deepEqual((key(locks.restore(document, id), 1)!.steps[0]![1] as Record<string, number[]>).head, [10, 20, 30]);
});

test("storage denial and corrupted stored state degrade to a usable in-memory lock session", () => {
  const denied: LockStorage = { getItem() { throw new Error("denied"); }, setItem() { throw new Error("quota"); } };
  for (const memory of [denied, { getItem: () => "{broken", setItem() {} },
    { getItem: () => JSON.stringify({ version: 1, sequence: 2, entries: [{ id: "key_1", atS: 1, snapshot: [["bone", "head", 1, 2, 3, { locked: true }]] }] }), setItem() {} }]) {
    const locks = createKeyframeLocks("pack", "wave", memory), id = locks.sync(doc())[0]!.id;
    locks.setLocked(doc(), id, true);
    assert.equal(locks.isLocked(id), true);
  }
});

test("foreign clips, unknown IDs and invalid retime maps are rejected without changing lock state", () => {
  const { document, locks, id } = setup();
  const foreign = { ...document, key: "other" };
  assert.throws(() => locks.sync(foreign), /another clip/);
  assert.throws(() => locks.guard(document, foreign), /another clip/);
  assert.throws(() => locks.setLocked(document, "bad_id", true), /Unknown/);
  assert.throws(() => locks.sync(document, [{ fromS: 2, toS: 3 }]), /occupied/);
  assert.equal(locks.isLocked(id), true);
  assert.deepEqual(locks.detectDrift(document), []);
});
