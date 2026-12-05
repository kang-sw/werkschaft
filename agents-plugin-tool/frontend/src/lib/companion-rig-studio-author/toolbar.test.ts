import assert from "node:assert/strict";
import { test } from "node:test";
import { readFileSync } from "node:fs";
import { Element, fixture } from "./workspace-fixture.test.ts";
import { STUDIO_SPEEDS, formatStudioSpeed, parseStudioSpeed, timelineMenuState } from "./drawer.ts";
import { STUDIO_TRACK_INSET_PX, studioMarkerGeometry } from "./authoring-timeline.ts";
import { createStudioLoopMemory, loopForDuration, partialLoop } from "./loop-memory.ts";
import { deckClipActions } from "./deck.ts";
import type { StudioItem } from "./bridge.ts";

test("speed menu maps every offered rate to itself and clamps malformed values into 0.25–2", () => {
  assert.deepEqual([...STUDIO_SPEEDS], [.25, .5, .75, 1, 1.25, 1.5, 2]);
  for (const speed of STUDIO_SPEEDS) assert.equal(parseStudioSpeed(String(speed)), speed);
  assert.equal(parseStudioSpeed("0"), 1, "zero is malformed, not a freeze");
  assert.equal(parseStudioSpeed("nope"), 1);
  assert.equal(parseStudioSpeed(undefined), 1);
  assert.equal(parseStudioSpeed("0.1"), .25);
  assert.equal(parseStudioSpeed("8"), 2);
  assert.deepEqual(STUDIO_SPEEDS.map(formatStudioSpeed), ["0.25×", "0.5×", "0.75×", "1.0×", "1.25×", "1.5×", "2.0×"]);
  const tmpl = readFileSync(new URL("../../../../internal/wsdashboard/assets/companion-rig-studio.tmpl", import.meta.url), "utf8");
  const offered = [...tmpl.matchAll(/data-speed="([^"]+)"/g)].map(match => parseStudioSpeed(match[1]));
  assert.deepEqual(offered, [...STUDIO_SPEEDS], "#popSpeed offers exactly STUDIO_SPEEDS in order");
});

test("track inset holds edge marker labels, and markers share the playhead's linear lane coordinates", () => {
  const width = 600;
  for (const marked of [false, true]) {
    const start = studioMarkerGeometry(0, 4, width, marked), end = studioMarkerGeometry(4, 4, width, marked);
    assert.equal(start.pct, 0); assert.equal(end.pct, 100);
    assert.ok(start.x - start.half >= -STUDIO_TRACK_INSET_PX, "a 0s label stays inside the left inset");
    assert.ok(end.x + end.half <= width + STUDIO_TRACK_INSET_PX, "an end label stays inside the right inset");
  }
  const mid = studioMarkerGeometry(1, 4, width, false);
  assert.equal(mid.pct, 25, "no 3–97% edge clamp: markers align with ticks and the playhead");
  assert.equal(mid.x, 150);
  assert.equal(studioMarkerGeometry(9, 4, width, false).pct, 100);
  assert.equal(studioMarkerGeometry(-1, 4, width, false).pct, 0);
  const css = readFileSync(new URL("../../../../internal/wsdashboard/assets/dashboard-companion-rig-studio-layout.css", import.meta.url), "utf8");
  assert.match(css, new RegExp("--rs-track-inset:\\s*" + STUDIO_TRACK_INSET_PX + "px"), "CSS inset mirrors STUDIO_TRACK_INSET_PX");
});

test("timeline ⋯ menu shows v2 items only for v2, delete only for writable non-std clips, convert only for v1", () => {
  const v2 = { key: "wave", kind: "clip-v2", clip: null, saved: true, expose_to_agent: true } as unknown as StudioItem;
  const state = timelineMenuState("timeline-v2", v2, true, false);
  assert.equal(state.v2, true); assert.equal(state.readOnly, false); assert.equal(state.remove, true); assert.equal(state.convert, false);
  assert.equal(state.exposeLabel, "js.companion.rig_studio.drawer.make_private");
  assert.equal(timelineMenuState("timeline-v2", v2, true, true).removeLabel, "js.companion.rig_studio.deck.delete_confirm");
  assert.equal(timelineMenuState("timeline-v2", { ...v2, stdRef: "wave" } as StudioItem, true, false).remove, false);
  assert.equal(timelineMenuState("timeline-v2", { ...v2, readOnly: true } as StudioItem, true, false).remove, false);
  assert.equal(timelineMenuState("timeline-v2", v2, false, false).readOnly, true);
  const v1 = { key: "old", kind: "clip", clip: {}, saved: true } as unknown as StudioItem;
  const legacy = timelineMenuState("timeline-v1", v1, true, false);
  assert.deepEqual([legacy.v2, legacy.remove, legacy.convert], [false, false, true]);
  assert.equal(timelineMenuState("timeline-v1", v1, false, false).convert, false);
  assert.equal(timelineMenuState("sm", null, true, false).convert, false);
});

test("deck row ⋯ offers convert for authorable v1 and delete for deletable writable v2 only", () => {
  const v1 = { key: "old", kind: "clip" } as StudioItem, v2 = { key: "new", kind: "clip-v2" } as StudioItem;
  assert.deepEqual(deckClipActions(v1, true, true), { convert: true, remove: false });
  assert.deepEqual(deckClipActions(v1, false, true), { convert: false, remove: false });
  assert.deepEqual(deckClipActions(v2, true, true), { convert: false, remove: true });
  assert.deepEqual(deckClipActions(v2, true, false), { convert: false, remove: false });
  assert.deepEqual(deckClipActions({ ...v2, readOnly: true } as StudioItem, true, true), { convert: false, remove: false });
  assert.deepEqual(deckClipActions({ key: "b", kind: "builtin" } as StudioItem, true, true), { convert: false, remove: false });
});

test("loop memory restores an authored partial range after off/on and clamps it to a shorter clip", () => {
  assert.deepEqual(partialLoop([.5, 1.5]), [.5, 1.5]);
  assert.equal(partialLoop(true), undefined); assert.equal(partialLoop([2, 1]), undefined);
  assert.deepEqual(loopForDuration([.5, 3], 2), [.5, 2]); assert.equal(loopForDuration([3, 4], 2), undefined);
  const loops = createStudioLoopMemory();
  assert.equal(loops.toggle("a", [.5, 1.5], 2), false);
  assert.deepEqual(loops.toggle("a", false, 2), [.5, 1.5]);
  assert.deepEqual(loops.toggle("a", false, 1), [.5, 1]);
  loops.forget("a");
  assert.deepEqual(loops.toggle("a", false, 1.23456), [0, 1.235]);
  loops.observe("b", [.1, .2]); loops.prune(key => key !== "b");
  assert.deepEqual(loops.toggle("b", false, 2), [0, 2], "pruned keys fall back to the full range");
});

test("the drawer header owns the only Key and Lock; a keyframe click seeks and only the toggle opens the Inspector", async () => {
  const f = await fixture();
  const keys = document.querySelectorAll("[data-action=key]") as unknown as Element[];
  const locks = document.querySelectorAll("[data-action=lock]") as unknown as Element[];
  assert.deepEqual(keys.map(node => node.id), ["btnAddKey"]);
  assert.deepEqual(locks.map(node => node.id), ["btnLockKey"]);
  assert.ok(document.getElementById("studioLockBadge"), "the Inspector shows lock state as a read-only badge");
  assert.equal(document.querySelectorAll("#studioAuthoringTimeline").length, 0, "no duplicate authoring timeline strip");
  const pane = document.getElementById("studioInspectorPane") as unknown as Element;
  pane.hidden = true;
  f.workspace.timeline();
  const lane = f.S.ui.lane as unknown as Element;
  const marker = lane.children.find(node => node.classList.contains("rsa-marker"));
  assert.ok(marker, "the lane renders keyframe markers");
  f.state.playTime = 1;
  marker.listeners.get("click")?.({ target: marker });
  assert.equal(f.state.playTime, Number(marker.dataset.at));
  assert.equal(pane.hidden, true, "keyframe click keeps the Inspector closed");
  const toggle = document.getElementById("btnInspectorToggle") as unknown as Element;
  assert.equal(toggle.getAttribute("aria-expanded"), "false");
  const contents = f.S.ui.inspBody as unknown as Element;
  assert.ok(contents.querySelector(".rsa-cue"), "selected keyframe contents are rendered");
  toggle.listeners.get("click")?.({ target: toggle });
  assert.equal(pane.hidden, false);
  assert.equal(toggle.getAttribute("aria-expanded"), "true");
  assert.ok(contents.querySelector(".rsa-cue"), "opening preserves selected keyframe contents");
  f.state.playTime = 1;
  marker.listeners.get("click")?.({ target: marker });
  assert.equal(f.state.playTime, Number(marker.dataset.at));
  assert.equal(pane.hidden, false, "seeking keeps an open Inspector open");
  assert.ok(contents.querySelector(".rsa-cue"), "seeking refreshes the open Inspector");
});
