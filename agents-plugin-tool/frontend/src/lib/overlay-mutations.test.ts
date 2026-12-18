import test, { type TestContext } from "node:test";
import assert from "node:assert/strict";
import { expandFrame } from "./overlay-presentation.ts";
import { installMaximizeAdapter } from "./overlay-maximize.ts";
import { installOverlayBroker } from "../ws-overlay-broker.ts";

interface FakeElement {
  nodeType: number; tagName: string; parentElement: FakeElement | null;
  classList: string[]; attributes: { name: string }[]; isConnected: boolean;
  contentWindow: object; loads: number; queries: number;
  matches(selector: string): boolean;
  removeAttribute(name: string): void;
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
    removeAttribute(name: string) { this.attributes = this.attributes.filter(a => a.name !== name); },
    contains(node: FakeElement | null) { for (let cur = node; cur; cur = cur.parentElement) if (cur === this) return true; return false; },
    querySelector(_selector: string): FakeElement | null { this.queries++; return null; },
    addEventListener() { this.loads++; }, removeEventListener() { this.loads--; },
  };
}
function record(target: unknown, added: unknown[] = [], removed: unknown[] = [], type = "childList", attributeName?: string): MutationRecord {
  return { type, target, addedNodes: added, removedNodes: removed, attributeName } as unknown as MutationRecord;
}
function observeFixture(t: TestContext, root?: FakeElement) {
  const callbacks = new Set<MutationCallback>();
  let observers = 0;
  const original = Object.getOwnPropertyDescriptor(globalThis, "MutationObserver");
  Object.defineProperty(globalThis, "MutationObserver", { configurable: true, value: class {
    readonly callback: MutationCallback;
    constructor(callback: MutationCallback) { observers++; this.callback = callback; }
    observe(target: unknown) { if (!root || target === root) callbacks.add(this.callback); }
    disconnect() { callbacks.delete(this.callback); }
  } });
  t.after(() => { if (original) Object.defineProperty(globalThis, "MutationObserver", original); else Reflect.deleteProperty(globalThis, "MutationObserver"); });
  const deliver = (records: MutationRecord[]) => callbacks.forEach(callback => callback(records, {} as MutationObserver));
  Object.defineProperty(deliver, "observerCount", { get: () => observers });
  return deliver as typeof deliver & { readonly observerCount: number };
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

test("maximize ignores board churn with zero subtree sweeps and reacts to owner attribute transitions", t => {
  const deliver = observeFixture(t);
  let queries = 0, opens = 0;
  let sheet: FakeElement | null = null;
  const body = element("BODY");
  const doc = { body, querySelector() { queries++; return sheet; } };
  const win = { parent: {}, document: doc } as unknown as Window;
  installMaximizeAdapter(win, () => { opens++; return { close() {}, replace() {} }; });
  queries = 0;
  const board = element("DIV", "", body);
  const boardChild = element("DIV", "", board), removed = element("DIV", "", board);
  deliver([record(board, [boardChild]), record(board, [], [removed])]);
  assert.equal(queries, 0); assert.equal(boardChild.queries, 0); assert.equal(removed.queries, 0);
  assert.equal(deliver.observerCount, 1);
  sheet = element("DIV", "sheet", body);
  deliver([record(sheet, [], [], "attributes", "data-max")]);
  assert.equal(opens, 1); assert.equal(queries, 1);
  deliver([record(sheet, [], [], "attributes", "data-float")]);
  deliver([record(sheet, [], [], "attributes", "hidden")]);
  assert.equal(queries, 3);
  const tip = element("ASIDE", "tooltip", body);
  deliver([record(tip, [], [], "attributes", "hidden")]);
  assert.equal(queries, 3);
});

// Exercise the real parent presentation, keeping its observer separate from child mutations.
function shellFrame(t: TestContext) {
  class ShellElement extends EventTarget {
    parentElement: ShellElement | null = null;
    children: ShellElement[] = [];
    inert = false;
    style = { setProperty() {} };
    attrs = new Map<string, string>();
    getAttribute(name: string) { return this.attrs.get(name) ?? null; }
    setAttribute(name: string, value: string) { this.attrs.set(name, value); }
    removeAttribute(name: string) { this.attrs.delete(name); }
  }
  const body = new ShellElement(), sibling = new ShellElement();
  const frame = Object.assign(new ShellElement(), {
    ownerDocument: { body, documentElement: new ShellElement(), activeElement: null },
    parentElement: body,
  });
  body.children.push(frame, sibling);
  const style = () => ({ position: "static", zIndex: "auto", getPropertyValue: () => "70" });
  for (const [key, value] of Object.entries({ HTMLElement: ShellElement, getComputedStyle: style })) {
    const original = Object.getOwnPropertyDescriptor(globalThis, key);
    Object.defineProperty(globalThis, key, { configurable: true, value });
    t.after(() => {
      if (original) Object.defineProperty(globalThis, key, original);
      else Reflect.deleteProperty(globalThis, key);
    });
  }
  return { frame: frame as unknown as HTMLIFrameElement, sibling };
}

for (const nested of [false, true]) {
  test(`clearing data-max and removing the ${nested ? "wrapper" : "card"} in one task releases the shell once`, t => {
    const body = element("BODY");
    const deliver = observeFixture(t, body);
    const { frame, sibling } = shellFrame(t);
    const wrapper = element("SPAN", "", body);
    const card = element("DIV", "", nested ? wrapper : body);
    card.attributes.push({ name: "data-max" });
    card.matches = selector => selector.includes(".bcard") &&
      (!selector.includes("[data-max]") || card.attributes.some(a => a.name === "data-max"));
    wrapper.querySelector = selector => card.matches(selector) ? card : null;
    const doc = { body, querySelector: (selector: string) => body.contains(card) && card.matches(selector) ? card : null };
    const win = { parent: {}, document: doc } as unknown as Window;
    let closes = 0;
    installMaximizeAdapter(win, descriptor => {
      assert.equal(descriptor.kind, "frame-expand");
      const view = expandFrame(frame, () => assert.fail("frame stayed mounted"));
      return { close() { closes++; view.close(); }, replace() {} };
    });
    assert.equal(sibling.inert, true);
    assert.equal(closes, 0);

    card.removeAttribute("data-max");
    const attr = record(card, [], [], "attributes", "data-max");
    const removed = nested ? wrapper : card;
    removed.parentElement = null;
    removed.isConnected = card.isConnected = false;
    deliver([attr, record(body, [], [removed])]);
    assert.equal(closes, 1);
    assert.equal(sibling.inert, false);
    assert.equal(frame.getAttribute("data-ws-overlay-expanded"), null);
    deliver([record(body, [], [element("DIV", "sheet")])]);
    assert.equal(closes, 1);
  });
}

test("removing a SPAN wrapper around the active owner closes the shell once", t => {
  const body = element("BODY");
  const deliver = observeFixture(t, body);
  const { frame, sibling } = shellFrame(t);
  const wrapper = element("SPAN", "", body);
  const card = element("DIV", "", wrapper);
  card.attributes.push({ name: "data-max" });
  card.matches = selector => selector.includes(".bcard") &&
    (!selector.includes("[data-max]") || card.attributes.some(a => a.name === "data-max"));
  const doc = { body, querySelector: (selector: string) => body.contains(card) && card.matches(selector) ? card : null };
  const win = { parent: {}, document: doc } as unknown as Window;
  let closes = 0;
  installMaximizeAdapter(win, descriptor => {
    assert.equal(descriptor.kind, "frame-expand");
    const view = expandFrame(frame, () => assert.fail("frame stayed mounted"));
    return { close() { closes++; view.close(); }, replace() {} };
  });
  assert.equal(sibling.inert, true);
  assert.equal(closes, 0);
  wrapper.parentElement = null;
  wrapper.isConnected = card.isConnected = false;
  deliver([record(body, [], [wrapper])]);
  assert.equal(closes, 1);
  assert.equal(sibling.inert, false);
  assert.equal(frame.getAttribute("data-ws-overlay-expanded"), null);
});

test("broker ignores draft and board churn with zero sweeps and discovers direct-body wrappers including SPAN", t => {
  const deliver = observeFixture(t);
  let queries = 0;
  const documentElement = element("HTML");
  const body = element("BODY", "", documentElement);
  const doc = { documentElement, body, querySelectorAll() { queries++; return []; } };
  const win = { location: { origin: "https://test.local", href: "https://test.local/" }, document: doc, addEventListener() {} };
  Object.assign(win, { parent: win });
  installOverlayBroker(win as unknown as Window);
  queries = 0;
  const editor = element("DIV", "editor", body), span = element("SPAN", "", editor);
  const pill = element("DIV", "", body); pill.classList.push("bpc-pill");
  const preview = element("DIV", "", body); preview.attributes.push({ name: "data-bpc-preview" });
  const board = element("DIV", "", body), boardChild = element("DIV", "", board), boardRemoved = element("DIV", "", board);
  deliver([record(editor, [{ nodeType: 3 }]), record(editor, [span]), record(pill, [element()]), record(preview, [element()]), record(body, [{ nodeType: 8 }]), record(body, [], [], "attributes", "class"), record(board, [boardChild]), record(board, [], [boardRemoved])]);
  assert.equal(queries, 0); assert.equal(span.queries, 0); assert.equal(boardChild.queries, 0); assert.equal(boardRemoved.queries, 0);
  assert.equal(deliver.observerCount, 1);
  const frame = element("IFRAME", "frame", body);
  const wrapper = element("SPAN", "", body);
  frame.parentElement = wrapper;
  wrapper.querySelector = () => { wrapper.queries++; return frame; };
  deliver([record(body, [wrapper])]);
  assert.equal(frame.loads, 1);
  assert.equal(wrapper.queries, 1);
  assert.equal(queries, 0);
  const more = element("DIV", "", board);
  deliver([record(board, [more])]);
  assert.equal(queries, 0); assert.equal(more.queries, 0); assert.equal(wrapper.queries, 1);
  wrapper.parentElement = null;
  wrapper.isConnected = frame.isConnected = false;
  deliver([record(body, [], [wrapper])]);
  assert.equal(frame.loads, 0);
  assert.equal(queries, 0);
});

test("broker and maximize share one mutation hub observer and stay quiet on board churn", t => {
  const deliver = observeFixture(t);
  let queries = 0;
  const documentElement = element("HTML");
  const body = element("BODY", "", documentElement);
  const doc = { documentElement, body, querySelector() { queries++; return null; } };
  const win = { parent: {}, location: { origin: "https://test.local", href: "https://test.local/" }, document: doc, addEventListener() {} };
  installOverlayBroker(win as unknown as Window);
  assert.equal(deliver.observerCount, 1);
  queries = 0;
  const board = element("DIV", "", body), child = element("DIV", "", board);
  deliver([record(board, [child])]);
  assert.equal(queries, 0); assert.equal(child.queries, 0);
});
