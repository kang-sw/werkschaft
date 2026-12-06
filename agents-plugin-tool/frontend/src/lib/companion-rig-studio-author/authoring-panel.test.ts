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
  listeners = new Map<string, Set<() => void>>(); writes = 0; private current = ""; classes = new Set<string>();
  classList = { toggle: (name: string, on: boolean) => { if (on) this.classes.add(name); else this.classes.delete(name); return on; } };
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
  const bar = new Element(), keyButton = new Element(), lockButton = new Element();
  pane.id = "studioInspectorPane"; properties.id = "studioInspectorProperties"; drawer.id = "studioDrawer";
  keyButton.id = "btnAddKey"; lockButton.id = "btnLockKey"; keyButton.hidden = lockButton.hidden = true;
  root.append(pane, drawer); pane.append(properties); drawer.append(tabs, bar); bar.append(keyButton, lockButton);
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
    createElement: () => new Element(), createElementNS: () => new Element() };
  const studio = { state: { drawerMode: "timeline-v2", packInfo: { id: "pack-a" }, selectedKey: "clip-a", playTime: 1 }, getSelectedItem: () => ({ kind: "clip-v2" }) };
  const panel = mountAuthoringPanel(studio as unknown as StudioBridge, actions, doc as unknown as Document);
  const byId = (id: string) => root.all().find(node => node.id === id)!;
  const buttons = (action: string) => root.all().filter(node => node.dataset.action === action);
  return { root, pane, properties, drawer, tabs, bar, keyButton, lockButton, state, actions, calls, doc, studio, panel, byId, buttons };
}

test("mount leaves the drawer untouched, exposes all 55 canonical bones, and disables absent optional bones", () => {
  const f = fixture(), select = f.byId("studioAuthoringBone");
  assert.deepEqual(f.drawer.children, [f.tabs, f.bar], "no second drawer row is injected");
  assert.equal(f.properties.children[0], f.byId("studioAuthoringInspector"));
  assert.equal(select.children.length, 56);
  assert.deepEqual(select.children.slice(1).map(option => option.value), [...HUMANOID_BONES]);
  assert.deepEqual(select.children.slice(1).filter(option => !option.disabled).map(option => option.value), ["hips", "head"]);
  const autoKey = f.byId("studioAuthoringAutoKey");
  assert.equal(autoKey.attributes.get("role"), "switch"); assert.equal(autoKey.attributes.get("aria-checked"), "false");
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

test("exactly one Key and one Lock exist, both in the drawer header; the Inspector mirrors lock state as a read-only badge", () => {
  const f = fixture();
  assert.deepEqual(f.buttons("key"), [f.keyButton]); assert.deepEqual(f.buttons("lock"), [f.lockButton]);
  assert.equal(f.keyButton.hidden, false); assert.equal(f.lockButton.hidden, false);
  const badge = f.byId("studioLockBadge");
  assert.ok(f.byId("studioAuthoringInspector").all().includes(badge)); assert.equal(badge.dataset.action, undefined);
  assert.equal(badge.textContent, AUTHORING_TEXT.lock_open); assert.equal(badge.classes.has("rs-locked"), false);
  f.keyButton.fire("click"); assert.deepEqual(f.calls, [["key"]]); f.calls.length = 0;
  f.lockButton.fire("click"); assert.deepEqual(f.calls, [["lock"]]);
  assert.equal(f.state.locked, true);
  assert.equal(badge.textContent, AUTHORING_TEXT.lock_closed); assert.equal(badge.classes.has("rs-locked"), true);
  badge.fire("click"); assert.deepEqual(f.calls, [["lock"]], "the badge is not a control");
  for (const action of ["key", "duplicate", "delete", "seam"]) {
    const button = f.buttons(action)[0]!; assert.equal(button.disabled, true); button.fire("click");
  }
  assert.deepEqual(f.calls, [["lock"]]);
  assert.ok(f.root.all().some(node => node.textContent === AUTHORING_TEXT.locked_notice));
  assert.equal(f.lockButton.attributes.get("aria-pressed"), "true"); assert.equal(f.lockButton.classes.has("rs-on"), true);
  assert.equal(f.lockButton.title, AUTHORING_TEXT.unlock);
  assert.equal(f.lockButton.disabled, false); f.lockButton.fire("click");
  assert.equal(f.state.locked, false); assert.deepEqual(f.calls, [["lock"], ["lock"]]);
  assert.equal(f.lockButton.attributes.get("aria-pressed"), "false"); assert.equal(badge.textContent, AUTHORING_TEXT.lock_open);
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
  f.byId("studioAuthoringAutoKey").fire("click"); assert.deepEqual(f.calls, []);
  assert.equal(f.byId("studioAuthoringAutoKey").disabled, true);
  f.buttons("previous")[0]!.fire("click"); assert.deepEqual(f.calls, [["previous"]]);
  const empty = f.root.all().find(node => node.className === "rs-insp-empty")!;
  assert.equal(empty.hidden, true, "a selected key hides the empty-state line");
  f.state.readOnly = false; f.state.selectedKeyId = null; f.panel.sync();
  assert.equal(empty.hidden, false);
  for (const action of ["lock", "duplicate", "delete"]) assert.equal(f.buttons(action)[0]!.disabled, true);
  f.state.dirty = true; f.panel.sync(); assert.equal(f.buttons("lock")[0]!.disabled, false);
  assert.ok(f.root.all().filter(node => node.className === "rsa-authoring-dirty").every(node => !node.hidden));
  f.byId("studioAuthoringAutoKey").fire("click");
  assert.deepEqual(f.calls.at(-1), ["autoKey", true]);
  assert.equal(f.byId("studioAuthoringAutoKey").attributes.get("aria-checked"), "true");
});

test("notice is safe inline text with a one-click restore, and dispose removes only owned roots/listeners", () => {
  const f = fixture(); let restored = 0;
  f.panel.notice("<script>literal text</script>", () => restored++);
  const notices = f.root.all().filter(node => node.className === "rsa-authoring-notice");
  assert.equal(notices.length, 1); assert.equal(notices[0]!.hidden, false);
  assert.equal(notices[0]!.children[0]!.textContent, "<script>literal text</script>");
  notices[0]!.children[1]!.fire("click"); assert.equal(restored, 1); assert.equal(notices[0]!.hidden, true);
  f.panel.dispose(); f.keyButton.fire("click"); f.lockButton.fire("click");
  assert.deepEqual(f.calls, []); assert.deepEqual(f.drawer.children, [f.tabs, f.bar]); assert.deepEqual(f.properties.children, []);
  assert.deepEqual(f.bar.children, [f.keyButton, f.lockButton], "header buttons are template-owned");
  assert.equal(f.keyButton.hidden, true); assert.equal(f.lockButton.hidden, true);
});

test("inactive drawer modes hide the Inspector tools and header Key/Lock; older hosts without roots are a no-op", () => {
  const f = fixture(); f.studio.state.drawerMode = "calibration"; f.panel.sync();
  assert.equal(f.byId("studioAuthoringInspector").hidden, true);
  assert.equal(f.keyButton.hidden, true); assert.equal(f.lockButton.hidden, true);
  f.keyButton.fire("click"); f.lockButton.fire("click"); assert.deepEqual(f.calls, []);
  const old = fixture(false); old.panel.sync(); old.panel.notice("hello"); old.panel.dispose(); assert.deepEqual(old.drawer.children, [old.tabs, old.bar]);
});

test("native pending numeric changes keep their exact pack, clip, playhead and bone origin through blur", () => {
  for (const context of ["playTime", "pack", "clip", "bone"] as const) {
    const f = fixture(), input = f.byId("studioAuthoring-rotation-0");
    f.doc.activeElement = input; input.fire("pointerdown"); input.fire("focus"); input.value = "31";
    if (context === "playTime") f.studio.state.playTime = 1.000001;
    if (context === "pack") f.studio.state.packInfo = { id: "pack-b" };
    if (context === "clip") f.studio.state.selectedKey = "clip-b";
    if (context === "bone") f.state.bone = "head";
    f.panel.sync();
    input.fire("change");
    assert.deepEqual(f.calls, [], context + " changed before native blur");
    f.doc.activeElement = null; input.fire("blur");
    assert.equal(input.value, "10");
    f.doc.activeElement = input; input.fire("focus"); input.value = "32"; input.fire("change");
    assert.deepEqual(f.calls, [["rotation", 0, 32]], "fresh focus accepts edits in the new context");
  }
  const f = fixture(), input = f.byId("studioAuthoring-position-1");
  input.fire("focus"); input.value = "0.25";
  f.state.atS = 2; input.fire("change");
  assert.deepEqual(f.calls, [["position", 1, 0.25]], "selected key timestamp is independent of the exact edit playhead");
});

test("pose editing uses the exact playhead lock while selected key CRUD keeps its earlier lock", () => {
  const f = fixture();
  f.state.locked = true; f.state.poseLocked = false; f.state.dirty = true; f.panel.sync();
  assert.equal(f.keyButton.disabled, false); f.keyButton.fire("click");
  const rotation = f.byId("studioAuthoring-rotation-0"), position = f.byId("studioAuthoring-position-1");
  for (const input of [rotation, position]) { assert.equal(input.disabled, false); input.value = "7"; input.fire("change"); }
  assert.deepEqual(f.calls, [["key"], ["rotation", 0, 7], ["position", 1, 7]]);
  for (const action of ["duplicate", "delete", "seam"]) { assert.equal(f.buttons(action)[0]!.disabled, true); f.buttons(action)[0]!.fire("click"); }
  for (const id of ["studioAuthoringRetime", "studioAuthoringEasing"]) assert.equal(f.byId(id).disabled, true);
  assert.equal(f.calls.length, 3);
  assert.equal(f.lockButton.title, AUTHORING_TEXT.lock);
  assert.equal(f.lockButton.attributes.get("aria-pressed"), "false");
  assert.equal(f.byId("studioLockBadge").textContent, AUTHORING_TEXT.lock_open, "the badge follows the header lock state");
  f.state.poseLocked = true; f.panel.sync();
  assert.equal(f.keyButton.disabled, true); f.keyButton.fire("click");
  rotation.fire("change"); assert.equal(f.calls.length, 3);
});

test("range slider pointer drag groups input ticks with beginEdit/endEdit", () => {
  const f = fixture();
  f.actions.beginEdit = () => f.calls.push(["beginEdit"]);
  f.actions.endEdit = () => f.calls.push(["endEdit"]);
  const range = f.byId("studioAuthoring-rotation-0-range");
  range.fire("pointerdown");
  range.value = "15"; range.fire("input");
  range.value = "25"; range.fire("input");
  range.fire("pointerup");
  range.fire("change"); // Idempotent once ended.
  assert.deepEqual(f.calls, [["beginEdit"], ["rotation", 0, 15], ["rotation", 0, 25], ["endEdit"]]);
});
