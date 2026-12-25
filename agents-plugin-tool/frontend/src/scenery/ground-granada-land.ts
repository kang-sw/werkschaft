// Metres, +Z uphill, with the promenade along the foot of the slope.
import { createNoise2D, fbm2D, lerp, mulberry32, normalize3, smoothstep, TAU } from './math-utils.ts';
import type { Vec3 } from './types.ts';

export const EYE = 78;
// Across all aspects the widest ray is .5 / (1.2 * .54), plus the
// 3 degree pan. Expand the moving eye by more than 22*tan(3°, 2°).
export const HALF_VIEW = .84, SHIFT_X = 1.25, SHIFT_Y = .8;
const noise = createNoise2D(726);
const bell = (x: number) => Math.exp(-x * x);

function bank(x: number, z: number) {
  return EYE - .547 * z + 16 * bell((x + 45) / 41) + 8 * bell((x - 92) / 24)
    + 4 * noise(x / 14, z / 11);
}

export function hillside(x: number, z: number) {
  const climb = smoothstep(212, 300, z);
  if (z < 165) return Math.max(0, bank(x, z) - 15) * smoothstep(70, 99, z) * smoothstep(165, 135, z);
  const rise = Math.max(0, Math.min(435, z - 212)) * .145;
  const spur = 105 * bell((x - 480) / 310) * bell((z - 825) / 220);
  const saddle = 28 * smoothstep(-180, -396, x) * smoothstep(330, 640, z);
  const fold = 11 * Math.sin(x / 85 + z / 98) + 8 * Math.sin(x / 53 - z / 76)
    + 14 * fbm2D(noise, x / 106, z / 140);
  return rise + climb * (spur - saddle + fold * smoothstep(210, 490, z) - .26 * Math.max(0, z - 800));
}

function sierra(x: number, z: number) {
  // The higher range breaks through a nearer line of foothills. Cut the
  // ridges with oblique gullies so they catch light across the valley.
  const crease = fbm2D(noise, (x + .33 * z) / 380, z / 1480, 6);
  const high = 97 + 200 * bell((x + 3050) / 1080) + 140 * bell((x + 4620) / 735);
  const ridge = high * bell((z - 6100 - 380 * crease) / 940);
  const foot = (103 + 53 * Math.cos(x / 341)) * bell((z - 3500) / 740);
  const gullies = Math.abs(fbm2D(noise, (x - .45 * z) / 191, z / 410, 4));
  return Math.max(ridge, foot) * (1 + .54 * crease - .42 * gullies)
    + 103 * fbm2D(noise, x / 377, z / 454, 5) - 40 - 55 * smoothstep(-1200, 100, x);
}

export function buildLand() {
  const vertices: number[] = [], indices: number[] = [], visible: number[] = [];
  // Each bin stores a lower bound on a nearer terrain row's elevation
  // angle, over the whole bin and every possible position of the eye.
  const horizon = new Float32Array(2048).fill(-.55);
  const scale = horizon.length / (2 * HALF_VIEW);
  function grid(nx: number, nz: number, near: number, dx: number, dz: number, elevation: typeof hillside) {
    const start = vertices.length / 6;
    const heights = new Float32Array((nx + 3) * (nz + 3));
    const stride = nx + 3;
    for (let j = -1; j <= nz + 1; j++) for (let i = -1; i <= nx + 1; i++) {
      heights[(j + 1) * stride + i + 1] = elevation(dx * (i - nx / 2), near + j * dz);
    }
    for (let j = 0; j <= nz; j++) {
      const z = near + j * dz;
      for (let i = 0; i <= nx; i++) {
        const k = (j + 1) * stride + i + 1;
        const n = normalize3([(heights[k - 1]! - heights[k + 1]!) / (2 * dx), 1,
          (heights[k - stride]! - heights[k + stride]!) / (2 * dz)]);
        vertices.push(dx * (i - nx / 2), heights[k]!, near + j * dz, ...n);
        if (!i || !j) continue;
        const a = start + j * (nx + 1) + i;
        // No rotation can fit the far ranges inside the shadow box
        // centred at z=472 with half diagonal hypot(790,790,1150).
        if (z - dz <= 2080) indices.push(a - nx - 2, a - 1, a, a, a - nx - 1, a - nx - 2);
        const x = dx * (i - nx / 2);
        const left = x - dx - SHIFT_X, right = x + SHIFT_X;
        const first = Math.max(0, Math.floor(scale * (HALF_VIEW + left / (left < 0 ? z - dz : z))));
        const last = Math.min(horizon.length, Math.ceil(scale * (HALF_VIEW + right / (right > 0 ? z - dz : z))));
        const top = Math.max((Math.max(heights[k]!, heights[k - 1]!) - EYE + SHIFT_Y) / z,
          (Math.max(heights[k - stride]!, heights[k - stride - 1]!) - EYE + SHIFT_Y) / (z - dz));
        for (let b = first; b < last; b++) {
          if (top + .00001 < horizon[b]!) continue;
          visible.push(a - nx - 2, a - 1, a, a, a - nx - 1, a - nx - 2);
          break;
        }
      }
      const offset = (j + 1) * stride + 1;
      for (let b = 0; b < horizon.length; b++) {
        const x = (b / scale - HALF_VIEW) * z;
        const lo = Math.floor((x - SHIFT_X) / dx + nx / 2);
        const hi = Math.ceil((x + z / scale + SHIFT_X) / dx + nx / 2);
        if (lo < 0 || hi > nx) continue;
        let low = Infinity;
        for (let i = lo; i <= hi; i++) low = Math.min(low, heights[offset + i]!);
        horizon[b] = Math.max(horizon[b]!, (low - EYE - SHIFT_Y) / z);
      }
    }
  }
  grid(360, 188, 70, 6, 5, hillside);
  grid(680, 115, 1850, 30, 55, sierra);
  return { vertices: new Float32Array(vertices), indices: new Uint32Array(indices), visible: new Uint32Array(visible) };
}

// A crown has a knotted core surrounded by lobes. Break up the outline with
// smaller tips pointing outwards. The instances vary the axis, girth and lean.
export function buildCrown(cypress: boolean) {
  const rand = mulberry32(cypress ? 96 : 344);
  const v: number[] = [], idx: number[] = [];
  function lobe(cx: number, cy: number, cz: number, r: number, h: number, rings: number, sides: number) {
    const start = v.length / 6;
    for (let j = 0; j <= rings; j++) {
      const t = j / rings, y = -Math.cos(t * Math.PI);
      const radius = Math.sin(t * Math.PI) * (cypress ? 1.22 - .68 * t : 1);
      for (let i = 0; i < sides; i++) {
        const a = (i + .47 * j) * TAU / sides, d = radius * (.81 + .4 * rand());
        const x = cx + Math.cos(a) * r * d, z = cz + Math.sin(a) * r * d;
        const normal = normalize3([Math.cos(a) * d + x, y * (cypress ? .37 : 1) + .22, Math.sin(a) * d + z]);
        v.push(x, cy + h * y, z, ...normal);
        if (j === 0) continue;
        const k = start + j * sides + i, next = start + j * sides + (i + 1) % sides;
        if (j > 1) idx.push(k - sides, k, next - sides);
        if (j < rings) idx.push(k, next, next - sides);
      }
    }
  }
  lobe(0, .05, 0, cypress ? .075 : .061, .47, 4, 5);
  lobe(0, .55, 0, cypress ? .89 : .75, .415, 9, 11);
  const branches = cypress ? 17 : 27;
  for (let i = 0; i < branches; i++) {
    const y = i / branches, a = 2.4 * i + .5 * rand();
    const d = (.57 + .24 * rand()) * Math.sin(Math.PI * (.13 + .75 * y)) * (cypress ? 1.1 - .56 * y : 1);
    const x = Math.cos(a) * d, z = Math.sin(a) * d, h = .22 + y * .65;
    lobe(x, h, z, cypress ? .21 + .16 * (1 - y) : .24 + .31 * rand(), .09 + .12 * rand(), 4, 6);
    if (!cypress) lobe(x * 1.35, h + (rand() - .45) * .24, z * 1.35, .11 + .19 * rand(), .12, 3, 5);
  }
  return { vertices: new Float32Array(v), indices: new Uint16Array(idx) };
}

// Form a closed shadow envelope from the tips of the same branches.
// Measure in unit-crown space so every instance keeps its exact height,
// lean, rotation and width in the sun projection.
export function crownShadow(vertices: Float32Array) {
  const points: number[] = [], indices: number[] = [];
  const sides = 8;
  const levels = [-.42, .04, .14, .26, .38, .52, .65, .78, .9, 1.05];
  for (const [j, y] of levels.entries()) {
    for (let i = 0; i < sides; i++) {
      const angle = (i + j * .5) * TAU / sides;
      const x = Math.cos(angle), z = Math.sin(angle);
      let r = 0;
      for (let k = 0; k < vertices.length; k += 6) {
        const u = vertices[k]!, v = vertices[k + 2]!;
        const side = u * z - v * x, dy = vertices[k + 1]! - y;
        r = Math.max(r, u * x + v * z - 1.8 * side * side - 22 * dy * dy);
      }
      // Pinch the ends closed. Reduce the girth to allow for light
      // reaching the gaps between the outermost tips.
      r *= j > 0 && j < levels.length - 1 ? .92 : 0;
      const a = j * sides + i, b = j * sides + (i + 1) % sides;
      points.push(x * r, y, z * r, 0, 1, 0);
      if (j > 1) indices.push(a - sides, a, b - sides);
      if (j > 0 && j < levels.length - 1) indices.push(a, b, b - sides);
    }
  }
  return { vertices: new Float32Array(points), indices: new Uint16Array(indices) };
}

export function buildGardens() {
  const rng = mulberry32(2763);
  const olives: number[] = [], spires: number[] = [];
  function plant(x: number, y: number, z: number, h: number, r: number, cypress = false) {
    (cypress ? spires : olives).push(x, y - .14 * h, z, h * 1.14, r, rng() * TAU, rng(), cypress ? 1 : 0);
  }
  function garden(x: number, z: number, height = 1) {
    const spire = rng() < .32;
    const h = height * (spire ? 13 + 12 * rng() : 5 + 11 * rng());
    plant(x, hillside(x, z), z, h, spire ? 1.1 + 1.5 * rng() : h * (.35 + .34 * rng()), spire);
  }

  // The church enclosure and the ridge behind the convent.
  for (const [x, z, h] of [[39, 530, 22], [45, 524, 26], [51, 529, 23], [56, 528, 19],
    [90, 537, 25], [99, 525, 27], [102, 540, 22], [-89, 624, 17], [-98, 619, 21],
    [-171, 555, 22], [-168, 541, 25], [-62, 300, 19], [-67, 294, 14]] as const) {
    plant(x, hillside(x, z), z, h, 1.65 + .8 * rng(), true);
  }
  for (let i = 0; i < 600; i++) {
    const z = 666 + 211 * rng(), x = (rng() - .5) * 1.84 * z;
    if (noise(x / 52, z / 32) < .32) continue;
    garden(x, z, x > 150 ? .19 + .23 * rng() : .68);
  }

  // Street trees and a near bank of overlapping pine crowns under the camera.
  for (const [x, z, h, r] of [[-59, 194, 13, 4], [-32, 198, 7, 3], [-23, 201, 9, 3.1],
    [1, 198, 17, 6], [4, 193, 10, 4], [28, 194, 6, 2.3], [32, 193, 10, 4.2],
    [40, 195, 7, 2.6], [74, 194, 12, 3.7], [86, 196, 7, 2.4], [103, 194, 15, 5]] as const) {
    plant(x, .36, z, h, r);
  }
  for (let i = 0; i < 220; i++) {
    const x = -150 + rng() * 290, z = 89 + 47 * rng();
    const h = 16 + 8 * rng();
    plant(x, Math.max(-3, bank(x, z) - h), z, h, lerp(4, 10, rng()));
  }
  // The ridge and church groves are planted before the streets. Resolve
  // their trunks against the finished town without disturbing other seeds.
  function finish(clear: (x: number, z: number) => boolean) {
    function trees(points: number[]) {
      const instances: number[] = [];
      for (let i = 0; i < points.length; i += 8) {
        if (clear(points[i]!, points[i + 2]!)) instances.push(...points.slice(i, i + 8));
      }
      return new Float32Array(instances);
    }
    return { olives: trees(olives), spires: trees(spires) };
  }
  return { garden, plant, finish };
}
