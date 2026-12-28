import { viewHeights } from './land-light-cells.ts';
import type { HeightView } from './land-light-cells.ts';
import { channels, roomArrays, walkRoom } from './land-light-gather.ts';
import { heldBytes, lightStrip } from './land-light-strips.ts';
import type { HelperMessage, HelperPack, HelperReply, Strip, StripLight } from './land-light-strips.ts';
import { shadeSunRows } from './land-light-sun.ts';
import type { Levels } from './land-light-types.ts';

/** The part of a dedicated worker's global object that a helper uses. */
export type HelperScope = {
  onmessage: ((event: { readonly data: HelperMessage }) => void) | null;
  onmessageerror: (() => void) | null;
  postMessage(message: HelperReply, transfer: ArrayBuffer[]): void;
};

/**
 * Works out strips of the land light for landLightWorkers(). Everything it reads
 * is its own copy. The first error ends the work, and its text goes back.
 */
export function serveLandLight(scope: HelperScope): void {
  let work: HelperWork | null = null;
  const fail = (why: string) => {
    scope.onmessage = scope.onmessageerror = work = null;
    scope.postMessage({ type: 'failed', why }, []);
  };
  scope.onmessageerror = () => fail('a message could not be read');
  scope.onmessage = ({ data }) => {
    try {
      if (data.type === 'start') { work = new HelperWork(data.pack); return; }
      if (work === null) throw new Error('the heights are missing');
      if (data.type === 'sun') { work.sun = data.sun; return; }
      const { id, strip, buffer } = data;
      work.workOut(strip, buffer);
      scope.postMessage({ type: 'done', id, buffer, held: work.held() }, [buffer]);
    } catch (error) { fail(error instanceof Error ? error.message : String(error)); }
  };
  scope.postMessage({ type: 'ready' }, []);
}

class HelperWork {
  sun: Levels<Float32Array> | null = null;
  private readonly pack: HelperPack;
  private readonly views: HeightView[];
  // Made for the first strip that needs them.
  private next: Float32Array | null = null;
  private light: StripLight | null = null;

  constructor(pack: HelperPack) {
    this.pack = pack;
    this.views = pack.heights.map((heights, l) => viewHeights(heights, pack.codes[l], pack.valid[l]));
  }

  workOut(strip: Strip, buffer: ArrayBuffer): void {
    const { cells, direction, top } = this.pack, { kind, level, from, to } = strip, own = cells[level]!, count = (to - from) * own.nx;
    if (kind === 'sun') {
      this.next ??= new Float32Array(Math.max(...cells.map(({ nx }) => nx)));
      shadeSunRows(this.views, level, own, direction, top, from, to, new Float32Array(buffer, 0, count), this.next);
    } else lightStrip(this.light ??= this.startLight(), strip, new Uint8Array(buffer, 0, channels * count));
  }

  held(): number {
    const { sun, next, light, pack: { codes, valid, cells } } = this;
    return heldBytes([...codes, ...valid, ...cells.map(({ todo }) => todo), ...sun ?? [], next, ...light ? [light.bounce, ...roomArrays(light.room)] : []]);
  }

  /** All levels stay packed here. A view with codes gives the same light as the samples do. */
  private startLight(): StripLight {
    const { sun, views, pack: { cells, direction, top, snowy, cacheEntries } } = this;
    if (sun === null) throw new Error('the finished sun is missing');
    const largest = Math.max(...cells.map(({ nx, ny }) => nx * ny));
    return { room: walkRoom(views, cells, { sun, direction }, top, snowy, cacheEntries), bounce: new Float32Array(3 * largest), open: () => {}, walk: null };
  }
}
