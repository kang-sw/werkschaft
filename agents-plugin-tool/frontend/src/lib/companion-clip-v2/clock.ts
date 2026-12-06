export type Loop = readonly [startMs: number, endMs: number];
export type ClipMarker = { tick: number; name: string };
export type CueClock = { total: number; cue: number; cycle: number; released: boolean; done: boolean };

const maxFrameMarks = 256;

export function safeClock(ms: number): number {
  return Math.min(Number.MAX_SAFE_INTEGER, ms);
}

export function milliseconds(seconds: number): number {
  // Snap near persisted ticks without quantizing the frame or waveform clock.
  const ms = seconds * 1000;
  const nearest = Math.round(ms);
  return Math.abs(ms - nearest) <= 1e-6 ? nearest : ms;
}

export function lowerBound<T>(items: readonly T[], tick: number, time: (item: T) => number): number {
  let lo = 0;
  let hi = items.length;
  while (lo < hi) {
    const mid = (lo + hi) >>> 1;
    if (time(items[mid]!) < tick) lo = mid + 1;
    else hi = mid;
  }
  return lo;
}

export function latestAt<T>(items: readonly T[], tick: number, time: (item: T) => number): number {
  let lo = 0;
  let hi = items.length;
  while (lo < hi) {
    const mid = (lo + hi) >>> 1;
    if (time(items[mid]!) <= tick) lo = mid + 1;
    else hi = mid;
  }
  return lo - 1;
}

export function cueClock(total: number, duration: number, loop: Loop | null, release?: number): CueClock {
  if (!loop) return { total, cue: Math.min(total, duration), cycle: 0, released: false, done: total >= duration };
  const [start, end] = loop;
  if (release !== undefined && total >= release) {
    const outro = end + total - release;
    return { total, cue: Math.min(outro, Math.max(end, duration)), cycle: 0, released: true, done: outro >= duration };
  }
  if (total < end) return { total, cue: total, cycle: 0, released: false, done: false };
  const length = end - start;
  const elapsed = total - start;
  return { total, cue: start + elapsed % length, cycle: Math.floor(elapsed / length), released: false, done: false };
}

function cueRange(marks: readonly ClipMarker[], from: number, to: number, notify: (name: string, timeSec: number) => void, budget: number): number {
  if (to <= from || budget === 0) return budget;
  const first = lowerBound(marks, from, mark => mark.tick);
  for (let i = first; budget > 0 && i < marks.length && marks[i]!.tick < to; ++i, --budget) {
    const mark = marks[i]!;
    notify(mark.name, mark.tick / 1000);
  }
  return budget;
}

export function emitMarks(
  marks: readonly ClipMarker[],
  previousTotal: number,
  total: number,
  loop: Loop | null,
  release: number | undefined,
  notify: (name: string, timeSec: number) => void,
): void {
  total = safeClock(total);
  previousTotal = safeClock(previousTotal);
  if (!marks.length || total <= previousTotal) return;
  let budget = maxFrameMarks;
  if (!loop) {
    cueRange(marks, previousTotal, total, notify, budget);
    return;
  }
  const [start, end] = loop;
  const loopEnd = Math.min(total, release ?? total);
  if (loopEnd > previousTotal) {
    const from = cueClock(previousTotal, end, loop);
    const to = cueClock(loopEnd, end, loop);
    if (from.cycle === to.cycle) budget = cueRange(marks, from.cue, to.cue, notify, budget);
    else {
      budget = cueRange(marks, from.cue, end, notify, budget);
      // Count down within the callback budget even when the clock jumps many cycles.
      if (lowerBound(marks, start, mark => mark.tick) < lowerBound(marks, end, mark => mark.tick)) {
        for (let cycle = from.cycle + 1; budget > 0 && cycle < to.cycle; ++cycle) {
          budget = cueRange(marks, start, end, notify, budget);
        }
      }
      budget = cueRange(marks, start, to.cue, notify, budget);
    }
  }
  if (release !== undefined && total > release) {
    cueRange(marks, end + Math.max(0, previousTotal - release), end + total - release, notify, budget);
  }
}
