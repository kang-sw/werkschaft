function mulberry32(seed: number) {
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

// Indexed 3D skyscraper box with flat per-face normals (CCW in +Z-forward window space): 20 verts, 10 triangles
export function buildBoxMesh() {
  var faces = [
    // -Z camera-facing front
    { n: [0, 0, -1], p: [[-0.5, 0, -0.5], [0.5, 0, -0.5], [0.5, 1, -0.5], [-0.5, 1, -0.5]] },
    // +Z back
    { n: [0, 0, 1], p: [[0.5, 0, 0.5], [-0.5, 0, 0.5], [-0.5, 1, 0.5], [0.5, 1, 0.5]] },
    // -X left face (visible on right-side blocks x > 0)
    { n: [-1, 0, 0], p: [[-0.5, 0, 0.5], [-0.5, 0, -0.5], [-0.5, 1, -0.5], [-0.5, 1, 0.5]] },
    // +X right face (visible on left-side blocks x < 0)
    { n: [1, 0, 0], p: [[0.5, 0, -0.5], [0.5, 0, 0.5], [0.5, 1, 0.5], [0.5, 1, -0.5]] },
    // +Y roof
    { n: [0, 1, 0], p: [[-0.5, 1, -0.5], [0.5, 1, -0.5], [0.5, 1, 0.5], [-0.5, 1, 0.5]] }
  ];
  var data: number[] = [];
  var idx: number[] = [];
  for (var i = 0; i < faces.length; i++) {
    var f = faces[i]!, b = i * 4;
    for (var k = 0; k < 4; k++) {
      data.push(...f.p[k]!, ...f.n);
    }
    idx.push(b, b + 1, b + 2, b, b + 2, b + 3);
  }
  return { data: new Float32Array(data), idx: new Uint16Array(idx), triCount: 10 };
}

// Tapered 6-sided 3D tree trunk cylinder: 12 triangles
export function buildTrunkMesh() {
  var segs = 6;
  var data: number[] = [];
  var idx: number[] = [];
  for (var i = 0; i < segs; i++) {
    var a0 = (i / segs) * Math.PI * 2;
    var a1 = ((i + 1) / segs) * Math.PI * 2;
    var c0 = Math.cos(a0), s0 = Math.sin(a0);
    var c1 = Math.cos(a1), s1 = Math.sin(a1);
    var b = i * 4;
    // bottom radius 1.0, top radius 0.28
    data.push(c0 * 1.0, 0.0, s0 * 1.0, c0, 0.1, s0);
    data.push(c1 * 1.0, 0.0, s1 * 1.0, c1, 0.1, s1);
    data.push(c1 * 0.28, 1.0, s1 * 0.28, c1, 0.1, s1);
    data.push(c0 * 0.28, 1.0, s0 * 0.28, c0, 0.1, s0);
    idx.push(b, b + 1, b + 2, b, b + 2, b + 3);
  }
  return { data: new Float32Array(data), idx: new Uint16Array(idx), triCount: segs * 2 };
}

// Layered pointy-triangle pine bough whorl: 9 folded 3D pointy bough fronds = 18 triangles
export function buildPineBoughMesh() {
  var fronds = 9;
  var data: number[] = []; // [px, py, pz, nx, ny, nz, tip]
  var idx: number[] = [];
  for (var i = 0; i < fronds; i++) {
    var ang = (i / fronds) * Math.PI * 2;
    var ca = Math.cos(ang), sa = Math.sin(ang);
    var rx = -sa, rz = ca;
    var droop = (i % 2 === 0 ? -0.22 : -0.10);
    var rOut = (i % 2 === 0 ? 1.05 : 0.88);
    var halfW = 0.42;
    var b = i * 4;
    // 0: inner crown hub (high), 1: left shoulder, 2: right shoulder, 3: sharp outer pointy tip
    var p0: [number, number, number] = [0, 1.0, 0];
    var p1: [number, number, number] = [ca * 0.36 + rx * halfW, 0.24, sa * 0.36 + rz * halfW];
    var p2: [number, number, number] = [ca * 0.36 - rx * halfW, 0.24, sa * 0.36 - rz * halfW];
    var p3: [number, number, number] = [ca * rOut, droop, sa * rOut];
    // left face normal & right face normal for faceted crispness
    var nL: [number, number, number] = [ca * 0.45 + rx * 0.55, 0.68, sa * 0.45 + rz * 0.55];
    var nR: [number, number, number] = [ca * 0.45 - rx * 0.55, 0.68, sa * 0.45 - rz * 0.55];
    var nT: [number, number, number] = [ca * 0.65, 0.76, sa * 0.65];
    data.push(p0[0], p0[1], p0[2], nT[0], nT[1], nT[2], 0.05);
    data.push(p1[0], p1[1], p1[2], nL[0], nL[1], nL[2], 0.55);
    data.push(p2[0], p2[1], p2[2], nR[0], nR[1], nR[2], 0.55);
    data.push(p3[0], p3[1], p3[2], nT[0], nT[1], nT[2], 1.00);
    idx.push(b, b + 1, b + 3, b, b + 3, b + 2);
  }
  return { data: new Float32Array(data), idx: new Uint16Array(idx), triCount: fronds * 2 };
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

export function generateCityInstances() {
  var rnd = mulberry32(2611302);
  var bPos: number[] = [];
  var bDims: number[] = [];
  var lPos: number[] = [];
  var lVar: number[] = [];

  function addBox(x: number, baseY: number, z: number, h: number, w: number, d: number, seed: number, style: number) {
    bPos.push(x, baseY, z, h);
    bDims.push(w, d, seed, style);
  }

  // Sweeping panoramic metropolis along a wide river/boulevard vista (|x| >= 7.8):
  // near blocks stay low/mid-rise so the dramatic stepped skyscraper skyline, crowns & spires frame the sky!
  for (var row = 0; row < 26; row++) {
    var zBase = 13.0 + row * 4.8;
    var maxCols = row < 4 ? 3 : row < 12 ? 6 : 8;
    for (var side = -1; side <= 1; side += 2) {
      for (var col = 0; col < maxCols; col++) {
        if (row < 2 && col === 0 && rnd() < 0.45) continue;
        var x = side * (8.4 + col * 4.5 + (rnd() - 0.5) * 0.8);
        var z = zBase + (rnd() - 0.5) * 1.2;
        var w = 2.5 + rnd() * 1.9;
        var d = 2.5 + rnd() * 1.9;
        // Graded skyline amphitheater: low near foreground (4..9), soaring landmark skyscrapers mid/far (12..30)
        var nearCap = Math.min(1.0, (row + 0.6) / 4.2);
        var midPeak = Math.exp(-Math.pow((row - 7.5) / 6.0, 2));
        var colPeak = Math.exp(-Math.pow((col - 1.1) / 3.0, 2));
        var h = (3.8 + rnd() * 6.5 + (midPeak * 15.0 + colPeak * 9.0) * (0.40 + 0.78 * rnd())) * (0.45 + 0.55 * nearCap);
        if (row <= 1) h = Math.min(h, 8.2);
        var seed = rnd();
        var style = h > 15.5 ? 2.2 : rnd() < 0.58 ? 0.4 : 1.4;
        addBox(x, 0.0, z, h, w, d, seed, style);

        // Stepped architectural setback + rooftop crown spire + blinking aviation beacon
        if (h > 11.5 && rnd() < 0.75) {
          var sh = 1.6 + rnd() * 3.8;
          var sw = w * (0.55 + rnd() * 0.18);
          var sd = d * (0.55 + rnd() * 0.18);
          addBox(x, h, z, sh, sw, sd, seed + 0.17, style);
          var topY = h + sh;
          if (topY > 14.5 && rnd() < 0.72) {
            var spireH = 2.4 + rnd() * 4.8;
            addBox(x, topY, z, spireH, 0.16, 0.16, seed, 3.0);
            lPos.push(x, topY + spireH + 0.14, z, 0.28);
            lVar.push(0.0, 0.0, rnd(), rnd());
          } else if (topY > 13.0 && rnd() < 0.40) {
            lPos.push(x + sw * 0.42, topY + 0.18, z - sd * 0.42, 0.20);
            lVar.push(0.0, 0.0, rnd(), rnd());
          }
        }
      }
    }
  }

  // Iconic distant skyline across the central river horizon (z = 78..138) so the center vista has majestic landmark towers
  for (var k = 0; k < 28; k++) {
    var xd = (k - 13.5) * 3.8 + (rnd() - 0.5) * 1.4;
    var zd = 82.0 + rnd() * 46.0;
    var centerPeak = Math.exp(-Math.pow(xd / 16.0, 2));
    var hd = 9.0 + rnd() * 14.0 + centerPeak * (10.0 + rnd() * 14.0);
    var wd = 2.8 + rnd() * 2.2;
    var sd2 = rnd();
    var st2 = hd > 20.0 ? 2.2 : rnd() < 0.5 ? 0.5 : 1.4;
    addBox(xd, 0.0, zd, hd, wd, wd, sd2, st2);
    if (hd > 18.0 && rnd() < 0.65) {
      var spH = 3.0 + rnd() * 6.0;
      addBox(xd, hd, zd, spH, 0.20, 0.20, sd2, 3.0);
      lPos.push(xd, hd + spH + 0.16, zd, 0.32);
      lVar.push(0.0, 0.0, rnd(), rnd());
    }
  }

  // Moving avenue traffic light streaks along riverside avenues (headlights oncoming + taillights receding)
  var lanes = [-6.2, -5.8, 5.8, 6.2, -10.6, 10.6];
  for (var t = 0; t < 180; t++) {
    var laneIdx = t % lanes.length;
    var lx = lanes[laneIdx]! + (rnd() - 0.5) * 0.14;
    var isHead = (laneIdx % 2 === 0);
    lPos.push(lx, 0.28, 10.0, 0.18 + rnd() * 0.08);
    lVar.push(isHead ? 1.0 : 2.0, 6.0 + rnd() * 7.0, rnd(), 105.0);
  }

  return {
    bldgN: bPos.length / 4,
    bPos: new Float32Array(bPos),
    bDims: new Float32Array(bDims),
    lightN: lPos.length / 4,
    lPos: new Float32Array(lPos),
    lVar: new Float32Array(lVar)
  };
}

export function generateForestInstances() {
  var rnd = mulberry32(2611304);
  var tPos: number[] = [];
  var tVar: number[] = [];
  var bPos: number[] = [];
  var bVar: number[] = [];

  function addTree(x: number, z: number, h: number, trunkR: number, tiers: number) {
    var seed = rnd();
    var phase = rnd();
    tPos.push(x, z, h * 0.88, trunkR);
    tVar.push((rnd() - 0.5) * 0.18, (rnd() - 0.5) * 0.18, seed, phase);
    for (var i = 0; i < tiers; i++) {
      var frac = i / Math.max(1, tiers - 1); // 0 bottom, 1 crown apex
      var yOff = h * (0.20 + frac * 0.72);
      var rad = h * (0.29 * (1.0 - frac * 0.72)) * (0.88 + 0.24 * rnd());
      var tierH = h * (0.26 * (1.0 - frac * 0.42));
      bPos.push(x, z, yOff, rad);
      bVar.push(tierH, rnd() * Math.PI * 2, frac, seed);
    }
  }

  // 1. Near framing pine giants flanking the central glade (keep |x| > 2.2 so vista stays open)
  for (var i = 0; i < 24; i++) {
    var side = (i % 2 === 0) ? -1 : 1;
    var z = 3.6 + (i / 24) * 11.5 + rnd() * 0.9;
    var x = side * (2.3 + Math.pow(rnd(), 0.7) * 6.5);
    var h = 5.4 + rnd() * 4.4;
    addTree(x, z, h, 0.15 + rnd() * 0.09, 6);
  }

  // 2. Mid-ground layered woodland grove (z = 13..38)
  for (var j = 0; j < 76; j++) {
    var zm = 13.0 + Math.pow(rnd(), 0.95) * 26.0;
    var spread = zm * 0.65 + 4.0;
    var xm = (rnd() * 2 - 1) * spread;
    // keep a winding narrow glade opening right down the center for visual depth
    if (Math.abs(xm - Math.sin(zm * 0.14) * 1.4) < 1.35 && zm < 26.0) {
      xm += (xm >= 0 ? 1.9 : -1.9);
    }
    var hm = 4.6 + rnd() * 4.8;
    addTree(xm, zm, hm, 0.13 + rnd() * 0.08, 6);
  }

  // 3. Distant misty treeline ridges (z = 38..68)
  for (var k = 0; k < 76; k++) {
    var zd = 38.0 + rnd() * 30.0;
    var xd = (rnd() * 2 - 1) * (zd * 0.68 + 6.0);
    var hd = 5.5 + rnd() * 6.0;
    addTree(xd, zd, hd, 0.16 + rnd() * 0.08, 5);
  }

  // Forest-floor fern blades & grass tufts anchored on forestH
  var FERN_N = 3200;
  var fPos = new Float32Array(FERN_N * 4);
  var fVar = new Float32Array(FERN_N * 4);
  for (var f = 0; f < FERN_N; f++) {
    var zf = 0.95 + 19.5 * Math.pow(rnd(), 1.45);
    var xf = (rnd() * 2 - 1) * (zf * 0.72 + 1.0);
    fPos[f * 4 + 0] = xf;
    fPos[f * 4 + 1] = zf;
    fPos[f * 4 + 2] = 0.24 + 0.34 * rnd();
    fPos[f * 4 + 3] = 0.026 + 0.024 * rnd();
    fVar[f * 4 + 0] = rnd() * Math.PI * 2;
    fVar[f * 4 + 1] = 0.26 + 0.48 * rnd();
    fVar[f * 4 + 2] = rnd();
    fVar[f * 4 + 3] = rnd();
  }

  // Drifting woodland dust motes / nocturnal fireflies
  var MOTE_N = 80;
  var mPos = new Float32Array(MOTE_N * 4);
  var mVar = new Float32Array(MOTE_N * 4);
  for (var m = 0; m < MOTE_N; m++) {
    var zm2 = 2.6 + 18.0 * rnd();
    mPos[m * 4 + 0] = (rnd() * 2 - 1) * (zm2 * 0.45 + 0.8);
    mPos[m * 4 + 1] = 0.45 + 4.0 * rnd();
    mPos[m * 4 + 2] = zm2;
    mPos[m * 4 + 3] = 0.022 + 0.024 * rnd();
    mVar[m * 4 + 0] = rnd();
    mVar[m * 4 + 1] = 0.35 + 0.75 * rnd();
    mVar[m * 4 + 2] = 0.30 + 0.50 * rnd();
    mVar[m * 4 + 3] = rnd();
  }

  return {
    trunkN: tPos.length / 4, tPos: new Float32Array(tPos), tVar: new Float32Array(tVar),
    boughN: bPos.length / 4, bPos: new Float32Array(bPos), bVar: new Float32Array(bVar),
    fernN: FERN_N, fPos: fPos, fVar: fVar,
    moteN: MOTE_N, mPos: mPos, mVar: mVar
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
