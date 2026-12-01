// Scene 1 — Moraine Lake Alpine Outlook (Valley of the Ten Peaks, Banff)
// Makoto Shinkai luminous sky, backlit cumulus clouds, stratified snow-capped peaks,
// vivid glacial turquoise water with reflections & sun sparkles, 500+ swaying conifers,
// foreground granite overlook boulders with turquoise bounce light, and cove canoes.

import { THREE } from "./companion-vrm-runtime.mjs";

// Deterministic PRNG so the alpine landscape composes identically every load
function mulberry32(seed) {
  let a = seed >>> 0;
  return function () {
    a |= 0;
    a = (a + 0x6d2b79f5) | 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

// Smooth 2D value noise for deterministic mountain/boulder sculpting
function hash2(ix, iz) {
  const s = Math.sin(ix * 127.1 + iz * 311.7) * 43758.5453123;
  return s - Math.floor(s);
}
function noise2(x, z) {
  const ix = Math.floor(x);
  const iz = Math.floor(z);
  const fx = x - ix;
  const fz = z - iz;
  const ux = fx * fx * (3 - 2 * fx);
  const uz = fz * fz * (3 - 2 * fz);
  const a = hash2(ix, iz);
  const b = hash2(ix + 1, iz);
  const c = hash2(ix, iz + 1);
  const d = hash2(ix + 1, iz + 1);
  return a + (b - a) * ux + (c - a) * uz + (a - b - c + d) * ux * uz;
}
function fbm2(x, z, octaves = 5) {
  let v = 0;
  let amp = 0.5;
  let freq = 1;
  for (let i = 0; i < octaves; i++) {
    v += amp * noise2(x * freq, z * freq);
    freq *= 2.04;
    amp *= 0.5;
  }
  return v;
}
function ridged2(x, z, octaves = 4) {
  let v = 0;
  let amp = 0.55;
  let freq = 1;
  for (let i = 0; i < octaves; i++) {
    const n = 1.0 - Math.abs(noise2(x * freq, z * freq) * 2.0 - 1.0);
    v += amp * n * n;
    freq *= 2.08;
    amp *= 0.48;
  }
  return v;
}

// Time-of-day atmospheric & grading presets
const TOD_PRESETS = {
  noon: {
    sunDir: new THREE.Vector3(-0.36, 0.56, -0.74).normalize(),
    skyZenith: new THREE.Color("#004fc6"),
    skyMid: new THREE.Color("#147be6"),
    skyHorizon: new THREE.Color("#a8e2ff"),
    cloudLit: new THREE.Color("#ffffff"),
    cloudShadow: new THREE.Color("#7ea8dc"),
    cloudRim: new THREE.Color("#fff7e2"),
    sunColor: new THREE.Color("#fff7e8"),
    ambientSky: new THREE.Color("#68aef5"),
    ambientGround: new THREE.Color("#078c9c"),
    hazeColor: new THREE.Color("#9bd8ff"),
    waterShallow: new THREE.Color("#00d8dc"),
    waterMid: new THREE.Color("#00a2b8"),
    waterDeep: new THREE.Color("#03627a"),
    snowLit: new THREE.Color("#ffffff"),
    snowShadow: new THREE.Color("#6e9cd8"),
    rockLit: new THREE.Color("#9ea4ad"),
    rockShadow: new THREE.Color("#3c4d6b"),
    treeLit: new THREE.Color("#3d682a"),
    treeShadow: new THREE.Color("#112824"),
    sunFlareColor: new THREE.Color("#fff3d6"),
    shadowTint: new THREE.Color(0.84, 0.94, 1.15),
    highlightTint: new THREE.Color(1.06, 1.03, 0.96),
    sunFlareStrength: 0.62,
    exposure: 1.04,
    starStrength: 0.0,
    keyIntensity: 2.35,
    bounceColor: new THREE.Color("#15d2d8"),
    bounceIntensity: 1.15,
    rimColor: new THREE.Color("#a4e2ff"),
    rimIntensity: 1.35,
  },
  golden: {
    sunDir: new THREE.Vector3(-0.62, 0.23, -0.75).normalize(),
    skyZenith: new THREE.Color("#143f8e"),
    skyMid: new THREE.Color("#4584c8"),
    skyHorizon: new THREE.Color("#ffbe78"),
    cloudLit: new THREE.Color("#ffdfab"),
    cloudShadow: new THREE.Color("#7d6b99"),
    cloudRim: new THREE.Color("#ffefbc"),
    sunColor: new THREE.Color("#ffbf6e"),
    ambientSky: new THREE.Color("#7ba1df"),
    ambientGround: new THREE.Color("#1d6d7a"),
    hazeColor: new THREE.Color("#f5b884"),
    waterShallow: new THREE.Color("#0ea8b0"),
    waterMid: new THREE.Color("#08768f"),
    waterDeep: new THREE.Color("#0c3d59"),
    snowLit: new THREE.Color("#ffe5c2"),
    snowShadow: new THREE.Color("#6676b2"),
    rockLit: new THREE.Color("#b89578"),
    rockShadow: new THREE.Color("#3a3f63"),
    treeLit: new THREE.Color("#5c6828"),
    treeShadow: new THREE.Color("#14232c"),
    sunFlareColor: new THREE.Color("#ffbe64"),
    shadowTint: new THREE.Color(0.82, 0.86, 1.18),
    highlightTint: new THREE.Color(1.16, 1.01, 0.84),
    sunFlareStrength: 1.05,
    exposure: 1.08,
    starStrength: 0.04,
    keyIntensity: 2.6,
    bounceColor: new THREE.Color("#29b8b4"),
    bounceIntensity: 0.95,
    rimColor: new THREE.Color("#ffd38c"),
    rimIntensity: 1.75,
  },
  twilight: {
    sunDir: new THREE.Vector3(-0.48, 0.11, -0.87).normalize(),
    skyZenith: new THREE.Color("#0d1545"),
    skyMid: new THREE.Color("#3c3d8c"),
    skyHorizon: new THREE.Color("#ff7ea0"),
    cloudLit: new THREE.Color("#ffad9c"),
    cloudShadow: new THREE.Color("#2a285c"),
    cloudRim: new THREE.Color("#ffd0b0"),
    sunColor: new THREE.Color("#ff9b8e"),
    ambientSky: new THREE.Color("#5c63b8"),
    ambientGround: new THREE.Color("#0a5670"),
    hazeColor: new THREE.Color("#c97ca8"),
    waterShallow: new THREE.Color("#0b95a8"),
    waterMid: new THREE.Color("#0c5c80"),
    waterDeep: new THREE.Color("#092244"),
    snowLit: new THREE.Color("#ffc4c2"),
    snowShadow: new THREE.Color("#364180"),
    rockLit: new THREE.Color("#7b6d8a"),
    rockShadow: new THREE.Color("#1f2247"),
    treeLit: new THREE.Color("#234946"),
    treeShadow: new THREE.Color("#0a1329"),
    sunFlareColor: new THREE.Color("#ff8e9e"),
    shadowTint: new THREE.Color(0.76, 0.82, 1.28),
    highlightTint: new THREE.Color(1.14, 0.94, 1.04),
    sunFlareStrength: 0.88,
    exposure: 1.12,
    starStrength: 0.92,
    keyIntensity: 1.75,
    bounceColor: new THREE.Color("#28c8d8"),
    bounceIntensity: 1.1,
    rimColor: new THREE.Color("#ff9cb8"),
    rimIntensity: 1.9,
  },
};

// ============================================================================
// Shinkai Luminous Sky Dome Shader (Cumulus Clouds + Cirrus + Rayleigh + Stars)
// ============================================================================
const SKY_VERT = /* glsl */ `
  varying vec3 vWorldDir;
  void main() {
    vec4 wp = modelMatrix * vec4(position, 1.0);
    vWorldDir = normalize(position);
    gl_Position = projectionMatrix * viewMatrix * wp;
  }
`;

const SKY_FRAG = /* glsl */ `
  precision highp float;
  uniform vec3 uSunDir;
  uniform vec3 uSkyZenith;
  uniform vec3 uSkyMid;
  uniform vec3 uSkyHorizon;
  uniform vec3 uCloudLit;
  uniform vec3 uCloudShadow;
  uniform vec3 uCloudRim;
  uniform float uTime;
  uniform float uStarStrength;
  uniform float uStyleBalance;
  varying vec3 vWorldDir;

  float hash(vec2 p) {
    return fract(sin(dot(p, vec2(127.1, 311.7))) * 43758.5453123);
  }
  float vnoise(vec2 p) {
    vec2 i = floor(p);
    vec2 f = fract(p);
    vec2 u = f * f * (3.0 - 2.0 * f);
    return mix(
      mix(hash(i), hash(i + vec2(1.0, 0.0)), u.x),
      mix(hash(i + vec2(0.0, 1.0)), hash(i + vec2(1.0, 1.0)), u.x),
      u.y
    );
  }
  float fbm(vec2 p) {
    float v = 0.0;
    float a = 0.5;
    mat2 rot = mat2(0.8, 0.6, -0.6, 0.8);
    for (int i = 0; i < 5; i++) {
      v += a * vnoise(p);
      p = rot * p * 2.04 + vec2(1.7, 9.2);
      a *= 0.5;
    }
    return v;
  }

  void main() {
    vec3 dir = normalize(vWorldDir);
    float y = clamp(dir.y, -0.08, 1.0);

    // Rich Shinkai 3-stop sky dome gradient
    float hMix = pow(clamp(1.0 - max(y, 0.0), 0.0, 1.0), 2.35);
    float zMix = smoothstep(0.08, 0.78, max(y, 0.0));
    vec3 sky = mix(uSkyMid, uSkyZenith, zMix);
    sky = mix(sky, uSkyHorizon, hMix * 0.92);

    // Sun Mie scattering glow & luminous disc
    float sunCos = max(dot(dir, normalize(uSunDir)), 0.0);
    float mieWide = pow(sunCos, 5.0) * 0.42;
    float mieTight = pow(sunCos, 48.0) * 0.85;
    float sunDisc = smoothstep(0.9991, 0.99975, sunCos) * 4.5;
    sky += uCloudRim * (mieWide + mieTight) + vec3(1.0, 0.98, 0.92) * sunDisc;

    // Twilight stars near zenith
    if (uStarStrength > 0.01 && dir.y > 0.12) {
      vec2 sp = dir.xz / (dir.y + 0.35) * 140.0;
      vec2 sid = floor(sp);
      vec2 sf = fract(sp) - 0.5;
      float rnd = hash(sid);
      if (rnd > 0.986) {
        float d = length(sf);
        float twinkle = 0.65 + 0.35 * sin(uTime * 2.8 + rnd * 90.0);
        float star = smoothstep(0.24, 0.02, d) * twinkle * smoothstep(0.14, 0.52, dir.y);
        sky += vec3(0.88, 0.94, 1.0) * star * uStarStrength * 1.4;
      }
    }

    // Layered Makoto Shinkai Cumulus + Diagonal Feathery Cirrus Clouds (matching Image #1)
    if (dir.y > 0.01) {
      vec2 p = dir.xz / (dir.y + 0.24);
      // Slight diagonal drift from upper-left like Image #1
      vec2 drift = vec2(uTime * 0.0085, -uTime * 0.004);

      // Feathery diagonal cloud band sweeping from top-left toward peaks
      vec2 diagUv = mat2(0.76, -0.65, 0.65, 0.76) * (p * vec2(0.55, 1.15)) + drift * 0.8;
      float wisp = fbm(diagUv * 1.45 + vec2(fbm(diagUv * 2.2) * 0.55));
      float leftBand = smoothstep(0.65, -0.65, dir.x + dir.y * 0.35);
      float wispMask = smoothstep(0.45, 0.78, wisp) * (0.45 + 0.55 * leftBand);

      // Towering Shinkai cumulus billows near the horizon/peaks
      vec2 cumUv = p * 0.72 + drift * 1.15;
      float cBase = fbm(cumUv + vec2(fbm(cumUv * 1.9) * 0.45));
      float cDetail = fbm(cumUv * 3.1 - drift * 0.6);
      float cumShape = smoothstep(0.46, 0.74, cBase * 0.78 + cDetail * 0.28);
      float horizonWeight = smoothstep(0.02, 0.14, dir.y) * smoothstep(0.72, 0.18, dir.y);
      float cumulus = cumShape * horizonWeight;

      // Cloud directional lighting + silver-lining backlit rim
      vec2 sunStep = normalize(uSunDir.xz + vec2(1e-4)) * 0.14;
      float cTowardSun = fbm((cumUv + sunStep) + vec2(fbm((cumUv + sunStep) * 1.9) * 0.45));
      float litFactor = clamp((cBase - cTowardSun) * 2.6 + 0.56, 0.0, 1.0);
      float silverRim = pow(sunCos, 4.0) * smoothstep(0.85, 0.25, cumShape) * 0.85;

      vec3 cumCol = mix(uCloudShadow, uCloudLit, smoothstep(0.18, 0.85, litFactor));
      cumCol += uCloudRim * (silverRim + pow(sunCos, 10.0) * 0.55) * mix(0.6, 1.25, uStyleBalance);

      vec3 wispCol = mix(uCloudShadow * 1.15, uCloudLit, 0.78) + uCloudRim * pow(sunCos, 5.0) * 0.35;

      float fadeH = smoothstep(0.01, 0.09, dir.y);
      sky = mix(sky, wispCol, clamp(wispMask * 0.68 * fadeH, 0.0, 0.85));
      sky = mix(sky, cumCol, clamp(cumulus * 0.92 * fadeH, 0.0, 0.95));
    }

    gl_FragColor = vec4(sky, 1.0);
  }
`;

// ============================================================================
// Valley of the Ten Peaks Mountain & Granite Strata Shader
// ============================================================================
const MOUNTAIN_VERT = /* glsl */ `
  varying vec3 vWorldPos;
  varying vec3 vNormal;
  varying float vScree;
  attribute float aScree;
  void main() {
    vec4 wp = modelMatrix * vec4(position, 1.0);
    vWorldPos = wp.xyz;
    vNormal = normalize(mat3(modelMatrix) * normal);
    vScree = aScree;
    gl_Position = projectionMatrix * viewMatrix * wp;
  }
`;

const MOUNTAIN_FRAG = /* glsl */ `
  precision highp float;
  uniform vec3 uSunDir;
  uniform vec3 uSunColor;
  uniform vec3 uSnowLit;
  uniform vec3 uSnowShadow;
  uniform vec3 uRockLit;
  uniform vec3 uRockShadow;
  uniform vec3 uHazeColor;
  uniform vec3 uSkyZenith;
  uniform float uStyleBalance;
  varying vec3 vWorldPos;
  varying vec3 vNormal;
  varying float vScree;

  float hash(vec2 p) {
    return fract(sin(dot(p, vec2(127.1, 311.7))) * 43758.5453);
  }
  float vnoise(vec2 p) {
    vec2 i = floor(p);
    vec2 f = fract(p);
    vec2 u = f * f * (3.0 - 2.0 * f);
    return mix(
      mix(hash(i), hash(i + vec2(1.0, 0.0)), u.x),
      mix(hash(i + vec2(0.0, 1.0)), hash(i + vec2(1.0, 1.0)), u.x),
      u.y
    );
  }
  float fbm(vec2 p) {
    float v = 0.0;
    float a = 0.5;
    for (int i = 0; i < 4; i++) {
      v += a * vnoise(p);
      p = p * 2.1 + vec2(3.1, 7.4);
      a *= 0.5;
    }
    return v;
  }

  void main() {
    vec3 N = normalize(vNormal);
    vec3 L = normalize(uSunDir);
    vec3 V = normalize(cameraPosition - vWorldPos);

    // Canadian Rockies horizontal sedimentary strata + vertical fracture striations
    float strata = sin(vWorldPos.y * 1.85 + fbm(vWorldPos.xz * 0.08) * 3.8) * 0.5 + 0.5;
    float microRock = fbm(vWorldPos.xy * 0.35 + vWorldPos.z * 0.12);
    float gully = fbm(vec2(vWorldPos.x * 0.24, vWorldPos.y * 0.08));

    // Perturb normal slightly for crisp craggy rock texture
    vec3 rockN = normalize(N + vec3(
      (microRock - 0.5) * 0.35,
      (strata - 0.5) * 0.28,
      (gully - 0.5) * 0.35
    ));

    float ndotl = dot(rockN, L);
    // Shinkai anime crisp light-shadow step blended smoothly with photoreal Lambert
    float litPhoto = clamp(ndotl, 0.0, 1.0);
    float litAnime = smoothstep(-0.08, 0.32, ndotl) * 0.82 + clamp(ndotl, 0.0, 1.0) * 0.18;
    float lit = mix(litPhoto, litAnime, uStyleBalance * 0.72);

    // Alpine granite cliff color with strata variation
    vec3 rockDark = mix(uRockShadow * 0.72, uRockShadow * 1.08, strata);
    vec3 rockBright = mix(uRockLit * 0.82, uRockLit * 1.15, strata * 0.65 + microRock * 0.35);
    vec3 rockCol = mix(rockDark, rockBright, lit);

    // Warm grey-beige talus/scree fans near the valley floor (Image #1 signature!)
    vec3 screeDark = mix(uRockShadow, vec3(0.32, 0.33, 0.36), 0.45);
    vec3 screeBright = mix(uRockLit, vec3(0.68, 0.65, 0.60), 0.45);
    vec3 screeCol = mix(screeDark, screeBright, lit * 0.85 + 0.12);
    float screeBlend = clamp(vScree * smoothstep(14.5, 4.5, vWorldPos.y), 0.0, 1.0);
    vec3 baseCol = mix(rockCol, screeCol, screeBlend);

    // Snowfield & horizontal snow-ledge + couloir accumulation
    float slopeUp = clamp(N.y, 0.0, 1.0);
    float altSnow = smoothstep(7.5, 22.0, vWorldPos.y + (gully - 0.42) * 8.5);
    float ledgeSnow = smoothstep(0.38, 0.72, slopeUp + strata * 0.16 + (microRock - 0.45) * 0.2);
    float couloirSnow = smoothstep(0.60, 0.78, gully) * smoothstep(3.5, 13.0, vWorldPos.y) * smoothstep(0.22, 0.55, slopeUp);
    float snowMask = clamp(max(altSnow * ledgeSnow * 1.25, couloirSnow * 0.92), 0.0, 1.0);
    snowMask *= (1.0 - screeBlend * 0.65);

    // Sparkling sunlit alpine snow with luminous cobalt-blue shadows
    vec3 snowCol = mix(uSnowShadow, uSnowLit * 1.18, smoothstep(-0.05, 0.45, ndotl));
    // Crisp Shinkai sky rim on mountain crests
    float rim = pow(1.0 - max(dot(N, V), 0.0), 3.0) * smoothstep(12.0, 28.0, vWorldPos.y);
    snowCol += uSunColor * rim * 0.32 * uStyleBalance;

    vec3 col = mix(baseCol, snowCol, snowMask);

    // Pine-green valley skirt near the lake shoreline (below y = 4.5)
    float skirtMask = smoothstep(4.2, 0.6, vWorldPos.y) * (1.0 - screeBlend * 0.55);
    vec3 skirtCol = mix(uRockShadow * 0.45, vec3(0.11, 0.22, 0.17), 0.75);
    col = mix(col, skirtCol, skirtMask * 0.72);

    // Aerial perspective haze (deep alpine atmospheric scale)
    float dist = length(cameraPosition - vWorldPos);
    float haze = 1.0 - exp(-max(dist - 24.0, 0.0) * 0.0092);
    float heightAtten = smoothstep(42.0, 2.0, vWorldPos.y) * 0.55 + 0.45;
    vec3 hazeCol = mix(uHazeColor, uSkyZenith * 1.1, 0.24);
    col = mix(col, hazeCol, clamp(haze * heightAtten * 0.72, 0.0, 0.78));

    gl_FragColor = vec4(col, 1.0);
  }
`;

// ============================================================================
// Glacial Turquoise Lake Shader (Reflections + Ripples + Shinkai Sparkles)
// ============================================================================
const WATER_VERT = /* glsl */ `
  varying vec3 vWorldPos;
  void main() {
    vec4 wp = modelMatrix * vec4(position, 1.0);
    vWorldPos = wp.xyz;
    gl_Position = projectionMatrix * viewMatrix * wp;
  }
`;

const WATER_FRAG = /* glsl */ `
  precision highp float;
  uniform float uTime;
  uniform vec3 uSunDir;
  uniform vec3 uSunColor;
  uniform vec3 uSkyZenith;
  uniform vec3 uSkyHorizon;
  uniform vec3 uWaterShallow;
  uniform vec3 uWaterMid;
  uniform vec3 uWaterDeep;
  uniform vec3 uSnowLit;
  uniform vec3 uHazeColor;
  uniform float uStyleBalance;
  varying vec3 vWorldPos;

  float hash(vec2 p) {
    return fract(sin(dot(p, vec2(127.1, 311.7))) * 43758.5453);
  }
  float vnoise(vec2 p) {
    vec2 i = floor(p);
    vec2 f = fract(p);
    vec2 u = f * f * (3.0 - 2.0 * f);
    return mix(
      mix(hash(i), hash(i + vec2(1.0, 0.0)), u.x),
      mix(hash(i + vec2(0.0, 1.0)), hash(i + vec2(1.0, 1.0)), u.x),
      u.y
    );
  }

  // Analytic wave height for crisp finite-difference normals
  float waveH(vec2 p, float t) {
    float w = 0.0;
    w += sin(p.x * 0.65 + p.y * 0.42 + t * 1.15) * 0.35;
    w += sin(p.x * -0.92 + p.y * 0.88 + t * 1.45) * 0.22;
    w += (vnoise(p * 0.55 + vec2(t * 0.25, -t * 0.18)) - 0.5) * 0.55;
    w += (vnoise(p * 1.85 + vec2(-t * 0.42, t * 0.31)) - 0.5) * 0.24;
    w += (vnoise(p * 4.6 + vec2(t * 0.65, t * 0.52)) - 0.5) * 0.10;
    return w;
  }

  void main() {
    vec2 p = vWorldPos.xz;
    vec3 V = normalize(cameraPosition - vWorldPos);
    vec3 L = normalize(uSunDir);

    // Calm glassy zone in the sheltered far cove, gentle breeze ripples nearer shore
    float breeze = smoothstep(-58.0, 6.0, p.y) * 0.72 + 0.28;
    float eps = 0.18;
    float h0 = waveH(p, uTime);
    float hx = waveH(p + vec2(eps, 0.0), uTime);
    float hz = waveH(p + vec2(0.0, eps), uTime);
    vec3 N = normalize(vec3((h0 - hx) * 0.22 * breeze, 1.0, (h0 - hz) * 0.22 * breeze));

    // Glacial lake depth & rocky shoreline distance (matches right peninsula + left cliff)
    float rightPeninsulaX = 11.5 - smoothstep(14.0, -36.0, p.y) * 9.5 + sin(p.y * 0.14) * 2.2;
    float distRightShore = rightPeninsulaX - p.x;
    float leftCliffX = -20.5 + smoothstep(18.0, -34.0, p.y) * 12.5;
    float distLeftShore = p.x - leftCliffX;
    float shoreDist = min(distRightShore, min(distLeftShore, p.y + 56.0));

    // Luminous rock-flour glacial turquoise color gradient (Image #1 signature!)
    float nearShallow = smoothstep(-28.0, 16.0, p.y) * smoothstep(-20.0, -2.0, p.x);
    float shoalGlow = smoothstep(8.0, 0.5, shoreDist) * 0.35;
    float depthT = clamp(nearShallow * 0.72 + shoalGlow + (vnoise(p * 0.08) - 0.5) * 0.14, 0.0, 1.0);
    vec3 waterBody = mix(uWaterDeep, uWaterMid, smoothstep(0.05, 0.55, depthT));
    waterBody = mix(waterBody, uWaterShallow, smoothstep(0.45, 0.96, depthT));

    // Subtle shadowed cove on the far-left under the steep dark mountainside (matches Image #1)
    float leftShadow = smoothstep(-6.0, -18.0, p.x + p.y * 0.24) * smoothstep(14.0, -24.0, p.y);
    waterBody *= mix(1.0, 0.46, leftShadow * 0.82);

    // Fresnel reflection of sky + inverted snowy peaks + right treeline
    vec3 R = reflect(-V, N);
    float fresnel = pow(1.0 - max(dot(N, V), 0.0), 4.0);
    fresnel = clamp(0.06 + fresnel * 0.78, 0.0, 0.85);

    vec3 skyRefl = mix(uSkyHorizon, uSkyZenith, smoothstep(0.02, 0.55, max(R.y, 0.0)));
    // Soft snowy-peak inverted reflection in the middle-far cove
    float peakMask = smoothstep(-10.0, -48.0, p.y) * smoothstep(0.28, 0.06, R.y);
    float snowBand = smoothstep(0.35, 0.75, vnoise(vec2(p.x * 0.14 + N.x * 4.0, p.y * 0.07)));
    vec3 peakRefl = mix(uWaterDeep * 1.4, uSnowLit * 0.92, snowBand * 0.65);
    vec3 reflCol = mix(skyRefl, peakRefl, peakMask * 0.68);

    // Dark pine treeline reflection hugging the right curved peninsula
    float pineRefl = smoothstep(5.5, 0.4, distRightShore) * 0.65;
    reflCol = mix(reflCol, vec3(0.05, 0.14, 0.12), pineRefl);

    vec3 col = mix(waterBody, reflCol, fresnel * 0.68);

    // Shinkai sunlight specular shimmer + star-like water glints!
    vec3 H = normalize(L + V);
    float specBroad = pow(max(dot(N, H), 0.0), 48.0) * 0.45;
    // Crisp dancing micro-glints
    float glintNoise = vnoise(p * 3.8 + vec2(uTime * 0.9, -uTime * 0.7)) *
                       vnoise(p * 7.2 - vec2(uTime * 1.1, uTime * 0.6));
    float sparkle = smoothstep(0.46, 0.64, glintNoise) * pow(max(dot(N, H), 0.0), 10.0) * 2.4;
    col += uSunColor * (specBroad + sparkle * mix(0.45, 1.35, uStyleBalance));

    // Delicate luminous shoreline foam lap
    float foam = smoothstep(0.95, 0.08, shoreDist) * (0.45 + 0.55 * sin(p.x * 2.2 + p.y * 2.0 + uTime * 1.8));
    col = mix(col, vec3(0.82, 0.98, 1.0), clamp(foam * 0.32, 0.0, 0.35));

    // Aerial perspective distance blend
    float dist = length(cameraPosition - vWorldPos);
    float haze = 1.0 - exp(-max(dist - 30.0, 0.0) * 0.0085);
    col = mix(col, uHazeColor, clamp(haze * 0.45, 0.0, 0.48));

    gl_FragColor = vec4(col, 1.0);
  }
`;

// ============================================================================
// Wind-Swaying Instanced Conifer Tree Shader
// ============================================================================
const TREE_VERT = /* glsl */ `
  attribute vec3 aColorTint;
  uniform float uTime;
  varying vec3 vNormal;
  varying vec3 vWorldPos;
  varying float vLocalY;
  varying vec3 vTint;

  void main() {
    vLocalY = position.y;
    vTint = aColorTint;

    // Gentle alpine breeze sway stronger at the spire tip
    vec4 instPos = vec4(position, 1.0);
    #ifdef USE_INSTANCING
      vec3 instOrigin = vec3(instanceMatrix[3][0], instanceMatrix[3][1], instanceMatrix[3][2]);
      float phase = instOrigin.x * 0.37 + instOrigin.z * 0.29;
      float sway = pow(clamp(position.y / 6.2, 0.0, 1.0), 1.65);
      instPos.x += sin(uTime * 1.35 + phase) * 0.14 * sway;
      instPos.z += cos(uTime * 1.05 + phase * 1.3) * 0.09 * sway;
      vec4 wp = modelMatrix * instanceMatrix * instPos;
      vNormal = normalize(mat3(modelMatrix) * mat3(instanceMatrix) * normal);
    #else
      float sway = pow(clamp(position.y / 6.2, 0.0, 1.0), 1.65);
      instPos.x += sin(uTime * 1.45 + position.y * 0.3) * 0.16 * sway;
      vec4 wp = modelMatrix * instPos;
      vNormal = normalize(mat3(modelMatrix) * normal);
    #endif

    vWorldPos = wp.xyz;
    gl_Position = projectionMatrix * viewMatrix * wp;
  }
`;

const TREE_FRAG = /* glsl */ `
  precision highp float;
  uniform vec3 uSunDir;
  uniform vec3 uSunColor;
  uniform vec3 uTreeLit;
  uniform vec3 uTreeShadow;
  uniform vec3 uHazeColor;
  uniform vec3 uBounceColor;
  uniform float uStyleBalance;
  varying vec3 vNormal;
  varying vec3 vWorldPos;
  varying float vLocalY;
  varying vec3 vTint;

  void main() {
    vec3 N = normalize(vNormal);
    vec3 L = normalize(uSunDir);
    vec3 V = normalize(cameraPosition - vWorldPos);

    float ndotl = dot(N, L);
    float lit = mix(clamp(ndotl * 0.65 + 0.35, 0.0, 1.0), smoothstep(-0.18, 0.42, ndotl), uStyleBalance * 0.65);
    float crownLift = smoothstep(0.4, 5.6, vLocalY);

    vec3 col = mix(uTreeShadow, uTreeLit * vTint, lit * (0.55 + 0.45 * crownLift));
    // Trunk tone at very bottom
    if (vLocalY < 0.72) {
      col = mix(vec3(0.14, 0.10, 0.08), col, smoothstep(0.35, 0.72, vLocalY));
    }

    // Sunlit needle rim highlight (Makoto Shinkai foliage magic)
    float rim = pow(1.0 - max(dot(N, V), 0.0), 2.5) * smoothstep(-0.1, 0.5, dot(V, -L) + 0.45);
    col += uSunColor * rim * 0.28 * crownLift * mix(0.4, 1.15, uStyleBalance);

    // Subtle turquoise lake bounce on lower lakeside pines
    float lakeNear = smoothstep(6.0, 0.5, vWorldPos.y) * smoothstep(-0.2, -0.7, -N.y + 0.3);
    col += uBounceColor * lakeNear * 0.08;

    float dist = length(cameraPosition - vWorldPos);
    float haze = 1.0 - exp(-max(dist - 22.0, 0.0) * 0.0082);
    col = mix(col, uHazeColor, clamp(haze * 0.52, 0.0, 0.56));

    gl_FragColor = vec4(col, 1.0);
  }
`;

// ============================================================================
// Foreground Weathered Granite Boulder Shader (Warm Sunlit Top + Turquoise Lake Bounce!)
// ============================================================================
const BOULDER_VERT = /* glsl */ `
  varying vec3 vNormal;
  varying vec3 vWorldPos;
  void main() {
    vec4 wp = modelMatrix * vec4(position, 1.0);
    vWorldPos = wp.xyz;
    vNormal = normalize(mat3(modelMatrix) * normal);
    gl_Position = projectionMatrix * viewMatrix * wp;
  }
`;

const BOULDER_FRAG = /* glsl */ `
  precision highp float;
  uniform vec3 uSunDir;
  uniform vec3 uSunColor;
  uniform vec3 uRockLit;
  uniform vec3 uRockShadow;
  uniform vec3 uBounceColor;
  uniform float uStyleBalance;
  varying vec3 vNormal;
  varying vec3 vWorldPos;

  float hash(vec2 p) {
    return fract(sin(dot(p, vec2(127.1, 311.7))) * 43758.5453);
  }
  float vnoise(vec2 p) {
    vec2 i = floor(p);
    vec2 f = fract(p);
    vec2 u = f * f * (3.0 - 2.0 * f);
    return mix(
      mix(hash(i), hash(i + vec2(1.0, 0.0)), u.x),
      mix(hash(i + vec2(0.0, 1.0)), hash(i + vec2(1.0, 1.0)), u.x),
      u.y
    );
  }

  void main() {
    vec3 N = normalize(vNormal);
    vec3 L = normalize(uSunDir);
    float grain = vnoise(vWorldPos.xz * 2.8 + vWorldPos.y * 1.9);
    float fine = vnoise(vWorldPos.xz * 12.0 + vWorldPos.y * 9.0);
    float lichen = smoothstep(0.66, 0.84, vnoise(vWorldPos.xz * 1.45 + 3.1)) * smoothstep(0.25, 0.75, N.y);

    float ndotl = dot(N, L);
    float lit = mix(clamp(ndotl, 0.0, 1.0), smoothstep(-0.1, 0.42, ndotl), uStyleBalance * 0.55);

    vec3 graniteWarm = mix(uRockLit * vec3(1.12, 1.07, 0.99), uRockLit * vec3(0.84, 0.81, 0.76), grain * 0.7 + fine * 0.3);
    vec3 graniteCool = uRockShadow * vec3(0.82, 0.88, 1.05) * (0.85 + fine * 0.3);
    vec3 col = mix(graniteCool, graniteWarm * uSunColor, lit);

    // Alpine yellow-green rock lichen patches (subtle detail from Image #1!)
    col = mix(col, vec3(0.58, 0.62, 0.44) * (0.45 + 0.55 * lit), lichen * 0.38);

    // Vivid turquoise lake bounce light kissing the lower & lakeside faces!
    float lakeFacing = smoothstep(0.35, -0.55, N.y) * 0.65 + smoothstep(0.2, -0.8, N.z) * 0.35;
    col += uBounceColor * lakeFacing * 0.24 * (0.65 + 0.35 * uStyleBalance);

    gl_FragColor = vec4(col, 1.0);
  }
`;

// ============================================================================
// Floating Sunlit Pollen / Light Motes Shader
// ============================================================================
const MOTE_VERT = /* glsl */ `
  attribute float aPhase;
  attribute float aSize;
  uniform float uTime;
  uniform float uPixelRatio;
  varying float vAlpha;
  void main() {
    vec3 pos = position;
    pos.x += sin(uTime * 0.42 + aPhase) * 0.85;
    pos.y += sin(uTime * 0.65 + aPhase * 1.7) * 0.45 + fract(uTime * 0.015 + aPhase * 0.1) * 1.4 - 0.7;
    pos.z += cos(uTime * 0.36 + aPhase * 1.2) * 0.65;
    vec4 mvPos = modelViewMatrix * vec4(pos, 1.0);
    gl_Position = projectionMatrix * mvPos;
    gl_PointSize = aSize * uPixelRatio * (18.0 / max(-mvPos.z, 2.0));
    vAlpha = 0.35 + 0.65 * (0.5 + 0.5 * sin(uTime * 1.8 + aPhase * 3.0));
  }
`;

const MOTE_FRAG = /* glsl */ `
  precision mediump float;
  uniform vec3 uColor;
  varying float vAlpha;
  void main() {
    float d = length(gl_PointCoord - 0.5);
    float disc = smoothstep(0.5, 0.08, d);
    if (disc < 0.01) discard;
    gl_FragColor = vec4(uColor * 1.65, disc * vAlpha * 0.72);
  }
`;

// ============================================================================
// Geometry Builders
// ============================================================================
function buildMountainRangeGeometry() {
  const segX = 168;
  const segZ = 84;
  const width = 230;
  const depth = 128;
  const geo = new THREE.PlaneGeometry(width, depth, segX, segZ);
  geo.rotateX(-Math.PI / 2);

  const pos = geo.attributes.position;
  const screeAttr = new Float32Array(pos.count);

  // Iconic Valley of the Ten Peaks coordinates (x, z, height, rx, rz, sharpness)
  const peaks = [
    // Left dark flanking slope descending right into the left water
    { x: -62, z: -20, h: 36, rx: 32, rz: 36, sharp: 1.1 },
    // Peak 1: Mount Fay / Babel (monumental flat-crested left peak)
    { x: -45, z: -64, h: 40.5, rx: 16, rz: 15, sharp: 1.35 },
    // Peak 2: Rugged crag beside Peak 1
    { x: -27, z: -68, h: 34.0, rx: 12.5, rz: 14, sharp: 1.55 },
    // Peak 3: Mid-left jagged spire
    { x: -13, z: -72, h: 28.5, rx: 10.5, rz: 13, sharp: 1.7 },
    // Peak 4: Central needle peak
    { x: 1, z: -74, h: 29.5, rx: 11.0, rz: 13, sharp: 1.65 },
    // Peak 5: Grand sunlit massif (Mount Tuzo / Deltaform)
    { x: 22, z: -70, h: 36.5, rx: 16.5, rz: 15, sharp: 1.35 },
    // Peak 6: Right-center pyramid peak
    { x: 46, z: -66, h: 35.5, rx: 15.5, rz: 15, sharp: 1.45 },
    // Peak 7: Far-right sweeping massif
    { x: 74, z: -60, h: 31.5, rx: 22, rz: 18, sharp: 1.25 },
    // Right forested peninsula ridge sloping smoothly into the right foreground
    { x: 42, z: -12, h: 17.5, rx: 34, rz: 34, sharp: 1.0 },
  ];

  // Sweeping grey talus/scree fans plunging down from Peaks 1–4 into the valley
  const screeFans = [
    { x: -33, z: -48, h: 9.5, rx: 14, rz: 13 },
    { x: -16, z: -50, h: 11.2, rx: 12, rz: 12 },
    { x: 1, z: -53, h: 8.8, rx: 13, rz: 11 },
  ];

  for (let i = 0; i < pos.count; i++) {
    const x = pos.getX(i);
    // Shift Z so the terrain spans z = -104 .. +24
    const z = pos.getZ(i) - 40;
    pos.setZ(i, z);

    let h = -2.8;
    for (let p = 0; p < peaks.length; p++) {
      const pk = peaks[p];
      const dx = (x - pk.x) / pk.rx;
      const dz = (z - pk.z) / pk.rz;
      const d2 = dx * dx + dz * dz;
      if (d2 < 6.5) {
        const ridge = Math.exp(-Math.pow(d2, pk.sharp * 0.55));
        h = Math.max(h, pk.h * ridge - 1.2);
      }
    }

    // Add sharp alpine crags & couloir ridges on high slopes
    if (h > 0.5) {
      const crag = ridged2(x * 0.055 + 4.1, z * 0.055 - 2.3, 4);
      const strataStep = Math.sin(h * 0.85) * 0.55;
      const heightFactor = Math.min(1.0, h / 18.0);
      h += (crag * 7.2 - 1.6 + strataStep) * heightFactor;
    }

    // Blend sweeping talus/scree cones
    let screeVal = 0;
    for (let s = 0; s < screeFans.length; s++) {
      const sf = screeFans[s];
      const dx = (x - sf.x) / sf.rx;
      const dz = (z - sf.z) / sf.rz;
      const d = Math.hypot(dx, dz);
      if (d < 1.65) {
        const cone = Math.max(0, 1.0 - d * 0.68) * sf.h;
        if (cone > h - 1.2) {
          h = Math.max(h, cone);
          screeVal = Math.max(screeVal, Math.min(1, (1.3 - d) * 1.4));
        }
      }
    }

    // Carve out the Moraine Lake basin cleanly so water never z-fights!
    const rightShoreX = 11.5 - smoothstepJS(14.0, -36.0, z) * 9.5 + Math.sin(z * 0.14) * 2.2;
    const leftShoreX = -20.5 + smoothstepJS(18.0, -34.0, z) * 12.5;
    if (z > -46 && z < 20 && x > leftShoreX && x < rightShoreX) {
      const marginR = rightShoreX - x;
      const marginL = x - leftShoreX;
      const marginBack = z + 46;
      const basin = Math.min(marginR, marginL, marginBack);
      const dip = smoothstepJS(0.0, 5.5, basin);
      h = h * (1.0 - dip) + -2.6 * dip;
    }

    // Keep the right forested peninsula gentle and natural where trees stand
    if (x >= rightShoreX - 1.0 && z > -42 && z < 16) {
      const inland = Math.max(0, x - rightShoreX);
      const slopeH = Math.min(15.5, 0.35 + inland * 0.34 + fbm2(x * 0.08, z * 0.08, 3) * 1.8);
      h = Math.max(h, slopeH);
    }

    pos.setY(i, h);
    screeAttr[i] = screeVal;
  }

  geo.setAttribute("aScree", new THREE.BufferAttribute(screeAttr, 1));
  geo.computeVertexNormals();
  return geo;
}

function smoothstepJS(edge0, edge1, x) {
  const t = Math.max(0, Math.min(1, (x - edge0) / (edge1 - edge0)));
  return t * t * (3 - 2 * t);
}

// Multi-tiered jagged alpine spruce geometry (single merged BufferGeometry for 500+ InstancedMesh!)
function buildSpruceGeometry() {
  const positions = [];
  const normals = [];
  const rng = mulberry32(4219);

  function addCone(yBase, height, rBottom, rTop, segs, jitter) {
    for (let i = 0; i < segs; i++) {
      const a0 = (i / segs) * Math.PI * 2;
      const a1 = ((i + 1) / segs) * Math.PI * 2;
      const r0 = rBottom * (1 + (rng() - 0.5) * jitter);
      const r1 = rBottom * (1 + (rng() - 0.5) * jitter);

      const x0b = Math.cos(a0) * r0;
      const z0b = Math.sin(a0) * r0;
      const x1b = Math.cos(a1) * r1;
      const z1b = Math.sin(a1) * r1;
      const x0t = Math.cos(a0) * rTop;
      const z0t = Math.sin(a0) * rTop;
      const x1t = Math.cos(a1) * rTop;
      const z1t = Math.sin(a1) * rTop;

      const y0 = yBase;
      const y1 = yBase + height;

      // Normal angled outward & slightly upward for rich sunlit pine whorls
      const nx0 = Math.cos(a0) * 0.86;
      const nz0 = Math.sin(a0) * 0.86;
      const nx1 = Math.cos(a1) * 0.86;
      const nz1 = Math.sin(a1) * 0.86;
      const ny = 0.51;

      if (rTop < 0.005) {
        positions.push(x0b, y0, z0b, x1b, y0, z1b, 0, y1, 0);
        normals.push(nx0, ny, nz0, nx1, ny, nz1, (nx0 + nx1) * 0.5, 0.8, (nz0 + nz1) * 0.5);
      } else {
        positions.push(
          x0b, y0, z0b, x1b, y0, z1b, x1t, y1, z1t,
          x0b, y0, z0b, x1t, y1, z1t, x0t, y1, z0t
        );
        normals.push(
          nx0, ny, nz0, nx1, ny, nz1, nx1, ny, nz1,
          nx0, ny, nz0, nx1, ny, nz1, nx0, ny, nz0
        );
      }
    }
  }

  // Trunk
  addCone(0.0, 1.35, 0.14, 0.09, 5, 0.0);
  // 5 stacked alpine spruce whorls tapering to a sharp Banff pine spire
  addCone(0.85, 1.65, 1.02, 0.36, 7, 0.24);
  addCone(1.85, 1.55, 0.84, 0.28, 7, 0.24);
  addCone(2.85, 1.42, 0.65, 0.20, 7, 0.22);
  addCone(3.80, 1.30, 0.46, 0.12, 6, 0.20);
  addCone(4.70, 1.45, 0.28, 0.0, 6, 0.15);

  const geo = new THREE.BufferGeometry();
  geo.setAttribute("position", new THREE.Float32BufferAttribute(positions, 3));
  geo.setAttribute("normal", new THREE.Float32BufferAttribute(normals, 3));
  return geo;
}

// Sculpted angular granite boulder geometry
function buildBoulderGeometry(seed, radiusX, radiusY, radiusZ) {
  const geo = new THREE.IcosahedronGeometry(1.0, 3);
  const pos = geo.attributes.position;
  for (let i = 0; i < pos.count; i++) {
    let x = pos.getX(i);
    let y = pos.getY(i);
    let z = pos.getZ(i);
    const n1 = fbm2(x * 1.8 + seed * 7.1, z * 1.8 + y * 1.4 - seed * 3.3, 3);
    const n2 = ridged2(x * 2.4 - seed * 2.7, y * 2.2 + z * 1.9, 2);
    const disp = 0.78 + n1 * 0.34 + n2 * 0.16;
    // Flatten bottom slightly so boulders sit solidly
    const flatBottom = y < -0.25 ? 0.68 : 1.0;
    pos.setXYZ(i, x * radiusX * disp, y * radiusY * disp * flatBottom, z * radiusZ * disp);
  }
  geo.computeVertexNormals();
  return geo;
}

function createCanoeMesh(colorHex) {
  const group = new THREE.Group();
  const hullGeo = new THREE.CylinderGeometry(0.14, 0.11, 1.55, 8, 1, false);
  hullGeo.rotateZ(Math.PI / 2);
  hullGeo.scale(1.0, 0.55, 1.15);
  const hullMat = new THREE.MeshStandardMaterial({
    color: colorHex,
    roughness: 0.38,
    metalness: 0.05,
  });
  const hull = new THREE.Mesh(hullGeo, hullMat);
  group.add(hull);

  const trimGeo = new THREE.BoxGeometry(1.18, 0.04, 0.22);
  const trimMat = new THREE.MeshStandardMaterial({ color: "#3d2a1d", roughness: 0.7 });
  const trim = new THREE.Mesh(trimGeo, trimMat);
  trim.position.y = 0.08;
  group.add(trim);
  return group;
}

// ============================================================================
// Main Moraine Lake Scene Factory
// ============================================================================
export function createMoraineScene() {
  const scene = new THREE.Scene();
  const root = new THREE.Group();
  scene.add(root);

  const curPreset = clonePreset(TOD_PRESETS.noon);
  let targetPreset = TOD_PRESETS.noon;
  let styleBalance = 0.78;

  // 1. Shinkai Sky Dome
  const skyGeo = new THREE.SphereGeometry(320, 48, 32);
  const skyMat = new THREE.ShaderMaterial({
    vertexShader: SKY_VERT,
    fragmentShader: SKY_FRAG,
    side: THREE.BackSide,
    depthWrite: false,
    uniforms: {
      uSunDir: { value: curPreset.sunDir.clone() },
      uSkyZenith: { value: curPreset.skyZenith.clone() },
      uSkyMid: { value: curPreset.skyMid.clone() },
      uSkyHorizon: { value: curPreset.skyHorizon.clone() },
      uCloudLit: { value: curPreset.cloudLit.clone() },
      uCloudShadow: { value: curPreset.cloudShadow.clone() },
      uCloudRim: { value: curPreset.cloudRim.clone() },
      uTime: { value: 0 },
      uStarStrength: { value: 0 },
      uStyleBalance: { value: styleBalance },
    },
  });
  const skyMesh = new THREE.Mesh(skyGeo, skyMat);
  skyMesh.frustumCulled = false;
  root.add(skyMesh);

  // 2. Valley of the Ten Peaks Mountains
  const mountainGeo = buildMountainRangeGeometry();
  const mountainMat = new THREE.ShaderMaterial({
    vertexShader: MOUNTAIN_VERT,
    fragmentShader: MOUNTAIN_FRAG,
    uniforms: {
      uSunDir: { value: curPreset.sunDir.clone() },
      uSunColor: { value: curPreset.sunColor.clone() },
      uSnowLit: { value: curPreset.snowLit.clone() },
      uSnowShadow: { value: curPreset.snowShadow.clone() },
      uRockLit: { value: curPreset.rockLit.clone() },
      uRockShadow: { value: curPreset.rockShadow.clone() },
      uHazeColor: { value: curPreset.hazeColor.clone() },
      uSkyZenith: { value: curPreset.skyZenith.clone() },
      uStyleBalance: { value: styleBalance },
    },
  });
  const mountainMesh = new THREE.Mesh(mountainGeo, mountainMat);
  root.add(mountainMesh);

  // 3. Glacial Turquoise Lake
  const waterGeo = new THREE.PlaneGeometry(150, 120, 1, 1);
  waterGeo.rotateX(-Math.PI / 2);
  const waterMat = new THREE.ShaderMaterial({
    vertexShader: WATER_VERT,
    fragmentShader: WATER_FRAG,
    uniforms: {
      uTime: { value: 0 },
      uSunDir: { value: curPreset.sunDir.clone() },
      uSunColor: { value: curPreset.sunColor.clone() },
      uSkyZenith: { value: curPreset.skyZenith.clone() },
      uSkyHorizon: { value: curPreset.skyHorizon.clone() },
      uWaterShallow: { value: curPreset.waterShallow.clone() },
      uWaterMid: { value: curPreset.waterMid.clone() },
      uWaterDeep: { value: curPreset.waterDeep.clone() },
      uSnowLit: { value: curPreset.snowLit.clone() },
      uHazeColor: { value: curPreset.hazeColor.clone() },
      uStyleBalance: { value: styleBalance },
    },
  });
  const waterMesh = new THREE.Mesh(waterGeo, waterMat);
  waterMesh.position.set(0, 0, -18);
  root.add(waterMesh);

  // 4. Sweeping Instanced Conifer Forest (500+ alpine spruce trees!)
  const spruceGeo = buildSpruceGeometry();
  const treeMat = new THREE.ShaderMaterial({
    vertexShader: TREE_VERT,
    fragmentShader: TREE_FRAG,
    uniforms: {
      uTime: { value: 0 },
      uSunDir: { value: curPreset.sunDir.clone() },
      uSunColor: { value: curPreset.sunColor.clone() },
      uTreeLit: { value: curPreset.treeLit.clone() },
      uTreeShadow: { value: curPreset.treeShadow.clone() },
      uHazeColor: { value: curPreset.hazeColor.clone() },
      uBounceColor: { value: curPreset.bounceColor.clone() },
      uStyleBalance: { value: styleBalance },
    },
  });

  const treeTransforms = [];
  const rng = mulberry32(90210);

  // 4a. Sweeping right forested peninsula & hillside (420 trees)
  for (let i = 0; i < 420; i++) {
    const z = -42 + rng() * 54;
    const shoreX = 11.5 - smoothstepJS(14.0, -36.0, z) * 9.5 + Math.sin(z * 0.14) * 2.2;
    const inland = Math.pow(rng(), 1.25) * 34;
    const x = shoreX + 0.6 + inland;
    const y = Math.min(14.5, 0.2 + inland * 0.34 + fbm2(x * 0.08, z * 0.08, 3) * 1.5);
    const scale = (0.72 + rng() * 0.68) * (1.0 + inland * 0.008);
    treeTransforms.push({ x, y: y - 0.35, z, sx: scale * (0.85 + rng() * 0.25), sy: scale * (0.95 + rng() * 0.38), rot: rng() * Math.PI * 2, tint: 0.8 + rng() * 0.38 });
  }

  // 4b. Far shoreline pine band wrapping the base of the valley (85 trees)
  for (let i = 0; i < 85; i++) {
    const x = -18 + rng() * 28;
    const z = -46 - rng() * 7.5;
    const y = 0.2 + rng() * 1.2;
    const scale = 0.65 + rng() * 0.55;
    treeTransforms.push({ x, y: y - 0.3, z, sx: scale, sy: scale * 1.15, rot: rng() * Math.PI * 2, tint: 0.72 + rng() * 0.3 });
  }

  // 4c. Iconic pair of foreground left-center alpine spruce trees (exact Image #1 composition!)
  treeTransforms.push({ x: -3.25, y: 0.75, z: 11.8, sx: 0.78, sy: 1.02, rot: 0.4, tint: 1.08 });
  treeTransforms.push({ x: -5.15, y: 0.35, z: 13.6, sx: 0.52, sy: 0.64, rot: 1.8, tint: 1.02 });
  treeTransforms.push({ x: -2.85, y: 0.65, z: 12.1, sx: 0.56, sy: 0.88, rot: 2.5, tint: 0.96 });

  const instGeo = spruceGeo.clone();
  const tints = new Float32Array(treeTransforms.length * 3);
  const forestMesh = new THREE.InstancedMesh(instGeo, treeMat, treeTransforms.length);
  const dummy = new THREE.Object3D();
  for (let i = 0; i < treeTransforms.length; i++) {
    const t = treeTransforms[i];
    dummy.position.set(t.x, t.y, t.z);
    dummy.rotation.set(0, t.rot, 0);
    dummy.scale.set(t.sx, t.sy, t.sx);
    dummy.updateMatrix();
    forestMesh.setMatrixAt(i, dummy.matrix);
    tints[i * 3 + 0] = t.tint * 0.96;
    tints[i * 3 + 1] = t.tint * 1.04;
    tints[i * 3 + 2] = t.tint * 0.88;
  }
  instGeo.setAttribute("aColorTint", new THREE.InstancedBufferAttribute(tints, 3));
  forestMesh.instanceMatrix.needsUpdate = true;
  root.add(forestMesh);

  // 5. Two iconic tiny red/orange canoes resting in the right rocky cove (Image #1 detail!)
  const canoe1 = createCanoeMesh("#e8492a");
  canoe1.position.set(9.8, 0.08, 6.4);
  canoe1.rotation.y = 0.25;
  root.add(canoe1);
  const canoe2 = createCanoeMesh("#f26d21");
  canoe2.position.set(10.7, 0.08, 5.5);
  canoe2.rotation.y = 0.42;
  root.add(canoe2);

  // 6. Foreground Weathered Granite Overlook Boulders (The Rockpile, lower-right & bottom edge)
  const boulderMat = new THREE.ShaderMaterial({
    vertexShader: BOULDER_VERT,
    fragmentShader: BOULDER_FRAG,
    uniforms: {
      uSunDir: { value: curPreset.sunDir.clone() },
      uSunColor: { value: curPreset.sunColor.clone() },
      uRockLit: { value: curPreset.rockLit.clone() },
      uRockShadow: { value: curPreset.rockShadow.clone() },
      uBounceColor: { value: curPreset.bounceColor.clone() },
      uStyleBalance: { value: styleBalance },
    },
  });

  const boulderSpecs = [
    // Large hero right-foreground overlook boulder (Image #1 bottom-right centerpiece)
    { seed: 11, rx: 4.4, ry: 2.35, rz: 3.1, x: 3.4, y: 1.55, z: 14.5, ryRot: -0.22 },
    { seed: 23, rx: 3.2, ry: 1.9, rz: 2.5, x: 7.4, y: 2.1, z: 13.6, ryRot: 0.45 },
    { seed: 37, rx: 2.4, ry: 1.45, rz: 2.0, x: 0.4, y: 0.9, z: 15.8, ryRot: 0.12 },
    // Lower-left rocky overlook ledge framing the foreground spruce
    { seed: 41, rx: 2.3, ry: 1.15, rz: 1.8, x: -4.2, y: 0.85, z: 15.6, ryRot: -0.4 },
    { seed: 53, rx: 1.8, ry: 0.95, rz: 1.6, x: -7.1, y: 0.75, z: 16.0, ryRot: 0.6 },
    { seed: 67, rx: 2.6, ry: 1.25, rz: 2.1, x: 5.5, y: 1.05, z: 16.8, ryRot: 0.9 },
  ];
  const boulderGeos = [];
  for (const b of boulderSpecs) {
    const geo = buildBoulderGeometry(b.seed, b.rx, b.ry, b.rz);
    boulderGeos.push(geo);
    const mesh = new THREE.Mesh(geo, boulderMat);
    mesh.position.set(b.x, b.y, b.z);
    mesh.rotation.y = b.ryRot;
    root.add(mesh);
  }

  // 7. Sunlit Alpine Pollen / Light Motes
  const moteCount = 140;
  const motePositions = new Float32Array(moteCount * 3);
  const motePhases = new Float32Array(moteCount);
  const moteSizes = new Float32Array(moteCount);
  for (let i = 0; i < moteCount; i++) {
    motePositions[i * 3 + 0] = (rng() - 0.5) * 26;
    motePositions[i * 3 + 1] = 1.6 + rng() * 9.0;
    motePositions[i * 3 + 2] = 19.5 - rng() * 28;
    motePhases[i] = rng() * Math.PI * 2;
    moteSizes[i] = 2.8 + rng() * 4.4;
  }
  const moteGeo = new THREE.BufferGeometry();
  moteGeo.setAttribute("position", new THREE.BufferAttribute(motePositions, 3));
  moteGeo.setAttribute("aPhase", new THREE.BufferAttribute(motePhases, 1));
  moteGeo.setAttribute("aSize", new THREE.BufferAttribute(moteSizes, 1));
  const moteMat = new THREE.ShaderMaterial({
    vertexShader: MOTE_VERT,
    fragmentShader: MOTE_FRAG,
    transparent: true,
    depthWrite: false,
    blending: THREE.AdditiveBlending,
    uniforms: {
      uTime: { value: 0 },
      uPixelRatio: { value: Math.min(window.devicePixelRatio || 1, 2) },
      uColor: { value: curPreset.sunFlareColor.clone() },
    },
  });
  const motes = new THREE.Points(moteGeo, moteMat);
  root.add(motes);

  // Subtle scene lights for non-shader meshes (canoes, avatar stage attached to scene)
  const hemiLight = new THREE.HemisphereLight(curPreset.ambientSky, curPreset.ambientGround, 0.9);
  scene.add(hemiLight);
  const keyLight = new THREE.DirectionalLight(curPreset.sunColor, curPreset.keyIntensity);
  keyLight.position.copy(curPreset.sunDir).multiplyScalar(60);
  scene.add(keyLight);

  // Base camera pose matching Image #1's iconic Rockpile lookout perspective
  const baseCamPos = new THREE.Vector3(-0.35, 5.45, 21.6);
  const baseLookAt = new THREE.Vector3(-0.9, 4.35, -24.0);

  function setTimeOfDay(todKey) {
    targetPreset = TOD_PRESETS[todKey] || TOD_PRESETS.noon;
  }

  function setStyleBalance(val) {
    styleBalance = val;
    skyMat.uniforms.uStyleBalance.value = val;
    mountainMat.uniforms.uStyleBalance.value = val;
    waterMat.uniforms.uStyleBalance.value = val;
    treeMat.uniforms.uStyleBalance.value = val;
    boulderMat.uniforms.uStyleBalance.value = val;
  }

  function update(dt, elapsed, camera, inputState) {
    // Smoothly blend time-of-day colors (no sudden pops!)
    const lerpRate = Math.min(1, dt * 4.5);
    lerpPreset(curPreset, targetPreset, lerpRate);

    // Push uniforms (zero heap allocations)
    skyMat.uniforms.uTime.value = elapsed;
    skyMat.uniforms.uSunDir.value.copy(curPreset.sunDir);
    skyMat.uniforms.uSkyZenith.value.copy(curPreset.skyZenith);
    skyMat.uniforms.uSkyMid.value.copy(curPreset.skyMid);
    skyMat.uniforms.uSkyHorizon.value.copy(curPreset.skyHorizon);
    skyMat.uniforms.uCloudLit.value.copy(curPreset.cloudLit);
    skyMat.uniforms.uCloudShadow.value.copy(curPreset.cloudShadow);
    skyMat.uniforms.uCloudRim.value.copy(curPreset.cloudRim);
    skyMat.uniforms.uStarStrength.value = curPreset.starStrength;

    mountainMat.uniforms.uSunDir.value.copy(curPreset.sunDir);
    mountainMat.uniforms.uSunColor.value.copy(curPreset.sunColor);
    mountainMat.uniforms.uSnowLit.value.copy(curPreset.snowLit);
    mountainMat.uniforms.uSnowShadow.value.copy(curPreset.snowShadow);
    mountainMat.uniforms.uRockLit.value.copy(curPreset.rockLit);
    mountainMat.uniforms.uRockShadow.value.copy(curPreset.rockShadow);
    mountainMat.uniforms.uHazeColor.value.copy(curPreset.hazeColor);
    mountainMat.uniforms.uSkyZenith.value.copy(curPreset.skyZenith);

    waterMat.uniforms.uTime.value = elapsed;
    waterMat.uniforms.uSunDir.value.copy(curPreset.sunDir);
    waterMat.uniforms.uSunColor.value.copy(curPreset.sunColor);
    waterMat.uniforms.uSkyZenith.value.copy(curPreset.skyZenith);
    waterMat.uniforms.uSkyHorizon.value.copy(curPreset.skyHorizon);
    waterMat.uniforms.uWaterShallow.value.copy(curPreset.waterShallow);
    waterMat.uniforms.uWaterMid.value.copy(curPreset.waterMid);
    waterMat.uniforms.uWaterDeep.value.copy(curPreset.waterDeep);
    waterMat.uniforms.uSnowLit.value.copy(curPreset.snowLit);
    waterMat.uniforms.uHazeColor.value.copy(curPreset.hazeColor);

    treeMat.uniforms.uTime.value = elapsed;
    treeMat.uniforms.uSunDir.value.copy(curPreset.sunDir);
    treeMat.uniforms.uSunColor.value.copy(curPreset.sunColor);
    treeMat.uniforms.uTreeLit.value.copy(curPreset.treeLit);
    treeMat.uniforms.uTreeShadow.value.copy(curPreset.treeShadow);
    treeMat.uniforms.uHazeColor.value.copy(curPreset.hazeColor);
    treeMat.uniforms.uBounceColor.value.copy(curPreset.bounceColor);

    boulderMat.uniforms.uSunDir.value.copy(curPreset.sunDir);
    boulderMat.uniforms.uSunColor.value.copy(curPreset.sunColor);
    boulderMat.uniforms.uRockLit.value.copy(curPreset.rockLit);
    boulderMat.uniforms.uRockShadow.value.copy(curPreset.rockShadow);
    boulderMat.uniforms.uBounceColor.value.copy(curPreset.bounceColor);

    moteMat.uniforms.uTime.value = elapsed;
    moteMat.uniforms.uColor.value.copy(curPreset.sunFlareColor);

    // Subtle canoe bobbing on the cove water
    canoe1.position.y = 0.08 + Math.sin(elapsed * 1.6) * 0.025;
    canoe1.rotation.z = Math.sin(elapsed * 1.4) * 0.04;
    canoe2.position.y = 0.08 + Math.sin(elapsed * 1.5 + 1.2) * 0.025;
    canoe2.rotation.z = Math.cos(elapsed * 1.3 + 0.8) * 0.04;

    hemiLight.color.copy(curPreset.ambientSky);
    hemiLight.groundColor.copy(curPreset.ambientGround);
    keyLight.color.copy(curPreset.sunColor);
    keyLight.intensity = curPreset.keyIntensity;
    keyLight.position.copy(curPreset.sunDir).multiplyScalar(60);

    // Camera parallax + constrained look-around orbit + gentle breathing drift
    const yaw = inputState.yaw;
    const pitch = inputState.pitch;
    const breatheY = Math.sin(elapsed * 0.55) * 0.04;
    camera.fov = inputState.isSlotMode ? 48 : 44;
    camera.position.set(
      baseCamPos.x + yaw * 2.2,
      baseCamPos.y + pitch * 1.1 + breatheY,
      baseCamPos.z - Math.abs(yaw) * 0.4
    );
    camera.lookAt(
      baseLookAt.x + yaw * 14.0,
      baseLookAt.y + pitch * 8.5,
      baseLookAt.z
    );
  }

  // Output structs reused across frames (zero allocations)
  const postParams = {
    sunDirection: curPreset.sunDir,
    sunFlareColor: curPreset.sunFlareColor,
    shadowTint: curPreset.shadowTint,
    highlightTint: curPreset.highlightTint,
    sunFlareStrength: curPreset.sunFlareStrength,
    exposure: curPreset.exposure,
    bloomThreshold: 0.78,
    vignette: 0.20,
  };

  const avatarLighting = {
    keyDir: curPreset.sunDir,
    keyColor: curPreset.sunColor,
    keyIntensity: curPreset.keyIntensity,
    skyColor: curPreset.ambientSky,
    bounceColor: curPreset.bounceColor,
    bounceIntensity: curPreset.bounceIntensity,
    rimColor: curPreset.rimColor,
    rimIntensity: curPreset.rimIntensity,
  };

  function getPostParams() {
    postParams.sunFlareStrength = curPreset.sunFlareStrength;
    postParams.exposure = curPreset.exposure;
    return postParams;
  }

  function getAvatarLighting() {
    avatarLighting.keyIntensity = curPreset.keyIntensity;
    avatarLighting.bounceIntensity = curPreset.bounceIntensity;
    avatarLighting.rimIntensity = curPreset.rimIntensity;
    return avatarLighting;
  }

  function dispose() {
    skyGeo.dispose();
    skyMat.dispose();
    mountainGeo.dispose();
    mountainMat.dispose();
    waterGeo.dispose();
    waterMat.dispose();
    spruceGeo.dispose();
    instGeo.dispose();
    treeMat.dispose();
    boulderMat.dispose();
    for (const g of boulderGeos) g.dispose();
    moteGeo.dispose();
    moteMat.dispose();
  }

  return {
    id: "moraine",
    scene,
    setTimeOfDay,
    setStyleBalance,
    update,
    getPostParams,
    getAvatarLighting,
    dispose,
  };
}

function clonePreset(p) {
  return {
    sunDir: p.sunDir.clone(),
    skyZenith: p.skyZenith.clone(),
    skyMid: p.skyMid.clone(),
    skyHorizon: p.skyHorizon.clone(),
    cloudLit: p.cloudLit.clone(),
    cloudShadow: p.cloudShadow.clone(),
    cloudRim: p.cloudRim.clone(),
    sunColor: p.sunColor.clone(),
    ambientSky: p.ambientSky.clone(),
    ambientGround: p.ambientGround.clone(),
    hazeColor: p.hazeColor.clone(),
    waterShallow: p.waterShallow.clone(),
    waterMid: p.waterMid.clone(),
    waterDeep: p.waterDeep.clone(),
    snowLit: p.snowLit.clone(),
    snowShadow: p.snowShadow.clone(),
    rockLit: p.rockLit.clone(),
    rockShadow: p.rockShadow.clone(),
    treeLit: p.treeLit.clone(),
    treeShadow: p.treeShadow.clone(),
    sunFlareColor: p.sunFlareColor.clone(),
    shadowTint: p.shadowTint.clone(),
    highlightTint: p.highlightTint.clone(),
    sunFlareStrength: p.sunFlareStrength,
    exposure: p.exposure,
    starStrength: p.starStrength,
    keyIntensity: p.keyIntensity,
    bounceColor: p.bounceColor.clone(),
    bounceIntensity: p.bounceIntensity,
    rimColor: p.rimColor.clone(),
    rimIntensity: p.rimIntensity,
  };
}

function lerpPreset(cur, dst, t) {
  cur.sunDir.lerp(dst.sunDir, t).normalize();
  cur.skyZenith.lerp(dst.skyZenith, t);
  cur.skyMid.lerp(dst.skyMid, t);
  cur.skyHorizon.lerp(dst.skyHorizon, t);
  cur.cloudLit.lerp(dst.cloudLit, t);
  cur.cloudShadow.lerp(dst.cloudShadow, t);
  cur.cloudRim.lerp(dst.cloudRim, t);
  cur.sunColor.lerp(dst.sunColor, t);
  cur.ambientSky.lerp(dst.ambientSky, t);
  cur.ambientGround.lerp(dst.ambientGround, t);
  cur.hazeColor.lerp(dst.hazeColor, t);
  cur.waterShallow.lerp(dst.waterShallow, t);
  cur.waterMid.lerp(dst.waterMid, t);
  cur.waterDeep.lerp(dst.waterDeep, t);
  cur.snowLit.lerp(dst.snowLit, t);
  cur.snowShadow.lerp(dst.snowShadow, t);
  cur.rockLit.lerp(dst.rockLit, t);
  cur.rockShadow.lerp(dst.rockShadow, t);
  cur.treeLit.lerp(dst.treeLit, t);
  cur.treeShadow.lerp(dst.treeShadow, t);
  cur.sunFlareColor.lerp(dst.sunFlareColor, t);
  cur.shadowTint.lerp(dst.shadowTint, t);
  cur.highlightTint.lerp(dst.highlightTint, t);
  cur.bounceColor.lerp(dst.bounceColor, t);
  cur.rimColor.lerp(dst.rimColor, t);
  cur.sunFlareStrength += (dst.sunFlareStrength - cur.sunFlareStrength) * t;
  cur.exposure += (dst.exposure - cur.exposure) * t;
  cur.starStrength += (dst.starStrength - cur.starStrength) * t;
  cur.keyIntensity += (dst.keyIntensity - cur.keyIntensity) * t;
  cur.bounceIntensity += (dst.bounceIntensity - cur.bounceIntensity) * t;
  cur.rimIntensity += (dst.rimIntensity - cur.rimIntensity) * t;
}
