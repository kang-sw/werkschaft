import type { TopicProjection } from "./types.ts";

/** Unchanged keyed branches need no DOM inspection (history may be hydrated). */
export function unchangedBranches(prev: TopicProjection, next: TopicProjection): ReadonlySet<string> {
  const same = new Set<string>();
  const checked = new Set<string>();
  function visit(key: string): boolean {
    if (checked.has(key)) return same.has(key);
    checked.add(key);
    const a = prev.nodes[key], b = next.nodes[key];
    if (!a || !b || a.kind !== b.kind || a.ref !== b.ref || a.match !== b.match || JSON.stringify(a.slots ?? []) !== JSON.stringify(b.slots ?? [])) return false;
    const ac = a.children ?? [], bc = b.children ?? [];
    if (ac.length !== bc.length || ac.some((child, i) => child !== bc[i])) return false;
    const childrenSame = ac.map(visit).every(Boolean);
    if (!childrenSame) return false;
    same.add(key);
    return true;
  }
  // Visit through changed ancestors too; only their unchanged branches skip.
  for (const key of Object.keys(next.nodes)) if (!same.has(key)) visit(key);
  return same;
}
