export function mulberry32(seed: number) {
  var a = seed >>> 0;
  return function () {
    a = (a + 0x6D2B79F5) >>> 0;
    var t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

export function buildGrassBladeMesh() {
  // [side (-1..1), height t (0..1), spineFold]
  var verts = new Float32Array([
    -1.0, 0.00, 0.0,
     1.0, 0.00, 0.0,
    -0.86, 0.34, 0.25,
     0.86, 0.34, 0.25,
    -0.46, 0.68, 0.40,
     0.46, 0.68, 0.40,
     0.00, 1.00, 0.20
  ]);
  var idx = new Uint16Array([
    0, 1, 2,  1, 3, 2,
    2, 3, 4,  3, 5, 4,
    4, 5, 6
  ]);
  return { verts: verts, idx: idx, triCount: 5 };
}

// 3D pointy-petal wildflower cup: 5 petals = 5 triangles around a raised center
export function buildFlowerMesh() {
  var verts = [0, 0.06, 0];
  var idx: number[] = [];
  var petals = 5;
  for (var i = 0; i < petals; i++) {
    var a0 = (i / petals) * Math.PI * 2;
    var a1 = ((i + 0.5) / petals) * Math.PI * 2;
    var a2 = ((i + 1.0) / petals) * Math.PI * 2;
    var b = verts.length / 3;
    verts.push(Math.cos(a0) * 0.45, 0.14, Math.sin(a0) * 0.45);
    verts.push(Math.cos(a1) * 1.00, 0.28, Math.sin(a1) * 1.00);
    verts.push(Math.cos(a2) * 0.45, 0.14, Math.sin(a2) * 0.45);
    idx.push(0, b, b + 1, 0, b + 1, b + 2);
  }
  return { verts: new Float32Array(verts), idx: new Uint16Array(idx), triCount: petals * 2 };
}

// ==========================================================================
// Instance Data Generators (called once at init)
// ==========================================================================

// Meadow camera, shared by the terrain, motes and precipitation: `climb` and
// `pitch` are what a fully scrolled list adds to the eye height and the tilt.
export const MEADOW_CAMERA = { eye: 0.82, climb: 1.3, tilt: 0.09, pitch: 0.07, far: 400 };

// The valley behind the knoll, in metres from the eye. `drop` is how far the
// valley floor lies below it and `rise` how quickly the far slope tilts up to face it.
export const MEADOW_VALLEY = { drop: 12, rise: 0.0007 };

// Gravel lane: x = LANE.x + bend (z - LANE.z)^2 + twist (z - LANE.z)^3. It enters
// low on the right, turns on the left flank, climbs back right and returns over the crest.
export const MEADOW_LANE = { x: -29, z: 85, bend: 0.0936, twist: -0.001248 };

// Sweeping folds of the valley: depth, diagonal lean, wave, phase.
export const MEADOW_FOLDS = [
  [37, 0.34, 0.05, 0.4], [43, -0.22, 0.06, 2.3], [51, 0.3, 0.05, 4.4], [60, -0.16, 0.045, 1.2],
  [92, 0.42, 0.06, 3.3], [118, 0.3, 0.05, 5.2], [143, -0.2, 0.045, 0.9]
];

function foldAt(j: number, th: number) {
  var k = MEADOW_FOLDS[j]!;
  return k[0]! * (1 + k[1]! * th + k[2]! * Math.sin(4.2 * th + k[3]!));
}

function laneAt(z: number) {
  var d = z - MEADOW_LANE.z;
  return MEADOW_LANE.x + d * d * (MEADOW_LANE.bend + MEADOW_LANE.twist * d);
}

// Unit lathe shared by cypresses and shrubs: rings on the unit circle at height t.
// The vertex shader gives it a flame or a bush outline and ruffles every tier.
export function buildCypressMesh() {
  var rings = [0.00, 0.09, 0.21, 0.34, 0.47, 0.60, 0.73, 0.86];
  var sides = 6, verts: number[] = [], idx: number[] = [];
  for (var r = 0; r < rings.length; r++) {
    for (var s = 0; s < sides; s++) {
      var a = ((s + 0.5 * (r % 2)) / sides) * Math.PI * 2;
      verts.push(Math.cos(a), rings[r]!, Math.sin(a));
    }
  }
  var tip = verts.length / 3;
  verts.push(0, 1, 0);
  for (var b = 0; b < rings.length; b++) {
    for (var k = 0; k < sides; k++) {
      var p = b * sides + k, q = b * sides + (k + 1) % sides;
      if (b === rings.length - 1) idx.push(p, q, tip);
      else idx.push(p, q, p + sides, q, q + sides, p + sides);
    }
  }
  return { verts: new Float32Array(verts), idx: new Uint16Array(idx), triCount: idx.length / 3 };
}

export function generateMeadowInstances() {
  var rnd = mulberry32(2611301);
  var GRASS_N = 5760;
  var gPos = new Float32Array(GRASS_N * 4);
  var gVar = new Float32Array(GRASS_N * 4);
  for (var i = 0; i < GRASS_N; i++) {
    var u = (i + rnd()) / GRASS_N;
    // Blades melt into the knoll by ~11 m (15 m from the raised camera), so none are spent beyond it.
    var z = 0.75 + 13.25 * Math.pow(u, 1.5);
    var spread = z * 0.82 + 0.9;
    gPos[i * 4 + 0] = (rnd() * 2 - 1) * spread;
    gPos[i * 4 + 1] = z;
    gPos[i * 4 + 2] = 0.15 + 0.26 * Math.pow(rnd(), 0.75);
    gPos[i * 4 + 3] = 0.012 + 0.012 * rnd();
    gVar[i * 4 + 0] = rnd() * Math.PI * 2;       // yaw
    gVar[i * 4 + 1] = 0.08 + 0.32 * rnd();       // lean
    gVar[i * 4 + 2] = rnd();                     // hue seed
    gVar[i * 4 + 3] = rnd();                     // flutter phase
  }

  var FLOWER_N = 200;
  var fPos = new Float32Array(FLOWER_N * 4);
  var fVar = new Float32Array(FLOWER_N * 4);
  for (var j = 0; j < FLOWER_N; j++) {
    var zf = 1.5 + 8.0 * Math.pow(rnd(), 1.2);
    fPos[j * 4 + 0] = (rnd() * 2 - 1) * (zf * 0.72 + 0.5);
    fPos[j * 4 + 1] = zf;
    fPos[j * 4 + 2] = 0.20 + 0.18 * rnd();
    fPos[j * 4 + 3] = 0.013 + 0.010 * rnd();
    fVar[j * 4 + 0] = rnd() * Math.PI * 2;
    fVar[j * 4 + 1] = rnd();
    fVar[j * 4 + 2] = rnd();
  }

  // Cypresses line the lane in groves of two to four with a shorter pause between
  // them, on both sides where it turns on the left flank. Low olive scrub knits
  // every grove to the ground, so no tree stands alone.
  var pos: number[] = [], vari: number[] = [];
  function tree(x: number, z: number, h: number, r: number, shrub: number) {
    pos.push(x, z, h, r);
    vari.push(rnd(), (rnd() - 0.5) * 0.05, shrub, 0);
  }
  var walked = 0, next = 0.8, grove = 3;
  for (var lz = 58; lz < 154; lz += 0.1) {
    var x0 = laneAt(lz), x1 = laneAt(lz + 0.1), dx = x1 - x0, len = Math.hypot(dx, 0.1);
    walked += len;
    if (walked < next) continue;
    var nx = -0.1 / len, nz = dx / len;          // left of travel: outside the bend
    var turn = lz > 72 && lz < 102, off = 2.9 + 0.8 * rnd();
    var h = 4.4 + 5.0 * rnd();
    tree(x0 + nx * off, lz + nz * off, h, 0.60 + 0.045 * h * (0.6 + 0.8 * rnd()), 0);
    if (turn || rnd() < 0.35) {
      var h2 = 4.0 + 4.6 * rnd(), off2 = 2.9 + 0.8 * rnd();
      tree(x0 - nx * off2, lz - nz * off2, h2, 0.58 + 0.045 * h2 * (0.6 + 0.8 * rnd()), 0);
    }
    for (var u = 0; u < 2; u++) {
      var side = off + 0.5 + 1.3 * rnd(), jog = (rnd() - 0.5) * 2.6;
      tree(x0 + nx * side - nz * jog, lz + nz * side + nx * jog, 0.9 + 1.5 * rnd(), 0.6 + 0.6 * rnd(), 1);
    }
    grove--;
    next = walked + (grove > 0 ? 2.1 + 1.2 * rnd() : 5.0 + 2.2 * rnd());
    if (grove <= 0) grove = 2 + Math.floor(3 * rnd());
  }
  // Hedgerows fill the shaded creases behind three of the folds: a tall ragged row
  // with a lower one spilling in front of it, thinning out towards both ends.
  var hedges = [[1, -0.62, -0.10, 46], [2, 0.08, 0.62, 50], [3, -0.60, -0.28, 18]];
  for (var m = 0; m < hedges.length; m++) {
    var hedge = hedges[m]!, n = hedge[3]!, swell = rnd() * 6;
    for (var e = 0; e < n; e++) {
      var t = (e + 1.6 * rnd() - 0.3) / n, th = hedge[1]! + (hedge[2]! - hedge[1]!) * t;
      var front = e % 3 === 0, body = (0.30 + 0.70 * Math.sin(Math.PI * Math.min(1, Math.max(0, t)))) * (0.62 + 0.38 * Math.sin(17 * t + swell)) * (0.45 + 0.55 * rnd());
      var sz = foldAt(hedge[0]!, th) * (front ? 1.004 : 1.018 + 0.030 * rnd());
      tree(th * sz, sz, (front ? 0.7 : 1.0) + (front ? 0.8 : 2.4) * body, 0.55 + 0.8 * body + 0.3 * rnd(), 1);
    }
  }

  var MOTE_N = 90;
  var mPos = new Float32Array(MOTE_N * 4);
  var mVar = new Float32Array(MOTE_N * 4);
  for (var k = 0; k < MOTE_N; k++) {
    var zm = 1.8 + 14.0 * rnd();
    mPos[k * 4 + 0] = (rnd() * 2 - 1) * (zm * 0.65);
    mPos[k * 4 + 1] = -0.3 + 2.4 * rnd() - 0.12 * zm;
    mPos[k * 4 + 2] = zm;
    mPos[k * 4 + 3] = 0.024 + 0.028 * rnd();
    mVar[k * 4 + 0] = rnd();
    mVar[k * 4 + 1] = 0.4 + 0.8 * rnd();
    mVar[k * 4 + 2] = 0.25 + 0.45 * rnd();
    mVar[k * 4 + 3] = rnd();
  }

  return {
    grassN: GRASS_N, gPos: gPos, gVar: gVar, flowerN: FLOWER_N, fPos: fPos, fVar: fVar, moteN: MOTE_N, mPos: mPos, mVar: mVar,
    treeN: pos.length / 4, tPos: new Float32Array(pos), tVar: new Float32Array(vari)
  };
}

export function generateEarthOrbitInstances() {
  var rnd = mulberry32(2611305);
  var N = 140;
  var pos = new Float32Array(N * 4);
  var v = new Float32Array(N * 4);
  for (var i = 0; i < N; i++) {
    var z = 18.0 + rnd() * 60.0;
    pos[i * 4 + 0] = (rnd() * 2 - 1) * (z * 0.65);
    pos[i * 4 + 1] = 1.2 + rnd() * (z * 0.48);
    pos[i * 4 + 2] = z;
    pos[i * 4 + 3] = 0.06 + rnd() * 0.14;
    v[i * 4 + 0] = rnd();
    v[i * 4 + 1] = 0.15 + rnd() * 0.35;
    v[i * 4 + 2] = rnd();
    v[i * 4 + 3] = 0;
  }
  return { count: N, pos: pos, v: v };
}
