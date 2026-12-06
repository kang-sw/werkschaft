// Dynamic waterline-breach midwater — world (scene) shaders.
// Drop-in successor of agents-plugin-tool/frontend/src/companion-stage/shader-midwater.ts.
//
// Exports (contracts match shader-midwater.ts plus the breach additions):
//   BREACH_SCENE_FRAG    full-screen world pass (FS_QUAD_VERT), renders into the
//                        scene target sampled by the lens pass (midwater-breach-lens.js)
//   FISH_VERT/FISH_FRAG  instanced fish school (location 0 = vec3 aPos, 1 = vec4 aFish)
//   BREACH_OCCLUDER_FRAG depth-only pass: shared precipitation stops at the waterline
//   fishGeometry()       { vertices, indices, instances }
//   BREACH_UNIFORMS / BREACH_WAVES  GLSL chunks shared with the lens pass
//
// The base and fish fragments are built on TERRESTRIAL_SKY_HEADER/HELPERS, so
// renderer.ts pass() binds the shared baked sky (real scenery/ sky, clouds,
// sun/moon) for them automatically.
//
// PORT: change the import paths to "./sky-adapter.ts" / "./shader-common.ts".
import { TERRESTRIAL_SKY_HEADER, TERRESTRIAL_SKY_HELPERS } from "./engine/companion-stage/sky-adapter.js";
import { GL3_COMMON_HEADER } from "./engine/companion-stage/shader-common.js";

export const BREACH_UNIFORMS = `
uniform vec4 uBreach;   // x: camY (m, mean sea = 0), y: emergeEnergy, z: plungeEnergy, w: signed vel (m/s)
uniform vec4 uBreachT;  // x: emergeAge s, y: plungeAge s, z: emergeSeed, w: plungeSeed
uniform vec4 uCam;      // x: pitch rad, y: fov scale, z: off-axis tilt, w: lens half-height R (m)
`;

// ---------------------------------------------------------------------------
// The ONE wave field. waves() is FRAG_OCEAN's (shader-sky.ts:97-110) verbatim;
// the lens waterline, the near-field displaced surface, the far-field normals
// and the underside normals all evaluate it with FRAG_OCEAN's phase offset, so
// crossing the surface cannot pop.
// ---------------------------------------------------------------------------
export const BREACH_WAVES = `
float waves(vec2 p, float fp, out vec2 grad){
  float h = 0.0, amp = 0.26, fr = 0.42, ang = 0.35;
  grad = vec2(0.0);
  for (int i = 0; i < 6; i++) {
    vec2 d = vec2(sin(ang), cos(ang));
    float ph = dot(d, p) * fr + uTime * sqrt(9.8 * fr) * 0.55 + float(i) * 1.7;
    float w = exp(sin(ph) - 1.0);
    float fade = 1.0 - ss(0.45, 1.3, fr * fp);
    h += amp * w * fade;
    grad += d * (amp * w * cos(ph) * fr * fade);
    amp *= 0.6; fr *= 1.9; ang += 2.39996;
  }
  return h;
}
const float BW_MEAN = 0.2887;  // mean of the 6-octave field: 0.4658 * sum(amp)
const float BW_DISP = 0.55;    // FRAG_OCEAN's normal scale, i.e. the displacement it implies
vec2 bwP(vec2 xz){ return xz + vec2(0.0, uTime * 0.25); }
float bwHeight(vec2 xz){ vec2 g; return (waves(bwP(xz), 0.0, g) - BW_MEAN) * BW_DISP; }
// Dome-port lens: the glass spans 2R metres vertically; x is metres along the glass.
float bwLensX(){ return (gl_FragCoord.x / uRes.x - 0.5) * 2.0 * uCam.w * uRes.x / uRes.y; }
// Pane fraction of the waterline at glass x; camY = -R puts the mean line at the
// top edge, camY = +R at the bottom (scrolling up moves the line DOWN).
float bwLineAt(float eta){ return 0.5 + 0.5 * (eta - uBreach.x) / uCam.w; }
float bwLine(){ return gl_FragCoord.y / uRes.y - bwLineAt(bwHeight(vec2(bwLensX(), 0.0))); }
`;

const CAMERA = `
// viewQ() framing of the production stage, plus pitch and dome-port widening.
vec3 bwRay(vec2 q){
  vec3 r = normalize(vec3(q.x * uCam.y, (q.y - uCam.z) * uCam.y, F));
  float c = cos(uCam.x), s = sin(uCam.x);
  return vec3(r.x, r.y * c + r.z * s, r.z * c - r.y * s);
}
vec3 bwTone(vec3 col){ col = aces(max(col, vec3(0.0)) * 0.95); return pow(col, vec3(0.92)) * 0.9; }
`;

// Water optics (ported from the 261205 midwater rework, extended to 3D rays).
const OPTICS = `
const vec3 BW_K = vec3(0.46, 0.105, 0.068);     // Beer-Lambert extinction per metre
const vec3 BW_ALB = vec3(0.13, 0.60, 0.68);     // in-scatter tint: coastal turquoise
struct BwLight { vec3 dir; vec3 col; float up; float clear; float night; };
BwLight bwLight(){
  vec3 s = stageSunDir(), m = stageMoonDir();
  BwLight L;
  L.night = clamp(uMisc.y, 0.0, 1.0);
  float sw = ss(-0.05, 0.10, s.y) * (1.0 - L.night);
  float mw = ss(-0.04, 0.08, m.y) * L.night;
  L.dir = normalize(mix(s, m, mw / (sw + mw + 1e-4)) + vec3(0.0, 1e-3, 0.0));
  float sunLum = dot(uSunCol, vec3(0.2126, 0.7152, 0.0722));
  L.col = uSunCol * sw / (1.0 + 0.6 * sunLum) + uMoonCol * mw * 0.30;
  L.up = max(L.dir.y, 0.0);
  L.clear = (1.0 - 0.82 * clamp(uAtmosphereExt.y, 0.0, 1.0)) * exp(-1.1 * max(uAtmosphereExt.x, 0.0));
  return L;
}
vec3 bwSurfaceE(BwLight L){
  float direct = (0.35 + 0.65 * sqrt(L.up)) * ss(-0.02, 0.10, L.up) * L.clear;
  vec3 skyFill = (uAmb * 0.95 + uZen * 0.30) * mix(1.0, 0.35, L.night);
  return L.col * direct + skyFill + vec3(0.005, 0.080, 0.074) * L.night;
}
vec3 bwShaftTint(BwLight L){ return mix(BW_ALB, vec3(0.62, 0.80, 0.88), L.night); }
vec3 bwLightInWater(BwLight L){ return refract(-L.dir, vec3(0.0, 1.0, 0.0), 0.7502); }
// Radiance of the open water column seen along rd from depth D: brighter looking
// up toward the lit surface, darker looking down, a forward-scatter glow around
// the refracted light.
vec3 bwVolume(vec3 rd, float D, vec3 E, BwLight L){
  float dEff = max(D - rd.y * 3.5, 0.0) + 0.25;
  vec3 k = BW_K + vec3(0.02, 0.035, 0.05) * clamp(uWeatherEnv.z + 0.6 * uWeatherEnv.x, 0.0, 1.0);
  vec3 deep = mix(vec3(0.0035, 0.011, 0.040), vec3(0.0020, 0.017, 0.025), L.night);
  float fwd = pow(max(dot(rd, -bwLightInWater(L)), 0.0), 5.0) * L.clear;
  return E * BW_ALB * (0.62 + 0.55 * fwd) * exp(-k * dEff) + deep;
}
float bwCaustic(vec2 p, float t){
  vec2 w = vec2(vn(p * 0.7 + vec2(t * 0.11, 0.0)), vn(p * 0.7 + vec2(4.3, -t * 0.09))) - 0.5;
  vec2 r = p + w * 1.7;
  float a = 1.0 - abs(2.0 * vn(r * 1.9 + vec2(0.0, t * 0.21)) - 1.0);
  float b = 1.0 - abs(2.0 * vn(r * 3.3 - vec2(t * 0.17, 0.0) + 9.1) - 1.0);
  return pow(a, 6.0) * 0.60 + pow(b, 8.0) * 0.40 + pow(a * b, 3.0) * 0.45;
}
`;

const BELOW = `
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
`;

const ABOVE = `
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
// exactly FRAG_OCEAN's flat-plane + normal-map ocean.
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
// FRAG_OCEAN's surface shading (shader-sky.ts:122-142), with the hit point supplied.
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
  // FRAG_OCEAN glitters per 0.2 x 0.4 m hash cell, which reads as bricks from a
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
`;

export const BREACH_SCENE_FRAG = TERRESTRIAL_SKY_HEADER + TERRESTRIAL_SKY_HELPERS + BREACH_UNIFORMS + BREACH_WAVES + CAMERA + OPTICS + BELOW + ABOVE + `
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
`;

export const BREACH_OCCLUDER_FRAG = GL3_COMMON_HEADER + BREACH_UNIFORMS + BREACH_WAVES + `
out vec4 fragColor;
void main(){
  if (bwLine() > 0.0) discard;
  gl_FragDepth = 0.0;
  fragColor = vec4(0.0);
}
`;

export const FISH_VERT = GL3_COMMON_HEADER + BREACH_UNIFORMS + `
layout(location = 0) in vec3 aPos;   // x: nose (+1) .. tail (-1.42), y: dorsal, z: lateral
layout(location = 1) in vec4 aFish;  // x: school + seed, y: world height (m), z: distance, w: swim rate (signed)
out vec3 vN;
out float vBack;
out float vDist;
out vec3 vW;
// World -> breach camera (inverse pitch, dome widening) -> production window projection.
vec4 bwProject(vec3 pos, vec3 ro){
  vec3 v = pos - ro;
  float c = cos(uCam.x), s = sin(uCam.x);
  vec3 vc = vec3(v.x / uCam.y, (v.y * c - v.z * s) / uCam.y, v.y * s + v.z * c);
  return projectWin(ro + vc, ro, uCam.z, 0.1, 40.0);
}
void main(){
  float school = floor(aFish.x), seed = fract(aFish.x);
  float t = uTime, rate = aFish.w;
  float phase = seed * 0.9 + t * rate + school * 2.1;
  float R = 3.3 + 1.3 * fract(school * 0.37);
  float zA = 1.1 + 0.7 * fract(school * 0.71);
  float bob = 0.12 * sin(phase * 1.7 + seed * 6.2831);
  vec3 center = vec3(sin(phase) * R, aFish.y + bob, aFish.z + cos(phase) * zA);
  vec3 jitter = vec3(hash21(vec2(seed, 1.3)), hash21(vec2(seed, 2.9)), hash21(vec2(seed, 4.7))) - 0.5;
  center += jitter * vec3(1.0, 0.30, 1.1) + 0.07 * vec3(sin(t * 0.9 + seed * 20.0), sin(t * 1.3 + seed * 11.0), cos(t * 0.7 + seed * 5.0));
  center.y = min(center.y, -0.32);
  vec3 tangent = normalize(vec3(cos(phase) * R, 0.20 * cos(phase * 1.7 + seed * 6.2831), -sin(phase) * zA) * sign(rate));
  vec3 side = normalize(cross(vec3(0.0, 1.0, 0.0), tangent));
  vec3 up = cross(tangent, side);
  float size = (0.15 + 0.13 * fract(school * 0.53)) * (0.82 + 0.36 * fract(seed * 7.3));
  float body = clamp((1.0 - aPos.x) * 0.5, 0.0, 1.25);
  float swim = t * (8.0 + 3.0 * seed) + seed * 6.2831 + aPos.x * 2.6;
  vec3 local = vec3(aPos.x, aPos.y, aPos.z + sin(swim) * 0.26 * body * body);
  vec3 pos = center + size * (tangent * local.x + up * local.y + side * local.z);
  vec3 nl = normalize(vec3(0.12 * aPos.x, aPos.y * 3.0, aPos.z * 7.0) + vec3(0.0, 1e-3, 0.0));
  vN = normalize(tangent * nl.x + up * nl.y + side * nl.z);
  vBack = aPos.y * 4.5;
  vW = pos;
  vec3 ro = vec3(0.0, uBreach.x, 0.0);
  vDist = length(pos - ro);
  gl_Position = bwProject(pos, ro);
}
`;

export const FISH_FRAG = TERRESTRIAL_SKY_HEADER + TERRESTRIAL_SKY_HELPERS + BREACH_UNIFORMS + BREACH_WAVES + CAMERA + OPTICS + `
in vec3 vN;
in float vBack;
in float vDist;
in vec3 vW;
out vec4 fragColor;
void main(){
  if (bwLine() > -0.004) discard;
  vec3 rd = bwRay(viewQ());
  BwLight L = bwLight();
  vec3 E = bwSurfaceE(L);
  vec3 Lw = bwLightInWater(L);
  float depthM = max(-vW.y, 0.05);
  vec3 n = normalize(vN);
  // Countershading: dark dorsal, silver belly; caustic dapple on the back.
  vec3 alb = mix(vec3(0.60, 0.68, 0.72), vec3(0.030, 0.070, 0.090), ss(-0.45, 0.55, vBack));
  vec3 Ez = E * BW_ALB * exp(-BW_K * depthM);
  float wrap = 0.40 + 0.60 * max(n.y, 0.0);
  float key = max(dot(n, -Lw), 0.0) * ss(0.0, 0.10, L.up) * L.clear;
  float caus = bwCaustic(vW.xz * 2.4, uTime * (0.8 + 0.6 * uBreach.z));
  vec3 col = alb * (Ez * (1.1 * wrap + 0.9 * key * (0.5 + 1.1 * caus * max(n.y, 0.0))) + uAmb * 0.05);
  col += Ez * 0.15 * pow(1.0 - abs(n.z), 3.0);
  float fog = 1.0 - exp(-(vDist - 1.5) * 0.16 - 0.10);
  col = mix(col, bwVolume(rd, max(-uBreach.x, 0.05), E, L), clamp(fog, 0.0, 1.0));
  fragColor = vec4(bwTone(col), 1.0);
}
`;

// Lofted spindle body (9 elliptical rings x 8), forked tail and a dorsal fin.
// Schools sit just under the surface so they silhouette against Snell's window.
export function fishGeometry() {
  const stations = [[0.97, 0.25], [0.85, 0.62], [0.6, 0.9], [0.3, 1.0], [0.0, 0.95], [-0.3, 0.78], [-0.6, 0.52], [-0.85, 0.3], [-1.0, 0.2]];
  const RING = 8, H = 0.2, W = 0.085;
  const v = [1.06, 0, 0];
  for (const [x, f] of stations) {
    for (let k = 0; k < RING; k++) {
      const a = (k / RING) * Math.PI * 2;
      v.push(x, H * f * Math.cos(a), W * f * Math.sin(a));
    }
  }
  const tailRoot = v.length / 3; v.push(-1.02, 0, 0);
  const finTop = v.length / 3; v.push(-1.42, 0.30, 0);
  const notch = v.length / 3; v.push(-1.24, 0, 0);
  const finBot = v.length / 3; v.push(-1.42, -0.30, 0);
  const dorsal = v.length / 3; v.push(0.38, H * 0.97, 0, -0.18, H * 0.86, 0, -0.06, H + 0.15, 0);
  const idx = [];
  const ring = (r, k) => 1 + r * RING + (k % RING);
  for (let k = 0; k < RING; k++) idx.push(0, ring(0, k), ring(0, k + 1));
  for (let r = 0; r < stations.length - 1; r++) {
    for (let k = 0; k < RING; k++) idx.push(ring(r, k), ring(r + 1, k), ring(r + 1, k + 1), ring(r, k), ring(r + 1, k + 1), ring(r, k + 1));
  }
  const last = stations.length - 1;
  for (let k = 0; k < RING; k++) idx.push(tailRoot, ring(last, k + 1), ring(last, k));
  idx.push(tailRoot, finTop, notch, tailRoot, notch, finBot, dorsal, dorsal + 1, dorsal + 2);

  // [count, school id, world height (m), distance (m), swim rate]
  const schools = [[16, 0, -0.85, 6.0, 0.24], [14, 1, -1.35, 9.0, -0.19], [18, 2, -0.55, 13.0, 0.15], [5, 3, -1.9, 4.6, -0.11]];
  const total = schools.reduce((n, s) => n + s[0], 0);
  const instances = new Float32Array(total * 4);
  let i = 0;
  for (const [count, id, height, dist, rate] of schools) {
    for (let j = 0; j < count; j++, i++) {
      const seed = ((j * 0.618034 + id * 0.271) % 1) * 0.998;
      instances.set([id + seed, height, dist, rate * (0.92 + 0.16 * ((j * 0.37) % 1))], i * 4);
    }
  }
  return { vertices: new Float32Array(v), indices: new Uint16Array(idx), instances };
}
