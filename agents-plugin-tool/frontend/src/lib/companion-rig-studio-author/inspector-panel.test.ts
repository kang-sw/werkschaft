import assert from "node:assert/strict";
import { test } from "node:test";
import { mountStudioInspectorPanel } from "./inspector-panel.ts";
import type { StudioBridge } from "./bridge.ts";

import { renderStudioInspector } from "./inspector.ts";
import { groupTimeline } from "./timeline.ts";
import { patchNumericLiteral } from "./numbers.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";

class Element {
  children: Element[] = []; parentNode: Element | null = null; hidden = false; disabled = false;
  className = ""; textContent = ""; value = ""; type = ""; title = "";
  dataset: Record<string, string> = {};
  attributes = new Map<string, string>(); listeners = new Map<string, (event: unknown) => void>(); focused = false;
  classList = {
    contains: (name: string) => this.className.split(/\s+/).includes(name),
    add: (...names: string[]) => { this.className = [...new Set([...this.className.split(/\s+/).filter(Boolean), ...names])].join(" "); },
    remove: (...names: string[]) => { this.className = this.className.split(/\s+/).filter(name => !names.includes(name)).join(" "); },
    toggle: (name: string, force?: boolean) => {
      const on = force ?? !this.classList.contains(name);
      if (on) this.classList.add(name); else this.classList.remove(name);
      return on;
    },
  };
  get nextSibling(): Element | null { return this.parentNode?.children[this.parentNode.children.indexOf(this) + 1] ?? null; }
  append(...nodes: Element[]) { for (const node of nodes) this.insertBefore(node, null); }
  insertBefore(node: Element, next: Element | null) {
    if (node.parentNode) node.parentNode.children = node.parentNode.children.filter(child => child !== node);
    const index = next ? this.children.indexOf(next) : this.children.length;
    this.children.splice(index, 0, node); node.parentNode = this;
  }
  replaceChildren(...nodes: Element[]) { for (const child of [...this.children]) child.parentNode = null; this.children = []; this.append(...nodes); }
  replaceWith(node: Element) { const p = this.parentNode!; p.children[p.children.indexOf(this)] = node; node.parentNode = p; }
  setAttribute(key: string, value: string) { this.attributes.set(key, value); }
  getAttribute(key: string) { return this.attributes.get(key) ?? null; }
  addEventListener(key: string, fn: (event: unknown) => void) { this.listeners.set(key, fn); }
  removeEventListener(key: string) { this.listeners.delete(key); }
  focus() { this.focused = true; }
  select() {}
  closest(selector: string): Element | null {
    const names = selector.split(",").map(part => part.trim().replace(/^\./, ""));
    for (let cur: Element | null = this; cur; cur = cur.parentNode) if (names.some(n => cur!.classList.contains(n))) return cur;
    return null;
  }
  click(target: Element = this) {
    let stopped = false;
    const event = { target, stopPropagation() { stopped = true; } };
    for (let cur: Element | null = this; cur && !stopped; cur = cur.parentNode) cur.listeners.get("click")?.(event);
  }
  fire(key: string, event = {}) { this.listeners.get(key)?.({ preventDefault() {}, ...event }); }
  findAll(cls: string): Element[] { return [...(this.classList.contains(cls) ? [this] : []), ...this.children.flatMap(n => n.findAll(cls))]; }
  find(cls: string): Element | undefined { return this.findAll(cls)[0]; }
}
function fixture(shell = true) {
  const ids = ["studioInspectorPane", "btnInspectorToggle", "btnInspectorClose", "studioInspectorProperties"];
  const nodes = new Map(ids.map(id => [id, new Element()]));
  const drawer = new Element(), root = new Element(), tail = new Element(); drawer.append(root); drawer.append(tail);
  const state = { drawerMode: "timeline-v2" }; let kind = "clip-v2";
  const S = { state, ui: { inspBody: root }, getSelectedItem: () => ({ kind }) } as unknown as StudioBridge;
  const doc = { getElementById: (id: string) => shell ? nodes.get(id) ?? null : null } as unknown as Document;
  let selected = false;
  S.author = { getSelection: () => ({ kind: selected ? "bone" : "none" }) } as unknown as NonNullable<StudioBridge["author"]>;
  const panel = mountStudioInspectorPanel(S, doc);
  return { panel, nodes, drawer, root, tail, state, select: (value: boolean) => { selected = value; }, setKind: (value: string) => { kind = value; } };
}

test("inspector starts collapsed, keeps the same inspection root, toggles ARIA, and closes with focus restoration", () => {
  const f = fixture(), pane = f.nodes.get("studioInspectorPane")!, toggle = f.nodes.get("btnInspectorToggle")!;
  assert.equal(pane.hidden, true); assert.equal(pane.dataset.collapsed, "true"); assert.equal(toggle.attributes.get("aria-expanded"), "false");
  assert.equal(f.root.parentNode, f.nodes.get("studioInspectorProperties"));
  assert.deepEqual(f.drawer.children, [f.tail], "only v2 inspection is relocated, drawer children remain");
  let edits = 0; f.root.addEventListener("edit", () => edits++);
  toggle.fire("click"); f.root.fire("edit");
  assert.equal(edits, 1); assert.equal(pane.hidden, false); assert.equal(toggle.attributes.get("aria-expanded"), "true");
  f.select(true);
  pane.fire("keydown", { code: "Escape", preventDefault() { throw new Error("selected pane must stay open"); } });
  assert.equal(pane.hidden, false);
  f.select(false);
  pane.fire("keydown", { code: "Escape", defaultPrevented: true, preventDefault() { throw new Error("overlay handled Escape"); } });
  assert.equal(pane.hidden, false);
  let prevented = false; pane.fire("keydown", { code: "Escape", preventDefault() { prevented = true; } });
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

test("floating inspector panel hosts compact cue accordions and preserves expansion across numeric chip edits and mode sync", () => {
  Object.assign(globalThis, { document: { createElement: () => new Element() } });
  const f = fixture(), props = f.nodes.get("studioInspectorProperties")!, toggle = f.nodes.get("btnInspectorToggle")!;
  let clip: ClipV2Document = {
    schema: "ws-companion-clip/v2", key: "nod", dur: 2,
    steps: [["at", 0], ["ik", "hand_r", [0.1, 1.0, 0.2], { dur: 0.3 }]],
  };
  const renderInPanel = () => renderStudioInspector(
    f.root as unknown as HTMLElement,
    clip,
    groupTimeline(clip)[0],
    false,
    clip,
    "",
    false,
    {
      begin() {},
      number(chip, value) { clip = patchNumericLiteral(clip, chip.path, value); },
      end() { renderInPanel(); },
      async source() {}, cue() {}, metadata() {}, error(err) { throw err; },
    },
    { compact: true },
  );
  toggle.fire("click");
  f.panel.sync();
  renderInPanel();

  assert.equal(f.root.parentNode, props);
  assert.equal(props.hidden, false);
  const cues = props.findAll("rsa-cue");
  assert.equal(cues.length, 2);
  assert.equal(cues[1]!.find("rsa-chip-wrap")!.hidden, true);
  assert.equal(cues[1]!.find("rsa-cue-chev")!.getAttribute("aria-expanded"), "false");

  cues[1]!.find("rsa-cue-chev")!.click();
  assert.equal(cues[1]!.find("rsa-chip-wrap")!.hidden, false);
  cues[1]!.find("rsa-chip")!.fire("keydown", { key: "ArrowRight" });
  f.state.drawerMode = "calibration"; f.panel.sync();
  assert.equal(props.hidden, true);
  f.state.drawerMode = "timeline-v2"; f.panel.sync();
  assert.equal(props.hidden, false);
  const rerendered = props.findAll("rsa-cue")[1]!;
  assert.equal(rerendered.find("rsa-cue-chev")!.getAttribute("aria-expanded"), "true");
  assert.equal(rerendered.find("rsa-chip-wrap")!.hidden, false);
  f.panel.dispose();
});
