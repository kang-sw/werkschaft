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
