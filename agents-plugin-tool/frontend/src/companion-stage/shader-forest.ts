import { TERRESTRIAL_SKY_HEADER, TERRESTRIAL_SKY_HELPERS, STAGE_WEATHER_UNIFORMS } from "./sky-adapter.ts";
import { GL3_COMMON_HEADER, GL3_FRAG_HELPERS } from "./shader-common.ts";
import { FOREST_CAMERA, FOREST_STANDS, FOREST_TRAIL } from "./geometry-forest.ts";

const f = (n: number) => { const s = String(n); return /[.e]/.test(s) ? s : s + ".0"; };

// The forest floor is a shallow bowl, closed-form along each view azimuth th = x / z:
//   y(z) = (bank(th) + BOWL z) z
// so a pixel finds its ground with one square root instead of a raymarch, and trunks,
// ferns and rocks are rooted in exactly the surface the terrain pass draws.
export const FOREST_TERR_GLSL = `
const float ZNEAR = ${f(FOREST_CAMERA.near)};
const float ZFAR = ${f(FOREST_CAMERA.far)};
const float BOWL = 0.0006;
float forestEye(float elev){ return ${f(FOREST_CAMERA.eye)} + ${f(FOREST_CAMERA.climb)} * elev; }
float forestTilt(float elev){ return ${f(FOREST_CAMERA.tilt)} + ${f(FOREST_CAMERA.pitch)} * elev; }
vec3 forestCam(float elev){ return vec3(0.0, forestEye(elev), 0.0); }
float bank(float th){ return -0.012 + 0.085 * th * th / (1.0 + 0.6 * th * th) + 0.011 * sin(5.3 * th + 0.6) + 0.006 * sin(11.0 * th + 2.0); }
float forestH(vec2 p){ float z = max(p.y, 0.05); return (bank(p.x / z) + BOWL * z) * z; }
float trailTh(float z){ return ${f(FOREST_TRAIL.lean)} + ${f(FOREST_TRAIL.swing)} * sin(${f(FOREST_TRAIL.turns)} * log(z) + ${f(FOREST_TRAIL.phase)}); }
`;

// One slow breeze, a function of place and uTime alone: when the stage holds its
// clock still, every bough, frond and patch of light holds still with it.
export const FOREST_WIND_GLSL = `
const vec2 WIND = vec2(0.86, -0.51);
float breezeAt(vec2 p){
  float along = dot(p, WIND), across = p.x * 0.51 + p.y * 0.86;
  return 0.5 + 0.32 * sin(along * 0.21 - uTime * 0.83 + 1.1 * sin(across * 0.13)) + 0.18 * sin(along * 0.47 - uTime * 1.37 + across * 0.19);
}
`;

const PALETTE = { pKey: "vec3", pSky: "vec3", pMist: "vec3", pGlow: "vec3", pMoss: "vec3", pLeaf: "vec3", pSun: "vec4", pAir: "vec4" };
const palette = (qualifier: string) => Object.entries(PALETTE).map(([name, type]) => `${qualifier}${type} ${name};\n`).join("");

// Season and light colours depend on uniforms only: vertices resolve them, fragments read them flat.
export const FOREST_PALETTE_GLSL = `
// pSun: xy where the light stands in tangent units, z shaft strength, w low raking sun
// pAir: x mist per metre, y snow, z wetness, w dull light
void forestPalette(){
  const vec3 LUMA = vec3(0.30, 0.59, 0.11);
  float tint = uSeasonTint.r / max(uSeasonTint.g, 0.01), night = uMisc.y, dull = uAtmosphereExt.y;
  float cold = ss(0.1, 0.6, uWeatherEnv.y);
  float fall = ss(1.05, 1.36, tint) * (1.0 - cold), fresh = ss(1.04, 0.86, tint) * (1.0 - cold);
  float low = 1.0 - ss(0.14, 0.50, uKeyDir.y), lum = dot(uAmb, LUMA);
  pKey = mix(uKeyCol, vec3(dot(uKeyCol, LUMA)), 0.15) * mix(0.34, 1.15, night);
  pSky = lum * mix(mix(vec3(0.62, 1.04, 0.92), vec3(0.72, 0.98, 1.02), dull), vec3(0.44, 0.96, 1.30), night) * (1.0 + 0.25 * dull + 0.9 * night);
  pMist = mix(lum * mix(vec3(0.42, 0.90, 0.84), vec3(0.62, 0.98, 1.00), dull), uStageFog.rgb, mix(0.20 + 0.12 * low, 0.35, night)) * (1.0 + 0.10 * dull + 0.35 * night + 0.35 * uWeatherEnv.x * dull);
  pGlow = mix(pKey * mix(vec3(0.62, 0.70, 0.56), vec3(0.62, 0.62, 0.62), low), uStageFog.rgb * 1.05, dull);
  pMoss = mix(mix(vec3(0.128, 0.200, 0.046), vec3(0.138, 0.245, 0.050), fresh), vec3(0.190, 0.190, 0.045), fall);
  pLeaf = mix(mix(vec3(0.070, 0.190, 0.070), vec3(0.090, 0.250, 0.070), fresh), vec3(0.120, 0.165, 0.055), fall);
  float wet = 1.0 - 0.24 * uWeatherEnv.x;
  pMoss = mix(pMoss, dot(pMoss, LUMA) * vec3(0.80, 1.08, 0.72), 0.45 * max(dull, cold));
  pMoss *= wet; pLeaf *= wet;
  float ahead = max(uKeyDir.z, 0.25);
  pSun = vec4(uKeyDir.xy / ahead, (1.0 - 0.80 * dull) * (1.0 - 0.45 * night), low);
  pAir = vec4(0.021 + 0.006 * low + 0.011 * dull + 0.022 * uWeatherEnv.x * dull + 0.030 * max(uAtmosphereExt.x, 0.0) + 0.010 * uMisc.w * (1.0 - dull) + 0.006 * night, uWeatherEnv.y, uWeatherEnv.x, dull);
}
`;

// Light and mist shared by every pass, so whatever recedes sinks into the same air.
export const FOREST_AIR_GLSL = `
// colour of deep mist along a view direction s = rd.xy / rd.z: dusky between the
// trunks, luminous where the trail opens into the glade and around the light
vec3 mistAt(vec2 s){
  vec2 v = s - vec2(0.02, 0.24), d = s - pSun.xy;
  float glade = exp(-dot(v * v, vec2(7.0, 5.0))), light = exp(-1.25 * dot(d, d));
  return pMist * (0.50 + 0.42 * ss(-0.05, 0.75, s.y)) + pGlow * (0.34 * glade + 0.42 * light);
}
// share of mist in front of a point z away and h above the floor: it pools low
float mistBy(float z, float h){ return 1.0 - exp(-max(z - 3.0, 0.0) * pAir.x * (1.0 + 0.7 * exp(-0.35 * max(h, 0.0)))); }
// Komorebi: gaps in the canopy projected along the light, so one patch of sun
// falls across floor, roots and ferns alike and rocks gently with the crowns.
float dapple(vec3 p){
  vec2 q = p.xz - uKeyDir.xz / max(uKeyDir.y, 0.42) * p.y + 0.16 * vec2(sin(uTime * 0.47 + p.z * 0.2), cos(uTime * 0.39 + p.x * 0.2));
  float n = 0.62 * vn(q * 0.52 + 3.7) + 0.38 * vn(q * 1.45 + 11.0);
  return mix(ss(0.47, 0.66, n), 0.42, 0.85 * pAir.w);
}
vec3 flashLight(){ return vec3(0.20, 0.26, 0.38) * uWeatherEnv.w; }
`;

const VERTEX_HEADER = GL3_COMMON_HEADER + STAGE_WEATHER_UNIFORMS + palette("flat out ") + FOREST_TERR_GLSL + FOREST_WIND_GLSL + FOREST_PALETTE_GLSL;
const FRAGMENT_HEADER = GL3_COMMON_HEADER + STAGE_WEATHER_UNIFORMS + GL3_FRAG_HELPERS + palette("flat in ") + FOREST_AIR_GLSL;

export const FOREST_BASE_VERT = VERTEX_HEADER + `
layout(location = 0) in vec2 aPos;
flat out vec4 pView; // eye height, tilt, one pixel in tangent units
void main(){
  forestPalette();
  pView = vec4(forestEye(uWin.w), forestTilt(uWin.w), 1.0 / (F * uWin.y * uDpr), 0.0);
  gl_Position = vec4(aPos, 0.99999, 1.0);
}
`;

const FOREST_FLOOR_GLSL = `
// value noise whose cells follow the pixel footprint, blended between octaves
float grain(vec2 p, float cell){
  float lod = log2(cell), o = floor(lod);
  vec2 q = p * exp2(-o);
  return mix(vn(q), vn(q * 0.5), lod - o);
}

vec3 floorAt(vec2 s, float z, float px, float eye){
  float th = s.x;
  vec2 p = vec2(th * z, z), lit = normalize(uKeyDir.xz + vec2(1e-4)) * 0.30;
  // features shrink with the logarithm of the distance, so none turns to dust at the far end
  vec2 at = vec2(th, 0.36 * log(z));
  float foot = z * z * px / eye; // metres of floor under one pixel, front to back
  float near = ss(1.1, 0.25, foot);
  float hump = vn(p * vec2(1.05, 0.80)), relief = hump - vn(p * vec2(1.05, 0.80) + lit);
  float tuft = grain(at, 2.2 * px), clump = grain(at * vec2(1.0, 1.3) + 3.0, 7.0 * px);
  float broad = vn(at * vec2(8.0, 13.0) + 5.0);
  // needle trail: soft worn edges, moss creeping in from both sides
  float d = p.x - z * trailTh(z), half_ = 0.50 + 0.012 * z;
  float trail = ss(0.32, -0.30, abs(d) - half_ + 0.55 * (hump - 0.5) + 0.40 * (clump - 0.5));
  float L = 0.34 + 1.15 * relief * near + 0.42 * (clump - 0.5) + 0.60 * (tuft - 0.5) + 0.35 * (broad - 0.5);
  vec3 moss = mix(pMoss * vec3(0.34, 0.42, 0.55), pMoss * vec3(1.45, 1.30, 1.0), clamp(L, 0.0, 1.0));
  moss = mix(moss, pLeaf * (0.45 + 1.0 * tuft), 0.70 * ss(0.50, 0.72, broad) * (1.0 - trail)); // low ferns and sorrel
  vec3 needles = mix(vec3(0.085, 0.055, 0.032), vec3(0.250, 0.158, 0.085), 0.55 * tuft + 0.45 * clump) * (1.0 - 0.32 * pAir.z);
  vec3 alb = mix(moss, needles, 0.90 * trail);
  // snow rests in the hollows and along the open trail, and thins out under the boughs
  float lie = 0.55 * (1.0 - hump) + 0.35 * broad + 0.22 * trail + 0.25 * (clump - 0.5);
  float snow = ss(0.0, 0.26, lie - 1.02 + 0.80 * pAir.y) * ss(0.2, 0.6, pAir.y);
  alb = mix(alb, vec3(0.74, 0.80, 0.88), 0.92 * snow);
  float sun = dapple(vec3(p.x, 0.0, p.y));
  float slope = clamp(0.62 + 1.7 * relief * near, 0.10, 1.3);
  vec3 col = alb * (pKey * sun * slope * (0.72 + 0.35 * uKeyDir.y) + pSky * (0.50 + 0.40 * clamp(L + 0.5 * snow, 0.0, 1.0)));
  // rain leaves the trail glistening with the pale light behind the trees
  col += mistAt(vec2(s.x, 0.25)) * pAir.z * (0.10 + 0.34 * trail) * ss(0.40, 0.75, 0.6 * clump + 0.4 * (1.0 - hump)) * ss(-0.5, -0.05, s.y);
  return col;
}

`;

// The near floor is a small curved mesh fitted to the view, so trunks in front of it
// cost it nothing; its colour comes from the same closed form as the far floor.
export const FOREST_FLOOR_VERT = VERTEX_HEADER + `
layout(location = 0) in vec2 aPos;       // x: across the view (-1..1), y: near to far (0..1)
out vec3 vRel;
void main(){
  forestPalette();
  float z = 0.9 * exp(aPos.y * ${f(Math.log(FOREST_CAMERA.floor / 0.9))}), th = aPos.x * 0.52 * uWin.x / (uWin.y * F);
  vec3 p = vec3(th * z, forestH(vec2(th * z, z)), z), ro = forestCam(uWin.w);
  vRel = p - ro;
  gl_Position = projectWin(p, ro, forestTilt(uWin.w), ZNEAR, ZFAR);
}
`;
export const FOREST_FLOOR_FRAG = FRAGMENT_HEADER + FOREST_TERR_GLSL + FOREST_FLOOR_GLSL + `
in vec3 vRel;
out vec4 outColor;
void main(){
  vec2 s = vRel.xy / vRel.z;
  vec3 col = floorAt(s, vRel.z, 1.0 / (F * uWin.y * uDpr), forestEye(uWin.w));
  outColor = finish(mix(col, mistAt(s), mistBy(vRel.z, 0.0)) + flashLight());
}
`;

// Everything past the near floor: old stands receding layer after layer into the mist.
export const FOREST_BASE_FRAG = TERRESTRIAL_SKY_HEADER + TERRESTRIAL_SKY_HELPERS + palette("flat in ") + FOREST_TERR_GLSL + FOREST_AIR_GLSL + FOREST_FLOOR_GLSL + `
flat in vec4 pView;
out vec4 outColor;
const vec2 STAND[${FOREST_STANDS.length}] = vec2[${FOREST_STANDS.length}](${FOREST_STANDS.map(s => `vec2(${s.map(f).join(", ")})`).join(", ")});
float edge(float d, float px){ return clamp(d / px + 0.5, 0.0, 1.0); }
// One stand of old conifers: X across it, h above its floor, px metres per pixel.
// Returns how much of the pixel it hides and how much sky light that part catches.
vec2 stand(float X, float h, float gap, float seed, float px){
  vec2 r = vec2(0.0);
  float at = floor(X / gap - 0.5), fine = ss(0.34, 0.09, px);
  for (int k = 0; k < 2; k++) {
    float n = at + float(k), a = hash21(vec2(n + 0.5, seed)), b = fract(a * 57.31), c = fract(a * 23.71);
    float tall = 30.0 + 20.0 * b, t = h / tall;
    float x = X - (n + 0.75 + 0.5 * a) * gap - 0.10 * t * t * sin(uTime * 0.6 + a * 30.0), ax = abs(x);
    float girth = (0.28 + 0.36 * c) * (1.0 - 0.72 * t) * (1.0 + 0.9 * exp(-1.2 * h));
    float trunk = edge(girth - ax, px);
    // boughs hang in shelves: each droops outward, ends round and has its own reach
    float half1 = x < 0.0 ? 0.5 : 0.0, tier = (h + 0.42 * ax + 0.09 * ax * ax) / 1.9 + 7.0 * c + half1 + 0.16 * fine * abs(2.0 * fract(1.7 * ax + 0.4 * h + a) - 1.0), row = floor(tier), up = tier - row;
    float reach = fract(sin(row * 12.7 + a * 91.0 + 6.2 * half1) * 437.5);
    float crown = ss(0.12 + 0.16 * c, 0.34 + 0.10 * c, t) * (1.0 - 0.55 * ss(0.55, 1.05, t));
    float half_ = gap * 0.70 * crown * (0.30 + 0.70 * reach) * ss(-0.16, 0.30, up) * (1.0 - 0.72 * up);
    half_ *= 1.0 + fine * (0.09 * sin(6.1 * h + 40.0 * a) + 0.07 * sin(14.3 * h + 9.0 * ax));
    float leaf = edge(half_ - ax, max(px, 0.24 * half_));
    r = mix(r, vec2(1.0, 0.10 + 0.26 * ss(-1.0, 1.0, x / girth)), trunk);
    r = mix(r, vec2(1.0, 0.24 + 0.70 * ss(0.0, 1.0, up) * (0.5 + 0.5 * min(ax / max(half_, 0.1), 1.0))), leaf);
  }
  return r;
}

void main(){
  vec2 q = viewQ();
  vec3 rd = viewRay(q, pView.y);
  vec2 s = rd.xy / rd.z;
  float px = pView.z, eye = pView.x, m = s.y - bank(s.x);
  float z = 2.0 * eye / (sqrt(m * m + 4.0 * BOWL * eye) - m);
  vec3 air = mistAt(s), col = vec3(0.0);
  float through = 1.0;
  // nearest first; stands hidden behind nearer ones cost nothing
  for (int j = 0; j < ${FOREST_STANDS.length}; j++) {
    float Z = STAND[j].x;
    if (Z > z || through < 0.02) break;
    float h = eye + s.y * Z - forestH(vec2(s.x * Z, Z));
    vec2 tree = stand(s.x * Z + 3.7 * float(j), h, STAND[j].y, 3.0 + 11.0 * float(j), px * Z);
    vec3 body = pLeaf * pSky * (0.25 + 0.95 * tree.y) + pGlow * pLeaf * 0.6 * tree.y;
    col += through * tree.x * mix(body, air, mistBy(Z, h));
    through *= 1.0 - tree.x;
  }
  if (through > 0.02) {
    // the open sky survives only as a pale veil high between the crowns
    float veil = ss(0.34, 1.15, s.y) * (0.40 - 0.22 * pAir.w);
    vec3 back = veil > 0.0 ? mix(air, sampleStageSkyLinear(rd), veil) : air;
    if (z < 150.0) back = mix(mix(floorAt(s, z, px, eye), air, mistBy(z, 0.0)), back, ss(60.0, 150.0, z));
    col += through * back;
  }
  outColor = finish(col + flashLight());
}
`;

// Fluted trunks with mossy root flares, and boulders, from one lathe turned to the camera.
export const FOREST_TRUNK_VERT = VERTEX_HEADER + `
layout(location = 0) in vec3 aVert;      // x: around the trunk (-1..1), y: root to top (0..1)
layout(location = 1) in vec4 aInst;      // x: worldX, y: worldZ, z: height, w: radius
layout(location = 2) in vec4 aVar;       // x: seed, y: lean, z: boulder, w: moss
out vec3 vPos;
out vec3 vNormal;
out vec4 vBark;                          // around (m), height above the floor (m), seed, moss
flat out float vRock;
// A boulder is a ball cut by leaning planes, |x|^8 + sum (x.m)^8 = 1: ridges, faces and normals are all
// closed-form. No plane comes near level, so no boulder ends in a table top.
vec3 boulder(vec3 d, float seed, out vec3 n){
  float sum = 1.0;
  n = d;
  for (int i = 0; i < 7; i++) {
    float a = hash21(vec2(float(i) + 0.5, 61.0 * seed)), b = fract(a * 57.31), az = 2.4 * float(i) + 1.6 * a, up = mix(-0.10, 0.88, b);
    vec3 m = vec3(cos(az) * cos(up), sin(up), sin(az) * cos(up)) / mix(0.54, 0.82, fract(a * 23.71));
    float t = max(dot(d, m), 0.0), t2 = t * t, t4 = t2 * t2;
    sum += t4 * t4;
    n += t4 * t2 * t * m;
  }
  return d * pow(sum, -0.125);
}
void main(){
  forestPalette();
  vec2 face = -normalize(aInst.xy), side = vec2(face.y, -face.x);
  float rock = aVar.z, tall = min(aInst.z, 1.35 * length(aInst.xy) + 4.5);
  float phi = aVert.x * mix(1.80, 3.1416, rock), w = phi + 40.0 * aVar.x, R = aInst.w;
  float h = aVert.y * aVert.y * mix(tall, aInst.z, rock);
  // buttressed roots spread into the floor and die away into shallow flutes
  float lobe = 0.5 + 0.5 * sin(5.0 * w), fine = sin(9.0 * w + 30.0 * aVar.x);
  float foot = exp(-h / (0.62 * R + 0.15)), root = 0.22 + 0.95 * lobe * lobe;
  float r = R * (1.0 - 0.7 * h / aInst.z + foot * root + 0.055 * (2.0 * lobe - 1.0) + 0.025 * fine);
  float dr = R * (foot * 0.95 * 2.0 * lobe * 2.5 * cos(5.0 * w) + 0.275 * cos(5.0 * w) + 0.225 * cos(9.0 * w + 30.0 * aVar.x));
  float dh = -R * foot * root / (0.62 * R + 0.15) - 0.7 * R / aInst.z;
  vec2 out_ = face * cos(phi) + side * sin(phi), tang = -face * sin(phi) + side * cos(phi);
  vec2 xz = aInst.xy + out_ * r;
  vec3 n = vec3(out_ - tang * dr / max(r, 0.05), -dh).xzy;
  if (rock > 0.5) {
    float up = 1.5708 * aVert.y, H = aInst.z;
    vec3 p = boulder(vec3(out_.x * cos(up), sin(up), out_.y * cos(up)), aVar.x, n);
    // each is longer one way and leans; its moss runs out over the floor, so it never ends in a hard line
    vec2 span = R * vec2(1.28 - 0.40 * aVar.x, 0.88 + 0.40 * aVar.x), lean = 0.34 * R * vec2(cos(40.0 * aVar.x), sin(40.0 * aVar.x));
    float skirt = exp(-p.y / 0.16);
    h = p.y * H;
    xz = aInst.xy + p.xz * span * (1.18 - 0.34 * p.y + 0.24 * skirt) + lean * p.y;
    n.xz /= span;
    n = normalize(vec3(n.x, (n.y - dot(lean, n.xz)) / H, n.z));
    n.y += 0.9 * skirt;
  }
  float t = h / aInst.z;
  xz += WIND * (0.10 * t * t * aInst.z * 0.05 * breezeAt(aInst.xy)) * (1.0 - rock);
  xz.x += aVar.y * t * t;
  vPos = vec3(xz.x, mix(forestH(xz), forestH(aInst.xy), ss(0.0, 2.0, h)) - mix(0.10, 0.03 + 0.05 * aInst.z, rock) + h, xz.y);
  vNormal = normalize(n);
  vBark = vec4(mix(w * R, xz.x + 0.7 * xz.y, rock), h, aVar.x, aVar.w);
  vRock = rock;
  gl_Position = projectWin(vPos, forestCam(uWin.w), forestTilt(uWin.w), ZNEAR, ZFAR);
}
`;

export const FOREST_TRUNK_FRAG = FRAGMENT_HEADER + `
in vec3 vPos;
in vec3 vNormal;
in vec4 vBark;
flat in float vRock;
out vec4 outColor;
void main(){
  vec3 rel = vPos - vec3(0.0, ${f(FOREST_CAMERA.eye)} + ${f(FOREST_CAMERA.climb)} * uWin.w, 0.0);
  float z = rel.z, px = z / (F * uWin.y * uDpr), h = vBark.y;
  vec2 s = rel.xy / z;
  vec3 n = normalize(vNormal), rd = normalize(rel);
  // fibrous bark: long strips that lean, split and rejoin; relief fades before it could shimmer
  vec2 b = vec2(vBark.x, h) + 13.0 * vBark.z;
  float warp = vn(b * vec2(2.3, 0.55));
  float strip = vn(vec2(b.x * 8.5 + 2.6 * warp, b.y * 0.62)), fibre = vn(vec2(b.x * 24.0 + 5.0 * warp, b.y * 1.9));
  float coarse = ss(0.085, 0.030, px), fineK = ss(0.030, 0.010, px);
  float groove = mix(0.55, ss(0.16, 0.62, abs(2.0 * strip - 1.0)), coarse), thread = mix(0.5, fibre, fineK);
  float bark = groove * (0.70 + 0.60 * thread);
  vec3 alb = mix(vec3(0.072, 0.053, 0.042), mix(vec3(0.245, 0.176, 0.128), vec3(0.212, 0.200, 0.176), warp), bark);
  // moss climbs from the roots, thickest in the flutes and on the weather side
  float patchy = vn(b * vec2(0.9, 0.42) + 21.0);
  float creep = vBark.w * (1.20 * exp(-0.50 * h) + 0.16) + 0.55 * (patchy - 0.45) + 0.25 * (warp - 0.5) + 0.24 * (1.0 - groove) + 0.30 * n.y + 0.14 * n.x;
  float moss = ss(0.34, 0.72, creep);
  float cushion = fineK > 0.0 ? mix(0.55, 0.55 * vn(ROT * b * 4.3) + 0.45 * vn(ROT * ROT * b * 3.7 + 5.0), fineK) : 0.55;
  float snow = ss(0.25, 0.70, n.y + 0.35 * (cushion - 0.5) - 0.28 + 0.35 * pAir.y);
  vec3 green = pMoss * (0.34 + 0.92 * cushion) * (0.72 + 0.40 * groove);
  if (vRock > 0.5) {
    // weathered stone: lumps bend the faces, clefts split them, moss fills both and leaves the steep sides bare
    vec2 c = vec2(b.x, 1.5 * b.y + 0.5 * vPos.z);
    float lump = vn(c * 3.1), rift = abs(2.0 * vn(ROT * c * vec2(1.5, 2.1) + 1.3 * warp) - 1.0);
    patchy = 0.4 * patchy + 0.6 * vn(c * 2.3 + 21.0);
    float whole = mix(0.80, ss(-0.02 - 5.0 * px, 0.24 + 9.0 * px, rift), coarse), frost = ss(0.1, 0.6, pAir.y);
    n = normalize(n + 1.5 * coarse * vec3(lump - vn(c * 3.1 + vec2(0.45, 0.0)), 0.6 * (lump - vn(c * 3.1 + vec2(0.0, 0.45))), 0.0));
    alb = mix(vec3(0.070, 0.078, 0.080), vec3(0.200, 0.205, 0.190), 0.55 * lump + 0.45 * thread) * mix(0.50, 1.0, whole) * (1.0 - 0.22 * frost);
    groove = lump;
    moss = ss(0.36, 0.74, n.y + 0.75 * (patchy - 0.5) + 0.35 * (lump - 0.5) + 0.30 * (1.0 - whole) + 0.35 * exp(-5.0 * max(h, 0.0)));
    green = mix(pMoss, vec3(0.045, 0.135, 0.050), 0.6 * frost) * (0.40 + 0.95 * cushion) * mix(0.62, 1.0, whole);
    // snow holds only on the crowns and ledges, in patches that end in the clefts
    snow = 0.94 * ss(0.62, 1.02, n.y + 0.85 * (patchy - 0.5) + 0.30 * (cushion - 0.5) + 0.25 * (whole - 0.8) + 0.12 * (pAir.y - 0.5));
  }
  alb = mix(alb, green, 0.90 * moss);
  alb *= 1.0 - 0.30 * pAir.z * (1.0 - moss);
  snow *= ss(0.3, 0.7, pAir.y);
  alb = mix(alb, vec3(0.74, 0.80, 0.88), 0.9 * snow);
  float side = dot(n, uKeyDir), sun = dapple(vPos) * mix(1.0, 0.75, ss(2.0, 14.0, h));
  float relief = 0.78 + 0.42 * groove * (1.0 - moss);
  float ao = mix(0.48, 1.0, ss(-0.1, 1.4, h)) * (0.66 + 0.34 * max(-dot(n, rd), 0.0));
  vec3 col = alb * (pKey * ss(-0.10, 0.85, side) * sun * relief * 1.35 + (pSky * (0.66 + 0.30 * n.y + 0.20 * n.x) + pMoss * pKey * 0.9 * exp(-0.6 * max(h, 0.0))) * ao * relief);
  // the bright glade lights whichever flank is turned toward it
  col += alb * pMist * 1.5 * ao * relief * max(n.x * -sign(rel.x) * 0.9 + 0.15 * n.y, 0.0) * ss(0.1, 1.2, abs(rel.x));
  // mist light wraps around the silhouette; rain leaves a cold sheen on it
  float rim = 1.0 - max(-dot(n, rd), 0.0);
  rim *= rim * rim;
  vec3 air = mistAt(s);
  col += air * rim * (0.16 + 0.50 * pAir.z * (0.4 + 0.6 * thread));
  outColor = finish(mix(col, air, mistBy(z, h)) + flashLight());
}
`;

// Boughs and fern fronds are the same bent spray, blended back to front in one draw.
export const FOREST_FROND_VERT = VERTEX_HEADER + FOREST_AIR_GLSL + `
layout(location = 0) in vec2 aVert;      // x: across the rib (-1..1), y: along it (0..1)
layout(location = 1) in vec4 aRoot;      // x: worldX, y: height above the floor, z: worldZ, w: length
layout(location = 2) in vec4 aShape;     // x: yaw, y: rise, z: droop, w: seed
layout(location = 3) in vec4 aLook;      // x: fern, y: half width / length, z: open sky, w: tree phase
out vec2 vUv;                            // along, across
flat out vec2 vKind;                     // seed, fern: hashed per twig, so they must reach every pixel exactly
out vec3 vDeep;
out vec3 vTip;
out vec4 vSnow;
void main(){
  forestPalette();
  float u = aVert.y, v = aVert.x, a = abs(v), fern = aLook.x, seed = aShape.w, L = aRoot.w;
  vec2 dir = vec2(sin(aShape.x), cos(aShape.x)), across = vec2(dir.y, -dir.x);
  float breeze = breezeAt(aRoot.xz + 0.35 * L * dir);
  float bob = sin(uTime * mix(0.80, 1.25, fern) + 17.0 * seed + 6.28 * aLook.w);
  // the rib leaves the stem nearly level, bows under its own weight, and its tip lifts again
  float rise = aShape.y, droop = aShape.z + mix(0.016, 0.045, fern) * bob + mix(0.05, 0.10, fern) * (breeze - 0.5) + 0.12 * pAir.y * (1.0 - fern);
  float lift = mix(0.20, 0.0, fern);
  float run = u * (1.0 - 0.18 * droop * u), y = rise * u - droop * u * u + lift * u * u * u;
  float dy = rise - 2.0 * droop * u + 3.0 * lift * u * u;
  float hang = mix(0.52, -0.30, fern) + 0.35 * (seed - 0.5); // conifer sprays sag from the rib, fern leaflets spread
  float w = aLook.y * L;
  vec3 wp = vec3(aRoot.x, aRoot.y + forestH(aRoot.xz) - 0.03 * fern, aRoot.z);
  wp += vec3(dir.x * run, y, dir.y * run) * L;
  // no fern rib grows straight: each sweeps to one side, most toward its tip
  wp.xz += across * (v * w * cos(hang) + fern * (sin(29.0 * seed) * 0.24) * L * u * u) + WIND * (L * u * u * (mix(0.022, 0.085, fern) * (breeze - 0.5) + 0.006 * bob));
  wp.y -= a * w * sin(hang);
  vec3 T = normalize(vec3(dir.x, dy, dir.y)), S = vec3(across.x * cos(hang), -sin(hang), across.y * cos(hang));
  if (v < 0.0) S = vec3(-across.x * cos(hang), -sin(hang), -across.y * cos(hang));
  vec3 n = normalize(cross(T, S)) * (v < 0.0 ? -1.0 : 1.0);
  if (a < 0.5) n = normalize(vec3(-dir.x * dy, 1.0, -dir.y * dy));
  if (n.y < 0.0) n = -n;
  vec3 ro = forestCam(uWin.w), rel = wp - ro, rd = normalize(rel);
  float h = wp.y - forestH(wp.xz);
  float sun = mix(dapple(wp), 0.55, mix(0.55, 0.10, fern) * (1.0 - pAir.w));
  float lit = 0.25 + 0.75 * max(dot(n, uKeyDir), 0.0), back = max(dot(rd, uKeyDir), 0.0);
  back *= back;
  float open = aLook.z, inner = mix(0.42, 1.0, ss(0.0, 0.55, u));
  vec3 leaf = mix(pLeaf * mix(vec3(0.92, 0.96, 1.10), vec3(1.15, 1.04, 0.80), seed), pMoss * vec3(0.80, 1.05, 0.95), mix(0.20, 0.35 + 0.4 * seed, fern));
  vec3 light = pKey * sun * (0.55 * lit + 0.95 * back * mix(0.8, 1.0, fern)) * mix(0.45 + 0.55 * open, 1.0, fern) + pSky * (0.36 + 0.44 * open * (0.4 + 0.6 * n.y));
  light *= mix(1.0, 0.30 + 0.70 * ss(2.8, 6.2, rel.z), fern);
  float base = mix(1.0, ss(-0.05, 0.45, h), fern); // fronds rise out of their own shade
  vDeep = leaf * vec3(0.36, 0.42, 0.48) * light * inner * mix(0.5, 1.0, base);
  vTip = leaf * vec3(1.40, 1.36, 1.08) * light * mix(0.62, 1.0, inner) * base;
  float rim = pAir.z * (0.05 + 0.10 * fern);
  vec3 air = mistAt(rel.xy / rel.z);
  vTip += air * rim;
  float haze = mistBy(rel.z, h);
  vDeep = mix(vDeep, air, haze) + flashLight();
  vTip = mix(vTip, air, haze) + flashLight();
  vSnow = vec4(mix(vec3(0.74, 0.80, 0.88) * (pKey * sun * (0.35 + 0.4 * lit) + pSky * 0.85), air, haze) + flashLight(), ss(0.3, 0.85, pAir.y) * (0.35 + 0.65 * n.y) * mix(0.62 + 0.30 * open, 0.42, fern));
  vUv = vec2(u, v);
  vKind = vec2(seed, fern);
  gl_Position = projectWin(wp, ro, forestTilt(uWin.w), ZNEAR, ZFAR);
}
`;

export const FOREST_FROND_FRAG = GL3_COMMON_HEADER + GL3_FRAG_HELPERS + `
in vec2 vUv;
flat in vec2 vKind;
in vec3 vDeep;
in vec3 vTip;
in vec4 vSnow;
out vec4 outColor;
void main(){
  float u = vUv.x, a = abs(vUv.y), fern = vKind.y, left = vUv.y < 0.0 ? 0.5 : 0.0;
  float du = max(fwidth(u), 1e-4), dv = max(fwidth(vUv.y), 1e-4);
  // conifer twigs sweep well forward and differ in length; fern leaflets stand close, straight and even
  float count = mix(14.0, 25.0, fern), sweep = mix(0.52, 0.14, fern);
  float bent = u - sweep * a * (1.0 - 0.25 * a);
  bent += (1.0 - fern) * 0.030 * sin(17.0 * bent + 40.0 * vKind.x);
  float s = bent * count + left + 7.0 * vKind.x, id = floor(s), t = 2.0 * abs(s - id - 0.5);
  float own = hash21(vec2(id + 0.5, 61.0 * vKind.x + left));
  float outline = mix(ss(-0.12, 0.34, u) * pow(max(1.0 - u, 0.0), 0.62) * 1.22, ss(-0.05, 0.22, u) * pow(max(1.0 - u, 0.0), 0.80) * (1.16 + 0.12 * sin(19.0 * u + 50.0 * vKind.x)), fern);
  float reach = min(outline, 1.0) * mix(0.42 + 0.58 * own, 0.78 + 0.22 * own, fern);
  float k = a / max(reach, 0.02);
  // each twig is feathered in turn while there are pixels to show it, and melts into its neighbours when there are not
  float run = count * (du + sweep * dv), pxTwig = 1.0 / run, clear = ss(2.0, 5.5, pxTwig), feather = ss(4.0, 9.0, pxTwig) * (1.0 - fern);
  float barb = abs(2.0 * fract(a * 15.0 - 1.2 * t + own) - 1.0);
  float width = mix(1.24 - 0.10 * feather, 1.05, fern) * pow(max(1.0 - k, 0.0), mix(0.62, 0.45, fern)) - 0.62 * barb * feather;
  // every cut is as soft as it is steep on screen, needles included
  float twig = mix(0.86 - 0.40 * k * k, clamp((width - t) / (2.0 * run + 18.6 * dv * feather) + 0.5, 0.0, 1.0), clear);
  float body = clamp((reach - a) / dv + 0.5, 0.0, 1.0);
  // needles also comb the back of the bough, or its fold would stand against the light as a ruled edge
  float comb = (0.10 + 0.07 * sin(23.0 * u + 40.0 * vKind.x)) * abs(2.0 * fract(2.5 * count * u + 9.0 * vKind.x + left) - 1.0);
  body *= mix(1.0, clamp((a - comb) / (dv + 0.85 * count * du) + 0.5, 0.0, 1.0), feather);
  float rib = clamp((mix(0.018, 0.022, fern) * (1.2 - u) - a) / dv + 0.5, 0.0, 1.0) * (1.0 - 0.6 * feather * ss(0.1, 0.5, u));
  float cover = max(body * twig, rib) * ss(0.0, 1.5 * du, 1.0 - u);
  if (cover < 0.004) discard;
  // what differs from twig to twig fades out where two of them touch, so no colour steps from pixel to pixel
  float apart = clamp((1.0 - t) * 0.4 * pxTwig, 0.0, 1.0), tint = (own - 0.5) * apart;
  barb = mix(0.5, barb, apart) * feather;
  float shade = clamp(0.10 + 0.62 * mix(a, k, apart) + 0.34 * (1.0 - t) * clear - 0.22 * barb + 0.30 * tint, 0.0, 1.0);
  vec3 col = mix(vDeep, vTip, shade);
  col = mix(col, vDeep * 0.8 + vTip * 0.2, rib * 0.6);
  // snow lies in clumps along the twigs and leaves the green showing between and below them
  if (vSnow.a > 0.0) {
    float clump = vn(vec2(u * 9.0, vUv.y * 5.0) + 40.0 * vKind.x);
    col = mix(col, vSnow.rgb * (0.80 + 0.35 * clump), vSnow.a * ss(0.28, 0.82, 0.27 + 0.62 * clump + 0.40 * tint - 0.40 * t * clear - 0.22 * barb));
  }
  outColor = vec4(finish(col).rgb * cover, cover);
}
`;

// Soft contact shade under every root flare and boulder, multiplied over the floor.
export const FOREST_SHADE_VERT = GL3_COMMON_HEADER + STAGE_WEATHER_UNIFORMS + FOREST_TERR_GLSL + `
layout(location = 0) in vec2 aQuad;
layout(location = 1) in vec4 aInst;
layout(location = 2) in vec4 aVar;
out vec3 vShade;
void main(){
  float size = aInst.w * mix(3.4, 1.9, aVar.z) + 0.25;
  vec2 xz = aInst.xy + aQuad * size;
  vec3 wp = vec3(xz.x, forestH(xz), xz.y), ro = forestCam(uWin.w);
  vShade = vec3(aQuad, 0.72 * exp(-0.035 * aInst.y));
  gl_Position = projectWin(wp, ro, forestTilt(uWin.w), ZNEAR, ZFAR);
}
`;
export const FOREST_SHADE_FRAG = GL3_COMMON_HEADER + `
in vec3 vShade;
out vec4 outColor;
void main(){
  float a = vShade.z * ss(1.0, 0.20, length(vShade.xy));
  outColor = vec4(mix(vec3(1.0), vec3(0.22, 0.30, 0.34), a), 1.0);
}
`;

// Shafts of light hanging in the mist beyond the nearest trunks, added over the scene.
export const FOREST_SHAFT_VERT = VERTEX_HEADER + `
layout(location = 0) in vec2 aPos;
flat out vec2 pLens; // tilt, noise radius: shafts keep their width whether the light stands near or far
void main(){
  forestPalette();
  pLens = vec2(forestTilt(uWin.w), 7.0 + 5.5 * length(pSun.xy - vec2(0.0, 0.3)));
  gl_Position = vec4(aPos, 2.0 * depthFromVz(10.0, ZNEAR, ZFAR) - 1.0, 1.0);
}
`;
export const FOREST_SHAFT_FRAG = FRAGMENT_HEADER + `
flat in vec2 pLens;
out vec4 outColor;
void main(){
  vec2 q = viewQ(), s = vec2(q.x, q.y - pLens.x) / F, d = s - pSun.xy;
  float r = length(d);
  vec2 dir = d / max(r, 1e-3);
  float wide = vn(dir * pLens.y + vec2(3.1, uTime * 0.020)), slim = vn(dir * pLens.y * 2.6 + vec2(uTime * 0.026, 9.0));
  float shaft = ss(0.34, 0.98, wide) * (0.62 + 0.38 * slim);
  float airy = 0.55 + 0.45 * vn(vec2(1.7 * r - 0.03 * uTime, 5.0 * wide));
  // the source itself is only a soft bloom: beams appear some way out, where gaps have parted them
  float reach = exp(-0.50 * r) * ss(0.10, 0.85, r) * ss(-0.24, 0.10, s.y);
  outColor = vec4(min(pGlow, vec3(1.6)) * (pSun.z * (mix(0.56, 0.27, pSun.w) * shaft * airy * reach + 0.10 * exp(-5.0 * r * r))), 1.0);
}
`;

// Pollen adrift in the shafts by day, fireflies wandering over the ferns at night.
export const FOREST_MOTE_VERT = VERTEX_HEADER + `
layout(location = 0) in vec2 aQuad;
layout(location = 1) in vec4 aInst;      // x: worldX, y: height above the floor, z: worldZ, w: size
layout(location = 2) in vec4 aVar;       // four independent seeds
out vec3 vMote;                          // quad position, glow
flat out vec3 pHue;
void main(){
  forestPalette();
  float night = uMisc.y, t = uTime * (0.55 + 0.35 * aVar.y);
  vec3 home = vec3(aInst.x, forestH(aInst.xz) + aInst.y, aInst.z);
  // incommensurate slow turns: a wandering path that never visibly repeats
  vec3 p = home + vec3(sin(t * 0.61 + 40.0 * aVar.x) + 0.55 * sin(t * 1.07 + 23.0 * aVar.z), 0.42 * sin(t * 0.83 + 31.0 * aVar.y) + 0.24 * sin(t * 1.49 + 12.0 * aVar.w),
    cos(t * 0.53 + 17.0 * aVar.w) + 0.5 * sin(t * 0.91 + 29.0 * aVar.x)) * vec3(0.55, 0.60, 0.55);
  float pulse = 0.5 + 0.5 * sin(uTime * (0.75 + 0.55 * aVar.z) + 50.0 * aVar.w);
  float awake = (1.0 - ss(0.15, 0.5, uWeatherEnv.y)) * (1.0 - 0.85 * ss(0.2, 0.7, uWeatherEnv.z));
  float glow = mix(0.20 * pSun.z * (0.35 + 0.65 * pulse) * step(aVar.y, 0.6), (0.16 + 0.84 * pulse * pulse) * awake, night);
  pHue = mix(vec3(1.0, 0.95, 0.78) * min(pGlow, vec3(1.0)), mix(vec3(1.0, 0.74, 0.24), vec3(0.82, 0.98, 0.34), aVar.x * aVar.x), night);
  float size = aInst.w * mix(0.020, 0.21, night);
  vMote = vec3(aQuad, glow);
  vec4 clip = projectWin(p, forestCam(uWin.w), forestTilt(uWin.w), ZNEAR, ZFAR);
  clip.xy += aQuad * uProjection.xy * clamp(size, 0.0022 * p.z, 0.032 * p.z);
  gl_Position = glow < 0.004 ? vec4(2.0, 2.0, 2.0, 1.0) : clip;
}
`;
export const FOREST_MOTE_FRAG = GL3_COMMON_HEADER + `
in vec3 vMote;
flat in vec3 pHue;
out vec4 outColor;
void main(){
  float r2 = dot(vMote.xy, vMote.xy);
  float halo = exp(-5.0 * r2) * ss(1.0, 0.6, r2), core = exp(-70.0 * r2);
  outColor = vec4((pHue * mix(halo, 0.42 * halo, uMisc.y) + (pHue * 0.7 + 0.3) * core * uMisc.y) * vMote.z, 1.0);
}
`;
