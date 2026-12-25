import { buildGardens, hillside } from './ground-granada-land.ts';
import { cross3, mulberry32, normalize3, sub3 } from './math-utils.ts';
import type { Vec3 } from './types.ts';

// Vertex attributes are position, outward normal, albedo + finish, and
// coordinates in bays/storeys for walls, metres along/across pitch for tile.
export const WALL = 1, TILE = 2, SHOP = 3, STONE = 4, TOWER = 5, PAVING = 6;
const iron: Vec3 = [.075, .068, .067], stone: Vec3 = [.51, .38, .28];
const lime: Vec3 = [.94, .865, .745], trim: Vec3 = [.72, .59, .44];
const clay: Vec3 = [.46, .205, .125];
type Point = (x: number, y: number, z: number) => Vec3;

function local(x: number, y: number, z: number, angle: number): Point {
  const c = Math.cos(angle), s = Math.sin(angle);
  return (u, v, w) => [x + u * c - w * s, y + v, z + u * s + w * c];
}

export function buildTown() {
  const rand = mulberry32(18513), plan = mulberry32(3839);
  const gardens = buildGardens(), detail = mulberry32(3281);
  const v: number[] = [], idx: number[] = [], lights: number[] = [];
  let houses = 0;
  function face(a: Vec3, b: Vec3, c: Vec3, d: Vec3, colour: Vec3, finish = 0,
    w = 1, h = 1, inset = 0) {
    const n = normalize3(cross3(sub3(b, a), sub3(d, a)));
    const k = v.length / 12;
    v.push(...a, ...n, ...colour, finish, 0, 0, ...b, ...n, ...colour, finish, w, 0,
      ...c, ...n, ...colour, finish, w - inset, h, ...d, ...n, ...colour, finish, inset, h);
    idx.push(k, k + 1, k + 2);
    if (c !== d) idx.push(k, k + 2, k + 3);
  }

  // Run counterclockwise around the footprint, starting at the SE corner.
  function block(p: Point, x: number, y: number, z: number, w: number, h: number, depth: number,
    colour: Vec3, finish = 0, levels = 0, spacing = 3.1) {
    const l = x - w / 2, r = x + w / 2, f = z - depth / 2, b = z + depth / 2;
    const corners = (t: number) => [p(r, t, f), p(l, t, f), p(l, t, b), p(r, t, b)];
    const ground = corners(y), top = corners(y + h);
    for (let i = 0; i < 4; i++) {
      const next = (i + 1) % 4;
      face(ground[i]!, ground[next]!, top[next]!, top[i]!, colour, finish,
        Math.max(1, Math.round((i % 2 ? depth : w) / spacing)), levels || 1);
    }
    face(top[0]!, top[1]!, top[2]!, top[3]!, colour, finish === TOWER || finish === PAVING ? finish : 0);
  }

  function roof(p: Point, width: number, depth: number, base: number, rise: number, hip: number,
    wall: Vec3, tiles: Vec3, detail: boolean) {
    const r = width / 2 + .31, d = depth / 2 + .31, end = r - hip, peak = base + rise;
    const a = p(-r, base, -d), b = p(r, base, -d), c = p(r, base, d), e = p(-r, base, d);
    const l = p(-end, peak, 0), m = end ? p(end, peak, 0) : l;
    face(b, a, l, m, tiles, TILE, r * 2, d, hip);
    face(e, c, m, l, tiles, TILE, r * 2, d, hip);
    if (hip > 0) {
      face(c, b, m, m, tiles, TILE, d * 2, hip, d);
      face(a, e, l, l, tiles, TILE, d * 2, hip, d);
    } else {
      for (const s of [-1, 1]) {
        const x = s * width / 2, tip = p(x, peak, 0);
        face(p(x, base, s * d), p(x, base, -s * d), tip, tip, wall);
      }
    }
    if (detail) {
      block(p, 0, base - .22, 0, 2 * r - .06, .21, 2 * d - .06, [.29, .15, .105]);
      if (end > .2) block(p, 0, peak - .09, 0, end * 2, .24, .36, clay);
      if (hip > 0) {
        // Raised rows of ridge caps along all four hips.
        for (const i of [-1, 1]) for (const j of [-1, 1]) {
          const corner = (t: number, side: number) => p(i * (r - hip * t) + side * .16,
            base + rise * t + (side ? .071 : .21), j * d * (1 - t));
          face(corner(0, j), corner(1, j), corner(1, 0), corner(0, 0), trim);
          face(corner(0, 0), corner(1, 0), corner(1, -j), corner(0, -j), clay);
        }
      }
    }
  }

  function lamp(x: number, y: number, z: number, power: number) {
    const p = local(x, y, z, 0);
    block(p, 0, -1.5, 0, .13, 5.8, .13, iron);
    block(p, 0, 4.85, 0, .58, .14, .58, iron);
    lights.push(x, y + 4.54, z, power);
  }

  function house(x: number, y: number, z: number, angle: number, w: number, d: number, shops = false) {
    houses++;
    const p = local(x, y, z, angle);
    const storeys = shops ? (rand() < .29 ? 4 : 3) : 2 + Math.floor(rand() * 1.33);
    const h = storeys * (2.95 + .62 * rand());
    const ochre = rand(), white = .77 + .3 * rand();
    const walls: Vec3 = ochre < .088 ? [.81, .485, .263] : ochre < .21 ? [.69, .49, .398] :
      [white, white * (.89 + .105 * rand()), white * (.76 + .22 * rand())];
    const aged = rand(), shade = .27 + .27 * rand();
    const tiles: Vec3 = [shade, shade * (.4 + .31 * aged), shade * (.24 + .39 * aged)];
    const close = z < 365, spacing = 2.45 + rand() * 1.15;
    block(p, 0, -6, 0, w, 6.04, d, stone);
    block(p, 0, 0, 0, w, h, d, walls, shops ? SHOP : WALL, storeys, spacing);
    if (rand() < .088 && !shops) {
      // A recessed azotea behind a white parapet.
      for (const s of [-1, 1]) {
        block(p, 0, h, s * (d - .22) / 2, w, .85, .22, walls);
        block(p, s * (w - .22) / 2, h, 0, .22, .85, d - .44, walls);
      }
      block(p, -.2 * w, h, .26 * d, w * .36, 1.9, d * .34, trim);
    } else {
      const hip = rand() < .41 ? 0 : Math.min(.49 * w, d * (.25 + rand() * .29));
      const rise = Math.min(w, d) * (.124 + .117 * rand());
      roof(p, w, d, h, rise, hip, walls, tiles, close);
      if (rand() < .59) {
        const chimney = (rand() - .5) * .64 * w;
        block(p, chimney, h, .14 * d, .78, rise + .8, .8, walls);
        if (close) block(p, chimney, h + rise + .8, .14 * d, 1, .2, 1, clay);
      }
    }
    if (shops || close && detail() < .49) {
      // Projecting stone cornices and pairs of painted timber shutters.
      const wood: Vec3 = detail() < .47 ? [.112, .181, .143] : [.262, .115, .064];
      const bays = Math.round(w / spacing), floor = h / storeys;
      const cornice = detail() < .54 ? trim : clay;
      block(p, 0, floor - .29, -d / 2, w, .22, .58, cornice);
      for (let j = 1; j < storeys; j++) for (let i = 0; i < bays; i++) {
        const u = w * ((i + .5) / bays - .5), v = floor * j + .21 * floor;
        if (detail() < .66) block(p, u, v - .16, -d / 2, 1.62, .15, .53, trim);
        if (detail() < .47) for (const side of [-1, 1]) {
          block(p, u + side * .73, v, -d / 2 - .12, .41, floor * .53, .24, wood);
        }
      }
    }
    if (shops && detail() < .59) {
      // A small roof terrace at the back of some shops.
      const rooftop = local(...p(-.21 * w, h, .24 * d), angle);
      block(rooftop, 0, 0, 0, w * .43, 3.3, d * .39, walls, WALL, 1);
      roof(rooftop, w * .43, d * .39, 3.3, .91, Math.min(w * .2, 1.9), walls, tiles, false);
    }
    if (close && (shops || rand() < .51)) {
      const count = Math.round(w / spacing);
      for (let i = 0; i < count; i++) {
        if (rand() < .36) continue;
        const u = (i + .5) * w / count - w / 2, f = -d / 2;
        const sill = h / storeys + .42;
        block(p, u, sill - .15, f - .36, 1.95, .18, .82, trim);
        block(p, u, sill + .71, f - .72, 1.87, .095, .08, iron);
        for (let k = -2; k <= 2; k++) block(p, u + k * .45, sill, f - .72, .066, .74, .07, iron);
        if (shops && rand() < .68) block(p, u, 2.72, f - .55, 2.4, .23, 1.18, rand() < .6 ? clay : [.17, .28, .21]);
      }
    }
    if (!shops && rand() < .29) {
      const [u, , t] = p(w * .37, 0, -d / 2 - 1.04);
      lamp(u, hillside(u, t), t, .52 + .78 * rand());
    }
  }

  function church(x: number, z: number, angle: number, lit: boolean) {
    const y = hillside(x, z), q = local(x, y, z, angle);
    const finish = lit ? TOWER : STONE, colour: Vec3 = lit ? [.89, .615, .32] : trim;
    const w = lit ? 9.3 : 10.8, h = lit ? 24 : 17;
    const [nx, , nz] = q(lit ? -18 : 23, 0, 6);
    const nave = local(nx, y, nz, angle);
    block(nave, 0, -6, 0, 36, 19, 17, colour, finish, 2, 5);
    roof(nave, 36, 17, 13, 5, 5, colour, clay, true);
    block(nave, 0, -6, -10, 32, 14, 5, colour, finish, 1, 4);
    roof(local(...nave(0, 0, -10), angle), 32, 5, 8, 2, 2, colour, clay, false);
    block(q, 0, -6, 0, w, h + 6, w, colour, finish, 3, 4.1);
    for (const level of [h - 1.2, h, h + 6.9]) {
      block(q, 0, level, 0, w + .75, .52, w + .75, trim, finish);
    }
    // Open belfry with masonry piers, recessed bell and a semicircular arch.
    const radius = 2.28;
    for (const i of [-1, 1]) for (const j of [-1, 1]) {
      const a = (w / 2 + radius) / 2, thick = w / 2 - radius;
      block(q, i * a, h, j * a, thick, 7, thick, colour, finish);
    }
    block(q, 0, h + 2.8, 0, 1.95, 3.92, 1.95, iron);
    block(q, 0, h + 2.4, 0, 2.74, .48, 2.74, iron);
    for (let i = 0; i < 4; i++) {
      const side = local(x, y, z, angle + i * Math.PI / 2);
      const point = (t: number, depth: number) => side(radius * Math.cos(t), h + 4 + radius * Math.sin(t), depth);
      for (let j = 0; j < 10; j++) {
        const a = j * Math.PI / 10, b = (j + 1) * Math.PI / 10, f = -w / 2;
        face(point(a, f), point(b, f), side(radius * Math.cos(b), h + 7, f),
          side(radius * Math.cos(a), h + 7, f), colour, finish);
        face(point(a, f), point(a, f + 1), point(b, f + 1), point(b, f), stone);
      }
    }
    roof(q, w + 1, w + 1, h + 7.42, lit ? 3.8 : 2.8, (w + 1) / 2 + .31, colour, clay, true);
    if (lit) {
      block(q, 0, h + 11, 0, .28, 2.48, .28, iron);
      block(q, 0, h + 12.6, 0, 1.56, .27, .28, iron);
    }
  }

  church(75, 551, -.24, true);
  church(-106, 650, .15, false);
  const cloister = local(-48, 25, 370, -.11);
  block(cloister, 0, -5, 0, 59, 21, 21, [.57, .405, .314], STONE, 4, 4);
  roof(cloister, 59, 21, 16, 3.5, 6, stone, clay, true);
  const tower = local(-18, 25, 364, .19);
  block(tower, 0, -6, 0, 13, 23, 13, stone, STONE, 3);
  roof(tower, 13, 13, 17, 3, 6.81, trim, clay, true);

  // The promenade widens into a pocket plaza on the right.
  const plaza = local(0, 0, 194, 0);
  block(plaza, 0, -.6, 0, 395, .71, 21, [.61, .55, .47], PAVING);
  block(plaza, 0, .11, 6, 395, .18, 6, trim);
  block(plaza, 0, .11, -7, 395, .28, 5, stone);
  block(plaza, 0, -.42, -17, 386, .61, 15, [.38, .32, .27], PAVING);
  for (let x = -151; x < 144; x += 17 + 4 * detail()) {
    if (x > 34 && x < 58) continue;
    const hedge = 4 + 3 * detail();
    block(plaza, x, .19, -9, hedge * 2 + 2, .64, 2.4, trim);
    for (let k = -hedge; k <= hedge; k += 1.4) gardens.plant(x + k, .72, 185, 1.65 + detail(), 1.26);
    if (detail() < .68) gardens.plant(x - 5, 1.7, 185, 4 + 8 * detail(), 2.6 + detail());
    lamp(x + 5.8, .24, 187, .68 + detail() * .6);
  }
  // Tables and canvas parasols in small groups by the steps.
  for (const x of [-81, -21, 4, 19, 32, 68, 84]) {
    for (let i = 0; i < 4; i++) {
      const table = local(x + i * 2.77, .22, 177 + detail() * 2, detail() * .6);
      block(table, 0, 0, 0, .12, .8, .12, iron);
      block(table, 0, .78, 0, 1.29, .11, 1.12, lime);
      for (const side of [-1, 1]) block(table, 0, 0, side * .81, .76, .61, .39, clay);
      if (i % 2) continue;
      block(table, 0, .82, 0, .099, 2.1, .099, iron);
      roof(table, 2.97, 2.97, 2.41, .65, 1.795, lime, x > 20 ? trim : lime, false);
    }
  }
  for (let x = -186; x < 185; x += 14 + 10 * plan()) lamp(x, .25, 199.8, 1.1 + plan());
  for (let x = -165; x < 165;) {
    // Preserve a gateway where the stepped lane meets the promenade.
    if (x >= 39 && x < 49) x = 49;
    const span = 11 + 14 * plan();
    const width = x < 39 ? Math.min(39 - x, span) : span;
    if (width < 6) { x = 49; continue; }
    const offset = x < 0 ? 4 * Math.cos(x / 13) : .8;
    house(x + width / 2, .28, 211.5 + offset + plan(), plan() * .23 - .115 + .035 * offset, width - .25, 14, true);
    x += width + (plan() < .22 ? 5 : .25);
  }

  const lane = (z: number) => 46 + 15 * Math.sin(Math.max(0, z - 218) / 60) + Math.max(0, z - 218) * .36;
  for (let z = 204; z < 577; z += 1.7) {
    const x = lane(z) - 2, y = hillside(x, z);
    const step = local(x, y, z, -Math.atan((lane(z + 1) - lane(z - 1)) / 2));
    block(step, 0, -2, 0, 6.5, 2.31, 2.21, trim, PAVING);
    for (const side of [-1, 1]) block(step, side * 3.2, -2, 0, .4, 2.86, 2.28, stone);
  }
  for (let z = 219; z < 576; z += 17) {
    const x = lane(z) + .68;
    lamp(x, hillside(x, z), z, 1.26);
  }
  // Each block shares a street angle and cornice line. Vary the plot depths,
  // break around the monuments and plant the larger gaps as walled gardens.
  for (let row = 226; row < 674;) {
    const depth = 11 + plan() * 6;
    for (let u = -.94 * row; u < .94 * row;) {
      const length = 32 + plan() * 38, count = 2 + Math.floor(length / 23);
      const angle = .43 * Math.sin(row / 37 + u / 71) + .56 * (plan() - .5);
      let left = u;
      for (let i = 0; i < count; i++) {
        const width = i === count - 1 ? u + length - left : (u + length - left) / (count - i) * (.7 + .61 * plan());
        const x = left + width / 2;
        left += width;
        const z = row + Math.sin(angle) * (x - u - length / 2) + (plan() - .5) * 3;
        if (z < 222 || Math.abs(x - lane(z)) < width * .5 + 1.6 && z < 582) continue;
        if (Math.abs(x + 46) < 42 && Math.abs(z - 370) < 17 ||
          Math.abs(x - 63) < 38 && Math.abs(z - 551) < 25 ||
          Math.abs(x + 89) < 39 && Math.abs(z - 650) < 19) continue;
        const y = hillside(x, z);
        if (z > 617 && x > 160 + plan() * 160 || z > 515 && x < -180 - plan() * 170) {
          gardens.garden(x, z, .57);
          continue;
        }
        const garden = z < 270 ? .046 : z < 395 ? .13 : .28;
        if (plan() < garden) {
          const wall = local(x, y, z, angle);
          block(wall, 0, -5, 0, width, 6.2, depth, plan() < .6 ? stone : lime);
          for (let j = 0; j < 2 + 3 * plan(); j++) gardens.garden(x + width * (plan() - .5), z + depth * (plan() - .5));
        } else {
          house(x, y, z, angle + .18 * (plan() - .5), width - .55, depth * (.74 + .3 * plan()));
          if (plan() < .15 && z > 264) gardens.garden(x + width / 2, z - depth / 2, .84);
        }
      }
      u += length + 1.4 + 4 * plan();
    }
    row += depth + 2.1 + 2 * plan();
  }
  return { vertices: new Float32Array(v), indices: new Uint32Array(idx), lights: new Float32Array(lights),
    houses, ...gardens.finish() };
}
