// seoul-river (서울 한강): elevated south-bank view across the Han River to a
// box/stepped-tower skyline, Namsan with N Seoul Tower, Bukhansan behind, and a
// multi-span steel-arch bridge receding to the far bank.
// Baked (4x rotated-grid supersampled): analytic water plane, 64 m city-cell
// DDA with exact ray/box hits (crisp edges, band-limited window grids),
// sphere-traced bridge + tower SDFs, heightfield terrain; the river's planar
// mirror is ray-traced into the (otherwise unused) fg layer.
// Live: mirror lookup distorted by ripples and rain rings with Fresnel and live
// sky, night window/bridge/tower/expressway lights with bloom, city horizon glow.
//
// PORT: lands as agents-plugin-tool/frontend/src/scenery/ground-tiled-seoul-river.ts.

const BAKE = `
const float RZ0 = -140.0, RZ1 = -1240.0, GROUND = 8.0, CS = 64.0;
const vec2 NAM = vec2(150.0, -3600.0);
const float TB = 232.0;                    // N Seoul Tower base (shaft buried 30 m)
const vec2 BR_A = vec2(-330.0, -150.0);    // arch bridge: south abutment
const vec2 BU = vec2(0.24127, -0.97046);   // along-bridge unit (to (-60,-1236))
const vec2 BV = vec2(0.97046, 0.24127);
const float BL = 1119.06, NSPAN = 8.0, SPAN = 139.88;
vec3 safeInv(vec3 d) {
  return 1.0 / vec3(abs(d.x) < 1e-6 ? 1e-6 : d.x, abs(d.y) < 1e-6 ? 1e-6 : d.y, abs(d.z) < 1e-6 ? 1e-6 : d.z);
}
vec2 boxSpan(vec3 ro, vec3 ird, vec3 lo, vec3 hi) {
  vec3 t0 = (lo - ro) * ird, t1 = (hi - ro) * ird;
  vec3 tn = min(t0, t1), tf = max(t0, t1);
  return vec2(max(max(tn.x, tn.y), tn.z), min(min(tf.x, tf.y), tf.z));
}
// ------------------------------------------------------------------ terrain
float bump(vec2 p, vec2 c, vec2 s, float h) { vec2 d = (p - c) / s; return h * exp(-dot(d, d)); }
float namsanH(vec2 p) {
  vec2 d = (p - NAM) * vec2(0.8, 1.35);
  float r2 = dot(d, d);
  return 228.0 * exp(-r2 / 409600.0) + 18.0 * fbm(p / 240.0 + 2.7, 3) * exp(-r2 / 810000.0);
}
float hillsH(vec2 p) {
  float h = bump(p, vec2(-900.0, -6900.0), vec2(800.0, 560.0), 300.0)
          + bump(p, vec2(-2300.0, -6300.0), vec2(520.0, 700.0), 270.0)
          + bump(p, vec2(2700.0, -6800.0), vec2(1100.0, 700.0), 150.0)
          + bump(p, vec2(-4600.0, -4300.0), vec2(900.0, 900.0), 110.0);
  return h * (0.85 + 0.3 * fbm(p / 420.0, 3));
}
float ridgesH(vec2 p, int oct) {
  float far = smoothstep(9200.0, 12800.0, -p.y);
  if (far <= 0.0) return 0.0;
  vec2 q = p / 2300.0;
  q += 0.25 * vec2(fbm(q * 0.6 + 3.3, 2), fbm(q * 0.6 + 8.1, 2));
  float a = erodedFbm(q + vec2(3.1, 7.7), oct);
  float r = 1.0 - abs(vnoise(q * 0.65 + 1.3));
  return far * (330.0 + 300.0 * a + 380.0 * r * r);
}
float riverMask(float z) { return smoothstep(RZ1 - 8.0, RZ1 + 8.0, z) * (1.0 - smoothstep(RZ0 - 8.0, RZ0 + 8.0, z)); }
float parkMask(vec2 p) { return smoothstep(-1292.0, -1282.0, p.y) * (1.0 - smoothstep(-1258.0, -1250.0, p.y)); }
float treesH(vec2 p) {
  float m = parkMask(p);
  if (m <= 0.0) return 0.0;
  float c = 0.5 + 0.5 * vnoise(p / vec2(11.0, 8.0));
  float clump = smoothstep(-0.25, 0.25, vnoise(p / 90.0 + 5.0));
  return m * clump * 11.0 * sqrt(smoothstep(0.3, 0.8, c));
}
float terrH(vec2 p, int oct) {
  return mix(GROUND, -4.0, riverMask(p.y)) + treesH(p) + namsanH(p) + hillsH(p) + ridgesH(p, oct);
}
float traceTerrain(vec3 ro, vec3 rd, float tMax) {
  if (rd.z > -1e-3) return 1e9;
  float t = max((RZ1 + 12.0 - ro.z) / rd.z, 1.0), lastT = t;
  bool hit = false;
  for (int i = 0; i < 300; i++) {
    if (t > tMax) return 1e9;
    vec3 p = ro + rd * t;
    float h = p.y - terrH(p.xz, octFor(2300.0, t, uPix, 3, 7));
    if (h < 0.0) { hit = true; break; }
    if (p.y > 1250.0 && rd.y > 0.0) return 1e9;
    lastT = t;
    t += max(h * 0.6, t * 0.007);
    if (t > 32000.0) return 1e9;
  }
  if (!hit) return 1e9;
  float a = lastT, b = t;
  for (int i = 0; i < 6; i++) {
    float m = 0.5 * (a + b);
    vec3 p = ro + rd * m;
    if (p.y - terrH(p.xz, octFor(2300.0, m, uPix, 3, 8)) < 0.0) b = m; else a = m;
  }
  return 0.5 * (a + b);
}
// --------------------------------------------------------------------- city
struct Bld { vec3 lo; vec3 hi; vec3 lo2; vec3 hi2; float type; float seed; };
// type: 0 none, 1 apartment slab, 2 glass tower, 3 mid-rise, 4 office slab
Bld building(vec2 cell) {
  Bld b = Bld(vec3(0.0), vec3(0.0), vec3(0.0), vec3(0.0), 0.0, 0.0);
  vec2 c = (cell + 0.5) * CS;
  if (c.y > -1310.0 || c.y < -8800.0 || abs(c.x) > 7200.0) return b;
  float h0 = hash12(cell * 1.7 + 31.0), h1 = hash12(cell + 91.3), h2 = hash12(cell * 2.3 + 7.1);
  b.seed = hash12(cell + 151.7);
  float bumps = namsanH(c) + hillsH(c);
  if (bumps > 26.0) return b;                       // forested slopes stay green
  float base = GROUND + bumps, d = -1300.0 - c.y;
  float cl = max(1.0 - length((c - vec2(-800.0, -2200.0)) / vec2(460.0, 400.0)), 0.0);
  float cr = max(1.0 - length((c - vec2(620.0, -2750.0)) / vec2(400.0, 360.0)), 0.0);
  float cluster = max(cl, cr);
  vec2 hf; float H; vec2 off = vec2(0.0);
  if (cluster > 0.0 && h0 < 0.3 + 0.6 * cluster) {
    b.type = h1 < 0.72 ? 2.0 : 4.0;
    hf = vec2(13.0 + 11.0 * h1, 13.0 + 11.0 * h2);
    H = 80.0 + 200.0 * cluster * (0.35 + 0.65 * h2);
  } else if (d < 560.0 && h0 < 0.84) {
    vec2 cx = floor(cell / vec2(4.0, 3.0));
    float hc = hash12(cx + 17.0);
    b.type = 1.0;
    hf = vec2(21.0 + 5.0 * hc, 6.5 + 1.5 * h2);
    if (hash12(cx + 3.3) > 0.78) hf = hf.yx;        // some complexes face sideways
    H = (15.0 + floor(10.0 * hc + 2.0 * h1)) * 2.8 + 3.0;
  } else {
    if (h0 > 0.9) return b;                         // plazas / parks
    b.type = h0 > 0.79 ? 4.0 : 3.0;
    hf = vec2(10.0 + 14.0 * h1, 10.0 + 14.0 * h2);
    H = b.type == 4.0 ? 48.0 + 50.0 * h2 : 12.0 + 32.0 * h2 * h2;
    H *= mix(0.55, 1.0, 1.0 - smoothstep(4200.0, 7200.0, d));
  }
  hf = min(hf, vec2(CS * 0.5 - 5.0));
  vec2 slack = CS * 0.5 - 5.0 - hf;
  off = (vec2(hash12(cell + 5.5), hash12(cell + 9.9)) - 0.5) * 2.0 * slack;
  vec2 cc = c + off;
  b.lo = vec3(cc.x - hf.x, base - 3.0, cc.y - hf.y);
  b.hi = vec3(cc.x + hf.x, base + H, cc.y + hf.y);
  if (b.type == 1.0) {                              // rooftop machine room
    b.lo2 = vec3(cc.x - 4.0, base + H, cc.y - 3.0);
    b.hi2 = vec3(cc.x + 4.0, base + H + 4.5, cc.y + 3.0);
  } else if (b.type == 2.0 && h1 > 0.3) {           // stepped setback crown
    vec2 s2 = hf * (0.55 + 0.2 * h2);
    b.lo2 = vec3(cc.x - s2.x, base + H, cc.y - s2.y);
    b.hi2 = vec3(cc.x + s2.x, base + H + H * (0.12 + 0.1 * h0), cc.y + s2.y);
  } else {
    b.lo2 = b.hi2 = vec3(cc.x, base + H, cc.y);
  }
  return b;
}
float boxRay(vec3 ro, vec3 ird, vec3 lo, vec3 hi, out vec3 n) {
  vec3 t0 = (lo - ro) * ird, t1 = (hi - ro) * ird;
  vec3 tn = min(t0, t1), tf = max(t0, t1);
  float a = max(max(tn.x, tn.y), tn.z), b = min(min(tf.x, tf.y), tf.z);
  if (a > b || b < 0.0 || any(greaterThanEqual(lo, hi))) return 1e9;
  n = a == tn.x ? vec3(-sign(ird.x), 0.0, 0.0) : a == tn.y ? vec3(0.0, -sign(ird.y), 0.0) : vec3(0.0, 0.0, -sign(ird.z));
  return a;
}
bool traceCity(vec3 ro, vec3 rd, float tMax, out float tHit, out vec3 nHit, out Bld bHit) {
  tHit = 1e9; nHit = vec3(0.0, 1.0, 0.0);
  bHit = Bld(vec3(0.0), vec3(0.0), vec3(0.0), vec3(0.0), 0.0, 0.0);
  if (rd.z > -1e-4) return false;
  vec3 ird = safeInv(rd);
  float t = max((-1300.0 - ro.z) / rd.z, 0.0);
  vec2 p = ro.xz + rd.xz * t;
  vec2 cell = floor(p / CS), st = sign(ird.xz);
  vec2 tDelta = abs(CS * ird.xz);
  vec2 tNext = ((cell + max(st, 0.0)) * CS - ro.xz) * ird.xz;
  for (int i = 0; i < 240; i++) {
    if (t > tMax) return false;
    float y = ro.y + rd.y * t;
    if (y > 345.0 && rd.y >= 0.0) return false;
    if (cell.y * CS < -8900.0 || abs(cell.x * CS) > 7400.0) return false;
    float tExit = min(tNext.x, tNext.y);
    Bld b = building(cell);
    if (b.type > 0.0) {
      vec3 n1, n2 = vec3(0.0);
      float ta = boxRay(ro, ird, b.lo, b.hi, n1);
      float tb = boxRay(ro, ird, b.lo2, b.hi2, n2);
      if (tb < ta) { ta = tb; n1 = n2; }
      if (ta < tMax && ta < 1e8) { tHit = ta; nHit = n1; bHit = b; return true; }
    }
    t = tExit;
    if (tNext.x < tNext.y) { tNext.x += tDelta.x; cell.x += st.x; } else { tNext.y += tDelta.y; cell.y += st.y; }
  }
  return false;
}
// ------------------------------------------------------------------- bridge
vec4 bridgeParts(vec3 p) {
  vec2 d = p.xz - BR_A;
  float s = dot(d, BU), w = dot(d, BV), y = p.y;
  float deck = sdBox(vec3(s - BL * 0.5, y - 11.5, w), vec3(BL * 0.5 + 16.0, 1.6, 12.0));
  float k = clamp(floor(s / SPAN + 0.5), 1.0, NSPAN - 1.0);
  float pier = sdBox(vec3(s - k * SPAN, y - 3.0, w), vec3(3.2, 7.5, 10.5));
  float sp = clamp(floor(s / SPAN), 0.0, NSPAN - 1.0);
  float ss = s - (sp + 0.5) * SPAN, x = ss / (SPAN * 0.5);
  float yc = 13.1 + 24.0 * (1.0 - x * x), slope = -48.0 * x / (SPAN * 0.5);
  float dc = (y - yc) / sqrt(1.0 + slope * slope);
  float rib = max(length(vec2(dc, abs(w) - 10.5)) - 1.3, abs(ss) - SPAN * 0.5);
  float kb = clamp(floor(ss / 30.0 + 0.5), -1.0, 1.0) * 30.0;
  float xb = kb / (SPAN * 0.5);
  float brace = sdBox(vec3(ss - kb, y - (13.1 + 24.0 * (1.0 - xb * xb)), w), vec3(0.8, 0.8, 10.5));
  return vec4(deck, pier, rib, brace);
}
float sdBridge(vec3 p) { vec4 d = bridgeParts(p); return min(min(d.x, d.y), min(d.z, d.w)); }
float traceBridge(vec3 ro, vec3 rd, float tMax) {
  vec2 bt = boxSpan(ro, safeInv(rd), vec3(-356.0, -3.0, -1262.0), vec3(-34.0, 38.6, -122.0));
  if (bt.x > bt.y || bt.y < 0.0 || bt.x > tMax) return 1e9;
  float t = max(bt.x, 0.0), tEnd = min(bt.y, tMax);
  for (int i = 0; i < 110; i++) {
    float d = sdBridge(ro + rd * t);
    if (d < max(0.02, t * uPix * 0.3)) return t;
    t += d * 0.85;
    if (t > tEnd) break;
  }
  return 1e9;
}
// -------------------------------------------------------------- N Seoul Tower
vec3 towerParts(vec3 p) {
  vec3 q = p - vec3(NAM.x, TB, NAM.y);
  float r = mix(7.6, 4.4, clamp(q.y / 134.0, 0.0, 1.0));
  float shaft = max(length(q.xz) - r, abs(q.y - 52.0) - 82.0);
  float pod = min(sdCyl(q - vec3(0.0, 140.0, 0.0), 13.0, 5.5), sdCyl(q - vec3(0.0, 150.0, 0.0), 15.0, 4.5));
  pod = min(pod, sdCyl(q - vec3(0.0, 158.0, 0.0), 9.0, 3.5));
  float mast = max(length(q.xz) - mix(2.4, 0.6, clamp((q.y - 160.0) / 76.0, 0.0, 1.0)), abs(q.y - 198.0) - 38.0);
  return vec3(shaft, pod, mast);
}
float sdTower(vec3 p) { vec3 d = towerParts(p); return min(d.x, min(d.y, d.z)); }
float traceTower(vec3 ro, vec3 rd, float tMax) {
  vec2 oc = ro.xz - NAM;
  float a = dot(rd.xz, rd.xz), b = dot(oc, rd.xz), c = dot(oc, oc) - 289.0;
  float disc = b * b - a * c;
  if (disc < 0.0 || a < 1e-8) return 1e9;
  float sq = sqrt(disc), t0 = (-b - sq) / a, t1 = (-b + sq) / a;
  if (t1 < 0.0 || t0 > tMax) return 1e9;
  float t = max(t0, 0.0), tEnd = min(t1, tMax);
  for (int i = 0; i < 80; i++) {
    float d = sdTower(ro + rd * t);
    if (d < max(0.02, t * uPix * 0.3)) return t;
    t += d * 0.9;
    if (t > tEnd) break;
  }
  return 1e9;
}
// ------------------------------------------------------------------ shading
vec3 lightBasic(vec3 alb, vec3 n, vec3 p, float ao) {
  float ndl = max(dot(n, uSunDir), 0.0);
  vec3 bounce = vec3(0.10, 0.10, 0.08) * max(0.5 - 0.5 * n.y, 0.0);
  return alb * (uSunColor * ndl * sampleCloudShadow(p.xz) * 0.52 + skyAmbient(n) * ao * 0.8 + bounce * 0.28);
}
Surf shadeWater(vec3 p, float t) {
  vec3 body = vec3(0.022, 0.040, 0.044);
  vec3 col = body * (skyAmbient(vec3(0.0, 1.0, 0.0)) * 0.9 + uSunColor * 0.10 * max(uSunDir.y, 0.0));
  return Surf(finishSurface(col, p), 1.0, t, 2.0, 0.0);
}
Surf shadeBridge(vec3 p, vec3 rd, float t) {
  float e = max(0.03, t * uPix * 0.5);
  vec3 n = normalize(vec3(sdBridge(p + vec3(e, 0.0, 0.0)) - sdBridge(p - vec3(e, 0.0, 0.0)),
    sdBridge(p + vec3(0.0, e, 0.0)) - sdBridge(p - vec3(0.0, e, 0.0)), sdBridge(p + vec3(0.0, 0.0, e)) - sdBridge(p - vec3(0.0, 0.0, e))));
  vec4 d = bridgeParts(p);
  bool steel = min(d.z, d.w) < min(d.x, d.y);
  vec3 alb = steel ? vec3(0.64, 0.66, 0.68) : vec3(0.40, 0.39, 0.37);
  vec3 col = lightBasic(alb, n, p, 1.0);
  vec3 r = reflect(rd, n);
  col += uSunColor * pow(max(dot(r, uSunDir), 0.0), 60.0) * (steel ? 0.25 : 0.05);
  float emi = 0.0, hbI = 0.0;
  if (steel) { emi = 0.8; hbI = 7.0; }
  else if (d.x < d.y) {
    float s = dot(p.xz - BR_A, BU), w = dot(p.xz - BR_A, BV);
    float f = fract(s / 30.0) - 0.5;
    if (n.y > 0.5) emi = 0.5 * smoothstep(7.0, 11.0, abs(w)) * exp(-f * f * 60.0);
    else { emi = 0.55 * (1.0 - smoothstep(0.2, 0.9, abs(p.y - 11.0))); hbI = 7.0; }
  }
  return Surf(finishSurface(col, p), 1.0, t, 4.0 + hbI / 8.0, emi);
}
Surf shadeTower(vec3 p, vec3 rd, float t) {
  float e = max(0.03, t * uPix * 0.5);
  vec3 n = normalize(vec3(sdTower(p + vec3(e, 0.0, 0.0)) - sdTower(p - vec3(e, 0.0, 0.0)),
    sdTower(p + vec3(0.0, e, 0.0)) - sdTower(p - vec3(0.0, e, 0.0)), sdTower(p + vec3(0.0, 0.0, e)) - sdTower(p - vec3(0.0, 0.0, e))));
  vec3 d = towerParts(p);
  bool pod = d.y < min(d.x, d.z);
  vec3 alb = pod ? vec3(0.34, 0.36, 0.40) : vec3(0.72, 0.72, 0.70);
  vec3 col = lightBasic(alb, n, p, 1.0);
  if (pod) {
    vec3 r = reflect(rd, n);
    col = mix(col, sampleBakedSky(normalize(vec3(r.x, max(r.y, 0.03), r.z))) * 0.55, 0.35);
  }
  return Surf(finishSurface(col, p), 1.0, t, 6.0 + (pod ? 7.0 : 0.0) / 8.0, pod ? 0.95 : 0.5);
}
Surf shadeBld(vec3 p, vec3 rd, float t, vec3 n, Bld b) {
  float type = b.type, hb = b.seed;
  bool roof = n.y > 0.5;
  vec3 wall, glass; float Fh, Bw, lit, refl, matId; vec2 ws;
  if (type == 1.0) {
    wall = mix(vec3(0.66, 0.63, 0.57), vec3(0.76, 0.74, 0.70), hb); glass = vec3(0.16, 0.19, 0.22);
    Fh = 2.8; Bw = 3.4; ws = vec2(0.86, 0.52); lit = 0.62; refl = 0.12; matId = 3.0;
  } else if (type == 2.0) {
    wall = mix(vec3(0.24, 0.29, 0.33), vec3(0.34, 0.38, 0.40), hb); glass = vec3(0.10, 0.14, 0.18);
    Fh = 4.0; Bw = 1.7; ws = vec2(0.86, 0.80); lit = 0.42; refl = 0.55; matId = 5.0;
  } else if (type == 4.0) {
    wall = vec3(0.56, 0.56, 0.54) * (0.85 + 0.3 * hb); glass = vec3(0.12, 0.15, 0.18);
    Fh = 3.8; Bw = 3.0; ws = vec2(1.0, 0.52); lit = 0.5; refl = 0.3; matId = 5.0;
  } else {
    wall = mix(vec3(0.56, 0.50, 0.43), vec3(0.64, 0.63, 0.61), hb) * (0.8 + 0.35 * fract(hb * 7.3)); glass = vec3(0.13, 0.15, 0.17);
    Fh = 3.3; Bw = 3.0; ws = vec2(0.5, 0.46); lit = 0.4; refl = 0.15; matId = 7.0;
  }
  vec3 ext = b.hi - b.lo;
  bool blank = type == 1.0 && (ext.x > ext.z ? abs(n.x) > 0.5 : abs(n.z) > 0.5);
  float mask = 0.0, emi = 0.0, hbI = floor(hb * 8.0);
  if (!roof && !blank) {
    float u = abs(n.x) > 0.5 ? p.z : p.x;
    float v = p.y - b.lo.y - 6.0;
    vec2 f = vec2(u / Bw, v / Fh);
    float ndv = max(abs(dot(n, rd)), 0.08);
    vec2 fp = vec2(t * uPix / (Bw * ndv), t * uPix / Fh);
    vec2 id = floor(f), g = f - id;
    vec2 mm = clamp((0.5 * ws - abs(g - 0.5)) / max(fp, 1e-4) + 0.5, 0.0, 1.0);
    float m = mm.x * mm.y, avg = ws.x * ws.y;
    float fade = smoothstep(0.3, 0.8, max(fp.x, fp.y));
    float on = step(hash12(id + vec2(hb * 811.0, hb * 133.0)), lit);
    mask = mix(m, avg, fade);
    emi = mix(m * on, avg * lit, fade);
    if (fade < 0.5) hbI = floor(hash12(id * 1.3 + hb * 59.0) * 8.0);
    if (v < 0.0) { mask = type == 3.0 ? 0.55 : 0.3; emi = type == 3.0 ? 0.45 : 0.15; }
  }
  vec3 alb = roof ? vec3(0.20, 0.20, 0.205) * (0.8 + 0.4 * hb) : mix(wall, glass, mask);
  float ao = 0.5 + 0.5 * smoothstep(0.0, 28.0, p.y - b.lo.y);
  vec3 col = lightBasic(alb, n, p, ao);
  if (!roof) {
    vec3 r = reflect(rd, n);
    r = normalize(vec3(r.x, max(r.y, 0.03), r.z));
    float fr = 0.04 + 0.96 * pow(1.0 - max(dot(n, -rd), 0.0), 5.0);
    col = mix(col, sampleBakedSky(r) * 0.6, mask * clamp(refl + fr, 0.0, 0.9));
    col += uSunColor * pow(max(dot(r, uSunDir), 0.0), 200.0) * mask * refl * sampleCloudShadow(p.xz) * 2.0;
  }
  return Surf(finishSurface(col, p), 1.0, t, matId + hbI / 8.0, emi);
}
Surf shadeTerrain(vec3 p, float t) {
  float e = max(1.5, t * uPix * 1.5);
  int oct = octFor(2300.0, t, uPix, 3, 9);
  float hx = terrH(p.xz + vec2(e, 0.0), oct) - terrH(p.xz - vec2(e, 0.0), oct);
  float hz = terrH(p.xz + vec2(0.0, e), oct) - terrH(p.xz - vec2(0.0, e), oct);
  vec3 n = normalize(vec3(-hx, 2.0 * e, -hz));
  float bumps = namsanH(p.xz) + hillsH(p.xz) + ridgesH(p.xz, 3);
  float nz = fbm(p.xz / 45.0, 3), nz2 = fbm(p.xz / 300.0, 2);
  vec3 alb = mix(vec3(0.085, 0.085, 0.09), vec3(0.14, 0.13, 0.12), 0.5 + 0.5 * nz);
  float matId = 1.0, emi = 0.0;
  if (p.z > RZ0 - 8.0) alb = vec3(0.16, 0.15, 0.13);
  else if (p.z > RZ1 - 14.0) alb = vec3(0.38, 0.36, 0.32);
  else if (parkMask(p.xz) > 0.0) {
    alb = mix(vec3(0.07, 0.10, 0.04), vec3(0.035, 0.06, 0.03), smoothstep(1.0, 4.0, treesH(p.xz))) * uSeasonTint.rgb;
  } else if (p.z > -1318.0 && p.z < -1296.0) {
    alb = vec3(0.06, 0.06, 0.065); matId = 8.0; emi = 0.5;
  } else {
    float forest = smoothstep(10.0, 34.0, bumps + 10.0 * nz2);
    vec3 forestCol = mix(vec3(0.030, 0.050, 0.026), vec3(0.060, 0.085, 0.040), 0.5 + 0.5 * fbm(p.xz / 30.0, 3)) * uSeasonTint.rgb;
    float rock = (1.0 - smoothstep(0.55, 0.8, n.y)) * smoothstep(380.0, 560.0, p.y + 80.0 * nz2);
    alb = mix(alb, forestCol, forest);
    alb = mix(alb, vec3(0.40, 0.385, 0.36) * (0.85 + 0.3 * nz), rock);
    if (forest > 0.5) matId = 9.0;
    emi = 0.2 * (1.0 - forest) * step(p.z, -1320.0);
  }
  alb *= mix(1.0, 0.75, uEnvB.y);
  vec3 col = lightBasic(alb, n, p, 1.0);
  return Surf(finishSurface(col, p), 1.0, t, matId, emi);
}
Surf traceOne(vec3 ro, vec3 rd) {
  float tBest = 1e9, kind = 0.0;
  if (rd.y < 0.0) {
    float tw = ro.y / -rd.y, z = ro.z + rd.z * tw;
    if (z < RZ0 && z > RZ1) { tBest = tw; kind = 2.0; }
    else if (z >= RZ0) { tBest = (ro.y - GROUND) / -rd.y; kind = 1.0; }
  }
  float tb = traceBridge(ro, rd, tBest);
  if (tb < tBest) { tBest = tb; kind = 4.0; }
  float tt = traceTower(ro, rd, tBest);
  if (tt < tBest) { tBest = tt; kind = 6.0; }
  float tc; vec3 nc; Bld bc;
  if (traceCity(ro, rd, tBest, tc, nc, bc)) { tBest = tc; kind = 3.0; }
  float tg = traceTerrain(ro, rd, tBest);
  if (tg < tBest) { tBest = tg; kind = 1.0; }
  if (kind == 0.0) return skySurf();
  vec3 p = ro + rd * tBest;
  if (kind == 2.0) return shadeWater(p, tBest);
  if (kind == 4.0) return shadeBridge(p, rd, tBest);
  if (kind == 6.0) return shadeTower(p, rd, tBest);
  if (kind == 3.0) return shadeBld(p, rd, tBest, nc, bc);
  return shadeTerrain(p, tBest);
}
const vec2 RG[4] = vec2[4](vec2(0.125, 0.375), vec2(-0.375, 0.125), vec2(0.375, -0.125), vec2(-0.125, -0.375));
// aux packs emission (5 bits) and a hue class (3 bits) for the live light layer.
// Layer 1 (this scene has no foreground): the river's planar reflection,
// ray-traced at bake time (2 rotated-grid samples) from each water hit along
// the flat-mirror ray. Live chop only distorts the lookup; emission packs into
// aux like the bg layer so reflected lights stay live. Sky reflections are
// left uncovered (cov 0) for the live sky.
Surf traceMirror(vec3 ro, vec3 rd) {
  vec3 dx = uRight * (2.0 * uTan.x / uRes.x), dy = uUp * (2.0 * uTan.y / uRes.y);
  vec3 acc = vec3(0.0);
  float cov = 0.0, emi = 0.0, mat = 0.0, n = 0.0, tW = 1e5;
  for (int i = 0; i < 4; i += 3) {
    vec3 d = normalize(rd + dx * RG[i].x + dy * RG[i].y);
    Surf s = traceOne(ro, d);
    if (s.cov <= 0.0 || s.mat != 2.0) continue;
    n += 1.0; tW = min(tW, s.t);
    vec3 p = ro + d * s.t, r = vec3(d.x, -d.y, d.z);
    Surf m = traceOne(p + r * 0.05, r);
    if (m.cov <= 0.0) continue;
    acc += m.col; cov += 1.0; emi += m.aux;
    if (mat == 0.0) mat = m.mat;
  }
  if (cov == 0.0) return Surf(vec3(0.0), 0.0, tW, 0.0, 0.0);
  float hbI = floor(fract(mat) * 8.0 + 0.5);
  float aux = (floor(clamp(emi / cov, 0.0, 1.0) * 31.0 + 0.5) * 8.0 + hbI) / 255.0;
  return Surf(acc / cov, cov / max(n, 1.0), tW, floor(mat), aux);
}
Surf traceLayer(vec3 ro, vec3 rd, int layer) {
  if (layer == 1) return traceMirror(ro, rd);
  vec3 dx = uRight * (2.0 * uTan.x / uRes.x), dy = uUp * (2.0 * uTan.y / uRes.y);
  vec3 acc = vec3(0.0);
  float cov = 0.0, emi = 0.0, tN = 1e5, mat = 0.0;
  for (int i = 0; i < 4; i++) {
    Surf s = traceOne(ro, normalize(rd + dx * RG[i].x + dy * RG[i].y));
    if (s.cov <= 0.0) continue;
    acc += s.col; cov += 1.0; emi += s.aux;
    if (s.t < tN) { tN = s.t; mat = s.mat; }
  }
  if (cov == 0.0) return skySurf();
  float hbI = floor(fract(mat) * 8.0 + 0.5);
  float aux = (floor(clamp(emi * 0.25, 0.0, 1.0) * 31.0 + 0.5) * 8.0 + hbI) / 255.0;
  return Surf(acc / cov, cov * 0.25, tN, floor(mat), aux);
}`;

const LIVE = `
const float TOWER_TOP = 468.0;
const vec2 BLOOM[8] = vec2[8](vec2(1.0, 0.0), vec2(0.0, 1.0), vec2(-1.0, 0.0), vec2(0.0, -1.0),
  vec2(0.7, 0.7), vec2(-0.7, 0.7), vec2(-0.7, -0.7), vec2(0.7, -0.7));
float lightsGate() { return max(smoothstep(0.12, 0.65, uLive.x), 0.3 * uLive.w); }
vec3 lightHue(float mat, float hb, vec3 P) {
  if (mat == 3.0) return mix(vec3(1.0, 0.68, 0.38), vec3(1.0, 0.84, 0.62), hb);
  if (mat == 5.0) return hb < 0.55 ? vec3(0.80, 0.90, 1.0) : hb < 0.8 ? vec3(0.45, 0.86, 1.0) : vec3(1.0, 0.82, 0.55);
  if (mat == 7.0) return hb < 0.6 ? vec3(1.0, 0.74, 0.45) : vec3(0.86, 0.92, 1.0);
  if (mat == 4.0) return hb > 0.5 ? mix(vec3(0.30, 0.82, 1.0), vec3(0.62, 0.48, 1.0), 0.5 + 0.5 * sin(P.z * 0.012 + uTime * 0.9)) : vec3(1.0, 0.66, 0.30);
  if (mat == 6.0) return hb > 0.5 ? vec3(1.0, 0.92, 0.78) : mix(vec3(0.30, 0.48, 1.0), vec3(0.72, 0.36, 1.0), 0.5 + 0.5 * sin(uTime * 0.35));
  if (mat == 1.0 || mat == 8.0) return vec3(1.0, 0.62, 0.28);
  return vec3(0.0);
}
vec3 emitAt(vec4 dp, vec3 P) {
  float mat = floor(dp.b * 255.0 + 0.5), a = floor(dp.a * 255.0 + 0.5);
  float e = floor(a / 8.0) / 31.0, hb = mod(a, 8.0) / 8.0;
  if (e <= 0.0) return vec3(0.0);
  if ((mat == 3.0 || mat == 7.0) && hb > 0.8) e *= step(-0.6, sin(uTime * 0.23 + hash12(floor(P.xy * 0.3) + floor(P.z * 0.3)) * 40.0));
  return lightHue(mat, hb, P) * e;
}
vec3 waterLive(vec3 col, vec3 d1, float t, vec2 uv) {
  vec3 P = uE1 + d1 * t;
  float pixL = 2.0 * uT1.y / uView.y;
  float fpx = t * pixL, fpz = fpx / max(-d1.y, 0.015), rain = uLive.y;
  vec2 f1 = vec2(0.07, 0.17), f2 = vec2(0.19, 0.41);
  float a1 = 1.0 - smoothstep(0.18, 0.5, max(fpx * f1.x, fpz * f1.y));
  float a2 = 1.0 - smoothstep(0.18, 0.5, max(fpx * f2.x, fpz * f2.y));
  vec3 n1 = noised(P.xz * f1 + vec2(uTime * 0.21, uTime * 0.05));
  vec3 n2 = noised(P.xz * f2 + vec2(-uTime * 0.33, uTime * 0.12) + 9.1);
  vec2 g = n1.yz * f1 * (0.12 * a1) + n2.yz * f2 * (0.06 * a2) * (1.0 + 1.5 * rain);
  if (rain > 0.02 && t < 360.0) {
    vec2 q = P.xz / 2.4, c = floor(q), fr = q - c - 0.5;
    float h = hash12(c), ph = fract(uTime * 0.9 + h);
    vec2 dv = fr - (vec2(hash12(c + 3.1), hash12(c + 7.7)) - 0.5) * 0.4;
    float rr = length(dv), x = rr - ph * 0.5;
    float ring = sin(x * 16.0) * exp(-abs(x) * 9.0) * (1.0 - ph);
    g += dv / max(rr, 1e-3) * ring * 0.25 * rain * (1.0 - smoothstep(160.0, 360.0, t));
  }
  vec3 n = normalize(vec3(-g.x, 1.0, -g.y));
  vec3 r = reflect(d1, n);
  r = normalize(vec3(r.x, max(r.y, 0.004), r.z));
  float F = 0.02 + 0.98 * pow(1.0 - max(dot(-d1, n), 0.0), 5.0);
  // Baked planar mirror (fg slot) looked up with the chop as a screen-space
  // distortion + vertical streak blur; sky reflections stay live.
  vec2 uvR = uv + vec2(g.x * 1.5, g.y * 5.0) * 60.0 * uTexel.y;
  if (floor(textureLod(uBgDep, uvR, 0.0).b * 255.0 + 0.5) != 2.0) uvR = uv;
  float blur = (1.0 + 4.0 * (1.0 - a1) + 6.0 * rain) * uTexel.y;
  vec2 ua = uvR - vec2(0.0, blur), ub = uvR + vec2(0.0, blur);
  vec4 ca = texture(uFgCol, ua), cb = texture(uFgCol, ub);
  vec3 refl = 0.5 * (ca.rgb + cb.rgb);
  float rc = 0.5 * (ca.a + cb.a);
  if (rc < 0.995) refl += liveSky(r) * (1.0 - rc);
  float lg = lightsGate();
  if (lg > 0.01) refl += (emitAt(textureLod(uFgDep, ua, 0.0), P) + emitAt(textureLod(uFgDep, ub, 0.0), P)) * 0.75 * lg;
  col = mix(col, refl, clamp(F, 0.0, 0.9));
  float mu = max(dot(r, uSunDir), 0.0);
  float sunUp = smoothstep(-0.02, 0.06, uSunDir.y) * (1.0 - 0.85 * uLive.w);
  col += uSunColor * (pow(mu, 420.0) * 5.0 + pow(mu, 48.0) * 0.18) * sunUp * F;
  col += uMoonColor * pow(max(dot(r, uMoonDir), 0.0), 300.0) * 3.0 * uLive.x * (1.0 - uLive.w) * F;
  return col;
}
vec3 cars(vec3 P) {
  float east = step(P.z, -1307.0), dir = east > 0.5 ? 1.0 : -1.0;
  float x = (P.x - dir * uTime * 24.0) / 16.0, id = floor(x), f = x - id;
  float on = step(hash11(id + east * 91.0), 0.5);
  float dash = smoothstep(0.0, 0.15, f) * (1.0 - smoothstep(0.3, 0.5, f));
  return mix(vec3(1.0, 0.95, 0.85), vec3(1.0, 0.12, 0.06), east) * on * dash * 1.4;
}
vec3 sceneLive(vec3 col, vec3 d1, inout float t, vec4 dep, vec2 uv, float cov) {
  float mat = floor(dep.b * 255.0 + 0.5);
  vec3 P = uE1 + d1 * t;
  if (cov > 0.02 && mat == 2.0) col = waterLive(col, d1, t, uv);
  float gate = lightsGate();
  if (gate > 0.01) {
    vec3 em = cov > 0.02 ? emitAt(dep, P) : vec3(0.0);
    if (mat == 8.0) em += cars(P);
    if (mat == 6.0 && P.y > TOWER_TOP - 9.0) em += vec3(1.0, 0.08, 0.04) * 2.0 * step(0.55, fract(uTime * 0.7));
    vec3 bl = vec3(0.0);
    // 4-tap rotated-cross bloom.
    for (int i = 4; i < 8; i++) bl += emitAt(textureLod(uBgDep, uv + BLOOM[i] * 4.5 * uTexel, 0.0), P);
    col += (em * 1.25 + bl * 0.14) * gate;
  }
  return col;
}
vec3 scenePost(vec3 col, vec3 d1, float t, vec2 uvB) {
  float gate = lightsGate();
  if (t > 9e4 && gate > 0.01) {
    float glow = exp(-max(d1.y, 0.0) * 22.0) * smoothstep(-0.03, 0.01, d1.y);
    col += vec3(1.0, 0.55, 0.26) * glow * gate * (0.09 + 0.12 * uLive.w);
  }
  return col;
}`;

export const SEOUL_RIVER = {
  id: "seoul-river",
  label: "서울 한강",
  title: "서울 한강 스카이라인",
  camera: { eye: [0, 60, 0], yaw: 0, pitch: 0.0, fovYDeg: 34 },
  parallax: { pivot: 2600, orbit: 0.06, rot: 0.85 },
  hasFg: false,
  bake: BAKE,
  live: LIVE,
};
