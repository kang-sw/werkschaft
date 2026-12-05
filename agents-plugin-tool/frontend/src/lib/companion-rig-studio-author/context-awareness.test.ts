import assert from "node:assert/strict";
import { test } from "node:test";
import { createStudioContext, serializeStudioContext } from "./context.ts";
import type { StudioContextInput } from "./context.ts";
import { fixture, tick } from "./workspace-fixture.test.ts";

const input: StudioContextInput = { packId: "avatar", clipKey: "wave", sourceKind: "pack", playheadS: .5,
  selectedAtS: 0, selectedCueIndex: 0, selectedTarget: "bone:head" };

test("additive awareness preserves exact backend schema and omits untrusted last_capture", () => {
  const payload = createStudioContext({ ...input, selectedBone: "head", selectedProp: "laptop", selectedKeyId: "key_2",
    camera: { preset: "face", position: [0, 1, 2], target: [0, 1, 0] },
    lockedKeyframes: [{ key_id: "key_2", t_s: .2, bones: ["head"], label: "anchor" }],
    draftPose: { dirty: true, auto_key: false, draft_at_s: .5, deltas: [{ path: "/steps/2/2", before: 0, after: 17 }] },
    last_capture: { attachment_path: "/untrusted" },
  } as StudioContextInput);
  assert.equal(payload.selected_bone, "head");
  assert.equal(payload.selected_prop, "laptop");
  assert.equal(payload.selected_key_id, "key_2");
  assert.deepEqual(payload.camera, { preset: "face", position: [0, 1, 2], target: [0, 1, 0] });
  assert.deepEqual(payload.locked_keyframes, [{ key_id: "key_2", t_s: .2, bones: ["head"], label: "anchor" }]);
  assert.deepEqual(payload.draft_pose, { dirty: true, auto_key: false, draft_at_s: .5, deltas: [{ path: "/steps/2/2", before: 0, after: 17 }] });
  assert.equal("last_capture" in payload, false);
  assert.equal(serializeStudioContext({ ...input, last_capture: { filename: "spoof" } } as StudioContextInput).includes("last_capture"), false);
});

test("awareness obeys byte/count/scalar/time/camera limits accepted by the Go validator", () => {
  const encoded = (value: string) => new TextEncoder().encode(value).length;
  const payload = createStudioContext({ ...input, selectedBone: "🦴".repeat(50), selectedProp: "가".repeat(50), selectedKeyId: "🔒".repeat(50),
    camera: { preset: "🧠".repeat(30), position: [1e6, -1e6, 0], target: [0, 0, 0] },
    lockedKeyframes: Array.from({ length: 70 }, (_, n) => ({ key_id: "key_" + n, at_s: n,
      bones: Array.from({ length: 30 }, () => "뼈".repeat(70)), label: "🔒".repeat(60) })),
    draftPose: { dirty: false, auto_key: true, draft_at_s: null,
      deltas: Array.from({ length: 100 }, () => ({ path: "🦴".repeat(100), before: "가".repeat(100), after: Infinity })) },
  });
  assert.ok(encoded(payload.selected_bone!) <= 64);
  assert.ok(encoded(payload.selected_prop!) <= 64);
  assert.ok(encoded(payload.selected_key_id!) <= 128);
  assert.ok(encoded(payload.camera!.preset) <= 64);
  assert.equal(payload.locked_keyframes!.length, 32);
  assert.equal(payload.locked_keyframes![0]!.bones!.length, 16);
  assert.ok(encoded(payload.locked_keyframes![0]!.bones![0]!) <= 64);
  assert.ok(encoded(payload.locked_keyframes![0]!.label!) <= 128);
  assert.equal(payload.draft_pose!.deltas.length, 64);
  assert.ok(encoded(payload.draft_pose!.deltas[0]!.path) <= 256);
  assert.ok(encoded(String(payload.draft_pose!.deltas[0]!.before)) <= 128);
  assert.equal(payload.draft_pose!.deltas[0]!.after, undefined);
  assert.equal(payload.draft_pose!.draft_at_s, null);
  for (const value of [NaN, Infinity, -1, 601]) {
    assert.throws(() => createStudioContext({ ...input, draftPose: { dirty: true, auto_key: false, draft_at_s: value, deltas: [] } }));
    assert.throws(() => createStudioContext({ ...input, lockedKeyframes: [{ key_id: "key_1", at_s: value }] }));
  }
  assert.throws(() => createStudioContext({ ...input, camera: { preset: "", position: [Infinity, 0, 0], target: [0, 0, 0] } }));
  assert.throws(() => createStudioContext({ ...input, camera: { preset: "", position: [0, 1e6 + 1, 0], target: [0, 0, 0] } }));
  assert.throws(() => createStudioContext({ ...input, lockedKeyframes: [{ key_id: "k".repeat(129), at_s: 0 }] }));
});

test("plain before-send flushes committed bytes and reports a dirty draft without committing or clearing it", async () => {
  const f = await fixture();
  f.state.drawerMode = "timeline-v2";
  const before = JSON.stringify(f.get().clip);
  f.workspace.inspector();
  // The existing inspector numeric path is routed through the authoring overlay.
  const body = f.S.ui.inspBody as unknown as { querySelector(selector: string): { listeners: Map<string, (event: unknown) => void> } | null };
  const button = body.querySelector('.rsa-cue[data-op="hips"] .rsa-chip');
  assert.ok(button);
  button.listeners.get("keydown")!({ key: "ArrowUp", preventDefault() {} });
  await tick();
  assert.equal(f.workspace.getDraftPoseState!().dirty, true);
  assert.equal(JSON.stringify(f.get().clip), before);
  const draft = f.workspace.getDraftPoseState!();
  await f.timers();
  assert.deepEqual(f.contexts.at(-1)!.draft_pose, JSON.parse(JSON.stringify(draft)), "draft edits refresh ambient awareness before chat send");
  const frame = f.nodes.get("studioChat")!;
  f.messages.get("message")!({ origin: "http://studio.test", source: frame.contentWindow,
    data: { wsCompanionCompact: "before-send", reqId: "phase3" } });
  for (let i = 0; i < 5; i++) await tick();
  assert.deepEqual(f.workspace.getDraftPoseState!(), draft);
  assert.equal(JSON.stringify(f.get().clip), before);
  const context = f.contexts.at(-1)!;
  assert.deepEqual(context.draft_pose, JSON.parse(JSON.stringify(draft)));
  assert.ok(Array.isArray(context.locked_keyframes));
  assert.equal("last_capture" in context, false);
  assert.equal((frame.messages.at(-1) as { ok: boolean }).ok, true);
});
