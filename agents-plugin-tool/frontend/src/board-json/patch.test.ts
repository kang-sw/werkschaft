import assert from "node:assert/strict";
import { createRequire } from "node:module";
import test from "node:test";
import vm from "node:vm";
import * as boardJson from "../board-json.ts";
import { TestDocument, TestElement } from "../ws-view/test-dom.ts";
import { patchTopicDOM } from "./patch.ts";
import { CLIENT_STATE_ATTRS } from "./patch-inspect.ts";
import { morphAttributes3Way } from "./patch-morph.ts";
import {
  CONFLICT_CLASS,
  CONFLICT_KIND_ATTR,
  createCompositionTracker,
  defaultIsProtected,
  localDraftText,
  selectionIn,
} from "./protect.ts";
import type { TopicProjection, RenderedFragment } from "./types.ts";

function fixture(count: number, selector = "row") {
  const doc = new TestDocument(), create = doc.createElement.bind(doc);
  const calls = { queries: 0, matches: 0 };
  const adapted = new WeakSet<TestElement>();
  function adapt(el: TestElement): TestElement {
    if (adapted.has(el)) return el;
    adapted.add(el);
    Object.defineProperty(el, "localName", { get: () => el.tagName.toLowerCase() });
    Object.defineProperty(el, "previousElementSibling", {
      configurable: true,
      get() {
        const siblings = el.parentNode?.children;
        const idx = siblings ? siblings.indexOf(el) : -1;
        return idx > 0 ? siblings![idx - 1] ?? null : null;
      },
    });
    const matches = el.matches.bind(el);
    el.matches = (selector: string): boolean => {
      calls.matches++;
      const nth = /:nth-child\((\d+)\)$/.exec(selector);
      if (nth && el.parentNode?.children.indexOf(el) !== Number(nth[1]) - 1) return false;
      const base = selector.replace(/:nth-child\(\d+\)$/, "");
      const id = /#([\w-]+)/.exec(base);
      return (!id || id[1] === el.id) && matches(base.replace(/#[\w-]+/, ""));
    };
    el.querySelectorAll = (selector: string): TestElement[] => {
      calls.queries++;
      const direct = selector.startsWith(":scope > ");
      const match = direct ? selector.slice(9) : selector;
      const walk = (parent: TestElement): TestElement[] => parent.children.flatMap(child => [
        ...(child.matches(match) ? [child] : []), ...(!direct ? walk(child) : []),
      ]);
      return walk(el);
    };
    return el;
  }
  doc.createElement = (tag: string): TestElement => {
    const el = adapt(create(tag));
    if (tag === "template") {
      const content = doc.createDocumentFragment();
      Object.defineProperty(el, "content", { value: content });
      Object.defineProperty(el, "innerHTML", { set(html: string) {
        content.innerHTML = html;
        const walk = (parent: TestElement): void => { adapt(parent); parent.children.forEach(walk); };
        walk(content);
      } });
    }
    return el;
  };
  const section = doc.createElement("section"), host = doc.createElement("div");
  section.className = "topic"; host.className = "history-live";
  section.appendChild(host); doc.body.appendChild(section);
  const prev = {
    name: "alpha", th: "0000000000000000", root: "topic", items: {},
    nodes: {
      topic: { kind: "topic", ref: "root", match: "section.topic", children: ["live"] },
      live: { kind: "stream", ref: "live", match: ".history-live", children: [] },
    },
  } as unknown as TopicProjection;
  const dict = new Map<string, RenderedFragment>([
    ["root", { hash: "root", kind: "node", html: '<section class="topic"><wb-children></wb-children></section>' }],
    ["live", { hash: "live", kind: "node", html: '<div class="history-live"><wb-children></wb-children></div>' }],
  ]);
  const rows: TestElement[] = [];
  function row(i: number): { el: TestElement; match: string; html: string } {
    const el = doc.createElement("article");
    el.className = "timeline-row";
    el.id = "row-" + i;
    el.setAttribute("data-row", "r" + i);
    el.setAttribute("data-key", "k" + i);
    el.setAttribute("data-history-item", String(i));
    const match = selector === "id" ? "#row-" + i : selector === "key" ? 'article.timeline-row[data-key="k' + i + '"]' :
      selector === "item" ? 'article.timeline-row[data-history-item="' + i + '"]' :
      selector === "positional" ? ".timeline-row:nth-child(" + (i + 1) + ")" : '.timeline-row[data-row="r' + i + '"]';
    const html = '<article class="timeline-row" id="row-' + i + '" data-row="r' + i + '" data-key="k' + i + '" data-history-item="' + i + '"></article>';
    return { el, match, html };
  }
  for (let i = 0; i < count; i++) {
    const r = row(i), key = "row" + i;
    // Rich descendants must never be traversed by the locator.
    let parent = r.el;
    for (let depth = 0; depth < 8; depth++) {
      const child = doc.createElement("span"); parent.appendChild(child); parent = child;
    }
    rows.push(r.el); host.appendChild(r.el);
    prev.nodes.live!.children!.push(key);
    prev.nodes[key] = { kind: "row", ref: key, match: r.match };
    dict.set(key, { hash: key, kind: "node", html: r.html });
  }
  const next = structuredClone(prev), added = row(count), key = "row" + count;
  next.th = "1111111111111111";
  next.nodes.live!.children!.push(key);
  next.nodes[key] = { kind: "row", ref: key, match: added.match };
  dict.set(key, { hash: key, kind: "node", html: added.html });
  const patch = () => patchTopicDOM(section.dom, prev, next, dict, { isProtected: () => false, wsT: key => key });
  return { calls, patch, host, rows, row, prev, next };
}

test("log append indexes direct keyed children with constant selector work", () => {
  function append(count: number) {
    const f = fixture(count);
    const result = f.patch();
    assert.equal(result.status, "patched");
    assert.equal(result.mutations, 2, "append and topic hash only");
    assert.equal(f.host.children.length, count + 1);
    for (let i = 0; i < count; i++) assert.equal(f.host.children[i], f.rows[i]);
    assert.equal(f.host.children[count]!.getAttribute("data-row"), "r" + count);
    return f.calls;
  }
  const small = append(50), large = append(500);
  assert.ok(large.queries <= small.queries + 2, JSON.stringify({ small, large }));
  assert.ok(large.matches <= small.matches + 2, JSON.stringify({ small, large }));
});

test("id, data-key, history-item and positional resolution preserve rows", () => {
  for (const selector of ["id", "key", "item", "positional"]) {
    const f = fixture(4, selector);
    assert.equal(f.patch().status, "patched", selector);
    f.rows.forEach((row, i) => assert.equal(f.host.children[i], row));
  }
});

test("duplicate indexed matches and claimed siblings retain zero-mutation fallback", () => {
  const f = fixture(4);
  f.host.appendChild(f.row(1).el);
  const before = f.host.children.slice(), result = f.patch();
  assert.equal(result.status, "fallback");
  assert.equal(result.mutations, 0);
  assert.deepEqual(f.host.children, before);
  const claimed = fixture(4);
  // Two projection keys claiming one unique DOM element still reject.
  claimed.prev.nodes.row2!.match = claimed.prev.nodes.row1!.match;
  claimed.next.nodes.row2!.match = claimed.prev.nodes.row1!.match;
  assert.equal(claimed.patch().status, "fallback");
});

test("expanded and draft-preview wb-treply stay protected across keyed CSR patches without fallback", () => {
  const f = fixture(2);
  const section = f.host.parentNode!;
  const doc = section.ownerDocument;
  const treply = doc.createElement("div");
  treply.className = "wb-treply";
  treply.setAttribute("data-treply-topic", "alpha");
  treply.setAttribute("data-treply-open", "1");
  treply.setAttribute("data-treply-has-draft", "0");
  const ta = doc.createElement("textarea");
  ta.className = "wb-treply-input";
  (ta as unknown as { value: string; defaultValue: string }).value = "in-progress draft";
  (ta as unknown as { value: string; defaultValue: string }).defaultValue = "";
  treply.appendChild(ta);
  section.appendChild(treply);

  assert.equal(defaultIsProtected(treply.dom), true);
  treply.setAttribute("data-treply-open", "0");
  treply.setAttribute("data-treply-has-draft", "1");
  assert.equal(defaultIsProtected(treply.dom), true);
  treply.setAttribute("data-treply-open", "1");

  f.prev.nodes.topic!.children!.push("treply");
  f.prev.nodes.treply = { kind: "static", ref: "treply-v1", match: ".wb-treply" };
  f.next.nodes.topic!.children!.push("treply");
  f.next.nodes.treply = { kind: "static", ref: "treply-v1", match: ".wb-treply" };

  const dict = new Map<string, RenderedFragment>([
    ["root", { hash: "root", kind: "node", html: '<section class="topic"><wb-children></wb-children></section>' }],
    ["live", { hash: "live", kind: "node", html: '<div class="history-live"><wb-children></wb-children></div>' }],
    ["row0", { hash: "row0", kind: "node", html: '<article class="timeline-row" id="row-0" data-row="r0" data-key="k0" data-history-item="0"></article>' }],
    ["row1", { hash: "row1", kind: "node", html: '<article class="timeline-row" id="row-1" data-row="r1" data-key="k1" data-history-item="1"></article>' }],
    ["row2", { hash: "row2", kind: "node", html: '<article class="timeline-row" id="row-2" data-row="r2" data-key="k2" data-history-item="2"></article>' }],
    ["treply-v1", { hash: "treply-v1", kind: "node", html: '<div class="wb-treply" data-treply-topic="alpha" data-treply-open="0" data-treply-has-draft="0"></div>' }],
    ["treply-v2", { hash: "treply-v2", kind: "node", html: '<div class="wb-treply" data-treply-topic="alpha" data-treply-label="Renamed" data-treply-open="0" data-treply-has-draft="0"></div>' }],
  ]);

  // 1) Routine sibling stream append (treply ref unchanged) patches cleanly with zero fallback.
  const res1 = patchTopicDOM(section.dom, f.prev, f.next, dict, {
    isProtected: (el) => defaultIsProtected(el),
    wsT: (k) => k,
  });
  assert.equal(res1.status, "patched");
  assert.equal(f.host.children.length, 3, "sibling stream row appended");
  assert.equal(section.children[section.children.length - 1], treply, "live treply DOM node preserved");
  assert.equal((ta as unknown as { value: string }).value, "in-progress draft");

  // Label metadata can advance independently of the active editor.
  const nextRenamed = structuredClone(f.next);
  nextRenamed.th = "2222222222222222";
  nextRenamed.nodes.treply = { kind: "static", ref: "treply-v2", match: ".wb-treply" };
  const res2 = patchTopicDOM(section.dom, f.next, nextRenamed, dict, {
    isProtected: (el) => defaultIsProtected(el),
    wsT: (k) => k,
  });
  assert.equal(res2.status, "patched");
  assert.equal(treply.getAttribute("data-treply-label"), "Renamed");
  assert.equal(treply.getAttribute("data-treply-open"), "1");
  assert.equal(treply.firstElementChild, ta);
  assert.equal(section.children[section.children.length - 1], treply, "live treply DOM node preserved across ref change");
  assert.equal((ta as unknown as { value: string }).value, "in-progress draft");
});

// Deterministic keyed topic fixture for protection, partial retry and conflict tests.
function patcherDocument() {
  const doc = new TestDocument(), rawCreate = doc.createElement.bind(doc);
  const adapted = new WeakSet<TestElement>();
  function adapt(el: TestElement): TestElement {
    if (adapted.has(el)) return el;
    adapted.add(el);
    const attrs = el.attributes;
    Object.defineProperty(el, "attributes", { configurable: true, value: new Proxy(attrs, {
      // Array.prototype.slice probes indexed attribute existence before reading.
      has(target, prop) {
        return typeof prop === "string" && /^\d+$/.test(prop) ? Number(prop) < target.size : Reflect.has(target, prop);
      },
      get(target, prop) {
        if (prop === "length") return target.size;
        if (typeof prop === "string" && /^\d+$/.test(prop)) {
          const entry = Array.from(target.entries())[Number(prop)];
          return entry ? { name: entry[0], value: entry[1] } : undefined;
        }
        const value = Reflect.get(target, prop, target);
        return typeof value === "function" ? value.bind(target) : value;
      },
    }) });
    Object.defineProperty(el, "localName", { configurable: true, get: () => el.tagName.toLowerCase() });
    Object.defineProperty(el, "previousElementSibling", {
      configurable: true,
      get() {
        const siblings = el.parentNode?.children;
        const idx = siblings ? siblings.indexOf(el) : -1;
        return idx > 0 ? siblings![idx - 1] ?? null : null;
      },
    });
    Object.defineProperty(el, "outerHTML", { get() {
      const tag = el.dom.localName;
      const attributes = Array.from(attrs, ([name, value]) => ` ${name}="${value}"`).join("");
      const body = el.children.length ? el.children.map(child => child.dom.outerHTML).join("") : el.textContent;
      return `<${tag}${attributes}>${body}</${tag}>`;
    } });
    const clone = el.cloneNode.bind(el);
    el.cloneNode = deep => adapt(clone(deep));
    const baseMatches = el.matches.bind(el);
    el.matches = (selector: string): boolean => selector.split(",").some(raw => {
      let s = raw.trim();
      const not = /:not\(([^)]+)\)/.exec(s);
      if (not) {
        if (baseMatches(not[1]!)) return false;
        s = s.replace(not[0], "");
      }
      const nth = /:nth-child\((\d+)\)$/.exec(s);
      if (nth) {
        if (el.parentNode?.children.indexOf(el) !== Number(nth[1]) - 1) return false;
        s = s.replace(/:nth-child\(\d+\)$/, "");
      }
      const id = /#([\w-]+)/.exec(s);
      if (id) {
        if (el.id !== id[1]) return false;
        s = s.replace(/#[\w-]+/, "");
      }
      return baseMatches(s);
    });
    el.querySelectorAll = (selector: string): TestElement[] => selector.split(",").flatMap(raw => {
      let s = raw.trim();
      const direct = s.startsWith(":scope > ");
      if (direct) s = s.slice(9);
      if (direct && s.includes(" > ")) return s.split(" > ").reduce<TestElement[]>(
        (level, step) => level.flatMap(parent => parent.children.filter(child => child.matches(step))), [el]);
      const walk = (parent: TestElement): TestElement[] => parent.children.flatMap(child => [
        ...(child.matches(s) ? [child] : []), ...(!direct ? walk(child) : []),
      ]);
      return walk(el);
    });
    Object.defineProperty(el, "remove", { configurable: true, value: () => { el.parentNode?.removeChild(el); } });
    Object.defineProperty(el, "toggleAttribute", { configurable: true, value: (name: string, on: boolean) => {
      if (on) el.setAttribute(name, ""); else el.removeAttribute(name);
    } });
    Object.defineProperty(el, "replaceWith", { configurable: true, value: (node: TestElement) => {
      const parent = el.parentNode;
      if (!parent) return;
      parent.insertBefore(node, el);
      parent.removeChild(el);
    } });
    Object.defineProperty(el, "replaceChildren", { configurable: true, value: (...nodes: TestElement[]) => {
      el.textContent = "";
      for (const node of nodes) el.appendChild(node);
    } });
    const insert = el.insertBefore.bind(el);
    Object.defineProperty(el, "moveBefore", { value: insert });
    Object.defineProperty(el, "insertBefore", { configurable: true, value: (node: TestElement, ref: TestElement | null) => {
      if (node.tagName !== "#FRAGMENT") return insert(node, ref);
      for (const child of [...node.children]) {
        if (child.parentNode) child.parentNode.removeChild(child);
        insert(child, ref);
      }
      return node;
    } });
    return el;
  }
  doc.createElement = (tag: string): TestElement => {
    const el = adapt(rawCreate(tag));
    if (tag !== "template") return el;
    const content = adapt(rawCreate("#fragment"));
    Object.defineProperty(el, "content", { configurable: true, value: content });
    Object.defineProperty(el, "innerHTML", { configurable: true, set(html: string) {
      content.innerHTML = html;
      const walk = (parent: TestElement): void => parent.children.forEach(child => { adapt(child); walk(child); });
      walk(content);
    } });
    return el;
  };
  return doc;
}

function parseRoot(doc: TestDocument, html: string): TestElement {
  const template = doc.createElement("template");
  template.innerHTML = html;
  const content = (template as unknown as { content: TestElement }).content;
  const root = content.children[0]!;
  content.removeChild(root);
  return root;
}

function leafMarkup(id: string, version: string): string {
  return `<article class="entry" id="${id}" data-rev="${version}"><p class="body">${version} body</p><textarea class="reply-input"></textarea></article>`;
}

function choiceLeafMarkup(version: string): string {
  return `<article class="entry" id="item-choice" data-rev="${version}"><p class="body">${version} body</p><button class="opt" data-opt="yes" aria-pressed="false">Yes</button><button class="btn" data-v="maybe" aria-pressed="false">Maybe</button><button class="no-toggle" aria-pressed="false">No</button><textarea class="reply-input"></textarea></article>`;
}

function putFragment(dict: Map<string, RenderedFragment>, hash: string, html: string): void {
  dict.set(hash, { hash, kind: "node", html });
}

function boardFixture(leaves: Array<{ key: string; id: string; html: string; slots?: string[] }>) {
  const doc = patcherDocument(), dict = new Map<string, RenderedFragment>();
  putFragment(dict, "root", '<section class="topic"><wb-children></wb-children></section>');
  putFragment(dict, "live", '<div class="history-live"><wb-children></wb-children></div>');
  const nodes: TopicProjection["nodes"] = {
    topic: { kind: "topic", ref: "root", match: "section.topic", children: ["live"] },
    live: { kind: "stream", ref: "live", match: ".history-live", children: leaves.map(leaf => leaf.key) },
  };
  const items: TopicProjection["items"] = {}, items_order: string[] = [];
  const section = doc.createElement("section"), host = doc.createElement("div");
  section.className = "topic";
  section.setAttribute("data-topic", "alpha");
  section.setAttribute("data-th", "0000000000000001");
  host.className = "history-live";
  section.appendChild(host);
  doc.body.appendChild(section);
  const byKey = new Map<string, TestElement>();
  for (const leaf of leaves) {
    const ref = leaf.key + "-v1";
    putFragment(dict, ref, leaf.html);
    nodes[leaf.key] = {
      kind: "entry", ref, match: "#" + leaf.id, ...(leaf.slots ? { slots: leaf.slots } : {}),
    };
    items[leaf.key] = { node: leaf.key, class: "answer", status: "open" };
    items_order.push(leaf.key);
    const root = parseRoot(doc, leaf.html);
    host.appendChild(root);
    byKey.set(leaf.key, root);
  }
  const prev = {
    name: "alpha", label: "alpha", state: "discussing", updated_at: "",
    counts: { open: 0, answered: 0, held: 0, ack: 0 },
    relations: { agents: [], tickets: [], topics: [], deps: [] },
    th: "0000000000000001", after: "\n", root: "topic", nodes,
    entries_order: [], entries: {}, items_order, items, settled_items: [], pairings: {},
  } as TopicProjection;
  return { doc, section, host, prev, dict, byKey };
}

function setDraft(field: TestElement, value: string): void {
  Object.defineProperty(field, "value", { configurable: true, writable: true, value });
  Object.defineProperty(field, "defaultValue", { configurable: true, writable: true, value: "" });
}

function fieldValue(field: TestElement): string {
  return (field as unknown as { value: string }).value;
}

function setActiveElement(doc: TestDocument, active: TestElement | null): void {
  Object.defineProperty(doc, "activeElement", { configurable: true, writable: true, value: active });
}

function setSelection(doc: TestDocument, selected: TestElement): { collapse(): void } {
  const state = {
    isCollapsed: false,
    rangeCount: 1,
    getRangeAt: () => ({
      collapsed: false,
      intersectsNode: (node: unknown): boolean => {
        const el = node as TestElement;
        return !!selected && (el === selected || el.contains(selected) || selected.contains(el));
      },
    }),
  };
  Object.defineProperty(doc, "defaultView", { configurable: true, value: { getSelection: () => state } });
  return {
    collapse() { state.isCollapsed = true; },
  };
}

function conflictBars(card: TestElement): TestElement[] {
  return card.querySelectorAll("." + CONFLICT_CLASS);
}

function elementById(root: TestElement, id: string): TestElement {
  const found = root.querySelector("#" + id);
  if (!found) throw new Error("missing #" + id);
  return found;
}

test("selection, focus, IME and external drafts defer only their own items", () => {
  const leaves = [
    { key: "a", id: "item-a", html: leafMarkup("item-a", "v1") },
    { key: "b", id: "item-b", html: leafMarkup("item-b", "v1") },
  ];
  // Selection range protects only the card it intersects; collapse releases it.
  const selected = boardFixture(leaves);
  const body = selected.byKey.get("a")!.querySelector(".body")!;
  const selection = setSelection(selected.doc, body);
  const selectedNext = structuredClone(selected.prev);
  selectedNext.th = "0000000000000002";
  for (const key of ["a", "b"]) {
    const id = key === "a" ? "item-a" : "item-b", ref = key + "-v2";
    selectedNext.nodes[key]!.ref = ref;
    putFragment(selected.dict, ref, leafMarkup(id, "v2"));
  }
  const originalA = selected.byKey.get("a")!;
  const selectedOpts = { isProtected: (el: Element) => defaultIsProtected(el), wsT: (k: string) => k };
  const selectedRes = patchTopicDOM(selected.section.dom, selected.prev, selectedNext, selected.dict, selectedOpts);
  assert.equal(selectedRes.status, "deferred");
  assert.deepEqual(selectedRes.deferred, ["a"]);
  assert.equal(selected.host.children[0], originalA, "selected item keeps node identity");
  assert.equal(originalA.getAttribute("data-rev"), "v1");
  assert.equal(selected.byKey.get("b")!.getAttribute("data-rev"), "v2", "safe sibling updates immediately");
  assert.equal(selectedRes.conflicts.length, 0, "selection alone is transient and has no conflict action");
  assert.equal(originalA.querySelector(".body"), body);
  assert.equal(body.textContent, "v1 body");
  selection.collapse();
  const selectedRetry = patchTopicDOM(selected.section.dom, selectedRes.appliedProjection!, selectedNext, selected.dict, selectedOpts);
  assert.equal(selectedRetry.status, "patched");
  assert.equal(originalA.getAttribute("data-rev"), "v2");
  assert.equal(selected.section.dom.getAttribute("data-th"), selectedNext.th);

  // Focused empty field protects without creating a draft conflict.
  const focused = boardFixture(leaves);
  const field = focused.byKey.get("a")!.querySelector(".reply-input")!;
  setActiveElement(focused.doc, field);
  const focusedNext = structuredClone(focused.prev);
  focusedNext.th = "0000000000000002";
  for (const key of ["a", "b"]) {
    const id = key === "a" ? "item-a" : "item-b", ref = key + "-v2";
    focusedNext.nodes[key]!.ref = ref;
    putFragment(focused.dict, ref, leafMarkup(id, "v2"));
  }
  const focusedRes = patchTopicDOM(focused.section.dom, focused.prev, focusedNext, focused.dict, selectedOpts);
  assert.equal(focusedRes.status, "deferred");
  assert.deepEqual(focusedRes.deferred, ["a"]);
  assert.equal(focusedRes.conflicts.length, 0);
  assert.equal(conflictBars(focused.byKey.get("a")!).length, 0);
  setActiveElement(focused.doc, null);
  assert.equal(patchTopicDOM(focused.section.dom, focusedRes.appliedProjection!, focusedNext, focused.dict, selectedOpts).status, "patched");

  // Active IME composition guards its owner even after focus leaves; end releases it.
  const ime = boardFixture(leaves);
  const imeField = ime.byKey.get("a")!.querySelector(".reply-input")!;
  const tracker = createCompositionTracker(imeField.dom);
  imeField.emit("compositionstart");
  setActiveElement(ime.doc, null);
  const imeNext = structuredClone(ime.prev);
  imeNext.th = "0000000000000002";
  for (const key of ["a", "b"]) {
    const id = key === "a" ? "item-a" : "item-b", ref = key + "-v2";
    imeNext.nodes[key]!.ref = ref;
    putFragment(ime.dict, ref, leafMarkup(id, "v2"));
  }
  const imeOpts = { isProtected: (el: Element) => defaultIsProtected(el, tracker.isComposing), wsT: (k: string) => k };
  const imeRes = patchTopicDOM(ime.section.dom, ime.prev, imeNext, ime.dict, imeOpts);
  assert.equal(imeRes.status, "deferred");
  assert.deepEqual(imeRes.deferred, ["a"]);
  assert.equal(ime.byKey.get("b")!.getAttribute("data-rev"), "v2", "focused sibling is not held by another item's IME");
  imeField.emit("compositionend");
  assert.equal(patchTopicDOM(ime.section.dom, imeRes.appliedProjection!, imeNext, ime.dict, imeOpts).status, "patched");
  tracker.dispose();

  // A real draft stays protected after blur and exposes a copyable conflict.
  const draft = boardFixture(leaves);
  const draftField = draft.byKey.get("a")!.querySelector(".reply-input")!;
  setDraft(draftField, "unsent answer");
  const draftNext = structuredClone(draft.prev);
  draftNext.th = "0000000000000002";
  for (const key of ["a", "b"]) {
    const id = key === "a" ? "item-a" : "item-b", ref = key + "-v2";
    draftNext.nodes[key]!.ref = ref;
    putFragment(draft.dict, ref, leafMarkup(id, "v2"));
  }
  const draftRes = patchTopicDOM(draft.section.dom, draft.prev, draftNext, draft.dict, selectedOpts);
  assert.equal(draftRes.status, "deferred");
  assert.equal(fieldValue(draftField), "unsent answer");
  assert.equal(localDraftText(draft.byKey.get("a")!.dom), "unsent answer");
  assert.equal(draftRes.conflicts.length, 1);
  assert.equal(draftRes.conflicts[0]!.kind, "changed");
  const bar = conflictBars(draft.byKey.get("a")!)[0]!;
  assert.equal(bar.getAttribute(CONFLICT_KIND_ATTR), "changed");
  assert.equal(bar.querySelector(".wb-csr-conflict-copy")!.textContent, "js.wb.copy");
  assert.equal(bar.querySelector(".wb-csr-conflict-dismiss")!.textContent, "js.delivery.discard");
  setDraft(draftField, "");
  setActiveElement(draft.doc, null);
  const blurred = patchTopicDOM(draft.section.dom, draftRes.appliedProjection!, draftNext, draft.dict, selectedOpts);
  assert.equal(blurred.status, "deferred", "conflict survives blur and clearing the field until resolved");
  assert.equal(blurred.mutations, 0, "already attached conflict notice does not duplicate");
  assert.equal(conflictBars(draft.byKey.get("a")!).length, 1);

  // External draft owners (notes/popup editors) guard their card and surface conflicts.
  const external = boardFixture(leaves);
  const externalCard = external.byKey.get("a")!;
  const owner = {
    text: (card: Element) => card === externalCard.dom ? "note draft" : null,
    release: () => true,
  };
  const externalNext = structuredClone(external.prev);
  externalNext.th = "0000000000000002";
  for (const key of ["a", "b"]) {
    const id = key === "a" ? "item-a" : "item-b", ref = key + "-v2";
    externalNext.nodes[key]!.ref = ref;
    putFragment(external.dict, ref, leafMarkup(id, "v2"));
  }
  const externalRes = patchTopicDOM(external.section.dom, external.prev, externalNext, external.dict, {
    ...selectedOpts, draftOwner: owner,
  });
  assert.equal(externalRes.status, "deferred");
  assert.deepEqual(externalRes.deferred, ["a"]);
  assert.equal(externalCard.getAttribute("data-rev"), "v1");
  assert.equal(external.byKey.get("b")!.getAttribute("data-rev"), "v2");
  assert.equal(externalRes.conflicts.length, 1);
  assert.equal(conflictBars(externalCard).length, 1);
});

test("partial retry applies safe siblings and latest-only updates for changed and deleted items", () => {
  const leaves = [
    { key: "i1", id: "item-1", html: leafMarkup("item-1", "v1") },
    { key: "s0", id: "safe-0", html: leafMarkup("safe-0", "v1") },
    { key: "d1", id: "item-2", html: leafMarkup("item-2", "v1") },
    { key: "s1", id: "safe-1", html: leafMarkup("safe-1", "v1") },
  ];
  const f = boardFixture(leaves);
  const draftI1 = f.byKey.get("i1")!.querySelector(".reply-input")!;
  const draftD1 = f.byKey.get("d1")!.querySelector(".reply-input")!;
  setDraft(draftI1, "draft kept");
  setDraft(draftD1, "draft deleted-warning");
  const originalI1 = f.byKey.get("i1")!, originalD1 = f.byKey.get("d1")!;

  const next1 = structuredClone(f.prev);
  next1.th = "0000000000000002";
  next1.nodes.i1!.ref = "i1-v2";
  putFragment(f.dict, "i1-v2", leafMarkup("item-1", "v2"));
  next1.nodes.s0!.ref = "s0-v2";
  putFragment(f.dict, "s0-v2", leafMarkup("safe-0", "v2"));
  delete next1.nodes.d1;
  delete next1.items.d1;
  next1.items_order = next1.items_order.filter(k => k !== "d1");
  delete next1.nodes.s1;
  delete next1.items.s1;
  next1.items_order = next1.items_order.filter(k => k !== "s1");
  next1.nodes.n0 = { kind: "entry", ref: "n0-v1", match: "#new-0" };
  putFragment(f.dict, "n0-v1", leafMarkup("new-0", "v1"));
  next1.nodes.live!.children = ["i1", "s0", "n0"];

  const opts = { isProtected: (el: Element) => defaultIsProtected(el), wsT: (k: string) => k };
  const first = patchTopicDOM(f.section.dom, f.prev, next1, f.dict, opts);
  assert.equal(first.status, "deferred");
  assert.deepEqual(first.deferred.sort(), ["d1", "i1"]);
  assert.deepEqual(first.conflicts.map(c => [c.key, c.kind]).sort(), [["d1", "deleted"], ["i1", "changed"]]);
  assert.equal(f.section.dom.getAttribute("data-th"), f.prev.th, "partial section keeps last complete hash");
  assert.deepEqual(f.host.children, [originalI1, f.byKey.get("s0")!, originalD1, elementById(f.host, "new-0")]);
  assert.equal(f.byKey.get("s0")!.getAttribute("data-rev"), "v2", "safe sibling updated");
  assert.equal(fieldValue(draftI1), "draft kept");
  assert.equal(fieldValue(draftD1), "draft deleted-warning");
  assert.deepEqual(conflictBars(originalI1).map(b => b.getAttribute(CONFLICT_KIND_ATTR)), ["changed"]);
  assert.deepEqual(conflictBars(originalD1).map(b => b.getAttribute(CONFLICT_KIND_ATTR)), ["deleted"]);
  const applied1 = first.appliedProjection!;
  assert.equal(applied1.th, f.prev.th);
  assert.deepEqual(applied1.nodes.live!.children, ["i1", "s0", "d1", "n0"]);
  assert.equal(applied1.nodes.i1!.ref, "i1-v1");
  assert.equal(applied1.items.i1!.status, "open");
  assert.equal(applied1.items.d1!.status, "open");
  assert.ok(applied1.items_order.includes("d1"));

  // A later revision updates only to its latest bytes; old drafts stay untouched.
  const next2 = structuredClone(next1);
  next2.th = "0000000000000003";
  next2.nodes.i1!.ref = "i1-v3";
  putFragment(f.dict, "i1-v3", leafMarkup("item-1", "v3"));
  next2.nodes.s0!.ref = "s0-v3";
  putFragment(f.dict, "s0-v3", leafMarkup("safe-0", "v3"));
  next2.nodes.n0!.ref = "n0-v2";
  putFragment(f.dict, "n0-v2", leafMarkup("new-0", "v2"));
  const second = patchTopicDOM(f.section.dom, applied1, next2, f.dict, opts);
  assert.equal(second.status, "deferred");
  assert.equal(f.byKey.get("s0")!.getAttribute("data-rev"), "v3", "safe sibling jumps straight to latest");
  assert.equal(elementById(f.host, "new-0").getAttribute("data-rev"), "v2");
  assert.equal(originalI1.getAttribute("data-rev"), "v1", "intermediate protected revision never lands");
  assert.equal(fieldValue(draftI1), "draft kept");
  assert.equal(originalD1.getAttribute("data-rev"), "v1");
  assert.equal(fieldValue(draftD1), "draft deleted-warning");
  assert.equal(conflictBars(originalI1).length, 1, "one bounded conflict notice per item");
  assert.equal(conflictBars(originalD1).length, 1);
  const applied2 = second.appliedProjection!;
  assert.equal(applied2.th, f.prev.th);
  assert.equal(applied2.nodes.i1!.ref, "i1-v1");

  // Retrying the same latest bytes while still held is mutation-free.
  const repeat = patchTopicDOM(f.section.dom, applied2, next2, f.dict, opts);
  assert.equal(repeat.status, "deferred");
  assert.equal(repeat.mutations, 0);
  assert.equal(conflictBars(originalI1).length, 1);
  assert.equal(conflictBars(originalD1).length, 1);
});

for (const existing of [true, false]) {
  test(`protected settlement keeps one item anchor with a ${existing ? "previous" : "new"} history question`, () => {
    const question = (rev: string) => `<article class="timeline-ask" data-history-item="1"><div class="srow" data-rev="${rev}"${rev === "open" ? "" : ' id="item-1"'}></div></article>`;
    const f = boardFixture([{ key: "item-1", id: "item-1", html: leafMarkup("item-1", "open") }]);
    const card = f.byKey.get("item-1")!;
    f.prev.nodes["item-1"]!.kind = "card";
    f.prev.items["item-1"]!.class = "policy";
    setDraft(card.querySelector(".reply-input")!, "unsent");
    const ask = { kind: "ask" as const, match: 'article.timeline-ask[data-history-item="1"]', ref: "open" };
    if (existing) {
      putFragment(f.dict, "open", question("open"));
      f.prev.nodes["ask:1"] = ask;
      f.prev.nodes.live!.children!.unshift("ask:1");
      f.host.insertBefore(parseRoot(f.doc, question("open")), card);
    }

    const next = structuredClone(f.prev);
    next.th = "0000000000000002";
    delete next.nodes["item-1"];
    next.items = {};
    next.items_order = [];
    next.settled_items = [{ id: "item-1", node: "ask:1", class: "policy", status: "answered" }];
    next.nodes.live!.children = ["ask:1", "ask:10"];
    if (!existing) {
      putFragment(f.dict, "row", '<div class="timeline-row"><wb-children></wb-children></div>');
      next.nodes.row = { kind: "row", ref: "row", match: ".timeline-row", children: next.nodes.live!.children };
      next.nodes.live!.children = ["row"];
    }
    next.nodes["ask:1"] = { ...ask, ref: "settled" };
    next.nodes["ask:10"] = { kind: "ask", match: 'article.timeline-ask[data-history-item="10"]', ref: "other" };
    putFragment(f.dict, "settled", question("settled"));
    putFragment(f.dict, "other", '<article class="timeline-ask" data-history-item="10"><div id="item-10"></div></article>');
    const opts = { isProtected: defaultIsProtected, wsT: (key: string) => key };
    const first = patchTopicDOM(f.section.dom, f.prev, next, f.dict, opts);
    assert.equal(first.status, "deferred");
    assert.deepEqual(first.conflicts.map(c => c.kind), ["settled"]);
    assert.equal(f.section.querySelectorAll("#item-1").length, 1);
    assert.equal(elementById(f.section, "item-1"), card);
    assert.equal(first.appliedProjection!.nodes["ask:1"]?.ref, existing ? "open" : undefined);
    const sibling = elementById(f.section, "item-10");

    const latest = structuredClone(next);
    latest.th = "0000000000000003";
    latest.nodes["ask:1"]!.ref = "latest";
    putFragment(f.dict, "latest", question("latest"));
    const retry = patchTopicDOM(f.section.dom, first.appliedProjection!, latest, f.dict, opts);
    assert.equal(retry.status, "deferred");
    assert.equal(retry.mutations, 0);
    assert.equal(elementById(f.section, "item-10"), sibling);
    // Reopening before explicit resolution must leave no stale settled question.
    const reopened = structuredClone(f.prev);
    reopened.nodes["ask:10"] = next.nodes["ask:10"]!;
    if (existing) reopened.nodes.live!.children!.push("ask:10");
    else {
      reopened.nodes.row = { ...next.nodes.row!, children: ["ask:10"] };
      reopened.nodes.live!.children!.push("row");
    }
    const revert = patchTopicDOM(f.section.dom, retry.appliedProjection!, reopened, f.dict, opts);
    assert.equal(revert.status, "deferred");
    assert.equal(f.section.querySelectorAll("#item-1").length, 1);
    assert.equal(elementById(f.section, "item-1"), card);
    assert.equal(f.section.querySelector(".srow")?.getAttribute("data-rev"), existing ? "open" : undefined);
    const release = patchTopicDOM(f.section.dom, revert.appliedProjection!, latest, f.dict, {
      ...opts, forceKeys: new Set(["item-1"]),
    });
    assert.equal(release.status, "patched");
    assert.equal(release.appliedProjection, latest);
    assert.equal(f.section.querySelectorAll("#item-1").length, 1);
    assert.equal(elementById(f.section, "item-1").getAttribute("data-rev"), "latest");
    assert.equal(elementById(f.section, "item-10"), sibling);
    assert.equal(f.section.contains(card), false);
  });
}

test("partial retry preserves displayed hash and slots across a remote revert", () => {
  const slotHtml = (rev: string) => `
    <article class="entry" id="item-slot" data-rev="${rev}"><div class="slot-host"><wb-frag data-ref="slot-one"></wb-frag></div><textarea class="reply-input"></textarea></article>`;
  const leaves = [
    { key: "slot", id: "item-slot", html: slotHtml("v1"), slots: ["slot-one"] },
    { key: "hash", id: "item-hash", html: leafMarkup("item-hash", "v1") },
    { key: "safe", id: "safe", html: leafMarkup("safe", "v1") },
  ];
  const f = boardFixture(leaves);
  putFragment(f.dict, "slot-one", '<p class="slot-body" data-slot="one">one</p>');
  const slotRoot = f.byKey.get("slot")!, hashRoot = f.byKey.get("hash")!, safeRoot = f.byKey.get("safe")!;
  // Initial displayed slot fragment is inserted into its host.
  const slotHost = slotRoot.querySelector(".slot-host")!;
  slotHost.appendChild(parseRoot(f.doc, '<p class="slot-body" data-slot="one">one</p>'));
  setDraft(slotRoot.querySelector(".reply-input")!, "slot draft");
  setDraft(hashRoot.querySelector(".reply-input")!, "hash draft");

  const next1 = structuredClone(f.prev);
  next1.th = "0000000000000002";
  next1.nodes.slot!.slots = ["slot-two"];
  putFragment(f.dict, "slot-two", '<p class="slot-body" data-slot="two">two</p>');
  next1.nodes.hash!.ref = "hash-v2";
  putFragment(f.dict, "hash-v2", leafMarkup("item-hash", "v2"));
  next1.nodes.safe!.ref = "safe-v2";
  putFragment(f.dict, "safe-v2", leafMarkup("safe", "v2"));
  const opts = { isProtected: (el: Element) => defaultIsProtected(el), wsT: (k: string) => k };
  const first = patchTopicDOM(f.section.dom, f.prev, next1, f.dict, opts);
  assert.equal(first.status, "deferred");
  assert.deepEqual(first.deferred.sort(), ["hash", "slot"]);
  assert.equal(slotRoot.querySelector(".slot-body")!.getAttribute("data-slot"), "one", "protected slot stays displayed");
  assert.equal(hashRoot.getAttribute("data-rev"), "v1");
  assert.equal(safeRoot.getAttribute("data-rev"), "v2");
  assert.equal(first.appliedProjection!.nodes.slot!.slots![0], "slot-one");
  assert.equal(first.appliedProjection!.nodes.hash!.ref, "hash-v1");

  // Remote revert to displayed hash and slot plus a safe sibling move.
  const reverted = structuredClone(f.prev);
  reverted.th = "0000000000000003";
  reverted.nodes.safe!.ref = "safe-v3";
  putFragment(f.dict, "safe-v3", leafMarkup("safe", "v3"));
  const retry = patchTopicDOM(f.section.dom, first.appliedProjection!, reverted, f.dict, opts);
  assert.equal(retry.status, "deferred", "conflict remains until explicit resolution");
  assert.equal(slotRoot.querySelector(".slot-body")!.getAttribute("data-slot"), "one");
  assert.equal(slotRoot.querySelector(".slot-body")!.parentNode, slotHost, "slot host identity retained");
  assert.equal(hashRoot.getAttribute("data-rev"), "v1");
  assert.equal(safeRoot.getAttribute("data-rev"), "v3");
  assert.equal(conflictBars(slotRoot).length, 1);
  assert.equal(conflictBars(hashRoot).length, 1);
  assert.equal(retry.appliedProjection!.nodes.slot!.slots![0], "slot-one");
  assert.equal(retry.appliedProjection!.nodes.hash!.ref, "hash-v1");
});

test("forceKeys discards conflicts, restores canonical changed markup and removes deleted items", () => {
  const leaves = [
    { key: "a", id: "item-a", html: leafMarkup("item-a", "v1") },
    { key: "b", id: "item-b", html: leafMarkup("item-b", "v1") },
  ];
  const f = boardFixture(leaves);
  const aRoot = f.byKey.get("a")!, field = aRoot.querySelector(".reply-input")!;
  setDraft(field, "draft to discard");
  setDraft(f.byKey.get("b")!.querySelector(".reply-input")!, "deleted draft to discard");
  const next = structuredClone(f.prev);
  next.th = "0000000000000002";
  next.nodes.a!.ref = "a-v2";
  putFragment(f.dict, "a-v2", leafMarkup("item-a", "v2"));
  delete next.nodes.b;
  delete next.items.b;
  next.items_order = next.items_order.filter(k => k !== "b");
  next.nodes.live!.children = ["a"];
  const opts = { isProtected: (el: Element) => defaultIsProtected(el), wsT: (k: string) => k };
  const deferred = patchTopicDOM(f.section.dom, f.prev, next, f.dict, opts);
  assert.equal(deferred.status, "deferred");
  assert.equal(deferred.conflicts.length, 2);
  const release = patchTopicDOM(f.section.dom, deferred.appliedProjection!, next, f.dict, {
    ...opts, forceKeys: new Set(["a", "b"]),
  });
  assert.equal(release.status, "patched");
  assert.equal(f.section.dom.getAttribute("data-th"), next.th);
  const restored = elementById(f.host, "item-a");
  assert.notEqual(restored, aRoot, "explicit resolution replaces the dirty card instead of morphing it");
  assert.equal(restored.getAttribute("data-rev"), "v2");
  assert.equal(conflictBars(restored).length, 0);
  assert.equal(f.host.querySelector("#item-b"), null, "resolved deleted item is removed");
});

test("draft-free pressed choices reset to canonical state without blocking or refreshing", () => {
  const f = boardFixture([{ key: "choice", id: "item-choice", html: choiceLeafMarkup("v1") }]);
  const card = f.byKey.get("choice")!;
  const opt = card.querySelector(".opt")!;
  const btn = card.querySelector(".btn")!;
  const noToggle = card.querySelector("button.no-toggle")!;
  opt.setAttribute("aria-pressed", "true");
  btn.setAttribute("aria-pressed", "true");
  noToggle.setAttribute("aria-pressed", "true");
  card.setAttribute("data-no", "1");
  setActiveElement(f.doc, opt);

  const next = structuredClone(f.prev);
  next.th = "0000000000000002";
  next.nodes.choice!.ref = "choice-v2";
  putFragment(f.dict, "choice-v2", choiceLeafMarkup("v2"));
  const resets: Element[] = [];
  const result = patchTopicDOM(f.section.dom, f.prev, next, f.dict, {
    isProtected: (el: Element) => defaultIsProtected(el),
    wsT: (key: string) => key,
    onChoiceReset: (el: Element) => resets.push(el),
  });

  assert.equal(result.status, "patched", "a focused choice control is not a draft hold");
  assert.deepEqual(result.deferred, []);
  assert.equal(card.getAttribute("data-rev"), "v2");
  assert.equal(card.getAttribute("data-no"), null, "live-only no state is cleared");
  assert.equal(opt.getAttribute("aria-pressed"), "false");
  assert.equal(btn.getAttribute("aria-pressed"), "false");
  assert.equal(noToggle.getAttribute("aria-pressed"), "false");
  assert.deepEqual(resets, [card], "the reset hook runs once for the item leaf");
  assert.equal((f.doc as unknown as { activeElement: TestElement | null }).activeElement, opt, "reset does not move focus");

  const repeat = patchTopicDOM(f.section.dom, result.appliedProjection!, next, f.dict, {
    isProtected: (el: Element) => defaultIsProtected(el),
    wsT: (key: string) => key,
    onChoiceReset: (el: Element) => resets.push(el),
  });
  assert.equal(repeat.status, "patched");
  assert.equal(repeat.mutations, 0, "replaying the applied revision is idempotent");
  assert.deepEqual(resets, [card]);

  // A new revision must still apply while the now-unpressed choice keeps focus.
  const nextV3 = structuredClone(next);
  nextV3.th = "0000000000000003";
  nextV3.nodes.choice!.ref = "choice-v3";
  putFragment(f.dict, "choice-v3", choiceLeafMarkup("v3"));
  const changed = patchTopicDOM(f.section.dom, result.appliedProjection!, nextV3, f.dict, {
    isProtected: (el: Element) => defaultIsProtected(el),
    wsT: (key: string) => key,
    onChoiceReset: (el: Element) => resets.push(el),
  });
  assert.equal(changed.status, "patched", "an unpressed focused choice does not block the next revision");
  assert.equal(card.getAttribute("data-rev"), "v3");
  assert.equal(opt.getAttribute("aria-pressed"), "false");
  assert.deepEqual(resets, [card]);
  assert.equal((f.doc as unknown as { activeElement: TestElement | null }).activeElement, opt);

  // An unrelated sibling revision must not revisit or refresh the choice leaf.
  const sibling = boardFixture([
    { key: "choice", id: "item-choice", html: choiceLeafMarkup("v2") },
    { key: "other", id: "other", html: leafMarkup("other", "v1") },
  ]);
  const siblingCard = sibling.byKey.get("choice")!;
  const siblingOpt = siblingCard.querySelector(".opt")!;
  siblingOpt.setAttribute("aria-pressed", "true");
  const siblingNext = structuredClone(sibling.prev);
  siblingNext.th = "0000000000000003";
  siblingNext.nodes.other!.ref = "other-v2";
  putFragment(sibling.dict, "other-v2", leafMarkup("other", "v2"));
  const siblingResets: Element[] = [];
  const siblingResult = patchTopicDOM(sibling.section.dom, sibling.prev, siblingNext, sibling.dict, {
    isProtected: (el: Element) => defaultIsProtected(el),
    wsT: (key: string) => key,
    onChoiceReset: (el: Element) => siblingResets.push(el),
  });
  assert.equal(siblingResult.status, "patched");
  assert.equal(sibling.byKey.get("other")!.getAttribute("data-rev"), "v2");
  assert.equal(siblingCard.getAttribute("data-rev"), "v2");
  assert.equal(siblingOpt.getAttribute("aria-pressed"), "true", "unrelated revisions do not refresh the choice leaf");
  assert.deepEqual(siblingResets, []);
});

test("draft-free reset does not clear a typed conflict or its copyable state", () => {
  const f = boardFixture([{ key: "choice", id: "item-choice", html: choiceLeafMarkup("v1") }]);
  const card = f.byKey.get("choice")!;
  const choice = card.querySelector(".opt")!;
  choice.setAttribute("aria-pressed", "true");
  const field = card.querySelector("textarea")!;
  setDraft(field, "typed answer");
  const next = structuredClone(f.prev);
  next.th = "0000000000000002";
  next.nodes.choice!.ref = "choice-v2";
  putFragment(f.dict, "choice-v2", choiceLeafMarkup("v2"));

  let resets = 0;
  const result = patchTopicDOM(f.section.dom, f.prev, next, f.dict, {
    isProtected: (el: Element) => defaultIsProtected(el),
    wsT: (key: string) => key,
    onChoiceReset: () => { resets++; },
  });
  assert.equal(result.status, "deferred");
  assert.equal(choice.getAttribute("aria-pressed"), "true");
  assert.equal(fieldValue(field), "typed answer");
  assert.equal(localDraftText(card.dom), "yes\ntyped answer");
  assert.equal(result.conflicts.length, 1);
  assert.equal(card.querySelectorAll("." + CONFLICT_CLASS).length, 1);
  assert.ok(card.querySelector(".wb-csr-conflict-copy"));
  assert.equal(resets, 0);
});

test("a static reply label update skips layout only for an unchanged reply bar and placement", () => {
  const { prev } = boardFixture([]);
  prev.nodes.topic!.children = ["head", "live", "treply"];
  prev.nodes.head = { kind: "head", ref: "title", match: ".tophead" };
  prev.nodes.treply = { kind: "static", ref: "bar", match: ".wb-treply" };
  const renamed = structuredClone(prev);
  renamed.th = "0000000000000002";
  renamed.label = "Revised title";
  renamed.nodes.head!.ref = "new-title";
  renamed.nodes.treply!.ref = "new-bar";
  assert.deepEqual(boardJson.boardUpdateFacts(prev, renamed), { layout: false, arrivals: [] });

  function requiresLayout(change: (topic: TopicProjection) => void) {
    const next = structuredClone(renamed);
    change(next);
    assert.equal(boardJson.boardUpdateFacts(prev, next).layout, true);
  }
  requiresLayout(t => { t.label = prev.label; });
  requiresLayout(t => { t.name = "another"; });
  requiresLayout(t => { t.closed = true; });
  requiresLayout(t => { t.nodes.treply!.match = ".other"; });
  requiresLayout(t => { t.nodes.treply!.kind = "input"; });
  requiresLayout(t => { t.nodes.treply!.children = ["preview"]; });
  requiresLayout(t => { t.nodes.treply!.slots = ["body"]; });
  requiresLayout(t => { t.nodes.topic!.children = ["head", "treply", "live"]; });
  requiresLayout(t => { t.nodes.topic!.ref = "updated-shell"; });
  requiresLayout(t => { t.nodes.live!.ref = "changed-sibling"; });
  const missing = structuredClone(prev);
  missing.nodes.topic!.children!.pop();
  delete missing.nodes.treply;
  assert.equal(boardJson.boardUpdateFacts(missing, renamed).layout, true);
  assert.equal(boardJson.boardUpdateFacts(renamed, missing).layout, true);
});

test("history order changes affect layout independently of applied items", () => {
  const { prev } = boardFixture([]);
  prev.entries_order = ["e1", "e2"];
  const next = structuredClone(prev);
  next.th = "0000000000000002";
  assert.equal(boardJson.historyOrderChanged(undefined, next), false);
  assert.equal(boardJson.historyOrderChanged(prev, next), false);
  assert.equal(boardJson.boardUpdateFacts(prev, next).layout, false);
  for (const order of [["e2", "e1"], ["e1"], ["e1", "e2", "e3"]]) {
    next.entries_order = order;
    assert.equal(boardJson.historyOrderChanged(prev, next), true);
    assert.deepEqual(boardJson.boardUpdateFacts(prev, next), { layout: true, arrivals: [] });
    assert.equal(boardJson.appliedItemsChanged(prev, next), false);
  }
});

test("applied items compare ordered active and settled facts even under a retained hash", () => {
  const { prev } = boardFixture(["a", "b"].map(key => ({ key, id: key, html: leafMarkup(key, "v1") })));
  prev.settled_items = ["c", "d"].map(id => ({ id, class: "policy", status: "answered" }));
  assert.equal(boardJson.appliedItemsChanged(undefined, undefined), false);
  assert.equal(boardJson.appliedItemsChanged(undefined, prev), true);
  assert.equal(boardJson.appliedItemsChanged(prev, structuredClone(prev)), false);
  const changes: Array<(topic: TopicProjection) => void> = [
    t => t.items_order.reverse(), t => t.items_order.pop(), t => delete t.items.a,
    t => t.items.a!.node = "new", t => t.items.a!.class = "check",
    t => t.items.a!.status = "assumed", t => t.items.a!.entry = "e1",
    t => t.settled_items.reverse(), t => t.settled_items.pop(),
    t => t.settled_items[0]!.node = "old", t => t.settled_items[0]!.class = "check",
    t => t.settled_items[0]!.status = "assumed",
  ];
  for (const change of changes) {
    const next = structuredClone(prev);
    change(next);
    assert.equal(boardJson.appliedItemsChanged(prev, next), true, String(change));
    assert.equal(boardJson.historyOrderChanged(prev, next), false);
  }
});

test("omitted held matches false for both patch protection and form binding", () => {
  const { prev, section, dict } = boardFixture([{ key: "a", id: "a", html: leafMarkup("a", "v1") }]);
  for (const held of [false, true]) {
    const next = structuredClone(prev);
    next.items.a!.held = held;
    assert.equal(boardJson.appliedItemsChanged(prev, next), held);
    const result = patchTopicDOM(section.dom, prev, next, dict, { isProtected: () => true, wsT: key => key });
    assert.equal(result.status, held ? "deferred" : "patched");
    assert.deepEqual(result.deferred, held ? ["a"] : []);
    assert.equal(boardJson.appliedItemsChanged(prev, result.appliedProjection!), false);
  }
});

test("unchanged projections perform zero mutations and keep node identity", () => {
  const f = boardFixture([
    { key: "a", id: "item-a", html: leafMarkup("item-a", "v1") },
    { key: "b", id: "item-b", html: leafMarkup("item-b", "v1") },
  ]);
  const before = f.host.children.slice(), aRoot = f.byKey.get("a")!, bRoot = f.byKey.get("b")!;
  const same = structuredClone(f.prev);
  const res = patchTopicDOM(f.section.dom, f.prev, same, f.dict, {
    isProtected: () => true, wsT: (k: string) => k,
  });
  assert.equal(res.status, "patched");
  assert.equal(res.mutations, 0);
  assert.deepEqual(res.deferred, []);
  assert.deepEqual(res.conflicts, []);
  assert.equal(f.host.children[0], aRoot);
  assert.equal(f.host.children[1], bRoot);
  assert.deepEqual(f.host.children, before);
  assert.equal(f.section.dom.getAttribute("data-th"), f.prev.th);
});

function frameMarkup(key: string, srcdoc: string): string {
  return `<div class="doc-frame" data-doc-key="${key}" data-sandbox="allow-scripts" data-srcdoc="${srcdoc}"></div>`;
}

/** An ask card with two view frames, both mounted as the dashboard does it. */
function framedCard(srcdocs: [string, string], cls: string, extra: string) {
  const html = (docs: [string, string], klass: string, more: string): string =>
    `<article class="${klass}" id="item-a"><div class="ctx md"><p class="body"></p>` +
    frameMarkup("item:1:why:card:0", docs[0]) + frameMarkup("item:1:why:card:1", docs[1]) + `${more}</div></article>`;
  const f = boardFixture([{ key: "a", id: "item-a", html: html(["one", "two"], "card", "") }]);
  const card = f.byKey.get("a")!, ctx = card.querySelector(".ctx")!;
  const frames = ctx.querySelectorAll(".doc-frame").map(placeholder => {
    const frame = f.doc.createElement("iframe");
    for (const [name, value] of placeholder.attributes) if (name !== "data-sandbox") frame.setAttribute(name, value);
    frame.setAttribute("sandbox", "allow-scripts");
    ctx.insertBefore(frame, placeholder);
    ctx.removeChild(placeholder);
    return frame;
  });
  const next = structuredClone(f.prev);
  next.th = "0000000000000002";
  next.nodes.a!.ref = "a-v2";
  putFragment(f.dict, "a-v2", html(srcdocs, cls, extra));
  const result = patchTopicDOM(f.section.dom, f.prev, next, f.dict, { isProtected: () => false, wsT: (k: string) => k });
  assert.equal(result.status, "patched");
  return { card, ctx, frames, inserted: result.inserted as unknown as TestElement[] };
}

test("unchanged mounted view frames survive a card morph in place", () => {
  const r = framedCard(["one", "two"], "card wb-held", '<p class="added"></p>');
  assert.equal(r.card.getAttribute("class"), "card wb-held");
  assert.equal(r.card.querySelector(".ctx"), r.ctx, "parent is not replaced");
  assert.deepEqual(r.ctx.querySelectorAll(".doc-frame"), r.frames);
  assert.ok(r.ctx.querySelector(".added"));
  assert.equal(r.inserted.some(el => el.matches(".doc-frame")), false);
});

test("a changed view document replaces only its own frame with the placeholder", () => {
  const r = framedCard(["one", "changed"], "card", "");
  const after = r.ctx.querySelectorAll(".doc-frame");
  assert.equal(r.card.querySelector(".ctx"), r.ctx);
  assert.equal(after.length, 2);
  assert.equal(after[0], r.frames[0], "unchanged sibling frame keeps its identity");
  assert.equal(after[1]!.tagName, "DIV");
  assert.equal(after[1]!.getAttribute("data-srcdoc"), "changed");
  assert.deepEqual(r.inserted, [after[1]]);
});

// Drive real keyed admission and explicit conflict release. Only the host placement and
// region/frame queues are synchronous test doubles, drained at causal barriers.
function retainedDraftFixture() {
  const f = boardFixture(["1", "2"].map(id => ({
    key: "item-" + id, id: "item-" + id, html: leafMarkup("item-" + id, "v1"),
  })));
  const { doc, section, prev, dict } = f;
  // Use the production ask group so a failed locate can recover its
  // mounted keys after the conflict retires the old applied projection.
  f.host.className = "wb-asks";
  prev.nodes.topic!.children = ["asks"];
  prev.nodes.asks = { ...prev.nodes.live!, kind: "asks", ref: "asks", match: ".wb-asks" };
  delete prev.nodes.live;
  for (const key of prev.items_order) prev.nodes[key]!.kind = "card";
  putFragment(dict, "asks", '<div class="wb-asks"><wb-children></wb-children></div>');
  const card = f.byKey.get("item-1")!, sibling = f.byKey.get("item-2")!;
  card.setAttribute("data-id", "1");
  const field = card.querySelector("textarea")!;
  setDraft(field, "local");
  const choice = doc.createElement("button");
  choice.className = "opt";
  choice.setAttribute("data-opt", "yes");
  choice.setAttribute("aria-pressed", "true");
  card.appendChild(choice);
  const check = doc.createElement("input");
  Object.assign(check, { type: "checkbox", defaultChecked: false, checked: true });
  card.appendChild(check);
  const saved = { key: "item:1", topic: "alpha", text: "note", updatedAt: 1 };
  const notes = new Map([[saved.key, saved]]);
  const copied: string[] = [];
  let write = Promise.resolve();
  const selection = setSelection(doc, sibling);
  selection.collapse();
  Object.assign(doc.doc.defaultView!, {
    navigator: { clipboard: { writeText(text: string) { copied.push(text); return write; } } },
  });
  Object.assign(doc, { getElementById: (id: string) => doc.querySelector(`[id="${id}"]`) });
  const noop = () => {};
  const queued: Array<() => void> = [], reset: Array<() => void> = [];
  const ctx: vm.Context = vm.createContext({
    doc, framed: false, deferred: null, boardDragHeld: null, boardFailed: null,
    virtualDropCollapsed: noop, virtualPrune: noop, anchorRelayout: noop, vpBindSec: noop,
    math: noop, mermaid: noop, restoreOpen: noop, fmtTimes: noop, sweepOutImgs: noop, mountFrames: noop,
    WsCards: { syncTopicCounts: noop, toolbar: () => null, docked: () => [], weave: (board: Node[]) => ({ board }), settle: noop },
    virtualFindTopic: () => null, editing: () => false,
    onSessionReset: (fn: () => void) => reset.push(fn),
    wsT: (key: string) => key, pageHidden: () => false, boardBoxes: () => [doc.body],
    inBoard: (el: TestElement) => doc.body.contains(el), region: () => doc.body,
    anchorNode: () => doc.body.firstElementChild, anchorVisibleCards: () => [section],
    q: (sel: string, root: TestElement) => root.querySelectorAll(sel.replace("input:not(:disabled)", "input")),
    frag(html: string) { const el = doc.createElement("div"); el.innerHTML = html; return el; },
    WsBoardNotes: { get: notes.get.bind(notes), delete: notes.delete.bind(notes), entries: () => [...notes.values()] },
    WsBoardSelection: { frameIn: () => false, activeIn: selectionIn },
    BoardScroll: { beginUpdate: () => ({ gen: 1 }), generation: () => 1, commitUpdate: noop },
    syncBoardNote: noop, indexFrames: noop, bindCapsuleNotes: noop, applySent: noop, syncChips: noop,
    requestAnimationFrame: (fn: () => void) => queued.push(fn),
    queueRegionApply: (ev: { hash: string; html: unknown }) => queued.push(() => ctx.swap("board", ev.hash, ev.html)),
    pendingRegions: new Map(),
    wsWritePhase(fn: () => void) {
      queued.push(fn);
      return { cancel() { const i = queued.indexOf(fn); if (i >= 0) queued.splice(i, 1); } };
    },
    boardSwapIsolated(hash: string, html: unknown) { ctx.swap("board", hash, html); },
    swap(_region: string, hash: string, html: unknown) {
      const apply = ctx.boardJsonPrepare(hash, html);
      if (apply) return apply();
      assert.equal(ctx.boardJsonActive, false);
      ctx.boardLatest = { hash, html };
      const staged = ctx.boardStageInput(html);
      const [next] = ctx.boardNodes(staged, { "t:alpha": doc.body.firstElementChild });
      if (next !== doc.body.firstElementChild) {
        section.dom.remove();
        section.isConnected = false;
        if (next) doc.body.appendChild(next);
      }

    },
  });
  ctx.window = ctx;
  const { readAssetSource } = createRequire(import.meta.url)("../../../internal/wsdashboard/testdata/asset-source.cjs");
  const asset = (name: string): string => readAssetSource("wsdashboard", "dashboard-board" + name + ".js");
  const board = asset("");
  vm.runInContext(board.slice(board.indexOf("  var boardSeen ="), board.indexOf("  // boardSeed takes")) +
    board.slice(board.indexOf("  function boardNodes(")) + asset("-staging") + asset("-json"), ctx);
  ctx.boardJsonModule = boardJson;
  ctx.boardJsonComposition = createCompositionTracker(doc.doc);
  ctx.boardJsonCreate();
  const ctrl = ctx.boardJsonCtrl as boardJson.BoardJsonController;
  putFragment(dict, "root", '<section class="topic" data-topic="alpha"><wb-children></wb-children></section>');
  putFragment(dict, "shell", "");
  function snapshot(rev: string, alpha?: TopicProjection): boardJson.BoardJsonSnapshot {
    return { rev, topic_order: alpha ? ["alpha"] : [], topics: alpha ? { alpha } : {},
      content_dict: Object.fromEntries(dict),
      board_shell: { ref: "shell", mermaid: false, math: false, count_policy: 0, count_acks: 0, lazy_history: true } };
  }
  function receive(event: boardJson.BoardJsonSnapshot | boardJson.BoardJsonDelta) {
    const input = ctx.boardJsonReceive(event, "topics" in event);
    assert.ok(input);
    ctx.swap("board", input.rev, input);
  }
  ctx.boardSeen["t:alpha"] = prev.th;
  receive(snapshot("initial", prev));
  const changed = structuredClone(prev);
  changed.th = "0000000000000002";
  changed.nodes["item-1"]!.ref = "changed";
  putFragment(dict, "changed", leafMarkup("item-1", "v2"));
  receive({ base_rev: "initial", rev: "changed", topic_upserts: { alpha: changed }, content_dict: Object.fromEntries(dict) });
  const bar = conflictBars(card)[0]!;
  assert.ok(bar);
  function stage(kind: string) {
    if (kind === "delta") {
      receive({ base_rev: "changed", rev: "removed", topic_order: [], topic_removes: ["alpha"] });
    } else if (kind === "snapshot") {
      receive(snapshot("removed"));
    } else if (kind === "fallback") {
      const latest = structuredClone(changed);
      latest.th = "0000000000000003";
      latest.nodes["item-1"]!.ref = "latest";
      putFragment(dict, "latest", leafMarkup("item-1", "v3"));
      f.host.className = "unexpected";
      receive(snapshot("replacement", latest));
      assert.equal(ctx.boardJsonStats.fallback, 1);
    } else {
      ctx.boardJsonDowngrade();
      ctx.swap("board", "legacy", { order: [], topics: {}, hashes: {}, before: [], after: [] });
    }
    assert.equal(ctrl.stats().appliedCount, 0);
    assert.deepEqual(Object.keys(ctrl.retryDeferred()), []);
    assert.equal(ctx.boardApplyPending(), false, "explicit apply preserves held draft");
    assert.equal(ctx.boardPending.alpha, "edit");
    assert.equal(doc.body.firstElementChild, section);
    assert.equal(conflictBars(card)[0], bar);
  }
  function click(action: string) { bar.querySelector(".wb-csr-conflict-" + action)!.emit("click"); }
  function drain() {
    // Let the failed locator recover before the queued retry. Dismissal
    // must have cleared the live draft even while the group was malformed.
    if (f.host.className === "unexpected") f.host.className = "wb-asks";
    for (let i = 0; i < 2; i++) for (const fn of queued.splice(0)) fn();
    assert.equal(queued.length, 0);
  }
  function startCopy() {
    let resolve!: () => void;
    write = new Promise<void>(done => { resolve = done; });
    click("copy");
    return async () => { resolve(); await write; await Promise.resolve(); };
  }
  return { ctx, ctrl, doc, field, card, sibling, saved, notes, copied, section, bar, stage, click, drain, startCopy,
    reset: () => reset.forEach(fn => fn()), snapshot, changed };
}

for (const kind of ["delta", "snapshot", "fallback", "downgrade"]) {
  for (const action of ["copy", "dismiss"]) {
    test(`retained draft resolves via ${action} after ${kind}`, async () => {
      const f = retainedDraftFixture();
      f.stage(kind);
      if (action === "copy") {
        const finish = f.startCopy();
        assert.deepEqual(f.copied, ["yes\nlocal\nok\nnote"]);
        assert.equal(f.notes.size, 1);
        assert.equal(f.ctx.boardPending.alpha, "edit");
        await finish();
      } else {
        f.click("dismiss");
        assert.deepEqual(f.copied, []);
      }
      assert.equal(f.notes.size, 0);
      assert.equal(localDraftText(f.card.dom), null);
      assert.equal(conflictBars(f.card).length, 0);
      f.drain();
      assert.deepEqual(Object.keys(f.ctx.boardPending), []);
      assert.equal(f.ctx.wbPill.pending, undefined);
      assert.equal(f.section.parentNode === f.doc.body, kind === "fallback");
      const active = f.doc.querySelectorAll('[id="item-1"]');
      assert.equal(active.length, kind === "fallback" ? 1 : 0);
      if (kind === "fallback") assert.equal(active[0]!.getAttribute("data-rev"), "v3");
    });
  }
}

test("retained draft release preserves sibling controls, selection and IME until their own release", () => {
  const f = retainedDraftFixture();
  f.stage("delta");
  const other = f.sibling.querySelector("textarea")!;
  setDraft(other, "keep");
  const selection = setSelection(f.doc, f.sibling);
  f.doc.emit("compositionstart", { target: other });
  f.ctx.virtualComposing = new WeakRef(other);
  f.click("dismiss");
  f.drain();
  assert.equal(f.ctx.boardPending.alpha, "selection");
  assert.equal(fieldValue(other), "keep");
  assert.equal(f.doc.body.firstElementChild, f.section);
  assert.equal(f.ctx.boardJsonComposition.isComposing(f.sibling), true);
  selection.collapse();
  assert.equal(f.ctx.boardApplyPending(), false);
  assert.equal(f.ctx.boardPending.alpha, "edit");
  setDraft(other, "");
  assert.equal(f.ctx.boardApplyPending(), false);
  f.ctx.virtualComposing = null;
  f.doc.emit("compositionend", { target: other });
  f.drain();
  assert.equal(f.ctx.wbPill.pending, undefined);
  assert.equal(f.doc.body.children.length, 0);
});

test("retained draft rejects changed or stale clipboard owners", async () => {
  for (const reason of ["text", "revision", "composition", "selection", "detached", "session", "reused", "downgrade"]) {
    const f = retainedDraftFixture();
    f.stage("snapshot");
    const finish = f.startCopy();
    assert.equal(f.copied.length, 1);
    if (reason === "text") setDraft(f.field, "new draft");
    if (reason === "revision") f.saved.updatedAt++;
    if (reason === "composition") f.doc.emit("compositionstart", { target: f.field });
    if (reason === "selection") setSelection(f.doc, f.card);
    if (reason === "detached") f.section.dom.remove();
    if (reason === "session") f.reset();
    if (reason === "reused") {
      assert.ok(f.ctrl.applySnapshot(f.snapshot("new", f.changed)).ok);
      const replacement = parseRoot(f.doc, f.ctrl.assembleTopic("alpha")!);
      f.doc.body.insertBefore(replacement, f.section);
      assert.ok(f.ctrl.adopt(replacement.dom));
    }
    if (reason === "downgrade") f.ctx.boardJsonDowngrade();
    await finish();
    if (["detached", "session", "reused", "composition", "selection"].includes(reason)) f.click("dismiss");
    assert.equal(f.notes.size, 1, reason);
    assert.equal(conflictBars(f.card)[0], f.bar, reason);
    assert.equal(fieldValue(f.field), reason === "text" ? "new draft" : "local", reason);
  }
});

// Use the classic adapter's real receive/prepare/write boundary and counters.
// The card placement stub records planned slots. Chromium exercises actual moves.
function transitionFixture() {
  const { makeTopic, appendHistory, loadVirtualWorld } = createRequire(import.meta.url)(
    "../../../internal/wsdashboard/testdata/board-virtualize-harness.cjs",
  );
  function panel(id: string, current: boolean, open = true) {
    return `<article id="${id}" data-entry="${id}" data-panel="p1"><div class="entry-panel" ${current ? 'id="p1"' : ""}${open ? ' data-open=""' : ""}>` +
      `<button type="button" class="entry-panel-head" data-version="${id}" aria-expanded="${open}"></button>` +
      `<span class="entry-panel-tools"><button type="button" class="pchev" aria-expanded="${open}"></button>` +
      (current ? '<button class="pfmention" data-bpc-key="panel:alpha:p1" data-bpc-trigger=""></button>' : "") + "</span>" +
      `<div class="doc-body entry-body"${open ? "" : ' hidden=""'}></div></div></article>`;
  }
  const { section, prev, doc, dict } = boardFixture([{ key: "e1", id: "e1", html: panel("e1", true) }]);
  prev.items = {};
  prev.items_order = [];
  prev.entries_order = ["e1"];
  prev.entries.e1 = prev.entries.p1 = { node: "e1", kind: "panel", panel: "p1", current: true };
  putFragment(dict, "root", '<section class="topic" data-topic="alpha"><wb-children></wb-children></section>');
  putFragment(dict, "shell", "");
  const beta = makeTopic("beta", { rev: prev.th, detailOpen: true });
  beta.ownerDocument = doc;
  const head = beta.firstElementChild;
  head.ownerDocument = doc;
  head.replaceChildren = (...nodes: TestElement[]) => {
    for (const child of head.children) head.removeChild(child);
    for (const child of nodes) head.appendChild(child);
  };
  const { host } = appendHistory(beta, 3);
  host._wbRangeSettled = "1\nsession\nboard\n" + prev.th;
  const other: TopicProjection = {
    ...prev, name: "beta", label: "beta", entries: {}, entries_order: [],
    nodes: {
      topic: { kind: "topic", ref: "beta", match: "section.topic", children: ["head", "body", "history"] },
      head: { kind: "head", ref: "head", match: ".tophead" },
      body: { kind: "doc", ref: "body", match: ".tdoc" },
      history: { kind: "stream", ref: "history", match: ".wb-history" },
    },
  };
  putFragment(dict, "beta", '<section class="topic" data-topic="beta"><wb-children></wb-children></section>');
  putFragment(dict, "head", head.outerHTML);
  putFragment(dict, "body", beta.children[1].outerHTML);
  putFragment(dict, "history", host.outerHTML);
  const { ctx, board } = loadVirtualWorld([section, beta]);
  const placements: Node[][] = [], swaps: string[] = [];
  const commits: number[] = [];
  const commit = ctx.BoardScroll.commitUpdate;
  ctx.BoardScroll.commitUpdate = (token: { reason: string; arrivals?: number }) => {
    if (token.reason === "board") commits.push(token.arrivals ?? 0);
    commit(token);
  };
  const noop = () => {};
  Object.assign(ctx, {
    boardLatest: null, boardRendered: null, boardSeen: {}, boardSwapGen: 0, boardHome: noop, boardApplyPending: noop,
    onSessionReset: noop, wsT: (key: string) => key, math: noop, bindCapsuleNotes: noop, syncChips: noop,
    frag: (html: string) => ({ firstElementChild: parseRoot(doc, html) }), editing: () => false,
    boardOwn: {}, boardAdmitUserCloses: noop,
    boardApplied: noop, pageHidden: () => false,
    anchorRelayout: noop, anchorNode: (key: string) => key === "t:alpha" ? section : beta,
    q: (sel: string, root: Element) => root.querySelectorAll(sel),
    swap: (_region: string, hash: string) => swaps.push(hash),
    queueRegionApply: ({ hash, html }: { hash: string; html: unknown }) => ctx.boardJsonPrepare(hash, html)(),
  });
  ctx.doc.addEventListener = noop;
  ctx.wbHistory.evictedEntries = () => [];
  ctx.wbHistory.capture = () => [{ loaded: ["e1"], pending: [], rows: ["e1", "e2", "e3"] }];
  board.moveBefore = board.insertBefore;
  Object.assign(ctx.WsCards, {
    toolbar: () => null, docked: () => [], weave: (nodes: Node[]) => ({ board: nodes, pins: [] }),
    settle: (_board: Element, plan: { board: Node[] }) => placements.push(plan.board),
  });
  const assets = createRequire(import.meta.url)("../../../internal/wsdashboard/testdata/asset-source.cjs");
  for (const name of ["dashboard-board-staging-keep.js", "dashboard-board-json.js"]) {
    vm.runInContext(assets.readAssetSource("wsdashboard", name), ctx);
  }
  ctx.boardJsonModule = boardJson;
  ctx.boardJsonComposition = boardJson.createCompositionTracker(doc.doc);
  ctx.boardJsonCreate();
  const ctrl = ctx.boardJsonCtrl as boardJson.BoardJsonController;
  const initial = ctx.boardJsonReceive({
    rev: "bj1:r1", topic_order: ["alpha", "beta"], topics: { alpha: prev, beta: other },
    board_shell: { ref: "shell", mermaid: false, math: false, count_policy: 0, count_acks: 0, lazy_history: true },
    content_dict: Object.fromEntries(dict),
  } satisfies boardJson.BoardJsonSnapshot, true);
  assert.ok(initial);
  ctx.boardJsonPrepare(initial.rev, initial)();

  function version(open = true) {
    const next = structuredClone(prev);
    next.th = "0000000000000002";
    next.entries_order = ["e1", "e2", "e3"];
    next.entries.e1 = { node: "e1", kind: "panel", panel: "p1", historical: true };
    next.entries.e2 = next.entries.p1 = { node: "e2", kind: "panel", panel: "p1", current: true };
    next.entries.e3 = { node: "e3", kind: "log" };
    next.nodes.live!.children = next.entries_order;
    next.nodes.e1!.ref = "historical";
    next.nodes.e2 = { kind: "entry", ref: "current", match: "#e2" };
    next.nodes.e3 = { kind: "entry", ref: "log", match: "#e3" };
    putFragment(dict, "historical", panel("e1", false, false));
    putFragment(dict, "current", panel("e2", true, open));
    putFragment(dict, "log", '<article id="e3" data-entry="e3">safe</article>');
    return next;
  }
  function header() {
    const next = structuredClone(other);
    next.th = "0000000000000003";
    next.nodes.head!.ref = "new-head";
    putFragment(dict, "new-head", '<div class="tophead" data-rev="v2"><span class="updated"></span></div>');
    return next;
  }
  function receive(changes: Partial<boardJson.BoardJsonDelta>) {
    const delta = { base_rev: ctrl.rev()!, rev: "bj1:r" + (ctx.boardJsonStats.deltas + 2),
      content_dict: Object.fromEntries(dict), ...changes };
    const input = ctx.boardJsonReceive(delta, false);
    assert.ok(input);
    return { input, delta, write: ctx.boardJsonPrepare(input.rev, input) };
  }
  return { ctrl, ctx, stats: ctx.boardJsonStats, initial, placements, swaps, commits, receive, version, header, section, beta, head, host, doc };
}

test("canonical arrivals omit system folds, historical panels and aliases and count paired replies once", () => {
  const { initial, version } = transitionFixture();
  const previous: TopicProjection = initial.projections.alpha;
  const next = version();
  next.entries_order.push("fold", "old");
  next.entries.fold = { node: "fold", kind: "system" };
  next.entries.old = { node: "old", kind: "panel", historical: true };
  next.entries.p1!.parent = "e2";
  next.entries.e4 = { node: "e2", kind: "reply", parent: "e2" };
  next.pairings = { e4: { reply: "e4", panel: "p1", panel_entry: "e2", anchor: "e4" } };
  assert.deepEqual(boardJson.boardUpdateFacts(previous, next), { layout: true, arrivals: ["e2", "e3", "e4"] });
  const standalone = structuredClone(next);
  standalone.th = "0000000000000003";
  standalone.entries_order.push("e4");
  standalone.entries.e4 = { node: "e4", kind: "reply" };
  assert.deepEqual(boardJson.boardUpdateFacts(previous, standalone).arrivals, ["e2", "e3", "e4"]);
  assert.deepEqual(boardJson.boardUpdateFacts(next, standalone), { layout: true, arrivals: [] });
  const rewritten = structuredClone(next);
  rewritten.th = "0000000000000004";
  rewritten.nodes.e3!.slots = ["new-body"];
  assert.deepEqual(boardJson.boardUpdateFacts(next, rewritten), { layout: true, arrivals: [] });
});

test("board update facts count new 1-line fold run members as arrivals", () => {
  const { initial, version } = transitionFixture();
  const previous: TopicProjection = initial.projections.alpha;
  const next = version();
  next.entries.e2 = { node: "e2", kind: "log", fold: "system:e1" };
  next.entries.e3 = { node: "e3", kind: "system", fold: "system:e1" };
  next.entries.e4 = { node: "e4", kind: "log", fold: "system:e1", historical: true };
  assert.deepEqual(boardJson.boardUpdateFacts(previous, next).arrivals, ["e2"]);
  assert.deepEqual(boardJson.boardUpdateFacts(next, structuredClone(next)).arrivals, []);
});

test("adapter retires stale, disposed and duplicate writes without losing dirty arrivals", () => {
  const { ctx, initial, version, receive, commits, header } = transitionFixture();
  const alpha = version();
  const stale = receive({ topic_upserts: { alpha } });
  const current = receive({ topic_upserts: { beta: header() } });
  assert.equal(ctx.boardLatest.html.projections.alpha, initial.projections.alpha);
  assert.equal(current.input.projections.alpha, alpha);
  assert.deepEqual([...ctx.boardJsonDirty], ["alpha", "beta"]);
  stale.write();
  current.write.dispose();
  current.write();
  assert.deepEqual(commits, [0, 0]);
  assert.equal(ctx.BoardScroll.keeping(), null);
  const retry = ctx.boardJsonPrepare(current.input.rev, current.input);
  retry();
  retry();
  retry.dispose();
  assert.equal(ctx.boardLatest.html, current.input);
  assert.equal(ctx.boardJsonDirty.size, 0);
  assert.deepEqual(commits, [0, 0, 2]);
  assert.equal(ctx.BoardScroll.keeping(), null);
});

test("adapter patches a panel version and historical alias without legacy replacement", () => {
  const { section, stats, receive, version, ctrl, swaps } = transitionFixture();
  const shell = elementById(section, "p1");
  const next = version();
  const article = elementById(section, "e1"), body = article.querySelector(".entry-body");
  receive({ topic_upserts: { alpha: next } }).write();
  assert.equal(elementById(section, "e1"), article);
  assert.equal(article.querySelector(".entry-body"), body);
  assert.deepEqual([stats.slow, stats.slowReasons.panelVersion, stats.fallback, swaps.length], [0, 0, 0, 0]);
  assert.deepEqual([stats.patched, stats.inserted, stats.mutations], [1, 2, 4]);
  assert.equal(elementById(section, "p1"), shell);
  assert.equal(shell.parentNode?.id, "e2");
  assert.equal(shell.firstElementChild?.getAttribute("data-version"), "e2");
  assert.equal(elementById(section, "e1").querySelector("#p1"), null);
  assert.equal(ctrl.applied("alpha"), ctrl.topic("alpha"));
  assert.equal(section.getAttribute("data-th"), next.th);
});

test("an open panel note follows its key in the loaded Overview preview without blocking a version", () => {
  const { ctx, section, receive, version, doc, swaps } = transitionFixture();
  const shell = elementById(section, "p1"), pen = shell.querySelector(".pfmention")!;
  pen.setAttribute("aria-expanded", "true");
  const target = { key: "panel:alpha:p1", anchorEl: pen, anchorSelector: 'button[data-bpc-key="panel:alpha:p1"]' };
  const popup = { isOpen: () => true, currentTarget: () => target, getValue: () => "unsent",
    _scheduleRepositionOnFrame() { positions++; } };
  let positions = 0, syncs = 0;
  ctx.BoardPopupComposer = { shared: () => popup };
  ctx.WsOverview = { holding: () => true, previewNode: () => section,
    syncPlaceholder(node: TestElement) { assert.equal(node, section); syncs++; } };
  ctx.doc.getElementById = (id: string) => elementById(section, id);
  const editor = doc.createElement("textarea");
  doc.body.appendChild(editor);
  setActiveElement(doc, editor);
  receive({ topic_upserts: { alpha: version() } }).write();
  assert.equal(shell.parentNode?.id, "e2");
  assert.notEqual(target.anchorEl, pen);
  assert.equal(target.anchorEl, shell.querySelector(".pfmention"));
  assert.equal(target.anchorEl.getAttribute("aria-expanded"), "true");
  assert.equal(doc.doc.activeElement, editor.dom);
  assert.deepEqual([positions, syncs, swaps.length], [1, 1, 0]);
});

test("a later revision-only event rechecks a held panel after missed frame, IME or draft release", () => {
  for (const source of ["frame", "ime", "draft"]) {
    const { ctx, section, receive, version, doc, commits } = transitionFixture();
    const shell = elementById(section, "p1");
    const field = doc.createElement("textarea");
    shell.appendChild(field);
    let held = true;
    ctx.WsBoardSelection = { frameIn: (el: TestElement) => source === "frame" && held && el === shell,
      activeIn: () => source === "frame" && held };
    if (source === "ime") doc.emit("compositionstart", { target: field });
    if (source === "draft") setDraft(field, "local");
    receive({ topic_upserts: { alpha: version() } }).write();
    assert.equal(shell.parentNode?.id, "e1", source);
    assert.equal(ctx.boardPending.alpha, source === "frame" ? "selection" : "edit");
    held = false;
    if (source === "ime") doc.emit("compositionend", { target: field });
    setDraft(field, "");
    receive({}).write();
    assert.equal(shell.parentNode?.id, "e2", source);
    assert.deepEqual(Object.keys(ctx.boardPending), []);
    assert.deepEqual(commits, [2, 0]);
  }
});

test("a transferred panel keeps the reader's fold on its header, chevron and body", () => {
  for (const open of [true, false]) {
    const { section, stats, receive, version } = transitionFixture();
    const shell = elementById(section, "p1");
    if (!open) shell.removeAttribute("data-open");
    // The new version arrives with the opposite fold on every part.
    receive({ topic_upserts: { alpha: version(!open) } }).write();
    assert.deepEqual([stats.slow, stats.fallback], [0, 0]);
    assert.equal(elementById(section, "p1"), shell);
    assert.equal(shell.parentNode?.id, "e2");
    assert.equal(shell.hasAttribute("data-open"), open);
    for (const button of [":scope > .entry-panel-head", ":scope > .entry-panel-tools > .pchev"]) {
      assert.equal(shell.querySelector(button)?.getAttribute("aria-expanded"), String(open), button);
    }
    assert.equal(shell.querySelector(":scope > .entry-body")?.hasAttribute("hidden"), !open);
  }
});

test("a newly historical panel starts closed when keepHistoricalOpen is absent or returns false", () => {
  for (const projected of [true, false]) {
    const { section, stats, receive, version } = transitionFixture();
    const current = elementById(section, "p1"), article = elementById(section, "e1");
    const body = current.querySelector(".entry-body")!;
    const next = version();
    if (!projected) {
      delete next.nodes.e1;
      delete next.entries.e1;
      next.entries_order.shift();
    }
    receive({ topic_upserts: { alpha: next } }).write();
    assert.deepEqual([stats.slow, stats.fallback], [0, 0]);
    assert.equal(elementById(section, "e1"), article);
    assert.equal(elementById(section, "p1"), current);
    assert.equal(current.parentNode?.id, "e2");
    const history = article.querySelector(".entry-panel")!;
    assert.equal(history.querySelector(".entry-body"), body);
    for (const shell of [current, history]) {
      const open = shell === current;
      assert.equal(shell.hasAttribute("data-open"), open);
      assert.equal(shell.querySelector(".entry-body")?.hasAttribute("hidden"), !open);
      assert.equal(shell.querySelector(".entry-panel-head")?.getAttribute("aria-expanded"), String(open));
      assert.equal(shell.querySelector(".pchev")?.getAttribute("aria-expanded"), String(open));
    }
  }
  const { section, row, mount, next, dict } = mountedTimeline();
  const panel = (id: string, current: boolean, open: boolean) =>
    `<article class="wb-entry" data-panel="p2" id="${id}" data-entry="${id}"><div class="entry-panel"${current ? ' id="p2"' : ""}${open ? ' data-open=""' : ""}>` +
    `<button type="button" class="entry-panel-head" aria-expanded="${open}"></button>` +
    `<span class="entry-panel-tools"><button type="button" class="pchev" aria-expanded="${open}"></button></span>` +
    `<div class="entry-body"${open ? "" : ' hidden=""'}><p>markdown</p></div></div></article>`;
  const old = mount("e2", panel("e2", true, true)).firstElementChild!;
  const current = old.firstElementChild!, body = current.querySelector(".entry-body")!;
  row("e2", panel("e2", false, false));
  row("e9", panel("e9", true, true));
  next.entries.e2 = { node: "e2", kind: "panel", panel: "p2", historical: true };
  next.entries.p2 = next.entries.e9 = { node: "e9", kind: "panel", panel: "p2" };
  let keptCalls = 0, openedCalls = 0;
  const result = patchTopicDOM(section.dom, undefined, next, dict, {
    ...liveOptions,
    keepHistoricalOpen: () => { keptCalls++; return false; },
    onHistoricalOpen: () => { openedCalls++; },
  });
  assert.equal(result.status, "patched");
  assert.deepEqual([keptCalls, openedCalls], [1, 0]);
  const history = old.querySelector(".entry-panel")!;
  assert.equal(history.hasAttribute("data-open"), false);
  assert.equal(history.querySelector(":scope > .entry-panel-head")?.getAttribute("aria-expanded"), "false");
  assert.equal(history.querySelector(":scope > .entry-panel-tools > .pchev")?.getAttribute("aria-expanded"), "false");
  assert.equal(history.querySelector(":scope > .entry-body"), body);
  assert.equal(body.hasAttribute("hidden"), true);
});

test("a newly historical panel stays open with intact body when keepHistoricalOpen returns true", () => {
  const { section, row, mount, next, dict } = mountedTimeline();
  const panel = (id: string, current: boolean, open: boolean, bodyHtml: string) =>
    `<article class="wb-entry" data-panel="p2" id="${id}" data-entry="${id}"><div class="entry-panel"${current ? ' id="p2"' : ""}${open ? ' data-open=""' : ""}>` +
    `<button type="button" class="entry-panel-head" aria-expanded="${open}"></button>` +
    `<span class="entry-panel-tools"><button type="button" class="pchev" aria-expanded="${open}"></button></span>` +
    `<div class="entry-body"${open ? "" : ' hidden=""'}>${bodyHtml}</div></div></article>`;
  const old = mount("e2", panel("e2", true, true, "<p>kept markdown</p>")).firstElementChild!;
  const current = old.firstElementChild!, body = current.querySelector(".entry-body")!;
  row("e2", panel("e2", false, false, ""));
  row("e9", panel("e9", true, true, "<p>fresh markdown</p>"));
  next.entries.e2 = { node: "e2", kind: "panel", panel: "p2", historical: true };
  next.entries.p2 = next.entries.e9 = { node: "e9", kind: "panel", panel: "p2" };
  const keepArgs: Array<[Element, Element]> = [];
  const openArgs: Array<[Element, Element]> = [];
  const result = patchTopicDOM(section.dom, undefined, next, dict, {
    ...liveOptions,
    keepHistoricalOpen(oldPanel, priorArticle) {
      keepArgs.push([oldPanel, priorArticle]);
      return true;
    },
    onHistoricalOpen(historyPanel, priorArticle) {
      openArgs.push([historyPanel, priorArticle]);
      assert.equal(historyPanel.hasAttribute("data-open"), true);
      assert.equal(historyPanel.querySelector(":scope > .entry-body")?.hasAttribute("hidden"), false);
    },
  });
  assert.equal(result.status, "patched");
  const history = old.querySelector(".entry-panel")!;
  assert.deepEqual(keepArgs, [[current.dom, old.dom]]);
  assert.deepEqual(openArgs, [[history.dom, old.dom]]);
  assert.equal(current.parentNode?.id, "e9");
  assert.equal(history.hasAttribute("data-open"), true);
  assert.equal(history.querySelector(":scope > .entry-panel-head")?.getAttribute("aria-expanded"), "true");
  assert.equal(history.querySelector(":scope > .entry-panel-tools > .pchev")?.getAttribute("aria-expanded"), "true");
  assert.equal(history.querySelector(":scope > .entry-body"), body);
  assert.equal(body.hasAttribute("hidden"), false);
  assert.equal(body.hasAttribute("data-lazy"), false);
  assert.equal(body.textContent, "kept markdown");
  assert.equal(current.hasAttribute("data-open"), true);
});

test("a closed old panel keeps history closed without calling onHistoricalOpen even if keepHistoricalOpen returns true", () => {
  const { section, row, mount, next, dict } = mountedTimeline();
  const panel = (id: string, current: boolean, open: boolean) =>
    `<article class="wb-entry" data-panel="p2" id="${id}" data-entry="${id}"><div class="entry-panel"${current ? ' id="p2"' : ""}${open ? ' data-open=""' : ""}>` +
    `<button type="button" class="entry-panel-head" aria-expanded="${open}"></button>` +
    `<span class="entry-panel-tools"><button type="button" class="pchev" aria-expanded="${open}"></button></span>` +
    `<div class="entry-body"${open ? "" : ' hidden=""'}><p>body</p></div></div></article>`;
  const old = mount("e2", panel("e2", true, false)).firstElementChild!;
  const current = old.firstElementChild!, body = current.querySelector(".entry-body")!;
  row("e2", panel("e2", false, false));
  row("e9", panel("e9", true, true));
  next.entries.e2 = { node: "e2", kind: "panel", panel: "p2", historical: true };
  next.entries.p2 = next.entries.e9 = { node: "e9", kind: "panel", panel: "p2" };
  let openedCalls = 0;
  const result = patchTopicDOM(section.dom, undefined, next, dict, {
    ...liveOptions,
    keepHistoricalOpen: () => true,
    onHistoricalOpen: () => { openedCalls++; },
  });
  assert.equal(result.status, "patched");
  assert.equal(openedCalls, 0);
  const history = old.querySelector(".entry-panel")!;
  for (const shell of [current, history]) {
    assert.equal(shell.hasAttribute("data-open"), false);
    assert.equal(shell.querySelector(":scope > .entry-panel-head")?.getAttribute("aria-expanded"), "false");
    assert.equal(shell.querySelector(":scope > .entry-panel-tools > .pchev")?.getAttribute("aria-expanded"), "false");
    assert.equal(shell.querySelector(":scope > .entry-body")?.hasAttribute("hidden"), true);
  }
  assert.equal(history.querySelector(":scope > .entry-body"), body);
});

test("a kept-open historical .doc-frame panel invokes onHistoricalOpen with a data-lazy body after replacePanelFrame", () => {
  const { section, row, mount, next, dict } = mountedTimeline();
  const panel = (id: string, current: boolean, open: boolean) =>
    `<article class="wb-entry" data-panel="p2" id="${id}" data-entry="${id}"><div class="entry-panel"${current ? ' id="p2"' : ""}${open ? ' data-open=""' : ""}>` +
    `<button type="button" class="entry-panel-head" aria-expanded="${open}"></button>` +
    `<span class="entry-panel-tools"><button type="button" class="pchev" aria-expanded="${open}"></button></span>` +
    `<div class="entry-body"${open ? "" : ' hidden=""'}>${current ? `<div class="doc-frame" data-srcdoc="${id}"></div>` : ""}</div></div></article>`;
  const old = mount("e2", panel("e2", true, true)).firstElementChild!;
  const current = old.firstElementChild!, body = current.querySelector(".entry-body")!, frame = body.querySelector(".doc-frame")!;
  row("e2", panel("e2", false, false));
  row("e9", panel("e9", true, true));
  next.entries.e2 = { node: "e2", kind: "panel", panel: "p2", historical: true };
  next.entries.p2 = next.entries.e9 = { node: "e9", kind: "panel", panel: "p2" };
  let transfers = 0;
  const openEvents: Array<{ history: Element; prior: Element; lazyBody: Element | null }> = [];
  const result = patchTopicDOM(section.dom, undefined, next, dict, {
    ...liveOptions,
    keepHistoricalOpen: () => true,
    replacePanelFrame(outgoing, incoming) {
      transfers++;
      assert.equal(outgoing, frame.dom);
      incoming.parentElement!.moveBefore(outgoing, incoming);
    },
    onHistoricalOpen(historyPanel, priorArticle) {
      openEvents.push({
        history: historyPanel,
        prior: priorArticle,
        lazyBody: historyPanel.querySelector(":scope > .entry-body[data-lazy]"),
      });
    },
  });
  assert.equal(result.status, "patched");
  assert.equal(transfers, 1);
  const history = old.querySelector(".entry-panel")!;
  assert.equal(openEvents.length, 1);
  assert.equal(openEvents[0]!.history, history.dom);
  assert.equal(openEvents[0]!.prior, old.dom);
  assert.equal(openEvents[0]!.lazyBody, body.dom);
  assert.equal(history.hasAttribute("data-open"), true);
  assert.equal(history.querySelector(":scope > .entry-panel-head")?.getAttribute("aria-expanded"), "true");
  assert.equal(history.querySelector(":scope > .entry-panel-tools > .pchev")?.getAttribute("aria-expanded"), "true");
  assert.equal(body.hasAttribute("hidden"), false);
  assert.equal(body.getAttribute("data-lazy"), "");
  assert.equal(current.querySelector(".doc-frame"), frame);
});

test("morphAttributes3Way preserves live div.entry-panel[data-open] via CLIENT_STATE_ATTRS", () => {
  assert.equal(CLIENT_STATE_ATTRS.has("data-open"), true);
  const doc = patcherDocument();
  // Client opened panel (live="" vs old absent); server changes data-open="1".
  const liveOpened = parseRoot(doc, '<div class="entry-panel" data-open=""></div>');
  const oldClosed = parseRoot(doc, '<div class="entry-panel"></div>');
  const newOpenFlag = parseRoot(doc, '<div class="entry-panel" data-open="1"></div>');
  assert.equal(morphAttributes3Way(liveOpened.dom, oldClosed.dom, newOpenFlag.dom), 0);
  assert.equal(liveOpened.getAttribute("data-open"), "");
  // Client closed panel (live absent vs old=""); server changes data-open="1".
  const liveClosed = parseRoot(doc, '<div class="entry-panel"></div>');
  const oldOpened = parseRoot(doc, '<div class="entry-panel" data-open=""></div>');
  assert.equal(morphAttributes3Way(liveClosed.dom, oldOpened.dom, newOpenFlag.dom), 0);
  assert.equal(liveClosed.hasAttribute("data-open"), false);
  // Undiverged live element still receives the server attribute update.
  const liveSynced = parseRoot(doc, '<div class="entry-panel"></div>');
  assert.equal(morphAttributes3Way(liveSynced.dom, oldClosed.dom, newOpenFlag.dom), 1);
  assert.equal(liveSynced.getAttribute("data-open"), "1");
});

test("adapter keeps a departing visible topic separate from the latest projection until it returns", () => {
  const { ctx, receive, initial, section, beta, placements, ctrl } = transitionFixture();
  const visible = new Map([["alpha", section], ["beta", beta]]);
  ctx.window.WsBoardAnchor = { captureOrder: () => new Map(visible) };
  const departure = receive({ topic_order: ["beta"], topic_removes: ["alpha"] });
  departure.write();
  assert.deepEqual(ctrl.order(), ["beta"]);
  assert.equal(departure.input.topics.alpha, undefined);
  assert.equal(ctx.boardRendered.projections.alpha, initial.projections.alpha);
  assert.ok(ctx.boardRendered.presentation.missing.has("alpha"));
  assert.equal(placements[0]![0], section.dom);
  const back = receive({ topic_order: ["alpha", "beta"], topic_upserts: { alpha: initial.projections.alpha } });
  back.write();
  assert.equal(ctx.boardRendered, back.input);
  assert.equal(ctx.boardRendered.presentation, undefined);
  assert.equal(ctx.boardJsonStats.fallback, 0);
});

test("adapter retains visible roots in both placement modes and releases against the latest revision", () => {
  for (const connectedMove of [false, true]) {
    const { ctx, receive, section, beta, placements, ctrl } = transitionFixture();
    const visible = new Map([["alpha", section], ["beta", beta]]);
    ctx.window.WsBoardAnchor = { captureOrder: () => new Map(visible) };
    if (!connectedMove) ctx.region("board").moveBefore = undefined;
    const latest = receive({ topic_order: ["beta", "alpha"] });
    latest.write();
    assert.deepEqual(ctrl.order(), ["beta", "alpha"]);
    assert.equal(placements[0]![0], section.dom);
    assert.equal(placements[0]![1], beta);
    assert.equal(ctx.boardRendered.presentation.watch.size, 2);
    assert.equal(latest.input.presentation, undefined);
    visible.delete("alpha");
    ctx.boardJsonPrepare(latest.input.rev, latest.input)();
    assert.equal(placements[1]![0], beta);
    assert.equal(placements[1]![1], section.dom);
    assert.equal(ctx.boardRendered, latest.input);
  }
});

test("adapter applies the last permutation once despite stale writes, duplicates and a revision-only tail", () => {
  const { ctx, ctrl, stats, receive, section, beta, placements, swaps } = transitionFixture();
  const order = receive({ topic_order: ["beta", "alpha"] });
  const tail = receive({});
  order.write();
  assert.equal(placements.length, 0);
  tail.write();
  assert.deepEqual([stats.slow, stats.slowReasons.order, stats.fallback, swaps.length], [0, 0, 0, 0]);
  assert.equal(stats.slowReasons.coalesced, 1);
  assert.equal(placements.length, 1);
  assert.equal(placements[0]![0], beta);
  assert.equal(placements[0]![1], section.dom);
  assert.equal(ctx.boardRendered, tail.input);
  for (const replay of [tail.delta, order.delta]) assert.equal(ctx.boardJsonReceive(replay, false), null);
  assert.equal(ctrl.rev(), tail.input.rev);
  assert.deepEqual(ctrl.order(), ["beta", "alpha"]);
  assert.deepEqual([stats.deltas, stats.mutations, stats.patched, placements.length], [2, 0, 0, 1]);
});

test("adapter advances a collapsed header and restores the exact loaded range without a fetch", () => {
  const { ctx, ctrl, stats, beta, head, host, receive, header, swaps } = transitionFixture();
  const released: Element[] = [];
  ctx.wbHistory.releasePending = (child: Element) => released.push(child);
  ctx.boardStubWant = () => assert.fail("cached body requested again");
  assert.equal(ctx.virtualCollapse(beta), true);
  assert.ok(released.includes(host));
  assert.equal(host.parentNode, null);
  const cached = ctx.boardBodyCache.get("beta"), next = header();
  const { input, write } = receive({ topic_upserts: { beta: next } });
  write();
  assert.deepEqual([stats.slow, stats.slowReasons.virtual, stats.fallback, swaps.length], [0, 0, 0, 0]);
  assert.deepEqual([stats.patched, stats.mutations, stats.inserted], [1, 1, 0]);
  assert.equal(ctx.boardRendered, input);
  assert.equal(ctx.boardSeen["t:beta"], next.th);
  assert.equal(ctx.boardRendered.projections.beta, ctrl.topic("beta"));
  assert.equal(ctrl.applied("beta"), undefined);
  assert.equal(beta.firstElementChild, head);
  assert.equal(beta.children.length, 1);
  assert.ok(head.querySelector(".updated"));
  assert.equal(ctx.boardBodyCache.get("beta").segments, cached.segments);
  assert.equal(ctx.virtualHydrate(beta), true);
  const restored = beta.querySelector(".wb-history");
  assert.notEqual(restored, host);
  assert.equal(restored._wbRangeSettled, "1\nsession\nboard\n" + next.th);
  assert.deepEqual(restored.querySelectorAll(".timeline-row").map((el: Element) => el.getAttribute("data-row")), ["e1", "e2", "e3"]);
  assert.equal(beta.querySelector("details").open, true);
  assert.equal(ctrl.applied("beta"), ctrl.topic("beta"));
  assert.equal(ctx.boardBodyCache.has("beta"), false);
  assert.equal(ctx.virtualStore.has("beta"), false);
});

test("held panel keeps its alias while the log and virtual header advance, then retries once", () => {
  const { ctx, ctrl, stats, receive, version, header, section, beta, doc, initial, swaps, commits } = transitionFixture();
  assert.equal(ctx.virtualCollapse(beta), true);
  const shell = elementById(section, "p1");
  const selection = setSelection(doc, shell);
  const next = version(), other = header();
  const { input, write } = receive({ topic_upserts: { alpha: next, beta: other } });
  write();
  const safe = elementById(section, "e3");
  assert.equal(safe.textContent, "safe");
  assert.equal(shell.parentNode?.id, "e1");
  assert.equal(section.querySelector("#e2"), null);
  assert.deepEqual(Object.keys(ctx.boardPending), ["alpha"]);
  assert.equal(ctx.boardRendered.projections.alpha, ctrl.applied("alpha"));
  assert.equal(ctx.boardRendered.projections.alpha.entries.p1.node, "e1");
  assert.equal(ctrl.applied("alpha")!.nodes.e2, undefined);
  assert.deepEqual(ctrl.applied("alpha")!.nodes.live!.children, ["e1", "e3"]);
  assert.equal(input.projections.alpha.entries.p1.node, "e2");
  assert.equal(ctx.boardLatest.html.projections.alpha, input.projections.alpha);
  assert.deepEqual(commits, [2]);
  assert.equal(ctx.boardRendered.hashes.alpha, initial.hashes.alpha);
  assert.equal(ctx.boardRendered.hashes.beta, other.th);
  assert.deepEqual([stats.deferred, stats.mutations], [1, 2]);
  selection.collapse();
  ctx.boardJsonRetry();
  ctx.boardJsonRetry();
  assert.equal(ctx.boardRendered, input);
  assert.equal(shell.parentNode?.id, "e2");
  assert.equal(elementById(section, "e3"), safe);
  assert.equal(ctrl.applied("alpha"), ctrl.topic("alpha"));
  assert.deepEqual(Object.keys(ctx.boardPending), []);
  assert.deepEqual(commits, [2, 0], "releasing a held leaf never replays arrivals");
  assert.deepEqual([stats.retries, stats.mutations, stats.slow, stats.fallback, swaps.length], [1, 5, 0, 0, 0]);
});

test("adapter rejects ambiguous panel identity before touching the live article or its safe sibling", () => {
  const { section, stats, receive, version, ctrl, swaps, ctx, initial } = transitionFixture();
  const shell = elementById(section, "p1");
  shell.id = "wrong-panel";
  const before = section.dom.outerHTML;
  const { input, write } = receive({ topic_upserts: { alpha: version() } });
  assert.throws(write, /keyed surface/);
  assert.deepEqual([stats.slow, stats.slowReasons.panelVersion, stats.fallback, stats.mutations], [0, 0, 1, 0]);
  assert.deepEqual(swaps, []);
  assert.equal(section.dom.outerHTML, before);
  assert.equal(ctx.boardRendered.hashes.alpha, initial.hashes.alpha);
  assert.equal(ctx.boardRendered.projections.alpha, ctrl.applied("alpha"));
  assert.notEqual(ctx.boardRendered.hashes.alpha, ctrl.topic("alpha")!.th);
});

test("a protected virtual head retries against its displayed revision and stashes changed body bytes", () => {
  const { ctx, ctrl, doc, beta, head, header, receive, stats, initial, swaps } = transitionFixture();
  assert.equal(ctx.virtualCollapse(beta), true);
  const selection = setSelection(doc, head);
  const next = header();
  const { input, write } = receive({ topic_upserts: { beta: next } });
  write();
  assert.equal(ctx.boardRendered.projections.beta, initial.projections.beta);
  assert.equal(ctx.boardRendered.hashes.beta, initial.hashes.beta);
  assert.equal(ctrl.topic("beta")!.th, next.th);
  assert.equal(stats.mutations, 0);
  selection.collapse();
  ctx.boardJsonRetry();
  assert.equal(ctx.boardRendered, input);
  assert.equal(beta.getAttribute("data-th"), next.th);
  assert.deepEqual([stats.deferred, stats.retries, stats.mutations, stats.slow], [1, 1, 1, 0]);
  const changed = structuredClone(next);
  changed.th = "0000000000000004";
  changed.nodes.body!.ref = "replacement";
  ctx.virtualIsNearNode = () => false;
  const fault = receive({ topic_upserts: { beta: changed },
    content_dict: { replacement: { hash: "replacement", kind: "node", html: '<div class="tdoc">new</div>' } } });
  fault.write();
  assert.deepEqual(swaps, []);
  assert.deepEqual([stats.slowReasons.virtual, stats.mutations], [0, 2]);
  assert.equal(ctx.boardRendered.projections.beta, changed);
  assert.equal(ctx.boardBodyCache.get("beta").revision, changed.th);
});

test("motion offers only modified live leaves and stops collecting after a second edit", () => {
  const { version } = transitionFixture();
  const before = version();
  before.nodes.a = { kind: "card", match: "#item-2", ref: "policy" };
  before.nodes.b = { kind: "card", match: "#check-3", ref: "check" };
  const after = structuredClone(before);
  after.th = "0000000000000003";
  function offers() {
    const edits: string[][] = [];
    const facts = boardJson.boardUpdateFacts(before, after, (key, id) => edits.push([key, id]));
    assert.deepEqual(facts, boardJson.boardUpdateFacts(before, after));
    return edits;
  }
  after.nodes.e1!.ref = "older";
  after.entries.e2!.current = false;
  after.nodes.e2!.ref = "badge";
  after.nodes.extra = { kind: "card", match: "#item-4", ref: "new" };
  assert.deepEqual(offers(), []);
  after.nodes.b!.ref = "revised-check";
  assert.deepEqual(offers(), [["b", "check-3"]]);
  after.nodes.a!.ref = "revised-policy";
  assert.deepEqual(offers(), [["a", "item-2"], ["b", "check-3"]]);
  after.nodes.e3!.slots = ["revised-log"];
  assert.deepEqual(offers(), [["e3", "e3"], ["a", "item-2"]]);
  after.entries.e4 = { node: "e2", kind: "reply", parent: "e2" };
  after.pairings.e4 = { reply: "e4", panel: "p1", panel_entry: "e2", anchor: "e4" };
  assert.deepEqual(offers(), [], "a paired arrival takes priority over edits");
});

test("a burst retires its first observer and a missed intersection cannot replay on scroll", () => {
  const { ctx, initial, section, beta } = transitionFixture();
  const row = section.querySelector("article")!;
  row.className = "wb-entry";
  const deliveries: Array<(rows: Partial<IntersectionObserverEntry>[]) => void> = [];
  let disconnected = 0, now = 0;
  Object.assign(ctx, {
    Date: { now: () => now },
    addEventListener() {}, removeEventListener() {},
    IntersectionObserver: class {
      constructor(callback: typeof deliveries[number]) { deliveries.push(callback); }
      observe(target: Element) { assert.equal(target, row); }
      disconnect() { disconnected++; }
    },
  });
  ctx.doc.getElementById = () => row;
  Object.defineProperty(row, "isConnected", { value: true });
  Object.assign(row, { animate() { assert.fail("stale animation"); } });
  function offer() {
    const previous = ctx.boardLatest.html;
    const next = { ...initial, snapshot: false };
    ctx.boardMotionDelta(previous, next);
    ctx.boardLatest = { html: next };
    ctx.boardJsonInput = next;
    ctx.boardMotionPlay({ arrivals: 1, motion: { section, kind: "entry", id: row.id } }, next);
  }
  offer();
  assert.equal(deliveries.length, 1);
  ctx.wbLatestLog.cancel(beta);
  assert.equal(disconnected, 0, "unrelated eviction preserves pending motion");
  now += 100;
  offer();
  assert.equal(ctx.boardMotionActive, null);
  assert.equal(disconnected, 1);
  assert.equal(deliveries.length, 1);
  now += 201;
  offer();
  assert.equal(deliveries.length, 2);
  const visible = [{ isIntersecting: true, intersectionRatio: 1 }];
  deliveries[0]!(visible);
  assert.equal(ctx.boardMotionActive.node, row);
  deliveries[1]!([{ isIntersecting: false, intersectionRatio: 0 }]);
  deliveries[1]!(visible);
  assert.equal(disconnected, 2);
  assert.equal(ctx.boardMotionActive, null);
  assert.equal(row.hasAttribute("data-wb-motion"), false);
});

const liveOptions = { isProtected: defaultIsProtected, wsT: (key: string) => key };

function mountedTimeline() {
  const { section, host, doc, prev, dict } = boardFixture([]);
  section.className = "topic docked";
  const wrapper = doc.createElement("div");
  wrapper.className = "gal-pbody";
  section.appendChild(wrapper);
  const stream = parseRoot(doc, '<div class="topic-stream"><div class="wb-history"><div class="mhead"><span class="n">1</span></div></div></div>');
  wrapper.appendChild(stream);
  stream.firstElementChild!.appendChild(host);
  const next = structuredClone(prev);
  next.th = "0000000000000002";
  next.nodes.topic!.children = ["stream"];
  next.nodes.stream = { kind: "stream", ref: "stream", match: ".topic-stream", children: ["history"] };
  next.nodes.history = { kind: "stream", ref: "history", match: ".wb-history", children: ["live"] };
  putFragment(dict, "root", '<section class="topic" data-topic="alpha" data-state="ready"><wb-children></wb-children></section>');
  putFragment(dict, "stream", '<div class="topic-stream"><wb-children></wb-children></div>');
  putFragment(dict, "history", '<div class="wb-history"><div class="mhead"><span class="n">2</span></div><wb-children></wb-children></div>');
  function row(id: string, html: string) {
    next.nodes.live!.children!.push("row:" + id);
    next.nodes["row:" + id] = { kind: "row", ref: "row:" + id, match: '.timeline-row[data-row="' + id + '"]', children: [id] };
    putFragment(dict, "row:" + id, '<div class="timeline-row" data-row="' + id + '"><wb-children></wb-children></div>');
    next.nodes[id] = { kind: "entry", ref: id, match: "#" + id };
    next.entries_order.push(id);
    next.entries[id] = { node: id, kind: "log" };
    putFragment(dict, id, html);
  }
  function mount(id: string, html: string) {
    const root = parseRoot(doc, '<div class="timeline-row" data-row="' + id + '">' + html + '</div>');
    host.appendChild(root);
    return root;
  }
  return { section, doc, wrapper, host, next, dict, row, mount };
}

test("unadopted docked shell retries only selected header text and preserves the reply editor", () => {
  const { section, doc, wrapper, next, dict } = mountedTimeline();
  const header = (name: string, eta: string) =>
    '<div class="tophead"><div class="tbar"><span class="tname">' + name + '</span><span class="eta">' + eta + '</span></div></div>';
  const head = parseRoot(doc, header("old", "10"));
  section.insertBefore(head, wrapper);
  const editor = parseRoot(doc, '<div class="wb-treply"><textarea class="wb-treply-input"></textarea></div>');
  wrapper.appendChild(editor);
  const input = editor.firstElementChild!;
  setDraft(input, "unfinished");
  next.nodes.topic!.children = ["head", "stream", "treply"];
  next.nodes.head = { kind: "head", ref: "head", match: ".tophead" };
  next.nodes.treply = { kind: "static", ref: "treply", match: ".wb-treply" };
  putFragment(dict, "head", header("new", "5"));
  putFragment(dict, "treply", '<div class="wb-treply" data-treply-label="updated"></div>');
  const title = head.querySelector(".tname")!, selection = setSelection(doc, title);
  const first = patchTopicDOM(section.dom, undefined, next, dict, liveOptions);
  assert.deepEqual(first.deferred, ["head"]);
  assert.equal(title.textContent, "old");
  assert.equal(head.querySelector(".eta")!.textContent, "5");
  assert.equal(section.getAttribute("data-state"), "ready");
  assert.ok(section.classList.contains("docked"));
  assert.equal(section.querySelector(".n")!.textContent, "2");
  selection.collapse();
  assert.equal(patchTopicDOM(section.dom, first.appliedProjection!, next, dict, liveOptions).status, "patched");
  assert.equal(title.textContent, "new");
  assert.equal(section.querySelector(".wb-treply-input"), input);
  assert.equal(fieldValue(input), "unfinished");
});

test("unadopted docked roots add, replace and clear the latest target without replacing the footer", () => {
  for (const [from, to] of [[null, "e8"], ["e8", "e9"], ["e9", null]] as const) {
    const { section, doc, wrapper, next, dict } = mountedTimeline();
    const attr = "data-latest-message-entry";
    if (from) section.setAttribute(attr, from);
    section.setAttribute("data-size", "wide");
    section.setAttribute("data-max", "");
    section.setAttribute("style", "width: 480px");
    const bar = parseRoot(doc, '<div class="wb-pg-bar wb-pg-ui"><button></button></div>');
    const end = parseRoot(doc, '<div class="wb-pg-end wb-pg-ui"></div>');
    wrapper.appendChild(bar);
    wrapper.appendChild(end);
    const stream = wrapper.firstElementChild;
    const target = to ? ` ${attr}="${to}"` : "";
    putFragment(dict, "root", `<section class="topic" data-topic="alpha"${target}><wb-children></wb-children></section>`);

    const result = patchTopicDOM(section.dom, undefined, next, dict, liveOptions);
    assert.equal(result.status, "patched");
    assert.equal(section.getAttribute(attr), to);
    assert.ok(section.classList.contains("docked"));
    assert.equal(section.getAttribute("data-size"), "wide");
    assert.equal(section.getAttribute("data-max"), "");
    assert.equal(section.getAttribute("style"), "width: 480px");
    assert.equal(wrapper.parentNode, section);
    assert.equal(wrapper.children.length, 3);
    assert.equal(wrapper.children[0], stream);
    assert.equal(wrapper.children[1], bar);
    assert.equal(wrapper.children[2], end);
  }
});

test("unadopted docked roots add, replace and clear both order coordinates", () => {
  const attrs = ["data-order-seq", "data-order-at"] as const;
  for (const [from, to] of [[null, ["5", "500"]], [["5", "500"], ["9", "900"]], [["5", "500"], ["9", "500"]], [["9", "900"], null]] as const) {
    const { section, doc, wrapper, next, dict } = mountedTimeline();
    attrs.forEach((attr, i) => { if (from) section.setAttribute(attr, from[i]!); });
    section.setAttribute("data-size", "fold");
    const target = to ? attrs.map((attr, i) => ` ${attr}="${to[i]}"`).join("") : "";
    putFragment(dict, "root", `<section class="topic" data-topic="alpha"${target}><wb-children></wb-children></section>`);

    const result = patchTopicDOM(section.dom, undefined, next, dict, liveOptions);
    assert.equal(result.status, "patched");
    assert.deepEqual(attrs.map(attr => section.getAttribute(attr)), to ?? [null, null]);
    assert.ok(section.classList.contains("docked"));
    assert.equal(section.getAttribute("data-size"), "fold");
    assert.equal(wrapper.parentNode, section);
  }
});

test("unadopted duplicate shells fail before insertion or hydration", () => {
  const { section, doc, wrapper, row, next, dict } = mountedTimeline();
  row("e1", '<article data-entry="e1" id="e1"></article>');
  wrapper.appendChild(parseRoot(doc, '<div class="topic-stream"></div>'));
  const before = section.dom.outerHTML;
  const result = patchTopicDOM(section.dom, undefined, next, dict, { ...liveOptions, hydrate: () => assert.fail("unexpected insertion") });
  assert.equal(result.status, "fallback");
  assert.equal(result.mutations, 0);
  assert.equal(section.dom.outerHTML, before);
});

test("sliding tail retains range cursors, merged folds, spacer membership and selected derived parts", () => {
  const { section, doc, host, row, mount, next, dict } = mountedTimeline();
  const gap = parseRoot(doc, '<div class="history-gap" data-after="0" data-before="17" data-count="2"></div>');
  host.appendChild(gap);
  const spacer = doc.createElement("div");
  spacer.className = "wb-history-spacer";
  host.appendChild(spacer);
  const article = (id: string, ref: string) => '<article class="wb-entry" id="' + id + '" data-entry="' + id +
    '"><div class="entry-text"><a class="wbref" href="#' + ref + '">' + ref + '</a><time class="entry-at">' + ref + '</time></div></article>';
  const fold = mount("e28", '<details class="system-run" open="">' + article("e28", "old") + article("e40", "old") + '</details>');
  const body = elementById(fold, "e40").firstElementChild!, link = body.querySelector(".wbref")!;
  const selection = setSelection(doc, link);
  next.nodes.live!.children = ["gap:0:40"];
  next.nodes["gap:0:40"] = { kind: "gap", match: ".history-gap", ref: "gap" };
  putFragment(dict, "gap", '<div class="history-gap" data-after="0" data-before="40" data-count="4"></div>');
  row("e40", article("e40", "new"));
  row("e53", article("e53", "new"));
  const opts = { ...liveOptions, evictedEntries: () => ["e17"] };
  const first = patchTopicDOM(section.dom, undefined, next, dict, opts);
  assert.deepEqual(first.deferred, ["e40"]);
  assert.equal(link.getAttribute("href"), "#old");
  assert.equal(body.querySelector("time")!.textContent, "new");
  const newest = elementById(host, "e53");
  assert.deepEqual(host.children.map(el => el.getAttribute("data-row")), [null, null, "e28", "e53"]);
  selection.collapse();
  assert.equal(patchTopicDOM(section.dom, first.appliedProjection!, next, dict, opts).status, "patched");
  assert.equal(link.getAttribute("href"), "#new");
  const later = structuredClone(next);
  later.th = "0000000000000003";
  later.nodes.live!.children = ["gap:0:53", "row:e53"];
  later.nodes["gap:0:53"] = { kind: "gap", match: ".history-gap", ref: "later" };
  putFragment(dict, "later", '<div class="history-gap" data-after="0" data-before="53" data-count="5"></div>');
  delete later.nodes["gap:0:40"];
  delete later.nodes["row:e40"];
  delete later.nodes.e40;
  delete later.entries.e40;
  later.entries_order = ["e53"];
  const result = patchTopicDOM(section.dom, next, later, dict, opts);
  assert.equal(result.appliedProjection, later);
  assert.deepEqual(host.children, [gap, spacer, fold, newest.parentNode]);
  assert.equal(gap.getAttribute("data-before"), "17");
  assert.equal(elementById(host, "e40").firstElementChild, body);
  assert.ok(fold.firstElementChild!.hasAttribute("open"));
  assert.equal(host.querySelectorAll("#e53").length, 1);
});

test("unadopted panel advance keeps the historical article and body through frame handoff", () => {
  const { section, row, mount, next, dict } = mountedTimeline();
  const panel = (id: string, current: boolean) =>
    '<article class="wb-entry" data-panel="p2" id="' + id + '" data-entry="' + id + '"><div class="entry-panel"' +
    (current ? ' id="p2" data-open=""' : "") + '><div class="entry-body"><div class="doc-frame" data-srcdoc="' + id + '"></div></div></div></article>';
  const old = mount("e2", panel("e2", true)).firstElementChild!;
  const shell = old.firstElementChild!, body = shell.firstElementChild!, frame = body.firstElementChild!;
  row("e2", panel("e2", false));
  row("e9", panel("e9", true));
  next.entries.e2 = { node: "e2", kind: "panel", panel: "p2", historical: true };
  next.entries.p2 = next.entries.e9 = { node: "e9", kind: "panel", panel: "p2" };
  let transfers = 0;
  const result = patchTopicDOM(section.dom, undefined, next, dict, { ...liveOptions, replacePanelFrame(outgoing, incoming) {
    ++transfers;
    assert.equal(outgoing, frame.dom);
    assert.equal(incoming.getAttribute("data-srcdoc"), "e9");
    incoming.parentElement!.moveBefore(outgoing, incoming);
  } });
  assert.equal(result.status, "patched");
  assert.equal(transfers, 1);
  assert.equal(elementById(section, "e2"), old);
  assert.equal(old.querySelector(".entry-body"), body);
  assert.equal(elementById(section, "p2"), shell);
  assert.equal(shell.parentElement?.id, "e9");
  assert.equal(shell.querySelector(".doc-frame"), frame);
});

test("range derived refresh expires only the mockup frame, with selection release and one handoff", () => {
  const doc = patcherDocument();
  const markup = (body: string) => '<article data-entry="e6"><div class="entry-panel"><div class="entry-body">' + body + '</div></div></article>';
  const live = parseRoot(doc, markup('<div class="mockup-wrap"><div class="doc-frame mockup-frame" data-mockup-src="old"></div></div>'));
  const incoming = () => parseRoot(doc, markup('<div class="doc-frame" data-srcdoc="expired"></div>'));
  const body = live.querySelector(".entry-body")!, frame = body.querySelector(".doc-frame")!;
  const selection = setSelection(doc, frame);
  let transfers = 0;
  const patch = () => boardJson.patchEntryDerived(live.dom, incoming().dom, { replacePanelFrame(old, fresh) {
    ++transfers;
    fresh.parentElement!.moveBefore(old, fresh);
    fresh.classList.add("doc-frame-next");
  } });
  assert.ok(patch().deferred);
  assert.equal(transfers, 0);
  selection.collapse();
  assert.equal(patch().deferred, false);
  assert.equal(transfers, 1);
  assert.equal(live.querySelector(".entry-body"), body);
  assert.equal(frame.parentElement, body);
  assert.equal(body.querySelector(".mockup-wrap"), null);
  assert.equal(patch().mutations, 0);
});

test("pairing and unpairing move the original reply and its hydrated body after selection release", () => {
  const { doc, section, host, row, mount, next, dict } = mountedTimeline();
  const standalone = '<article class="wb-entry" data-entry="e4" id="e4"><div class="wb-rcard"><div class="wb-rbody">reply</div></div></article>';
  const reply = mount("e4", standalone).firstElementChild!, body = reply.querySelector(".wb-rbody")!;
  const panel = (paired: boolean) => '<article class="wb-entry" id="e5" data-entry="e5" data-panel="p1"' +
    (paired ? ' data-reply-entry="e4"' : '') + '><div class="entry-panel" id="p1">' +
    (paired ? '<div class="wb-pair-reply" id="e4" data-entry="e4"><div class="wb-rbody">reply</div></div>' : '') + '</div></article>';
  row("e5", panel(true));
  next.entries.p1 = next.entries.e5 = { node: "e5", kind: "panel", panel: "p1" };
  next.entries.e4 = { node: "e5", kind: "reply", parent: "e5" };
  const selection = setSelection(doc, body);
  const held = patchTopicDOM(section.dom, undefined, next, dict, liveOptions);
  assert.deepEqual(held.deferred, ["e5"]);
  assert.equal(host.querySelectorAll("#e4").length, 1);
  assert.equal(reply.parentElement?.getAttribute("data-row"), "e4");
  selection.collapse();
  assert.equal(patchTopicDOM(section.dom, held.appliedProjection!, next, dict, liveOptions).status, "patched");
  assert.equal(reply.parentElement?.id, "p1");
  assert.equal(reply.querySelector(".wb-rbody"), body);
  assert.equal(host.children.length, 1);
  const paired = structuredClone(next);
  row("e4", standalone);
  next.nodes.live!.children!.reverse();
  next.nodes.e5!.ref = "separate";
  putFragment(dict, "separate", panel(false));
  next.th = "0000000000000003";
  assert.equal(patchTopicDOM(section.dom, paired, next, dict, liveOptions).status, "patched");
  assert.deepEqual(host.children.map(e => e.getAttribute("data-row")), ["e4", "e5"]);
  assert.equal(elementById(host, "e4"), reply);
  assert.equal(reply.querySelector(".wb-rbody"), body);
  assert.equal(host.querySelectorAll("#e4").length, 1);
});

test("settlement waits for explicit draft resolution without duplicating the mounted history item", () => {
  const { doc, section, wrapper, row, mount, next, dict } = mountedTimeline();
  const asks = parseRoot(doc, '<div class="wb-asks"><div class="card policy" id="item-7" data-id="7"><textarea></textarea></div></div>');
  wrapper.appendChild(asks);
  const card = asks.firstElementChild!, field = card.querySelector("textarea")!;
  setDraft(field, "answer");
  const question = (state: string) => '<article class="wb-entry timeline-ask" data-entry="e8" data-history-item="7" id="e8">' +
    '<div class="wb-hitem" data-state="' + state + '"' + (state === "settled" ? ' id="item-7"' : '') + '>' + state + '</div></article>';
  const original = mount("e8", question("open")).firstElementChild!;
  row("e8", question("settled"));
  next.nodes["row:e8"]!.children = ["ask:7"];
  next.nodes["ask:7"] = { kind: "ask", ref: "e8", match: '[data-history-item="7"]' };
  delete next.nodes.e8;
  next.entries.e8 = { node: "ask:7", kind: "system", item: "item-7" };
  next.settled_items = [{ id: "item-7", class: "policy", status: "answered", node: "ask:7" }];
  row("e9", '<article class="wb-entry" id="e9" data-entry="e9">safe</article>');
  const first = patchTopicDOM(section.dom, undefined, next, dict, liveOptions);
  assert.deepEqual(first.conflicts.map(c => c.kind), ["settled"]);
  assert.equal(fieldValue(field), "answer");
  assert.equal(elementById(section, "e9").textContent, "safe");
  assert.equal(original.firstElementChild?.getAttribute("data-state"), "open");
  assert.equal(section.querySelectorAll("#item-7").length, 1);
  const retry = patchTopicDOM(section.dom, first.appliedProjection!, next, dict, liveOptions);
  assert.equal(retry.status, "deferred");
  assert.equal(conflictBars(card).length, 1);
  const resolved = patchTopicDOM(section.dom, retry.appliedProjection!, next, dict, { ...liveOptions, forceKeys: new Set(["item-7"]) });
  assert.equal(resolved.status, "patched");
  assert.equal(elementById(section, "e8"), original);
  assert.equal(elementById(section, "item-7").parentNode, original);
  assert.equal(section.querySelectorAll("#item-7").length, 1);
});

test("closing and reopening retain the loaded timeline even when the closed projection omits it", () => {
  const { section, mount, host, row, next, dict } = mountedTimeline();
  const entry = '<article class="wb-entry" data-entry="e8" id="e8"><details open=""><p>read</p></details></article>';
  const loaded = mount("e3", '<article class="wb-entry" data-entry="e3" id="e3"></article>');
  const tail = mount("e8", entry), details = tail.querySelector("details")!;
  row("e8", entry);
  const closed = structuredClone(next);
  closed.closed = true;
  closed.th = "0000000000000003";
  closed.nodes = { topic: { ...next.nodes.topic!, ref: "closed", children: [] } };
  closed.entries = {};
  closed.entries_order = [];
  putFragment(dict, "closed", '<section class="topic closed" data-topic="alpha"><wb-children></wb-children></section>');
  const result = patchTopicDOM(section.dom, next, closed, dict, liveOptions);
  assert.equal(result.status, "patched");
  assert.equal(section.querySelector(".history-live"), host);
  assert.ok(section.classList.contains("closed"));
  assert.ok(details.hasAttribute("open"));
  assert.equal(patchTopicDOM(section.dom, closed, next, dict, liveOptions).status, "patched");
  assert.deepEqual(host.children, [loaded, tail]);
  assert.equal(tail.querySelector("details"), details);
  assert.equal(section.querySelectorAll(".history-live").length, 1);
  assert.ok(!section.classList.contains("closed"));
});

function foldWsT(key: string, ...args: (string | number)[]): string {
  if (key === "js.wb.fold.count") return `${args[0]} events · ${args[1] ?? ""}`;
  if (key === "js.wb.fold.empty") return "System events only";
  if (key === "js.wb.fold.system") return `Show ${args[0]} system`;
  if (key === "js.wb.fold.system.hide") return "Hide system";
  return key;
}

interface FoldEntrySpec {
  id: string;
  kind?: "system" | "agent";
  clock: string;
  at?: number;
  stamp?: string;
  text?: string;
  foldPreview?: string;
}

function foldEntryHtml(spec: FoldEntrySpec): string {
  const kind = spec.kind ?? "system";
  const at = spec.at ?? 1700000000000 + Number(spec.id.slice(1)) * 60000;
  const stamp = spec.stamp ?? `2027-01-02 ${spec.clock}`;
  const time = `<time class="entry-at" data-at="${at}" data-stamp="${stamp}">${spec.clock}</time>`;
  if (spec.foldPreview !== undefined) {
    return `<article class="wb-entry ${kind}" id="${spec.id}" data-history-anchor="${spec.id}" data-entry="${spec.id}" data-kind="${kind}" data-fold-preview="${spec.foldPreview}"><div class="wb-hitem">${time}<span>${spec.foldPreview}</span></div></article>`;
  }
  return `<article class="wb-entry ${kind}" id="${spec.id}" data-history-anchor="${spec.id}" data-entry="${spec.id}" data-kind="${kind}"><div class="entry-line"><span class="entry-text">${time}<span class="sep"> — </span>${spec.text ?? ("Event " + spec.id)}</span></div></article>`;
}

function foldRowShellHtml(
  rowId: string,
  count: number,
  from: string,
  to: string,
  ownerInput = false,
): string {
  const input = ownerInput ? `<div class="owner-input"><span class="input-body">owner</span></div>` : "";
  return `<div class="timeline-row" data-row="${rowId}" data-count="${count}" data-from="${from}" data-to="${to}">${input}<wb-children></wb-children></div>`;
}

function foldDetailsShellHtml(
  firstId: string,
  entries: readonly FoldEntrySpec[],
  from: string,
  to: string,
): string {
  const logs = entries.filter(e => e.kind === "agent");
  const sys = entries.length - logs.length;
  const singleSys = entries.length === 1 && logs.length === 0;
  const range = from === to ? from : `${from}–${to}`;
  const preview = logs.length
    ? (logs[logs.length - 1]!.text ?? logs[logs.length - 1]!.foldPreview ?? "")
    : singleSys
      ? (entries[0]!.text ?? entries[0]!.foldPreview ?? "")
      : "";
  const lblPrefix = singleSys ? "" : foldWsT("js.wb.fold.count", entries.length, "");
  const pvClass = preview ? "wb-fpv" : "wb-fpv wb-fpv-none";
  const pvText = preview || foldWsT("js.wb.fold.empty");
  const tools = logs.length > 0 && sys > 0
    ? `<div class="wb-ftools"><button type="button" class="wb-fsys" aria-expanded="false">${foldWsT("js.wb.fold.system", sys)}</button></div>`
    : "";
  return `<details class="system-run wb-lfold" data-key="system:${firstId}" data-history-anchor="${firstId}">` +
    `<summary aria-expanded="false"><span class="wb-fbar"><span class="lbl">${lblPrefix}<span class="wb-range-at">${range}</span></span>` +
    `<span class="wb-fl2" data-fold-summary=""><span class="${pvClass}">${pvText}</span></span></span></summary>` +
    `${tools}<wb-children></wb-children></details>`;
}

function addFoldRowToProjection(
  proj: TopicProjection,
  dict: Map<string, RenderedFragment>,
  entries: readonly FoldEntrySpec[],
  opts?: { ownerInput?: boolean; rev?: string },
): void {
  const first = entries[0]!, last = entries[entries.length - 1]!;
  const rowKey = "row:" + first.id;
  const foldKey = "fold:" + first.id;
  const rev = opts?.rev ?? proj.th;
  const rowRef = `${rowKey}@${rev}`;
  const foldRef = `${foldKey}@${rev}`;
  proj.nodes.live!.children!.push(rowKey);
  proj.nodes[rowKey] = {
    kind: "row",
    ref: rowRef,
    match: `.timeline-row[data-row="${first.id}"]`,
    children: [foldKey],
  };
  putFragment(dict, rowRef, foldRowShellHtml(first.id, entries.length, first.clock, last.clock, opts?.ownerInput));
  proj.nodes[foldKey] = {
    kind: "fold",
    ref: foldRef,
    match: `details.system-run[data-key="system:${first.id}"]`,
    children: entries.map(e => e.id),
  };
  putFragment(dict, foldRef, foldDetailsShellHtml(first.id, entries, first.clock, last.clock));
  for (const spec of entries) {
    const entryRef = `${spec.id}@${rev}`;
    proj.nodes[spec.id] = { kind: "entry", ref: entryRef, match: "#" + spec.id };
    proj.entries_order.push(spec.id);
    proj.entries[spec.id] = { node: spec.id, kind: spec.kind === "agent" ? "log" : "system", fold: "system:" + first.id };
    putFragment(dict, entryRef, foldEntryHtml(spec));
  }
}

function resetLiveProjection(base: TopicProjection, th: string): TopicProjection {
  const proj = structuredClone(base);
  proj.th = th;
  proj.nodes.live!.children = [];
  for (const k of Object.keys(proj.nodes)) {
    if (!["topic", "stream", "history", "live"].includes(k)) delete proj.nodes[k];
  }
  proj.entries = {};
  proj.entries_order = [];
  return proj;
}

test("three sequential live 1-event system batches coalesce into one fold preserving state and nodes", () => {
  const { section, host, next: base, dict } = mountedTimeline();
  const opts = { isProtected: defaultIsProtected, wsT: foldWsT };

  // Batch 1: e1 mounts as a 1-event B1 system-only fold.
  const p1 = resetLiveProjection(base, "0000000000000011");
  addFoldRowToProjection(p1, dict, [{ id: "e1", clock: "10:01", text: "Topic opened" }]);
  assert.equal(patchTopicDOM(section.dom, undefined, p1, dict, opts).status, "patched");
  assert.equal(host.children.length, 1);
  const row1 = host.children[0]!;
  const fold1 = row1.querySelector("details.system-run.wb-lfold")!;
  const e1Node = elementById(host, "e1");
  // User opens the fold and enables system-event visibility before later batches arrive.
  fold1.setAttribute("open", "");
  fold1.classList.add("wb-show-sys");

  // Batch 2: server drops e1 into a suppressed gap and sends e2 as a 1-event fold.
  const p2 = resetLiveProjection(base, "0000000000000012");
  p2.nodes.live!.children!.push("gap:0:2");
  p2.nodes["gap:0:2"] = { kind: "gap", ref: "gap02", match: ".history-gap" };
  putFragment(dict, "gap02", '<div class="history-gap" data-after="0" data-before="2" data-count="1"></div>');
  addFoldRowToProjection(p2, dict, [{ id: "e2", clock: "10:02", text: "Worker spawned" }]);
  const r2 = patchTopicDOM(section.dom, p1, p2, dict, opts);
  assert.equal(r2.status, "patched");
  assert.equal(host.children.length, 1, "e2 coalesced into e1 fold");
  assert.equal(host.children[0], row1);
  const e2Node = elementById(host, "e2");
  assert.equal(row1.getAttribute("data-count"), "2");
  assert.equal(row1.getAttribute("data-from"), "10:01");
  assert.equal(row1.getAttribute("data-to"), "10:02");
  assert.equal(fold1.querySelector(".lbl")!.textContent, "2 events · 10:01–10:02");

  // Batch 3: server drops e1..e2 into a suppressed gap and sends e3 as a 1-event fold.
  const p3 = resetLiveProjection(base, "0000000000000013");
  p3.nodes.live!.children!.push("gap:0:3");
  p3.nodes["gap:0:3"] = { kind: "gap", ref: "gap03", match: ".history-gap" };
  putFragment(dict, "gap03", '<div class="history-gap" data-after="0" data-before="3" data-count="2"></div>');
  addFoldRowToProjection(p3, dict, [{ id: "e3", clock: "10:03", text: "Check passed" }]);
  const r3 = patchTopicDOM(section.dom, p2, p3, dict, opts);
  assert.equal(r3.status, "patched");
  assert.equal(host.children.length, 1, "all 3 sequential live folds coalesced into 1");
  assert.equal(host.children[0], row1);
  assert.equal(row1.getAttribute("data-row"), "e1");
  assert.equal(row1.getAttribute("data-from"), "10:01");
  assert.equal(row1.getAttribute("data-to"), "10:03");
  assert.equal(row1.getAttribute("data-count"), "3");
  assert.equal(fold1.getAttribute("data-key"), "system:e1");
  assert.equal(fold1.getAttribute("data-history-anchor"), "e1");
  assert.equal(fold1.hasAttribute("open"), true, "open state preserved");
  assert.equal(fold1.classList.contains("wb-show-sys"), true, "wb-show-sys preserved");
  assert.equal(elementById(fold1, "e1"), e1Node, "e1 DOM node preserved");
  assert.equal(elementById(fold1, "e2"), e2Node, "e2 DOM node preserved");
  assert.equal(fold1.querySelectorAll(".wb-entry").map(el => el.id).join(","), "e1,e2,e3");
  assert.equal(fold1.querySelector(".lbl")!.textContent, "3 events · 10:01–10:03");
  assert.equal(fold1.querySelector(".wb-fpv")!.textContent, "System events only");
  assert.equal(fold1.querySelector(".wb-fpv")!.classList.contains("wb-fpv-none"), true);
  // Newly inserted members are reported connected (never a detached removed row).
  assert.equal(r3.inserted.includes(elementById(fold1, "e3").dom), true);
});

test("burst exceeding DisplayTail mounts surviving gap before post-pass coalescing without fusing across gap", () => {
  const { section, host, next: base, dict } = mountedTimeline();
  const opts = { isProtected: defaultIsProtected, wsT: foldWsT };

  const p1 = resetLiveProjection(base, "0000000000000021");
  addFoldRowToProjection(p1, dict, [{ id: "e1", clock: "10:01", text: "First" }]);
  assert.equal(patchTopicDOM(section.dom, undefined, p1, dict, opts).status, "patched");

  // Burst jumps from e1 to e60 with a surviving gap covering e2..e59 (58 missing events).
  const p2 = resetLiveProjection(base, "0000000000000022");
  p2.nodes.live!.children!.push("gap:0:60");
  p2.nodes["gap:0:60"] = { kind: "gap", ref: "gap060", match: ".history-gap" };
  putFragment(dict, "gap060", '<div class="history-gap" data-after="0" data-before="60" data-count="59"><span class="gap-label">59 older</span></div>');
  addFoldRowToProjection(p2, dict, [{ id: "e60", clock: "11:00", text: "After burst" }]);
  assert.equal(patchTopicDOM(section.dom, p1, p2, dict, opts).status, "patched");

  assert.equal(host.children.length, 3, "row:e1, surviving gap, row:e60");
  assert.equal(host.children[0]!.getAttribute("data-row"), "e1");
  assert.equal(host.children[1]!.classList.contains("history-gap"), true);
  assert.equal(host.children[1]!.getAttribute("data-after"), "1");
  assert.equal(host.children[1]!.getAttribute("data-count"), "58");
  assert.equal(host.children[2]!.getAttribute("data-row"), "e60");
  assert.equal(host.children[0]!.getAttribute("data-count"), "1");
  assert.equal(host.children[2]!.getAttribute("data-count"), "1");
});

test("oversized mounted fold preserves true count, start-time, and system toggle at #51 and splits at #201", () => {
  const { section, doc, host, next: base, dict } = mountedTimeline();
  const opts = { isProtected: defaultIsProtected, wsT: foldWsT };

  // Mount an eager fold already containing e1..e50 (1 agent log + 49 system events).
  const initialEntries: FoldEntrySpec[] = [];
  for (let i = 1; i <= 50; i++) {
    const mm = String(i).padStart(2, "0");
    initialEntries.push({
      id: `e${i}`,
      kind: i === 1 ? "agent" : "system",
      clock: `09:${mm}`,
      text: i === 1 ? "Lead log one" : `Sys ${i}`,
    });
  }
  const mountedHtml = `<div class="timeline-row" data-row="e1" data-count="50" data-from="09:01" data-to="09:50">` +
    foldDetailsShellHtml("e1", initialEntries, "09:01", "09:50").replace("<wb-children></wb-children>", initialEntries.map(foldEntryHtml).join("")) +
    `</div>`;
  const row1 = parseRoot(doc, mountedHtml);
  host.appendChild(row1);
  const fold1 = row1.querySelector("details.system-run.wb-lfold")!;

  // Server projects DisplayTail=50 window (e2..e51), where e51 is a new system event.
  const tail51: FoldEntrySpec[] = [
    ...initialEntries.slice(1),
    { id: "e51", kind: "system", clock: "09:51", text: "Sys 51" },
  ];
  const p51 = resetLiveProjection(base, "0000000000000031");
  addFoldRowToProjection(p51, dict, tail51);
  const res51 = patchTopicDOM(section.dom, undefined, p51, dict, opts);
  assert.equal(res51.status, "patched");
  assert.equal(host.children.length, 1, "e51 appended into mounted e1..e50 fold");
  assert.equal(row1.getAttribute("data-row"), "e1");
  assert.equal(row1.getAttribute("data-from"), "09:01", "true start-time preserved (not clobbered by e2)");
  assert.equal(row1.getAttribute("data-to"), "09:51");
  assert.equal(row1.getAttribute("data-count"), "51", "true mounted count 51 preserved (not clobbered to 50)");
  assert.equal(fold1.querySelector(".lbl")!.textContent, "51 events · 09:01–09:51");
  assert.equal(fold1.querySelector(".wb-fpv")!.textContent, "Lead log one");
  assert.equal(fold1.querySelector(".wb-ftools")!.querySelector(".wb-fsys")!.textContent, "Show 50 system");

  // Fill mounted fold up to exact 200 cap (e52..e200), then receive e201 -> must split into a fresh row.
  for (let i = 52; i <= 200; i++) {
    const spec: FoldEntrySpec = { id: `e${i}`, kind: "system", clock: `10:${String(i % 60).padStart(2, "0")}`, text: `Sys ${i}` };
    fold1.appendChild(parseRoot(doc, foldEntryHtml(spec)));
  }
  row1.setAttribute("data-count", "200");
  row1.setAttribute("data-to", "10:20");

  const tail201: FoldEntrySpec[] = [];
  for (let i = 152; i <= 201; i++) {
    tail201.push({ id: `e${i}`, kind: "system", clock: `10:${String(i % 60).padStart(2, "0")}`, text: `Sys ${i}` });
  }
  const p201 = resetLiveProjection(base, "0000000000000032");
  addFoldRowToProjection(p201, dict, tail201);
  const res201 = patchTopicDOM(section.dom, p51, p201, dict, opts);
  assert.equal(res201.status, "patched");
  assert.equal(host.children.length, 2, "event #201 splits into a fresh timeline-row");
  assert.equal(row1.getAttribute("data-count"), "200", "older fold capped at 200");
  assert.equal(fold1.querySelectorAll(".wb-entry").length, 200);
  const row201 = host.children[1]!;
  const fold201 = row201.querySelector("details.system-run.wb-lfold")!;
  assert.equal(row201.getAttribute("data-row"), "e201");
  assert.equal(row201.getAttribute("data-count"), "1");
  assert.equal(fold201.getAttribute("data-key"), "system:e201");
  assert.equal(fold201.getAttribute("data-history-anchor"), "e201");
  assert.equal(fold201.querySelectorAll(".wb-entry").map(el => el.id).join(","), "e201");
  assert.equal(fold201.querySelector(".wb-fpv")!.textContent, "Sys 201");
  assert.equal(fold201.querySelector(".wb-fpv")!.classList.contains("wb-fpv-none"), false);
});

test("mixed data-stub fold stays unmutated on live arrival and subsequent arrivals coalesce into eager sibling", () => {
  const { section, doc, host, next: base, dict } = mountedTimeline();
  const opts = { isProtected: defaultIsProtected, wsT: foldWsT };

  // Mount a mixed stub fold (e.g. formed by an A3 stub+eager seam merge) containing e1..e2 with e2 mounted.
  const stubHtml =
    '<div class="timeline-row" data-row="e1" data-count="2" data-from="08:00" data-to="08:05">' +
    '<details class="system-run wb-lfold" data-key="system:e1" data-history-anchor="e1" ' +
    'data-stub="1" data-first="e1" data-last="e2" data-count="2" data-log-count="0" ' +
    'data-from="08:00" data-to="08:05" data-entries="e1 e2" data-routes="1@0 2@0" data-segments="e1:e1">' +
    '<summary aria-expanded="false"><span class="wb-fbar"><span class="lbl">2 events · <span class="wb-range-at">08:00–08:05</span></span>' +
    '<span class="wb-fl2" data-fold-summary=""><span class="wb-fpv wb-fpv-none">System events only</span></span></span></summary>' +
    foldEntryHtml({ id: "e2", clock: "08:05", text: "Mounted tail inside mixed stub" }) +
    '</details></div>';
  const stubRow = parseRoot(doc, stubHtml);
  host.appendChild(stubRow);
  const stubFold = stubRow.querySelector("details.system-run.wb-lfold")!;
  const stubSummaryBefore = stubFold.querySelector("summary")!.dom.outerHTML;

  // Live arrival targets row:e2 (matching the mixed stub via e2) with new event e3.
  const p1 = resetLiveProjection(base, "0000000000000041");
  addFoldRowToProjection(p1, dict, [
    { id: "e2", clock: "08:05", text: "Mounted tail inside mixed stub" },
    { id: "e3", clock: "08:10", text: "Fresh live event 3" },
  ]);
  assert.equal(patchTopicDOM(section.dom, undefined, p1, dict, opts).status, "patched");

  assert.equal(host.children.length, 2, "live arrival mounted as eager sibling after stub");
  assert.equal(host.children[0], stubRow);
  assert.equal(stubRow.getAttribute("data-count"), "2");
  assert.equal(stubRow.getAttribute("data-to"), "08:05");
  assert.equal(stubFold.getAttribute("data-stub"), "1");
  assert.equal(stubFold.getAttribute("data-entries"), "e1 e2");
  assert.equal(stubFold.getAttribute("data-routes"), "1@0 2@0");
  assert.equal(stubFold.getAttribute("data-last"), "e2");
  assert.equal(stubFold.getAttribute("data-segments"), "e1:e1");
  assert.equal(stubFold.querySelector("summary")!.dom.outerHTML, stubSummaryBefore, "stub summary completely untouched");
  assert.equal(stubFold.querySelector("#e3"), null, "e3 never appended into stub");

  const eagerRow = host.children[1]!;
  const eagerFold = eagerRow.querySelector("details.system-run.wb-lfold")!;
  assert.equal(eagerFold.hasAttribute("data-stub"), false);
  assert.equal(eagerRow.getAttribute("data-row"), "e3");
  assert.equal(eagerRow.getAttribute("data-count"), "1");
  assert.equal(eagerRow.getAttribute("data-from"), "08:10");
  assert.equal(eagerRow.getAttribute("data-to"), "08:10");
  assert.equal(eagerFold.getAttribute("data-key"), "system:e3");
  assert.equal(eagerFold.getAttribute("data-history-anchor"), "e3");
  assert.equal(eagerFold.querySelector(".wb-fpv")!.textContent, "Fresh live event 3");

  // Second live arrival e4 targeting row:e2 mounts and coalesces into the eager sibling, never touching the stub.
  const p2 = resetLiveProjection(base, "0000000000000042");
  addFoldRowToProjection(p2, dict, [
    { id: "e2", clock: "08:05", text: "Mounted tail inside mixed stub" },
    { id: "e3", clock: "08:10", text: "Fresh live event 3" },
    { id: "e4", clock: "08:15", text: "Fresh live event 4" },
  ]);
  assert.equal(patchTopicDOM(section.dom, p1, p2, dict, opts).status, "patched");
  assert.equal(host.children.length, 2, "e4 coalesced into eager sibling without touching stub");
  assert.equal(host.children[0], stubRow);
  assert.equal(host.children[1], eagerRow);
  assert.equal(stubFold.getAttribute("data-entries"), "e1 e2");
  assert.equal(stubFold.querySelector("summary")!.dom.outerHTML, stubSummaryBefore);
  assert.equal(eagerRow.getAttribute("data-row"), "e3");
  assert.equal(eagerRow.getAttribute("data-count"), "2");
  assert.equal(eagerRow.getAttribute("data-from"), "08:10");
  assert.equal(eagerRow.getAttribute("data-to"), "08:15");
  assert.equal(eagerFold.querySelectorAll(".wb-entry").map(el => el.id).join(","), "e3,e4");
  assert.equal(eagerFold.querySelector(".lbl")!.textContent, "2 events · 08:10–08:15");
});

test("B1 1-event system divider upgrades to count-2 fold with pure-Node fallback and labelFold callback", () => {
  for (const useCallback of [false, true]) {
    const { section, host, next: base, dict } = mountedTimeline();
    const labelCalls: Array<{ key: string | null; from: string; to: string; entries: number }> = [];
    const opts = {
      isProtected: defaultIsProtected,
      wsT: foldWsT,
      ...(useCallback ? {
        labelFold(fold: Element, from: string, to: string) {
          const members = Array.from(fold.children).filter(c => c.classList.contains("wb-entry"));
          labelCalls.push({ key: fold.getAttribute("data-key"), from, to, entries: members.length });
          const lbl = fold.querySelector(".lbl");
          if (lbl) lbl.textContent = `cb:${members.length}:${from}-${to}`;
        },
      } : {}),
    };

    // 1-event B1 system-only fold using data-fold-preview (non-.entry-text system row).
    const p1 = resetLiveProjection(base, "0000000000000051");
    addFoldRowToProjection(p1, dict, [
      { id: "e1", clock: "14:00", at: 1700000060000, stamp: "2027-01-02 14:00", foldPreview: "Ask #7 answered" },
    ]);
    assert.equal(patchTopicDOM(section.dom, undefined, p1, dict, opts).status, "patched");
    const fold = host.children[0]!.querySelector("details.system-run.wb-lfold")!;
    assert.equal(fold.querySelector(".lbl")!.textContent, "14:00", "1-event system omits fold count prefix");
    assert.equal(fold.querySelector(".wb-fpv")!.textContent, "Ask #7 answered");
    assert.equal(fold.querySelector(".wb-fpv")!.classList.contains("wb-fpv-none"), false);

    // 2nd arrival (agent log) upgrades B1 divider to count-2 fold and adds .wb-ftools/.wb-fsys.
    const p2 = resetLiveProjection(base, "0000000000000052");
    addFoldRowToProjection(p2, dict, [
      { id: "e2", kind: "agent", clock: "14:05", at: 1700000360000, stamp: "2027-01-02 14:05", text: "Agent finished step" },
    ]);
    assert.equal(patchTopicDOM(section.dom, p1, p2, dict, opts).status, "patched");
    assert.equal(host.children.length, 1);

    if (useCallback) {
      assert.deepEqual(labelCalls, [{ key: "system:e1", from: "14:00", to: "14:05", entries: 2 }]);
      assert.equal(fold.querySelector(".lbl")!.textContent, "cb:2:14:00-14:05");
    } else {
      assert.equal(fold.querySelector(".lbl")!.textContent, "2 events · 14:00–14:05");
      const rangeAt = fold.querySelector(".wb-range-at")!;
      assert.equal(rangeAt.getAttribute("data-from-at"), "1700000060000");
      assert.equal(rangeAt.getAttribute("data-to-at"), "1700000360000");
      assert.equal(rangeAt.getAttribute("title"), "2027-01-02 14:00 – 14:05");
      assert.equal(fold.querySelector(".wb-fpv")!.textContent, "Agent finished step");
      assert.equal(fold.querySelector(".wb-fpv")!.classList.contains("wb-fpv-none"), false);
      assert.equal(fold.querySelector(".wb-ftools")!.querySelector(".wb-fsys")!.textContent, "Show 1 system");
    }
  }
});

test("trimmed server fold row renders accurate B1 1-event system divider when prefix is absent", () => {
  const { section, doc, host, next: base, dict } = mountedTimeline();
  const opts = { isProtected: defaultIsProtected, wsT: foldWsT };

  // Spacer marks e1 as evicted/absent.
  const spacer = doc.createElement("div");
  spacer.className = "wb-history-spacer";
  host.appendChild(spacer);

  // Server sends a 2-event row:e1 containing e1 (absent) and e2 (newly-missing system event with data-fold-preview).
  const p1 = resetLiveProjection(base, "0000000000000061");
  addFoldRowToProjection(p1, dict, [
    { id: "e1", kind: "agent", clock: "12:00", text: "Evicted log" },
    { id: "e2", kind: "system", clock: "12:05", at: 1700000300000, stamp: "2027-01-02 12:05", foldPreview: "State ready" },
  ]);
  assert.equal(
    patchTopicDOM(section.dom, undefined, p1, dict, { ...opts, evictedEntries: () => ["e1"] }).status,
    "patched",
  );
  assert.equal(host.children.length, 2);
  const row = host.children[1]!;
  const fold = row.querySelector("details.system-run.wb-lfold")!;
  assert.equal(row.getAttribute("data-row"), "e2");
  assert.equal(row.getAttribute("data-from"), "12:05");
  assert.equal(row.getAttribute("data-to"), "12:05");
  assert.equal(row.getAttribute("data-count"), "1");
  assert.equal(fold.getAttribute("data-key"), "system:e2");
  assert.equal(fold.getAttribute("data-history-anchor"), "e2");
  assert.equal(fold.querySelector(".lbl")!.textContent, "12:05", "trimmed 1-event system omits count prefix");
  assert.equal(fold.querySelector(".wb-fpv")!.textContent, "State ready");
  assert.equal(fold.querySelector(".wb-fpv")!.classList.contains("wb-fpv-none"), false);
  assert.equal(fold.querySelector(".wb-ftools"), null, "stale wb-ftools stripped after trimming log out");
});

test("owner-input, non-foldable entries, held rows, protected rows, and history-live boundary prevent coalescing", () => {
  const { section, doc, host, next: base, dict } = mountedTimeline();
  const opts = { isProtected: defaultIsProtected, wsT: foldWsT };

  // Mount initial fold e1 (safe) + reply e2 (non-foldable) + fold e3 (safe) + fold e4 (safe)
  // + fold e5 (owner-input) + fold e6 (joins e5).
  const p1 = resetLiveProjection(base, "0000000000000071");
  addFoldRowToProjection(p1, dict, [{ id: "e1", clock: "10:01", text: "Fold 1" }]);
  p1.nodes.live!.children!.push("row:e2");
  p1.nodes["row:e2"] = { kind: "row", ref: "row:e2", match: '.timeline-row[data-row="e2"]', children: ["e2"] };
  putFragment(dict, "row:e2", '<div class="timeline-row" data-row="e2"><wb-children></wb-children></div>');
  p1.nodes.e2 = { kind: "entry", ref: "e2", match: "#e2" };
  p1.entries_order.push("e2");
  p1.entries.e2 = { node: "e2", kind: "reply" };
  putFragment(dict, "e2", '<article class="wb-entry reply" id="e2" data-entry="e2"><div class="wb-reply">Reply</div></article>');
  addFoldRowToProjection(p1, dict, [{ id: "e3", clock: "10:03", text: "Fold 3" }]);
  addFoldRowToProjection(p1, dict, [{ id: "e4", clock: "10:04", text: "Fold 4" }]);
  // e5 has .owner-input header -> must not coalesce into e4.
  addFoldRowToProjection(p1, dict, [{ id: "e5", clock: "10:05", text: "After owner input" }], { ownerInput: true });
  // e6 is a normal fold after e5 -> CAN coalesce into e5 (older row may carry .owner-input!).
  addFoldRowToProjection(p1, dict, [{ id: "e6", clock: "10:06", text: "Joins e5" }]);

  assert.equal(patchTopicDOM(section.dom, undefined, p1, dict, opts).status, "patched");
  // e3 and e4 coalesced; e5 stayed split (owner-input on newer); e6 coalesced into e5!
  assert.deepEqual(host.children.map(el => el.getAttribute("data-row")), ["e1", "e2", "e3", "e5"]);
  assert.equal(host.children[2]!.getAttribute("data-count"), "2", "e3+e4 coalesced");
  assert.equal(host.children[3]!.getAttribute("data-count"), "2", "e5 (with owner-input) absorbed e6");

  // Place a sibling fold OUTSIDE .history-live (directly in .wb-history) to ensure boundary is never crossed.
  const outsideRow = parseRoot(doc,
    '<div class="timeline-row" data-row="e0" data-count="1" data-from="09:00" data-to="09:00">' +
    foldDetailsShellHtml("e0", [{ id: "e0", clock: "09:00", text: "Outside" }], "09:00", "09:00")
      .replace("<wb-children></wb-children>", foldEntryHtml({ id: "e0", clock: "09:00", text: "Outside" })) +
    '</div>');
  host.parentNode!.insertBefore(outsideRow, host);

  // Mark e5 row as data-wb-held, then append e7 -> e7 must NOT coalesce into held e5,
  // and outsideRow right before .history-live must never coalesce with e1.
  host.children[3]!.setAttribute("data-wb-held", "1");
  const p2 = resetLiveProjection(base, "0000000000000072");
  addFoldRowToProjection(p2, dict, [{ id: "e7", clock: "10:07", text: "After held" }]);
  assert.equal(patchTopicDOM(section.dom, p1, p2, dict, opts).status, "patched");
  assert.deepEqual(host.children.map(el => el.getAttribute("data-row")), ["e1", "e2", "e3", "e5", "e7"]);
  assert.equal(outsideRow.parentNode, host.parentNode, "outside fold untouched");
  assert.equal(outsideRow.getAttribute("data-count"), "1");
  assert.equal(host.children[0]!.getAttribute("data-count"), "1", "e1 never merged with outsideRow");

  // Select text inside e7 (protecting newer row), then mount e8? First test protecting newer row e7
  // when e5 is unheld: e7 stays separate while protected, and merges once selection collapses.
  host.children[3]!.removeAttribute("data-wb-held");
  const e7Row = host.children[4]!;
  const selection = setSelection(doc, e7Row.querySelector(".entry-text")!);
  const p3 = resetLiveProjection(base, "0000000000000073");
  addFoldRowToProjection(p3, dict, [{ id: "e8", clock: "10:08", text: "After protected e7" }]);
  assert.equal(patchTopicDOM(section.dom, p2, p3, dict, opts).status, "patched");
  assert.deepEqual(host.children.map(el => el.getAttribute("data-row")), ["e1", "e2", "e3", "e5", "e7", "e8"],
    "protected e7 neither absorbed into e5 nor absorbs e8");
  assert.equal(host.children[4], e7Row);
  selection.collapse();

  // Follow-up patch after selection collapses coalesces previously split e5 + e7 + e8 + e9.
  const p4 = resetLiveProjection(base, "0000000000000074");
  addFoldRowToProjection(p4, dict, [{ id: "e9", clock: "10:09", text: "Post-collapse coalescing" }]);
  assert.equal(patchTopicDOM(section.dom, p3, p4, dict, opts).status, "patched");
  assert.deepEqual(host.children.map(el => el.getAttribute("data-row")), ["e1", "e2", "e3", "e5"],
    "post-collapse patch coalesces e7, e8, and e9 into e5");
  assert.equal(host.children[3]!.getAttribute("data-count"), "5");
  assert.equal(
    host.children[3]!.querySelectorAll(".wb-entry").map(el => el.id).join(","),
    "e5,e6,e7,e8,e9",
  );
});

test("BoardJsonOptions.labelFold threads into live history fold coalescing", () => {
  const { section, doc, host, next: base, dict } = mountedTimeline();
  const labelCalls: Array<{ key: string | null; from: string; to: string }> = [];
  const ctrl = boardJson.createBoardJson({
    wsT: foldWsT,
    labelFold(fold, from, to) {
      labelCalls.push({ key: fold.getAttribute("data-key"), from, to });
    },
  });
  const p1 = resetLiveProjection(base, "0000000000000081");
  addFoldRowToProjection(p1, dict, [{ id: "e1", clock: "15:00", text: "First" }]);
  putFragment(dict, "shell", "");
  assert.equal(ctrl.applySnapshot({
    rev: "bj1:fold1",
    topic_order: ["alpha"],
    topics: { alpha: p1 },
    board_shell: { ref: "shell", mermaid: false, math: false, count_policy: 0, count_acks: 0, lazy_history: true },
    content_dict: Object.fromEntries(dict),
  }).ok, true);
  assert.equal(ctrl.patchTopic(section.dom, "alpha").status, "patched");
  assert.equal(host.children.length, 1);

  const p2 = resetLiveProjection(base, "0000000000000082");
  addFoldRowToProjection(p2, dict, [{ id: "e2", clock: "15:05", text: "Second" }]);
  assert.equal(ctrl.applyDelta({
    base_rev: "bj1:fold1",
    rev: "bj1:fold2",
    topic_upserts: { alpha: p2 },
    content_dict: Object.fromEntries(dict),
  }).ok, true);
  assert.equal(ctrl.patchTopic(section.dom, "alpha").status, "patched");
  assert.equal(host.children.length, 1);
  assert.deepEqual(labelCalls, [{ key: "system:e1", from: "15:00", to: "15:05" }]);
  assert.equal(doc.body.contains(section), true);
});

test("live append followed by coalescing relabels the surviving fold once, not twice", () => {
  const { section, host, next: base, dict } = mountedTimeline();
  const labelCalls: Array<{ key: string | null; from: string; to: string; entries: number }> = [];
  const opts = {
    isProtected: defaultIsProtected,
    wsT: foldWsT,
    labelFold(fold: Element, from: string, to: string) {
      const members = Array.from(fold.children).filter(c => c.classList.contains("wb-entry"));
      labelCalls.push({ key: fold.getAttribute("data-key"), from, to, entries: members.length });
    },
  };

  // Mount initial fold row:e1 containing e1.
  const p1 = resetLiveProjection(base, "0000000000000091");
  addFoldRowToProjection(p1, dict, [{ id: "e1", clock: "10:01", text: "One" }]);
  assert.equal(patchTopicDOM(section.dom, undefined, p1, dict, opts).status, "patched");
  assert.equal(labelCalls.length, 0);

  // One patch appends e2 into existing row:e1 AND mounts adjacent eager fold row:e3,
  // which coalesces into row:e1 -> labelFold must run ONCE on the final 3-entry fold.
  const p2 = resetLiveProjection(base, "0000000000000092");
  addFoldRowToProjection(p2, dict, [
    { id: "e1", clock: "10:01", text: "One" },
    { id: "e2", clock: "10:02", text: "Two" },
  ]);
  addFoldRowToProjection(p2, dict, [{ id: "e3", clock: "10:03", text: "Three" }]);
  const res = patchTopicDOM(section.dom, p1, p2, dict, opts);
  assert.equal(res.status, "patched");
  assert.equal(host.children.length, 1);
  assert.equal(host.children[0]!.getAttribute("data-count"), "3");
  assert.deepEqual(labelCalls, [{ key: "system:e1", from: "10:01", to: "10:03", entries: 3 }]);
});

test("closed-older + open-newer coalescing sets open and summary aria-expanded=true on survivor", () => {
  const { section, doc, host, next: base, dict } = mountedTimeline();
  const opts = { isProtected: defaultIsProtected, wsT: foldWsT };

  // Pre-mount a closed older fold (e1) and an open newer fold (e2) as adjacent rows.
  const closedOlder = parseRoot(
    doc,
    '<div class="timeline-row" data-row="e1" data-count="1" data-from="11:00" data-to="11:00">' +
      foldDetailsShellHtml("e1", [{ id: "e1", clock: "11:00", text: "Older" }], "11:00", "11:00")
        .replace("<wb-children></wb-children>", foldEntryHtml({ id: "e1", clock: "11:00", text: "Older" })) +
      "</div>",
  );
  const openNewer = parseRoot(
    doc,
    '<div class="timeline-row" data-row="e2" data-count="1" data-from="11:05" data-to="11:05">' +
      foldDetailsShellHtml("e2", [{ id: "e2", clock: "11:05", text: "Newer" }], "11:05", "11:05")
        .replace('<details class="system-run wb-lfold"', '<details class="system-run wb-lfold" open=""')
        .replace('<summary aria-expanded="false">', '<summary aria-expanded="true">')
        .replace("<wb-children></wb-children>", foldEntryHtml({ id: "e2", clock: "11:05", text: "Newer" })) +
      "</div>",
  );
  host.appendChild(closedOlder);
  host.appendChild(openNewer);

  // Append e3 into openNewer so touched coalescing absorbs openNewer into closedOlder.
  const p = resetLiveProjection(base, "0000000000000095");
  addFoldRowToProjection(p, dict, [
    { id: "e2", clock: "11:05", text: "Newer" },
    { id: "e3", clock: "11:10", text: "Newest" },
  ]);
  const res = patchTopicDOM(section.dom, undefined, p, dict, opts);
  assert.equal(res.status, "patched");
  assert.equal(host.children.length, 1);
  assert.equal(host.children[0], closedOlder);
  const survivingFold = closedOlder.querySelector("details.system-run.wb-lfold")!;
  const survivingSummary = survivingFold.querySelector("summary")!;
  assert.equal(survivingFold.hasAttribute("open"), true, "surviving fold inherits open attribute");
  assert.equal(survivingSummary.getAttribute("aria-expanded"), "true", "surviving summary updates aria-expanded=true inline");
  assert.equal(closedOlder.getAttribute("data-count"), "3");
});

test("single tail arrival does not scan or relabel untouched distant folds earlier in history-live", () => {
  const { section, doc, host, next: base, dict } = mountedTimeline();

  // Mount distant untouched folds separated by non-foldable replies, plus a tail fold e30.
  const distantRows: TestElement[] = [];
  for (let i = 1; i <= 5; i++) {
    const fid = `e${i * 2 - 1}`;
    const rid = `e${i * 2}`;
    const clock = `09:0${i}`;
    const fRow = parseRoot(
      doc,
      `<div class="timeline-row" data-row="${fid}" data-count="1" data-from="${clock}" data-to="${clock}">` +
        foldDetailsShellHtml(fid, [{ id: fid, clock, text: `Distant ${i}` }], clock, clock)
          .replace("<wb-children></wb-children>", foldEntryHtml({ id: fid, clock, text: `Distant ${i}` })) +
        "</div>",
    );
    const rRow = parseRoot(
      doc,
      `<div class="timeline-row" data-row="${rid}"><article class="wb-entry reply" id="${rid}" data-entry="${rid}"><div class="wb-reply">Reply ${i}</div></article></div>`,
    );
    distantRows.push(fRow);
    host.appendChild(fRow);
    host.appendChild(rRow);
  }
  const tailRow = parseRoot(
    doc,
    '<div class="timeline-row" data-row="e30" data-count="1" data-from="10:00" data-to="10:00">' +
      foldDetailsShellHtml("e30", [{ id: "e30", clock: "10:00", text: "Tail" }], "10:00", "10:00")
        .replace("<wb-children></wb-children>", foldEntryHtml({ id: "e30", clock: "10:00", text: "Tail" })) +
      "</div>",
  );
  host.appendChild(tailRow);

  const labelCalls: Array<string | null> = [];
  const inspectedRows = new Set<string>();
  const opts = {
    isProtected(el: Element) {
      const r = el.getAttribute("data-row") ?? el.getAttribute("data-key");
      if (r) inspectedRows.add(r);
      return defaultIsProtected(el);
    },
    wsT: foldWsT,
    labelFold(fold: Element) {
      labelCalls.push(fold.getAttribute("data-key"));
    },
  };

  // Single tail arrival e31 coalesces with e30 without touching distant folds e1..e9.
  const p = resetLiveProjection(base, "0000000000000099");
  addFoldRowToProjection(p, dict, [{ id: "e31", clock: "10:01", text: "Tail next" }]);
  const res = patchTopicDOM(section.dom, undefined, p, dict, opts);
  assert.equal(res.status, "patched");
  assert.equal(tailRow.getAttribute("data-count"), "2");
  assert.deepEqual(labelCalls, ["system:e30"]);
  for (const dRow of distantRows) {
    const id = dRow.getAttribute("data-row")!;
    assert.equal(inspectedRows.has(id), false, `distant row ${id} should not be inspected`);
    assert.equal(inspectedRows.has("system:" + id), false, `distant fold system:${id} should not be inspected`);
  }
});

test("F1(a): live arrival in server A2 row spanning split 190+15 folds appends to newest fold and anchors at oldest", () => {
  const { section, doc, host, next: base, dict } = mountedTimeline();
  const opts = { isProtected: defaultIsProtected, wsT: foldWsT };

  function makeSpec(n: number): FoldEntrySpec {
    const hh = String(8 + Math.floor(n / 60)).padStart(2, "0");
    const mm = String(n % 60).padStart(2, "0");
    return { id: `e${n}`, kind: "system", clock: `${hh}:${mm}`, text: `Event ${n}` };
  }

  // Gap-loaded eager fold row1 (e5..e194, count 190) + live tail fold row2 (e195..e209, count 15),
  // kept split because 190 + 15 = 205 > 200.
  const specs1: FoldEntrySpec[] = [];
  for (let i = 5; i <= 194; i++) specs1.push(makeSpec(i));
  const specs2: FoldEntrySpec[] = [];
  for (let i = 195; i <= 209; i++) specs2.push(makeSpec(i));

  const row1 = parseRoot(
    doc,
    `<div class="timeline-row" data-row="e5" data-count="190" data-from="${specs1[0]!.clock}" data-to="${specs1.at(-1)!.clock}">` +
      foldDetailsShellHtml("e5", specs1, specs1[0]!.clock, specs1.at(-1)!.clock)
        .replace("<wb-children></wb-children>", specs1.map(foldEntryHtml).join("")) +
      "</div>",
  );
  const row2 = parseRoot(
    doc,
    `<div class="timeline-row" data-row="e195" data-count="15" data-from="${specs2[0]!.clock}" data-to="${specs2.at(-1)!.clock}">` +
      foldDetailsShellHtml("e195", specs2, specs2[0]!.clock, specs2.at(-1)!.clock)
        .replace("<wb-children></wb-children>", specs2.map(foldEntryHtml).join("")) +
      "</div>",
  );
  host.appendChild(row1);
  host.appendChild(row2);
  const row1ToBefore = row1.getAttribute("data-to");

  // Live event e210 arrives inside server A2 row:e161 (e161..e210, 50 events) preceded by a surviving gap (e1..e4).
  const tailSpecs: FoldEntrySpec[] = [];
  for (let i = 161; i <= 210; i++) tailSpecs.push(makeSpec(i));
  const p = resetLiveProjection(base, "0000000000000101");
  p.nodes.live!.children!.push("gap:0:5");
  p.nodes["gap:0:5"] = { kind: "gap", ref: "gap05", match: ".history-gap" };
  putFragment(dict, "gap05", '<div class="history-gap" data-after="0" data-before="5" data-count="4"><span class="gap-label">4 older</span></div>');
  addFoldRowToProjection(p, dict, tailSpecs);

  const res = patchTopicDOM(section.dom, undefined, p, dict, opts);
  assert.equal(res.status, "patched");
  assert.equal(host.children.length, 3, "gap mounts before row1, row1 and row2 remain split");
  assert.equal(host.children[0]!.classList.contains("history-gap"), true, "gap anchored before oldest mounted row (row1)");
  assert.equal(host.children[1], row1);
  assert.equal(host.children[2], row2);

  assert.equal(row1.getAttribute("data-count"), "190", "row1 count untouched");
  assert.equal(row1.getAttribute("data-to"), row1ToBefore, "row1 data-to untouched");
  assert.equal(row1.querySelectorAll(".wb-entry").length, 190);
  assert.equal(row1.querySelector("#e210"), null, "e210 never appended to older row1");

  assert.equal(row2.getAttribute("data-count"), "16", "row2 count incremented to 16");
  assert.equal(row2.getAttribute("data-to"), makeSpec(210).clock);
  assert.equal(row2.querySelectorAll(".wb-entry").length, 16);
  const allIds = host.querySelectorAll(".wb-entry").map(el => el.id);
  assert.deepEqual(
    allIds,
    Array.from({ length: 206 }, (_, i) => `e${i + 5}`),
    "strict chronological order e5..e210 preserved across split folds",
  );
});

test("F1(b): live arrival across protected split folds appends to newer fold and coalesces in order after unprotect", () => {
  const { section, doc, host, next: base, dict } = mountedTimeline();
  const opts = { isProtected: defaultIsProtected, wsT: foldWsT };

  const s1: FoldEntrySpec[] = [
    { id: "e1", clock: "10:01", text: "One" },
    { id: "e2", clock: "10:02", text: "Two" },
  ];
  const s2: FoldEntrySpec[] = [{ id: "e3", clock: "10:03", text: "Three" }];
  const row1 = parseRoot(
    doc,
    '<div class="timeline-row" data-row="e1" data-count="2" data-from="10:01" data-to="10:02">' +
      foldDetailsShellHtml("e1", s1, "10:01", "10:02")
        .replace("<wb-children></wb-children>", s1.map(foldEntryHtml).join("")) +
      "</div>",
  );
  const row2 = parseRoot(
    doc,
    '<div class="timeline-row" data-row="e3" data-count="1" data-from="10:03" data-to="10:03">' +
      foldDetailsShellHtml("e3", s2, "10:03", "10:03")
        .replace("<wb-children></wb-children>", s2.map(foldEntryHtml).join("")) +
      "</div>",
  );
  host.appendChild(row1);
  host.appendChild(row2);

  // Protect row1 with an active text selection.
  const selection = setSelection(doc, row1.querySelector(".entry-text")!);

  // Live event e4 arrives in server row:e1 ([e1, e2, e3, e4]).
  const allFour: FoldEntrySpec[] = [...s1, ...s2, { id: "e4", clock: "10:04", text: "Four" }];
  const p1 = resetLiveProjection(base, "0000000000000102");
  addFoldRowToProjection(p1, dict, allFour);
  assert.equal(patchTopicDOM(section.dom, undefined, p1, dict, opts).status, "patched");

  assert.equal(host.children.length, 2, "protected row1 stays split from row2");
  assert.equal(host.children[0], row1);
  assert.equal(host.children[1], row2);
  assert.deepEqual(row1.querySelectorAll(".wb-entry").map(el => el.id), ["e1", "e2"]);
  assert.deepEqual(row2.querySelectorAll(".wb-entry").map(el => el.id), ["e3", "e4"]);
  assert.equal(row1.getAttribute("data-count"), "2");
  assert.equal(row2.getAttribute("data-count"), "2");

  // Clear protection and apply next patch -> coalesces to [e1, e2, e3, e4] (never [e1, e2, e4, e3]).
  selection.collapse();
  const p2 = resetLiveProjection(base, "0000000000000103");
  addFoldRowToProjection(p2, dict, allFour);
  assert.equal(patchTopicDOM(section.dom, p1, p2, dict, opts).status, "patched");

  assert.equal(host.children.length, 1, "unprotected split folds coalesce");
  assert.equal(host.children[0], row1);
  assert.equal(row1.getAttribute("data-count"), "4");
  assert.equal(row1.getAttribute("data-from"), "10:01");
  assert.equal(row1.getAttribute("data-to"), "10:04");
  assert.deepEqual(row1.querySelectorAll(".wb-entry").map(el => el.id), ["e1", "e2", "e3", "e4"]);
});

test("F2: mounted tail entry inside a mixed data-stub fold receives patchEntryDerived without duplicating unmounted members", () => {
  const { section, doc, host, next: base, dict } = mountedTimeline();
  const opts = { isProtected: defaultIsProtected, wsT: foldWsT };

  const e10Open =
    '<article class="wb-entry system" id="e10" data-history-anchor="e10" data-entry="e10" data-kind="system" data-history-item="7" data-fold-preview="Item (07) open">' +
    '<div class="wb-hitem" data-state="open"><time class="entry-at" data-at="1700000600000" data-stamp="2027-01-02 08:10">08:10</time><span>Open ask</span></div></article>';
  const e11Html = foldEntryHtml({ id: "e11", clock: "08:11", text: "Mounted follow-up" });
  const stubHtml =
    '<div class="timeline-row" data-row="e1" data-count="4" data-from="08:01" data-to="08:11">' +
    '<details class="system-run wb-lfold" data-key="system:e1" data-history-anchor="e1" ' +
    'data-stub="1" data-first="e1" data-last="e11" data-count="4" data-log-count="0" ' +
    'data-from="08:01" data-to="08:11" data-entries="e1 e2 e10 e11" data-routes="1@0 2@0 10@0:7 11@0" data-segments="e1:e2">' +
    '<summary aria-expanded="false"><span class="wb-fbar"><span class="lbl">4 events · <span class="wb-range-at">08:01–08:11</span></span>' +
    '<span class="wb-fl2" data-fold-summary=""><span class="wb-fpv wb-fpv-none">System events only</span></span></span></summary>' +
    e10Open + e11Html +
    "</details></div>";
  const stubRow = parseRoot(doc, stubHtml);
  host.appendChild(stubRow);
  const stubFold = stubRow.querySelector("details.system-run.wb-lfold")!;
  const stubSummaryBefore = stubFold.querySelector("summary")!.dom.outerHTML;
  const e10Node = elementById(stubFold, "e10");

  // Live board-json delta updates e10's derived .wb-hitem state while also referencing a suppressed gap covering e1..e2.
  const p = resetLiveProjection(base, "0000000000000104");
  p.nodes.live!.children!.push("gap:0:10");
  p.nodes["gap:0:10"] = { kind: "gap", ref: "gap010", match: ".history-gap" };
  putFragment(dict, "gap010", '<div class="history-gap" data-after="0" data-before="10" data-count="2"></div>');
  p.nodes.live!.children!.push("row:e10");
  p.nodes["row:e10"] = { kind: "row", ref: "row:e10@104", match: '.timeline-row[data-row="e10"]', children: ["fold:e10"] };
  putFragment(dict, "row:e10@104", foldRowShellHtml("e10", 2, "08:10", "08:11"));
  p.nodes["fold:e10"] = { kind: "fold", ref: "fold:e10@104", match: 'details.system-run[data-key="system:e10"]', children: ["e10", "e11"] };
  putFragment(dict, "fold:e10@104", foldDetailsShellHtml("e10", [
    { id: "e10", clock: "08:10", foldPreview: "Item (07) answered" },
    { id: "e11", clock: "08:11", text: "Mounted follow-up" },
  ], "08:10", "08:11"));
  p.nodes.e10 = { kind: "entry", ref: "e10@104", match: "#e10" };
  p.nodes.e11 = { kind: "entry", ref: "e11@104", match: "#e11" };
  p.entries_order.push("e10", "e11");
  p.entries.e10 = { node: "e10", kind: "system", fold: "system:e10" };
  p.entries.e11 = { node: "e11", kind: "system", fold: "system:e10" };
  putFragment(
    dict,
    "e10@104",
    '<article class="wb-entry system" id="e10" data-history-anchor="e10" data-entry="e10" data-kind="system" data-history-item="7" data-fold-preview="Item (07) answered">' +
      '<div class="wb-hitem" data-state="answered"><time class="entry-at" data-at="1700000600000" data-stamp="2027-01-02 08:10">08:10</time><span>Answered ask</span></div></article>',
  );
  putFragment(dict, "e11@104", e11Html);

  const res = patchTopicDOM(section.dom, undefined, p, dict, opts);
  assert.equal(res.status, "patched");
  assert.equal(host.children.length, 1, "suppressed gap not mounted and stub row preserved");
  assert.equal(host.children[0], stubRow);
  assert.equal(elementById(stubFold, "e10"), e10Node, "e10 patched in place");
  assert.equal(e10Node.querySelector(".wb-hitem")!.getAttribute("data-state"), "answered");
  assert.equal(e10Node.querySelector(".wb-hitem")!.querySelector("span")!.textContent, "Answered ask");
  assert.deepEqual(stubFold.querySelectorAll(".wb-entry").map(el => el.id), ["e10", "e11"], "unmounted e1..e2 stay absent");
  assert.equal(stubFold.getAttribute("data-stub"), "1");
  assert.equal(stubFold.getAttribute("data-entries"), "e1 e2 e10 e11");
  assert.equal(stubFold.getAttribute("data-routes"), "1@0 2@0 10@0:7 11@0");
  assert.equal(stubFold.getAttribute("data-segments"), "e1:e2");
  assert.equal(stubFold.querySelector("summary")!.dom.outerHTML, stubSummaryBefore, "stub summary untouched");
});

test("M1: coalesceAdjacentFolds reaches touched seed past a FOLD_MAX prefix split ([100, 90, 20, 10] -> [190, 30])", () => {
  const { section, doc, host, next: base, dict } = mountedTimeline();
  const opts = { isProtected: defaultIsProtected, wsT: foldWsT };

  function makeRangeRow(start: number, count: number): TestElement {
    const specs: FoldEntrySpec[] = [];
    for (let i = start; i < start + count; i++) {
      const hh = String(8 + Math.floor(i / 60)).padStart(2, "0");
      const mm = String(i % 60).padStart(2, "0");
      specs.push({ id: `e${i}`, kind: "system", clock: `${hh}:${mm}`, text: `Event ${i}` });
    }
    const first = specs[0]!, last = specs.at(-1)!;
    return parseRoot(
      doc,
      `<div class="timeline-row" data-row="${first.id}" data-count="${count}" data-from="${first.clock}" data-to="${last.clock}">` +
        foldDetailsShellHtml(first.id, specs, first.clock, last.clock)
          .replace("<wb-children></wb-children>", specs.map(foldEntryHtml).join("")) +
        "</div>",
    );
  }

  // Pre-mount R0(100), R1(90), R2(20), R3(9), then append e220 into R3 so R3 becomes 10 and is touched.
  const r0 = makeRangeRow(1, 100);
  const r1 = makeRangeRow(101, 90);
  const r2 = makeRangeRow(191, 20);
  const r3 = makeRangeRow(211, 9);
  host.appendChild(r0);
  host.appendChild(r1);
  host.appendChild(r2);
  host.appendChild(r3);

  const r3Specs: FoldEntrySpec[] = [];
  for (let i = 211; i <= 220; i++) {
    const hh = String(8 + Math.floor(i / 60)).padStart(2, "0");
    const mm = String(i % 60).padStart(2, "0");
    r3Specs.push({ id: `e${i}`, kind: "system", clock: `${hh}:${mm}`, text: `Event ${i}` });
  }
  const p = resetLiveProjection(base, "0000000000000105");
  addFoldRowToProjection(p, dict, r3Specs);

  assert.equal(patchTopicDOM(section.dom, undefined, p, dict, opts).status, "patched");
  assert.equal(host.children.length, 2, "R0+R1 merged to 190 and R2+R3 merged to 30");
  assert.deepEqual(host.children.map(el => el.getAttribute("data-row")), ["e1", "e191"]);
  assert.deepEqual(host.children.map(el => el.getAttribute("data-count")), ["190", "30"]);
  assert.deepEqual(
    host.querySelectorAll(".wb-entry").map(el => el.id),
    Array.from({ length: 220 }, (_, i) => `e${i + 1}`),
  );
});

test("M8(a): moveReply removing an emptied reply row between two eager folds coalesces the newly adjacent folds", () => {
  const { section, doc, host, next: base, dict } = mountedTimeline();
  const opts = { isProtected: defaultIsProtected, wsT: foldWsT };

  const fold1 = parseRoot(
    doc,
    '<div class="timeline-row" data-row="e1" data-count="1" data-from="10:01" data-to="10:01">' +
      foldDetailsShellHtml("e1", [{ id: "e1", clock: "10:01", text: "Before reply" }], "10:01", "10:01")
        .replace("<wb-children></wb-children>", foldEntryHtml({ id: "e1", clock: "10:01", text: "Before reply" })) +
      "</div>",
  );
  const replyRow = parseRoot(
    doc,
    '<div class="timeline-row" data-row="e2"><article class="wb-entry" data-entry="e2" id="e2"><div class="wb-rcard"><div class="wb-rbody">Paired reply</div></div></article></div>',
  );
  const fold2 = parseRoot(
    doc,
    '<div class="timeline-row" data-row="e3" data-count="1" data-from="10:03" data-to="10:03">' +
      foldDetailsShellHtml("e3", [{ id: "e3", clock: "10:03", text: "After reply" }], "10:03", "10:03")
        .replace("<wb-children></wb-children>", foldEntryHtml({ id: "e3", clock: "10:03", text: "After reply" })) +
      "</div>",
  );
  const replyEl = replyRow.firstElementChild!;
  const replyBody = replyEl.querySelector(".wb-rbody")!;
  host.appendChild(fold1);
  host.appendChild(replyRow);
  host.appendChild(fold2);

  // Panel e4 arrives pairing e2, emptying replyRow between fold1 and fold2.
  const p = resetLiveProjection(base, "0000000000000106");
  p.nodes.live!.children!.push("row:e4");
  p.nodes["row:e4"] = { kind: "row", ref: "row:e4@106", match: '.timeline-row[data-row="e4"]', children: ["e4"] };
  putFragment(dict, "row:e4@106", '<div class="timeline-row" data-row="e4"><wb-children></wb-children></div>');
  p.nodes.e4 = { kind: "entry", ref: "e4@106", match: "#e4" };
  p.entries_order.push("e4");
  p.entries.p1 = p.entries.e4 = { node: "e4", kind: "panel", panel: "p1" };
  p.entries.e2 = { node: "e4", kind: "reply", parent: "e4" };
  putFragment(
    dict,
    "e4@106",
    '<article class="wb-entry" id="e4" data-entry="e4" data-panel="p1" data-reply-entry="e2">' +
      '<div class="entry-panel" id="p1"><div class="wb-pair-reply" id="e2" data-entry="e2"><div class="wb-rbody">Paired reply</div></div></div></article>',
  );

  assert.equal(patchTopicDOM(section.dom, undefined, p, dict, opts).status, "patched");
  assert.deepEqual(host.children.map(el => el.getAttribute("data-row")), ["e1", "e4"], "emptied reply row removed and fold1+fold2 coalesced");
  assert.equal(host.children[0], fold1);
  assert.equal(fold1.getAttribute("data-count"), "2");
  assert.equal(fold1.getAttribute("data-from"), "10:01");
  assert.equal(fold1.getAttribute("data-to"), "10:03");
  assert.deepEqual(fold1.querySelectorAll(".wb-entry").map(el => el.id), ["e1", "e3"]);
  assert.equal(replyEl.parentElement?.id, "p1");
  assert.equal(replyEl.querySelector(".wb-rbody"), replyBody);
});

test("M8(b): trimmed fresh row strips .owner-input when first leaf is not missing and keeps it when first leaf is missing", () => {
  // Case 1: e1 is absent (firstLeafMissing === false) -> .owner-input must be stripped from trimmed row e2.
  {
    const { section, doc, host, next: base, dict } = mountedTimeline();
    const opts = { isProtected: defaultIsProtected, wsT: foldWsT, evictedEntries: () => ["e1"] };
    const spacer = doc.createElement("div");
    spacer.className = "wb-history-spacer";
    host.appendChild(spacer);

    const p = resetLiveProjection(base, "0000000000000107");
    addFoldRowToProjection(
      p,
      dict,
      [
        { id: "e1", clock: "12:00", text: "Evicted first" },
        { id: "e2", clock: "12:05", text: "Remaining second" },
      ],
      { ownerInput: true },
    );
    assert.equal(patchTopicDOM(section.dom, undefined, p, dict, opts).status, "patched");
    const mountedRow = host.children[1]!;
    assert.equal(mountedRow.getAttribute("data-row"), "e2");
    assert.equal(mountedRow.querySelector(".owner-input"), null, ".owner-input stripped when first leaf was absent");
  }

  // Case 2: e1 is missing while e2 is absent (firstLeafMissing === true) -> .owner-input is preserved.
  {
    const { section, doc, host, next: base, dict } = mountedTimeline();
    const opts = { isProtected: defaultIsProtected, wsT: foldWsT, evictedEntries: () => ["e2"] };
    const spacer = doc.createElement("div");
    spacer.className = "wb-history-spacer";
    host.appendChild(spacer);

    const p = resetLiveProjection(base, "0000000000000108");
    addFoldRowToProjection(
      p,
      dict,
      [
        { id: "e1", clock: "12:00", text: "Missing first" },
        { id: "e2", clock: "12:05", text: "Evicted second" },
      ],
      { ownerInput: true },
    );
    assert.equal(patchTopicDOM(section.dom, undefined, p, dict, opts).status, "patched");
    const mountedRow = host.children[1]!;
    assert.equal(mountedRow.getAttribute("data-row"), "e1");
    assert.notEqual(mountedRow.querySelector(".owner-input"), null, ".owner-input kept when first leaf is missing");
  }
});

test("fallbackLabelFold preserves data-from-at/data-to-at/title when trailing sibling item is undated", () => {
  const { section, host, next: base, dict } = mountedTimeline();
  const opts = { isProtected: defaultIsProtected, wsT: foldWsT };

  const e1 = foldEntryHtml({ id: "e1", clock: "09:06", text: "First log", kind: "agent" });
  const e2 = foldEntryHtml({ id: "e2", clock: "09:07", text: "Second log", kind: "agent" });
  const askItem = '<article class="wb-entry system" id="ask:item-1" data-entry="ask:item-1" data-kind="system"><div class="wb-hitem" data-state="open"><span>Open ask</span></div></article>';

  // Mount initial fold with e1, then append e2 + undated ask:item-1 so
  // dirtyChrome triggers fallbackLabelFold with an undated trailing sibling.
  const p1 = resetLiveProjection(base, "0000000000000109");
  p1.nodes.live!.children!.push("row:e1");
  p1.nodes["row:e1"] = { kind: "row", ref: "row:e1@109", match: '.timeline-row[data-row="e1"]', children: ["fold:e1"] };
  putFragment(dict, "row:e1@109", foldRowShellHtml("e1", 1, "09:06", "09:06"));
  p1.nodes["fold:e1"] = { kind: "fold", ref: "fold:e1@109", match: 'details.system-run[data-key="system:e1"]', children: ["e1"] };
  putFragment(dict, "fold:e1@109", foldDetailsShellHtml("e1", [
    { id: "e1", clock: "09:06", text: "First log", kind: "agent" },
  ], "09:06", "09:06"));
  p1.nodes.e1 = { kind: "entry", ref: "e1@109", match: "#e1" };
  p1.entries_order.push("e1");
  p1.entries.e1 = { node: "e1", kind: "agent", fold: "system:e1" };
  putFragment(dict, "e1@109", e1);
  assert.equal(patchTopicDOM(section.dom, undefined, p1, dict, opts).status, "patched");

  const p2 = resetLiveProjection(p1, "0000000000000110");
  p2.nodes.live!.children!.push("row:e1");
  p2.nodes["row:e1"] = { kind: "row", ref: "row:e1@110", match: '.timeline-row[data-row="e1"]', children: ["fold:e1"] };
  putFragment(dict, "row:e1@110", foldRowShellHtml("e1", 2, "09:06", "09:07"));
  p2.nodes["fold:e1"] = { kind: "fold", ref: "fold:e1@110", match: 'details.system-run[data-key="system:e1"]', children: ["e1", "e2", "ask:item-1"] };
  putFragment(dict, "fold:e1@110", foldDetailsShellHtml("e1", [
    { id: "e1", clock: "09:06", text: "First log", kind: "agent" },
    { id: "e2", clock: "09:07", text: "Second log", kind: "agent" },
  ], "09:06", "09:07"));
  p2.nodes.e1 = { kind: "entry", ref: "e1@109", match: "#e1" };
  p2.nodes.e2 = { kind: "entry", ref: "e2@110", match: "#e2" };
  p2.nodes["ask:item-1"] = { kind: "entry", ref: "ask1@110", match: '#ask\\:item-1' };
  p2.entries_order.push("e1", "e2", "ask:item-1");
  p2.entries.e1 = { node: "e1", kind: "agent", fold: "system:e1" };
  p2.entries.e2 = { node: "e2", kind: "agent", fold: "system:e1" };
  p2.entries["ask:item-1"] = { node: "ask:item-1", kind: "system", fold: "system:e1" };
  putFragment(dict, "e2@110", e2);
  putFragment(dict, "ask1@110", askItem);

  assert.equal(patchTopicDOM(section.dom, p1, p2, dict, opts).status, "patched");
  const rangeAt = host.querySelector(".wb-range-at")!;
  assert.ok(rangeAt, ".wb-range-at present");
  assert.equal(rangeAt.getAttribute("data-from-at"), String(1700000000000 + 1 * 60000), "data-from-at populated from first timestamped member");
  assert.equal(rangeAt.getAttribute("data-to-at"), String(1700000000000 + 2 * 60000), "data-to-at skips undated trailing ask: sibling");
  assert.equal(rangeAt.getAttribute("title"), "2027-01-02 09:06 – 09:07");
});
