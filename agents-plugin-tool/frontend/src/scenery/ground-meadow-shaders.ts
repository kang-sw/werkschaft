import { GALLERY_LIGHT, GALLERY_NOISE } from './gallery-atmosphere.ts';
import { SKY_BASE_GLSL } from './sky-shaders.ts';

export const MEADOW_WIND = `
// Shared broad rolling wind-gust field driven directly by sky-base uWindVec.
float meadowWindWave(vec2 xz, vec4 windVec) {
  float spd = windVec.z;
  float t = windVec.w;
  vec2 wDir = spd > 0.05 ? windVec.xy / spd : vec2(0.85, -0.52);
  vec2 perp = vec2(-wDir.y, wDir.x);
  float along = dot(xz, wDir);
  float across = dot(xz, perp);
  float warp = mVnoise(xz * 0.035 - wDir * t * 0.08) * 3.4;
  float w1 = sin(along * 0.145 - t * (0.85 + spd * 0.24) + warp);
  float w2 = sin(along * 0.062 + across * 0.048 - t * (0.45 + spd * 0.13) + 1.7);
  return clamp(0.5 + 0.34 * w1 + 0.22 * w2, 0.0, 1.0);
}
`;

export const MEADOW_COMMON_GLSL = `
${GALLERY_LIGHT}
float mFbm2(vec2 p) {
  float s = 0.0, a = 0.5;
  for (int i = 0; i < 4; ++i) {
    s += a * mVnoise(p);
    p = mat2(0.80, -0.60, 0.60, 0.80) * p * 2.03 + vec2(17.1, 31.7);
    a *= 0.5;
  }
  return s;
}
float mFbm2Lo(vec2 p) {
  float s = 0.5 * mVnoise(p);
  p = mat2(0.80, -0.60, 0.60, 0.80) * p * 2.05 + vec2(11.3, 23.1);
  s += 0.25 * mVnoise(p);
  return s / 0.75;
}
// Value noise with its analytic gradient in yz. Relief and ripples bend their
// normals inside a branch, free of screen-space derivatives.
vec3 mNoiseD(vec2 p) {
  vec2 i = floor(p), f = p - i;
  vec2 u = f * f * (3.0 - 2.0 * f), du = 6.0 * f * (1.0 - f);
  float a = mHash(i), b = mHash(i + vec2(1.0, 0.0));
  float c = mHash(i + vec2(0.0, 1.0)), d = mHash(i + vec2(1.0, 1.0));
  vec2 k = vec2(b - a, c - a);
  float m = a - b - c + d;
  return vec3(a + dot(k, u) + m * u.x * u.y, du * (k + m * u.yx));
}
const vec3 SNOW_ALBEDO = vec3(0.75, 0.82, 0.94);
// Around noon the sun stands behind the range, which would leave every slope
// in view flat. Swing its light towards the side, and let a low sun be.
vec3 slopeSun() {
  return normalize(uSunDir + vec3(-0.10, 0.0, 0.78) * smoothstep(0.18, 0.52, uSunDir.y));
}
// Rock, scrub, forest and snow by altitude band. The lake calls this for the
// baked mirror, so slopes and reflections change together with the season.
vec3 alpineAlbedo(float band, float range, float up, float grain, out float snow, out float wood) {
  float winter = uWeatherEnv.y;
  float line = mix(625.0, 30.0, winter);
  float hold = smoothstep(0.38 + 0.14 * winter, 0.62 + 0.13 * winter, up + 0.30 * (grain - 0.5));
  float high = smoothstep(line + 120.0, line + 480.0, band);
  snow = smoothstep(line - 30.0, line + 44.0, band) * mix(hold, 1.0, (0.36 - 0.22 * winter) * high);
  // Low down, trees and shrubs hold on to all but the steepest faces.
  // The foothills by the lake are sheltered and stay wooded up to their crests.
  float low = band - 110.0 * (1.0 - smoothstep(1500.0, 2100.0, range));
  float grip = up + 0.52 * (1.0 - smoothstep(150.0, 390.0, low));
  wood = (1.0 - smoothstep(235.0, 350.0, low + 80.0 * (grain - 0.5))) * smoothstep(0.42, 0.60, grip);
  float scrub = (1.0 - smoothstep(310.0, 540.0, low)) * smoothstep(0.46, 0.76, grip);
  vec3 rock = mix(vec3(0.032, 0.038, 0.054), vec3(0.205, 0.194, 0.190), grain * (0.25 + 0.75 * grain));
  rock *= mix(vec3(0.58, 0.64, 0.56), vec3(1.0), smoothstep(230.0, 470.0, band));
  vec3 c = mix(rock, vec3(0.040, 0.064, 0.027) * mix(vec3(1.0), uSeasonTint.rgb, 0.7), 0.82 * scrub);
  c = mix(c, vec3(0.013, 0.036, 0.025), wood);
  snow *= 1.0 - 0.80 * wood;
  return mix(c, SNOW_ALBEDO, snow);
}
// One conifer for the whole valley. The standing trees and the canopy drawn on
// the slopes share this colour, light and haze, so they read as one forest.
// high runs from the skirt to the tip, spray from the inner boughs outwards.
vec3 coniferTone(float tree, float stand, float high, float spray) {
  vec3 c = mix(vec3(0.007, 0.022, 0.019), vec3(0.036, 0.066, 0.024), 0.36 * tree + 0.64 * stand);
  if (uSeasonTint.w < 0.5) c *= vec3(1.12, 1.18, 0.94);
  // Stands of larch turn gold between the evergreens.
  if (uSeasonTint.w > 1.5 && uSeasonTint.w < 2.5) c = mix(c, vec3(0.170, 0.098, 0.018), 0.80 * smoothstep(0.54, 0.66, 0.62 * stand + 0.38 * tree));
  float powder = uWeatherEnv.y * smoothstep(0.36, 1.02, 0.50 * high + 0.42 * spray + 0.22 * tree);
  return mix(c, SNOW_ALBEDO * 0.62, 0.56 * powder);
}
// The slope ng decides whether a stand sees the sun at all, the crown normal n
// only models the tree. Against the light, just the tips catch a thin rim.
vec3 coniferLight(vec3 alb, vec3 n, vec3 ng, vec3 p, vec3 ray, float high, float ao, float sh, vec3 sun, vec3 ambient) {
  float lowSun = 1.0 - smoothstep(0.16, 0.45, uSunDir.y);
  vec3 side = slopeSun();
  float shelter = 1.0 - 0.69 * lowSun * (1.0 - smoothstep(65.0, 550.0, p.y));
  float key = clamp((dot(n, side) + 0.22) / 1.22, 0.0, 1.0) * smoothstep(-0.30, 0.30, dot(ng, side)) * shelter;
  float rim = max(dot(ray, uSunDir), 0.0) * high;
  rim *= rim * rim * shelter;
  vec3 fill = mix(ambient * vec3(0.74, 0.96, 1.16), vec3(0.20, 0.26, 0.49), lowSun * 0.52 * (1.0 - uAtmosphereExt.z));
  vec3 c = alb * (fill * (0.20 + 0.62 * ao) + sun * ((0.66 * key * ao + 0.10 * rim) * sh) + vec3(0.55, 0.68, 0.96) * uWeatherEnv.w);
  return c * mix(vec3(1.0), vec3(0.55, 0.75, 1.06), uAtmosphereExt.z);
}
// Air between the slopes scatters the deep blue overhead, not the pale rim of
// the sky. Under a low sun the valley lies in shade up to the peaks. Its own
// air turns blue there, while the haze above still glows with the sun.
vec3 slopeAir(vec3 col, vec3 p, vec3 eye, float dist, float keep) {
  float lowSun = 1.0 - smoothstep(0.16, 0.45, uSunDir.y);
  float clear = 1.0 - uAtmosphereExt.x;
  vec3 air = mix(applyAerialPerspective(col, p, eye), col, keep * clear);
  clear *= (1.0 - uAtmosphereExt.z) * (1.0 - smoothstep(90.0, mix(760.0, 480.0, lowSun), p.y));
  vec3 tint = mix(vec3(0.56, 0.86, 1.10), vec3(1.0), max(0.75 * uAtmosphereExt.y, lowSun));
  air *= mix(vec3(1.0), tint, clear * smoothstep(40.0, 1500.0, dist));
  vec3 shade = mix(col, vec3(0.046, 0.060, 0.112), 1.0 - exp(-0.00050 * dist));
  return mix(air, shade, 0.84 * lowSun * clear * smoothstep(40.0, 420.0, dist));
}
// Thin, broken inversion layer over the valley floor, then the open air. Rock
// facets and dark timber keep part of their own contrast through the haze.
vec3 valleyAir(vec3 col, vec3 p, vec3 eye, float dist, float mass, float keep) {
  float mist = smoothstep(900.0, 2600.0, dist) * exp(-max(p.y, 0.0) * 0.0075);
  float lowSun = 1.0 - smoothstep(0.16, 0.45, uSunDir.y);
  col = mix(col, uGroundFog.rgb, mist * (0.10 + 0.14 * uAtmosphereExt.y + 0.06 * lowSun) * (0.5 + mass));
  return slopeAir(col, p, eye, dist, keep);
}
// Glacial flour scatters aqua over the shallows and teal over the basin.
vec3 waterBody(float depth) {
  float murk = clamp(uAtmosphereExt.y * 0.62 + uWeatherEnv.y * 0.20, 0.0, 0.75);
  vec3 shallow = mix(vec3(0.010, 0.098, 0.132), vec3(0.034, 0.088, 0.112), murk);
  vec3 deep = mix(vec3(0.0015, 0.034, 0.074), vec3(0.010, 0.034, 0.058), murk);
  return mix(deep, shallow, exp(-0.40 * depth));
}
// Natural realistic alpine meadow palette (olive, emerald hollows, sunlit yellow-green, muted sage, ochre dry patches).
vec3 meadowPatchColor(vec2 xz) {
  float pMacro = mFbm2Lo(xz * 0.024 + vec2(4.2, -7.1));
  float pMid = mFbm2Lo(xz * 0.095 + vec2(-13.4, 6.8));
  float pDry = smoothstep(0.61, 0.79, pMacro * 0.72 + pMid * 0.28);
  vec3 deepHollow = vec3(0.019, 0.060, 0.037);
  vec3 highlandGreen = vec3(0.044, 0.124, 0.058);
  vec3 sunlitOlive = vec3(0.113, 0.170, 0.063);
  vec3 mutedSage = vec3(0.105, 0.136, 0.072);
  vec3 ochreDry = vec3(0.225, 0.172, 0.062);
  vec3 col = mix(deepHollow, highlandGreen, smoothstep(0.22, 0.72, pMacro));
  col = mix(col, sunlitOlive, smoothstep(0.46, 0.86, pMid) * 0.58);
  col = mix(col, mutedSage, smoothstep(0.56, 0.88, 1.0 - pMacro) * 0.36);
  col = mix(col, ochreDry, pDry * 0.52);
  return col;
}
// Seasonal alpine meadow transform driven by sky-base uSeasonTint (0 spring, 1 summer, 2 autumn, 3 winter).
vec3 applySeasonMeadow(vec3 col, vec2 xz, float tipFactor) {
  float sid = uSeasonTint.w;
  vec3 c = col * uSeasonTint.rgb;
  if (sid < 0.5) {
    // Spring: fresh vibrant green + delicate wildflower flecks (buttercup yellow & alpine lavender-white).
    float wf = mVnoise(xz * 0.72 + vec2(5.1, -3.7));
    float wf2 = mVnoise(xz * 1.45 - vec2(9.2, 6.4));
    float bloom = smoothstep(0.76, 0.90, wf * 0.62 + wf2 * 0.38) * smoothstep(0.35, 0.90, tipFactor);
    vec3 flowerCol = mix(vec3(0.46, 0.39, 0.08), vec3(0.38, 0.34, 0.44), step(0.56, wf2));
    c = mix(c, flowerCol, bloom * 0.65);
  } else if (sid > 1.5 && sid < 2.5) {
    // Autumn: warm golden ochre, amber sedge & russet heather sweeps.
    float patchA = mFbm2Lo(xz * 0.022 + vec2(-6.3, 11.4));
    vec3 goldOchre = vec3(0.265, 0.162, 0.042);
    vec3 russet = vec3(0.205, 0.088, 0.032);
    vec3 autTarget = mix(russet, goldOchre, smoothstep(0.25, 0.78, patchA));
    c = mix(c, autTarget * (0.72 + 0.58 * tipFactor), 0.54 + 0.24 * tipFactor);
  } else if (sid > 2.5) {
    // Winter: dormant muted straw/sage under frost & snow cover.
    float l = dot(c, vec3(0.2126, 0.7152, 0.0722));
    c = mix(vec3(l) * vec3(0.95, 0.92, 0.84), c, 0.42);
  }
  return c;
}
${MEADOW_WIND}
// Keep the outer ripple inside its cell, so a single lookup suffices.
vec2 rainRipple(vec2 p, float t) {
  vec2 cell = floor(p);
  vec2 seed = vec2(mHash(cell), mHash(cell + 17.0));
  float phase = fract(t * (1.25 + 0.75 * seed.x) + seed.y);
  vec2 delta = fract(p) - 0.5 - (seed - 0.5) * 0.24;
  float d = length(delta);
  float ring = d - phase * 0.34;
  float env = (1.0 - phase) * smoothstep(0.0, 0.13, phase) * (1.0 - smoothstep(0.30, 0.38, d));
  return (delta / max(d, 0.015)) * (cos(ring * 36.0) * exp(-ring * ring * 122.0) * env);
}
`;

// ---------------------------------------------------------------------------
// 1. Terrain, Lakebed & Beach Stone Shaders (2 Draw Calls)
// ---------------------------------------------------------------------------
export const TERRAIN_VS = `#version 300 es
precision highp float;
layout(location = 0) in vec3 aPos;
layout(location = 1) in vec3 aNor;
layout(location = 2) in float aAO;
uniform mat4 uViewProj;
uniform vec3 uCamPos;
out vec3 vWorld;
out vec3 vNormal;
out float vAO;

// Height at which the eye sees a point under water. Refraction lifts the bed
// towards the surface, the more so at a grazing angle. Without it the shelf
// falls away below the line of sight and ends in a hard edge of deep water.
float apparentHeight(vec3 p) {
  float r = distance(p.xz, uCamPos.xz), x = r;
  for (int i = 0; i < 3; ++i) {
    float s = 0.75 * x / sqrt(x * x + uCamPos.y * uCamPos.y);
    x = max(r + p.y * s / sqrt(1.0 - s * s), 0.05 * r);
  }
  float lifted = max((x - r) * uCamPos.y / x, p.y);
  // Stones in the first half metre keep most of their height. Far from the
  // beach the mesh is too coarse for the waterline to stay put.
  return mix(lifted, p.y, max(exp(0.9 * p.y), smoothstep(110.0, 170.0, r)));
}

void main() {
  vWorld = aPos;
  vNormal = aNor;
  vAO = aAO;
  float y = aPos.y < 0.0 ? apparentHeight(aPos) : aPos.y;
  gl_Position = uViewProj * vec4(aPos.x, y, aPos.z, 1.0);
}`;

export const TERRAIN_FS = `#version 300 es
precision highp float;
precision highp int;
precision highp sampler2D;
${SKY_BASE_GLSL}
${MEADOW_COMMON_GLSL}

uniform vec3 uCamPos;
uniform vec3 uSunColor;
uniform vec3 uAmbientColor;
in vec3 vWorld;
in vec3 vNormal;
in float vAO;
out vec4 oFrag;

float meadowFibres(vec2 field, float footprint, float nearGrass) {
  // Group the strands into soft fans. Fade each octave as its cells
  // shrink below one pixel. Only the lighting moves with the wind.
  float fan = mVnoise(field * vec2(116.0, 63.0)) - 0.5;
  field.x += 0.0036 * fan - 0.14 * field.y;
  float tuft = mVnoise(field * vec2(455.0, 168.0)) - 0.5;
  float fibre = mVnoise(field * vec2(958.0, 452.0) + 0.56 * tuft) - 0.5;
  float fine = 1.0 - smoothstep(0.55, 1.25, 958.0 * footprint);
  float medium = 1.0 - smoothstep(0.55, 1.25, 455.0 * footprint);
  return 0.13 * fan + (0.24 + 0.15 * nearGrass) * medium * tuft + 0.64 * fine * fibre;
}

// Upright crowns planted in rows about the fixed eye. The pixel sees the slope
// at some range, and every row in front of that point may cover it with a tree:
// climb converts range behind a row to metres up its crowns, lean does the same
// for the slope across the view. Rows run from near to far, so crowns overlap
// like a real stand. Trees grow with the cube root of their range, which keeps
// a true sense of scale and lets the farthest flanks close into plain velvet.
// Returns height within the crown, position across it, tree tone and coverage.
vec4 canopyRows(float azimuth, float range, float climb, float lean, float dense, float metres) {
  float root = pow(range, 0.333333), wide = 0.52 * root, tall = 2.75 * wide;
  float at = 1.45 * root * root, last = floor(at), open = 1.0;
  float fit = smoothstep(1.2, 3.0, wide / metres);
  vec4 sum = vec4(0.0);
  // Metres climbed from one row to the next, about two crowns apart.
  float rise = climb * 1.034 * root;
  float notch = smoothstep(4.0, 9.0, wide / metres);
  at -= last;
  if (fit > 0.0) for (float i = min(floor(tall / rise) + 1.0, 6.0); i >= 0.0; --i) {
    if (rise * (at + i - 0.9) > tall) continue;
    float row = last - i;
    float u = azimuth * row * 1.844 + fract(row * row * 0.3819), column = floor(u);
    vec4 r = fract(mHash(vec2(column, row)) * vec4(1.0, 64.0, 4096.0, 262144.0));
    // Trees dwindle to saplings before a stand ends.
    float size = (0.32 + 0.68 * r.x) * smoothstep(0.62 * r.w, 0.62 * r.w + 0.34, dense);
    float reach = wide * (0.13 + 0.21 * size);
    float across = (u - column - 0.5) * wide * 0.72 - (r.y - 0.5) * (0.72 * wide - 2.0 * reach);
    float high = (rise * (at + i - 0.9 * r.z) + lean * across) / max(tall * size, 0.01);
    if (high < 0.0 || high > 1.0) continue;
    reach *= (1.0 - high) * (1.0 + notch * (0.16 - 0.40 * fract(high * 6.0 + r.y)));
    float cover = open * clamp((reach - abs(across)) / metres + 0.5, 0.0, 1.0);
    sum += cover * vec4(high, across / max(reach, metres), r.x, 1.0);
    open -= cover;
    if (open < 0.08) break;
  }
  // Deeper boughs close the gaps between the crowns.
  sum += open * smoothstep(0.30, 0.68, dense) * vec4(0.14, 0.0, 0.35, 1.0);
  return mix(vec4(0.45, 0.0, 0.5, 1.0) * 0.94 * smoothstep(0.1, 0.6, dense), sum, fit);
}

// Slate, granite, ochre and a few pale quartz cobbles.
vec3 stoneTone(float id) {
  vec3 c = mix(vec3(0.082, 0.077, 0.070), vec3(0.345, 0.316, 0.268), id * (0.35 + 0.65 * id));
  float k = fract(id * 17.3);
  c = mix(c, c * vec3(1.26, 0.98, 0.68) + 0.008, step(0.70, k));
  return mix(c, vec3(0.36, 0.36, 0.35), step(0.955, k));
}

// Turf between the trees, from damp hollows to sunlit olive.
vec3 pastureTone(vec2 xz, float mass, float broad, float stands) {
  vec3 c = mix(vec3(0.018, 0.054, 0.027), vec3(0.062, 0.100, 0.034), smoothstep(0.15, 0.84, broad + 0.24 * (mass - 0.5)));
  return applySeasonMeadow(c * (0.86 + 0.36 * stands), xz, 0.35);
}
vec3 pastureTone(vec2 xz) {
  return pastureTone(xz, mFbm2Lo(xz * 0.003), mFbm2Lo(xz * 0.008 + 3.7), mVnoise(xz * 0.021));
}

// One rounded pebble per jittered cell. Stacked from fine to coarse, the
// layers cover each other like river gravel at one hash apiece. Each layer
// settles into its mean tone before its cells shrink below a few pixels.
void pebbles(vec2 p, float size, float salt, float fill, float span, inout vec3 n, inout vec3 alb, inout float ao) {
  float sharp = 1.0 - smoothstep(0.16, 0.46, span / size);
  if (sharp <= 0.0) return;
  vec2 s = p / size + salt;
  uvec2 k = uvec2(ivec2(floor(s)) + ivec2(16777216)) * uvec2(1597334673u, 3812015801u);
  uint h = (k.x ^ k.y) * 1597334673u;
  h ^= h >> 15;
  vec4 r = vec4(uvec4(h, h >> 8, h >> 16, h >> 24) & 255u) / 255.0;
  if (r.w > fill) return;
  vec2 d = fract(s) - 0.5 - (r.xy - 0.5) * 0.24;
  vec2 e = normalize(r.yz - 0.473);
  vec2 l = vec2(dot(d, e), 1.32 * (e.x * d.y - e.y * d.x));
  float rad = 0.33 + 0.09 * r.x;
  float q = length(l) / rad;
  ao *= 1.0 - 0.58 * sharp * (1.0 - smoothstep(0.92, 1.42, q));
  float inside = sharp * (1.0 - smoothstep(1.0 - min(0.5, 1.3 * span / (size * rad)), 1.0, q));
  if (inside <= 0.0) return;
  vec2 t = (l.x * e + l.y * vec2(-e.y, e.x)) / rad;
  float q4 = q * q * q * q;
  n = normalize(mix(n, vec3(t.x * (0.35 + 0.75 * q4), 1.0, t.y * (0.35 + 0.75 * q4)), inside));
  ao = mix(ao, 1.0 - 0.42 * q4, inside);
  alb = mix(alb, stoneTone(fract(r.z + r.x * 3.7)), inside);
}

void main() {
  vec3 p = vWorld;
  vec3 ng = normalize(vNormal);
  vec3 toP = p - uCamPos;
  float dist = length(toP);
  vec3 ray = toP / dist;
  // Use angular coordinates about the fixed gallery eye. At grazing
  // angles a metre of ground can project to a fraction of a pixel, while
  // the upright fibres above it are still several pixels tall. The field
  // stays anchored to the valley through camera pan and resize.
  vec2 field = vec2(2.0 * ray.x / max(1.0 - ray.z, 0.5), ray.y);
  // Screen derivatives stay ahead of every branch.
  vec2 pixel = fwidth(field);
  vec3 px = dFdx(p), py = dFdy(p), facet = cross(px, py);
  float span = length(abs(px.xz) + abs(py.xz));
  float footprint = max(pixel.x, pixel.y);

  float wet = uWeatherEnv.x;
  float winter = uWeatherEnv.y;
  float night = uAtmosphereExt.z;
  // Light and haze reach the lake bed through the point on the water above it.
  // Judged at the bed itself, both would jump where the shelf hides the basin.
  vec3 above = p.y < 0.0 ? uCamPos + ray * min(dist, uCamPos.y / max(-ray.y, 1e-4)) : p;
  float sh = sampleCloudShadow(above.xz);
  float lowSun = 1.0 - smoothstep(0.16, 0.45, uSunDir.y);
  // Cool open shade below the sun line.
  vec3 fill = mix(uAmbientColor, vec3(0.20, 0.26, 0.49), lowSun * 0.52 * (1.0 - night));
  vec3 flash = vec3(0.55, 0.68, 0.96) * uWeatherEnv.w;
  vec3 body = uSunColor * (max(uSunDir.y, 0.0) * sh * 0.30) + fill * 0.58 + flash * 0.5;
  float depth = -p.y;
  vec3 col;

  if (depth > 4.6) {
    // Nothing of the bed survives this much water.
    col = waterBody(depth) * body;
  } else if ((dist < 66.0 && depth < 3.4) || vAO > 1.5) {
    // Pebble beach, its submerged shelf and the loose cobbles on both.
    float t = uWindVec.w;
    vec2 q = p.xz;
    float caustic = 0.0;
    if (depth > 0.0) {
      float a = mVnoise(q * 2.1 + vec2(0.34, 0.21) * t), b = mVnoise(q * 3.3 - vec2(0.19, 0.31) * t);
      q += vec2(a - 0.5, b - 0.5) * (0.16 * min(depth, 1.0));
      caustic = pow(1.0 - abs(a + b - 1.0), 9.0) * exp(-0.70 * depth) * smoothstep(0.03, 0.30, depth) * (1.0 - smoothstep(14.0, 44.0, dist));
    }
    float grit = mVnoise(q * 1.3);
    vec3 n = ng, alb;
    vec3 sun = uSunDir;
    float ao, soil = 0.0;
    if (vAO > 1.5) {
      float tone = floor(vAO * 0.5);
      ao = vAO - 2.0 * tone;
      float detail = 1.0 - smoothstep(0.003, 0.011, span);
      float mottle = mVnoise(q * 6.0 + vec2(p.y * 7.0, tone));
      float speck = detail > 0.0 ? mVnoise(q * 58.0 + p.y * 41.0) : 0.5;
      alb = stoneTone(fract(tone * 0.6180)) * (0.76 + 0.40 * mottle + (0.30 * speck - 0.15) * detail);
    } else {
      ao = 0.86;
      alb = vec3(0.150, 0.146, 0.135) * (0.62 + 0.56 * grit);
      pebbles(q, 0.115, 3.7, 1.0, span, n, alb, ao);
      pebbles(q, 0.200, 9.2, 0.86, span, n, alb, ao);
      pebbles(q * mat2(0.8, -0.6, 0.6, 0.8), 0.370, 5.1, 0.62, span, n, alb, ao);
      soil = smoothstep(0.66, 1.04, p.y + 0.42 * (grit - 0.5));
      if (soil > 0.0) {
        float nap = meadowFibres(field * 0.35, footprint * 0.35, 1.0);
        vec3 turf = applySeasonMeadow(mix(vec3(0.044, 0.066, 0.027), vec3(0.060, 0.118, 0.042), grit), p.xz, 0.3);
        turf *= 0.86 + 0.62 * nap;
        // Meet the hillside branch in the same tone, nap and key light.
        float far = smoothstep(20.0, 62.0, dist);
        if (far > 0.0) {
          turf = mix(turf, pastureTone(p.xz) * (1.16 + meadowFibres(field, footprint, 1.0)), far);
          sun = normalize(mix(sun, slopeSun(), soil * far));
        }
        alb = mix(alb, turf, soil);
        n = normalize(mix(n, ng, soil));
      }
    }
    // Lapping water keeps a dark, glossy band of stones above the line.
    float lap = 0.075 + 0.05 * grit + 0.012 * sin(0.9 * t + 1.7 * p.x + 5.0 * grit);
    float damp = max(1.0 - smoothstep(lap, lap + 0.075, p.y), wet * 0.8);
    alb *= 1.0 - (depth > 0.0 ? 0.46 : 0.40) * damp;
    float snow = winter * smoothstep(0.12, 0.40, p.y) * smoothstep(0.90 - 0.62 * winter, 1.16 - 0.52 * winter, n.y * (0.62 + 0.38 * ao) + 0.42 * (grit - 0.5));
    alb = mix(alb, SNOW_ALBEDO, snow * 0.94);
    float key = max(dot(n, sun), 0.0) * smoothstep(-0.05, 0.25, dot(ng, sun)) * sh;
    col = alb * (fill * (0.22 + 0.60 * ao) * (0.72 + 0.28 * n.y) + uSunColor * (0.50 * key * mix(ao, 1.0, 0.30)) * (0.88 + 1.1 * caustic) + flash);
    if (depth < 0.0) {
      float gloss = pow(max(dot(n, normalize(uSunDir - ray)), 0.0), 46.0);
      float rim = pow(1.0 - max(-dot(n, ray), 0.0), 4.0);
      col += (uSunColor * (0.050 * gloss * sh) + uAmbientColor * (0.09 * rim)) * (damp * ao * (1.0 - snow) * (1.0 - soil));
    }
  } else if (depth > 0.0) {
    // Beyond the pebbles the bed keeps their mean tone and light. It darkens
    // into the bank, so the waterline never shows a pale, broken edge.
    col = mix(vec3(0.026, 0.036, 0.027), vec3(0.100, 0.097, 0.090), smoothstep(0.05, 0.75, depth)) * (fill * 0.74 + uSunColor * (0.40 * max(uSunDir.y, 0.0) * sh));
  } else {
    // Slopes. Slanted strata and gullies share one erosion field, which sets
    // the snow boundary, the cliff normals and the shaded rock faces.
    float metres = dist * footprint;
    float mass = mVnoise(p.xz * 0.0041);
    float hollow = 1.0 - vAO;
    float ero = 0.0, rib = 0.0;
    vec3 n = ng;
    float crag = smoothstep(120.0, 330.0, p.y);
    // Forest hides the lower slopes, so the relief sets in above them.
    float bare = smoothstep(80.0, 170.0, p.y);
    if (bare > 0.0) {
      // The field stretches on faces along its blind axis. The central massif
      // and the ranges around it each turn that axis away from the fixed eye.
      float lean = dist > 3500.0 || p.x > 1200.0 ? 0.39 : -0.12;
      vec2 q = vec2(p.x + lean * p.z + 0.46 * p.y, p.y - 0.23 * p.z) * vec2(0.0130, 0.0045);
      mat2 turn = mat2(1.0);
      vec2 slope = vec2(0.0);
      float a = 0.5, f = 1.0, cut = 0.5;
      for (int i = 0; i < 4; ++i) {
        // Hand each octave over to its mean before it falls below a pixel.
        float w = 1.0 - smoothstep(0.22, 0.62, metres * 0.0130 * f);
        if (w <= 0.0) { ero += a - 0.03125; rib += 0.94 * a - 0.029375; break; }
        vec3 v = mNoiseD(q);
        float s = 2.0 * v.x - 1.0, k = 1.0 - abs(s);
        ero += a * mix(0.5, v.x, w);
        rib += a * mix(0.47, k * k, w);
        slope += (v.yz * turn) * (-4.0 * cut * w * sign(s) * k);
        q = mat2(0.80, -0.60, 0.60, 0.80) * q * 2.03 + vec2(17.1, 31.7);
        turn = mat2(0.80, -0.60, 0.60, 0.80) * turn;
        // Finer gullies cut a little shallower than the broad ones.
        a *= 0.5; f *= 2.03; cut *= 0.86;
      }
      ero = mix(0.5, ero / 0.9375, bare);
      rib = mix(0.47, rib / 0.9375, bare);
      vec3 g = 29.0 * crag * (slope.x * 0.0130 * vec3(1.0, 0.46, lean) + slope.y * 0.0045 * vec3(0.0, 1.0, -0.23));
      n = normalize(ng - (g - ng * dot(g, ng)));
    } else { ero = 0.5; rib = 0.47; }
    // Snow and scrub both creep along the couloirs between the ribs.
    float band = p.y + 120.0 * (ero - 0.5) + 330.0 * (0.47 - rib) + 110.0 * (mass - 0.5) + 150.0 * crag * (hollow - 0.2);
    float snow, wood;
    vec3 alb = alpineAlbedo(band, dist, mix(ng.y, n.y, 0.55), ero, snow, wood);
    float pasture = (1.0 - smoothstep(190.0, 330.0, band)) * smoothstep(0.5, 0.83, ng.y);
    float forest = 0.0, stands = 0.5, fray = 0.5, nap = 0.0;
    float nearGrass = 1.0 - smoothstep(20.0, 205.0, dist);
    if (pasture > 0.0 || wood > 0.0) {
      stands = mVnoise(p.xz * 0.021);
      fray = mVnoise(p.xz * 0.063);
      float broad = 0.72 * mVnoise(p.xz * 0.0088 + 3.7) + 0.28 * fray;
      // Clearings open on the lake shore. The flanks above stay closed forest.
      float flank = smoothstep(230.0, 480.0, dist);
      float open = pasture * smoothstep(0.64, 0.80, broad - 0.34 * flank + 0.20 * (stands - 0.5) + 0.34 * exp(-p.y * 0.055) * (1.0 - smoothstep(240.0, 700.0, dist)));
      forest = wood * (1.0 - open);
      // Shaded litter under the trees. Close by, it shows between the trunks:
      // patchy moss, or the thinner snow of the forest floor.
      vec3 litter = mix(vec3(0.010, 0.022, 0.016), SNOW_ALBEDO * 0.16, 0.7 * winter);
      if (flank < 1.0) {
        float patchy = 0.6 * mVnoise(p.xz * 0.31) + 0.4 * mVnoise(p.xz * 1.13 + 5.0);
        vec3 moss = mix(vec3(0.010, 0.022, 0.012), vec3(0.036, 0.055, 0.020), patchy);
        litter = mix(mix(moss, SNOW_ALBEDO * (0.34 + 0.42 * patchy), 0.94 * winter), litter, flank);
        forest = mix(smoothstep(0.10, 0.90, forest + 0.9 * (patchy - 0.5)) * step(0.001, forest), forest, flank);
      }
      alb = mix(alb, litter, forest);
      snow *= 1.0 - 0.8 * forest;
      if (dist < 900.0 && open > 0.0) nap = meadowFibres(field, footprint, nearGrass);
      if (open > 0.0) {
        // A thin shingle strip separates turf and water along the bank.
        float bank = smoothstep(0.10, 0.95, p.y + 0.6 * (broad - 0.5));
        alb = mix(alb, mix(vec3(0.120, 0.116, 0.104), pastureTone(p.xz, mass, broad, stands), bank), open);
      }
      float drift = winter * smoothstep(0.52 - winter * 0.45, 0.82 - winter * 0.56, broad + 0.18 * (stands - 0.5));
      drift *= smoothstep(0.2, 0.9, p.y);
      snow = mix(snow, drift, open);
      alb = mix(alb, SNOW_ALBEDO, drift * open);
      nap *= open * (0.40 + 0.55 * nearGrass) * (1.0 - 0.42 * snow);
    }
    alb *= 1.0 - 0.30 * wet * (1.0 - snow);
    // Aretes between the bowls separate lit flanks from cool blue shade.
    vec3 side = slopeSun();
    float key = max(dot(n, side), 0.0) * smoothstep(-0.10, 0.22, dot(ng, side)) * sh;
    float ao = vAO * (0.50 + 0.50 * n.y) * mix(1.0, 1.44 - 0.94 * rib, crag);
    float valley = 1.0 - smoothstep(65.0, 550.0, p.y);
    float shelter = 1.0 - valley * lowSun * 0.69;
    // Rock out of the sun still turns towards the bright half of the sky.
    float turned = dot(n, normalize(vec3(-side.x, 0.7, -side.z)));
    col = alb * (fill * ((0.26 + 0.56 * ao) * mix(1.0, 0.62 + 0.95 * turned, crag)) + uSunColor * (0.54 * key * shelter) + flash);
    col += uSunColor * (0.022 * snow * crag * sh * smoothstep(0.15, 0.84, n.y));
    col += uAmbientColor * (0.030 * wet * (1.0 - snow) * crag);
    col *= (1.0 + nap) * mix(vec3(1.0), vec3(0.55, 0.75, 1.06), night);
    // Close to the water the spruce instances stand on the bare floor instead.
    float planted = smoothstep(0.02, 0.16, forest) * smoothstep(250.0, 470.0, dist), keep = 0.05 + 0.40 * crag;
    if (planted > 0.01) {
      // Stands fray at the edge and leave single trees in the clearings.
      planted *= smoothstep(0.12, 0.88, forest + 0.30 * (stands - 0.5) + 0.42 * (fray - 0.5));
      float flatRay = length(ray.xz);
      vec2 away = ray.xz / flatRay;
      vec3 across = vec3(-away.y, 0.0, away.x);
      // Facets can stand steeper than their smoothed normal. Trust the steeper
      // one, or crowns stretch into streaks up the slope.
      float climb = max(-dot(ng.xz, away) / ng.y, -dot(facet.xz, away) / (abs(facet.y) < 1e-6 ? 1e-6 : facet.y)) - ray.y / flatRay;
      float range = length(toP.xz);
      vec4 crown = canopyRows(field.x, range, clamp(climb, 0.25, 3.0), -dot(ng, across) / ng.y, planted * mix(0.78, 1.0, smoothstep(0.22, 0.62, stands)), metres);
      if (crown.w > 0.0) {
        crown.xyz /= crown.w;
        // Single crowns merge with range. The ribs and gullies of the slope
        // below then model the forest in broad planes of light and shade.
        float merge = smoothstep(350.0, 1900.0, range);
        vec3 lie = normalize(mix(ng, n, 0.75));
        vec3 bough = normalize(across * (0.95 * crown.y * (1.0 - 0.6 * merge)) + vec3(-away.x * 0.45, 0.50, -away.y * 0.45) + mix(0.45, 1.6, merge) * lie);
        float depthAO = vAO * mix(mix(0.20, 1.0, smoothstep(0.0, 0.72, crown.x)), 0.74, 0.62 * merge) * mix(1.0, 1.36 - 0.77 * rib, crag);
        vec3 tone = coniferTone(crown.z, stands, crown.x, 0.5 + 0.5 * abs(crown.y)) * (1.0 - 0.22 * wet);
        vec3 trees = coniferLight(tone, bough, lie, p, ray, crown.x, depthAO, sh, uSunColor, uAmbientColor);
        col = mix(col * (1.0 - 0.55 * planted), trees, crown.w);
        keep = mix(keep, 0.50, crown.w);
      }
    }
    oFrag = vec4(galleryGrade(valleyAir(col, p, uCamPos, dist, mass, keep)), 1.0);
    return;
  }
  if (depth > 0.0 && depth <= 4.6) {
    // Snell bends the view down, so the shelf stays clear far from the beach.
    float down = sqrt(1.0 - 0.565 * (1.0 - ray.y * ray.y));
    vec3 clear = exp(-depth * (0.6 + 1.0 / down) * vec3(0.56, 0.250, 0.185));
    clear *= 1.0 - smoothstep(0.4, 4.6, depth);
    col = col * clear + waterBody(depth) * body * (1.0 - clear);
  }
  col *= mix(vec3(1.0), vec3(0.55, 0.75, 1.06), night);
  oFrag = vec4(galleryGrade(slopeAir(col, above, uCamPos, length(above - uCamPos), 0.05)), 1.0);
}`;

// ---------------------------------------------------------------------------
// 2. Zero-Discard Opaque 3-Tier Instanced Grass Meadow Shaders (2 Draw Calls)
// ---------------------------------------------------------------------------
export const GRASS_VS = `#version 300 es
precision highp float;

layout(location = 0) in vec4 aVert;    // x: side (-0.5..0.5), y: height (0..1), z: base bend, w: sub-blade yaw
layout(location = 1) in vec2 aSub;     // x: sub-blade height scale, y: sub-blade radial offset
layout(location = 2) in vec4 aInstPos; // xyz: world root position, w: seed (0..1)
layout(location = 3) in vec4 aInstMeta;// x: terrain N.x, y: terrain N.z, z: yaw, w: height scale

uniform mat4 uViewProj;
uniform vec3 uCamPos;
uniform vec4 uWindVec;     // xy: wind velocity m/s, z: speed, w: time
uniform float uKind;       // 0.0 = main 3-blade tuft, 1.0 = taller golden dry seedhead accent

out vec3 vWorld;
out vec3 vNormal;
flat out vec3 vTerrainN;
out float vH;
flat out float vSeed;
flat out float vGust;
flat out float vPatchTone;

${GALLERY_NOISE}
${MEADOW_WIND}

void main() {
  vec3 root = aInstPos.xyz;
  float seed = aInstPos.w;
  vec3 toCam = uCamPos - root;
  float dist = length(toCam);

  // Taper whole tufts into the fine pasture, staggering the last tips.
  float fadeEnd = mix(53.0, 108.0, fract(seed * 17.31));
  float farSink = 1.0 - smoothstep(15.0, fadeEnd, dist);
  float widthBoost = (1.10 + 1.72 * smoothstep(12.0, 51.0, dist)) * sqrt(farSink);
  float h = aVert.y;
  float side = sign(aVert.x);

  float baseH = aInstMeta.w * aSub.x * (uKind > 0.5 ? 1.36 : 1.0) * farSink;
  float baseW = (uKind > 0.5 ? 0.025 : 0.048) * (0.84 + 0.34 * fract(seed * 7.13)) * widthBoost;

  // Cylindrical-twist + subtle view-facing yaw bias (~34%) so blades never collapse paper-thin edge-on.
  float rawYaw = aInstMeta.z + aVert.w;
  vec2 axis = vec2(sin(rawYaw), cos(rawYaw));
  vec2 facing = normalize(toCam.xz);
  axis *= dot(axis, facing) < 0.0 ? -1.0 : 1.0;
  vec2 dir = normalize(mix(axis, facing, 0.34));
  vec3 right = vec3(dir.y, 0.0, -dir.x);
  vec3 fwd = vec3(dir.x, 0.0, dir.y);

  // Dual-frequency wind driven directly by sky-base.js uWindVec.
  float spd = uWindVec.z;
  float t = uWindVec.w;
  vec2 wDir = spd > 0.05 ? uWindVec.xy / spd : vec2(0.85, -0.52);
  vec2 wPerp = vec2(-wDir.y, wDir.x);
  float along = dot(root.xz, wDir);
  float gust = meadowWindWave(root.xz, uWindVec);

  float flutter = sin(t * (2.6 + spd * 0.28) + seed * 43.0 + along * 0.85) * 0.55
                + sin(t * (4.7 + spd * 0.35) + seed * 19.3) * 0.45;
  float bendStrength = (0.04 + clamp(spd / 16.0, 0.0, 1.15) * 0.52) * (uKind > 0.5 ? 1.28 : 1.0);
  float leanAmt = (0.14 + 0.86 * gust) * bendStrength + flutter * (0.025 + 0.045 * clamp(spd / 14.0, 0.0, 1.0));
  float h2 = h * h;

  float naturalArc = aVert.z * (0.75 + 0.5 * fract(seed * 3.7)) * baseH * h2;
  vec2 windDisp = wDir * (leanAmt * baseH * h2) + wPerp * (flutter * 0.035 * baseH * h2);
  float droop = (length(windDisp) + abs(naturalArc)) * 0.28 * h;

  vec3 localPos = right * (aVert.x * baseW + aSub.y * 0.036)
                + fwd * naturalArc
                + vec3(windDisp.x, baseH * h - droop - 0.035, windDisp.y);
  vec3 worldPos = root + localPos;

  vec3 tN = vec3(aInstMeta.x, sqrt(max(1.0 - aInstMeta.x * aInstMeta.x - aInstMeta.y * aInstMeta.y, 0.05)), aInstMeta.y);
  vec3 bladeN = normalize(fwd * 0.52 + right * (side * 0.68) + vec3(0.0, 0.56 + 0.34 * h, 0.0));

  vWorld = worldPos;
  vNormal = bladeN;
  vTerrainN = tN;
  vH = h;
  vSeed = seed;
  vGust = gust;
  // Colour belongs to the root, so it stays still as the tips sway.
  vPatchTone = mVnoise(root.xz * 0.43);
  gl_Position = uViewProj * vec4(worldPos, 1.0);
}`;

export const GRASS_FS = `#version 300 es
precision highp float;
precision highp int;
precision highp sampler2D;
${SKY_BASE_GLSL}
${MEADOW_COMMON_GLSL}

uniform vec3 uCamPos;
uniform vec3 uSunColor;
uniform vec3 uAmbientColor;

in vec3 vWorld;
in vec3 vNormal;
flat in vec3 vTerrainN;
in float vH;
flat in float vSeed;
flat in float vGust;
flat in float vPatchTone;
uniform float uKind;
out vec4 oFrag;

void main() {
  // ZERO discard: 100% opaque hardware Early-Z geometry.
  vec3 V = normalize(uCamPos - vWorld);
  vec3 bN = normalize(vNormal);
  if (!gl_FrontFacing) bN = -bN;
  // Blend 65% terrain normal into blade normal so seams with rolling terrain vanish.
  vec3 n = normalize(mix(bN, vTerrainN, 0.65));

  // Root-to-tip AO (soft earthy shading at base, luminous tips).
  float ao = mix(0.47, 0.89, vH * vH);
  vec3 basePatch = mix(vec3(0.016, 0.054, 0.032), vec3(0.065, 0.13, 0.049), vPatchTone);
  float bladeVar = 0.84 + 0.34 * fract(vSeed * 13.71);
  vec3 tipTint = mix(vec3(0.085, 0.19, 0.079), vec3(0.21, 0.22, 0.089), fract(vSeed * 5.31));
  vec3 alb = mix(basePatch * 0.72, mix(basePatch * 1.24, tipTint, 0.40), smoothstep(0.15, 0.95, vH)) * bladeVar;

  if (uKind > 0.5) {
    vec3 dryStalk = vec3(0.25, 0.19, 0.068);
    vec3 goldenPlume = vec3(0.47, 0.35, 0.135);
    alb = mix(dryStalk, goldenPlume, smoothstep(0.55, 0.88, vH)) * (0.86 + 0.28 * fract(vSeed * 9.7));
  } else {
    alb = applySeasonMeadow(alb, vWorld.xz, vH);
  }

  float wetness = uWeatherEnv.x;
  float snowCov = uWeatherEnv.y;
  float lightning = uWeatherEnv.w;

  // Frost & powdery snow dusting on upper grass blades in snow/winter.
  float frostMask = snowCov * mix(0.42, 1.0, smoothstep(0.01, 0.56, vH + (fract(vSeed * 19.3) - 0.5) * 0.35));
  alb = mix(alb, vec3(0.74, 0.80, 0.88), frostMask * 0.84);
  // Rain wetness deepens grass saturation & adds specular glossy sheen.
  float dryWet = wetness * (1.0 - frostMask);
  alb *= mix(1.0, 0.72, dryWet * 0.75);

  float cloudSh = sampleCloudShadow(vWorld.xz);
  float ndl = max(dot(n, uSunDir), 0.0);
  float wrapDiff = clamp((dot(n, uSunDir) + 0.34) / 1.34, 0.0, 1.0);

  // Warm backlit sun translucency (SSS) concentrated in upper blade & tips.
  float backView = pow(clamp(dot(-V, uSunDir), 0.0, 1.0), 3.0);
  float sssWeight = pow(clamp(vH, 0.0, 1.0), 1.45) * (0.38 + 0.62 * backView) * (1.0 - frostMask * 0.8);
  vec3 sssCol = (uKind > 0.5 ? vec3(0.58, 0.42, 0.14) : vec3(0.21, 0.30, 0.095) * uSeasonTint.rgb) * uSunColor * sssWeight * cloudSh * 0.21;

  float windSheen = (vGust - 0.45) * clamp(uWindVec.z / 14.0, 0.12, 1.0) * vH * 0.24;
  float tipSpec = pow(clamp(dot(reflect(-uSunDir, bN), V), 0.0, 1.0), 14.0) * vH * 0.037 * cloudSh;
  float wetSpec = pow(1.0 - clamp(dot(bN, V), 0.0, 1.0), 2.8) * dryWet * vH * 0.48;

  vec3 skyAmb = mix(uAmbientColor * 0.46, uAmbientColor * 1.05, 0.5 + 0.5 * n.y);
  vec3 col = alb * (uSunColor * (mix(ndl, wrapDiff, 0.45) * cloudSh * 0.46) + skyAmb * 0.78) * ao;
  col += sssCol * ao;
  col += alb * uSunColor * max(windSheen, 0.0) * cloudSh * 0.32;
  col += uSunColor * tipSpec + uAmbientColor * wetSpec * ao;
  if (lightning > 0.001) {
    col += alb * vec3(0.52, 0.64, 0.92) * (lightning * 0.45 * ao);
  }

  // Keep the foreground quiet below the dock.
  col *= mix(vec3(0.68, 0.82, 0.89), vec3(0.31, 0.59, 0.86), uAtmosphereExt.z);
  col = mix(col, uGroundFog.rgb, uAtmosphereExt.x * smoothstep(4.0, 64.0, length(vWorld - uCamPos)) * 0.08);
  oFrag = vec4(galleryGrade(col), 1.0);
}`;

// ---------------------------------------------------------------------------
// 2b. Bank Tufts, Reeds, Spruces and Groves (3 Instanced DCs, Zero Discard)
// ---------------------------------------------------------------------------
