// drone-peaks (드론 부감 산맥): high-altitude drone view across eroded granite
// ridges, forested valleys and a far snow range. Baked: ray-marched heightfield
// with soft sun shadows + production cloud shadows/aerial perspective.
// Live: drifting valley cloud sea (운해) slab and sunlit snow glints.
//
// PORT: lands as agents-plugin-tool/frontend/src/scenery/ground-tiled-drone-peaks.ts.

const BAKE = `
const float SC = 2600.0;
float terr(vec2 p, int oct) {
  vec2 q = p / SC;
  q += 0.32 * vec2(fbm(q * 0.55 + vec2(1.7, 9.2), 3), fbm(q * 0.55 + vec2(8.3, 2.8), 3));
  float a = erodedFbm(q + vec2(11.3, -4.7), oct);
  float r = 1.0 - abs(vnoise(q * 0.42 + vec2(4.2, -1.3)));
  r *= r;
  float far = smoothstep(9000.0, 34000.0, -p.y);
  float h = 1450.0 + 1250.0 * a + 1050.0 * r * (0.65 + 0.35 * a);
  h += far * (1000.0 + 900.0 * r);
  float v = length((p - vec2(-400.0, -2400.0)) * vec2(0.8, 1.0));
  return mix(h * 0.42 - 240.0, h, smoothstep(1200.0, 7800.0, v));
}
vec3 terrNormal(vec2 p, float t) {
  float e = max(2.0, t * uPix * 1.6);
  int oct = octFor(SC, t, uPix, 6, 12);
  float hx = terr(p + vec2(e, 0.0), oct) - terr(p - vec2(e, 0.0), oct);
  float hz = terr(p + vec2(0.0, e), oct) - terr(p - vec2(0.0, e), oct);
  return normalize(vec3(-hx, 2.0 * e, -hz));
}
float sunShadow(vec3 p, vec3 l) {
  float res = 1.0, t = 25.0;
  for (int i = 0; i < 44; i++) {
    vec3 q = p + l * t;
    if (q.y > 5600.0) break;
    float h = q.y - terr(q.xz, 5);
    res = min(res, softShadowK(h, t, 9.0));
    if (res < 0.01) break;
    t += clamp(h * 0.55, 28.0, 1100.0);
  }
  return res * res * (3.0 - 2.0 * res);
}
Surf shadePeaks(vec3 p, vec3 rd, float t, float cov) {
  vec3 n = terrNormal(p.xz, t);
  float lo = terr(p.xz, 3);
  float ao = clamp(0.62 + (p.y - lo) / 820.0, 0.28, 1.0);
  float nz = fbm(p.xz / 210.0, 4), nz2 = fbm(p.xz / 1100.0, 3);
  float strata = sin(p.y * 0.055 + nz * 6.0) * 0.5 + 0.5;
  vec3 rock = mix(vec3(0.15, 0.145, 0.15), vec3(0.33, 0.30, 0.27), 0.5 + 0.5 * nz);
  rock *= 0.92 + 0.12 * strata;
  float treeLine = 2050.0 + 260.0 * nz2;
  float forest = (1.0 - smoothstep(treeLine - 160.0, treeLine + 140.0, p.y)) * smoothstep(0.58, 0.80, n.y + 0.08 * nz);
  vec3 forestCol = mix(vec3(0.022, 0.040, 0.024), vec3(0.055, 0.080, 0.036), 0.5 + 0.5 * fbm(p.xz / 70.0, 3));
  forestCol *= uSeasonTint.rgb;
  float meadow = smoothstep(0.74, 0.88, n.y) * (1.0 - forest) * (1.0 - smoothstep(treeLine + 60.0, treeLine + 560.0, p.y));
  vec3 meadowCol = vec3(0.10, 0.12, 0.05) * uSeasonTint.rgb;
  float snowLine = mix(2850.0, 1600.0, uEnvB.w) + 280.0 * nz2;
  float snow = smoothstep(snowLine - 140.0, snowLine + 260.0, p.y + 240.0 * nz) * smoothstep(0.40, 0.70, n.y + 0.16 * nz);
  vec3 alb = rock;
  alb = mix(alb, meadowCol, meadow);
  alb = mix(alb, forestCol, forest);
  alb = mix(alb, vec3(0.86, 0.89, 0.95), snow);
  alb *= mix(1.0, 0.7, uEnvB.y * (1.0 - snow));
  float sh = sunShadow(p + n * 6.0, uSunDir) * sampleCloudShadow(p.xz);
  float ndl = max(dot(n, uSunDir), 0.0);
  vec3 V = -rd;
  float rim = pow(1.0 - max(dot(n, V), 0.0), 3.0) * pow(max(dot(-V, uSunDir), 0.0), 2.0);
  vec3 bounce = vec3(0.10, 0.10, 0.08) * max(0.5 - 0.5 * n.y, 0.0);
  vec3 col = alb * (uSunColor * (ndl * sh * 0.50) + skyAmbient(n) * ao * 0.78 + bounce * 0.3);
  col += uSunColor * alb * rim * sh * 0.55;
  col += uSunColor * vec3(0.10, 0.11, 0.13) * snow * ndl * sh;
  float mat = snow > 0.5 ? 7.0 : 1.0;
  // Aerial perspective at a compressed range: the production haze is tuned for
  // the meadow's few-km depth; at drone ranges (10-40 km) it would wash out.
  vec3 pa = uEye + (p - uEye) * 0.38;
  return Surf(skyGrade(applyAerialPerspective(col, pa, uEye)), cov, t, mat, clamp(ndl * sh, 0.0, 1.0));
}
Surf traceLayer(vec3 ro, vec3 rd, int layer) {
  if (layer == 1) return skySurf();
  float t = 40.0, lastT = t, minR = 1e9, tMin = 0.0;
  bool hit = false;
  for (int i = 0; i < 300; i++) {
    vec3 p = ro + rd * t;
    float h = p.y - terr(p.xz, octFor(SC, t, uPix, 4, 8));
    if (h < 0.0015 * t) { hit = true; break; }
    float r = h / (t * uPix);
    if (r < minR) { minR = r; tMin = t; }
    lastT = t;
    t += max(h * 0.45, 1.0 + t * 0.0012);
    if (t > 95000.0 || (p.y > 6200.0 && rd.y > 0.0)) break;
  }
  if (hit) {
    float a = lastT, b = t;
    for (int i = 0; i < 6; i++) {
      float m = 0.5 * (a + b);
      vec3 p = ro + rd * m;
      if (p.y - terr(p.xz, octFor(SC, m, uPix, 4, 9)) < 0.0) b = m; else a = m;
    }
    t = 0.5 * (a + b);
    return shadePeaks(ro + rd * t, rd, t, 1.0);
  }
  if (minR < 1.0) return shadePeaks(ro + rd * tMin, rd, tMin, clamp(1.0 - minR, 0.0, 1.0));
  return skySurf();
}`;

const LIVE = `
vec3 sceneLive(vec3 col, vec3 d1, inout float t, vec4 dep, vec2 uv, float cov) {
  float mat = floor(dep.b * 255.0 + 0.5);
  if (mat == 7.0 && dep.a > 0.35 && uLive.x < 0.5) {
    vec2 cell = floor(gl_FragCoord.xy / 2.0);
    float g = pow(hash12(cell + floor(uTime * 2.0) * 7.31), 60.0) * twinkle(cell, 3.0);
    col += uSunColor * g * 0.35 * dep.a;
  }
  return col;
}
// Cloud sea: a drifting slab between valley floor and mid ridges, depth-tested
// against the reprojected terrain distance so crests pierce it.
float seaDensity(vec2 xz, float y, float base, float top) {
  vec2 drift = uWindVec.xy * uWindVec.w * 2.2;
  float n = fbm((xz + drift) / 2300.0, 5) + 0.45 * fbm((xz - drift * 0.6) / 760.0 + 3.7, 3);
  float cov = -0.02 + 0.24 * uLive.w;
  float h = clamp((y - base) / (top - base), 0.0, 1.0);
  float prof = smoothstep(0.0, 0.25, h) * (1.0 - smoothstep(0.55, 1.0, h));
  return clamp((n + cov) * 2.4, 0.0, 1.0) * prof;
}
vec3 scenePost(vec3 col, vec3 d1, float t, vec2 uvB) {
  if (d1.y > -0.004) return col;
  float base = 950.0, top = 1720.0 + 380.0 * uLive.w;
  float tTop = (uE1.y - top) / -d1.y;
  if (tTop > t) return col;
  float tEnd = min((uE1.y - base) / -d1.y, t);
  float seg = (tEnd - tTop) / 4.0;
  float T = 1.0;
  vec3 acc = vec3(0.0);
  float mu = dot(d1, uSunDir);
  float phase = 0.55 + 1.6 * pow(max(mu, 0.0), 6.0);
  for (int i = 0; i < 4; i++) {
    float ti = tTop + seg * (float(i) + 0.5);
    vec3 p = uE1 + d1 * ti;
    float dens = seaDensity(p.xz, p.y, base, top);
    if (dens < 0.01) continue;
    float hfrac = clamp((p.y - base) / (top - base), 0.0, 1.0);
    float sunVis = mix(0.35, 1.0, hfrac) * (1.0 - 0.75 * uLive.w);
    vec3 c = uSunColor * sunVis * phase * 0.62 + uAmbientColor * (0.55 + 0.45 * hfrac);
    c = applyAerialPerspective(c, p, uE1);
    float a = 1.0 - exp(-dens * seg * 0.0032);
    acc += T * a * c;
    T *= 1.0 - a;
    if (T < 0.03) break;
  }
  if (T > 0.995) return col;
  float fade = 1.0 - smoothstep(26000.0, 52000.0, tTop);
  vec3 cloud = skyGrade(acc / max(1.0 - T, 1e-3));
  float edge = smoothstep(0.0, 160.0, t - tTop);
  return mix(col, cloud, (1.0 - T) * fade * edge);
}`;

export const DRONE_PEAKS = {
  id: "drone-peaks",
  label: "드론 산맥",
  title: "드론 부감 산맥",
  camera: { eye: [0, 2900, 0], yaw: 0, pitch: -0.105, fovYDeg: 50 },
  parallax: { pivot: 11000, orbit: 0.32, rot: 0.7 },
  hasFg: false,
  bake: BAKE,
  live: LIVE,
};
