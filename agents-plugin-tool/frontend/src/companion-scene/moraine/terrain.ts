import type { Three } from "../three-types.ts";
import type { EngineApi } from "../types.ts";

export const LK = { zc: -640, hl: 670, depth: 45 };            // lake superellipse (long axis -z)
export const CENTER = { x: 8, z: 36 };                          // polar grid centre = companion slab
export const ROCK = { x: 5, z: 62, rx: 52, rz: 40, h: 24 };     // Rockpile plateau
export const EYE = { x: -4, z: 42 };                              // Rockpile outlook standpoint
export const TEN: [number, number][] = [[-1200, -2450], [-480, -2230], [220, -2120], [860, -1880], [1320, -1420], [1580, -800]];
export const BABEL: [number, number][] = [[-420, 400], [-450, 60], [-500, -500], [-590, -1100], [-780, -1700]];

function mkPoly(pts: [number, number][]) {
  const segs = []; let L = 0;
  for (let i = 0; i < pts.length - 1; i++) {
    const [ax, az] = pts[i]!; const [bx, bz] = pts[i + 1]!;
    const dx = bx - ax, dz = bz - az; const l = Math.hypot(dx, dz);
    segs.push({ ax, az, dx, dz, l, l2: l * l, L0: L }); L += l;
  }
  return { segs, L };
}
function polyQ(poly: ReturnType<typeof mkPoly>, x: number, z: number, out: { d: number; t: number }) {
  let best = Infinity, bt = 0;
  for (const s of poly.segs) {
    const px = x - s.ax, pz = z - s.az;
    let h = (px * s.dx + pz * s.dz) / s.l2; h = h < 0 ? 0 : h > 1 ? 1 : h;
    const ex = px - s.dx * h, ez = pz - s.dz * h; const d2 = ex * ex + ez * ez;
    if (d2 < best) { best = d2; bt = (s.L0 + h * s.l) / poly.L; }
  }
  out.d = Math.sqrt(best); out.t = bt;
  return out;
}
export function makeTerrain(api: EngineApi) {
  const { clamp, lerp, smoothstep: ss, createNoise2D, fbm, ridged } = api.geom;
  const { mulberry32 } = api.sky;
  function smax(a: number, b: number, k: number) { const h = clamp(0.5 + 0.5 * (a - b) / k, 0, 1); return lerp(b, a, h) + k * h * (1 - h); }
  function terrace(h: number, step: number, k: number) { const f = h / step; const i = Math.floor(f); return lerp(h, (i + ss(0.55, 1, f - i)) * step, k); }

  const nz = createNoise2D(4127), nz2 = createNoise2D(911), nz3 = createNoise2D(5303);
  const ten = mkPoly(TEN), babel = mkPoly(BABEL);
  const rp = mulberry32(31); const peakK = Array.from({ length: 10 }, () => 0.68 + rp() * 0.42);
  const q = { d: 0, t: 0 };
  const lakeCx = (z: number) => -30 + 50 * Math.sin(z * 0.0021);
  const lakeHw = (z: number) => 150 + 70 * ss(0, -500, z) - 40 * ss(-900, -1300, z);
  function lakeS(x: number, z: number) {
    const a = (Math.abs(x - lakeCx(z)) / lakeHw(z)) ** 2.4, b = (Math.abs(z - LK.zc) / LK.hl) ** 2.4;
    return (a + b) ** (1 / 2.4);
  }
  // shoreline x on one side (+1 right / -1 left) for a given z inside the lake's span
  function shoreX(z: number, side: number) {
    const az = Math.min(0.999, Math.abs(z - LK.zc) / LK.hl);
    return lakeCx(z) + side * lakeHw(z) * (1 - az ** 2.4) ** (1 / 2.4);
  }
  function H(x: number, z: number) {
    const hw = lakeHw(z);
    const a = (Math.abs(x - lakeCx(z)) / hw) ** 2.4, b = (Math.abs(z - LK.zc) / LK.hl) ** 2.4;
    const s = (a + b) ** (1 / 2.4);
    let h; let fade;
    if (s < 1) { h = -LK.depth * (1 - s * s); fade = 0.1; } else {
      const wz = b / (a + b);
      const dd = (s - 1) * (hw * (1 - wz) + LK.hl * wz);
      h = 2.5 * ss(0, 10, dd) + 300 * (1 - Math.exp(-Math.max(dd - 6, 0) / 480)) + 0.09 * dd;
      // behind the Rockpile the valley falls away toward the creek
      h *= 1 - 0.7 * ss(40, 520, z - 30) * (1 - ss(250, 700, Math.abs(x + 20)));
      fade = 0.1 + 0.9 * ss(0, 25, dd);
    }
    // mountains blend in only on land: smax would otherwise lift the lake bowl
    // (it adds up to k/4 even where the mountain term is zero)
    const land = ss(1.0, 1.3, s);
    const rq = ((x - ROCK.x) / ROCK.rx) ** 2 + ((z - ROCK.z) / ROCK.rz) ** 2;
    if (rq < 1) h = smax(h, ROCK.h * ss(1, 0.32, rq) + 1.2 * nz3(x * 0.08, z * 0.08), 4);
    polyQ(ten, x, z, q);
    if (q.d < 980) {
      const u = q.t * 10; const k = Math.min(9, Math.floor(u)); const tri = 1 - Math.abs(2 * (u - Math.floor(u)) - 1);
      const crest = 760 + 330 * Math.pow(tri, 1.3) * peakK[k]!;
      const m = 1 - q.d / 980;
      const rd = ridged(nz, x * 0.0012 + 3.3, z * 0.0012 - 1.1, 5);
      let mh = crest * Math.pow(m, 1.45) * (0.7 + 0.36 * rd) + 90 * Math.pow(m, 7);
      // wavy strata ledges: offset the terrace phase so the bands are not level contour lines
      const so = 18 * nz3(x * 0.003, z * 0.003);
      mh = terrace(mh + so, 46, 0.2 * ss(150, 400, mh) * (1 - ss(850, 1050, mh))) - so;
      if (land > 0) h = lerp(h, smax(h, mh, 60), land);
    }
    polyQ(babel, x, z, q);
    if (q.d < 300) {
      const m = 1 - q.d / 300;
      const crest = 450 + 90 * nz2(q.t * 3.1, 0.5);
      const rd = ridged(nz2, x * 0.0021 + 1.7, z * 0.0021 + 4.2, 5);
      let mh = crest * Math.pow(m, 1.2) * (0.74 + 0.36 * rd);
      mh = terrace(mh, 34, 0.45);
      if (land > 0) h = lerp(h, smax(h, mh, 40), land);
    }
    const rf = Math.hypot(x * 0.9, z + 1200);
    if (rf > 1500) h = smax(h, ridged(nz3, x * 0.00028 + 7.1, z * 0.00028 - 3.3, 6) * 1350 * ss(1500, 3900, rf) - 40, 120);
    const hp = Math.max(h, 0);
    h += (fbm(nz2, x * 0.011, z * 0.011, 4) * (1.2 + 0.05 * hp) + fbm(nz3, x * 0.045, z * 0.045, 3) * (0.45 + 0.012 * hp)) * fade;
    return h;
  }
  return { H, lakeS, shoreX, lakeCx, lakeHw };
}

export async function buildTerrainGeometry(THREE: Three, api: EngineApi, T: ReturnType<typeof makeTerrain>, signal: AbortSignal) {
  const { clamp } = api.geom;
  const g = new THREE.BufferGeometry();
  await api.yieldBuild(signal);
  const NA = 640, WARP = 0.28;
  const th = new Float64Array(NA + 1), sn = new Float64Array(NA + 1), cs = new Float64Array(NA + 1);
  for (let j = 0; j <= NA; j++) { const u = (j / NA) * 2 - 1; th[j] = Math.PI * (WARP * u + (1 - WARP) * u * u * u); sn[j] = Math.sin(th[j]!); cs[j] = Math.cos(th[j]!); }
  const radii = [0.6];
  while (radii[radii.length - 1]! < 10000) { const r = radii[radii.length - 1]!; radii.push(r + clamp(r * 0.0105, 0.5, 32)); }
  const NR = radii.length, NC = NA + 1, nv = NR * NC;
  const pos = new Float32Array(nv * 3); const hgt = new Float32Array(nv);
  let t0 = performance.now();
  for (let i = 0; i < NR; i++) {
    const r = radii[i]!;
    for (let j = 0; j < NC; j++) {
      const x = CENTER.x + r * sn[j]!, z = CENTER.z - r * cs[j]!;
      const h = T.H(x, z); const o = i * NC + j;
      pos[o * 3] = x; pos[o * 3 + 1] = h; pos[o * 3 + 2] = z; hgt[o] = h;
    }
    if (i % 8 === 7 || performance.now() - t0 > 10) { await api.yieldBuild(signal); t0 = performance.now(); }
  }
  // normals from grid tangents (cross(T_theta, T_r) points up) + cavity AO
  const nor = new Float32Array(nv * 3); const ao = new Float32Array(nv);
  for (let i = 0; i < NR; i++) {
    const i0 = Math.max(0, i - 1), i1 = Math.min(NR - 1, i + 1);
    const ia = Math.max(0, i - 3), ib = Math.min(NR - 1, i + 3);
    for (let j = 0; j < NC; j++) {
      const jm = j === 0 ? NA - 1 : j - 1, jp = j === NA ? 1 : j + 1;
      const o = i * NC + j;
      const a = (i * NC + jm) * 3, b = (i * NC + jp) * 3, c = (i0 * NC + j) * 3, d = (i1 * NC + j) * 3;
      const tx = pos[b]! - pos[a]!, ty = pos[b + 1]! - pos[a + 1]!, tz = pos[b + 2]! - pos[a + 2]!;
      const rx = pos[d]! - pos[c]!, ry = pos[d + 1]! - pos[c + 1]!, rz = pos[d + 2]! - pos[c + 2]!;
      const nx = ty * rz - tz * ry, ny = tz * rx - tx * rz, nzv = tx * ry - ty * rx;
      const l = Math.hypot(nx, ny, nzv) || 1;
      nor[o * 3] = nx / l; nor[o * 3 + 1] = ny / l; nor[o * 3 + 2] = nzv / l;
      const ja = (j - 3 + NA) % NA, jb = (j + 3) % NA;
      let dth = Math.abs(th[jb]! - th[ja]!); if (dth > Math.PI) dth = 2 * Math.PI - dth;
      const sp = Math.max(radii[ib]! - radii[ia]!, radii[i]! * dth) * 0.5;
      const avg = (hgt[ia * NC + j]! + hgt[ib * NC + j]! + hgt[i * NC + ja]! + hgt[i * NC + jb]!) * 0.25;
      ao[o] = clamp(1 - ((avg - hgt[o]!) / Math.max(sp, 0.5)) * 1.4, 0.4, 1);
    }
    if (i % 8 === 7 || performance.now() - t0 > 10) { await api.yieldBuild(signal); t0 = performance.now(); }
  }
  const idx = new Uint32Array((NR - 1) * NA * 6); let k = 0;
  for (let i = 0; i < NR - 1; i++) {
    for (let j = 0; j < NA; j++) {
      const a = i * NC + j, b = a + 1, c = a + NC, d = c + 1;
      idx[k++] = a; idx[k++] = b; idx[k++] = c; idx[k++] = b; idx[k++] = d; idx[k++] = c;
    }
    if (i % 32 === 31) await api.yieldBuild(signal);
  }
  signal.throwIfAborted();
  g.setAttribute('position', new THREE.BufferAttribute(pos, 3));
  g.setAttribute('normal', new THREE.BufferAttribute(nor, 3));
  g.setAttribute('aAO', new THREE.BufferAttribute(ao, 1));
  g.setIndex(new THREE.BufferAttribute(idx, 1));
  g.computeBoundingSphere();
  return g;
}
