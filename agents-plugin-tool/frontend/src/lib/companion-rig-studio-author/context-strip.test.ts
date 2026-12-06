import assert from "node:assert/strict";
import { test } from "node:test";
import { createSelectionController } from "./selection-controller.ts";
import { mountContextStrip, stripIdentity } from "./context-strip.ts";
import type { StripPole } from "./context-strip.ts";

(globalThis as { window?: unknown }).window = { wsT: (key: string, ...args: unknown[]) => args.length ? `${key}|${args.join(",")}` : key };

class Node {
  hidden = false; disabled = false; textContent = ""; title = ""; dataset: Record<string, string> = {};
  attrs = new Map<string, string>(); classes = new Set<string>(); blurred = 0;
  listeners: ((event: { detail: number }) => void)[] = [];
  classList = { toggle: (name: string, on: boolean) => { if (on) this.classes.add(name); else this.classes.delete(name); } };
  children: Node[];
  constructor(children: Node[] = []) { this.children = children; }
  setAttribute(name: string, value: string) { this.attrs.set(name, value); }
  removeAttribute(name: string) { this.attrs.delete(name); }
  getAttribute(name: string) { return this.attrs.get(name) ?? null; }
  addEventListener(_: string, listener: (event: { detail: number }) => void) { this.listeners.push(listener); }
  blur() { this.blurred++; }
  click(detail = 1) { for (const listener of this.listeners) listener({ detail }); }
  querySelectorAll(selector: string) {
    const attr = /\[([\w-]+)\]/.exec(selector)![1]!.replace(/^data-/, "").replace(/-(\w)/g, (_, c: string) => c.toUpperCase());
    return this.children.filter(child => attr in child.dataset);
  }
}

function fixture(pole: StripPole = { available: false }) {
  const button = (key: string, value: string) => Object.assign(new Node(), { dataset: { [key]: value } });
  const nodes: Record<string, Node> = {
    studioContextStrip: new Node(), stripIdentity: new Node(), stripEditTarget: new Node(),
    stripSlot: new Node([button("stripSlot", "target"), button("stripSlot", "pole")]),
    stripXform: new Node([button("stripMode", "translate"), button("stripMode", "rotate")]),
  };
  const doc = { getElementById: (id: string) => nodes[id] ?? null } as unknown as Document;
  const state = { time: 1.2, pole, reposes: 0 };
  const controller = createSelectionController();
  const strip = mountContextStrip(controller, { time: () => state.time, pole: () => state.pole, repose: () => { state.reposes++; } }, doc);
  const [target, poleButton] = nodes.stripSlot!.children as [Node, Node];
  const [move, rotate] = nodes.stripXform!.children as [Node, Node];
  return { controller, strip, state, nodes, target, poleButton, move, rotate, id: nodes.stripIdentity!, pill: nodes.stripEditTarget!, slot: nodes.stripSlot!, xform: nodes.stripXform! };
}
const cue = (opcode: string, target = "", atS = 0.5) => ({ atS, opcode, target, slot: "target" as const });
const pressed = (node: Node) => node.getAttribute("aria-pressed");

test("identity text follows the selection kind", () => {
  const f = fixture();
  assert.equal(f.id.textContent, "js.companion.rig_studio.strip.none");
  const cases: [() => void, string][] = [
    [() => f.controller.selectCue(cue("ik", "hand_l"), 0), "ik:hand_l"],
    [() => f.controller.selectCue(cue("prop", "phone"), 1), "prop:phone"],
    [() => f.controller.selectCue(cue("look"), 2), "look"],
    [() => f.controller.selectCue(cue("hips"), 3), "hips"],
    [() => f.controller.selectCue(cue("bone", "rightUpperArm"), 4), "bone:rightUpperArm"],
    [() => f.controller.selectBone("leftHand"), "bone:leftHand"],
    [() => f.controller.selectCalibration(), "js.companion.rig_studio.strip.calibration"],
    [() => f.controller.clear(), "js.companion.rig_studio.strip.none"],
  ];
  for (const [act, expected] of cases) { act(); assert.equal(f.id.textContent, expected); assert.equal(stripIdentity(f.controller.get()), expected); }
});

test("Target|Pole appears only for an ik cue with a pole and follows and drives the slot", () => {
  const f = fixture({ available: true });
  assert.equal(f.slot.hidden, true, "no selection");
  f.controller.selectCue(cue("prop", "phone"), 0);
  assert.equal(f.slot.hidden, true, "prop never shows the switch");
  f.controller.selectCue(cue("ik", "hand_l"), 1);
  assert.equal(f.slot.hidden, false);
  assert.deepEqual([pressed(f.target), pressed(f.poleButton)], ["true", "false"]);
  f.poleButton.click();
  assert.equal(f.controller.get().slot, "pole"); assert.equal(f.state.reposes, 1);
  assert.deepEqual([pressed(f.target), pressed(f.poleButton)], ["false", "true"]);
  f.controller.setSlot("target");
  assert.equal(pressed(f.target), "true", "active segment follows selection.slot");
  f.target.click(); assert.equal(f.state.reposes, 2);
  const none = fixture(); none.controller.selectCue(cue("ik", "hand_l"), 0);
  assert.equal(none.slot.hidden, true, "ik without a pole option has no switch");
});

test("a readonly pole still selects but explains why", () => {
  const f = fixture({ available: true, reason: "js.companion.rig_studio.strip.reason.anchor_readonly" });
  f.controller.selectCue(cue("ik", "hand_l"), 0);
  assert.equal(f.poleButton.title, "js.companion.rig_studio.strip.reason.anchor_readonly");
  assert.equal(f.poleButton.getAttribute("aria-description"), f.poleButton.title);
  assert.equal(f.target.title, "");
  f.poleButton.click(); assert.equal(f.controller.get().slot, "pole");
});

test("Move/Rotate reflect transformMode and disable from capability with the reason", () => {
  const f = fixture();
  assert.equal(f.xform.hidden, true, "hidden for none");
  f.controller.selectCue(cue("prop", "phone"), 0);
  assert.equal(f.xform.hidden, false);
  assert.deepEqual([pressed(f.move), pressed(f.rotate)], ["true", "false"]);
  f.rotate.click();
  assert.equal(f.controller.get().transformMode, "rotate"); assert.equal(f.state.reposes, 1);
  assert.deepEqual([pressed(f.move), pressed(f.rotate)], ["false", "true"]);
  f.controller.setCapability({ translate: true, rotate: false, rotateReason: "js.companion.rig_studio.strip.reason.rot_expression" });
  assert.equal(f.rotate.disabled, true);
  assert.equal(f.rotate.title, "js.companion.rig_studio.strip.reason.rot_expression");
  assert.equal(f.rotate.getAttribute("aria-description"), f.rotate.title);
  assert.equal(f.move.disabled, false); assert.equal(f.move.title, "");
  assert.equal(pressed(f.move), "true", "mode clamps to the only capable mode");
  f.controller.setCapability({ translate: false, rotate: true, translateReason: "js.companion.rig_studio.strip.reason.fk_rotate_only" });
  assert.equal(f.move.disabled, true); assert.equal(f.move.title, "js.companion.rig_studio.strip.reason.fk_rotate_only");
  assert.equal(f.rotate.disabled, false);
});

test("target-time pill shows source or playhead time, toggles, and refreshes on playhead moves", () => {
  const f = fixture();
  assert.equal(f.pill.hidden, true, "no pill for none");
  f.controller.selectBone("hips"); assert.equal(f.pill.hidden, true, "no pill for bones");
  f.controller.selectCue(cue("ik", "hand_l", 0), 0);
  assert.equal(f.pill.hidden, false);
  assert.equal(f.pill.textContent, "js.companion.rig_studio.strip.source_at|0.00");
  assert.equal(pressed(f.pill), "false");
  assert.equal(f.pill.title, "js.companion.rig_studio.strip.keyat_off");
  f.pill.click();
  assert.equal(f.controller.get().editTarget, "playhead");
  assert.equal(f.pill.textContent, "js.companion.rig_studio.strip.new_key_at|1.20");
  assert.equal(pressed(f.pill), "true"); assert.equal(f.pill.title, "js.companion.rig_studio.strip.keyat_on");
  f.pill.click();
  assert.equal(f.controller.get().editTarget, "source", "toggle is the only way back");
  assert.equal(f.pill.textContent, "js.companion.rig_studio.strip.source_at|0.00");
  assert.equal(f.state.reposes, 0, "the pill does not re-pose");
});

test("playhead moves refresh the New-key time through sync, with no selection change", () => {
  const f = fixture();
  f.controller.selectCue(cue("look"), 0); f.controller.setEditTarget("playhead");
  assert.equal(f.pill.textContent, "js.companion.rig_studio.strip.new_key_at|1.20");
  f.state.time = 2.345;
  f.strip!.sync();
  assert.equal(f.pill.textContent, "js.companion.rig_studio.strip.new_key_at|" + (2.345).toFixed(2));
  f.controller.setEditTarget("source");
  f.state.time = 9; f.strip!.sync();
  assert.equal(f.pill.textContent, "js.companion.rig_studio.strip.source_at|0.50", "source mode ignores the playhead");
});

test("missing markup mounts nothing", () => {
  const doc = { getElementById: () => null } as unknown as Document;
  assert.equal(mountContextStrip(createSelectionController(), { time: () => 0, pole: () => ({ available: false }), repose() {} }, doc), null);
});

test("pointer activation blurs buttons; keyboard activation keeps focus", () => {
  const f = fixture({ available: true });
  f.controller.selectCue(cue("ik", "hand_l"), 0);
  for (const button of [f.target, f.poleButton, f.move, f.rotate, f.pill]) {
    button.click(1); assert.equal(button.blurred, 1);
    button.click(0); assert.equal(button.blurred, 1, "detail 0 is keyboard activation");
  }
});
