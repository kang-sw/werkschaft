import assert from "node:assert/strict";
import { test } from "node:test";
import { mountAuthoringPanel, AUTHORING_TEXT } from "./authoring-panel.ts";
import type { AuthoringPanelActions, AuthoringPanelState } from "./authoring-panel.ts";
import { HUMANOID_BONES } from "./bone-gizmo.ts";
import type { StudioBridge } from "./bridge.ts";

class Element {
  children: Element[] = []; parentNode: Element | null = null;
  id = ""; className = ""; textContent = ""; hidden = false; disabled = false; checked = false; type = "";
  min = ""; max = ""; step = ""; title = ""; htmlFor = "";
  dataset: Record<string, string> = {}; attributes = new Map<string, string>();
  listeners = new Map<string, Set<() => void>>(); writes = 0; private current = "";
  get value() { return this.current; }
  set value(value: string) { this.writes++; this.current = value; }
  get valueAsNumber() { return this.value.trim() ? Number(this.value) : NaN; }
  append(...children: Element[]) { for (const child of children) { child.parentNode = this; this.children.push(child); } }
  prepend(child: Element) { child.parentNode = this; this.children.unshift(child); }
  remove() { if (this.parentNode) this.parentNode.children = this.parentNode.children.filter(child => child !== this); this.parentNode = null; }
  setAttribute(key: string, value: string) { this.attributes.set(key, value); }
  addEventListener(key: string, fn: () => void) {
    if (!this.listeners.has(key)) this.listeners.set(key, new Set()); this.listeners.get(key)!.add(fn);
  }
  removeEventListener(key: string, fn: () => void) { this.listeners.get(key)?.delete(fn); }
  fire(key: string) { this.listeners.get(key)?.forEach(fn => fn()); }
  all(): Element[] { return [this, ...this.children.flatMap(child => child.all())]; }
}
function fixture(shell = true) {
  const root = new Element(), pane = new Element(), properties = new Element(), drawer = new Element(), tabs = new Element();
  pane.id = "studioInspectorPane"; properties.id = "studioInspectorProperties"; drawer.id = "studioDrawer";
  root.append(pane, drawer); pane.append(properties); drawer.append(tabs);
  const state: AuthoringPanelState = { bone: "hips", bones: ["hips", "head"], rotation: [10, 20, 30], position: [0, 1, 0],
    autoKey: false, dirty: false, locked: false, selectedKeyId: "key-1", easing: "linear", readOnly: false, atS: 1.25, duration: 4 };
  const calls: unknown[][] = [];
  const actions: AuthoringPanelActions = {
    state: () => state, selectBone: name => { calls.push(["bone", name]); state.bone = name; },
    rotation: (axis, value) => calls.push(["rotation", axis, value]), position: (axis, value) => calls.push(["position", axis, value]),
    autoKey: on => { calls.push(["autoKey", on]); state.autoKey = on; },
    key: () => calls.push(["key"]), lock: () => { calls.push(["lock"]); state.locked = !state.locked; },
    duplicate: () => calls.push(["duplicate"]), delete: () => calls.push(["delete"]), retime: at => calls.push(["retime", at]),
    previous: () => calls.push(["previous"]), next: () => calls.push(["next"]), easing: value => calls.push(["easing", value]), seam: () => calls.push(["seam"]),
  };
  const doc = { activeElement: null as Element | null, getElementById: (id: string) => shell ? root.all().find(node => node.id === id) ?? null : null,
    createElement: () => new Element() };
  const studio = { state: { drawerMode: "timeline-v2" }, getSelectedItem: () => ({ kind: "clip-v2" }) };
  const panel = mountAuthoringPanel(studio as unknown as StudioBridge, actions, doc as unknown as Document);
  const byId = (id: string) => root.all().find(node => node.id === id)!;
  const buttons = (action: string) => root.all().filter(node => node.dataset.action === action);
  return { root, pane, properties, drawer, tabs, state, actions, calls, doc, studio, panel, byId, buttons };
}

test("mount preserves existing tabs, exposes all 55 canonical bones, and disables absent optional bones", () => {
  const f = fixture(), select = f.byId("studioAuthoringBone");
  assert.equal(f.drawer.children[1], f.tabs);
  assert.equal(f.properties.children[0], f.byId("studioAuthoringInspector"));
  assert.equal(select.children.length, 56);
  assert.deepEqual(select.children.slice(1).map(option => option.value), [...HUMANOID_BONES]);
  assert.deepEqual(select.children.slice(1).filter(option => !option.disabled).map(option => option.value), ["hips", "head"]);
  assert.equal(f.byId("studioAuthoringAutoKey").checked, false);
  select.value = ""; select.fire("change"); assert.deepEqual(f.calls.at(-1), ["bone", null]);
  assert.equal(f.root.all().find(node => node.className === "rsa-authoring-vector")!.hidden, true);
  const count = f.calls.length; select.value = "leftLittleDistal"; select.fire("change"); assert.equal(f.calls.length, count);
});

test("sync keeps nodes, focused numeric drafts and listeners while patching other axes and selected time", () => {
  const f = fixture(), input = f.byId("studioAuthoring-rotation-0"), sibling = f.byId("studioAuthoring-rotation-1");
  const before = f.root.all(); f.doc.activeElement = input; input.value = "-";
  f.state.rotation = [77, 88, 99]; f.state.atS = 2.5; f.panel.sync();
  assert.deepEqual(f.root.all(), before); assert.equal(input.value, "-"); assert.equal(sibling.value, "88");
  assert.equal(f.byId("studioAuthoringRetime").value, "2.5");
  const writes = sibling.writes; for (let i = 0; i < 10; i++) f.panel.sync();
  assert.equal(sibling.writes, writes, "unchanged values are not written each frame");
  f.doc.activeElement = null; f.panel.sync(); assert.equal(input.value, "77");
  input.value = "-12.5"; input.fire("change"); assert.deepEqual(f.calls.at(-1), ["rotation", 0, -12.5]);
  const hips = f.byId("studioAuthoring-position-1"); hips.value = "0.125"; hips.fire("change");
  assert.deepEqual(f.calls.at(-1), ["position", 1, 0.125]);
  const range = f.byId("studioAuthoring-rotation-2-range"); range.value = "45"; range.fire("input");
  assert.deepEqual(f.calls.at(-1), ["rotation", 2, 45]);
});

test("Key and Lock stay independent in Inspector and Timeline; locks guard mutation and allow unlocking", () => {
  const f = fixture(); assert.equal(f.buttons("key").length, 2); assert.equal(f.buttons("lock").length, 2);
  for (const button of f.buttons("key")) button.fire("click");
  assert.deepEqual(f.calls, [["key"], ["key"]]); f.calls.length = 0;
  f.buttons("lock")[0]!.fire("click"); assert.deepEqual(f.calls, [["lock"]]);
  assert.equal(f.state.locked, true);
  for (const action of ["key", "duplicate", "delete", "seam"]) {
    const button = f.buttons(action)[0]!; assert.equal(button.disabled, true); button.fire("click");
  }
  assert.deepEqual(f.calls, [["lock"]]);
  assert.ok(f.root.all().some(node => node.textContent === AUTHORING_TEXT.locked_notice));
  assert.equal(f.buttons("lock")[1]!.attributes.get("aria-pressed"), "true");
  assert.equal(f.buttons("lock")[1]!.disabled, false); f.buttons("lock")[1]!.fire("click");
  assert.equal(f.state.locked, false); assert.deepEqual(f.calls, [["lock"], ["lock"]]);
});

test("retime displays selected timestamp, validates finite clip bounds and easing exposes exactly seven choices", () => {
  const f = fixture(), retime = f.byId("studioAuthoringRetime"), easing = f.byId("studioAuthoringEasing");
  assert.equal(retime.value, "1.25"); assert.equal(retime.max, "4");
  for (const value of ["", "-1", "Infinity", "NaN", "4.001"]) { retime.value = value; retime.fire("change"); }
  assert.deepEqual(f.calls, []);
  retime.value = "2.75"; retime.fire("change"); assert.deepEqual(f.calls.at(-1), ["retime", 2.75]);
  assert.deepEqual(easing.children.map(node => node.value), ["linear", "ease_in", "ease_out", "ease_in_out", "ease_out_back", "spring", "step"]);
  for (const option of easing.children) { easing.value = option.value; easing.fire("change"); assert.deepEqual(f.calls.at(-1), ["easing", option.value]); }
  const count = f.calls.length; easing.value = "bogus"; easing.fire("change"); assert.equal(f.calls.length, count);
  for (const action of ["duplicate", "delete", "seam", "previous", "next"]) { f.buttons(action)[0]!.fire("click"); assert.deepEqual(f.calls.at(-1), [action]); }
});

test("read-only and no-key states disable edits; selection and navigation remain inspectable", () => {
  const f = fixture(); f.state.readOnly = true; f.panel.sync();
  for (const action of ["key", "lock", "delete", "duplicate", "seam"]) { assert.equal(f.buttons(action)[0]!.disabled, true); f.buttons(action)[0]!.fire("click"); }
  assert.deepEqual(f.calls, []); assert.equal(f.byId("studioAuthoring-rotation-0").disabled, true);
  f.byId("studioAuthoringAutoKey").fire("change"); assert.deepEqual(f.calls, []);
  f.buttons("previous")[0]!.fire("click"); assert.deepEqual(f.calls, [["previous"]]);
  f.state.readOnly = false; f.state.selectedKeyId = null; f.panel.sync();
  for (const action of ["lock", "duplicate", "delete"]) assert.equal(f.buttons(action)[0]!.disabled, true);
  f.state.dirty = true; f.panel.sync(); assert.equal(f.buttons("lock")[0]!.disabled, false);
  assert.ok(f.root.all().filter(node => node.className === "rsa-authoring-dirty").every(node => !node.hidden));
  f.byId("studioAuthoringAutoKey").checked = true; f.byId("studioAuthoringAutoKey").fire("change");
  assert.deepEqual(f.calls.at(-1), ["autoKey", true]);
});

test("notice is safe inline text with a one-click restore, and dispose removes only owned roots/listeners", () => {
  const f = fixture(); let restored = 0;
  f.panel.notice("<script>literal text</script>", () => restored++);
  const notices = f.root.all().filter(node => node.className === "rsa-authoring-notice");
  assert.equal(notices.length, 2); assert.ok(notices.every(node => !node.hidden));
  assert.equal(notices[0]!.children[0]!.textContent, "<script>literal text</script>");
  notices[1]!.children[1]!.fire("click"); assert.equal(restored, 1); assert.ok(notices.every(node => node.hidden));
  const oldButton = f.buttons("key")[0]!; f.panel.dispose(); oldButton.fire("click");
  assert.deepEqual(f.calls, []); assert.deepEqual(f.drawer.children, [f.tabs]); assert.deepEqual(f.properties.children, []);
});

test("inactive drawer modes hide tools and older hosts without roots are a no-op", () => {
  const f = fixture(); f.studio.state.drawerMode = "calibration"; f.panel.sync();
  assert.equal(f.byId("studioAuthoringTimeline").hidden, true); assert.equal(f.byId("studioAuthoringInspector").hidden, true);
  f.buttons("key")[0]!.fire("click"); assert.deepEqual(f.calls, []);
  const old = fixture(false); old.panel.sync(); old.panel.notice("hello"); old.panel.dispose(); assert.deepEqual(old.drawer.children, [old.tabs]);
});
