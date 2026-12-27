// Metres, +z up valley. Cross sections run along the ground, including up
// the limestone step. A uniform x grid would leave just a couple of samples
// across a 300 m near-vertical drop and could never represent the overhangs.
import { clamp, createNoise2D, lerp, mulberry32, smoothstep as ss } from './math-utils.ts';
import type { Vec3 } from './types.ts';

const noise = createNoise2D(73814);
const n = (x: number, y: number) => 2 * noise(x, y) - 1;
const bell = (t: number) => Math.exp(-t * t);
const sq = (t: number) => t * t;

// Rotated octaves. The small incisions follow the large drainage features
// instead of breaking every face into equally rough rubble.
function flutes(x: number, y: number, octaves: number) {
  let val = 0, weight = 1;
  for (let i = 0; i < octaves; i++) {
    const tooth = Math.abs(n(x, y));
    val += weight * (tooth - .31);
    weight *= .38 + .19 * (1 - tooth);
    const q = 1.87 * x + .89 * y;
    y = 1.87 * y - .89 * x + 8.5;
    x = q + 73.7;
  }
  return val;
}

export const axis = (z: number) => 180 - .232 * z + 123 * Math.sin(.00185 * z - .65) + 41 * Math.sin(.0042 * z);
export const river = (z: number) => 87 + 42 * Math.sin(z * .005) + 16 * Math.sin(z * .015 + .7) + 7 * Math.sin(z * .032);
export const lane = (z: number) => -30 + 24 * Math.sin(z * .008 - 1) - 10 * Math.sin(z * .019);
export const floorY = (u: number, z: number) => -486 + .032 * z + .00029 * sq(u - 30) + 2 * n(u / 90, z / 160);

export const falls = [
  { side: 1, z: 2190, width: 19 },
  { side: -1, z: 3140, width: 12 },
  { side: 1, z: 4080, width: 14 },
];

// Snowmelt cuts runnels into the lip. Sediment spreads out on the apron.
function drainage(t: number, spread = 0) {
  return ss(.33 + spread, .03, Math.abs(n(t / 193, 43)));
}

function crossSection(z: number, side: number) {
  const t = z + side * 12837;
  // Successive spurs overlap, with the opposite wall set back at each turn.
  const spur = 104 * Math.sin(t * .0033) + 60 * n(t / 380, 1) + 28 * n(t / 98, 5);
  const w = 228 + .44 * spur + 55 * bell((z - 1800) / 460) - 72 * ss(3000, 5900, z);
  const apron = 243 + .68 * spur + 54 * n(t / 300, 3);
  const ravine = drainage(t);
  const toe = 87 + 43 * ravine + 38 * n(t / 155, 17) + 25 * Math.sin(.007 * t);
  const lip = 388 - 38 * ravine + 90 * Math.sin(.0026 * t) + 56 * n(t / 435, 14) + 25 * n(t / 85, 8);
  const base = floorY(side * w, z), floorEdge = floorY(side * 180, z);
  const centre = axis(z);
  const retreat = 550 * ss(1750, 610, z);
  const strength = ss(670, 1880, z);
  let gorge = 0;
  for (const fall of falls) {
    if (side === fall.side) gorge += bell((z - fall.z) / (2.1 * fall.width));
  }
  return (s: number): Vec3 => {
    if (s <= 180) return [centre + side * s, floorY(s * side, z), z];
    // The apron eases into the floor, then steepens towards the cliff.
    const r = (s - 180) / 240;
    const f = clamp((s - 420) / 300, 0, 1);
    const over = Math.max(0, s - 720);
    const rock = ss(320, 429, s) * ss(890, 709, s);
    const a = Math.min(r, 1);
    let x = 180 + (w + apron + retreat - 180) * a + 45 * f + over;
    let y = lerp(floorEdge, base + toe, a * a) + f * (lip - toe);
    // Fluted buttresses with vertical joints. A dipping stack of harder
    // beds projects from the face under the forested terraces.
    if (rock > 0) {
      const joint = t + .067 * y + 12 * n(t / 77, y / 245) + 3 * n(t / 23, y / 58);
      const bed = y + .19 * t + 33 * n(t / 183, y / 307) + 6 * n(joint / 48, y / 120);
      const shelf = ss(-.16, .21, n(bed / 62, joint / 94)) * ss(-.19, .41, n(t / 72, y / 109));
      const ribs = flutes(joint / 148, y / 485, 6);
      const cleft = 32 * ss(.32, .02, Math.abs(n(joint / 85, y / 640)));
      x += rock * (71 * ribs + 19 * n(joint / 56, y / 480) + cleft
        + 5.8 * flutes(joint / 27, bed / 56, 3) + 1.1 * n(bed / 15, joint / 21) + 8 * shelf + 29 * gorge * ss(.99, .44, f)
        + 8 * n(bed / 91, joint / 134) + 11 * Math.sin(f * 3.8));
    }
    if (over > 0) {
      const cut = t + .36 * over + 120 * n(t / 550, over / 780);
      const crest = 1220 + 315 * Math.sin(t * .0021) + 220 * n(t / 470, 17);
      // Allow the rock band to retreat into a bench before the higher divide.
      const cirque = Math.min(over, crest) * .53 - Math.max(0, over - crest) * .48;
      // Fractures at the cliff lip die out on the pasture above it.
      y += ss(40, 510, over) * (388 + 63 * Math.sin(.0026 * t) - lip);
      x -= ss(0, 610, over) * (spur + 48 * n(t / 300, 3));
      const channels = flutes(cut / 405, over / 810, 6);
      y += cirque + ss(0, 280, over) * (92 * n(cut / 560, over / 980) - 107 * channels);
    }
    y += ss(0, .55, r) * (1 - rock) * (9 * n(t / 95, s / 68) + 3 * n(t / 28, s / 37) + n(t / 9, s / 11));
    // Fade the relief about the shared floor edge. Using the variable
    // apron width as the pivot leaves a step where the trough opens.
    return [centre + side * x, lerp(floorEdge, y, strength), z];
  };
}

export function wallPoint(side: number, z: number, s: number) {
  return crossSection(z, side)(s);
}

// Hand-set watershed divides. Peaks have an offset descending arête towards
// the viewer, a steep shaded cirque and long gullies converging at its foot.
const summits = [
  [-8900, 11700, 2790, .35], [-5900, 10040, 1910, -.32], [-4650, 11250, 2280, .46],
  [-3310, 10180, 1760, -.27], [-2110, 12780, 2930, .44], [-1060, 12600, 2430, -.35],
  [100, 11100, 1920, .19], [2040, 11840, 2510, -.58], [3900, 10660, 1670, .42],
  [5630, 9900, 2210, -.21], [8980, 12900, 2970, -.32],
] as const;

export function mountain(x: number, z: number) {
  const warpedX = x + 129 * n(x / 576, z / 930) + 38 * n(x / 172, z / 385);
  const warpedZ = z + 182 * n(x / 962, z / 1352) + 46 * n(x / 306, z / 283);
  let height = -1600;
  for (const [cx, cz, top, lean] of summits) {
    const dz = warpedZ - cz;
    const dx = warpedX - cx - dz * lean;
    height = Math.max(height, top - Math.max(.86 * Math.abs(dx) + .32 * Math.abs(dz),
      .39 * Math.abs(dx) + .64 * Math.abs(dz), .84 * Math.abs(dz) - .17 * dx));
  }
  const rills = flutes(warpedX / 432, warpedZ / 862, 6);
  return height - 287 * rills + 110 * n(x / 615, z / 749) - 58 * flutes(x / 101, z / 217, 4);
}

export interface LandMesh { vertices: Float32Array; indices: Uint32Array }
const STRIDE = 12; // position, normal, cover, occlusion, river, road, cliff, talus

function traverse(u: number) {
  const q = Math.abs(u);
  return q < .6 ? q * 1200 : 720 + (q - .6) * 3030 + sq(q - .6) * 8200;
}

function surface(columns: number, rows: number, zAt: (j: number) => number,
  sampleRow: (z: number) => (u: number) => Vec3, valley = false): LandMesh {
  const vertices = new Float32Array(columns * rows * STRIDE);
  const indices = new Uint32Array((columns - 1) * (rows - 1) * 6);
  const row = columns * STRIDE;
  let k = 0;
  for (let j = 0; j < rows; j++) {
    const z = zAt(j), point = sampleRow(z);
    for (let i = 0; i < columns; i++) {
      const p = j * columns + i, at = p * STRIDE;
      const [x, y] = point(i / (columns - 1) * 2 - 1);
      vertices[at] = x; vertices[at + 1] = y; vertices[at + 2] = z;
      const u = valley ? x - axis(z) : 1e5;
      vertices[at + 8] = u - river(z); vertices[at + 9] = u - lane(z);
      if (valley) {
        const s = traverse(i / (columns - 1) * 2 - 1);
        const fan = ss(214, 407, s);
        vertices[at + 10] = ss(366, 428, s) * ss(785, 705, s) - ss(785, 968, s);
        vertices[at + 11] = fan * ss(485, 413, s) * drainage(z + Math.sign(u) * 12837, .47 * (1 - fan));
      }
      if (i && j) {
        indices[k++] = p - columns - 1; indices[k++] = p - 1; indices[k++] = p;
        indices[k++] = p; indices[k++] = p - columns; indices[k++] = p - columns - 1;
      }
    }
  }
  // Central differences in the two surface directions preserve the outward
  // normal even under ledges. Concave folds see less skylight.
  const v = vertices;
  for (let j = 0; j < rows; j++) for (let i = 0; i < columns; i++) {
    const p = j * row + i * STRIDE;
    const a = i ? p - STRIDE : p, b = i + 1 < columns ? p + STRIDE : p;
    const c = j ? p - row : p, d = j + 1 < rows ? p + row : p;
    const dx = v[b]! - v[a]!, dy = v[b + 1]! - v[a + 1]!;
    const dz = v[d + 2]! - v[c + 2]!;
    const nx = -dy * dz, ny = dx * dz, nz = (v[d]! - v[c]!) * dy - (v[d + 1]! - v[c + 1]!) * dx;
    const scale = 1 / (Math.sqrt(nx * nx + ny * ny + nz * nz) || 1);
    v[p + 3] = nx * scale; v[p + 4] = ny * scale; v[p + 5] = nz * scale;
    const x = v[p]!, y = v[p + 1]!, z = v[p + 2]!;
    const hollow = ((v[a]! + v[b]! + v[c]! + v[d]! - 4 * x) * nx
      + (v[a + 1]! + v[b + 1]! + v[c + 1]! + v[d + 1]! - 4 * y) * ny) * scale / dz;
    v[p + 7] = 1 - .46 * ss(0, .43, hollow);
    const up = ny * scale;
    if (up < .33 || y > 980 || z > 8950) continue;
    const edge = n(x / 148 + z / 450, z / 198) + .41 * n(x / 53, z / 61) + .17 * n(x / 19, z / 22);
    const belt = ss(836, 468, y + 124 * edge);
    const rise = y - floorY(0, z);
    const banks = ss(21, 10, Math.abs(v[p + 8]!)) * ss(6, 10, Math.abs(v[p + 8]!));
    // Dense stands occupy sheltered folds. Talus, rocky noses and grazed
    // shelves stay clear, with smaller saplings on the margins.
    const fold = clamp(hollow * 1.32, -.28, .28);
    const stand = ss(-.74, -.09, edge + fold + .23 * n(x / 35, z / 61));
    const scree = v[p + 11]!;
    const foot = ss(5, 51, rise + 22 * edge) * stand * (1 - scree) + .6 * banks;
    v[p + 6] = Math.min(1, foot) * belt * ss(.33, .66, up) * ss(108, 212, z);
  }
  return { vertices, indices };
}

const VALLEY_COLUMNS = 721;

export function buildValley() {
  return surface(VALLEY_COLUMNS, 1121, j => 420 + 3.9 * j + .00297 * j * j, z => {
    const left = crossSection(z, -1), right = crossSection(z, 1);
    return u => {
      return (u < 0 ? left : right)(traverse(u));
    };
  }, true);
}

// The main waterfall needs full pixel-frequency limestone and MSAA depth.
// Give the two passes disjoint triangles with identical boundary vertices.
// Keep the original traversal order for procedural tree placement.
export function splitCliff({ vertices, indices }: LandMesh) {
  const cells = VALLEY_COLUMNS - 1;
  const row = cells * 6;
  // On the right wall the toe and lip are at traverses 420 and 720.
  // Include a narrow apron at each end of the vertical band.
  const start = cells * 2 / 3, end = cells * .8 + 2;
  const z = (j: number) => vertices[j * VALLEY_COLUMNS * STRIDE + 2]!;
  let first = 0;
  while (z(first) < 1540) first++;
  let last = first;
  while (z(last) < 2440) last++;

  // Pack the narrow strip into contiguous rows for the live vertex pass.
  const width = end - start + 1, height = last - first + 1;
  const patch = new Float32Array(width * height * STRIDE);
  const live = new Uint16Array((width - 1) * (height - 1) * 6);
  const cached = new Uint32Array(indices.length - live.length);
  let from = 0, to = 0, k = 0;
  for (let j = first; j <= last; j++) {
    const v = (j * VALLEY_COLUMNS + start) * STRIDE;
    patch.set(vertices.subarray(v, v + width * STRIDE), (j - first) * width * STRIDE);
    if (j === last) break;
    const a = j * row + start * 6;
    cached.set(indices.subarray(from, a), to);
    to += a - from;
    from = j * row + end * 6;
    for (let i = 0; i < width - 1; i++) {
      const p = (j - first) * width + i;
      live[k++] = p; live[k++] = p + width; live[k++] = p + width + 1;
      live[k++] = p + width + 1; live[k++] = p + 1; live[k++] = p;
    }
  }
  cached.set(indices.subarray(from), to);
  return { cached, live, patch };
}

export function buildRange() {
  return surface(1025, 513, j => 6060 + j * 18, z => u => {
    const x = u * (8192 + Math.abs(u) * 4900);
    return [x, mountain(x, z), z];
  });
}

// Survey points on the high pasture, in metres, with ridge azimuth and chapel flag.
export const hamlet = [
  [131, 437, .29, true], [96, 414, -.58], [115, 395, .41], [160, 437, .23],
  [188, 422, -.64], [144, 381, .52], [170, 394, -.31], [94, 377, .36],
] as const;

// The high pasture sits on a gentler bench in front of the tree line.
// The building foundations and the spur mesh share this elevation function.
export function spurY(x: number, z: number) {
  const slope = x / z;
  const bowl = .53 - .31 * ss(.14, .81, Math.abs(slope + .19));
  // Roll the near edge down behind the lookout, including at the pan limits.
  const foot = 34 * ss(205, 42, z);
  const hillside = z * (-bowl + .043 * Math.sin(.012 * z + x * .009) + .08 * n(x / 191, z / 376))
    - foot - 1080 * ss(640, 1430, z) + 4 * n(x / 61, z / 87);
  const bench = ss(270, 364, z) * ss(546, 461, z) * ss(.013, .227, slope) * ss(.61, .46, slope);
  const meadow = -114 + .26 * (x - 130) + .048 * (z - 410) + 2 * n(x / 49, z / 45);
  return lerp(hillside, meadow, bench);
}

function clearing(x: number, z: number) {
  const edge = x / z + .022 * n(x / 44, z / 42);
  return ss(.148, .245, edge) * ss(.593, .49, edge) * ss(514, 458, z);
}

export function buildSpur() {
  const spur = surface(321, 321, j => 42 + 1.15 * j + .0105 * j * j, z => u => {
    const x = u * z * 1.34;
    return [x, spurY(x, z), z];
  });
  const v = spur.vertices;
  for (let i = 0; i < v.length; i += STRIDE) {
    const x = v[i]!, z = v[i + 2]!;
    v[i + 6] = v[i + 6]! * (1 - clearing(x, z));
    if (x < 56 || x > 224 || z < 335 || z > 480) continue;
    // Less open sky under the eaves. Keep the grass and the soil beneath
    // it in the same light, and leave the building footprints clear.
    for (const [hx, hz] of hamlet) {
      const d2 = sq(x - hx) + sq(z - hz);
      v[i + 7] = Math.min(v[i + 7]!, .41 + .59 * ss(30, 352, d2));
      if (d2 < 20 * 20) v[i + 6] = 0;
    }
  }
  return spur;
}

// Root the second meadow on the same triangulation as the wooded spur.
// These are tussocks of three blades at a time on the more distant slope.
export function scatterTussocks({ vertices: v, indices }: LandMesh) {
  const rng = mulberry32(75183), roots: number[] = [];
  for (let i = 0; i < indices.length; i += 3) {
    const a = indices[i]! * STRIDE, b = indices[i + 1]! * STRIDE, c = indices[i + 2]! * STRIDE;
    const z = v[a + 2]!, up = v[a + 4]!;
    if (z > 620 || z < 89 || up < .58 || Math.abs(v[a]!) > 1.29 * z) continue;
    const area = .5 * Math.abs((v[b]! - v[a]!) * (v[c + 2]! - z) - (v[c]! - v[a]!) * (v[b + 2]! - z));
    const density = ss(620, 265, z) * (1 - .98 * v[a + 6]!);
    const count = Math.floor(area * density * 2.2 + rng());
    for (let j = 0; j < count; j++) {
      const s = Math.sqrt(rng()), t = s * rng();
      for (let k = 0; k < 3; k++) {
        roots.push(v[a + k]! * (1 - s) + v[b + k]! * t + v[c + k]! * (s - t));
      }
      roots.push(v[a + 7]!, v[a + 3]!, up, v[a + 5]!, rng());
    }
  }
  return new Float32Array(roots);
}

export function scatterTrees(land: LandMesh[], seed = 932) {
  const rng = mulberry32(seed), near: number[] = [], forest: number[] = [];
  for (const { vertices: v, indices } of land) {
    for (let i = 0; i < indices.length; i += 3) {
      const a = indices[i]! * STRIDE, b = indices[i + 1]! * STRIDE, c = indices[i + 2]! * STRIDE;
      const cover = v[a + 6]!;
      if (!cover || Math.abs(v[a]!) > v[a + 2]! * 1.34 || v[a + 2]! > 7300) continue;
      const area = .5 * Math.abs((v[b]! - v[a]!) * (v[c + 2]! - v[a + 2]!)
        - (v[c]! - v[a]!) * (v[b + 2]! - v[a + 2]!));
      const count = Math.floor(area * cover / (v[a + 2]! < 700 ? 84 : 48) + rng());
      for (let j = 0; j < count; j++) {
        const s = Math.sqrt(rng()), t = s * rng();
        const interp = (i: number) => v[a + i]! * (1 - s) + v[b + i]! * t + v[c + i]! * (s - t);
        const x = interp(0), y = interp(1), z = interp(2);
        const grove = noise(x / 82, z / 98);
        const h = (8 + 22 * rng()) * (.66 + .59 * grove) * (.63 + .37 * cover) * (1 - .31 * ss(322, 780, y));
        const r = h * (.115 + .154 * rng() + .061 * (1 - grove));
        // Keep the underlying slope as the lighting normal of a distant stand.
        (z < 515 ? near : forest).push(x, y - 1, z, h, r, .31 * rng() + .69 * grove, interp(3), interp(5));
      }
    }
  }
  // Windbreaks around the farmsteads and young trees along the track.
  const copses = [
    [79, 399, 18], [91, 451, 23], [115, 458, 16], [107, 427, 11], [147, 447, 14],
    [171, 462, 24], [175, 429, 12], [208, 427, 22], [131, 378, 8], [103, 391, 7],
    [76, 364, 16], [113, 354, 9], [109, 376, 6], [145, 424, 7], [156, 391, 5], [84, 165, 7], [77, 174, 4], [46, 147, 4],
  ] as const;
  for (const [cx, cz, size] of copses) {
    for (let i = 0; i < 7; i++) {
      const x = cx + 12 * (rng() - .5), z = cz + 13 * (rng() - .5), h = size * (.41 + .72 * rng());
      near.push(x, spurY(x, z) - .39, z, h, h * (.16 + .18 * rng()), .18 + .72 * rng(), -.18, 0);
    }
  }
  return { near: new Float32Array(near), forest: new Float32Array(forest) };
}
