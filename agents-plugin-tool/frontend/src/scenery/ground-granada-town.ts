import { buildGardens, EYE, HALF_VIEW, hillside, SHIFT_X, SHIFT_Y } from './ground-granada-land.ts';
import { cross3, mulberry32, normalize3, sub3 } from './math-utils.ts';
import type { Vec3 } from './types.ts';

// Vertex attributes are position, outward normal, albedo + finish, and
// coordinates in bays/storeys for walls, metres along/across pitch for tile,
// followed by face extents and a stable building seed.
export const TOWN_STRIDE = 15;
export const WALL = 1, TILE = 2, SHOP = 3, STONE = 4, TOWER = 5, PAVING = 6, PLINTH = 7, TAPIA = 8;

// A top-down field of masonry heights in metres supplies local occlusion
// even in shaded alleys and after dark. Leave zero for open ground.
export const FIELD_WIDTH = 2048, FIELD_DEPTH = 1024, CELL = .75, DATUM = 18;
function masonryField() {
  const heights = new Uint8Array(FIELD_WIDTH * FIELD_DEPTH);
  function stamp(a: Vec3, b: Vec3, d: Vec3, width: number, depth: number) {
    const ux = (b[0] - a[0]) / width, uz = (b[2] - a[2]) / width;
    const cx = (b[0] + d[0]) / 2, cz = (b[2] + d[2]) / 2;
    const extent = (width + depth) / 2, height = Math.round(a[1] + DATUM);
    const left = Math.max(0, Math.floor((cx - extent) / CELL) + FIELD_WIDTH / 2);
    const right = Math.min(FIELD_WIDTH, Math.ceil((cx + extent) / CELL) + FIELD_WIDTH / 2);
    const near = Math.max(0, Math.floor((cz - extent) / CELL));
    const far = Math.min(FIELD_DEPTH, Math.ceil((cz + extent) / CELL));
    for (let j = near; j < far; j++) for (let i = left; i < right; i++) {
      const x = (i + .5 - FIELD_WIDTH / 2) * CELL - cx, z = (j + .5) * CELL - cz;
      if (Math.abs(x * ux + z * uz) > width / 2 || Math.abs(z * ux - x * uz) > depth / 2) continue;
      const index = j * FIELD_WIDTH + i;
      heights[index] = Math.max(heights[index]!, height);
    }
  }
  return { heights, stamp };
}
const iron: Vec3 = [.075, .068, .067], stone: Vec3 = [.51, .38, .28];
const lime: Vec3 = [.94, .865, .745], trim: Vec3 = [.72, .59, .44];
const clay: Vec3 = [.46, .205, .125];
type Point = (x: number, y: number, z: number) => Vec3;

function local(x: number, y: number, z: number, angle: number): Point {
  const c = Math.cos(angle), s = Math.sin(angle);
  return (u, v, w) => [x + u * c - w * s, y + v, z + u * s + w * c];
}

function footprint(x: number, z: number, angle: number, width: number, depth: number) {
  return { x, z, c: Math.cos(angle), s: Math.sin(angle), w: width / 2, d: depth / 2 };
}
type Plot = ReturnType<typeof footprint>;

// A street may meet another at any angle. Test both pairs of edge normals
// so a narrow corner can tuck into a gap beside an angled row.
function overlaps(a: Plot, b: Plot) {
  const x = b.x - a.x, z = b.z - a.z;
  if (Math.max(Math.abs(x), Math.abs(z)) >= a.w + a.d + b.w + b.d) return false;
  const c = Math.abs(a.c * b.c + a.s * b.s), s = Math.abs(a.s * b.c - a.c * b.s);
  return Math.abs(x * a.c + z * a.s) < a.w + b.w * c + b.d * s
    && Math.abs(z * a.c - x * a.s) < a.d + b.d * c + b.w * s
    && Math.abs(x * b.c + z * b.s) < b.w + a.w * c + a.d * s
    && Math.abs(z * b.c - x * b.s) < b.d + a.d * c + a.w * s;
}

export function buildTown() {
  const rand = mulberry32(18513), plan = mulberry32(3839);
  const gardens = buildGardens(), detail = mulberry32(3281), masonry = mulberry32(3429);
  const v: number[] = [], idx: number[] = [], lights: number[] = [];
  const visible: number[] = [];
  let houses = 0;
  const plots: Plot[] = [], buildings: Plot[] = [];
  const field = masonryField();
  function reserve(x: number, z: number, angle: number, w: number, d: number, use: 'garden' | 'shop' | 'house') {
    // Include the hip caps at the sides and the projecting balconies or
    // canvas awnings on the street side. Move uphill before giving up a bay.
    const front = use === 'shop' ? 1.2 : .85, rear = .36;
    for (const [scale, dx, dz] of [[1, 0, 0], [.94, 0, 1.5], [.85, 1.6, 0], [.85, -1.6, 0],
      [.8, 0, -1.8], [.74, 0, 2.5], [.64, 2.6, 1], [.64, -2.6, 1], [.62, 0, 0]] as const) {
      const width = w * scale, depth = d * scale;
      if (width < 5.5 || depth < 5.6) continue;
      const shift = (front - rear) / 2;
      const plot = footprint(x + dx + shift * Math.sin(angle), z + dz - shift * Math.cos(angle),
        angle, width + 1, depth + front + rear);
      if (plots.some(other => overlaps(plot, other))) continue;
      plots.push(plot);
      if (use !== 'garden') buildings.push(plot);
      return { x: x + dx, z: z + dz, width, depth };
    }
  }

  function face(a: Vec3, b: Vec3, c: Vec3, d: Vec3, colour: Vec3, finish = 0,
    w = 1, h = 1, inset = 0, closed = false) {
    const n = normalize3(cross3(sub3(b, a), sub3(d, a)));
    const k = v.length / TOWN_STRIDE;
    v.push(...a, ...n, ...colour, finish, 0, 0, w, h, houses, ...b, ...n, ...colour, finish, w, 0, w, h, houses,
      ...c, ...n, ...colour, finish, w - inset, h, w, h, houses, ...d, ...n, ...colour, finish, inset, h, w, h, houses);
    idx.push(k, k + 1, k + 2);
    if (c !== d) idx.push(k, k + 2, k + 3);
    // Shadow rays can see every face. The gallery eye is above the open
    // bottom of these blocks, so only the outward faces can show.
    if (closed && n[1] * EYE + Math.abs(n[0]) * SHIFT_X + Math.abs(n[1]) * SHIFT_Y + .005
      < n[0] * a[0] + n[1] * a[1] + n[2] * a[2]) return;
    if ([a,b,c,d].every(p => p[0] > HALF_VIEW * p[2] + SHIFT_X)
      || [a,b,c,d].every(p => -p[0] > HALF_VIEW * p[2] + SHIFT_X)) return;
    visible.push(k, k + 1, k + 2);
    if (c !== d) visible.push(k, k + 2, k + 3);
  }

  // Run counterclockwise around the footprint, starting at the SE corner.
  function block(p: Point, x: number, y: number, z: number, w: number, h: number, depth: number,
    colour: Vec3, finish = 0, levels = 0, spacing = 3.1) {
    const l = x - w / 2, r = x + w / 2, f = z - depth / 2, b = z + depth / 2;
    const corners = (t: number) => [p(r, t, f), p(l, t, f), p(l, t, b), p(r, t, b)];
    const ground = corners(y), top = corners(y + h);
    if (finish === WALL || finish === SHOP || finish === PLINTH || finish === TAPIA || levels && (finish === STONE || finish === TOWER)) {
      field.stamp(top[0]!, top[1]!, top[3]!, w, depth);
    }
    for (let i = 0; i < 4; i++) {
      const next = (i + 1) % 4;
      face(ground[i]!, ground[next]!, top[next]!, top[i]!, colour, finish,
        Math.max(1, Math.round((i % 2 ? depth : w) / spacing)), levels || 1, 0, ground[i]![1] < EYE - SHIFT_Y);
    }
    face(top[0]!, top[1]!, top[2]!, top[3]!, colour, finish === TOWER || finish === PAVING ? finish : 0, w, depth);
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
    if (width > 3) {
      // Rolled clay edge, timber fascia and a shaded soffit underneath.
      block(p, 0, base - .33, 0, 2 * r - .05, .24, 2 * d - .05, [.195, .098, .055]);
      block(p, 0, base - .11, 0, 2 * r, .13, 2 * d, tiles);
      const under = base - .33;
      face(p(-r, under, -d), p(r, under, -d), p(r, under, d), p(-r, under, d), iron);
    }
    if (detail) {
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

  function lantern(p: Point, x: number, y: number, z: number, power: number) {
    block(p, x, y + .32, z - .36, .105, .12, .79, iron);
    block(p, x, y + .2, z - .64, .46, .15, .41, iron);
    block(p, x, y - .29, z - .64, .32, .09, .3, iron);
    lights.push(...p(x, y, z - .64), power);
  }

  function house(x: number, y: number, z: number, angle: number, w: number, d: number, shops = false) {
    houses++;
    const plot = local(x, y, z, angle);
    const split = w > 11.5 && d > 8 && masonry() < (shops ? .54 : .44);
    const wing = split ? w * (.33 + .12 * masonry()) : 0;
    const side = masonry() < .5 ? -1 : 1;
    w -= wing;
    const p = local(...plot(-side * wing / 2, 0, 0), angle);
    const storeys = 2 + Math.floor(rand() * (shops ? 2.86 : 1.33));
    const h = storeys * (2.95 + .62 * rand());
    const ochre = rand(), white = .94 + .24 * rand();
    const walls: Vec3 = ochre < .075 ? [.86, .495, .256] : ochre < .14 ? [.76, .347, .216] :
      ochre < .25 ? [.91, .695, .466] : [white, white * (.87 + .09 * rand()), white * (.716 + .155 * rand())];
    const aged = rand(), shade = .27 + .27 * rand();
    const tiles: Vec3 = [shade, shade * (.4 + .31 * aged), shade * (.24 + .39 * aged)];
    const close = z < 365, spacing = 3.05 + rand() * 1.55;
    // Expose stone foundations on the downhill side. Step the outer ledge
    // with the terrain instead of leaving the corners above a drop.
    function footing(base: Point, width: number, depth: number) {
      block(base, 0, -9, 0, width + .08, 9.09, depth + .08, stone, PLINTH);
      for (let i = -1; i <= 1; i++) {
        const u = i * width / 3, [a, , b] = base(u, 0, -depth / 2);
        const rise = y - hillside(a, b);
        if (rise > .53) block(base, u, -rise - 3, -depth / 2, width / 3, 3 + .48 * rise, .68, stone, PLINTH);
      }
    }
    footing(p, w, d);
    if (split) {
      // A lower cross wing joins the main house around an open courtyard.
      const depth = d * (.48 + masonry() * .28);
      const wingBase = local(...plot(side * w / 2, 0, (masonry() < .64 ? 1 : -1) * (d - depth) / 2), angle);
      const levels = storeys - 1, height = h - 3.48;
      footing(wingBase, wing, depth);
      block(wingBase, 0, 0, 0, wing, height, depth, walls, WALL, levels, 3.3);
      if (masonry() < .57) {
        roof(wingBase, wing, depth, height, 1.18, wing * .42, walls, tiles, close);
      } else {
        for (const edge of [-1, 1]) {
          block(wingBase, 0, height, edge * (depth - .26) / 2, wing, .76, .26, walls, TAPIA);
        }
        block(wingBase, side * (wing - .26) / 2, height, 0, .26, .76, depth, walls, TAPIA);
      }
      block(plot, side * w / 2, -4, 0, wing, 4.13, d, trim, PAVING);
      block(plot, side * (w + wing - .32) / 2, -4, 0, .32, 5.21, d, walls, TAPIA);
    }
    if (shops && y > .6) {
      for (let j = 0; j < 4; j++) {
        block(p, 0, -y, -d / 2 - .14 - j * .29, w * .72, y - .18 * j, .29, trim);
      }
    }
    block(p, 0, 0, 0, w, h, d, walls, shops ? SHOP : WALL, storeys, spacing);
    if (rand() < (shops ? .22 : .17)) {
      // A recessed azotea behind a white parapet.
      for (const s of [-1, 1]) {
        block(p, 0, h, s * (d - .22) / 2, w, .85, .22, walls);
        block(p, s * (w - .22) / 2, h, 0, .22, .85, d - .44, walls);
      }
      if (w > 7 && d > 7 && masonry() < .7) {
        const lookout = local(...p(.18 * w, h, .17 * d), angle);
        block(lookout, 0, 0, 0, w * .48, 3.65, d * .48, walls, WALL, 1, 2.5);
        roof(lookout, w * .48, d * .48, 3.65, 1.25, .22 * w, walls, tiles, close);
      } else {
        const skylight = local(...p(-.19 * w, h, .18 * d), angle);
        block(skylight, 0, 0, 0, w * .38, 1.86, d * .37, walls, TAPIA);
        roof(skylight, w * .38, d * .37, 1.86, .67, .14 * w, walls, clay, false);
        block(p, w * .27, h, -d * .2, .79, 1.2, .78, clay);
      }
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
    // The same integral bay rule is used in the plaster shader.
    const blank = (i: number, j: number) => (houses * 7 + i * 3 + j * 11) % 17 < 3;
    if (shops || close && detail() < .49) {
      // Projecting stone cornices and pairs of painted timber shutters.
      const wood: Vec3 = detail() < .47 ? [.112, .181, .143] : [.262, .115, .064];
      const bays = Math.round(w / spacing), floor = h / storeys;
      const cornice = detail() < .54 ? trim : clay;
      block(p, 0, floor - .29, -d / 2, w, .22, .58, cornice);
      for (let j = 1; j < storeys; j++) for (let i = 0; i < bays; i++) {
        const u = w * ((i + .5) / bays - .5), v = floor * j + .21 * floor;
        if (blank(i, j)) continue;
        if (detail() < .66) block(p, u, v - .16, -d / 2, 1.62, .15, .53, trim);
        if (detail() < .47) for (const side of [-1, 1]) {
          block(p, u + side * .73, v, -d / 2 - .12, .41, floor * .53, .24, wood);
        }
      }
    }
    if (close && (shops || rand() < .51)) {
      const count = Math.round(w / spacing);
      for (let i = 0; i < count; i++) {
        if (rand() < .36 || blank(i, 1)) continue;
        const u = (i + .5) * w / count - w / 2, f = -d / 2;
        const sill = h / storeys + .42;
        block(p, u, sill - .15, f - .36, 1.95, .18, .82, trim);
        block(p, u, sill + .71, f - .72, 1.87, .095, .08, iron);
        for (let k = -2; k <= 2; k++) block(p, u + k * .45, sill, f - .72, .066, .74, .07, iron);
        if (shops && rand() < .68) block(p, u, 2.72, f - .55, 2.4, .23, 1.18, rand() < .6 ? clay : [.17, .28, .21]);
      }
    }
    if (!shops && rand() < .26) {
      lantern(p, w * .445, 3.6 + rand(), -d / 2, .51 + .79 * rand());
    }
  }

  function church(x: number, z: number, angle: number, lit: boolean) {
    const y = hillside(x, z), q = local(x, y, z, angle);
    const finish = lit ? TOWER : STONE, colour: Vec3 = lit ? [.89, .615, .32] : trim;
    const w = lit ? 9.3 : 10.8, h = lit ? 24 : 17;
    const [nx, , nz] = q(lit ? -18 : 23, 0, 6);
    const nave = local(nx, y, nz, angle);
    const [mx, , mz] = nave(0, 0, -2);
    buildings.push(footprint(mx, mz, angle, 37, 22), footprint(x, z, angle, w + 2, w + 2));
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
  buildings.push(footprint(-48, 370, -.11, 60, 22), footprint(-18, 364, .19, 14, 14));
  plots.push(...buildings);
  const cloister = local(-48, 25, 370, -.11);
  block(cloister, 0, -5, 0, 59, 21, 21, [.57, .405, .314], STONE, 4, 4);
  roof(cloister, 59, 21, 16, 3.5, 6, stone, clay, true);
  const tower = local(-18, 25, 364, .19);
  block(tower, 0, -6, 0, 13, 23, 13, stone, STONE, 3);
  roof(tower, 13, 13, 17, 3, 6.81, trim, clay, true);

  // The promenade widens into a pocket plaza on the right.
  const plaza = local(0, 0, 194, 0);
  block(plaza, 0, -.6, 4.5, 395, .71, 30, [.46, .395, .33], PAVING);
  block(plaza, 0, .11, 6, 395, .18, 6, trim);
  block(plaza, 0, .11, -7, 395, .28, 5, stone);
  block(plaza, 0, -.42, -17, 386, .61, 15, [.38, .32, .27], PAVING);
  // Leave openings in the low parapets for footpaths to the cafe tables.
  const terrace = mulberry32(648);
  for (const [x, span, z] of [[-108, 19, 184], [-79, 28, 185], [-47, 16, 187],
    [-25, 12, 185], [3, 23, 184], [28, 17, 186], [61, 7, 185], [87, 29, 184], [119, 16, 185]] as const) {
    const edge = local(x, .39, z, (terrace() - .5) * .13);
    const height = .42 + terrace() * .72;
    block(edge, 0, -.4, 0, span, height + .4, 1.72, stone);
    block(edge, 0, height, 0, span + .09, .13, 1.91, trim);
    if (x === -25 || x === 61 || x === 119) {
      block(edge, 0, height + 1.16, 0, span, .12, .14, iron);
      for (let k = 0; k <= span; k++) block(edge, k - span / 2, height, 0, .085, 1.16, .093, iron);
    } else {
      for (let k = 1; k < span; k += 1.3 + terrace() * 2.1) {
        const [u, , t] = edge(k - span / 2, 0, terrace() - .5);
        gardens.plant(u, height + .33, t, 1.4 + 2.65 * terrace(), 1.07 + terrace() * 1.56);
      }
    }
  }
  for (const x of [-114, -64, -36, -7, 13, 48, 66, 97, 121]) lamp(x, .24, 187 + terrace() * 3, .65 + terrace() * .72);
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
  for (let x = -186; x < 185; x += 12 + 16 * terrace()) lamp(x, .25, 198 + terrace() * 2, 1.1 + terrace());

  // The staircase turns behind the roofs. Reserve its bends before placing
  // buildings to keep the walk narrow and continuous even at a switchback.
  const lane = (z: number) => {
    const t = .5 * (z - 218 + Math.hypot(z - 218, 4));
    return 44 + .39 * t + 11 * Math.sin(t / 43) + 3.8 * Math.sin(t / 21);
  };
  const street = mulberry32(248);
  let lanternAt = 227, side = 1;
  for (let z = 204; z < 577; z += 1.38) {
    const x = lane(z), y = hillside(x, z);
    const angle = -Math.atan((lane(z + 1) - lane(z - 1)) / 2);
    const step = local(x, y, z, angle), run = 1.38 / Math.cos(angle) + .13;
    const half = 1.48 + .19 * Math.sin(z / 9);
    plots.push(footprint(x, z, angle, 4.35, run));
    const landing = Math.sin(z * .31) > .78;
    block(step, 0, -2, 0, half * 2, 2.31, run, landing ? trim : stone, PAVING);
    block(step, 0, .31, 0, .16, .018, run, [.22, .173, .14]);
    if (!landing) block(step, 0, .24, -run / 2, half * 2, .11, .17, trim);
    for (const edge of [-1, 1]) {
      const u = edge * (half + .2);
      const high = 2.12 + .72 * Math.sin(z / 7 + edge) + .32 * Math.cos(z / 4);
      const colour = Math.sin((z + 7 * edge) / 11) > -.5 ? lime : trim;
      const gate = landing && Math.sin(z / 6 + edge) > .49;
      const wall = high * (gate ? .22 : 1);
      block(step, u, -3, 0, .46, 3 + wall, run + .16, colour, TAPIA);
      block(step, u, wall, 0, .55, .14, run + .16, gate ? stone : trim);
      if (edge === side && z >= lanternAt && !gate) {
        const pier = local(...step(u, 0, 0), angle - side * Math.PI / 2);
        block(pier, 0, -2, 0, .79, 6.65, .55, colour, TAPIA);
        block(pier, 0, 4.65, 0, .95, .19, .8, clay);
        lantern(pier, 0, 3.88, -.26, .85 + .53 * street());
        lanternAt = z + 26 + 26 * street();
        side = -side;
      } else if (landing && street() < .25) {
        block(step, u - edge * .58, .31, 0, .53, .61, .54, clay);
        gardens.plant(...step(u - edge * .58, .91, 0), .6 + street(), .48);
      }
    }
  }
  for (let x = -165; x < 165;) {
    // Leave the mouth of the lane open between the two frontages.
    if (x > 32 && x < 49) x = 49;
    const width = Math.min(9 + 15 * terrace(), x < 40 ? 40 - x : Infinity), depth = 12 + 6 * terrace();
    const angle = .17 * Math.sin(x / 12) + (terrace() - .5) * .21;
    const setback = 1.7 + 3.8 * Math.sin(x / 21) + 3 * terrace();
    const shop = reserve(x + width / 2, 205 + depth / 2 + setback, angle, width, depth, 'shop');
    if (shop) {
      const level = terrace() < .43 ? .94 : .29;
      house(shop.x, level, shop.z, angle, shop.width, shop.depth, true);
    }
    x += width + (terrace() < .21 ? 5.8 : .8);
  }

  function carmen(p: Point, width: number, depth: number, angle: number) {
    // A raised patio cut into the slope behind limewashed perimeter walls.
    block(p, 0, -7, 0, width, 7.65, depth, stone, PLINTH);
    const height = 2.18 + masonry() * 1.34;
    for (const side of [-1, 1]) {
      block(p, 0, .65, side * (depth - .44) / 2, width, height, .44, lime, TAPIA);
      block(p, 0, .65 + height, side * (depth - .44) / 2, width, .18, .55, clay);
      block(p, side * (width - .4) / 2, .65, 0, .4, height, depth - .88, trim, TAPIA);
    }
    block(p, -.15 * width, .65, -depth / 2, 1.33, 2.11, .16, [.17, .093, .052]);
    if (width > 10 && depth > 8) {
      const shed = local(...p(.24 * width, .65, .21 * depth), angle);
      block(shed, 0, 0, 0, 4, 3.38, 3.48, lime, TAPIA);
      roof(shed, 4, 3.48, 3.38, .81, 0, lime, clay, false);
    }
  }

  // Each block follows a street angle. Vary the plot depths,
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
        if (z < 222) continue;
        if (z > 617 && x > 160 + plan() * 160 || z > 515 && x < -180 - plan() * 170) {
          gardens.garden(x, z, .57);
          continue;
        }
        const garden = plan() < (z < 270 ? .046 : z < 395 ? .13 : .28);
        const turn = angle + .18 * (plan() - .5);
        const lot = reserve(x, z, turn, width - .55, depth * (.74 + .3 * plan()), garden ? 'garden' : 'house');
        if (!lot) {
          const gap = footprint(x, z, turn, 2.6, 2.6);
          if (!plots.some(other => overlaps(gap, other))) gardens.garden(x, z, .77);
          continue;
        }
        const y = hillside(lot.x, lot.z);
        if (garden) {
          const wall = local(lot.x, y, lot.z, turn);
          carmen(wall, lot.width, lot.depth, turn);
          for (let j = 0; j < 2 + 3 * plan(); j++) {
            const [u, , t] = wall(lot.width * (plan() - .5) * .72, 0, lot.depth * (plan() - .5) * .72);
            gardens.garden(u, t);
          }
        } else {
          house(lot.x, y, lot.z, turn, lot.width, lot.depth);
          if (plan() < .15 && z > 264) gardens.garden(lot.x + lot.width / 2, lot.z - lot.depth / 2, .84);
        }
      }
      u += length + 1.4 + 4 * plan();
    }
    row += depth + 2.1 + 2 * plan();
  }
  // Enclose leftover wedges after fitting the main houses. Local service
  // rooms and courtyards along the cuesta follow its bends on both sides.
  function infill(x: number, z: number, angle: number, width: number, depth: number) {
    const plot = footprint(x, z, angle, width + .76, depth + .76);
    if (plots.some(other => overlaps(plot, other))) return;
    plots.push(plot);
    const p = local(x, hillside(x, z), z, angle);
    if (street() < .57) {
      carmen(p, width, depth, angle);
      gardens.garden(x, z, .57 + .24 * street());
    } else {
      buildings.push(plot);
      const height = 3.6 + 2.61 * street();
      const walls = street() < .74 ? lime : trim;
      block(p, 0, -6, 0, width, 6.4, depth, stone, PLINTH);
      block(p, 0, .4, 0, width, height, depth, walls, TAPIA);
      block(p, -.17 * width, .4, -depth / 2, 1.16, 2.18, .13, [.108, .062, .036]);
      roof(p, width, depth, height + .4, .94, .38 * width, walls, clay, false);
    }
  }
  for (let z = 220; z < 566; z += 3.3) for (const edge of [-1, 1]) {
    const angle = -Math.atan((lane(z + 1) - lane(z - 1)) / 2);
    for (const width of [7.4, 4.2, 2.7]) {
      const u = edge * (2.85 + width / 2);
      infill(lane(z) + u * Math.cos(angle), z + u * Math.sin(angle), angle, width, width + 1.8);
    }
  }
  for (let z = 225; z < 540; z += 7) {
    for (let x = -.68 * z; x < .68 * z; x += 8.2) {
      infill(x, z, .37 * Math.sin(z / 37 + x / 71), 5.2 + 1.3 * street(), 5.21 + 2.7 * street());
    }
  }
  // A pair of cypresses in the triangular garden at the foot of the steps.
  gardens.plant(49, .15, 211, 14, 1.36, true);
  gardens.plant(51, .15, 216, 10, 1.36, true);
  gardens.plant(39.5, .15, 214, 6.4, 2.51);
  function clearOfBuildings(x: number, z: number) {
    const trunk = footprint(x, z, 0, .5, .5);
    return !buildings.some(plot => overlaps(plot, trunk));
  }
  return { vertices: new Float32Array(v), indices: new Uint32Array(idx), visible: new Uint32Array(visible), lights: new Float32Array(lights),
    houses, heights: field.heights, ...gardens.finish(clearOfBuildings) };
}
