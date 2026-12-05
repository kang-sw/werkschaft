import assert from "node:assert/strict";
import { test } from "node:test";
import { mountStudioInspectorPanel } from "./inspector-panel.ts";
import type { StudioBridge } from "./bridge.ts";

class Element {
  children: Element[] = []; parentNode: Element | null = null; hidden = false; dataset: Record<string, string> = {};
  attributes = new Map<string, string>(); listeners = new Map<string, (event: unknown) => void>(); focused = false;
  get nextSibling(): Element | null { return this.parentNode?.children[this.parentNode.children.indexOf(this) + 1] ?? null; }
  append(node: Element) { this.insertBefore(node, null); }
  insertBefore(node: Element, next: Element | null) {
    if (node.parentNode) node.parentNode.children = node.parentNode.children.filter(child => child !== node);
    const index = next ? this.children.indexOf(next) : this.children.length;
    this.children.splice(index, 0, node); node.parentNode = this;
  }
  setAttribute(key: string, value: string) { this.attributes.set(key, value); }
  addEventListener(key: string, fn: (event: unknown) => void) { this.listeners.set(key, fn); }
  removeEventListener(key: string) { this.listeners.delete(key); }
  focus() { this.focused = true; }
  fire(key: string, event = {}) { this.listeners.get(key)?.(event); }
}
function fixture(shell = true) {
  const ids = ["studioInspectorPane", "btnInspectorToggle", "btnInspectorClose", "studioInspectorProperties"];
  const nodes = new Map(ids.map(id => [id, new Element()]));
  const drawer = new Element(), root = new Element(), tail = new Element(); drawer.append(root); drawer.append(tail);
  const state = { drawerMode: "timeline-v2" }; let kind = "clip-v2";
  const S = { state, ui: { inspBody: root }, getSelectedItem: () => ({ kind }) } as unknown as StudioBridge;
  const doc = { getElementById: (id: string) => shell ? nodes.get(id) ?? null : null } as unknown as Document;
  const panel = mountStudioInspectorPanel(S, doc);
  return { panel, nodes, drawer, root, tail, state, setKind: (value: string) => { kind = value; } };
}

test("inspector starts collapsed, keeps the same inspection root, toggles ARIA, and closes with focus restoration", () => {
  const f = fixture(), pane = f.nodes.get("studioInspectorPane")!, toggle = f.nodes.get("btnInspectorToggle")!;
  assert.equal(pane.hidden, true); assert.equal(pane.dataset.collapsed, "true"); assert.equal(toggle.attributes.get("aria-expanded"), "false");
  assert.equal(f.root.parentNode, f.nodes.get("studioInspectorProperties"));
  assert.deepEqual(f.drawer.children, [f.tail], "only v2 inspection is relocated, drawer children remain");
  let edits = 0; f.root.addEventListener("edit", () => edits++);
  toggle.fire("click"); f.root.fire("edit");
  assert.equal(edits, 1); assert.equal(pane.hidden, false); assert.equal(toggle.attributes.get("aria-expanded"), "true");
  let prevented = false; pane.fire("keydown", { key: "Escape", preventDefault() { prevented = true; } });
  assert.equal(prevented, true); assert.equal(pane.hidden, true); assert.equal(toggle.focused, true);
  toggle.fire("click"); f.nodes.get("btnInspectorClose")!.fire("click"); assert.equal(pane.hidden, true);
  f.panel.dispose(); assert.deepEqual(f.drawer.children, [f.root, f.tail]); assert.equal(toggle.listeners.size, 0);
});

test("v1, calibration and state machine never expose stale v2 inspection; a missing shell keeps classic fallback", () => {
  const f = fixture(), props = f.nodes.get("studioInspectorProperties")!;
  f.panel.sync(); assert.equal(props.hidden, false);
  for (const mode of ["timeline-v1", "calibration", "sm"]) { f.state.drawerMode = mode; f.panel.sync(); assert.equal(props.hidden, true); }
  f.state.drawerMode = "timeline-v2"; f.setKind("clip"); f.panel.sync(); assert.equal(props.hidden, true);
  const old = fixture(false); assert.equal(old.root.parentNode, old.drawer); old.panel.setOpen(true); old.panel.dispose();
  assert.deepEqual(old.drawer.children, [old.root, old.tail]);
});
