import { levelSources, sourceTableBytes } from './land-light-bounce.ts';
import type { LightCells } from './land-light-cells.ts';
import { channels, gatherRows, walkOf } from './land-light-gather.ts';
import type { Walk, WalkRoom } from './land-light-gather.ts';
import { heightTableBytes } from './land-light-heights.ts';
import type { LandLightHeights } from './land-light-heights.ts';
import type { LocalSun } from './land-light-sun.ts';
import type { Levels } from './land-light-types.ts';

// What the caller's worker and its helpers have in common: strips of rows, the
// messages about them, and the light of one strip.

/** `sky` is `light` without the bounce. Only a diagnosis asks for it. */
export type Strip = { readonly kind: 'sun' | 'light' | 'sky'; readonly level: number; readonly from: number; readonly to: number };

/** All rows of a level from the first on. Only the last strip may be shorter. */
export const stripsOf = (kind: Strip['kind'], level: number, { ny }: LightCells, rows: number): Strip[] =>
  Array.from({ length: Math.ceil(ny / rows) }, (_, n) => ({ kind, level, from: n * rows, to: Math.min((n + 1) * rows, ny) }));

/** Bytes of a buffer that holds any strip: five bytes a cell, of which the sun takes four. */
export function stripBytes(cells: Levels<LightCells>, rows: number): number {
  const highest = Math.max(...cells.map(({ ny }) => ny)), widest = Math.max(...cells.map(({ nx }) => nx));
  return 4 * Math.ceil(channels * Math.min(rows, highest) * widest / 4);
}

/** All that a helper needs for the sun. Its heights come without the grids of the caller. */
export type HelperPack = {
  readonly heights: Levels<LandLightHeights>;
  readonly codes: readonly Uint16Array[];
  readonly valid: readonly (Uint32Array | null)[]; // Null for a level without missing samples.
  readonly cells: Levels<LightCells>;
  readonly direction: LocalSun;
  readonly top: number;
  readonly snowy: number;
  readonly cacheEntries: number;
};
export type HelperMessage =
  | { readonly type: 'start'; readonly pack: HelperPack }
  | { readonly type: 'sun'; readonly sun: Levels<Float32Array> } // The finished one, before the first strip of light.
  | { readonly type: 'strip'; readonly id: number; readonly strip: Strip; readonly buffer: ArrayBuffer };

/** `held` = bytes of all arrays the helper has, without the buffers that come with the strips. */
export type HelperReply =
  | { readonly type: 'ready' }
  | { readonly type: 'done'; readonly id: number; readonly buffer: ArrayBuffer; readonly held: number }
  | { readonly type: 'failed'; readonly why: string };

/** A message as a reply, or null if it is none. */
export function replyOf(data: unknown): HelperReply | null {
  if (typeof data !== 'object' || data === null) return null;
  const { type, id, buffer, held, why } = data as Record<string, unknown>;
  if (type === 'ready') return { type };
  if (type === 'failed' && typeof why === 'string') return { type, why };
  if (type === 'done' && typeof id === 'number' && buffer instanceof ArrayBuffer && typeof held === 'number' && Number.isSafeInteger(held) && held >= 0) return { type, id, buffer, held };
  return null;
}

/** Bytes of all buffers behind the arrays, each counted once, and of the tables every worker has. */
export function heldBytes(arrays: readonly (ArrayBufferView | null)[]): number {
  let sum = heightTableBytes + sourceTableBytes;
  for (const buffer of new Set(arrays.map(array => array?.buffer))) sum += buffer?.byteLength ?? 0;
  return sum;
}

/** The walks of one worker, with the bounce of the level it is on. */
export type StripLight = {
  readonly room: WalkRoom;
  readonly bounce: Float32Array; // Three values per light cell of the largest level.
  readonly open: (level: number) => void; // Before the first strip of a level.
  walk: Walk | null;
};

/**
 * The gathered bytes of a strip into `out`, which begins with it. Bytes of cells
 * that gather nothing stay as they were: the last step writes all of those.
 */
export function lightStrip(light: StripLight, { kind, level, from, to }: Strip, out: Uint8Array): void {
  const { room, bounce } = light, isSky = kind === 'sky';
  if (light.walk === null || light.walk.level !== level || (light.walk.sources === null) !== isSky) {
    light.open(level);
    if (!isSky) levelSources(room.ground, level, bounce);
    light.walk = walkOf(room, level, isSky ? null : room.ground.cells.map((_, m) => m === level ? bounce : null));
  }
  gatherRows(light.walk, from, to, room.rows, out, { anchors: 0, fitted: 0, walked: 0 });
}
