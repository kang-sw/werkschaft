export type Loop = readonly [startMs: number, endMs: number];
export type ClipMarker = { tick: number; name: string };
export type CueClock = { total: number; cue: number; cycle: number; released: boolean; done: boolean };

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

function cueRange(marks: readonly ClipMarker[], from: number, to: number, notify: (name: string) => void): void {
  if (to <= from) return;
  const first = lowerBound(marks, from, mark => mark.tick);
  for (let i = first; i < marks.length && marks[i]!.tick < to; ++i) notify(marks[i]!.name);
}

export function emitMarks(
  marks: readonly ClipMarker[],
  previousTotal: number,
  total: number,
  loop: Loop | null,
  release: number | undefined,
  notify: (name: string) => void,
): void {
  if (!marks.length || total <= previousTotal) return;
  if (!loop) {
    cueRange(marks, previousTotal, total, notify);
    return;
  }
  const [start, end] = loop;
  const loopEnd = Math.min(total, release ?? total);
  if (loopEnd > previousTotal) {
    const from = cueClock(previousTotal, end, loop);
    const to = cueClock(loopEnd, end, loop);
    if (from.cycle === to.cycle) cueRange(marks, from.cue, to.cue, notify);
    else {
      cueRange(marks, from.cue, end, notify);
      // The two fractional intervals are separate from any complete cycles.
      if (lowerBound(marks, start, mark => mark.tick) < lowerBound(marks, end, mark => mark.tick)) {
        for (let cycle = from.cycle + 1; cycle < to.cycle; ++cycle) cueRange(marks, start, end, notify);
      }
      cueRange(marks, start, to.cue, notify);
    }
  }
  if (release !== undefined && total > release) {
    cueRange(marks, end + Math.max(0, previousTotal - release), end + total - release, notify);
  }
}
