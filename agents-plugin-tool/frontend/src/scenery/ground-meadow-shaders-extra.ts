import { SKY_BASE_GLSL } from './sky-shaders.ts';
import { MEADOW_COMMON_GLSL } from './ground-meadow-shaders.ts';
export const RIBBON_VS = `#version 300 es
precision highp float;

layout(location = 0) in vec4 aVert;     // x: local X (-0.5..0.5), y: height (0..1.08), z: arch Z, w: peak phase (0..1)
layout(location = 1) in vec4 aInstPos;  // xyz: world root position, w: seed (0..1)
layout(location = 2) in vec4 aInstMeta; // x: terrain N.x, y: terrain N.z, z: width (m), w: height (m)
layout(location = 3) in float aInstKind;// 0.0: hillside meadow, 1.0: lakeside reed/sedge, 2.0: far-shore meadow bank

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

float rHash(vec2 p) {
  uvec2 q = uvec2(ivec2(floor(p)) + ivec2(16777216)) * uvec2(1597334673u, 3812015801u);
  uint n = (q.x ^ q.y) * 1597334673u;
  return float(n >> 8u) * (1.0 / 16777216.0);
}
float rVnoise(vec2 p) {
  vec2 i = floor(p);
  vec2 f = p - i;
  vec2 u = f * f * (3.0 - 2.0 * f);
  return mix(mix(rHash(i), rHash(i + vec2(1.0, 0.0)), u.x),
             mix(rHash(i + vec2(0.0, 1.0)), rHash(i + vec2(1.0, 1.0)), u.x), u.y);
}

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

  // Gentle near fade-in (< 17m) + smooth far fade-out at outer hillside wing (> 230m) so isolated cards never sit stranded.
  float nearRamp = aInstKind > 0.5 ? 1.0 : smoothstep(10.0, 18.0, dist);
  float wingFade = aInstKind > 0.5 ? 1.0 : (1.0 - smoothstep(235.0, 315.0, dist));
  float width = aInstMeta.z;
  float height = aInstMeta.w * nearRamp * wingFade;
  float h = clamp(aVert.y, 0.0, 1.08);
  float hNorm = clamp(h, 0.0, 1.0);
  float h2 = hNorm * hNorm;

  // Dual-wave wind driven by sky-base uWindVec + per-peak ripple along the serrated top edge.
  float spd = uWindVec.z;
  float t = uWindVec.w;
  vec2 wDir = spd > 0.05 ? uWindVec.xy / spd : vec2(0.85, -0.52);
  vec2 wPerp = vec2(-wDir.y, wDir.x);
  float along = dot(root.xz, wDir);
  float across = dot(root.xz, wPerp);
  float warp = rVnoise(root.xz * 0.035 - wDir * t * 0.08) * 3.4;
  float g1 = sin(along * 0.145 - t * (0.85 + spd * 0.24) + warp);
  float g2 = sin(along * 0.062 + across * 0.048 - t * (0.45 + spd * 0.13) + 1.7);
  float gust = clamp(0.5 + 0.34 * g1 + 0.22 * g2, 0.0, 1.0);

  float peakWave = sin(t * (2.2 + spd * 0.22) + seed * 37.0 + aVert.w * 7.5) * 0.65
                 + sin(t * (3.9 + spd * 0.30) + aVert.w * 13.0) * 0.35;
  float bendGain = (0.06 + clamp(spd / 16.0, 0.0, 1.1) * 0.44) * (aInstKind > 0.5 && aInstKind < 1.5 ? 1.20 : 1.0);
  float lean = (0.15 + 0.85 * gust) * bendGain + peakWave * (0.03 + 0.04 * clamp(spd / 14.0, 0.0, 1.0));
  vec2 windDisp = wDir * (lean * height * h2) + wPerp * (peakWave * 0.04 * height * h2);

  float xWorld = aVert.x * width;
  float archWorld = aVert.z * min(width * 0.22, 0.85);
  float sinkBase = aInstKind > 1.5 ? -0.35 : -0.14 * max(height, 0.4);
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

  // Internal fine vertical blade-rib micro-shading; soft root AO (0.74) melts seamlessly into nearMeadowCol (no dark base dashes!).
  float bladeRib = 0.5 + 0.5 * sin(vU * 56.0 + vSeed * 29.0 + vH * 2.6);
  float clumpVar = 0.90 + 0.20 * fract(vSeed * 11.37);
  float ao = mix(0.74, 1.0, pow(clamp(vH, 0.0, 1.0), 1.15)) * (0.91 + 0.16 * bladeRib);

  vec3 basePatch = meadowPatchColor(vWorld.xz);
  vec3 canopyTip = vec3(0.168, 0.192, 0.056);
  vec3 groundMatch = mix(basePatch * 0.96, canopyTip * 0.88, 0.16);
  vec3 tipTint = mix(vec3(0.175, 0.218, 0.058), vec3(0.255, 0.215, 0.068), fract(vSeed * 6.73));
  vec3 alb = mix(groundMatch * 0.98, mix(basePatch * 1.16, tipTint, 0.34), smoothstep(0.14, 0.94, vH)) * clumpVar;

  if (vKind > 0.5 && vKind < 1.5) {
    // Lakeside reed / sedge clusters: lush deep emerald-olive stalks with warm golden-ochre plumes hugging the water bank.
    vec3 sedgeBase = mix(groundMatch * 0.85, vec3(0.036, 0.082, 0.034), 0.65);
    vec3 sedgeTip = mix(vec3(0.21, 0.20, 0.068), vec3(0.32, 0.25, 0.085), fract(vSeed * 9.1));
    alb = mix(sedgeBase, sedgeTip, smoothstep(0.20, 0.90, vH)) * clumpVar;
  } else if (vKind > 1.5) {
    // Far-shore alpine willow/shrub & lush reed banks matching deeper far-hill pasture.
    vec3 farPasture = mix(vec3(0.034, 0.072, 0.030), vec3(0.085, 0.118, 0.040), fract(vSeed * 4.3));
    alb = mix(farPasture * 0.78, mix(farPasture * 1.12, tipTint * 0.85, 0.22), smoothstep(0.18, 0.94, vH)) * clumpVar;
  }
  alb = applySeasonMeadow(alb, vWorld.xz, vH);

  float wetness = uWeatherEnv.x;
  float snowCov = uWeatherEnv.y;
  float lightning = uWeatherEnv.w;

  // Match terrain snowdrift + upper-tip frost dusting so mid-field ribbons melt seamlessly into snowy hillsides.
  float driftNoise = mFbm2Lo(vWorld.xz * 0.016 + vec2(5.1, -3.4));
  float frostMask = snowCov * clamp(smoothstep(0.24, 0.86, vH) * 0.65 + smoothstep(0.56 - snowCov * 0.48, 0.90 - snowCov * 0.35, driftNoise) * 0.55, 0.0, 1.0);
  alb = mix(alb, vec3(0.76, 0.82, 0.89), frostMask * 0.86);
  float dryWet = wetness * (1.0 - frostMask);
  alb *= mix(1.0, 0.70, dryWet * 0.80);

  float cloudSh = sampleCloudShadow(vWorld.xz);
  float ndl = max(dot(n, uSunDir), 0.0);
  float wrapDiff = clamp((dot(n, uSunDir) + 0.36) / 1.36, 0.0, 1.0);

  float backView = pow(clamp(dot(-V, uSunDir), 0.0, 1.0), 2.8);
  float sssWeight = pow(clamp(vH, 0.0, 1.0), 1.35) * (0.36 + 0.64 * backView) * (1.0 - frostMask * 0.85);
  vec3 sssTint = ((vKind > 0.5 && vKind < 1.5) ? vec3(0.42, 0.36, 0.11) : vec3(0.28, 0.34, 0.072)) * uSeasonTint.rgb;
  vec3 sssCol = sssTint * uSunColor * sssWeight * cloudSh * 0.42;

  float windSheen = (vGust - 0.44) * clamp(uWindVec.z / 14.0, 0.15, 1.0) * vH * 0.28 * (1.0 - frostMask * 0.7);
  float wetSheen = pow(1.0 - max(dot(n, V), 0.0), 3.0) * dryWet * 0.38;
  vec3 skyAmb = mix(uAmbientColor * 0.46, uAmbientColor * 1.05, 0.5 + 0.5 * n.y);
  vec3 col = alb * (uSunColor * (mix(ndl, wrapDiff, 0.48) * cloudSh * 0.46) + skyAmb * 0.78) * ao;
  col += sssCol * ao;
  col += alb * uSunColor * max(windSheen, 0.0) * cloudSh * 0.36;
  col += uAmbientColor * wetSheen * ao;
  if (lightning > 0.001) {
    col += alb * vec3(0.52, 0.65, 0.94) * (lightning * 0.42 * ao);
  }

  col = applyAerialPerspective(col, vWorld, uCamPos);
  oFrag = vec4(skyGrade(col), 1.0);
}`;

// ---------------------------------------------------------------------------
// 3. Calm Cloud-Reflecting Valley Lake Shaders (1 Draw Call, Zero Raymarching)
// ---------------------------------------------------------------------------
export const LAKE_VS = `#version 300 es
precision highp float;
layout(location = 0) in vec3 aPos;
uniform mat4 uViewProj;
out vec3 vWorld;
void main() {
  vWorld = aPos;
  gl_Position = uViewProj * vec4(aPos, 1.0);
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

// Lightweight analytic alpine silhouette reflection aligned with the open alpine meadows & peaks.
vec3 evalMountainReflection(vec3 reflDir, vec3 skyCol, float cloudSh) {
  float el = asin(clamp(reflDir.y, 0.0, 1.0));
  if (el > 0.22) return skyCol;
  float az = atan(reflDir.x, -reflDir.z);
  float r1 = 0.062 + 0.033 * sin(az * 3.2 + 0.4) + 0.022 * cos(az * 7.6 - 1.1)
           + 0.013 * abs(sin(az * 14.5 + 2.2)) + 0.006 * sin(az * 29.0);
  float colMod = 1.0 - 0.24 * exp(-pow((az - 0.03) / 0.18, 2.0));
  float ridgeEl = max(0.022, r1 * colMod);
  float mMask = 1.0 - smoothstep(ridgeEl - 0.012, ridgeEl + 0.007, el);
  if (mMask <= 0.001) return skyCol;

  float snowCov = uWeatherEnv.y;
  float hFrac = clamp(el / max(ridgeEl, 0.01), 0.0, 1.0);
  vec3 meadowBase = vec3(0.065, 0.105, 0.038) * uSeasonTint.rgb;
  meadowBase = mix(meadowBase, vec3(0.68, 0.74, 0.82), snowCov * 0.70);
  vec3 rockFace = vec3(0.11, 0.118, 0.132);
  vec3 snowCap = vec3(0.68, 0.74, 0.84);
  vec3 mAlb = mix(meadowBase, rockFace, smoothstep(0.28, 0.62, hFrac));
  mAlb = mix(mAlb, snowCap, smoothstep(mix(0.68, 0.34, snowCov), mix(0.92, 0.66, snowCov), hFrac));
  float lit = 0.35 + 0.65 * clamp(uSunDir.y * 1.4 + 0.25, 0.0, 1.0) * cloudSh;
  vec3 mCol = mAlb * (uSunColor * 0.28 * lit + uAmbientColor * 0.62);
  if (uWeatherEnv.w > 0.001) mCol += mAlb * vec3(0.45, 0.58, 0.88) * uWeatherEnv.w * 0.45;
  mCol = mix(mCol, uGroundFog.rgb * 0.88, clamp(0.26 + 0.24 * uHaze + 0.38 * uAtmosphereExt.x, 0.0, 0.86));
  return mix(skyCol, mCol, mMask * 0.86);
}

void main() {
  vec3 p = vWorld;
  float depth = lakeDepth(p.xz);
  vec3 toC = uCamPos - p;
  float dist = length(toC);
  vec3 V = toC / max(dist, 1e-4);

  vec2 fw = fwidth(p.xz);
  float fwm = max(fw.x, fw.y);

  float snowCov = uWeatherEnv.y;
  float rainInt = uWeatherEnv.z;
  float lightning = uWeatherEnv.w;

  // 2-octave wind micro-ripples driven by sky-base uWindVec (calmer icy surface in snow/winter).
  float spd = uWindVec.z;
  float t = uWindVec.w;
  vec2 wDir = spd > 0.05 ? uWindVec.xy / spd : vec2(0.85, -0.52);
  float windGain = (0.30 + clamp(spd / 16.0, 0.0, 1.15) * 0.82) * mix(1.0, 0.48, snowCov * 0.85);
  float gust = smoothstep(0.32, 0.78, mFbm2Lo(p.xz * 0.0055 - wDir * t * 0.045));

  vec2 q1 = p.xz * 0.19 - wDir * t * (0.28 + spd * 0.05);
  float h1a = mVnoise(q1);
  float h1x = mVnoise(q1 + vec2(0.08, 0.0));
  float h1z = mVnoise(q1 + vec2(0.0, 0.08));
  vec2 g1 = vec2(h1x - h1a, h1z - h1a) / 0.08 * (0.015 * windGain * (0.55 + 0.65 * gust)) / (1.0 + fwm * 0.45);

  vec2 q2 = mat2(0.76, -0.65, 0.65, 0.76) * p.xz * 0.62 - wDir * t * (0.55 + spd * 0.09);
  float h2a = mVnoise(q2);
  float h2x = mVnoise(q2 + vec2(0.07, 0.0));
  float h2z = mVnoise(q2 + vec2(0.0, 0.07));
  vec2 g2 = vec2(h2x - h2a, h2z - h2a) / 0.07 * (0.010 * windGain * (0.45 + 0.85 * gust)) / (1.0 + fwm * 1.8);

  vec2 grad = g1 + g2;
  // Animated concentric raindrop ripple rings on the valley lake when raining!
  if (rainInt > 0.01) {
    float rippleAtten = 1.0 / (1.0 + fwm * 0.55);
    vec2 r1 = rainRippleLayer(p.xz, 0.14, t, 3.7);
    vec2 r2 = rainRippleLayer(p.xz, 0.29, t * 1.18, 27.1);
    grad += (r1 * 0.075 + r2 * 0.050) * rainInt * rippleAtten;
  }
  vec3 n = normalize(vec3(-grad.x, 1.0, -grad.y));

  float cloudSh = sampleCloudShadow(p.xz);
  float NdV = max(dot(n, V), 0.0);
  float F = 0.02 + 0.98 * pow(1.0 - NdV, 5.0);
  F = clamp(F * 1.12 + 0.035, 0.0, 1.0);

  vec3 R = reflect(-V, n);
  vec3 rUp = normalize(vec3(R.x, abs(R.y), R.z));
  vec3 skyRefl = sampleBakedSkyRGBA(rUp).rgb;
  vec3 refl = evalMountainReflection(rUp, skyRefl, cloudSh);

  // Glacial turquoise-to-deep-slate water body tint (shifts cool silver-slate in overcast/rain, icy slate in snow).
  vec3 lightBody = uSunColor * (max(uSunDir.y, 0.0) * cloudSh * 0.32) + uAmbientColor * 0.62;
  vec3 shallowCol = mix(vec3(0.042, 0.245, 0.255), vec3(0.11, 0.17, 0.21), clamp(uAtmosphereExt.y * 0.65 + snowCov * 0.45, 0.0, 0.85));
  vec3 deepCol = mix(vec3(0.012, 0.082, 0.122), vec3(0.032, 0.052, 0.078), clamp(uAtmosphereExt.y * 0.65 + snowCov * 0.45, 0.0, 0.85));
  vec3 body = mix(shallowCol, deepCol, smoothstep(1.2, 24.0, depth)) * lightBody;

  vec3 col = mix(body, refl, F);

  // Subtle bright silver ripple sparkle rings during rainfall.
  if (rainInt > 0.01) {
    float rAmp = clamp(length(grad - g1 - g2) * 14.0, 0.0, 1.0);
    col += (uAmbientColor * 0.48 + vec3(0.18, 0.24, 0.32) * lightning) * (rAmp * rainInt * 0.45);
  }

  float sunUp = smoothstep(-0.02, 0.08, uSunDir.y);
  float rs = max(dot(R, uSunDir), 0.0);
  float glintScale = mix(1.0, 0.22, uAtmosphereExt.y * 0.85);
  col += uSunColor * (pow(rs, 420.0) * 18.0 + pow(rs, 54.0) * 0.22 + pow(rs, 140.0) * 3.8 * uAtmosphereExt.z)
       * cloudSh * sunUp * (0.55 + 0.65 * gust) * glintScale;

  if (lightning > 0.001) {
    col += vec3(0.42, 0.56, 0.88) * (lightning * (0.20 + 0.55 * F));
  }

  vec3 shoreTint = vec3(0.065, 0.105, 0.075) * uSeasonTint.rgb * (uSunColor * max(uSunDir.y, 0.1) * cloudSh * 0.32 + uAmbientColor * 0.62);
  shoreTint = mix(shoreTint, vec3(0.60, 0.66, 0.74) * uAmbientColor * 0.8, snowCov * 0.65);
  col = mix(col, shoreTint, (1.0 - smoothstep(0.02, 0.45, depth)) * 0.55);

  col = applyAerialPerspective(col, p, uCamPos);
  oFrag = vec4(skyGrade(col), 1.0);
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
  oFrag = vec4(skyGrade(col), 1.0);
}`;

// ---------------------------------------------------------------------------
// Geometry Builders
// ---------------------------------------------------------------------------

// Higher-resolution adaptive polar grid: crisp craggy mountain ridges & smooth valley shorelines.
