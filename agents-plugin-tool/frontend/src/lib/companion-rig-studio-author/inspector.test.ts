import assert from "node:assert/strict";
import { test } from "node:test";
import { renderStudioInspector } from "./inspector.ts";
import { groupTimeline } from "./timeline.ts";
import { patchNumericLiteral } from "./numbers.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";

class Element {
  children: Element[] = []; parent?: Element;
  className = ""; textContent = ""; value = ""; dataset = {};
  classList = { toggle() {}, contains() { return false; } };
  listeners = new Map<string, (event: { key?: string }) => void>();
  append(...nodes: Element[]) { for (const node of nodes) { node.parent = this; this.children.push(node); } }
  replaceChildren(...nodes: Element[]) { this.children = []; this.append(...nodes); }
  replaceWith(node: Element) { const at = this.parent!.children.indexOf(this); this.parent!.children[at] = node; node.parent = this.parent; }
  addEventListener(name: string, action: (event: { key?: string }) => void) { this.listeners.set(name, action); }
  setAttribute() {} focus() {} select() {}
  emit(name: string, key?: string) { this.listeners.get(name)?.({ key }); }
  find(cls: string): Element | undefined { return this.className === cls ? this : this.children.map(node => node.find(cls)).find(Boolean); }
}

test("inspector labels route through the page i18n table instead of hardcoded English", () => {
  Object.assign(globalThis, { document: { createElement: () => new Element() },
    window: { wsT: (key: string, ...args: (string | number)[]) => "T:" + key + (args.length ? "|" + args.join(",") : "") } });
  try {
    const doc: ClipV2Document = { schema: "ws-companion-clip/v2", key: "test", steps: [["ik", "hand_l", [0, 1, 0], { pole: [0, 0, 1] }]] };
    const root = new Element();
    renderStudioInspector(root as unknown as HTMLElement, doc, groupTimeline(doc)[0], false, doc, "", false, {
      begin() {}, end() {}, number() {}, async source() {}, cue() {}, metadata() {}, error(error) { throw error; }
    });
    const texts: string[] = [];
    const walk = (node: Element) => { if (node.textContent) texts.push(node.textContent); node.children.forEach(walk); };
    walk(root);
    for (const key of ["rows_chips", "pole", "json_source", "validate_apply", "metadata"]) {
      assert.ok(texts.includes("T:js.companion.rig_studio.author." + key), key);
    }
    assert.ok(texts.includes("T:js.companion.rig_studio.author.cue_at|0.00,T:js.companion.rig_studio.author.cues"));
    assert.ok(texts.includes("T:js.companion.rig_studio.author.expose "));
    assert.equal(texts.some(text => /Validate|Rows \/ Chips|JSON Source|Action metadata|Expose to agent/.test(text)), false);
  } finally { delete (globalThis as { window?: unknown }).window; }
});

test("numeric inline DOM editor cancels blank/nonfinite/Escape without starting a gesture; explicit zero commits", () => {
  Object.assign(globalThis, { document: { createElement: () => new Element() } });
  let doc: ClipV2Document = { schema: "ws-companion-clip/v2", key: "test", steps: [["expr", "happy", .5]] };
  const root = new Element(), calls: string[] = [];
  renderStudioInspector(root as unknown as HTMLElement, doc, groupTimeline(doc)[0], false, doc, "", false, {
    begin() { calls.push("begin"); }, end() { calls.push("end"); },
    number(chip, value) { doc = patchNumericLiteral(doc, chip.path, value); calls.push("edit"); },
    async source() {}, cue() {}, metadata() {}, error(error) { throw error; }
  });
  for (const [value, event, key] of [["", "blur"], ["  ", "keydown", "Enter"], ["invalid", "blur"], ["Infinity", "keydown", "Enter"], ["0", "keydown", "Escape"]]) {
    root.find("rsa-chip")!.emit("dblclick");
    const input = root.find("rsa-number-input")!; input.value = value!; input.emit(event!, key);
    assert.equal(doc.steps[0]![2], .5);
    assert.deepEqual(calls, [], "cancel must not dirty history or schedule an autosave");
  }
  root.find("rsa-chip")!.emit("dblclick");
  const input = root.find("rsa-number-input")!; input.value = "0"; input.emit("keydown", "Enter"); input.emit("blur");
  assert.equal(doc.steps[0]![2], 0);
  assert.deepEqual(calls, ["begin", "edit", "end"], "Enter plus blur commits once");
});
