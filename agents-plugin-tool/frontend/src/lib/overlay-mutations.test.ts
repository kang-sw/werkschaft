import test, { type TestContext } from "node:test";
import assert from "node:assert/strict";
import { expandFrame } from "./overlay-presentation.ts";
import { installMaximizeAdapter } from "./overlay-maximize.ts";
import { installOverlayBroker } from "../ws-overlay-broker.ts";

class ProxyStub {
  messages: unknown[] = [];
  postMessage(message: unknown) { this.messages.push(message); }
}
interface FakeElement {
  nodeType: number; tagName: string; parentElement: FakeElement | null;
  children: FakeElement[];
  classList: string[]; attributes: { name: string }[]; isConnected: boolean;
  contentWindow: ProxyStub | null; loads: number; queries: number; draftProbes: number;
  matches(selector: string): boolean;
  removeAttribute(name: string): void;
  contains(node: FakeElement | null): boolean;
  querySelector(selector: string): FakeElement | null;
  querySelectorAll(selector: string): FakeElement[];
  getElementsByTagName(tagName: string): FakeElement[];
  addEventListener(type: string, listener: () => void): void;
  removeEventListener(type: string, listener: () => void): void;
  dispatchEvent(type: string): void;
}
function element(tagName = "DIV", kind = "", parentElement: FakeElement | null = null): FakeElement {
  const listeners = new Map<string, Set<() => void>>();
  const el: FakeElement = {
    nodeType: 1, tagName, parentElement, children: [], classList: [], attributes: [] as { name: string }[],
    isConnected: true, contentWindow: new ProxyStub(), loads: 0, queries: 0, draftProbes: 0,
    matches(selector: string) {
      if (selector.includes("[contenteditable]")) el.draftProbes++;
      if (kind === "editor") return selector.includes("[contenteditable]");
      if (kind === "tooltip") return selector.includes("[role=tooltip]");
      if (kind === "sheet") return selector.includes(".bcard");
      if (kind === "frame") return selector.includes("iframe.sframe");
      if (tagName === "IFRAME" && selector.includes("iframe")) {
        return el.classList.some(c => c === "sframe" || c === "rsa-chat-frame" || c === "ws-cm-frame") ||
          el.attributes.some(a => a.name === "data-ws-overlay-child");
      }
      if (selector.includes("[contenteditable]")) {
        return tagName === "TEXTAREA" || tagName === "INPUT" ||
          el.classList.some(c => c === "wb-treply" || c === "md-editor" || c === "cap-editor" || c === "wbref-pop") ||
          el.attributes.some(a => a.name === "contenteditable");
      }
      if (el.classList.includes("topic") && selector.includes("section.topic")) return true;
      for (const cls of ["bcard", "entry-panel", "fpane", "gwin-back"]) {
        if (el.classList.includes(cls) && selector.includes("." + cls)) return true;
      }
      return false;
    },
    removeAttribute(name: string) { el.attributes = el.attributes.filter(a => a.name !== name); },
    contains(node: FakeElement | null) { for (let cur = node; cur; cur = cur.parentElement) if (cur === el) return true; return false; },
    querySelector(selector: string) { el.queries++; return find(el, selector); },
    querySelectorAll(selector: string) {
      el.queries++;
      const found: FakeElement[] = [];
      const visit = (node: FakeElement) => {
        for (const child of node.children) {
          if (child.matches(selector)) found.push(child);
          visit(child);
        }
      };
      visit(el);
      return found;
    },
    getElementsByTagName(name: string) {
      const found: FakeElement[] = [];
      const visit = (node: FakeElement) => {
        for (const child of node.children) {
          if (child.tagName === name.toUpperCase()) found.push(child);
          visit(child);
        }
      };
      visit(el);
      return found;
    },
    addEventListener(type: string, listener: () => void) {
      let set = listeners.get(type);
      if (!set) listeners.set(type, set = new Set());
      if (!set.has(listener)) { set.add(listener); if (type === "load") el.loads++; }
    },
    removeEventListener(type: string, listener: () => void) {
      const set = listeners.get(type);
      if (set?.delete(listener) && type === "load") el.loads--;
    },
    dispatchEvent(type: string) {
      for (const listener of [...(listeners.get(type) ?? [])]) listener();
    },
  };
  if (parentElement) parentElement.children.push(el);
  return el;
}
function find(root: FakeElement, selector: string): FakeElement | null {
  for (const child of root.children) {
    if (child.matches(selector)) return child;
    const nested = find(child, selector);
    if (nested) return nested;
  }
  return null;
}
function detach(parent: FakeElement, child: FakeElement) {
  parent.children = parent.children.filter(c => c !== child);
  child.parentElement = null;
  const mark = (node: FakeElement) => { node.isConnected = false; for (const c of node.children) mark(c); };
  mark(child);
}
function move(parent: FakeElement, child: FakeElement, next: FakeElement) {
  parent.children = parent.children.filter(c => c !== child);
  child.parentElement = next;
  next.children.push(child);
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

interface BrokerWorld {
  deliver: ReturnType<typeof observeFixture>;
  doc: { documentElement: FakeElement; body: FakeElement; activeElement: null };
  body: FakeElement;
  stats: { iframeSearches: number; documentQueries: number };
  nextMessageId: number;
  message(source: object, data: object): void;
  install(): ReturnType<typeof installOverlayBroker>;
}
function brokerWorld(t: TestContext, top = true): BrokerWorld {
  const deliver = observeFixture(t);
  const documentElement = element("HTML");
  const body = element("BODY", "", documentElement);
  const stats = { iframeSearches: 0, documentQueries: 0 };
  const descendants = (root: FakeElement): FakeElement[] =>
    root.children.flatMap(child => [child, ...descendants(child)]);
  const doc = {
    documentElement, body, activeElement: null,
    getElementsByTagName(tagName: string) {
      if (tagName.toLowerCase() === "iframe") stats.iframeSearches++;
      return descendants(documentElement).filter(el => el.tagName === tagName.toUpperCase());
    },
    querySelectorAll(selector: string) {
      stats.documentQueries++;
      return descendants(documentElement).filter(el => el.matches(selector));
    },
    querySelector(selector: string) {
      stats.documentQueries++;
      return descendants(documentElement).find(el => el.matches(selector)) ?? null;
    },
    addEventListener() {},
  };
  const listeners = new Map<string, Set<(event: { source: object; origin: string; data: object }) => void>>();
  const win = {
    location: { origin: "https://test.local", href: "https://test.local/" },
    document: doc,
    addEventListener(type: string, listener: (event: { source: object; origin: string; data: object }) => void) {
      let set = listeners.get(type);
      if (!set) listeners.set(type, set = new Set());
      set.add(listener);
    },
    removeEventListener(type: string, listener: (event: { source: object; origin: string; data: object }) => void) {
      listeners.get(type)?.delete(listener);
    },
    setTimeout() { return 1; },
    clearTimeout() {},
    parent: null as unknown,
  };
  win.parent = top ? win : {};
  const message = (source: object, data: object) => {
    for (const listener of [...(listeners.get("message") ?? [])]) {
      listener({ source, origin: win.location.origin, data });
    }
  };
  return {
    deliver, doc, body, stats, message, nextMessageId: 0,
    install: () => installOverlayBroker(win as unknown as Window),
  };
}
function sendOpen(world: BrokerWorld, source: ProxyStub) {
  world.message(source, {
    wsOverlay: true, v: 1, id: "child:" + ++world.nextMessageId, action: "open",
    descriptor: { kind: "image", src: "https://test.local/a.png" },
  });
}
function accepted(source: ProxyStub) {
  return source.messages.some(message => (message as { action?: string }).action === "accepted");
}

test("broker seeds preexisting known iframe hosts including multiple nested frames once", t => {
  const world = brokerWorld(t);
  const direct = element("IFRAME", "frame", world.body);
  const wrapper = element("DIV", "", world.body);
  const nested = element("SPAN", "", wrapper);
  const nestedFrame = element("IFRAME", "frame", nested);
  const attributed = element("IFRAME", "", nested);
  attributed.attributes.push({ name: "data-ws-overlay-child" });
  const other = element("IFRAME", "", world.body);
  world.install();
  assert.equal(world.stats.iframeSearches, 1);
  assert.equal(world.stats.documentQueries, 0);
  assert.equal(direct.loads, 1);
  assert.equal(nestedFrame.loads, 1);
  assert.equal(attributed.loads, 1);
  assert.equal(other.loads, 0);
  const board = element("DIV", "", world.body), child = element("DIV", "", board);
  world.deliver([record(board, [child])]);
  assert.equal(world.stats.iframeSearches, 1);
  assert.equal(world.stats.documentQueries, 0);
});

test("broker retains explicit frame registration across same-task connected wrapper moves to nested parents", t => {
  const world = brokerWorld(t);
  const broker = world.install();
  const wrapper = element("SPAN", "", world.body);
  const frame = element("IFRAME", "frame", wrapper);
  const proxy = frame.contentWindow!;
  broker.registerFrame(frame as unknown as HTMLIFrameElement);
  assert.equal(frame.loads, 1);
  sendOpen(world, proxy);
  assert.equal(accepted(proxy), true);
  proxy.messages.length = 0;
  const nested = element("DIV", "", world.body);
  move(world.body, wrapper, nested);
  world.deliver([record(world.body, [], [wrapper]), record(nested, [wrapper])]);
  assert.equal(frame.loads, 1);
  assert.equal(world.stats.iframeSearches, 1);
  assert.equal(world.stats.documentQueries, 0);
  sendOpen(world, proxy);
  assert.equal(accepted(proxy), true);
});

test("broker revokes cached window proxies on load and on removal with null contentWindow", t => {
  const world = brokerWorld(t);
  const broker = world.install();
  const wrapper = element("SPAN", "", world.body);
  const frame = element("IFRAME", "frame", wrapper);
  const first = frame.contentWindow!;
  broker.registerFrame(frame as unknown as HTMLIFrameElement);
  sendOpen(world, first);
  assert.equal(accepted(first), true);
  first.messages.length = 0;
  const second = new ProxyStub();
  frame.contentWindow = second;
  frame.dispatchEvent("load");
  sendOpen(world, first);
  assert.equal(first.messages.length, 0);
  sendOpen(world, second);
  assert.equal(accepted(second), true);
  second.messages.length = 0;
  frame.contentWindow = null;
  detach(world.body, wrapper);
  world.deliver([record(world.body, [], [wrapper])]);
  assert.equal(frame.loads, 0);
  sendOpen(world, second);
  assert.equal(second.messages.length, 0);
});

test("broker checks drafts only for matched host iframes and skips draft registration", t => {
  const world = brokerWorld(t);
  world.install();
  const editor = element("DIV", "editor", world.body);
  const deepDraft = element("IFRAME", "frame", editor);
  world.deliver([record(editor, [deepDraft])]);
  assert.equal(deepDraft.loads, 0);
  assert.equal(editor.queries, 0);
  const draftWrapper = element("DIV", "editor", world.body);
  const wrappedDraft = element("IFRAME", "frame", draftWrapper);
  world.deliver([record(world.body, [draftWrapper])]);
  assert.equal(wrappedDraft.loads, 0);
  const wrapper = element("SPAN", "", world.body);
  const frame = element("IFRAME", "frame", wrapper);
  world.deliver([record(world.body, [wrapper])]);
  assert.equal(frame.loads, 1);
  assert.equal(wrapper.queries, 1);
  assert.equal(world.stats.documentQueries, 0);
  const board = element("DIV", "", world.body), boardChild = element("DIV", "", board);
  world.deliver([record(board, [boardChild])]);
  assert.equal(boardChild.draftProbes, 0);
  assert.equal(boardChild.queries, 0);
});

test("broker ignores draft and board churn with zero sweeps and discovers direct-body wrappers including SPAN", t => {
  const world = brokerWorld(t);
  world.install();
  const editor = element("DIV", "editor", world.body), span = element("SPAN", "", editor);
  const pill = element("DIV", "", world.body); pill.classList.push("bpc-pill");
  const preview = element("DIV", "", world.body); preview.attributes.push({ name: "data-bpc-preview" });
  const board = element("DIV", "", world.body), boardChild = element("DIV", "", board), boardRemoved = element("DIV", "", board);
  world.deliver([record(editor, [{ nodeType: 3 }]), record(editor, [span]), record(pill, [element()]), record(preview, [element()]), record(world.body, [{ nodeType: 8 }]), record(world.body, [], [], "attributes", "class"), record(board, [boardChild]), record(board, [], [boardRemoved])]);
  assert.equal(world.stats.documentQueries, 0);
  assert.equal(world.stats.iframeSearches, 1);
  assert.equal(span.queries, 0); assert.equal(boardChild.queries, 0); assert.equal(boardRemoved.queries, 0);
  assert.equal(span.draftProbes, 0); assert.equal(boardChild.draftProbes, 0); assert.equal(boardRemoved.draftProbes, 0);
  assert.equal(world.deliver.observerCount, 1);
  const frame = element("IFRAME", "frame", world.body);
  const wrapper = element("SPAN", "", world.body);
  move(world.body, frame, wrapper);
  world.deliver([record(world.body, [wrapper])]);
  assert.equal(frame.loads, 1);
  assert.equal(wrapper.queries, 1);
  assert.equal(world.stats.documentQueries, 0);
  const more = element("DIV", "", board);
  world.deliver([record(board, [more])]);
  assert.equal(world.stats.documentQueries, 0); assert.equal(more.queries, 0); assert.equal(wrapper.queries, 1);
  detach(world.body, wrapper);
  world.deliver([record(world.body, [], [wrapper])]);
  assert.equal(frame.loads, 0);
  assert.equal(world.stats.documentQueries, 0);
});

test("broker and maximize share one mutation hub observer and stay quiet on board churn", t => {
  const world = brokerWorld(t, false);
  world.install();
  assert.equal(world.deliver.observerCount, 1);
  const queries = world.stats.documentQueries;
  const board = element("DIV", "", world.body), child = element("DIV", "", board);
  world.deliver([record(board, [child])]);
  assert.equal(world.stats.documentQueries, queries);
  assert.equal(child.queries, 0);
});
