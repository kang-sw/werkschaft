import test, { type TestContext } from "node:test";
import assert from "node:assert/strict";
import { installMaximizeAdapter } from "./overlay-maximize.ts";
import { installOverlayBroker } from "../ws-overlay-broker.ts";

interface FakeElement {
  nodeType: number; tagName: string; parentElement: FakeElement | null;
  classList: string[]; attributes: { name: string }[]; isConnected: boolean;
  contentWindow: object; loads: number; queries: number;
  matches(selector: string): boolean;
  contains(node: FakeElement | null): boolean;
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
    contains(node: FakeElement | null) { for (let cur = node; cur; cur = cur.parentElement) if (cur === this) return true; return false; },
    querySelector(_selector: string): FakeElement | null { this.queries++; return null; },
    addEventListener() { this.loads++; }, removeEventListener() { this.loads--; },
  };
}
function record(target: unknown, added: unknown[] = [], removed: unknown[] = [], type = "childList", attributeName?: string): MutationRecord {
  return { type, target, addedNodes: added, removedNodes: removed, attributeName } as unknown as MutationRecord;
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
  const body = element("BODY");
  const doc = { body, querySelector() { queries++; return sheet; } };
  const win = { parent: {}, document: doc } as unknown as Window;
  installMaximizeAdapter(win, () => { opens++; return { close() { closes++; }, replace() {} }; });
  queries = 0;
  const editor = element("DIV", "editor", body), span = element("SPAN", "", editor), tip = element("ASIDE", "tooltip", body);
  deliver([record(editor, [{ nodeType: 3 }]), record(editor, [span]), record(tip, [], [], "attributes", "data-max"), record(body, [{ nodeType: 8 }])]);
  assert.equal(queries, 0); assert.equal(span.queries, 0);
  sheet = element("DIV", "sheet", body);
  deliver([record(sheet, [], [], "attributes", "data-max")]);
  assert.equal(opens, 1); assert.equal(queries, 1);
  const old = sheet; sheet = null;
  deliver([record(body, [], [old])]);
  assert.equal(closes, 1);
});

test("broker ignores typing without document/subtree queries and registers mounted frame hosts", t => {
  const deliver = observeFixture(t);
  let queries = 0;
  const frames: FakeElement[] = [];
  const documentElement = element("HTML");
  const body = element("BODY", "", documentElement);
  const doc = { documentElement, body, querySelectorAll() { queries++; return frames; } };
  const win = { location: { origin: "https://test.local", href: "https://test.local/" }, document: doc, addEventListener() {} };
  Object.assign(win, { parent: win });
  installOverlayBroker(win as unknown as Window);
  queries = 0;
  const editor = element("DIV", "editor", body), span = element("SPAN", "", editor);
  const pill = element("DIV", "", body); pill.classList.push("bpc-pill");
  const preview = element("DIV", "", body); preview.attributes.push({ name: "data-bpc-preview" });
  deliver([record(editor, [{ nodeType: 3 }]), record(editor, [span]), record(pill, [element()]), record(preview, [element()]), record(body, [{ nodeType: 8 }]), record(body, [], [], "attributes", "class")]);
  assert.equal(queries, 0); assert.equal(span.queries, 0);
  const frame = element("IFRAME", "frame", body); frames.push(frame);
  const wrapper = element("DIV", "", body); wrapper.querySelector = () => frame;
  deliver([record(body, [wrapper])]);
  assert.equal(frame.loads, 1); assert.equal(queries, 1);
  frame.isConnected = false; frames.pop();
  deliver([record(body, [], [frame])]);
  assert.equal(frame.loads, 0);
});
