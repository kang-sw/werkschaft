// canyon-gorge (그랜드 캐니언): drone hovering ~250 m above a 900 m stepped
// red-rock canyon, looking down-canyon past a foreground rock point (갑) to the
// meandering river, temples (flat-topped buttes) and the far rim.
//
// Dual layer, split by OBJECT (not by a depth plane) so pointer parallax never
// tears or reveals holes:
//   bg = the canyon WITHOUT the rock point (complete, so every disocclusion
//        behind the point shows real canyon terrain);
//   fg = the rock point only, ray-marched against the FULL scene and kept only
//        where the point is the visible surface (it can never cover nearer bg).
// The composite reprojects each layer with its own depth and merges fg over bg.
// Live: river glints, screen-space sun shafts from the baked sky mask, a sparse
// layer of sunlit dust motes (low sun only).
//
// PORT: lands as agents-plugin-tool/frontend/src/scenery/ground-tiled-canyon-gorge.ts.

const BAKE = `
const float WATER = 3.0, RIM = 900.0;
const vec2 PA = vec2(-1250.0, 650.0), PB = vec2(-260.0, -520.0);  // rock point spine (x, z)
const vec3 FB0 = vec3(-1560.0, 0.0, -780.0), FB1 = vec3(40.0, 1010.0, 900.0);
float rc(float z) { float s = z - 400.0; return 260.0 + 300.0 * sin(s / 2300.0) + 120.0 * (sin(s / 700.0 + 1.0) - 0.8415); }
float profile(float u) {
  return 170.0 * smoothstep(45.0, 120.0, u) + 50.0 * smoothstep(150.0, 850.0, u)
       + 290.0 * smoothstep(940.0, 1030.0, u) + 90.0 * smoothstep(1060.0, 1450.0, u)
       + 300.0 * smoothstep(1560.0, 1640.0, u);
}
float terrace(float h) { float k = h / 30.0; return (floor(k) + smoothstep(0.4, 1.0, fract(k))) * 30.0; }
float T(vec2 p, int oct) {
  vec2 q = p / 1400.0;
  float u = abs(p.x - rc(p.y));
  u += 300.0 * fbm(q + vec2(2.1, 5.3), 4) + 80.0 * fbm(q * 3.3 + 8.0, 3);
  u /= 1.0 + max(-p.y - 3000.0, 0.0) / 14000.0;
  u = max(u, 0.0);
  float h = profile(u);
  float tn = fbm(p / 1500.0 + vec2(11.0, 3.0), 3);
  float temple = (560.0 + 90.0 * fbm(p / 400.0 + 1.3, 2)) * smoothstep(0.24, 0.30, tn);
  h = max(h, temple * smoothstep(260.0, 520.0, u));
  h += 130.0 * smoothstep(9000.0, 24000.0, -p.y) * smoothstep(1500.0, 1700.0, u);
  h = mix(h, terrace(h), 0.55);
  h += 9.0 * erodedFbm(p / 130.0, oct) * smoothstep(15.0, 70.0, h);
  h += 14.0 * fbm(p / 300.0, 2) * smoothstep(RIM - 40.0, RIM + 20.0, h);
  return max(h, WATER);
}
// Rock point: stepped cliffs falling ~900 m from a scrub-topped spine.
float Hf(vec2 p) {
  vec2 pa = p - PA, ba = PB - PA;
  float s = clamp(dot(pa, ba) / dot(ba, ba), 0.0, 1.0);
  float d = length(pa - ba * s);
  float w = 150.0 + 45.0 * fbm(p / 210.0, 3) - 50.0 * s;
  if (d > w * 1.25) return -1e4;
  float k = 1.0 - smoothstep(w * 0.55, w * 1.2, d);
  float h = 975.0 - 70.0 * s - pow(1.0 - k, 1.5) * 900.0;
  float kk = h / 75.0;
  h = mix(h, (floor(kk) + smoothstep(0.35, 1.0, fract(kk))) * 75.0, 0.5);
  return h + 8.0 * erodedFbm(p / 110.0, 5) + 5.0 * fbm(p / 40.0, 2);
}
float H(vec2 p, int layer, int oct) { return layer == 0 ? T(p, oct) : Hf(p); }
float sunShadow(vec3 p, vec3 l) {
  if (l.y < 0.0) return 0.0;
  // The march uses 3-octave terrain; the shaded point sits on the full-detail
  // surface. Cancel that LOD mismatch near the origin (else contour acne).
  float b = max(max(T(p.xz, 3), Hf(p.xz)) - p.y, 0.0) + 1.5;
  float res = 1.0, t = 6.0;
  for (int i = 0; i < 40; i++) {
    vec3 q = p + l * t;
    if (q.y > 1000.0) break;
    float h = q.y - max(T(q.xz, 3), Hf(q.xz)) + b * exp(-t / 90.0);
    res = min(res, softShadowK(h, t, 10.0));
    if (res < 0.01) break;
    t += clamp(h * 0.6, 4.0, 400.0);
  }
  return res * res * (3.0 - 2.0 * res);
}
// Aerial perspective at a compressed range (production haze is tuned for the
// meadow's few-km depth; canyon ranges run 1-25 km).
vec3 finishCanyon(vec3 col, vec3 p) { return skyGrade(applyAerialPerspective(col, uEye + (p - uEye) * 0.4, uEye)); }
vec3 strata(float y, float nz, float fp) {
  float yy = y + 22.0 * nz;
  vec3 c = vec3(0.21, 0.17, 0.18);
  c = mix(c, vec3(0.44, 0.40, 0.31), smoothstep(160.0, 185.0, yy));
  c = mix(c, vec3(0.64, 0.33, 0.21), smoothstep(235.0, 260.0, yy));
  c = mix(c, vec3(0.58, 0.29, 0.18), smoothstep(510.0, 530.0, yy));
  c = mix(c, vec3(0.52, 0.23, 0.15), smoothstep(610.0, 630.0, yy));
  c = mix(c, vec3(0.72, 0.61, 0.46), smoothstep(715.0, 735.0, yy));
  c = mix(c, vec3(0.58, 0.51, 0.41), smoothstep(815.0, 835.0, yy));
  float band = sin(yy * 0.3927 + nz * 3.0) * 0.5 + 0.5;          // 16 m bedding
  return c * (1.0 + (band - 0.5) * 0.12 * (1.0 - smoothstep(1.2, 3.2, fp)));
}
Surf shadeCanyon(vec3 p, vec3 rd, float t, float cov, int layer) {
  int oct = octFor(900.0, t, uPix, 2, 8);
  float h0 = H(p.xz, layer, oct);
  // Coarse normal first, then a footprint widened by obliquity so terrace
  // risers seen at grazing angles average out instead of striping.
  float e0 = max(4.0, t * uPix * 4.0);
  vec3 n0 = normalize(vec3(h0 - H(p.xz + vec2(e0, 0.0), layer, oct), e0, h0 - H(p.xz + vec2(0.0, e0), layer, oct)));
  float graze = max(abs(dot(rd, n0)), 0.12);
  float e = max(1.0, t * uPix * 1.5 * sqrt(max(1.0 - n0.y * n0.y, 0.0)) / graze + t * uPix);
  vec3 n = normalize(vec3(h0 - H(p.xz + vec2(e, 0.0), layer, oct), e, h0 - H(p.xz + vec2(0.0, e), layer, oct)));
  // Vertical (y) change per pixel on the surface plane, for band limiting.
  float fp = t * uPix * (1.0 + sqrt(max(1.0 - n0.y * n0.y, 0.0)) / graze);
  float nz = fbm(p.xz / 160.0, 3);
  vec3 V = -rd;
  if (layer == 0 && h0 <= WATER + 0.01) {
    vec3 body = vec3(0.07, 0.17, 0.14) * (skyAmbient(vec3(0.0, 1.0, 0.0)) * 0.9 + uSunColor * 0.25 * max(uSunDir.y, 0.0));
    vec3 r = reflect(rd, vec3(0.0, 1.0, 0.0));
    float fr = 0.02 + 0.98 * pow(1.0 - max(V.y, 0.0), 5.0);
    vec3 col = mix(body, sampleBakedSky(normalize(vec3(r.x, max(r.y, 0.02), r.z))), fr);
    float sh = sunShadow(p + vec3(0.0, 1.0, 0.0), uSunDir);
    return Surf(finishCanyon(col, p), cov, t, 2.0, sh * sampleCloudShadow(p.xz));
  }
  vec3 alb = strata(p.y, nz, fp);
  float scrub = smoothstep(0.84, 0.94, n.y) * smoothstep(850.0, 880.0, p.y);
  float dots = smoothstep(0.1, 0.5, fbm(p.xz / 9.0, 2)) * (1.0 - smoothstep(1.0, 3.0, fp));
  alb = mix(alb, mix(vec3(0.42, 0.39, 0.30), vec3(0.16, 0.19, 0.11), 0.35 + 0.5 * dots) * uSeasonTint.rgb, scrub * 0.85);
  float tonto = smoothstep(0.88, 0.97, n.y) * smoothstep(165.0, 190.0, p.y) * (1.0 - smoothstep(250.0, 300.0, p.y));
  alb = mix(alb, vec3(0.40, 0.39, 0.27) * uSeasonTint.rgb, tonto * 0.55);
  alb *= mix(1.0, 0.72, uEnvB.y);
  float sh = sunShadow(p + n * 2.0, uSunDir) * sampleCloudShadow(p.xz);
  float ndl = max(dot(n, uSunDir), 0.0);
  float ao = clamp(0.55 + (p.y - H(p.xz, layer, 2)) / 60.0, 0.35, 1.0) * mix(0.62, 1.0, smoothstep(0.0, 420.0, p.y));
  float sunLum = dot(uSunColor, vec3(0.3, 0.5, 0.2));
  vec3 bounce = vec3(0.34, 0.17, 0.09) * (0.35 + 0.65 * max(0.6 - 0.4 * n.y, 0.0)) * sunLum;
  vec3 col = alb * (uSunColor * ndl * sh * 0.55 + skyAmbient(n) * ao * 0.7 + bounce * 0.42);
  float rim = pow(1.0 - max(dot(n, V), 0.0), 3.0) * pow(max(dot(rd, uSunDir), 0.0), 2.0);
  col += uSunColor * alb * rim * sh * 0.3;
  return Surf(finishCanyon(col, p), cov, t, scrub > 0.5 ? 3.0 : 1.0, ndl * sh);
}
vec2 boxSpan(vec3 ro, vec3 rd, vec3 b0, vec3 b1) {
  vec3 inv = 1.0 / mix(rd, vec3(1e-6), lessThan(abs(rd), vec3(1e-6)));
  vec3 t0 = (b0 - ro) * inv, t1 = (b1 - ro) * inv;
  vec3 tn = min(t0, t1), tf = max(t0, t1);
  return vec2(max(max(tn.x, tn.y), tn.z), min(min(tf.x, tf.y), tf.z));
}
Surf traceBg(vec3 ro, vec3 rd) {
  float t = 2.0, lastT = t, minR = 1e9, tMin = 0.0;
  bool hit = false;
  for (int i = 0; i < 420; i++) {
    vec3 p = ro + rd * t;
    float h = p.y - T(p.xz, octFor(900.0, t, uPix, 2, 6));
    if (h < 0.002 * t) { hit = true; break; }
    float r = h / (t * uPix);
    if (r < minR) { minR = r; tMin = t; }
    lastT = t;
    t += max(h * 0.28, 0.5 + t * 0.0025);
    if (t > 70000.0 || (p.y > 1200.0 && rd.y > 0.0)) break;
  }
  if (hit) {
    float a = lastT, b = t;
    for (int i = 0; i < 6; i++) {
      float m = 0.5 * (a + b);
      vec3 p = ro + rd * m;
      if (p.y - T(p.xz, octFor(900.0, m, uPix, 2, 7)) < 0.0) b = m; else a = m;
    }
    t = 0.5 * (a + b);
    return shadeCanyon(ro + rd * t, rd, t, 1.0, 0);
  }
  if (minR < 1.0) return shadeCanyon(ro + rd * tMin, rd, tMin, clamp(1.0 - minR, 0.0, 1.0), 0);
  return skySurf();
}
// The rock point, visible-surface only: march the full scene inside its box.
Surf traceFg(vec3 ro, vec3 rd) {
  vec2 span = boxSpan(ro, rd, FB0, FB1);
  if (span.y <= max(span.x, 0.0)) return skySurf();
  float t = max(span.x, 0.5), lastT = t, minR = 1e9, tMin = 0.0;
  bool hit = false;
  // The point's cliffs reach ~13:1 slopes: a vertical-distance step must be
  // scaled by ~1/slope there or rays tunnel and band ("onion" contours).
  for (int i = 0; i < 900; i++) {
    if (t > span.y) break;
    vec3 p = ro + rd * t;
    float tb = T(p.xz, 4), fb = Hf(p.xz);
    float h = p.y - max(tb, fb);
    if (h < 0.002 * t) { hit = true; break; }
    if (fb > tb) {
      float r = (p.y - fb) / (t * uPix);
      if (r < minR) { minR = r; tMin = t; }
    }
    lastT = t;
    t += max(h * 0.08, 0.3 + t * 0.0015);
  }
  if (hit) {
    float a = lastT, b = t;
    for (int i = 0; i < 6; i++) {
      float m = 0.5 * (a + b);
      vec3 p = ro + rd * m;
      if (p.y - max(T(p.xz, 4), Hf(p.xz)) < 0.0) b = m; else a = m;
    }
    t = 0.5 * (a + b);
    vec3 p = ro + rd * t;
    if (Hf(p.xz) >= T(p.xz, 4) - 0.5) return shadeCanyon(p, rd, t, 1.0, 1);
  }
  if (minR < 1.0) return shadeCanyon(ro + rd * tMin, rd, tMin, clamp(1.0 - minR, 0.0, 1.0), 1);
  return skySurf();
}
Surf traceLayer(vec3 ro, vec3 rd, int layer) {
  if (layer == 0) return traceBg(ro, rd);
  return traceFg(ro, rd);
}`;

const LIVE = `
float sunUpK() { return smoothstep(-0.03, 0.08, uSunDir.y) * (1.0 - 0.85 * uLive.w) * (1.0 - uLive.x); }
vec3 sceneLive(vec3 col, vec3 d1, inout float t, vec4 dep, vec2 uv, float cov) {
  float mat = floor(dep.b * 255.0 + 0.5);
  if (mat != 2.0 || cov < 0.3) return col;
  vec3 P = uE1 + d1 * t;
  float pxm = t * 2.0 * uT1.y / uView.y / max(-d1.y, 0.05);
  vec3 nn = noised(P.xz * vec2(0.020, 0.012) + vec2(0.0, -uTime * 0.25));
  float att = 1.0 - smoothstep(4.0, 14.0, pxm);
  vec3 n = normalize(vec3(-nn.y * 0.12 * att, 1.0, -nn.z * 0.12 * att));
  vec3 r = reflect(d1, n);
  float mu = max(dot(r, uSunDir), 0.0), lit = dep.a * sunUpK();
  col += uSunColor * pow(mu, 90.0) * 1.6 * lit;
  return col;
}
vec3 sunShafts(vec3 col, vec3 d1, vec2 uvB) {
  float k = sunUpK();
  if (k < 0.01 || dot(uSunDir, uF0) < 0.05) return col;
  float mu = max(dot(d1, uSunDir), 0.0);
  float w = pow(mu, 8.0) * 0.22 + pow(mu, 40.0) * 0.2;
  if (w < 0.0005) return col;
  vec2 dl = proj0(uSunDir) - uvB;
  float acc = 0.0;
  for (int i = 0; i < 8; i++) {
    vec2 uv = uvB + dl * ((float(i) + 0.5) / 8.0) * 0.7;
    if (uv.x < 0.0 || uv.y < 0.0 || uv.x > 1.0 || uv.y > 1.0) { acc += 1.0; continue; }
    acc += (1.0 - textureLod(uBgCol, uv, 2.0).a) * (1.0 - textureLod(uFgCol, uv, 2.0).a);
  }
  return col + uSunColor * (acc / 8.0) * w * k;
}
// Sparse motes in the low-sun forward-scatter cone only (no snow-like field).
vec3 dustMotes(vec3 col, vec3 d1, float t) {
  float low = 1.0 - smoothstep(0.18, 0.45, uSunDir.y);
  float gate = (1.0 - uLive.y) * (1.0 - uLive.x) * low;
  float mu = max(dot(d1, uSunDir), 0.0);
  float cone = pow(mu, 3.0);
  if (gate * cone < 0.02) return col;
  vec3 light = uSunColor * sunUpK() * (0.4 + 1.6 * cone);
  vec2 ang = vec2(atan(d1.x, -d1.z), asin(clamp(d1.y, -1.0, 1.0)));
  float pixA = 2.0 * uT1.y / uView.y;
  vec3 de = uE1 - uE0;
  for (int k = 0; k < 2; k++) {
    float dist = 24.0 * pow(3.0, float(k));
    if (t < dist) continue;
    vec2 par = vec2(dot(de, uR0), dot(de, uU0)) / dist;
    vec2 drift = vec2(uTime * (0.8 - 0.3 * float(k)), sin(uTime * 0.3 + float(k)) * 0.8) * 0.6 / dist;
    float cellA = (54.0 + 30.0 * float(k)) * pixA;
    vec2 q = (ang + par + drift) / cellA, c = floor(q), f = q - c - 0.5;
    float h = hash12(c + 17.0 * float(k));
    if (h > 0.12) continue;
    vec2 o = (vec2(hash12(c + 3.7), hash12(c + 9.1)) - 0.5) * 0.7;
    float rpx = length((f - o) * cellA / pixA), size = 1.5 - 0.3 * float(k);
    float a = exp(-rpx * rpx / (size * size)) * (0.4 + 0.6 * twinkle(c, 1.0));
    col += light * a * 0.09 * gate * cone;
  }
  return col;
}
vec3 scenePost(vec3 col, vec3 d1, float t, vec2 uvB) {
  col = sunShafts(col, d1, uvB);
  return dustMotes(col, d1, t);
}`;

export const CANYON_GORGE = {
  id: "canyon-gorge",
  label: "그랜드 캐니언",
  title: "레드록 협곡",
  camera: { eye: [0, 1150, 400], yaw: 0, pitch: -0.2, fovYDeg: 46 },
  parallax: { pivot: 3000, orbit: 0.12, rot: 0.75 },
  hasFg: true,
  bake: BAKE,
  live: LIVE,
};
