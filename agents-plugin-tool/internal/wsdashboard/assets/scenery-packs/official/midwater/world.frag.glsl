#include <ws/stage-compat.glsl>
#include "breach-common.glsl"
#include "water-optics.glsl"

// Light-shaft sheets: noise at the surface intercept of the refracted light.
float bwShaftNoise(vec2 s, float t){
  float n = 0.50 * vn(s * vec2(1.0, 0.55) + vec2(t * 0.07, t * 0.04))
          + 0.32 * vn(s * vec2(2.1, 1.2) - vec2(t * 0.05, -t * 0.09) + 3.1)
          + 0.18 * vn(s * 4.3 + 7.3 + t * 0.15);
  return ss(0.40, 0.84, n);
}
// Volumetric god rays: 8 samples along the view ray, each projected back up the
// refracted light ray to the surface, attenuated over the full light path.
vec3 bwGodRays(vec3 ro, vec3 rd, float tMax, float ySurf, BwLight L, vec3 Lw, float boost){
  float lit = ss(0.0, 0.10, L.up) * L.clear * L.clear;
  if (lit < 0.002) return vec3(0.0);
  vec3 acc = vec3(0.0);
  float tPrev = 0.0;
  for (int i = 0; i < 8; i++) {
    float t = 0.30 * pow(1.55, float(i));
    if (t > tMax) break;
    vec3 P = ro + rd * t;
    float dz = max(ySurf - P.y, 0.0);
    vec2 S = P.xz - Lw.xz * dz / max(-Lw.y, 0.2);
    float sh = bwShaftNoise(S * 1.25, uTime) * (0.55 + 0.75 * boost * bwCaustic(S * 2.4, uTime * (0.8 + 0.6 * boost)));
    acc += sh * exp(-BW_K * (t + dz) * 0.85) * (t - tPrev);
    tPrev = t;
  }
  return acc * L.col * bwShaftTint(L) * lit * mix(0.20, 0.32, L.night);
}
float bwSnow(vec2 p, float scale, float seed, float rMax){
  float t = uTime;
  vec2 uv = p * scale + vec2(sin(t * 0.13 + seed) * 0.7 + t * 0.04, t * 0.022 * scale);
  vec2 c = floor(uv), f = fract(uv);
  float h = hash21(c + seed);
  if (h < 0.80) return 0.0;
  vec2 o = 0.22 + 0.56 * vec2(hash21(c + seed + 1.7), hash21(c + seed + 5.3));
  float r = rMax * mix(0.45, 1.0, hash21(c + seed + 9.1));
  float tw = 0.65 + 0.35 * sin(t * (0.8 + h * 2.0) + h * 40.0);
  return ss(r, r * 0.2, length(f - o)) * tw;
}
float bwMicroBubble(vec2 p, float scale, float seed, out float spec){
  float t = uTime;
  vec2 uv = p * scale;
  float column = floor(uv.x);
  spec = 0.0;
  if (hash21(vec2(column, seed)) < 0.62) return 0.0;
  uv.y -= t * (0.45 + 0.85 * hash21(vec2(column, seed + 2.3)));
  vec2 c = floor(uv), f = fract(uv);
  float h = hash21(c + seed * 1.3);
  if (h < 0.66) return 0.0;
  float r = mix(0.06, 0.15, hash21(c + seed + 4.4));
  vec2 ctr = vec2(0.5 + 0.2 * sin(t * (1.6 + 2.2 * h) + h * 31.0 + uv.y * 1.7), 0.3 + 0.4 * hash21(c + seed + 6.6));
  float rr = length((f - ctr) / r);
  if (rr > 1.15) return 0.0;
  float body = ss(1.0, 0.80, rr);
  spec = ss(0.45, 0.0, length((f - ctr) / r - vec2(-0.36, 0.40)));
  return body * 0.10 + body * ss(0.55, 0.96, rr) * 0.32;
}
vec3 bwBelow(vec3 ro, vec3 rd, vec2 q){
  BwLight L = bwLight();
  vec3 E = bwSurfaceE(L);
  vec3 Lw = bwLightInWater(L);
  float D = max(-ro.y, 0.02);
  float ySurf = max(0.0, ro.y + 0.04);
  float plunge = uBreach.z;
  float rain = clamp(uWeatherEnv.z, 0.0, 1.0);
  vec3 vol = bwVolume(rd, D, E, L);
  vec3 col = vol;
  float tS = 1e4;
  if (rd.y > 1e-3) {
    // Underside of the SAME wave field: Snell's window over the real baked sky,
    // total internal reflection of the deep water around it.
    tS = (ySurf - ro.y) / rd.y;
    vec3 P = ro + rd * tS;
    float fp = pxWorld(tS) * uCam.y / sqrt(rd.y);
    vec2 g; waves(bwP(P.xz), fp, g);
    g += (vec2(vn(P.xz * 3.1 + uTime * 0.9), vn(P.xz * 3.1 - uTime * 0.7 + 5.0)) - 0.5) * (0.5 * rain + 1.6 * plunge);
    float amp = BW_DISP * (1.0 + 0.6 * clamp(uAtmosphereExt.y, 0.0, 1.0) + 1.2 * plunge);
    vec3 n = normalize(vec3(-g.x * amp, 1.0, -g.y * amp));
    vec3 mirror = bwVolume(reflect(rd, -n), D, E, L) * 1.18;
    vec3 tr = refract(rd, -n, 1.333);
    vec3 surf = mirror;
    if (dot(tr, tr) > 1e-5) {
      float R = 0.02 + 0.98 * pow(1.0 - clamp(dot(tr, n), 0.0, 1.0), 5.0);
      vec3 sky = sampleStageSkyLinear(normalize(vec3(tr.x, max(tr.y, 0.01), tr.z)));
      float sd = max(dot(tr, stageSunDir()), 0.0), md = max(dot(tr, stageMoonDir()), 0.0);
      sky += (uSunCol * (pow(sd, 900.0) * 6.0 + pow(sd, 60.0) * 0.25) * (1.0 - L.night) + uMoonCol * pow(md, 400.0) * 3.0) * L.clear;
      surf = sky * (1.0 - R) + mirror * R;
    }
    // Dispersion: red's critical angle is wider, blue's narrower -> a thin
    // spectral fringe on the rim of the window.
    float inR = step(1e-5, dot(refract(rd, -n, 1.329), refract(rd, -n, 1.329)));
    float inB = step(1e-5, dot(refract(rd, -n, 1.341), refract(rd, -n, 1.341)));
    surf = vec3(mix(mirror.r, max(surf.r, mirror.r * 1.4), inR), surf.g, mix(mirror.b, surf.b, inB));
    vec3 T = exp(-BW_K * tS * 0.85);
    col = surf * T + vol * (1.0 - T);
  }
  float boost = 1.0 + 2.6 * plunge;
  col += bwGodRays(ro, rd, min(tS, 7.0), ySurf, L, Lw, boost);

  // Suspended particles and micro-bubbles in screen space; they parallax with camY.
  vec2 sp = q * uCam.y;
  float lit = ss(0.0, 0.10, L.up) * L.clear;
  vec3 grain = E * BW_ALB * exp(-BW_K * D) * 0.9 + L.col * lit * 0.08 + vec3(0.004, 0.010, 0.012);
  float snow = bwSnow(sp + vec2(0.0, ro.y * 0.18), 22.0, 1.3, 0.11)
             + 0.8 * bwSnow(sp + vec2(0.0, ro.y * 0.30), 37.0, 7.9, 0.10)
             + 0.6 * bwSnow(sp + vec2(0.0, ro.y * 0.45), 61.0, 4.2, 0.09);
  float shimmer = 0.7 + 0.6 * boost * bwCaustic(sp * 9.0, uTime);
  col += grain * snow * 0.55 * shimmer;
  float s1, s2;
  vec2 bp = sp + vec2(0.0, ro.y * 0.3);
  float b = bwMicroBubble(bp, 9.0, 2.7, s1) + 0.8 * bwMicroBubble(bp, 15.0, 8.3, s2);
  vec3 bubbleLight = E * BW_ALB * exp(-BW_K * D * 0.6) * 1.4 + L.col * lit * 0.20 + uAmb * 0.25;
  col += (bubbleLight * b + (L.col * lit + uAmb + vec3(0.03)) * (s1 + 0.7 * s2) * 0.35) * 0.8;
  col += vec3(0.42, 0.55, 0.85) * uWeatherEnv.w * 0.32 * exp(-D * 0.22);
  return col;
}

vec3 bwSky(vec3 rd){
  vec3 col = sampleStageSkyLinear(rd);
  return mix(col, stageHaze(rd) + uGlow * 0.08, exp(-max(rd.y, 0.0) * 60.0) * 0.65);
}
// First four octaves of waves() + the mean of the last two: cheap march height.
float bwH4(vec2 p){
  float h = 0.0, amp = 0.26, fr = 0.42, ang = 0.35;
  for (int i = 0; i < 4; i++) {
    vec2 d = vec2(sin(ang), cos(ang));
    h += amp * exp(sin(dot(d, p) * fr + uTime * sqrt(9.8 * fr) * 0.55 + float(i) * 1.7) - 1.0);
    amp *= 0.6; fr *= 1.9; ang += 2.39996;
  }
  return h + amp * 1.6 * 0.4658;
}
// Near the surface the wave field is displaced for real (crests occlude the
// horizon); the displacement fades out by ro.y ~ 1.7 m, where the shading is
// exactly the flat-plane + normal-map ocean.
float bwMarch(vec3 ro, vec3 rd, float disp){
  float t0 = 0.0, t = 0.03;
  if (ro.y - (bwH4(bwP(ro.xz)) - BW_MEAN) * disp < 0.0) return 0.0;
  for (int i = 0; i < 28; i++) {
    vec3 p = ro + rd * t;
    if (p.y > 0.4 * disp && rd.y >= 0.0) break;
    if (p.y - (bwH4(bwP(p.xz)) - BW_MEAN) * disp < 0.0) {
      for (int j = 0; j < 5; j++) {
        float tm = 0.5 * (t0 + t);
        vec3 pm = ro + rd * tm;
        if (pm.y - (bwH4(bwP(pm.xz)) - BW_MEAN) * disp < 0.0) t = tm; else t0 = tm;
      }
      return t;
    }
    t0 = t; t *= 1.25;
  }
  return -1.0;
}
// Ocean surface shading, with the hit point supplied.
vec3 bwOcean(vec3 rd, vec3 p, float t){
  float ry = min(rd.y, -0.02);
  float fp = pxWorld(t) * uCam.y / sqrt(-ry);
  vec2 gr; float h = waves(bwP(p.xz), fp, gr);
  vec3 n = normalize(vec3(-gr.x * 0.55, 1.0, -gr.y * 0.55));
  vec3 r = reflect(rd, n); r.y = max(r.y, 0.015);
  float fres = 0.02 + 0.98 * pow(1.0 - max(dot(-rd, n), 0.0), 5.0);
  vec3 refl = sampleStageSkyLinear(r);
  vec3 light = uAmb * 0.9 + uKeyCol * (0.25 + 0.55 * max(uKeyDir.y, 0.0));
  vec3 body = vec3(0.004, 0.040, 0.066) * light + vec3(0.02, 0.24, 0.21) * h * light * (0.6 + 0.8 * max(dot(n, uKeyDir), 0.0));
  body *= uSeasonTint.rgb;
  vec3 col = mix(body, refl, fres);
  float sd = max(dot(r, stageSunDir()), 0.0), md = max(dot(r, stageMoonDir()), 0.0);
  // Glitter uses 0.2 x 0.4 m hash cells, which read as bricks from a
  // camera a metre above the swell; a smooth twinkling sparkle field instead.
  float sp = vn(p.xz * vec2(13.0, 7.0) + vec2(uTime * 1.7, -uTime * 1.3)) * vn(p.xz * vec2(7.0, 15.0) - uTime * 1.1 + 3.7);
  float gf = 1.0 - ss(0.04, 0.22, fp * 5.0);
  float glit = 0.35 + 2.6 * ss(0.36, 0.62, sp) * gf;
  col += (1.0 - uAtmosphereExt.y * 0.8) * uSunCol * (pow(sd, 700.0) * 10.0 + pow(sd, 80.0) * 0.32 * glit);
  col += (1.0 - uAtmosphereExt.y * 0.8) * uMoonCol * (pow(md, 500.0) * 7.0 + pow(md, 50.0) * 0.55 * glit);
  col += vec3(0.9, 0.95, 1.0) * ss(0.36, 0.52, h) * (uAmb * 0.25 + uKeyCol * 0.12) * gf;
  return mix(col, stageHaze(rd) + uGlow * 0.08, 1.0 - exp(-t * 0.011));
}
vec3 bwAbove(vec3 ro, vec3 rd){
  float disp = BW_DISP * (1.0 - ss(0.9, 1.7, ro.y));
  float t = -1.0;
  if (disp > 1e-3 && rd.y < 0.05) t = bwMarch(ro, rd, disp);
  if (t < 0.0 && rd.y < 0.0) t = ro.y / -rd.y;
  vec3 col = t < 0.0 ? bwSky(rd) : bwOcean(rd, ro + rd * t, t);
  return stageWeather(col, 0.0);
}

out vec4 fragColor;
void main(){
  vec2 q = viewQ();
  float v = gl_FragCoord.y / uRes.y;
  float eta = bwHeight(vec2(bwLensX(), 0.0));
  float px = (v - bwLineAt(eta)) * uRes.y;            // device px, + above water
  vec3 rd = bwRay(q);
  float camY = uBreach.x, R = uCam.w;
  // Each pixel's ray leaves the dome port at its own glass height, so at the
  // waterline the ray starts exactly on the surface; far from the meniscus the
  // camera collapses back to a pinhole.
  float wG = 1.0 - ss(R + 0.15, R + 0.9, abs(camY));
  float yG = camY + (v - 0.5) * 2.0 * R * wG;
  float a = ss(-0.75, 0.75, px);
  vec3 col = vec3(0.0);
  if (a > 0.0) col += a * bwAbove(vec3(0.0, max(yG, eta + 0.015), 0.0), rd);
  if (a < 1.0) col += (1.0 - a) * bwBelow(vec3(0.0, min(yG, eta - 0.015), 0.0), rd, q);
  fragColor = vec4(bwTone(col), 1.0);
}
