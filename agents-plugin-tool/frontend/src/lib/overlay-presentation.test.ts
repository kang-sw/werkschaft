import { test } from "node:test";
import assert from "node:assert/strict";
import { present, expandFrame, documentAtBase } from "./overlay-presentation.ts";
test("routed sandbox keeps source-relative assets without changing same-directory documents", () => {
  const doc = '<!doctype html><html><head><base target="_blank"><script src="wb-frame.js"></script></head></html>';
  assert.equal(documentAtBase(doc, "https://ws.test/s/reply", "https://ws.test/s/other"), doc);
  const routed = documentAtBase(doc, "https://ws.test/s/reply?x=a&y=b", "https://ws.test/companion/studio");
  assert(routed.startsWith('<!doctype html><html><head><base href="https://ws.test/s/reply?x=a&amp;y=b">'));
  assert(routed.includes('<base target="_blank"><script src="wb-frame.js">'));
  assert(documentAtBase("<p>body</p>", "https://ws.test/s/reply", "https://ws.test/").startsWith('<head><base href="https://ws.test/s/reply"></head>'));
});

for (const bootstrap of [false, true]) test(`diagram replacement stages, supersedes and tears down (${bootstrap ? "bootstrap" : "srcdoc"})`, t => {
  class Node {
    attrs = new Map<string, string>();
    children: Node[] = [];
    parent: Node | null = null;
    className = "";
    hidden = false;
    inert = false;
    src = "";
    srcdoc = "";
    textContent = "";
    style = { overflow: "", setProperty() {} };
    classList = { add() {}, remove() {}, toggle() {} };
    listeners = new Map<string, () => void>();
    messages: Record<string, unknown>[] = [];
    contentWindow = { postMessage: (m: Record<string, unknown>) => this.messages.push(m) };
    ownerDocument: unknown;
    tag: string;
    constructor(tag: string) { this.tag = tag; }
    getAttribute(k: string) { return this.attrs.get(k) ?? null; }
    setAttribute(k: string, v: string) { this.attrs.set(k, v); }
    removeAttribute(k: string) { this.attrs.delete(k); }
    append(...nodes: Node[]) { for (const n of nodes) { this.children.push(n); n.parent = this; } }
    remove() { if (this.parent) this.parent.children = this.parent.children.filter(n => n !== this); this.parent = null; }
    addEventListener(k: string, fn: () => void) { this.listeners.set(k, fn); }
    focus() {}
  }
  const root = new Node("html"), body = new Node("body"), nodes: Node[] = [];
  root.setAttribute("data-theme", "dark");
  if (bootstrap) root.setAttribute("data-ws-overlay-sandbox", "/overlay/sandbox");
  const doc = { documentElement: root, body, activeElement: null,
    createElement(tag: string) { const n = new Node(tag); nodes.push(n); return n; },
    querySelectorAll: () => [],
  };
  body.ownerDocument = doc;
  const events = new Map<string, (e: unknown) => void>();
  const timers = new Map<number, () => void>(), paints: FrameRequestCallback[] = [];
  let sequence = 0, closes = 0;
  const win = { document: doc, location: { href: "https://ws.test/s/reply" }, innerWidth: 1600,
    addEventListener(k: string, fn: (e: unknown) => void) { events.set(k, fn); },
    removeEventListener(k: string) { events.delete(k); },
    setTimeout(fn: () => void, ms: number) { assert.equal(ms, 1500); timers.set(++sequence, fn); return sequence; },
    clearTimeout(id: number) { timers.delete(id); },
    requestAnimationFrame(fn: FrameRequestCallback) { paints.push(fn); return paints.length; },
  };
  const globals = globalThis as unknown as Record<string, unknown>;
  const originals = ["HTMLElement", "MutationObserver"].map(k => [k, Object.getOwnPropertyDescriptor(globalThis, k)] as const);
  t.after(() => { for (const [k, d] of originals) { if (d) Object.defineProperty(globalThis, k, d); else delete globals[k]; } });
  globals.HTMLElement = Node;
  globals.MutationObserver = class { observe() {} disconnect() {} };
  const descriptor = (key: string) => ({ kind: "diagram" as const, docKey: key, srcdoc: "<p>" + key + "</p>", snapshot: { diagramIndex: 0 } });
  const presentation = present(win as unknown as Window, descriptor("old"), () => { closes++; })!;
  const frames = () => nodes.filter(n => n.tag === "iframe" && n.parent);
  const message = (f: Node, data: object, origin = "null") =>
    events.get("message")?.({ source: f.contentWindow, origin, data });
  const ready = (f: Node, key: string) => {
    if (bootstrap) {
      message(f, { wsOverlayBoot: "ready" });
      assert.equal(f.messages.at(-1)?.wsOverlayBoot, "document");
      assert.equal(f.messages.at(-1)?.srcdoc, "<p>" + key + "</p>");
    }
    message(f, { wbDoc: "diagram-ready", docKey: key });
    assert.equal(f.messages.at(-1)?.wbDoc, "diagram-init");
    assert.equal(f.messages.at(-1)?.docKey, key);
  };
  const old = frames()[0]!;
  ready(old, "old");
  presentation.replace!(descriptor("first"));
  const first = frames()[1]!;
  assert.equal(frames().length, 2);
  assert.equal(first.getAttribute("data-wsv-staged"), "");
  assert.equal(first.getAttribute("aria-hidden"), "true");
  assert.equal(first.getAttribute("sandbox"), old.getAttribute("sandbox"));
  assert.equal(first.getAttribute("allow"), old.getAttribute("allow"));
  ready(first, "first");
  message(first, { wbDoc: "diagram-focused", docKey: "first" });
  assert.equal(frames()[0], old, "ready/focused alone keep the painted document");
  const staleTimer = [...timers.values()][0]!;
  presentation.replace!(descriptor("latest"));
  const latest = frames()[1]!;
  assert.equal(first.parent, null, "new replacement discards the earlier staged frame");
  staleTimer();
  while (paints.length) paints.shift()!(0);
  message(first, { wbDoc: "diagram-close", docKey: "first" });
  assert.equal(closes, 0, "discarded frame cannot close the modal");
  assert.equal(frames()[0], old, "stale timer and paint callbacks cannot reveal superseded content");
  ready(latest, "latest");
  message(latest, { wbDoc: "diagram-focused", docKey: "wrong" });
  message(latest, { wbDoc: "diagram-focused", docKey: "latest" }, "https://wrong.test");
  assert.equal(paints.length, 0, "wrong key/origin cannot promote");
  message(latest, { wbDoc: "diagram-focused", docKey: "latest" });
  paints.shift()!(0);
  assert.equal(old.parent !== null, true, "one paint still retains the old frame");
  paints.shift()!(0);
  assert.deepEqual(frames(), [latest]);
  assert.equal(latest.getAttribute("data-wsv-staged"), null);
  assert.equal(latest.getAttribute("aria-hidden"), null);
  assert.equal(timers.size, 0);
  presentation.replace!(descriptor("missing"));
  const missing = frames()[1]!;
  message(missing, { wbDoc: "diagram-close", docKey: "missing" });
  assert.deepEqual(frames(), [latest], "staged close discards only the missing diagram");
  assert.equal(closes, 0);
  presentation.replace!({ ...descriptor("fallback"), kind: "sandbox-doc" });
  const fallback = frames()[1]!;
  [...timers.values()][0]!();
  assert.deepEqual(frames(), [fallback], "bounded fallback promotes the current generation");
  ready(fallback, "fallback");
  presentation.replace!(descriptor("closing"));
  const closing = frames()[1]!;
  const closingTimer = [...timers.values()][0]!;
  presentation.close();
  assert.equal(closing.parent, null);
  assert.equal(body.children.length, 0);
  assert.equal(timers.size, 0);
  closingTimer();
  assert.equal(body.children.length, 0, "late timer cannot resurrect a closed modal");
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
