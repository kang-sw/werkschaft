import type { TopicProjection } from "./types.ts";

// Reuse the body comparison that establishes layout intent. A new current
// badge retires the old one, and a newly paired reply changes its parent
// article. Neither change is an edit to the existing message.
export function modifiedCard(previous: TopicProjection, next: TopicProjection, key: string): string | null {
  const node = next.nodes[key]!;
  if (previous.nodes[key]?.kind !== node.kind) return null;
  if (node.kind === "card") {
    const id = node.match.slice(1);
    return /^#(?:item|check)-[1-9]\d*$/.test(node.match) ? id : null;
  }
  if (node.kind !== "entry") return null;
  const entry = next.entries[key], old = previous.entries[key];
  if (!entry || !old || old.kind !== entry.kind || entry.kind === "system" || entry.historical || old.historical ||
      entry.parent || old.parent || !!entry.current !== !!old.current) return null;
  return key;
}
