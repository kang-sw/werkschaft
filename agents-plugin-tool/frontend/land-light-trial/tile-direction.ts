// The other order of the gather for tile-trace.mjs: the direction outside, then the distance step, then the
// receivers (the cells that are walked). In the bundle for it trace() is a generator that pauses before each
// direction and before each ground sample. Every receiver so keeps its own sums and does the same arithmetic in
// the same order as alone. Only what happens between two pauses of one receiver is new.
import type { landTiles } from './tile-trace.ts';

const directions = 8;
/** What a paused receiver gives instead of a tile when its next direction would begin. */
export const nextDirection = -1;
/**
 * Receivers in work together: all anchors of a block of 64 x 64 light cells, or as many of its cells that fit no
 * anchor. A solver would hold about 22 numbers for each, at most 128 bytes (place, normal, start, first step,
 * hash, four sums, and of the direction in work its two parts, lean, tangent, hidden, reach, distance, levels),
 * so 128 KiB for a batch. The generators here take more, which is not part of any count.
 */
export const batchReceivers = 1024, receiverBytes = 128;

type Receiver = { readonly walk: Generator<number, void, void>; readonly finish: () => void; readonly extra: boolean; readonly strip: number };

export class ReceiverQueue {
  counts = { batches: 0, receivers: 0, largestBatch: 0, distanceSteps: 0, tileGroups: 0 };
  private waiting: Receiver[] = [];
  private readonly tiles: typeof landTiles;

  constructor(tiles: typeof landTiles) { this.tiles = tiles; }

  start(): void { this.counts = { batches: 0, receivers: 0, largestBatch: 0, distanceSteps: 0, tileGroups: 0 }; }

  /** Keeps a walk for the batch. `finish` runs once its light is there. A full batch is walked at once. */
  add(walk: Receiver['walk'], finish: () => void): void {
    this.waiting.push({ walk, finish, extra: this.tiles.extra, strip: this.tiles.strip });
    if (this.waiting.length === batchReceivers) this.flush();
  }

  flush(): void {
    const { tiles, counts, waiting: batch } = this, { extra } = tiles;
    if (batch.length === 0) return;
    this.waiting = [];
    counts.batches++;
    counts.receivers += batch.length;
    counts.largestBatch = Math.max(counts.largestBatch, batch.length);
    let finished = 0;
    for (const { walk } of batch) if (walk.next().value !== nextDirection) throw new Error('a walk did not pause before its first direction');
    for (let n = 0; n < directions; n++) {
      tiles.look();
      // Receivers by the tile of their next sample, tiles in the order they come up.
      let groups = new Map<number, Receiver[]>();
      const resume = (receiver: Receiver) => {
        tiles.extra = receiver.extra;
        tiles.strip = receiver.strip;
        const { value: tile, done } = receiver.walk.next();
        if (done) {
          if (n !== directions - 1) throw new Error(`a walk ended in direction ${n}`);
          receiver.finish();
          finished++;
        } else if (tile !== nextDirection) {
          const group = groups.get(tile);
          if (group) group.push(receiver); else groups.set(tile, [receiver]);
        }
      };
      batch.forEach(resume);
      while (groups.size > 0) {
        const now = groups;
        groups = new Map();
        counts.distanceSteps++;
        counts.tileGroups += now.size;
        for (const group of now.values()) group.forEach(resume);
      }
    }
    if (finished !== batch.length) throw new Error(`${finished} of ${batch.length} walks ended`);
    tiles.extra = extra;
  }
}
