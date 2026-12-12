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
float lakeS(vec2 p) {
  float cx = -28.0 + 72.0 * sin(p.y * 0.0046) + 28.0 * cos(p.y * 0.0092 + 0.7);
  float hw = 245.0 + 95.0 * smoothstep(230.0, 520.0, -p.y) - 55.0 * smoothstep(640.0, 840.0, -p.y)
           + 24.0 * sin(p.y * 0.013 + 1.1);
  float dx = abs(p.x - cx) / hw;
  float dz = abs(p.y + 520.0) / 290.0;
  float base = pow(pow(dx, 2.4) + pow(dz, 2.4), 1.0 / 2.4);
  float cove = 0.036 * sin(p.x * 0.014 + p.y * 0.011) + 0.022 * cos(p.x * 0.027 - p.y * 0.019);
  return base + cove;
}
float lakeDepth(vec2 p) {
  float s = lakeS(p);
  return s < 1.0 ? 34.0 * (1.0 - s * s) : 0.0;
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
// 1. Terrain & Distant Mountain Range Shaders (1 Draw Call)
// ---------------------------------------------------------------------------
export const TERRAIN_VS = `#version 300 es
precision highp float;
layout(location = 0) in vec3 aPos;
layout(location = 1) in vec3 aNor;
layout(location = 2) in float aAO;
uniform mat4 uViewProj;
out vec3 vWorld;
out vec3 vNormal;
out float vAO;
void main() {
  vWorld = aPos;
  vNormal = aNor;
  vAO = aAO;
  gl_Position = uViewProj * vec4(aPos, 1.0);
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

vec3 bumpN(vec3 n, vec3 p, float h) {
  vec3 dpx = dFdx(p), dpy = dFdy(p);
  float dhx = dFdx(h), dhy = dFdy(h);
  vec3 r1 = cross(dpy, n), r2 = cross(n, dpx);
  float det = dot(dpx, r1);
  if (abs(det) < 1e-8) return n;
  vec3 g = sign(det) * (dhx * r1 + dhy * r2);
  return normalize(abs(det) * n - g);
}

void main() {
  vec3 p = vWorld;
  vec3 ng = normalize(vNormal);
  float dist = length(p - uCamPos);
  float wet = uWeatherEnv.x;
  float winter = uWeatherEnv.y;
  float night = uAtmosphereExt.z;
  float storm = uAtmosphereExt.y;

  // Slanted strata and gullies in metres. Use the same erosion field for
  // the snow boundary, the cliff normals and the shadowed rock faces.
  vec2 face = vec2(p.x + p.z * 0.39 + p.y * 0.46, p.y - p.z * 0.23);
  // Skip six octaves under the meadow. Derivatives below stay outside
  // this branch so neighbouring fragments agree along the timberline.
  float erosion = 0.5, seam = 0.5;
  if (p.y > 110.0) {
    erosion = mFbm2(face * vec2(0.021, 0.009));
    seam = mFbm2Lo(face * vec2(0.095, 0.031) + erosion * 4.0);
  }
  float mass = mFbm2Lo(p.xz * 0.003);
  float crag = smoothstep(110.0, 315.0, p.y);
  float relief = (erosion * 13.0 + seam * 2.3) * crag;
  vec3 n = bumpN(ng, p, relief);
  float line = mix(445.0, 95.0, winter) + 240.0 * (mass - 0.5) + 190.0 * (erosion - 0.5);
  float hold = smoothstep(0.45, 0.90, n.y + 0.34 * (1.0 - vAO) + (seam - 0.5) * 0.64);
  float snow = smoothstep(line - 74.0, line + 90.0, p.y) * hold;
  vec3 alb = mix(vec3(0.046, 0.060, 0.092), vec3(0.204, 0.199, 0.191), erosion * 0.76 + seam * 0.24);
  alb *= 0.65 + 0.64 * seam;
  // Use angular coordinates about the fixed gallery eye. At grazing
  // angles a metre of ground can project to a fraction of a pixel, while
  // the upright fibres above it are still several pixels tall. The field
  // stays anchored to the valley through camera pan and resize.
  vec3 ray = (p - uCamPos) / dist;
  vec2 field = vec2(2.0 * ray.x / max(1.0 - ray.z, 0.5), ray.y);
  vec2 pixel = fwidth(field);
  float footprint = max(pixel.x, pixel.y);
  float groundSpan = length(fwidth(p.xz));
  float pasture = (1.0 - crag) * smoothstep(0.5, 0.83, ng.y);
  float nap = 0.0;
  float nearGrass = 1.0 - smoothstep(20.0, 205.0, dist);
  if (pasture > 0.0) {
    float broad = mFbm2Lo(p.xz * 0.008 + 3.7);
    float patchTone = (mVnoise(p.xz * vec2(0.102, 0.204)) - 0.5) * (1.0 - smoothstep(2.0, 6.0, groundSpan));
    float gust = 0.0;
    nap = meadowFibres(field, footprint, nearGrass);
    vec3 hillside = mix(vec3(0.013, 0.059, 0.043), vec3(0.104, 0.166, 0.071),
                        smoothstep(0.15, 0.84, broad + 0.24 * (mass - 0.5)));
    if (nearGrass > 0.0) {
      gust = (meadowWindWave(p.xz, uWindVec) - 0.5) * nearGrass * (1.0 - smoothstep(4.0, 16.0, groundSpan));
      vec3 blades = mix(vec3(0.018, 0.064, 0.035), vec3(0.069, 0.139, 0.052), 0.5 + patchTone);
      hillside = mix(hillside, blades * (0.46 + 0.32 * smoothstep(12.0, 147.0, dist)), nearGrass);
    }
    nap *= (0.44 + 0.60 * nearGrass) * (1.0 + 0.32 * gust);
    hillside *= 0.94 + 0.34 * patchTone + 0.13 * mass + 0.22 * gust;
    hillside = applySeasonMeadow(hillside, p.xz, 0.35);
    float bank = smoothstep(0.04, 1.42, p.y + 0.55 * patchTone + 0.62 * nap);
    alb = mix(alb, hillside * mix(0.54, 1.0, bank), pasture);
    float drift = smoothstep(0.52 - winter * 0.45, 0.82 - winter * 0.56, broad + 0.15 * patchTone);
    snow = max(snow, winter * drift * pasture) * (1.0 - 0.61 * nearGrass);
  }

  alb = mix(alb * (1.0 - 0.32 * wet), vec3(0.73, 0.81, 0.94), snow);
  float sh = sampleCloudShadow(p.xz);
  float key = max(dot(n, uSunDir), 0.0);
  float ao = vAO * (0.52 + 0.48 * n.y);
  float lowSun = 1.0 - smoothstep(0.16, 0.45, uSunDir.y);
  float valley = 1.0 - smoothstep(65.0, 550.0, p.y);
  // Cool open shade below the sun line. The highest snow catches the last
  // direct light, even when the saddle is already in shadow.
  float shelter = 1.0 - valley * lowSun * 0.69;
  vec3 fill = mix(uAmbientColor, vec3(0.20, 0.26, 0.49), lowSun * 0.52 * (1.0 - night));
  vec3 col = alb * (fill * (0.31 + 0.52 * ao) + uSunColor * (0.49 * key * sh * shelter));
  col += uSunColor * (0.026 * snow * crag * sh * smoothstep(0.15, 0.84, n.y));
  col += uAmbientColor * (0.034 * wet * (1.0 - snow) * smoothstep(10.0, 120.0, dist));
  // Soft root shadow and a translucent, warm comb of backlit tips.
  // Snow buries most of the pile, but preserves the relief underneath.
  float grazing = 1.0 - abs(dot(ng, ray));
  float velvet = pasture * (1.0 - 0.42 * snow);
  col *= 1.0 + velvet * nap;
  float back = max(dot(ray, uSunDir), 0.0);
  float through = (0.38 + 0.62 * back * back * back) * nearGrass;
  float tips = max(nap + 0.04, 0.0) * 0.105 * shelter
             + through * max(0.0, 0.031 + 0.034 * lowSun + 0.14 * nap);
  col += uSunColor * vec3(0.21, 0.30, 0.095) * uSeasonTint.rgb * sh
       * (velvet * grazing * tips * (1.0 - snow));
  col += vec3(0.55, 0.68, 0.96) * uWeatherEnv.w * alb;
  col *= mix(vec3(1.0), vec3(0.55, 0.75, 1.06), night);

  // Thin, broken inversion layer. Leave the upper rock facets clear.
  float mist = smoothstep(570.0, 2050.0, dist) * exp(-max(p.y, 0.0) * 0.0055);
  mist *= (0.09 + 0.12 * storm + 0.06 * lowSun) * (0.57 + mass);
  col = mix(col, uGroundFog.rgb, mist);
  vec3 air = applyAerialPerspective(col, p, uCamPos);
  col = mix(air, col, (0.09 + 0.27 * crag) * (1.0 - uAtmosphereExt.x));
  oFrag = vec4(galleryGrade(col), 1.0);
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
// 2b. Tier 2: Mid-to-Shore Wide Serrated Meadow Billboard Ribbons + Reeds (1 Instanced DC, Zero Discard)
// ---------------------------------------------------------------------------
