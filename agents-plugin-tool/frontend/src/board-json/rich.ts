import { parseSanitizedHTML, replaceNodeHTML, type PrepareFn } from "./insert.ts";
import type { FragmentLookup } from "./state.ts";
import type { TopicProjection } from "./types.ts";

/** Nearest stable body owner; pairing moves eN under pN without changing eN. */
function ownerOf(host: Element): string {
  for (let el: Element | null = host; el; el = el.parentElement) {
    const entry = el.getAttribute("data-entry");
    if (entry) return entry;
    if (/^(?:p[1-9][0-9]*|(?:item|check)-[1-9][0-9]*)$/.test(el.id)) return el.id;
    const topic = el.getAttribute("data-topic");
    if (topic !== null && el.matches("section.topic")) return "topic:" + topic;
  }
  return "";
}

/** A patch-local pool: never retain detached bodies beyond this synchronous patch. */
export function richInsertion(prev: TopicProjection, located: ReadonlyMap<string, Element>, dict: FragmentLookup, retiring: readonly Element[]): {
  dict: FragmentLookup; prepare: PrepareFn;
} {
  const retained: Array<{ owner: string; slot: number; ref: string; host: Element; nodes: Node[] }> = [];
  const owners = new Set<string>();
  const replaced: ChildNode[] = [];
  const positions = new Map<string, number>();
  function collect(source: Element, live: Element, fallback: string): void {
    const marker = source.children.length === 1 ? source.firstElementChild : null;
    if (marker?.tagName === "WB-FRAG") {
      const ref = marker.getAttribute("data-ref")!;
      const owner = ownerOf(source) || fallback;
      const slot = positions.get(owner) ?? 0;
      positions.set(owner, slot + 1);
      owners.add(owner);
      retained.push({ owner, slot, ref, host: live, nodes: Array.from(live.childNodes) });
      return;
    }
    if (source.tagName === "TEMPLATE") return;
    const children = Array.from(live.children).filter(el =>
      !el.matches(".sheet-width, .doc-frame-next, .wb-csr-conflict, .bpc-pending-pill"));
    Array.from(source.children).forEach((child, i) => {
      const actual = children[i];
      if (actual && child.tagName === actual.tagName) collect(child, actual, fallback);
    });
  }
  const slots = new Set<string>();
  for (const [key, node] of Object.entries(prev.nodes)) {
    for (const ref of node.slots ?? []) slots.add(ref);
    if (!node.slots?.length) continue;
    const live = located.get(key);
    if (!live) continue;
    const source = parseSanitizedHTML(live.ownerDocument, dict.get(node.ref)?.html ?? "").firstElementChild;
    if (source) collect(source, live, key);
  }
  return {
    // Keep body sentinels through structural assembly. Expand only after the
    // destination is connected, before removing a replaced shell.
    dict: { has: ref => dict.has(ref), get(ref) {
      const fragment = dict.get(ref);
      return fragment && slots.has(ref) ? { ...fragment, html: '<wb-frag data-ref="' + ref.replaceAll("&", "&amp;").replaceAll('"', "&quot;").replaceAll("<", "&lt;") + '"></wb-frag>' } : fragment;
    } },
    prepare(roots, replacing) {
      if (replacing) replaced.push(replacing);
      const placed = new Map<string, number>();
      for (const root of roots) {
        const markers = root.matches("wb-frag") ? [root] : Array.from(root.querySelectorAll("wb-frag"));
        for (const marker of markers) {
          const ref = marker.getAttribute("data-ref")!;
          const owner = ownerOf(marker);
          const slot = placed.get(owner) ?? 0;
          placed.set(owner, slot + 1);
          let index = retained.findIndex(body => body.owner === owner && body.slot === slot && body.ref === ref);
          // Only a genuinely new owner can inherit another retiring body's
          // identical content. Stable owners never exchange equal-content nodes.
          if (index < 0 && !owners.has(owner)) index = retained.findIndex(body => body.ref === ref &&
            (replaced.some(shell => shell.contains(body.host)) || retiring.some(shell => shell.contains(body.host))));
          const body = index >= 0 ? retained.splice(index, 1)[0] : undefined;
          if (body) {
            const parent = marker.parentElement!;
            for (const node of body.nodes) {
              // moveBefore preserves a connected iframe's browsing context.
              if (parent.moveBefore && node.isConnected) parent.moveBefore(node, marker);
              else parent.insertBefore(node, marker);
            }
            marker.remove();
          } else replaceNodeHTML(marker, dict.get(ref)?.html ?? "");
        }
      }
    },
  };
}
