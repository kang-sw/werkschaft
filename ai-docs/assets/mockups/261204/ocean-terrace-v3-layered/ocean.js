// Ocean terrace v3: ocean + terrace forward pass seen through a fixed off-axis balcony portal.
// Sky radiance, cloud opacity and the parallax cloud shadows come from the layered baker in
// clouds.js through CLOUD_GLSL_SAMPLERS; water, stone and glass are analytic.
//
// Distance LOD: every swell band is weighted by how many device pixels its wavelength still
// spans at the ray distance t (foreshortened along the view, lateral across it). Bands that
// fall below the cut threshold are skipped, ripple octaves fade out by distance, the sea
// intersection spends fewer refinement steps on far water, and the near sea skips the
// second (horizon fog) sky lookup. The near water keeps every band and ripple octave.
import {
  CLOUD_TEX_WIDTH, CLOUD_TEX_HEIGHT, SHADOW_TEX_SIZE, SHADOW_EXTENT_M, LAYER_COUNT, CLOUD_GLSL_SAMPLERS,
} from './clouds.js';

export const SWELL_COUNT = 14;
const HEIGHT_SWELLS = 6;
const RIPPLE_OCTAVES = 3;
const GOLDEN_ANGLE = 2.39996323;
// Non-harmonic octave steps: no two bands ever share a common period.
const OCTAVE_RATIOS = [1.27, 1.414, 1.618, 1.19, 1.348, 1.53];
// Ripple octaves: base frequency (cycles/m), step, and the distance (m) where each one ends.
const RIPPLE_BASE_F = 0.71;
const RIPPLE_STEP = 2.2361;
const RIPPLE_END_M = [210, 125, 80];
const RIPPLE_SKIP_LOD = 0.04;   // octave weight below which the LOD path skips the noise lookup

// World layout in metres. The deck sits on a cliff-top villa, the eye 1.6 m above the deck.
// The portal plane coincides with the framing columns, so the columns stay pinned to the
// far edges while everything else parallaxes.
export const LAYOUT = Object.freeze({
  deckY: 9.0, eyeHeight: 1.6, windowZ: 3.0, railZ: 6.5, horizonFraction: 0.42,
});

// Per-quality distance LOD. fullPx: a band keeps its full weight while its wavelength spans
// at least this many device pixels along its own direction; cutPx: it is skipped below
// this. The thresholds only remove bands that would alias into crawling sparkle (sub-2 px
// along the grazing view); wider ones stay because they carry the v2 look. rippleScale
// stretches the ripple end distances.
export const OCEAN_LOD = Object.freeze({
  lite: { fullPx: 4.2, cutPx: 2.1, rippleScale: 0.75 },
  balanced: { fullPx: 3.2, cutPx: 1.6, rippleScale: 1.0 },
  high: { fullPx: 2.4, cutPx: 1.2, rippleScale: 1.3 },
});

// Sea-intersection refinement steps by mean-plane distance (LOD on); beyond the last bound
// the sea is its mean plane. Tuned against a 12-step reference of the same surface: p95
// error <= 0.3 along-view px (most buckets <= 0.15) up to 20 m/s wind. The near bracket is
// narrow (3 steps suffice), mid water keeps v2's four, and past 400 m one pixel spans tens
// of metres along the view, so two steps hold the same error.
const ISECT_STEPS = [[60, 3], [400, 4], [1800, 2]];
// Swell displacement fades out between these distances on both paths: an earlier fade saves
// almost nothing (few pixels lie that far) but visibly changes the grazing far band.
const DISPLACE_FADE_FULL = [600, 1800];
const DISPLACE_FADE_LOD = DISPLACE_FADE_FULL;
const FOG_DENSITY = 0.000105;
const FOG_SKY_MIN = 0.02;     // below this fog weight the horizon colour comes from the palette

const VERTEX = `#version 300 es
precision highp float;
out vec2 vNdc;
void main() {
  vec2 p = vec2(float((gl_VertexID << 1) & 2), float(gl_VertexID & 2));
  vNdc = p * 2.0 - 1.0;
  gl_Position = vec4(vNdc, 0.0, 1.0);
}`;

const FRAGMENT = `#version 300 es
precision highp float;
precision highp int;
precision highp sampler2D;
${CLOUD_GLSL_SAMPLERS}
in vec2 vNdc;
out vec4 oFrag;

uniform vec2 uORes;
uniform vec3 uOEye;
uniform vec4 uOWin;       // portal centre xy and half extents (m) at z = -uOWinZ
uniform float uOWinZ;
uniform float uOTime;
uniform vec3 uOSunDir;
uniform vec3 uOSunCol;
uniform vec3 uOAmbient;
uniform vec3 uOZenith;
uniform vec3 uOHorizon;
uniform vec3 uOFog;
uniform vec3 uOSeaDeep;   // palette-harmonised deep body
uniform vec3 uOSeaMid;    // sunlit sapphire upwelling
uniform vec3 uOSeaShade;  // cloud-shadowed indigo
uniform vec3 uOSeaSss;    // emerald-turquoise crest transmission
uniform vec2 uOWind;      // unit XZ direction the swell travels toward
uniform float uOFoam;
uniform float uOExposure;
uniform float uOHMax;     // displacement envelope of the refined swells
uniform float uOShadowGain;
uniform vec4 uOWaveA[${SWELL_COUNT}];  // dir.xz, wavenumber, amplitude
uniform vec4 uOWaveB[${SWELL_COUNT}];  // omega, phase, warp wavenumber, warp radians
uniform float uOSteepTail[${SWELL_COUNT}]; // lost slope variance of bands i.. when all are skipped
uniform vec4 uOTerrace;   // deck y, rail z, column inner x, column z
uniform vec4 uOLod;       // full px, cut px, ripple distance scale, 1 = distance LOD on

const float O_PI = 3.14159265;
const vec3 O_LUMA = vec3(0.2126, 0.7152, 0.0722);

float oHash(vec2 p) {
  uvec2 q = uvec2(ivec2(floor(p)) + ivec2(16777216)) * uvec2(1597334673u, 3812015801u);
  uint n = (q.x ^ q.y) * 1597334673u;
  return float(n >> 8u) * (1.0 / 16777216.0);
}
// Quintic value noise with analytic derivatives: (value, d/dx, d/dy).
vec3 oNoised(vec2 x) {
  vec2 i = floor(x);
  vec2 f = x - i;
  vec2 u = f * f * f * (f * (f * 6.0 - 15.0) + 10.0);
  vec2 du = 30.0 * f * f * (f * (f - 2.0) + 1.0);
  float a = oHash(i), b = oHash(i + vec2(1.0, 0.0));
  float c = oHash(i + vec2(0.0, 1.0)), d = oHash(i + vec2(1.0, 1.0));
  float k1 = b - a, k2 = c - a, k4 = a - b - c + d;
  return vec3(a + k1 * u.x + k2 * u.y + k4 * u.x * u.y,
              du * vec2(k1 + k4 * u.y, k2 + k4 * u.x));
}

// ---------------------------------------------------------------- level of detail
// Isotropic footprint (m) used by the legacy band filter and the glints.
float oFootprint(float t, vec3 rd, float pixAng) {
  return t * pixAng / sqrt(max(-rd.y, 0.012));
}
// One device pixel on the sea at ray distance t: x along the view (foreshortened by the
// grazing angle), y across it.
vec2 oFootprintDL(float t, vec3 rd, float pixAng) {
  return vec2(t * pixAng / max(-rd.y, 0.012), t * pixAng);
}
float oBandFilter(float k, float fp) { return exp(-k * k * fp * fp * 0.35); }
// Distance LOD weight of one swell band: 1 while its wavelength spans >= uOLod.x pixels
// along its own direction, 0 below uOLod.y pixels.
float oBandLod(vec4 A, vec2 fpDL, vec2 viewXZ) {
  // The direction-weighted footprint never exceeds the larger axis, so a band that spans
  // uOLod.x pixels even there is fully resolved without the anisotropic test.
  if (uOLod.w < 0.5 || A.z * max(fpDL.x, fpDL.y) * uOLod.x <= 6.2831853) return 1.0;
  float along = dot(A.xy, viewXZ);
  float across = A.x * viewXZ.y - A.y * viewXZ.x;
  float fpw = length(vec2(along * fpDL.x, across * fpDL.y));
  float lambdaPx = 6.2831853 / (A.z * max(fpw, 1e-5));
  return smoothstep(uOLod.y, uOLod.x, lambdaPx);
}
// Upper bound of oBandLod over all directions (the across-view footprint is the smallest).
// It falls monotonically with k, so the first band it rules out ends the band loop.
float oBandLodMax(float k, vec2 fpDL) {
  if (uOLod.w < 0.5) return 1.0;
  return smoothstep(uOLod.y, uOLod.x, 6.2831853 / (k * max(min(fpDL.x, fpDL.y), 1e-5)));
}
float oDisplacement(float t) {
  vec2 fade = uOLod.w > 0.5 ? vec2(${DISPLACE_FADE_LOD[0]}.0, ${DISPLACE_FADE_LOD[1]}.0)
                            : vec2(${DISPLACE_FADE_FULL[0]}.0, ${DISPLACE_FADE_FULL[1]}.0);
  return 1.0 - smoothstep(fade.x, fade.y, t);
}

// ---------------------------------------------------------------- swell field
// Each band is a sharp-crested exp(sin) wave whose phase is bent by a slow perpendicular
// warp and whose amplitude breathes in travelling groups. Directions follow golden-angle
// offsets inside a widening wind cone and the wavenumbers step by non-harmonic ratios, so
// crests never lock into a lattice.
// v2 reference height (LOD off): footprint filter only, evaluated per sample.
float oHeightRef(vec2 p, float fp) {
  float h = 0.0;
  for (int i = 0; i < ${HEIGHT_SWELLS}; i++) {
    vec4 A = uOWaveA[i];
    float w = oBandFilter(A.z, fp);
    if (w < 0.003) continue;
    vec4 B = uOWaveB[i];
    vec2 perp = vec2(-A.y, A.x);
    float along = dot(A.xy, p);
    float warp = B.w * sin(B.z * dot(perp, p) + B.y * 1.73 + uOTime * B.x * 0.11);
    float ph = A.z * along - B.x * uOTime + B.y + warp;
    float env = 0.72 + 0.28 * sin(0.23 * (A.z * along - 0.5 * B.x * uOTime) + B.y * 2.1);
    h += A.w * env * w * (exp(sin(ph) - 1.0) - 0.4658);
  }
  return h;
}

// xy: surface slope (dh/dx, dh/dz), z: height, w: crest sharpness 0..1.
// Each band keeps its own direction-aware LOD weight (a short band crossing the view stays
// while one running along it fades). Bands run from long to short, so once even the
// best-oriented band is unresolvable every shorter one is too: the loop ends there and the
// skipped tail's slope variance is added in one lookup. With the LOD off this is exactly
// the v2 band set.
vec4 oSwell(vec2 p, float fp, vec2 fpDL, vec2 viewXZ, inout float lostVar) {
  vec2 slope = vec2(0.0);
  float h = 0.0, crest = 0.0, crestW = 0.0;
  for (int i = 0; i < ${SWELL_COUNT}; i++) {
    vec4 A = uOWaveA[i];
    float filt = oBandFilter(A.z, fp);
    if (filt * oBandLodMax(A.z, fpDL) < 0.003) { lostVar += uOSteepTail[i]; break; }
    float w = filt * oBandLod(A, fpDL, viewXZ);
    float steep = A.w * A.z;
    // Slope energy the pixel can no longer resolve broadens the specular lobe.
    lostVar += steep * steep * 0.2 * (1.0 - w * w);
    if (w < 0.003) continue;
    vec4 B = uOWaveB[i];
    vec2 perp = vec2(-A.y, A.x);
    float along = dot(A.xy, p);
    float wa = B.z * dot(perp, p) + B.y * 1.73 + uOTime * B.x * 0.11;
    float ph = A.z * along - B.x * uOTime + B.y + B.w * sin(wa);
    float env = 0.72 + 0.28 * sin(0.23 * (A.z * along - 0.5 * B.x * uOTime) + B.y * 2.1);
    float s = sin(ph), c = cos(ph);
    float e = exp(s - 1.0);
    float amp = A.w * env * w;
    vec2 g = A.z * A.xy + B.w * cos(wa) * B.z * perp;
    h += amp * (e - 0.4658);
    slope += amp * e * c * g;
    crest += amp * e * e * e;
    crestW += A.w * w;
  }
  return vec4(slope, h, crest / max(crestW, 1e-4));
}

// Domain-warped, golden-angle oriented capillary layers that scroll with the wind. Each
// octave fades out by ray distance (and by footprint), so the near water keeps all three.
vec2 oRipples(vec2 p, float fp, float t, inout float lostVar) {
  vec2 slope = vec2(0.0);
  float rScale = uOLod.w > 0.5 ? uOLod.z : 100.0;
  float near = exp(-fp * fp * 3.0) * (1.0 - smoothstep(0.5, 1.0, t / (${RIPPLE_END_M[0]}.0 * rScale)));
  vec2 q = p;
  if (near > 0.02) {
    vec2 wp = p * 0.137 + uOWind * uOTime * 0.045;
    vec2 warp = vec2(oNoised(wp).x, oNoised(wp * 1.31 + vec2(17.3, 5.9)).x) - 0.5;
    q += warp * 2.6 * near;
  }
  float ang0 = atan(uOWind.y, uOWind.x);
  float rippleEnd[${RIPPLE_OCTAVES}] = float[](${RIPPLE_END_M.map(v => `${v}.0`).join(', ')});
  for (int i = 0; i < ${RIPPLE_OCTAVES}; i++) {
    float fi = float(i);
    float f = ${RIPPLE_BASE_F} * pow(${RIPPLE_STEP}, fi);
    float amp = 0.078 * pow(0.8, fi);
    float end = rippleEnd[i] * rScale;
    float w = oBandFilter(6.2831853 * f, fp) * (1.0 - smoothstep(end * 0.5, end, t));
    lostVar += amp * amp * 0.45 * (1.0 - w * w);
    if (w < (uOLod.w > 0.5 ? ${RIPPLE_SKIP_LOD} : 0.01)) continue;
    float a = ang0 + 0.53 + ${GOLDEN_ANGLE} * fi;
    vec2 cs = vec2(cos(a), sin(a));
    mat2 R = mat2(cs.x, -cs.y, cs.y, cs.x);
    vec2 stretch = vec2(1.0, 0.42);
    vec2 uv = (R * q) * stretch * f + vec2(uOTime * (0.38 + 0.21 * fi), uOTime * 0.05 * fi);
    vec3 n = oNoised(uv + fi * 19.7);
    slope += amp * w * (transpose(R) * (stretch * n.yz));
  }
  return slope;
}

float oGGX(float NoH, float a) {
  float a2 = a * a;
  float d = NoH * NoH * (a2 - 1.0) + 1.0;
  return a2 / (O_PI * d * d);
}
float oSmith(float NoV, float NoL, float a) {
  float a2 = a * a;
  float gv = 2.0 * NoV / (NoV + sqrt(a2 + (1.0 - a2) * NoV * NoV));
  float gl = 2.0 * NoL / (NoL + sqrt(a2 + (1.0 - a2) * NoL * NoL));
  return gv * gl;
}

// Twinkling "윤슬" sparkles. Per-cell facets switch on with a probability that follows a
// broad stylised lobe around the sun half-vector, so glitter spreads well past the narrow
// GGX road; the cell size follows the pixel footprint (power-of-two LOD) so sparkles stay
// 1-3 px instead of aliasing into noise.
float oGlints(vec2 p, vec3 n, vec3 H, float fp, float t) {
  float lobe = exp(-(1.0 - max(dot(n, H), 0.0)) * 11.0);
  if (lobe < 0.004 || t > 1400.0) return 0.0;
  float lod = ceil(log2(max(fp * 16.0, 1.0)));
  vec2 g = p * (2.7 / exp2(lod));
  vec2 cell = floor(g);
  vec2 f = g - cell;
  cell += lod * 17.0;
  float r1 = oHash(cell), r2 = oHash(cell + vec2(37.0, 11.0)), r3 = oHash(cell + vec2(5.0, 71.0));
  float on = step(1.0 - lobe * 0.2, r3);
  vec2 centre = vec2(0.25 + 0.5 * r2, 0.25 + 0.5 * r1);
  float spot = smoothstep(0.3, 0.0, length(f - centre));
  float twinkle = pow(0.5 + 0.5 * sin(uOTime * (2.0 + 5.0 * fract(r1 * 7.13)) + r2 * 40.0), 4.0);
  return on * spot * twinkle * (1.0 - smoothstep(350.0, 1400.0, t)) / (1.0 + 0.6 * lod);
}

float oSeaGapRef(vec3 ro, vec3 rd, float t, float pixAng) {
  vec3 p = ro + rd * t;
  return p.y - oHeightRef(p.xz, oFootprint(t, rd, pixAng)) * oDisplacement(t);
}

// v2 reference intersection (LOD off): Illinois regula falsi between the swell envelope
// planes, four steps everywhere inside the wide displacement fade.
float oIntersectSeaRef(vec3 ro, vec3 rd, float pixAng) {
  float tPlane = ro.y / -rd.y;
  if (tPlane > ${DISPLACE_FADE_FULL[1]}.0) return tPlane;
  float tA = (ro.y - uOHMax) / -rd.y;
  float tB = (ro.y + uOHMax) / -rd.y;
  float fa = oSeaGapRef(ro, rd, tA, pixAng);
  float fb = oSeaGapRef(ro, rd, tB, pixAng);
  if (fa < 0.0) return tA;
  if (fb > 0.0) return tB;
  int side = 0;
  for (int i = 0; i < 4; i++) {
    float t = mix(tA, tB, fa / (fa - fb));
    float f = oSeaGapRef(ro, rd, t, pixAng);
    if (f > 0.0) { tA = t; fa = f; if (side == 1) fb *= 0.5; side = 1; }
    else { tB = t; fb = f; if (side == -1) fa *= 0.5; side = -1; }
  }
  return mix(tA, tB, fa / (fa - fb));
}

// Per-ray band table of the distance-LOD intersection (generated straight-line code, no
// arrays): along a ray d metres past the mean-plane hit, band i's phase is
// T.x + d*(T.y + d*T.z) and its weighted envelope E.x + d*(E.y + d*E.z). The swell phase
// is linear in d; the slow warp and group-envelope sines enter as second-order Taylor terms
// (their arguments move < 1 rad across any bracket), so each refinement step costs one sin
// and one exp per resolvable band.
${Array.from({ length: HEIGHT_SWELLS }, (_, i) => `vec4 oRayT${i}; vec3 oRayE${i};`).join('\n')}
int oRayBands;

float oRayTerm(float d, vec4 T, vec3 E) {
  float ph = T.x + d * (T.y + d * T.z);
  return (E.x + d * (E.y + d * E.z)) * (exp(sin(ph) - 1.0) - 0.4658);
}
// Fills one table row with the same band weights as oSwell; false (a zero row) while the
// band is unresolvable, and live turns false once every shorter band is too.
bool oRayBand(int i, vec2 pc, vec2 dir, float fp, vec2 fpDL, vec2 viewXZ, inout bool live,
              out vec4 T, out vec3 E) {
  T = vec4(0.0); E = vec3(0.0);
  if (!live) return false;
  vec4 A = uOWaveA[i];
  float filt = oBandFilter(A.z, fp);
  if (filt * oBandLodMax(A.z, fpDL) < 0.003) { live = false; return false; }
  float w = filt * oBandLod(A, fpDL, viewXZ);
  if (w < 0.003) return false;
  vec4 B = uOWaveB[i];
  vec2 perp = vec2(-A.y, A.x);
  float ka1 = A.z * dot(A.xy, dir);
  float kac = A.z * dot(A.xy, pc);
  float wa1 = B.z * dot(perp, dir);
  float wac = B.z * dot(perp, pc) + B.y * 1.73 + uOTime * B.x * 0.11;
  float sw = sin(wac), cw = cos(wac);
  T = vec4(kac - B.x * uOTime + B.y + B.w * sw, ka1 + B.w * cw * wa1, -0.5 * B.w * sw * wa1 * wa1, 0.0);
  float ea = 0.23 * kac + B.y * 2.1 - 0.115 * B.x * uOTime;
  float e1 = 0.23 * ka1;
  float se = sin(ea), ce = cos(ea);
  E = A.w * w * vec3(0.72 + 0.28 * se, 0.28 * ce * e1, -0.14 * se * e1 * e1);
  return true;
}
float oRayHeight(float tc, float d) {
  float h = 0.0;
${Array.from({ length: HEIGHT_SWELLS }, (_, i) => `  if (oRayBands > ${i}) h += oRayTerm(d, oRayT${i}, oRayE${i});`).join('\n')}
  return h * (1.0 - smoothstep(${DISPLACE_FADE_LOD[0]}.0, ${DISPLACE_FADE_LOD[1]}.0, tc + d));
}

// Distance-LOD intersection. The bracket spans only +-hMax around the mean plane, so each
// band's LOD weight and phase expansion are set up once per ray at the mean-plane hit and
// every refinement step reuses them. Unresolvable short bands drop out of the table, near
// water takes fewer steps because its bracket is narrow, and beyond the displacement fade
// the sea is its mean plane.
float oIntersectSeaLod(vec3 ro, vec3 rd, float pixAng, vec2 viewXZ) {
  float tPlane = ro.y / -rd.y;
  if (tPlane > ${DISPLACE_FADE_LOD[1]}.0) return tPlane;
  float fp = oFootprint(tPlane, rd, pixAng);
  vec2 fpDL = oFootprintDL(tPlane, rd, pixAng);
  vec2 pc = ro.xz + rd.xz * tPlane;
  bool live = true;
  oRayBands = 0;
${Array.from({ length: HEIGHT_SWELLS }, (_, i) => `  if (oRayBand(${i}, pc, rd.xz, fp, fpDL, viewXZ, live, oRayT${i}, oRayE${i})) oRayBands = ${i + 1};`).join('\n')}
  int steps = tPlane < ${ISECT_STEPS[0][0]}.0 ? ${ISECT_STEPS[0][1]} : (tPlane < ${ISECT_STEPS[1][0]}.0 ? ${ISECT_STEPS[1][1]} : ${ISECT_STEPS[2][1]});
  float env = uOHMax * max(oDisplacement(tPlane * 0.85), 0.05);
  float tA = (ro.y - env) / -rd.y;
  float tB = (ro.y + env) / -rd.y;
  float fa = ro.y + rd.y * tA - oRayHeight(tPlane, tA - tPlane);
  float fb = ro.y + rd.y * tB - oRayHeight(tPlane, tB - tPlane);
  if (fa < 0.0) return tA;
  if (fb > 0.0) return tB;
  int side = 0;
  for (int i = 0; i < 4; i++) {
    if (i >= steps) break;
    float t = mix(tA, tB, fa / (fa - fb));
    float f = ro.y + rd.y * t - oRayHeight(tPlane, t - tPlane);
    if (f > 0.0) { tA = t; fa = f; if (side == 1) fb *= 0.5; side = 1; }
    else { tB = t; fb = f; if (side == -1) fa *= 0.5; side = -1; }
  }
  return mix(tA, tB, fa / (fa - fb));
}

vec3 oOcean(vec3 ro, vec3 rd, float pixAng) {
  vec2 viewXZ = normalize(rd.xz + vec2(1e-5, 0.0));
  float t = uOLod.w > 0.5 ? oIntersectSeaLod(ro, rd, pixAng, viewXZ) : oIntersectSeaRef(ro, rd, pixAng);
  vec3 p = ro + rd * t;
  float fp = oFootprint(t, rd, pixAng);
  vec2 fpDL = oFootprintDL(t, rd, pixAng);
  float lostVar = 0.0;
  vec4 sw = oSwell(p.xz, fp, fpDL, viewXZ, lostVar);
  vec2 slope = sw.xy + oRipples(p.xz, fp, t, lostVar);
  vec3 n = normalize(vec3(-slope.x, 1.0, -slope.y));
  vec3 v = -rd;
  vec3 L = uOSunDir;
  float sunUp = smoothstep(-0.03, 0.05, L.y);
  float shadow = sampleCloudShadow(p.xz);
  float lit = clamp((shadow - 0.18) / 0.82, 0.0, 1.0);
  // Cloud shadows read slightly stronger on the water than the physical transmittance.
  float litS = pow(lit, uOShadowGain);
  float sunVis = mix(0.18, 1.0, litS) * sunUp;

  // Mirror-soft sky reflection: the swell tilts the reflection, the fine texture only
  // shivers it.
  vec3 nr = normalize(vec3(-slope.x * 0.6, 1.0, -slope.y * 0.6));
  vec3 r = reflect(rd, nr);
  r.y = abs(r.y) + 0.003;
  vec3 skyR = sampleBakedSky(normalize(r));
  float F = 0.02 + 0.98 * pow(1.0 - clamp(dot(nr, v), 0.0, 1.0), 5.0);

  // Deep sapphire body from the palette; cloud shadow sinks it toward indigo.
  float ambL = max(dot(uOAmbient, O_LUMA), 1e-3);
  float sunL = dot(uOSunCol, O_LUMA) * (0.35 + 0.65 * max(L.y, 0.0));
  float upwell = 0.55 + 0.45 * clamp(-rd.y * 3.0, 0.0, 1.0);
  vec3 body = mix(uOSeaShade, uOSeaDeep, 0.38 + 0.62 * litS) * ambL * 1.6
            + uOSeaMid * sunL * sunVis * 0.3 * upwell;

  // Emerald-turquoise transmission through thin, sunlit crests.
  float crestH = clamp(sw.z / max(uOHMax, 0.05) * 0.85 + 0.42, 0.0, 1.0);
  float crest = smoothstep(0.38, 1.0, crestH) * 0.75 + sw.w * 0.55;
  vec2 sunXZ = normalize(L.xz + vec2(1e-4));
  float fwd = pow(clamp(dot(viewXZ, sunXZ) * 0.5 + 0.5, 0.0, 1.0), 2.5);
  float facing = clamp(1.0 - dot(n, v) * 0.85, 0.0, 1.0);
  vec3 sssCol = uOSeaSss * mix(0.82, 1.1, fwd);
  float nearT = exp(-t * 0.0011);
  vec3 sss = sssCol * crest * nearT * (
      sunL * sunVis * (0.03 + 0.10 * fwd) * facing
    + ambL * 0.16);

  // Dual-lobe GGX sun road: a tight sparkling core plus broad silk sheen.
  vec3 H = normalize(L + v);
  float NoV = max(dot(n, v), 1e-3);
  float NoL = max(dot(n, L), 0.0);
  float NoH = max(dot(n, H), 0.0);
  float VoH = max(dot(v, H), 0.0);
  float Fs = 0.02 + 0.98 * pow(1.0 - VoH, 5.0);
  float a1 = sqrt(0.0024 + 2.0 * lostVar);
  float a2 = sqrt(0.05 + 2.0 * lostVar);
  float spec = (oGGX(NoH, a1) * oSmith(NoV, NoL, a1) * 0.62
              + oGGX(NoH, a2) * oSmith(NoV, NoL, a2) * 0.38) * Fs / (4.0 * NoV);
  spec = min(spec, 60.0);
  float glint = oGlints(p.xz, n, H, fp, t);
  vec3 sun = uOSunCol * sunUp * pow(shadow, 1.6) * mix(0.25, 1.0, litS) * (spec + glint * 9.0);

  // Anime sea: the steep foreground keeps its sapphire body; the mirror only takes over
  // toward the grazing horizon band. Below the band the reflection is cobalt-tinted.
  float horizonBand = smoothstep(0.06, 0.004, -rd.y);
  float reflW = mix(0.2, 1.0, horizonBand);
  vec3 reflTint = mix(vec3(0.55, 0.72, 1.0), vec3(1.0), horizonBand);
  vec3 col = (body + sss) * (1.0 - F) + skyR * reflTint * F * reflW * mix(0.6, 1.0, litS) + sun;

  // Delicate wisps on the steepest crests in windy presets only.
  if (uOFoam > 0.001 && t < 1100.0) {
    vec2 fq = p.xz * vec2(0.31, 0.83) + uOWind * uOTime * 0.4;
    float streak = oNoised(fq).x * 0.6 + oNoised(fq * 2.7 + 3.1).x * 0.4;
    float foam = uOFoam * smoothstep(0.66, 0.95, sw.w * 1.15 + (streak - 0.5) * 0.55)
               * (1.0 - smoothstep(180.0, 1100.0, t));
    vec3 foamCol = vec3(0.92, 0.97, 1.0) * (uOAmbient * 0.75 + uOSunCol * max(L.y, 0.0) * sunVis * 0.22);
    col = mix(col, foamCol, clamp(foam, 0.0, 1.0) * 0.7);
  }

  // Aerial perspective dissolves the far sea into the baked horizon. While the fog weight
  // is tiny the palette fog colour stands in for the second sky lookup.
  float fog = 1.0 - exp(-t * ${FOG_DENSITY});
  fog = max(fog, smoothstep(-0.010, -0.0004, rd.y));
  vec3 horizon = uOFog;
  if (uOLod.w < 0.5 || fog > ${FOG_SKY_MIN}) {
    vec3 baked = sampleBakedSky(normalize(vec3(rd.x, 0.005, rd.z)));
    horizon = uOLod.w < 0.5 ? baked : mix(uOFog, baked, smoothstep(${FOG_SKY_MIN}, ${FOG_SKY_MIN * 2.5}, fog));
  }
  return mix(col, horizon, fog);
}

// --------------------------------------------------------------- terrace
float oBox(vec3 ro, vec3 rd, vec3 c, vec3 b, out vec3 nrm) {
  vec3 sd = mix(rd, vec3(1e-6), lessThan(abs(rd), vec3(1e-6)));
  vec3 m = 1.0 / sd;
  vec3 n = m * (ro - c);
  vec3 k = abs(m) * b;
  vec3 t1 = -n - k, t2 = -n + k;
  float tN = max(max(t1.x, t1.y), t1.z);
  float tF = min(min(t2.x, t2.y), t2.z);
  nrm = vec3(0.0, 1.0, 0.0);
  if (tN > tF || tN <= 0.0) return 1e9;
  nrm = -sign(sd) * step(t1.yzx, t1.xyz) * step(t1.zxy, t1.xyz);
  return tN;
}

// Analytic, penumbra-softened sun occlusion for the rail, curb, glass and columns.
float oTerraceShadow(vec3 p, vec3 L) {
  float D = uOTerrace.x, rz = uOTerrace.y, cin = uOTerrace.z, cz = uOTerrace.w;
  float vis = 1.0;
  if (L.z < -1e-3) {
    float s = (-rz - p.z) / L.z;
    if (s > 0.0) {
      vec3 q = p + L * s;
      float pen = 0.004 + s * 0.0093;
      float rail = 1.0 - smoothstep(0.022, 0.022 + pen, abs(q.y - (D + 0.985)));
      float curb = 1.0 - smoothstep(D + 0.14 - pen * 0.5, D + 0.14 + pen * 0.5, q.y);
      float glass = smoothstep(D + 0.14, D + 0.16, q.y) * (1.0 - smoothstep(D + 0.95, D + 0.97, q.y));
      vis *= (1.0 - max(rail, curb)) * (1.0 - glass * 0.12);
    }
  }
  if (abs(L.z) > 1e-3) {
    float s = (-cz - p.z) / L.z;
    if (s > 0.0) {
      vec3 q = p + L * s;
      float pen = 0.004 + s * 0.0093;
      float ax = abs(q.x);
      float col = smoothstep(cin - pen, cin + pen, ax) * (1.0 - smoothstep(cin + 0.34 - pen, cin + 0.34 + pen, ax));
      vis *= 1.0 - col * step(q.y, D + 5.2);
    }
  }
  return vis;
}

vec3 oStone(vec2 xz, float fp, out float joint) {
  vec2 g = xz / vec2(1.2, 0.6);
  float row = floor(g.y);
  g.x += 0.5 * mod(row, 2.0) + 0.17;
  vec2 id = floor(g);
  vec2 f = g - id;
  vec2 e = min(f, 1.0 - f) * vec2(1.2, 0.6);
  float aa = max(fp, 0.0012);
  joint = 1.0 - smoothstep(0.0025, 0.0025 + aa * 1.5, min(e.x, e.y));
  float tone = oHash(id + 7.0);
  float vein = oNoised(xz * vec2(1.4, 5.3) + id * 3.1).x;
  float pores = oNoised(xz * 23.0 + id).x;
  vec3 base = vec3(0.78, 0.735, 0.645);
  base *= 0.94 + 0.06 * tone;
  base *= 0.965 + 0.07 * (vein - 0.5);
  base *= mix(1.0, 0.975 + 0.05 * (pores - 0.5), exp(-fp * 40.0));
  return base;
}

vec3 oTerrace(int mat, vec3 p, vec3 n, vec3 rd, float fp) {
  vec3 L = uOSunDir;
  float sunUp = smoothstep(-0.03, 0.05, L.y);
  float cloud = sampleCloudShadow(p.xz);
  float vis = cloud * sunUp * oTerraceShadow(p + n * 0.003, L);
  float NoL = max(dot(n, L), 0.0);
  float D = uOTerrace.x, rz = uOTerrace.y;
  vec3 albedo;
  float sheen = 0.04, rough = 0.5, ao = 1.0;
  float joint = 0.0;
  if (mat == 1) {
    albedo = oStone(p.xz, fp, joint);
    albedo *= 1.0 - joint * 0.32;
    float toCurb = (p.z + rz) - 0.13;
    ao = mix(0.72, 1.0, smoothstep(0.0, 0.55, toCurb));
    sheen = 0.06;
  } else if (mat == 2) {
    albedo = oStone(vec2(p.x, p.y * 3.0 + p.z), fp, joint) * 1.03;
    ao = n.y > 0.5 ? 0.9 : mix(0.8, 1.0, smoothstep(D, D + 0.12, p.y));
    if (n.y > 0.5) albedo *= 1.0 - 0.45 * (1.0 - smoothstep(0.012, 0.02, abs(p.z + rz)));
  } else if (mat == 3) {
    albedo = vec3(0.80, 0.81, 0.82);
    sheen = 0.09; rough = 0.28;
  } else {
    float grain = oNoised(p.xy * vec2(9.0, 3.0)).x;
    albedo = vec3(0.86, 0.845, 0.81) * (0.97 + 0.04 * grain);
    ao = mix(0.78, 1.0, smoothstep(D, D + 1.2, p.y));
  }
  float hemi = 0.55 + 0.45 * n.y;
  vec3 floorBounce = vec3(0.78, 0.735, 0.645) * uOSunCol * max(L.y, 0.0) * cloud * 0.10;
  vec3 irr = uOSunCol * NoL * vis + uOAmbient * hemi * ao + floorBounce * (0.5 - 0.5 * n.y);
  vec3 col = albedo * irr / O_PI;

  vec3 v = -rd;
  vec3 r = reflect(rd, n);
  float F = sheen + (1.0 - sheen) * pow(1.0 - max(dot(n, v), 0.0), 5.0);
  // Honed stone, not a mirror: the floor and curb see only a blurred palette sky gradient.
  vec3 skyGrad = mix(uOHorizon, uOZenith, clamp(r.y, 0.0, 1.0));
  vec3 env = r.y > 0.0 ? (mat == 3 ? sampleBakedSky(normalize(vec3(r.x, max(r.y, 0.02), r.z))) : skyGrad) : albedo * uOAmbient * 0.5;
  col = mix(col, env * mix(0.55, 0.25, rough), F * (1.0 - rough * 0.6) * (mat == 3 ? 0.6 : 0.3));
  vec3 H = normalize(L + v);
  float hl = oGGX(max(dot(n, H), 0.0), rough) * F * 0.25;
  col += uOSunCol * hl * NoL * vis;
  return col;
}

// Ultra-clear low-iron glass balustrade with cool edge catchlights.
vec3 oGlass(vec3 bg, vec3 ro, vec3 rd, float tMax, float pixAng) {
  float D = uOTerrace.x, rz = uOTerrace.y;
  float tg = (-rz - ro.z) / rd.z;
  if (tg <= 0.0 || tg > tMax) return bg;
  vec3 g = ro + rd * tg;
  if (g.y < D + 0.14 || g.y > D + 0.965) return bg;
  float fpx = tg * pixAng;
  float gx = g.x / 1.6 + 0.5;
  float e = min(fract(gx), 1.0 - fract(gx)) * 1.6;
  float gap = 1.0 - smoothstep(0.005, 0.005 + fpx, e);
  float edge = smoothstep(0.005, 0.005 + fpx, e) * (1.0 - smoothstep(0.016, 0.016 + fpx, e));
  float cosT = abs(rd.z);
  float F = 0.04 + 0.96 * pow(1.0 - cosT, 5.0);
  vec3 rdir = reflect(rd, vec3(0.0, 0.0, 1.0));
  float ambL = dot(uOAmbient, O_LUMA);
  vec3 deck = vec3(0.78, 0.735, 0.645) * (uOAmbient + uOSunCol * max(uOSunDir.y, 0.0) * 0.6) * 0.32;
  vec3 refl = rdir.y > 0.0 ? sampleBakedSky(rdir) : deck;
  vec3 col = bg * vec3(0.93, 0.972, 0.962) * (1.0 - F) + refl * F;
  // Faint vertical sheen so the sheet reads as glass without hiding the sea.
  float sheenBand = 0.5 + 0.5 * sin(g.x * 0.9 + g.y * 2.0);
  col += vec3(0.6, 0.85, 0.85) * ambL * 0.018 * sheenBand;
  float top = 1.0 - smoothstep(0.0, 0.006 + fpx, (D + 0.965) - g.y);
  vec3 catchlight = vec3(0.70, 0.93, 0.92) * (ambL * 0.9 + dot(uOSunCol, O_LUMA) * 0.08);
  col = mix(col, catchlight, clamp(edge * 0.85 + top * 0.5, 0.0, 1.0));
  return mix(col, bg, gap);
}

vec3 oScene(vec3 ro, vec3 rd, float pixAng) {
  float D = uOTerrace.x, rz = uOTerrace.y, cin = uOTerrace.z, cz = uOTerrace.w;
  float tHit = 1e9;
  vec3 nHit = vec3(0.0, 1.0, 0.0);
  int mat = 0;
  if (rd.y < 0.0) {
    float tf = (D - ro.y) / rd.y;
    vec3 fpnt = ro + rd * tf;
    if (fpnt.z > -rz + 0.13 && fpnt.z < 6.0) { tHit = tf; mat = 1; }
  }
  vec3 nb;
  float tb = oBox(ro, rd, vec3(0.0, D + 0.07, -rz), vec3(80.0, 0.07, 0.13), nb);
  if (tb < tHit) { tHit = tb; nHit = nb; mat = 2; }
  tb = oBox(ro, rd, vec3(0.0, D + 0.985, -rz), vec3(80.0, 0.02, 0.034), nb);
  if (tb < tHit) { tHit = tb; nHit = nb; mat = 3; }
  tb = oBox(ro, rd, vec3(cin + 0.17, D + 2.6, -cz), vec3(0.17, 2.6, 0.17), nb);
  if (tb < tHit) { tHit = tb; nHit = nb; mat = 4; }
  tb = oBox(ro, rd, vec3(-cin - 0.17, D + 2.6, -cz), vec3(0.17, 2.6, 0.17), nb);
  if (tb < tHit) { tHit = tb; nHit = nb; mat = 4; }
  vec3 col;
  if (mat > 0) {
    float fp = tHit * pixAng / max(abs(dot(nHit, rd)), 0.08);
    col = oTerrace(mat, ro + rd * tHit, nHit, rd, fp);
  } else if (rd.y >= 0.0) {
    col = sampleBakedSky(rd);
  } else {
    col = oOcean(ro, rd, pixAng);
  }
  return oGlass(col, ro, rd, tHit, pixAng);
}

// Anime-friendly grade: hue-true midtones keep cobalt and turquoise vivid, highlights roll
// into a per-channel shoulder so cloud tops land on clean white.
vec3 oGrade(vec3 x) {
  x = max(x, vec3(0.0));
  float l = dot(x, O_LUMA);
  vec3 perChannel = (x * (2.51 * x + 0.03)) / (x * (2.43 * x + 0.59) + 0.14);
  float lm = (l * (2.51 * l + 0.03)) / (l * (2.43 * l + 0.59) + 0.14);
  vec3 hue = x * (lm / max(l, 1e-5));
  vec3 c = mix(hue, perChannel, smoothstep(0.42, 0.95, lm));
  float over = max(max(c.r, c.g), c.b) - 1.0;
  c += max(over, 0.0) * 0.45;
  c = pow(clamp(c, 0.0, 1.0), vec3(1.0 / 2.2));
  float g = dot(c, O_LUMA);
  return clamp(mix(vec3(g), c, 1.07), 0.0, 1.0);
}

void main() {
  vec3 winP = vec3(uOWin.x + vNdc.x * uOWin.z, uOWin.y + vNdc.y * uOWin.w, -uOWinZ);
  vec3 rd = normalize(winP - uOEye);
  float pixAng = 2.0 * uOWin.w / (uOWinZ * uORes.y);
  vec3 col = oScene(uOEye, rd, pixAng);
  col = oGrade(col * uOExposure);
  col += (oHash(gl_FragCoord.xy) - 0.5) / 255.0;
  oFrag = vec4(col, 1.0);
}`;

// Layer inspector (debug only): one strip per baked cloud layer with its live sweep
// cursor, plus the multi-channel parallax shadow map.
const DEBUG_FRAGMENT = `#version 300 es
precision highp float;
in vec2 vNdc;
out vec4 oFrag;
uniform sampler2D uDTex;
uniform int uDMode;          // 0 cloud layer, 1 shadow map
uniform int uDAlpha;         // channel holding the layer alpha (0..3)
uniform float uDCursor;      // sweep cursor u in [0, 1)
uniform float uDActive;      // 1 when this layer is the one being morph-baked
uniform float uDProgress;    // bake progress of the active layer, 0..1
uniform vec3 uDTint;         // per-layer accent
uniform vec2 uDSize;         // panel size in device pixels
uniform float uDTime;
void main() {
  vec2 uv = vNdc * 0.5 + 0.5;
  vec2 px = uv * uDSize;
  vec4 s = texture(uDTex, uv);
  vec3 c;
  if (uDMode == 0) {
    float a = clamp(uDAlpha == 0 ? s.r : uDAlpha == 1 ? s.g : uDAlpha == 2 ? s.b : s.a, 0.0, 1.0);
    vec3 bg = mix(vec3(0.035, 0.09, 0.22), vec3(0.16, 0.36, 0.66), uv.y);
    vec3 cloud = mix(vec3(0.72, 0.78, 0.88), vec3(0.98), smoothstep(0.2, 0.9, a));
    c = mix(bg, cloud, a);
    // Sweep cursor: where u = 0 of the layer currently sits on screen.
    float dx = abs(px.x - fract(uDCursor) * uDSize.x);
    dx = min(dx, uDSize.x - dx);
    float pulse = 0.8 + 0.2 * sin(uDTime * 5.0);
    c = mix(c, uDTint, (1.0 - smoothstep(0.6, 1.6, dx)) * pulse);
    c += uDTint * exp(-dx * 0.35) * 0.35;
    if (uDActive > 0.5) {
      float bar = step(px.y, 3.0) * step(px.x, uDProgress * uDSize.x);
      c = mix(c, vec3(1.0, 0.86, 0.42), bar);
    }
  } else {
    // Each channel is one layer's sun transmittance; the product is what the sea sees.
    vec3 tr = clamp(s.rgb, 0.0, 1.0);
    float prod = tr.r * tr.g * tr.b;
    c = mix(vec3(0.03, 0.05, 0.17), vec3(0.86, 0.95, 1.0), prod);
    c = mix(c, tr * vec3(0.95, 0.9, 1.0), 0.35);
  }
  float edgeD = min(min(px.x, px.y), min(uDSize.x - px.x, uDSize.y - px.y));
  vec3 frame = uDMode == 0 && uDActive > 0.5 ? vec3(1.0, 0.86, 0.42) : vec3(0.62, 0.68, 0.78);
  c = mix(c, frame, 1.0 - smoothstep(0.5, 1.5, edgeD));
  oFrag = vec4(c, 1.0);
}`;

function compile(gl, type, source, label) {
  const shader = gl.createShader(type);
  gl.shaderSource(shader, source);
  gl.compileShader(shader);
  if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS) && !gl.isContextLost()) {
    const message = gl.getShaderInfoLog(shader);
    gl.deleteShader(shader);
    throw new Error(`${label} 셰이더 컴파일: ${message}`);
  }
  return shader;
}

function link(gl, fragment, label) {
  const vs = compile(gl, gl.VERTEX_SHADER, VERTEX, label);
  const fs = compile(gl, gl.FRAGMENT_SHADER, fragment, label);
  const program = gl.createProgram();
  gl.attachShader(program, vs);
  gl.attachShader(program, fs);
  gl.linkProgram(program);
  gl.deleteShader(vs);
  gl.deleteShader(fs);
  if (!gl.getProgramParameter(program, gl.LINK_STATUS) && !gl.isContextLost()) {
    const message = gl.getProgramInfoLog(program);
    gl.deleteProgram(program);
    throw new Error(`${label} 셰이더 링크: ${message}`);
  }
  return program;
}

function locations(gl, program, names) {
  return Object.fromEntries(names.map(name => [name, gl.getUniformLocation(program, name)]));
}

// Wave spectrum: golden-angle directions inside a cone that widens for the short bands,
// non-harmonic wavenumber steps, irrational phases and warps.
export function buildSpectrum(windAngle, waveScale) {
  const a = new Float32Array(SWELL_COUNT * 4);
  const b = new Float32Array(SWELL_COUNT * 4);
  let k = 2 * Math.PI / 96;
  let hMax = 0;
  for (let i = 0; i < SWELL_COUNT; i++) {
    const u = i / (SWELL_COUNT - 1);
    const spread = 0.30 + 0.78 * u;
    const angle = windAngle + spread * Math.sin(i * GOLDEN_ANGLE + 0.61);
    const steep = (0.046 + 0.058 * u) * waveScale;
    const amp = steep / k;
    a.set([Math.cos(angle), Math.sin(angle), k, amp], i * 4);
    const omega = Math.sqrt(9.81 * k);
    const phase = ((i * 0.7548776662 + 0.31) % 1) * 2 * Math.PI;
    const warpK = k * (0.17 + 0.16 * ((i * 0.6180339887) % 1));
    const warpAmp = 0.55 + 0.5 * ((i * 0.41421356) % 1);
    b.set([omega, phase, warpK, warpAmp], i * 4);
    if (i < HEIGHT_SWELLS) hMax += amp * 0.54;
    k *= OCTAVE_RATIOS[i % OCTAVE_RATIOS.length];
  }
  // Suffix sums of the per-band lost slope variance (steepness^2 * 0.2) for the shader's
  // early loop exit.
  const tail = new Float32Array(SWELL_COUNT);
  for (let i = SWELL_COUNT - 1, sum = 0; i >= 0; i--) {
    const steep = a[i * 4 + 3] * a[i * 4 + 2];
    sum += steep * steep * 0.2;
    tail[i] = sum;
  }
  return { a, b, hMax, tail };
}

// Off-axis portal: a fixed world-space window, a moving eye.
export function portalCamera(width, height, eyeOffset = [0, 0]) {
  const aspect = width / Math.max(1, height);
  const tanV = aspect >= 1
    ? 0.5 * Math.sqrt(Math.min(1, 1.75 / aspect))
    : 0.5 * (1 + (1 - aspect) * 0.35);
  const { deckY, eyeHeight, windowZ, horizonFraction } = LAYOUT;
  const halfH = windowZ * tanV;
  const halfW = halfH * aspect;
  const eyeY = deckY + eyeHeight;
  return {
    eye: [eyeOffset[0], eyeY + eyeOffset[1], 0],
    window: [0, eyeY + halfH * (1 - 2 * horizonFraction), halfW, halfH],
    windowZ,
    columnInnerX: halfW * 0.985,
  };
}

// ---------------------------------------------------------------- palette harmony
const luma = c => 0.2126 * c[0] + 0.7152 * c[1] + 0.0722 * c[2];
const finite3 = (value, fallback) => [0, 1, 2].map(i => Number.isFinite(value?.[i]) ? Math.max(0, value[i]) : fallback[i]);
// v2 sea colours (linear): the look the palette hues are blended into.
const V2_SEA = Object.freeze({
  deep: [0.0012, 0.0222, 0.112],
  mid: [0.003, 0.078, 0.305],
  shade: [0.0035, 0.010, 0.072],
  sss: [0.006, 0.571, 0.479],
});
// Palette chroma at a fixed luminance, blended with the v2 hue so every preset stays in
// the same cobalt/turquoise family while following the sky's colour temperature.
function harmonise(paletteColor, v2Color, paletteWeight) {
  const target = luma(v2Color);
  const p = finite3(paletteColor, v2Color);
  const pl = luma(p);
  const hue = pl > 1e-6 ? p.map(x => x * target / pl) : v2Color;
  const mixed = v2Color.map((x, i) => x + (hue[i] - x) * paletteWeight);
  const ml = luma(mixed);
  return ml > 1e-6 ? mixed.map(x => x * target / ml) : v2Color;
}
const lerp3 = (a, b, t) => a.map((x, i) => x + (b[i] - x) * t);

export function seaColors(palette) {
  const deep = finite3(palette?.seaDeep, V2_SEA.deep);
  const shallow = finite3(palette?.seaShallow, V2_SEA.sss);
  return {
    deep: harmonise(deep, V2_SEA.deep, 0.6),
    mid: harmonise(lerp3(deep, shallow, 0.3), V2_SEA.mid, 0.55),
    shade: harmonise(lerp3(deep, [0.01, 0.01, 0.06], 0.4), V2_SEA.shade, 0.5),
    sss: harmonise(shallow, V2_SEA.sss, 0.55),
  };
}

// ---------------------------------------------------------------- LOD estimate (CPU)
// Mirrors the shader's skip rules on a coarse ray grid to estimate the average work per
// ocean pixel with the distance LOD on versus the v2 path (footprint filter only). The
// cost weights are relative ALU estimates per evaluated band / octave / sky lookup.
const COST = Object.freeze({ fixed: 9, sky: 6, heightBand: 0.9, heightBandRay: 0.6, heightSetup: 0.4, swellBand: 1.5, ripple: 1.3, warp: 2.4 });

export function estimateOceanLod(width, height, spectrum, lod, eyeOffset = [0, 0]) {
  const cam = portalCamera(width, height, eyeOffset);
  const pixAng = 2 * cam.window[3] / (cam.windowZ * height);
  const { deckY, railZ } = LAYOUT;
  const eye = cam.eye;
  const cols = 48, rows = 96;
  let pixels = 0, costFull = 0, costLod = 0, bandsFull = 0, bandsLod = 0;
  const bandFilter = (k, fp) => Math.exp(-k * k * fp * fp * 0.35);
  const smooth = (e0, e1, x) => { const t = Math.min(1, Math.max(0, (x - e0) / (e1 - e0))); return t * t * (3 - 2 * t); };
  const bandLod = (i, fpD, fpL, vx, vz) => {
    const ax = spectrum.a[i * 4], az = spectrum.a[i * 4 + 1], k = spectrum.a[i * 4 + 2];
    const along = ax * vx + az * vz, across = ax * vz - az * vx;
    const fpw = Math.hypot(along * fpD, across * fpL);
    return smooth(lod.cutPx, lod.fullPx, 2 * Math.PI / (k * Math.max(fpw, 1e-5)));
  };
  for (let yi = 0; yi < rows; yi++) {
    for (let xi = 0; xi < cols; xi++) {
      const nx = (xi + 0.5) / cols * 2 - 1, ny = (yi + 0.5) / rows * 2 - 1;
      const wx = cam.window[0] + nx * cam.window[2], wy = cam.window[1] + ny * cam.window[3];
      let dx = wx - eye[0], dy = wy - eye[1], dz = -cam.windowZ - eye[2];
      const len = Math.hypot(dx, dy, dz); dx /= len; dy /= len; dz /= len;
      if (dy >= 0) continue;
      // Rays that land on the deck or the curb never reach the sea.
      const tCurb = (deckY + 0.14 - eye[1]) / dy;
      if (eye[2] + dz * tCurb > -(railZ + 0.13)) continue;
      pixels++;
      const t = eye[1] / -dy;
      const vl = Math.hypot(dx, dz) || 1, vx = dx / vl, vz = dz / vl;
      const fp = t * pixAng / Math.sqrt(Math.max(-dy, 0.012));
      const fpD = t * pixAng / Math.max(-dy, 0.012), fpL = t * pixAng;
      // Intersection: bracketing pair + refinement steps, each one evaluating the height bands
      // (v2: weights re-derived per sample; LOD: a per-ray band table, then sines only).
      const stepsLod = t < ISECT_STEPS[0][0] ? ISECT_STEPS[0][1] : t < ISECT_STEPS[1][0] ? ISECT_STEPS[1][1] : ISECT_STEPS[2][1];
      const evalsFull = t > DISPLACE_FADE_FULL[1] ? 0 : 6;
      const evalsLod = t > DISPLACE_FADE_LOD[1] ? 0 : stepsLod + 2;
      let hFull = 0, hLod = 0, sFull = 0, sLod = 0, live = true;
      for (let i = 0; i < SWELL_COUNT; i++) {
        const k = spectrum.a[i * 4 + 2];
        const wf = bandFilter(k, fp);
        if (wf >= 0.003) { sFull++; if (i < HEIGHT_SWELLS) hFull++; }
        // Shader rule: stop at the first band even the across-view footprint cannot resolve;
        // before that, skip bands whose own direction-aware weight is negligible.
        live = live && wf * smooth(lod.cutPx, lod.fullPx, 2 * Math.PI / (k * Math.max(Math.min(fpD, fpL), 1e-5))) >= 0.003;
        if (live && wf * bandLod(i, fpD, fpL, vx, vz) >= 0.003) { sLod++; if (i < HEIGHT_SWELLS) hLod = i + 1; }
      }
      let rFull = 0, rLod = 0;
      const nearFull = Math.exp(-fp * fp * 3);
      const nearLod = nearFull * (1 - smooth(0.5, 1, t / (RIPPLE_END_M[0] * lod.rippleScale)));
      for (let i = 0; i < RIPPLE_OCTAVES; i++) {
        const wf = bandFilter(2 * Math.PI * RIPPLE_BASE_F * RIPPLE_STEP ** i, fp);
        const end = RIPPLE_END_M[i] * lod.rippleScale;
        if (wf >= 0.01) rFull++;
        if (wf * (1 - smooth(end * 0.5, end, t)) >= RIPPLE_SKIP_LOD) rLod++;
      }
      let fog = 1 - Math.exp(-t * FOG_DENSITY);
      fog = Math.max(fog, smooth(-0.010, -0.0004, dy));
      costFull += COST.fixed + COST.sky * 2 + evalsFull * hFull * COST.heightBand + sFull * COST.swellBand
        + rFull * COST.ripple + (nearFull > 0.02 ? COST.warp : 0);
      costLod += COST.fixed + COST.sky * (fog > FOG_SKY_MIN ? 2 : 1) + (evalsLod ? hLod * (COST.heightSetup + evalsLod * COST.heightBandRay) : 0) + sLod * COST.swellBand
        + rLod * COST.ripple + (nearLod > 0.02 ? COST.warp : 0);
      bandsFull += sFull; bandsLod += sLod;
    }
  }
  if (!pixels) return { oceanShare: 0, bandsFull: SWELL_COUNT, bandsLod: SWELL_COUNT, savings: 0 };
  return {
    oceanShare: pixels / (cols * rows),
    bandsFull: bandsFull / pixels,
    bandsLod: bandsLod / pixels,
    savings: 1 - costLod / costFull,
  };
}

// Device-pixel row span [y0, y1) of the visible sea (curb top to horizon), for benchmarks.
export function oceanRowSpan(width, height) {
  const cam = portalCamera(width, height);
  const { deckY, railZ } = LAYOUT;
  const toRow = slope => {
    // Ray slope dy/dz through the portal: ndcY = (eyeY + slope * windowZ - winY) / halfH.
    const ndc = (cam.eye[1] + slope * cam.windowZ - cam.window[1]) / cam.window[3];
    return Math.round((ndc * 0.5 + 0.5) * height);
  };
  const curb = -(cam.eye[1] - (deckY + 0.14)) / (railZ + 0.13);
  return [Math.max(0, toRow(curb)), Math.min(height, toRow(0))];
}

// ---------------------------------------------------------------- renderer
export function createOceanRenderer(gl, baker) {
  const program = link(gl, FRAGMENT, '바다');
  let debugProgram = null;
  const vao = gl.createVertexArray();
  const u = locations(gl, program, ['uORes', 'uOEye', 'uOWin', 'uOWinZ', 'uOTime', 'uOSunDir', 'uOSunCol', 'uOAmbient',
    'uOZenith', 'uOHorizon', 'uOFog', 'uOSeaDeep', 'uOSeaMid', 'uOSeaShade', 'uOSeaSss',
    'uOWind', 'uOFoam', 'uOExposure', 'uOHMax', 'uOShadowGain', 'uOWaveA', 'uOWaveB', 'uOSteepTail', 'uOTerrace', 'uOLod']);
  let du = null;
  let spectrumKey = '';
  let spectrum = null;
  let lodKey = '';
  let lodStats = null;
  let disposed = false;

  function ensureDebug() {
    if (debugProgram) return;
    debugProgram = link(gl, DEBUG_FRAGMENT, '레이어 맵');
    du = locations(gl, debugProgram, ['uDTex', 'uDMode', 'uDAlpha', 'uDCursor', 'uDActive', 'uDProgress', 'uDTint', 'uDSize', 'uDTime']);
  }

  const LAYER_TINTS = [[0.35, 1.0, 0.95], [0.55, 0.8, 1.0], [0.85, 0.65, 1.0], [1.0, 0.62, 0.78]];
  function drawLayerMaps(view, info) {
    ensureDebug();
    const layout = view.debugLayout;
    if (!layout || !info) return;
    gl.useProgram(debugProgram);
    gl.bindVertexArray(vao);
    gl.activeTexture(gl.TEXTURE0);
    gl.uniform1i(du.uDTex, 0);
    gl.uniform1f(du.uDTime, view.time);
    gl.uniform1i(du.uDAlpha, view.layerAlphaChannel ?? 3);
    const textures = info.layerTextures || [];
    const shifts = info.layerShifts || [];
    const progress = info.tileCount ? Math.min(1, (info.tilesDone || 0) / info.tileCount) : 0;
    for (let i = 0; i < Math.min(LAYER_COUNT, layout.layers.length); i++) {
      const tex = textures[i];
      if (!tex) continue;
      const [x, y, w, h] = layout.layers[i];
      gl.viewport(x, y, w, h);
      gl.bindTexture(gl.TEXTURE_2D, tex);
      gl.uniform1i(du.uDMode, 0);
      gl.uniform2f(du.uDSize, w, h);
      gl.uniform1f(du.uDCursor, Number(shifts[i]) || 0);
      gl.uniform1f(du.uDActive, info.activeBakeLayer === i ? 1 : 0);
      gl.uniform1f(du.uDProgress, progress);
      gl.uniform3fv(du.uDTint, LAYER_TINTS[i % LAYER_TINTS.length]);
      gl.drawArrays(gl.TRIANGLES, 0, 3);
    }
    if (info.shadowTexture && layout.shadow) {
      const [x, y, w, h] = layout.shadow;
      gl.viewport(x, y, w, h);
      gl.bindTexture(gl.TEXTURE_2D, info.shadowTexture);
      gl.uniform1i(du.uDMode, 1);
      gl.uniform2f(du.uDSize, w, h);
      gl.uniform1f(du.uDActive, 0);
      gl.drawArrays(gl.TRIANGLES, 0, 3);
    }
    gl.bindTexture(gl.TEXTURE_2D, null);
  }

  function ensureSpectrum(view) {
    const key = `${view.windAngle.toFixed(3)}:${view.waveScale.toFixed(3)}`;
    if (key !== spectrumKey) { spectrum = buildSpectrum(view.windAngle, view.waveScale); spectrumKey = key; lodKey = ''; }
    return spectrum;
  }

  return {
    maps: { layer: [CLOUD_TEX_WIDTH, CLOUD_TEX_HEIGHT], shadow: SHADOW_TEX_SIZE, shadowExtent: SHADOW_EXTENT_M, layers: LAYER_COUNT },
    // Cached CPU estimate of the distance-LOD savings for the current size / quality / sea state.
    lodStats(view) {
      ensureSpectrum(view);
      const lod = OCEAN_LOD[view.quality] || OCEAN_LOD.balanced;
      const key = `${view.width}x${view.height}:${view.quality}:${spectrumKey}`;
      if (key !== lodKey) { lodStats = estimateOceanLod(view.width, view.height, spectrum, lod); lodKey = key; }
      return lodStats;
    },
    render(view) {
      if (disposed) return;
      ensureSpectrum(view);
      const cam = portalCamera(view.width, view.height, view.eyeOffset);
      const palette = baker.getPaletteColors?.() || {};
      const sunDir = baker.getSunDirection?.() || [0, 0.7, -0.7];
      const sea = seaColors(palette);
      const lod = OCEAN_LOD[view.quality] || OCEAN_LOD.balanced;
      const sunCol = view.sunScale ? finite3(palette.sunColor, [1, 0.95, 0.88]).map(c => c * view.sunScale) : finite3(palette.sunColor, [5.5, 5.2, 4.8]);
      const ambient = view.ambientScale ? finite3(palette.ambientColor, [0.35, 0.5, 0.8]).map(c => c * view.ambientScale) : finite3(palette.ambientColor, [0.35, 0.5, 0.8]);

      gl.bindFramebuffer(gl.FRAMEBUFFER, null);
      gl.viewport(0, 0, view.width, view.height);
      if (view.scissorRows) {
        gl.enable(gl.SCISSOR_TEST);
        gl.scissor(0, view.scissorRows[0], view.width, Math.max(1, view.scissorRows[1] - view.scissorRows[0]));
      } else {
        gl.disable(gl.SCISSOR_TEST);
      }
      gl.disable(gl.DEPTH_TEST);
      gl.disable(gl.BLEND);
      gl.colorMask(true, true, true, true);
      gl.useProgram(program);
      gl.bindVertexArray(vao);
      baker.bindSamplers(gl, program, 0);
      gl.useProgram(program);
      gl.uniform2f(u.uORes, view.width, view.height);
      gl.uniform3fv(u.uOEye, cam.eye);
      gl.uniform4fv(u.uOWin, cam.window);
      gl.uniform1f(u.uOWinZ, cam.windowZ);
      gl.uniform1f(u.uOTime, view.time);
      gl.uniform3fv(u.uOSunDir, finite3(sunDir, [0, 0.7, -0.7]));
      gl.uniform3fv(u.uOSunCol, sunCol);
      gl.uniform3fv(u.uOAmbient, ambient);
      gl.uniform3fv(u.uOZenith, finite3(palette.zenith, [0.1, 0.25, 0.7]));
      gl.uniform3fv(u.uOHorizon, finite3(palette.horizon, [0.5, 0.65, 0.85]));
      gl.uniform3fv(u.uOFog, finite3(palette.fogColor, finite3(palette.horizon, [0.5, 0.65, 0.85])));
      gl.uniform3fv(u.uOSeaDeep, sea.deep);
      gl.uniform3fv(u.uOSeaMid, sea.mid);
      gl.uniform3fv(u.uOSeaShade, sea.shade);
      gl.uniform3fv(u.uOSeaSss, sea.sss);
      gl.uniform2f(u.uOWind, Math.cos(view.windAngle), Math.sin(view.windAngle));
      gl.uniform1f(u.uOFoam, view.foam);
      gl.uniform1f(u.uOExposure, view.exposure);
      gl.uniform1f(u.uOHMax, spectrum.hMax);
      gl.uniform1f(u.uOShadowGain, view.shadowGain ?? 1.35);
      gl.uniform4fv(u.uOWaveA, spectrum.a);
      gl.uniform4fv(u.uOWaveB, spectrum.b);
      gl.uniform1fv(u.uOSteepTail, spectrum.tail);
      gl.uniform4f(u.uOTerrace, LAYOUT.deckY, LAYOUT.railZ, cam.columnInnerX, cam.windowZ);
      gl.uniform4f(u.uOLod, lod.fullPx, lod.cutPx, lod.rippleScale, view.oceanLod === false ? 0 : 1);
      gl.drawArrays(gl.TRIANGLES, 0, 3);
      if (view.scissorRows) gl.disable(gl.SCISSOR_TEST);
      if (view.showLayerMaps) drawLayerMaps(view, view.debugInfo || baker.getDebugInfo?.());
      gl.viewport(0, 0, view.width, view.height);
    },
    dispose() {
      if (disposed) return;
      disposed = true;
      gl.deleteVertexArray(vao);
      gl.deleteProgram(program);
      if (debugProgram) gl.deleteProgram(debugProgram);
    },
  };
}

export { luma };
