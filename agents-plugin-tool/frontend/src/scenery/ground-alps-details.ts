import { mulberry32, TAU, normalize3, cross3, sub3 } from './math-utils.ts';
import type { Vec3 } from './types.ts';
import { axis, falls, floorY, lane, river, wallPoint } from './ground-alps-terrain.ts';

// Distant crowns have overlapping tiers. Nearby each bough is a bowed
// spine with fans of needles drooping on either side and a rising tip.
export function buildSpruce(close: boolean) {
  const v: number[] = [], idx: number[] = [], rng = mulberry32(518);
  const vertex = (a: number, r: number, y: number, light: number, off = 0) => {
    const c = Math.cos(a), s = Math.sin(a);
    v.push(c * r - off * s, y, s * r + off * c, light);
    return v.length / 4 - 1;
  };
  if (close) {
    for (let i = 0; i < 7; i++) {
      const a = TAU * i / 7, b = TAU * (i + 1) / 7;
      idx.push(vertex(a, .067, -.18, -1), vertex(b, .067, -.18, -1), vertex(a, 0, 1, -1));
    }
    for (let i = 0; i < 143; i++) {
      const t = i / 143, a = i * 2.4 + .56 * rng();
      const h = .19 + t * .802, r = (.64 + rng() * .56) * Math.pow(1 - t, .68);
      const y = h - r * (.044 + rng() * .093);
      let last = vertex(a, 0, h, .36);
      for (let j = 1; j <= 4; j++) {
        const u = j / 4;
        const across = (.3 - .21 * u) * r;
        const at = h + (y - h) * (1 - (1 - u) ** 2);
        const tip = vertex(a, u * r, at + .011 * u, .91 + .31 * rng());
        for (const side of [-1, 1]) {
          const tassel = vertex(a, (u - .09) * r, at - r * (.017 + .045 * rng()), .45, side * across);
          idx.push(last, tip, tassel);
          const spray = vertex(a, (u + .075) * r, at - r * .022, .76, side * across * (.58 + .7 * rng()));
          idx.push(tassel, tip, spray);
        }
        last = tip;
      }
    }
  } else {
    for (let i = 0; i < 3; i++) {
      const t = i / 3;
      const tip = vertex(0, 0, Math.min(1, t + .56), 1.25);
      const base = v.length / 4;
      for (let j = 0; j < 6; j++) {
        vertex(i * 2.4 + j * TAU / 6, (j % 2 ? .79 : 1.05) * (1 - .87 * t), t + rng() * .075, .55);
        idx.push(base + j, base + (j + 1) % 6, tip);
      }
    }
  }
  return { vertices: new Float32Array(v), indices: new Uint16Array(idx) };
}

// Small gabled dwellings and a steeple, at the same scale as the spruce.
export function buildVillage() {
  const rng = mulberry32(4406), vertices: number[] = [];
  const sites: [number, number][] = [];
  function house(u: number, z: number, church = false) {
    if (Math.abs(u - river(z)) < 21 || Math.abs(u - lane(z)) < 15 ||
        sites.some(([a, b]) => (a - u) ** 2 + (b - z) ** 2 < 24 ** 2)) return;
    sites.push([u, z]);
    const x = axis(z) + u, y = floorY(u, z);
    const angle = rng() * .84 - .59 + (rng() < .32 ? 1.571 : 0);
    const c = Math.cos(angle), s = Math.sin(angle);
    const p = (a: number, h: number, b: number): Vec3 => [x + c * a - s * b, y + h, z + c * b + s * a];
    function face(col: Vec3, a: Vec3, b: Vec3, c: Vec3, d?: Vec3) {
      const normal = normalize3(cross3(sub3(b, a), sub3(c, a)));
      for (const v of d ? [a, b, c, a, c, d] : [a, b, c]) vertices.push(...v, ...normal, ...col);
    }
    const wall: Vec3 = rng() < .36 || church ? [.86, .76, .57] : [.43, .23, .116];
    const roof: Vec3 = rng() < .52 ? [.285, .08, .042] : [.12, .112, .103];
    const r = church ? 8 : 4 + 4 * rng(), l = church ? 15 : 6 + 4 * rng();
    const h = church ? 14 : 5 + 7 * rng(), g = h + r * .64;
    for (const sign of [-1, 1]) {
      const a = sign * r, b = sign * l;
      face(wall, p(-a, -4, b), p(a, -4, b), p(a, h, b), p(-a, h, b));
      face(wall, p(-a, h, b), p(a, h, b), p(0, g, b));
      face(wall, p(a, -4, b), p(a, -4, -b), p(a, h, -b), p(a, h, b));
      face(roof, p(a * 1.21, h - 1, b * 1.15), p(a * 1.21, h - 1, -b * 1.15),
        p(0, g, -b * 1.15), p(0, g, b * 1.15));
    }
    if (church) {
      for (let i = 0; i < 4; i++) {
        const tower = (i: number, h: number) => p(6 * Math.cos(i * TAU / 4), h, 6 * Math.sin(i * TAU / 4) - l);
        face(wall, tower(i, -4), tower(i, 27), tower(i + 1, 27), tower(i + 1, -4));
        face([.065, .084, .081], tower(i, 27), p(0, 46, -l), tower(i + 1, 27));
      }
    }
  }
  house(lane(1880) - 48, 1880, true);
  for (const [z, n] of [[1940, 205], [2750, 61], [4250, 47]] as const) {
    for (let i = 0; i < n; i++) {
      const at = z + (rng() + rng() - 1) * 475;
      house(lane(at) + (rng() - .58) * 259, at);
    }
  }
  return { vertices: new Float32Array(vertices), houses: sites.length };
}

// Trace each fall from the edge of the hanging valley to the scree fan.
// Water clears every ledge below the lip, fans out and breaks into mist.
export function buildFalls() {
  const v: number[] = [], idx: number[] = [];
  for (const { side, z, width } of falls) {
    let edge = Infinity;
    for (let i = 0; i <= 144; i++) {
      const t = i / 144, s = 724 - 322 * t;
      const [x, y] = wallPoint(side, z, s);
      edge = Math.min(edge, x * side);
      const drift = t * (21 + 14 * Math.sin(4.8 * t));
      const w = width * (.64 + t * t * 1.45);
      for (const sign of [-1, 1]) {
        const k = v.length / 5;
        v.push(side * (edge - 3 - drift) + sign * w, y, z - sign * w * side, sign, t);
        if (i && sign === 1) idx.push(k - 3, k - 2, k, k - 3, k, k - 1);
      }
    }
  }
  return { vertices: new Float32Array(v), indices: new Uint16Array(idx) };
}

// Sample the stage's curved lookout at blade-root spacing.
export function buildLookout() {
  const v: number[] = [], idx: number[] = [];
  for (let j = 0; j <= 120; j++) {
    const z = .55 + j * .16;
    for (let i = 0; i <= 256; i++) {
      const k = v.length / 2;
      v.push((i / 128 - 1) * (1.4 * z + .6), z);
      if (i && j) idx.push(k - 258, k - 1, k, k, k - 257, k - 258);
    }
  }
  return { vertices: new Float32Array(v), indices: new Uint16Array(idx) };
}
