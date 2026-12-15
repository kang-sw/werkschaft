import { bytes, MAX_BYTES, type Breadcrumb } from "./wire.ts";

// One sequence and one eviction boundary for shell and accepted child entries.
// The HTTP tail and the mirror cursor read the same slots.
export function createJournal() {
  const capacity = 500;
  let ring = new Array<Breadcrumb>(capacity);
  let seq = 0, sent = 0;

  function read(reverse: boolean, after: number, overhead: number): Breadcrumb[] {
    const entries: Breadcrumb[] = [];
    const first = Math.max(after + 1, seq - ring.length + 1);
    let size = overhead;
    for (let i = 0; i < 32 && first + i <= seq; i++) {
      const item = ring[(reverse ? seq - i : first + i) % ring.length]!;
      size += bytes(JSON.stringify(item)) + (i ? 1 : 0);
      if (size > MAX_BYTES) break;
      entries.push(item);
    }
    return reverse ? entries.reverse() : entries;
  }

  return {
    add(entry: Breadcrumb) {
      const item = { ...entry, seq: ++seq };
      ring[seq % ring.length] = item;
      return item;
    },
    recent: (overhead: number) => read(true, 0, overhead),
    pending: () => sent < seq,
    discard: () => { sent = seq; },
    take(urgent: boolean, overhead: number) {
      // A fatal signal must reach the preload with the incident in this batch,
      // even if the document is about to disappear with unsent history.
      const batch = read(urgent, sent, overhead);
      sent = batch.at(-1)?.seq ?? sent;
      return batch;
    },
    clear() {
      ring = new Array<Breadcrumb>(capacity);
      seq = sent = 0;
    },
  };
}

export type Journal = ReturnType<typeof createJournal>;
