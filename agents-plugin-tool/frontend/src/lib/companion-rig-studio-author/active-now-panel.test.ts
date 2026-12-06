import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import * as engine from "../../companion-clip-v2.ts";
import type { StudioBridge, StudioItem } from "./bridge.ts";
import type { StudioAsset } from "./asset.ts";
import type { LimbContext } from "./limb-context.ts";
import { Element } from "./workspace-fixture.test.ts";
import { mountStudioWave2 } from "./wave2.ts";
import { mountStudioInspectorPanel } from "./inspector-panel.ts";
import { createSelectionController } from "./selection-controller.ts";
import { createSelectionSync } from "./selection-sync.ts";
import { skeletonFixture } from "./multi-ik-fixture.ts";
import { ikWeights, suspendedBones } from "./ik-ownership.ts";

const english = JSON.parse(readFileSync(new URL("../../../../internal/wsi18n/tables/en.json", import.meta.url), "utf8")) as Record<string, string>;
const fire = (el: Element, name: string, extra = {}) => el.listeners.get(name)?.({
  target: el, preventDefault() {}, stopPropagation() {}, ...extra,
});
const click = (el: Element) => fire(el, "click");
const ik = (hand = "hand_l", options = {}) => ["ik", hand, ["rel", "hips", .3, .4, .2], options];

async function fixture(steps: unknown[][] = [], t = 0) {
  const documentClip = engine.validateClipV2(JSON.stringify({ schema: "ws-companion-clip/v2", key: "test", dur: 3, steps })).document;
  const closure = await engine.loadClipClosure("test", async () => JSON.stringify(documentClip));
  const program = engine.compileClosure(closure);
  const asset: StudioAsset = { engine, document: documentClip, program, duration: 3, loop: null };
  const item: StudioItem = { key: "test", kind: "clip-v2", clip: documentClip, v2Asset: asset, dirty: false };
  const ids = ["studioInspectorPane", "studioInspectorScroll", "studioInspectorProperties", "btnInspectorToggle", "btnInspectorClose",
    "w2Timeline", "studioDrawer", "drawerTrackWrap", "btnLaneScope", "btnCompact", "track"];
  const nodes = new Map(ids.map(id => { const node = new Element(); node.id = id; return [id, node] as const; }));
  const doc = { getElementById: (id: string): Element | null => nodes.get(id) ??
    [...nodes.values()].flatMap(n => n.querySelectorAll("*")).find(n => n.id === id) ?? null,
  createElement: (tag: string) => new Element(tag), addEventListener() {}, removeEventListener() {} } as unknown as Document;
  Object.assign(globalThis, { document: doc, window: { wsT(key: string, ...args: (string | number)[]) {
    return (english[key] ?? key).replace(/\{(\d+)\}/g, (m, i: string) => String(args[Number(i)] ?? m));
  } } });
  let simulator = false, locks: number[] = [], samples = 0, seeks: number[] = [], focuses = 0;
  const skeleton = skeletonFixture();
  const host = { anchor: (bone: string) => skeleton.nodes[bone] ? skeleton.world(bone) : undefined };
  function limb(): LimbContext {
    samples++;
    const sources = engine.createPlayback(program).eval(S.state.playTime, host, { scrub: true, loop: false }).sources;
    return { baseline: skeleton.source, host, sources, own: { source: sources[0]!, clip: program.clips.get("test")!, document: documentClip } };
  }
  const S = { state: { playTime: t, v2Total: t, playing: false, drawerMode: "timeline-v2" },
    ui: { inspBody: new Element() }, getSelectedItem: () => item,
    stage: { getAuthorLimbContext: limb, setAuthorGizmo() {}, selectAuthorBone() {} },
    evaluateCurrentPose() {}, isPackAuthorable: () => ({ ok: true }),
  } as unknown as StudioBridge;
  const controller = createSelectionController();
  const selection = createSelectionSync(S, controller, { document: () => documentClip, readOnly: () => !!item.readOnly });
  S.author = { pose: selection.pose, getSelection: controller.get } as unknown as NonNullable<StudioBridge["author"]>;
  nodes.get("studioInspectorPane")!.append(nodes.get("studioInspectorScroll")!);
  nodes.get("studioInspectorScroll")!.append(nodes.get("studioInspectorProperties")!);
  const inspector = mountStudioInspectorPanel(S, doc); inspector.sync();
  const mount = mountStudioWave2(S, {
    seek(at) { seeks.push(at); S.state.playTime = S.state.v2Total = at; S.state.playing = false; },
    selectCue(step, slot) { focuses++; selection.selectCue(step, slot); },
    selectBone(bone) { focuses++; selection.selectBone(bone); },
    getSelection: controller.get, getPreviewAsset: () => undefined, simulatorActive: () => simulator,
    getLockedKeyframesSummary: () => locks.map(at_s => ({ key_id: "key:" + at_s, at_s })),
  }, doc);
  const node = (id: string) => { const n = doc.getElementById(id); assert.ok(n, id); return n as unknown as Element; };
  const open = () => { inspector.setOpen(true); mount.time(); };
  const time = (at: number) => { S.state.playTime = at; mount.time(); };
  const rows = () => node("w2AnList").querySelectorAll(".w2-row");
  const before = JSON.stringify(item.clip);
  return { S, item, node, mount, inspector, controller, limb, open, time, rows, seeks,
    samples: () => samples, focuses: () => focuses, lock(at: number) { locks = [at]; mount.sync(); },
    simulator(on: boolean) { simulator = on; mount.sync(); },
    unchanged() { assert.equal(JSON.stringify(item.clip), before); assert.equal(item.dirty, false); },
  };
}
const contents = (el: Element): string => [el.textContent, ...el.children.map(contents)].join(" ");
const row = (f: Awaited<ReturnType<typeof fixture>>, detail: string) => {
  const result = f.rows().find(n => contents(n).includes(detail)); assert.ok(result, detail); return result;
};

test("Active Now mounts first without replacing inspection; empty summary, accessible controls and mode lifecycle", async () => {
  const f = await fixture();
  const properties = f.node("studioInspectorProperties"), card = f.node("w2ActiveNow");
  assert.equal(properties.firstChild, card);
  assert.equal(properties.children[1], f.S.ui.inspBody);
  assert.equal(f.samples(), 0, "closed inspector never samples");
  f.open();
  assert.match(contents(f.node("w2Why")), /No active IK cue.*Studio agent/);
  assert.match(contents(f.node("w2AnList")), /No active cues to show/);
  assert.equal(card.getAttribute("role"), "region"); assert.ok(card.getAttribute("aria-label"));
  assert.equal(card.querySelectorAll("input, textarea, select").length, 0);
  for (const b of card.querySelectorAll("button")) assert.ok(b.getAttribute("aria-label"));
  assert.ok(f.node("w2Own").children.every(n => n.disabled && n.title === "No active cue"));
  f.S.state.drawerMode = "sm"; f.inspector.sync(); f.mount.sync();
  assert.equal(properties.hidden, true); assert.equal(card.hidden, true);
  f.S.state.drawerMode = "timeline-v2"; f.inspector.sync(); f.mount.sync();
  assert.equal(card.hidden, false);
  f.mount.dispose(); assert.equal(card.parentNode, null);
  assert.equal(f.S.ui.inspBody.parentNode, properties);
});

test("overlapping inherited channels retain exact authored links and shared SoT jumps at snap 30 without edits", async () => {
  const f = await fixture([["at", .35], ik(), ["look", ["dir", 0, 0]], ["hips", [0, 0, 0]],
    ["expr", "happy", .5], ["reflex", "lipsync", "on"]], .7);
  f.open(); click(f.node("w2Snap30"));
  assert.equal(f.rows().length, 5); assert.match(contents(f.node("w2Why")), /No IK key at this frame/);
  const inherited = row(f, "hand_l");
  assert.match(contents(inherited), /Held from @0.35s/);
  const jump = inherited.querySelector(".w2-at")!;
  assert.equal(jump.dataset.at, "0.35"); click(jump);
  assert.equal(f.S.state.playTime, .35); assert.deepEqual(f.seeks, [.35]);
  assert.equal(f.controller.get().kind, "cue"); assert.equal(f.controller.get().stepIndex, 1);
  assert.equal(f.controller.get().cueKey?.atS, .35);
  assert.match(contents(f.node("w2Why")), /can be dragged/);
  f.time(.8); click(row(f, "happy"));
  assert.equal(f.S.state.playTime, .35); assert.equal(f.focuses(), 1, "expression navigation never explicitly selects a handle");
  f.unchanged();
});

test("transition boundaries show progress and time-varying values in their real lanes", async () => {
  const f = await fixture([["at", .35], ik("hand_r", { dur: .4 }),
    ["bone", "spine", ["osc", 10, 1], 0, 0, { dur: .4 }]], .55);
  f.open();
  assert.match(contents(row(f, "hand_r")), /Interpolating.*50%/);
  assert.match(contents(row(f, "spine")), /Time-varying value/);
  assert.equal(row(f, "spine").dataset.lane, "pose");
  f.time(.75);
  assert.match(contents(row(f, "hand_r")), /Held from @0.35s/);
  assert.doesNotMatch(contents(row(f, "hand_r")), /50%/);
  assert.match(contents(row(f, "spine")), /Time-varying value/);
  f.unchanged();
});

test("lock and read-only changes invalidate at the same time; links remain navigation only", async () => {
  const f = await fixture([["at", .35], ik()], .7); f.open(); f.lock(.35);
  assert.match(contents(f.node("w2Why")), /Locked: ik:hand_l/);
  assert.equal(f.node("w2Why").querySelector(".w2-at")!.dataset.at, "0.35");
  f.item.readOnly = true; f.mount.time();
  assert.match(contents(f.node("w2Why")), /transform capability is read-only/);
  assert.ok(f.rows().every(n => n.classList.contains("read-only")));
  click(f.node("w2Own").children[1]!);
  assert.equal(f.S.state.playTime, .35);
  assert.equal(f.controller.get().capability.translate, false);
  f.unchanged();
});

test("blocked FK uses the same multi-IK owner as the inspector and owner links focus that exact cue", async () => {
  const f = await fixture([["at", .35], ["pose", { leftUpperArm: [0, 0, 0], leftLowerArm: [0, 0, 0], leftHand: [0, 0, 0], leftShoulder: [0, 0, 0] }], ik()], .7);
  f.open();
  const context = f.limb(), suspended = suspendedBones(ikWeights(context.sources, context.host));
  assert.equal(suspended.has("leftHand"), true);
  const hand = row(f, "leftHand");
  assert.equal(hand.classList.contains("blocked"), true);
  assert.match(contents(hand), /Owned by Left hand at @0.35s/);
  assert.equal(row(f, "leftShoulder").classList.contains("blocked"), false);
  const owner = hand.querySelectorAll(".w2-at")[1]!;
  click(owner);
  assert.equal(f.S.state.playTime, .35); assert.equal(f.controller.get().stepIndex, 2);
  click(row(f, "leftHand")); assert.equal(f.controller.get().kind, "bone"); assert.equal(f.controller.get().bone, "leftHand");
  f.unchanged();
});

test("handle chips focus only real targets; IK-off and prop-detach have no focus; lane filter includes head and motion", async () => {
  const f = await fixture([ik("hand_r"), ik("head"), ["look", ["dir", 0, 0]], ["hips", [0, 0, 0]],
    ["expr", "happy", .5], ["prop", "phone", ["detach"]], ["at", .5], ["ik_off", "hand_r", { dur: .4 }]], .7);
  f.open();
  const chips = f.node("w2Own").children;
  assert.equal(chips[0]!.disabled, true, "releasing IK has no real handle focus");
  click(chips[0]!); assert.equal(f.focuses(), 0);
  assert.equal(chips[1]!.disabled, true);
  click(chips[2]!); assert.equal(f.controller.get().cueKey?.target, "head");
  f.time(.7); click(row(f, "phone")); assert.equal(f.focuses(), 1);
  f.time(.7);
  click(f.node("w2AnFilter").children[1]!);
  assert.ok(f.rows().every(n => ["ik", "look", "head", "motion"].includes(n.dataset.lane!)));
  assert.equal(f.rows().length, 4);
  click(f.node("w2AnFilter").children[0]!); assert.equal(f.rows().length, 6);
  f.unchanged();
});

test("simulator replaces diagnostics without sampling and resumes automatically on status sync", async () => {
  const f = await fixture([ik()], .7); f.open();
  const before = f.samples();
  f.S.state.drawerMode = "sm"; f.inspector.sync();
  f.simulator(true);
  assert.equal(f.node("studioInspectorProperties").hidden, true);
  assert.equal(f.node("w2ActiveNow").hidden, false);
  assert.equal(f.node("studioInspectorScroll").firstChild, f.node("w2ActiveNow"));
  assert.match(contents(f.node("w2Why")), /state-machine simulator owns the pose/);
  for (const id of ["w2Own", "w2AnFilter", "w2AnList"]) assert.equal(f.node(id).hidden, true);
  f.time(1); assert.equal(f.samples(), before);
  f.simulator(false);
  assert.equal(f.node("studioInspectorProperties").firstChild, f.node("w2ActiveNow"));
  assert.equal(f.node("w2ActiveNow").hidden, true);
  f.S.state.drawerMode = "timeline-v2"; f.inspector.sync(); f.mount.sync();
  assert.equal(f.node("w2AnList").hidden, false);
  assert.match(contents(row(f, "hand_l")), /Held/); assert.equal(f.samples(), before + 1);
  f.unchanged();
});

test("time during playback samples ownership only at the coarse card cadence; timeline and hidden views never sample", async () => {
  const f = await fixture([ik()], .35);
  f.S.state.playing = true;
  for (let i = 0; i < 120; i++) f.time(i / 120);
  assert.equal(f.samples(), 0, "timeline updates never sample limb while the inspector is closed");
  f.S.state.playing = false; f.time(.35); f.open();
  let projections = 0;
  const project = f.mount.context.active;
  f.mount.context.active = (...args) => { projections++; return project(...args); };
  const samples = f.samples();
  f.S.state.playing = true;
  for (let i = 0; i < 120; i++) f.time(i / 120);
  const playbackSamples = f.samples() - samples;
  assert.ok(playbackSamples > 0 && playbackSamples <= 5, String(playbackSamples));
  assert.equal(playbackSamples, projections, "each cached card refresh samples ownership exactly once; timeline adds none");
  f.S.state.playing = false; f.mount.time();
  const stoppedSamples = f.samples();
  assert.equal(stoppedSamples, samples + playbackSamples + 1, "stop samples ownership once");
  f.mount.time(); assert.equal(f.samples(), stoppedSamples);
  f.time(.35); assert.equal(f.samples(), stoppedSamples + 1, "scrub immediately samples");
  f.controller.selectCue({ atS: 0, opcode: "ik", target: "hand_l", slot: "target" }, 0);
  f.mount.time(); assert.equal(f.samples(), stoppedSamples + 2, "selection step invalidates");
  f.inspector.setOpen(false); f.time(.6); f.lock(0);
  assert.equal(f.samples(), stoppedSamples + 2);
  f.open(); assert.equal(f.samples(), stoppedSamples + 3);
  Object.defineProperty(document, "hidden", { value: true, configurable: true });
  f.time(.8); assert.equal(f.samples(), stoppedSamples + 3, "hidden documents never sample");
  Object.defineProperty(document, "hidden", { value: false, configurable: true });
  f.mount.time(); assert.equal(f.samples(), stoppedSamples + 4);
  f.unchanged();
});

test("FK blocked by positive hand IK retains its owner diagnostics through paused, playing and paused states", async () => {
  const f = await fixture([["at", .35],
    ["pose", { leftHand: [0, 0, 0], leftUpperArm: [0, 0, 0] }], ik()], .7);
  f.open();
  const hand = row(f, "leftHand"), ownerRow = row(f, "hand_l");
  for (const [playing, t] of [[false, .7], [true, .8], [false, 1]] as const) {
    f.S.state.playing = playing; f.time(t);
    for (const bone of ["leftHand", "leftUpperArm"]) {
      const fk = row(f, bone);
      assert.ok(fk.classList.contains("blocked"), bone + " at " + t);
      assert.match(contents(fk), /Owned by Left hand at @0.35s/);
      const blockedBy = fk.querySelectorAll(".w2-at")[1]!;
      assert.equal(blockedBy.hidden, false);
      assert.equal(blockedBy.dataset.at, "0.35");
      assert.match(blockedBy.getAttribute("aria-label")!, /Jump to @0.35s.*Left hand/);
    }
    assert.equal(row(f, "leftHand"), hand, "FK diagnostic row stays mounted");
    assert.equal(row(f, "hand_l"), ownerRow, "IK owner row stays mounted");
    assert.equal(ownerRow.dataset.step, "2");
    assert.ok(ownerRow.classList.contains("inherited"));
    assert.equal(ownerRow.querySelector(".w2-at")!.dataset.at, "0.35");
    assert.match(contents(f.node("w2Own").children[1]!), /Left hand.*Held/);
  }
  click(hand.querySelectorAll(".w2-at")[1]!);
  assert.equal(f.S.state.playTime, .35);
  assert.equal(f.controller.get().stepIndex, 2);
  assert.equal(f.controller.get().cueKey?.target, "hand_l");
  f.unchanged();
});
