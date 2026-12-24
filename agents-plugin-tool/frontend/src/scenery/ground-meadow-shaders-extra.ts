import { GALLERY_NOISE, GALLERY_LIGHT } from './gallery-atmosphere.ts';
import { SKY_BASE_GLSL } from './sky-shaders.ts';
import { MEADOW_COMMON_GLSL, MEADOW_WIND } from './ground-meadow-shaders.ts';
import { COLUMN_BEND, COLUMN_SCALE, MIRROR_ALTITUDE, MIRROR_DECADES, MIRROR_HEIGHT, MIRROR_NEAR, MIRROR_SLOPE } from './ground-meadow-terrain.ts';
export const RIBBON_VS = `#version 300 es
precision highp float;

layout(location = 0) in vec4 aVert;     // x: local X (-0.5..0.5), y: height (0..1.08), z: arch Z, w: peak phase (0..1)
layout(location = 1) in vec4 aInstPos;  // xyz: world root position, w: seed (0..1)
layout(location = 2) in vec4 aInstMeta; // x: terrain N.x, y: terrain N.z, z: width (m), w: height (m)
layout(location = 3) in float aInstKind;// 0.0: hillside meadow, 1.0: lakeside reed/sedge, 2.0: spruce, 3.0: distant conifer

uniform mat4 uViewProj;
uniform vec3 uCamPos;
uniform vec4 uWindVec;

out vec3 vWorld;
out vec3 vNormal;
out vec3 vTerrainN;
out float vH;
out float vU;
out float vSeed;
out float vGust;
out float vKind;
out vec2 vSlope;

${GALLERY_NOISE}
${MEADOW_WIND}

void main() {
  vec3 root = aInstPos.xyz;
  float seed = aInstPos.w;
  vec3 toCam = uCamPos - root;
  float dist = length(toCam);
  vSlope = aInstMeta.xy;

  if (aInstKind > 1.5) {
    // Conifers face the fixed gallery eye. aVert.w names the tier and flags
    // its branch tips. Each instance varies them on its own.
    float part = floor(aVert.w), tip = fract(aVert.w) / 0.9;
    float vary = mHash(vec2(seed * 4096.0, part));
    vec2 to = normalize(toCam.xz);
    vec3 across = vec3(to.y, 0.0, -to.x);
    float side = aVert.x, rise = aVert.y;
    side *= 0.72 + 0.54 * vary;
    // Root the skirt below the ground at its lower edge, however steep it is.
    float steep = length(aInstMeta.xy) / sqrt(max(1.0 - dot(aInstMeta.xy, aInstMeta.xy), 0.09));
    float sink = 0.5 + 0.55 * aInstMeta.z * steep + 0.05 * aInstMeta.w;
    float sway = sin(uWindVec.w * 0.9 + seed * 41.0) * min(uWindVec.z, 14.0) * 0.0011;
    vWorld = root + across * (side * aInstMeta.z + sway * aInstMeta.w * rise * rise)
           + vec3(to.x, 0.0, to.y) * (aVert.z * aInstMeta.z)
           + vec3(0.0, rise * aInstMeta.w - sink, 0.0);
    float round = clamp(aVert.x * 2.4 / max(1.0 - aVert.y, 0.12), -1.0, 1.0);
    vNormal = normalize(across * (0.95 * round) + vec3(to.x * 0.55, 0.50, to.y * 0.55));
    vTerrainN = vec3(aVert.x * aInstMeta.z, rise * aInstMeta.w, tip);
    vH = rise; vU = vary; vSeed = seed; vGust = 0.0; vKind = aInstKind;
    gl_Position = uViewProj * vec4(vWorld, 1.0);
    return;
  }

  // Cylindrical Y-axis billboard with wide organic yaw variation so tuft clusters NEVER align into corduroy stripes!
  vec2 fwdXZ = normalize(toCam.xz + vec2(1e-5, 0.0));
  float yawJitter = (fract(seed * 23.71) - 0.5) * 1.32;
  float cj = cos(yawJitter), sj = sin(yawJitter);
  vec2 fRot = vec2(fwdXZ.x * cj - fwdXZ.y * sj, fwdXZ.x * sj + fwdXZ.y * cj);
  vec3 right = vec3(fRot.y, 0.0, -fRot.x);
  vec3 fwd = vec3(fRot.x, 0.0, fRot.y);

  // Terrain-slope hugging along ribbon width so tuft clusters sit flush on rolling hills without floating ends.
  vec3 tN = vec3(aInstMeta.x, sqrt(max(1.0 - aInstMeta.x * aInstMeta.x - aInstMeta.y * aInstMeta.y, 0.08)), aInstMeta.y);
  float slopeRight = clamp(-(right.x * tN.x + right.z * tN.z) / max(tN.y, 0.30), -0.78, 0.78);

  // Narrow peaks overlap the last blades, then blend into the bank.
  float width = aInstMeta.z * mix(0.41, 1.0, smoothstep(50.0, 200.0, dist));
  float height = aInstMeta.w;
  if (aInstKind < 0.5) {
    width *= mix(0.89, 0.56, smoothstep(85.0, 225.0, dist));
    height *= smoothstep(14.0, 38.0, dist) * (1.79 - 0.97 * smoothstep(93.0, 251.0, dist));
  }
  float variation = mHash(vec2(seed * 4096.0, aVert.w * 36.0));
  float h = aVert.y * (0.51 + 0.72 * variation);
  float hNorm = clamp(h, 0.0, 1.0);
  float h2 = hNorm * hNorm;

  // Dual-wave wind driven by sky-base uWindVec + per-peak ripple along the serrated top edge.
  float spd = uWindVec.z;
  float t = uWindVec.w;
  vec2 wDir = spd > 0.05 ? uWindVec.xy / spd : vec2(0.85, -0.52);
  vec2 wPerp = vec2(-wDir.y, wDir.x);
  float gust = meadowWindWave(root.xz, uWindVec);

  float peakWave = sin(t * (2.2 + spd * 0.22) + seed * 37.0 + aVert.w * 7.5) * 0.65
                 + sin(t * (3.9 + spd * 0.30) + aVert.w * 13.0) * 0.35;
  float bendGain = (0.06 + clamp(spd / 16.0, 0.0, 1.1) * 0.44) * (aInstKind > 0.5 && aInstKind < 1.5 ? 1.20 : 1.0);
  float lean = (0.15 + 0.85 * gust) * bendGain + peakWave * (0.03 + 0.04 * clamp(spd / 14.0, 0.0, 1.0));
  vec2 windDisp = wDir * (lean * height * h2) + wPerp * (peakWave * 0.04 * height * h2);

  float xWorld = (aVert.x + (variation - 0.5) * 0.067) * width;
  float archWorld = aVert.z * min(width * 0.22, 0.85);
  // Break the common horizontal base of neighbouring peaks. Vary
  // burial per root as well as per peak so the tufts taper into snow.
  float burial = aInstKind < 0.5 ? 0.20 + 0.17 * variation + 0.11 * seed : 0.22;
  float sinkBase = -burial * max(height, 0.4);
  vec3 worldPos = root
                + right * xWorld
                + fwd * archWorld
                + vec3(windDisp.x, height * h + xWorld * slopeRight + sinkBase - length(windDisp) * 0.22 * hNorm, windDisp.y);

  vec3 cardN = normalize(fwd * 0.52 + right * (aVert.x * 0.55) + vec3(0.0, 0.62 + 0.28 * hNorm, 0.0));
  vWorld = worldPos;
  vNormal = cardN;
  vTerrainN = tN;
  vH = hNorm;
  vU = aVert.x + 0.5;
  vSeed = seed;
  vGust = gust;
  vKind = aInstKind;
  gl_Position = uViewProj * vec4(worldPos, 1.0);
}`;

export const RIBBON_FS = `#version 300 es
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
in vec3 vTerrainN;
in float vH;
in float vU;
in float vSeed;
in float vGust;
in float vKind;
in vec2 vSlope;
out vec4 oFrag;

void main() {
  if (vKind > 1.5) {
    // vTerrainN carries the crown's local metres and the branch-tip factor.
    vec3 ng = vec3(vSlope.x, sqrt(max(1.0 - dot(vSlope, vSlope), 0.09)), vSlope.y);
    vec3 tn = normalize(normalize(vNormal) + 0.45 * ng);
    vec3 toP = vWorld - uCamPos;
    float dist = length(toP), tip = clamp(vTerrainN.z, 0.0, 1.0);
    float close = 1.0 - smoothstep(160.0, 520.0, dist);
    float sprays = 0.5;
    if (close > 0.0) sprays = mix(0.5, mVnoise(vec2(vTerrainN.x * 1.9, vTerrainN.y * 1.15 + abs(vTerrainN.x) * 0.9) + vSeed * 91.0), close);
    // Up close, twigs hang from every bough in fine uneven strands.
    float twigs = 1.0 - smoothstep(70.0, 210.0, dist);
    if (twigs > 0.0) {
      float lay = vTerrainN.x * 5.2 + 0.8 * vTerrainN.y * sign(vTerrainN.x) + vSeed * 57.0;
      float strand = 0.62 * mVnoise(vec2(lay, vTerrainN.y * 1.3)) + 0.38 * mVnoise(vec2(lay * 2.3, vTerrainN.y * 2.9 + 9.0));
      sprays = mix(sprays, clamp(0.45 * sprays + 1.9 * (strand - 0.5) + 0.28, 0.0, 1.1), twigs);
    }
    // Boughs darken towards the trunk. Far away that detail settles into the
    // height shading of the slope canopy.
    float inner = mix(0.92, mix(0.34, 1.0, smoothstep(0.0, 0.85, tip)) * (0.55 + 0.90 * sprays), max(close, 0.35));
    float ao = inner * mix(0.24, 1.0, smoothstep(0.0, 0.72, vH));
    vec3 needles = coniferTone(vSeed, mVnoise(vWorld.xz * 0.021), vH, mix(0.5, 0.55 * tip + 0.45 * sprays, max(close, 0.35))) * (1.0 - 0.22 * uWeatherEnv.x);
    vec3 trees = coniferLight(needles, tn, ng, vWorld, toP / dist, vH, ao, sampleCloudShadow(vWorld.xz), uSunColor, uAmbientColor);
    oFrag = vec4(galleryGrade(valleyAir(trees, vWorld, uCamPos, dist, 0.5, 0.50)), 1.0);
    return;
  }
  vec3 V = normalize(uCamPos - vWorld);
  vec3 bN = normalize(vNormal);
  if (!gl_FrontFacing) bN = -bN;
  // Blend 82% terrain normal so overlapping tuft clusters melt seamlessly into the hillside with zero horizontal bar edges!
  vec3 n = normalize(mix(bN, normalize(vTerrainN), 0.82));

  // Attenuate the internal ribs as their period approaches a pixel.
  float phase = vU * 56.0 + vSeed * 29.0 + vH * 2.6;
  float ribWeight = 1.0 - smoothstep(1.3, 3.1, fwidth(phase));

  float bladeRib = 0.5 + 0.5 * sin(phase) * ribWeight;
  float clumpVar = 0.90 + 0.20 * fract(vSeed * 11.37);
  float ao = mix(0.74, 1.0, pow(clamp(vH, 0.0, 1.0), 1.15)) * (0.91 + 0.16 * bladeRib);

  vec3 basePatch = meadowPatchColor(vWorld.xz);
  vec3 canopyTip = vec3(0.168, 0.192, 0.056);
  vec3 groundMatch = mix(basePatch * 0.96, canopyTip * 0.88, 0.16);
  vec3 tipTint = mix(vec3(0.175, 0.218, 0.058), vec3(0.255, 0.215, 0.068), fract(vSeed * 6.73));
  vec3 alb = mix(groundMatch * 0.98, mix(basePatch * 1.16, tipTint, 0.34), smoothstep(0.14, 0.94, vH)) * clumpVar;

  if (vKind > 0.5) {
    // Lakeside reed / sedge clusters: lush deep emerald-olive stalks with warm golden-ochre plumes hugging the water bank.
    vec3 sedgeBase = mix(groundMatch * 0.85, vec3(0.036, 0.082, 0.034), 0.65);
    vec3 sedgeTip = mix(vec3(0.21, 0.20, 0.068), vec3(0.32, 0.25, 0.085), fract(vSeed * 9.1));
    alb = mix(sedgeBase, sedgeTip, smoothstep(0.20, 0.90, vH)) * clumpVar;
  }
  alb = applySeasonMeadow(alb, vWorld.xz, vH);

  float wetness = uWeatherEnv.x;
  float snowCov = uWeatherEnv.y;
  float lightning = uWeatherEnv.w;

  // Match terrain snowdrift + upper-tip frost dusting so mid-field ribbons melt seamlessly into snowy hillsides.
  float driftNoise = snowCov > 0.0 ? mFbm2Lo(vWorld.xz * 0.016 + vec2(5.1, -3.4)) : 0.0;
  float frostMask = snowCov * (0.65 + 0.20 * smoothstep(0.15, 0.81, vH) + 0.15 * driftNoise);
  alb = mix(alb, vec3(0.76, 0.82, 0.89), frostMask * 0.86);
  float dryWet = wetness * (1.0 - frostMask);
  alb *= mix(1.0, 0.70, dryWet * 0.80);

  float cloudSh = sampleCloudShadow(vWorld.xz);
  float ndl = max(dot(n, uSunDir), 0.0);
  float wrapDiff = clamp((dot(n, uSunDir) + 0.36) / 1.36, 0.0, 1.0);

  float backView = pow(clamp(dot(-V, uSunDir), 0.0, 1.0), 2.8);
  float sssWeight = pow(clamp(vH, 0.0, 1.0), 1.35) * (0.36 + 0.64 * backView) * (1.0 - frostMask * 0.85);
  vec3 sssTint = ((vKind > 0.5) ? vec3(0.42, 0.36, 0.11) : vec3(0.28, 0.34, 0.072)) * uSeasonTint.rgb;
  vec3 sssCol = sssTint * uSunColor * sssWeight * cloudSh * 0.068;

  float windSheen = (vGust - 0.44) * clamp(uWindVec.z / 14.0, 0.15, 1.0) * vH * 0.28 * (1.0 - frostMask * 0.7);
  float wetSheen = pow(1.0 - clamp(dot(n, V), 0.0, 1.0), 3.0) * dryWet * 0.12;
  vec3 skyAmb = mix(uAmbientColor * 0.46, uAmbientColor * 1.05, 0.5 + 0.5 * n.y);
  vec3 col = alb * (uSunColor * (mix(ndl, wrapDiff, 0.48) * cloudSh * 0.46) + skyAmb * 0.78) * ao;
  col += sssCol * ao;
  col += alb * uSunColor * max(windSheen, 0.0) * cloudSh * 0.36;
  col += uAmbientColor * wetSheen * ao;
  if (lightning > 0.001) {
    col += alb * vec3(0.52, 0.65, 0.94) * (lightning * 0.42 * ao);
  }

  col *= mix(vec3(0.66, 0.77, 0.89), vec3(0.31, 0.59, 0.86), uAtmosphereExt.z);
  if (vKind < 0.5) {
    // Dust the same exposed tips as the snowfield beneath them.
    float cover = smoothstep(42.0, 195.0, length(vWorld - uCamPos));
    vec3 powder = vec3(0.73, 0.81, 0.94) * (0.83 * uAmbientColor + uSunColor * (0.49 * ndl * cloudSh));
    col = mix(col, powder, snowCov * cover * 0.62);
  }
  col = applyAerialPerspective(col, vWorld, uCamPos);
  oFrag = vec4(galleryGrade(col), 1.0);
}`;

// ---------------------------------------------------------------------------
// 3. Mirror Lake (1 Draw Call, Zero Raymarching)
// ---------------------------------------------------------------------------
// The lake is a clear film over the terrain. TERRAIN_FS colours the water
// column and the bed, so this pass adds only the reflection, weighted by
// Fresnel in premultiplied alpha. Shallow stones stay visible underneath.
export const LAKE_VS = `#version 300 es
precision highp float;
layout(location = 0) in vec2 aPos;
uniform mat4 uViewProj;
out vec3 vWorld;
void main() {
  vWorld = vec3(aPos.x, 0.0, aPos.y);
  gl_Position = uViewProj * vec4(vWorld, 1.0);
}`;

export const LAKE_FS = `#version 300 es
precision highp float;
precision highp int;
precision highp sampler2D;
${SKY_BASE_GLSL}
${MEADOW_COMMON_GLSL}

uniform vec3 uCamPos;
uniform vec3 uSunColor;
uniform vec3 uAmbientColor;
uniform sampler2D uMirror; // rg: normal xz, b: altitude band, a: log range; top row: skyline

in vec3 vWorld;
out vec4 oFrag;

void main() {
  vec3 p = vWorld;
  vec3 toP = p - uCamPos;
  float dist = length(toP);
  vec3 ray = toP / dist;
  float pixel = length(fwidth(p.xz));
  float rainInt = uWeatherEnv.z;
  float lightning = uWeatherEnv.w;
  float night = uAtmosphereExt.z;
  float t = uWindVec.w;

  // Wave trains in perspective about the fixed gallery eye. Along the line
  // of sight the spacing contracts faster than it does across the water.
  vec2 view = ray.xy / max(-ray.z, 0.12);
  float dip = sqrt(-view.y);
  vec2 q = vec2(view.x / (0.52 + dip), dip);
  float lane = mVnoise(q * vec2(2.7, 12.0) - uWindVec.xy * (0.006 * t));
  float breeze = (0.54 + 0.04 * min(uWindVec.z, 16.0)) * (0.50 + 0.95 * lane) + 0.25 * rainInt;

  // Bend each shorter train around the last. Let unresolved slopes spread
  // the skyline instead of displacing it a different way at every pixel.
  float width = fwidth(dip);
  float swell = mVnoise(q * vec2(15.0, 112.0) + vec2(0.08, -0.35) * t) - 0.5;
  vec2 wave = vec2(q.x, q.y + swell * 0.003);
  float chop = mVnoise(wave * vec2(57.0, 365.0) + vec2(0.17, 0.85) * t) - 0.5;
  float fine = mVnoise(wave * vec2(109.0, 728.0) + vec2(-0.26, 1.30) * t + vec2(0.3, 0.001) * chop) - 0.5;
  float resolved = 1.0 - smoothstep(0.46, 1.22, width * 728.0);
  fine *= resolved;
  chop *= 1.0 - smoothstep(0.44, 1.18, width * 365.0);
  swell *= 1.0 - smoothstep(0.45, 1.15, width * 112.0);
  float ripple = 0.40 * swell + 0.82 * chop + 0.80 * fine;
  float rough = breeze * smoothstep(0.00, 0.24, dip);
  vec2 grad = vec2(0.012 * (chop - swell), 0.030 * ripple) * rough;
  float soft = 0.004 + fwidth(ray.y) + breeze * (0.017 - 0.008 * resolved);
  if (rainInt > 0.01) {
    float rings = 1.0 - smoothstep(0.08, 0.30, pixel);
    if (rings > 0.0) grad += rainRipple(p.xz * 2.7, t) * (0.075 * rainInt * rings);
  }
  vec3 n = normalize(vec3(-grad.x, 1.0, -grad.y));
  vec3 R = reflect(ray, n);
  R.y = max(R.y, 0.0015);
  float cosine = max(-dot(n, ray), 0.0);
  // The shallow shelf shows through as the view steepens.
  float gloss = 1.0 - cosine;
  float F = 0.04 + 0.91 * gloss * gloss * gloss;
  F *= 1.0 - 0.10 * lane;

  // The baked panorama gives the slope, its altitude band and its range.
  float flatR = length(R.xz);
  float slope = R.y / flatR;
  float column = 0.5 + atan(atan(R.x, -R.z) * ${(1 / COLUMN_SCALE).toFixed(6)}) * ${(0.5 / COLUMN_BEND).toFixed(6)};
  vec4 m = textureLod(uMirror, vec2(column, min(slope * ${(1 / MIRROR_SLOPE).toFixed(4)}, ${((MIRROR_HEIGHT - 1.5) / MIRROR_HEIGHT).toFixed(5)})), 0.0);
  vec2 crest = textureLod(uMirror, vec2(column, ${((MIRROR_HEIGHT - 0.5) / MIRROR_HEIGHT).toFixed(5)}), 0.0).rg;
  float cover = smoothstep(-soft, soft, dot(crest, vec2(${(65280 / 65535 * MIRROR_SLOPE).toFixed(7)}, ${(255 / 65535 * MIRROR_SLOPE).toFixed(7)})) - slope);
  float sh = sampleCloudShadow(p.xz);
  float lowSun = 1.0 - smoothstep(0.16, 0.45, uSunDir.y);
  vec3 refl = vec3(0.0);
  if (cover < 1.0) {
    vec3 up = normalize(vec3(R.x, max(R.y, 0.02), R.z));
    refl = sampleBakedSky(up);
  }
  if (cover > 0.0) {
    vec3 mn = vec3(m.r * 2.0 - 1.0, 0.0, m.g * 2.0 - 1.0);
    mn.y = sqrt(max(1.0 - dot(mn.xz, mn.xz), 0.04));
    float range = ${MIRROR_NEAR.toFixed(1)} * exp(m.a * ${MIRROR_DECADES.toFixed(2)});
    vec3 far = uCamPos + vec3(R.x, R.y, R.z) * (range / flatR);
    float snow, wood;
    vec3 alb = alpineAlbedo(m.b * ${MIRROR_ALTITUDE.toFixed(1)}, range, mn.y, 0.5, snow, wood);
    alb = mix(alb, coniferTone(0.5, 0.5, 0.6, 0.5), wood);
    float shelter = 1.0 - lowSun * 0.69 * (1.0 - smoothstep(65.0, 550.0, far.y));
    vec3 fill = mix(uAmbientColor, vec3(0.20, 0.26, 0.49), lowSun * 0.52 * (1.0 - night));
    vec3 rock = alb * (fill * (0.30 + 0.36 * mn.y) + uSunColor * (0.54 * max(dot(mn, slopeSun()), 0.0) * shelter * sh));
    rock *= mix(vec3(1.0), vec3(0.55, 0.75, 1.06), night);
    float crag = smoothstep(120.0, 330.0, far.y);
    rock = slopeAir(rock, far, uCamPos, range, max(0.05 + 0.40 * crag, 0.50 * wood));
    // Carry the vertical texture of the pines into the still water at the bank.
    float trees = mVnoise(vec2(column * 2080.0 + ripple * 3.0, slope * 87.0));
    rock *= 1.0 + (trees - 0.5) * 0.28 * wood * (1.0 - smoothstep(0.01, 0.085, slope));
    refl = mix(refl, rock, cover);
  }
  refl *= mix(vec3(0.40, 0.75, 0.96), mix(vec3(0.70, 0.82, 0.95), vec3(0.98, 0.88, 0.98), lowSun), max(lowSun, uAtmosphereExt.y));
  refl = mix(refl, uGroundFog.rgb, uAtmosphereExt.x * (1.0 - exp(-dist * 0.0022)) * 0.8);
  refl += vec3(0.42, 0.56, 0.88) * (lightning * 0.5);

  // Broken path of light, narrow along the azimuth of the key.
  vec3 key = normalize(mix(uSunDir, uMoonDir, smoothstep(0.05, 0.5, night)));
  float rs = max(dot(R, key), 0.0);
  float alignment = dot(R.xz, key.xz) * inversesqrt(max(1e-6, flatR * flatR * dot(key.xz, key.xz)));
  float path = exp(-145.0 * max(0.0, 1.0 - alignment));
  // Fine ridges catch the sky even away from the direct sun.
  float glints = smoothstep(0.23, 0.63, ripple) * rough;
  refl *= 1.0 + 0.74 * rough * ripple;
  refl += uAmbientColor * vec3(0.18, 0.32, 0.39) * (0.46 * glints + 0.055 * rough);
  float low = 1.0 - smoothstep(0.16, 0.48, key.y);
  vec3 sparkle = uSunColor * (sh * (1.0 - 0.88 * uAtmosphereExt.y)
       * (pow(rs, 680.0) * (0.18 + glints) + path * (0.05 + glints) * (0.24 * low + 0.34 * night)));
  // Display-space premultiplied blend: grade first, then weight.
  oFrag = vec4(galleryGrade(refl + sparkle / max(F, 0.12)) * F, F);
}`;

// ---------------------------------------------------------------------------
// 4. Distant Soaring Bird Flock Shaders (1 Instanced Draw Call)
// ---------------------------------------------------------------------------
export const BIRDS_VS = `#version 300 es
precision highp float;
layout(location = 0) in vec3 aLocal;
layout(location = 1) in vec4 aOrbit;
layout(location = 2) in vec4 aParams;

uniform mat4 uViewProj;
uniform vec4 uWindVec;

out vec3 vWorld;
out float vWing;

void main() {
  float t = uWindVec.w;
  float ang = aParams.y + t * aParams.x;
  float rad = aOrbit.w;
  vec2 drift = vec2(sin(t * 0.07 + aParams.y) * 28.0, cos(t * 0.055 + aParams.y * 1.3) * 22.0);
  vec3 center = vec3(
    aOrbit.x + drift.x + cos(ang) * rad,
    aOrbit.y + sin(t * 0.35 + aParams.y * 2.1) * 5.5,
    aOrbit.z + drift.y + sin(ang) * rad
  );
  float dirSign = sign(aParams.x);
  vec3 fwd = normalize(vec3(-sin(ang) * dirSign, 0.0, cos(ang) * dirSign));
  vec3 right = normalize(cross(fwd, vec3(0.0, 1.0, 0.0)));
  vec3 up = cross(right, fwd);
  float bank = 0.28 * dirSign;
  float cb = cos(bank), sb = sin(bank);
  vec3 rBank = right * cb + up * sb;
  vec3 uBank = up * cb - right * sb;

  float glideEnv = smoothstep(0.15, 0.65, sin(t * 0.55 + aParams.y * 3.7));
  float flap = sin(t * aParams.z + aParams.y * 11.0) * (0.20 + 0.80 * glideEnv);
  float span = abs(aLocal.x);
  vec3 lp = aLocal * aParams.w;
  lp.y += span * span * flap * 0.58 * aParams.w;
  lp.y -= span * 0.10 * aParams.w;

  vec3 worldPos = center + rBank * lp.x + uBank * lp.y + fwd * lp.z;
  vWorld = worldPos;
  vWing = span;
  gl_Position = uViewProj * vec4(worldPos, 1.0);
}`;

export const BIRDS_FS = `#version 300 es
precision highp float;
precision highp int;
precision highp sampler2D;
${SKY_BASE_GLSL}
${GALLERY_LIGHT}

uniform vec3 uCamPos;
uniform vec3 uSunColor;
uniform vec3 uAmbientColor;

in vec3 vWorld;
in float vWing;
out vec4 oFrag;

void main() {
  vec3 base = mix(vec3(0.032, 0.036, 0.044), vec3(0.075, 0.078, 0.085), vWing);
  float sh = sampleCloudShadow(vWorld.xz);
  vec3 col = base * (uAmbientColor * 0.7 + uSunColor * 0.25 * sh);
  col = applyAerialPerspective(col, vWorld, uCamPos);
  oFrag = vec4(galleryGrade(col), 1.0);
}`;

// ---------------------------------------------------------------------------
// Geometry Builders
// ---------------------------------------------------------------------------

// Higher-resolution adaptive polar grid: crisp craggy mountain ridges & smooth valley shorelines.
