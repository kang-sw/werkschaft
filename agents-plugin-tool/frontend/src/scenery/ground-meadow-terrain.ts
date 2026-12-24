import { runInitSync, withInitGeometry } from './init-tasks.ts';
import { DEG, TAU, clamp, lerp, smoothstep, smax, createNoise2D, fbm2D, ridged2D } from './math-utils.ts';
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
export const length2 = (x: number, y: number) => Math.sqrt(x * x + y * y);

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

export function uploadSurface(gl: WebGL2RenderingContext, pos: Float32Array, nor: Float32Array, ao: Float32Array, idx: Uint32Array) {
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
// createMeadowGround(gl, options)
// ---------------------------------------------------------------------------

export type AlpineHeightfield = ReturnType<typeof createAlpineHeightfield>;

export {
  STONE_COUNT,
  buildShoreStones,
  buildBladeTemplate,
  buildGrassInstances,
  buildMeadowRibbonTemplate,
  buildSpruceTemplate,
  buildRibbonInstances,
  buildLakeMesh,
  buildBirdFlock,
} from './ground-meadow-flora.ts';
export type { BladeTemplate, RibbonTemplate } from './ground-meadow-flora.ts';
