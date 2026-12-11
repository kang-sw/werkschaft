import { GALLERY_NOISE, GALLERY_LIGHT } from './gallery-atmosphere.ts';
import { SKY_BASE_GLSL } from './sky-shaders.ts';
import { MEADOW_COMMON_GLSL, MEADOW_WIND } from './ground-meadow-shaders.ts';
export const RIBBON_VS = `#version 300 es
precision highp float;

layout(location = 0) in vec4 aVert;     // x: local X (-0.5..0.5), y: height (0..1.08), z: arch Z, w: peak phase (0..1)
layout(location = 1) in vec4 aInstPos;  // xyz: world root position, w: seed (0..1)
layout(location = 2) in vec4 aInstMeta; // x: terrain N.x, y: terrain N.z, z: width (m), w: height (m)
layout(location = 3) in float aInstKind;// 0.0: hillside meadow, 1.0: lakeside reed/sedge, 2.0: distant evergreens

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

${GALLERY_NOISE}
${MEADOW_WIND}

void main() {
  vec3 root = aInstPos.xyz;
  float seed = aInstPos.w;
  vec3 toCam = uCamPos - root;
  float dist = length(toCam);

  // Cylindrical Y-axis billboard with wide organic yaw variation so tuft clusters NEVER align into corduroy stripes!
  vec2 fwdXZ = normalize(toCam.xz + vec2(1e-5, 0.0));
  float yawJitter = (fract(seed * 23.71) - 0.5) * (aInstKind > 1.5 ? 0.95 : 1.32);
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

  if (aInstKind > 1.5) windDisp *= 0.035;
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
out vec4 oFrag;

void main() {
  vec3 V = normalize(uCamPos - vWorld);
  vec3 bN = normalize(vNormal);
  if (!gl_FrontFacing) bN = -bN;
  // Blend 82% terrain normal so overlapping tuft clusters melt seamlessly into the hillside with zero horizontal bar edges!
  vec3 n = normalize(mix(bN, normalize(vTerrainN), 0.82));

  // Attenuate the internal ribs as their period approaches a pixel.
  float phase = vU * 56.0 + vSeed * 29.0 + vH * 2.6;
  float ribWeight = 1.0 - smoothstep(1.3, 3.1, fwidth(phase));
  if (vKind > 1.5) {
    // Distant evergreens share the sedge mesh. Keep their wind response
    // small and pick up rim light only on the exposed crowns.
    float light = smoothstep(0.15, 1.0, vH) * (0.45 + 0.55 * vSeed);
    vec3 green = mix(vec3(0.012, 0.041, 0.038), vec3(0.045, 0.094, 0.052), light);
    vec3 needles = mix(green, vec3(0.59, 0.70, 0.79), uWeatherEnv.y * (0.20 + 0.72 * light));
    float key = (0.09 + 0.24 * light) * sampleCloudShadow(vWorld.xz) * smoothstep(0.04, 0.45, uSunDir.y);
    vec3 trees = needles * (uAmbientColor * 0.77 + uSunColor * key);
    trees += needles * vec3(0.55, 0.68, 0.96) * uWeatherEnv.w;
    oFrag = vec4(galleryGrade(applyAerialPerspective(trees, vWorld, uCamPos)), 1.0);
    return;
  }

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
// 3. Calm Cloud-Reflecting Valley Lake Shaders (1 Draw Call, Zero Raymarching)
// ---------------------------------------------------------------------------
export const LAKE_VS = `#version 300 es
precision highp float;
layout(location = 0) in vec3 aPos;
uniform mat4 uViewProj;
out vec3 vWorld;
out float vRidge;
void main() {
  vWorld = vec3(aPos.x, 0.0, aPos.y);
  vRidge = aPos.z;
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

in vec3 vWorld;
out vec4 oFrag;

in float vRidge;

void main() {
  vec3 p = vWorld;
  float depth = lakeDepth(p.xz);
  vec3 V = normalize(uCamPos - p);
  float snowCov = uWeatherEnv.y;
  float rainInt = uWeatherEnv.z;
  float lightning = uWeatherEnv.w;
  float t = uWindVec.w;
  vec2 drift = uWindVec.xy * t;
  float gust = mVnoise(p.xz * 0.009 - drift * 0.004);
  // Projected wave normals stretch across the line of sight. Attenuate
  // subpixel ripples before they can sparkle against the far shore.
  float pixel = length(fwidth(p.xz));
  float swell = mVnoise(p.xz * vec2(0.15, 0.24) - drift * 0.024) - 0.5;
  float ripple = mVnoise(p.xz * vec2(0.46, 0.82) - drift * 0.078) - 0.5;
  float strength = (0.38 + 0.054 * uWindVec.z) * (0.64 + gust) * (1.0 - 0.58 * snowCov);
  vec2 grad = vec2(ripple * 0.014, swell * 0.025 + ripple * 0.035 / (1.0 + pixel)) * strength;
  if (rainInt > 0.01) {
    grad += rainRipple(p.xz * 0.14, t) * (0.044 * rainInt / (1.0 + pixel));
  }
  vec3 n = normalize(vec3(-grad.x, 1.0, -grad.y));
  vec3 R = reflect(-V, n);
  float cloudSh = sampleCloudShadow(p.xz);
  float F = clamp(0.83 - 2.2 * max(dot(n, V), 0.0), 0.28, 0.84);
  F *= 1.0 - 0.27 * gust + 0.14 * swell;

  float slope = abs(R.y) / max(length(R.xz), 0.001);
  float mountain = 1.0 - smoothstep(vRidge - 0.016, vRidge + 0.016, slope);
  float cap = smoothstep(0.66 - 0.26 * snowCov, 1.0, slope / max(vRidge, 0.001));
  vec3 reflectedRock = mix(uAmbientColor * vec3(0.13, 0.22, 0.28), uGroundFog.rgb * 0.64, cap);
  vec3 refl = reflectedRock;
  if (mountain < 1.0) {
    vec3 up = vec3(R.x, abs(R.y), R.z);
    vec3 sky = valleySky(up, dot(up, uSunDir));
    vec4 cloud = cloudLayerSample(1, atan(up.x, -up.z), asin(min(up.y, 1.0)));
    sky = mix(sky, uCloudAmbTop, cloud.a * uCloudsEnabled);
    refl = mix(sky, reflectedRock, mountain);
  }

  // Glacial turquoise-to-deep-slate water body tint (shifts cool silver-slate in overcast/rain, icy slate in snow).
  vec3 lightBody = uSunColor * (max(uSunDir.y, 0.0) * cloudSh * 0.32) + uAmbientColor * 0.62;
  vec3 shallowCol = mix(vec3(0.042, 0.245, 0.255), vec3(0.11, 0.17, 0.21), clamp(uAtmosphereExt.y * 0.65 + snowCov * 0.45, 0.0, 0.85));
  vec3 deepCol = mix(vec3(0.012, 0.082, 0.122), vec3(0.032, 0.052, 0.078), clamp(uAtmosphereExt.y * 0.65 + snowCov * 0.45, 0.0, 0.85));
  vec3 body = mix(shallowCol, deepCol, smoothstep(1.2, 24.0, depth)) * lightBody;

  // Darken the reflection beneath the far bank. Break the shoreward
  // gradient with the same ripples that distort the mountain skyline.
  float bank = (1.0 - smoothstep(0.0, 9.0, depth + 1.8 * swell)) * smoothstep(395.0, 610.0, -p.z);
  vec3 col = mix(body, refl, F) * (1.0 - 0.42 * bank);

  // Broken path of light, narrow along the azimuth of the key.
  float rs = clamp(dot(R, uSunDir), 0.0, 1.0);
  float alignment = dot(R.xz, uSunDir.xz) * inversesqrt(max(1e-6, dot(R.xz, R.xz) * dot(uSunDir.xz, uSunDir.xz)));
  float path = exp(-145.0 * max(0.0, 1.0 - alignment));
  float glints = smoothstep(0.10, 0.63, ripple + swell) / (1.0 + 0.18 * pixel);
  float low = 1.0 - smoothstep(0.16, 0.48, uSunDir.y);
  col += uSunColor * cloudSh * (1.0 - 0.88 * uAtmosphereExt.y)
       * (pow(rs, 680.0) * (0.18 + glints) + path * (0.07 + glints) * (0.29 * low + 0.40 * uAtmosphereExt.z));
  if (lightning > 0.001) {
    col += vec3(0.42, 0.56, 0.88) * (lightning * (0.20 + 0.55 * F));
  }

  vec3 shoreTint = vec3(0.065, 0.105, 0.075) * uSeasonTint.rgb * (uSunColor * max(uSunDir.y, 0.1) * cloudSh * 0.32 + uAmbientColor * 0.62);
  shoreTint = mix(shoreTint, vec3(0.60, 0.66, 0.74) * uAmbientColor * 0.8, snowCov * 0.65);
  col = mix(col, shoreTint, (1.0 - smoothstep(0.02, 0.45, depth)) * 0.55);

  col = applyAerialPerspective(col, p, uCamPos);
  oFrag = vec4(galleryGrade(col), 1.0);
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
