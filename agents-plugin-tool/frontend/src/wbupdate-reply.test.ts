import test from "node:test";
import assert from "node:assert/strict";
import { applyChanges, applyState, overflowing, toggle } from "./wbupdate-reply.ts";

class FakeElement {
  attrs = new Map<string, string>();
  hidden = true;
  button: FakeElement | null;
  prose: FakeElement | null;
  constructor(button: FakeElement | null = null, prose: FakeElement | null = null) { this.button = button; this.prose = prose; }
  hasAttribute(name: string): boolean { return this.attrs.has(name); }
  getAttribute(name: string): string | null { return this.attrs.get(name) ?? null; }
  setAttribute(name: string, value: string): void { this.attrs.set(name, value); }
  toggleAttribute(name: string, force: boolean): boolean {
    if (force) this.attrs.set(name, ""); else this.attrs.delete(name);
    return force;
  }
  closest(): FakeElement { return this; }
  querySelector(selector: string): FakeElement | null { return selector.includes("more") ? this.button : this.prose; }
}

const pair = (): { prose: Element; button: Element & { hidden: boolean } } => {
  const button = new FakeElement();
  button.setAttribute("aria-expanded", "false");
  const prose = new FakeElement(button);
  const reply = new FakeElement(button, prose);
  (button as unknown as { closest: () => FakeElement }).closest = () => reply;
  return { prose: prose as unknown as Element, button: button as unknown as Element & { hidden: boolean } };
};

test("collapsed boxes overflow only past their clamped height, open boxes past five lines", () => {
  assert.equal(overflowing(false, 101, 101, 20.25), false);
  assert.equal(overflowing(false, 102, 101, 20.25), false, "one pixel of rounding stays clamped");
  assert.equal(overflowing(false, 122, 101, 20.25), true);
  assert.equal(overflowing(true, 101, 101, 20.25), false, "exactly five lines needs no expander");
  assert.equal(overflowing(true, 122, 122, 20.25), true);
  assert.equal(overflowing(true, 50, 50, -1), true, "an unreadable line height keeps the collapse control");
});

test("applyState writes only when the measured state differs", () => {
  const { prose, button } = pair();
  assert.equal(applyState({ prose, more: false }), 0, "short replies keep the server markup untouched");
  assert.equal(applyState({ prose, more: true }), 2);
  assert.equal(prose.hasAttribute("data-more"), true);
  assert.equal(button.hidden, false);
  assert.equal(applyState({ prose, more: true }), 0, "a repeated measurement is a no-op");
  assert.equal(applyState({ prose, more: false }), 2);
  assert.equal(button.hidden, true);
});

test("toggle flips aria-expanded and data-open together", () => {
  const { prose, button } = pair();
  assert.equal(toggle(button), true);
  assert.equal(button.getAttribute("aria-expanded"), "true");
  assert.equal(prose.hasAttribute("data-open"), true);
  assert.equal(toggle(button), false);
  assert.equal(button.getAttribute("aria-expanded"), "false");
  assert.equal(prose.hasAttribute("data-open"), false);
});

// Minimal element tree for mutation routing: only what prosesIn reads.
class Node0 {
  nodeType = 1;
  isConnected = true;
  children: Node0[] = [];
  cls: string;
  constructor(cls = "", children: Node0[] = []) { this.cls = cls; this.children = children; }
  get classList() { return { contains: (c: string) => this.cls.split(" ").includes(c) }; }
  get firstElementChild(): Node0 | null { return this.children[0] || null; }
  getElementsByClassName(c: string): Node0[] {
    const out: Node0[] = [];
    const walk = (n: Node0): void => { for (const k of n.children) { if (k.classList.contains(c)) out.push(k); walk(k); } };
    walk(this);
    return out;
  }
}
// A tracked reply that must not be read or written by unrelated mutations.
const untouchable = (): Element => new Proxy({}, { get(_t, key) { throw new Error("existing reply touched: " + String(key)); } }) as Element;
const watch = () => {
  const calls: string[] = [];
  return { calls, sizes: { observe: (e: Element) => { calls.push("observe:" + (e as unknown as Node0).cls); }, unobserve: (e: Element) => { calls.push("unobserve:" + (e as unknown as Node0).cls); } } };
};
const asNodes = (...nodes: unknown[]): ArrayLike<Node> => nodes as unknown as ArrayLike<Node>;

test("unrelated mutations do no reply work and never touch existing replies", () => {
  const tracked = new Set<Element>([untouchable(), untouchable()]);
  const { calls, sizes } = watch();
  const text = { nodeType: 3 };
  const bubble = new Node0("msg", [new Node0("bub md", [new Node0("p")])]);
  const touched = applyChanges([{ addedNodes: asNodes(bubble, text), removedNodes: asNodes(new Node0("msg"), text) }], tracked, sizes);
  assert.equal(touched, 0);
  assert.deepEqual(calls, []);
  assert.equal(tracked.size, 2);
});

test("added reply subtrees register and removed ones unregister", () => {
  const tracked = new Set<Element>();
  const { calls, sizes } = watch();
  const prose = new Node0("wbupdate-reply-prose md a");
  const card = new Node0("wbeffects", [new Node0("wbupdate-rows", [new Node0("wbupdate-reply", [new Node0("wbupdate-reply-body", [prose])])])]);
  const bare = new Node0("wbupdate-reply-prose b");
  assert.equal(applyChanges([{ addedNodes: asNodes(card, bare), removedNodes: [] }], tracked, sizes), 2);
  assert.deepEqual(calls, ["observe:wbupdate-reply-prose md a", "observe:wbupdate-reply-prose b"]);
  assert.equal(applyChanges([{ addedNodes: asNodes(card), removedNodes: [] }], tracked, sizes), 0, "re-adding a tracked reply is a no-op");
  // A move within one batch keeps the registration.
  assert.equal(applyChanges([{ addedNodes: asNodes(card), removedNodes: asNodes(card) }], tracked, sizes), 0);
  prose.isConnected = false;
  bare.isConnected = false;
  assert.equal(applyChanges([{ addedNodes: [], removedNodes: asNodes(card, bare) }], tracked, sizes), 2);
  assert.deepEqual(calls.slice(2), ["unobserve:wbupdate-reply-prose md a", "unobserve:wbupdate-reply-prose b"]);
  assert.equal(tracked.size, 0);
});
