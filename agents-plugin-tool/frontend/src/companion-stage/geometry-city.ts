// Downtown layout for the city stage. One unit is ten metres. World space is the
// stage's: x right, y up, z away from the camera, which hovers over the origin.

/** Eye height plus what a fully scrolled list adds; `gaze` is how far above the lens centre the horizon sits, in frame heights. */
export const CITY_CAMERA = { eye: 21, climb: 8, gaze: 0.35, lift: 0.045, near: 0.4, far: 260 };

/** Avenue centre line: x = x + lean z + sway sin(rate z + phase), `half` wide on each side of it. */
export const CITY_AVENUE = { x: -5.2, lean: 0.06, sway: 4, rate: 0.035, phase: 0.3, half: 1.75 };

/** The quay: open harbour begins this far away on the avenue's side and leans with the street grid; it wanders by up to 4. */
export const CITY_SHORE = 126;

/** Lit rotunda: a flared glass skirt around a recessed dark dome. */
export const CITY_DOME = { x: 8.2, z: 18.9, base: 3.45, rim: 2.55, height: 2.15 };

/** Steam the composition counts on, whatever the random vents do: [x, y, z, size]. */
const CITY_PLUMES: [number, number, number, number][] = [[5.4, 1.3, 27.0, 0.95], [-7.0, 1.6, 28.6, 0.6], [-5.6, 5.3, 20.8, 0.5]];

export const CITY_STYLE = { glass: 0, fins: 1, ribbon: 2, punched: 3, plant: 4, pavement: 5, mast: 6, unit: 7, retail: 8 } as const;

export function avenueX(z: number) {
  return CITY_AVENUE.x + CITY_AVENUE.lean * z + CITY_AVENUE.sway * Math.sin(CITY_AVENUE.rate * z + CITY_AVENUE.phase);
}

function mulberry32(seed: number) {
  let a = seed >>> 0;
  return () => {
    a = (a + 0x6D2B79F5) >>> 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

/**
 * Unit block with four cut corners: eight walls and a roof, 22 triangles.
 * [corner x, height, corner z, cut axis] then the face normal. The vertex shader
 * pulls each corner back by the chamfer along the cut axis (0 = x, 1 = z), so a
 * plain box is the same mesh with a chamfer of zero.
 */
export function buildCityBlockMesh() {
  const ring: [number, number, number][] = [
    [-1, -1, 0], [1, -1, 0], [1, -1, 1], [1, 1, 1], [1, 1, 0], [-1, 1, 0], [-1, 1, 1], [-1, -1, 1],
  ];
  const k = Math.SQRT1_2;
  const normals: [number, number][] = [[0, -1], [k, -k], [1, 0], [k, k], [0, 1], [-k, k], [-1, 0], [-k, -k]];
  const data: number[] = [], idx: number[] = [];
  ring.forEach((from, i) => {
    const to = ring[(i + 1) % 8]!, [nx, nz] = normals[i]!, b = i * 4;
    for (const [corner, y] of [[from, 0], [to, 0], [to, 1], [from, 1]] as const) data.push(corner[0], y, corner[1], corner[2], nx, 0, nz);
    idx.push(b, b + 1, b + 2, b, b + 2, b + 3);
  });
  for (const [x, z, axis] of ring) data.push(x, 1, z, axis, 0, 1, 0);
  for (let i = 1; i < 7; i++) idx.push(32, 32 + i, 33 + i);
  return { data: new Float32Array(data), idx: new Uint16Array(idx), triCount: idx.length / 3 };
}

/** Lathe of the rotunda: [x, y, z, 2 part + share of the turn] then the normal. Parts: 0 skirt, 1 rim, 2 inner wall, 3 dome. */
export function buildCityDomeMesh() {
  const { base, rim, height } = CITY_DOME, sides = 48;
  const bands: [number, number, number, number, number][] = [
    [base * 1.16, 0.10, base * 1.02, 0.34, 1], [base * 1.02, 0.34, (base + rim) * 0.52, height * 0.62, 0],
    [(base + rim) * 0.52, height * 0.62, rim, height, 0], [rim, height, rim * 0.90, height, 1],
    [rim * 0.90, height, rim * 0.88, height - 0.34, 2], [rim * 0.88, height - 0.34, rim * 0.50, height - 0.16, 3],
    [rim * 0.50, height - 0.16, 0.001, height - 0.06, 3],
  ];
  const data: number[] = [], idx: number[] = [];
  for (const [r0, y0, r1, y1, part] of bands) {
    const first = data.length / 7, len = Math.hypot(r1 - r0, y1 - y0), nr = (y1 - y0) / len, ny = (r0 - r1) / len;
    for (let i = 0; i <= sides; i++) {
      const a = (i / sides) * Math.PI * 2, c = Math.cos(a), s = Math.sin(a);
      const tag = 2 * part + i / sides;
      data.push(c * r0, y0, s * r0, tag, c * nr, ny, s * nr, c * r1, y1, s * r1, tag, c * nr, ny, s * nr);
    }
    for (let i = 0; i < sides; i++) {
      const p = first + i * 2;
      idx.push(p, p + 2, p + 1, p + 1, p + 2, p + 3);
    }
  }
  return { data: new Float32Array(data), idx: new Uint16Array(idx), triCount: idx.length / 3 };
}

interface Part {
  x: number; y: number; z: number; w: number; d: number; h: number; yaw: number; style: number; seed: number;
  chamfer: number; slant: number; plant: [number, number, number, number]; canopy: number; shade: [number, number, number, number];
}
interface Volume { x: number; z: number; r: number; h: number; owner: number }
interface Tower {
  w: number; d: number; h: number; style: number; chamfer?: number; slant?: number;
  /** Fractions of the footprint left by each successive setback, with the share of the height it starts at. */
  steps?: [number, number][];
  podium?: number; mast?: number; yaw?: number;
}
/** a: across the avenue, b: along it. Every city block is one of these rectangles. */
interface Block { a0: number; a1: number; b0: number; b1: number }

const S = CITY_STYLE;

/** Blocks the camera looks straight at are placed by hand: [side, row, column] to towers at block-relative a, b in 0..1. */
const HEROES: Record<string, { at: [number, number]; tower: Tower }[]> = {
  "-1,0,0": [
    { at: [0.40, 0.40], tower: { w: 6.4, d: 6.0, h: 5.4, style: S.ribbon } },
  ],
  "1,0,0": [
    { at: [0.36, 0.52], tower: { w: 5.6, d: 5.6, h: 3.4, style: S.punched } },
    { at: [0.86, 0.30], tower: { w: 3.0, d: 4.4, h: 6.4, style: S.glass, chamfer: 0.4 } },
  ],
  "-1,1,0": [
    { at: [0.26, 0.42], tower: { w: 3.6, d: 6.2, h: 4.6, style: S.punched } },
    { at: [0.86, 0.46], tower: { w: 5.6, d: 6.6, h: 14.6, style: S.fins } },
  ],
  "1,1,0": [
    { at: [0.13, 0.62], tower: { w: 2.0, d: 5.0, h: 2.6, style: S.retail } },
  ],
  "-1,2,0": [
    { at: [0.34, 0.50], tower: { w: 5.4, d: 5.6, h: 13.2, style: S.ribbon, chamfer: 1.35, podium: 1.6 } },
    { at: [0.86, 0.24], tower: { w: 3.0, d: 4.0, h: 5.2, style: S.punched } },
    { at: [0.84, 0.74], tower: { w: 3.2, d: 4.2, h: 8.0, style: S.glass, steps: [[0.7, 0.7]] } },
  ],
  "1,2,0": [
    { at: [0.42, 0.44], tower: { w: 7.0, d: 6.2, h: 11.4, style: S.ribbon, chamfer: 1.5, podium: 1.3 } },
    { at: [0.95, 0.50], tower: { w: 2.2, d: 7.6, h: 4.0, style: S.fins } },
  ],
  "-1,3,0": [
    { at: [0.24, 0.40], tower: { w: 4.4, d: 5.2, h: 9.0, style: S.punched } },
    { at: [0.86, 0.60], tower: { w: 5.0, d: 5.2, h: 21.6, style: S.glass, steps: [[0.72, 0.86]] } },
  ],
  "1,3,0": [
    { at: [0.18, 0.42], tower: { w: 3.8, d: 5.0, h: 7.8, style: S.fins } },
    { at: [0.88, 0.56], tower: { w: 5.2, d: 5.0, h: 23.4, style: S.glass, slant: 1.5, podium: 2.0, yaw: 0.10 } },
  ],
};

/** Block rows along the avenue; the gaps between them are the cross streets. */
export const CITY_ROWS: [number, number][] = [
  [4.0, 12.6], [14.6, 24.8], [26.6, 36.6], [38.6, 48.6], [50.2, 60.6], [62.4, 72.0], [74.2, 84.0], [85.8, 95.2], [97.2, 107.0], [108.8, 119.6],
];

// Tall pinned rails look down past the point directly below the camera.
// Build these short blocks last to preserve the seeded downtown skyline.
const foregroundRows = 6;
const blockPitch = 9;
const firstStreet = CITY_ROWS[0]![0] - 1;
const approach = Array.from({ length: foregroundRows }, (_, i) => firstStreet - i * blockPitch);
export const CITY_STREETS = [
  ...CITY_ROWS.slice(0, -1).map(([, end], i) => (end + CITY_ROWS[i + 1]![0]) / 2),
  ...approach,
];

export function generateCityLayout() {
  const rnd = mulberry32(2612231);
  const parts: Part[] = [], volumes: Volume[] = [];
  const vents: [number, number, number, number][] = [];
  const beacons: [number, number, number, number][] = [];
  let owner = 0;

  const toWorld = (a: number, b: number): [number, number] => [avenueX(b) + a, b - CITY_AVENUE.lean * a];
  function part(x: number, y: number, z: number, w: number, h: number, d: number, yaw: number, style: number, seed: number, chamfer = 0, slant = 0): Part {
    const p: Part = { x, y, z, w, d, h, yaw, style, seed, chamfer, slant, plant: [0, 0, 0, 0], canopy: owner, shade: [0, 0, 0, 0] };
    parts.push(p);
    return p;
  }

  /** Mechanical floor, coolers and vents, in the roof's own frame so they line up with its parapet. */
  function roof(host: Part, detail: number) {
    const top = host.y + host.h, c = Math.cos(host.yaw), s = Math.sin(host.yaw);
    const place = (lx: number, lz: number): [number, number] => [host.x + lx * c + lz * s, host.z - lx * s + lz * c];
    const span = Math.min(host.w, host.d);
    if (span < 1.6 || host.slant) return;
    const pw = host.w * (0.30 + 0.22 * rnd()), pd = host.d * (0.28 + 0.22 * rnd());
    const ox = (host.w - pw) * (rnd() - 0.5) * 0.46, oz = (host.d - pd) * (rnd() - 0.5) * 0.46;
    host.plant = [ox, oz, pw / 2, pd / 2];
    const [px, pz] = place(ox, oz);
    part(px, top - 0.16, pz, pw, 0.86, pd, host.yaw, S.plant, rnd(), Math.min(host.chamfer * 0.3, pw * 0.2));
    if (detail < 1) return;
    const coolers = Math.floor(3 + (detail > 2 ? 6 : 0) + 5 * rnd() * detail);
    const inRow = Math.min(coolers - 2, Math.floor(host.w * 0.56 / 0.72)), row = rnd() < 0.5 ? 1 : -1;
    for (let i = 0; i < coolers; i++) {
      // A tidy row of coolers along one edge, then a few strays.
      const tidy = i < inRow;
      const lx = tidy ? (i + 0.5) / inRow * host.w * 0.56 - host.w * 0.28 : (rnd() - 0.5) * (host.w - 1.4);
      const lz = tidy ? row * (host.d / 2 - 0.62) : (rnd() - 0.5) * (host.d - 1.4);
      const size = tidy ? 0.38 : 0.26 + 0.26 * rnd();
      if (Math.abs(lx - ox) < pw / 2 + size * 0.7 && Math.abs(lz - oz) < pd / 2 + size * 0.7) continue;
      const [ux, uz] = place(lx, lz);
      part(ux, top - 0.18, uz, size * (1.0 + (tidy ? 0.25 : 0.7) * rnd()), tidy ? 0.42 : 0.30 + 0.22 * rnd(), size, host.yaw, S.unit, rnd());
      if (rnd() < 0.30) vents.push([ux, top + 0.2, uz, size]);
    }
  }

  function tower(x: number, z: number, yaw: number, t: Tower, detail: number) {
    owner++;
    const seed = rnd(), turn = yaw + (t.yaw ?? 0), r = (t.w + t.d) / 4;
    volumes.push({ x, z, r, h: t.h, owner });
    // A podium spreads wider than its tower, but never over the avenue's kerb.
    const kerb = 2 * (Math.abs(x - avenueX(z)) - CITY_AVENUE.half - 0.15);
    if (t.podium) part(x, 0, z, Math.min(t.w * 1.22, kerb), t.podium, t.d * 1.20, yaw, S.retail, rnd());
    let y = 0, w = t.w, d = t.d, cut = t.chamfer ?? 0;
    const steps = t.steps ?? [];
    for (let i = 0; i <= steps.length; i++) {
      const end = i < steps.length ? t.h * steps[i]![1] : t.h;
      const body = part(x, y, z, w, end - y, d, turn, t.style, seed, cut, i === steps.length ? t.slant ?? 0 : 0);
      if (body.slant) body.plant = [0, 0, 0, -1];
      if (i === steps.length) roof(body, detail);
      if (i < steps.length) { y = end; w *= steps[i]![0]; d *= steps[i]![0]; cut *= steps[i]![0]; }
    }
    if (t.mast) {
      part(x, t.h, z, 0.16, t.mast, 0.16, turn, S.mast, seed);
      beacons.push([x, t.h + t.mast + 0.1, z, 0.22]);
    } else if (t.h > 16) beacons.push([x + w * 0.3, t.h + 0.75, z, 0.17]);
  }

  /** Skyline profile: low by the camera and on the quay, tallest in the middle distance. */
  function height(x: number, b: number, side: number) {
    const core = Math.exp(-(((b - 58) / 30) ** 2)), quay = b > 94 ? 0.45 : 1;
    const spire = rnd() ** 2.6;
    // The avenue's vista stays low so the harbour shows between the towers.
    const vista = Math.exp(-(((x - avenueX(b)) / 9) ** 2)) * (b > 60 ? 0.52 : 0.16);
    const near = b < 26 ? 0.42 : b < 38 ? 0.62 : 1;
    return (4.0 + 5.0 * rnd() + core * (4.5 + 13.5 * spire) + 3.2 * spire * (side > 0 ? 1.2 : 0.9)) * (1 - vista) * quay * near;
  }

  function fill(block: Block, b: number, side: number, yaw: number, detail: number) {
    const width = block.a1 - block.a0, depth = block.b1 - block.b0;
    const cols = width > 8.6 ? 2 : 1 + (rnd() < 0.5 ? 1 : 0), rows = rnd() < 0.72 ? 2 : 1;
    let ca = block.a0;
    for (let i = 0; i < cols; i++) {
      const cw = i === cols - 1 ? block.a1 - ca : width * (0.38 + 0.24 * rnd());
      let cb = block.b0;
      const lots = cols === 1 && rows === 1 ? 1 : rnd() < 0.2 ? 1 : rows;
      for (let j = 0; j < lots; j++) {
        const cd = j === lots - 1 ? block.b1 - cb : depth * (0.36 + 0.28 * rnd());
        const [x, z] = toWorld(ca + cw / 2, cb + cd / 2);
        const h = height(x, b, side), lot = Math.min(cw, cd);
        const slim = h > 15 ? 0.74 : 0.86;
        const w = Math.min(cw * (slim + 0.08 * rnd()), h > 15 ? 5.4 : 9), d = Math.min(cd * (slim + 0.08 * rnd()), h > 15 ? 5.4 : 9);
        const pick = rnd();
        const style = h > 13 ? (pick < 0.52 ? S.glass : pick < 0.80 ? S.ribbon : S.fins)
          : pick < 0.26 ? S.glass : pick < 0.52 ? S.ribbon : pick < 0.70 ? S.fins : S.punched;
        const spec: Tower = { w, d, h, style };
        if (h > 8 && rnd() < 0.34) spec.chamfer = lot * (0.08 + 0.14 * rnd());
        if (h > 10 && rnd() < 0.55) spec.steps = rnd() < 0.4 ? [[0.80, 0.52 + 0.1 * rnd()], [0.72, 0.84]] : [[0.62 + 0.2 * rnd(), 0.66 + 0.2 * rnd()]];
        else if (h > 16 && style === S.glass && rnd() < 0.5) spec.slant = 0.6 + 0.8 * rnd();
        if (h > 9 && rnd() < 0.5) spec.podium = 1.2 + 1.2 * rnd();
        if (h > 19 && rnd() < 0.5) spec.mast = 2.0 + 2.6 * rnd();
        tower(x, z, yaw + (rnd() - 0.5) * 0.05, spec, detail);
        cb += cd;
      }
      ca += cw;
    }
  }

  CITY_ROWS.forEach(([b0, b1], row) => {
    const b = (b0 + b1) / 2, slope = CITY_AVENUE.lean + CITY_AVENUE.sway * CITY_AVENUE.rate * Math.cos(CITY_AVENUE.rate * b + CITY_AVENUE.phase);
    for (const side of [-1, 1]) {
      let edge = CITY_AVENUE.half + 0.1;
      for (let col = 0; col < 14; col++) {
        const width = col === 0 ? 10.4 : 7.4 + 4.4 * rnd();
        const near = side * edge, far = side * (edge + width);
        const block: Block = { a0: Math.min(near, far), a1: Math.max(near, far), b0, b1 };
        edge += width + 1.9;
        const [x, z] = toWorld((block.a0 + block.a1) / 2, b);
        // Wide docks see about 45 degrees to either side; nothing beyond that is ever drawn.
        if (Math.abs(x) - width / 2 > 1.05 * z + 11) break;
        const yaw = Math.atan(slope) + (col ? (rnd() - 0.5) * 0.07 : 0);
        owner++;
        part(x, 0, z, width, 0.09, b1 - b0, yaw, S.pavement, rnd(), 0.5);
        const hero = HEROES[`${side},${row},${col}`];
        const detail = z < 34 ? 1.4 : z < 62 ? 1 : 0;
        if (hero) {
          for (const { at, tower: spec } of hero) {
            // Hero offsets run outward from the avenue on both sides.
            const across = side > 0 ? block.a0 + at[0] * width : block.a1 - at[0] * width;
            const [hx, hz] = toWorld(across, b0 + at[1] * (b1 - b0));
            tower(hx, hz, yaw, spec, detail * 1.5);
          }
        } else fill(block, b, side, yaw, detail);
      }
    }
  });

  // A loose cluster of slim towers steps up to the quay and breaks the horizon.
  for (const [x, z, w, h, style] of [
    [-8.5, 88, 3.4, 26.5, S.glass], [12.5, 96, 3.2, 29.5, S.glass], [17.5, 90, 3.6, 24.5, S.fins],
    [23.0, 104, 3.2, 27.0, S.glass], [-13.0, 99, 3.4, 23.5, S.ribbon], [-22.0, 92, 3.8, 28.0, S.glass], [30.0, 88, 4.0, 25.0, S.ribbon],
    [-33.0, 100, 3.6, 25.5, S.glass], [41.0, 98, 3.8, 28.5, S.glass],
  ] as const) tower(x, z, 0.12 + (rnd() - 0.5) * 0.3, { w, d: w * (0.9 + 0.3 * rnd()), h, style, slant: rnd() < 0.4 ? 0.9 : 0, mast: rnd() < 0.35 ? 2.4 : 0 }, 0);

  // Only a few rooftops across are visible under the eye. Small plots and
  // stepped retail blocks leave alleys for light between the taller offices.
  for (const [row, street] of approach.entries()) {
    const b = street - blockPitch / 2, yaw = Math.atan(CITY_AVENUE.lean);
    for (const side of [-1, 1]) {
      const width = side < 0 ? 8 : 16;
      const edge = CITY_AVENUE.half + 0.12;
      const [x, z] = toWorld(side * (edge + width / 2), b);
      owner++;
      part(x, 0, z, width, 0.09, blockPitch - 2, yaw, S.pavement, rnd(), 0.42);
      for (let lot = 0; lot < width / 4; lot++) {
        const split = (lot + row) % 3 === 1;
        const across = side * (edge + 2 + lot * 4);
        for (const offset of split ? [-1.65, 1.65] : [0]) {
          const [tx, tz] = toWorld(across, b + offset + (rnd() - 0.5) * 0.28);
          const style = rnd() < 0.35 ? S.retail : rnd() < 0.5 ? S.glass : S.ribbon;
          tower(tx, tz, yaw, {
            w: 2.7 + 0.65 * rnd(), d: split ? 2.7 : 4.6 + 1.4 * rnd(), h: 1.6 + 5.4 * rnd(), style,
            chamfer: 0.13 + 0.35 * rnd(), steps: rnd() < 0.45 ? [[0.75, 0.58]] : [],
          }, 1);
        }
      }
    }
  }

  return { parts, volumes, vents, beacons, owner };
}

/** Sun azimuths the stage uses by day and at golden hour, as unit vectors in the ground plane. */
const SUN_HEADINGS: [number, number][] = [[-0.744, 0.669], [-0.375, 0.927]];

/** The one neighbour that throws the largest shadow on a volume, as [x, z, half width, height]. */
function occluder(p: Part, volumes: Volume[]): [number, number, number, number] {
  let best = 0, found: [number, number, number, number] = [0, 1e4, 0, 0];
  const mid = p.y + p.h * 0.55;
  for (const v of volumes) {
    if (v.owner === p.canopy || v.h < p.y + 1.5) continue;
    const dx = v.x - p.x, dz = v.z - p.z;
    let score = 0;
    for (const [sx, sz] of SUN_HEADINGS) {
      const along = dx * sx + dz * sz, off = Math.abs(dx * sz - dz * sx), reach = v.r + (p.w + p.d) / 4;
      if (along <= v.r || off > reach) continue;
      score += Math.max(0, v.h - mid - along * 0.45) * (1 - off / reach);
    }
    if (score > best) { best = score; found = [v.x, v.z, v.r, v.h]; }
  }
  return found;
}

export function generateCityInstances() {
  const { parts, volumes, vents, beacons, owner } = generateCityLayout();
  for (const p of parts) {
    p.shade = occluder(p, volumes);
    // Mean height of the surrounding blocks: walls below it lose sky light.
    let sum = 0, weight = 0;
    for (const v of volumes) {
      if (v.owner === p.canopy) continue;
      const k = Math.exp(-((v.x - p.x) ** 2 + (v.z - p.z) ** 2) / 90);
      sum += v.h * k; weight += k;
    }
    p.canopy = weight > 0.05 ? sum / weight : 0;
  }
  // Nearest first: the depth test then rejects hidden walls before they are shaded.
  const { eye } = CITY_CAMERA;
  const range = (p: Part) => Math.hypot(p.x, eye - p.y - p.h, p.z) - 0.5 * Math.max(p.w, p.d);
  parts.sort((p, q) => range(p) - range(q));
  const pack = (pick: (p: Part) => number[]) => new Float32Array(parts.flatMap(pick));

  const rnd = mulberry32(2612232);
  const lPos: number[] = [], lVar: number[] = [];
  const light = (pos: number[], ...v: number[]) => { lPos.push(...pos); lVar.push(...v); };
  for (const b of beacons) light(b, 0, 0, rnd(), rnd());
  // Traffic: x = lane offset, z = street start. Oncoming white on the left, departing red on the right.
  const start = firstStreet - foregroundRows * blockPitch, run = 121 - start;
  for (let i = 0; i < Math.ceil(run * 1.12); i++) {
    const away = i % 2, lane = (away ? 1 : -1) * (0.38 + 0.52 * (i % 3) + 0.08 * (rnd() - 0.5));
    light([lane, 0.10, start, 0.085 + 0.03 * rnd()], away ? 2 : 1, 1.1 + 1.1 * rnd(), rnd(), run);
  }
  CITY_STREETS.forEach((street, row) => {
    const span = street <= firstStreet ? 32 : 40 + row * 14, cars = Math.round(9 + 4 * rnd());
    for (let i = 0; i < cars; i++) {
      const away = i % 2;
      light([street + (away ? 0.36 : -0.36), 0.10, -span / 2, 0.08 + 0.02 * rnd()], away ? 4 : 3, 0.8 + 0.9 * rnd(), rnd(), span);
    }
  });
  // Steam: every chosen vent breathes a chain of puffs. Nearest vents first.
  const breathing = [...CITY_PLUMES, ...vents.filter(v => v[2] > 9).sort((p, q) => p[2] - q[2]).filter((_, i) => i % 4 === 0).slice(0, 7)];
  for (const [x, y, z, size] of breathing) for (let i = 0; i < 6; i++) light([x, y, z, 0.3 + size], 5, 0.075 + 0.01 * rnd(), i / 6 + 0.05 * rnd(), rnd());

  return {
    blockN: parts.length, towers: owner,
    pos: pack(p => [p.x, p.y, p.z, p.h]), dims: pack(p => [p.w, p.d, p.seed, p.style]),
    form: pack(p => [p.yaw, p.chamfer, p.slant, p.canopy]), plant: pack(p => p.plant), shade: pack(p => p.shade),
    domePos: new Float32Array([CITY_DOME.x, 0, CITY_DOME.z, 1]),
    lightN: lPos.length / 4, lPos: new Float32Array(lPos), lVar: new Float32Array(lVar),
  };
}
