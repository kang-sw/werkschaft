// Tells which part of each pixel of a map with one pixel per minute of arc is land, from
// the polygons of a shapefile. Pixel columns run from 180 W eastwards, rows from 90 N southwards.
export const minutesAcross = 21600, minutesDown = 10800;

/** Closed line of x, y, x, y ... in pixels. Land lies on its right, so holes run the other way round. */
export type Ring = { points: Float64Array; top: number; bottom: number; isHole: boolean };

/** The rings of all polygons in a .shp file. */
export function landRings(shp: Uint8Array): Ring[] {
  const data = new DataView(shp.buffer, shp.byteOffset, shp.byteLength), rings: Ring[] = [], polygon = 5, headerBytes = 100;
  if (shp.length < headerBytes || data.getUint32(0) !== 9994 || data.getUint32(24) * 2 !== shp.length || data.getUint32(32, true) !== polygon) throw new Error('not a whole shapefile of polygons');
  for (let at = headerBytes; at < shp.length;) {
    const record = at + 8, next = record + data.getUint32(at + 4) * 2;
    if (data.getUint32(record, true) !== polygon) throw new Error(`the shape at byte ${at} is no polygon`);
    const parts = data.getUint32(record + 36, true), count = data.getUint32(record + 40, true), first = record + 44 + parts * 4;
    if (first + count * 16 !== next) throw new Error(`the shape at byte ${at} has another length`);
    for (let part = 0; part < parts; part++) {
      const from = data.getUint32(record + 44 + part * 4, true), to = part + 1 < parts ? data.getUint32(record + 48 + part * 4, true) : count;
      rings.push(ringOf(Float64Array.from({ length: (to - from) * 2 }, (_, i) => data.getFloat64(first + (from * 2 + i) * 8, true))));
    }
    at = next;
  }
  return rings;
}

/** A ring from longitudes and latitudes in degrees, the last point being the first again. */
export function ringOf(degrees: ArrayLike<number>): Ring {
  const points = Float64Array.from(degrees, (value, i) => i % 2 ? (90 - value) * 60 : (value + 180) * 60);
  let top = Infinity, bottom = -Infinity, turn = 0;
  if (points.length < 8 || points[0] !== points.at(-2) || points[1] !== points.at(-1)) throw new Error('a ring is not closed');
  for (let i = 0; i < points.length; i += 2) {
    const x = points[i]!, y = points[i + 1]!;
    if (!(x >= 0 && x <= minutesAcross && y >= 0 && y <= minutesDown)) throw new Error(`a ring leaves the map at pixel ${x}, ${y}`);
    top = Math.min(top, y), bottom = Math.max(bottom, y);
    if (i > 0) turn += (points[i - 2]! - points[0]!) * (y - points[1]!) - (x - points[0]!) * (points[i - 1]! - points[1]!);
  }
  return { points, top, bottom, isHole: turn < 0 };
}

/**
 * 1 for each pixel in the rows from first up to end whose centre lies inside an odd number
 * of the rings, else 0. So a hole is out if its ring is given along with the one around it.
 */
export function centresInside(rings: readonly Ring[], first: number, end: number): Uint8Array {
  const inside = new Uint8Array((end - first) * minutesAcross);
  for (const { points, top, bottom } of rings) {
    if (bottom <= first || top >= end) continue;
    for (let i = 2; i < points.length; i += 2) {
      const x0 = points[i - 2]!, y0 = points[i - 1]!, x1 = points[i]!, y1 = points[i + 1]!;
      // An edge turns all centres east of it. Of its two ends only the northern one counts.
      const last = Math.min(end, Math.ceil(Math.max(y0, y1) - 0.5));
      for (let row = Math.max(first, Math.ceil(Math.min(y0, y1) - 0.5)); row < last; row++) {
        const column = Math.ceil(x0 + (x1 - x0) * (row + 0.5 - y0) / (y1 - y0) - 0.5);
        if (column < minutesAcross) inside[(row - first) * minutesAcross + Math.max(column, 0)]! ^= 1;
      }
    }
  }
  for (let at = 0; at < inside.length; at++) if (at % minutesAcross > 0) inside[at]! ^= inside[at - 1]!;
  return inside;
}

/**
 * The land part, 0 to 1, of each pixel in the rows from first up to end. The rings may
 * touch, but land must not lie on land. Areas are those on a sphere.
 *
 * Every edge adds the area between itself and the east end of the map to its rows, or
 * takes it away, depending on its direction. What is left is the area inside the rings.
 * An edge changes the pixel it runs through by a part and all pixels east of that by the
 * same amount, so it writes two differences, and a running sum along the row does the rest.
 */
export function landShares(rings: readonly Ring[], first: number, end: number): Float64Array {
  const shares = new Float64Array((end - first) * minutesAcross);
  for (const { points, top, bottom } of rings) {
    if (bottom <= first || top >= end) continue;
    for (let i = 2; i < points.length; i += 2) addEdge(shares, first, end, points[i - 2]!, points[i - 1]!, points[i]!, points[i + 1]!);
  }
  for (let row = first; row < end; row++) {
    const start = (row - first) * minutesAcross, whole = sineSpan(row, row + 1);
    let sum = 0;
    for (let at = start; at < start + minutesAcross; at++) {
      sum += shares[at]!;
      const share = sum / whole;
      if (share < -1e-6 || share > 1 + 1e-6) throw new Error(`land takes ${share} of pixel ${at - start}, ${row}`);
      // The sum does not come back to exactly 0 or 1.
      shares[at] = share < 1e-9 ? 0 : Math.min(share, 1);
    }
  }
  return shares;
}

function addEdge(shares: Float64Array, first: number, end: number, x0: number, y0: number, x1: number, y1: number): void {
  if (y0 === y1) return;
  const isNorthward = y1 < y0, sign = isNorthward ? 1 : -1;
  const [xa, ya, xb, yb] = isNorthward ? [x1, y1, x0, y0] : [x0, y0, x1, y1], west = Math.min(xa, xb), east = Math.max(xa, xb);
  const columnAt = (y: number) => y === ya ? xa : y === yb ? xb : Math.min(Math.max(xa + (xb - xa) * (y - ya) / (yb - ya), west), east);
  for (let row = Math.max(first, Math.floor(ya)); row < end && row < yb; row++) {
    const top = Math.max(ya, row), bottom = Math.min(yb, row + 1), from = columnAt(top), to = columnAt(bottom);
    const left = Math.min(from, to), right = Math.max(from, to), start = (row - first) * minutesAcross;
    // The y at which this piece passes x.
    const rowAt = (x: number) => x === from ? top : x === to ? bottom : top + (bottom - top) * (x - from) / (to - from);
    for (let column = Math.floor(left); column < minutesAcross; column++) {
      const near = Math.max(left, column), far = Math.min(right, column + 1);
      const nearRow = left === right ? top : rowAt(near), farRow = left === right ? bottom : rowAt(far);
      const area = sign * Math.abs(sineSpan(nearRow, farRow));
      // The part west of the edge. Its middle counts a little more or less, as a pixel narrows towards the pole.
      const beside = area * ((near + far) / 2 - column) + sign * (far - near) * narrowing(nearRow, farRow);
      shares[start + column]! += area - beside;
      if (column + 1 < minutesAcross) shares[start + column + 1]! += beside;
      if (far === right) break;
    }
  }
}

const unit = Math.PI / minutesDown;

/** What an edge that moves one pixel sideways between two rows adds to the area beside its middle. */
const narrowing = (from: number, to: number) => (to - from) * Math.abs(to - from) * unit ** 2 * Math.sin((minutesDown / 2 - (from + to) / 2) * unit) / 12;

/** Difference of the sines of two latitudes, given as rows: the area between them on a sphere. */
export function sineSpan(top: number, bottom: number): number {
  return 2 * Math.cos((minutesDown / 2 - (top + bottom) / 2) * unit) * Math.sin((bottom - top) / 2 * unit);
}
