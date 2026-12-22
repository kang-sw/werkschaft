// Visible rows only: hidden runs never participate in neighbor lookup.
// The skip index locates arbitrary insertions without scanning DOM siblings.
// Tail insertion uses per-level tails (constant expected work); all seam
// lookups use the doubly linked level-zero list in constant time.
interface Link<T> {
  key: string;
  value: T;
  prev: Link<T> | null;
  next: Link<T> | null;
  forward: Array<Link<T> | null>;
}
const LEVELS = 16;
export class VisibleNeighbors<T> {
  private heads: Array<Link<T> | null> = Array(LEVELS).fill(null);
  private tails: Array<Link<T> | null> = Array(LEVELS).fill(null);
  private rows = new Map<string, Link<T>>();
  private seed = 0x12345678;
  get size(): number { return this.rows.size; }
  get(key: string): T | undefined { return this.rows.get(key)?.value; }
  neighbors(key: string): { previous: T | undefined; next: T | undefined } {
    const row = this.rows.get(key);
    return { previous: row?.prev?.value, next: row?.next?.value };
  }
  private before(key: string): Array<Link<T> | null> {
    const before: Array<Link<T> | null> = Array(LEVELS).fill(null);
    let cursor: Link<T> | null = null;
    for (let i = LEVELS - 1; i >= 0; i--) {
      let next: Link<T> | null = cursor ? cursor.forward[i] ?? null : this.heads[i]!;
      while (next && next.key < key) {
        cursor = next;
        next = cursor.forward[i] ?? null;
      }
      before[i] = cursor;
    }
    return before;
  }
  set(key: string, value: T): void {
    const old = this.rows.get(key);
    if (old) { old.value = value; return; }
    // Deterministic geometric heights keep tests reproducible.
    let bits = this.seed;
    bits ^= bits << 13; bits ^= bits >>> 17; bits ^= bits << 5;
    this.seed = bits >>> 0;
    let height = 1;
    while (height < LEVELS && (bits & 1)) { height++; bits >>>= 1; }
    const tail = this.tails[0];
    const before = !tail || tail.key < key ? this.tails : this.before(key);
    const row: Link<T> = { key, value, prev: before[0] ?? null, next: null, forward: [] };
    for (let i = 0; i < height; i++) {
      const prev = before[i];
      const next = prev ? prev.forward[i] ?? null : this.heads[i]!;
      row.forward[i] = next;
      if (prev) prev.forward[i] = row; else this.heads[i] = row;
      if (!next) this.tails[i] = row;
    }
    row.next = row.forward[0] ?? null;
    if (row.next) row.next.prev = row;
    if (row.prev) row.prev.next = row;
    this.rows.set(key, row);
  }
  delete(key: string): { previous: T | undefined; next: T | undefined } {
    const row = this.rows.get(key);
    if (!row) return { previous: undefined, next: undefined };
    const result = { previous: row.prev?.value, next: row.next?.value };
    const before = this.before(key);
    for (let i = 0; i < row.forward.length; i++) {
      const prev = before[i], next = row.forward[i] ?? null;
      if (prev) prev.forward[i] = next; else this.heads[i] = next;
      if (!next) this.tails[i] = prev ?? null;
    }
    if (row.prev) row.prev.next = row.next;
    if (row.next) row.next.prev = row.prev;
    this.rows.delete(key);
    return result;
  }
  clear(): void {
    this.heads.fill(null); this.tails.fill(null); this.rows.clear();
  }
}
