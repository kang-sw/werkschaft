// Painted woodland behind the palace walls for the gallery "gyeonghoeru" ground.
//
// Three rounded-rectangle bands of vertical cards stand at true distance
// beyond the walls and the 3D groves. The leaf program paints each band as
// overlapping rows of pine and broadleaf crowns from the band's arc length and
// height (crown kind 3), cuts their ragged tops, and lights every crown with a
// dome normal against the real sun, so the mass parallaxes, reflects, fogs and
// turns with the season like the modelled trees in front of it.
//
// Card vertices use MAT.leaf: albedo [0, ring / 3, 3], uv.x arc length in
// metres (the seam sits due south, behind every camera), uv.y the band's crown
// height, the ao slot the ring index, no sway.
//
// Worker-safe: no DOM, window or document access.
import { MAT, MeshBuilder } from './ground-gyeonghoeru-mesh.ts';
import type { V3 } from './ground-gyeonghoeru-mesh.ts';
import { SITE } from './ground-gyeonghoeru-pavilion.ts';

/** Half extents (x, z) and crown height of each band, nearest first. */
export const WOODS_RINGS: readonly { a: number; b: number; h: number }[] = [
  { a: 186, b: 146, h: 22 },
  { a: 236, b: 196, h: 29 },
  { a: 305, b: 265, h: 37 },
];
/** Centre of the bands and the segment count of each. */
export const WOODS_CENTRE: readonly [number, number] = [-32, 4];
const SEG = 240;
const EXP = 4; // superellipse exponent: a rounded rectangle following the walls

export function paintedWoods(m: MeshBuilder) {
  const [cx, cz] = WOODS_CENTRE, y0 = SITE.bank - 0.6;
  WOODS_RINGS.forEach((ring, k) => {
    const pts: V3[] = [];
    for (let i = 0; i <= SEG; i++) {
      const th = -Math.PI / 2 + (i / SEG) * Math.PI * 2, c = Math.cos(th), s = Math.sin(th);
      const x = cx + ring.a * Math.sign(c) * Math.abs(c) ** (2 / EXP), z = cz + ring.b * Math.sign(s) * Math.abs(s) ** (2 / EXP);
      pts.push([x, 0, z]);
    }
    // tallest crown 1.1 h plus its fringe: no taller, so the cut-out pass shades little open sky
    const y1 = SITE.bank + ring.h * 1.12 + 2.2;
    let arc = 0, prev = -1, prevTop = -1;
    for (let i = 0; i <= SEG; i++) {
      const p = pts[i]!, a = pts[Math.max(0, i - 1)]!, b = pts[Math.min(SEG, i + 1)]!;
      if (i > 0) arc += Math.hypot(p[0] - a[0], p[2] - a[2]);
      // inward horizontal normal; cross(up, normal) runs along increasing arc length
      const tx = b[0] - a[0], tz = b[2] - a[2], tl = Math.hypot(tx, tz) || 1;
      const n: V3 = [-tz / tl, 0, tx / tl];
      const lo = m.vert([p[0], y0, p[2]], n, [0, k / 3, 3], MAT.leaf, arc, ring.h, k, 0);
      const hi = m.vert([p[0], y1, p[2]], n, [0, k / 3, 3], MAT.leaf, arc, ring.h, k, 0);
      if (prev >= 0) m.quad(prev, lo, hi, prevTop);
      prev = lo; prevTop = hi;
    }
  });
}
