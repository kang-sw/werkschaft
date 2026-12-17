import assert from "node:assert/strict";
import { test } from "node:test";
import type { TestContext } from "node:test";
import { createView, refreshTheme } from "./compiler.ts";
import { TestDocument, TestElement } from "./test-dom.ts";
import type { ChartBlockSpec, ChartController, ChartMountDeps, VegaLiteBridge, ViewInstance, WsViewGlobal } from "./types.ts";

class MountElement extends TestElement {
  private readonly attrMap = new Map<string, string>();
  private textValue = "";
  constructor(tag: string, doc: TestDocument, attrs: Record<string, string> = {}) {
    super(tag, doc);
    Object.assign(this.style, { setProperty: (name: string, value: string) => { this.style[name] = value; } });
    for (const [name, value] of Object.entries(attrs)) this.attrMap.set(name.toLowerCase(), String(value));
    Object.defineProperty(this, "attributes", {
      configurable: true,
      get: () => Array.from(this.attrMap, ([name, value]) => ({ name, value }))
    });
  }
  override get textContent(): string {
    return this.nodeType === 3 ? this.textValue : this.children.map(c => c.textContent).join("");
  }
  override set textContent(value: string) {
    if (this.nodeType === 3) {
      this.textValue = String(value);
      return;
    }
    this.replaceChildren();
    if (value) this.appendChild((this.ownerDocument as MountDoc).createTextNode(String(value)));
  }
  replaceChildren(...nodes: TestElement[]): void {
    for (const child of [...this.children]) this.removeChild(child);
    this.textValue = "";
    for (const child of nodes) this.appendChild(child);
  }
  remove(): void { this.parentNode?.removeChild(this); }
  override get firstElementChild(): TestElement | null {
    return this.children.find(c => c.nodeType === 1) || null;
  }
  override get nextElementSibling(): TestElement | null {
    const siblings = this.parentNode?.children;
    if (!siblings) return null;
    for (let i = siblings.indexOf(this) + 1; i < siblings.length; i++) {
      if (siblings[i]!.nodeType === 1) return siblings[i]!;
    }
    return null;
  }
  override get classList() {
    const tokens = () => this.className.split(/\s+/).filter(Boolean);
    return {
      [Symbol.iterator]: () => tokens()[Symbol.iterator](),
      contains: (name: string) => tokens().includes(name),
      add: (...names: string[]) => { this.className = [...new Set([...tokens(), ...names])].join(" "); },
      remove: (name: string) => { this.className = tokens().filter(c => c !== name).join(" "); },
      toggle: (name: string, force?: boolean) => {
        const present = force ?? !tokens().includes(name);
        this.className = [...tokens().filter(c => c !== name), ...(present ? [name] : [])].join(" ");
        return present;
      }
    };
  }
  override setAttribute(name: string, value: string): void { this.attrMap.set(name.toLowerCase(), String(value)); }
  override getAttribute(name: string): string | null { return this.attrMap.get(name.toLowerCase()) ?? null; }
  override hasAttribute(name: string): boolean { return this.attrMap.has(name.toLowerCase()); }
  override removeAttribute(name: string): void { this.attrMap.delete(name.toLowerCase()); }
  override cloneNode(deep: boolean): TestElement {
    const clone = new MountElement(this.tagName, this.ownerDocument, Object.fromEntries(this.attrMap));
    clone.nodeType = this.nodeType;
    if (this.nodeType === 3) clone.textContent = this.textContent;
    for (const [key, value] of Object.entries(this.style)) if (typeof value === "string") clone.style[key] = value;
    if (deep) for (const c of this.children) clone.appendChild(c.cloneNode(true));
    return clone;
  }
  override matches(selector: string): boolean {
    return this.nodeType === 1 && super.matches(selector.replace(/\\:/g, ":"));
  }
  get value(): string { return this.textContent; }
}

class MountDoc extends TestDocument {
  defaultView: WsViewGlobal | null = null;
  documentElement: MountElement;
  constructor() {
    super();
    this.children = [];
    this.documentElement = new MountElement("html", this);
    this.body = new MountElement("body", this);
    this.appendChild(this.documentElement);
    this.documentElement.appendChild(this.body);
  }
  override createElement(tag: string): TestElement { return new MountElement(tag, this); }
  createElementNS(_ns: string, tag: string): TestElement { return this.createElement(tag); }
  createTextNode(text: string): TestElement {
    const node = new MountElement("#text", this);
    node.nodeType = 3;
    node.textContent = text;
    return node;
  }
}

const VOID_TAGS = new Set(["br", "hr", "img", "input", "meta", "link", "col"]);

/** Parses preprocessed view HTML into TestElements, closing unclosed tags at enclosing end tags. */
function parseHtml(parent: TestElement, markup: string): void {
  const doc = parent.ownerDocument as MountDoc;
  const stack: TestElement[] = [parent];
  for (const token of markup.matchAll(/<\/?([\w:-]+)\b([^>]*)>|([^<]+)/g)) {
    if (token[3] !== undefined) {
      stack.at(-1)!.appendChild(doc.createTextNode(token[3]));
      continue;
    }
    if (token[0].startsWith("</")) {
      const target = token[1]!.toLowerCase();
      for (let i = stack.length - 1; i >= 1; i--) {
        if (stack[i]!.tagName.toLowerCase() === target) {
          stack.length = i;
          break;
        }
      }
      continue;
    }
    const node = doc.createElement(token[1]!);
    for (const a of token[2]!.matchAll(/([\w:-]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>/]+)))?/g)) {
      node.setAttribute(a[1]!, a[2] ?? a[3] ?? a[4] ?? "");
    }
    stack.at(-1)!.appendChild(node);
    if (!token[0].endsWith("/>") && !VOID_TAGS.has(token[1]!.toLowerCase())) stack.push(node);
  }
}

function fixture(t: TestContext, docKey?: string) {
  const doc = new MountDoc();
  const views: ViewInstance[] = [];
  const timers = new Map<number, () => void>();
  let timerId = 0;
  const global: WsViewGlobal = {
    document: doc.doc,
    innerWidth: 1000,
    innerHeight: 800,
    setTimeout(fn) { timers.set(++timerId, fn); return timerId; },
    clearTimeout(id) { timers.delete(id); },
    requestAnimationFrame() { return 0; },
    cancelAnimationFrame() {},
    addEventListener() {},
    removeEventListener() {}
  };
  doc.defaultView = global;
  const reports: unknown[] = [];
  global.parent = { ...global, postMessage(message) { reports.push(message); } };
  if (docKey) {
    const meta = doc.doc.createElement("meta");
    meta.setAttribute("name", "wb-doc-key");
    meta.content = docKey;
    doc.doc.documentElement.appendChild(meta);
  }
  const replacements: Record<string, unknown> = {
    DOMParser: class {
      parseFromString(html: string) {
        const parsed = new MountDoc();
        parseHtml(parsed.body, html);
        return parsed.doc;
      }
    },
    ResizeObserver: undefined,
    IntersectionObserver: undefined
  };
  const originals = Object.keys(replacements).map(key => [key, Object.getOwnPropertyDescriptor(globalThis, key)] as const);
  for (const [key, value] of Object.entries(replacements)) {
    Object.defineProperty(globalThis, key, { configurable: true, writable: true, value });
  }
  t.after(async () => {
    for (const view of views) { await view.ready.catch(() => {}); view.destroy(); }
    for (const [key, descriptor] of originals) {
      if (descriptor) Object.defineProperty(globalThis, key, descriptor);
      else Reflect.deleteProperty(globalThis, key);
    }
  });
  let lastTarget: TestElement | null = null;
  function mount(raw: string) {
    const target = doc.body.appendChild(doc.createElement("div"));
    lastTarget = target;
    const view = createView(raw, target.dom);
    assert.ok(view);
    views.push(view);
    return { target, view, root: view.el as unknown as TestElement };
  }
  return { doc, global, reports, mount, lastTarget: () => lastTarget };
}

const CARD_WITH_CHART =
  '<ws:view><v:card title="Service Health"><p>Latency summary</p>' +
  '<v:chart title="Latency">{"mark":"bar"}</v:chart>' +
  '<v:badge tone="green">Live</v:badge></v:card></ws:view>';

test("absent __wbVegaLite renders missing-renderer error card and keeps sibling card content", async t => {
  const f = fixture(t, "entry:e7");
  const { root, view } = f.mount(CARD_WITH_CHART);
  await view.ready;

  const cardBody = root.querySelector(".wsv-card-body")!;
  assert.ok(cardBody);
  assert.equal(root.querySelector(".wsv-card-title")!.textContent, "Service Health");
  assert.equal(cardBody.querySelector("p")!.textContent, "Latency summary");
  assert.equal(cardBody.querySelector(".wsv-badge")!.textContent, "Live");

  const errCard = cardBody.querySelector(".wsv-chart-err")!;
  assert.ok(errCard);
  assert.equal(errCard.querySelector(".wsv-chart-err-title")!.textContent, "Chart unavailable: Latency");
  assert.equal(errCard.querySelector(".wsv-chart-err-reason")!.textContent, "chart renderer is not loaded");
  assert.deepEqual(f.reports, [
    { wbDoc: "render-error", docKey: "entry:e7", kind: "chart", view: 1, chart: 1, error: "chart renderer is not loaded" }
  ]);
  assert.equal(errCard.querySelector("code")!.textContent, '{"mark":"bar"}');
});

test("throwing mountChart renders error card, preserves siblings, and never escapes createView", async t => {
  const f = fixture(t);
  f.global.__wbVegaLite = {
    mountChart() { throw new Error("bridge exploded\nstack detail"); }
  } as unknown as VegaLiteBridge;

  const { root, view } = f.mount(CARD_WITH_CHART);
  await view.ready;

  const cardBody = root.querySelector(".wsv-card-body")!;
  assert.equal(cardBody.querySelector("p")!.textContent, "Latency summary");
  assert.equal(cardBody.querySelector(".wsv-badge")!.textContent, "Live");

  const errCard = cardBody.querySelector(".wsv-chart-err")!;
  assert.ok(errCard);
  assert.equal(errCard.querySelector(".wsv-chart-err-title")!.textContent, "Chart unavailable: Latency");
  assert.equal(errCard.querySelector(".wsv-chart-err-reason")!.textContent, "render failed: bridge exploded");
  assert.deepEqual(f.reports, [], "unkeyed frames keep the error local");
  assert.equal(errCard.querySelector("code")!.textContent, '{"mark":"bar"}');
});

test("a bridge reporting then throwing sends one sanitized error per chart and view", async t => {
  const f = fixture(t, "entry:e8");
  f.global.__wbVegaLite = {
    mountChart(block: ChartBlockSpec, deps: ChartMountDeps) {
      deps.onError?.("Invalid spec " + block.source + "\nstack detail");
      throw new Error("bridge exploded");
    }
  } as unknown as VegaLiteBridge;
  const first = f.mount('<ws:view><v:chart>{"x":1}</v:chart><v:chart>{"x":2}</v:chart></ws:view>');
  const second = f.mount(CARD_WITH_CHART);
  await Promise.all([first.view.ready, second.view.ready]);
  assert.equal(first.root.querySelectorAll(".wsv-chart-err").length, 2);
  const report = { wbDoc: "render-error", docKey: "entry:e8", kind: "chart", error: "Invalid spec" };
  assert.deepEqual(f.reports, [
    { ...report, view: 1, chart: 1 },
    { ...report, view: 1, chart: 2 },
    { ...report, view: 2, chart: 1 }
  ]);
});

test("recording mountChart stub verifies post-insert render, refreshTheme forwarding, and destroy cleanup", async t => {
  const f = fixture(t);
  const calls: string[] = [];
  const receivedBlocks: ChartBlockSpec[] = [];
  const chartEl = f.doc.createElement("div");
  chartEl.className = "wsv-chart-shell";
  let mountedAtMountChart = false;
  let mountedAtRender = false;

  const controller: ChartController = {
    el: chartEl.dom,
    render() {
      calls.push("render");
      const target = f.lastTarget();
      mountedAtRender = !!target && target.contains(chartEl) && f.doc.body.contains(chartEl);
    },
    refreshTheme() { calls.push("refreshTheme"); },
    destroy() { calls.push("destroy"); }
  };

  f.global.__wbVegaLite = {
    mountChart(block: ChartBlockSpec, deps: ChartMountDeps) {
      calls.push("mountChart");
      receivedBlocks.push(block);
      assert.equal(deps.doc, f.doc.doc);
      assert.equal(deps.global, f.global);
      mountedAtMountChart = f.doc.body.contains(chartEl);
      return controller;
    }
  } as unknown as VegaLiteBridge;

  const { root, view } = f.mount(CARD_WITH_CHART);
  await view.ready;

  assert.equal(mountedAtMountChart, false, "chart is built before mountTarget insertion");
  assert.equal(mountedAtRender, true, "compiler calls render() after inserting viewEl into mountTarget");
  assert.deepEqual(calls, ["mountChart", "render"]);
  assert.equal(receivedBlocks.length, 1);
  assert.equal(receivedBlocks[0]!.attrs.title, "Latency");
  assert.equal(receivedBlocks[0]!.source, '{"mark":"bar"}');
  assert.deepEqual(view.charts, [controller]);
  assert.equal(root.querySelector(".wsv-card-body")!.querySelector("p")!.textContent, "Latency summary");

  await refreshTheme();
  assert.deepEqual(calls, ["mountChart", "render", "refreshTheme"]);

  view.destroy();
  assert.deepEqual(calls, ["mountChart", "render", "refreshTheme", "destroy"]);

  await refreshTheme();
  assert.deepEqual(calls, ["mountChart", "render", "refreshTheme", "destroy"], "destroy unregisters theme refresh");
});

test("index-less unclosed v:chart passes element textContent as block source", async t => {
  const f = fixture(t);
  const spec = '{"mark":"bar","data":{"values":[{"a":"x","b":1}]}}';
  const rawDsl = `<ws:view><v:card title="Report"><p>Before chart</p><v:chart title="Unclosed">${spec}</v:card></ws:view>`;
  const receivedBlocks: ChartBlockSpec[] = [];
  const chartEl = f.doc.createElement("div");
  chartEl.className = "wsv-chart-shell";

  f.global.__wbVegaLite = {
    mountChart(block: ChartBlockSpec) {
      receivedBlocks.push(block);
      return { el: chartEl.dom, render() {}, refreshTheme() {}, destroy() {} };
    }
  } as unknown as VegaLiteBridge;

  const { root, view } = f.mount(rawDsl);
  await view.ready;

  assert.equal(receivedBlocks.length, 1);
  assert.equal(receivedBlocks[0]!.attrs.title, "Unclosed");
  assert.equal(receivedBlocks[0]!.source, spec);
  assert.equal(root.querySelector(".wsv-card-body")!.querySelector("p")!.textContent, "Before chart");
});
