import { runInitSync, withInitGeometry } from './init-tasks.ts';
import { DEG, TAU, clamp, lerp, smoothstep, smax, mulberry32, createNoise2D, fbm2D, ridged2D } from './math-utils.ts';
import type { SkyCameraState, Vec3 } from './types.ts';
export const MEADOW_EYE_HEIGHT = 2.18;
export const GRASS_COUNTS = Object.freeze({
  lite: 12000,
  balanced: 14200,
  high: 40000,
});

export const RIBBON_COUNTS = Object.freeze({
  lite: 4000,
  balanced: 4600,
  high: 8800,
});

// ---------------------------------------------------------------------------
// Analytic Alpine Heightfield & Organic Glacial Lake Basin
// ---------------------------------------------------------------------------
const LAKE_ZC = -520;
const LAKE_HL = 290;
const LAKE_DEPTH = 34;

function mkPoly(pts: [number, number][]) {
  const segs = [];
  let L = 0;
  for (let i = 0; i < pts.length - 1; i++) {
    const [ax, az] = pts[i]!;
    const [bx, bz] = pts[i + 1]!;
    const dx = bx - ax, dz = bz - az;
    const l = Math.hypot(dx, dz);
    segs.push({ ax, az, dx, dz, l, l2: l * l, L0: L });
    L += l;
  }
  return { segs, L };
}

function polyQuery(poly: ReturnType<typeof mkPoly>, x: number, z: number, out: { d: number; t: number }) {
  let best = Infinity, bt = 0;
  for (let i = 0; i < poly.segs.length; i++) {
    const s = poly.segs[i]!;
    const px = x - s.ax, pz = z - s.az;
    let h = (px * s.dx + pz * s.dz) / s.l2;
    if (h < 0) h = 0; else if (h > 1) h = 1;
    const ex = px - s.dx * h, ez = pz - s.dz * h;
    const d2 = ex * ex + ez * ez;
    if (d2 < best) { best = d2; bt = (s.L0 + h * s.l) / poly.L; }
  }
  out.d = Math.sqrt(best);
  out.t = bt;
  return out;
}

function terrace(h: number, step: number, k: number) {
  const f = h / step;
  const i = Math.floor(f);
  return lerp(h, (i + smoothstep(0.55, 1, f - i)) * step, k);
}

// Mountain spine polylines proportioned so towering clouds soar majestically above jagged peaks.
const RANGE_MAIN: [number, number][] = [
  [-6200, -2400], [-4200, -3200], [-2500, -3650], [-1050, -3950],
  [120, -4250], [1350, -3850], [2700, -3400], [4400, -2850], [6400, -2100],
];
const RANGE_BACK: [number, number][] = [
  [-5600, -5600], [-2900, -6400], [-520, -6850], [560, -7050],
  [2300, -6400], [4500, -5550], [6500, -4700],
];
// Gentle forested valley shoulders set well back from the near shore (zero sharp shoreline cliffs).
const FLANK_WEST: [number, number][] = [[-1380, -340], [-1120, -980], [-1380, -1850], [-1950, -2750]];
const FLANK_EAST: [number, number][] = [[1340, -360], [1080, -1020], [1360, -1900], [1980, -2800]];

export function createAlpineHeightfield() {
  const nz1 = createNoise2D(4127);
  const nz2 = createNoise2D(911);
  const nz3 = createNoise2D(5303);
  const mainPoly = mkPoly(RANGE_MAIN);
  const backPoly = mkPoly(RANGE_BACK);
  const westPoly = mkPoly(FLANK_WEST);
  const eastPoly = mkPoly(FLANK_EAST);
  const rp = mulberry32(47);
  const peakK = Array.from({ length: 14 }, () => 0.72 + rp() * 0.44);
  const q = { d: 0, t: 0 };

  const lakeCx = (z: number) => -28 + 72 * Math.sin(z * 0.0046) + 28 * Math.cos(z * 0.0092 + 0.7);
  const lakeHw = (z: number) => 245 + 95 * smoothstep(-230, -520, z) - 55 * smoothstep(-640, -840, z)
    + 24 * Math.sin(z * 0.013 + 1.1);

  function lakeS(x: number, z: number) {
    const hw = lakeHw(z);
    const dx = (x - lakeCx(z)) / hw;
    const dz = (z - LAKE_ZC) / LAKE_HL;
    const base = Math.pow(Math.pow(Math.abs(dx), 2.4) + Math.pow(Math.abs(dz), 2.4), 1 / 2.4);
    // Subtle organic shoreline coves (mirrored identically in GLSL lakeS).
    const cove = 0.036 * Math.sin(x * 0.014 + z * 0.011) + 0.022 * Math.cos(x * 0.027 - z * 0.019);
    return base + cove;
  }

  function H(x: number, z: number) {
    const hw = lakeHw(z);
    const s = lakeS(x, z);
    const dx = Math.abs(x - lakeCx(z)) / hw;
    const dz = Math.abs(z - LAKE_ZC) / LAKE_HL;
    const a = Math.pow(dx, 2.4), b = Math.pow(dz, 2.4);

    let h = 0;
    let detailFade = 1;
    if (s < 1) {
      h = -LAKE_DEPTH * (1 - s * s);
      detailFade = 0.06;
    } else {
      const wz = b / (a + b + 1e-6);
      const dd = (s - 1) * (hw * (1 - wz) + LAKE_HL * wz);
      const frontMask = smoothstep(-360, -130, z) * (1 - smoothstep(220, 760, Math.abs(x)));
      // Keep the middle slope visible over the near grass. Easing both
      // ends of this grade hides most of the meadow behind the first rise.
      const slope = 1 - smax(1 - dd / 225, 0, 0.035);
      const grade = lerp(Math.pow(smoothstep(0, 225, dd), 1.42),
        slope * (1 + 0.16 * (1 - slope)), frontMask * smoothstep(18, 76, dd));
      const meadowRise = 2.4 * smoothstep(0, 18, dd)
        + 23.0 * grade * (0.42 + 0.58 * frontMask)
        + 64 * (1 - Math.exp(-Math.max(dd - 190, 0) / 680)) * (1 - 0.72 * frontMask);
      // Organic rolling alpine hillocks so the meadow crest curves gracefully left-to-right (never a ruler line).
      const shoulder = (1.6 * Math.sin(x * 0.024 - 0.5) + 0.9 * Math.cos(x * 0.052 + z * 0.018))
        * smoothstep(4, 34, Math.hypot(x, z)) * frontMask;
      const roll = (fbm2D(nz2, x * 0.0085 + 1.4, z * 0.0085 - 0.8, 3) * 2.2
        + fbm2D(nz3, x * 0.028, z * 0.028, 2) * 0.45) * smoothstep(8, 52, dd);
      h = meadowRise + roll + shoulder;
      const camSpot = Math.exp(-(x * x / (44 * 44) + (z + 1) * (z + 1) / (36 * 36)));
      h += camSpot * 1.6;
      detailFade = 0.1 + 0.9 * smoothstep(0, 36, dd);
    }

    const land = smoothstep(1.04, 1.55, s);

    // Gently sweeping forested valley flanks (fade blend to 0 before q.d cutoff so smax never creates a cliff step).
    polyQuery(westPoly, x, z, q);
    if (q.d < 1100) {
      const m = 1 - q.d / 1100;
      const w = land * smoothstep(0, 0.22, m);
      if (w > 0) {
        const rd = ridged2D(nz2, x * 0.0016 + 2.3, z * 0.0016 - 1.7, 5);
        const mh = (290 + 185 * smoothstep(0.1, 0.9, q.t)) * Math.pow(m, 1.85) * (0.64 + 0.48 * rd);
        h = lerp(h, smax(h, mh, 75), w);
      }
    }
    polyQuery(eastPoly, x, z, q);
    if (q.d < 1100) {
      const m = 1 - q.d / 1100;
      const w = land * smoothstep(0, 0.22, m);
      if (w > 0) {
        const rd = ridged2D(nz2, x * 0.0016 - 3.1, z * 0.0016 + 2.4, 5);
        const mh = (275 + 200 * smoothstep(0.1, 0.9, q.t)) * Math.pow(m, 1.85) * (0.64 + 0.48 * rd);
        h = lerp(h, smax(h, mh, 75), w);
      }
    }

    // Main jagged ridged-multifractal alpine massif (leaves generous open sky above peaks for clouds).
    polyQuery(mainPoly, x, z, q);
    if (q.d < 2450) {
      const m = 1 - q.d / 2450;
      const w = land * smoothstep(0, 0.16, m);
      if (w > 0) {
        const u = q.t * 12;
        const k = Math.min(13, Math.floor(u));
        const tri = 1 - Math.abs(2 * (u - Math.floor(u)) - 1);
        const colDip = 1 - 0.36 * Math.exp(-Math.pow((q.t - 0.50) / 0.12, 2));
        const crest = (470 + 320 * Math.pow(tri, 1.35) * peakK[k]!) * colDip;
        const rd1 = ridged2D(nz1, x * 0.00095 + 3.3, z * 0.00095 - 1.1, 5);
        const rd2 = ridged2D(nz3, x * 0.0024 - 1.8, z * 0.0024 + 4.1, 4);
        let mh = crest * Math.pow(m, 1.55) * (0.56 + 0.46 * rd1 + 0.22 * rd2) + 72 * Math.pow(m, 6);
        const strataOff = 22 * nz3(x * 0.0024, z * 0.0024);
        mh = terrace(mh + strataOff, 54, 0.24 * smoothstep(170, 410, mh) * (1 - smoothstep(720, 900, mh))) - strataOff;
        h = lerp(h, smax(h, mh, 95), w);
      }
    }

    // Far towering glacier massif rising dramatically behind the central col.
    polyQuery(backPoly, x, z, q);
    if (q.d < 3100) {
      const m = 1 - q.d / 3100;
      const w = land * smoothstep(0, 0.16, m);
      if (w > 0) {
        const u = q.t * 9;
        const k = Math.min(13, Math.floor(u));
        const tri = 1 - Math.abs(2 * (u - Math.floor(u)) - 1);
        const heroBoost = 1 + 0.26 * Math.exp(-Math.pow((q.t - 0.50) / 0.18, 2));
        const crest = (780 + 465 * Math.pow(tri, 1.3) * peakK[k]!) * heroBoost;
        const rd1 = ridged2D(nz3, x * 0.00068 + 6.4, z * 0.00068 + 2.9, 6);
        const rd2 = ridged2D(nz1, x * 0.0019 + 1.2, z * 0.0019 - 5.3, 4);
        const mh = crest * Math.pow(m, 1.48) * (0.58 + 0.42 * rd1 + 0.20 * rd2);
        h = lerp(h, smax(h, mh, 150), w);
      }
    }

    // Outer distant alpine rim for 360-degree panoramic continuity.
    const rf = Math.hypot(x * 0.85, z + 1400);
    if (rf > 4200) {
      const rim = ridged2D(nz1, x * 0.00028 + 7.1, z * 0.00028 - 3.3, 5) * 1050 * smoothstep(4200, 8200, rf) - 55;
      h = smax(h, rim, 160);
    }

    // Craggy alpine rocky ridge relief on mid-to-high mountain faces.
    const mtnRough = smoothstep(50, 190, h);
    if (mtnRough > 0.001) {
      h += (ridged2D(nz2, x * 0.0045 + 1.7, z * 0.0045 - 2.3, 3) * (18 + 0.055 * h)
        + fbm2D(nz3, x * 0.016, z * 0.016, 3) * (4.5 + 0.015 * h)) * mtnRough * detailFade;
    }
    return h;
  }

  function normalAt(x: number, z: number, eps = 0.6): Vec3 {
    const hl = H(x - eps, z), hr = H(x + eps, z);
    const hd = H(x, z - eps), hu = H(x, z + eps);
    const nx = hl - hr, ny = 2 * eps, nz = hd - hu;
    const len = Math.hypot(nx, ny, nz) || 1;
    return [nx / len, ny / len, nz / len];
  }

  return { H, normalAt, lakeS, lakeCx, lakeHw };
}

// ---------------------------------------------------------------------------
// Shared GLSL Noise, Organic Lake Contour & Unified Wind Wave
// ---------------------------------------------------------------------------
export function buildTerrainMesh(gl: WebGL2RenderingContext, hf: AlpineHeightfield) {
  return runInitSync(buildTerrainMeshSteps(gl, hf));
}
export function* buildTerrainMeshSteps(gl: WebGL2RenderingContext, hf: AlpineHeightfield, staged = false) {
  // The host pans ±3 degrees around -Z. Cover even an ultrawide frustum
  // with a margin and concentrate the old rear hemisphere on the ridgeline.
  const NA = 448;
  const extent = 100 * DEG;
  const ridge = new Float32Array(NA + 1);
  const eyeY = hf.H(0, 0) + MEADOW_EYE_HEIGHT;
  const th = new Float64Array(NA + 1);
  const sn = new Float64Array(NA + 1);
  const cs = new Float64Array(NA + 1);
  for (let j = 0; j <= NA; j++) {
    const u = (j / NA) * 2 - 1;
    th[j] = extent * u;
    sn[j] = Math.sin(th[j]!);
    cs[j] = Math.cos(th[j]!);
  }
  const radii = [0.6];
  while (radii[radii.length - 1]! < 11200) {
    const r = radii[radii.length - 1]!;
    radii.push(r + clamp(r * 0.025, 0.7, 68));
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
      // Elevation slope as seen from the mirrored eye. Only terrain beyond
      // the far shore contributes. The lake interpolates these same columns.
      if (r > 820) ridge[j] = Math.max(ridge[j]!, (h + eyeY) / r);
    }
    if (i % 8 === 7 || i === NR - 1) yield 'meadow terrain heights';
  }

  const nor = new Float32Array(nv * 3);
  const ao = new Float32Array(nv);
  for (let i = 0; i < NR; i++) {
    const i0 = Math.max(0, i - 1), i1 = Math.min(NR - 1, i + 1);
    const ia = Math.max(0, i - 2), ib = Math.min(NR - 1, i + 2);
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

      const ja = Math.max(0, j - 2), jb = Math.min(NA, j + 2);
      const dth = th[jb]! - th[ja]!;
      const sp = Math.max(radii[ib]! - radii[ia]!, radii[i]! * dth) * 0.5;
      const avg = (hgt[ia * NC + j]! + hgt[ib * NC + j]! + hgt[i * NC + ja]! + hgt[i * NC + jb]!) * 0.25;
      ao[o] = clamp(1 - ((avg - hgt[o]!) / Math.max(sp, 0.6)) * 1.45, 0.36, 1);
    }
    if (i % 16 === 15 || i === NR - 1) yield 'meadow terrain normals';
  }

  const idx = new Uint32Array((NR - 1) * NA * 6);
  let k = 0;
  // Contiguous spokes permit one indexed draw for the visible wedge.
  for (let j = 0; j < NA; j++) {
    for (let i = 0; i < NR - 1; i++) {
      const a = i * NC + j, b = a + 1, c = a + NC, d = c + 1;
      idx[k++] = a; idx[k++] = b; idx[k++] = c;
      idx[k++] = b; idx[k++] = d; idx[k++] = c;
    }
  }

  yield 'meadow terrain indices';
  return withInitGeometry(gl, staged, () => {
    const vao = gl.createVertexArray();
    gl.bindVertexArray(vao);
    const vboPos = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, vboPos);
    gl.bufferData(gl.ARRAY_BUFFER, pos, gl.STATIC_DRAW);
    gl.enableVertexAttribArray(0);
    gl.vertexAttribPointer(0, 3, gl.FLOAT, false, 0, 0);

    const vboNor = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, vboNor);
    gl.bufferData(gl.ARRAY_BUFFER, nor, gl.STATIC_DRAW);
    gl.enableVertexAttribArray(1);
    gl.vertexAttribPointer(1, 3, gl.FLOAT, false, 0, 0);

    const vboAO = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, vboAO);
    gl.bufferData(gl.ARRAY_BUFFER, ao, gl.STATIC_DRAW);
    gl.enableVertexAttribArray(2);
    gl.vertexAttribPointer(2, 1, gl.FLOAT, false, 0, 0);

    const ibo = gl.createBuffer();
    gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, ibo);
    gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, idx, gl.STATIC_DRAW);
    gl.bindVertexArray(null);

    return {
      vao, count: idx.length, buffers: [vboPos, vboNor, vboAO, ibo],
      skyline: { ridge, sn, cs },
      visibleRange(camera: SkyCameraState) {
        const { pitch, yaw } = camera;
        const half = Math.atan2(camera.tanHalfX, Math.cos(pitch) - Math.abs(Math.sin(pitch)) * camera.tanHalfY);
        const first = clamp(Math.floor((yaw - half + extent) * NA / (2 * extent)) - 1, 0, NA);
        const last = clamp(Math.ceil((yaw + half + extent) * NA / (2 * extent)) + 1, first, NA);
        const stride = (NR - 1) * 6;
        return { count: (last - first) * stride, offset: first * stride * Uint32Array.BYTES_PER_ELEMENT };
      },
    };
  });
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

  function fillBatch(count: number) {
    const posData = new Float32Array(count * 4);
    const metaData = new Float32Array(count * 4);

    let placed = 0;
    // Stratify front to back for early depth rejection. A continuous
    // radial distribution avoids a density step at the edge of the lawn.
    for (let i = 0; i < count; ++i) {
      const uR = (i + rng()) / count;
      const r = 5.8 + 102.2 * uR / (1 + 5 * (1 - uR));
      const uA = rng() * 2 - 1;
      const az = (0.45 * uA + 0.55 * uA ** 9) * 90 * DEG;
      const x = r * Math.sin(az);
      const z = -r * Math.cos(az);
      const y = hf.H(x, z);
      if (y < 1.1) continue;
      const n = hf.normalAt(x, z, 0.5);
      if (n[1]! < 0.70) continue;

      const seed = rng();
      const yaw = rng() * TAU;
      const hScale = (0.32 + rng() * 0.36) * (1 + 0.30 * smoothstep(13, 42, r));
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

export function buildRibbonInstances(gl: WebGL2RenderingContext, hf: AlpineHeightfield, totalCount: number, tpl: ReturnType<typeof buildMeadowRibbonTemplate>) {
  const rng = mulberry32(4391);
  const nzShore = createNoise2D(2903);
  const posData = new Float32Array(totalCount * 4);
  const metaData = new Float32Array(totalCount * 4);
  const kindData = new Float32Array(totalCount);

  const nearSlopeTarget = Math.floor(totalCount * 0.53);
  const shoreReedTarget = Math.floor(totalCount * 0.18);
  const farShoreTarget = totalCount - nearSlopeTarget - shoreReedTarget;

  let placed = 0;

  // Zone A: Continuous dense mid-to-shore near hillside carpeting (~14m ALL THE WAY down to the water bank!).
  // Concentrated in the primary panoramic corridor (±62°) with extra flank coverage (±92°) for drag look-around.
  let attempts = 0;
  let zonePlaced = 0;
  while (zonePlaced < nearSlopeTarget && attempts < nearSlopeTarget * 8) {
    attempts++;
    const uR = rng();
    const r = 22.0 + Math.pow(uR, 0.77) * 234.0;
    const uA = rng() * 2 - 1;
    const wideWing = rng() < 0.18;
    const maxDeg = wideWing ? 94 : 64;
    const az = (0.56 * uA + 0.44 * uA * uA * uA) * maxDeg * DEG;
    const x = r * Math.sin(az);
    const z = -r * Math.cos(az);
    if (hf.lakeS(x, z) < 1.003) continue;
    const y = hf.H(x, z);
    if (y < 0.15 || y > 78) continue;
    const n = hf.normalAt(x, z, 0.8);
    if (n[1]! < 0.64) continue;

    const tDist = smoothstep(16, 220, r);
    const w = lerp(1.31, 3.3, tDist) * (0.76 + rng() * 0.52);
    const h = lerp(0.43, 0.78, tDist) * (0.76 + rng() * 0.52);
    const o = placed * 4;
    posData[o] = x; posData[o + 1] = y; posData[o + 2] = z; posData[o + 3] = rng();
    metaData[o] = n[0]!; metaData[o + 1] = n[2]!; metaData[o + 2] = w; metaData[o + 3] = h;
    kindData[placed] = 0.0;
    placed++;
    zonePlaced++;
  }

  // Zone B: Lush organic lakeside reed & sedge banks wading right into the near water edge (ZERO bald mud/gravel rim!).
  attempts = 0;
  zonePlaced = 0;
  while (zonePlaced < shoreReedTarget && attempts < shoreReedTarget * 40) {
    attempts++;
    const x = (rng() * 2 - 1) * 390;
    const z = -175 - rng() * 195;
    const s = hf.lakeS(x, z);
    if (s < 0.996 || s > 1.095) continue;
    // Slight organic cove clustering while maintaining rich reed coverage across the visible near shoreline.
    if (fbm2D(nzShore, x * 0.022, z * 0.022, 2) < -0.34 && rng() < 0.55) continue;
    const y = hf.H(x, z);
    if (y < -0.18 || y > 2.8) continue;
    const n = hf.normalAt(x, z, 0.8);
    if (n[1]! < 0.62) continue;

    const w = 2.8 + rng() * 2.8;
    const h = 1.55 + rng() * 1.35;
    const o = placed * 4;
    posData[o] = x; posData[o + 1] = Math.max(y, -0.05); posData[o + 2] = z; posData[o + 3] = rng();
    metaData[o] = n[0]!; metaData[o + 1] = n[2]!; metaData[o + 2] = w; metaData[o + 3] = h;
    kindData[placed] = 1.0;
    placed++;
    zonePlaced++;
  }

  // Zone C: Evergreens and the low grassy fringe across the lake.
  attempts = 0;
  zonePlaced = 0;
  while (zonePlaced < farShoreTarget && attempts < farShoreTarget * 24) {
    attempts++;
    const x = (rng() * 2 - 1) * 565;
    const z = -375 - Math.pow(rng(), 0.75) * 600;
    const s = hf.lakeS(x, z);
    if (s < 1.004 || s > 1.24) continue;
    // Keep low tufts along the exposed waterline between the groves.
    const grove = fbm2D(nzShore, x * 0.017, z * 0.021, 2);
    const fringe = grove < -0.23 || (s - 1) > 0.12 + grove * 0.27;
    if (fringe && s > 1.047) continue;
    const y = hf.H(x, z);
    if (y < 0.12 || y > 58) continue;
    const n = hf.normalAt(x, z, 1.4);
    if (n[1]! < 0.60) continue;

    const stand = smoothstep(-0.23, 0.56, grove);
    const w = (fringe ? 10 : lerp(8, 16, stand)) * (0.70 + rng() * 0.60);
    const h = (fringe ? 2.8 : lerp(5, 17, stand)) * (0.60 + rng() * 0.75);
    const o = placed * 4;
    posData[o] = x; posData[o + 1] = y; posData[o + 2] = z; posData[o + 3] = rng();
    metaData[o] = n[0]!; metaData[o + 1] = n[2]!; metaData[o + 2] = w; metaData[o + 3] = h;
    kindData[placed] = fringe ? 0.0 : 2.0;
    placed++;
    zonePlaced++;
  }

  const vao = gl.createVertexArray();
  gl.bindVertexArray(vao);
  gl.bindBuffer(gl.ARRAY_BUFFER, tpl.vboVert);
  gl.enableVertexAttribArray(0);
  gl.vertexAttribPointer(0, 4, gl.FLOAT, false, 0, 0);

  const vboPos = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboPos);
  gl.bufferData(gl.ARRAY_BUFFER, posData.subarray(0, placed * 4), gl.STATIC_DRAW);
  gl.enableVertexAttribArray(1);
  gl.vertexAttribPointer(1, 4, gl.FLOAT, false, 0, 0);
  gl.vertexAttribDivisor(1, 1);

  const vboMeta = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboMeta);
  gl.bufferData(gl.ARRAY_BUFFER, metaData.subarray(0, placed * 4), gl.STATIC_DRAW);
  gl.enableVertexAttribArray(2);
  gl.vertexAttribPointer(2, 4, gl.FLOAT, false, 0, 0);
  gl.vertexAttribDivisor(2, 1);

  const vboKind = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboKind);
  gl.bufferData(gl.ARRAY_BUFFER, kindData.subarray(0, placed), gl.STATIC_DRAW);
  gl.enableVertexAttribArray(3);
  gl.vertexAttribPointer(3, 1, gl.FLOAT, false, 0, 0);
  gl.vertexAttribDivisor(3, 1);

  gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, tpl.ibo);
  gl.bindVertexArray(null);
  return { vao, count: placed, indexCount: tpl.indexCount, buffers: [vboPos, vboMeta, vboKind] };
}

export function buildLakeMesh(gl: WebGL2RenderingContext, skyline: { ridge: Float32Array; sn: Float64Array; cs: Float64Array }) {
  // The basin lies entirely inside this annular sector. Depth testing against
  // the terrain cuts out the shoreline without a mask or a reflection pass.
  const { ridge, sn, cs } = skyline;
  const first = Math.floor(ridge.length * 0.14);
  const last = ridge.length - 1 - first;
  const pos = new Float32Array((last - first + 1) * 6);
  const idx = new Uint16Array((last - first) * 6);
  for (let j = first; j <= last; j++) {
    const i = j - first;
    pos.set([160 * sn[j]!, -160 * cs[j]!, ridge[j]!, 980 * sn[j]!, -980 * cs[j]!, ridge[j]!], i * 6);
    const a = 2 * i;
    if (j < last) idx.set([a, a + 1, a + 2, a + 2, a + 1, a + 3], i * 6);
  }
  const vao = gl.createVertexArray();
  gl.bindVertexArray(vao);
  const vbo = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vbo);
  gl.bufferData(gl.ARRAY_BUFFER, pos, gl.STATIC_DRAW);
  gl.enableVertexAttribArray(0);
  gl.vertexAttribPointer(0, 3, gl.FLOAT, false, 0, 0);
  const ibo = gl.createBuffer();
  gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, ibo);
  gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, idx, gl.STATIC_DRAW);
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
