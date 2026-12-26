// Keep the union of the full gallery pan at every aspect ratio. The lens
// bounds the horizontal slope at 535/1200 and the lower edge at .572*507/1200.
// Include tan(3°), tan(2°) and round outwards for the translated eye.
import { EYE } from './ground-namsan-land.ts';

const HALF = .501, DOWN = .278, DX = 5, DY = 3;

// A vertical prism stays in the set if even one corner could enter the frame.
export function visibleLots(data: Float32Array) {
  const result = new Float32Array(data.length);
  let next = 0;
  for (let i = 0; i < data.length; i += 12) {
    const x = data[i]!, y = data[i+1]!, z = data[i+2]!;
    const r = .5*Math.hypot(data[i+4]!,data[i+6]!);
    if (Math.abs(x) > HALF*z + DX + 1.12*r || y+data[i+5]! < EYE-DY-DOWN*(z+r)) continue;
    result.set(data.subarray(i,i+12),next);
    next += 12;
  }
  return result.subarray(0,next);
}

// For each angular interval retain a lower bound on the skyline of the
// preceding rows. A nearer ridge blocks the same ray even at the highest
// eye if *all* possible intercepts across the interval clear the far point.
export function visibleLandscape({ vertices: v, indices }: {vertices: Float32Array; indices: Uint32Array}) {
  const columns = 2048, scale = columns/(2*HALF);
  const horizon = new Float32Array(columns).fill(-Infinity);
  const row = new Float32Array(columns);
  const result: number[] = [];
  const left = (i: number) => Math.floor(columns*.5 + scale*(v[i]!-DX)/v[i+2]!);
  const right = (i: number) => Math.floor(columns*.5 + scale*(v[i]!+DX)/v[i+2]!);
  const slope = (i: number) => (v[i+1]!-EYE-DY)/v[i+2]!;
  function face(a: number, b: number, c: number) {
    const x = v[b]!-v[a]!, y = v[b+1]!-v[a+1]!, z = v[b+2]!-v[a+2]!;
    const u = v[c]!-v[a]!, t = v[c+1]!-v[a+1]!, w = v[c+2]!-v[a+2]!;
    const nx = y*w-z*t, ny = z*u-x*w, nz = x*t-y*u;
    const facing = -v[a]!*nx+(EYE-v[a+1]!)*ny-v[a+2]!*nz;
    if (facing+DX*Math.abs(nx)+DY*Math.abs(ny) >= -.001) result.push(a/8,b/8,c/8);
  }
  let i = 0;
  // Each terrain row is consecutive quads, in increasing X order. Leave
  // the turned tower, parapets and lamps at full detail.
  while (i < indices.length && v[indices[i]!*8+6]! <= 1) {
    const start = indices[i]!*8, depth = v[start+2]!, ridge = v[start+6] === 1;
    let end = start;
    if (ridge) row.fill(Infinity);
    do {
      const a = indices[i]!*8, b = indices[i+1]!*8, c = indices[i+2]!*8, d = indices[i+5]!*8;
      const lo = Math.max(0,Math.min(left(a),left(b)));
      const hi = Math.min(columns-1,Math.max(right(c),right(d)));
      // Use the lowest eye for the bottom edge, the highest for occlusion.
      const top = Math.max(slope(a),slope(b),slope(c),slope(d));
      for (let k = lo; k <= hi; k++) {
        if (top + 2*DY/depth < -DOWN || (ridge && horizon[k]! > top+.00001)) continue;
        face(a,b,c);
        face(c,b,d);
        break;
      }
      if (ridge) {
        const bottom = Math.min(slope(a),slope(c)), last = Math.min(columns-1,right(c));
        for (let k = Math.max(0,left(a)); k <= last; k++) row[k] = Math.min(row[k]!,bottom);
      }
      end = c;
      i += 6;
    } while (i < indices.length && v[indices[i]!*8+2] === depth && v[indices[i]!*8+6]! <= 1);
    if (!ridge) continue;
    const last = Math.min(columns,left(end));
    for (let k = Math.max(0,right(start)+1); k < last; k++) {
      if (row[k] !== Infinity) horizon[k] = Math.max(horizon[k]!,row[k]!);
    }
  }
  for (; i < indices.length; i++) result.push(indices[i]!);
  return new Uint32Array(result);
}
