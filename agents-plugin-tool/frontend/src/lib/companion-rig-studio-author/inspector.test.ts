import assert from "node:assert/strict";
import { test } from "node:test";
import { createSelectionController } from "./selection-controller.ts";
import { cueIdentityOf } from "./gizmo.ts";
import { renderStudioInspector, syncInspectorSelection } from "./inspector.ts";
import { groupTimeline } from "./timeline.ts";
import { patchNumericLiteral } from "./numbers.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";

class Element {
  children: Element[] = []; parent?: Element;
  className = ""; textContent = ""; value = ""; type = ""; hidden = false; disabled = false; title = "";
  dataset: Record<string, string> = {};
  attributes = new Map<string, string>();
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
  listeners = new Map<string, (event: unknown) => void>();
  append(...nodes: Element[]) { for (const node of nodes) { node.parent = this; this.children.push(node); } }
  replaceChildren(...nodes: Element[]) { this.children = []; this.append(...nodes); }
  replaceWith(node: Element) { const at = this.parent!.children.indexOf(this); this.parent!.children[at] = node; node.parent = this.parent; }
  addEventListener(name: string, action: (event: unknown) => void) { this.listeners.set(name, action); }
  setAttribute(name: string, value: string) { this.attributes.set(name, value); }
  getAttribute(name: string) { return this.attributes.get(name) ?? null; }
  focus() {} select() {} setPointerCapture() {}
  closest(selector: string): Element | null {
    const names = selector.split(",").map(part => part.trim().replace(/^\./, ""));
    for (let current: Element | undefined = this; current; current = current.parent) {
      if (names.some(name => current!.classList.contains(name))) return current;
    }
    return null;
  }
  click(target: Element = this) {
    let stopped = false;
    const event = { target, stopPropagation() { stopped = true; } };
    for (let current: Element | undefined = this; current && !stopped; current = current.parent) {
      current.listeners.get("click")?.(event);
    }
  }
  emit(name: string, key?: string) { this.listeners.get(name)?.({ key, code: key, stopPropagation() {}, preventDefault() {} }); }
  emitEvent(name: string, event: Record<string, unknown>) { this.listeners.get(name)?.({ preventDefault() {}, ...event }); }
  querySelectorAll(selector: string): Element[] { return this.children.flatMap(node => node.findAll(selector.slice(1))); }
  find(cls: string): Element | undefined { return this.classList.contains(cls) ? this : this.children.map(node => node.find(cls)).find(Boolean); }
  findAll(cls: string): Element[] {
    return [...(this.classList.contains(cls) ? [this] : []), ...this.children.flatMap(node => node.findAll(cls))];
  }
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
    const input = root.find("rsa-number-input")!; input.value = value!;
    if (key === "Escape") {
      let stopped = false;
      input.emitEvent("keydown", { code: "Escape", stopPropagation() { stopped = true; } });
      assert.equal(stopped, true);
      assert.equal(root.find("rsa-number-input"), undefined);
    } else input.emit(event!, key);
    assert.equal(doc.steps[0]![2], .5);
    assert.deepEqual(calls, [], "cancel must not dirty history or schedule an autosave");
  }
  root.find("rsa-chip")!.emit("dblclick");
  const input = root.find("rsa-number-input")!; input.value = "0"; input.emit("keydown", "Enter"); input.emit("blur");
  assert.equal(doc.steps[0]![2], 0);
  assert.deepEqual(calls, ["begin", "edit", "end"], "Enter plus blur commits once");
});

test("compact inspector collapses cue rows by default, selects gizmos on row click, and preserves accordion expansion across numeric edits", () => {
  Object.assign(globalThis, { document: { createElement: () => new Element() } });
  let doc: ClipV2Document = {
    schema: "ws-companion-clip/v2",
    key: "reach",
    dur: 3,
    steps: [
      ["at", 0.5],
      ["ik", "hand_r", [0.1, 1.2, 0.3], { pole: [0.2, 1.1, 0], dur: 0.4 }],
      ["at", 1.5],
      ["expr", "happy", 0.6],
    ],
  };
  const root = new Element();
  const events: string[] = [];
  const selection = createSelectionController();
  selection.subscribe(next => syncInspectorSelection(root as unknown as HTMLElement, next));
  const render = (atIndex = 0) => renderStudioInspector(
    root as unknown as HTMLElement,
    doc,
    groupTimeline(doc)[atIndex],
    false,
    doc,
    "",
    false,
    {
      begin() { events.push("begin"); },
      number(chip, value) { doc = patchNumericLiteral(doc, chip.path, value); events.push("number"); },
      end() { events.push("end"); render(atIndex); },
      async source() {},
      cue(index, slot) { events.push(`cue:${index}:${slot ?? "target"}`); selection.selectCue(cueIdentityOf(doc, index)!, index, slot); },
      metadata() {},
      error(error) { throw error; },
    },
    { compact: true, selection: selection.get },
  );
  render(0);

  const cues = root.findAll("rsa-cue");
  assert.equal(cues.length, 2);
  for (const cue of cues) {
    assert.equal(cue.dataset.compact, "true");
    assert.equal(cue.dataset.expanded, "false");
    assert.equal(cue.find("rsa-chip-wrap")!.hidden, true);
    assert.equal(cue.find("rsa-cue-chev")!.getAttribute("aria-expanded"), "false");
    assert.equal(cue.find("rsa-cue-chev-glyph")!.textContent, "▸");
    assert.ok(cue.find("rsa-cue-row")!.find("rsa-cue-title"));
    assert.ok(cue.find("rsa-cue-row")!.find("rsa-cue-summary"));
  }
  assert.equal(cues[1]!.find("rsa-cue-title")!.title, "ik  hand_r");
  assert.equal(root.findAll("rsa-source").length, 0, "compact mode omits raw source/metadata drawers");

  // Row summary / title click selects gizmo immediately without expanding accordion.
  cues[1]!.find("rsa-cue-summary")!.click();
  assert.deepEqual(events, ["cue:1:target"]);
  assert.equal(cues[1]!.classList.contains("rsa-cue-active"), true);
  assert.equal(cues[1]!.find("rsa-cue-chev")!.getAttribute("aria-expanded"), "false");
  assert.equal(cues[1]!.find("rsa-cue-chev-glyph")!.textContent, "▸");

  // Pole click selects pole slot cleanly without also firing target cue.
  cues[1]!.find("rsa-cue-pole")!.click();
  assert.deepEqual(events, ["cue:1:target", "cue:1:pole"]);

  // Chevron click toggles accordion expansion without triggering gizmo selection.
  events.length = 0;
  cues[1]!.find("rsa-cue-chev")!.click();
  assert.deepEqual(events, []);
  assert.equal(cues[1]!.dataset.expanded, "true");
  assert.equal(cues[1]!.find("rsa-cue-chev")!.getAttribute("aria-expanded"), "true");
  assert.equal(cues[1]!.find("rsa-cue-chev-glyph")!.textContent, "▾");
  assert.equal(cues[1]!.find("rsa-chip-wrap")!.hidden, false);

  // Numeric edit inside the expanded cue re-renders the inspector and preserves expansion + selection.
  cues[1]!.find("rsa-chip")!.emit("keydown", "ArrowRight");
  let updatedCues = root.findAll("rsa-cue");
  assert.equal(updatedCues[0]!.dataset.expanded, "false");
  assert.equal(updatedCues[1]!.dataset.expanded, "true");
  assert.equal(updatedCues[1]!.find("rsa-cue-chev-glyph")!.textContent, "▾");
  assert.equal(updatedCues[1]!.find("rsa-chip-wrap")!.hidden, false);
  assert.equal(updatedCues[1]!.classList.contains("rsa-cue-active"), true);

  // Expanding and editing the 'at' cue shifts group.atS while preserving expanded rows for this group.
  updatedCues[0]!.find("rsa-cue-chev")!.click();
  updatedCues[0]!.find("rsa-chip")!.emit("keydown", "ArrowRight");
  updatedCues = root.findAll("rsa-cue");
  assert.equal(updatedCues[0]!.dataset.expanded, "true");
  assert.equal(updatedCues[1]!.dataset.expanded, "true");

  // Live edit re-render from outside inspector (e.g. gizmo/draft tweak at same group) preserves expansion.
  doc = patchNumericLiteral(doc, ["steps", 1, 2, 0], 0.25);
  render(0);
  updatedCues = root.findAll("rsa-cue");
  assert.equal(updatedCues[0]!.dataset.expanded, "true");
  assert.equal(updatedCues[1]!.dataset.expanded, "true");

  // Rejected 'at' edits (thrown or silently ignored without shifting group) must not arm preserveAtShiftFrom for later unrelated seeks.
  updatedCues[0]!.find("rsa-cue-chev")!.click();
  let rejectMode: "none" | "throw" | "silent" = "none";
  const guardedRoot = new Element();
  const renderGuarded = (atIndex = 0) => renderStudioInspector(
    guardedRoot as unknown as HTMLElement,
    doc,
    groupTimeline(doc)[atIndex],
    false,
    doc,
    "",
    false,
    {
      begin() {},
      number(chip, value) {
        if (rejectMode === "throw") throw new Error("rejected at");
        if (rejectMode === "silent") return;
        doc = patchNumericLiteral(doc, chip.path, value);
      },
      end() { renderGuarded(atIndex); },
      async source() {}, cue() {}, metadata() {},
      error() {},
    },
    { compact: true },
  );
  renderGuarded(0);
  for (const mode of ["throw", "silent"] as const) {
    renderGuarded(0);
    guardedRoot.findAll("rsa-cue")[0]!.find("rsa-cue-chev")!.click();
    assert.equal(guardedRoot.findAll("rsa-cue")[0]!.dataset.expanded, "true");
    rejectMode = mode;
    guardedRoot.findAll("rsa-cue")[0]!.find("rsa-chip")!.emit("keydown", "ArrowRight");
    rejectMode = "none";
    renderGuarded(1);
    assert.equal(guardedRoot.findAll("rsa-cue")[0]!.dataset.expanded, "false", `${mode} at rejection must not preserve across unrelated seek`);
  }

  // Seeking to a different timeline group or switching clips resets rows to default collapsed.
  render(1);
  assert.equal(root.findAll("rsa-cue")[0]!.dataset.expanded, "false");
  assert.equal(root.findAll("rsa-cue")[0]!.find("rsa-cue-chev-glyph")!.textContent, "▸");
  render(0);
  assert.equal(root.findAll("rsa-cue")[1]!.dataset.expanded, "false");
});

test("pointercancel and lostpointercapture pair begin and end calls cleanly once per drag gesture", () => {
  const scheduled = new Map<number, () => void>();
  let nextFrameId = 1;
  Object.assign(globalThis, {
    document: { createElement: () => new Element() },
    requestAnimationFrame: (fn: () => void) => { const id = nextFrameId++; scheduled.set(id, fn); return id; },
    cancelAnimationFrame: (id: number) => { scheduled.delete(id); },
  });
  try {
    let doc: ClipV2Document = { schema: "ws-companion-clip/v2", key: "drag", steps: [["expr", "happy", 0.5]] };
    const root = new Element(), calls: string[] = [];
    renderStudioInspector(root as unknown as HTMLElement, doc, groupTimeline(doc)[0], false, doc, "", false, {
      begin() { calls.push("begin"); },
      number(chip, value) { doc = patchNumericLiteral(doc, chip.path, value); calls.push(`number:${value}`); },
      end() { calls.push("end"); },
      async source() {}, cue() {}, metadata() {}, error(error) { throw error; },
    }, { compact: true });

    const chip = root.find("rsa-chip")!;
    chip.emitEvent("pointerdown", { button: 0, pointerId: 1, clientX: 100 });
    chip.emitEvent("pointermove", { pointerId: 1, clientX: 112 });
    assert.equal(scheduled.size, 1);
    chip.emitEvent("pointercancel", { pointerId: 1 });
    chip.emitEvent("lostpointercapture", { pointerId: 1 });
    assert.equal(scheduled.size, 0, "pending rAF is flushed and cancelled cleanly");
    assert.deepEqual(calls, ["begin", "number:0.65", "end"]);

    calls.length = 0;
    chip.emitEvent("pointerdown", { button: 0, pointerId: 2, clientX: 100 });
    chip.emitEvent("lostpointercapture", { pointerId: 2 });
    chip.emitEvent("pointerup", { pointerId: 2 });
    assert.deepEqual(calls, ["begin", "end"], "lostpointercapture ends gesture once even if pointerup follows");
  } finally {
    delete (globalThis as { requestAnimationFrame?: unknown; cancelAnimationFrame?: unknown }).requestAnimationFrame;
    delete (globalThis as { requestAnimationFrame?: unknown; cancelAnimationFrame?: unknown }).cancelAnimationFrame;
  }
});
