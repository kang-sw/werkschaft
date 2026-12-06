import { test } from "node:test";
import assert from "node:assert/strict";
import { expandFrame, documentAtBase } from "./overlay-presentation.ts";
test("routed sandbox keeps source-relative assets without changing same-directory documents", () => {
  const doc = '<!doctype html><html><head><base target="_blank"><script src="wb-frame.js"></script></head></html>';
  assert.equal(documentAtBase(doc, "https://ws.test/s/reply", "https://ws.test/s/other"), doc);
  const routed = documentAtBase(doc, "https://ws.test/s/reply?x=a&y=b", "https://ws.test/companion/studio");
  assert(routed.startsWith('<!doctype html><html><head><base href="https://ws.test/s/reply?x=a&amp;y=b">'));
  assert(routed.includes('<base target="_blank"><script src="wb-frame.js">'));
  assert(documentAtBase("<p>body</p>", "https://ws.test/s/reply", "https://ws.test/").startsWith('<head><base href="https://ws.test/s/reply"></head>'));
});

test("live frame lifts ordered ancestors and restores exact styles and attributes", t => {
  class Node {
    attrs = new Map<string, string>();
    values = new Map<string, string>();
    style = this.makeStyle();
    makeStyle() { const owner = this; return { set cssText(value: string) { owner.setAttribute("style", value); }, setProperty: (k: string, v: string, priority: string) => { this.values.set(k, v + ":" + priority); this.attrs.set("style", "modified"); } }; }
    parentElement: Node | null = null;
    children: Node[] = [];
    inert = false;
    position = "static";
    zIndex = "auto";
    ownerDocument: unknown;
    getAttribute(k: string) { return this.attrs.get(k) ?? null; }
    setAttribute(k: string, v: string) { this.attrs.set(k, v); }
    removeAttribute(k: string) { this.attrs.delete(k); }
    addEventListener() {}
    removeEventListener() {}
  }
  const root = new Node(), body = new Node(), frames = new Node(), frame = new Node(), rail = new Node();
  body.parentElement = root; frames.parentElement = body; frame.parentElement = frames;
  root.children = [body]; body.children = [frames, rail]; frames.children = [frame];
  frames.position = "fixed"; frames.zIndex = "0";
  body.zIndex = "90"; body.setAttribute("style", "color: red !important;");
  frame.setAttribute("data-ws-overlay-expanded", "prior");
  const doc = {documentElement: root, body, activeElement: null};
  frame.ownerDocument = doc;
  const globals = globalThis as unknown as Record<string, unknown>;
  const originals = ["HTMLElement", "getComputedStyle", "MutationObserver"].map(k => [k, Object.getOwnPropertyDescriptor(globalThis, k)] as const);
  t.after(() => { for (const [k, d] of originals) { if (d) Object.defineProperty(globalThis, k, d); else delete globals[k]; } });
  globals.HTMLElement = Node;
  globals.getComputedStyle = (n: Node) => ({position: n.position, zIndex: n.zIndex, getPropertyValue: () => "70"});
  globals.MutationObserver = class { observe() {} disconnect() {} };
  const before = [root, body, frames, frame].map(n => [...n.attrs]);
  const presentation = expandFrame(frame as unknown as HTMLIFrameElement, () => assert.fail("unexpected close"));
  assert.equal(frames.values.get("z-index"), "70:important");
  assert.equal(body.values.get("z-index"), "90:important");
  assert.equal(root.values.has("z-index"), false);
  assert.equal(frames.values.get("overflow"), "visible:important");
  assert.equal(rail.inert, true);
  presentation.close();
  assert.deepEqual([root, body, frames, frame].map(n => [...n.attrs]), before);
  assert.equal(rail.inert, false);
});
