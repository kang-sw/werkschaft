import {
  RAIL_HISTORY_RESIDENCY_CAP, type RailHistoryBoundary, type RailHistoryPage, type RailHistoryRow,
} from "./rail-history-contract.ts";

type Key = Pick<RailHistoryRow, "id" | "bucket" | "activity_ms" | "seq">;
type KeySource = Pick<RailHistoryRow | RailHistoryBoundary, "id" | "bucket" | "activity_ms"> & { readonly seq?: number };

function key({ id, bucket, activity_ms, seq }: KeySource): Key {
  return { id, bucket, activity_ms, seq: seq ?? 0 };
}

function compare(a: Key, b: Key): number {
  if (a.bucket !== b.bucket) return (a.bucket ?? "") > (b.bucket ?? "") ? -1 : 1;
  return (b.activity_ms ?? 0) - (a.activity_ms ?? 0) || (a.id === b.id ? 0 : a.id < b.id ? -1 : 1);
}

// Slot objects are DOM identities (rail-history.ts reconcile()). Boundary
// extensions mutate cursor/end in place instead of replacing the slot.
export interface Segment {
  readonly number: number;
  cursor: string;
  end: Key;
  readonly rows: Key[];
}

export interface Gap {
  readonly cursor: string;
  end: Key;
}

export interface Reading {
  anchor?: Segment;
  selected?: string;
  focused?: string;
}

export interface Insertion {
  segment: Segment;
  row: RailHistoryRow;
}

// Only resident keys and one cursor per contiguous hole survive a response.
// The DOM owns the rendered content. Neither HTML nor evicted rows are cached.
export class RailHistoryModel {
  readonly slots: (Segment | Gap)[] = [];
  readonly byId = new Map<string, Segment>();
  next = "";
  exhausted = false;
  seq: number | undefined;
  private serial = 0;
  private readonly cap: number;
  // A scanned range ahead of the first slot whose rows were all filtered.
  // Never stored as an empty Segment; materialized when a row lands in it.
  private covered?: { cursor: string; end: Key };

  constructor(cap = RAIL_HISTORY_RESIDENCY_CAP) {
    this.cap = cap;
  }

  restart(): void {
    this.slots.length = 0;
    this.byId.clear();
    this.next = "";
    this.exhausted = false;
    this.seq = undefined;
    this.covered = undefined;
  }

  page(page: RailHistoryPage, hot: ReadonlySet<string>, reading: Reading, gap?: Gap): Segment | undefined {
    const index = gap ? this.slots.indexOf(gap) : this.slots.length;
    if (index < 0 || page.state !== "ok") return;
    // Later page high-waters cannot acknowledge changes in earlier segments.
    this.seq ??= page.seq;
    // The raw boundary may lie past the last surviving row when the server
    // filtered pending-hot rows; older servers omit it.
    const rawEnd = page.end ?? page.rows.at(-1);
    const complete = gap && (page.exhausted || (rawEnd && compare(key(rawEnd), gap.end) >= 0));
    const end = complete ? gap.end : rawEnd && key(rawEnd);
    const cursor = gap?.cursor ?? this.next;
    const segment: Segment | undefined = end ? { number: ++this.serial, cursor, end, rows: [] } : undefined;
    for (const row of page.rows) {
      if (!segment || (gap && compare(row, gap.end) > 0)) break;
      if (row.location === "hot" || (row.location !== "conflict" && hot.has(row.id)) || this.byId.has(row.id)) continue;
      segment.rows.push(key(row));
      this.byId.set(row.id, segment);
    }
    // A long since stream can grow a protected segment. If that leaves
    // insufficient space, keep the original cursor available for retry.
    if (segment && this.byId.size > this.cap) {
      const protectedPages = new Set([segment, this.byId.get(reading.focused ?? ""), this.byId.get(reading.selected ?? "")]);
      let required = 0;
      for (const item of protectedPages) required += item?.rows.length ?? 0;
      if (required > this.cap) {
        for (const row of segment.rows) this.byId.delete(row.id);
        return;
      }
    }
    if (gap) {
      if (complete) this.slots.splice(index, 1);
      else this.slots[index] = { cursor: page.next, end: gap.end };
    } else {
      this.next = page.next;
      this.exhausted = page.exhausted;
    }
    if (!segment?.rows.length) {
      if (end) this.cover(index, cursor, end);
      return;
    }
    // A covered prefix always lies before slots[0], so a segment landing there
    // (append, partial or complete leading-gap refill) inherits its start.
    if (index === 0 && this.covered) {
      segment.cursor = this.covered.cursor;
      this.covered = undefined;
    }
    this.slots.splice(index, 0, segment);
    // Keep the requested page even when the reader invokes Load More
    // without scrolling to the bottom of the previous page.
    this.trim(reading, segment);
    return segment;
  }

  remove(id: string): boolean {
    const segment = this.byId.get(id);
    if (!segment) return false;
    this.byId.delete(id);
    segment.rows.splice(segment.rows.findIndex(row => row.id === id), 1);
    if (!segment.rows.length) {
      const at = this.slots.indexOf(segment);
      this.slots.splice(at, 1);
      this.cover(at, segment.cursor, segment.end);
    }
    return true;
  }

  // Folds a scanned range [cursor, end] with no resident rows into the slot
  // at `at`'s neighbors so its rows stay routable without an empty Segment.
  private cover(at: number, cursor: string, end: Key): void {
    const prev = this.slots[at - 1], next = this.slots[at];
    if (prev) {
      if (compare(end, prev.end) > 0) prev.end = end;
      this.mergeGaps(at);
    } else if (next && "rows" in next) {
      next.cursor = this.covered?.cursor ?? cursor;
      this.covered = undefined;
    } else {
      const covered = this.covered;
      this.covered = { cursor: covered?.cursor ?? cursor, end: covered && compare(covered.end, end) > 0 ? covered.end : end };
    }
  }

  // A boundary is the last server key seen, independent of which rows survived
  // deduplication. Never infer a key by decoding an opaque pagination token.
  private range(row: Key): Segment | undefined {
    const covered = this.covered;
    const inCovered = covered && compare(row, covered.end) <= 0;
    if (!this.slots.length) {
      if (!this.exhausted && !inCovered) return;
      const end = covered && compare(covered.end, row) > 0 ? covered.end : key(row);
      const head: Segment = { number: ++this.serial, cursor: covered?.cursor ?? "", end, rows: [] };
      this.covered = undefined;
      this.slots.push(head);
      return head;
    }
    if (covered && inCovered) {
      const head: Segment = { number: ++this.serial, cursor: covered.cursor, end: covered.end, rows: [] };
      this.covered = undefined;
      this.slots.unshift(head);
      return head;
    }
    for (const slot of this.slots) {
      if (compare(row, slot.end) <= 0) return "rows" in slot ? slot : undefined;
    }
    const tail = this.slots.at(-1);
    if (this.exhausted && tail && "rows" in tail) return tail;
    return;
  }

  since(rows: readonly RailHistoryRow[], hot: ReadonlySet<string>, reading: Reading) {
    const removed: string[] = [];
    const inserted: Insertion[] = [];
    for (const row of rows) {
      if (row.location === "hot" || (row.location !== "conflict" && hot.has(row.id))) {
        if (this.remove(row.id)) removed.push(row.id);
        continue;
      }
      const prior = this.byId.get(row.id);
      if (prior && prior.rows.find(item => item.id === row.id)!.seq >= row.seq) continue;
      const segment = this.range(row);
      if (prior && prior !== segment && this.remove(row.id)) removed.push(row.id);
      if (!segment) continue;
      if (prior === segment) {
        segment.rows.splice(segment.rows.findIndex(item => item.id === row.id), 1);
        removed.push(row.id);
      }
      const at = segment.rows.findIndex(item => compare(row, item) < 0);
      inserted.push({ segment, row });
      segment.rows.splice(at < 0 ? segment.rows.length : at, 0, key(row));
      this.byId.set(row.id, segment);
      if (!this.trim(reading)) {
        // All remaining segments carry a lease. Leave the watermark pending
        // for explicit retry instead of dropping protected rows or growing.
        this.remove(row.id);
        inserted.pop();
        return { removed, inserted, paused: true };
      }
      if (compare(row, segment.end) > 0) segment.end = key(row);
    }
    return { removed, inserted, paused: false };
  }

  private trim(reading: Reading, incoming?: Segment): boolean {
    while (this.byId.size > this.cap) {
      const selected = this.byId.get(reading.selected ?? "");
      const focused = this.byId.get(reading.focused ?? "");
      const position = reading.anchor ? this.slots.indexOf(reading.anchor) : -1;
      const anchor = position < 0 ? this.slots.length - 1 : position;
      let farthest = -1;
      for (const [i, slot] of this.slots.entries()) {
        if (!("rows" in slot) || slot === selected || slot === focused || slot === incoming) continue;
        if (farthest < 0 || Math.abs(i - anchor) > Math.abs(farthest - anchor)) farthest = i;
      }
      if (farthest < 0) return false;
      const victim = this.slots[farthest] as Segment;
      for (const row of victim.rows) this.byId.delete(row.id);
      if (farthest === this.slots.length - 1) {
        this.slots.pop();
        this.next = victim.cursor;
        this.exhausted = false;
      } else {
        this.slots[farthest] = { cursor: victim.cursor, end: victim.end };
        this.mergeGaps(farthest + 1);
        this.mergeGaps(farthest);
      }
    }
    return true;
  }

  private mergeGaps(at: number): void {
    const left = this.slots[at - 1], right = this.slots[at];
    if (left && right && !("rows" in left) && !("rows" in right)) {
      left.end = right.end;
      this.slots.splice(at, 1);
    }
  }
}
