import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import test from "node:test";
import vm from "node:vm";
import { labelDrag, labelViolationText } from "./rail-label-drag.ts";
import { labelViolation } from "./rail-label-folders.ts";

type Ctx = Record<string, any>;
type Locale = Record<string, string>;

const { readAssetSource } = createRequire(import.meta.url)(
  "../../../internal/wsdashboard/testdata/asset-source.cjs",
) as { readAssetSource(pkg: string, name: string): string };
const read = (path: string): string => readFileSync(new URL(path, import.meta.url), "utf8");
const asset = (name: string): string => readAssetSource("wsdashboard", name);
const locale = (name: string): Locale => JSON.parse(read("../../../internal/wsi18n/tables/" + name + ".json")) as Locale;

function translate(name = "en"): (key: string, ...args: unknown[]) => string {
  const table = locale(name);
  return (key, ...args) => {
    const raw = Object.prototype.hasOwnProperty.call(table, key) ? table[key]! : key;
    return raw.replace(/\{(\d+)\}/g, (_, index: string) => String(args[Number(index)] ?? ""));
  };
}

function productionFunction(source: string, name: string): string {
  const start = source.indexOf("  function " + name + "(");
  assert.ok(start >= 0, name);
  const lineEnd = source.indexOf("\n", start);
  const line = source.slice(start, lineEnd < 0 ? undefined : lineEnd);
  let depth = 0, quote = "", escaped = false, opened = false;
  for (let i = 0; i < line.length; i++) {
    const ch = line[i]!;
    if (quote) {
      if (escaped) escaped = false;
      else if (ch === "\\") escaped = true;
      else if (ch === quote) quote = "";
      continue;
    }
    if (ch === '"' || ch === "'" || ch === "`") { quote = ch; continue; }
    if (ch === "{") { depth++; opened = true; }
    else if (ch === "}") {
      depth--;
      if (opened && depth === 0) return line.slice(0, i + 1);
    }
  }
  const end = source.indexOf("\n  }\n", start);
  assert.ok(end > start, name + " closing brace");
  return source.slice(start, end + 4);
}

function layoutRefusalSource(): string {
  const source = asset("rail.js");
  const start = source.indexOf("  var LAYOUT_REFUSALS = {");
  const end = source.indexOf("\n  };\n", start);
  assert.ok(start >= 0 && end > start, "LAYOUT_REFUSALS");
  return source.slice(start, end + 6) + "\n" + productionFunction(source, "layoutRefusal");
}

class FakeElement {
  tag: string;
  children: FakeElement[] = [];
  parentNode: FakeElement | null = null;
  attrs = new Map<string, string>();
  hidden = false;
  textContent = "";
  value = "";
  type = "";
  placeholder = "";
  spellcheck = false;
  composing = false;
  saving = false;
  ending = false;
  ownerDocument: any = null;
  dataset: Record<string, string> = {};
  private classes = new Set<string>();
  private listeners = new Map<string, Array<(event: any) => void>>();
  style: Record<string, any> = {
    setProperty: (name: string, value: string) => { this.style[name] = value; },
    getPropertyValue: (name: string) => String(this.style[name] ?? ""),
  };
  classList = {
    add: (...names: string[]) => { for (const n of names) this.classes.add(n); },
    remove: (...names: string[]) => { for (const n of names) this.classes.delete(n); },
    contains: (name: string) => this.classes.has(name),
    toggle: (name: string, force?: boolean) => {
      const want = force === undefined ? !this.classes.has(name) : force;
      if (want) this.classes.add(name); else this.classes.delete(name);
      return want;
    },
  };

  constructor(tag: string, className = "", attrs: Record<string, string> = {}) {
    this.tag = tag;
    this.className = className;
    for (const [key, value] of Object.entries(attrs)) this.setAttribute(key, value);
  }
  get className(): string { return [...this.classes].join(" "); }
  set className(value: string) { this.classes = new Set(value.split(/\s+/).filter(Boolean)); }
  get nextSibling(): FakeElement | null {
    const siblings = this.parentNode?.children;
    return siblings ? siblings[siblings.indexOf(this) + 1] ?? null : null;
  }
  get nextElementSibling(): FakeElement | null { return this.nextSibling; }
  get firstElementChild(): FakeElement | null { return this.children[0] ?? null; }
  get isConnected(): boolean {
    for (let node: FakeElement | null = this; node; node = node.parentNode) {
      if (node.tag === "body") return true;
    }
    return false;
  }
  getAttribute(key: string): string | null { return this.attrs.get(key) ?? null; }
  setAttribute(key: string, value: string): void { this.attrs.set(key, String(value)); }
  removeAttribute(key: string): void { this.attrs.delete(key); }
  hasAttribute(key: string): boolean { return this.attrs.has(key); }
  appendChild(child: FakeElement): FakeElement {
    if (child.parentNode) child.parentNode.removeChild(child);
    child.parentNode = this;
    this.children.push(child);
    return child;
  }
  insertBefore(child: FakeElement, ref: FakeElement | null): FakeElement {
    if (child.parentNode) child.parentNode.removeChild(child);
    const index = ref ? this.children.indexOf(ref) : -1;
    child.parentNode = this;
    if (index < 0) this.children.push(child); else this.children.splice(index, 0, child);
    return child;
  }
  removeChild(child: FakeElement): FakeElement {
    const index = this.children.indexOf(child);
    if (index < 0) throw new Error("removeChild: not a child");
    this.children.splice(index, 1);
    child.parentNode = null;
    return child;
  }
  remove(): void { if (this.parentNode) this.parentNode.removeChild(this); }
  matches(selector: string): boolean {
    return selector.split(",").some((part) => {
      const text = part.trim();
      const attr = /\[([\w-]+)(?:="([^"]*)")?\]/.exec(text);
      if (attr && (!this.hasAttribute(attr[1]!) || (attr[2] !== undefined && this.getAttribute(attr[1]!) !== attr[2]))) return false;
      const base = text.replace(/\[[^\]]*\]/g, "").replace(/#[\w-]+/g, "").replace(/^[a-zA-Z][\w-]*/, (tag) => {
        if (tag.toUpperCase() !== this.tag.toUpperCase()) return "\0";
        return "";
      }).replace(/:[^ ]+/g, "");
      if (base.includes("\0")) return false;
      for (const match of base.matchAll(/\.([\w-]+)/g)) if (!this.classes.has(match[1]!)) return false;
      return true;
    });
  }
  closest(selector: string): FakeElement | null {
    for (let node: FakeElement | null = this; node; node = node.parentNode) {
      if (node.matches(selector)) return node;
    }
    return null;
  }
  contains(node: FakeElement | null): boolean {
    for (let current = node; current; current = current.parentNode) if (current === this) return true;
    return false;
  }
  querySelectorAll(selector: string): FakeElement[] {
    const out: FakeElement[] = [];
    const walk = (node: FakeElement): void => {
      for (const child of node.children) {
        if (child.matches(selector)) out.push(child);
        walk(child);
      }
    };
    walk(this);
    return out;
  }
  querySelector(selector: string): FakeElement | null { return this.querySelectorAll(selector)[0] ?? null; }
  addEventListener(type: string, listener: (event: any) => void): void {
    const list = this.listeners.get(type) ?? [];
    list.push(listener);
    this.listeners.set(type, list);
  }
  fire(type: string, props: Record<string, any> = {}): any {
    const event: Record<string, any> = {
      type, target: this, defaultPrevented: false,
      preventDefault() { this.defaultPrevented = true; },
      stopPropagation() {},
      ...props,
    };
    for (const listener of this.listeners.get(type) ?? []) listener(event);
    return event;
  }
  focus(): void {}
  select(): void {}
  getBoundingClientRect() { return { left: 0, top: 0, right: 200, bottom: 300, width: 200, height: 300 }; }
}

function makeDocument() {
  const body = new FakeElement("body");
  const doc: any = {
    body, activeElement: null, hidden: false, defaultView: null,
    createElement: (tag: string) => {
      const el = new FakeElement(tag);
      el.ownerDocument = doc;
      return el;
    },
    addEventListener() {},
  };
  body.ownerDocument = doc;
  return { doc, body };
}

function feedbackWorld() {
  const { doc, body } = makeDocument();
  const root = new FakeElement("div", "dashboard");
  const railEl = new FakeElement("div", "rail");
  const list = new FakeElement("div", "rlist");
  const toasts: string[] = [];
  const layouts: unknown[][] = [];
  const t = translate("en");
  const ctx: Ctx = {
    window: {}, doc, root, railEl, rliveEl: new FakeElement("div", "rlive"),
    wsT: t, toast: (message: string) => toasts.push(message),
    railSaving: 0, railEditing: () => false,
    railName: (row: FakeElement) => row.querySelector(".rid")?.textContent || row.getAttribute("data-rid") || "",
    $: (id: string) => id === "rlist" ? list : id === "rail" ? railEl : null,
    q: (selector: string, node: FakeElement) => node.querySelectorAll(selector),
    layoutSave: (...args: unknown[]) => layouts.push(args),
    rdHintEl: null, rdHintDrno: false, rdHintMig: false, rdHintText: "", rdHintLife: "",
  };
  vm.createContext(ctx);
  const interactions = asset("dashboard-rail-interactions.js");
  const rail = asset("dashboard-rail.js");
  vm.runInContext([
    layoutRefusalSource(),
    productionFunction(interactions, "rdHintShow"),
    productionFunction(interactions, "rdHint"),
    productionFunction(interactions, "rdFeedback"),
    productionFunction(interactions, "rdBusy"),
    productionFunction(interactions, "railMove"),
    productionFunction(interactions, "rdDrop"),
    productionFunction(rail, "railSay"),
  ].join("\n"), ctx);
  ctx.WsRail = { layoutRefusal: ctx.layoutRefusal, moveRow: () => undefined, refind: () => null };
  return { ctx, body, root, toasts, layouts, t };
}

const plannerRefusals = [
  "missing-source", "not-detached", "root-position-required", "hidden-target",
  "missing-folder", "missing-reference", "unrepresentable", "edge", "folder-path", "label",
] as const;

test("every planner refusal maps through the real layoutRefusal bridge to localized UI text", () => {
  const ctx: Ctx = {};
  vm.createContext(ctx);
  vm.runInContext(layoutRefusalSource(), ctx);
  const layoutRefusal = ctx.layoutRefusal as (reason: string) => string;
  const t = translate("en");
  const level = t(layoutRefusal("level"));
  const invalid = t(layoutRefusal("invalid"));
  assert.equal(layoutRefusal("level"), "js.rail.layout.level");
  assert.equal(layoutRefusal("control"), "js.rail.drag.control");
  assert.equal(layoutRefusal("child_life"), "js.rail.drag.child");
  assert.equal(layoutRefusal("hosted"), "js.rail.drag.hosted");
  assert.equal(layoutRefusal("blocked"), "js.rail.drag.blocked");
  assert.equal(layoutRefusal("shuffle"), "js.rail.layout.invalid");
  assert.equal(layoutRefusal(undefined as unknown as string), "js.rail.layout.invalid");
  for (const reason of plannerRefusals) {
    const key = layoutRefusal(reason);
    assert.equal(key, "js.rail.layout." + reason, reason);
    const text = t(key);
    assert.notEqual(text, key, reason + " must not expose its raw key");
    assert.notEqual(text, level, reason + " must not collapse to level");
    assert.notEqual(text, invalid, reason + " must not collapse to invalid");
    assert.ok(text.length > 0, reason);
    for (const name of ["de", "en", "es", "fr", "it", "ja", "ko", "pt-BR", "ru", "zh-Hans", "zh-Hant"]) {
      const localized = translate(name)(key);
      assert.notEqual(localized, key, name + " " + reason);
      assert.ok(localized.length > 0, name + " " + reason);
    }
  }
});

test("hover, keyboard and noop feedback show the exact localized reason instead of silence", () => {
  const { ctx, body, root, toasts, layouts, t } = feedbackWorld();
  const item = new FakeElement("div", "rs", { "data-rid": "row" });
  const name = new FakeElement("span", "rid");
  name.textContent = "Row Name";
  item.appendChild(name);

  const hint = () => body.querySelector(".drhint");
  for (const reason of plannerRefusals) {
    ctx.rdHint(reason, 10, 20);
    assert.ok(hint(), "hint element created");
    assert.equal(hint()!.textContent, t("js.rail.layout." + reason), reason);
    assert.equal(hint()!.hidden, false, reason);
    assert.equal(root.classList.contains("drno"), true, reason);
  }
  ctx.rdHint("", 10, 20);
  assert.equal(hint()!.hidden, true);
  assert.equal(root.classList.contains("drno"), false);

  const preview = t("js.rail.drag.preview", "f", "f/leaf");
  assert.equal(ctx.rdFeedback(item, { preview: (tr: any) => tr("js.rail.drag.preview", "f", "f/leaf") }), preview);
  for (const reason of plannerRefusals) {
    const localized = t("js.rail.layout." + reason);
    assert.equal(ctx.rdFeedback(item, { refusal: reason }), localized);
    assert.equal(ctx.rdFeedback(item, { preview: (tr: any) => tr("js.rail.drag.preview", "f", "f/leaf"), refusal: reason }),
      preview + "\n" + localized);
  }
  assert.equal(ctx.rdFeedback(item, { noop: true }), t("js.rail.drag.unchanged", "Row Name"));

  for (const reason of plannerRefusals) {
    toasts.length = 0;
    ctx.rliveEl.textContent = "";
    ctx.railMove(item, { refusal: reason });
    const localized = t("js.rail.layout." + reason);
    assert.deepEqual(toasts, [localized], reason);
    assert.equal(ctx.rliveEl.textContent, localized, reason);
    assert.equal(layouts.length, 0, reason);
  }
  toasts.length = 0;
  ctx.railMove(item, { refusal: "edge", noop: true });
  assert.deepEqual(toasts, [t("js.rail.layout.edge")], "edge wins over its noop flag");
  toasts.length = 0;
  ctx.railMove(item, { noop: true });
  assert.deepEqual(toasts, [t("js.rail.drag.unchanged", "Row Name")]);
  assert.equal(ctx.rliveEl.textContent, t("js.rail.drag.unchanged", "Row Name"));
  toasts.length = 0;
  ctx.railSaving = 1;
  ctx.railMove(item, { noop: true });
  assert.deepEqual(toasts, [t("js.rail.drag.pending", "Row Name")]);
  ctx.railSaving = 0;
  ctx.railEditing = () => true;
  ctx.railMove(item, { noop: true });
  assert.deepEqual(toasts, [t("js.rail.drag.pending", "Row Name"), t("js.rail.drag.editing")]);
  ctx.railEditing = () => false;

  for (const reason of plannerRefusals) {
    toasts.length = 0;
    ctx.rliveEl.textContent = "";
    ctx.rdDrop(item, { refusal: reason });
    const localized = t("js.rail.layout." + reason);
    assert.deepEqual(toasts, [localized], reason);
    assert.equal(ctx.rliveEl.textContent, localized, reason);
    assert.equal(layouts.length, 0, reason);
  }
  toasts.length = 0;
  ctx.rliveEl.textContent = "";
  ctx.rdDrop(item, { noop: true });
  assert.deepEqual(toasts, [t("js.rail.drag.unchanged", "Row Name")]);
  assert.equal(ctx.rliveEl.textContent, t("js.rail.drag.unchanged", "Row Name"));
  assert.equal(layouts.length, 0);
});

function ownershipDrag() {
  const { ctx, body, layouts, toasts, t } = feedbackWorld();
  const source = asset("dashboard-rail-interactions.js");
  const start = source.indexOf("  var RD_SLOP");
  const end = source.indexOf("  if (railEl && WsRail)", start);
  assert.ok(start >= 0 && end > start);
  vm.runInContext(asset("rail.js") + "\n" + source.slice(start, end), ctx);
  ctx.WsRail = ctx.window.WsRail;
  ctx.window.WsLabelFolders = { drag: labelDrag, prepareMove() {} };
  ctx.railMarks = ctx.railRelease = ctx.clearTimeout = () => {};
  ctx.setTimeout = (callback: () => void) => callback;
  const labels: unknown[] = [];
  ctx.railLabelDrop = (...args: unknown[]) => labels.push(args);

  const add = (parent: FakeElement, cls: string, attrs: Record<string, string> = {}) =>
    parent.appendChild(new FakeElement("div", cls, attrs));
  const ws = add(add(body.appendChild(ctx.railEl), "rws", { "data-ws": "ws" }), "wsbody");
  const rows = add(add(ws, "rwt", { "data-g": "A" }), "rsessions");
  const p = add(rows, "rs", { "data-rid": "p", "data-kids": "1" });
  const kids = add(rows, "rkids", { "data-parent": "p" });
  const k1 = add(kids, "rs", { "data-rid": "k1", "data-g": "A" });
  const k2 = add(kids, "rs", { "data-rid": "k2", "data-g": "B" });
  const q = add(rows, "rs", { "data-rid": "q" });
  const header = add(add(ws, "rwt", { "data-g": "B" }), "wthd");
  assert.equal(ctx.WsRail.homeRows(k2), null);

  function hover(item: FakeElement, target: FakeElement, y: number) {
    ctx.doc.elementFromPoint = () => target;
    ctx.rdrag = { item, on: true, id: 1 };
    ctx.rdOver(100, y);
    assert.equal(ctx.rdrag.labels, null);
  }
  function drop() {
    ctx.rdEnd({ type: "pointerup", pointerId: 1 });
    assert.deepEqual(labels, []);
    return layouts.map(([op]) => structuredClone(op));
  }
  return { ctx, hover, drop, toasts, t, p, k1, k2, q, header };
}

test("a child without a home list can reorder siblings and dwell to attach without label writes", () => {
  const move = ownershipDrag();
  move.hover(move.k2, move.k1, 60);
  assert.deepEqual(move.drop(), [{ op: "move", rid: "k2", before: "k1" }]);

  const attach = ownershipDrag();
  attach.hover(attach.k2, attach.q, 150);
  assert.equal(attach.ctx.rdrag.noop, true, "a pass alone cannot attach");
  attach.ctx.rdrag.dwellTimer();
  assert.deepEqual(attach.drop(), [{ op: "attach", rid: "k2", parent: "q" }]);
});

test("missing label plans visibly refuse root, detach and top-level placement without writes", () => {
  for (const [item, target, key] of [
    ["k2", "header", "js.rail.layout.hidden-target"],
    ["k2", "k1", "js.rail.drag.unchanged"],
    ["k2", "p", "js.rail.layout.group"],
    ["k1", "q", "js.rail.layout.hidden-target"],
    ["p", "q", "js.rail.layout.hidden-target"],
  ] as const) {
    const h = ownershipDrag();
    // Force a missing planner even for same-group row edges accepted by dropZone.
    if (item !== "k2") h.ctx.window.WsLabelFolders.drag = () => undefined;
    h.hover(h[item], h[target], 240);
    const reason = h.t(key, item);
    assert.equal(h.ctx.rdHintEl.hidden, false);
    assert.equal(h.ctx.rdHintEl.textContent, reason);
    assert.deepEqual(h.drop(), []);
    assert.deepEqual(h.toasts, [reason]);
  }
});

test("label validation keeps slash paths verbatim, reports localized rules, and frames use the parent bridge", () => {
  const { doc } = makeDocument();
  const parent = makeDocument();
  const parentDoc = parent.doc as any;
  const root = new FakeElement("div", "dashboard", { "data-rid": "sess" });
  const sn = new FakeElement("span", "sname", { "data-label": "current", "data-max": "64" });
  const nm = new FakeElement("button", "snm", { "data-mailbox-open": '<mailbox id="id:sess" dir="/p"' });
  nm.textContent = "current";
  const pen = new FakeElement("button", "sren", { "aria-label": "Rename" });
  sn.appendChild(nm);
  sn.appendChild(pen);

  const parentRow = new FakeElement("div", "rs", { "data-rid": "sess" });
  let childBox: FakeElement | null = null;
  parentRow.closest = (selector: string) => selector === ".rkids" ? childBox : null;
  const parentDocQueries: string[] = [];
  parentDoc.querySelector = (selector: string) => {
    parentDocQueries.push(selector);
    return selector.includes('data-rid="sess"') ? parentRow : null;
  };
  const violationCalls: unknown[][] = [];
  const saved: unknown[][] = [];
  const parentView = {
    WsLabelFolders: {
      labelViolation: (value: string, child: boolean, max: number) => {
        violationCalls.push([value, child, max]);
        return labelViolation(value, child, max);
      },
      labelViolationText,
    },
    WsRail: { setLabel: (row: FakeElement, label: string) => saved.push([row, label]) },
  };
  parentDoc.defaultView = parentView;

  const toasts: string[] = [];
  const posts: Array<{ route: string; body: any; done: Function }> = [];
  const swaps: unknown[] = [];
  const childBridge = {
    labelViolation: () => { throw new Error("framed head must use the parent bridge"); },
    labelViolationText: () => { throw new Error("framed head must use the parent bridge"); },
  };
  const t = translate("en");
  const ctx: Ctx = {
    window: { WsLabelFolders: childBridge }, doc, root, framed: true,
    shParentDoc: () => parentDoc, CSS: { escape: (value: string) => value },
    headHeld: null, swap: (...args: unknown[]) => swaps.push(args),
    toast: (message: string) => toasts.push(message), wsT: t,
    post: (route: string, body: any, done: Function) => posts.push({ route, body, done }),
    railSetLabel: () => { throw new Error("framed head must use the parent setLabel"); },
  };
  vm.createContext(ctx);
  const actions = asset("dashboard-actions.js");
  vm.runInContext([
    "labelClean", "labelHead", "labelShow", "labelCopy", "labelStart", "labelKey", "labelSave", "labelEnd",
  ].map((name) => productionFunction(actions, name)).join("\n"), ctx);

  assert.equal(ctx.labelClean("  plain  "), "plain");
  assert.equal(ctx.labelClean("  a/b  "), "  a/b  ", "slash paths reach validation verbatim");
  const long = "😀".repeat(70);
  assert.equal(ctx.labelClean(long), long, "labelClean never truncates");

  const ed = ctx.labelHead(sn);
  assert.equal(ed.host, parentDoc);
  assert.equal(ed.max, 64);
  assert.equal(ed.child(), null);
  ctx.labelStart(ed);
  const inp = ed.inp as FakeElement;
  assert.equal(inp.value, "current");
  assert.equal(inp.getAttribute("aria-label"), "Rename");

  const type = (value: string) => {
    inp.value = value;
    inp.fire("input");
  };
  const expectRule = (value: string, rule: string, expected: string, child = false) => {
    toasts.length = 0;
    type(value);
    assert.equal(toasts.length, 1, rule);
    assert.equal(toasts[0], expected, rule);
    assert.equal(toasts[0]!.startsWith("js."), false, rule + " must not expose a raw key");
    assert.equal(inp.getAttribute("aria-invalid"), "true", rule);
    assert.equal(violationCalls.at(-1)![1], child, rule + " child flag");
    assert.equal(inp.value, value, rule + " must not truncate the input");
  };

  expectRule("  a/b  ", "padded-segment", t("js.label.padded-segment"));
  toasts.length = 0;
  type("a/b");
  assert.equal(toasts.length, 0);
  assert.equal(inp.getAttribute("aria-invalid"), "false");
  expectRule("a".repeat(65), "too-long", t("js.label.too-long", 65, 64));
  // The same rule repeating while typing does not spam toasts; another violation does.
  toasts.length = 0;
  type("a".repeat(65));
  assert.equal(toasts.length, 0);
  type("a/b");
  assert.equal(inp.getAttribute("aria-invalid"), "false");
  expectRule("😀".repeat(65), "too-long", t("js.label.too-long", 65, 64));
  expectRule('bad"name', "quote", t("js.session.label.no_double_quotes"));
  expectRule("a//b", "empty-segment", t("js.label.empty-segment"));
  expectRule("a\u0001b", "malformed", t("js.label.malformed"));

  childBox = new FakeElement("div", "rkids", { "data-parent": "parent" });
  expectRule("a/b", "child-slash", t("js.label.child-slash"), true);
  childBox = null;
  ctx.labelEnd(ed);

  // The unchanged legacy child slash is a no-op rather than a new violation.
  sn.setAttribute("data-label", "legacy/slash");
  const unchanged = ctx.labelHead(sn);
  ctx.labelStart(unchanged);
  const legacyInput = unchanged.inp as FakeElement;
  violationCalls.length = 0;
  toasts.length = 0;
  childBox = new FakeElement("div", "rkids", { "data-parent": "parent" });
  legacyInput.value = "legacy/slash";
  legacyInput.fire("input");
  assert.deepEqual(violationCalls, []);
  assert.equal(toasts.length, 0);
  legacyInput.fire("keydown", { key: "Enter" });
  assert.equal(posts.length, 0);
  assert.equal(unchanged.inp, null);
  childBox = null;

  // Saving a valid slash label posts the exact verbatim path through the parent bridge.
  sn.setAttribute("data-label", "old");
  const saveEd = ctx.labelHead(sn);
  ctx.labelStart(saveEd);
  const saveInput = saveEd.inp as FakeElement;
  saveInput.value = "a/b";
  saveInput.fire("input");
  saveInput.fire("keydown", { key: "Enter" });
  assert.equal(posts.length, 1);
  assert.equal(posts[0]!.route, "label");
  assert.equal(posts[0]!.body.label, "a/b");
  posts[0]!.done(true, { label: "a/b" });
  assert.deepEqual(saved, [[parentRow, "a/b"]]);
  assert.equal(parentDocQueries.length > 0, true);

  // Missing bridge reports the localized loading retry rather than a raw key.
  parentView.WsLabelFolders = undefined as any;
  const noBridgeEd = ctx.labelHead(sn);
  ctx.labelStart(noBridgeEd);
  const noBridgeInput = noBridgeEd.inp as FakeElement;
  toasts.length = 0;
  noBridgeInput.value = "next";
  noBridgeInput.fire("input");
  assert.equal(toasts.length, 1);
  assert.equal(toasts[0]!.startsWith("js."), false);
  assert.equal(toasts[0], t("js.rail.layout.retry"));
});

function lifeWorld() {
  const { doc } = makeDocument();
  const root = new FakeElement("div", "dashboard", { "data-can-control": "1" });
  const t = translate("en");
  const toasts: string[] = [];
  const posts: Array<{ route: string; body: any; timeout: number; done: Function }> = [];
  const fetchCalls: Array<{ url: string; body: any }> = [];
  const responses: Array<{ status: number; body: any } | Error> = [];
  const releases: number[] = [];
  const clears: string[] = [];
  const waiters: Array<() => void> = [];
  const ctx: Ctx = {
    window: { fetch() {} }, doc, root,
    railSaving: 0, railMinGen: 0,
    lifeBusy: {}, leadActions: new Set<string>(), archBusy: "", closeArchiveBusy: "",
    subagentClosing: {}, stopBusy: "", lead: { st: null }, rid: "", leadEpoch: 0,
    hostedPage: false, handedPage: false, leadFetch: () => 0, leadDraw: () => 0,
    rp: { kind: "", ws: "", P: null }, syncArchiveControls: () => 0,
    clearRailClosed: (id: string) => clears.push(id),
    railRelease: () => { releases.push(1); for (const wake of waiters.splice(0)) wake(); },
    toast: (message: string) => toasts.push(message), wsT: t,
    railPost: (route: string, body: any, done: Function, timeout: number) => posts.push({ route, body, timeout, done }),
    fetch: (url: string, options: any) => {
      fetchCalls.push({ url, body: JSON.parse(options.body) });
      const next = responses.shift();
      assert.ok(next, "unexpected layout fetch");
      if (next instanceof Error) return Promise.reject(next);
      return Promise.resolve({ status: next.status, text: () => Promise.resolve(JSON.stringify(next.body)) });
    },
    setTimeout: () => 1, clearTimeout: () => {}, AbortController: undefined,
    LAYOUT_WAIT: 15000,
  };
  vm.createContext(ctx);
  const rail = asset("dashboard-rail.js");
  const interactions = asset("dashboard-rail-interactions.js");
  const popover = asset("dashboard-rail-popover-actions.js");
  const lead = asset("dashboard-lead-permissions.js");
  vm.runInContext([
    layoutRefusalSource(),
    productionFunction(rail, "layoutPost"),
    productionFunction(rail, "layoutSave"),
    productionFunction(lead, "leadErr"),
    productionFunction(popover, "archErr"),
    productionFunction(interactions, "lifeErr"),
    productionFunction(interactions, "railLifeBusy"),
    productionFunction(interactions, "railExecLife"),
    productionFunction(popover, "railToggleArchive"),
  ].join("\n"), ctx);
  ctx.WsRail = {
    layoutRefusal: ctx.layoutRefusal,
    lifecycleDrop: () => ({
      action: "unarchive", rid: "rest", url: "/agents/rest/unhide", body: {},
      targetSection: "active", restore: { op: { op: "move", rid: "rest", before: "A" } },
    }),
  };
  const waitRelease = () => new Promise<void>((resolve) => waiters.push(resolve));
  return { ctx, root, t, toasts, posts, fetchCalls, responses, releases, clears, waitRelease };
}

const restorePlan = () => ({
  action: "reopen-active", rid: "rest", url: "/agents/rest/reopen", body: { hidden: false },
  restore: { op: { op: "move", rid: "rest", before: "A" } },
});

test("railExecLife with real layoutSave reports restore success plus exact placement failure reason", async () => {
  const h = lifeWorld();
  h.responses.push({ status: 409, body: { applied: false, reason: "unrepresentable" } });
  const wait = h.waitRelease();
  h.ctx.railExecLife(restorePlan(), "Restored Name");
  assert.equal(h.posts.length, 1);
  assert.equal(h.posts[0]!.route, "/agents/rest/reopen");
  assert.deepEqual(h.posts[0]!.body, { hidden: false });
  assert.equal(h.posts[0]!.timeout, 0);
  h.posts[0]!.done(200, { id: "rest" }, "");
  await wait;
  const localizedReason = h.t("js.rail.layout.unrepresentable");
  const expected = h.t("js.rail.drag.restore_failed_position", "Restored Name", localizedReason);
  assert.deepEqual(h.toasts, [expected]);
  assert.match(h.toasts[0]!, /Restored/);
  assert.match(h.toasts[0]!, /could not place/);
  assert.ok(h.toasts[0]!.includes(localizedReason));
  assert.equal(h.fetchCalls.length, 1);
  assert.deepEqual(h.fetchCalls[0]!.body, { op: "move", rid: "rest", before: "A" });
  assert.equal(h.ctx.railSaving, 0);
  assert.equal(h.releases.length, 1);
  assert.deepEqual(h.clears, ["rest"]);
  assert.equal(h.ctx.lifeBusy.rest, undefined);
  assert.equal(h.ctx.leadActions.size, 0);
});

test("railExecLife with real layoutSave reports restore success when placement also applies", async () => {
  const h = lifeWorld();
  h.responses.push({ status: 200, body: { applied: true, gen: 7 } });
  const wait = h.waitRelease();
  h.ctx.railExecLife(restorePlan(), "Restored Name");
  h.posts[0]!.done(200, { id: "rest" }, "");
  await wait;
  assert.deepEqual(h.toasts, [h.t("js.rail.reopen.success", "Restored Name")]);
  assert.equal(h.fetchCalls.length, 1);
  assert.equal(h.ctx.railMinGen, 7);
  assert.equal(h.ctx.railSaving, 0);
  assert.equal(h.releases.length, 1);
});

test("railExecLife restore failure reports the error and sends zero layout requests", async () => {
  const h = lifeWorld();
  const wait = h.waitRelease();
  h.ctx.railExecLife(restorePlan(), "Restored Name");
  h.posts[0]!.done(409, {}, "still attached");
  await wait;
  assert.deepEqual(h.toasts, ["still attached"]);
  assert.equal(h.fetchCalls.length, 0, "no placement request after restore failure");
  assert.equal(h.ctx.railSaving, 0);
  assert.equal(h.releases.length, 1);
  assert.deepEqual(h.clears, []);
  assert.equal(h.ctx.lifeBusy.rest, undefined);

  h.toasts.length = 0;
  h.releases.length = 0;
  const waitAgain = h.waitRelease();
  h.ctx.railExecLife(restorePlan(), "Restored Name");
  h.posts[1]!.done(500, {}, "");
  await waitAgain;
  assert.deepEqual(h.toasts, ["HTTP 500"]);
  assert.equal(h.fetchCalls.length, 0);
  assert.equal(h.ctx.railSaving, 0);
});

test("popup button-only restore reports the real outcome and deletes placement intent", async () => {
  const h = lifeWorld();
  const dm = { rid: "rest", section: "arch", hosted: true, child: false };
  h.ctx.railToggleArchive(dm, "Archived Name");
  assert.equal(h.posts.length, 1);
  assert.equal(h.posts[0]!.route, "/agents/rest/unhide");
  assert.deepEqual(h.posts[0]!.body, {});
  assert.equal(h.posts[0]!.timeout, 30000);
  h.posts[0]!.done(200, { id: "rest" }, "");
  assert.deepEqual(h.toasts, [h.t("js.rail.unarchive.success", "Archived Name")]);
  assert.equal(h.fetchCalls.length, 0, "button restore never posts a layout op");
  assert.equal(h.ctx.railSaving, 0);

  h.toasts.length = 0;
  h.ctx.railToggleArchive(dm, "Archived Name");
  h.posts[1]!.done(500, {}, "");
  assert.deepEqual(h.toasts, ["HTTP 500"]);
  assert.equal(h.fetchCalls.length, 0);
  assert.equal(h.ctx.railSaving, 0);
});

test("popup revive buttons report actual takeover/reopen results and popup drags stay excluded", () => {
  function popupWorld() {
    const t = translate("en");
    const toasts: string[] = [];
    const posts: Array<{ route: string; body: any; done: Function }> = [];
    const clears: string[] = [];
    const nav: string[] = [];
    const ctx: Ctx = {
      window: { location: { reload: () => undefined } },
      revBusy: "", rid: "", shell: false,
      railMarks: () => undefined, saveDraft: () => undefined,
      clearRailClosed: (id: string) => clears.push(id),
      toast: (message: string) => toasts.push(message), wsT: t,
      railPost: (route: string, body: any, done: Function) => posts.push({ route, body, done }),
      go: (url: string) => nav.push(url),
      WsRail: {
        reviveRoute: (move: string, id: string) =>
          (move === "takeover" || move === "reopen") && id ? "/agents/" + encodeURIComponent(id) + "/" + move : "",
      },
    };
    vm.createContext(ctx);
    vm.runInContext([
      productionFunction(asset("dashboard-rail-popover-actions.js"), "railRevive"),
      productionFunction(asset("dashboard-lead-permissions.js"), "leadErr"),
    ].join("\n"), ctx);
    return { ctx, t, toasts, posts, clears, nav };
  }
  const button = (id: string, name: string, move: string, disabled = false) => {
    const row = {
      getAttribute: (key: string) => key === "data-rid" ? id : null,
      querySelector: (selector: string) => selector === ".rid" ? { textContent: name } : null,
    };
    return {
      getAttribute: (key: string) => key === "data-revive" ? move : key === "aria-disabled" ? (disabled ? "true" : null) : null,
      closest: (selector: string) => selector === ".rs" ? row : null,
    };
  };

  const takeover = popupWorld();
  takeover.ctx.railRevive(button("lead", "Lead One", "takeover"));
  assert.equal(takeover.posts.length, 1);
  assert.equal(takeover.posts[0]!.route, "/agents/lead/takeover");
  assert.deepEqual(JSON.parse(JSON.stringify(takeover.posts[0]!.body)), {});
  takeover.ctx.railRevive(button("lead", "Lead One", "takeover"));
  assert.equal(takeover.posts.length, 1, "busy revive posts once");
  takeover.posts[0]!.done(200, {}, "");
  assert.deepEqual(takeover.toasts, [takeover.t("js.rail.takeover.success", "Lead One")]);
  assert.deepEqual(takeover.clears, ["lead"]);
  assert.deepEqual(takeover.nav, ["/s/lead"]);
  assert.equal(takeover.ctx.revBusy, "lead");

  const reopen = popupWorld();
  reopen.ctx.railRevive(button("old", "Old One", "reopen"));
  reopen.posts[0]!.done(200, {}, "");
  assert.deepEqual(reopen.toasts, [reopen.t("js.rail.reopen.success", "Old One")]);
  assert.deepEqual(reopen.clears, ["old"]);
  assert.deepEqual(reopen.nav, ["/s/old"]);

  const failed = popupWorld();
  failed.ctx.railRevive(button("old", "Old One", "reopen"));
  failed.posts[0]!.done(500, {}, "route refused");
  assert.deepEqual(failed.toasts, ["route refused"]);
  assert.equal(failed.toasts[0]!.includes("Reopened"), false);
  assert.equal(failed.ctx.revBusy, "");
  assert.deepEqual(failed.nav, []);

  const disabled = popupWorld();
  disabled.ctx.railRevive(button("old", "Old One", "reopen", true));
  assert.equal(disabled.posts.length, 0);

  const dragCtx: Ctx = { rdrag: null };
  vm.createContext(dragCtx);
  vm.runInContext(productionFunction(asset("dashboard-rail-interactions.js"), "rdStart"), dragCtx);
  const popupTarget = {
    closest: (selector: string) => selector === ".rfpop" || selector === ".drgrip" ? { popup: true } : null,
  };
  dragCtx.rdStart({ isPrimary: true, button: 0, pointerType: "mouse", target: popupTarget });
  assert.equal(dragCtx.rdrag, null, "popup-origin drags are rejected");
});
