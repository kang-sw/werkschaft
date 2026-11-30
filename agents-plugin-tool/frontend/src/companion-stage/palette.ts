type Vec3 = [number, number, number];

const NIGHT: [Vec3, Vec3, Vec3, Vec3, number] = [[0.010, 0.014, 0.035], [0.030, 0.040, 0.080], [0.020, 0.030, 0.060], [0.030, 0.040, 0.070], 1];
const KEYS: [number, ...typeof NIGHT][] = [
  [0.0, ...NIGHT],
  [4.8, ...NIGHT],
  [5.9, [0.05, 0.05, 0.12], [0.35, 0.20, 0.22], [0.60, 0.30, 0.25], [0.12, 0.09, 0.12], 0.5],
  [6.8, [0.15, 0.20, 0.38], [0.85, 0.55, 0.45], [1.00, 0.55, 0.35], [0.30, 0.25, 0.28], 0],
  [8.5, [0.10, 0.30, 0.65], [0.55, 0.70, 0.85], [0.50, 0.45, 0.35], [0.45, 0.50, 0.60], 0],
  [12.5, [0.06, 0.28, 0.70], [0.50, 0.72, 0.92], [0.40, 0.40, 0.35], [0.55, 0.62, 0.75], 0],
  [16.5, [0.08, 0.25, 0.60], [0.60, 0.65, 0.75], [0.70, 0.50, 0.30], [0.50, 0.50, 0.55], 0],
  [18.0, [0.12, 0.15, 0.35], [1.00, 0.55, 0.25], [1.30, 0.60, 0.20], [0.40, 0.30, 0.25], 0],
  [18.7, [0.08, 0.07, 0.20], [0.75, 0.30, 0.18], [1.00, 0.35, 0.12], [0.22, 0.15, 0.17], 0.1],
  [19.6, [0.03, 0.04, 0.11], [0.18, 0.12, 0.20], [0.25, 0.12, 0.15], [0.08, 0.07, 0.12], 0.6],
  [20.6, ...NIGHT],
  [24.0, ...NIGHT]
];
var DEG = Math.PI / 180;
function lerp3(a: Vec3, b: Vec3, t: number): Vec3 { return [a[0] + (b[0] - a[0]) * t, a[1] + (b[1] - a[1]) * t, a[2] + (b[2] - a[2]) * t]; }
function scale3(a: Vec3, k: number): Vec3 { return [a[0] * k, a[1] * k, a[2] * k]; }
function smooth01(x: number) { x = Math.min(1, Math.max(0, x)); return x * x * (3 - 2 * x); }
function dir(az: number, el: number): Vec3 { return [Math.sin(az) * Math.cos(el), Math.sin(el), Math.cos(az) * Math.cos(el)]; }
function norm3(v: Vec3): Vec3 { var l = Math.hypot(v[0], v[1], v[2]) || 1; return [v[0] / l, v[1] / l, v[2] / l]; }

export function palette(h: number) {
  h = ((h % 24) + 24) % 24;
  var i = 0; while (i < KEYS.length - 2 && KEYS[i + 1]![0] <= h) i++;
  var A = KEYS[i]!, B = KEYS[i + 1]!, t = smooth01((h - A[0]) / (B[0] - A[0] || 1));
  // sun: rises ~06:06, sets ~18:42, peaks at 62 deg; kept near the view axis so dawn/sunset fall inside the window
  var df = (h - 6.1) / 12.6;
  var sunElDeg = Math.sin(Math.PI * df) * 62;
  var sunDir = dir(0.55 * (df - 0.5), sunElDeg * DEG);
  var sunVis = smooth01((sunElDeg + 2) / 5);
  var low = smooth01((sunElDeg - 2) / 22);
  var sunCol = scale3(lerp3([1.6, 0.62, 0.26], [1.45, 1.38, 1.22], low), sunVis);
  // moon: up ~18:30–06:30 on a low arc so it reads inside the window
  var mf = (((h - 18.5) % 24) + 24) % 24 / 12;
  var moonElDeg = Math.sin(Math.PI * mf) * 20;
  var moonDir = dir(0.45 * (0.5 - mf), moonElDeg * DEG);
  var moonVis = smooth01((moonElDeg + 1) / 4) * (1 - smooth01((sunElDeg + 4) / 6));
  var moonCol = scale3([0.36, 0.42, 0.55], moonVis);
  var w = sunVis;
  var keyDir = norm3([sunDir[0] * w + moonDir[0] * (1 - w), Math.max(0.06, sunDir[1] * w + moonDir[1] * (1 - w)), sunDir[2] * w + moonDir[2] * (1 - w)]);
  var keyCol = [sunCol[0] + moonCol[0] * 0.9, sunCol[1] + moonCol[1] * 0.9, sunCol[2] + moonCol[2] * 0.9];
  var mist = Math.exp(-Math.pow((h - 6.5) / 1.1, 2));
  return {
    zen: lerp3(A[1], B[1], t), hor: lerp3(A[2], B[2], t), glow: lerp3(A[3], B[3], t), amb: lerp3(A[4], B[4], t),
    stars: A[5] + (B[5] - A[5]) * t, night: 1 - smooth01((sunElDeg + 8) / 12), mist: mist,
    sunDir: sunDir, sunCol: sunCol, sunElDeg: sunElDeg, moonDir: moonDir, moonCol: moonCol, keyDir: keyDir, keyCol: keyCol
  };
}
