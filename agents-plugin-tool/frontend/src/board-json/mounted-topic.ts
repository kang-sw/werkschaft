import { isClientOnlyElement } from "./patch-inspect.ts";
import { assembleNode } from "./assemble.ts";
import { parseSanitizedHTML } from "./insert.ts";
import type { FragmentLookup } from "./state.ts";
import type { NodeKind, NodeProjection, TopicProjection } from "./types.ts";

const shapes: Record<string, [string, NodeKind]> = {
  tophead: ["head", "head"], tdoc: ["doc", "doc"], trecap: ["recap", "recap"],
  "topic-stream": ["stream", "stream"], "wb-history": ["history", "stream"],
  "history-live": ["live", "stream"], "wb-asks": ["asks", "asks"], "wb-treply": ["treply", "static"],
};

// A draft may already exist when the JSON module loads. Compare server content
// independently of the live choice, note, clock and disclosure controls.
function cardContent(el: Element): string {
  const parts: string[] = [];
  function visit(child: Element) {
    if (child.matches(".wb-csr-conflict, .wb-csr-choice-notice, .bpc-pill-slot, time")) return;
    parts.push(child.tagName, child.getAttribute("data-opt") ?? "", child.getAttribute("data-v") ?? "",
      child.getAttribute("href") ?? "", child.getAttribute("title") ?? "",
      child.className.toString().split(/\s+/).filter(c => /^(wb-held|policy|arow|ckrow|rec|recommend)/.test(c)).join(" "));
    if (!child.children.length) parts.push(child.textContent ?? "");
    else for (const node of child.childNodes) {
      if (node.nodeType === 1) visit(node as Element);
      else if (node.nodeType === 3) parts.push(node.nodeValue ?? "");
    }
  }
  visit(el);
  return JSON.stringify(parts);
}

/** Recover only the mounted shell and form keys. An empty ref denotes a
 * DOM-only comparison, never a stored fragment or a copy of the topic HTML.
 * History has its own keyed lookup and is deliberately absent here. */
export function mountedTopic(section: Element, next: TopicProjection, dict: FragmentLookup): TopicProjection | null {
  let invalid = false;
  const nodes: Record<string, NodeProjection> = {};
  const items: TopicProjection["items"] = {};
  function add(el: Element, key: string, kind: NodeKind, match: string) {
    if (nodes[key]) { invalid = true; return; }
    const node: NodeProjection = { kind, ref: "", match };
    nodes[key] = node;
    if (kind === "card") {
      const fact = next.items[key], canonical = next.nodes[key];
      const fresh = canonical?.kind === "card" && parseSanitizedHTML(el.ownerDocument, assembleNode(next, dict, key)).firstElementChild;
      if (fact && fresh && cardContent(el) === cardContent(fresh)) {
        nodes[key] = canonical!;
        items[key] = fact;
      } else {
        items[key] = { node: key, class: el.matches(".ckrow") ? "check" : el.matches(".arow") ? "ack" : "policy",
          status: "open", held: el.classList.contains("wb-held") };
      }
      return;
    }
    if (!["topic", "stream", "asks", "group"].includes(kind)) return;
    const children: string[] = node.children = [];
    if (key === "live") return;
    const elements = Array.from(el.children).flatMap(child =>
      kind === "topic" && child.classList.contains("gal-pbody") ? Array.from(child.children) : [child]);
    for (const child of elements) {
      if (isClientOnlyElement(child)) continue;
      if (kind === "asks" || kind === "group") {
        const group = child.matches(".checks, .acks");
        const id = (group ? child.firstElementChild : child)?.id.match(/^(?:item|check)-(\d+)$/)?.[1];
        if (!id) { invalid = true; continue; }
        const checks = child.classList.contains("checks");
        const name = group ? "group:" + (checks ? "check:" : "ack:") + id : "item-" + id;
        add(child, name, group ? "group" : "card", group
          ? (checks ? ".checks" : ".acks") + ":nth-child(" + (children.length + 1) + ")" : "#" + child.id);
        children.push(name);
        continue;
      }
      const cls = Object.keys(shapes).find(token => child.classList.contains(token));
      if (!cls) {
        // Never mount a second copy over orphaned controls or history.
        const controls = "[data-entry], [data-id], .wb-csr-conflict, .history-live, .wb-treply, .wb-asks";
        if (child.matches(controls) || child.querySelector(controls)) invalid = true;
        continue;
      }
      const [name, type] = shapes[cls]!;
      add(child, name, type, "." + cls);
      children.push(name);
    }
  }
  add(section, next.root, "topic", "section.topic");
  if (invalid) return null;
  return { ...next, th: section.getAttribute("data-th") ?? "", nodes, items, items_order: Object.keys(items),
    entries_order: [], entries: {}, pairings: {}, settled_items: [] };
}
