// Midwater rework — drop-in replacement for
// agents-plugin-tool/frontend/src/companion-stage/shader-midwater.ts.
//
// Export names and attribute/uniform contracts match the current module 1:1:
//   MIDWATER_FRAG  full-screen base pass  (FS_QUAD_VERT, location 0 = vec2 aPos)
//   FISH_VERT/FRAG instanced fish mesh    (location 0 = vec3 aPos, 1 = vec4 aFish)
//   fishGeometry() { vertices: Float32Array, indices: Uint16Array, instances: Float32Array }
// plus one new export used by the precipitation hook in renderer.ts:
//   MIDWATER_OCCLUDER_FRAG  depth-only pass that clips shared rain/snow at the waterline.
//
// MIDWATER_FRAG is built on TERRESTRIAL_SKY_HEADER/HELPERS, so renderer.ts pass()
// detects "vec4 sampleBakedSkyRGBA" and binds the shared baked sky automatically
// (requires skyProfileKey("midwater") === "ground" in sky-adapter.ts).
//
// PORT: change the two import paths below to "./sky-adapter.ts" / "./shader-common.ts".
import { TERRESTRIAL_SKY_HEADER, TERRESTRIAL_SKY_HELPERS, STAGE_WEATHER_UNIFORMS } from "./engine/companion-stage/sky-adapter.js";
import { GL3_COMMON_HEADER, GL3_FRAG_HELPERS } from "./engine/companion-stage/shader-common.js";

// ---------------------------------------------------------------------------
// Waterline: signed pane-fraction distance (+ above water). Base, fish and the
// precipitation occluder share it so every pass clips on the same wavy edge.
// ---------------------------------------------------------------------------
const MW_LINE = `
// Mean waterline height as a fraction of the pane (from the bottom).
// uWin.w = 0 -> 0.715 (upper ~28.5% is sky); rises smoothly toward 0.975.
float mwCenter(){
  float e = clamp(uWin.w, 0.0, 1.0);
  return mix(0.715, 0.975, e) + 0.03 * e * (1.0 - e);
}
// Gentle multi-harmonic swell in pane fractions (~3 px peak on a 320 px rail).
float mwSwell(float x){
  float t = uTime;
  float rough = 1.0 + 0.55 * clamp(uWeatherEnv.z, 0.0, 1.0) + 0.45 * clamp(uAtmosphereExt.y, 0.0, 1.0);
  float h = 0.0072 * sin(x * 4.3 + t * 0.71)
          + 0.0041 * sin(x * 8.9 - t * 1.03 + 1.7)
          + 0.0019 * sin(x * 17.1 + t * 1.61 + 4.1)
          + 0.0008 * sin(x * 33.0 - t * 2.43 + 2.3);
  h += 0.0030 * sin(t * 0.37 + 0.6);
  return h * rough * mix(1.0, 0.18, uWin.w * uWin.w);
}
float mwLine(float x){ return gl_FragCoord.y / uRes.y - mwCenter() - mwSwell(x); }
// Pane fraction below the line -> metres of water (camera sinks with elevation).
float mwDepth(float s){ return s * 11.0 + uWin.w * 7.5; }
`;

// ---------------------------------------------------------------------------
// Water optics shared by the base pass and the fish fog. Requires mwSun()/mwMoon()
// in stage space (+Z forward) — the base pass maps them to the shared sky's
// uSunDir/uMoonDir, the fish pass to renderer-bound stage uniforms.
// ---------------------------------------------------------------------------
const MW_OPTICS = `
const vec3 MW_K = vec3(0.46, 0.105, 0.068);     // Beer-Lambert extinction per metre (red dies first)
const vec3 MW_ALBEDO = vec3(0.13, 0.60, 0.68);  // in-scatter tint: coastal turquoise
struct MwLight { vec3 dir; vec3 col; float up; float clear; float night; };
// The shared sky keeps a lit "sun" carrier above the horizon at night and an HDR
// (~5x) sun by day, so the water key light is gated by uMisc.y (nightFactor):
// sun weight (1 - night), moon weight night, and the HDR sun is normalised.
const float MW_SUN_GAIN = 0.6;
const float MW_MOON_GAIN = 0.30;
MwLight mwLight(){
  vec3 s = mwSun(), m = mwMoon();
  MwLight L;
  L.night = clamp(uMisc.y, 0.0, 1.0);
  float sw = ss(-0.05, 0.10, s.y) * (1.0 - L.night);
  float mw = ss(-0.04, 0.08, m.y) * L.night;
  L.dir = normalize(mix(s, m, mw / (sw + mw + 1e-4)) + vec3(0.0, 1e-3, 0.0));
  // Soft HDR compression: a 5x noon sun lands near 1.3, a dim 1.2 dusk sun near 0.8.
  float sunLum = dot(uSunCol, vec3(0.2126, 0.7152, 0.0722));
  L.col = uSunCol * sw / (1.0 + MW_SUN_GAIN * sunLum) + uMoonCol * mw * MW_MOON_GAIN;
  L.up = max(L.dir.y, 0.0);
  L.clear = (1.0 - 0.82 * clamp(uAtmosphereExt.y, 0.0, 1.0)) * exp(-1.1 * max(uAtmosphereExt.x, 0.0));
  return L;
}
// Downwelling irradiance just below the surface.
vec3 mwSurfaceE(MwLight L){
  float direct = (0.35 + 0.65 * sqrt(L.up)) * ss(-0.02, 0.10, L.up) * L.clear;
  vec3 skyFill = (uAmb * 0.95 + uZen * 0.30) * mix(1.0, 0.35, L.night);
  vec3 nightTeal = vec3(0.005, 0.080, 0.074) * L.night;   // moody midnight-teal floor (stays legible in storms)
  return L.col * direct + skyFill + nightTeal;
}
// Shaft / caustic tint: turquoise by day, silver moonlight at night.
vec3 mwShaftTint(MwLight L){ return mix(MW_ALBEDO, vec3(0.62, 0.80, 0.88), L.night); }
// Refracted light direction travelling down through the water.
vec3 mwLightInWater(MwLight L){ return refract(-L.dir, vec3(0.0, 1.0, 0.0), 0.7502); }
// Equilibrium in-scattered radiance at a given depth (horizontal sight lines).
vec3 mwVolume(float depthM, vec3 E, MwLight L){
  vec3 k = MW_K + vec3(0.02, 0.035, 0.05) * clamp(uWeatherEnv.z + 0.6 * uWeatherEnv.x, 0.0, 1.0);
  vec3 deep = mix(vec3(0.0035, 0.011, 0.040), vec3(0.0020, 0.017, 0.025), L.night);
  return E * MW_ALBEDO * 0.62 * exp(-k * depthM) + deep;
}
// Volumetric light shafts: noise along the surface intercept of each refracted
// light ray, fanning out from the light and fading with depth and cloud cover.
float mwShaftCoord(float qx, float sA, vec3 Lw){
  float slant = clamp(Lw.x / max(-Lw.y, 0.25), -1.1, 1.1);
  float toward = clamp(-Lw.z / max(-Lw.y, 0.25), 0.0, 1.0);
  return (qx - sA * slant * 0.9) / (1.0 + sA * (0.55 + 0.65 * toward));
}
float mwShafts(float xs, float sA){
  float t = uTime;
  float n = 0.50 * vn(vec2(xs * 9.0 + t * 0.060, t * 0.10))
          + 0.32 * vn(vec2(xs * 19.0 - t * 0.050, 3.1 + t * 0.17))
          + 0.18 * vn(vec2(xs * 41.0, 7.3 + t * 0.29));
  return ss(0.44, 0.86, n) * ss(0.0, 0.035, sA);
}
vec3 mwWater(float qx, float s, float depthM, MwLight L, vec3 E){
  vec3 col = mwVolume(depthM, E, L);
  float sA = s * uRes.y / uDpr / uWin.y;
  vec3 Lw = mwLightInWater(L);
  float lit = ss(0.0, 0.10, L.up) * L.clear * L.clear;
  if (lit > 0.002) {
    float sh = mwShafts(mwShaftCoord(qx, sA, Lw), sA);
    col += L.col * mwShaftTint(L) * sh * lit * exp(-depthM * 0.30) * mix(1.1, 1.6, L.night);
  }
  return col;
}
`;

const BASE_LIGHT = `
vec3 mwSun(){ return stageSunDir(); }
vec3 mwMoon(){ return stageMoonDir(); }
`;
const STAGE_LIGHT = `
vec3 mwSun(){ return uSunDir; }
vec3 mwMoon(){ return uMoonDir; }
`;

export const MIDWATER_FRAG = TERRESTRIAL_SKY_HEADER + TERRESTRIAL_SKY_HELPERS + BASE_LIGHT + MW_LINE + MW_OPTICS + `
out vec4 fragColor;

// q.y of the mean waterline; the shared sky horizon is pinned just above it.
float mwLineQ(){ return (mwCenter() * uRes.y / uDpr - uWin.z) / uWin.y - HOR; }

// ---- surface height field (for normals under the surface) ----
float mwHeight(vec2 p){
  float t = uTime;
  float h = 0.50 * sin(dot(p, vec2(0.86, 0.50)) * 1.7 + t * 1.10)
          + 0.32 * sin(dot(p, vec2(-0.42, 0.91)) * 2.9 - t * 1.45)
          + 0.20 * sin(dot(p, vec2(0.97, -0.24)) * 4.7 + t * 1.90);
  h += 0.34 * (vn(p * 1.6 + vec2(t * 0.35, -t * 0.22)) - 0.5);
  h += 0.16 * (vn(p * 3.4 - vec2(t * 0.50, t * 0.31)) - 0.5);
  return h;
}
// Expanding raindrop rings (gradient), one drop per cell, random timing.
vec2 mwRipple(vec2 p, float t){
  vec2 c = floor(p), f = fract(p) - 0.5;
  float h = hash21(c);
  float life = fract(t * (0.8 + 0.7 * h) + h * 7.0);
  vec2 d = f - (vec2(hash21(c + 3.1), hash21(c + 7.7)) - 0.5) * 0.5;
  float r = length(d) + 1e-4, R = life * 0.45;
  return d / r * sin((r - R) * 40.0) * exp(-abs(r - R) * 20.0) * (1.0 - life);
}
vec3 mwNormal(vec2 p, float amp){
  const float e = 0.05;
  float h = mwHeight(p);
  vec2 g = vec2(mwHeight(p + vec2(e, 0.0)) - h, mwHeight(p + vec2(0.0, e)) - h) / e;
  float rain = clamp(uWeatherEnv.z, 0.0, 1.0);
  if (rain > 0.01) g += rain * 2.4 * (mwRipple(p * 3.0, uTime) + mwRipple(p * 5.3 + 11.0, uTime * 1.3));
  return normalize(vec3(-g.x * amp, 1.0, -g.y * amp));
}

// ---- caustic web: warped ridge interference, two drifting scales ----
float mwCaustic(vec2 p, float t){
  vec2 w = vec2(vn(p * 0.7 + vec2(t * 0.11, 0.0)), vn(p * 0.7 + vec2(4.3, -t * 0.09))) - 0.5;
  vec2 r = p + w * 1.7;
  float a = 1.0 - abs(2.0 * vn(r * 1.9 + vec2(0.0, t * 0.21)) - 1.0);
  float b = 1.0 - abs(2.0 * vn(r * 3.3 - vec2(t * 0.17, 0.0) + 9.1) - 1.0);
  return pow(a, 6.0) * 0.60 + pow(b, 8.0) * 0.40 + pow(a * b, 3.0) * 0.45;
}

// ---- marine snow: sparse, jittered, three parallax scales ----
float mwSnow(vec2 p, float scale, float seed, float rMax){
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
// ---- micro-bubbles: sparse columns, per-column rise speed, sinusoidal wobble ----
float mwBubble(vec2 p, float scale, float seed, out float spec){
  float t = uTime;
  vec2 uv = p * scale;
  float column = floor(uv.x);
  spec = 0.0;
  if (hash21(vec2(column, seed)) < 0.58) return 0.0;
  uv.y -= t * (0.45 + 0.85 * hash21(vec2(column, seed + 2.3)));
  vec2 c = floor(uv), f = fract(uv);
  float h = hash21(c + seed * 1.3);
  if (h < 0.64) return 0.0;
  float r = mix(0.06, 0.16, hash21(c + seed + 4.4));
  vec2 ctr = vec2(0.5 + 0.2 * sin(t * (1.6 + 2.2 * h) + h * 31.0 + uv.y * 1.7), 0.3 + 0.4 * hash21(c + seed + 6.6));
  vec2 d = (f - ctr) / r;
  d.x *= 1.0 + 0.08 * sin(t * 9.0 + h * 20.0);
  float rr = length(d);
  if (rr > 1.15) return 0.0;
  float body = ss(1.0, 0.80, rr);
  spec = ss(0.45, 0.0, length(d - vec2(-0.36, 0.40)));
  return body * 0.10 + body * ss(0.55, 0.96, rr) * 0.32;
}

// ---- rain hitting the surface: brief splash crowns on the waterline ----
float mwSplash(float x, float px){
  float rain = clamp(uWeatherEnv.z, 0.0, 1.0);
  if (rain < 0.01 || px < -0.5 || px > 10.0) return 0.0;
  const float CELLS = 52.0;
  float u = x * CELLS, c = floor(u);
  float off = hash21(vec2(c, 1.7)) * 9.0;
  float clock = uTime * 2.6 + off;
  float slot = floor(clock), life = fract(clock);
  if (hash21(vec2(c, slot)) > rain * 0.40) return 0.0;
  float xo = (hash21(vec2(slot, c)) - 0.5) * 0.6;
  float dx = (fract(u) - 0.5 - xo) / CELLS * uWin.y;
  float height = (2.0 + 5.0 * hash21(vec2(c + 3.0, slot))) * sin(life * 3.14159);
  // Soft crown: wider at the base, tapering as it rises, fading over its life.
  float w = mix(1.6, 0.7, clamp(px / max(height, 0.5), 0.0, 1.0));
  return exp(-dx * dx / (w * w)) * ss(height + 0.8, height - 0.8, px) * (1.0 - life) * 0.45;
}

// ---- above the waterline: the REAL shared baked sky, clouds, sun, moon ----
vec3 mwAbove(vec2 q, float px){
  float film = exp(-max(px, 0.0) / 6.0);   // thin water film clinging to the glass
  float lift = (q.y - mwLineQ()) * 1.25 + 0.012;
  lift += film * 0.018 * (0.5 + 0.5 * sin(q.x * 70.0 + uTime * 1.3));
  vec3 rd = normalize(vec3(q.x, lift, F));
  vec3 col = sampleStageSkyLinear(rd);
  col = mix(col, stageHaze(rd) + uGlow * 0.06, exp(-max(rd.y, 0.0) * 55.0) * 0.35);
  col *= mix(vec3(1.0), vec3(0.84, 0.95, 0.97), film * 0.55);
  float splash = mwSplash(q.x, px);
  col += (uAmb * 0.8 + uKeyCol * 0.25 + vec3(0.10)) * splash * 0.9;
  return col;
}

// ---- below the waterline ----
vec3 mwBelow(vec2 q, float px, float s){
  MwLight L = mwLight();
  vec3 E = mwSurfaceE(L);
  float depthM = mwDepth(s);
  float sA = s * uRes.y / uDpr / uWin.y;
  vec3 col = mwWater(q.x, s, depthM, L, E);
  vec3 Lw = mwLightInWater(L);
  float lit = ss(0.0, 0.10, L.up) * L.clear;
  float t = uTime;

  // Caustic web concentrated in the upper water column.
  if (lit > 0.002) {
    float xs = mwShaftCoord(q.x, sA, Lw);
    float c = mwCaustic(vec2(xs * 11.0, sA * 5.0 + t * 0.05), t * 0.8);
    col += L.col * mwShaftTint(L) * c * lit * exp(-depthM * 0.62) * 0.75;
  }

  // Underside of the surface: Snell's window over the REAL baked sky, blending
  // into total internal reflection of the lit upper water.
  float bandW = 0.16 * mix(1.0, 0.75, uWin.w);
  float k = clamp(s / bandW, 0.0, 1.0);
  float wBand = pow(1.0 - k, 1.4);
  if (wBand > 0.003) {
    float theta = mix(1.22, 0.10, pow(k, 0.65));
    vec3 upRay = normalize(vec3(q.x * 0.75, sin(theta), cos(theta)));
    float zs = 0.35 / max(tan(theta), 0.08);
    vec2 sp = vec2(q.x * (0.6 + zs), zs) * 2.2;
    float amp = 0.17 * (1.0 + 1.1 * clamp(uWeatherEnv.z, 0.0, 1.0) + 0.7 * clamp(uAtmosphereExt.y, 0.0, 1.0));
    vec3 n = mwNormal(sp, amp);
    vec3 tr = refract(upRay, -n, 1.333);
    vec3 mirror = mwVolume(depthM * 0.25 + 0.35, E, L) * 1.30;
    vec3 snell = mirror;
    if (dot(tr, tr) > 1e-5) {
      float cosT = clamp(dot(tr, n), 0.0, 1.0);
      float R = 0.02 + 0.98 * pow(1.0 - cosT, 5.0);
      vec3 sky = sampleStageSkyLinear(normalize(vec3(tr.x, max(tr.y, 0.015), tr.z)));
      float glint = pow(max(dot(normalize(tr), L.dir), 0.0), 700.0) * 20.0 * L.clear;
      snell = (sky + L.col * glint) * (1.0 - R) * exp(-MW_K * 0.7) + mirror * R;
    }
    col = mix(col, snell, wBand * 0.96);
  }

  // Marine snow lit by the local water light (brighter inside the shafts).
  vec2 p = vec2(q.x, gl_FragCoord.y / uDpr / uWin.y);
  vec3 grain = E * MW_ALBEDO * exp(-MW_K * depthM) * 0.9 + L.col * lit * 0.08 + vec3(0.004, 0.010, 0.012);
  float snow = mwSnow(p, 22.0, 1.3, 0.11) + 0.8 * mwSnow(p, 37.0, 7.9, 0.10) + 0.6 * mwSnow(p, 61.0, 4.2, 0.09);
  col += grain * snow * 0.55 * (1.0 - wBand);

  // Sparse rising micro-bubbles with a soft specular dot (no rings, no tiling).
  float sp1, sp2;
  float b = mwBubble(p, 9.0, 2.7, sp1) + 0.8 * mwBubble(p, 15.0, 8.3, sp2);
  float bubbleFade = ss(2.0, 9.0, -px) * exp(-depthM * 0.12);
  vec3 bubbleLight = E * MW_ALBEDO * exp(-MW_K * depthM * 0.6) * 1.4 + L.col * lit * 0.20 + uAmb * 0.25;
  col += (bubbleLight * b + (L.col * lit + uAmb + vec3(0.03)) * (sp1 + 0.7 * sp2) * 0.35) * bubbleFade;

  // Storm lightning briefly floods the volume.
  col += vec3(0.42, 0.55, 0.85) * uWeatherEnv.w * 0.32 * exp(-depthM * 0.22);
  return col;
}

// ---- refractive glass meniscus where the water touches the lens ----
float mwBump(float x){ return exp(-x * x); }
vec3 mwMeniscus(vec3 col, float px){
  vec3 rim = uHor * 0.55 + uKeyCol * 0.16 + uAmb * 0.45 + vec3(0.012, 0.022, 0.026);
  float dark = mwBump((px - 0.6) / 1.15);
  float hi = mwBump((px - 2.5) / 0.85);
  float under = mwBump((px + 1.8) / 1.0);
  float shade = mwBump((px + 5.0) / 2.6);
  col *= 1.0 - 0.55 * dark - 0.22 * shade;
  return col + rim * (0.55 * hi + 0.42 * under);
}

void main(){
  vec2 q = viewQ();
  float line = mwLine(q.x);
  float px = line * uRes.y / uDpr;
  float a = ss(-0.75, 0.75, px);
  vec3 col = vec3(0.0);
  if (a > 0.0) col += a * mwAbove(q, px);
  if (a < 1.0) col += (1.0 - a) * mwBelow(q, px, max(-line, 0.0));
  fragColor = finish(mwMeniscus(col, px));
}
`;

// Depth-only: writes the nearest depth below the waterline so the shared
// precipitation pass (depth-tested, LEQUAL) stops exactly at the wavy surface.
export const MIDWATER_OCCLUDER_FRAG = GL3_COMMON_HEADER + STAGE_WEATHER_UNIFORMS + GL3_FRAG_HELPERS + MW_LINE + `
out vec4 fragColor;
void main(){
  if (mwLine(viewQ().x) > 0.0) discard;
  gl_FragDepth = 0.0;
  fragColor = vec4(0.0);
}
`;

export const FISH_VERT = GL3_COMMON_HEADER + `
layout(location = 0) in vec3 aPos;   // x: nose (+1) .. tail (-1.42), y: dorsal, z: lateral
layout(location = 1) in vec4 aFish;  // x: school + seed, y: world height, z: distance, w: swim rate (signed)
out vec3 vN;
out float vBack;
out float vDist;
void main(){
  float school = floor(aFish.x), seed = fract(aFish.x);
  float t = uTime, rate = aFish.w;
  float phase = seed * 0.9 + t * rate + school * 2.1;
  float R = 3.3 + 1.3 * fract(school * 0.37);
  float zA = 1.1 + 0.7 * fract(school * 0.71);
  float bob = 0.20 * sin(phase * 1.7 + seed * 6.2831);
  vec3 center = vec3(sin(phase) * R, aFish.y + bob, aFish.z + cos(phase) * zA);
  vec3 jitter = vec3(hash21(vec2(seed, 1.3)), hash21(vec2(seed, 2.9)), hash21(vec2(seed, 4.7))) - 0.5;
  center += jitter * vec3(1.0, 0.42, 1.1) + 0.07 * vec3(sin(t * 0.9 + seed * 20.0), sin(t * 1.3 + seed * 11.0), cos(t * 0.7 + seed * 5.0));
  vec3 tangent = normalize(vec3(cos(phase) * R, 0.34 * cos(phase * 1.7 + seed * 6.2831), -sin(phase) * zA) * sign(rate));
  vec3 side = normalize(cross(vec3(0.0, 1.0, 0.0), tangent));
  vec3 up = cross(tangent, side);
  float size = (0.15 + 0.13 * fract(school * 0.53)) * (0.82 + 0.36 * fract(seed * 7.3));
  // Sinusoidal body undulation: stiff head, travelling wave toward the tail.
  float body = clamp((1.0 - aPos.x) * 0.5, 0.0, 1.25);
  float swim = t * (8.0 + 3.0 * seed) + seed * 6.2831 + aPos.x * 2.6;
  vec3 local = vec3(aPos.x, aPos.y, aPos.z + sin(swim) * 0.26 * body * body);
  vec3 pos = center + size * (tangent * local.x + up * local.y + side * local.z);
  vec3 nl = normalize(vec3(0.12 * aPos.x, aPos.y * 3.0, aPos.z * 7.0) + vec3(0.0, 1e-3, 0.0));
  vN = normalize(tangent * nl.x + up * nl.y + side * nl.z);
  vBack = aPos.y * 4.5;
  vec3 ro = vec3(0.0, -1.35 * uWin.w, 0.0);
  vDist = length(pos - ro);
  gl_Position = projectWin(pos, ro, 0.0, 0.1, 40.0);
}
`;

export const FISH_FRAG = GL3_COMMON_HEADER + STAGE_WEATHER_UNIFORMS + GL3_FRAG_HELPERS + STAGE_LIGHT + MW_LINE + MW_OPTICS + `
in vec3 vN;
in float vBack;
in float vDist;
out vec4 fragColor;
void main(){
  vec2 q = viewQ();
  float line = mwLine(q.x);
  if (line > -0.006) discard;
  float s = -line, depthM = mwDepth(s);
  MwLight L = mwLight();
  vec3 E = mwSurfaceE(L);
  vec3 Lw = mwLightInWater(L);
  vec3 n = normalize(vN);
  // Countershading: dark dorsal, silver belly; lit from above by the filtered light.
  vec3 alb = mix(vec3(0.60, 0.68, 0.72), vec3(0.030, 0.070, 0.090), ss(-0.45, 0.55, vBack));
  vec3 Ez = E * MW_ALBEDO * exp(-MW_K * depthM);
  float wrap = 0.40 + 0.60 * max(n.y, 0.0);
  float key = max(dot(n, -Lw), 0.0) * ss(0.0, 0.10, L.up) * L.clear;
  vec3 col = alb * (Ez * (1.1 * wrap + 0.9 * key) + uAmb * 0.05);
  col += Ez * 0.6 * pow(1.0 - abs(n.z), 3.0) * 0.25;
  // Beer-Lambert sight-line fog into the exact water colour behind the fish.
  float fog = 1.0 - exp(-(vDist - 2.0) * 0.16 - 0.12);
  col = mix(col, mwWater(q.x, s, depthM, L, E), clamp(fog, 0.0, 1.0));
  fragColor = finish(col);
}
`;

// Lofted spindle body (9 elliptical rings x 8), forked tail and a dorsal fin.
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

  // [count, school id, world height, distance, swim rate]
  const schools = [[16, 0, 0.75, 6.4, 0.24], [14, 1, -0.55, 9.5, -0.19], [18, 2, 2.3, 14.0, 0.15], [5, 3, -0.15, 4.8, -0.11]];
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
