import assert from "node:assert/strict";
import test from "node:test";
import { TestDocument, TestElement } from "../ws-view/test-dom.ts";
import { patchTopicDOM } from "./patch.ts";
import {
  CONFLICT_CLASS,
  CONFLICT_KIND_ATTR,
  createCompositionTracker,
  defaultIsProtected,
  localDraftText,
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

  // 2) Label change touching treply ref while expanded defers treply without falling back.
  const nextRenamed = structuredClone(f.next);
  nextRenamed.th = "2222222222222222";
  nextRenamed.nodes.treply = { kind: "static", ref: "treply-v2", match: ".wb-treply" };
  const res2 = patchTopicDOM(section.dom, f.next, nextRenamed, dict, {
    isProtected: (el) => defaultIsProtected(el),
    wsT: (k) => k,
  });
  assert.equal(res2.status, "deferred");
  assert.ok(res2.deferred.includes("treply"));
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
    Object.defineProperty(el, "outerHTML", { get() {
      const tag = el.dom.localName;
      const attributes = Array.from(attrs, ([name, value]) => ` ${name}="${value}"`).join("");
      const body = el.children.length ? el.children.map(child => child.dom.outerHTML).join("") : el.textContent;
      return `<${tag}${attributes}>${body}</${tag}>`;
    } });
    const baseMatches = el.matches.bind(el);
    el.matches = (selector: string): boolean => selector.split(",").some(raw => {
      let s = raw.trim();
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
      const walk = (parent: TestElement): TestElement[] => parent.children.flatMap(child => [
        ...(child.matches(s) ? [child] : []), ...(!direct ? walk(child) : []),
      ]);
      return walk(el);
    });
    Object.defineProperty(el, "remove", { configurable: true, value: () => { el.parentNode?.removeChild(el); } });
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

function setSelection(doc: TestDocument, selected: TestElement | null, text: string): { collapse(): void; text(): string } {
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
    text: () => text,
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
  const selection = setSelection(selected.doc, body, "v1 body");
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
  assert.equal(selection.text(), "v1 body");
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
