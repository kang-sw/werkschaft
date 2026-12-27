import { checkPlace, countSamples, limits } from './check.ts';
import type { HeightGrid, Place } from './place.ts';

// Little endian: magic, version, JSON bytes and sample count as uint32, the
// place without its samples as JSON padded with spaces to four bytes, then the
// float32 samples of each grid in order. Nothing follows.
const magic = 0x43504557; // 'WEPC'
const version = 1;
const headerBytes = 16;
const maxJsonBytes = 64 * 1024 * 1024;
// A shape has at most three containers, a hole one. The rest is the frame.
const maxContainers = limits.shapes * 3 + limits.grids + 32;

export function encodePlace(place: Place): Uint8Array {
  checkPlace(place);
  const grids = place.grids.map(({ samples: _, ...grid }) => grid);
  const text = JSON.stringify({ ...place, grids });
  if (text.length > maxJsonBytes) throw new Error('place file: shapes are too large');
  const json = new TextEncoder().encode(text), jsonBytes = Math.ceil(json.length / 4) * 4, samples = countSamples(grids);
  checkJson(json);
  const bytes = new Uint8Array(headerBytes + jsonBytes + samples * 4), data = new DataView(bytes.buffer);
  [magic, version, jsonBytes, samples].forEach((word, i) => data.setUint32(i * 4, word, true));
  bytes.set(json, headerBytes);
  bytes.fill(0x20, headerBytes + json.length, headerBytes + jsonBytes);
  let at = headerBytes + jsonBytes;
  for (const grid of place.grids) for (let i = 0; i < grid.samples.length; i++, at += 4) data.setFloat32(at, grid.samples[i]!, true);
  return bytes;
}

/** Sizes are checked against the real length before anything is allocated. */
export function decodePlace(bytes: Uint8Array): Place {
  if (bytes.length < headerBytes) throw new Error('place file: cut short');
  const data = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  if (data.getUint32(0, true) !== magic) throw new Error('place file: not a place file');
  if (data.getUint32(4, true) !== version) throw new Error('place file: version is not supported');
  const jsonBytes = data.getUint32(8, true), samples = data.getUint32(12, true);
  if (jsonBytes % 4 !== 0 || jsonBytes > maxJsonBytes || samples > limits.samples) throw new Error('place file: too large');
  if (bytes.length !== headerBytes + jsonBytes + samples * 4) throw new Error('place file: length does not match');
  const json = bytes.subarray(headerBytes, headerBytes + jsonBytes);
  checkJson(json);
  const place = JSON.parse(new TextDecoder('utf-8', { fatal: true, ignoreBOM: true }).decode(json)) as Place | null;
  const grids: HeightGrid[] | undefined = place?.grids;
  if (countSamples(grids) !== samples) throw new Error('place file: samples do not match the grids');
  let at = headerBytes + jsonBytes;
  for (const grid of grids!) {
    if (Object.hasOwn(grid, 'samples')) throw new Error('place file: samples stand in the wrong part');
    const plane = new Float32Array(grid.width * grid.height);
    for (let i = 0; i < plane.length; i++, at += 4) plane[i] = data.getFloat32(at, true);
    grid.samples = plane;
  }
  return checkPlace(place);
}

/** A few bytes of JSON can cost an object each, so count them before parsing. */
function checkJson(json: Uint8Array): void {
  if (json.length > maxJsonBytes) throw new Error('place file: shapes are too large');
  let containers = 0;
  for (let i = 0; i < json.length; i++) if (json[i] === 0x7b || json[i] === 0x5b) containers++;
  if (containers > maxContainers) throw new Error('place file: too many shapes');
}
