// Ocean + terrace forward pass seen through a fixed off-axis balcony portal.
// Sky radiance, cloud opacity and cloud shadows come from the tile baker in
// clouds.js through CLOUD_GLSL_SAMPLERS; water, stone and glass are analytic.
import {
  SKY_WIDTH, SKY_HEIGHT, SHADOW_SIZE, SHADOW_EXTENT_M, CLOUD_GLSL_SAMPLERS,
} from './clouds.js';

export const SWELL_COUNT = 14;
const HEIGHT_SWELLS = 6;
const GOLDEN_ANGLE = 2.39996323;
// Non-harmonic octave steps: no two bands ever share a common period.
const OCTAVE_RATIOS = [1.27, 1.414, 1.618, 1.19, 1.348, 1.53];

// World layout in metres. The deck sits on a cliff-top villa, the eye 1.6 m
// above the deck. The portal plane coincides with the framing columns, so the
// columns stay pinned to the far edges while everything else parallaxes.
export const LAYOUT = Object.freeze({
  deckY: 9.0, eyeHeight: 1.6, windowZ: 3.0, railZ: 6.5, horizonFraction: 0.42,
});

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
uniform vec3 uOSunCol;
uniform vec3 uOAmbient;
uniform vec2 uOWind;      // unit XZ direction the swell travels toward
uniform float uOFoam;
uniform float uOExposure;
uniform float uOHMax;     // displacement envelope of the refined swells
uniform vec4 uOWaveA[${SWELL_COUNT}];  // dir.xz, wavenumber, amplitude
uniform vec4 uOWaveB[${SWELL_COUNT}];  // omega, phase, warp wavenumber, warp radians
uniform vec4 uOTerrace;   // deck y, rail z, column inner x, column z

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

// ---------------------------------------------------------------- swell field
// Each band is a sharp-crested exp(sin) wave whose phase is bent by a slow
// perpendicular warp and whose amplitude breathes in travelling groups.
// Directions follow golden-angle offsets inside a widening wind cone and the
// wavenumbers step by non-harmonic ratios, so crests never lock into a lattice.
float oBandFilter(float k, float fp) { return exp(-k * k * fp * fp * 0.35); }

float oHeight(vec2 p, float fp) {
  float h = 0.0;
  for (int i = 0; i < ${HEIGHT_SWELLS}; i++) {
    vec4 A = uOWaveA[i];
    vec4 B = uOWaveB[i];
    vec2 perp = vec2(-A.y, A.x);
    float along = dot(A.xy, p);
    float warp = B.w * sin(B.z * dot(perp, p) + B.y * 1.73 + uOTime * B.x * 0.11);
    float ph = A.z * along - B.x * uOTime + B.y + warp;
    float env = 0.72 + 0.28 * sin(0.23 * (A.z * along - 0.5 * B.x * uOTime) + B.y * 2.1);
    h += A.w * env * oBandFilter(A.z, fp) * (exp(sin(ph) - 1.0) - 0.4658);
  }
  return h;
}

// xy: surface slope (dh/dx, dh/dz), z: height, w: crest sharpness 0..1.
vec4 oSwell(vec2 p, float fp, inout float lostVar) {
  vec2 slope = vec2(0.0);
  float h = 0.0, crest = 0.0, crestW = 0.0;
  for (int i = 0; i < ${SWELL_COUNT}; i++) {
    vec4 A = uOWaveA[i];
    vec4 B = uOWaveB[i];
    float w = oBandFilter(A.z, fp);
    float steep = A.w * A.z;
    // Slope energy the pixel can no longer resolve broadens the specular lobe.
    lostVar += steep * steep * 0.2 * (1.0 - w * w);
    if (w < 0.003) continue;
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

// Domain-warped, golden-angle oriented capillary layers that scroll with the
// wind. They only exist where the pixel footprint can still resolve them.
vec2 oRipples(vec2 p, float fp, inout float lostVar) {
  vec2 slope = vec2(0.0);
  float near = exp(-fp * fp * 3.0);
  vec2 q = p;
  if (near > 0.02) {
    vec2 wp = p * 0.137 + uOWind * uOTime * 0.045;
    vec2 warp = vec2(oNoised(wp).x, oNoised(wp * 1.31 + vec2(17.3, 5.9)).x) - 0.5;
    q += warp * 2.6 * near;
  }
  float ang0 = atan(uOWind.y, uOWind.x);
  for (int i = 0; i < 3; i++) {
    float fi = float(i);
    float f = 0.71 * pow(2.2361, fi);
    float amp = 0.078 * pow(0.8, fi);
    float w = oBandFilter(6.2831853 * f, fp);
    lostVar += amp * amp * 0.45 * (1.0 - w * w);
    if (w < 0.01) continue;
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

// Twinkling "윤슬" sparkles. Per-cell facets switch on with a probability that
// follows a broad stylised lobe around the sun half-vector, so glitter spreads
// well past the narrow GGX road; the cell size follows the pixel footprint
// (power-of-two LOD) so sparkles stay 1-3 px instead of aliasing into noise.
float oGlints(vec2 p, vec3 n, vec3 H, float fp, float t) {
  float lobe = exp(-(1.0 - max(dot(n, H), 0.0)) * 11.0);
  if (lobe < 0.004) return 0.0;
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

float oFootprint(float t, vec3 rd, float pixAng) {
  return t * pixAng / sqrt(max(-rd.y, 0.012));
}
float oDisplacement(float t) { return 1.0 - smoothstep(600.0, 1800.0, t); }

// Regula-falsi refinement between the swell envelope planes so rolling
// swells occlude and rise in perspective across the fore- and midground.
float oIntersectSea(vec3 ro, vec3 rd, float pixAng) {
  float tPlane = ro.y / -rd.y;
  if (tPlane > 1800.0) return tPlane;
  float tA = (ro.y - uOHMax) / -rd.y;
  float tB = (ro.y + uOHMax) / -rd.y;
  vec3 pa = ro + rd * tA, pb = ro + rd * tB;
  float fa = pa.y - oHeight(pa.xz, oFootprint(tA, rd, pixAng)) * oDisplacement(tA);
  float fb = pb.y - oHeight(pb.xz, oFootprint(tB, rd, pixAng)) * oDisplacement(tB);
  if (fa < 0.0) return tA;
  if (fb > 0.0) return tB;
  for (int i = 0; i < 4; i++) {
    float t = mix(tA, tB, fa / (fa - fb));
    vec3 p = ro + rd * t;
    float f = p.y - oHeight(p.xz, oFootprint(t, rd, pixAng)) * oDisplacement(t);
    if (f > 0.0) { tA = t; fa = f; } else { tB = t; fb = f; }
  }
  return mix(tA, tB, fa / (fa - fb));
}

vec3 oOcean(vec3 ro, vec3 rd, float pixAng) {
  float t = oIntersectSea(ro, rd, pixAng);
  vec3 p = ro + rd * t;
  float fp = oFootprint(t, rd, pixAng);
  float lostVar = 0.0;
  vec4 sw = oSwell(p.xz, fp, lostVar);
  vec2 slope = sw.xy + oRipples(p.xz, fp, lostVar);
  vec3 n = normalize(vec3(-slope.x, 1.0, -slope.y));
  vec3 v = -rd;
  vec3 L = uSunDir;
  float sunUp = smoothstep(-0.03, 0.05, L.y);
  float shadow = sampleCloudShadow(p.xz);
  float lit = clamp((shadow - 0.18) / 0.82, 0.0, 1.0);
  float sunVis = shadow * sunUp;

  // Mirror-soft sky reflection: the swell tilts the reflection, the fine
  // texture only shivers it.
  vec3 nr = normalize(vec3(-slope.x * 0.6, 1.0, -slope.y * 0.6));
  vec3 r = reflect(rd, nr);
  r.y = abs(r.y) + 0.003;
  vec3 skyR = sampleBakedSky(normalize(r));
  float F = 0.02 + 0.98 * pow(1.0 - clamp(dot(nr, v), 0.0, 1.0), 5.0);

  // Deep cobalt-sapphire body; cloud shadow sinks it toward indigo.
  float ambL = max(dot(uOAmbient, O_LUMA), 1e-3);
  float sunL = dot(uOSunCol, O_LUMA) * (0.35 + 0.65 * max(L.y, 0.0));
  vec3 deep = vec3(0.0012, 0.0222, 0.112);
  vec3 sapphire = vec3(0.003, 0.078, 0.305);
  vec3 indigo = vec3(0.0035, 0.010, 0.072);
  float upwell = 0.55 + 0.45 * clamp(-rd.y * 3.0, 0.0, 1.0);
  vec3 body = mix(indigo, deep, 0.5 + 0.5 * lit) * ambL * 1.6
            + sapphire * sunL * sunVis * 0.3 * upwell;

  // Emerald-turquoise transmission through thin, sunlit crests.
  float crestH = clamp(sw.z / max(uOHMax, 0.05) * 0.85 + 0.42, 0.0, 1.0);
  float crest = smoothstep(0.38, 1.0, crestH) * 0.75 + sw.w * 0.55;
  vec2 sunXZ = normalize(L.xz + vec2(1e-4));
  vec2 viewXZ = normalize(rd.xz + vec2(1e-4));
  float fwd = pow(clamp(dot(viewXZ, sunXZ) * 0.5 + 0.5, 0.0, 1.0), 2.5);
  float facing = clamp(1.0 - dot(n, v) * 0.85, 0.0, 1.0);
  vec3 sssCol = mix(vec3(0.006, 0.571, 0.479), vec3(0.021, 0.783, 0.617), fwd);
  float near = exp(-t * 0.0011);
  vec3 sss = sssCol * crest * near * (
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
  vec3 sun = uOSunCol * sunUp * pow(shadow, 1.6) * (spec + glint * 9.0);

  // Anime sea: the steep foreground keeps its sapphire body; the mirror only
  // takes over toward the grazing horizon band.
  // Below the band the reflection is cobalt-tinted so the body reads sapphire.
  float horizonBand = smoothstep(0.06, 0.004, -rd.y);
  float reflW = mix(0.2, 1.0, horizonBand);
  vec3 reflTint = mix(vec3(0.55, 0.72, 1.0), vec3(1.0), horizonBand);
  vec3 col = (body + sss) * (1.0 - F) + skyR * reflTint * F * reflW * mix(0.7, 1.0, lit) + sun;

  // Delicate wisps on the steepest crests in windy presets only.
  if (uOFoam > 0.001) {
    vec2 fq = p.xz * vec2(0.31, 0.83) + uOWind * uOTime * 0.4;
    float streak = oNoised(fq).x * 0.6 + oNoised(fq * 2.7 + 3.1).x * 0.4;
    float foam = uOFoam * smoothstep(0.66, 0.95, sw.w * 1.15 + (streak - 0.5) * 0.55)
               * (1.0 - smoothstep(180.0, 1100.0, t));
    vec3 foamCol = vec3(0.92, 0.97, 1.0) * (uOAmbient * 0.75 + uOSunCol * max(L.y, 0.0) * sunVis * 0.22);
    col = mix(col, foamCol, clamp(foam, 0.0, 1.0) * 0.7);
  }

  // Aerial perspective dissolves the far sea into the baked horizon.
  vec3 horizon = sampleBakedSky(normalize(vec3(rd.x, 0.005, rd.z)));
  float fog = 1.0 - exp(-t * 0.000105);
  fog = max(fog, smoothstep(-0.010, -0.0004, rd.y));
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
  vec3 L = uSunDir;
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
  // Honed stone, not a mirror: the floor and curb see only a blurred sky gradient.
  vec3 skyGrad = mix(uHorizonColor, uZenithColor, clamp(r.y, 0.0, 1.0));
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
  vec3 deck = vec3(0.78, 0.735, 0.645) * (uOAmbient + uOSunCol * max(uSunDir.y, 0.0) * 0.6) * 0.32;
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

// Anime-friendly grade: hue-true midtones keep cobalt and turquoise vivid,
// highlights roll into a per-channel shoulder so cloud tops land on clean white.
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

// Picture-in-picture inspector for the baked maps (debug only).
const DEBUG_FRAGMENT = `#version 300 es
precision highp float;
in vec2 vNdc;
out vec4 oFrag;
uniform sampler2D uDTex;
uniform int uDMode;          // 0 sky (Reinhard-packed rgb + alpha), 1 shadow transmittance
uniform vec4 uDRect;         // active tile, normalised x, y, w, h
uniform vec2 uDMarker;       // drift marker in shadow-map uv
uniform vec2 uDSize;         // viewport size in device pixels
uniform float uDExposure;
uniform float uDTime;
vec3 grade(vec3 x) {
  x = max(x * uDExposure, vec3(0.0));
  vec3 c = (x * (2.51 * x + 0.03)) / (x * (2.43 * x + 0.59) + 0.14);
  return pow(clamp(c, 0.0, 1.0), vec3(1.0 / 2.2));
}
float boxDist(vec2 p, vec2 a, vec2 b) {
  vec2 c = (a + b) * 0.5, h = (b - a) * 0.5;
  vec2 d = abs(p - c) - h;
  return length(max(d, 0.0)) + min(max(d.x, d.y), 0.0);
}
void main() {
  vec2 uv = vNdc * 0.5 + 0.5;
  vec2 px = uv * uDSize;
  vec4 s = texture(uDTex, uv);
  vec3 c;
  if (uDMode == 0) {
    vec3 packedSky = min(s.rgb, vec3(0.992));   // clouds.js stores Reinhard-packed L / (1 + L)
    c = grade(packedSky / (1.0 - packedSky));
    if (uDRect.z > 0.0) {
      vec2 a = uDRect.xy * uDSize, b = (uDRect.xy + uDRect.zw) * uDSize;
      float d = abs(boxDist(px, a, b));
      float pulse = 0.75 + 0.25 * sin(uDTime * 6.0);
      c = mix(c, vec3(0.30, 1.0, 0.96), clamp(1.6 - d, 0.0, 1.0));
      c += vec3(0.10, 0.75, 0.80) * exp(-d * 0.45) * 0.55 * pulse;
      float inside = step(boxDist(px, a, b), 0.0);
      c = mix(c, c * 0.75 + vec3(0.05, 0.22, 0.24), inside * 0.35);
    }
  } else {
    float tr = clamp(s.r, 0.0, 1.0);           // R = transmittance remapped from [0.18, 1]
    c = mix(vec3(0.03, 0.05, 0.17), vec3(0.86, 0.95, 1.0), tr);
    vec2 m = uDMarker * uDSize;
    vec2 dm = abs(px - m);
    float crossMark = step(min(dm.x, dm.y), 0.8) * step(max(dm.x, dm.y), 7.0);
    float ring = 1.0 - smoothstep(0.6, 1.6, abs(length(px - m) - 9.0));
    c = mix(c, vec3(0.30, 1.0, 0.96), max(crossMark, ring));
  }
  float edgeD = min(min(px.x, px.y), min(uDSize.x - px.x, uDSize.y - px.y));
  c = mix(c, vec3(0.62, 0.68, 0.78), 1.0 - smoothstep(0.5, 1.5, edgeD));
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

// Wave spectrum: golden-angle directions inside a cone that widens for the
// short bands, non-harmonic wavenumber steps, irrational phases and warps.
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
  return { a, b, hMax };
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

const vec3 = (value, fallback) => [0, 1, 2].map(i => Number.isFinite(value?.[i]) ? value[i] : fallback[i]);
const luma = c => 0.2126 * c[0] + 0.7152 * c[1] + 0.0722 * c[2];

export function normalizedTileRect(rect) {
  let r;
  if (Array.isArray(rect) || ArrayBuffer.isView(rect)) r = Array.from(rect).slice(0, 4);
  else if (rect && typeof rect === 'object') r = [rect.x ?? rect.left ?? 0, rect.y ?? rect.top ?? 0, rect.w ?? rect.width ?? 0, rect.h ?? rect.height ?? 0];
  else return [0, 0, 0, 0];
  r = r.map(v => Number.isFinite(v) ? v : 0);
  if (r.some(v => v > 1.0001)) r = [r[0] / SKY_WIDTH, r[1] / SKY_HEIGHT, r[2] / SKY_WIDTH, r[3] / SKY_HEIGHT];
  return r;
}

export function createOceanRenderer(gl, baker) {
  const program = link(gl, FRAGMENT, '바다');
  let debugProgram = null;
  const vao = gl.createVertexArray();
  const u = locations(gl, program, ['uORes', 'uOEye', 'uOWin', 'uOWinZ', 'uOTime', 'uOSunCol', 'uOAmbient',
    'uOWind', 'uOFoam', 'uOExposure', 'uOHMax', 'uOWaveA', 'uOWaveB', 'uOTerrace']);
  let du = null;
  let spectrumKey = '';
  let spectrum = null;
  let disposed = false;

  function ensureDebug() {
    if (debugProgram) return;
    debugProgram = link(gl, DEBUG_FRAGMENT, '베이킹 맵');
    du = locations(gl, debugProgram, ['uDTex', 'uDMode', 'uDRect', 'uDMarker', 'uDSize', 'uDExposure', 'uDTime']);
  }

  function drawDebug(view, cloudState, exposure) {
    ensureDebug();
    const layout = view.debugLayout;
    if (!layout) return;
    gl.useProgram(debugProgram);
    gl.bindVertexArray(vao);
    gl.activeTexture(gl.TEXTURE0);
    gl.uniform1i(du.uDTex, 0);
    gl.uniform1f(du.uDExposure, exposure);
    gl.uniform1f(du.uDTime, view.time);
    const panels = [
      { rect: layout.sky, tex: cloudState.stagingSkyTex || cloudState.skyTex, mode: 0 },
      { rect: layout.shadow, tex: cloudState.shadowTex, mode: 1 },
    ];
    const shift = cloudState.cloudShiftUV || [0, 0];
    const wrap = x => ((x % 1) + 1) % 1;
    for (const panel of panels) {
      if (!panel.tex || !panel.rect) continue;
      const [x, y, w, h] = panel.rect;
      gl.viewport(x, y, w, h);
      gl.bindTexture(gl.TEXTURE_2D, panel.tex);
      gl.uniform1i(du.uDMode, panel.mode);
      gl.uniform2f(du.uDSize, w, h);
      gl.uniform4fv(du.uDRect, normalizedTileRect(cloudState.lastTileRect));
      // sampleCloudShadow(xz) reads fract(xz / extent + shift): the terrace (xz = 0) sits at fract(shift).
      gl.uniform2f(du.uDMarker, wrap(shift[0] || 0), wrap(shift[1] || 0));
      gl.drawArrays(gl.TRIANGLES, 0, 3);
    }
    gl.bindTexture(gl.TEXTURE_2D, null);
  }

  return {
    maps: { sky: [SKY_WIDTH, SKY_HEIGHT], shadow: SHADOW_SIZE, shadowExtent: SHADOW_EXTENT_M },
    render(view, cloudState) {
      if (disposed || !cloudState) return;
      const key = `${view.windAngle.toFixed(3)}:${view.waveScale.toFixed(3)}`;
      if (key !== spectrumKey) { spectrum = buildSpectrum(view.windAngle, view.waveScale); spectrumKey = key; }
      const cam = portalCamera(view.width, view.height, view.eyeOffset);
      const sunCol = vec3(cloudState.sunColor, [5.5, 5.2, 4.8]);
      const ambient = vec3(cloudState.ambientSkyColor, [0.35, 0.5, 0.8]);
      const exposure = view.exposure;

      gl.bindFramebuffer(gl.FRAMEBUFFER, null);
      gl.viewport(0, 0, view.width, view.height);
      gl.disable(gl.SCISSOR_TEST);
      gl.disable(gl.DEPTH_TEST);
      gl.disable(gl.BLEND);
      gl.colorMask(true, true, true, true);
      gl.useProgram(program);
      gl.bindVertexArray(vao);
      baker.bindSamplers(gl, program, cloudState, 0, 1);
      gl.useProgram(program);
      gl.uniform2f(u.uORes, view.width, view.height);
      gl.uniform3fv(u.uOEye, cam.eye);
      gl.uniform4fv(u.uOWin, cam.window);
      gl.uniform1f(u.uOWinZ, cam.windowZ);
      gl.uniform1f(u.uOTime, view.time);
      gl.uniform3fv(u.uOSunCol, sunCol);
      gl.uniform3fv(u.uOAmbient, ambient);
      gl.uniform2f(u.uOWind, Math.cos(view.windAngle), Math.sin(view.windAngle));
      gl.uniform1f(u.uOFoam, view.foam);
      gl.uniform1f(u.uOExposure, exposure);
      gl.uniform1f(u.uOHMax, spectrum.hMax);
      gl.uniform4fv(u.uOWaveA, spectrum.a);
      gl.uniform4fv(u.uOWaveB, spectrum.b);
      gl.uniform4f(u.uOTerrace, LAYOUT.deckY, LAYOUT.railZ, cam.columnInnerX, cam.windowZ);
      gl.drawArrays(gl.TRIANGLES, 0, 3);
      if (view.showDebugMaps) drawDebug(view, cloudState, exposure);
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
