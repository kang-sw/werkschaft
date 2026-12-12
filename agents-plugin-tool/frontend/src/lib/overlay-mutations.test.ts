import test, { type TestContext } from "node:test";
import assert from "node:assert/strict";
import { installMaximizeAdapter } from "./overlay-maximize.ts";
import { installOverlayBroker } from "../ws-overlay-broker.ts";

interface FakeElement {
  nodeType: number; tagName: string; parentElement: FakeElement | null;
  classList: string[]; attributes: { name: string }[]; isConnected: boolean;
  contentWindow: object; loads: number; queries: number;
  matches(selector: string): boolean;
  querySelector(selector: string): FakeElement | null;
  addEventListener(): void; removeEventListener(): void;
}
function element(tagName = "DIV", kind = "", parentElement: FakeElement | null = null): FakeElement {
  return {
    nodeType: 1, tagName, parentElement, classList: [] as string[], attributes: [] as { name: string }[],
    isConnected: true, contentWindow: {}, loads: 0, queries: 0,
    matches(selector: string) {
      if (kind === "editor") return selector.includes("[contenteditable]");
      if (kind === "tooltip") return selector.includes("[role=tooltip]");
      if (kind === "frame") return selector.includes("iframe.sframe");
      if (kind === "sheet") return selector.includes(".bcard");
      return false;
    },
    querySelector(_selector: string): FakeElement | null { this.queries++; return null; },
    addEventListener() { this.loads++; }, removeEventListener() { this.loads--; },
  };
}
function record(target: unknown, added: unknown[] = [], removed: unknown[] = [], type = "childList"): MutationRecord {
  return { type, target, addedNodes: added, removedNodes: removed } as unknown as MutationRecord;
}
function observeFixture(t: TestContext) {
  const callbacks: MutationCallback[] = [];
  const original = Object.getOwnPropertyDescriptor(globalThis, "MutationObserver");
  Object.defineProperty(globalThis, "MutationObserver", { configurable: true, value: class {
    constructor(callback: MutationCallback) { callbacks.push(callback); }
    observe() {} disconnect() {}
  } });
  t.after(() => { if (original) Object.defineProperty(globalThis, "MutationObserver", original); else Reflect.deleteProperty(globalThis, "MutationObserver"); });
  return (records: MutationRecord[]) => callbacks.forEach(callback => callback(records, {} as MutationObserver));
}

test("maximize observer does no queries for draft edits or unrelated hidden writes, but tracks sheets", t => {
  const deliver = observeFixture(t);
  let queries = 0, opens = 0, closes = 0;
  let sheet: FakeElement | null = null;
  const doc = { body: {}, querySelector() { queries++; return sheet; } };
  const win = { parent: {}, document: doc } as unknown as Window;
  installMaximizeAdapter(win, () => { opens++; return { close() { closes++; }, replace() {} }; });
  queries = 0;
  const editor = element("DIV", "editor"), span = element("SPAN", "", editor), tip = element("ASIDE", "tooltip");
  deliver([record(editor, [{ nodeType: 3 }]), record(editor, [span]), record(tip, [], [], "attributes"), record({}, [{ nodeType: 8 }])]);
  assert.equal(queries, 0); assert.equal(span.queries, 0);
  sheet = element("DIV", "sheet");
  deliver([record(sheet, [], [], "attributes")]);
  assert.equal(opens, 1); assert.equal(queries, 1);
  const old = sheet; sheet = null;
  deliver([record({}, [], [old])]);
  assert.equal(closes, 1);
});

test("broker ignores typing without document/subtree queries and registers mounted frame hosts", t => {
  const deliver = observeFixture(t);
  let queries = 0;
  const frames: FakeElement[] = [];
  const doc = { documentElement: {}, body: {}, querySelectorAll() { queries++; return frames; } };
  const win = { location: { origin: "https://test.local", href: "https://test.local/" }, document: doc, addEventListener() {} };
  Object.assign(win, { parent: win });
  installOverlayBroker(win as unknown as Window);
  queries = 0;
  const editor = element("DIV", "editor"), span = element("SPAN", "", editor);
  const pill = element("DIV"); pill.classList.push("bpc-pill");
  const preview = element("DIV"); preview.attributes.push({ name: "data-bpc-preview" });
  deliver([record(editor, [{ nodeType: 3 }]), record(editor, [span]), record(pill, [element()]), record(preview, [element()]), record({}, [{ nodeType: 8 }]), record({}, [], [], "attributes")]);
  assert.equal(queries, 0); assert.equal(span.queries, 0);
  const frame = element("IFRAME", "frame"); frames.push(frame);
  const wrapper = element(); wrapper.querySelector = () => frame;
  deliver([record({}, [wrapper])]);
  assert.equal(frame.loads, 1); assert.equal(queries, 1);
  frame.isConnected = false; frames.pop();
  deliver([record({}, [], [frame])]);
  assert.equal(frame.loads, 0);
});
