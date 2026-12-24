// Shaders for the gallery "gyeonghoeru" ground. Every pass works in the scene
// frame of ground-gyeonghoeru-pavilion.ts (+z north, water at y = 0); uRot turns
// scene directions into the companion-stage world frame before the baked sky
// is sampled, and the CPU turns the lights the other way.
//
// Two targets share one material model: the planar reflection (the scene drawn
// mirrored in y into a smaller texture, stored as sqrt(linear / 3)) and the
// screen, finished with the companion stage's filmic grade.
import { TERRESTRIAL_SKY_HEADER, TERRESTRIAL_SKY_HELPERS } from '../companion-stage/sky-adapter.ts';
import { MAT } from './ground-gyeonghoeru-mesh.ts';
import { SITE } from './ground-gyeonghoeru-pavilion.ts';

const f = (n: number) => { const s = String(n); return /[.e]/.test(s) ? s : s + '.0'; };

const MAT_GLSL = Object.entries(MAT).map(([k, v]) => `const int MAT_${k.toUpperCase()} = ${v};`).join('\n');
const [A0, B0] = SITE.hall, [RA, RB] = SITE.roof;
const bx = A0 - (2 * A0) / SITE.bays[0], bz = B0 - (2 * B0) / SITE.bays[1];

const SITE_GLSL = `
const float EAVE = ${f(SITE.eave)};
const float LOWER_TOP = ${f(SITE.lowerTop)};
const float DECK = ${f(SITE.deck)};
const float UPPER_TOP = ${f(SITE.upperTop)};
const vec2 HALL = vec2(${f(A0)}, ${f(B0)});
const vec2 ROOF = vec2(${f(RA)}, ${f(RB)});
const vec2 CORE = vec2(${f(bx)}, ${f(bz)});
const vec2 BAY = vec2(${f((2 * A0) / SITE.bays[0])}, ${f((2 * B0) / SITE.bays[1])});
const vec4 POND = vec4(${f(SITE.pond.x0)}, ${f(SITE.pond.x1)}, ${f(SITE.pond.z0)}, ${f(SITE.pond.z1)});
const float BANK = ${f(SITE.bank)};
${MAT_GLSL}
`;

/** Scene-frame uniforms shared by every pass. */
const SCENE_UNIFORMS = `
uniform mat4 uViewProj;
uniform vec3 uEye;      // shading eye: mirrored in the reflection pass
uniform float uMirror;  // 1 while drawing the reflection
uniform vec2 uRot;      // cos, sin of the scene-to-world yaw
uniform vec2 uWind;     // scene-frame wind, metres per second
uniform sampler2D uRefl;
uniform vec4 uFrame;    // x: pixel size in tangent units, y: reflection scale
`;

// ---- vertex ---------------------------------------------------------------

export const SCENE_VERT = `#version 300 es
precision highp float;
layout(location = 0) in vec3 aPos;
layout(location = 1) in vec3 aNrm;
layout(location = 2) in vec4 aCol;
layout(location = 3) in vec4 aExt;
uniform mat4 uViewProj;
uniform float uMirror;
uniform float uTime;
uniform vec2 uWind;
out vec3 vPos;
out vec3 vNrm;
out vec4 vCol;
out vec4 vExt;
void main(){
  vec3 p = aPos;
  float sway = aExt.w;
  if (sway > 0.0) {
    float w = length(uWind);
    vec2 dir = w > 0.01 ? uWind / w : vec2(0.8, 0.6);
    float ph = dot(aPos.xz, vec2(0.13, 0.09)) + uTime * (1.1 + 0.08 * w);
    float gust = 0.55 + 0.45 * sin(dot(aPos.xz, vec2(0.021, 0.017)) - uTime * 0.37);
    float amp = sway * (0.04 + 0.022 * min(w, 12.0)) * gust;
    p.xz += dir * amp * (0.6 + 0.6 * sin(ph)) + vec2(-dir.y, dir.x) * amp * 0.35 * sin(ph * 1.7 + 2.1);
    p.y -= amp * 0.15 * (1.0 + sin(ph * 1.3));
  }
  vPos = p; vNrm = aNrm; vCol = aCol; vExt = aExt;
  vec3 q = p;
  if (uMirror > 0.5) q.y = -q.y;
  gl_Position = uViewProj * vec4(q, 1.0);
}
`;

// ---- fragment common --------------------------------------------------------

const LIGHT_GLSL = `
${SITE_GLSL}
vec3 toWorld(vec3 d){ return vec3(d.x * uRot.x + d.z * uRot.y, d.y, d.z * uRot.x - d.x * uRot.y); }
vec3 encodeRefl(vec3 c){ return sqrt(clamp(c / 3.0, 0.0, 1.0)); }
vec3 decodeRefl(vec3 e){ return e * e * 3.0; }
float luma(vec3 c){ return dot(c, vec3(0.30, 0.59, 0.11)); }

// Light rig, resolved per fragment from uniforms only.
// season: x winter, y settled snow, z autumn, w spring
vec3 lKey, lSky, lMist, lSlate; float lLow; vec4 lSeason;
void lookSetup(){
  float lum = luma(uAmb);
  lLow = 1.0 - ss(0.12, 0.55, uKeyDir.y);
  lKey = mix(uKeyCol, vec3(luma(uKeyCol)), 0.18 + 0.20 * lLow) * 0.27;
  lSky = mix(uAmb, lum * vec3(0.62, 1.02, 1.30), 0.55) * (0.62 + 0.55 * uMisc.y);
  float cold = ss(0.0, 0.5, uWeatherEnv.y);
  vec3 chill = mix(vec3(1.0), vec3(1.14, 0.98, 1.06), cold);
  lMist = mix(uStageFog.rgb, lum * vec3(0.60, 1.06, 1.46), 0.58 + 0.30 * lLow) * chill * (1.0 - 0.20 * lLow);
  lSlate = lum * vec3(0.15, 0.50, 0.80) * chill;
  float id = uSeasonTint.w;
  lSeason = vec4(step(2.5, id), ss(0.55, 0.85, uWeatherEnv.y), step(1.5, id) * step(id, 2.5), step(id, 0.5));
}

// Mist thickens with distance and under a low sun, and glows where the sun stands behind it.
vec3 air(vec3 col, vec3 V, float d){
  float k = 0.0015 + 0.0011 * lLow + 0.5 * max(uStageFog.w - 0.004, 0.0) + 0.0018 * max(uAtmosphereExt.x, 0.0);
  vec2 kh = uKeyDir.xz / max(length(uKeyDir.xz), 1e-3);
  float toSun = max(dot(normalize(V.xz + 1e-5), kh), 0.0);
  vec3 mist = lMist + uGlow * (0.05 + 0.10 * lLow) * pow(toSun, 5.0);
  return mix(col, mist, 1.0 - exp(-d * k)) + vec3(0.23, 0.29, 0.42) * uWeatherEnv.w;
}

float rectHit(vec3 p, vec3 L, float y, vec2 hb, float soft){
  if (p.y >= y) return 0.0;
  vec2 q = p.xz + L.xz * ((y - p.y) / L.y);
  vec2 e = abs(q) - hb;
  return ss(soft, -soft, max(e.x, e.y));
}
// The pavilion's shadow from its roof, its upper floor, its inner hall and its lower pillars.
float hallShadow(vec3 p, vec3 L){
  if (L.y < 0.02) return 1.0;
  float s = rectHit(p, L, EAVE + 0.8, ROOF + 0.6, 0.45);
  s = max(s, rectHit(p, L, EAVE + 5.5, ROOF * vec2(0.62, 0.42), 0.6));
  s = max(s, rectHit(p, L, LOWER_TOP, HALL + 0.55, 0.12));
  s = max(s, rectHit(p, L, 9.6, CORE, 0.2));
  if (p.y < 4.0) {
    vec2 q = p.xz + L.xz * ((4.2 - p.y) / L.y);
    vec2 cell = (q + HALL) / BAY;
    vec2 g = (cell - floor(cell + 0.5)) * BAY;
    float inside = step(abs(q.x), HALL.x + 0.7) * step(abs(q.y), HALL.y + 0.7);
    s = max(s, inside * ss(0.62, 0.42, length(g)));
  }
  return 1.0 - s;
}
`;

const FRAG_HEAD = TERRESTRIAL_SKY_HEADER + SCENE_UNIFORMS + TERRESTRIAL_SKY_HELPERS + LIGHT_GLSL;

// ---- solids -----------------------------------------------------------------

const SOLID_BODY = `
in vec3 vPos;
in vec3 vNrm;
in vec4 vCol;
in vec4 vExt;
out vec4 outColor;

vec3 masonry(vec2 uv, vec3 alb, vec3 p, out float groove){
  float row = floor(uv.y / 0.46), off = fract(row * 0.5) * 1.2;
  float col = floor((uv.x + off) / 1.25);
  vec2 f = vec2(fract((uv.x + off) / 1.25) * 1.25, fract(uv.y / 0.46) * 0.46);
  float edge = min(min(f.x, 1.25 - f.x), min(f.y, 0.46 - f.y));
  groove = ss(0.05, 0.0, edge);
  float tone = hash21(vec2(col, row)) - 0.5;
  return alb * (1.0 + 0.22 * tone) * (1.0 - 0.45 * groove) * (0.9 + 0.2 * vn(p.xz * 3.0 + p.y * 5.0));
}

vec3 dancheong(vec2 uv, vec3 p){
  vec3 green = vec3(0.10, 0.36, 0.30), blue = vec3(0.09, 0.17, 0.40), red = vec3(0.62, 0.14, 0.06), white = vec3(0.86, 0.82, 0.72), ochre = vec3(0.80, 0.52, 0.12);
  if (uv.y < -0.5) {
    // fascia: round tile ends over painted rafter ends
    float t = -uv.y - 1.0;
    vec2 c = vec2(fract(uv.x / 0.34) - 0.5, (t - 0.28) / 0.34 * 1.6);
    float disc = ss(0.36, 0.30, length(c));
    vec3 col = mix(vec3(0.20, 0.21, 0.23), vec3(0.32, 0.33, 0.35), disc);
    vec2 r = vec2(fract(uv.x / 0.34 + 0.5) - 0.5, (t - 0.75) / 0.34 * 1.4);
    float end = ss(0.40, 0.34, length(r)) * step(0.5, t);
    float ring = ss(0.05, 0.0, abs(length(r) - 0.22));
    col = mix(col, mix(green, white, ring), end);
    return col;
  }
  if (uv.y > 0.05 && abs(p.y - EAVE) < 3.0 && (abs(p.x) > HALL.x + 0.8 || abs(p.z) > HALL.y + 0.8)) {
    // soffit: green rafters on an ochre-red board
    float r = fract(uv.x / 0.36);
    float rafter = ss(0.10, 0.18, r) * ss(0.82, 0.74, r);
    vec3 board = mix(red * 0.8, ochre * 0.6, 0.3);
    vec3 raf = mix(green, blue, ss(0.4, 0.9, fract(uv.y / 1.6)));
    raf = mix(raf, white, ss(0.06, 0.0, abs(fract(uv.y / 1.6) - 0.15)) * 0.8);
    return mix(board, raf, rafter);
  }
  // beam and bracket bands: repeating panels with blue and white edging
  float u = fract(uv.x / 2.2), v = fract(uv.y / 0.9);
  vec3 col = green;
  col = mix(col, blue, ss(0.18, 0.15, abs(u - 0.5)) * 0.9);
  col = mix(col, white, ss(0.025, 0.0, abs(abs(u - 0.5) - 0.2)));
  col = mix(col, red, ss(0.06, 0.03, abs(u - 0.5) - 0.05) * ss(0.3, 0.2, abs(v - 0.5)));
  col = mix(col, ochre, ss(0.05, 0.0, abs(v - 0.08)) * 0.7);
  col = mix(col, white, ss(0.04, 0.0, abs(v - 0.92)) * 0.6);
  return col;
}

void main(){
  if (uMirror > 0.5 && vPos.y < -0.02) discard;
  lookSetup();
  vec3 p = vPos;
  vec3 V = p - uEye; float dist = length(V); V /= dist;
  vec3 N = normalize(vNrm);
  if (dot(N, V) > 0.0) N = -N;
  int mat = int(vCol.w + 0.5);
  vec3 alb = vCol.rgb;
  vec2 uv = vExt.xy;
  float ao = vExt.z, gloss = 0.0, shadowed = 1.0, emit = 0.0;
  bool roofy = mat == MAT_TILE || mat == MAT_PLASTER || mat == MAT_GABLE;
  vec3 K = uKeyDir;
  float snow = 0.0;
  if (mat == MAT_MASONRY) {
    float g;
    alb = masonry(uv, alb, p, g);
    // a dark damp band where the stone meets the water
    alb *= mix(0.55, 1.0, ss(-0.1, 0.45, p.y));
  } else if (mat == MAT_STONE) {
    alb *= 0.92 + 0.16 * vn(p.xz * 2.0 + p.y * 3.1) - 0.05 * vn(p.xy * 9.0 + p.z * 7.0);
  } else if (mat == MAT_PAINT) {
    alb *= 0.9 + 0.2 * vn(vec2(p.y * 6.0, (p.x + p.z) * 0.8));
    // painted capitals: a green and white band under each lintel
    if (p.y > UPPER_TOP - 0.85 && p.y < UPPER_TOP - 0.05 && abs(p.x) < HALL.x + 1.0 && abs(p.z) < HALL.y + 1.0) {
      float b = fract((p.y - UPPER_TOP + 0.85) / 0.8);
      alb = mix(vec3(0.10, 0.36, 0.30), vec3(0.86, 0.82, 0.72), ss(0.06, 0.0, abs(b - 0.5)) + ss(0.05, 0.0, abs(b - 0.15)));
    }
  } else if (mat == MAT_DANCHEONG) {
    alb = dancheong(uv, p);
  } else if (mat == MAT_TILE) {
    // convex cover-tile rows down the slope and the courses across it
    float r = fract(uv.x / 0.33);
    float rib = 1.0 - abs(2.0 * r - 1.0);
    float course = fract(uv.y / 0.36);
    vec3 T = normalize(cross(N, vec3(0.0, 1.0, 0.0)) + 1e-4);
    N = normalize(N + T * (2.0 * r - 1.0) * 0.55 * sign(rib - 0.5));
    alb *= 0.65 + 0.55 * ss(0.15, 0.7, rib) - 0.12 * ss(0.85, 1.0, course);
    alb *= 0.92 + 0.16 * vn(uv * vec2(0.7, 0.4));
    gloss = 0.45;
    snow = lSeason.y * ss(0.35, 0.75, N.y) * (0.75 + 0.25 * (1.0 - rib));
    snow = max(snow, uWeatherEnv.y * 0.6 * ss(0.4, 0.9, N.y) * ss(0.6, 0.3, rib));
  } else if (mat == MAT_PLASTER) {
    alb *= 0.96 + 0.08 * vn(p.xz * 1.5 + p.y);
  } else if (mat == MAT_GABLE) {
    float board = fract(uv.x / 0.42);
    alb *= 0.85 + 0.15 * ss(0.0, 0.12, board) * ss(1.0, 0.88, board);
    alb = mix(alb, vec3(0.86, 0.82, 0.72), ss(0.18, 0.12, uv.y) * 0.8);
    alb = mix(alb, vec3(0.10, 0.36, 0.30), ss(0.10, 0.04, abs(uv.y - 0.32)));
  } else if (mat == MAT_GROUND) {
    vec3 summer = vec3(0.16, 0.34, 0.07), autumn = vec3(0.42, 0.40, 0.13), winter = vec3(0.33, 0.28, 0.18), spring = vec3(0.26, 0.46, 0.10);
    vec3 lawn = mix(mix(summer, spring, lSeason.w), autumn, lSeason.z);
    lawn = mix(lawn, winter, lSeason.x);
    float n1 = vn(p.xz * 0.11), n2 = vn(p.xz * 0.9 + 3.0), n3 = vn(p.xz * 4.2);
    lawn *= 0.72 + 0.36 * n1 + 0.14 * (n2 - 0.5) + 0.10 * (n3 - 0.5);
    lawn = mix(lawn, lawn * vec3(1.25, 1.05, 0.6), ss(0.55, 0.85, n1) * lSeason.z);
    // a raked-earth path around the pond rim
    vec2 q = p.xz;
    float out1 = max(max(POND.x - q.x, q.x - POND.y), max(POND.z - q.y, q.y - POND.w));
    float path = ss(6.5, 5.5, out1 + 0.8 * (n2 - 0.5)) * step(0.0, out1);
    alb = mix(lawn, vec3(0.62, 0.55, 0.43) * (0.9 + 0.2 * n3), path);
    snow = lSeason.y * (0.85 + 0.15 * n2);
  } else if (mat == MAT_BARK) {
    alb *= 0.75 + 0.5 * vn(vec2((p.x + p.z) * 9.0, p.y * 2.5));
    snow = lSeason.y * ss(0.5, 0.9, N.y) * 0.8;
  } else if (mat == MAT_DARK) {
    float lat = max(ss(0.06, 0.0, abs(fract((p.x + p.z) / 0.5) - 0.5) - 0.42), ss(0.06, 0.0, abs(fract(p.y / 0.5) - 0.5) - 0.42));
    alb *= 0.8 + 0.4 * lat;
    // paper doors glowing warm after dark
    if (p.y > DECK + 0.3 && p.y < UPPER_TOP && abs(N.y) < 0.5) emit = (1.0 - lat) * 0.9;
  } else if (mat == MAT_WALL) {
    alb *= 0.92 + 0.12 * vn(p.xz * 0.4 + p.y * 2.0);
    alb = mix(alb, alb * 0.7, ss(1.2, 0.0, p.y - BANK - 0.9) * 0.4);
  } else if (mat == MAT_LOTUS) {
    float part = vCol.g, seed = vCol.r;
    vec3 dry = mix(vec3(0.24, 0.16, 0.08), vec3(0.38, 0.26, 0.12), seed);
    dry = part > 1.5 ? mix(vec3(0.27, 0.17, 0.08), vec3(0.40, 0.27, 0.11), seed) : part > 0.5 ? vec3(0.22, 0.15, 0.09) : dry;
    vec3 green = part > 1.5 ? vec3(0.16, 0.36, 0.10) : vec3(0.22, 0.34, 0.12);
    float alive = (1.0 - lSeason.z) * (1.0 - lSeason.x);
    alb = mix(dry, green, alive);
    alb = mix(alb, alb * 0.55, lSeason.x);
  }
  alb *= 1.0 - 0.25 * uWeatherEnv.x;
  if (!roofy) shadowed = hallShadow(p, K);
  // the mirrored pass sees the lit undersides only through the water, so its light is the same
  float d = dot(N, K);
  float lit = ss(-0.02, 0.55, d) * shadowed;
  vec3 col = alb * (lKey * (0.05 + 1.25 * lit) * mix(1.0, ao, 0.5) + lSky * (0.40 + 0.30 * N.y) * ao);
  // cool light bounced up from the water onto undersides near it
  col += alb * lSky * 0.35 * max(-N.y, 0.0) * ss(14.0, 0.0, p.y) * ao;
  // warm crest light under a low sun
  col += alb * uGlow * 0.12 * lLow * lit;
  if (snow > 0.0) {
    vec3 sn = mix(vec3(0.72, 0.78, 0.88), vec3(0.88, 0.90, 0.95), lSeason.y);
    col = mix(col, sn * (lKey * (0.1 + 1.1 * lit) + lSky * 0.95), clamp(snow, 0.0, 0.95));
  }
  if (gloss > 0.0) {
    vec3 R = reflect(V, N);
    float fr = pow(1.0 - max(dot(-V, N), 0.0), 4.0);
    col += sampleStageSkyLinear(toWorld(vec3(R.x, max(R.y, 0.02), R.z))) * gloss * (0.05 + 0.4 * fr) * (1.0 - snow);
    col += lKey * 2.0 * pow(max(dot(R, K), 0.0), 40.0) * shadowed * gloss;
  }
  // night: lanterns warm the upper hall and wash the lower pillars from below
  float night = uMisc.y;
  if (night > 0.02) {
    col += vec3(1.0, 0.62, 0.28) * emit * night * 0.55;
    vec2 in2 = abs(p.xz) - HALL - 2.0;
    float near = ss(4.0, 0.0, max(in2.x, in2.y));
    float wash = near * ss(EAVE + 1.0, 1.5, p.y) * (mat == MAT_STONE || mat == MAT_PAINT || mat == MAT_DANCHEONG ? 1.0 : 0.35);
    col += alb * vec3(1.0, 0.70, 0.40) * wash * night * 0.9;
  }
  col = air(col, V, dist);
  outColor = uMirror > 0.5 ? vec4(encodeRefl(col), 1.0) : finish(col);
}
`;

export const SOLID_FRAG = FRAG_HEAD + SOLID_BODY;

// ---- foliage ----------------------------------------------------------------

const LEAF_BODY = `
in vec3 vPos;
in vec3 vNrm;
in vec4 vCol;
in vec4 vExt;
out vec4 outColor;

// lit and shaded tone for a species in the current season; bare is 1 for a dormant crown
void leafTone(float sp, float seed, out vec3 lit, out vec3 dark, out float bare){
  float autumn = lSeason.z, winter = lSeason.x, spring = lSeason.w;
  bare = 0.0;
  vec3 gl = mix(vec3(0.34, 0.54, 0.12), vec3(0.50, 0.66, 0.16), spring), gd = vec3(0.06, 0.20, 0.07);
  if (sp < 0.5) { // pine
    lit = mix(vec3(0.20, 0.33, 0.10), vec3(0.17, 0.27, 0.12), winter); dark = vec3(0.035, 0.10, 0.06);
    return;
  }
  if (sp < 1.5) { // willow
    lit = mix(mix(vec3(0.50, 0.70, 0.18), vec3(0.62, 0.80, 0.28), spring), vec3(0.72, 0.74, 0.22), autumn * 0.7);
    dark = mix(vec3(0.10, 0.24, 0.05), vec3(0.24, 0.27, 0.06), autumn * 0.7);
    bare = winter * 0.85;
    return;
  }
  vec3 al, ad;
  if (sp < 2.5) { al = vec3(1.00, 0.80, 0.14); ad = vec3(0.62, 0.38, 0.04); }        // ginkgo
  else if (sp < 3.5) { al = vec3(0.98, 0.24, 0.07); ad = vec3(0.42, 0.04, 0.03); }   // maple
  else if (sp < 4.5) { al = vec3(0.88, 0.50, 0.14); ad = vec3(0.38, 0.17, 0.05); }   // zelkova
  else if (sp < 5.5) { al = vec3(0.95, 0.38, 0.12); ad = vec3(0.46, 0.10, 0.05); }   // cherry
  else { al = vec3(1.00, 0.78, 0.12); ad = vec3(0.70, 0.42, 0.04); }                 // framing branch
  // a little variety from tree to tree
  al *= 0.9 + 0.2 * seed; ad *= 0.9 + 0.2 * fract(seed * 7.3);
  if (sp > 4.5 && sp < 5.5) { gl = mix(gl, vec3(1.0, 0.80, 0.86), spring); }
  lit = mix(gl, al, autumn);
  dark = mix(gd, ad, autumn);
  bare = winter;
}

void main(){
  if (uMirror > 0.5 && vPos.y < -0.02) discard;
  lookSetup();
  vec3 p = vPos;
  vec3 V = p - uEye; float dist = length(V); V /= dist;
  vec3 N = normalize(vNrm);
  float sp = vCol.r, seed = vCol.g, kind = vCol.b, h = vExt.y, ao = vExt.z;
  vec3 lit, dark; float bare;
  leafTone(sp, seed, lit, dark, bare);
  // clusters of leaves at two scales, fixed to the tree
  float n1 = vn(p.xz * 1.7 + p.y * 1.3 + seed * 31.0), n2 = vn(p.zy * 4.3 + p.x * 2.1 + seed * 17.0);
  float leafy = 0.62 * n1 + 0.38 * n2;
  float facing = abs(dot(N, V));
  if (kind < 0.5) {
    // ragged crowns: the rim breaks up into clusters, a dormant crown keeps only its twigs
    float cut = (1.0 - facing) * 1.35 - 0.30 + 0.55 * bare;
    if (leafy < cut) discard;
  } else if (kind < 1.5) {
    // willow strands: a leafy fringe that thins toward the tip
    float edge = abs(vExt.x);
    float fr = 0.55 + 0.45 * vn(vec2(p.y * 9.0, seed * 40.0 + vExt.x));
    if (edge > fr * (1.0 - 0.3 * (1.0 - h)) || leafy < 0.25 + 0.5 * bare) discard;
  } else {
    if (bare > 0.5) discard;
  }
  if (dot(N, V) > 0.0 && kind > 0.5) N = -N;
  vec3 K = uKeyDir;
  float wrap = dot(N, K) * 0.75 + 0.25 + 0.45 * (leafy - 0.5);
  float L = ss(0.0, 0.62, wrap) * (0.55 + 0.45 * h);
  float sh = hallShadow(p, K);
  vec3 alb = mix(dark, lit, ss(0.05, 0.95, L * 0.85 + 0.25 * n2));
  alb = mix(alb, vec3(0.30, 0.25, 0.20), bare * 0.7);
  alb *= 1.0 - 0.2 * uWeatherEnv.x;
  vec3 col = alb * (lKey * (0.10 + 1.15 * L * sh) + lSky * (0.30 + 0.35 * h) * ao);
  // sun shining through the leaves when the crown stands against it
  float back = pow(max(dot(V, K), 0.0), 4.0);
  col += lit * lKey * back * (0.7 + 0.6 * leafy) * (sp < 0.5 ? 0.25 : 1.0) * sh;
  col += alb * uGlow * 0.10 * lLow * L;
  float snow = lSeason.y * ss(0.15, 0.7, N.y) * (sp < 0.5 ? 0.9 : 0.5) * ss(0.25, 0.6, leafy);
  col = mix(col, vec3(0.86, 0.89, 0.95) * (lKey * (0.1 + L) + lSky * 0.95), snow);
  col = air(col, V, dist);
  outColor = uMirror > 0.5 ? vec4(encodeRefl(col), 1.0) : finish(col);
}
`;

export const LEAF_FRAG = FRAG_HEAD + LEAF_BODY;

// ---- water ------------------------------------------------------------------

export const WATER_VERT = `#version 300 es
precision highp float;
layout(location = 0) in vec2 aPos;
uniform mat4 uViewProj;
out vec3 vPos;
void main(){
  vPos = vec3(aPos.x, 0.0, aPos.y);
  gl_Position = uViewProj * vec4(vPos, 1.0);
}
`;

export const WATER_FRAG = FRAG_HEAD + `
in vec3 vPos;
out vec4 outColor;

// height gradient of the water surface: slow swell, wind ripples, rain rings
vec2 ripple(vec2 w, float dist){
  float t = uTime, wind = length(uWind);
  vec2 dir = wind > 0.01 ? uWind / wind : vec2(0.8, 0.6);
  float calm = 0.35 + 0.65 * ss(0.0, 8.0, wind);
  vec2 g = vec2(0.0);
  float fade = ss(140.0, 25.0, dist);
  g += dir * cos(dot(w, dir) * 0.9 - t * 1.1) * 0.25;
  g += vec2(dir.y, -dir.x) * cos(dot(w, vec2(dir.y, -dir.x)) * 1.7 + t * 0.8) * 0.12;
  vec2 q = w * 1.3 + dir * t * 0.35;
  float e = 0.35;
  g += vec2(vn(q + vec2(e, 0.0)) - vn(q - vec2(e, 0.0)), vn(q + vec2(0.0, e)) - vn(q - vec2(0.0, e))) * 1.6 * fade;
  g *= calm;
  float rain = uWeatherEnv.z;
  if (rain > 0.01 && dist < 60.0) {
    vec2 cell = floor(w / 0.9), f = fract(w / 0.9) - 0.5;
    float hsh = hash21(cell), ph = fract(t * 0.9 + hsh);
    vec2 c = f - (vec2(hash21(cell + 3.1), hash21(cell + 7.7)) - 0.5) * 0.6;
    float r = length(c), ring = sin((r - ph * 0.55) * 60.0) * ss(0.1, 0.0, abs(r - ph * 0.55)) * (1.0 - ph);
    g += c / max(r, 1e-3) * ring * 2.5 * rain * ss(60.0, 10.0, dist) * step(hsh, 0.25 + 0.6 * rain);
  }
  return g;
}

void main(){
  lookSetup();
  vec3 p = vPos;
  vec3 V = p - uEye; float dist = length(V); V /= dist;
  vec2 g = ripple(p.xz, dist);
  float ice = lSeason.x * ss(0.3, 0.7, uWeatherEnv.y);
  g *= 1.0 - 0.85 * ice;
  vec3 N = normalize(vec3(-g.x * 0.045, 1.0, -g.y * 0.045));
  float cosi = max(dot(-V, N), 0.0);
  float R = mix(0.42, 1.0, pow(1.0 - cosi, 3.0));
  vec2 uv = gl_FragCoord.xy / uRes;
  // the reflection is the scene drawn mirrored from this very camera: offset it by the ripples
  vec2 off = vec2(N.x, N.z) * (0.11 / (1.0 + 0.06 * dist)) * vec2(1.0, uRes.x / uRes.y);
  float blur = (1.5 + 3.0 * (1.0 - cosi)) / uRes.y * uFrame.y + ice * 0.01;
  vec3 refl = vec3(0.0);
  vec2 bx = vec2(0.6 * uFrame.y / uRes.x, 0.0);
  refl += decodeRefl(texture(uRefl, clamp(uv + off + bx, vec2(0.001), vec2(0.999))).rgb) * 0.2;
  refl += decodeRefl(texture(uRefl, clamp(uv + off - bx, vec2(0.001), vec2(0.999))).rgb) * 0.2;
  refl += decodeRefl(texture(uRefl, clamp(uv + off + vec2(0.0, blur), vec2(0.001), vec2(0.999))).rgb) * 0.3;
  refl += decodeRefl(texture(uRefl, clamp(uv + off - vec2(0.0, blur * 1.3), vec2(0.001), vec2(0.999))).rgb) * 0.3;
  vec3 K = uKeyDir;
  float sh = hallShadow(p, K);
  // a dark, faintly green body: the old pond is deep and still
  vec3 body = mix(vec3(0.010, 0.040, 0.045), vec3(0.020, 0.055, 0.040), ss(-30.0, 30.0, p.x)) * (lSky * 2.4 + lKey * 0.6 * sh);
  vec2 q = p.xz;
  float shore = min(min(q.x - POND.x, POND.y - q.x), min(q.y - POND.z, POND.w - q.y));
  body *= mix(0.6, 1.0, ss(0.0, 6.0, shore));
  vec3 tint = mix(vec3(0.80, 0.93, 0.95), vec3(0.92, 0.96, 0.97), cosi);
  vec3 col = body * (1.0 - R) + refl * R * tint * 0.92;
  // glints of the sun on the ripples
  vec3 H = reflect(V, N);
  float glint = pow(max(dot(H, K), 0.0), 380.0) * 3.5 + pow(max(dot(H, K), 0.0), 40.0) * 0.08;
  col += uKeyCol * 0.25 * glint * sh * (1.0 - ice);
  // ice: pale, rough and snow-dusted
  vec3 iceCol = mix(vec3(0.55, 0.62, 0.70), vec3(0.85, 0.88, 0.93), uWeatherEnv.y * (0.6 + 0.4 * vn(q * 0.35))) * (lSky * 0.95 + lKey * (0.1 + 0.9 * max(K.y, 0.0)) * sh);
  col = mix(col, mix(iceCol, refl * 0.5, 0.25), ice * 0.9);
  col = air(col, V, dist);
  outColor = finish(col);
}
`;

// ---- sky and distant hills -------------------------------------------------

export const SKY_VERT = `#version 300 es
precision highp float;
layout(location = 0) in vec2 aPos;
out vec2 vNdc;
void main(){ vNdc = aPos; gl_Position = vec4(aPos, 0.99999, 1.0); }
`;

const FAR_GLSL = `
uniform vec3 uCamF, uCamR, uCamU;
uniform vec2 uCamTan;
float edgeAA(float d, float px){ return clamp(d / px + 0.5, 0.0, 1.0); }
float ridged(float x){ return 1.0 - abs(2.0 * vn(vec2(x, 0.37 * x)) - 1.0); }

// One belt of woodland on the line base, in azimuth / elevation-tangent units.
vec3 woods(vec3 col, float a, float y, float base, float crowns, float tall, float clearing, float seed, vec3 lit, vec3 dark, float px){
  if (y > base + tall * 1.15 || y < base - tall * 0.5) return col;
  float stand = ss(clearing, clearing + 0.34, vn(vec2(a * 6.5 + seed, seed)));
  float x = a * crowns + seed, h = 0.0;
  for (int k = 0; k < 2; k++) {
    float u = x + 0.5 * float(k), r = hash21(vec2(floor(u) + 0.5, seed + float(k))), b = fract(r * 57.31);
    float s = 2.0 * abs(fract(u) - 0.5);
    h = max(h, (0.42 + 0.58 * r) * sqrt(max(1.0 - pow(s, mix(1.3, 1.9, b)), 0.0)));
  }
  float leaf = vn(vec2(x * 4.3, y * crowns * 4.3));
  float top = tall * (h * (0.35 + 0.65 * stand) + 0.34 * (leaf - 0.5)) * ss(0.0, 0.25, stand);
  float d = base + top - y;
  vec3 crown = mix(lit, dark, clamp(1.7 * d / tall + 0.9 * (0.5 - leaf), 0.0, 1.0));
  return mix(col, crown, edgeAA(d, px) * ss(-0.45, -0.10, (y - base) / tall));
}

float azGauss(float a, float c, float w){ float d = mod(a - c + 3.14159265, 6.2831853) - 3.14159265; return exp(-d * d / (w * w)); }

// far granite peaks: Bugaksan to the north, Inwangsan to the west, Namsan to the south
float peakMass(float a){
  float h = 0.034 + 0.008 * sin(2.0 * a + 0.4);
  h += 0.112 * azGauss(a, 0.12, 0.19) + 0.048 * azGauss(a, 0.46, 0.13) + 0.098 * azGauss(a, -1.15, 0.21) + 0.050 * azGauss(a, -0.70, 0.17);
  h += 0.050 * azGauss(a, 3.00, 0.33) + 0.030 * azGauss(a, 1.50, 0.33);
  return h;
}
float peaks(float a){
  float h = peakMass(a);
  h += 0.016 * (ridged(a * 11.0) - 0.5) + 0.007 * (ridged(a * 37.0 + 3.0) - 0.5) + 0.0025 * (ridged(a * 120.0) - 0.5);
  return h;
}
float hills(float a){
  return 0.015 + 0.008 * sin(3.1 * a + 1.0) + 0.005 * sin(7.3 * a + 2.0) + 0.003 * (ridged(a * 19.0) - 0.5) + 0.010 * azGauss(a, 0.05, 0.5);
}

vec3 farScene(vec3 rd, float px){
  vec3 wd = toWorld(rd);
  vec3 col = sampleStageSkyLinear(vec3(wd.x, max(wd.y, 0.0005), wd.z));
  float hw = 1.0 - ss(0.004, mix(0.085, 0.13, clamp(uHaze * 0.5, 0.0, 1.0)), rd.y);
  col = mix(col, mix(uGroundFog.rgb, stageHaze(rd) + uGlow * 0.06, hw), hw * 0.85);
  float hz = length(rd.xz), y = rd.y / hz, a = atan(rd.x, rd.z);
  float aK = atan(uKeyDir.x, uKeyDir.z);
  float toSun = 0.5 + 0.5 * cos(a - aK);
  vec3 glow = uGlow * lLow * pow(toSun, 6.0);
  if (y < 0.20) {
    // peaks: their own sunward and shaded flanks, granite showing high up, deep in the mist
    float h0 = peaks(a);
    // flank light from the smooth mountain mass only (the ridged creases would stripe it). The
    // slope is sampled wider the further below the ridge, so a flank's light is crisp at the
    // crest and spreads into soft shoulders lower down instead of running as a full-height slab.
    float below = max(h0 - y, 0.0);
    float e = 0.004 + 2.2 * below, dh = (peakMass(a + e) - peakMass(a - e)) / (2.0 * e);
    // shallow gullies down the flanks break the masses without hard vertical edges
    float gully = vn(vec2(a * 46.0 + below * 60.0, below * 34.0)) - 0.5;
    float slope = clamp(dh * 4.0, -0.7, 0.7) * (1.0 - 0.55 * ss(0.0, 0.07, below));
    vec3 n = normalize(vec3(0.0, 0.55, 0.0) - vec3(sin(a), 0.0, cos(a)) * 0.6 - vec3(cos(a), 0.0, -sin(a)) * slope);
    float face = clamp(ss(-0.40, 0.60, dot(n, uKeyDir)) + 0.30 * gully, 0.0, 1.0);
    float rock = ss(0.58, 0.78, vn(vec2(a * 120.0, below * 120.0))) * ss(0.03, 0.0, below - 0.004) * ss(0.04, 0.09, h0);
    vec3 pineFar = vec3(0.10, 0.17, 0.11) * (lSky * 1.4 + lKey * 0.9);
    vec3 body = mix(mix(lSlate * 0.55, pineFar * 0.7, 0.45), mix(lSlate * 1.1, pineFar * 1.6, 0.4) + lKey * 0.25, face);
    body = mix(body, vec3(0.52, 0.50, 0.47) * (lKey * 1.1 + lSky * 0.5), rock * 0.45);
    vec3 farHill = mix(body, lMist + glow * 0.4, 0.38 - 0.16 * ss(0.0, 0.06, h0 - y));
    farHill = woods(farHill, a, y, h0 - 0.0015, 140.0, 0.0035, 0.25, 3.0, mix(farHill, lSlate, 0.25), mix(farHill, lSlate * 0.8, 0.45), px);
    col = mix(col, farHill, edgeAA(h0 - y, px));
    // wooded middle hills with autumn stands, nearer and more saturated
    float h1 = hills(a);
    float dh1 = (hills(a + e) - hills(a - e)) / (2.0 * e);
    vec3 n1 = normalize(vec3(0.0, 0.6, 0.0) - vec3(sin(a), 0.0, cos(a)) * 0.6 - vec3(cos(a), 0.0, -sin(a)) * dh1 * 12.0);
    float f1 = ss(-0.2, 0.5, dot(n1, uKeyDir));
    float patchA = vn(vec2(a * 30.0, y * 120.0)), patchB = vn(vec2(a * 85.0 + 4.0, y * 300.0));
    vec3 pineC = vec3(0.07, 0.16, 0.08), fallC = mix(vec3(0.62, 0.30, 0.08), vec3(0.75, 0.55, 0.10), patchB);
    vec3 foliage = mix(pineC, mix(vec3(0.16, 0.30, 0.10), fallC, lSeason.z), ss(0.45, 0.70, patchA));
    foliage = mix(foliage, vec3(0.30, 0.27, 0.24), lSeason.x * 0.6);
    foliage = mix(foliage, vec3(0.80, 0.84, 0.92), lSeason.y * 0.6);
    vec3 hillLit = foliage * (lKey * (0.2 + 1.2 * f1) + lSky * 0.6);
    float deep = 1.0 - exp(-950.0 * 0.0015 * (1.0 + lLow));
    vec3 midHill = mix(hillLit, lMist + glow * 0.5, deep * (0.75 + 0.25 * ss(0.0, 0.03, h1 - y)));
    vec3 crownLit = mix(midHill, lMist, 0.1), crownDark = mix(midHill * 0.65, lSlate * 0.6, 0.3);
    midHill = mix(midHill, crownDark, 0.35 * ss(0.4, 0.8, patchB));
    col = woods(col, a, y, h1 - 0.002, 95.0, 0.006, 0.12, 11.0, crownLit, crownDark, px);
    col = mix(col, midHill, edgeAA(h1 - y, px));
    // the city floor between the hills and the palace groves
    float h2 = 0.004 + 0.002 * sin(5.0 * a + 0.3);
    vec3 low = mix(lMist, foliage * (lSky * 0.8 + lKey * 0.4), 0.30);
    col = woods(col, a, y, h2, 60.0, 0.007, 0.30, 23.0, mix(low, crownLit, 0.5), mix(low, crownDark, 0.6), px);
    col = mix(col, low, edgeAA(h2 - y, px));
  }
  if (rd.y > 0.0) col += sunMoon(wd) * (1.0 - edgeAA(peaks(a) - y, px));
  return col;
}
`;

export const SKY_FRAG = FRAG_HEAD + FAR_GLSL + `
in vec2 vNdc;
out vec4 outColor;
void main(){
  lookSetup();
  vec3 rd = normalize(uCamF + uCamR * vNdc.x * uCamTan.x + uCamU * vNdc.y * uCamTan.y);
  if (uMirror > 0.5) rd.y = -rd.y;
  vec3 col = farScene(rd, uFrame.x / max(length(rd.xz), 0.2));
  outColor = uMirror > 0.5 ? vec4(encodeRefl(col), 1.0) : finish(col);
}
`;

// ---- precipitation ---------------------------------------------------------

export const PRECIP_VERT = `#version 300 es
precision highp float;
uniform mat4 uViewProj;
uniform vec3 uEye;
uniform vec3 uCamF;
uniform vec4 uPrecip; // type, intensity, time, unused
uniform vec2 uWind;
out vec2 vUv;
out float vAlpha;
void main(){
  vec2 corners[6] = vec2[6](vec2(-1,-1), vec2(1,-1), vec2(1,1), vec2(-1,-1), vec2(1,1), vec2(-1,1));
  vec2 q = corners[gl_VertexID];
  float seed = float(gl_InstanceID) + 1.0, t = uPrecip.z;
  vec3 r3 = fract(seed * vec3(0.8191725, 0.6710436, 0.5497005));
  bool snow = uPrecip.x > 1.5;
  float speed = snow ? 1.4 : 17.0;
  vec3 f = normalize(vec3(uCamF.x, 0.0, uCamF.z)), s = vec3(f.z, 0.0, -f.x);
  float z = 1.5 + 38.0 * r3.z;
  vec3 pos = uEye + f * z + s * (r3.x - 0.5) * z * 1.6;
  pos.y += mod(r3.y * 26.0 - t * speed, 26.0) - 9.0;
  pos.xz += uWind * mod(r3.y * 3.0 + t, 3.0) * 0.10;
  pos.x += snow ? sin(t * 0.6 + seed) * 0.35 : 0.0;
  float radius = snow ? 0.03 + 0.02 * r3.x : 0.011;
  vec3 along = snow ? vec3(0.0, radius, 0.0) : vec3(-uWind.x * 0.004, 0.26, -uWind.y * 0.004);
  pos += s * radius * q.x + along * q.y;
  gl_Position = uViewProj * vec4(pos, 1.0);
  vUv = q;
  vAlpha = uPrecip.y * (1.0 - smoothstep(26.0, 40.0, z)) * (snow ? 0.8 : 0.42);
}
`;

export const PRECIP_FRAG = FRAG_HEAD + `
uniform vec4 uPrecip;
in vec2 vUv;
in float vAlpha;
out vec4 outColor;
void main(){
  lookSetup();
  float shape = uPrecip.x > 1.5 ? 1.0 - ss(0.25, 1.0, length(vUv)) : (1.0 - ss(0.2, 1.0, abs(vUv.x))) * (1.0 - abs(vUv.y) * 0.5);
  float alpha = shape * vAlpha;
  if (alpha < 0.005) discard;
  vec3 light = uAmb * 0.65 + uKeyCol * 0.4 + mix(vec3(0.16), vec3(0.04, 0.06, 0.11), uMisc.y) + uWeatherEnv.w * vec3(0.6, 0.7, 1.0);
  outColor = vec4(finish(light).rgb, alpha);
}
`;
