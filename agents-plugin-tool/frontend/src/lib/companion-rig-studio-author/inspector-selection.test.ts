import assert from "node:assert/strict";
import { test } from "node:test";
import { Element, fixture } from "./workspace-fixture.test.ts";
import { renderStudioInspector } from "./inspector.ts";
import { createSelectionController } from "./selection-controller.ts";
import { createSelectionSync } from "./selection-sync.ts";
import { groupTimeline } from "./timeline.ts";
import { recompileStudioAsset } from "./asset.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import type { StudioBridge } from "./bridge.ts";

test("Inspector highlights track cue, viewport pole, bone and none changes without rebuilding", () => {
  Object.assign(globalThis, { document: { createElement: (tag: string) => new Element(tag) } });
  const doc: ClipV2Document = { schema: "ws-companion-clip/v2", key: "pick", steps: [
    ["ik", "hand_l", [0, 1, 0], { pole: [0, 1, 1] }], ["look", ["dir", 0, 0]], ["bone", "head", 0, 0, 0],
    ["pose", { chest: [0, 0, 0] }],
  ] };
  const root = new Element(), controller = createSelectionController(), cues: unknown[] = [], bones: string[] = [];
  const S = { state: {}, ui: { inspBody: root }, stage: { selectAuthorBone(bone: string) { bones.push(bone); } } } as unknown as StudioBridge;
  const sync = createSelectionSync(S, controller, { document: () => doc, readOnly: () => false });
  renderStudioInspector(root as unknown as HTMLElement, doc, groupTimeline(doc)[0], false, doc, "", false, {
    begin() {}, end() {}, number() {}, async source() {}, metadata() {}, error(error) { throw error; },
    cue(index, slot) { cues.push([index, slot]); sync.selectCue(index, slot); }, bone: sync.selectBone,
  }, { compact: true, selection: controller.get });
  const rows = root.querySelectorAll(".rsa-cue"), before = root.querySelectorAll("*");
  let rebuilds = 0;
  root.replaceChildren = () => { rebuilds++; };
  const active = () => rows.map(row => row.classList.contains("rsa-cue-active"));
  rows[0]!.querySelector(".rsa-cue-row")!.listeners.get("click")!({});
  assert.deepEqual(cues, [[0, undefined]]);
  assert.deepEqual(active(), [true, false, false, false]);
  sync.pick({ kind: "cue", slot: "pole" });
  assert.equal(rows[0]!.querySelector(".rsa-cue-pole")!.classList.contains("rsa-cue-slot-active"), true);
  assert.equal(rows[0]!.querySelector(".rsa-cue-title")!.classList.contains("rsa-cue-slot-active"), false);
  rows[0]!.querySelector(".rsa-cue-pole")!.listeners.get("click")!({});
  assert.deepEqual(cues.at(-1), [0, "pole"]);
  sync.selectCue(1);
  assert.deepEqual(active(), [false, true, false, false]);
  controller.clear();
  assert.deepEqual(active(), [false, false, false, false]);
  rows[2]!.querySelector(".rsa-cue-title")!.listeners.get("click")!({});
  assert.equal(bones.at(-1), "head");
  assert.equal(controller.get().kind, "bone");
  assert.equal(controller.get().bone, "head");
  assert.deepEqual(active(), [false, false, true, false]);
  rows[3]!.querySelector(".rsa-cue-title")!.listeners.get("click")!({});
  assert.equal(bones.at(-1), null, "pose row without a per-bone entry follows cue selection");
  assert.equal(controller.get().kind, "cue");
  controller.reset();
  assert.deepEqual(active(), [false, false, false, false]);
  assert.equal(rebuilds, 0);
  assert.deepEqual(root.querySelectorAll("*"), before, "selection retains every DOM node");
});

test("workspace wires Inspector bone clicks to stage and Selection SoT and restores highlights on render", async () => {
  const f = await fixture();
  const doc: ClipV2Document = { schema: "ws-companion-clip/v2", key: f.get().key, dur: 2,
    steps: [["at", 0], ["bone", "head", 0, 0, 0], ["ik", "hand_l", ["rel", "hips", 0, 1, 0]]] };
  f.get().v2Asset = recompileStudioAsset(f.get().v2Asset!, doc); f.get().clip = doc;
  let selected: string | null = null;
  const bones: (string | null)[] = [];
  f.S.stage!.selectAuthorBone = name => { selected = name; bones.push(name); return true; };
  f.S.stage!.getSelectedAuthorBone = () => selected;
  f.workspace.selection();
  const root = f.S.ui.inspBody as unknown as Element;
  const row = root.querySelector('.rsa-cue[data-step="1"]')!;
  row.querySelector(".rsa-cue-title")!.listeners.get("click")!({});
  assert.equal(bones.at(-1), "head");
  assert.equal(f.workspace.getSelection!().kind, "bone");
  assert.equal(f.workspace.getSelection!().bone, "head");
  assert.equal(row.classList.contains("rsa-cue-active"), true);
  f.workspace.inspector();
  assert.equal(root.querySelector('.rsa-cue[data-step="1"]')!.classList.contains("rsa-cue-active"), true);
});
