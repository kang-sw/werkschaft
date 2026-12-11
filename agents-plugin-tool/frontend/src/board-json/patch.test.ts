import assert from "node:assert/strict";
import test from "node:test";
import { TestDocument, TestElement } from "../ws-view/test-dom.ts";
import { patchTopicDOM } from "./patch.ts";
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
