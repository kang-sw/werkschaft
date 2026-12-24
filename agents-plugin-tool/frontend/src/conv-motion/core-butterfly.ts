// Pure butterfly spawn swoop geometry, timing, and drawing (DOM-free;
// imported and re-exported by core.ts).
import {
  clamp, rgba,
  type ButterflyFlightSpec, type ButterflyFlutter, type ButterflyPathData,
  type ButterflyVariant, type ButterflyWing, type Ctx, type Rgb, type Rng,
} from "./core-paint.ts";

// --- Butterfly spawn swoop (pure geometry/timing; exported for tests) ---
// Each spawned agent flies from the row's robot badge into #sbadge along
// one of four trajectories (SPAWN_MOTIONS), drawn from a shuffled bag.
export const BUTTERFLY_DUR = 1.5;
export const BUTTERFLY_MAX = 4;
export const BUTTERFLY_LAND = .4;
// Largest launch-ring radius (px); anchors keep this clearance from the
// canvas edges.
export const SPAWN_RING_MAX = 26;
// Butterfly silhouette in unit body space (head toward -y, right wings
// toward +x, mirrored for the left): one closed cubic-bezier outline per
// wing, [x0, y0, (c1x, c1y, c2x, c2y, x, y) x2]. Forewings are the large
// pointed upper pair, hindwings the smaller rounded lower pair; their
// roots meet at the body, so the notch between them reads at any flap.
export const BFLY_FORE = [.06, -.12, .26, -.92, .98, -1.1, 1.02, -.62, 1.05, -.3, .62, -.02, .07, .04];
export const BFLY_HIND = [.07, .1, .55, .02, .86, .36, .66, .74, .5, .98, .2, .86, .05, .42];
// Farthest unit-space reach of any control point (wingtips, antennae).
export const BFLY_EXTENT = 1.5;
// Half-wingspan in px at full size.
export const BFLY_SIZE = 7.5;
// Wing-beat phase in cycles at tau seconds into a flight: the flight's
// own flap rate with a slow phase wobble, so the cadence never ticks
// like a metronome and no two butterflies beat in sync.
export function butterflyBeat(tau: number, wing?: ButterflyWing | null): number {
  const w = wing || {}, ph = w.phase || 0;
  return tau * (w.flap || 6.2) + ph / (Math.PI * 2) + (w.jitter || 0) * Math.sin(Math.PI * 2 * (w.jitterHz || 1.3) * tau + ph);
}
// Apparent wing width (0.18..1) at a beat phase in cycles: a quick
// accelerating downstroke folds the wings in the first 34% of a cycle,
// then a slower eased upstroke spreads them again (not a sine).
export function butterflyWingFlap(beat: number): number {
  const p = beat - Math.floor(beat);
  let k: number;
  if (p < .34) {
    k = Math.pow(p / .34, 1.6);
  } else {
    const r = (p - .34) / .66;
    k = 1 - r * r * (3 - 2 * r);
  }
  return 1 - .82 * k;
}
// Monotone cubic Hermite knots [u, progress, slope]: quick lift-off
// (0..0.30), buoyant hover around the loop crest (0.30..0.62), and an
// accelerating dive (0.62..1). Every segment meets the Fritsch-Carlson
// bound, so progress never runs backwards.
const BUTTERFLY_KNOTS = [[0, 0, 2], [.3, .42, .9], [.62, .66, .45], [1, 1, 1.7]];
export function butterflyTime(u: number, knots?: readonly (readonly number[])[] | null): number {
  const K = knots || BUTTERFLY_KNOTS;
  u = u <= 0 ? 0 : u >= 1 ? 1 : u;
  for (let i = 0; i < K.length - 1; i++) {
    const a = K[i]!, b = K[i + 1]!;
    const a0 = a[0]!, a1 = a[1]!, a2 = a[2]!, b0 = b[0]!, b1 = b[1]!, b2 = b[2]!;
    if (u > b0) continue;
    const h = b0 - a0, t = (u - a0) / h, t2 = t * t, t3 = t2 * t;
    return (2 * t3 - 3 * t2 + 1) * a1 + (t3 - 2 * t2 + t) * h * a2 + (-2 * t3 + 3 * t2) * b1 + (t3 - t2) * h * b2;
  }
  return 1;
}
// Butterfly trajectories, in bag order: M1 Flutter Rise, M2 Silk Glide,
// M3 Spiral Lift, M4 Breeze Hop.
export const SPAWN_MOTIONS: readonly string[] = Object.freeze(["m1", "m2", "m3", "m4"]);
// A Fisher-Yates permutation of SPAWN_MOTIONS (rng defaults to
// Math.random). Motions in avoid sink behind every other motion, so
// the bag never opens with one of them: avoid=[last] never repeats the
// previous flight, and a flock's own motions stay out of the slots its
// remaining butterflies draw next.
export function shuffleMotionBag(rng?: Rng | null, avoid?: readonly string[] | null): string[] {
  const r = typeof rng === "function" ? rng : Math.random;
  const bag = SPAWN_MOTIONS.slice(), skip = Array.isArray(avoid) ? avoid : [];
  for (let i = bag.length - 1; i > 0; i--) {
    let j = Math.floor(r() * (i + 1));
    if (j > i) j = i;
    const t = bag[i]!; bag[i] = bag[j]!; bag[j] = t;
  }
  for (let k = 0; k < bag.length; k++) {
    if (skip.indexOf(bag[k]!) < 0) continue;
    let m = k + 1;
    while (m < bag.length && skip.indexOf(bag[m]!) >= 0) m++;
    if (m >= bag.length) break;
    const s = bag[k]!; bag[k] = bag[m]!; bag[m] = s;
  }
  return bag;
}
// Catmull-Rom control points of a trajectory in a chord frame: s runs
// along start->target, h along the upward chord normal; fan offsets
// later butterflies of a multi-spawn so a flock never shares a line.
function motionCtrl(m: string | undefined, sx: number, sy: number, ex: number, ey: number, v: ButterflyVariant): number[][] | null {
  const dx = ex - sx, dy = ey - sy, L = Math.hypot(dx, dy);
  if (m === undefined || SPAWN_MOTIONS.indexOf(m) < 0 || !(L > 1)) return null;
  const ux = dx / L, uy = dy / L;
  let nx = -uy, ny = ux;
  if (ny > 0 || (ny === 0 && nx < 0)) { nx = -nx; ny = -ny; }
  const fan = v.fan || 0;
  const P = (s: number, h: number) => [sx + ux * s * L + nx * h, sy + uy * s * L + ny * h];
  const Q = (along: number, h: number) => [sx + ux * along + nx * h, sy + uy * along + ny * h];
  let a: number;
  if (m === "m1") {
    // Flutter Rise: lifts off the icon, crests, crosses the chord and
    // eases back up into the target (an S), plus a lateral weave.
    a = clamp(L * .16, 22, 80);
    return [P(0, 0), P(.05, a * .55 + fan * .4), P(.27, a + fan), P(.5, a * .2 + fan * .5), P(.74, -a * .32 + fan * .3), P(.92, -a * .1), P(1, 0)];
  }
  if (m === "m2") {
    // Silk Glide: one clean sweeping arc with a soft landing flare.
    a = clamp(L * .2, 26, 110);
    return [P(0, 0), P(.28, a * .8 + fan), P(.6, a * .8 + fan * .6), P(.88, a * .26 + fan * .2), P(1, 0)];
  }
  if (m === "m3") {
    // Spiral Lift: a small takeoff loop over the icon, then a crisp
    // upward arc darting to the target.
    const r = clamp(L * .05, 9, 16);
    a = clamp(L * .22, 30, 110);
    return [Q(0, 0), Q(r * 1.2, r * .9), Q(r * .4, r * 2.4), Q(-r * .9, r * 1.6), Q(-r * .3, r * .5), Q(r * 1.5, r * 1.2 + fan * .3), P(.45, a + fan), P(.8, a * .55 + fan * .5), P(1, 0)];
  }
  // m4 Breeze Hop: a quick low hop that never lingers over text.
  a = clamp(L * .07, 8, 26);
  return [P(0, 0), P(.3, a * .9 + fan * .5), P(.66, a + fan * .4), P(1, 0)];
}
// g: { x, y, tx, ty, bw, bh } start/end in canvas px; v: { motion, fan }
// from butterflyFlight. Returns an arc-length table of points kept
// inside the canvas; a degenerate chord flies straight.
export function butterflyPath(g: { x: number; y: number; tx: number; ty: number; bw?: number; bh?: number }, v?: ButterflyVariant | null): ButterflyPathData {
  const variant = v || {};
  const W = Math.max(40, g.bw || 0), H = Math.max(40, g.bh || 0), pad = 10;
  const sx = clamp(g.x, pad, W - pad), sy = clamp(g.y, pad, H - pad);
  const ex = clamp(g.tx, pad, W - pad), ey = clamp(g.ty, pad, H - pad);
  const ctrl = motionCtrl(variant.motion, sx, sy, ex, ey, variant) || [[sx, sy], [ex, ey]];
  const xs: number[] = [], ys: number[] = [], cum = [0], per = 12;
  for (let i = 0; i < ctrl.length - 1; i++) {
    const p0 = ctrl[Math.max(0, i - 1)]!, p1 = ctrl[i]!, p2 = ctrl[i + 1]!, p3 = ctrl[Math.min(ctrl.length - 1, i + 2)]!;
    const [x0 = 0, y0 = 0] = p0, [x1 = 0, y1 = 0] = p1, [x2 = 0, y2 = 0] = p2, [x3 = 0, y3 = 0] = p3;
    for (let k = 0; k < per; k++) {
      const t = k / per, t2 = t * t, t3 = t2 * t;
      const bx = .5 * (2 * x1 + (-x0 + x2) * t + (2 * x0 - 5 * x1 + 4 * x2 - x3) * t2 + (-x0 + 3 * x1 - 3 * x2 + x3) * t3);
      const by = .5 * (2 * y1 + (-y0 + y2) * t + (2 * y0 - 5 * y1 + 4 * y2 - y3) * t2 + (-y0 + 3 * y1 - 3 * y2 + y3) * t3);
      xs.push(clamp(bx, pad, W - pad));
      ys.push(clamp(by, pad, H - pad));
    }
  }
  xs.push(ex); ys.push(ey);
  for (let j = 1; j < xs.length; j++) cum.push(cum[j - 1]! + Math.hypot(xs[j]! - xs[j - 1]!, ys[j]! - ys[j - 1]!));
  return { xs, ys, cum, len: cum[cum.length - 1] || 0 };
}
// One randomized flight along trajectory motion (an unknown motion
// flies M1): duration, pacing (monotone Hermite knots), flock fan,
// flutter harmonics and wing rhythm. rng defaults to Math.random;
// i > 0 fans later butterflies of a flock.
export function butterflyFlight(rng: Rng | null | undefined, i: number, motion: string): ButterflyFlightSpec {
  const r = typeof rng === "function" ? rng : Math.random;
  const pick = (lo: number, hi: number) => lo + (hi - lo) * r();
  return motionFlight(SPAWN_MOTIONS.indexOf(motion) >= 0 ? motion : "m1", i, pick);
}
// Per-trajectory flight specs (see motionCtrl). Every knot table stays
// inside the Fritsch-Carlson bound, so progress is monotone.
function motionFlight(m: string, i: number, pick: (lo: number, hi: number) => number): ButterflyFlightSpec {
  const side = i ? (i % 2 ? 1 : -1) * Math.ceil(i / 2) : 0;
  const spec = m === "m1"
    ? { dur: [1.15, 1.3], knots: [[0, 0, 1.2], [.5, .52, 1.05], [1, 1, .8]], a1: [3.5, 6], f1: [2.2, 3.2], a2: [1, 2], f2: [4, 5.5], flap: [5.5, 6.5] }
    : m === "m2"
    ? { dur: [1, 1.15], knots: [[0, 0, 2.2], [.55, .8, .7], [1, 1, .25]], a1: [.5, 1.1], f1: [1.2, 1.8], a2: [.2, .5], f2: [2.5, 3.5], flap: [4.6, 5.4] }
    : m === "m3"
    ? { dur: [1.2, 1.35], knots: [[0, 0, 1.6], [.38, .4, .75], [1, 1, 1.4]], a1: [1, 2], f1: [1.6, 2.4], a2: [.4, 1], f2: [3.2, 4.2], flap: [6.5, 7.5] }
    : { dur: [.48, .55], knots: [[0, 0, 1.5], [1, 1, .6]], a1: [.4, .8], f1: [1, 1.4], a2: [.1, .3], f2: [2, 2.6], flap: null };
  const range = (pair: number[]) => pick(pair[0]!, pair[1]!);
  const dur = range(spec.dur);
  return {
    dur,
    knots: spec.knots,
    v: { motion: m, fan: side * pick(12, 18) },
    flutter: { a1: range(spec.a1), f1: range(spec.f1), p1: pick(0, 6.283), a2: range(spec.a2), f2: range(spec.f2), p2: pick(0, 6.283) },
    // Breeze Hop beats exactly twice per flight with no wobble.
    wing: { hz: pick(8.5, 11.5), phase: pick(0, 6.283), breathe: pick(.4, .9), flap: spec.flap ? range(spec.flap) : 2 / dur, jitter: spec.flap ? pick(.04, .1) : 0, jitterHz: pick(.9, 1.8) },
  };
}
// Gap before the next butterfly of a multi-spawn: a tight 75-90ms
// stagger.
export function butterflyGap(rng?: Rng | null): number {
  const r = typeof rng === "function" ? rng : Math.random;
  return .075 + .015 * r();
}
export interface ButterflyPoint { x: number; y: number; ax: number; ay: number }
// butterflyPoint plus an air-drift offset along the normal: two
// incommensurate sines enveloped by sin(pi*s)^1.4, so launch and
// landing stay exact.
export function flutterPoint(path: ButterflyPathData, s: number, fl?: ButterflyFlutter | null): ButterflyPoint {
  const p = butterflyPoint(path, s);
  if (!fl) return p;
  const env = Math.pow(Math.sin(Math.PI * clamp(s, 0, 1)), 1.4);
  const off = env * (fl.a1 * Math.sin(Math.PI * 2 * fl.f1 * s + fl.p1) + fl.a2 * Math.sin(Math.PI * 2 * fl.f2 * s + fl.p2));
  p.x += -p.ay * off;
  p.y += p.ax * off;
  return p;
}
// Point and unit tangent at arc-length fraction s of a butterflyPath.
export function butterflyPoint(path: ButterflyPathData, s: number): ButterflyPoint {
  const n = path.xs.length, target = clamp(s, 0, 1) * path.len;
  let lo = 0, hi = n - 1;
  while (hi - lo > 1) {
    const mid = (lo + hi) >> 1;
    if (path.cum[mid]! < target) lo = mid; else hi = mid;
  }
  const cl = path.cum[lo]!, seg = path.cum[hi]! - cl, f = seg > 0 ? (target - cl) / seg : 0;
  const xl = path.xs[lo]!, yl = path.ys[lo]!;
  const dx = path.xs[hi]! - xl, dy = path.ys[hi]! - yl, dl = Math.hypot(dx, dy) || 1;
  return { x: xl + dx * f, y: yl + dy * f, ax: dx / dl, ay: dy / dl };
}

export function easeOut(u: number): number { return 1 - Math.pow(1 - clamp(u, 0, 1), 3); }
// Light theme neon keeps darker, saturated edges and a fainter halo so
// the butterfly does not wash out on a pale surface.
interface WingColors {
  edge: Rgb; hindEdge: Rgb; fill: Rgb; hindFill: Rgb; glow: Rgb; body: Rgb; core: Rgb;
  glowAlpha: number; glowWidth: number; fillAlpha: number; edgeWidth: number;
}
export interface SpawnColors { violet: Rgb; blue: Rgb; hi: Rgb; spark: Rgb; wing: WingColors }
export const SPAWN_COLORS: { light: SpawnColors; dark: SpawnColors } = {
  light: {
    violet: [98, 86, 214], blue: [45, 105, 214], hi: [176, 164, 250], spark: [190, 112, 32],
    wing: {
      edge: [74, 32, 196], hindEdge: [176, 20, 124], fill: [124, 92, 246], hindFill: [214, 92, 196],
      glow: [92, 60, 230], body: [36, 22, 84], core: [124, 92, 246],
      glowAlpha: .2, glowWidth: 3, fillAlpha: .3, edgeWidth: 1.25,
    },
  },
  dark: {
    violet: [168, 152, 255], blue: [112, 172, 255], hi: [232, 226, 255], spark: [255, 204, 128],
    wing: {
      edge: [118, 240, 255], hindEdge: [255, 128, 236], fill: [150, 128, 255], hindFill: [214, 120, 255],
      glow: [150, 200, 255], body: [244, 240, 255], core: [255, 255, 255],
      glowAlpha: .3, glowWidth: 3.6, fillAlpha: .38, edgeWidth: 1.1,
    },
  },
};
export function ringAt(c: Ctx, x: number, y: number, r: number, width: number, col: Rgb, alpha: number): void {
  if (alpha <= .01 || r <= 0) return;
  c.beginPath();
  c.arc(x, y, r, 0, Math.PI * 2);
  c.lineWidth = width;
  c.strokeStyle = rgba(col, alpha);
  c.stroke();
}
export function dotAt(c: Ctx, x: number, y: number, r: number, col: Rgb, alpha: number): void {
  if (alpha <= .01 || r <= 0) return;
  c.beginPath();
  c.arc(x, y, r, 0, Math.PI * 2);
  c.fillStyle = rgba(col, alpha);
  c.fill();
}
export interface SwoopTone { tail: Rgb; lead: Rgb; head: Rgb; alpha: number }
export function swoopTone(colors: SpawnColors): SwoopTone {
  return { tail: colors.violet, lead: colors.blue, head: colors.hi, alpha: .62 };
}
// Traces one wing outline (a BFLY_* shape) of a butterfly centered at
// (cx, cy) heading along the unit vector (ax, ay). Unit-space x spans
// the wing normal (-ay, ax), scaled by side (+1/-1) and the flap's
// apparent width; -y runs along the heading. Affine, so transformed
// bezier control points trace the exact transformed outline.
function traceWing(c: Ctx, shape: readonly number[], side: number, flap: number, S: number, cx: number, cy: number, ax: number, ay: number): void {
  const kx = side * flap * S, nx = -ay, ny = ax;
  const at = (i: number) => shape[i]!;
  c.moveTo(cx + at(0) * kx * nx - at(1) * S * ax, cy + at(0) * kx * ny - at(1) * S * ay);
  for (let i = 2; i + 5 < shape.length; i += 6) {
    c.bezierCurveTo(
      cx + at(i) * kx * nx - at(i + 1) * S * ax, cy + at(i) * kx * ny - at(i + 1) * S * ay,
      cx + at(i + 2) * kx * nx - at(i + 3) * S * ax, cy + at(i + 2) * kx * ny - at(i + 3) * S * ay,
      cx + at(i + 4) * kx * nx - at(i + 5) * S * ax, cy + at(i + 4) * kx * ny - at(i + 5) * S * ay);
  }
  c.closePath();
}
// One fluttering neon butterfly: a soft halo stroke under every wing,
// filled forewings and hindwings with crisp edge strokes in two neon
// tones, then the body, antennae and a bright thorax core. flap and
// hindFlap are apparent wing widths (0..1] around the body axis.
export function drawButterfly(c: Ctx, cx: number, cy: number, ax: number, ay: number, S: number, flap: number, hindFlap: number, wing: WingColors, A: number): void {
  if (A <= .01 || S <= 0) return;
  c.lineJoin = "round";
  c.beginPath();
  traceWing(c, BFLY_FORE, 1, flap, S, cx, cy, ax, ay);
  traceWing(c, BFLY_FORE, -1, flap, S, cx, cy, ax, ay);
  traceWing(c, BFLY_HIND, 1, hindFlap, S, cx, cy, ax, ay);
  traceWing(c, BFLY_HIND, -1, hindFlap, S, cx, cy, ax, ay);
  c.lineWidth = wing.glowWidth;
  c.strokeStyle = rgba(wing.glow, wing.glowAlpha * A);
  c.stroke();

  c.beginPath();
  traceWing(c, BFLY_FORE, 1, flap, S, cx, cy, ax, ay);
  traceWing(c, BFLY_FORE, -1, flap, S, cx, cy, ax, ay);
  c.fillStyle = rgba(wing.fill, wing.fillAlpha * A);
  c.fill();
  c.lineWidth = wing.edgeWidth;
  c.strokeStyle = rgba(wing.edge, .95 * A);
  c.stroke();

  c.beginPath();
  traceWing(c, BFLY_HIND, 1, hindFlap, S, cx, cy, ax, ay);
  traceWing(c, BFLY_HIND, -1, hindFlap, S, cx, cy, ax, ay);
  c.fillStyle = rgba(wing.hindFill, wing.fillAlpha * A);
  c.fill();
  c.lineWidth = wing.edgeWidth;
  c.strokeStyle = rgba(wing.hindEdge, .92 * A);
  c.stroke();

  // Body along the heading, antennae curling forward from the head.
  const nx = -ay, ny = ax, hx = cx + ax * .78 * S, hy = cy + ay * .78 * S;
  c.beginPath();
  c.moveTo(hx, hy);
  c.lineTo(cx - ax * .9 * S, cy - ay * .9 * S);
  c.lineWidth = 1.6;
  c.strokeStyle = rgba(wing.body, .95 * A);
  c.stroke();
  c.beginPath();
  for (let side = -1; side <= 1; side += 2) {
    c.moveTo(hx, hy);
    c.quadraticCurveTo(
      cx + nx * side * .08 * S + ax * 1.22 * S, cy + ny * side * .08 * S + ay * 1.22 * S,
      cx + nx * side * .36 * S + ax * 1.36 * S, cy + ny * side * .36 * S + ay * 1.36 * S);
  }
  c.lineWidth = .8;
  c.strokeStyle = rgba(wing.edge, .85 * A);
  c.stroke();
  dotAt(c, cx + ax * .2 * S, cy + ay * .2 * S, 1.3, wing.core, .9 * A);
}
