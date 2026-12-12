// AVL indexes keep ordinary HUD changes logarithmic even when every retained
// job is a failure. Subtree weights answer folded summaries without visiting
// the folded rows. No index retains IDs after removal.
export interface OrderItem {
  id: string;
  group: number;
  time: number;
  attention: number;
  failures: number;
  warnings: number;
  live: number;
  ticking: number;
}

export interface Totals {
  count: number;
  attention: number;
  failures: number;
  warnings: number;
  live: number;
  ticking: number;
}

export interface Cost {
  visits: number;
  indexVisits: number;
  sorts: number;
}

type Weight = keyof Totals;
const weights: readonly Weight[] = ["count", "attention", "failures", "warnings", "live", "ticking"];
function zero(): Totals {
  return { count: 0, attention: 0, failures: 0, warnings: 0, live: 0, ticking: 0 };
}
function value(item: OrderItem, key: Weight): number { return key === "count" ? 1 : item[key]; }
export type OrderKey = Pick<OrderItem, "id" | "group" | "time">;
export function compareOrder(a: OrderKey, b: OrderKey): number {
  return a.group - b.group || a.time - b.time || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0);
}
const compare = compareOrder;

class Node {
  item: OrderItem;
  left: Node | null = null;
  right: Node | null = null;
  height = 1;
  sum = zero();
  constructor(item: OrderItem) { this.item = item; refresh(this); }
}
function height(n: Node | null): number { return n?.height ?? 0; }
function refresh(n: Node): void {
  n.height = 1 + Math.max(height(n.left), height(n.right));
  for (const key of weights) n.sum[key] = (n.left?.sum[key] ?? 0) + value(n.item, key) + (n.right?.sum[key] ?? 0);
}
function left(n: Node): Node {
  const r = n.right!;
  n.right = r.left; r.left = n; refresh(n); refresh(r); return r;
}
function right(n: Node): Node {
  const l = n.left!;
  n.left = l.right; l.right = n; refresh(n); refresh(l); return l;
}
function balance(n: Node): Node {
  refresh(n);
  if (height(n.left) - height(n.right) > 1) {
    if (height(n.left!.right) > height(n.left!.left)) n.left = left(n.left!);
    return right(n);
  }
  if (height(n.right) - height(n.left) > 1) {
    if (height(n.right!.left) > height(n.right!.right)) n.right = right(n.right!);
    return left(n);
  }
  return n;
}

export class OrderIndex {
  private root: Node | null = null;
  private items = new Map<string, OrderItem>();
  private cost: Cost;
  constructor(cost: Cost) { this.cost = cost; }
  get size(): number { return this.root?.sum.count ?? 0; }
  clear(): void { this.root = null; this.items.clear(); }
  has(id: string): boolean { return this.items.has(id); }
  /** Strict upper bound, including for a key absent from this index. No wrap. */
  upperBound(item: OrderKey): string | undefined {
    let n = this.root, next: string | undefined;
    while (n) {
      this.cost.indexVisits++;
      if (compare(item, n.item) < 0) { next = n.item.id; n = n.left; }
      else n = n.right;
    }
    return next;
  }
  successor(id: string): string | undefined {
    const item = this.items.get(id);
    return item ? this.upperBound(item) : undefined;
  }
  set(item: OrderItem): void {
    const old = this.items.get(item.id);
    if (old && compare(old, item) === 0 && weights.every(k => value(old, k) === value(item, k))) return;
    if (old) this.root = this.erase(this.root, old);
    this.items.set(item.id, item);
    this.root = this.insert(this.root, item);
  }
  delete(id: string): void {
    const item = this.items.get(id);
    if (!item) return;
    this.root = this.erase(this.root, item);
    this.items.delete(id);
  }
  private insert(n: Node | null, item: OrderItem): Node {
    if (!n) return new Node(item);
    this.cost.indexVisits++;
    if (compare(item, n.item) < 0) n.left = this.insert(n.left, item);
    else n.right = this.insert(n.right, item);
    return balance(n);
  }
  private erase(n: Node | null, item: OrderItem): Node | null {
    if (!n) return null;
    this.cost.indexVisits++;
    const cmp = compare(item, n.item);
    if (cmp < 0) n.left = this.erase(n.left, item);
    else if (cmp > 0) n.right = this.erase(n.right, item);
    else {
      if (!n.left) return n.right;
      if (!n.right) return n.left;
      let next = n.right;
      while (next.left) { this.cost.indexVisits++; next = next.left; }
      n.item = next.item;
      n.right = this.erase(n.right, next.item);
    }
    return balance(n);
  }
  rank(id: string): number {
    const item = this.items.get(id);
    if (!item) return -1;
    let n = this.root, rank = 0;
    while (n) {
      this.cost.indexVisits++;
      const cmp = compare(item, n.item), count = n.left?.sum.count ?? 0;
      if (!cmp) return rank + count;
      if (cmp < 0) n = n.left;
      else { rank += count + 1; n = n.right; }
    }
    return -1;
  }
  private at(rank: number, weight: Weight = "count"): string | undefined {
    let n = this.root;
    while (n) {
      this.cost.indexVisits++;
      const before = n.left?.sum[weight] ?? 0, own = value(n.item, weight);
      if (rank < before) n = n.left;
      else if (rank < before + own) return n.item.id;
      else { rank -= before + own; n = n.right; }
    }
    return undefined;
  }
  keys(offset = 0, limit = this.size): string[] {
    const out: string[] = [];
    const start = Math.max(0, Math.floor(offset)), end = start + Math.max(0, Math.floor(limit));
    const visit = (n: Node | null, base: number): void => {
      if (!n || base >= end || base + n.sum.count <= start) return;
      this.cost.indexVisits++;
      const rank = base + (n.left?.sum.count ?? 0);
      visit(n.left, base);
      if (rank >= start && rank < end) out.push(n.item.id);
      visit(n.right, rank + 1);
    };
    visit(this.root, 0);
    return out;
  }
  private prefix(count: number): Totals {
    const out = zero();
    let n = this.root;
    while (n && count > 0) {
      this.cost.indexVisits++;
      const before = n.left?.sum.count ?? 0;
      if (count <= before) { n = n.left; continue; }
      for (const key of weights) out[key] += (n.left?.sum[key] ?? 0) + value(n.item, key);
      count -= before + 1;
      n = n.right;
    }
    return out;
  }
  totals(offset = 0): Totals {
    const before = this.prefix(offset), out = zero();
    for (const key of weights) out[key] = (this.root?.sum[key] ?? 0) - before[key];
    return out;
  }
  first(offset = 0, weight: Weight = "count"): string | undefined {
    return this.at(this.prefix(offset)[weight], weight);
  }
  neighbor(id: string, direction: number): string | undefined {
    const rank = this.rank(id);
    if (rank < 0 || !this.size) return undefined;
    return this.at((rank + (direction < 0 ? -1 : 1) + this.size) % this.size);
  }
}
