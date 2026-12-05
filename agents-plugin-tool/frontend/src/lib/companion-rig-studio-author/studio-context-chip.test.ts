import assert from "node:assert/strict";
import { test } from "node:test";
import { mountStudioContextChip, studioContextSummary, CONTEXT_TEXT } from "./studio-context-chip.ts";
import { createStudioContext } from "./context.ts";
import { Element } from "./workspace-fixture.test.ts";

test("context chip displays selection, locks, dirty draft and server upload provenance without adding actions", () => {
  let payload = createStudioContext({ packId: "avatar", clipKey: "wave", sourceKind: "pack", playheadS: 1.25,
    selectedAtS: 1, selectedCueIndex: 0, selectedTarget: "bone:head", selectedBone: "head", selectedProp: null, selectedKeyId: "key_2",
    camera: { preset: "face", position: [0, 1, 2], target: [0, 1, 0] },
    lockedKeyframes: [{ key_id: "key_1", at_s: 0 }], draftPose: { dirty: true, auto_key: false, draft_at_s: 1.25, deltas: [] } });
  const button = new Element("button"), popover = new Element("dl");
  button.id = "studioAmbient"; popover.id = "studioContextPopover";
  const listeners = new Map<string, (event: unknown) => void>();
  const doc = { getElementById: (id: string) => id === button.id ? button : id === popover.id ? popover : null,
    createElement: (tag: string) => new Element(tag),
    addEventListener: (type: string, listener: (event: unknown) => void) => listeners.set(type, listener) };
  const chip = mountStudioContextChip(() => payload, doc as unknown as Document);
  assert.equal(button.textContent, CONTEXT_TEXT.title, "no emoji; the template supplies the SVG icon");
  assert.equal(popover.hidden, true);
  button.listeners.get("click")!({});
  assert.equal(popover.hidden, false);
  assert.equal(button.getAttribute("aria-expanded"), "true");
  const value = (name: string) => popover.querySelector('[data-context-field="' + name + '"]')!.textContent;
  assert.equal(value("clip"), "wave");
  assert.equal(value("playhead"), "1.25s");
  assert.equal(value("selection"), "head · key_2");
  assert.equal(value("locks"), "1");
  assert.equal(value("draft"), CONTEXT_TEXT.dirty);
  assert.equal(value("auto_key"), CONTEXT_TEXT.off);
  assert.equal(value("camera"), "face");
  assert.equal(popover.querySelectorAll("button").length, 0, "summary has no lock, capture or send macro");
  const rows = popover.children.slice();
  payload = { ...payload, playhead_s: 2, draft_pose: { dirty: false, auto_key: true, draft_at_s: null, deltas: [] } };
  chip.sync();
  assert.deepEqual(popover.children, rows, "live updates retain the existing row DOM");
  assert.equal(value("playhead"), "2.00s");
  assert.equal(value("draft"), CONTEXT_TEXT.clean);
  assert.equal(button.dataset.dirty, "false");
  chip.captured({ capture_id: "abc", filename: "0123456789abcdef-1.png", attachment_url: "/s/session/attachment/0123456789abcdef-1.png",
    clip_key: "wave", playhead_s: 1.25, hide_props: true, focus_source: "raycast", width: 1024, height: 1024 });
  assert.match(value("capture"), /0123456789abcdef-1.png.*wave.*1.25s.*1024×1024.*raycast/);
  chip.reset();
  assert.equal(popover.hidden, true);
  assert.equal(value("capture"), CONTEXT_TEXT.none);
});

test("context summary safely handles no active clip and missing capture metadata", () => {
  const summary = studioContextSummary(undefined);
  assert.equal(summary.clip, CONTEXT_TEXT.none);
  assert.equal(summary.playhead, "0.00s");
  assert.equal(summary.locks, "0");
  assert.equal(summary.capture, CONTEXT_TEXT.none);
  assert.doesNotThrow(() => mountStudioContextChip(() => undefined, { getElementById: () => null } as unknown as Document).reset());
});
