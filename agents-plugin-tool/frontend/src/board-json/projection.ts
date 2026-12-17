import type { ItemProjection, TopicProjection } from "./types.ts";

// History capture needs the incoming canonical order before any patch holds a row.
export function historyOrderChanged(before: TopicProjection | undefined, next: TopicProjection | undefined): boolean {
  if (!before || !next) return false;
  const prev = before.entries_order ?? [], order = next.entries_order ?? [];
  return prev.length !== order.length || order.some((id, i) => id !== prev[i]);
}

export function sameItem(a: ItemProjection | undefined, b: ItemProjection | undefined): boolean {
  // The wire format omits held when false.
  return !!a && !!b && a.node === b.node && a.class === b.class && a.status === b.status &&
    (a.held ?? false) === (b.held ?? false) && a.entry === b.entry;
}

// Compare what the form displays. A partial patch can retain the previous
// topic hash and one protected item while updating its siblings.
export function appliedItemsChanged(before: TopicProjection | undefined, after: TopicProjection | undefined): boolean {
  if (!before || !after) return before !== after;
  const prev = before.items_order ?? [], order = after.items_order ?? [];
  if (prev.length !== order.length) return true;
  for (let i = 0; i < prev.length; i++) {
    const id = prev[i]!;
    if (id !== order[i] || !sameItem(before.items?.[id], after.items?.[id])) return true;
  }
  const settled = before.settled_items ?? [], next = after.settled_items ?? [];
  return settled.length !== next.length || settled.some((a, i) => {
    const b = next[i];
    return !a || !b || a.id !== b.id || a.node !== b.node || a.class !== b.class || a.status !== b.status;
  });
}
