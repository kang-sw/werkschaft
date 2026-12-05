import { SKY_BASE_GLSL } from './sky-shaders.ts';
export const MEADOW_COMMON_GLSL = `
float mHash(vec2 p) {
  uvec2 q = uvec2(ivec2(floor(p)) + ivec2(16777216)) * uvec2(1597334673u, 3812015801u);
  uint n = (q.x ^ q.y) * 1597334673u;
  return float(n >> 8u) * (1.0 / 16777216.0);
}
float mVnoise(vec2 p) {
  vec2 i = floor(p);
  vec2 f = p - i;
  vec2 u = f * f * (3.0 - 2.0 * f);
  return mix(mix(mHash(i), mHash(i + vec2(1.0, 0.0)), u.x),
             mix(mHash(i + vec2(0.0, 1.0)), mHash(i + vec2(1.0, 1.0)), u.x), u.y);
}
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
  float hw = 245.0 + 95.0 * smoothstep(-230.0, -520.0, p.y) - 55.0 * smoothstep(-640.0, -840.0, p.y)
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
  float pDry = smoothstep(0.62, 0.85, mFbm2Lo(xz * 0.036 + vec2(22.1, 14.5)));
  vec3 deepHollow = vec3(0.036, 0.082, 0.028);
  vec3 highlandGreen = vec3(0.078, 0.138, 0.042);
  vec3 sunlitOlive = vec3(0.148, 0.184, 0.052);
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
// Procedural expanding concentric raindrop rings on water surfaces (zero extra draw calls).
vec2 rainRippleLayer(vec2 p, float scale, float t, float seedOff) {
  vec2 gp = p * scale;
  vec2 cell = floor(gp);
  vec2 f = fract(gp);
  vec2 acc = vec2(0.0);
  for (int dy = -1; dy <= 1; ++dy) {
    for (int dx = -1; dx <= 1; ++dx) {
      vec2 nb = cell + vec2(float(dx), float(dy));
      float h1 = mHash(nb + seedOff);
      float h2 = mHash(nb * 1.37 + seedOff + 19.3);
      float phase = fract(t * (1.25 + 0.75 * h1) + h2);
      vec2 center = vec2(dx, dy) + vec2(0.22 + 0.56 * h1, 0.22 + 0.56 * h2);
      vec2 dv = f - center;
      float d = length(dv);
      float rad = phase * 0.46;
      float ring = d - rad;
      float env = exp(-ring * ring * 140.0) * (1.0 - phase) * smoothstep(0.0, 0.10, phase);
      float wave = cos(ring * 36.0) * env;
      acc += (dv / max(d, 0.015)) * wave;
    }
  }
  return acc;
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
  vec2 fw = fwidth(p.xz);
  float fwm = max(max(fw.x, fw.y), 1e-4);
  float detail = 1.0 - smoothstep(0.8, 7.0, fwm);
  float y = p.y;

  float nA = mFbm2(p.xz * 0.0014 + vec2(3.1, -2.4));
  float nB = mFbm2Lo(p.xz * 0.009 + vec2(-5.2, 8.7));
  float nC = mFbm2(p.xz * 0.028 + vec2(y * 0.012, -y * 0.009));

  // Craggy alpine granite & slate cliffs with strong geological strata bands and dark fracture streaks.
  float strata = sin(y * 0.095 + nA * 10.0 + mFbm2Lo(p.xz * 0.0036) * 6.5) * (0.4 + 0.6 * nB);
  vec3 rockDark = vec3(0.095, 0.102, 0.116);
  vec3 rockSlate = vec3(0.165, 0.162, 0.165);
  vec3 rockWarm = vec3(0.245, 0.210, 0.180);
  vec3 rock = mix(rockDark, rockSlate, smoothstep(0.22, 0.65, nC));
  rock = mix(rock, rockWarm, smoothstep(0.45, 0.85, nA + strata * 0.18) * 0.62);
  rock *= 0.72 + 0.42 * mVnoise(vec2(p.x * 0.024 + p.z * 0.019, y * 0.011));
  rock *= 0.88 + 0.14 * strata;

  // Strong multi-scale relief bump on rocky mountain slopes so cliffs look carved, not smooth.
  float hb = (mFbm2(p.xz * 0.045 + vec2(y * 0.026)) * 2.1 + strata * 0.38) * (0.25 + 0.75 * detail);

  float wetness = uWeatherEnv.x;
  float snowCov = uWeatherEnv.y;
  float lightning = uWeatherEnv.w;

  // Alpine snowfields & glaciers: snowline drops smoothly in snow/winter while leaving steep craggy granite cliffs exposed!
  float snowLine = mix(395.0, 62.0, snowCov) + 195.0 * (nA - 0.5) + 75.0 * (nB - 0.5);
  float gullyCatch = (1.0 - vAO) * 0.58 + smoothstep(0.55, 0.82, nC) * 0.16;
  float snowHold = smoothstep(mix(0.56, 0.54, snowCov), mix(0.78, 0.74, snowCov), ng.y + gullyCatch);
  float snowStrata = smoothstep(0.32, 0.72, nB + strata * 0.22);
  float mtnSnow = smoothstep(snowLine - 60.0, snowLine + 110.0, y) * clamp(snowHold * (0.68 + 0.45 * snowStrata), 0.0, 1.0);
  // Organic snow-dusted plateau & valley slopes during snow/winter (preserves rolling terrain & windswept dark patches).
  float driftNoise = mFbm2Lo(p.xz * 0.016 + vec2(5.1, -3.4)) * 0.65 + nB * 0.35;
  float plateauSnow = snowCov * smoothstep(0.56, 0.84, ng.y) * smoothstep(0.18, 1.4, y)
                    * smoothstep(0.58 - snowCov * 0.48, 0.92 - snowCov * 0.34, driftNoise);
  float snow = clamp(max(mtnSnow, plateauSnow * 0.86), 0.0, 1.0);

  // Scree & talus aprons below cliffs and above open alpine pasture belt.
  float scree = smoothstep(0.48, 0.80, ng.y)
              * smoothstep(145.0, 265.0, y) * (1.0 - smoothstep(snowLine - 15.0, snowLine + 100.0, y));
  vec3 screeCol = vec3(0.24, 0.235, 0.225) * (0.82 + 0.28 * mVnoise(p.xz * 0.38) * detail);

  // Tier 3: Open sweeping highland + far-valley alpine meadow carpet calibrated to match instanced grass tufts & ribbons!
  // Reaches cleanly down to the shoreline (y ~ 0.1m) and across richly textured open far-shore alpine hills (y ~ 265m).
  float meadowMask = (1.0 - smoothstep(155.0, 275.0, y))
                   * smoothstep(0.56, 0.76, ng.y)
                   * smoothstep(0.04, 1.15, y);
  vec3 basePatch = meadowPatchColor(p.xz);
  // Match integrated shadowed-canopy luminance of near hero grass tufts so the 30–65m handoff never jumps brighter/flatter!
  float farHill = smoothstep(235.0, 540.0, dist);
  vec3 canopyTip = vec3(0.168, 0.192, 0.056);
  vec3 nearMeadowCol = mix(basePatch * 0.80, mix(basePatch * 0.96, canopyTip * 0.88, 0.16), smoothstep(10.0, 52.0, dist));

  // Rich 3-scale open alpine pasture, heather & bilberry mottling on far-shore hills (ZERO bare clay, ZERO conifer stamps!).
  float farBroad = mFbm2(p.xz * 0.0068 + vec2(-9.2, 4.7));
  float farMed = mFbm2(p.xz * 0.022 + vec2(15.4, -11.8));
  float farHeather = smoothstep(0.54, 0.82, mFbm2Lo(p.xz * 0.015 + vec2(-3.8, 19.2)));
  float farShrubCushion = smoothstep(0.52, 0.78, mFbm2Lo(p.xz * 0.048 + vec2(7.6, -13.1)));
  vec3 farEmerald = vec3(0.038, 0.084, 0.032);
  vec3 farOlive = vec3(0.096, 0.134, 0.042);
  vec3 farFescue = vec3(0.152, 0.140, 0.048);
  vec3 farHeath = vec3(0.058, 0.082, 0.038);
  vec3 farMeadowCol = mix(farEmerald, farOlive, smoothstep(0.24, 0.76, farBroad));
  farMeadowCol = mix(farMeadowCol, farFescue, farHeather * 0.50);
  farMeadowCol = mix(farMeadowCol, farHeath, farShrubCushion * 0.42);
  farMeadowCol *= mix(0.78, 1.22, farMed);
  vec3 meadowCol = mix(nearMeadowCol, farMeadowCol, farHill);
  meadowCol = applySeasonMeadow(meadowCol, p.xz, 0.35);
  // Subtle soil depth directly underfoot (< 9m) where near hero tufts densely cover the ground.
  float underFoot = 1.0 - smoothstep(2.0, 10.5, dist);
  meadowCol *= mix(1.0, 0.78, underFoot * 0.55);

  // Multi-octave anisotropic grass-grain micro-texture & directional wind-gust waves (near slope AND far valley hills!).
  float spd = uWindVec.z;
  vec2 wDir = spd > 0.05 ? uWindVec.xy / spd : vec2(0.85, -0.52);
  vec2 wPerp = vec2(-wDir.y, wDir.x);
  float uAlong = dot(p.xz, wDir);
  float uAcross = dot(p.xz, wPerp);
  float fineFade = 1.0 - smoothstep(0.30, 2.8, fwm);
  float midFade = 1.0 - smoothstep(1.6, 18.0, fwm);
  float farFade = 1.0 - smoothstep(5.0, 28.0, fwm);
  float grassGrainFine = mVnoise(vec2(uAlong * 0.55, uAcross * 2.25)) * 0.60
                       + mVnoise(vec2(uAlong * 1.55 + 7.1, uAcross * 5.2 - 3.3)) * 0.40;
  float grassClumpMid = mFbm2Lo(vec2(uAlong * 0.085, uAcross * 0.18) + vec2(3.7, -9.2));
  float grassTuftFar = mFbm2Lo(vec2(uAlong * 0.028, uAcross * 0.075) + vec2(-8.4, 5.1));
  float grainShade = mix(0.80, 1.20, grassClumpMid) * mix(0.84, 1.16, grassTuftFar);
  grainShade *= mix(1.0, 0.76 + 0.48 * grassGrainFine, fineFade * 0.90);
  meadowCol *= grainShade;

  float gust = meadowWindWave(p.xz, uWindVec);
  float farGust = meadowWindWave(p.xz * 0.28 + vec2(14.0, -9.0), uWindVec);
  float blendedGust = mix(gust, farGust, smoothstep(160.0, 620.0, dist));
  float windAmt = clamp(spd / 14.0, 0.16, 1.0);
  float sheenZone = smoothstep(12.0, 38.0, dist) * meadowMask * (1.0 - snow * 0.75);
  meadowCol *= 1.0 + (blendedGust - 0.44) * 0.34 * windAmt * sheenZone;

  // Organic mossy-bank shoreline with broken wet-pebble patches strictly at water level (no continuous grey outline!).
  float pebblePatch = smoothstep(0.38, 0.76, mFbm2Lo(p.xz * 0.065 + vec2(2.3, -4.1)));
  float shore = (1.0 - smoothstep(0.02, 0.52, y + (nB - 0.5) * 0.32)) * mix(0.28, 0.82, pebblePatch);
  vec3 gravel = vec3(0.18, 0.19, 0.14) * (0.82 + 0.28 * mVnoise(p.xz * 1.8) * detail);
  gravel *= mix(0.62, 1.0, smoothstep(-0.2, 0.45, y));

  vec3 alb = rock;
  alb = mix(alb, screeCol, scree * 0.80);
  alb = mix(alb, meadowCol, meadowMask);
  alb = mix(alb, gravel, shore);
  alb = mix(alb, vec3(0.80, 0.85, 0.92), snow);
  alb = mix(alb, vec3(0.04, 0.20, 0.23), smoothstep(0.0, -3.5, y) * 0.75);
  // Rain wetness darkens porous rock, soil & turf smoothly (keeps snow bright).
  float dryWet = wetness * (1.0 - snow * 0.90);
  alb *= mix(1.0, 0.68, dryWet * 0.85);

  // Anisotropic grass-grain normal perturbation on near & far meadow slopes + carved relief on rocky cliffs.
  float grassBump = (grassGrainFine * 0.58 * fineFade + grassClumpMid * 0.82 * midFade + (farMed * 1.15 + grassTuftFar * 0.75) * farFade * farHill) * meadowMask * (1.0 - snow * 0.55);
  float totalBump = hb * (1.0 - snow * 0.65) * (1.0 - meadowMask * 0.88) + grassBump * 0.85;
  vec3 n = bumpN(ng, p, totalBump);
  float cloudSh = sampleCloudShadow(p.xz);
  float ndl = max(dot(n, uSunDir), 0.0);
  float wrapDiff = clamp((dot(n, uSunDir) + 0.36) / 1.36, 0.0, 1.0);
  float ao = mix(1.0, vAO, 0.84);

  // Match grass tuft lighting on meadow slopes (wrap diffuse + warm sunlit SSS) so sunset slopes never drop to cold mud!
  float diffTerm = mix(ndl, mix(ndl, wrapDiff, 0.50), meadowMask);
  vec3 skyAmb = mix(uAmbientColor * 0.42, uAmbientColor * 1.04, 0.5 + 0.5 * n.y);
  vec3 groundBounce = vec3(0.10, 0.11, 0.055) * max(-n.y * 0.5 + 0.5, 0.0) * (0.5 + 0.5 * cloudSh);
  vec3 col = alb * (uSunColor * (diffTerm * cloudSh * 0.46) + skyAmb * ao * 0.76 + groundBounce * 0.28);

  // Near & far meadow backlit translucency, wind-wave sheen & grazing rim light matching grass tips.
  vec3 V = normalize(uCamPos - p);
  float fresnelRim = pow(1.0 - max(dot(n, V), 0.0), 2.8);
  float backView = pow(clamp(dot(-V, uSunDir), 0.0, 1.0), 2.4);
  float sunBack = clamp(dot(-V, uSunDir) * 0.5 + 0.5, 0.0, 1.0);
  vec3 meadowSSS = (vec3(0.22, 0.27, 0.055) * uSeasonTint.rgb) * uSunColor * (0.32 + 0.68 * backView) * (0.55 + 0.45 * blendedGust) * meadowMask * (1.0 - snow) * cloudSh * mix(0.28, 0.16, farHill);
  col += meadowSSS * smoothstep(10.0, 34.0, dist);
  col += uSunColor * meadowCol * sheenZone * (0.18 * blendedGust * windAmt + 0.20 * fresnelRim * sunBack) * cloudSh;

  // Wet rain surface glossy Fresnel sky sheen on dark wet mid-to-far slopes & rocks (keeps underfoot soil dark).
  if (dryWet > 0.01) {
    float wetF = pow(1.0 - max(dot(n, V), 0.0), 3.4);
    float wetRange = smoothstep(6.0, 26.0, dist);
    col += uAmbientColor * (0.12 + 0.72 * wetF) * dryWet * wetRange * (0.35 + 0.65 * max(n.y, 0.0)) * 0.30;
  }

  // High-altitude & plateau snow bounce + subtle sheet-lightning flash illumination.
  col += uSunColor * vec3(0.11, 0.12, 0.14) * snow * ndl * cloudSh;
  if (lightning > 0.001) {
    col += alb * vec3(0.55, 0.68, 0.96) * (lightning * (0.30 + 0.45 * max(n.y, 0.0)));
  }

  col = applyAerialPerspective(col, p, uCamPos);
  oFrag = vec4(skyGrade(col), 1.0);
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
out vec3 vTerrainN;
out float vH;
out float vSide;
out float vSeed;
out float vGust;
out float vKind;

float gHash(vec2 p) {
  uvec2 q = uvec2(ivec2(floor(p)) + ivec2(16777216)) * uvec2(1597334673u, 3812015801u);
  uint n = (q.x ^ q.y) * 1597334673u;
  return float(n >> 8u) * (1.0 / 16777216.0);
}
float gVnoise(vec2 p) {
  vec2 i = floor(p);
  vec2 f = p - i;
  vec2 u = f * f * (3.0 - 2.0 * f);
  return mix(mix(gHash(i), gHash(i + vec2(1.0, 0.0)), u.x),
             mix(gHash(i + vec2(0.0, 1.0)), gHash(i + vec2(1.0, 1.0)), u.x), u.y);
}

void main() {
  vec3 root = aInstPos.xyz;
  float seed = aInstPos.w;
  vec3 toCam = uCamPos - root;
  float dist = length(toCam);

  // Tier 1 distance shaping with wide stochastic per-instance fade so zero hard cutoff edge ever appears:
  // Near (0-20m): crisp lush curved blades.
  // Mid (18-64m): smoothly widened blades + staggered per-instance fade overlapping deeply with Tier 2 meadow ribbons.
  float widthBoost = mix(1.0, 2.75, smoothstep(14.0, 56.0, dist));
  float fadeEnd = 34.0 + 30.0 * fract(seed * 17.31);
  float farSink = 1.0 - smoothstep(fadeEnd - 14.0, fadeEnd, dist);
  float h = aVert.y;
  float side = aVert.x * 2.0;

  float baseH = aInstMeta.w * aSub.x * (uKind > 0.5 ? 1.36 : 1.0) * farSink;
  float baseW = (uKind > 0.5 ? 0.025 : 0.048) * (0.84 + 0.34 * fract(seed * 7.13)) * widthBoost;

  float taper = (uKind > 0.5)
    ? mix(1.0 - 0.65 * h, 1.50 * sin(clamp((h - 0.62) / 0.38, 0.0, 1.0) * 3.14159), smoothstep(0.62, 0.72, h))
    : pow(max(1.0 - h, 0.0), 0.74);
  float halfW = baseW * taper * 0.5;

  // Cylindrical-twist + subtle view-facing yaw bias (~34%) so blades never collapse paper-thin edge-on.
  float rawYaw = aInstMeta.z + aVert.w;
  float camYaw = atan(toCam.x, toCam.z);
  float diffYaw = atan(sin(camYaw - rawYaw), cos(camYaw - rawYaw));
  float yaw = rawYaw + diffYaw * 0.34;
  float cy = cos(yaw), sy = sin(yaw);
  vec3 right = vec3(cy, 0.0, -sy);
  vec3 fwd = vec3(sy, 0.0, cy);

  // Dual-frequency wind driven directly by sky-base.js uWindVec.
  float spd = uWindVec.z;
  float t = uWindVec.w;
  vec2 wDir = spd > 0.05 ? uWindVec.xy / spd : vec2(0.85, -0.52);
  vec2 wPerp = vec2(-wDir.y, wDir.x);
  float along = dot(root.xz, wDir);
  float across = dot(root.xz, wPerp);
  float warp = gVnoise(root.xz * 0.035 - wDir * t * 0.08) * 3.4;
  float gust1 = sin(along * 0.145 - t * (0.85 + spd * 0.24) + warp);
  float gust2 = sin(along * 0.062 + across * 0.048 - t * (0.45 + spd * 0.13) + 1.7);
  float gust = clamp(0.5 + 0.34 * gust1 + 0.22 * gust2, 0.0, 1.0);

  float flutter = sin(t * (2.6 + spd * 0.28) + seed * 43.0 + along * 0.85) * 0.55
                + sin(t * (4.7 + spd * 0.35) + seed * 19.3) * 0.45;
  float bendStrength = (0.04 + clamp(spd / 16.0, 0.0, 1.15) * 0.52) * (uKind > 0.5 ? 1.28 : 1.0);
  float leanAmt = (0.14 + 0.86 * gust) * bendStrength + flutter * (0.025 + 0.045 * clamp(spd / 14.0, 0.0, 1.0));
  float h2 = h * h;

  float naturalArc = aVert.z * (0.75 + 0.5 * fract(seed * 3.7)) * baseH * h2;
  vec2 windDisp = wDir * (leanAmt * baseH * h2) + wPerp * (flutter * 0.035 * baseH * h2);
  float droop = (length(windDisp) + abs(naturalArc)) * 0.28 * h;

  vec3 localPos = right * (aVert.x * halfW * 2.0 + aSub.y * 0.036)
                + fwd * naturalArc
                + vec3(windDisp.x, baseH * h - droop - 0.035, windDisp.y);
  vec3 worldPos = root + localPos;

  vec3 tN = vec3(aInstMeta.x, sqrt(max(1.0 - aInstMeta.x * aInstMeta.x - aInstMeta.y * aInstMeta.y, 0.05)), aInstMeta.y);
  vec3 bladeN = normalize(fwd * 0.52 + right * (side * 0.68) + vec3(0.0, 0.56 + 0.34 * h, 0.0));

  vWorld = worldPos;
  vNormal = bladeN;
  vTerrainN = tN;
  vH = h;
  vSide = side;
  vSeed = seed;
  vGust = gust;
  vKind = uKind;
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
in vec3 vTerrainN;
in float vH;
in float vSide;
in float vSeed;
in float vGust;
in float vKind;
out vec4 oFrag;

void main() {
  // ZERO discard: 100% opaque hardware Early-Z geometry.
  vec3 V = normalize(uCamPos - vWorld);
  vec3 bN = normalize(vNormal);
  if (!gl_FrontFacing) bN = -bN;
  // Blend 65% terrain normal into blade normal so seams with rolling terrain vanish.
  vec3 n = normalize(mix(bN, normalize(vTerrainN), 0.65));

  // Root-to-tip AO (soft earthy shading at base, luminous tips).
  float ao = mix(0.32, 1.0, pow(clamp(vH, 0.0, 1.0), 1.6));
  vec3 basePatch = meadowPatchColor(vWorld.xz);
  float bladeVar = 0.84 + 0.34 * fract(vSeed * 13.71);
  vec3 tipTint = mix(vec3(0.18, 0.23, 0.062), vec3(0.28, 0.235, 0.075), fract(vSeed * 5.31));
  vec3 alb = mix(basePatch * 0.72, mix(basePatch * 1.24, tipTint, 0.40), smoothstep(0.15, 0.95, vH)) * bladeVar;

  if (vKind > 0.5) {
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
  float frostMask = snowCov * smoothstep(0.22, 0.88, vH + (fract(vSeed * 19.3) - 0.5) * 0.35);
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
  vec3 sssCol = (vKind > 0.5 ? vec3(0.58, 0.42, 0.14) : vec3(0.30, 0.36, 0.075) * uSeasonTint.rgb) * uSunColor * sssWeight * cloudSh * 0.46;

  float windSheen = (vGust - 0.45) * clamp(uWindVec.z / 14.0, 0.12, 1.0) * vH * 0.24;
  float tipSpec = pow(clamp(dot(reflect(-uSunDir, bN), V), 0.0, 1.0), 18.0) * vH * 0.09 * cloudSh;
  float wetSpec = pow(1.0 - max(dot(bN, V), 0.0), 2.8) * dryWet * vH * 0.48;

  vec3 skyAmb = mix(uAmbientColor * 0.46, uAmbientColor * 1.05, 0.5 + 0.5 * n.y);
  vec3 col = alb * (uSunColor * (mix(ndl, wrapDiff, 0.45) * cloudSh * 0.46) + skyAmb * 0.78) * ao;
  col += sssCol * ao;
  col += alb * uSunColor * max(windSheen, 0.0) * cloudSh * 0.32;
  col += uSunColor * tipSpec + uAmbientColor * wetSpec * ao;
  if (lightning > 0.001) {
    col += alb * vec3(0.52, 0.64, 0.92) * (lightning * 0.45 * ao);
  }

  col = applyAerialPerspective(col, vWorld, uCamPos);
  oFrag = vec4(skyGrade(col), 1.0);
}`;

// ---------------------------------------------------------------------------
// 2b. Tier 2: Mid-to-Shore Wide Serrated Meadow Billboard Ribbons + Reeds (1 Instanced DC, Zero Discard)
// ---------------------------------------------------------------------------
