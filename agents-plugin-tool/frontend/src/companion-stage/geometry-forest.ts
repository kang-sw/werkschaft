import { mulberry32 } from "./geometry.ts";

// Forest camera, shared by every forest pass and the precipitation: `climb` and
// `pitch` are what a fully scrolled list adds to the eye height and the tilt.
export const FOREST_CAMERA = { eye: 1.7, climb: 3.2, tilt: 0.05, pitch: 0.15, near: 0.18, far: 260, floor: 27.5 };

// Needle trail: x / z = TRAIL.lean + TRAIL.swing sin(TRAIL.turns ln z + TRAIL.phase).
// Winding in the logarithm of the distance keeps every bend readable in perspective.
export const FOREST_TRAIL = { lean: 0.015, swing: 0.11, turns: 2.5, phase: 1.9 };
export function trailX(z: number) {
  return z * (FOREST_TRAIL.lean + FOREST_TRAIL.swing * Math.sin(FOREST_TRAIL.turns * Math.log(z) + FOREST_TRAIL.phase));
}

// Stands behind the modelled trees, drawn by the background pass: distance and tree spacing.
export const FOREST_STANDS = [[27.5, 5.6], [35, 6.2], [46, 7.0], [62, 7.8], [86, 9.2], [124, 11.5]];

function sheet(rows: number[], columns: number[]) {
  const verts = rows.flatMap(y => columns.flatMap(x => [x, y])), idx: number[] = [], n = columns.length;
  for (let r = 0; r + 1 < rows.length; r++) for (let c = 0; c + 1 < n; c++) {
    const p = r * n + c, q = p + n;
    idx.push(p, p + 1, q, p + 1, q + 1, q);
  }
  return { verts: new Float32Array(verts), idx: new Uint16Array(idx), triCount: idx.length / 3 };
}
const steps = (n: number, lo = 0, hi = 1) => Array.from({ length: n + 1 }, (_, i) => lo + (hi - lo) * i / n);

// Near floor: x runs -1..1 across the view, y 0..1 from the camera to FOREST_CAMERA.floor.
export const buildFloorMesh = () => sheet(steps(10), steps(28, -1));
// Bark lathe facing the camera: x runs -1..1 around the trunk, y 0..1 from root to top.
export const buildBarkMesh = () => sheet([0, 0.10, 0.18, 0.26, 0.35, 0.45, 0.57, 0.70, 0.84, 1], steps(14, -1));
// One spray of foliage: x runs -1..1 across the rib, y 0..1 along it. The vertex shader bends it into a
// drooping bough or an arching fern frond and the fragment shader cuts its twigs or leaflets.
export const buildFrondMesh = () => sheet(steps(6), [-1, 0, 1]);

export function generateForestInstances() {
  const rnd = mulberry32(2612236);
  const solids: { at: number[]; look: number[] }[] = [];
  const fronds: { depth: number; at: number[]; shape: number[]; look: number[] }[] = [];
  const stems: [number, number, number][] = [];
  const GOLDEN = 2.399963;

  function frond(x: number, y: number, z: number, length: number, yaw: number, rise: number, droop: number,
    kind: number, width: number, light: number, phase: number) {
    // Foliage is blended back to front; the camera never leaves x = z = 0, so the order is settled here.
    const mx = x + 0.55 * length * Math.sin(yaw), mz = z + 0.55 * length * Math.cos(yaw);
    fronds.push({ depth: Math.hypot(mx, mz), at: [x, y, z, length], shape: [yaw, rise, droop, rnd()], look: [kind, width, light, phase] });
  }

  // `reach` is the longest bough and `skirt` the height of the lowest one.
  function tree(x: number, z: number, height: number, radius: number, reach: number, skirt: number, every = 0.62) {
    const seed = rnd(), phase = rnd(), lean = (rnd() - 0.5) * 0.025 * height;
    stems.push([x, z, radius]);
    solids.push({ at: [x, z, height, radius], look: [seed, lean, 0, 0.55 + 0.45 * rnd()] });
    // Nothing above the steepest view ray is ever seen.
    const top = Math.min(height, 1.28 * Math.hypot(x, z) + 3.5);
    let yaw = rnd() * 6.28, y = skirt;
    while (y < top) {
      const up = (y - skirt) / (height - skirt);
      const crown = reach * (0.66 + 0.34 * Math.min(1, up * 5)) * Math.pow(1 - up, 0.5);
      const taper = radius * (1 - 0.7 * y / height);
      for (let k = 0; k < 4; k++) {
        yaw += GOLDEN + (rnd() - 0.5) * 0.7;
        const length = crown * (0.58 + 0.5 * rnd()), bx = x + lean * (y / height) ** 2 + 0.7 * taper * Math.sin(yaw), bz = z + 0.7 * taper * Math.cos(yaw);
        if (length < 0.4 || Math.abs(bx + 0.6 * length * Math.sin(yaw)) > 0.80 * bz + 0.5 * length) continue;
        frond(bx, y + (rnd() - 0.5) * 0.8, bz, length, yaw,
          0.04 + 0.16 * rnd() + 0.22 * up, 0.40 + 0.30 * rnd(), 0, 0.36 + 0.14 * rnd(), 0.35 + 0.65 * Math.min(1, up * 1.6), phase);
      }
      y += (every + 0.040 * z) * (0.75 + 0.5 * rnd());
    }
  }

  function rock(x: number, z: number, height: number, radius: number, seed: number) {
    solids.push({ at: [x, z, height, radius], look: [seed, 0, 1, 1] });
  }

  // Giants framing the clearing.
  tree(-2.95, 6.7, 46, 0.82, 2.35, 5.7, 0.16);
  tree(4.05, 7.9, 50, 0.98, 2.7, 6.4, 0.18);
  tree(-3.55, 12.8, 44, 0.70, 3.0, 7.2, 0.24);
  tree(3.75, 15.2, 47, 0.80, 3.4, 8.0, 0.30);
  tree(-2.35, 20.5, 45, 0.66, 4.3, 9.4);
  tree(-7.9, 9.8, 48, 0.92, 3.9, 6.8);
  tree(9.1, 10.6, 46, 0.86, 3.8, 7.4);
  // The old stand behind them keeps clear of the trail and of its neighbours.
  for (let tries = 0, n = 0; n < 15 && tries < 4000; tries++) {
    const z = 14 + 12 * Math.pow((n + rnd()) / 15, 0.8), x = (2 * rnd() - 1) * (z * 0.80 + 1);
    if (Math.abs(x - trailX(z)) < 1.7 + 0.035 * z) continue;
    if (stems.some(s => Math.hypot(s[0] - x, s[1] - z) < 2.5 + 0.03 * z)) continue;
    tree(x, z, 34 + 16 * rnd(), 0.40 + 0.38 * rnd(), 3.4 + 1.5 * rnd(), 8 + 4 * rnd());
    n++;
  }
  // Young hemlocks fill the understorey, boughs down to the moss.
  const young = [[-5.6, 13.6, 4.8], [6.6, 15.0, 5.6], [-6.9, 19.5, 6.6], [9.5, 19.0, 6.2]];
  for (const [x, z, h] of young) tree(x!, z!, h!, 0.07, 1.5, 0.5, 0.05);

  // Mossy boulders beside the trail and against the roots.
  const rocks = [[-1.75, 5.6, 0.80, 0.72], [2.35, 6.0, 1.15, 0.96], [-1.15, 8.9, 0.42, 0.50], [2.9, 10.4, 0.92, 1.02], [-2.3, 11.0, 0.90, 0.98],
    [2.05, 17.0, 1.05, 1.15], [-4.7, 8.2, 1.05, 0.95], [6.3, 9.0, 0.90, 1.25], [-1.6, 16.0, 0.62, 0.90], [-8.2, 13.5, 1.30, 1.30], [8.8, 14.0, 0.95, 1.40], [-1.9, 23.5, 1.15, 1.20]];
  for (const [x, z, h, r] of rocks) rock(x!, z!, h!, r!, rnd());
  // Broken pieces lie at their feet, so no boulder sits alone on the moss.
  const stones = [[-1.08, 6.2, 0.17, 0.23], [1.60, 5.5, 0.22, 0.29], [2.05, 9.6, 0.26, 0.34], [-1.50, 10.1, 0.34, 0.38], [-3.35, 10.4, 0.28, 0.42],
    [-0.05, 16.8, 0.36, 0.42], [-2.75, 15.3, 0.40, 0.50], [3.30, 17.4, 0.44, 0.55]];
  stones.forEach(([x, z, h, r], i) => rock(x!, z!, h!, r!, (0.41 + 0.618 * i) % 1));

  // Sword ferns: arching rosettes, thickest in the corners and around the roots.
  function fern(x: number, z: number, size: number) {
    const phase = rnd(), blades = z < 8 ? 10 : z < 12 ? 8 : 6;
    let yaw = rnd() * 6.28;
    for (let k = 0; k < blades; k++) {
      yaw += 6.283 / blades + (rnd() - 0.5) * 0.35;
      const length = size * (0.72 + 0.42 * rnd());
      frond(x + 0.05 * Math.sin(yaw), 0, z + 0.05 * Math.cos(yaw), length, yaw, 1.15 + 0.55 * rnd(), 0.95 + 0.45 * rnd(), 1, 0.15 + 0.03 * rnd(), 0.55 + 0.45 * rnd(), phase);
    }
  }
  const front = [[-1.30, 3.7, 0.80], [1.50, 3.6, 0.90], [-1.95, 4.0, 1.05], [2.25, 4.3, 1.1], [-0.95, 4.5, 0.62], [1.15, 5.0, 0.66]];
  for (const [x, z, s] of front) fern(x!, z!, s!);
  // Ferns lean out from between the roots, so no old trunk meets the moss in a bare line.
  for (const [x, z, r] of [...stems]) if (r > 0.3 && Math.abs(x) < 0.76 * z + 0.6) for (const side of [-1, 0.15, 1]) {
    if (rnd() < 0.8) fern(x + side * r * (1.15 + 0.4 * rnd()), z - r * (1.75 - 0.8 * Math.abs(side)), 0.55 + 0.4 * rnd());
  }
  for (let n = 0, tries = 0; n < 40 && tries < 4000; tries++) {
    const z = 4.4 + 14 * Math.pow((n + rnd()) / 40, 1.2), x = (2 * rnd() - 1) * (z * 0.76 + 0.6);
    if (Math.abs(x - trailX(z)) < 0.95 + 0.02 * z) continue;
    if (stems.some(s => Math.hypot(s[0] - x, s[1] - z) < s[2] * 1.5 + 0.15)) continue;
    fern(x, z, 0.68 + 0.5 * rnd());
    n++;
  }

  fronds.sort((a, b) => b.depth - a.depth);
  // Solid stems go the other way, nearest first, so they hide each other before they are shaded.
  solids.sort((a, b) => a.at[1]! - b.at[1]!);

  const MOTE_N = 84;
  const mPos = new Float32Array(MOTE_N * 4), mVar = new Float32Array(MOTE_N * 4);
  for (let m = 0; m < MOTE_N; m++) {
    const z = 3.2 + 15 * Math.pow(rnd(), 1.2);
    mPos.set([(rnd() * 2 - 1) * (z * 0.5 + 0.5), 0.25 + 2.3 * Math.pow(rnd(), 1.6), z, 0.6 + 0.6 * rnd()], m * 4);
    mVar.set([rnd(), rnd(), rnd(), rnd()], m * 4);
  }

  return {
    trunkN: solids.length, tPos: new Float32Array(solids.flatMap(t => t.at)), tVar: new Float32Array(solids.flatMap(t => t.look)),
    frondN: fronds.length, fPos: new Float32Array(fronds.flatMap(f => f.at)), fShape: new Float32Array(fronds.flatMap(f => f.shape)),
    fLook: new Float32Array(fronds.flatMap(f => f.look)),
    moteN: MOTE_N, mPos, mVar
  };
}
