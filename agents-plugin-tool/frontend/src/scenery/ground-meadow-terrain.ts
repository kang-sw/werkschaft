import { runInitSync, withInitGeometry } from './init-tasks.ts';
import { DEG, TAU, clamp, lerp, smoothstep, smax, mulberry32, createNoise2D, fbm2D, ridged2D } from './math-utils.ts';
import type { SkyCameraState, Vec3 } from './types.ts';
export const MEADOW_EYE_HEIGHT = 2.18;
export const GRASS_COUNTS = Object.freeze({
  lite: 3000,
  balanced: 5200,
  high: 12000,
});

// Bank tufts, reeds, spruces and distant conifers share one budget.
export const RIBBON_COUNTS = Object.freeze({
  lite: 3400,
  balanced: 6000,
  high: 9600,
});

// ---------------------------------------------------------------------------
// Analytic Alpine Heightfield & Glacial Lake Basin
// ---------------------------------------------------------------------------
// The lake lies at y = 0. This closed shoreline starts on the pebble beach at
// the camera's feet, follows the wooded west bank to the far shore below the
// main summit, and returns along the open water to the east.
const SHORE: [number, number][] = [
  [1.7, -4.7], [-6, -9.4], [-15, -16], [-33, -28], [-60, -52], [-84, -104], [-128, -200],
  [-186, -330], [-232, -480], [-272, -700], [-262, -950], [-150, -1250], [60, -1420], [330, -1480],
  [600, -1400], [760, -1200], [800, -950], [770, -650], [650, -350], [430, -100], [200, 40], [70, 46],
  [18, 14], [6.5, 1.5],
];
// Wooded shoulders and foothills: x, z, crest height.
const RIDGES: { pts: [number, number, number][]; width: number; seed: number }[] = [
  { pts: [[-1500, 260, 470], [-1080, -640, 380], [-860, -1180, 265], [-650, -1640, 120], [-560, -2000, 60]], width: 780, seed: 1.7 },
  { pts: [[1720, -200, 430], [1470, -960, 330], [1200, -1520, 215], [900, -2050, 95], [760, -2400, 40]], width: 720, seed: 5.3 },
  { pts: [[-40, -2350, 110], [560, -2620, 215], [1250, -2980, 270], [2100, -3150, 420]], width: 760, seed: 9.1 },
  { pts: [[-2500, -1700, 620], [-1900, -2700, 430], [-1300, -3300, 260]], width: 1000, seed: 12.4 },
];
// Summits: azimuth in degrees, distance, height, base radius, number of spurs, seed.
const PEAKS: [number, number, number, number, number, number][] = [
  [-11.4, 2780, 960, 1560, 6, 0.31],
  [-4.4, 2720, 520, 900, 5, 0.77],
  [-17.0, 2980, 480, 980, 5, 0.12],
  [-27.5, 5350, 1010, 2100, 6, 0.58],
  [-22.6, 5900, 960, 1900, 5, 0.91],
  [-33.5, 5300, 900, 1900, 6, 0.24],
  [9.2, 6000, 800, 1700, 5, 0.66],
  [13.4, 5250, 900, 1700, 6, 0.43],
  [18.3, 4900, 1090, 2000, 7, 0.05],
  [23.2, 5400, 960, 1800, 5, 0.83],
  [27.8, 4800, 900, 1800, 6, 0.37],
  [33.0, 5000, 850, 1900, 5, 0.69],
  [2.5, 6700, 820, 1900, 6, 0.51],
  [-52.0, 4300, 900, 2300, 6, 0.15],
  [46.0, 4300, 900, 2300, 6, 0.95],
  [63.0, 4600, 950, 2600, 5, 0.63],
  [-72.0, 4200, 850, 2600, 6, 0.47],
];

// Math.hypot guards against overflow at several times the cost of a root.
const length2 = (x: number, y: number) => Math.sqrt(x * x + y * y);

function closedSpline(points: [number, number][], steps: number) {
  const n = points.length;
  const out = new Float64Array(n * steps * 2);
  for (let i = 0; i < n; i++) {
    const a = points[(i + n - 1) % n]!, b = points[i]!, c = points[(i + 1) % n]!, d = points[(i + 2) % n]!;
    for (let s = 0; s < steps; s++) {
      const t = s / steps, t2 = t * t, t3 = t2 * t;
      for (let k = 0; k < 2; k++) {
        out[(i * steps + s) * 2 + k] = 0.5 * (2 * b[k]! + (c[k]! - a[k]!) * t
          + (2 * a[k]! - 5 * b[k]! + 4 * c[k]! - d[k]!) * t2 + (3 * b[k]! - a[k]! - 3 * c[k]! + d[k]!) * t3);
      }
    }
  }
  return out;
}

export function createAlpineHeightfield() {
  const nz1 = createNoise2D(4127);
  const nz2 = createNoise2D(911);
  const nz3 = createNoise2D(5303);
  const shore = closedSpline(SHORE, 3);
  const summits = PEAKS.map(([az, r, h, radius, spurs, seed]) =>
    ({ x: r * Math.sin(az * DEG), z: -r * Math.cos(az * DEG), h, radius, spurs, seed }));

  // Signed distance to the waterline in metres, positive on land. Every use
  // saturates well inside the 700 m margin, so remote slopes skip the search.
  function shoreDistance(x: number, z: number) {
    const bx = Math.max(-280 - x, x - 810, 0), bz = Math.max(-1490 - z, z - 60, 0);
    if (bx * bx + bz * bz > 490_000) return 700;
    let best = Infinity, inside = false;
    const n = shore.length;
    for (let i = 0, j = n - 2; i < n; j = i, i += 2) {
      const ax = shore[j]!, az = shore[j + 1]!;
      const cx = shore[i]!, cz = shore[i + 1]!;
      const dx = cx - ax, dz = cz - az, px = x - ax, pz = z - az;
      const t = clamp((px * dx + pz * dz) / (dx * dx + dz * dz), 0, 1);
      const ex = px - dx * t, ez = pz - dz * t;
      best = Math.min(best, ex * ex + ez * ez);
      if ((az > z) !== (cz > z) && x < ax + dx * (z - az) / dz) inside = !inside;
    }
    const r = length2(x, z);
    // Coves and points grow with distance, so the bank never reads as a ruler line.
    const organic = fbm2D(nz2, x * 0.0125, z * 0.0125, 3) * Math.min(20, r * 0.065)
      + fbm2D(nz3, x * 0.21, z * 0.21, 2) * Math.min(0.75, r * 0.05);
    return clamp((inside ? -1 : 1) * Math.sqrt(best) + organic, -700, 700);
  }

  function ridgeHeight(x: number, z: number, ridge: typeof RIDGES[number]) {
    let best = 0;
    for (let i = 1; i < ridge.pts.length; i++) {
      const [ax, az, ah] = ridge.pts[i - 1]!, [bx, bz, bh] = ridge.pts[i]!;
      const dx = bx - ax, dz = bz - az;
      const t = clamp(((x - ax) * dx + (z - az) * dz) / (dx * dx + dz * dz), 0, 1);
      const m = 1 - length2(x - ax - dx * t, z - az - dz * t) / ridge.width;
      if (m > 0) best = Math.max(best, lerp(ah, bh, t) * m * (0.62 + 0.38 * m));
    }
    if (best <= 0) return 0;
    const spur = ridged2D(nz2, x * 0.0031 + ridge.seed, z * 0.0031 - ridge.seed, 3);
    return best * (0.72 + 0.50 * spur);
  }

  // A glacial horn. Ridged spurs radiate from the summit, bend with the warp
  // and split into gullies downhill, leaving bowls between the aretes.
  function peakHeight(x: number, z: number, p: typeof summits[number], warpX: number, warpZ: number) {
    const dx = x - p.x + warpX * p.radius * 0.16, dz = z - p.z + warpZ * p.radius * 0.16;
    const d = length2(dx, dz) / p.radius;
    if (d >= 1.25) return 0;
    const turn = Math.atan2(dx, dz) / TAU + 0.5;
    const lobe = turn * p.spurs + p.seed * 7 + 0.55 * warpX;
    const cell = Math.floor(lobe), f = lobe - cell;
    // Periodic spur jitter keeps the last lobe continuous with the first.
    const skew = 0.32 * Math.sin((cell % p.spurs) * 2.4 + p.seed * 31);
    const g = clamp(f + skew * f * (1 - f) * 2, 0, 1);
    const spur = Math.abs(2 * g - 1);
    const de = d * (1 + 0.52 * (0.42 - spur * spur) * smoothstep(0.02, 0.30, d));
    if (de >= 1) return 0;
    const m = 1 - de;
    const gully = 1 - Math.abs(2 * nz1(dx * 0.0085 + p.seed * 90, dz * 0.0085) - 1);
    const body = 0.42 * m + 0.58 * m * m * Math.sqrt(m);
    return p.h * (body - 0.060 * (1 - gully) * smoothstep(0.03, 0.18, d) * smoothstep(1, 0.6, d));
  }

  function H(x: number, z: number) {
    const r = length2(x, z);
    const d = shoreDistance(x, z);
    if (d < 0) {
      // A long clear shelf by the beach and a steeper bank elsewhere. Bars and
      // hollows break its outer edge, which would otherwise run as a straight
      // band of colour parallel to the beach.
      const near = 1 - smoothstep(70, 420, r);
      let w = -d;
      if (near > 0 && w > 6) w *= 1 + 0.75 * near * smoothstep(6, 34, w) * fbm2D(nz2, x * 0.031 + 9.1, z * 0.031 - 4.3, 3);
      const shelf = lerp(0.22, 0.092, near);
      return -(shelf * w + 0.0004 * w * w * near) / (1 + w * lerp(0.0062, 0.0024, near));
    }
    const beach = 1 - smoothstep(16, 52, r);
    const roll = fbm2D(nz2, x * 0.011 + 1.4, z * 0.011 - 0.8, 3);
    const inland = Math.max(d - 6, 0);
    let h = lerp(0.34 * Math.min(d, 2.2) + 0.085 * d, 0.17 * d + 0.012 * fbm2D(nz3, x * 1.7, z * 1.7, 2) * Math.min(d, 1), beach);
    h = Math.min(h, lerp(3.4 + 0.045 * inland, 1.05 + 0.03 * d, beach));
    h += (26 * (1 - Math.exp(-inland / 210)) + roll * 7 * smoothstep(12, 120, d)) * (1 - beach);
    const land = smoothstep(4, 230, d);
    if (land <= 0 || r < 40) return h;

    let mass = 0;
    for (const ridge of RIDGES) {
      const v = ridgeHeight(x, z, ridge);
      if (v > 0) mass = smax(mass, v, 34);
    }
    if (r > 1100) {
      const wx = fbm2D(nz1, x * 0.0013 + 3.1, z * 0.0013 - 7.7, 3), wz = fbm2D(nz2, x * 0.0013 - 5.9, z * 0.0013 + 2.3, 3);
      let crest = 0;
      for (const p of summits) {
        const v = peakHeight(x, z, p, wx, wz);
        // A hard maximum keeps the cols between neighbouring summits sharp.
        if (v > crest) crest = v;
      }
      if (crest > 0) {
        const crag = smoothstep(90, 420, crest);
        // The mesh carries relief down to thirty metres; TERRAIN_FS adds the rest.
        const broken = ridged2D(nz3, x * 0.0042 + 1.7, z * 0.0042 - 2.3, 4) - 0.42;
        const blocks = ridged2D(nz1, x * 0.0165, z * 0.0165, 2) - 0.42;
        crest += (broken * (36 + 0.085 * crest) + blocks * (10 + 0.034 * crest)) * crag;
        mass = smax(mass, crest, 22);
      }
    }
    // Distant rim, closing the horizon behind the named summits.
    if (r > 5200) mass = Math.max(mass, ridged2D(nz1, x * 0.00042 + 7.1, z * 0.00042 - 3.3, 5) * 900 * smoothstep(5200, 8200, r));
    return smax(h, mass * land, 9 * land + 0.01);
  }

  function normalAt(x: number, z: number, eps = 0.6): Vec3 {
    const hl = H(x - eps, z), hr = H(x + eps, z);
    const hd = H(x, z - eps), hu = H(x, z + eps);
    const nx = hl - hr, ny = 2 * eps, nz = hd - hu;
    const len = Math.hypot(nx, ny, nz) || 1;
    return [nx / len, ny / len, nz / len];
  }

  return { H, normalAt, shoreDistance, shore };
}

// ---------------------------------------------------------------------------
// Mirror panorama
// ---------------------------------------------------------------------------
// The gallery eye never leaves its spot, so still water shows exactly what an
// eye mirrored below the surface would see. Bake that view once: normals,
// effective altitude and range. The lake lights it with the current weather.
export const MIRROR_WIDTH = 1024;
export const MIRROR_HEIGHT = 160;
export const MIRROR_SLOPE = 0.4;
export const MIRROR_ALTITUDE = 1300;
export const MIRROR_NEAR = 40;
export const MIRROR_DECADES = 5.6; // natural log of far / near range
// Slopes fill every row but the last, which holds the skyline itself.
const MIRROR_ROWS = MIRROR_HEIGHT - 1;

// Azimuth columns gather towards the centre of the view.
export const MEADOW_EXTENT = 100 * DEG;
export const COLUMN_BEND = 47.6 * DEG;
export const COLUMN_SCALE = MEADOW_EXTENT / Math.tan(COLUMN_BEND);
const columnAzimuth = (u: number) => COLUMN_SCALE * Math.tan(u * COLUMN_BEND);
const azimuthColumn = (azimuth: number) => Math.atan(azimuth / COLUMN_SCALE) / COLUMN_BEND;

// These mirror the GLSL noise bit for bit, so the snow line in the water
// follows the one on the slopes.
function shaderHash(x: number, y: number) {
  const n = Math.imul(Math.imul(x + 16777216, 1597334673) ^ Math.imul(y + 16777216, 3812015801), 1597334673);
  return (n >>> 8) / 16777216;
}
function shaderNoise(x: number, y: number) {
  const ix = Math.floor(x), iy = Math.floor(y), fx = x - ix, fy = y - iy;
  const ux = fx * fx * (3 - 2 * fx), uy = fy * fy * (3 - 2 * fy);
  return lerp(lerp(shaderHash(ix, iy), shaderHash(ix + 1, iy), ux), lerp(shaderHash(ix, iy + 1), shaderHash(ix + 1, iy + 1), ux), uy);
}
// Altitude as the vegetation and snow bands see it: gullies, hollows and
// broad noise push both lines up and down. This follows the first two octaves
// of the erosion loop in TERRAIN_FS, with the finer ones at their mean.
function bandAltitude(x: number, y: number, z: number, ao: number) {
  const mass = shaderNoise(x * 0.0041, z * 0.0041);
  const bare = smoothstep(80, 170, y), crag = smoothstep(120, 330, y);
  const lean = length2(x, z) > 3500 || x > 1200 ? 0.39 : -0.12;
  const s = (x + lean * z + 0.46 * y) * 0.0130, t = (y - 0.23 * z) * 0.0045;
  const a = shaderNoise(s, t), b = shaderNoise((0.8 * s + 0.6 * t) * 2.03 + 17.1, (-0.6 * s + 0.8 * t) * 2.03 + 31.7);
  const ero = (0.5 * a + 0.25 * b + 0.09375) / 0.9375;
  const rib = (0.5 * (1 - Math.abs(2 * a - 1)) ** 2 + 0.25 * (1 - Math.abs(2 * b - 1)) ** 2 + 0.0881) / 0.9375;
  return y + bare * (120 * (ero - 0.5) + 330 * (0.47 - rib)) + 110 * (mass - 0.5) + 150 * crag * (0.8 - ao);
}

export interface MeadowMirror { data: Uint8Array; range: Float32Array; skyline: Float32Array; eyeY: number }

function mirrorRange(r: number) {
  return Math.round(255 * clamp(Math.log(r / MIRROR_NEAR) / MIRROR_DECADES, 0, 1));
}

// Ripples blend neighbouring facets, so average normals and altitude within
// each slope. Otherwise the snow line breaks into bars one column wide. Texels
// of clearly different range belong to another ridge and stay out.
function smoothMirror({ data }: MeadowMirror) {
  for (const [stride, reach] of [[4, 4], [4 * MIRROR_WIDTH, 1]] as const) {
    const from = data.slice(), end = 4 * MIRROR_WIDTH * MIRROR_ROWS;
    for (let o = 0; o < end; o += 4) {
      const range = from[o + 3]!;
      if (range === 0) continue;
      const first = stride === 4 ? o - o % (4 * MIRROR_WIDTH) : 0;
      const last = stride === 4 ? first + 4 * MIRROR_WIDTH : end;
      let nx = 0, nz = 0, band = 0, n = 0;
      for (let k = o - reach * stride; k <= o + reach * stride; k += stride) {
        if (k < first || k >= last || Math.abs(from[k + 3]! - range) > 7) continue;
        nx += from[k]!; nz += from[k + 1]!; band += from[k + 2]!; n++;
      }
      data[o] = nx / n + 0.5; data[o + 1] = nz / n + 0.5; data[o + 2] = band / n + 0.5;
    }
  }
}

// Paint standing trees over the baked slopes, farthest first.
export function paintMirrorTrees(mirror: MeadowMirror, trees: { posData: Float32Array; metaData: Float32Array; kindData: Float32Array; placed: number }) {
  const { data, range, skyline, eyeY } = mirror;
  const order: number[] = [];
  for (let i = 0; i < trees.placed; i++) if (trees.kindData[i]! > 1.5) order.push(i);
  const reach = (i: number) => length2(trees.posData[4 * i]!, trees.posData[4 * i + 2]!);
  order.sort((a, b) => reach(b) - reach(a));
  for (const i of order) {
    const x = trees.posData[4 * i]!, y = trees.posData[4 * i + 1]!, z = trees.posData[4 * i + 2]!;
    // Ripples would tear the thin trees on far crests out of their reflection.
    if (trees.kindData[i]! > 2.5 && y > 60) continue;
    const r = length2(x, z), azimuth = Math.atan2(x, -z);
    const width = trees.metaData[4 * i + 2]!, height = trees.metaData[4 * i + 3]!;
    const base = (y + eyeY) / r, top = (y + height + eyeY) / r;
    const mid = (azimuthColumn(azimuth) * 0.5 + 0.5) * MIRROR_WIDTH;
    const perCol = 2 * COLUMN_BEND * COLUMN_SCALE / MIRROR_WIDTH / Math.cos(azimuthColumn(azimuth) * COLUMN_BEND) ** 2;
    const half = width * 0.5 / r / perCol;
    // The outline goes to the skyline at full precision, apart from the rows.
    for (let c = Math.max(0, Math.ceil(mid - half - 0.5)); c <= Math.min(MIRROR_WIDTH - 1, mid + half - 0.5); c++) {
      skyline[c] = Math.max(skyline[c]!, base + (top - base) * (1 - Math.abs(c + 0.5 - mid) / half));
    }
    const v0 = Math.max(0, Math.floor(base / MIRROR_SLOPE * MIRROR_HEIGHT)), v1 = Math.min(MIRROR_ROWS - 1, top / MIRROR_SLOPE * MIRROR_HEIGHT);
    for (let v = v0; v <= v1; v++) {
      const h = clamp(((v + 0.5) / MIRROR_HEIGHT * MIRROR_SLOPE - base) / (top - base), 0, 1);
      // Drooping tiers: each widens downwards from the one above it.
      const reachCols = half * (1 - h) * (1.1 - 0.42 * ((h * 9) % 1));
      for (let c = Math.max(0, Math.round(mid - reachCols)); c <= Math.min(MIRROR_WIDTH - 1, Math.round(mid + reachCols)); c++) {
        const o = v * MIRROR_WIDTH + c;
        if (range[o]! > 0 && range[o]! < r * 0.985) continue;
        const side = clamp((c - mid) / Math.max(half, 1), -1, 1) * 0.55;
        const cs = Math.cos(azimuth), sn = Math.sin(azimuth);
        data[4 * o] = 127.5 + 127.5 * (side * cs - 0.42 * sn);
        data[4 * o + 1] = 127.5 + 127.5 * (side * sn + 0.42 * cs);
        data[4 * o + 2] = 0;
        data[4 * o + 3] = mirrorRange(r);
        range[o] = r;
      }
    }
  }
}

// Carry the crest of every column up to the top, so filtering near the skyline
// never meets an empty texel, and store that skyline as 16 bits in red, green.
export function sealMirror({ data, range, skyline }: MeadowMirror) {
  for (let c = 0; c < MIRROR_WIDTH; c++) {
    let last = -1;
    for (let v = 0; v < MIRROR_ROWS; v++) {
      const o = v * MIRROR_WIDTH + c;
      if (range[o]! > 0) last = o;
      else if (last >= 0) data.copyWithin(4 * o, 4 * last, 4 * last + 4);
    }
    const level = Math.round(65535 * clamp(skyline[c]! / MIRROR_SLOPE, 0, 1));
    data.set([level >> 8, level & 255, 0, 255], 4 * (MIRROR_ROWS * MIRROR_WIDTH + c));
  }
  // A tent filter under the bilinear one hides the texel grid on large screens.
  // The skyline row stays exact.
  const line = 4 * MIRROR_WIDTH, end = line * MIRROR_ROWS;
  for (const stride of [4, line]) {
    const from = data.slice(0, end);
    for (let k = 0; k < end; k++) {
      const before = (stride === line ? k : k % line) < stride ? k : k - stride;
      const after = (stride === line ? k + line >= end : k % line >= line - 4) ? k : k + stride;
      data[k] = (from[before]! + 2 * from[k]! + from[after]! + 2) >> 2;
    }
  }
}

export function buildMirrorTexture(gl: WebGL2RenderingContext, mirror: MeadowMirror) {
  sealMirror(mirror);
  const texture = gl.createTexture();
  const active = gl.getParameter(gl.ACTIVE_TEXTURE);
  gl.activeTexture(gl.TEXTURE0 + MIRROR_UNIT);
  gl.bindTexture(gl.TEXTURE_2D, texture);
  gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA8, MIRROR_WIDTH, MIRROR_HEIGHT, 0, gl.RGBA, gl.UNSIGNED_BYTE, mirror.data);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
  gl.bindTexture(gl.TEXTURE_2D, null);
  gl.activeTexture(active);
  return texture;
}
// The sky samplers occupy the first nine units.
export const MIRROR_UNIT = 11;

// ---------------------------------------------------------------------------
// Terrain mesh
// ---------------------------------------------------------------------------
export function buildTerrainMesh(gl: WebGL2RenderingContext, hf: Pick<AlpineHeightfield, 'H'>) {
  return runInitSync(buildTerrainMeshSteps(gl, hf));
}
// Rings follow the view: half a metre on the beach, wide under open water,
// then even steps where the slopes and summits face the camera.
function ringStep(r: number) {
  if (r < 150) return Math.max(0.5, r * 0.036);
  if (r < 1040) return Math.min(r * 0.05, 26);
  if (r < 1560) return 17;
  if (r < 3300) return r > 1800 ? 15 : 27;
  return r < 7400 ? 54 : 180;
}
export function* buildTerrainMeshSteps(gl: WebGL2RenderingContext, hf: Pick<AlpineHeightfield, 'H'>, staged = false) {
  // The host pans ±3 degrees around -Z. Cover even an ultrawide frustum
  // with a margin, with twice the density in the middle of the view.
  const NA = 448;
  const eyeY = hf.H(0, 0) + MEADOW_EYE_HEIGHT;
  const th = new Float64Array(NA + 1);
  const sn = new Float64Array(NA + 1);
  const cs = new Float64Array(NA + 1);
  for (let j = 0; j <= NA; j++) {
    th[j] = columnAzimuth((j / NA) * 2 - 1);
    sn[j] = Math.sin(th[j]!);
    cs[j] = Math.cos(th[j]!);
  }
  const radii = [1.6];
  while (radii[radii.length - 1]! < 10600) {
    const r = radii[radii.length - 1]!;
    radii.push(r + ringStep(r));
  }
  const NR = radii.length;
  const NC = NA + 1;
  const nv = NR * NC;

  const pos = new Float32Array(nv * 3);
  const hgt = new Float32Array(nv);
  for (let i = 0; i < NR; i++) {
    const r = radii[i]!;
    for (let j = 0; j < NC; j++) {
      const x = r * sn[j]!;
      const z = -r * cs[j]!;
      const h = hf.H(x, z);
      const o = i * NC + j;
      pos[o * 3] = x;
      pos[o * 3 + 1] = h;
      pos[o * 3 + 2] = z;
      hgt[o] = h;
    }
    if (i % 8 === 7 || i === NR - 1) yield 'meadow terrain heights';
  }

  const nor = new Float32Array(nv * 3);
  const ao = new Float32Array(nv);
  // Height above or below a ring of neighbours, relative to its radius.
  const hollow = (i: number, j: number, reach: number) => {
    const ia = Math.max(0, i - reach), ib = Math.min(NR - 1, i + reach);
    const ja = Math.max(0, j - reach), jb = Math.min(NA, j + reach);
    const span = Math.max(radii[ib]! - radii[ia]!, radii[i]! * (th[jb]! - th[ja]!)) * 0.5;
    const avg = (hgt[ia * NC + j]! + hgt[ib * NC + j]! + hgt[i * NC + ja]! + hgt[i * NC + jb]!) * 0.25;
    return (avg - hgt[i * NC + j]!) / Math.max(span, 0.6);
  };
  for (let i = 0; i < NR; i++) {
    const i0 = Math.max(0, i - 1), i1 = Math.min(NR - 1, i + 1);
    for (let j = 0; j < NC; j++) {
      const jm = Math.max(0, j - 1);
      const jp = Math.min(NA, j + 1);
      const o = i * NC + j;
      const a = (i * NC + jm) * 3, b = (i * NC + jp) * 3;
      const c = (i0 * NC + j) * 3, d = (i1 * NC + j) * 3;
      const tx = pos[b]! - pos[a]!, ty = pos[b + 1]! - pos[a + 1]!, tz = pos[b + 2]! - pos[a + 2]!;
      const rx = pos[d]! - pos[c]!, ry = pos[d + 1]! - pos[c + 1]!, rz = pos[d + 2]! - pos[c + 2]!;
      const nx = ty * rz - tz * ry;
      const ny = tz * rx - tx * rz;
      const nz = tx * ry - ty * rx;
      const l = Math.hypot(nx, ny, nz) || 1;
      nor[o * 3] = nx / l;
      nor[o * 3 + 1] = ny / l;
      nor[o * 3 + 2] = nz / l;
      ao[o] = clamp(0.94 - hollow(i, j, 2) * 0.85 - hollow(i, j, 7) * 0.9, 0.3, 1);
    }
    if (i % 16 === 15 || i === NR - 1) yield 'meadow terrain normals';
  }

  // Wooded crests as the eye sees them: ground that rises above everything in
  // front of it and hides what follows. Trees rooted there break the outline.
  const crests: number[] = [];
  for (let j = 0; j < NC; j++) {
    let rise = -Infinity;
    for (let i = 1; i < NR - 1 && radii[i]! < 3600; i++) {
      const o = i * NC + j, h = hgt[o]!, here = (h - eyeY) / radii[i]!;
      if (here <= rise) continue;
      rise = here;
      if (radii[i]! < 420 || (hgt[o + NC]! - eyeY) / radii[i + 1]! >= here || nor[3 * o + 1]! < 0.5) continue;
      const line = 285 + 110 * (1 - smoothstep(1500, 2100, radii[i]!));
      if (bandAltitude(pos[3 * o]!, h, pos[3 * o + 2]!, ao[o]!) < line) crests.push(pos[3 * o]!, h, pos[3 * o + 2]!);
    }
  }

  // March every mirror column outwards and fill the rows each ring reveals.
  const mirror: MeadowMirror = {
    data: new Uint8Array(MIRROR_WIDTH * MIRROR_HEIGHT * 4), range: new Float32Array(MIRROR_WIDTH * MIRROR_HEIGHT),
    skyline: new Float32Array(MIRROR_WIDTH), eyeY,
  };
  const firstRing = radii.findIndex(r => r > 60);
  for (let c = 0; c < MIRROR_WIDTH; c++) {
    const column = (c + 0.5) / MIRROR_WIDTH * NA;
    const j = Math.min(NA - 1, Math.floor(column)), f = column - j;
    let row = 0;
    for (let i = firstRing; i < NR; i++) {
      const o = i * NC + j;
      const h = lerp(hgt[o]!, hgt[o + 1]!, f);
      if (h <= 0) continue;
      const r = radii[i]!, rise = (h + eyeY) / r;
      if (rise > mirror.skyline[c]!) mirror.skyline[c] = rise;
      const top = Math.min(MIRROR_ROWS, rise / MIRROR_SLOPE * MIRROR_HEIGHT + 0.5);
      if (top < row + 1) continue;
      const x = lerp(pos[3 * o]!, pos[3 * o + 3]!, f), z = lerp(pos[3 * o + 2]!, pos[3 * o + 5]!, f);
      const nx = lerp(nor[3 * o]!, nor[3 * o + 3]!, f), nz = lerp(nor[3 * o + 2]!, nor[3 * o + 5]!, f);
      const shade = lerp(ao[o]!, ao[o + 1]!, f);
      for (; row + 1 <= top; row++) {
        // Rows between two rings lie on the slope connecting them.
        const y = Math.min(h, (row + 0.5) / MIRROR_HEIGHT * MIRROR_SLOPE * r - eyeY);
        const k = row * MIRROR_WIDTH + c;
        mirror.data[4 * k] = 127.5 + 127.5 * nx;
        mirror.data[4 * k + 1] = 127.5 + 127.5 * nz;
        mirror.data[4 * k + 2] = 255 * clamp(bandAltitude(x, y, z, shade) / MIRROR_ALTITUDE, 0, 1);
        mirror.data[4 * k + 3] = mirrorRange(r);
        mirror.range[k] = r;
      }
    }
    if (c % 128 === 127) yield 'meadow lake mirror';
  }
  smoothMirror(mirror);
  yield 'meadow lake mirror';

  const idx = new Uint32Array((NR - 1) * NA * 6);
  let k = 0;
  // Contiguous spokes permit one indexed draw for the visible wedge.
  for (let j = 0; j < NA; j++) {
    for (let i = 0; i < NR - 1; i++) {
      const a = i * NC + j, b = a + 1, c = a + NC, d = c + 1;
      // Split along the flatter diagonal, which keeps slanting aretes whole.
      if (Math.abs(hgt[a]! - hgt[d]!) < Math.abs(hgt[b]! - hgt[c]!)) {
        idx[k++] = a; idx[k++] = b; idx[k++] = d;
        idx[k++] = a; idx[k++] = d; idx[k++] = c;
      } else {
        idx[k++] = a; idx[k++] = b; idx[k++] = c;
        idx[k++] = b; idx[k++] = d; idx[k++] = c;
      }
    }
  }

  yield 'meadow terrain indices';
  return withInitGeometry(gl, staged, () => ({
    ...uploadSurface(gl, pos, nor, ao, idx),
    skyline: { sn, cs },
    crests,
    mirror,
    visibleRange(camera: SkyCameraState) {
      const { pitch, yaw } = camera;
      const half = Math.atan2(camera.tanHalfX, Math.cos(pitch) - Math.abs(Math.sin(pitch)) * camera.tanHalfY);
      const first = clamp(Math.floor((azimuthColumn(yaw - half) * 0.5 + 0.5) * NA) - 1, 0, NA);
      const last = clamp(Math.ceil((azimuthColumn(yaw + half) * 0.5 + 0.5) * NA) + 1, first, NA);
      const stride = (NR - 1) * 6;
      return { count: (last - first) * stride, offset: first * stride * Uint32Array.BYTES_PER_ELEMENT };
    },
  }));
}

function uploadSurface(gl: WebGL2RenderingContext, pos: Float32Array, nor: Float32Array, ao: Float32Array, idx: Uint32Array) {
  const vao = gl.createVertexArray();
  gl.bindVertexArray(vao);
  const attribute = (index: number, size: number, data: Float32Array) => {
    const buffer = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, buffer);
    gl.bufferData(gl.ARRAY_BUFFER, data, gl.STATIC_DRAW);
    gl.enableVertexAttribArray(index);
    gl.vertexAttribPointer(index, size, gl.FLOAT, false, 0, 0);
    return buffer;
  };
  const buffers = [attribute(0, 3, pos), attribute(1, 3, nor), attribute(2, 1, ao)];
  const ibo = gl.createBuffer();
  gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, ibo);
  gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, idx, gl.STATIC_DRAW);
  gl.bindVertexArray(null);
  return { vao, count: idx.length, buffers: [...buffers, ibo] };
}

// ---------------------------------------------------------------------------
// Beach stones
// ---------------------------------------------------------------------------
export const STONE_COUNT = 1900;

// Rounded cobbles share the terrain layout and program. The occlusion channel
// carries 2 * tone, so a value of two or more marks a stone.
export function buildShoreStones(gl: WebGL2RenderingContext, hf: AlpineHeightfield, count = STONE_COUNT) {
  const rng = mulberry32(7717);
  const pos: number[] = [], nor: number[] = [], ao: number[] = [], idx: number[] = [];
  const cell = 0.5, grid = new Map<number, { x: number; z: number; r: number }[]>();
  const key = (i: number, j: number) => (i + 512) * 4096 + j + 512;
  let placed = 0;
  for (let attempt = 0; attempt < count * 26 && placed < count; attempt++) {
    // Large cobbles first; smaller ones settle into the gaps they leave.
    const size = lerp(0.215, 0.052, Math.pow(placed / count, 0.42)) * (0.80 + 0.4 * rng());
    const z = -4 - 23 * Math.pow(rng(), 1.5);
    const x = (rng() * 2 - 1) * (2.4 + 0.92 * -z);
    const d = hf.shoreDistance(x, z);
    if (d < -5.5 || d < -1 && rng() < 0.30 - 0.11 * d) continue;
    const gi = Math.floor(x / cell), gj = Math.floor(z / cell);
    let clear = true;
    for (let i = gi - 1; clear && i <= gi + 1; i++) for (let j = gj - 1; j <= gj + 1; j++) {
      if (grid.get(key(i, j))?.some(s => length2(s.x - x, s.z - z) < (s.r + size) * 0.80)) { clear = false; break; }
    }
    if (!clear) continue;
    const bucket = grid.get(key(gi, gj));
    if (bucket) bucket.push({ x, z, r: size }); else grid.set(key(gi, gj), [{ x, z, r: size }]);
    placed++;

    const near = length2(x, z) < 6 + 26 * size;
    const segs = near ? 11 : 7, rings = near ? [0.62, 1.12, 1.66] : [0.80, 1.62];
    const long = size * (1.02 + 0.34 * rng()), wide = size * (0.80 + 0.16 * rng()), tall = size * (0.50 + 0.26 * rng());
    const yaw = rng() * TAU, cy = Math.cos(yaw), sy = Math.sin(yaw), tone = 2 * Math.floor(rng() * 61 + 1);
    const lean = (rng() - 0.5) * 0.36, bump = rng() * TAU;
    const ground = hf.normalAt(x, z, 0.3), y0 = hf.H(x, z) + tall * 0.18;
    const base = pos.length / 3;
    const vertex = (polar: number, turn: number) => {
      // A low lobe breaks the perfect ellipsoid without creasing it.
      const lobe = 1 + 0.09 * Math.sin(2 * turn + bump) * Math.sin(polar) + 0.05 * Math.sin(3 * turn - bump);
      const u = Math.sin(polar) * Math.cos(turn), w = Math.sin(polar) * Math.sin(turn), v = Math.cos(polar);
      const lx = u * long * lobe, lz = w * wide * lobe, ly = v * tall + lean * lx * 0.5;
      const px = lx * cy - lz * sy, pz = lx * sy + lz * cy;
      pos.push(x + px, y0 + ly - (ground[0] * px + ground[2] * pz) / ground[1], z + pz);
      const nx = u / long, nz = w / wide, ny = v / tall;
      const l = Math.hypot(nx, ny, nz);
      nor.push((nx * cy - nz * sy) / l, ny / l, (nx * sy + nz * cy) / l);
      ao.push(tone + lerp(0.97, 0.26, smoothstep(0.72, 1.62, polar)));
    };
    vertex(0, 0);
    for (const ring of rings) for (let s = 0; s < segs; s++) vertex(ring, (s / segs) * TAU);
    for (let s = 0; s < segs; s++) {
      const t = (s + 1) % segs;
      idx.push(base, base + 1 + t, base + 1 + s);
      for (let q = 1; q < rings.length; q++) {
        const a = base + 1 + (q - 1) * segs, b = a + segs;
        idx.push(a + s, a + t, b + s, a + t, b + t, b + s);
      }
    }
  }
  return { ...uploadSurface(gl, new Float32Array(pos), new Float32Array(nor), new Float32Array(ao), new Uint32Array(idx)), placed };
}

// Keep both bends on the lead blade and seedheads. A single bend on each
// shorter leaf brings the clump down to eleven triangles.
export function buildBladeTemplate(gl: WebGL2RenderingContext, bladeCount: number) {
  const verts = [];
  const subs = [];
  const indices = [];
  const tall = [[0, 0], [0.34, 0.08], [0.68, 0.24]] as const;
  const short = [[0, 0], [0.58, 0.18]] as const;
  const subAngles = bladeCount === 3 ? [0.0, 1.05, 2.15] : [0.0];
  const subHeights = bladeCount === 3 ? [1.0, 0.86, 0.72] : [1.0];
  const subOffsets = bladeCount === 3 ? [-0.6, 0.55, 0.05] : [0.0];
  const bendSigns = bladeCount === 3 ? [1.0, -0.82, 0.65] : [1.0];

  for (let b = 0; b < bladeCount; b++) {
    const baseV = verts.length / 4;
    const subYaw = subAngles[b]!;
    const subH = subHeights[b]!;
    const subOff = subOffsets[b]!;
    const bendSign = bendSigns[b]!;
    for (const [height, bend] of b === 0 ? tall : short) {
      const i = verts.length / 4;
      // Width depends only on the template row. Bake the taper once.
      const plume = 1.5 * Math.sin(clamp((height - 0.62) / 0.38, 0, 1) * Math.PI);
      const taper = bladeCount === 1
        ? lerp(1 - 0.65 * height, plume, smoothstep(0.62, 0.72, height))
        : (1 - height) ** 0.74;
      verts.push(-0.5 * taper, height, bend * bendSign, subYaw, 0.5 * taper, height, bend * bendSign, subYaw);
      subs.push(subH, subOff, subH, subOff);
      if (i > baseV) indices.push(i - 2, i - 1, i, i - 1, i + 1, i);
    }
    const tip = verts.length / 4;
    verts.push(0, 1, 0.44 * bendSign, subYaw);
    subs.push(subH, subOff);
    indices.push(tip - 2, tip - 1, tip);
  }

  const vboVert = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboVert);
  gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(verts), gl.STATIC_DRAW);

  const vboSub = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboSub);
  gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(subs), gl.STATIC_DRAW);

  const ibo = gl.createBuffer();
  gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, ibo);
  gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, new Uint16Array(indices), gl.STATIC_DRAW);

  return { vboVert, vboSub, ibo, indexCount: indices.length };
}

export function buildGrassInstances(gl: WebGL2RenderingContext, hf: AlpineHeightfield, totalCount: number, mainTpl: BladeTemplate, accentTpl: BladeTemplate) {
  const accentCount = Math.max(120, Math.round(totalCount * 0.05));
  const mainCount = totalCount - accentCount;
  const rng = mulberry32(8191);
  const patches = createNoise2D(3371);

  function fillBatch(count: number) {
    const posData = new Float32Array(count * 4);
    const metaData = new Float32Array(count * 4);

    let placed = 0;
    // Stratify front to back for early depth rejection. Each stratum searches
    // the view first, then the bank beyond its edge, for ground above the beach.
    for (let i = 0; i < count; ++i) {
      const uR = (i + rng()) / count;
      const r = 5.6 + 102.4 * uR / (1 + 9 * (1 - uR));
      for (let tries = 0; tries < 12; tries++) {
        const az = (rng() * 2 - 1) * (tries < 6 ? 47 : 88) * DEG;
        const x = r * Math.sin(az);
        const z = -r * Math.cos(az);
        const patch = fbm2D(patches, x * 0.55, z * 0.55, 2);
        const d = hf.shoreDistance(x, z);
        if (d < 2.5 - 1.9 * patch) continue;
        const y = hf.H(x, z);
        const n = hf.normalAt(x, z, 0.5);
        if (n[1]! < 0.70) continue;

        const seed = rng();
        const yaw = rng() * TAU;
        const hScale = (0.24 + rng() * 0.30) * (0.72 + 0.5 * smoothstep(1.6, 5.5, d)) * (1 + 0.30 * smoothstep(13, 42, r));
        const o = placed * 4;
        posData[o] = x;
        posData[o + 1] = y;
        posData[o + 2] = z;
        posData[o + 3] = seed;
        metaData[o] = n[0]!;
        metaData[o + 1] = n[2]!;
        metaData[o + 2] = yaw;
        metaData[o + 3] = hScale;
        placed++;
        break;
      }
    }
    return { posData, metaData, count: placed };
  }

  function makeInstVao(tpl: BladeTemplate, batch: { posData: Float32Array; metaData: Float32Array; count: number }) {
    const vao = gl.createVertexArray();
    gl.bindVertexArray(vao);
    gl.bindBuffer(gl.ARRAY_BUFFER, tpl.vboVert);
    gl.enableVertexAttribArray(0);
    gl.vertexAttribPointer(0, 4, gl.FLOAT, false, 0, 0);
    gl.bindBuffer(gl.ARRAY_BUFFER, tpl.vboSub);
    gl.enableVertexAttribArray(1);
    gl.vertexAttribPointer(1, 2, gl.FLOAT, false, 0, 0);

    const vboPos = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, vboPos);
    gl.bufferData(gl.ARRAY_BUFFER, batch.posData, gl.STATIC_DRAW);
    gl.enableVertexAttribArray(2);
    gl.vertexAttribPointer(2, 4, gl.FLOAT, false, 0, 0);
    gl.vertexAttribDivisor(2, 1);

    const vboMeta = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, vboMeta);
    gl.bufferData(gl.ARRAY_BUFFER, batch.metaData, gl.STATIC_DRAW);
    gl.enableVertexAttribArray(3);
    gl.vertexAttribPointer(3, 4, gl.FLOAT, false, 0, 0);
    gl.vertexAttribDivisor(3, 1);

    gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, tpl.ibo);
    gl.bindVertexArray(null);
    return { vao, count: batch.count, indexCount: tpl.indexCount, buffers: [vboPos, vboMeta] };
  }

  const mainBatch = fillBatch(mainCount);
  const accentBatch = fillBatch(accentCount);
  return {
    main: makeInstVao(mainTpl, mainBatch),
    accent: makeInstVao(accentTpl, accentBatch),
    totalInstances: mainBatch.count + accentBatch.count,
  };
}

// Builds 100% opaque organic mounded 6-peak grass-tuft cluster ribbon (18 triangles, zero discard).
// Ends taper softly to zero height with deep serrated valleys so instances look like lush meadow hummocks, NEVER boxy bars!
export function buildMeadowRibbonTemplate(gl: WebGL2RenderingContext) {
  const segs = 6;
  const verts = [];
  const indices = [];
  const peakRaw = [0.67, 0.95, 0.84, 1.08, 0.89, 0.62];
  const valleyRaw = [0.00, 0.18, 0.24, 0.30, 0.22, 0.18, 0.00];

  // Bottom row (indices 0..segs)
  for (let i = 0; i <= segs; i++) {
    const u = i / segs;
    const x = u - 0.5;
    const arch = (1 - 4 * x * x) * 0.24;
    verts.push(x, 0.0, arch, u);
  }
  // Mid deeply-serrated valley row with soft dome taper to 0 at left/right edges
  for (let i = 0; i <= segs; i++) {
    const u = i / segs;
    const x = u - 0.5;
    const env = Math.sin(u * Math.PI);
    const arch = (1 - 4 * x * x) * 0.30;
    verts.push(x, valleyRaw[i]! * Math.pow(env, 0.45), arch, u);
  }
  // Irregular pointed grass-blade cluster peaks rising from the mounded crown
  const peakBase = 2 * (segs + 1);
  for (let i = 0; i < segs; i++) {
    const u = (i + 0.5 + (i % 2 === 0 ? -0.10 : 0.10)) / segs;
    const x = u - 0.5;
    const env = Math.pow(Math.sin(u * Math.PI), 0.35);
    const arch = (1 - 4 * x * x) * 0.40;
    verts.push(x, peakRaw[i]! * env, arch, u);
  }

  for (let i = 0; i < segs; i++) {
    const b0 = i, b1 = i + 1;
    const m0 = segs + 1 + i, m1 = segs + 1 + i + 1;
    const p = peakBase + i;
    indices.push(b0, b1, m0, b1, m1, m0);
    indices.push(m0, m1, p);
  }

  const vboVert = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboVert);
  gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(verts), gl.STATIC_DRAW);

  const ibo = gl.createBuffer();
  gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, ibo);
  gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, new Uint16Array(indices), gl.STATIC_DRAW);

  return { vboVert, ibo, indexCount: indices.length };
}

// A spruce is a stack of drooping tiers, two triangles each. The lower skirts
// stand nearer to the camera, so every tier overlaps the crown below it.
// aVert.w carries the tier index plus 0.9 at the branch tips.
export function buildSpruceTemplate(gl: WebGL2RenderingContext, tiers = 11) {
  const verts: number[] = [], indices: number[] = [];
  const rng = mulberry32(611);
  for (let i = 0; i < tiers; i++) {
    const t = i / tiers, gap = 1 / tiers;
    const y = 0.035 + 0.93 * Math.pow(t, 0.94);
    const w = 0.5 * Math.pow(1 - t, 0.82) + 0.018;
    const b = verts.length / 4;
    const droop = gap * (0.30 + 0.25 * rng());
    verts.push(
      0, Math.min(1, y + gap * (i === tiers - 1 ? 1.35 : 2.1)), 0.02, i,
      -w * (0.86 + 0.28 * rng()), y - droop * rng(), 0.10 * w, i + 0.9,
      (rng() - 0.5) * 0.3 * w, y + gap * 0.24, 0.62 * w, i + 0.36,
      w * (0.86 + 0.28 * rng()), y - droop * rng(), 0.10 * w, i + 0.9,
    );
    indices.push(b, b + 1, b + 2, b, b + 2, b + 3);
  }
  return uploadTemplate(gl, verts, indices);
}

function uploadTemplate(gl: WebGL2RenderingContext, verts: number[], indices: number[]) {
  const vboVert = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboVert);
  gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(verts), gl.STATIC_DRAW);
  const ibo = gl.createBuffer();
  gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, ibo);
  gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, new Uint16Array(indices), gl.STATIC_DRAW);
  return { vboVert, ibo, indexCount: indices.length };
}

export type RibbonTemplate = ReturnType<typeof uploadTemplate>;

// Mean height of a full crown at a range, the same law as canopyRows.
const canopyHeight = (r: number) => 0.52 * Math.cbrt(r) * 2.2;

// Places everything that stands along the shore. Instances are sorted into
// tufts and reeds (kinds 0 and 1), spruces (2) and distant conifers (3), so
// three draws share one set of buffers. TERRAIN_FS draws the forest on the
// slopes, so distant trees stand only where they show an outline: along the
// waterline and on the crests, given as x, y, z triples.
export function buildRibbonInstances(gl: WebGL2RenderingContext, hf: AlpineHeightfield, totalCount: number, tpl: RibbonTemplate, spruceTpl: RibbonTemplate, coniferTpl: RibbonTemplate, crests: ArrayLike<number> = []) {
  const rng = mulberry32(4391);
  const patches = createNoise2D(2903);
  const posData = new Float32Array(totalCount * 4);
  const metaData = new Float32Array(totalCount * 4);
  const kindData = new Float32Array(totalCount);
  let placed = 0;

  function place(kind: number, x: number, z: number, y: number, n: Vec3, width: number, height: number) {
    const o = placed * 4;
    posData[o] = x; posData[o + 1] = y; posData[o + 2] = z; posData[o + 3] = rng();
    metaData[o] = n[0]; metaData[o + 1] = n[2]; metaData[o + 2] = width; metaData[o + 3] = height;
    kindData[placed++] = kind;
  }
  // Walk a stretch of the shoreline and step inland from it. The control
  // points spread out with distance, which keeps the density even on screen.
  const { shore } = hf;
  function bank(from: number, to: number, inland: () => number) {
    const s = (from + (to - from) * rng()) * 3, i = Math.floor(s) * 2, j = (i + 2) % shore.length;
    const ax = shore[i]!, az = shore[i + 1]!, dx = shore[j]! - ax, dz = shore[j + 1]! - az;
    const l = Math.hypot(dx, dz), t = s - Math.floor(s), off = inland();
    return [ax + dx * t + dz / l * off, az + dz * t - dx / l * off] as const;
  }
  function fill(target: number, tries: number, next: () => boolean) {
    for (let done = 0, i = 0; done < target && i < target * tries; i++) if (next()) done++;
    return placed;
  }

  // Low tufts carry the grassy bank down to the waterline.
  fill(Math.floor(totalCount * 0.13), 12, () => {
    const [x, z] = bank(3.4, 11, () => 0.5 + 34 * Math.pow(rng(), 1.7));
    const r = Math.hypot(x, z), d = hf.shoreDistance(x, z);
    if (r < 40 || d < 0.4) return false;
    const n = hf.normalAt(x, z, 0.8);
    if (n[1] < 0.6) return false;
    const far = smoothstep(60, 700, r);
    place(0, x, z, hf.H(x, z), n, lerp(1.6, 9, far) * (0.76 + rng() * 0.52), lerp(0.5, 2.6, far) * (0.7 + rng() * 0.6));
    return true;
  });
  // Reeds and sedge stand in the sheltered coves.
  fill(Math.floor(totalCount * 0.07), 30, () => {
    const [x, z] = bank(3, 8.4, () => -2.4 + 5 * rng());
    if (fbm2D(patches, x * 0.03, z * 0.03, 2) < -0.12) return false;
    const y = hf.H(x, z);
    if (y < -0.55 || y > 1.1) return false;
    place(1, x, z, y, hf.normalAt(x, z, 0.8), 1.7 + rng() * 2, 1.1 + rng() * 1.1);
    return true;
  });
  const tufts = placed;

  // Trees gather in stands of different age. Old stands reach the water, young
  // ones keep back from it, and between them the bank lies open.
  const conifer = (kind: number, from: number, to: number, depth: number) => () => {
    const [x, z] = bank(from, to, () => 3 + depth * Math.pow(rng(), 1.7));
    const r = Math.hypot(x, z);
    if (r < 84) return false;
    const far = smoothstep(260, 1100, r), scale = lerp(0.013, 0.0075, far);
    const stand = fbm2D(patches, x * scale, z * scale, 2), clump = fbm2D(patches, x * 0.047 + 7, z * 0.047, 2);
    const d = hf.shoreDistance(x, z), age = stand + 0.45 * clump;
    if (age < -0.22 || d < 3 + 26 * smoothstep(0.12, -0.24, age)) return false;
    const y = hf.H(x, z), n = hf.normalAt(x, z, lerp(1.4, 9, far));
    if (y > 150 || n[1] < 0.6) return false;
    // Saplings line the edge, full crowns stand behind them, and a few old
    // trees rise above the rest.
    const full = lerp(25, canopyHeight(r), far);
    const height = full * lerp(0.42, 1, smoothstep(-0.16, 0.24, age)) * lerp(0.5, 1, smoothstep(2, 24, d))
      * (0.60 + 0.55 * rng()) * (rng() < 0.07 ? 1.42 : 1);
    place(kind, x, z, y, n, height * lerp(0.25, 0.43, rng()), height);
    return true;
  };
  fill(Math.floor(totalCount * 0.21), 24, conifer(2, 4.6, 9.4, 95));
  const spruces = placed - tufts;

  // Every visible crest carries the forest across its outline.
  const points = Math.floor(crests.length / 3), share = (totalCount - placed) * 0.95 / points;
  for (let i = 0; i < points; i++) {
    const x0 = crests[3 * i]!, z0 = crests[3 * i + 2]!, turn = (rng() - 0.5) * 0.0075;
    const x = x0 - z0 * turn, z = z0 + x0 * turn, r = Math.hypot(x, z), y = Math.min(crests[3 * i + 1]!, hf.H(x, z));
    const stand = fbm2D(patches, x * 0.0075, z * 0.0075, 2) + 0.6 * fbm2D(patches, x * 0.031 + 5, z * 0.031, 2);
    if (rng() > 1.5 * share * smoothstep(-0.10, 0.36, stand) || hf.shoreDistance(x, z) < 30) continue;
    const n = hf.normalAt(x, z, 9);
    const height = canopyHeight(r) * lerp(0.32, 1.15, rng() * smoothstep(-0.4, 0.2, stand)) * (1 - 0.55 * smoothstep(170, 330, y));
    place(3, x, z, y, n, height * lerp(0.27, 0.42, rng()), height);
  }
  fill(Math.floor((totalCount - placed) * 0.62), 24, conifer(3, 9, 19.4, 46));
  fill(totalCount - placed, 24, conifer(3, 9, 19.4, 190));

  const upload = (data: Float32Array) => {
    const buffer = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, buffer);
    gl.bufferData(gl.ARRAY_BUFFER, data, gl.STATIC_DRAW);
    return buffer;
  };
  const vboPos = upload(posData.subarray(0, placed * 4));
  const vboMeta = upload(metaData.subarray(0, placed * 4));
  const vboKind = upload(kindData.subarray(0, placed));
  function batch(template: RibbonTemplate, first: number, count: number) {
    const vao = gl.createVertexArray();
    gl.bindVertexArray(vao);
    gl.bindBuffer(gl.ARRAY_BUFFER, template.vboVert);
    gl.enableVertexAttribArray(0);
    gl.vertexAttribPointer(0, 4, gl.FLOAT, false, 0, 0);
    for (const [index, size, buffer] of [[1, 4, vboPos], [2, 4, vboMeta], [3, 1, vboKind]] as const) {
      gl.bindBuffer(gl.ARRAY_BUFFER, buffer);
      gl.enableVertexAttribArray(index);
      gl.vertexAttribPointer(index, size, gl.FLOAT, false, 0, first * size * Float32Array.BYTES_PER_ELEMENT);
      gl.vertexAttribDivisor(index, 1);
    }
    gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, template.ibo);
    gl.bindVertexArray(null);
    return { vao, count, indexCount: template.indexCount };
  }
  return {
    batches: [batch(tpl, 0, tufts), batch(spruceTpl, tufts, spruces), batch(coniferTpl, tufts + spruces, placed - tufts - spruces)],
    count: placed, buffers: [vboPos, vboMeta, vboKind],
    placement: { posData, metaData, kindData, placed },
  };
}

// Radial strips out to the far shore. Depth testing against the terrain cuts
// out the shoreline.
export function buildLakeMesh(gl: WebGL2RenderingContext) {
  const columns = 48, rings = [1.8, 24, 1750];
  const pos: number[] = [], idx: number[] = [];
  for (let j = 0; j <= columns; j++) {
    const azimuth = MEADOW_EXTENT * ((j / columns) * 2 - 1);
    for (const r of rings) pos.push(r * Math.sin(azimuth), -r * Math.cos(azimuth));
    if (j === columns) break;
    for (let i = 0; i < rings.length - 1; i++) {
      const a = j * rings.length + i, b = a + rings.length;
      idx.push(a, b, a + 1, b, b + 1, a + 1);
    }
  }
  const vao = gl.createVertexArray();
  gl.bindVertexArray(vao);
  const vbo = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vbo);
  gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(pos), gl.STATIC_DRAW);
  gl.enableVertexAttribArray(0);
  gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 0, 0);
  const ibo = gl.createBuffer();
  gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, ibo);
  gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, new Uint16Array(idx), gl.STATIC_DRAW);
  gl.bindVertexArray(null);
  return { vao, count: idx.length, buffers: [vbo, ibo] };
}

export function buildBirdFlock(gl: WebGL2RenderingContext, count = 28) {
  const verts = new Float32Array([
    0.0, 0.0, 0.34,   -0.52, 0.04, 0.06,   0.0, 0.0, -0.22,
    -0.52, 0.04, 0.06, -1.0, 0.0, -0.18,   -0.46, 0.0, -0.14,
    0.0, 0.0, 0.34,    0.0, 0.0, -0.22,     0.52, 0.04, 0.06,
    0.52, 0.04, 0.06,  0.46, 0.0, -0.14,    1.0, 0.0, -0.18,
  ]);
  const rng = mulberry32(2026);
  const orbitData = new Float32Array(count * 4);
  const paramData = new Float32Array(count * 4);
  for (let i = 0; i < count; i++) {
    const cluster = i < count * 0.6 ? 0 : 1;
    const cx = cluster === 0 ? -55 + (rng() - 0.5) * 140 : 145 + (rng() - 0.5) * 150;
    const cz = cluster === 0 ? -420 + (rng() - 0.5) * 160 : -580 + (rng() - 0.5) * 180;
    const alt = 58 + rng() * 72;
    const rad = 52 + rng() * 95;
    orbitData.set([cx, alt, cz, rad], i * 4);
    const speed = (0.09 + rng() * 0.07) * (cluster === 0 ? 1 : -1);
    const phase = rng() * TAU;
    const flapRate = 6.2 + rng() * 3.4;
    const scale = 1.45 + rng() * 1.15;
    paramData.set([speed, phase, flapRate, scale], i * 4);
  }

  const vao = gl.createVertexArray();
  gl.bindVertexArray(vao);
  const vboMesh = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboMesh);
  gl.bufferData(gl.ARRAY_BUFFER, verts, gl.STATIC_DRAW);
  gl.enableVertexAttribArray(0);
  gl.vertexAttribPointer(0, 3, gl.FLOAT, false, 0, 0);

  const vboOrbit = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboOrbit);
  gl.bufferData(gl.ARRAY_BUFFER, orbitData, gl.STATIC_DRAW);
  gl.enableVertexAttribArray(1);
  gl.vertexAttribPointer(1, 4, gl.FLOAT, false, 0, 0);
  gl.vertexAttribDivisor(1, 1);

  const vboParam = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboParam);
  gl.bufferData(gl.ARRAY_BUFFER, paramData, gl.STATIC_DRAW);
  gl.enableVertexAttribArray(2);
  gl.vertexAttribPointer(2, 4, gl.FLOAT, false, 0, 0);
  gl.vertexAttribDivisor(2, 1);
  gl.bindVertexArray(null);

  return { vao, vertCount: 12, instanceCount: count, buffers: [vboMesh, vboOrbit, vboParam] };
}

// ---------------------------------------------------------------------------
// createMeadowGround(gl, options)
// ---------------------------------------------------------------------------

export type AlpineHeightfield = ReturnType<typeof createAlpineHeightfield>;
export type BladeTemplate = ReturnType<typeof buildBladeTemplate>;
