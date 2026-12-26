import { mulberry32, TAU, normalize3, cross3, sub3 } from './math-utils.ts';
import type { Vec3 } from './types.ts';
import { axis, falls, floorY, hamlet, lane, river, spurY, wallPoint } from './ground-alps-terrain.ts';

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

// Farmhouses on the high pasture share the valley's gable proportions.
// Coordinates are in metres, with the ridge along the local z axis.
export function buildVillage() {
  const rng = mulberry32(4406), vertices: number[] = [];
  const sites: [number, number][] = [];
  const weathering = mulberry32(8549);
  function building(x: number, y: number, z: number, angle: number, church: boolean, near: boolean) {
    const c = Math.cos(angle), s = Math.sin(angle);
    const p = (a: number, h: number, b: number): Vec3 => [x + c * a - s * b, y + h, z + c * b + s * a];
    const glass: Vec3 = [.023, .035, .043];
    const limewash = church ? 1 : .64 + .43 * weathering();
    const tiles = church ? 1 : .56 + .57 * weathering();
    function face(col: Vec3, a: Vec3, b: Vec3, c: Vec3, d?: Vec3) {
      const normal = normalize3(cross3(sub3(b, a), sub3(c, a)));
      const light = col === glass ? rng() : 0;
      const lit = light < .31 ? 0 : light * light;
      const patina = col === roof ? tiles : col === plaster || col === timber ? limewash : 1;
      for (const v of d ? [a, b, c, a, c, d] : [a, b, c]) {
        // Fade into the grass at the foot of the wall, including downhill
        // where more stone shows. Keep the lamp emission independent.
        const rise = near ? v[1] - spurY(v[0], v[2]) : v[1] - y;
        let value = patina * Math.min(1, Math.max(.27, .57 + .12 * rise));
        if (near && !church) {
          // The ridge dries first. Shade the wall beneath the eave and
          // the bottom of each gallery rail without tinting the glass.
          const top = v[1] - y;
          if (col === roof) value *= top > h ? 1.17 : .68;
          if (col === wall && v[1] >= y + h) value *= .48;
          if (col === rail && top < 4.5) value *= .34;
        }
        vertices.push(...v, ...normal, col[0] * value, col[1] * value, col[2] * value, lit);
      }
    }
    const plaster: Vec3 = [.796, .702, .529];
    const timber: Vec3 = [.31, .124, .058];
    const trim: Vec3 = [.114, .048, .024];
    const rail: Vec3 = [.257, .099, .043];
    const wall = church || rng() < .45 ? plaster : timber;
    const roof: Vec3 = church ? [.072, .091, .117] : rng() < .56 ? [.345, .124, .058] : [.185, .159, .121];
    const r = church ? 6.5 : 5.5 + 2.6 * rng(), l = church ? 11 : 6 + 3.4 * rng();
    const h = church ? 12 : 7.7 + 2.4 * rng(), g = h + r * (church ? .96 : .53);
    for (const sign of [-1, 1]) {
      const a = sign * r, b = sign * l;
      const end = (col: Vec3, left: number, right: number, bottom: number, top: number, offset = 0) => {
        const at = b + sign * offset;
        face(col, p(left, bottom, at), p(right, bottom, at), p(right, top, at), p(left, top, at));
      };
      const side = (col: Vec3, left: number, right: number, bottom: number, top: number, offset = 0) => {
        const at = a + sign * offset;
        face(col, p(at, bottom, left), p(at, bottom, right), p(at, top, right), p(at, top, left));
      };
      const base = near && !church ? plaster : wall;
      end(base, -a, a, -7, 3.8);
      side(base, b, -b, -7, 3.8);
      end(wall, -a, a, 3.8, h);
      side(wall, b, -b, 3.8, h);
      face(church ? wall : timber, p(-a, h, b), p(a, h, b), p(0, g, b));
      const eave = h - (g - h) * .19;
      const e = a * 1.19, f = b * 1.16;
      face(roof, p(e, eave, f), p(e, eave, -f), p(0, g, -f), p(0, g, f));
      if (near) {
        face(trim, p(e, eave - .47, f), p(e, eave - .47, -f), p(e, eave, -f), p(e, eave, f));
        face(trim, p(e, eave, f), p(0, g, f), p(0, g - .49, f), p(e, eave - .49, f));
        face(trim, p(0, g, -f), p(e, eave, -f), p(e, eave - .49, -f), p(0, g - .49, -f));
        if (!church) {
          // Projecting balcony, its timber posts and an off-centre chimney.
          side(rail, b, -b, 3.97, 5.03, .88);
          for (const post of [-.81, .81]) {
            side(trim, b * post + .26 * sign, b * post - .26 * sign, 3.95, h - .24, .88);
          }
          const brick: Vec3 = [.435, .284, .176];
          const chimney = (u: number, v: number, h: number) => p(.43 * r + u, h, .36 * l + v);
          const d = .78 * sign;
          face(brick, chimney(-d, d, h), chimney(d, d, h), chimney(d, d, g + 1.3), chimney(-d, d, g + 1.3));
          face(brick, chimney(d, d, h), chimney(d, -d, h), chimney(d, -d, g + 1.3), chimney(d, d, g + 1.3));
          end(rail, -a, a, 3.88, 4.89, .88);
          side(trim, b, -b, 3.55, 4.07, .14);
          end(glass, -sign, sign, h - .5, h + 1.24, .13);
          for (const v of [-.57, 0, .57]) {
            end(glass, v * a - sign * .92, v * a + sign * .92, 1, 3.04, .1);
            side(glass, v * b + sign, v * b - sign, 1, 3.04, .1);
            side(glass, v * b + sign, v * b - sign, 4.92, 7.03, .1);
          }
        }
      }
      for (const v of [-.53, .53]) {
        end(glass, v * a - sign, v * a + sign, 4.75, 7.18, .18);
        if (!near || church) side(glass, v * b + sign, v * b - sign, 4.75, church ? 9.2 : 7.18, .18);
      }
    }
    if (church) {
      const tower = (i: number, y: number) => p(5.5 * Math.cos(i * TAU / 4), y, 5.5 * Math.sin(i * TAU / 4) - l);
      for (let i = 0; i < 4; i++) {
        face(plaster, tower(i, -5), tower(i, 21), tower(i + 1, 21), tower(i + 1, -5));
        face(trim, tower(i, 21), tower(i, 24), tower(i + 1, 24), tower(i + 1, 21));
        face(plaster, tower(i, 24), tower(i, 25), tower(i + 1, 25), tower(i + 1, 24));
        face(roof, tower(i, 25), p(0, 42, -l), tower(i + 1, 25));
        const angle = (i + .5) * TAU / 4;
        const front = (u: number, h: number) => p(4 * Math.cos(angle) - u * Math.sin(angle), h,
          4 * Math.sin(angle) + u * Math.cos(angle) - l);
        face(trim, front(-1.3, 0), front(-1.3, 4.6), front(1.3, 4.6), front(1.3, 0));
        face(glass, front(-.8, 16.5), front(-.8, 20), front(.8, 20), front(.8, 16.5));
      }
    }
  }
  function house(u: number, z: number, church = false) {
    if (Math.abs(u - river(z)) < 21 || Math.abs(u - lane(z)) < 15 ||
        sites.some(([a, b]) => (a - u) ** 2 + (b - z) ** 2 < 24 ** 2)) return;
    sites.push([u, z]);
    building(axis(z) + u, floorY(u, z), z, rng() * .84 - .59 + (rng() < .32 ? 1.571 : 0), church, false);
  }
  house(lane(1880) - 48, 1880, true);
  for (const [z, n] of [[1810, 280], [2750, 61], [4250, 47]] as const) {
    for (let i = 0; i < n; i++) {
      const at = z + (rng() + rng() - 1) * 475;
      house(lane(at) + (rng() - .58) * 259, at);
    }
  }
  for (const [x, z, yaw, church] of hamlet) building(x, spurY(x, z), z, yaw, !!church, true);
  return { vertices: new Float32Array(vertices), houses: sites.length + hamlet.length };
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
      const w = width * (.67 + t * t * 2.3);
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
  // Along a ray the knoll drops as .0115*z + eye/z plus its angular
  // slope. Even at maximum eye shift, the crest is before 11.1 m.
  // Retain the rows through 11.75 m, including a rasterization margin.
  for (let j = 0; j <= 70; j++) {
    const z = .55 + j * .16;
    for (let i = 0; i <= 256; i++) {
      const k = v.length / 2;
      v.push((i / 128 - 1) * (1.4 * z + .6), z);
      if (i && j) idx.push(k - 258, k - 1, k, k, k - 257, k - 258);
    }
  }
  return { vertices: new Float32Array(v), indices: new Uint16Array(idx) };
}
