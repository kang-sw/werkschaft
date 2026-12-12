import {
  collectFrozenDOM, COLLECT_DEADLINE_MS, CONTEXT_MAX_NODES, LINEAGE_MAX_SEGMENTS, regionContext, validRect,
} from "./lib/capture-context.ts";

// This entry has no exports or external dependencies. The capability route
// wraps the bundle in a classic script for both HTML and SVG CDATA.
window.addEventListener("message", async e => {
  if (window === window.parent || e.source !== window.parent) return;
  const ask = e.data?.wsPreviewSnapshot;
  const query = e.data?.wsPreviewLineage;
  if (ask) {
    const { token, maxNodes, remaining } = ask;
    if (typeof token !== "string" || token.length !== 36 || !Number.isSafeInteger(maxNodes) ||
        maxNodes <= 0 || maxNodes > CONTEXT_MAX_NODES || !Number.isFinite(remaining) || remaining <= 0) return;
    const snapshot = await collectFrozenDOM(document, { deadline: performance.now() + remaining, maxNodes }).catch(() => null);
    window.parent.postMessage({ wsPreviewSnapshot: { token, snapshot } }, "*");
    return;
  }
  if (!query || !Number.isSafeInteger(query.id) || query.id <= 0 || !validRect(query.rect)) return;
  const { x, y, width, height } = query.rect;
  const centre = document.elementFromPoint(x + width / 2, y + height / 2);
  let id: number | undefined;
  const snapshot = await collectFrozenDOM(document, {
    deadline: performance.now() + COLLECT_DEADLINE_MS, maxNodes: CONTEXT_MAX_NODES, centre, onCentre: n => { id = n; },
  }).catch(() => null);
  const context = regionContext(snapshot, query.rect, "frame");
  // Only the actual, admitted centre can supply legacy lineage. A private
  // hit must not make a lower overlapping sibling the legacy target.
  const rows = new Map(context.nodes.map(n => [n.id, n]));
  const hit = id !== undefined && context.hits[0] === id ? rows.get(id) : undefined;
  const chain: string[] = [];
  let parent = hit?.parent;
  while (parent != null && chain.length < LINEAGE_MAX_SEGMENTS) {
    const ancestor = rows.get(parent);
    if (!ancestor) break;
    chain.unshift(ancestor.segment);
    parent = ancestor.parent;
  }
  window.parent.postMessage({ wsPreviewLineage: {
    id: query.id, ok: !!hit, target: hit?.segment ?? "", text: hit?.text ?? "", chain, context,
  } }, "*");
});
