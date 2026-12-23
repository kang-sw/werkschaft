// Street coordinates in tens of metres. The eye looks along +z and rises
// from just above the traffic towards the shop awnings on scroll.
export const CITY_CAMERA = {
  eye: 0.32, climb: 0.42, horizon: 0.16, lift: 0.055,
  focal: 0.86, maxZoom: 1.75, convergence: 0.17, near: 0.08, far: 90,
};
export const CITY_AVENUE = { x: -0.14, lean: 0.021, sway: 0.23, rate: 0.61, phase: -1.45, half: 0.68 };
// The ground shader uses the same street furniture positions for shadow and spill.
export const CITY_LAMPS = [3.9, 6.7, 10.5, 13.75, 16.9] as const;
export const CITY_TREES = [5.3, 8.7, 12.1, 15.1, 17.65] as const;
export const CITY_BRIDGE = { y: 15.7, z: 25, half: 7.1, radius: 1.06 };

export const CITY_STYLE = {
  glass: 0, fins: 1, ribbon: 2, masonry: 3, apartment: 4, shop: 5, balcony: 6, sign: 7,
  metal: 8, foliage: 9, car: 10, lamp: 11, spire: 12, pier: 13, windscreen: 14,
} as const;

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
 * Unit block with four cut corners: eight walls, a roof and a soffit.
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
  for (const y of [0, 1]) {
    const first = data.length / 7;
    for (const [x, z, axis] of ring) data.push(x, y, z, axis, 0, y ? 1 : -1, 0);
    for (let i = 1; i < 7; i++) idx.push(first, first + i + (1 - y), first + i + y);
  }
  return { data: new Float32Array(data), idx: new Uint16Array(idx), triCount: idx.length / 3 };
}

/** A glazed tube swept along a shallow bow. The fourth component follows the
 * circumference without a seam so the shader can lay out the panes and ribs. */
export function buildCityBridgeMesh() {
  const { half, radius } = CITY_BRIDGE;
  const data: number[] = [], idx: number[] = [];
  const segments = 16, sides = 20;
  for (let i = 0; i <= segments; i++) {
    const t = 2 * i / segments - 1;
    const z = t * (1.2 * t - 1.8), slope = (2.4 * t - 1.8) / half;
    for (let j = 0; j <= sides; j++) {
      const angle = 2 * Math.PI * j / sides, y = Math.sin(angle), face = Math.cos(angle);
      const nx = slope * face, length = Math.hypot(nx, y, face);
      data.push(half * t, y * radius, z - face * radius, j / sides, nx / length, y / length, -face / length);
      if (i === segments || j === sides) continue;
      const a = i * (sides + 1) + j, b = a + sides + 1;
      idx.push(a, b, b + 1, a, b + 1, a + 1);
    }
  }
  return { data: new Float32Array(data), idx: new Uint16Array(idx) };
}

interface Part {
  x: number; y: number; z: number; w: number; d: number; h: number;
  yaw: number; style: number; seed: number; chamfer: number;
}

const S = CITY_STYLE;

export function generateCityInstances() {
  const rnd = mulberry32(2612231);
  const parts: Part[] = [];
  const lights: number[] = [], colours: number[] = [];
  function part(style: number, x: number, y: number, z: number, w: number, h: number, d: number, chamfer = 0, yaw = 0, seed = rnd()) {
    parts.push({ x, y, z, w, h, d, yaw, style, seed, chamfer });
  }
  function light(x: number, y: number, z: number, size: number, red = false) {
    lights.push(x, y, z, size);
    colours.push(red ? 1 : 0, rnd(), 0, 0);
  }

  // Two office towers rise through the gap. Three shorter piers carry the
  // conservatory just in front of them, stepping closer towards the right.
  const bridge = CITY_BRIDGE;
  for (const side of [-1, 1]) {
    const x = side * 3.05, z = 30.4 - side * 1.15, height = 24.7 + side * 0.35;
    part(S.spire, x, 0, z, 3.55, height, 3.7, 0.16, 0.20);
    light(x, height + 0.03, z, 0.13, true);
  }
  for (const side of [-1, 0, 1]) {
    const x = side * 6.05, z = bridge.z + 1.0 - side * 1.58 + (side ? 0.85 : 0);
    part(S.pier, x, 0, z, 3.15, bridge.y + 0.56, 3.46, 0.11, 0.20);
  }
  // Stepped offices on the far side of the junction.
  for (let i = -6; i <= 6; i++) {
    const x = 3.3 * i + 0.6, h = 3 + rnd() * 6;
    part(S.glass, x, 0, 39, 3.1, h, 3.2, 0.12);
    part(S.ribbon, x, h, 39, 2.5, 0.7 + rnd(), 2.6);
  }
  part(S.ribbon, 0.65, 0, 20, 9, 2.1, 2.6, 0.18, 0.15);
  part(S.masonry, -2.8, 0, 17, 3.9, 8.9, 2.7, 0.17, 0.14);
  part(S.fins, -2.8, 8.9, 17, 3.1, 1.15, 2.1, 0.4, 0.14);
  part(S.ribbon, -2.8, 10.05, 17, 2.1, 0.36, 1.8, 0.73);
  for (let i = 0; i < 4; i++) {
    const width = 1.6 - i * 0.23;
    part(S.balcony, -2.8, 10.41 + i * 0.143, 17, width, 0.143, width, width * 0.30);
  }
  part(S.glass, 4.3, 0, 17, 4.5, 6.5, 3, 0.32, 0.1);

  // A short parade on either side. Only the projecting slabs need geometry.
  // The balcony rails, windows, tiles and shop displays live on their faces.
  function frontage(side: number, start: number, end: number, edge: number, height: number, style: number) {
    const z = (start + end) / 2, d = end - start, seed = rnd();
    const x = side * (edge + 1.6);
    part(S.shop, x, 0, z, 3.2, 0.89, d, 0.07, 0, seed);
    part(style, x, 0.89, z, 3.2, height - 0.89, d, 0.09, 0, seed);
    part(S.balcony, x, 0.78, z, 3.56, 0.13, d + 0.04, 0.13);
    if (style === S.apartment) {
      const floors = Math.round((height - 0.89) / 0.36);
      for (let i = 1; i < floors; i++) {
        const y = 0.89 + (height - 0.89) * i / floors;
        part(S.balcony, side * edge, y, z, 0.48, 0.12, d * 0.68, 0.22);
        if (i % 4 === 1) part(S.foliage, side * (edge - 0.2), y + 0.06, z - d * 0.27, 0.23, 0.29, 0.45, 0.08);
      }
    }
    if (end < 14) {
      part(S.sign, side * (edge - 0.12), 0.48 + 0.23 * seed, start + d * 0.29, 0.12, 0.23 + rnd() * 0.22, 0.052, 0.01);
      part(S.sign, side * (edge - 0.06), 0.4, start + d * 0.65, 0.12, 0.25, 0.04);
      part(S.foliage, side * (edge - 0.11), 0.88, z + 0.05, 0.28, 0.24, 0.78, 0.06);
    }
  }
  frontage(-1, 0.5, 3.9, 1.32, 5.6, S.ribbon);
  frontage(-1, 4.0, 6.3, 1.25, 7.4, S.masonry);
  frontage(-1, 6.35, 7.83, 1.37, 7.4, S.glass);
  frontage(-1, 8.05, 9.81, 1.3, 3.28, S.fins);
  frontage(-1, 9.86, 12.2, 1.02, 2.21, S.masonry);
  frontage(-1, 12.32, 14.9, 1.46, 4.65, S.ribbon);
  frontage(1, 0.7, 4.45, 1.38, 6.7, S.masonry);
  frontage(1, 4.5, 7.67, 1.46, 8.8, S.apartment);
  frontage(1, 7.75, 9.55, 1.65, 4.9, S.fins);
  frontage(1, 9.75, 12.6, 1.48, 3.45, S.apartment);
  frontage(1, 12.72, 15.15, 1.73, 3.05, S.glass);

  // Parked cars, street trees and lights set the scale at walking height.
  for (const z of [3.35, 4.18, 5.88, 6.61, 7.16, 8.8, 10.14, 11.2]) {
    const x = avenueX(z) - 0.54 + (rnd() - 0.5) * 0.036;
    const yaw = Math.atan((avenueX(z + 0.2) - avenueX(z - 0.2)) / 0.4);
    const seed = rnd(), height = 0.047 + 0.022 * rnd();
    part(S.car, x, 0.012, z, 0.19, 0.084, 0.46, 0.024, yaw, seed);
    part(S.windscreen, x, 0.096, z + 0.018, 0.171, height, 0.31, 0.025, yaw, seed);
    for (const offset of [-0.14, 0.14]) {
      part(S.metal, x + offset * Math.sin(yaw), 0, z + offset, 0.194, 0.057, 0.071, 0.012, yaw);
    }
    light(x - 0.058 - 0.24 * Math.sin(yaw), 0.069, z - 0.24, 0.046);
    light(x + 0.058 - 0.24 * Math.sin(yaw), 0.069, z - 0.24, 0.046);
  }
  for (const side of [-1, 1]) {
    for (const z of CITY_LAMPS) {
      const x = avenueX(z) + side * 0.79;
      part(S.metal, x, 0, z, 0.022, 0.58, 0.022);
      part(S.metal, x - side * 0.11, 0.57, z, 0.24, 0.014, 0.022);
      part(S.lamp, x - side * 0.21, 0.55, z, 0.092, 0.022, 0.042);
      light(x - side * 0.21, 0.55, z, 0.24);
    }
    for (const z of CITY_TREES) {
      const x = avenueX(z) + side * 0.96 + (rnd() - 0.5) * 0.14;
      part(S.metal, x, 0, z, 0.032, 0.58, 0.045);
      for (let j = -1; j <= 1; j++) {
        part(S.foliage, x + j * 0.15, 0.25 + rnd() * 0.22, z + j * 0.08, 0.38, j ? 0.33 : 0.54, 0.49, 0.13);
      }
    }
  }
  // Front to back for early depth rejection. No runtime layout or sorting.
  parts.sort((a, b) => (a.z - a.d / 2) - (b.z - b.d / 2));
  const pack = (pick: (p: Part) => number[]) => new Float32Array(parts.flatMap(pick));
  return {
    blockN: parts.length,
    pos: pack(p => [p.x, p.y, p.z, p.h]), dims: pack(p => [p.w, p.d, p.seed, p.style]),
    form: pack(p => [p.yaw, p.chamfer, 0, 0]),
    bridgePos: new Float32Array([0, bridge.y, bridge.z, 1]),
    lightN: lights.length / 4, lPos: new Float32Array(lights), lVar: new Float32Array(colours),
  };
}
