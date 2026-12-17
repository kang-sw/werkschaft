import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { commitLabelDrop } from "./rail-label-commit.ts";
import { mountLabelFolders } from "./rail-label-view.ts";

type Locale = Record<string, string>;
type Attr = [string, string];

const read = (path: string): string => readFileSync(new URL(path, import.meta.url), "utf8");
const locale = (name = "en"): Locale => JSON.parse(read("../../../internal/wsi18n/tables/" + name + ".json")) as Locale;

function translate(): (key: string, ...args: unknown[]) => string {
  const table = locale();
  return (key, ...args) => {
    const raw = Object.prototype.hasOwnProperty.call(table, key) ? table[key]! : key;
    return raw.replace(/\{(\d+)\}/g, (_, index: string) => String(args[Number(index)] ?? ""));
  };
}

class MiniElement {
  tag: string;
  attrs: Attr[];
  children: MiniElement[] = [];
  parent: MiniElement | null = null;

  constructor(tag: string, attrs: Attr[] = []) {
    this.tag = tag.toLowerCase();
    this.attrs = attrs;
  }

  getAttribute(name: string): string | null {
    for (const [key, value] of this.attrs) if (key === name) return value;
    return null;
  }

  get id(): string { return this.getAttribute("id") || ""; }
  get className(): string { return this.getAttribute("class") || ""; }

  get dataset(): Record<string, string> {
    const data: Record<string, string> = {};
    for (const [key, value] of this.attrs) {
      if (!key.startsWith("data-")) continue;
      data[key.slice(5).replace(/-([a-z])/g, (_, ch: string) => ch.toUpperCase())] = value;
    }
    return data;
  }

  matches(selector: string): boolean {
    return selector.split(",").some(part => {
      const text = part.trim();
      const tag = /^([a-zA-Z][\w-]*)/.exec(text)?.[1];
      if (tag && tag.toLowerCase() !== this.tag) return false;
      for (const match of text.matchAll(/#([\w-]+)/g)) if (this.id !== match[1]) return false;
      for (const match of text.matchAll(/\.([\w-]+)/g)) {
        if (!this.className.split(/\s+/).includes(match[1]!)) return false;
      }
      for (const match of text.matchAll(/\[([\w-]+)(?:="([^"]*)")?\]/g)) {
        const value = this.getAttribute(match[1]!);
        if (value === null || (match[2] !== undefined && value !== match[2])) return false;
      }
      return true;
    });
  }

  closest(selector: string): MiniElement | null {
    for (let node: MiniElement | null = this; node; node = node.parent) {
      if (node.matches(selector)) return node;
    }
    return null;
  }

  querySelectorAll(selector: string): MiniElement[] {
    const out: MiniElement[] = [];
    const walk = (node: MiniElement): void => {
      for (const child of node.children) {
        if (child.matches(selector)) out.push(child);
        walk(child);
      }
    };
    walk(this);
    return out;
  }

  querySelector(selector: string): MiniElement | null {
    return this.querySelectorAll(selector)[0] ?? null;
  }

  get outerHTML(): string {
    const attrs = this.attrs.map(([key, value]) => " " + key + '="' + value + '"').join("");
    return "<" + this.tag + attrs + ">" + this.innerHTML + "</" + this.tag + ">";
  }

  get innerHTML(): string {
    return this.children.map(child => child.outerHTML).join("");
  }
}

function parseMarkup(html: string): MiniElement {
  const root = new MiniElement("document");
  const stack: MiniElement[] = [root];
  const token = /<\/\s*([a-zA-Z0-9-]+)\s*>|<!doctype[^>]*>|<!--[^]*?-->|<([a-zA-Z0-9-]+)([^<>]*?)(\/?)>/gi;
  let match: RegExpExecArray | null;
  while ((match = token.exec(html))) {
    if (match[1]) {
      if (stack.length > 1) stack.pop();
      continue;
    }
    if (!match[2]) continue;
    const attrs: Attr[] = [];
    const attrRe = /([a-zA-Z0-9:-]+)(?:="([^"]*)")?/g;
    let attr: RegExpExecArray | null;
    while ((attr = attrRe.exec(match[3] || ""))) attrs.push([attr[1]!, attr[2] ?? ""]);
    const element = new MiniElement(match[2], attrs);
    const parent = stack[stack.length - 1]!;
    element.parent = parent;
    parent.children.push(element);
    if (!match[4]) stack.push(element);
  }
  return root;
}

class FakeDOMParser {
  parseFromString(html: string, _type: string) {
    const root = parseMarkup(html);
    return {
      querySelector: (selector: string) => root.querySelector(selector),
      querySelectorAll: (selector: string) => root.querySelectorAll(selector),
      getElementById: (id: string) => root.querySelector("#" + id),
    };
  }
}

type FakeGlobals = {
  DOMParser?: unknown;
  CSS?: unknown;
  window?: unknown;
};

function installGlobals(options: { fetch?: (url: string, init: any) => Promise<any> } = {}) {
  const globals = globalThis as unknown as FakeGlobals;
  const saved: FakeGlobals = { DOMParser: globals.DOMParser, CSS: globals.CSS, window: globals.window };
  globals.DOMParser = FakeDOMParser;
  globals.CSS = { escape: (value: string) => value };
  globals.window = {
    fetch: options.fetch ?? (async () => { throw new Error("unexpected fetch"); }),
  };
  return () => {
    if (saved.DOMParser === undefined) delete globals.DOMParser; else globals.DOMParser = saved.DOMParser;
    if (saved.CSS === undefined) delete globals.CSS; else globals.CSS = saved.CSS;
    if (saved.window === undefined) delete globals.window; else globals.window = saved.window;
  };
}

type CommitHost = Parameters<typeof commitLabelDrop>[1];

function makeHost(options: { applyResult?: false } = {}) {
  const t = translate();
  const posts: Array<{ route: string; body: { label: string }; timeout: number }> = [];
  const layouts: unknown[] = [];
  const generations: number[] = [];
  const toasts: string[] = [];
  const applies: Array<[string, unknown]> = [];
  const reconciles: string[] = [];
  const retains: Array<(input: any) => boolean> = [];
  const postReplies: Array<{ status: number; value: { label?: string }; text?: string }> = [];
  const layoutReplies: Array<{ status: number; value: { applied?: boolean; reason?: string; gen?: number } }> = [];
  const host: CommitHost = {
    timeout: 15000,
    post(route, body, done, timeout) {
      posts.push({ route, body, timeout });
      const reply = postReplies.shift();
      assert.ok(reply, "unexpected label post");
      done(reply.status, reply.value, reply.text ?? "");
    },
    layout(op, done) {
      layouts.push(op);
      const reply = layoutReplies.shift();
      assert.ok(reply, "unexpected layout request");
      done(reply.status, reply.value);
    },
    generation(gen) { generations.push(gen); },
    message(key, detail) { return t(key, detail); },
    refusal(reason) { return "js.rail.layout." + reason; },
    toast(text) { toasts.push(text); },
    apply(label, op) {
      applies.push([label, op]);
      return options.applyResult;
    },
    reconcile(html) { reconciles.push(html); },
    retain(matches) { retains.push(matches); },
  };
  return { host, posts, layouts, generations, toasts, applies, reconciles, retains, postReplies, layoutReplies };
}

function rowMarkup(label: string, cls = "", parent: string | null = null): string {
  const row = '<div class="rs ' + cls + '" data-rid="row"><button class="drren" data-label="' + label + '"></button></div>';
  return parent ? '<div class="rkids" data-parent="' + parent + '">' + row + "</div>" : row;
}

const successRequest = () => ({
  source: { rid: "row", label: "row", kind: "top" as const },
  destination: "folder" as const,
  destinationPath: "f",
  label: "f/row",
  op: { op: "move" as const, rid: "row", after: "B" },
});

test("commitLabelDrop reports applied move success and retains only a matching render", async () => {
  const restore = installGlobals();
  try {
    const t = translate();
    const h = makeHost();
    const request = successRequest();
    h.postReplies.push({ status: 200, value: { label: "f/row" } });
    h.layoutReplies.push({ status: 200, value: { applied: true, gen: 9 } });
    await commitLabelDrop(request, h.host);
    assert.deepEqual(h.posts, [{ route: "/s/row/label", body: { label: "f/row" }, timeout: 15000 }]);
    assert.deepEqual(h.layouts, [request.op]);
    assert.deepEqual(h.generations, [9]);
    assert.equal(h.retains.length, 1);
    assert.deepEqual(h.applies, [["f/row", request.op]]);
    assert.deepEqual(h.toasts, [t("js.rail.drag.success", "f/row")]);
    assert.deepEqual(h.reconciles, []);

    const predicate = h.retains[0]!;
    assert.equal(predicate(rowMarkup("f/row")), true, "active row with the committed label matches");
    assert.equal(predicate(rowMarkup("row")), false, "old label must be replaced by the server render");
    assert.equal(predicate('<div class="rended">' + rowMarkup("f/row") + "</div>"), false, "hidden history rows never match");
    assert.equal(predicate(rowMarkup("f/row", "archived")), false, "archived rows never match");
    assert.equal(predicate(rowMarkup("f/row", "ended")), false, "ended rows never match");
    assert.equal(predicate(rowMarkup("f/row", "", "p")), false, "child ownership must match");
    assert.equal(predicate({ order: ["row"], slots: [{ parent: null }], rows: { row: { html: rowMarkup("f/row") } } }), true);
    assert.equal(predicate({ order: ["row"], slots: [{ parent: "p" }], rows: { row: { html: rowMarkup("f/row") } } }), false);
  } finally { restore(); }
});

test("commitLabelDrop keeps success feedback silent when apply reports stale DOM", async () => {
  const restore = installGlobals();
  try {
    const h = makeHost({ applyResult: false });
    const request = successRequest();
    h.postReplies.push({ status: 200, value: { label: "f/row" } });
    h.layoutReplies.push({ status: 200, value: { applied: true, gen: 4 } });
    await commitLabelDrop(request, h.host);
    assert.equal(h.retains.length, 1);
    assert.equal(h.applies.length, 1);
    assert.deepEqual(h.toasts, [], "host already reported the stale target");
    assert.deepEqual(h.generations, [4]);
  } finally { restore(); }
});

test("commitLabelDrop reconciles the refreshed rail for an unconfirmed layout outcome", async () => {
  const railInner = '<div id="rlist" data-lgen="12"><div class="rs" data-rid="row">' +
    '<button class="drren" data-label="f/row"></button></div></div>';
  const documentHtml = "<!doctype html><html><body><div id=\"r-rail\">" + railInner + "</div></body></html>";
  const fetches: Array<{ url: string; options: any }> = [];
  const restore = installGlobals({
    fetch: async (url, options) => {
      fetches.push({ url, options });
      return { ok: true, text: async () => documentHtml };
    },
  });
  try {
    const t = translate();
    const h = makeHost();
    const request = {
      source: { rid: "row", label: "f/row", kind: "top" as const },
      destination: "folder" as const,
      destinationPath: "f",
      label: "f/row",
      op: { op: "move" as const, rid: "row", after: "B" },
    };
    h.layoutReplies.push({ status: 0, value: {} });
    await commitLabelDrop(request, h.host);
    assert.equal(h.posts.length, 0, "unchanged label posts no label write");
    assert.equal(fetches.length, 1);
    assert.equal(fetches[0]!.url, "/");
    assert.equal(fetches[0]!.options.mode, "same-origin");
    assert.equal(fetches[0]!.options.cache, "no-store");
    assert.deepEqual(h.layouts, [request.op]);
    assert.deepEqual(h.generations, [12]);
    assert.deepEqual(h.reconciles, [railInner]);
    assert.deepEqual(h.retains, []);
    assert.deepEqual(h.applies, []);
    assert.deepEqual(h.toasts, [t("js.post.unreachable")]);
  } finally { restore(); }
});

test("commitLabelDrop discards retained renders when refresh cannot confirm the layout", async () => {
  const restore = installGlobals({
    fetch: async () => ({ ok: false, text: async () => "" }),
  });
  try {
    const t = translate();
    const h = makeHost();
    const request = {
      source: { rid: "row", label: "f/row", kind: "top" as const },
      destination: "folder" as const,
      destinationPath: "f",
      label: "f/row",
      op: { op: "move" as const, rid: "row", after: "B" },
    };
    h.layoutReplies.push({ status: 0, value: {} });
    await commitLabelDrop(request, h.host);
    assert.equal(h.retains.length, 1);
    assert.equal(h.retains[0]!(rowMarkup("f/row")), false, "unconfirmed layout retains no render");
    assert.deepEqual(h.reconciles, []);
    assert.deepEqual(h.applies, []);
    assert.deepEqual(h.toasts, [t("js.post.unreachable")]);
  } finally { restore(); }
});

const kebab = (name: string): string => name.replace(/[A-Z]/g, ch => "-" + ch.toLowerCase());

function splitTopLevel(selector: string): string[] {
  const parts: string[] = [];
  let depth = 0, start = 0;
  for (let i = 0; i < selector.length; i++) {
    const ch = selector[i]!;
    if (ch === "(") depth++;
    else if (ch === ")") depth--;
    else if (ch === "," && depth === 0) {
      parts.push(selector.slice(start, i));
      start = i + 1;
    }
  }
  parts.push(selector.slice(start));
  return parts;
}

class ViewElement {
  tag: string;
  ownerDocument: any;
  attrs = new Map<string, string>();
  children: ViewElement[] = [];
  parent: ViewElement | null = null;
  label = "";
  textContent = "";
  readonly styleValues = new Map<string, string>();
  readonly style: any;
  readonly classList: any;
  readonly dataset: Record<string, string>;

  constructor(tag: string, ownerDocument: any) {
    this.tag = tag.toLowerCase();
    this.ownerDocument = ownerDocument;
    this.style = {
      setProperty: (name: string, value: string) => { this.styleValues.set(name, String(value)); },
      getPropertyValue: (name: string) => this.styleValues.get(name) || "",
    };
    this.classList = {
      add: (...names: string[]) => { this.setClasses(new Set([...this.classes(), ...names])); },
      remove: (...names: string[]) => {
        const current = this.classes();
        for (const name of names) current.delete(name);
        this.setClasses(current);
      },
      contains: (name: string) => this.classes().has(name),
      toggle: (name: string, force?: boolean) => {
        const current = this.classes();
        const want = force === undefined ? !current.has(name) : force;
        if (want) current.add(name); else current.delete(name);
        this.setClasses(current);
        return want;
      },
    };
    this.dataset = new Proxy({} as Record<string, string>, {
      get: (_target, property: string) => this.attrs.get("data-" + kebab(property)) ?? "",
      set: (_target, property: string, value: string) => {
        this.attrs.set("data-" + kebab(property), String(value));
        return true;
      },
      deleteProperty: (_target, property: string) => {
        this.attrs.delete("data-" + kebab(property));
        return true;
      },
    });
  }

  get className(): string { return this.attrs.get("class") || ""; }
  set className(value: string) { this.attrs.set("class", String(value)); }
  private classes(): Set<string> { return new Set(this.className.split(/\s+/).filter(Boolean)); }
  private setClasses(names: Set<string>): void { this.attrs.set("class", [...names].join(" ")); }

  get parentElement(): ViewElement | null { return this.parent; }
  get firstElementChild(): ViewElement | null { return this.children[0] ?? null; }
  get nextElementSibling(): ViewElement | null {
    if (!this.parent) return null;
    const index = this.parent.children.indexOf(this);
    return this.parent.children[index + 1] ?? null;
  }

  getAttribute(name: string): string | null { return this.attrs.get(name) ?? null; }
  setAttribute(name: string, value: string): void { this.attrs.set(name, String(value)); }
  removeAttribute(name: string): void { this.attrs.delete(name); }
  hasAttribute(name: string): boolean { return this.attrs.has(name); }

  append(...nodes: ViewElement[]): void {
    for (const node of nodes) this.appendChild(node);
  }

  appendChild(child: ViewElement): ViewElement {
    if (child.parent) child.parent.removeChild(child);
    child.parent = this;
    this.children.push(child);
    return child;
  }

  insertBefore(child: ViewElement, reference: ViewElement | null): ViewElement {
    if (child.parent) child.parent.removeChild(child);
    const index = reference ? this.children.indexOf(reference) : -1;
    if (index < 0) this.children.push(child); else this.children.splice(index, 0, child);
    child.parent = this;
    return child;
  }

  removeChild(child: ViewElement): ViewElement {
    const index = this.children.indexOf(child);
    if (index >= 0) this.children.splice(index, 1);
    if (child.parent === this) child.parent = null;
    return child;
  }

  remove(): void {
    if (this.parent) this.parent.removeChild(this);
  }

  matches(selector: string): boolean {
    return splitTopLevel(selector).some(part => this.matchesCompound(part.trim()));
  }

  private matchesCompound(selector: string): boolean {
    let text = selector.trim();
    for (const match of text.matchAll(/:not\(([^)]*)\)/g)) {
      if (splitTopLevel(match[1]!).some(inner => this.matchesCompound(inner.trim()))) return false;
    }
    text = text.replace(/:not\([^)]*\)/g, "");
    const tag = /^([a-zA-Z][\w-]*)/.exec(text)?.[1];
    if (tag && tag.toLowerCase() !== this.tag) return false;
    for (const match of text.matchAll(/#([\w-]+)/g)) if (this.getAttribute("id") !== match[1]) return false;
    for (const match of text.matchAll(/\.([\w-]+)/g)) if (!this.classList.contains(match[1]!)) return false;
    for (const match of text.matchAll(/\[([\w-]+)(?:="([^"]*)")?\]/g)) {
      const value = this.getAttribute(match[1]!);
      if (value === null || (match[2] !== undefined && value !== match[2])) return false;
    }
    return true;
  }

  querySelectorAll(selector: string): ViewElement[] {
    if (selector.startsWith(":scope > ")) {
      const rest = selector.slice(":scope > ".length);
      return this.children.filter(child => child.matches(rest));
    }
    const out: ViewElement[] = [];
    const walk = (node: ViewElement): void => {
      for (const child of node.children) {
        if (child.matches(selector)) out.push(child);
        walk(child);
      }
    };
    walk(this);
    return out;
  }

  querySelector(selector: string): ViewElement | null {
    if (selector.includes(" ")) return null;
    return this.querySelectorAll(selector)[0] ?? null;
  }
}

function retentionWorld(foldedLabels: string[]) {
  const storage = new Map<string, string>();
  const rollups: number[][] = [];
  const doc: any = {
    getElementById: (id: string) => id === "r-rail" ? root : null,
    createElement: (tag: string) => new ViewElement(tag, doc),
    addEventListener() {},
    removeEventListener() {},
  };
  const box = new ViewElement("div", doc);
  box.className = "rsessions";
  const row = new ViewElement("div", doc);
  row.className = "rs";
  row.dataset.rid = "active";
  row.label = "shared/active";
  box.appendChild(row);
  const root: any = {
    querySelector: () => null,
    querySelectorAll: (selector: string) =>
      selector === ".wsbody > .rsessions, .wsbody > .rwt > .rsessions" ? [box] : [],
    addEventListener() {},
    removeEventListener() {},
  };
  const win: any = {
    localStorage: {
      getItem: (key: string) => storage.get(key) ?? null,
      setItem: (key: string, value: string) => { storage.set(key, String(value)); },
      removeItem: (key: string) => { storage.delete(key); },
    },
    addEventListener() {},
    removeEventListener() {},
    WsRail: {
      fullName: (node: any) => node.label,
      foldedLabels: () => foldedLabels,
      groupKey: () => "g1",
      wtRollup: (_box: any, _header: any, members: any[]) => { rollups.push(members.map(member => member.label)); },
    },
  };
  mountLabelFolders(doc, win);
  const view = win.WsLabelFolders;
  const header = () => box.querySelectorAll(":scope > button.rlabel-folder[data-folder-path]")[0] ?? null;
  const project = () => view.project(root, "");
  return { box, row, header, project, view, storage, rollups };
}

test("folder collapse state survives archived and ended members and prunes when obsolete", () => {
  for (const inactiveLabel of ["shared/archived", "shared/ended"]) {
    const world = retentionWorld([inactiveLabel]);
    assert.equal(world.header()!.getAttribute("aria-expanded"), "true");
    world.view.toggle(world.header());
    assert.equal(world.header()!.getAttribute("aria-expanded"), "false");
    assert.equal(world.row.classList.contains("rlabel-hidden"), true);
    assert.deepEqual([...world.storage.values()], ['["shared"]']);

    world.row.label = "flat";
    world.project();
    assert.equal(world.header(), null, "empty folder header leaves the active list");
    assert.deepEqual([...world.storage.values()], ['["shared"]'], "inactive " + inactiveLabel + " retains collapse state");

    world.row.label = "shared/restored";
    world.project();
    assert.equal(world.header()!.getAttribute("aria-expanded"), "false", "restored member keeps its folder closed");
    assert.equal(world.row.classList.contains("rlabel-hidden"), true);
  }

  const obsolete = retentionWorld([]);
  obsolete.view.toggle(obsolete.header());
  obsolete.row.label = "flat";
  obsolete.project();
  assert.equal(obsolete.header(), null);
  assert.deepEqual([...obsolete.storage.values()], [], "obsolete collapse state is pruned without inactive members");
  obsolete.row.label = "shared/restored";
  obsolete.project();
  assert.equal(obsolete.header()!.getAttribute("aria-expanded"), "true", "pruned state reopens the folder");
});
