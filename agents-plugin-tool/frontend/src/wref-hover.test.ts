import test from "node:test";
import assert from "node:assert/strict";
import { mount, popoverPosition, previewFromDOM } from "./wref-hover.ts";

const rect = (left: number, top: number, width: number, height: number): DOMRect => ({ left, top, right: left + width, bottom: top + height, width, height } as DOMRect);

test("preview positions flip above the viewport floor and clamp both edges", () => {
  assert.deepEqual(popoverPosition(rect(280, 180, 20, 20), rect(0, 0, 150, 80), 320, 240), { left: 160, top: 92 });
  assert.deepEqual(popoverPosition(rect(-20, 2, 20, 10), rect(0, 0, 150, 80), 320, 240), { left: 10, top: 20 });
  assert.deepEqual(popoverPosition(rect(5, 20, 10, 10), rect(0, 0, 150, 800), 320, 240), { left: 10, top: 10 });
});

test("missing, stubbed and empty targets fall through to the in-memory endpoint", () => {
  const doc = (node: unknown): Document => ({ getElementById: () => node } as unknown as Document);
  assert.equal(previewFromDOM(doc(null), "e1"), null);
  assert.equal(previewFromDOM(doc({ hasAttribute: () => true }), "topic-a"), null);
  assert.equal(previewFromDOM(doc({ hasAttribute: () => false, closest: () => null, querySelector: () => null, getAttribute: () => null }), "e1"), null);
});

// A counted DOM fixture exercises mount's event/observer paths without a browser.
test("hidden close writes nothing; typing preserves previews and cache; real updates invalidate", async () => {
  let hiddenWrites = 0, ariaWrites = 0, fetches = 0;
  class El {
    nodeType = 1;
    parentElement: El | null = null;
    className = "";
    id = "";
    isConnected = true;
    textContent = "";
    style = {};
    dataset = {};
    attrs = new Map<string, string>();
    children: El[] = [];
    events = new Map<string, (ev: never) => void>();
    private concealed = false;
    get hidden() { return this.concealed; }
    set hidden(value: boolean) { hiddenWrites++; this.concealed = value; }
    get classList() { return new Set(this.className.split(/\s+/)); }
    get attributes() { return [...this.attrs].map(([name]) => ({ name })); }
    hasAttribute(name: string) { return this.attrs.has(name); }
    getAttribute(name: string) { return this.attrs.get(name) ?? null; }
    setAttribute(name: string, value: string) {
      if (name === "aria-describedby") ariaWrites++;
      this.attrs.set(name, value);
    }
    removeAttribute(name: string) {
      if (name === "aria-describedby") ariaWrites++;
      this.attrs.delete(name);
    }
    matches(selector: string) {
      return selector.includes(".wb-treply") && (this.classList.has("wb-treply") ||
        this.attrs.has("contenteditable") || this.className === "textarea" || this.className === "input");
    }
    closest(selector: string): El | null {
      if (selector === "a.wbref[data-wb-nav]") return this.attrs.has("data-wb-nav") ? this : null;
      if (selector === "#r-board, section.topic") return this.id === "r-board" ? this : this.parentElement?.closest(selector) ?? null;
      return null;
    }
    append(...nodes: El[]) { for (const node of nodes) { node.parentElement = this; this.children.push(node); } }
    contains(node: El | null): boolean { for (let cur = node; cur; cur = cur.parentElement) if (cur === this) return true; return false; }
    addEventListener(name: string, fn: (ev: never) => void) { this.events.set(name, fn); }
    removeEventListener(name: string) { this.events.delete(name); }
    getBoundingClientRect() { return rect(20, 40, 30, 20); }
    remove() {}
  }
  const root = new El(), body = new El(), board = new El(), link = new El();
  board.id = "r-board";
  root.append(body);
  body.append(board);
  link.attrs.set("data-wb-nav", "e1");
  board.append(link);
  const events = new Map<string, (ev: unknown) => void>();
  const timers = new Map<number, () => void>();
  let serial = 0;
  let notify: (records: MutationRecord[]) => void = () => {};
  const originalObserver = globalThis.MutationObserver;
  globalThis.MutationObserver = class {
    constructor(callback: MutationCallback) { notify = records => callback(records, this as unknown as MutationObserver); }
    observe() {}
    disconnect() {}
    takeRecords() { return []; }
  } as unknown as typeof MutationObserver;
  const doc = {
    documentElement: root, body,
    createElement: () => new El(), getElementById: () => null,
    addEventListener: (name: string, fn: (ev: unknown) => void) => events.set(name, fn),
    removeEventListener: (name: string) => events.delete(name),
  } as unknown as Document;
  const win = {
    innerWidth: 800, innerHeight: 600,
    setTimeout: (fn: () => void) => { timers.set(++serial, fn); return serial; },
    clearTimeout: (id: number) => timers.delete(id),
    addEventListener() {}, removeEventListener() {},
    fetch: async () => {
      fetches++;
      return { ok: true, json: async () => ({ title: "Title", summary: "Summary", status: "" }) };
    },
  } as unknown as Window;
  const fire = (name: string, event: unknown = {}) => events.get(name)?.(event);
  const flush = async () => {
    const pending = [...timers.values()]; timers.clear();
    pending.forEach(fn => fn());
    for (let i = 0; i < 10; i++) await Promise.resolve();
  };
  const mutate = (target: El, type = "characterData", nodes: El[] = [], attributeName?: string) => notify([{
    target, type, addedNodes: nodes, removedNodes: [], attributeName,
  } as unknown as MutationRecord]);
  let destroy: (() => void) | undefined;
  try {
    destroy = mount(doc, win);
    const pop = body.children.at(-1)!;
    hiddenWrites = 0;
    fire("keydown", { key: "Escape" });
    fire("keydown", { key: "Escape" });
    assert.equal(hiddenWrites, 0);
    link.attrs.set("aria-describedby", "existing-help");
    // Closing a pending hover must still cancel its timer while already hidden.
    fire("mouseover", { target: link });
    fire("keydown", { key: "Escape" });
    await flush();
    assert.equal(fetches, 0);
    assert.equal(ariaWrites, 0);
    assert.equal(hiddenWrites, 0);
    fire("mouseover", { target: link });
    await flush();
    assert.equal(fetches, 1);
    assert.equal(pop.hidden, false);
    hiddenWrites = 0;
    const beforeAria = ariaWrites;
    const drafts = ["wb-treply", "textarea", "input", "bpc-pill", "", ""].map((name, i) => {
      const el = new El(); el.className = name;
      if (i === 4) el.attrs.set("contenteditable", "true");
      if (i === 5) el.attrs.set("data-bpc-draft", "");
      board.append(el);
      return el;
    });
    for (const draft of drafts) {
      const child = new El(); child.nodeType = 3; draft.append(child);
      mutate(child);
      mutate(draft, "childList", [new El()]);
      mutate(board, "childList", [draft]);
    }
    assert.equal(hiddenWrites, 0);
    assert.equal(ariaWrites, beforeAria);
    assert.equal(pop.hidden, false);
    fire("keydown", { key: "Escape" });
    fire("mouseover", { target: link });
    await flush();
    assert.equal(fetches, 1, "typing retained the endpoint cache");
    mutate(board, "childList", [new El()]);
    fire("keydown", { key: "Escape" });
    fire("mouseover", { target: link });
    await flush();
    assert.equal(fetches, 2, "committed board update invalidated the endpoint cache");
    mutate(root, "attributes", [], "data-rid");
    fire("keydown", { key: "Escape" });
    fire("mouseover", { target: link });
    await flush();
    assert.equal(fetches, 3, "session/topic identity updates still invalidate");
    link.isConnected = false;
    mutate(board, "childList");
    assert.equal(pop.hidden, true, "disconnected active references still close");
    link.isConnected = true;
    // An in-flight lookup must not reopen after close cancels its generation.
    fire("keydown", { key: "Escape" });
    fire("mouseover", { target: link });
    const pending = [...timers.values()]; timers.clear(); pending.forEach(fn => fn());
    fire("keydown", { key: "Escape" });
    await flush();
    assert.equal(pop.hidden, true);
  } finally {
    destroy?.();
    globalThis.MutationObserver = originalObserver;
  }
});
