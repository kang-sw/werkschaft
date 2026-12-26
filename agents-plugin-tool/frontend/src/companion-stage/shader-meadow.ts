import { TERRESTRIAL_SKY_HEADER, TERRESTRIAL_SKY_HELPERS, STAGE_WEATHER_UNIFORMS, STAGE_WEATHER_HELPERS } from "./sky-adapter.ts";
import { GL3_COMMON_HEADER, GL3_FRAG_HELPERS } from "./shader-common.ts";
import { MEADOW_CAMERA, MEADOW_FOLDS, MEADOW_LANE, MEADOW_VALLEY } from "./geometry.ts";

const f = (n: number) => { const s = String(n); return /[.e]/.test(s) ? s : s + ".0"; };

// The whole landscape is closed-form along each view azimuth th = x / z:
//   knoll   y(z) = -(m + c z) - eye / z          valley  y(z) = b + C z - (drop + rise) / z
// so a pixel finds its ground with one square root instead of a raymarch, and
// blades, trees and the lane stand on exactly the surface the terrain pass draws.
export const MEADOW_TERR_GLSL = `
const float ZNEAR = 0.15;
const float ZFAR = ${f(MEADOW_CAMERA.far)};
const float EYE = ${f(MEADOW_CAMERA.eye)};
const float CLIMB = ${f(MEADOW_CAMERA.climb)};
const float DROP = ${f(MEADOW_VALLEY.drop)};
const float RISE = ${f(MEADOW_VALLEY.rise)};
// Gallery pointer parallax, never set on the stage (0): xy shift the eye in metres,
// zw pan and tilt the base pass in tangent units (the host pans the meshes' uProjection).
uniform vec4 uParallax;
float meadowEye(float elev){ return EYE + CLIMB * elev; }
float meadowTilt(float elev){ return ${f(MEADOW_CAMERA.tilt)} + ${f(MEADOW_CAMERA.pitch)} * elev; }
vec3 meadowCam(float elev){ return vec3(uParallax.x, meadowEye(elev) + uParallax.y, 0.0); }
vec2 knoll(float th){
  return vec2(0.128 + 0.040 * sin(2.7 * th + 0.5) + 0.012 * sin(6.1 * th + 2.0), 0.0115);
}
float meadowH(vec2 p){
  float z = max(p.y, 0.05);
  vec2 k = knoll(p.x / z);
  return -(k.x + k.y * z) * z;
}
float valleyB(float th){ return 0.014 * sin(2.4 * th + 0.7) + 0.005 * sin(5.7 * th + 2.1); }
float valleyH(vec2 p){ return p.y * (valleyB(p.x / p.y) + RISE * p.y) - DROP + EYE; }
`;

// One wind for the whole landscape, a function of place and uTime alone: when the
// stage holds its clock still, every blade, field and crown holds still with it.
// along and across are metres down the wind and at right angles to it.
export const MEADOW_WIND_GLSL = `
const vec2 WIND = vec2(0.8, -0.6);
float windAlong(vec2 p){ return dot(p, WIND); }
float windAcross(vec2 p){ return p.x * 0.6 + p.y * 0.8; }
// gusts combing the standing grass, 11 m apart
float gustAt(float along, float x){ return ss(-0.2, 1.0, sin(along * 0.55 - uTime * 1.75 + 1.4 * sin(x * 0.31))); }
// broad fronts rolling over the hills: bent by the land, stronger here and weaker there
float sweepAt(float along, float across){
  float front = sin(along * 0.170 - uTime * 1.36 + 1.5 * sin(across * 0.070 + 0.9) + 0.7 * sin(across * 0.023 - along * 0.041));
  return ss(-0.35, 1.0, front) * (0.62 + 0.38 * sin(across * 0.052 + along * 0.019 - uTime * 0.31 + 2.0));
}
`;

const VERTEX_HEADER = GL3_COMMON_HEADER + STAGE_WEATHER_UNIFORMS + STAGE_WEATHER_HELPERS + MEADOW_WIND_GLSL;

const PALETTE = ["pDeep", "pMid", "pCrest", "pGold", "pSnow", "pLane", "pKey", "pSky", "pMist", "pSlate"];
const palette = (qualifier: string) => PALETTE.map(name => `${qualifier}vec3 ${name};\n`).join("") + `${qualifier}vec4 pSeason;\n`;

// Season and light colours depend on uniforms only, so the terrain resolves them
// in its three vertices and every fragment reads them as flat inputs.
export const MEADOW_PALETTE_GLSL = `
// pSeason: x winter dormancy, y settled snow, z autumn, w low raking sun
void meadowPalette(){
  float tint = uSeasonTint.r / max(uSeasonTint.g, 0.01);
  float cold = ss(0.0, 0.50, uWeatherEnv.y);
  float fall = ss(1.05, 1.36, tint) * (1.0 - cold);
  float fresh = ss(1.04, 0.86, tint) * (1.0 - cold);
  pSeason = vec4(cold, ss(0.70, 0.80, uWeatherEnv.y), fall, 1.0 - ss(0.14, 0.50, uKeyDir.y));
  pDeep  = mix(vec3(0.050, 0.190, 0.120), vec3(0.055, 0.230, 0.110), fresh);
  pMid   = mix(vec3(0.125, 0.315, 0.080), vec3(0.160, 0.430, 0.085), fresh);
  pCrest = mix(vec3(0.480, 0.590, 0.080), vec3(0.480, 0.680, 0.095), fresh);
  pGold  = mix(vec3(0.780, 0.640, 0.055), vec3(0.860, 0.730, 0.060), fresh);
  pDeep  = mix(mix(pDeep,  vec3(0.095, 0.150, 0.085), fall), vec3(0.060, 0.135, 0.120), cold);
  pMid   = mix(mix(pMid,   vec3(0.300, 0.245, 0.080), fall), vec3(0.145, 0.245, 0.135), cold);
  pCrest = mix(mix(pCrest, vec3(0.760, 0.480, 0.115), fall), vec3(0.560, 0.530, 0.260), cold);
  pGold  = mix(mix(pGold,  vec3(0.880, 0.500, 0.085), fall), vec3(0.680, 0.540, 0.250), cold);
  float wet = 1.0 - 0.27 * uWeatherEnv.x;
  pDeep *= wet; pMid *= wet; pCrest *= wet; pGold *= wet;
  pSnow = mix(vec3(0.70, 0.76, 0.86), vec3(0.84, 0.88, 0.94), pSeason.y);
  pLane = mix(vec3(0.64, 0.57, 0.46), mix(vec3(0.70, 0.74, 0.82), vec3(0.42, 0.43, 0.47), pSeason.y), 0.75 * cold) * wet;
  float lum = dot(uAmb, vec3(0.30, 0.59, 0.11));
  pKey = mix(uKeyCol, vec3(dot(uKeyCol, vec3(0.30, 0.59, 0.11))), 0.30 + 0.24 * pSeason.w) * 0.25;
  pSky = mix(uAmb, lum * vec3(0.62, 1.02, 1.30), 0.6) * (0.62 + 0.55 * uMisc.y);
  vec3 chill = mix(vec3(1.0), vec3(1.14, 0.98, 1.06), cold);
  pMist = mix(uStageFog.rgb, lum * vec3(0.60, 1.06, 1.46), 0.58 + 0.34 * pSeason.w) * chill * (1.0 - 0.22 * pSeason.w);
  pSlate = lum * vec3(0.15, 0.50, 0.80) * chill;
}
// cool mist with distance, thicker under a low sun and in foggy weather
vec3 air(vec3 col, vec3 mist, float z){
  float k = 0.0010 + 0.0010 * pSeason.w + 0.5 * max(uStageFog.w - 0.004, 0.0) + 0.0015 * max(uAtmosphereExt.x, 0.0);
  return mix(col, mist, 1.0 - exp(-z * k)) + vec3(0.23, 0.29, 0.42) * uWeatherEnv.w;
}
vec3 turf(float L){ return mix(mix(pDeep, pMid, ss(0.02, 0.52, L)), pCrest, ss(0.46, 1.0, L)); }
vec3 groundLight(float L, float sh){ return pKey * (0.10 + 0.96 * L) * sh + pSky * mix(0.62 + 0.38 * L, 0.52 + 1.08 * L, uAtmosphereExt.y); }
// near knoll, evaluated by the terrain per pixel and by each blade once at its root
vec3 knollCol(vec2 p){
  float z = p.y, th = p.x / max(z, 0.05);
  float tuft = vn(p * 0.62);
  float L = 0.18 + 0.50 * ss(2.2, 8.6, z) + 0.10 * sin(3.6 * th + 0.42 * z + 0.8) - 0.22 * ss(0.50, 0.86, tuft);
  vec3 alb = turf(L);
  // patches thin out toward the brow, where the slope would flatten them into a line
  float frost = 0.40 * pSeason.x * ss(0.55, 0.15, tuft) * (1.0 - 0.8 * ss(4.0, 9.0, z)) + pSeason.y * mix(0.66, 0.96, ss(0.75, 0.30, tuft));
  return mix(alb, pSnow, min(frost, 0.95)) * groundLight(max(L, 0.10 + 0.24 * frost), 0.86);
}
`;

export const MEADOW_BASE_VERT = VERTEX_HEADER + palette("flat out ") + MEADOW_TERR_GLSL + MEADOW_PALETTE_GLSL + `
layout(location = 0) in vec2 aPos;
flat out vec4 pView; // eye height, tilt, one pixel in tangent units, elevation gain
void main(){
  meadowPalette();
  pView = vec4(meadowEye(uWin.w) + uParallax.y, meadowTilt(uWin.w), 1.0 / (F * uWin.y * uDpr), CLIMB * uWin.w + uParallax.y);
  gl_Position = vec4(aPos, 0.99999, 1.0);
}
`;

export const MEADOW_BASE_FRAG = TERRESTRIAL_SKY_HEADER + TERRESTRIAL_SKY_HELPERS + palette("flat in ") + MEADOW_WIND_GLSL + MEADOW_TERR_GLSL + MEADOW_PALETTE_GLSL.replace(/void meadowPalette\(\)\{[\s\S]*?\n\}\n/, "") + `
flat in vec4 pView;
out vec4 outColor;
// sweeping folds of the valley: depth, diagonal lean, wave, phase
const vec4 FOLD[${MEADOW_FOLDS.length}] = vec4[${MEADOW_FOLDS.length}](${MEADOW_FOLDS.map(k => `vec4(${k.map(f).join(", ")})`).join(", ")});
// blade width and row spacing in tangent units, never finer than the pixels can draw
vec2 bladeCell(float px){ return max(vec2(0.0060, 0.0125), vec2(2.8, 6.2) * px); }
float edge(float d, float px){ return clamp(d / px + 0.5, 0.0, 1.0); }

// Grass tufts: value noise with cells of a chosen size, blended between
// neighbouring octaves so its scale follows the distance without a seam.
float grain(vec2 p, float cell){
  float lod = log2(cell), o = floor(lod);
  vec2 q = p * exp2(-o);
  return mix(vn(q), vn(q * 0.5), lod - o);
}
// view angle and log distance, turned so that no noise lattice lines up with the screen
vec2 turfAt(float th, float z, float pitch){ float s = pitch * log(z); return vec2(0.80 * th + 0.60 * s, 0.80 * s - 0.60 * th); }

// Standing grass drawn on the slope: rows of pointed blades, each row hiding the
// foot of the one behind it. p is view angle and row height, cell is blade width
// and row spacing, all in tangent units.
// Wind shears a blade by sway cells per row of height, so roots stay put and tips swing.
// Returns the height along the visible blade (0 root, 1 tip) and its own tone.
vec2 sward(vec2 p, vec2 cell, float tall, float sway, float px){
  vec2 q = p / cell, blade = vec2(0.0, 0.5);
  float row = floor(q.y), up = q.y - row;
  for (int k = 0; k < 2; k++) {
    float n = row - float(k), h = up + float(k);
    float x = q.x + 0.618 * n - h * (0.10 + 0.80 * fract(0.381 * n) + sway * (0.70 + 0.60 * fract(0.727 * n))); // each row leans downwind by its own amount
    float a = hash21(vec2(floor(x) + 0.5, n)), t = h / (tall * (0.50 + 0.50 * a));
    float b = fract(a * 57.31), off = fract(x) - 0.5 + 0.44 * (fract(a * 23.7) - 0.5);
    float inside = edge((1.0 - t * t - 2.0 * abs(off)) * 0.5 * cell.x, px);
    blade = mix(blade, vec2(min(t, 1.0), b), inside);
  }
  return blade;
}

// Uneven blade tips along an outline, most of them short; up is the height above it.
float fringe(float th, float up, float lean, vec2 cell){
  float comb = 0.80 * th / cell.x - lean * up / cell.y, a = hash21(vec2(floor(comb), 3.5));
  return a * (0.25 + 0.75 * a) * (1.0 - abs(2.0 * fract(comb) - 1.0));
}

// One belt of woodland standing on the line base: two staggered rows of crowns,
// each with its own height and outline, gathered into stands and clearings.
vec3 woods(vec3 col, float th, float y, float base, float crowns, float tall, float clearing, float seed, vec3 lit, vec3 dark, float px){
  if (y > base + tall * 1.15 || y < base - tall * 0.5) return col;
  float stand = ss(clearing, clearing + 0.34, vn(vec2(th * 6.5 + seed, seed)));
  float x = th * crowns + seed, h = 0.0;
  for (int k = 0; k < 2; k++) {
    float u = x + 0.5 * float(k), a = hash21(vec2(floor(u) + 0.5, seed + float(k))), b = fract(a * 57.31);
    float s = 2.0 * abs(fract(u) - 0.5);
    h = max(h, (0.42 + 0.58 * a) * sqrt(max(1.0 - pow(s, mix(1.1, 2.6, b)), 0.0)));
  }
  float leaf = vn(vec2(x * 4.3, y * crowns * 4.3));
  float top = tall * (h * (0.35 + 0.65 * stand) + 0.34 * (leaf - 0.5)) * ss(0.0, 0.25, stand);
  float d = base + top - y;
  vec3 crown = mix(lit, dark, clamp(1.7 * d / tall + 0.9 * (0.5 - leaf), 0.0, 1.0));
  return mix(col, crown, edge(d, px) * ss(-0.45, -0.10, (y - base) / tall));
}

// the mist glows where the low sun stands behind it
vec3 aerial(vec3 col, float th, float z){
  float toSun = th - uKeyDir.x / max(uKeyDir.z, 0.2);
  vec3 mist = pMist + uGlow * 0.085 * pSeason.w * exp(-5.0 * toSun * toSun);
  return air(col, mist, z);
}

vec3 valley(float th, float z, float dzdy, float px, float zc){
  float X = th * z, d0 = z - ${f(MEADOW_LANE.z)};
  float xp = ${f(MEADOW_LANE.x)} + d0 * d0 * (${f(MEADOW_LANE.bend)} + ${f(MEADOW_LANE.twist)} * d0);
  float dxp = d0 * (${f(2 * MEADOW_LANE.bend)} + ${f(3 * MEADOW_LANE.twist)} * d0);
  float inv = inversesqrt(1.0 + dxp * dxp);
  float d = (X - xp) * inv, ad = abs(d); // metres from the lane, positive inside the bend
  float ppm = 1.0 / (inv * length(vec2(z, (th - dxp) * dzdy)) * px); // pixels per metre across it
  // Tufts, clumps and patches live in view angle and log distance, so they shrink
  // with depth yet never smear along the perspective lines.
  vec2 at = turfAt(th, z, 0.30);
  float g = grain(at, 2.0 * px), tuft = grain(at * vec2(0.6, 1.4), 0.50 / z), patchy = vn(at * vec2(13.0, 26.0) + 7.0);
  float foot = dzdy * px / z; // one pixel up the slope, relative to its distance
  // single blades stand out on the near folds and merge into the tufts beyond them
  float close = ss(88.0, 46.0, z);
  vec2 cell = bladeCell(px), at2 = vec2(th, cell.y * (1.3 * tuft + 1.6 * patchy) - DROP / z);
  // broad fronts cross every field; the near folds also show the gusts that comb the foreground
  float along = windAlong(vec2(X, z)), sweep = sweepAt(along, windAcross(vec2(X, z)));
  float gust = mix(sweep, 0.45 * sweep + 0.60 * gustAt(along, X), close);
  float sway = 0.80 * gust + 0.10 * sin(uTime * 3.8 + along * 1.8 + 28.0 * patchy) * close;
  vec2 blade = sward(at2, cell, 1.05 + 0.9 * patchy, sway, px);
  float buried = 1.0 - 0.6 * pSeason.y; // fresh snow smooths the sward over
  float tip = (blade.x - 0.45) * close * buried, tone = (blade.y - 0.5) * close * buried;
  float spike = fringe(th, at2.y, 0.55, cell) * ss(0.25, 0.75, tuft) * (1.0 - 0.25 * gust);
  float rag = foot * (2.0 * (g - 0.5) + 1.8 * (tuft - 0.5) - 6.0 * close * spike) + 0.020 * (patchy - 0.5);
  // each fold is a luminous crest seen against the cool trough behind it, and dissolves along its length
  float L = 0.42 + 0.10 * sin(0.045 * X + 0.030 * z + 1.0) + 0.18 * (patchy - 0.5) + 0.34 * exp((z / zc - 1.0) * 9.0), hollow = 0.0;
  for (int j = 0; j < ${MEADOW_FOLDS.length}; j++) {
    vec4 k = FOLD[j];
    float zj = k.x * (1.0 + k.y * th + k.z * sin(4.2 * th + k.w));
    float r = z / zj - 1.0 + rag;
    float A = ss(-0.80, 0.55, sin(3.1 * th + 1.9 * k.w));
    float e = edge(r * zj, dzdy * px), fold = A * exp(-abs(r) * (5.0 + 5.0 * patchy));
    L += mix(0.46, -0.40, e) * fold;
    hollow = max(hollow, fold * ss(0.0, 0.055, r)); // drifts settle inside the crease, never on its lip
  }
  float field = ss(0.8, 7.0, d) * ss(146.0, 122.0, z);
  L = mix(L, 0.74 + 0.30 * (L - 0.42), 0.80 * field);
  float furrow = sin(1.15 * d + 0.6 * sin(0.05 * X));
  furrow = mix(furrow, clamp(2.4 * furrow + 0.5, -1.0, 1.0), ss(5.0, 12.0, 5.4 * ppm)) * ss(2.4, 6.5, 5.4 * ppm); // narrow troughs between broad ridges
  L += furrow * (0.030 + 0.050 * field) + sin(4.4 * d + 1.2 * patchy) * 0.075 * field * ss(2.6, 5.5, 1.43 * ppm);
  L -= 0.22 * exp(-(ad - 2.9) * (ad - 2.9) * 0.7);
  L = clamp(mix(L, 0.22 + 0.62 * L, 0.7 * uAtmosphereExt.y), 0.0, 1.15);
  float sh = 1.0 - 0.34 * ss(0.05, 0.85, sin(0.030 * X - 0.050 * uTime + 1.4) * sin(0.036 * z + 0.012 * X + 0.030 * uTime)) * (1.0 - uMisc.y);
  // fine contour lines run along each fold, crowding toward its crest
  float contour = sin(64.0 * log(z) + 7.0 * L + 5.0 * th) * (1.0 - field) * ss(0.030, 0.012, dzdy * px / z);
  L += 0.050 * contour * (0.4 + 1.2 * tuft) + 0.17 * (g - 0.5) * (1.0 - 0.7 * close) + 0.20 * (tuft - 0.5) * (1.0 - 0.4 * field)
    + 0.34 * tip + 0.16 * tone;
  float pocket = ss(0.52, 0.22, tuft) * (1.0 - blade.x) * close; // dark gaps between the tussocks
  L -= 0.16 * pocket;
  float hue = sin(0.061 * X + 2.0) * sin(0.052 * z + 0.02 * X);
  vec3 alb = turf(L) * (1.0 + vec3(0.16, 0.0, -0.12) * hue + vec3(0.30, 0.04, -0.26) * tone);
  alb = mix(alb, pGold, 0.80 * field * ss(0.45, 0.95, L));
  alb = mix(alb, pDeep * 1.25, 0.45 * pocket);
  alb = mix(alb, mix(pMid, pGold, blade.x), 0.42 * close * ss(0.50, 0.80, vn(at * vec2(31.0, 47.0)))); // straw standing in the moss
  float petal = fract(blade.y * 41.3), bloom = (1.0 - pSeason.x) * (1.0 - 0.8 * pSeason.z) * close;
  alb = mix(alb, mix(vec3(0.62, 0.42, 0.86), vec3(0.92, 0.88, 0.74), step(0.5, fract(blade.y * 17.7))),
    0.85 * bloom * step(0.945, petal) * ss(0.48, 0.66, blade.x) * ss(0.42, 0.62, patchy));
  // scrub gathers in the damp creases and breaks their shadow into leafy clumps
  float scrub = ss(0.42, 0.62, hollow * (0.45 + 0.9 * patchy) + 0.5 * (g - 0.5)) * (1.0 - field);
  alb = mix(alb, pDeep * (0.35 + 0.75 * g), 0.62 * scrub);
  // frost ribbons rest in the shaded folds and along the verge; snowfall fills everything but the crests
  float drift = hollow + 0.60 * (patchy - 0.5) + 0.42 * (tuft - 0.5) + 0.30 * (g - 0.5) + 0.05 * contour - 0.45 * tip;
  float snow = pSeason.x * max(0.86 * ss(0.46, 0.80, drift), 0.62 * ss(0.30, 0.62, exp(-(ad - 4.0) * (ad - 4.0) * 0.4) * (0.5 + patchy) + 0.4 * (g - 0.5)));
  snow = max(snow, pSeason.y * (0.95 - 0.34 * ss(0.62, 1.05, L)));
  alb = mix(alb, pSnow, snow);
  L = max(L, 0.62 * snow * (1.0 - 0.75 * pSeason.y)); // snow scatters light into its own shade
  float lane = edge(1.55 - ad + 0.55 * (g - 0.5) - 0.55 * blade.x * close, 1.0 / ppm) * min(1.0, 3.1 * ppm);
  alb = mix(alb, pLane * (0.86 + 0.28 * g), lane);
  vec3 col = alb * groundLight(mix(L, 0.72, lane), sh);
  col += alb * uGlow * 0.10 * pSeason.w * ss(0.70, 1.10, L) * sh; // low sun skims the crests
  col += alb * pKey * 0.9 * close * blade.x * blade.x * ss(0.62, 1.0, blade.y) * (0.55 + 0.90 * gust) * L * sh; // blades leaning into the light
  // The wind turns the grass over: a pale warm sheen rides each front, a cooler shade follows it.
  // Only standing grass answers; snow, gravel and scrub lie still, and dull light mutes it.
  float breeze = (gust - 0.36) * (1.0 - snow) * (1.0 - lane) * (1.0 - 0.7 * scrub)
    * (1.0 - 0.55 * uAtmosphereExt.y) * (1.0 - 0.60 * uMisc.y) * ss(0.10, 0.50, L);
  col *= 1.0 + mix(vec3(0.72, 0.60, 0.30), vec3(0.42, 0.35, 0.17), close) * breeze;
  return aerial(col, th, z);
}

void main(){
  vec2 q = viewQ();
  vec3 rd = viewRay(q + F * uParallax.zw, pView.y);
  float th = rd.x / rd.z, y = rd.y / rd.z, px = pView.z;
  vec2 k = knoll(th);
  float eye = pView.x, bm = y + k.x, disc = bm * bm - 4.0 * k.y * eye;
  // a sideways eye finds the knoll at tk: one step from its depth along th
  float tk = th + uParallax.x / max(2.0 * eye / (sqrt(max(disc, 0.0)) - bm), ZNEAR);
  k = knoll(tk); bm = y + k.x; disc = bm * bm - 4.0 * k.y * eye;
  float yKnoll = -k.x - 2.0 * sqrt(k.y * eye);
  float b = valleyB(th), drop = DROP + pView.w;
  float zc = 158.0 + 14.0 * sin(2.9 * th + 1.0);
  float yCrest = b + RISE * zc - drop / zc;
  float lift = pView.w * 0.0020;
  float r0 = 0.112 + 0.024 * sin(2.3 * th - 1.2) + 0.005 * sin(8.3 * th + 0.4) - lift;
  float r1 = 0.096 + 0.030 * sin(2.6 * th + 0.8) + 0.004 * sin(7.1 * th + 2.0) - lift;
  float r2 = 0.058 + 0.013 * sin(3.4 * th + 2.6) + 0.003 * sin(12.0 * th) - 2.0 * lift;
  vec3 col = pMist;
  gl_FragDepth = 0.99999;

  if (y > min(r0, r1) - px) {
    col = sampleStageSkyLinear(rd);
    float hw = 1.0 - smoothstep(0.004, mix(0.085, 0.13, clamp(uHaze * 0.5, 0.0, 1.0)), rd.y);
    vec3 horizonFog = mix(uGroundFog.rgb, stageHaze(rd) + uGlow * 0.06, hw);
    col = mix(col, horizonFog, hw);
  }
  if (y < max(r0, r1) + 0.032 && y > yCrest - px) {
    // wooded slate hills: deepest along the crest, dissolving into the mist at their foot
    float weave = vn(vec2(th * 34.0 + 60.0 * y, y * 210.0)), leafy = vn(vec2(th * 150.0, y * 330.0));
    vec3 far = aerial(mix(pMist, pSlate, 0.62 * exp((y - r0) * 14.0)), th, 260.0);
    vec3 pine = aerial(pSlate * 0.62, th, 230.0);
    col = woods(col, th, y, r0 - 0.002, 88.0, 0.014, 0.18, 3.0, mix(far, pine, 0.45), pine, px);
    col = mix(col, far, edge(r0 - y, px));
    float field = ss(0.40, 0.60, weave), deep = 0.42 + 0.58 * exp((y - r1) * 17.0);
    vec3 hill = aerial(mix(pMist, pSlate, (0.74 + 0.20 * field + 0.16 * (leafy - 0.5)) * deep), th, 170.0);
    vec3 oak = aerial(mix(pSlate, pDeep * groundLight(0.3, 1.0), 0.25) * 0.50, th, 150.0);
    col = woods(col, th, y, r1 - 0.003, 58.0, 0.024, 0.10, 11.0, mix(hill, oak, 0.40), oak, px);
    col = mix(col, hill, edge(r1 - y, px));
    // copses step down the hillside into the haze
    float slope = r1 - r2;
    col = woods(col, th, y, r1 - 0.34 * slope + 0.006 * sin(9.0 * th + 1.0), 50.0, 0.017, 0.42, 23.0, mix(hill, oak, 0.34), mix(hill, oak, 0.80), px);
    col = woods(col, th, y, r1 - 0.70 * slope + 0.005 * sin(7.0 * th + 4.0), 44.0, 0.019, 0.46, 37.0, mix(hill, oak, 0.28), mix(hill, oak, 0.70), px);
    vec3 low = mix(mix(pMist, pSlate, 0.80), turf(0.25) * groundLight(0.3, 1.0), 0.42) * (0.90 + 0.20 * leafy);
    vec3 grove = mix(pDeep * 0.40 * groundLight(0.3, 1.0), pSlate * 0.6, 0.45);
    col = woods(col, th, y, r2 - 0.003, 40.0, 0.021, 0.30, 51.0, mix(low, grove, 0.45), mix(grove, pMist, 0.16), px);
    col = mix(col, mix(low, pMist, 0.55 * ss(0.0, 0.035, r2 - y)), edge(r2 - y, px));
    // a leafy belt in the crease between the sunlit hill and the mist
    vec3 belt = pDeep * 0.55 * groundLight(0.30, 1.0);
    col = woods(col, th, y, yCrest - 0.002, 40.0, 0.021, 0.34, 67.0, mix(belt * 2.0, pMist, 0.16), mix(belt, pMist, 0.18), px);
  }
  if (y < yCrest + px && y > yKnoll - px) {
    float bv = b - y;
    float z = (sqrt(bv * bv + 4.0 * RISE * drop) - bv) / (2.0 * RISE);
    col = mix(col, valley(th + uParallax.x / z, min(z, zc), 1.0 / (RISE + drop / (z * z)), px, zc), edge(yCrest - y, px));
    gl_FragDepth = depthFromVz(z * 1.012 + 0.3, ZNEAR, ZFAR);
  }
  if (y < yKnoll + 9.0 * px) {
    float z = 2.0 * eye / (sqrt(max(disc, 0.0)) - bm);
    vec2 cell = bladeCell(px), at = vec2(tk * z, z);
    float along = windAlong(at), gust = gustAt(along, at.x), sway = 0.75 * gust + 0.10 * sin(uTime * 3.8 + along * 1.8 + 9.0 * tk);
    float cov = edge(yKnoll + (9.0 * fringe(tk, y - yKnoll, 0.35 + 0.80 * gust, cell) - 0.5) * px - y, px);
    float g = grain(turfAt(tk, z, 0.35), 2.0 * px);
    vec2 blade = sward(vec2(tk, -EYE / z), vec2(1.1, 1.4) * cell, 1.3 + 0.6 * g, sway, px);
    float close = ss(0.10, 0.40, 1.0 - k.y * z * z / eye);
    vec3 turfCol = knollCol(at) * (0.76 + 0.48 * g) * mix(0.70, 1.0, close) * (1.0 + close * (1.0 - 0.6 * pSeason.y) * (1.10 * (blade.x - 0.42) + 0.35 * (blade.y - 0.5)));
    col = mix(col, air(turfCol, pMist, z), cov);
    if (cov > 0.5) gl_FragDepth = depthFromVz(z * 1.004 + 0.02, ZNEAR, ZFAR);
  }
  outColor = finish(col);
}
`;

export const MEADOW_GRASS_VERT = VERTEX_HEADER + palette("") + MEADOW_TERR_GLSL + MEADOW_PALETTE_GLSL + `
layout(location = 0) in vec3 aVert;      // x: side (-1..1), y: height t (0..1), z: spine fold
layout(location = 1) in vec4 aInstPos;   // x: worldX, y: worldZ, z: height, w: width
layout(location = 2) in vec4 aInstVar;   // x: yaw, y: lean, z: hueSeed, w: phase
out vec3 vColor;
void main(){
  meadowPalette();
  float elev = uWin.w, t = aVert.y, hue = aInstVar.z;
  vec2 xz = aInstPos.xy;
  vec3 ro = meadowCam(elev);
  float dist = xz.y;
  // blades sink into the knoll and take its colour long before they become sub-pixel teeth
  // while a few straw stems linger, so the standing grass thins out instead of ending
  float melt = ss(2.8, 8.0, dist - 4.2 * elev + 2.4 * (hue - 0.5) - 5.2 * ss(0.80, 0.98, hue));
  float bladeH = aInstPos.z * (1.0 + 0.5 * elev) * (1.0 - melt) * (1.0 - 0.45 * pSeason.y);
  float bladeW = aInstPos.w * (1.0 + 0.12 * dist) * (1.0 - 0.45 * melt);
  float along = windAlong(xz), gust = gustAt(along, xz.x);
  float flutter = sin(uTime * 3.8 + aInstVar.w * 28.0 + along * 1.8) * 0.28;
  float bend = (aInstVar.y + 0.22 + 0.24 * pSeason.x + 0.52 * gust + 0.14 * flutter) * t * t;
  vec2 right = vec2(cos(aInstVar.x), -sin(aInstVar.x));
  vec2 face = vec2(-right.y, right.x);
  float halfW = bladeW * (1.0 - t * sqrt(t));
  vec3 wp = vec3(xz.x, meadowH(xz) - 0.03 + bladeH * t * max(0.45, 1.0 - 0.32 * bend * bend), xz.y);
  wp.xz += right * (aVert.x * halfW) + face * (aVert.z * halfW * 0.42 + bend * bladeH * 0.35) + WIND * (bend * bladeH * 0.72);
  // painterly gradient: shaded emerald root, velvety body, sunlit translucent tip
  vec3 root = knollCol(xz);
  vec3 alb = mix(pDeep * mix(0.62, 1.10, pSeason.x), mix(pMid, pCrest, 0.35 * hue), ss(0.05, 0.70, t));
  alb = mix(alb, mix(pCrest, pGold, 0.5 * hue), 0.62 * ss(0.55, 1.0, t));
  float frost = max(pSeason.x * 0.34 * ss(0.30, 1.0, t), pSeason.y * (0.62 + 0.30 * t));
  alb = mix(alb, pSnow, frost);
  float side = 0.5 + 0.5 * dot(normalize(vec3(face.x, 0.9, face.y)), uKeyDir);
  vec3 col = alb * groundLight(t * (0.30 + 0.62 * side) + 0.26 * ss(2.0, 8.0, dist) + 0.10 * pSeason.x, 0.92);
  vec3 view = normalize(wp - ro);
  float back = max(dot(view, uKeyDir), 0.0);
  col += pKey * alb * t * t * (0.25 + 1.5 * back * back * back) * (1.0 - 0.7 * pSeason.y);
  vColor = air(mix(col, root, max(melt, 0.85 * ss(0.36, 0.0, t))), pMist, dist);
  gl_Position = projectWin(wp, ro, meadowTilt(elev), ZNEAR, ZFAR);
}
`;

export const MEADOW_GRASS_FRAG = GL3_COMMON_HEADER + GL3_FRAG_HELPERS + `
in vec3 vColor;
out vec4 outColor;
void main(){ outColor = finish(vColor); }
`;

export const MEADOW_FLOWER_VERT = VERTEX_HEADER + palette("") + MEADOW_TERR_GLSL + MEADOW_PALETTE_GLSL + `
layout(location = 0) in vec3 aVert;      // 3D flower cup vertex
layout(location = 1) in vec4 aInstPos;   // x: worldX, y: worldZ, z: stemH, w: scale
layout(location = 2) in vec4 aInstVar;   // x: yaw, y: colorIdx, z: phase, w: unused
out vec3 vColor;
void main(){
  meadowPalette();
  float elev = uWin.w;
  vec2 xz = aInstPos.xy;
  float gust = gustAt(windAlong(xz), xz.x);
  float sway = (0.14 + 0.34 * gust + 0.06 * sin(uTime * 3.1 + aInstVar.z * 20.0)) * aInstPos.z;
  float c = cos(aInstVar.x), s = sin(aInstVar.x);
  // blossoms sleep through autumn and winter and shrink away before they turn into sub-pixel dots
  float bloom = (1.0 - pSeason.x) * (1.0 - 0.75 * pSeason.z) * (1.0 - ss(4.5, 8.0, xz.y - 2.5 * elev));
  vec3 p = vec3(aVert.x * c - aVert.z * s, aVert.y, aVert.x * s + aVert.z * c) * aInstPos.w * bloom;
  vec3 wp = vec3(xz.x + WIND.x * sway + p.x, meadowH(xz) + aInstPos.z + p.y, xz.y + WIND.y * sway + p.z);
  float k = aInstVar.y;
  vec3 petal = k < 0.48 ? vec3(0.42, 0.30, 0.72) : k < 0.80 ? vec3(0.86, 0.66, 0.12) : vec3(0.80, 0.78, 0.72);
  petal = mix(vec3(0.80, 0.60, 0.12), petal, ss(0.18, 0.45, length(aVert.xz)));
  vColor = petal * (0.65 + 0.35 * clamp(aVert.y * 2.5 + 0.5, 0.0, 1.0)) * groundLight(0.62, 0.9);
  gl_Position = projectWin(wp, meadowCam(elev), meadowTilt(elev), ZNEAR, ZFAR);
}
`;

export const MEADOW_FLOWER_FRAG = MEADOW_GRASS_FRAG;

// Cypresses and hedgerow shrubs share one small lathe; everything is lit per vertex.
export const MEADOW_CYPRESS_VERT = VERTEX_HEADER + palette("") + MEADOW_TERR_GLSL + MEADOW_PALETTE_GLSL + `
layout(location = 0) in vec3 aVert;      // lathe point: x/z on the unit circle, y: height t
layout(location = 1) in vec4 aInst;      // x: worldX, y: worldZ, z: height, w: radius
layout(location = 2) in vec4 aVar;       // x: hueSeed, y: lean, z: shrub, w: unused
out vec3 vColor;
void main(){
  meadowPalette();
  float elev = uWin.w, t = aVert.y;
  // every tier of every plant swells, shrinks and shifts on its own
  float tier = hash21(vec2(float(gl_VertexID) + 0.5, floor(aVar.x * 977.0)));
  float flame = (0.42 + 1.55 * sqrt(t)) * (1.0 - 0.94 * t * sqrt(t)), bush = sqrt(max(1.0 - t * t, 0.0)) * (0.80 + 0.20 * ss(0.0, 0.3, t));
  float wide = aInst.w * mix(flame * 0.74, bush, aVar.z) * mix(0.70, 1.30, tier) * (1.0 + aVar.z * (0.9 * tier - 0.35));
  float tall = t + (tier - 0.5) * mix(0.07, 0.62, aVar.z) * ss(0.0, 0.2, t) * step(t, 0.99);
  vec3 wp = vec3(aInst.x, valleyH(aInst.xy) - 0.15 - 0.22 * aVar.z * aInst.z, aInst.y);
  // crowns bow as the same fronts pass, rooted at the foot, then rock on their own
  float along = windAlong(aInst.xy), gust = sweepAt(along, windAcross(aInst.xy));
  float bow = mix(0.045, 0.110, aVar.z) * gust + mix(0.008, 0.022, aVar.z) * sin(uTime * 2.3 + aVar.x * 17.0 - along * 0.4);
  wp += vec3(aVert.x * wide + aVar.y * t * t * aInst.z, tall * aInst.z, aVert.z * wide);
  wp.xz += WIND * (bow * t * t * aInst.z);
  vec3 n = normalize(vec3(aVert.x, 0.18 + mix(0.5, 1.3, aVar.z) * t * t + 0.5 * (tier - 0.5), aVert.z));
  float sun = max(dot(n, normalize(uKeyDir + vec3(0.0, 0.0, -0.35))), 0.0);
  // evergreens stay the dark anchor of every season
  vec3 alb = mix(vec3(0.016, 0.058, 0.036), vec3(0.030, 0.080, 0.042), aVar.x);
  alb = mix(alb, mix(pDeep, pMid, (0.25 + 0.75 * t) * aVar.x) * 0.80, aVar.z);
  alb *= mix(0.62, 0.40, aVar.z) + mix(0.76, 1.20, aVar.z) * tier; // needles catch and lose the light tier by tier
  alb = mix(alb, pSnow, (0.12 * pSeason.x + 0.22 * pSeason.y) * ss(0.35, 0.95, n.y + 0.5 * aVert.x + 0.3 * t));
  vec3 col = alb * (pKey * (0.07 + 1.70 * sun * sun) + pSky * (0.45 + 0.75 * t)) * mix(1.0, ss(-0.15, 0.75, t), 0.75 * aVar.z);
  vColor = air(col, pMist, aInst.y);
  gl_Position = projectWin(wp, meadowCam(elev), meadowTilt(elev), ZNEAR, ZFAR);
}
`;
export const MEADOW_CYPRESS_FRAG = MEADOW_GRASS_FRAG;

// Long raking shadows, multiplied over the slope the trees stand on.
export const MEADOW_SHADOW_VERT = GL3_COMMON_HEADER + STAGE_WEATHER_UNIFORMS + MEADOW_TERR_GLSL + `
layout(location = 0) in vec2 aQuad;
layout(location = 1) in vec4 aInst;
layout(location = 2) in vec4 aVar;
out vec2 vUv;
out float vFade;
void main(){
  float elev = uWin.w, along = 0.5 + 0.5 * aQuad.y;
  vec2 away = -normalize(uKeyDir.xz + vec2(0.0, 1e-4));
  float reach = aInst.z * min(length(uKeyDir.xz) / max(uKeyDir.y, 0.05), 3.4);
  vec2 xz = aInst.xy + away * (along * reach - 0.2) + vec2(-away.y, away.x) * aQuad.x * max(1.35 * aInst.w, 0.0055 * aInst.y);
  vec3 wp = vec3(xz.x, valleyH(xz) + 0.03, xz.y);
  vUv = vec2(aQuad.x, along);
  vFade = 0.62 * (1.0 - 0.75 * ss(80.0, 135.0, aInst.y)) * (1.0 - 0.85 * uAtmosphereExt.y) * (1.0 - 0.7 * uMisc.y);
  gl_Position = projectWin(wp, meadowCam(elev), meadowTilt(elev), ZNEAR, ZFAR);
}
`;
export const MEADOW_SHADOW_FRAG = GL3_COMMON_HEADER + `
in vec2 vUv;
in float vFade;
out vec4 outColor;
void main(){
  float w = 0.30 + 0.70 * ss(1.0, 0.25, vUv.y);
  float a = vFade * ss(1.0, 0.45, abs(vUv.x) / w) * ss(1.0, 0.35, vUv.y);
  outColor = vec4(mix(vec3(1.0), vec3(0.42, 0.52, 0.62), a), 1.0);
}
`;

export const MOTE_VERT = GL3_COMMON_HEADER + [
  "layout(location = 0) in vec2 aQuad;",      // -1..1 billboard quad
  "layout(location = 1) in vec4 aInstPos;",   // x, baseY, z, size
  "layout(location = 2) in vec4 aInstVar;",   // x: phase, y: speed, z: amp, w: tint
  "uniform vec3 uCamPos;",
  "uniform float uTilt;",
  "uniform float uZFar;",
  "out vec2 vUv;",
  "out float vBlink;",
  "out float vTint;",
  "void main(){",
  "  float ph = aInstVar.x * 40.0 + uTime * aInstVar.y;",
  "  vec3 wp = vec3(",
  "    aInstPos.x + sin(ph * 0.7) * aInstVar.z,",
  "    aInstPos.y + cos(ph * 0.9) * (aInstVar.z * 0.55),",
  "    aInstPos.z + sin(ph * 0.5 + 1.3) * aInstVar.z",
  "  );",
  "  vec4 clip = projectWin(wp, uCamPos, uTilt, 0.15, uZFar);",
  "  float pxScale = aInstPos.w * (1.0 + 0.6 * uMisc.y);",
  "  float wCss = max(1.0, uRes.x / uDpr);",
  "  float hCss = max(1.0, uRes.y / uDpr);",
  "  clip.xy += aQuad * vec2(2.0 * F * uWin.y / wCss, 2.0 * F * uWin.y / hCss) * pxScale;",
  "  gl_Position = clip;",
  "  vUv = aQuad;",
  "  vBlink = ss(0.05, 1.0, sin(uTime * (0.9 + aInstVar.y * 1.4) + aInstVar.x * 55.0));",
  "  vTint = aInstVar.w;",
  "}"
].join("\n");

export const MOTE_FRAG = GL3_COMMON_HEADER + STAGE_WEATHER_UNIFORMS + [
  "in vec2 vUv;",
  "in float vBlink;",
  "in float vTint;",
  "out vec4 outColor;",
  "void main(){",
  "  float r2 = dot(vUv, vUv);",
  "  if (r2 > 1.0) discard;",
  "  float glow = exp(-r2 * 4.8);",
  "  float night = uMisc.y;",
  "  // fireflies sleep through winter; only faint drifting glints remain over snow",
  "  float awake = 1.0 - 0.94 * ss(0.20, 0.55, uWeatherEnv.y);",
  "  vec3 firefly = mix(vec3(1.0, 0.84, 0.28), vec3(0.75, 1.0, 0.35), vTint) * glow * (0.35 + 0.85 * vBlink) * night * 1.35 * awake;",
  "  vec3 pollen = vec3(1.0, 0.96, 0.82) * exp(-r2 * 9.0) * (0.2 + 0.4 * vBlink) * (1.0 - night) * 0.42;",
  "  outColor = vec4(firefly + pollen, 1.0);",
  "}"
].join("\n");
