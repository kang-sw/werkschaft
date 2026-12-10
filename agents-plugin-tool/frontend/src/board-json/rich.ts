import { parseSanitizedHTML, replaceNodeHTML, type PrepareFn } from "./insert.ts";
import type { FragmentLookup } from "./state.ts";
import type { TopicProjection } from "./types.ts";

/** A patch-local pool: never retain detached bodies beyond this synchronous patch. */
export function richInsertion(prev: TopicProjection, located: ReadonlyMap<string, Element>, dict: FragmentLookup, retiring: readonly Element[]): {
  dict: FragmentLookup; prepare: PrepareFn;
} {
  const retained = new Map<string, Array<{ owner: Element; nodes: Node[] }>>();
  const replaced: ChildNode[] = [];
  function collect(source: Element, live: Element): void {
    const marker = source.children.length === 1 ? source.firstElementChild : null;
    if (marker?.localName === "wb-frag") {
      const ref = marker.getAttribute("data-ref")!;
      const pool = retained.get(ref) ?? [];
      pool.push({ owner: live, nodes: Array.from(live.childNodes) });
      retained.set(ref, pool);
      return;
    }
    if (source.tagName === "TEMPLATE") return;
    const children = Array.from(live.children).filter(el =>
      !el.matches(".sheet-width, .doc-frame-next, .wb-csr-conflict, .bpc-pending-pill"));
    Array.from(source.children).forEach((child, i) => {
      const actual = children[i];
      if (actual && child.tagName === actual.tagName) collect(child, actual);
    });
  }
  const slots = new Set<string>();
  for (const [key, node] of Object.entries(prev.nodes)) {
    for (const ref of node.slots ?? []) slots.add(ref);
    if (!node.slots?.length) continue;
    const live = located.get(key);
    if (!live) continue;
    const source = parseSanitizedHTML(live.ownerDocument, dict.get(node.ref)?.html ?? "").firstElementChild;
    if (source) collect(source, live);
  }
  return {
    // Keep body sentinels through structural assembly. Expansion happens only
    // after the destination is connected, before the old shell is removed.
    dict: { has: ref => dict.has(ref), get(ref) {
      const fragment = dict.get(ref);
      return fragment && slots.has(ref) ? { ...fragment, html: '<wb-frag data-ref="' + ref.replaceAll("&", "&amp;").replaceAll('"', "&quot;").replaceAll("<", "&lt;") + '"></wb-frag>' } : fragment;
    } },
    prepare(roots, replacing) {
      if (replacing) replaced.push(replacing);
      for (const root of roots) {
        const markers = root.matches("wb-frag") ? [root] : Array.from(root.querySelectorAll("wb-frag"));
        for (const marker of markers) {
          const ref = marker.getAttribute("data-ref")!;
          const pool = retained.get(ref);
          // Equal HTML may be shared by surviving and newly inserted entries.
          // Only transfer a body whose old shell this patch actually retires.
          const index = pool?.findIndex(body => replaced.some(shell => shell.contains(body.owner)) ||
            retiring.some(shell => shell.contains(body.owner))) ?? -1;
          const body = index >= 0 ? pool!.splice(index, 1)[0] : undefined;
          if (body) {
            const nodes = body.nodes;
            const parent = marker.parentElement!;
            for (const node of nodes) {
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
