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
const vec2 ISLAND = vec2(${f(SITE.island[0])}, ${f(SITE.island[1])});
${SITE.islets.map((it, i) => `const vec4 ISLET${i} = vec4(${f(it.x)}, ${f(it.z)}, ${f(it.hx)}, ${f(it.hz)});`).join('\n')}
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
uniform vec3 uEyeShift;
out vec3 vPos;
out vec3 vNrm;
out vec4 vCol;
out vec4 vExt;
void main(){
  vec3 p = aPos;
  float sway = aExt.w;
  // a framing branch rides along with most of the eye's pointer orbit (sway is stored as -1 - sway),
  // so it parallaxes like a bough some tens of metres out and never swings its cut end into view
  if (sway < -0.5) { sway = -1.0 - sway; p += uEyeShift; }
  if (sway > 0.0) {
    float w = length(uWind);
    vec2 dir = w > 0.01 ? uWind / w : vec2(0.8, 0.6);
    float ph = dot(aPos.xz, vec2(0.13, 0.09)) + uTime * (1.1 + 0.08 * w);
    float gust = 0.55 + 0.45 * sin(dot(aPos.xz, vec2(0.021, 0.017)) - uTime * 0.37);
    float amp = sway * (0.04 + 0.022 * min(w, 12.0)) * gust;
    p.xz += dir * amp * (0.6 + 0.6 * sin(ph)) + vec2(-dir.y, dir.x) * amp * 0.35 * sin(ph * 1.7 + 2.1);
    p.y -= amp * 0.15 * (1.0 + sin(ph * 1.3));
  }
  vPos = p; vNrm = aNrm; vCol = aCol; vExt = vec4(aExt.xyz, sway);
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
// per-fixture variance of the night floodlights (fixture id along a side facing o), shared by
// the lit surfaces and the water's glints so both find the same fixtures
vec2 fixtureHash(float id, vec2 o){ return vec2(hash21(vec2(id, o.x * 3.0 + o.y * 7.0)), hash21(vec2(id + 17.0, o.x * 5.0 - o.y * 11.0))); }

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

export const FRAG_HEAD = TERRESTRIAL_SKY_HEADER + SCENE_UNIFORMS + TERRESTRIAL_SKY_HELPERS + LIGHT_GLSL;

// ---- solids -----------------------------------------------------------------

const SOLID_BODY = `
in vec3 vPos;
in vec3 vNrm;
in vec4 vCol;
in vec4 vExt;
out vec4 outColor;

bool onIslet(vec3 p){
  vec2 i0 = ISLET0.zw + 0.6 - abs(p.xz - ISLET0.xy), i1 = ISLET1.zw + 0.6 - abs(p.xz - ISLET1.xy);
  return max(min(i0.x, i0.y), min(i1.x, i1.y)) > 0.0;
}
vec3 masonry(vec2 uv, vec3 alb, vec3 p, out float groove){
  float row = floor(uv.y / 0.46), off = fract(row * 0.5) * 1.2;
  float col = floor((uv.x + off) / 1.25);
  vec2 f = vec2(fract((uv.x + off) / 1.25) * 1.25, fract(uv.y / 0.46) * 0.46);
  float edge = min(min(f.x, 1.25 - f.x), min(f.y, 0.46 - f.y));
  groove = ss(0.05, 0.0, edge);
  float tone = hash21(vec2(col, row)) - 0.5;
  return alb * (1.0 + 0.22 * tone) * (1.0 - 0.45 * groove) * (0.9 + 0.2 * vn(p.xz * 3.0 + p.y * 5.0));
}

// Night floodlights: a ring of fixtures (rectangle edge, height y, one every gap along each side,
// aligned to phase) aimed up and in. Lambert with a little wrap, a cone per fixture that widens
// with height (the scallop), and a falloff with distance. Corners blend the two sides.
// Each fixture (id along its side o) differs a little: it sits up to jit.x / 2 metres off its
// slot and its brightness and beam width vary by up to jit.y, so a row never reads as teeth.
float sideLight(vec3 N, vec2 o, float across, float lat, float id, float dy, vec3 cone, vec2 jit, bool spot){
  vec2 h = fixtureHash(id, o);
  lat -= (h.y - 0.5) * jit.x;
  // Pillar spots point to the fixture even on the side of a column. The waterline
  // wall wash stays broad and perpendicular to the masonry.
  vec2 delta = o * across - (spot ? abs(o.yx) * lat : vec2(0.0));
  vec3 L = vec3(delta.x, dy, delta.y);
  float len = length(L), w = (cone.x + cone.y * max(-dy, 0.0)) * (1.0 + jit.y * (fract(h.x * 7.31 + h.y * 3.17) - 0.5));
  return max((dot(N, L / len) + 0.25) / 1.25, 0.0) * mix(0.18, 1.0, ss(w, 0.3 * w, abs(lat))) * (1.0 + jit.y * (2.0 * h.x - 1.0)) / (1.0 + cone.z * len * len);
}
float ringLight(vec3 p, vec3 N, vec2 edge, float y, vec2 gap, vec2 phase, vec3 cone, vec2 jit, bool spot){
  vec2 a = abs(p.xz), c = (p.xz - phase) / gap, id = floor(c + 0.5), lat = (c - id) * gap;
  float lx = sideLight(N, vec2(sign(p.x), 0.0), edge.x - a.x, lat.y, id.y, y - p.y, cone, jit, spot);
  float lz = sideLight(N, vec2(0.0, sign(p.z)), edge.y - a.y, lat.x, id.x, y - p.y, cone, jit, spot);
  return mix(lz, lx, ss(-1.0, 1.0, (a.x - edge.x) - (a.y - edge.y)));
}

vec2 gUvFw; // screen-space footprint of the material uv, taken before any branch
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
    // rafters closer than a few pixels settle to their mean instead of beating into moire
    float rafter = mix(ss(0.10, 0.18, r) * ss(0.82, 0.74, r), 0.64, ss(0.2, 0.55, gUvFw.x / 0.36));
    vec3 board = mix(red * 0.8, ochre * 0.6, 0.3);
    vec3 raf = mix(green, blue, ss(0.4, 0.9, fract(uv.y / 1.6)));
    raf = mix(raf, white, ss(0.06, 0.0, abs(fract(uv.y / 1.6) - 0.15)) * 0.8 * ss(0.3, 0.1, gUvFw.y / 1.6));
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
  gUvFw = fwidth(uv);
  float ao = vExt.z, gloss = 0.0, shadowed = 1.0, emit = 0.0;
  bool roofy = mat == MAT_TILE || mat == MAT_PLASTER || mat == MAT_GABLE;
  vec3 K = uKeyDir;
  float snow = 0.0;
  if (mat == MAT_MASONRY) {
    float g;
    alb = masonry(uv, alb, p, g);
    // the islets' older stone: darker, greener and stained
    if (onIslet(p)) {
      // the islets' old granite: warm, weathered, streaked down from the coping, joints cut deep,
      // moss at the waterline and shade under the lawn's lip
      float wn = vn(p.xz * 0.6 + p.y * 1.7), streak = vn(vec2((p.x + p.z) * 3.1, p.y * 0.4));
      alb = vec3(0.30, 0.26, 0.21) * (0.78 + 0.32 * wn) * (0.9 + 0.2 * streak) * (1.0 - 0.3 * g) * (alb / max(dot(vCol.rgb, vec3(0.333)), 0.05));
      alb = mix(alb, vec3(0.13, 0.17, 0.08), ss(0.75, 0.05, p.y) * 0.75 * (0.6 + 0.4 * wn));
      ao *= mix(1.0, 0.7, ss(BANK - 0.35, BANK, p.y) * step(N.y, 0.5));
    }
    // a dark damp band where the stone meets the water
    alb *= mix(0.55, 1.0, ss(-0.1, 0.45, p.y));
  } else if (mat == MAT_STONE) {
    alb *= 0.92 + 0.16 * vn(p.xz * 2.0 + p.y * 3.1) - 0.05 * vn(p.xy * 9.0 + p.z * 7.0);
    // weathered tops near the lawn: grey-green lichen and moss in patches
    float moss = ss(0.55, 0.8, vn(p.xz * 0.9 + p.y)) * ss(0.5, 0.9, N.y) * ss(BANK + 0.9, BANK, p.y);
    alb = mix(alb, vec3(0.30, 0.34, 0.18), moss * 0.45);
    if (onIslet(p)) alb *= vec3(0.48, 0.43, 0.37) * (0.85 + 0.25 * vn(p.xz * 1.3));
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
    // convex cover-tile rows down the slope and the courses across it, faded out where a row
    // shrinks under a pixel so the distant roof does not shimmer into moire
    float r = fract(uv.x / 0.33);
    float rib = 1.0 - abs(2.0 * r - 1.0);
    float course = fract(uv.y / 0.36);
    float band = ss(0.6, 0.22, fwidth(uv.x / 0.33)), bandC = ss(0.6, 0.22, fwidth(uv.y / 0.36));
    vec3 T = normalize(cross(N, vec3(0.0, 1.0, 0.0)) + 1e-4);
    N = normalize(N + T * (2.0 * r - 1.0) * 0.55 * sign(rib - 0.5) * band);
    alb *= mix(0.94, 0.65 + 0.55 * ss(0.15, 0.7, rib), band) - 0.12 * mix(0.1, ss(0.85, 1.0, course), bandC);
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
    float n1 = vn(p.xz * 0.11), n2 = vn(p.xz * 0.9 + 3.0), n3 = vn(p.xz * 4.2);
    // broad patches of greener and drier, straw-coloured grass
    float straw = ss(0.35, 0.75, 0.7 * vn(p.xz * 0.045 + 7.0) + 0.3 * n2);
    vec3 summer = mix(vec3(0.15, 0.33, 0.07), vec3(0.24, 0.38, 0.09), straw), autumn = mix(vec3(0.24, 0.35, 0.10), vec3(0.50, 0.42, 0.17), straw);
    vec3 winter = mix(vec3(0.30, 0.28, 0.17), vec3(0.40, 0.33, 0.21), straw), spring = mix(vec3(0.24, 0.45, 0.10), vec3(0.32, 0.47, 0.12), straw);
    vec3 lawn = mix(mix(summer, spring, lSeason.w), autumn, lSeason.z);
    lawn = mix(lawn, winter, lSeason.x);
    lawn *= 0.76 + 0.30 * n1 + 0.16 * (n2 - 0.5) + 0.14 * (n3 - 0.5);
    // a raked-earth path around the pond rim, damp and darker next to the stone
    vec2 q = p.xz;
    float out1 = max(max(POND.x - q.x, q.x - POND.y), max(POND.z - q.y, q.y - POND.w));
    float path = ss(6.5, 5.5, out1 + 0.8 * (n2 - 0.5)) * step(0.0, out1);
    vec3 earth = vec3(0.62, 0.55, 0.43) * (0.9 + 0.2 * n3) * mix(0.72, 1.0, ss(0.1, 1.6, out1));
    // the lawn darkens toward the path edge and the islet copings
    lawn *= mix(0.78, 1.0, min(1.0, ss(6.0, 8.5, out1 + 0.8 * (n2 - 0.5)) + step(out1, 0.0)));
    vec2 e0 = ISLET0.zw - abs(q - ISLET0.xy), e1 = ISLET1.zw - abs(q - ISLET1.xy);
    float isl = max(min(e0.x, e0.y), min(e1.x, e1.y));
    lawn *= mix(1.0, mix(0.6, 1.0, ss(0.2, 2.2, isl)), step(0.0, isl));
    alb = mix(lawn, earth, path);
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
    dry = part > 1.5 ? mix(vec3(0.17, 0.11, 0.06), vec3(0.28, 0.18, 0.08), seed) : part > 0.5 ? vec3(0.22, 0.15, 0.09) : dry;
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
  // the sky is brighter toward the key light's side, most under a low sun and the moon, so the
  // faces of a pillar part even out of direct light
  vec2 kh = K.xz / max(length(K.xz), 1e-3);
  float side = dot(N.xz, kh), lowSky = max(lLow, uMisc.y);
  vec3 col = alb * (lKey * (0.05 + 1.25 * lit) * mix(1.0, ao, 0.5) + lSky * (0.40 + 0.30 * N.y) * (1.0 + (0.05 + 0.45 * lowSky) * side) * ao);
  col += alb * uGlow * 0.06 * lLow * max(side, 0.0) * (1.0 - lit) * ao * (1.0 - uMisc.y);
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
  // Low, warm sun. The pond and sunlit paving return light up into the eaves
  // and onto the feet of the shaded columns. Sky fill takes over higher up.
  vec2 ap = abs(p.xz);
  float depth = min(HALL.x - ap.x, HALL.y - ap.y);
  float gold = lLow * ss(0.60, 0.82, 1.0 - uGlow.b / max(uGlow.r, 0.001));
  if (gold > 0.0 && max(ap.x - ROOF.x, ap.y - ROOF.y) < 2.0) {
    float exposure = mix(1.0, 0.24, ss(0.0, 5.0, depth)) * ao;
    if (p.y < DECK) exposure *= ss(-5.5, -1.5, depth);
    float shade = (1.0 - lit) * ss(0.45, -0.45, side);
    float bounce = (0.25 + 0.50 * ss(DECK, 1.5, p.y)) * (1.0 - max(N.y, 0.0));
    bounce += max(-N.y, 0.0) * (1.3 + 0.4 * side) + 0.32 * ss(LOWER_TOP, DECK, p.y);
    col += alb * gold * exposure * (uGlow * 0.14 * bounce * (1.0 - lit)
                                  + uAmb * 0.25 * shade * (1.0 + N.y));
    // Grazing facets catch the key. The rounded tile ends also catch it
    // along the top lip of the fascia even where its flat normal faces down.
    float rim = ss(0.42, 0.0, abs(dot(N, V))) * ss(-0.15, 0.5, d) * shadowed;
    if (mat == MAT_DANCHEONG && uv.y < -0.5)
      rim += ss(-1.6, -1.0, uv.y) * (0.18 + 0.82 * ss(-0.95, 0.35, side));
    col += uGlow * gold * exposure * rim * (0.10 + 0.20 * alb);
  }
  // night: lanterns glow in the upper hall; floodlights on the islet aim up at the pillars,
  // lintels, bracket band and soffits, and a waterline row throws scallops up the islet wall
  float night = uMisc.y;
  if (night > 0.02 && max(ap.x - ROOF.x, ap.y - ROOF.y) < 1.0) {
    col += vec3(1.0, 0.62, 0.28) * emit * night * 0.55;
    // granite lit warm reads as warm stone, not cream
    vec3 la = (mat == MAT_STONE || mat == MAT_MASONRY ? 0.78 : 1.0) * alb;
    float up = 0.0;
    if (p.y > 1.4) {
      // one fixture per pillar: they stay on their pillars and vary only in strength and beam
      up = ringLight(p, N, HALL + 2.8, 2.0, BAY, -HALL, vec3(0.5, 0.5, 0.012), vec2(0.0, 0.22), true);
      // a hot spot at each pillar's foot; the inner rows stand behind the outer and get less
      float foot = exp(-0.6 * max(p.y - 2.0, 0.0));
      up *= (0.7 + 0.5 * foot) * mix(1.0, 0.3, ss(0.7, 4.5, depth));
      // The illuminated floor returns a little diffuse light to the shadow
      // faces of the granite pillars, fading towards the ceiling and interior.
      if (mat == MAT_STONE && depth > -0.6 && p.y < LOWER_TOP)
        up += (0.08 + 0.16 * foot) * ao * (1.0 - 0.65 * ss(0.0, 11.0, depth)) * max(1.0 - up, 0.0);
      // light bounced off the lit stone and the hall glows on the painted undersides of the eaves
      if (!roofy) up += 0.3 * ss(-0.25, -0.75, N.y) * ss(DECK - 1.0, EAVE - 1.0, p.y) * ao;
    }
    if (p.y < 4.0 && max(ap.x - ISLAND.x, ap.y - ISLAND.y) > -3.0)
      up += ringLight(p, N, ISLAND + 0.5, -0.15, vec2(3.6), vec2(0.0), vec3(0.2, 0.7, 0.15), vec2(0.7, 0.35), false);
    // the floodlights come on at dusk, well before the sky is dark
    col += la * vec3(1.0, 0.68, 0.38) * up * ss(0.02, 0.45, night) * 1.05;
  }
  col = air(col, V, dist);
  // the reflection keeps the height above the water in alpha: the water blurs taller things more
  outColor = uMirror > 0.5 ? vec4(encodeRefl(col), clamp(p.y / 40.0, 0.0, 1.0)) : finish(col);
}
`;

export const SOLID_FRAG = FRAG_HEAD + SOLID_BODY;

// ---- foliage ----------------------------------------------------------------

const LEAF_BODY = `
uniform float uSpring;
in vec3 vPos;
in vec3 vNrm;
in vec4 vCol;
in vec4 vExt;
out vec4 outColor;

// lit and shaded tone for a species in the current season; bare is 1 for a dormant crown
void leafTone(float sp, float seed, float tone, out vec3 lit, out vec3 dark, out float bare){
  float autumn = lSeason.z, winter = lSeason.x, spring = uSpring * (1.0 - winter);
  bare = 0.0;
  if (sp < 0.5) { // pine: warm olive to cool blue-green needles
    lit = mix(mix(vec3(0.23, 0.34, 0.08), vec3(0.14, 0.29, 0.16), tone), vec3(0.17, 0.27, 0.12), winter);
    dark = mix(vec3(0.045, 0.10, 0.045), vec3(0.025, 0.085, 0.075), tone);
    return;
  }
  if (sp < 1.5) { // willow
    lit = mix(mix(vec3(0.50, 0.70, 0.18), vec3(0.58, 0.89, 0.25), spring), vec3(0.60, 0.64, 0.20), autumn * 0.7) * (0.82 + 0.22 * tone);
    dark = mix(mix(vec3(0.10, 0.24, 0.05), vec3(0.22, 0.45, 0.09), spring), vec3(0.24, 0.27, 0.06), autumn * 0.7);
    bare = winter * 0.85;
    return;
  }
  if (sp > 6.5 && sp < 7.5) { // shrub: boxwood stays green, azalea reddens in autumn and drops in winter
    float az = step(0.55, seed);
    vec3 box = mix(vec3(0.15, 0.31, 0.09), vec3(0.20, 0.36, 0.13), tone);
    lit = mix(box, mix(vec3(0.82, 0.20, 0.09), vec3(0.94, 0.46, 0.12), tone), az * autumn);
    dark = mix(vec3(0.03, 0.09, 0.04), vec3(0.30, 0.05, 0.03), az * autumn);
    bare = az * winter;
    return;
  }
  if (sp > 7.5) { // grass tufts
    vec3 g = mix(vec3(0.28, 0.46, 0.11), vec3(0.42, 0.56, 0.14), spring);
    lit = mix(mix(g, vec3(0.70, 0.58, 0.25), autumn), vec3(0.60, 0.53, 0.37), winter) * (0.82 + 0.32 * fract(seed * 7.1));
    dark = lit * 0.42;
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
  vec3 gl = mix(vec3(0.34, 0.54, 0.12), vec3(0.47, 0.87, 0.18), spring) * mix(vec3(1.08, 1.02, 0.80), vec3(0.86, 0.98, 1.18), tone);
  vec3 gd = mix(vec3(0.06, 0.20, 0.07), vec3(0.16, 0.42, 0.09), spring);
  // A few rounded crowns along the bank share the cherries' short bloom.
  // Petals stay rose in shade, then give way to young leaves before summer.
  if (sp > 4.5 || (sp > 3.5 && seed < 0.16)) {
    float bloom = ss(0.55, 0.96, spring);
    gl = mix(gl, mix(vec3(1.0, 0.34, 0.51), vec3(1.0, 0.71, 0.83), tone), bloom);
    gd = mix(gd, vec3(0.69, 0.18, 0.30), bloom);
  }
  // each clump turns at its own pace: some keep a green-gold cast while others are in full colour
  float turn = sp > 5.5 ? autumn : autumn * ss(0.0, 0.7, 0.3 + 0.7 * fract(seed * 13.7 + tone * 0.61));
  vec3 turning = mix(gl, al, 0.5) * vec3(1.0, 1.06, 0.72);
  lit = mix(mix(gl, turning, autumn), al, turn) * mix(vec3(1.06, 0.96, 0.90), vec3(0.94, 1.03, 1.06), tone);
  dark = mix(gd, ad, max(turn, autumn * 0.5));
  bare = winter;
}

// A painted woodland band (kind 3): rows of crowns laid out along the band's arc length s, each
// with its own species, height and ragged top, shaded with a dome normal so the real sun lights
// it. Returns false above the canopy.
bool woodsCard(vec3 p, float s, float H, float ring, inout vec3 N, out float sp, out float seed, out float tone,
               out float t, out float ao, out vec3 nz){
  float yy = p.y - 1.3;
  // tall stands and lower stretches, and where pines or broadleaves dominate
  float stand = 0.62 + 0.38 * ss(0.25, 0.75, vn(vec2(s * 0.010 + ring * 7.0, ring * 3.0)));
  float pineShare = 0.25 + 0.55 * vn(vec2(s * 0.016 + 40.0, ring * 5.0));
  float best = -1e3, second = -1e3, bx = 0.0, btop = 1.0, bsp = 0.0, bseed = 0.0;
  for (int k = 0; k < 3; k++) {
    float fk = float(k), wk = (6.0 + 4.0 * fk) * (1.0 + 0.22 * ring);
    float u = s / wk + 0.37 * fk + ring * 3.1, cell = floor(u);
    float r = hash21(vec2(cell, ring * 13.0 + fk)), r2 = fract(r * 71.3), r3 = fract(r * 23.7);
    float fx = (fract(u) - 0.5) * 2.0 + (r2 - 0.5) * 0.5;
    float isPine = step(r3, pineShare);
    float hk = H * stand * (0.62 + 0.38 * r) * (0.82 + 0.14 * fk);
    float ax = abs(fx) * (1.0 + 0.25 * isPine);
    // pines spread flat, layered tops; broadleaves are rounded domes
    float prof = isPine > 0.5 ? pow(max(1.0 - pow(ax, 3.0), 0.0), 0.3) : sqrt(max(1.0 - ax * ax, 0.0));
    float top = hk * (0.55 + 0.45 * prof) + isPine * 0.9 * (vn(vec2(s * 0.7, fk)) - 0.5) * prof;
    float d = top - yy;
    if (d > best) { second = best; best = d; bx = fx; btop = top; bseed = r;
      bsp = isPine > 0.5 ? 0.0 : (r2 < 0.30 ? 4.0 : r2 < 0.52 ? 2.0 : r2 < 0.72 ? 3.0 : r2 < 0.86 ? 5.0 : 4.0); }
    else second = max(second, d);
  }
  // leaf clusters fray every crown top; finer fringe on the nearer bands
  float n1 = vn(vec2(s * 0.85, yy * 0.85) + ring * 5.0), n2 = vn(vec2(s * 2.1, yy * 2.1) + 3.0);
  float n3 = vn(vec2(s * 4.4, yy * 4.4) + 9.0);
  float fringe = 2.0 * (n1 - 0.5) + 0.9 * (n2 - 0.5) + (0.45 - 0.15 * ring) * (n3 - 0.5);
  if (best + fringe < 0.0) return false;
  sp = bsp; seed = bseed; tone = fract(bseed * 5.7 + 0.3 * n1);
  t = clamp(yy / max(btop, 1.0), 0.0, 1.0);
  // a dome around the crown: up at the top, sideways at its flanks, toward the pond in front
  vec3 Nin = N, T = normalize(cross(vec3(0.0, 1.0, 0.0), Nin));
  float fx = clamp(bx, -1.0, 1.0);
  N = normalize(T * fx * 0.9 + vec3(0.0, 1.0, 0.0) * (0.1 + 1.1 * t * t) + Nin * sqrt(max(1.0 - fx * fx, 0.05)) * (1.0 - 0.45 * t));
  nz = vec3(n1, n2, n3);
  // a shaded crease where one crown passes behind another, and a dark understory below
  ao = (1.0 - 0.45 * ss(1.6, 0.0, best - second)) * (0.45 + 0.55 * ss(0.0, 0.7, t));
  return true;
}

void main(){
  if (uMirror > 0.5 && vPos.y < -0.02) discard;
  lookSetup();
  vec3 p = vPos;
  vec3 V = p - uEye; float dist = length(V); V /= dist;
  vec3 N = normalize(vNrm);
  float sp = vCol.r, seed = vCol.g, kind = vCol.b, h = vExt.y, ao = vExt.z;
  bool card = kind > 2.5;
  float tone = kind < 0.5 ? vExt.x : 0.5;
  float n1, n2, n3;
  if (card) {
    vec3 nz;
    if (!woodsCard(p, vExt.x, vExt.y, vExt.z, N, sp, seed, tone, h, ao, nz)) discard;
    n1 = nz.x; n2 = nz.y; n3 = nz.z;
  } else {
    // clusters of leaves at two scales, fixed to the tree
    n1 = vn(p.xz * 1.7 + p.y * 1.3 + seed * 31.0); n2 = vn(p.zy * 4.3 + p.x * 2.1 + seed * 17.0);
    n3 = vn(p.xy * 6.3 + p.z * 5.1 + seed * 7.0);
  }
  vec3 lit, dark; float bare;
  leafTone(sp, seed, tone, lit, dark, bare);
  float leafy = 0.52 * n1 + 0.30 * n2 + 0.18 * n3;
  // near crowns fray at leaf scale too
  if (!card) leafy = mix(leafy, 0.75 * leafy + 0.25 * vn(p.yz * 13.0 + p.x * 11.0 + seed * 3.0), ss(70.0, 20.0, dist));
  float facing = abs(dot(N, V));
  float tufts = 0.5, nearP = 0.0;
  if (!card && kind < 0.5 && sp < 0.5) {
    // pine pads fray into needle tufts with sky holes; nearer pads fray finer
    nearP = ss(90.0, 25.0, dist);
    tufts = vn(p.xz * 5.2 + p.y * 2.7 + seed * 13.0);
    float bristle = vn(p.xz * 17.0 + p.y * 11.0 + seed * 5.0);
    leafy = mix(leafy, 0.4 * leafy + 0.35 * tufts + 0.25 * bristle, nearP);
    if (leafy < (1.0 - facing) * mix(1.8, 2.2, nearP) - mix(0.36, 0.45, nearP) + 0.55 * bare || n2 < 0.18 + 0.12 * nearP) discard;
  } else if (card) {
    // a dormant broadleaf stand thins to a grey-brown twig haze
    if (leafy < 0.62 * bare) discard;
  } else if (kind < 0.5) {
    // ragged crowns: the rim breaks up into clusters, a dormant crown keeps only its twigs
    float cut = (1.0 - facing) * 1.55 - 0.28 + 0.55 * bare;
    if (leafy < cut) discard;
  } else if (kind < 1.5) {
    // willow strands: a leafy fringe that thins toward the tip
    float edge = abs(vExt.x);
    float fr = 0.55 + 0.45 * vn(vec2(p.y * 9.0, seed * 40.0 + vExt.x));
    if (edge > fr * (1.0 - 0.3 * (1.0 - h)) || leafy < 0.25 + 0.5 * bare) discard;
  } else {
    if (bare > 0.5) discard;
  }
  // the far inside of a clump, seen through a gap in its near side, stays in shade
  float inner = kind < 0.5 && dot(N, V) > 0.0 ? 1.0 : 0.0;
  if (dot(N, V) > 0.0 && kind > 0.5 && !card) N = -N;
  // leaf clusters turn their own way: a mottled light inside each clump
  if (kind < 0.5 || card) N = normalize(N + (card ? 0.75 : 0.9) * (vec3(n1, n2, n3) - 0.5));
  vec3 K = uKeyDir;
  float wrap = dot(N, K) * 0.75 + 0.25 + 0.45 * (leafy - 0.5);
  float L = ss(0.0, 0.62, wrap) * (0.55 + 0.45 * h) * (1.0 - 0.7 * inner);
  if (sp < 0.5 && !card) L *= mix(0.35, 1.0, ss(-0.5, 0.6, normalize(vNrm).y)); // dark pad undersides
  float sh = hallShadow(p, K);
  vec3 alb = mix(dark, lit, ss(0.05, 0.95, L * 0.85 + 0.25 * n2));
  alb = mix(alb, vec3(0.30, 0.25, 0.20), bare * 0.7);
  alb *= (1.0 - 0.2 * uWeatherEnv.x) * mix(1.0, 0.8 + 0.4 * tufts, nearP);
  vec3 col = alb * (lKey * (0.10 + 1.15 * L * sh) * mix(1.0, ao, 0.6) + lSky * (0.30 + 0.35 * h) * ao * (1.0 - 0.4 * inner));
  // lit rims where a clump's edge turns toward the sun
  float rim = pow(1.0 - facing, 2.5) * ss(-0.1, 0.6, dot(N, K)) * (1.0 - inner) * (kind < 0.5 || card ? 1.0 : 0.0);
  col += lit * lKey * 0.5 * rim * sh;
  // sun shining through the leaves when the crown stands against it
  float back = pow(max(dot(V, K), 0.0), 4.0);
  col += lit * lKey * back * (0.7 + 0.6 * leafy) * (sp < 0.5 ? 0.25 : 1.0) * sh;
  // Thin petals on the framing spray transmit light through their undersides.
  if (sp > 5.5 && sp < 6.5) {
    float through = ss(0.55, 0.96, uSpring) * (1.0 - L) * (0.35 + 0.65 * n2);
    col += vec3(1.0, 0.52, 0.72) * through * (0.8 * lSky + 0.5 * lKey * sh);
  }
  col += alb * uGlow * 0.10 * lLow * L;
  float snow = lSeason.y * ss(0.15, 0.7, N.y) * (sp < 0.5 ? 0.9 : 0.5) * ss(0.25, 0.6, leafy);
  col = mix(col, vec3(0.86, 0.89, 0.95) * (lKey * (0.1 + L) + lSky * 0.95), snow);
  col = air(col, V, dist);
  // the reflection keeps the height above the water in alpha: the water blurs taller things more
  outColor = uMirror > 0.5 ? vec4(encodeRefl(col), clamp(p.y / 40.0, 0.0, 1.0)) : finish(col);
}
`;

export const LEAF_FRAG = FRAG_HEAD + LEAF_BODY;
