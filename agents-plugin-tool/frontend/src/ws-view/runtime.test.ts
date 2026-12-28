import assert from "node:assert/strict";
import { test } from "node:test";
import type { TestContext } from "node:test";
import { waitUntil } from "../../../internal/wstestutil/js/testwait.mjs";
import { applyViewFallbacks } from "../remote-chat/view-fallbacks.ts";
import { bootstrapClassicViews } from "./bootstrap.ts";
import { buildInteractiveCanvas } from "./canvas.ts";
import { createView, focusDiagram, refreshTheme } from "./compiler.ts";
import { enhanceCodeBlocks } from "./code-blocks.ts";
import type { MountTargetWithDiff } from "./compiler.ts";
import type { DiagramController, DiffPayload, ResolvedDiffItem, TermChipElement, ViewFocusSnapshot, ViewInstance, WsViewGlobal } from "./types.ts";

interface FixtureEvent {
  target: FixtureNode;
  key: string;
  button: number;
  pointerId: number;
  clientX: number;
  clientY: number;
  deltaY: number;
  deltaMode: number;
  defaultPrevented: boolean;
  stopped: boolean;
  preventDefault(): void;
  stopPropagation(): void;
}
type Listener = (event: FixtureEvent) => void;

/** Only the DOM operations used by these runtime paths; no clocks or browser dependency. */
class FixtureNode {
  readonly attrs = new Map<string, string>();
  readonly childNodes: FixtureNode[] = [];
  readonly listeners = new Map<string, Set<Listener>>();
  parentNode: FixtureNode | null = null;
  hidden = false;
  clientWidth = 800;
  clientHeight = 600;
  offsetWidth = 240;
  offsetHeight = 120;
  focusCount = 0;
  value = "";
  private text = "";
  readonly style: Record<string, string | ((name: string, value: string) => void)> = {
    setProperty: (name: string, value: string) => { this.style[name] = value; }
  };
  ownerDocument: FixtureDocument;
  tagName: string;
  nodeType: number;

  constructor(tag: string, doc: FixtureDocument, nodeType = 1) {
    this.tagName = tag.toUpperCase();
    this.ownerDocument = doc;
    this.nodeType = nodeType;
  }
  get dom(): HTMLElement { return this as unknown as HTMLElement; }
  get attributes(): Array<{ name: string; value: string }> {
    return Array.from(this.attrs, ([name, value]) => ({ name, value }));
  }
  get children(): FixtureNode[] { return this.childNodes.filter(n => n.nodeType === 1); }
  get firstChild(): FixtureNode | null { return this.childNodes[0] || null; }
  get firstElementChild(): FixtureNode | null { return this.children[0] || null; }
  get parentElement(): FixtureNode | null { return this.parentNode; }
  get nextSibling(): FixtureNode | null {
    const siblings = this.parentNode?.childNodes;
    return siblings?.[siblings.indexOf(this) + 1] || null;
  }
  get nextElementSibling(): FixtureNode | null {
    let next = this.nextSibling;
    while (next && next.nodeType !== 1) next = next.nextSibling;
    return next;
  }
  get isConnected(): boolean { return this.ownerDocument.contains(this); }
  get className(): string { return this.getAttribute("class") || ""; }
  set className(value: string) { this.setAttribute("class", value); }
  get classList() {
    const tokens = () => this.className.split(/\s+/).filter(Boolean);
    return {
      [Symbol.iterator]: () => tokens()[Symbol.iterator](),
      contains: (name: string) => tokens().includes(name),
      add: (...names: string[]) => { this.className = [...new Set([...tokens(), ...names])].join(" "); },
      remove: (...names: string[]) => { this.className = tokens().filter(n => !names.includes(n)).join(" "); },
      toggle: (name: string, force?: boolean) => {
        const present = force ?? !tokens().includes(name);
        this.className = [...tokens().filter(n => n !== name), ...(present ? [name] : [])].join(" ");
        return present;
      }
    };
  }
  get textContent(): string { return this.text + this.childNodes.map(n => n.textContent).join(""); }
  set textContent(value: string) { this.replaceChildren(); this.text = value; }
  get innerHTML(): string {
    return this.childNodes.map(n => n.nodeType === 3 ? n.textContent :
      "<" + n.tagName.toLowerCase() + Array.from(n.attrs, ([k, v]) => ' ' + k + '="' + v + '"').join("") +
      ">" + n.innerHTML + "</" + n.tagName.toLowerCase() + ">").join("");
  }
  set innerHTML(value: string) { this.replaceChildren(); parseInto(this, value); }
  setAttribute(name: string, value: string): void { this.attrs.set(name.toLowerCase(), String(value)); }
  getAttribute(name: string): string | null { return this.attrs.get(name.toLowerCase()) ?? null; }
  hasAttribute(name: string): boolean { return this.attrs.has(name.toLowerCase()); }
  removeAttribute(name: string): void { this.attrs.delete(name.toLowerCase()); }
  toggleAttribute(name: string, force?: boolean): boolean {
    const present = force ?? !this.hasAttribute(name);
    if (present) this.setAttribute(name, ""); else this.removeAttribute(name);
    return present;
  }
  appendChild(child: FixtureNode): FixtureNode {
    if (child.nodeType === 11) {
      for (const n of [...child.childNodes]) this.appendChild(n);
      return child;
    }
    child.parentNode?.removeChild(child);
    this.childNodes.push(child);
    child.parentNode = this;
    return child;
  }
  insertBefore(child: FixtureNode, next: FixtureNode | null): FixtureNode {
    if (!next) return this.appendChild(child);
    if (child === next) return child;
    assert.equal(next.parentNode, this, "insertBefore reference belongs to the parent");
    child.parentNode?.removeChild(child);
    this.childNodes.splice(this.childNodes.indexOf(next), 0, child);
    child.parentNode = this;
    return child;
  }
  removeChild(child: FixtureNode): FixtureNode {
    assert.equal(child.parentNode, this);
    this.childNodes.splice(this.childNodes.indexOf(child), 1);
    child.parentNode = null;
    return child;
  }
  replaceChildren(...nodes: FixtureNode[]): void {
    for (const child of [...this.childNodes]) this.removeChild(child);
    this.text = "";
    for (const child of nodes) this.appendChild(child);
  }
  contains(node: FixtureNode): boolean { return node === this || this.childNodes.some(c => c.contains(node)); }
  matches(selector: string): boolean {
    return selector.split(",").some(raw => {
      const s = raw.trim().replace(/\\:/g, ":");
      const child = s.split(/\s*>\s*/);
      if (child.length === 2) return this.matches(child[1]!) && !!this.parentNode?.matches(child[0]!);
      if (s === "*") return this.nodeType === 1;
      const tag = /^[\w:-]+/.exec(s)?.[0];
      if (tag && this.tagName.toLowerCase() !== tag.toLowerCase()) return false;
      for (const c of s.matchAll(/\.([\w-]+)/g)) if (!this.classList.contains(c[1]!)) return false;
      for (const a of s.matchAll(/\[([\w:-]+)(?:=["']?([^\]"']+)["']?)?\]/g)) {
        if (!this.hasAttribute(a[1]!)) return false;
        if (a[2] !== undefined && this.getAttribute(a[1]!) !== a[2]) return false;
      }
      return this.nodeType === 1;
    });
  }
  closest(selector: string): FixtureNode | null {
    for (let n: FixtureNode | null = this; n; n = n.parentNode) if (n.matches(selector)) return n;
    return null;
  }
  querySelectorAll(selector: string): FixtureNode[] {
    return this.childNodes.flatMap(c => [...(c.matches(selector) ? [c] : []), ...c.querySelectorAll(selector)]);
  }
  querySelector(selector: string): FixtureNode | null { return this.querySelectorAll(selector)[0] || null; }
  getBoundingClientRect() { return { left: 0, top: 0, right: 800, bottom: 600, width: 800, height: 600 }; }
  focus(): void { this.focusCount++; }
  select(): void {}
  remove(): void { this.parentNode?.removeChild(this); }
  cloneNode(deep = false): FixtureNode {
    const clone = new FixtureNode(this.tagName, this.ownerDocument, this.nodeType);
    for (const [key, value] of this.attrs) clone.setAttribute(key, value);
    clone.text = this.text;
    if (deep) this.childNodes.forEach(child => clone.appendChild(child.cloneNode(true)));
    return clone;
  }
  addEventListener(type: string, listener: Listener): void {
    if (!this.listeners.has(type)) this.listeners.set(type, new Set());
    this.listeners.get(type)!.add(listener);
  }
  removeEventListener(type: string, listener: Listener): void { this.listeners.get(type)?.delete(listener); }
  emit(type: string, init: Partial<FixtureEvent> = {}): FixtureEvent {
    const event: FixtureEvent = {
      target: this, key: "", button: 0, pointerId: 1, clientX: 20, clientY: 20, deltaY: 20, deltaMode: 0,
      defaultPrevented: false, stopped: false,
      preventDefault() { this.defaultPrevented = true; }, stopPropagation() { this.stopped = true; }, ...init
    };
    for (const listener of this.listeners.get(type) || []) listener(event);
    return event;
  }
}

class FixtureDocument extends FixtureNode {
  readonly documentElement: FixtureNode;
  readonly body: FixtureNode;
  defaultView: WsViewGlobal | null = null;
  constructor() {
    super("#document", undefined as unknown as FixtureDocument, 9);
    this.ownerDocument = this;
    this.documentElement = this.appendChild(this.createElement("html"));
    this.body = this.documentElement.appendChild(this.createElement("body"));
  }
  get doc(): Document { return this as unknown as Document; }
  createElement(tag: string): FixtureNode { return new FixtureNode(tag, this); }
  createElementNS(_ns: string, tag: string): FixtureNode { return this.createElement(tag); }
  createDocumentFragment(): FixtureNode { return new FixtureNode("#fragment", this, 11); }
  createTextNode(text: string): FixtureNode {
    const node = new FixtureNode("#text", this, 3);
    node.textContent = text;
    return node;
  }
}

/** Deliberately parses only well-formed fixture markup, without browser HTML repair. */
function parseInto(parent: FixtureNode, markup: string): void {
  const stack = [parent];
  for (const token of markup.matchAll(/<\/?([\w:-]+)\b([^>]*)>|([^<]+)/g)) {
    if (token[3] !== undefined) {
      stack.at(-1)!.appendChild(parent.ownerDocument.createTextNode(token[3]));
    } else if (token[0].startsWith("</")) {
      assert.equal(stack.at(-1)!.tagName.toLowerCase(), token[1]!.toLowerCase(), "fixture markup is balanced");
      stack.pop();
    } else {
      const node = parent.ownerDocument.createElement(token[1]!);
      for (const a of token[2]!.matchAll(/([\w:-]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>/]+)))?/g)) {
        node.setAttribute(a[1]!, a[2] ?? a[3] ?? a[4] ?? "");
      }
      stack.at(-1)!.appendChild(node);
      if (!token[0].endsWith("/>") && !/^(br|hr|img|input|meta|link|col)$/i.test(token[1]!)) stack.push(node);
    }
  }
  assert.equal(stack.length, 1, "fixture markup closes every non-void element");
}

function fixture(t: TestContext) {
  const doc = new FixtureDocument();
  const views: ViewInstance[] = [];
  const frames: FrameRequestCallback[] = [];
  const timers = new Map<number, () => void>();
  let timerId = 0;
  const global: WsViewGlobal = {
    document: doc.doc, innerWidth: 1000, innerHeight: 800,
    setTimeout(fn) { timers.set(++timerId, fn); return timerId; },
    clearTimeout(id) { timers.delete(id); },
    requestAnimationFrame(fn) { frames.push(fn); return frames.length; },
    cancelAnimationFrame() {}, addEventListener() {}, removeEventListener() {}
  };
  doc.defaultView = global;
  const observations: Array<{ target: Node; options: MutationObserverInit; callback: MutationCallback; disconnected?: boolean }> = [];
  const replacements: Record<string, unknown> = {
    document: doc.doc,
    DOMParser: class { parseFromString(html: string) { const parsed = new FixtureDocument(); parsed.body.innerHTML = html; return parsed.doc; } },
    MutationObserver: class {
      callback: MutationCallback;
      constructor(callback: MutationCallback) { this.callback = callback; }
      observe(target: Node, options: MutationObserverInit) { observations.push({ target, options, callback: this.callback }); }
      disconnect() { for (const row of observations) if (row.callback === this.callback) row.disconnected = true; }
    },
    // Observer callbacks are explicit in these tests; no browser layout scheduler is involved.
    ResizeObserver: undefined,
    IntersectionObserver: undefined
  };
  const originals = Object.keys(replacements).map(key => [key, Object.getOwnPropertyDescriptor(globalThis, key)] as const);
  for (const [key, value] of Object.entries(replacements)) Object.defineProperty(globalThis, key, { configurable: true, writable: true, value });
  t.after(async () => {
    for (const view of views) { await view.ready.catch(() => {}); view.destroy(); }
    for (const [key, descriptor] of originals) {
      if (descriptor) Object.defineProperty(globalThis, key, descriptor); else Reflect.deleteProperty(globalThis, key);
    }
  });
  function mount(raw = "<ws:view></ws:view>", diff?: DiffPayload, source?: FixtureNode) {
    const target = doc.body.appendChild(doc.createElement("div"));
    const view = createView(raw, target.dom, diff, source?.dom);
    assert.ok(view);
    views.push(view);
    return { target, view, root: view.el as unknown as FixtureNode };
  }
  function bootstrap() {
    const mounted = bootstrapClassicViews(global, doc.doc);
    views.push(...mounted);
    return mounted;
  }
  return { doc, global, frames, timers, observations, mount, bootstrap };
}

function requireNode(parent: FixtureNode, selector: string): FixtureNode {
  const node = parent.querySelector(selector);
  assert.ok(node, selector);
  return node;
}

test("code compiler retains only language and renderer token classes in code context", async t => {
  const f = fixture(t);
  const { root, view } = f.mount('<ws:view><v:article><pre><code class="language-c++ language-C language-bad.bad arbitrary"><span class="wb-hl-k wb-hl-kt wb-hl-kc wb-hl-nf wb-hl-nt wb-hl-na wb-hl-s wb-hl-m wb-hl-c wb-hl-cp wb-hl-evil wb-diff-add wb-diff-remove wb-diff-hunk wb-diff-file wb-diff-evil arbitrary" onclick="bad()" style="position:fixed">first\nsecond\n</span></code></pre><span class="language-go wb-hl-k wb-diff-add arbitrary">outside</span></v:article></ws:view>');
  await view.ready;
  const code = requireNode(root, "code");
  assert.equal(code.className, "language-c++");
  const token = requireNode(code, ".wb-hl-k");
  assert.equal(token.className, "wb-hl-k wb-hl-kt wb-hl-kc wb-hl-nf wb-hl-nt wb-hl-na wb-hl-s wb-hl-m wb-hl-c wb-hl-cp wb-diff-add wb-diff-remove wb-diff-hunk wb-diff-file");
  assert.equal(token.hasAttribute("onclick"), false);
  assert.equal(token.hasAttribute("style"), false);
  const outside = root.querySelectorAll("span").find(el => el.textContent === "outside")!;
  assert.equal(outside.className, "");
  assert.equal(requireNode(root, ".wsv-code-language").textContent, "c++");
});

test("code copy captures original source while wrap preserves multiline nested tokens and numbering", async t => {
  const f = fixture(t);
  const copies: string[] = [];
  let success = true;
  Object.assign(f.doc, { execCommand(command: string) {
    assert.equal(command, "copy");
    copies.push(requireNode(f.doc.body, "textarea").value);
    return success;
  } });
  const { root, view } = f.mount('<ws:view><pre><code class="language-go"><span class="wb-hl-c">/* first\n\n<span class="wb-hl-s">nested\nlast</span> */</span>\n</code></pre></ws:view>');
  await view.ready;
  const code = requireNode(root, "code"), source = "/* first\n\nnested\nlast */\n";
  assert.equal(code.textContent, source);
  const lines = code.querySelectorAll(".wsv-code-line");
  assert.deepEqual(lines.map(line => line.getAttribute("data-n")), ["1", "2", "3", "4"]);
  assert.equal(code.querySelectorAll(".wb-hl-c").length, 4);
  assert.equal(code.querySelectorAll(".wb-hl-s").length, 2);
  const tokens = [...code.querySelectorAll(".wb-hl-c")];
  const toggle = requireNode(root, ".wsv-code-wrap");
  assert.equal(toggle.getAttribute("aria-pressed"), "true");
  assert.equal(requireNode(root, ".wsv-code").classList.contains("wsv-code-wrapped"), true);
  assert.equal(toggle.getAttribute("aria-pressed"), "true");
  assert.equal(requireNode(root, ".wsv-code").classList.contains("wsv-code-wrapped"), true);
  for (const pressed of ["false", "true", "false", "true"]) {
    assert.equal(toggle.emit("click").stopped, true);
    assert.equal(toggle.getAttribute("aria-pressed"), pressed);
    assert.equal(code.textContent, source);
    assert.deepEqual(code.querySelectorAll(".wb-hl-c"), tokens, "wrapping keeps token node identity");
  }
  const copy = requireNode(root, ".wsv-code-copy");
  assert.equal(copy.emit("click").stopped, true);
  assert.deepEqual(copies, [source]);
  assert.equal(copy.textContent, "Copied");
  assert.equal(copy.getAttribute("aria-label"), "Copied");
  assert.equal(f.doc.body.querySelectorAll("textarea").length, 0);
  assert.equal(f.timers.size, 1);
  for (const fn of f.timers.values()) fn();
  assert.equal(copy.getAttribute("aria-label"), "Copy");
  success = false;
  copy.emit("click");
  assert.equal(copy.textContent, "");
  view.destroy();
  assert.equal(f.timers.size, 0, "unmount clears feedback timers");
});

test("code enhancer is idempotent and remount creates one control pair per new block", async t => {
  const f = fixture(t);
  const { root, target, view } = f.mount('<ws:view><pre><code>one\n</code></pre><pre><code>\n\n</code></pre></ws:view>');
  await view.ready;
  enhanceCodeBlocks(root.dom);
  enhanceCodeBlocks(root.dom);
  assert.equal(root.querySelectorAll(".wsv-code").length, 2);
  assert.equal(root.querySelectorAll("button").length, 4);
  assert.equal(root.querySelectorAll(".wsv-code-line[data-n]").length, 2);
  view.destroy();
  const next = createView('<ws:view><pre><code>again</code></pre></ws:view>', target.dom)!;
  t.after(() => next.destroy());
  await next.ready;
  assert.equal(target.querySelectorAll(".wsv-code").length, 1);
  assert.equal(target.querySelectorAll("button").length, 2);
  assert.equal(requireNode(target, "code").textContent, "again");
});

test("line splitting does not leave empty tokens when a span ends at LF before its sibling", async t => {
  const f = fixture(t);
  const { root, view } = f.mount('<ws:view><pre><code class="language-diff"><span class="wb-diff-remove">-old\n</span><span class="wb-diff-add">+first\n</span><span class="wb-diff-add">+second\n</span></code></pre></ws:view>');
  await view.ready;
  const code = requireNode(root, "code");
  assert.equal(code.querySelectorAll(".wb-diff-add").length, 2);
  assert.equal(code.querySelectorAll(".wb-diff-remove").length, 1);
  assert.equal(code.textContent, "-old\n+first\n+second\n");
  assert.deepEqual(code.querySelectorAll(".wsv-code-line").map(line => line.textContent), ["-old\n", "+first\n", "+second\n"]);
});

test("raw code retains live actions and watcher-only spans across initial enhancement and wrap transitions", async t => {
  const f = fixture(t);
  const { root, view } = f.mount('<ws:view state="open=false"><pre><code class="language-go"><span ws-toggle="open=true">Toggle</span>\n<span active-when="open == true">Status</span>\n<button ws-set="open=true">Open</button></code></pre><v:when expr="open == true"><p>shown</p></v:when></ws:view>');
  await view.ready;
  const code = requireNode(root, "code");
  const action = requireNode(code, "[data-ws-toggle]");
  const status = code.querySelectorAll("span").find(node => node.textContent === "Status")!;
  const opener = requireNode(code, "button");
  const when = requireNode(root, ".wsv-when");
  const wrap = requireNode(root, ".wsv-code-wrap");
  assert.equal(wrap.getAttribute("aria-pressed"), "true");
  assert.equal(requireNode(root, ".wsv-code").classList.contains("wsv-code-wrapped"), true);
  assert.equal(wrap.getAttribute("aria-pressed"), "true");
  const originalChildren = [...code.childNodes];
  function check(open: boolean): void {
    assert.equal(when.hidden, !open);
    assert.equal(action.getAttribute("aria-pressed"), String(open));
    assert.equal(status.getAttribute("data-ws-active"), String(open), "watcher updates the displayed span");
    assert.equal(action.isConnected, true);
    assert.equal(status.isConnected, true);
    assert.deepEqual(code.childNodes, originalChildren, "live children are never replaced");
    assert.equal(code.querySelectorAll(".wsv-code-line").length, 0, "interactive code keeps its original structure");
  }
  check(false);
  // Exercise the same nodes before wrapping and after both wrap transitions.
  for (const pressed of [null, "false", "true", "false", "true"]) {
    if (pressed !== null) {
      wrap.emit("click");
      assert.equal(wrap.getAttribute("aria-pressed"), pressed);
    }
    action.emit("click"); check(true);
    assert.equal(action.emit("keydown", { key: "Enter" }).defaultPrevented, true); check(false);
    assert.equal(action.emit("keydown", { key: " " }).defaultPrevented, true); check(true);
    action.emit("click"); check(false);
    opener.emit("click"); check(true);
    view.state.open = "false"; view.sync(); check(false);
    enhanceCodeBlocks(root.dom);
    assert.equal(root.querySelectorAll(".wsv-code-copy").length, 1);
    assert.equal(requireNode(root, ".wsv-code-language").textContent, "go");
  }
});

test("raw code preserves an unadorned watcher-only span even without action descendants", async t => {
  const f = fixture(t);
  const { root, view } = f.mount('<ws:view state="open=false"><pre><code><span active-when="open == true">Status</span>\nplain</code></pre></ws:view>');
  await view.ready;
  const status = requireNode(requireNode(root, "code"), "span");
  assert.equal(status.getAttribute("data-ws-active"), "false");
  view.state.open = "true"; view.sync();
  assert.equal(status.getAttribute("data-ws-active"), "true");
  assert.equal(status.isConnected, true);
});

// Resolved reference markup is the compiler input on the whiteboard.
const refChip = '<a class="wbref" data-kind="q" href="#item-1" data-wb-nav="item-1" data-wb-topic="topic-61">' +
  '<span class="wbref-ico"><svg></svg></span><span class="wbref-lbl">Plan</span></a>';

test("compare cards wrap only phrasing runs and omit whitespace-only bodies", t => {
  const { root } = fixture(t).mount(`<ws:view><v:compare>
    <v:card>See ${refChip} today.</v:card>
    <v:card>See ${refChip} today.<ul><li>Task</li></ul>
      <v:kv k="Count" v="1"></v:kv> <p>Existing</p> After <v:em>task</v:em></v:card>
    <v:card> <unknown></unknown> </v:card>
  </v:compare></ws:view>`);
  const bodies = root.querySelectorAll(".wsv-card-body");
  assert.equal(bodies.length, 2);
  for (const body of bodies) {
    const run = body.firstChild!;
    assert.equal(run.tagName, "P");
    assert.equal(run.textContent, "See Plan today.");
    assert.equal(requireNode(body, ".wbref").parentNode, run);
  }
  assert.equal(bodies[0]!.childNodes.length, 1);
  const mixed = bodies[1]!;
  assert.deepEqual(mixed.childNodes.map(n => n.tagName), ["P", "UL", "DIV", "P", "P"]);
  assert.equal(mixed.children[2]!.className, "wsv-kv");
  assert.equal(mixed.children[3]!.innerHTML, "Existing");
  assert.equal(requireNode(mixed, ".wsv-em").parentNode, mixed.children[4]);
});

test("prose hosts wrap references while layout and attached tab containers retain direct operands", t => {
  const prose = "See " + refChip;
  const badge = "<v:badge>New</v:badge>";
  const { root } = fixture(t).mount(`<ws:view>${badge}<v:row>${badge}</v:row><v:stack>${badge}</v:stack>
    <v:deep>${prose}</v:deep><v:drawer when="open">${prose}</v:drawer>
    <v:beat>${prose}<v:card>Embed</v:card>${prose}</v:beat>
    <v:steps><v:step>${prose}   ${refChip}</v:step></v:steps>
    <v:card><v:tabs state="tab"><v:tab value="a">${prose}</v:tab><v:tab value="b"></v:tab></v:tabs>
    <v:when expr="tab == b">${prose}</v:when></v:card>
    <v:figure><img src="photo">${prose}<svg><circle></circle></svg></v:figure>
  </ws:view>`);
  for (const parent of [root, requireNode(root, ".wsv-row"), requireNode(root, ".wsv-stack")]) {
    assert.equal(parent.firstElementChild!.classList.contains("wsv-badge"), true);
  }
  assert.equal(root.querySelectorAll(".wsv-tabs > .wsv-tab").length, 2);
  requireNode(root, ".wsv-tabs-when-panel > .wsv-when");
  const boxes = root.querySelectorAll(".wsv-beat-prose-box");
  assert.equal(boxes.length, 3);
  for (const host of [...boxes, ...[".wsv-deep-body", ".wsv-drawer-inner", ".wsv-tab-panel", ".wsv-when", ".wsv-figure-body"].map(s => requireNode(root, s))]) {
    const run = requireNode(host, "p");
    assert.equal(run.parentNode, host);
    assert.equal(requireNode(host, ".wbref").parentNode, run);
    assert.equal(run.textContent, host === boxes[2] ? "See Plan Plan" : "See Plan");
  }
  const figure = requireNode(root, ".wsv-figure-body");
  assert.deepEqual(figure.childNodes.map(n => n.tagName), ["IMG", "P", "SVG"]);
  requireNode(figure, "svg > circle");
});

test("fragment children split at blocks and keep inline math and emphasis in flow", t => {
  const { root } = fixture(t).mount(`<ws:view><v:card>Start <unknown><b>B</b> <i>I</i>
    <dl><dt>Term</dt></dl> <hr> <span class="ws-math" data-ws-math="block">x</span>
    <span class="ws-math" data-ws-math="inline">y</span></unknown> end</v:card></ws:view>`);
  const body = requireNode(root, ".wsv-card-body");
  assert.deepEqual(body.childNodes.map(n => n.tagName), ["P", "DL", "HR", "SPAN", "P"]);
  assert.equal(body.firstChild!.innerHTML, "Start <b>B</b> <i>I</i>");
  assert.equal(body.children[3]!.getAttribute("data-ws-math"), "block");
  assert.equal(body.children[4]!.textContent, "y end");
});

test("a portaled popover stays anchored to its trigger without splitting prose", t => {
  const { root, view } = fixture(t).mount(`<ws:view><v:card>Before <v:trigger ws-toggle="open">Show</v:trigger>
    <v:popover when="open">See ${refChip}</v:popover>after</v:card></ws:view>`);
  const body = requireNode(root, ".wsv-card-body");
  assert.equal(body.childNodes.length, 1);
  assert.equal(body.firstChild!.tagName, "P");
  assert.equal(body.firstChild!.textContent, "Before Show after");
  const popover = requireNode(root, ".wsv-popover");
  assert.equal(popover.parentNode, root);
  requireNode(requireNode(popover, ".wsv-popover-body > p"), ".wbref");
  const trigger = requireNode(body, ".wsv-trigger");
  trigger.getBoundingClientRect = () => ({ left: 90, top: 10, right: 120, bottom: 30, width: 30, height: 20 });
  trigger.emit("click");
  assert.equal(view.state.open, "true");
  assert.equal(popover.style.left, "90px");
});

test("deleted cards insert beside the generated paragraph on either side of a trigger", t => {
  const loc = "v:when[0]/v:trigger[0]";
  const { target, root } = fixture(t).mount(
    '<ws:view><v:when expr="open">Before <v:trigger>Go</v:trigger> after</v:when></ws:view>',
    { items: [{ k: "del", loc, old: "Card" }, { k: "del", loc, after: true, old: "Card" }] }
  );
  const host = requireNode(root, ".wsv-when");
  const run = requireNode(host, "p");
  const items = (target.dom as MountTargetWithDiff).__wsvPanelDiff!.items;
  assert.equal(items.length, 2);
  for (const [i, item] of items.entries()) {
    assert.equal(item.insertHost, host.dom);
    assert.equal(item.insertBefore, i === 0 ? run.dom : null);
    assert.equal(item.insertAfter, i === 1 ? run.dom : null);
  }
});

test("remote chat fallbacks compile inline badges, code and terms in pure and mixed prose", t => {
  const prose = 'See <v:badge>Live</v:badge> <code>id</code> <v:term label="Key">Definition</v:term>.';
  const source = applyViewFallbacks(`<ws:view><v:card>${prose}</v:card><v:step>${prose}<v:chart>{}</v:chart></v:step></ws:view>`, "en");
  const { root } = fixture(t).mount(source);
  for (const selector of [".wsv-card-body", ".wsv-beat-prose-box"]) {
    const host = requireNode(root, selector);
    const run = host.firstChild!;
    assert.equal(run.tagName, "P");
    assert.equal(run.textContent, "See Live id Key.");
    for (const child of [".wsv-badge", "code", ".wsv-term-chip"]) assert.equal(requireNode(run, child).parentNode, run);
  }
  requireNode(root, ".wsv-beat-prose-box > details");
});

test("compiler resolves diff anchors, headers, containers and root fallback in both script orders", async t => {
  const f = fixture(t);
  const source = f.doc.createElement("script");
  const words = [{ k: "del" as const, t: "old" }, { k: "new" as const, t: "new" }];
  const payload: DiffPayload = { items: [
    { k: "new", loc: "v:article[0]/x-wrap[0]/v:card[0]" },
    { k: "mod", loc: "v:article[0]/@head", old: "old", wd: true, words },
    { k: "mod", loc: "v:article[0]/p[0]/@head" },
    { k: "mod", loc: "missing/@head" },
    { k: "del", loc: "v:article[0]/p[0]", old: "before" },
    { k: "del", loc: "v:article[0]/p[0]", after: true },
    { k: "del", loc: "gone", cont: "v:article[0]" },
    { k: "del", loc: "gone", cont: "missing" },
    { k: "del", cont: "v:article[0]/v:tabs[0]/v:tab[0]" }
  ] };
  for (const registered of [true, false]) {
    const calls: Array<{ source: Element | null; mount: Element; items: ResolvedDiffItem[] }> = [];
    f.global.wbPanelDiff = registered ? { registerView(source, mount, items) { calls.push({ source, mount, items }); } } : undefined;
    const { target, view, root } = f.mount(
      '<ws:view><v:article title="Doc"><p>anchor</p><x-wrap><script>unsafe</script><v:card title="Card"><p>card</p></v:card></x-wrap><v:tabs><v:tab value="a" label="A"></v:tab></v:tabs></v:article></ws:view>',
      payload, source
    );
    await view.ready;
    const queued = (target.dom as MountTargetWithDiff).__wsvPanelDiff;
    if (registered) {
      assert.equal(calls.length, 1);
      assert.equal(calls[0]!.source, source.dom);
      assert.equal(calls[0]!.mount, target.dom);
      assert.equal(queued, undefined);
    } else {
      assert.equal(calls.length, 0);
      assert.equal(queued?.source, source.dom);
    }
    const items = registered ? calls[0]!.items : queued!.items;
    assert.equal(items.length, 9);
    const article = requireNode(root, ".wsv-art-root");
    const anchor = requireNode(article, "p");
    assert.equal(items[0]!.block, requireNode(root, ".wsv-card").dom);
    assert.equal(items[1]!.block, requireNode(root, ".wsv-art-header").dom);
    assert.deepEqual(items[1]!.change, { k: "mod", old: "old", wd: true, words });
    assert.equal(items[2]!.block, anchor.dom);
    assert.equal(items[3]!.block, target.dom);
    assert.equal(items[4]!.block, anchor.dom);
    assert.equal(items[4]!.insertHost, anchor.parentNode!.dom);
    assert.equal(items[4]!.insertBefore, anchor.dom);
    assert.equal(items[4]!.insertAfter, null);
    assert.equal(items[5]!.insertBefore, null);
    assert.equal(items[5]!.insertAfter, anchor.dom);
    assert.equal(items[6]!.block, article.dom);
    assert.equal(items[6]!.insertHost, requireNode(article, ".wsv-beats-stack").dom);
    assert.equal(items[7]!.block, target.dom);
    assert.equal(items[7]!.insertHost, root.dom);
    assert.equal(items[8]!.block, requireNode(root, ".wsv-tab-panel").dom);
    for (const item of items.slice(6)) {
      assert.equal(item.change.after, true);
      assert.equal(item.insertBefore, null);
      assert.equal(item.insertAfter, null);
    }
  }
});

test("compiler never trusts or copies author data-wsv-diff", async t => {
  const f = fixture(t);
  const calls: ResolvedDiffItem[][] = [];
  f.global.wbPanelDiff = { registerView(_source, _mount, items) { calls.push(items); } };
  const { target, root, view } = f.mount(
    '<ws:view data-wsv-diff=\'{"items":[{"k":"new","loc":""}]}\'><v:card data-wsv-diff="spoof"><p data-wsv-diff="spoof">plain</p></v:card></ws:view>'
  );
  await view.ready;
  assert.deepEqual(calls, []);
  assert.equal((target.dom as MountTargetWithDiff).__wsvPanelDiff, undefined);
  assert.deepEqual(root.querySelectorAll("[data-wsv-diff]"), []);
});

test("SVG permission nests inside terms and figures and ends at their boundaries", async t => {
  const f = fixture(t);
  const svg = '<svg viewBox="0 0 16 16" href="https://example.test" src="https://example.test"><g><path d="M0 0" href="#bad" src="/bad"></path></g><foreignObject><p>discard foreign content</p></foreignObject></svg>';
  const { root, view } = f.mount('<ws:view><v:figure><v:figure>' + svg + '</v:figure>' + svg +
    '</v:figure><v:term label="Term"><v:figure>' + svg + '</v:figure>' + svg +
    '</v:term>' + svg + '<p>end</p></ws:view>');
  await view.ready;
  const body = (requireNode(root, ".wsv-term-chip").dom as TermChipElement).__wsvTermData!.bodyTemplate as unknown as FixtureNode;
  assert.equal(root.querySelectorAll("svg").length, 2);
  assert.equal(body.querySelectorAll("svg").length, 2);
  for (const scope of [root, body]) {
    assert.deepEqual(scope.querySelectorAll("foreignobject"), []);
    assert.equal(scope.textContent.includes("discard foreign content"), false);
    for (const svgNode of scope.querySelectorAll("svg, g, path")) {
      assert.equal(svgNode.getAttribute("href"), null);
      assert.equal(svgNode.getAttribute("src"), null);
    }
    assert.equal(requireNode(scope, "svg").getAttribute("viewBox"), "0 0 16 16");
    assert.equal(requireNode(scope, "path").getAttribute("d"), "M0 0");
  }
});

test("only source-token authenticated wsact keeps action attributes and SVG, never its trust token", async t => {
  const f = fixture(t);
  const source = f.doc.createElement("script");
  source.setAttribute("data-wsv-act-token", "server-token");
  function action(trust: string) {
    return '<span role="button" tabindex="0" class="wsact wsact-green wsact-forged" data-ws-act="document.focus" ' +
      'data-ws-act-params=\'{"target":"chapter"}\' data-ws-act-trust="' + trust +
      '"><span class="wsact-ico"><svg focusable="false"><path d="M0 0"></path></svg></span><span class="wsact-lbl">Focus</span></span>';
  }
  for (const [token, trusted] of [["server-token", true], ["forged", false]] as const) {
    const { root, view } = f.mount("<ws:view>" + action(token) + "</ws:view>", undefined, source);
    await view.ready;
    const span = root.children[0]!;
    assert.equal(span.getAttribute("data-ws-act"), trusted ? "document.focus" : null);
    assert.equal(span.getAttribute("data-ws-act-params"), trusted ? '{"target":"chapter"}' : null);
    assert.equal(span.classList.contains("wsact"), trusted);
    assert.equal(span.classList.contains("wsact-forged"), false);
    assert.equal(root.querySelectorAll("svg").length, trusted ? 1 : 0);
    assert.deepEqual(root.querySelectorAll("[data-ws-act-trust]"), []);
  }
  const untrusted = f.mount("<ws:view>" + action("server-token") + "</ws:view>");
  await untrusted.view.ready;
  assert.deepEqual(untrusted.root.querySelectorAll("[data-ws-act]"), []);
});

test("state actions, explicit sync, ready, theme refresh and destroy preserve the lifecycle", async t => {
  const f = fixture(t);
  let relayouts = 0, renders = 0, hydrations = 0;
  f.global.wbPanelDiff = { relayout() { relayouts++; } };
  f.global.WsMath = { render() { hydrations++; } };
  const mounted = f.mount('<ws:view state="open=false"><v:trigger ws-toggle="open=true">Toggle</v:trigger><v:when expr="open == true"><p>shown</p></v:when><v:drawer when="open == true"><p>drawer</p></v:drawer><v:term label="T">definition</v:term></ws:view>');
  const { root, view } = mounted;
  const when = requireNode(root, ".wsv-when"), drawer = requireNode(root, ".wsv-drawer");
  assert.equal(when.hidden, true);
  await view.ready;
  assert.equal(hydrations, 1);
  assert.ok(relayouts >= 2);
  requireNode(root, ".wsv-trigger").emit("click");
  assert.equal(view.state.open, "true");
  assert.equal(when.hidden, false);
  assert.equal(drawer.getAttribute("data-ws-open"), "true");
  view.state.open = "";
  view.sync();
  assert.equal(when.hidden, true);
  const controller: DiagramController = {
    el: f.doc.createElement("div").dom, async render() { renders++; }, async focus() {}
  };
  view.diagrams.push(controller);
  await view.rerenderMermaid();
  await refreshTheme();
  assert.equal(renders, 2);
  root.emit("mouseover", { target: requireNode(root, ".wsv-term-chip") });
  assert.equal(f.timers.size, 1);
  assert.equal(f.doc.listeners.get("click")!.size, 2);
  view.destroy();
  assert.equal(f.timers.size, 0);
  assert.equal(f.doc.listeners.get("click")!.size, 0);
  assert.equal(f.doc.listeners.get("keydown")!.size, 0);
  await refreshTheme();
  assert.equal(renders, 2, "destroy removes the view from theme refresh");
});

function focusFixture(t: TestContext) {
  const f = fixture(t);
  const { target, view, root } = f.mount('<ws:view state="selected=old"><v:when expr="selected == new"><p>selected</p></v:when></ws:view>');
  const viewBefore = target.insertBefore(f.doc.createElement("i"), root);
  const viewAfter = target.appendChild(f.doc.createElement("b"));
  const shellParent = root.appendChild(f.doc.createElement("section"));
  const before = shellParent.appendChild(f.doc.createTextNode("before"));
  const shell = shellParent.appendChild(f.doc.createElement("div"));
  shell.className = "wsv-canvas-shell";
  const after = shellParent.appendChild(f.doc.createTextNode("after"));
  return { ...f, target, view, root, shell, shellParent, shellOrder: [before, shell, after], viewOrder: [viewBefore, root, viewAfter] };
}

test("focus syncs restored state before controller focus and after completion", async t => {
  const f = focusFixture(t);
  let release!: () => void;
  const gate = new Promise<void>(resolve => { release = resolve; });
  let enter!: () => void;
  const entered = new Promise<void>(resolve => { enter = resolve; });
  const snapshot = { diagramIndex: 0, state: { selected: "new" } };
  f.view.diagrams.push({
    el: f.shell.dom, async render() {},
    async focus(value) {
      assert.equal(value, snapshot);
      assert.equal(f.view.state.selected, "new");
      assert.equal(requireNode(f.root, ".wsv-when").hidden, false);
      enter();
      await gate;
      f.view.state.selected = "old";
    }
  });
  const focused = focusDiagram(snapshot, f.doc.doc);
  try {
    await Promise.race([entered, focused.then(() => { throw new Error("focus completed before entering the controller"); })]);
    assert.equal(f.shell.parentNode, f.root);
    assert.equal(f.root.parentNode, f.doc.body);
    assert.equal(f.doc.documentElement.classList.contains("wsv-focused"), true);
    assert.equal(f.root.classList.contains("wsv-focus-root"), true);
    assert.equal(f.shell.classList.contains("wsv-focused-diagram"), true);
  } finally { release(); }
  assert.equal(await focused, true);
  assert.equal(requireNode(f.root, ".wsv-when").hidden, true, "post-focus sync observes controller changes");
});

for (const failure of ["synchronous focus", "asynchronous focus", "synchronous sync", "ready rejection"] as const) {
  test("focus rollback restores shell and view sibling order after " + failure, async t => {
    const f = focusFixture(t);
    await f.view.ready;
    const error = new Error(failure);
    f.view.diagrams.push({
      el: f.shell.dom, async render() {},
      focus() { if (failure === "synchronous focus") throw error; return Promise.reject(error); }
    });
    if (failure === "synchronous sync") f.view.sync = () => { throw error; };
    if (failure === "ready rejection") f.view.ready = Promise.reject(error);
    assert.equal(await focusDiagram({ diagramIndex: 0, state: { selected: "new" } }, f.doc.doc), false);
    assert.deepEqual(f.shellParent.childNodes, f.shellOrder);
    assert.deepEqual(f.target.childNodes, f.viewOrder);
    assert.equal(f.shell.parentNode, f.shellParent);
    assert.equal(f.root.parentNode, f.target);
    assert.equal(f.doc.documentElement.classList.contains("wsv-focused"), false);
    assert.equal(f.root.classList.contains("wsv-focus-root"), false);
    assert.equal(f.shell.classList.contains("wsv-focused-diagram"), false);
  });
}

test("focus rejects invalid or unregistered diagrams without changing the tree", async t => {
  const f = focusFixture(t);
  const order = [...f.doc.body.childNodes];
  for (const value of [null, { diagramIndex: -1 }, { diagramIndex: 0.5 }, { diagramIndex: 99 }, { diagramIndex: 0 }]) {
    assert.equal(await focusDiagram(value, f.doc.doc), false);
  }
  assert.deepEqual(f.doc.body.childNodes, order);
  assert.deepEqual(f.target.childNodes, f.viewOrder);
});

test("inline canvas preserves wheel and chip/link gestures while preventing native selection and dragging", t => {
  const f = fixture(t);
  const cleanups: Array<() => void> = [], controllers: DiagramController[] = [];
  const shell = buildInteractiveCanvas({ attrs: {}, source: "flowchart LR\nA-->B", nodes: [], scenes: [], beats: [] }, {
    doc: f.doc.doc, global: f.global, state: {}, cleanups, popovers: [], mermaidControllers: controllers,
    termController: {
      state: { anchorEl: null, pinned: false }, popoverEl: null,
      attachTermInteractions() {}, clearTermTimers() {}, closeTermPopover() {}, openTermForChip() {},
      positionTermPopover() {}, isTermNarrow() { return false; }
    },
    compileHtmlFragment() {}, hydrateViewMath() {}
  }) as unknown as FixtureNode;
  t.after(() => { for (const cleanup of cleanups) cleanup(); });
  f.doc.body.appendChild(shell);
  assert.equal(controllers.length, 1, "construction collects a controller without rendering");
  const viewport = requireNode(shell, ".wsv-cam-viewport");
  assert.equal(viewport.emit("wheel").defaultPrevented, false);
  assert.equal(viewport.emit("selectstart").defaultPrevented, true);
  assert.equal(viewport.emit("dragstart").defaultPrevented, true);
  for (const [tag, attr, value] of [["span", "class", "wbref"], ["span", "class", "wsact"], ["a", "href", "/link"]] as const) {
    const link = viewport.appendChild(f.doc.createElement(tag));
    link.setAttribute(attr, value);
    assert.equal(viewport.emit("mousedown", { target: link }).defaultPrevented, false);
    viewport.emit("pointerdown", { target: link });
    assert.equal(shell.focusCount, 0);
  }
  assert.equal(viewport.emit("mousedown").defaultPrevented, true);
  assert.equal(shell.focusCount, 1);
});

function classicScript(doc: FixtureDocument, raw: string) {
  const source = doc.body.appendChild(doc.createElement("script"));
  source.setAttribute("type", "text/ws-view");
  source.setAttribute("data-wsv-escape", "WSVEND");
  source.textContent = raw.replace(/</g, "WSVEND");
  return source;
}

test("continuity restores explicit actions and keyboard tabs against the replacement's own targets", t => {
  const f = fixture(t);
  const markup = (labels: string[], toggle: string, kind = "report") =>
    `<ws:view key="metrics" kind="${kind}" state="tab=0;open=true;region=east;unit=${labels[0]}">
      <v:tabs state="tab">${labels.map(label => `<v:tab label="${label}"><p>${label}</p></v:tab>`).join("")}</v:tabs>
      <v:trigger ws-toggle="open=${toggle}">Toggle</v:trigger>
      <v:trigger ws-set="region=west">West</v:trigger>
      <v:when expr="open == true"><p>Details</p></v:when>
    </ws:view>`;
  const first = f.mount(markup(["A", "B"], "true"));
  first.root.querySelectorAll(".wsv-tab")[0]!.emit("keydown", { key: "ArrowRight" });
  requireNode(first.root, "[data-ws-toggle]").emit("click");
  requireNode(first.root, "[data-ws-set]").emit("click");
  const saved = first.view.continuity.snapshot();
  assert.deepEqual(saved, [
    ["metrics", "report", "tab", "tab", "label:B", ""],
    ["metrics", "report", "toggle", "open", "true", ""],
    ["metrics", "report", "set", "region", "west", "west"]
  ]);
  first.view.destroy();
  assert.deepEqual(first.view.continuity.snapshot(), []);
  assert.equal(first.view.continuity.restore(saved), true);

  const next = f.mount(markup(["C", "A", "B"], "true"));
  assert.equal(next.view.continuity.restore(saved), false);
  assert.deepEqual({ ...next.view.state }, { tab: "2", open: "", region: "west", unit: "C" });
  assert.equal(requireNode(next.root, '[aria-selected="true"]').textContent, "B");
  assert.equal(requireNode(next.root, ".wsv-when").hidden, true);

  for (const labels of [["C", "A"], ["C", "B", "B"]]) {
    const partial = f.mount(markup(labels, "other")).view;
    assert.equal(partial.continuity.restore(saved), true);
    assert.deepEqual({ ...partial.state }, { tab: "0", open: "true", region: "west", unit: "C" });
    assert.deepEqual(partial.continuity.snapshot(), saved.slice(2));
  }
  const changed = f.mount(markup(["A", "B"], "true", "summary")).view;
  assert.equal(changed.continuity.restore(saved), true);
  assert.deepEqual(changed.continuity.snapshot(), []);
  assert.equal(changed.state.region, "east");
});

function recordViewChoices(global: WsViewGlobal) {
  const events: { rows: string[][]; reset: boolean }[] = [];
  const bridge: NonNullable<WsViewGlobal["wbDocViews"]> = {
    publish(rows, reset) { events.push({ rows, reset }); },
    restore() { assert.fail("bootstrap must install restore"); }
  };
  global.wbDocViews = bridge;
  return { events, bridge };
}

test("classic document limits recent scalar choices across views and releases destroyed owners", t => {
  const f = fixture(t);
  const { events, bridge } = recordViewChoices(f.global);
  const triggers = Array.from({ length: 34 }, (_, i) => `<v:trigger ws-set="k${i}=on">${i}</v:trigger>`);
  classicScript(f.doc, `<ws:view key="many">${triggers.join("")}<v:trigger ws-set="big=${"x".repeat(129)}">Big</v:trigger></ws:view>`);
  classicScript(f.doc, '<ws:view key="other"><v:trigger ws-toggle="open=true">Other</v:trigger></ws:view>');
  const [many, other] = f.bootstrap();
  assert.ok(many && other);
  const buttons = (many.el as unknown as FixtureNode).querySelectorAll("[data-ws-set]");
  assert.equal(buttons.length, 35);
  for (const button of buttons) button.emit("click");
  const saved = many.continuity.snapshot();
  assert.deepEqual(saved.map(row => row[3]), triggers.slice(2).map((_, i) => "k" + (i + 2)));
  const toggle = requireNode(other.el as unknown as FixtureNode, "[data-ws-toggle]");
  toggle.emit("click");
  const latest = events.at(-1)!;
  assert.deepEqual(latest.rows, [...saved.slice(1), ["other", "", "toggle", "open", "true", "true"]]);
  assert.ok(events.every(event => event.rows.length <= 32 && !event.reset));
  const published = events.length;
  bridge.restore([["other", "", "toggle", "open", "true", ""]]);
  assert.equal(events.length, published + 1);
  assert.deepEqual(events.at(-1), latest, "late restore cannot replace local edits");
  assert.equal(other.state.open, "true");
  many.destroy();
  buttons[0]!.emit("click");
  assert.deepEqual(many.continuity.snapshot(), []);
  toggle.emit("click");
  assert.deepEqual(events.at(-1)!.rows, [["other", "", "toggle", "open", "true", ""]]);
});

test("classic pagehide destroys every view once, disconnects the theme observer and ignores bfcache hides", t => {
  const f = fixture(t);
  const hooks = new Map<string, Set<EventListener>>();
  f.global.addEventListener = (type, listener) => { if (!hooks.has(type)) hooks.set(type, new Set()); hooks.get(type)!.add(listener); };
  f.global.removeEventListener = (type, listener) => { hooks.get(type)?.delete(listener); };
  classicScript(f.doc, '<ws:view key="a"><v:trigger ws-toggle="open=true">A</v:trigger></ws:view>');
  classicScript(f.doc, '<ws:view key="b"><v:trigger ws-toggle="open=true">B</v:trigger></ws:view>');
  const views = bootstrapClassicViews(f.global, f.doc.doc);
  assert.equal(views.length, 2);
  const docListeners = () => (f.doc.listeners.get("click")?.size || 0) + (f.doc.listeners.get("keydown")?.size || 0);
  assert.equal(docListeners(), 4, "each view owns one document click and keydown listener");
  const hide = (persisted: boolean) => { for (const fn of [...(hooks.get("pagehide") || [])]) fn({ type: "pagehide", persisted } as unknown as Event); };
  const theme = f.observations.find(row => row.target === (f.doc.documentElement as unknown as Node))!;
  assert.ok(theme && !theme.disconnected);
  hide(true);
  assert.equal(docListeners(), 4, "a persisted page keeps its live views");
  assert.equal(hooks.get("pagehide")?.size, 1);
  hide(false);
  assert.equal(docListeners(), 0, "pagehide removes every view's document listeners");
  assert.equal(theme.disconnected, true, "pagehide disconnects the theme observer");
  assert.equal(hooks.get("pagehide")?.size, 0, "the release hook removes itself");
});

test("classic continuity accepts a singleton without a key and refuses ambiguous owners", t => {
  const f = fixture(t);
  const { events, bridge } = recordViewChoices(f.global);
  const markup = '<ws:view><v:trigger ws-toggle="open=true">Toggle</v:trigger></ws:view>';
  classicScript(f.doc, markup);
  const [single] = f.bootstrap();
  const row = ["", "", "toggle", "open", "true", "true"];
  bridge.restore([row, [...row, "extra"]]);
  bridge.restore(Array(33).fill(row));
  assert.deepEqual(events, []);
  bridge.restore([row]);
  assert.equal(single!.state.open, "true");
  assert.deepEqual(events.pop(), { rows: [row], reset: false });
  single!.destroy();
  classicScript(f.doc, markup);
  for (let i = 0; i < 2; i++) classicScript(f.doc, markup.replace("<ws:view", '<ws:view key="dup"'));
  const ambiguous = f.bootstrap();
  assert.equal(ambiguous.length, 4);
  bridge.restore([row, ["dup", ...row.slice(1)]]);
  assert.deepEqual(events, [{ rows: [], reset: true }]);
  assert.ok(ambiguous.every(instance => instance.state.open === undefined));
});

test("classic bootstrap isolates failed views and preserves source numbers through the next mount", async t => {
  const f = fixture(t);
  const meta = f.doc.doc.createElement("meta");
  meta.setAttribute("name", "wb-doc-key");
  meta.content = "entry:e4";
  f.doc.doc.documentElement.appendChild(meta);
  const reports: unknown[] = [];
  f.global.parent = { ...f.global, postMessage(message) { reports.push(message); } };

  const broken = classicScript(f.doc, "<ws:view><p>broken</p></ws:view>");
  classicScript(f.doc, "");
  const late = classicScript(f.doc, "<ws:view><p>late</p></ws:view>");
  classicScript(f.doc, '<ws:view><v:chart>{"mark":"bar"}</v:chart></ws:view>');
  const good = classicScript(f.doc, "<ws:view><p>still mounted</p></ws:view>");
  let layouts = 0;
  f.global.wbPanelDiff = {
    relayout(target) {
      if (target === broken.nextSibling?.dom) throw new Error("mount failed\nstack detail");
      if (target === late.nextSibling?.dom && ++layouts === 2) throw new Error("ready failed\rstack detail");
    }
  };
  const mounted = f.bootstrap();
  assert.equal(mounted.length, 3, "teardown includes the view whose ready promise rejects");
  await assert.rejects(mounted[0]!.ready, /ready failed/);
  assert.equal(requireNode(good.nextSibling!, "p").textContent, "still mounted");
  assert.equal(f.global.WsView!.mount, createView);
  await waitUntil("classic mount and ready errors reported", () => reports.length >= 4);
  const report = { wbDoc: "render-error", docKey: "entry:e4", kind: "view" };
  assert.deepEqual(reports, [
    { ...report, view: 1, error: "mount failed" },
    { ...report, view: 2, error: "view has no root element" },
    { ...report, kind: "chart", view: 4, chart: 1, error: "chart renderer is not loaded" },
    { ...report, view: 3, error: "ready failed" }
  ]);
});

test("classic bootstrap exposes exactly four keys, shares Mermaid queue and consumes only script diff before rebind", async t => {
  const f = fixture(t);
  let initializes = 0;
  f.global.mermaid = { startOnLoad: true, initialize() { initializes++; }, async render() { throw new Error("no diagrams expected"); } };
  const shared = { lock: Promise.resolve(), enqueue: async <T>(fn: () => T | Promise<T>) => fn() };
  f.global.__wbMermaid = shared;
  const calls: Array<{ source: Element; target: Element; kind: string }> = [];
  f.global.wbPanelDiff = {
    registerView(source, target, items) {
      assert.ok(source);
      assert.equal(items.length, 1);
      assert.equal(items[0]!.change.k, "mod");
      calls.push({ source, target, kind: "register" });
    },
    rebind(source, target) { calls.push({ source, target, kind: "rebind" }); }
  };
  const raw = '<ws:view data-wsv-diff=\'{"items":[{"k":"new","loc":""}]}\'><p data-wsv-diff="spoof">text</p></ws:view>';
  const scripts = ["server", "spoof", "malformed"].map(kind => {
    const source = classicScript(f.doc, raw);
    if (kind === "server") source.setAttribute("data-wsv-diff", '{"items":[{"k":"mod","loc":"p[0]"}]}');
    if (kind === "malformed") source.setAttribute("data-wsv-diff", "{bad");
    return source;
  });
  const ignored = f.doc.body.appendChild(f.doc.createElement("script"));
  ignored.setAttribute("type", "text/ws-view");
  ignored.textContent = raw;
  assert.equal(f.bootstrap().length, scripts.length);
  assert.deepEqual(Object.keys(f.global.WsView!).sort(), ["evalExpr", "focusDiagram", "mount", "refreshTheme"]);
  assert.equal(f.global.WsView!.mount, createView);
  assert.equal(f.global.WsView!.focusDiagram, focusDiagram);
  assert.equal(f.global.WsView!.refreshTheme, refreshTheme);
  assert.equal(f.global.WsView!.evalExpr("a == b", { a: "b" }), true);
  assert.equal(f.global.mermaid.startOnLoad, false);
  assert.equal(f.global.__wbMermaid, shared);
  assert.equal(initializes, 0);
  assert.deepEqual(calls.map(c => c.kind), ["register", "rebind", "rebind", "rebind"]);
  assert.equal(calls[0]!.source, scripts[0]!.dom);
  assert.equal(calls[0]!.target, scripts[0]!.nextSibling!.dom);
  for (const source of scripts) {
    const target = source.nextSibling!;
    assert.equal(target.className, "wsv-mount");
    assert.equal(requireNode(target, "p").textContent, "text");
    assert.equal((target.dom as MountTargetWithDiff).__wsvPanelDiff, undefined);
    assert.deepEqual(target.querySelectorAll("[data-wsv-diff]"), []);
    assert.ok(calls.some(c => c.kind === "rebind" && c.source === source.dom && c.target === target.dom));
  }
  assert.equal(ignored.nextSibling, null);
  assert.equal(f.observations.length, 1);
  assert.equal(f.observations[0]!.target, f.doc.documentElement.dom);
  assert.deepEqual(f.observations[0]!.options, { attributes: true, attributeFilter: ["data-theme"] });
  await shared.lock;
});

test("deep summary preserves author text and uses a neutral fallback", t => {
  const f = fixture(t);
  for (const summary of ["Custom heading", "  Custom heading  ", "", "   "]) {
    const { root } = f.mount('<ws:view><v:deep summary="' + summary + '">Body</v:deep></ws:view>');
    assert.equal(requireNode(root, ".wsv-deep-label").textContent, summary.trim() ? summary : "Details");
  }
});

test("attached folder tabs manage inline panels, ARIA attributes and arrow/Home/End keyboard navigation", t => {
  const f = fixture(t);
  const { root, view } = f.mount(
    '<ws:view state="section=one">' +
    '<v:tabs state="section">' +
    '<v:tab value="one" label="One"><p>First</p></v:tab>' +
    '<v:tab value="two" label="Two"><p>Second</p></v:tab>' +
    '<v:tab value="three" label="Three"><p>Third</p></v:tab>' +
    '</v:tabs>' +
    '</ws:view>'
  );
  const wrap = requireNode(root, ".wsv-tabs-wrap");
  assert.equal(wrap.classList.contains("wsv-tabs-attached"), true);
  const tabs = wrap.querySelectorAll(".wsv-tab");
  const panels = wrap.querySelectorAll(".wsv-tab-panel");
  assert.equal(tabs.length, 3);
  assert.equal(panels.length, 3);
  assert.equal(tabs[0]!.getAttribute("aria-selected"), "true");
  assert.equal(tabs[0]!.getAttribute("tabindex"), "0");
  assert.equal(tabs[1]!.getAttribute("tabindex"), "-1");
  assert.equal(tabs[0]!.getAttribute("aria-controls"), panels[0]!.getAttribute("id"));
  assert.equal(panels[0]!.getAttribute("role"), "tabpanel");
  assert.equal(panels[0]!.getAttribute("aria-labelledby"), tabs[0]!.getAttribute("id"));
  assert.equal(panels[0]!.hidden, false);
  assert.equal(panels[1]!.hidden, true);

  tabs[0]!.emit("keydown", { key: "ArrowRight" });
  assert.equal(view.state.section, "two");
  assert.equal(tabs[1]!.focusCount, 1);
  assert.equal(tabs[1]!.getAttribute("tabindex"), "0");
  assert.equal(tabs[0]!.getAttribute("tabindex"), "-1");
  assert.equal(panels[1]!.hidden, false);

  tabs[1]!.emit("keydown", { key: "End" });
  assert.equal(view.state.section, "three");
  assert.equal(tabs[2]!.focusCount, 1);
  assert.equal(panels[2]!.hidden, false);

  tabs[2]!.emit("keydown", { key: "Home" });
  assert.equal(view.state.section, "one");
  assert.equal(tabs[0]!.focusCount, 1);

  tabs[0]!.emit("keydown", { key: "ArrowLeft" });
  assert.equal(view.state.section, "three");
  assert.equal(tabs[2]!.focusCount, 2);
});

test("v:tabs attaches matching sibling v:when panels in view and editorial layouts without swallowing unrelated nodes", t => {
  const f = fixture(t);
  const { root, view } = f.mount(
    '<ws:view state="tab=overview;mode=tab;other=1">' +
    '<v:tabs state="tab">' +
    '<v:tab value="overview" label="Overview" />' +
    '<v:tab value="details" label="Details" />' +
    '<v:tab value="extra" label="Extra" />' +
    '<v:tab value="empty" label="Empty" />' +
    '</v:tabs>' +
    '<v:when expr="tab == overview"><v:card title="Summary card"><p>Overview body</p></v:card></v:when>' +
    '<v:when expr="tab in details,extra && mode == tab"><p>Details body</p></v:when>' +
    '<v:when expr="mode == tab"><p>Literal rhs eq</p></v:when>' +
    '<v:when expr="mode in tab,other"><p>Literal rhs in</p></v:when>' +
    '<v:when expr="other == 1"><p>Independent conditional</p></v:when>' +
    '<v:steps><v:step title="Step" state="sub=a">' +
    '<v:tabs state="sub"><v:tab value="a" label="A" /><v:tab value="b" label="B" /></v:tabs>' +
    '<v:when expr="sub"><p>Step A</p></v:when>' +
    '<v:when expr="sub == b || !sub"><p>Step B</p></v:when>' +
    '<v:when expr="mode == sub"><p>Editorial literal rhs eq</p></v:when>' +
    '<v:when expr="mode in sub,other"><p>Editorial literal rhs in</p></v:when>' +
    '<v:card title="Sibling Card" /></v:step></v:steps>' +
    '</ws:view>'
  );

  const wraps = root.querySelectorAll(".wsv-tabs-wrap");
  assert.equal(wraps.length, 2);
  const mainWrap = wraps[0]!;
  assert.equal(mainWrap.classList.contains("wsv-tabs-attached"), true);
  const mainWhenPanel = requireNode(mainWrap, ".wsv-tabs-when-panel");
  assert.equal(mainWhenPanel.getAttribute("role"), "tabpanel");
  assert.equal(mainWhenPanel.hidden, false);
  const mainWhens = mainWhenPanel.querySelectorAll(".wsv-when");
  assert.equal(mainWhens.length, 2, "only matching state-key v:when siblings attach");
  assert.equal(mainWhens[0]!.hidden, false);
  assert.equal(mainWhens[1]!.hidden, true);
  // Equality/membership RHS literals ("mode == tab", "mode in tab,other") and independent conditionals stay outside .wsv-tabs-wrap.
  const rootChildren = root.children;
  for (const label of ["Literal rhs eq", "Literal rhs in", "Independent conditional"]) {
    assert.ok(rootChildren.some(n => n.classList.contains("wsv-when") && n.textContent.includes(label)), label + " stays outside main wrap");
  }

  const mainTabs = mainWrap.querySelectorAll(".wsv-tab");
  assert.equal(mainTabs[0]!.getAttribute("aria-controls"), mainWhenPanel.getAttribute("id"));
  assert.equal(mainWhenPanel.getAttribute("aria-labelledby"), mainTabs[0]!.getAttribute("id"));

  // Switch to Details (compound `tab in details,extra && mode == tab`).
  mainTabs[1]!.emit("click");
  assert.equal(view.state.tab, "details");
  assert.equal(mainWhens[0]!.hidden, true);
  assert.equal(mainWhens[1]!.hidden, false);
  assert.equal(mainWhenPanel.hidden, false);
  assert.equal(mainWrap.classList.contains("wsv-tabs-attached"), true);
  assert.equal(mainWhenPanel.getAttribute("aria-labelledby"), mainTabs[1]!.getAttribute("id"));

  // Switch to a tab without any matching panel: clears attached card chrome cleanly.
  mainTabs[3]!.emit("click");
  assert.equal(mainWhenPanel.hidden, true);
  assert.equal(mainWrap.classList.contains("wsv-tabs-attached"), false);

  // Editorial <v:step> layout (useProseBox=true): sub-tabs attach genuine operands while leaving RHS literal matches & trailing v:card outside wrap.
  const stepWrap = wraps[1]!;
  assert.equal(stepWrap.classList.contains("wsv-tabs-attached"), true);
  const stepWhenPanel = requireNode(stepWrap, ".wsv-tabs-when-panel");
  assert.equal(stepWhenPanel.querySelectorAll(".wsv-when").length, 2);
  assert.equal(stepWrap.querySelectorAll(".wsv-card").length, 0);
  const step = requireNode(root, ".wsv-step");
  assert.equal(step.querySelectorAll(".wsv-card").length, 1);
  for (const label of ["Editorial literal rhs eq", "Editorial literal rhs in"]) {
    assert.ok(!stepWhenPanel.textContent.includes(label), label + " not swallowed into step wrap");
    assert.ok(step.children.some(n => n.classList.contains("wsv-when") && n.textContent.includes(label)), label + " stays child of step");
  }
  stepWrap.querySelectorAll(".wsv-tab")[1]!.emit("click");
  assert.equal(view.state.sub, "b");
  assert.equal(stepWhenPanel.querySelectorAll(".wsv-when")[1]!.hidden, false);
});
