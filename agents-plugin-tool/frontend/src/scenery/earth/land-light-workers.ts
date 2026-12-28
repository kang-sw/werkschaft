import { makeCells } from './land-light-cells.ts';
import { LandLightCrew } from './land-light-crew.ts';
import { fillScratchBytes } from './land-light-fill.ts';
import { channels, openLevel, roomArrays, startGather } from './land-light-gather.ts';
import { withoutSamples } from './land-light-heights.ts';
import { emptyResult, finishLight, usualCacheEntries } from './land-light-output.ts';
import { prepareLandLight } from './land-light-prepare.ts';
import { heldBytes, lightStrip, stripBytes, stripsOf } from './land-light-strips.ts';
import type { Strip, StripLight } from './land-light-strips.ts';
import { localSun, packForSun, shadeSunRows } from './land-light-sun.ts';
import type { LandLightBackend, LandLightInput, LandLightResult, Levels } from './land-light-types.ts';

// The land light on three workers: the one that calls and two helpers. The first
// keeps the grids, prepares, gives out strips of rows and works on them too.
// Every calculation is that of one worker, so the bytes are the same.
const helpers = 2, usualStripRows = 16;

/** For measurements. The light depends on none of it. */
export type LandLightRun = {
  readonly stripRows?: number; // Rows of light cells in a strip, even.
  readonly isReversed?: boolean; // Gives the strips out from the last one on. The sun still goes from the finest level to the coarsest.
  readonly cacheEntries?: number; // Kept sources of coarser levels in each worker.
  readonly onPhase?: (phase: LandLightPhase) => void; // At the end of each.
  /**
   * Called with the finished bytes while the helpers are still there. They end
   * when it is done. The result is not touched again. `runSkyOnly` does all walks
   * once more without bounce, throws the bytes away and reports the phase `sky`.
   */
  readonly afterResult?: (result: LandLightResult, runSkyOnly: () => Promise<void>) => void | Promise<void>;
};
export type LandLightPhase = {
  readonly name: 'start' | 'prepare' | 'sun' | 'copies' | 'gather' | 'fill' | 'sky';
  readonly ms: number; // Elapsed.
  readonly strips: readonly number[]; // Worked out by this worker and by each helper.
  /**
   * Bytes of the working arrays, each buffer once. Together they are the most
   * that was alive in the phase, because within one arrays are only added. The
   * grids of the caller and the result are not in it.
   */
  readonly working: {
    readonly primary: number;
    readonly helpers: readonly number[]; // With what is on the way to them.
    readonly transport: number; // Buffers of the strips.
    readonly short: number; // Lines that a step makes for itself.
  };
};

/**
 * A backend of landLight() for a caller that is a worker itself. It starts two
 * helpers for each call and ends them with it. `helperSource` is the bundled
 * text of land-light-helper-main.ts.
 *
 * The helpers get copies, so the grids stay with the caller, who must not change
 * them before the call settles. If a helper fails or falls silent the call
 * rejects, without a part of the light.
 */
export const landLightWorkers = (helperSource: string): LandLightBackend => input => runLandLightWorkers(input, helperSource);

export async function runLandLightWorkers(input: LandLightInput, helperSource: string, run: LandLightRun = {}): Promise<LandLightResult> {
  const { stripRows = usualStripRows } = run, crew = new LandLightCrew();
  if (!Number.isInteger(stripRows) || stripRows < 2 || stripRows % 2 !== 0) throw new RangeError('land light: the rows of a strip are not a positive even number');
  try { return await workOut(input, helperSource, stripRows, run, crew); } finally { crew.close(); }
}

async function workOut(input: LandLightInput, helperSource: string, stripRows: number, { isReversed = false, cacheEntries = usualCacheEntries, onPhase, afterResult }: LandLightRun, crew: LandLightCrew): Promise<LandLightResult> {
  let now = performance.now();
  const own: (ArrayBufferView | null)[] = []; // Every working array of this worker.
  const report = (name: LandLightPhase['name'], short = 0) => {
    const last = now, strips = crew.takeCounts();
    now = performance.now();
    onPhase?.({ name, ms: now - last, strips, working: { primary: heldBytes(own), helpers: [...crew.held], transport: crew.transportBytes, short } });
  };
  // First of all, because a helper cannot start while this worker is busy.
  await crew.start(helperSource, helpers);
  report('start');

  const direction = localSun(input), prepared = prepareLandLight(input), { storage, top } = prepared, cells = makeCells(prepared);
  const packs = Array.from({ length: helpers }, () => ({ codes: [] as Uint16Array[], valid: [] as (Uint32Array | null)[] }));
  const { views, sun } = packForSun(prepared, cells, (l, codes, valid) => packs.forEach(pack => {
    pack.codes.push(codes.slice());
    pack.valid.push(prepared.heights[l]!.missing > 0 ? valid.slice() : null);
  }));
  const next = new Float32Array(Math.max(...cells.map(({ nx }) => nx))), tables = prepared.heights.flatMap(({ acrossSquared, aheadSquared }) => [acrossSquared, aheadSquared]);
  own.push(storage.codes, storage.valid, ...tables);
  // What the preparation held beyond these are its short lines.
  const lines = prepared.scratchBytes - own.reduce((sum, array) => sum + (array === storage.codes ? storage.arena : array!).byteLength, 0);
  own.push(...cells.map(({ todo }) => todo), next);
  packs.forEach(({ codes, valid }, n) => {
    const flags = cells.map(level => ({ ...level, todo: level.todo.slice() })) as unknown as typeof cells, heights = prepared.heights.map(withoutSamples) as unknown as typeof prepared.heights;
    crew.hand(n, { type: 'start', pack: { heights, codes, valid, cells: flags, direction, top, snowy: input.snowy, cacheEntries } }, [...codes, ...valid.filter(bits => bits !== null), ...flags.map(({ todo }) => todo)]);
  });
  crew.supply(stripBytes(cells, stripRows));
  report('prepare', lines);

  const inOrder = (strips: Strip[]) => isReversed ? strips.reverse() : strips, countOf = ({ level, from, to }: Strip) => (to - from) * cells[level]!.nx;
  // The sun of a level is written over the codes of finer ones, so each level waits for the one before.
  for (let l = 3; l >= 0; l--) await crew.run(inOrder(stripsOf('sun', l, cells[l]!, stripRows)), ({ level, from, to }) => {
    const { nx } = cells[level]!;
    shadeSunRows(views, level, cells[level]!, direction, top, from, to, sun[level]!.subarray(from * nx, to * nx), next);
  }, (strip, buffer) => sun[strip.level]!.set(new Float32Array(buffer, 0, countOf(strip)), strip.from * cells[strip.level]!.nx));
  report('sun');

  for (let n = 0; n < helpers; n++) {
    const copy = sun.map(part => part.slice()) as unknown as Levels<Float32Array>;
    crew.hand(n, { type: 'sun', sun: copy }, copy);
  }
  // From here on the codes of the sun are written over.
  const gather = startGather(input, prepared, cells, { sun, direction }, cacheEntries), light: StripLight = { room: gather, bounce: storage.bounce, open: level => openLevel(gather, level), walk: null };
  const result = emptyResult(cells);
  own.push(...roomArrays(gather));
  report('copies');

  const stripsOfAll = (kind: 'light' | 'sky') => inOrder(cells.flatMap((level, l) => stripsOf(kind, l, level, stripRows)));
  const placeOf = (strip: Strip) => channels * strip.from * cells[strip.level]!.nx;
  await crew.run(stripsOfAll('light'), strip => lightStrip(light, strip, result[strip.level]!.subarray(placeOf(strip), placeOf(strip) + channels * countOf(strip))),
    (strip, buffer) => result[strip.level]!.set(new Uint8Array(buffer, 0, channels * countOf(strip)), placeOf(strip)));
  report('gather');
  finishLight(prepared, cells, sun, result);
  report('fill', fillScratchBytes(cells));

  if (afterResult) {
    const sky = revocable(async () => {
      const out = new Uint8Array(stripBytes(cells, stripRows));
      now = performance.now();
      own.push(out);
      try {
        await crew.run(stripsOfAll('sky'), strip => lightStrip(light, strip, out), () => {});
        report('sky');
      } finally { own.pop(); }
    });
    try { await Promise.race([afterResult(result, sky.call), crew.guard()]); } finally { sky.revoke(); }
  }
  return result;
}

/** A function that can be taken back, so that whoever keeps it does not keep the storage behind it. */
function revocable(run: () => Promise<void>): { call: () => Promise<void>; revoke: () => void } {
  let held: (() => Promise<void>) | null = run;
  return { call: async () => { if (held === null) throw new Error('land light: the call has ended'); await held(); }, revoke: () => { held = null; } };
}
