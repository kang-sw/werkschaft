// Scene 2 — Colosseum Panoramic Glass Elevator (Live 0m -> 24m Vertical Ascent Cinematic)
// 3-sided panoramic glass cabin, wave-rippled mirror stainless ceiling, brushed steel handrails,
// live-updating LED floor/altitude column, scrolling stone shaft & steel guide rails,
// multi-tiered elliptical Colosseum amphitheater with hypogeum, umbrella pines, tiny visitors,
// volumetric sun god-rays, and elevation-coupled Makoto Shinkai atmosphere.

import { THREE } from "./companion-vrm-runtime.mjs";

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

function clamp(v, lo, hi) {
  return v < lo ? lo : v > hi ? hi : v;
}

function smoothstep(e0, e1, x) {
  const t = clamp((x - e0) / (e1 - e0), 0, 1);
  return t * t * (3 - 2 * t);
}

const MAX_ALTITUDE_M = 24.0;
const FLOORS = [
  { code: "L1", name: "ARENA", minAlt: 0.0 },
  { code: "L2", name: "GALLERY", minAlt: 6.0 },
  { code: "L3", name: "BELVEDERE", minAlt: 13.0 },
  { code: "L4", name: "ATTICO", minAlt: 19.5 },
];

function getFloorInfo(altMeters) {
  let idx = 0;
  for (let i = FLOORS.length - 1; i >= 0; i--) {
    if (altMeters >= FLOORS[i].minAlt) {
      idx = i;
      break;
    }
  }
  return { index: idx, ...FLOORS[idx] };
}

const TOD_PRESETS = {
  noon: {
    sunDir: new THREE.Vector3(0.24, 0.52, -0.82).normalize(),
    skyZenith: new THREE.Color("#1f6ed8"),
    skyMid: new THREE.Color("#6bb2f2"),
    skyHorizon: new THREE.Color("#eaf4ff"),
    cloudLit: new THREE.Color("#ffffff"),
    cloudShadow: new THREE.Color("#9ab3cf"),
    cloudRim: new THREE.Color("#fff9ea"),
    sunColor: new THREE.Color("#fff5e0"),
    travertineLit: new THREE.Color("#d8c2a3"),
    travertineShadow: new THREE.Color("#4f4b56"),
    brickLit: new THREE.Color("#b4896c"),
    ambientSky: new THREE.Color("#9ac7f8"),
    ambientGround: new THREE.Color("#8a735b"),
    hazeColor: new THREE.Color("#d9e9fa"),
    godRayColor: new THREE.Color("#fff5d8"),
    sunFlareColor: new THREE.Color("#fff3d6"),
    shadowTint: new THREE.Color(0.87, 0.93, 1.12),
    highlightTint: new THREE.Color(1.07, 1.03, 0.94),
    sunFlareStrength: 0.88,
    exposure: 1.05,
    starStrength: 0.0,
    keyIntensity: 2.5,
    bounceColor: new THREE.Color("#e0b887"),
    bounceIntensity: 1.05,
    rimColor: new THREE.Color("#c8e4ff"),
    rimIntensity: 1.45,
    cabinLedColor: new THREE.Color("#5ca4ff"),
    cabinLedBoost: 0.85,
  },
  golden: {
    sunDir: new THREE.Vector3(0.42, 0.22, -0.88).normalize(),
    skyZenith: new THREE.Color("#1b438c"),
    skyMid: new THREE.Color("#6d8cc8"),
    skyHorizon: new THREE.Color("#ffbd72"),
    cloudLit: new THREE.Color("#ffdfa8"),
    cloudShadow: new THREE.Color("#806a8e"),
    cloudRim: new THREE.Color("#fff0ba"),
    sunColor: new THREE.Color("#ffba66"),
    travertineLit: new THREE.Color("#f0b878"),
    travertineShadow: new THREE.Color("#443d5c"),
    brickLit: new THREE.Color("#c87c54"),
    ambientSky: new THREE.Color("#8fa4db"),
    ambientGround: new THREE.Color("#9e6840"),
    hazeColor: new THREE.Color("#f8ba82"),
    godRayColor: new THREE.Color("#ffd085"),
    sunFlareColor: new THREE.Color("#ffbe62"),
    shadowTint: new THREE.Color(0.82, 0.85, 1.18),
    highlightTint: new THREE.Color(1.18, 1.01, 0.82),
    sunFlareStrength: 1.25,
    exposure: 1.08,
    starStrength: 0.05,
    keyIntensity: 2.85,
    bounceColor: new THREE.Color("#f5a65b"),
    bounceIntensity: 1.35,
    rimColor: new THREE.Color("#ffd48a"),
    rimIntensity: 1.85,
    cabinLedColor: new THREE.Color("#ffb65c"),
    cabinLedBoost: 1.15,
  },
  twilight: {
    sunDir: new THREE.Vector3(0.30, 0.10, -0.95).normalize(),
    skyZenith: new THREE.Color("#10174a"),
    skyMid: new THREE.Color("#443f8e"),
    skyHorizon: new THREE.Color("#ff849d"),
    cloudLit: new THREE.Color("#ffb29c"),
    cloudShadow: new THREE.Color("#2c2a5c"),
    cloudRim: new THREE.Color("#ffd2b4"),
    sunColor: new THREE.Color("#ff988a"),
    travertineLit: new THREE.Color("#b88488"),
    travertineShadow: new THREE.Color("#24244a"),
    brickLit: new THREE.Color("#885468"),
    ambientSky: new THREE.Color("#6468b8"),
    ambientGround: new THREE.Color("#4e3c5a"),
    hazeColor: new THREE.Color("#c67ea8"),
    godRayColor: new THREE.Color("#ff9ab0"),
    sunFlareColor: new THREE.Color("#ff8da4"),
    shadowTint: new THREE.Color(0.76, 0.82, 1.28),
    highlightTint: new THREE.Color(1.15, 0.93, 1.04),
    sunFlareStrength: 0.96,
    exposure: 1.12,
    starStrength: 0.92,
    keyIntensity: 1.75,
    bounceColor: new THREE.Color("#d8869a"),
    bounceIntensity: 0.95,
    rimColor: new THREE.Color("#ff9db8"),
    rimIntensity: 1.95,
    cabinLedColor: new THREE.Color("#56d0ff"),
    cabinLedBoost: 1.85,
  },
};

// ============================================================================
// Procedural Textures & Studio PMREM Environment
// ============================================================================
function createBrushedMetalTextures() {
  const w = 256;
  const h = 256;
  const canvas = document.createElement("canvas");
  canvas.width = w;
  canvas.height = h;
  const ctx = canvas.getContext("2d");
  const rng = mulberry32(7331);
  ctx.fillStyle = "#505050";
  ctx.fillRect(0, 0, w, h);
  for (let y = 0; y < h; y++) {
    const shade = 65 + Math.floor(rng() * 55);
    ctx.fillStyle = `rgb(${shade},${shade},${shade})`;
    ctx.fillRect(0, y, w, 1);
  }
  for (let i = 0; i < 650; i++) {
    const x = rng() * w;
    const y = rng() * h;
    const len = 25 + rng() * 110;
    const a = 0.08 + rng() * 0.16;
    ctx.fillStyle = rng() > 0.5 ? `rgba(240,245,255,${a})` : `rgba(20,24,32,${a})`;
    ctx.fillRect(x, y, len, 1);
  }
  const tex = new THREE.CanvasTexture(canvas);
  tex.wrapS = THREE.RepeatWrapping;
  tex.wrapT = THREE.RepeatWrapping;
  tex.repeat.set(3, 1);
  return tex;
}

function createMediterraneanPMREM(renderer) {
  const pmrem = new THREE.PMREMGenerator(renderer);
  const envScene = new THREE.Scene();

  const domeGeo = new THREE.SphereGeometry(20, 24, 16);
  const domeMat = new THREE.ShaderMaterial({
    side: THREE.BackSide,
    vertexShader: `
      varying vec3 vDir;
      void main() {
        vDir = normalize(position);
        gl_Position = projectionMatrix * modelViewMatrix * vec4(position, 1.0);
      }
    `,
    fragmentShader: `
      varying vec3 vDir;
      void main() {
        vec3 d = normalize(vDir);
        vec3 sky = mix(vec3(0.88, 0.93, 1.0), vec3(0.18, 0.45, 0.85), clamp(d.y * 1.4, 0.0, 1.0));
        vec3 stone = mix(vec3(0.42, 0.34, 0.26), vec3(0.82, 0.68, 0.52), smoothstep(-0.6, 0.05, d.y));
        vec3 col = mix(stone, sky, smoothstep(-0.04, 0.08, d.y));
        // Bright sunlit hotspot for crisp stainless steel gleams
        float sun = pow(max(dot(d, normalize(vec3(0.32, 0.45, -0.83))), 0.0), 18.0);
        col += vec3(3.2, 2.9, 2.5) * sun;
        gl_FragColor = vec4(col, 1.0);
      }
    `,
  });
  envScene.add(new THREE.Mesh(domeGeo, domeMat));
  const rt = pmrem.fromScene(envScene, 0.02);
  domeGeo.dispose();
  domeMat.dispose();
  pmrem.dispose();
  return rt;
}

// ============================================================================
// Live LED Floor & Altitude Display CanvasTexture (Right-hand Elevator Column)
// ============================================================================
function createElevatorLedDisplay() {
  const canvas = document.createElement("canvas");
  canvas.width = 256;
  canvas.height = 144;
  const ctx = canvas.getContext("2d");
  const tex = new THREE.CanvasTexture(canvas);
  tex.colorSpace = THREE.SRGBColorSpace;
  tex.anisotropy = 4;

  let lastKey = "";

  function update(altMeters, direction, todKey) {
    const rounded = Math.round(altMeters * 10) / 10;
    const key = `${rounded.toFixed(1)}|${direction}|${todKey}`;
    if (key === lastKey) return;
    lastKey = key;

    const floor = getFloorInfo(altMeters);
    const accent = todKey === "golden" ? "#ffbe68" : todKey === "twilight" ? "#66dcff" : "#78b4ff";
    const bgTop = todKey === "twilight" ? "#0b1433" : "#111a34";
    const bgBot = "#080c1a";

    const grad = ctx.createLinearGradient(0, 0, 0, canvas.height);
    grad.addColorStop(0, bgTop);
    grad.addColorStop(1, bgBot);
    ctx.fillStyle = grad;
    ctx.fillRect(0, 0, canvas.width, canvas.height);

    // Subtle LED matrix scanlines
    ctx.fillStyle = "rgba(140, 195, 255, 0.05)";
    for (let y = 0; y < canvas.height; y += 4) {
      ctx.fillRect(0, y, canvas.width, 1);
    }

    // Header label
    ctx.fillStyle = "rgba(215, 232, 255, 0.65)";
    ctx.font = "700 13px ui-monospace, Menlo, Consolas, monospace";
    ctx.fillText("COLOSSEO PANORAMIC LIFT", 14, 24);

    // Direction chevron
    ctx.fillStyle = accent;
    ctx.font = "800 32px system-ui, sans-serif";
    const arrow = direction > 0.01 ? "▲" : direction < -0.01 ? "▼" : "●";
    ctx.fillText(arrow, 14, 74);

    // Big floor code
    ctx.fillStyle = "#f2f7ff";
    ctx.font = "800 38px ui-monospace, Menlo, Consolas, monospace";
    ctx.fillText(floor.code, 54, 76);

    // Floor zone name
    ctx.fillStyle = accent;
    ctx.font = "700 16px ui-monospace, Menlo, Consolas, monospace";
    ctx.fillText(floor.name, 128, 73);

    // Numeric altitude
    ctx.fillStyle = "#b9e6ff";
    ctx.font = "700 22px ui-monospace, Menlo, Consolas, monospace";
    ctx.fillText(`${rounded.toFixed(1)}m`, 14, 114);

    // Progress bar
    const barX = 104;
    const barY = 101;
    const barW = 136;
    const barH = 12;
    ctx.fillStyle = "rgba(255, 255, 255, 0.12)";
    ctx.fillRect(barX, barY, barW, barH);
    ctx.fillStyle = accent;
    ctx.fillRect(barX, barY, barW * clamp(altMeters / MAX_ALTITUDE_M, 0, 1), barH);

    // Subtle glass inner sheen
    const sheen = ctx.createLinearGradient(0, 0, canvas.width, canvas.height);
    sheen.addColorStop(0, "rgba(255,255,255,0.12)");
    sheen.addColorStop(0.4, "rgba(255,255,255,0.0)");
    ctx.fillStyle = sheen;
    ctx.fillRect(0, 0, canvas.width, canvas.height);

    tex.needsUpdate = true;
  }

  return { texture: tex, update };
}

// ============================================================================
// Shaders (Sky, Travertine Masonry, Rippled Mirror Ceiling, Glass, God-Rays)
// ============================================================================
const SKY_VERT = /* glsl */ `
  varying vec3 vWorldDir;
  void main() {
    vWorldDir = normalize(position);
    vec4 wp = modelMatrix * vec4(position, 1.0);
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
      p = rot * p * 2.03 + vec2(2.3, 6.7);
      a *= 0.5;
    }
    return v;
  }

  void main() {
    vec3 dir = normalize(vWorldDir);
    float y = clamp(dir.y, -0.08, 1.0);

    float hMix = pow(clamp(1.0 - max(y, 0.0), 0.0, 1.0), 2.1);
    float zMix = smoothstep(0.08, 0.78, max(y, 0.0));
    vec3 sky = mix(uSkyMid, uSkyZenith, zMix);
    sky = mix(sky, uSkyHorizon, hMix * 0.94);

    float sunCos = max(dot(dir, normalize(uSunDir)), 0.0);
    float mie = pow(sunCos, 4.0) * 0.45 + pow(sunCos, 36.0) * 0.95;
    float disc = smoothstep(0.9988, 0.9996, sunCos) * 4.8;
    sky += uCloudRim * mie + vec3(1.0, 0.98, 0.92) * disc;

    if (uStarStrength > 0.01 && dir.y > 0.14) {
      vec2 sp = dir.xz / (dir.y + 0.35) * 140.0;
      vec2 sid = floor(sp);
      vec2 sf = fract(sp) - 0.5;
      float rnd = hash(sid);
      if (rnd > 0.986) {
        float twinkle = 0.65 + 0.35 * sin(uTime * 2.5 + rnd * 80.0);
        float star = smoothstep(0.24, 0.02, length(sf)) * twinkle * smoothstep(0.14, 0.50, dir.y);
        sky += vec3(0.9, 0.95, 1.0) * star * uStarStrength * 1.45;
      }
    }

    // Backlit Roman summer Shinkai cumulus billows behind the Colosseum rim (Image #2!)
    if (dir.y > 0.01) {
      vec2 p = dir.xz / (dir.y + 0.28);
      vec2 drift = vec2(uTime * 0.007, uTime * 0.0025);
      vec2 cuv = p * 0.85 + drift;
      float c1 = fbm(cuv + vec2(fbm(cuv * 1.8) * 0.48));
      float c2 = fbm(cuv * 3.0 - drift * 0.7);
      float shape = smoothstep(0.42, 0.74, c1 * 0.76 + c2 * 0.30);
      float band = smoothstep(0.01, 0.12, dir.y) * smoothstep(0.84, 0.24, dir.y);

      vec2 sStep = normalize(uSunDir.xz + vec2(1e-4)) * 0.15;
      float towardSun = fbm((cuv + sStep) + vec2(fbm((cuv + sStep) * 1.8) * 0.48));
      float lit = clamp((c1 - towardSun) * 2.5 + 0.58, 0.0, 1.0);
      float silver = pow(sunCos, 3.5) * smoothstep(0.85, 0.2, shape) * 0.95;

      vec3 cCol = mix(uCloudShadow, uCloudLit, smoothstep(0.16, 0.84, lit));
      cCol += uCloudRim * (silver + pow(sunCos, 9.0) * 0.6) * mix(0.6, 1.25, uStyleBalance);
      sky = mix(sky, cCol, clamp(shape * band * 0.92, 0.0, 0.96));
    }

    gl_FragColor = vec4(sky, 1.0);
  }
`;

// Roman Travertine & Brick Ruin Shader (Instanced + Regular meshes)
const STONE_VERT = /* glsl */ `
  #ifdef USE_INSTANCING
    attribute vec3 aTint;
  #endif
  varying vec3 vWorldPos;
  varying vec3 vNormal;
  varying vec3 vTint;
  void main() {
    #ifdef USE_INSTANCING
      vec4 wp = modelMatrix * instanceMatrix * vec4(position, 1.0);
      vNormal = normalize(mat3(modelMatrix) * mat3(instanceMatrix) * normal);
      vTint = aTint;
    #else
      vec4 wp = modelMatrix * vec4(position, 1.0);
      vNormal = normalize(mat3(modelMatrix) * normal);
      vTint = vec3(1.0);
    #endif
    vWorldPos = wp.xyz;
    gl_Position = projectionMatrix * viewMatrix * wp;
  }
`;

const STONE_FRAG = /* glsl */ `
  precision highp float;
  uniform vec3 uSunDir;
  uniform vec3 uSunColor;
  uniform vec3 uTravertineLit;
  uniform vec3 uTravertineShadow;
  uniform vec3 uBrickLit;
  uniform vec3 uHazeColor;
  uniform float uStyleBalance;
  varying vec3 vWorldPos;
  varying vec3 vNormal;
  varying vec3 vTint;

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
    vec3 V = normalize(cameraPosition - vWorldPos);

    // Ancient travertine block courses + weathered Roman brick banding
    float course = sin(vWorldPos.y * 4.2 + vnoise(vWorldPos.xz * 0.5) * 1.4) * 0.5 + 0.5;
    float weathering = vnoise(vWorldPos.xy * 0.65 + vWorldPos.z * 0.45);
    float fineGrain = vnoise(vWorldPos.xz * 2.8 + vWorldPos.y * 3.1);

    vec3 stoneBase = mix(uBrickLit, uTravertineLit, smoothstep(0.25, 0.78, course * 0.65 + weathering * 0.35));
    stoneBase *= vTint * (0.84 + fineGrain * 0.28);

    // Subtle vertical ambient occlusion deeper down inside the amphitheater & shaft
    float heightAO = smoothstep(-2.0, 12.0, vWorldPos.y) * 0.48 + 0.52;

    float ndotl = dot(N, L);
    float litPhoto = clamp(ndotl, 0.0, 1.0);
    float litAnime = smoothstep(-0.12, 0.38, ndotl) * 0.80 + litPhoto * 0.20;
    float lit = mix(litPhoto, litAnime, uStyleBalance * 0.65);

    vec3 shadowCol = uTravertineShadow * vTint * (0.68 + fineGrain * 0.25) * heightAO;
    vec3 litCol = stoneBase * uSunColor * (0.88 + 0.22 * heightAO);
    vec3 col = mix(shadowCol, litCol, lit);

    // Warm sunlit dust rim grazing top ruin crests
    float crestRim = pow(1.0 - max(dot(N, V), 0.0), 2.8) * smoothstep(4.0, 22.0, vWorldPos.y);
    col += uSunColor * crestRim * 0.22 * mix(0.4, 1.1, uStyleBalance);

    // Aerial perspective haze across the monumental amphitheater bowl
    float dist = length(cameraPosition - vWorldPos);
    float haze = 1.0 - exp(-max(dist - 16.0, 0.0) * 0.0075);
    col = mix(col, uHazeColor, clamp(haze * 0.62, 0.0, 0.68));

    gl_FragColor = vec4(col, 1.0);
  }
`;

// Signature Rippling Mirror Stainless-Steel Ceiling (Image #2 Top-Center Focal!)
const CEILING_VERT = /* glsl */ `
  varying vec2 vUv;
  varying vec3 vWorldPos;
  void main() {
    vUv = uv;
    vec4 wp = modelMatrix * vec4(position, 1.0);
    vWorldPos = wp.xyz;
    gl_Position = projectionMatrix * viewMatrix * wp;
  }
`;

const CEILING_FRAG = /* glsl */ `
  precision highp float;
  uniform float uTime;
  uniform float uAltitude;
  uniform vec3 uSkyZenith;
  uniform vec3 uSkyHorizon;
  uniform vec3 uSunColor;
  uniform vec3 uTravertineLit;
  uniform vec3 uCabinLedColor;
  uniform float uLedBoost;
  varying vec2 vUv;
  varying vec3 vWorldPos;

  // Water-rippled mirror stainless steel sheet (hammered architectural wave pattern)
  float rippleH(vec2 p) {
    float w = 0.0;
    w += sin(p.x * 13.0 + sin(p.y * 8.5) * 1.4) * 0.34;
    w += cos(p.y * 16.0 - sin(p.x * 11.0) * 1.2) * 0.28;
    w += sin((p.x + p.y) * 21.0) * 0.16;
    w += cos((p.x - p.y * 1.3) * 29.0) * 0.09;
    return w;
  }

  void main() {
    vec2 p = vUv * 2.4;
    float eps = 0.02;
    float h0 = rippleH(p);
    float hx = rippleH(p + vec2(eps, 0.0));
    float hy = rippleH(p + vec2(0.0, eps));

    // Normal points straight down (-Y) perturbed strongly by hammered liquid-steel ripples
    vec3 N = normalize(vec3((h0 - hx) * 2.4, -1.0, (h0 - hy) * 2.4));
    vec3 V = normalize(cameraPosition - vWorldPos);
    vec3 R = reflect(-V, N);

    // Reflection glides smoothly with elevator altitude!
    float glide = uAltitude * 5.2 + uTime * 0.08;
    float band = sin(R.x * 5.5 + R.z * 3.8 + glide) * 0.5 + 0.5;
    float mullionDark = smoothstep(0.62, 0.92, abs(sin(R.x * 7.2 + R.z * 2.1)));

    // Open sky brightness blooms as the elevator climbs out of the stone shaft
    float openness = smoothstep(0.08, 0.55, uAltitude);
    vec3 skyRefl = mix(uSkyZenith * 0.85, uSkyHorizon * 1.35, band);
    vec3 stoneRefl = mix(vec3(0.12, 0.12, 0.15), uTravertineLit * 0.85, band);
    vec3 envRefl = mix(stoneRefl, skyRefl, 0.35 + 0.65 * openness);

    // High-contrast dark chrome ridges & dazzling liquid-silver specular lines (Image #2!)
    vec3 col = mix(vec3(0.05, 0.06, 0.08), envRefl, 1.0 - mullionDark * 0.82);

    // Sunlit shimmering caustic flash across the wave crests
    float spec = pow(clamp(dot(normalize(R), normalize(vec3(0.25, -0.35, -0.9))), 0.0, 1.0), 12.0);
    col += uSunColor * spec * (0.55 + 1.45 * openness);

    // Subtle interior LED edge reflection when twilight / deep in shaft
    float edgeGlow = smoothstep(0.42, 0.5, max(abs(vUv.x - 0.5), abs(vUv.y - 0.5)));
    col += uCabinLedColor * edgeGlow * 0.55 * uLedBoost;

    gl_FragColor = vec4(col, 1.0);
  }
`;

// Panoramic Observation Glass Panel Shader (Fresnel Reflection + Moving Ascent Sheen)
const GLASS_VERT = /* glsl */ `
  varying vec2 vUv;
  varying vec3 vWorldPos;
  varying vec3 vNormal;
  void main() {
    vUv = uv;
    vec4 wp = modelMatrix * vec4(position, 1.0);
    vWorldPos = wp.xyz;
    vNormal = normalize(mat3(modelMatrix) * normal);
    gl_Position = projectionMatrix * viewMatrix * wp;
  }
`;

const GLASS_FRAG = /* glsl */ `
  precision highp float;
  uniform float uAltitude;
  uniform float uTime;
  uniform vec3 uSkyHorizon;
  uniform vec3 uSunColor;
  uniform vec3 uCabinLedColor;
  uniform float uLedBoost;
  varying vec2 vUv;
  varying vec3 vWorldPos;
  varying vec3 vNormal;

  void main() {
    vec3 N = normalize(vNormal);
    vec3 V = normalize(cameraPosition - vWorldPos);
    float ndotv = abs(dot(N, V));
    float fresnel = pow(1.0 - ndotv, 3.2);
    float openness = smoothstep(0.10, 0.58, uAltitude);

    // Moving diagonal sunlight reflection gliding across the glass during elevator ascent!
    float diag = vUv.x * 0.85 + vUv.y * 0.55 - uAltitude * 1.45 - uTime * 0.03;
    float sheen1 = exp(-pow(fract(diag) - 0.5, 2.0) * 65.0) * 0.24 * openness;
    float sheen2 = exp(-pow(fract(diag * 0.65 + 0.3) - 0.5, 2.0) * 18.0) * 0.10;

    // Crisp architectural glass edge bevel highlight
    float edgeX = smoothstep(0.47, 0.5, abs(vUv.x - 0.5));
    float edgeY = smoothstep(0.48, 0.5, abs(vUv.y - 0.5));
    float bevel = max(edgeX, edgeY) * 0.35;

    // Subtle interior reflection hint near top & sides
    vec3 reflCol = mix(uSkyHorizon * 0.9, uSunColor * 1.35, sheen1 * 2.5);
    reflCol += uCabinLedColor * 0.22 * uLedBoost * (1.0 - openness * 0.6);

    float alpha = clamp(0.035 + fresnel * 0.22 + sheen1 + sheen2 + bevel * 0.45, 0.0, 0.44);
    gl_FragColor = vec4(reflCol + vec3(bevel * 0.65), alpha);
  }
`;

// Volumetric Diagonal Sun God-Ray Shaft Shader
const GODRAY_VERT = /* glsl */ `
  varying vec2 vUv;
  varying vec3 vNormal;
  varying vec3 vWorldPos;
  void main() {
    vUv = uv;
    vec4 wp = modelMatrix * vec4(position, 1.0);
    vWorldPos = wp.xyz;
    vNormal = normalize(mat3(modelMatrix) * normal);
    gl_Position = projectionMatrix * viewMatrix * wp;
  }
`;

const GODRAY_FRAG = /* glsl */ `
  precision mediump float;
  uniform vec3 uColor;
  uniform float uIntensity;
  uniform float uTime;
  varying vec2 vUv;
  varying vec3 vNormal;
  varying vec3 vWorldPos;

  void main() {
    vec3 V = normalize(cameraPosition - vWorldPos);
    float edgeSoft = pow(abs(dot(normalize(vNormal), V)), 1.45);
    float lengthwise = smoothstep(0.0, 0.25, vUv.y) * smoothstep(1.0, 0.18, vUv.y);
    float shimmer = 0.85 + 0.15 * sin(vUv.x * 18.0 + uTime * 0.6);
    float alpha = edgeSoft * lengthwise * shimmer * uIntensity;
    if (alpha < 0.002) discard;
    gl_FragColor = vec4(uColor, alpha);
  }
`;

// Floating Warm Sunlit Dust Motes
const DUST_VERT = /* glsl */ `
  attribute float aPhase;
  attribute float aSize;
  uniform float uTime;
  uniform float uPixelRatio;
  varying float vAlpha;
  void main() {
    vec3 pos = position;
    pos.x += sin(uTime * 0.35 + aPhase) * 0.65;
    pos.y += cos(uTime * 0.45 + aPhase * 1.4) * 0.45;
    pos.z += sin(uTime * 0.28 + aPhase * 1.9) * 0.55;
    vec4 mvPos = modelViewMatrix * vec4(pos, 1.0);
    gl_Position = projectionMatrix * mvPos;
    gl_PointSize = aSize * uPixelRatio * (16.0 / max(-mvPos.z, 1.5));
    vAlpha = 0.3 + 0.7 * (0.5 + 0.5 * sin(uTime * 1.6 + aPhase * 3.1));
  }
`;

const DUST_FRAG = /* glsl */ `
  precision mediump float;
  uniform vec3 uColor;
  uniform float uIntensity;
  varying float vAlpha;
  void main() {
    float d = length(gl_PointCoord - 0.5);
    float disc = smoothstep(0.5, 0.05, d);
    if (disc < 0.01) discard;
    gl_FragColor = vec4(uColor * 1.5, disc * vAlpha * uIntensity);
  }
`;

// ============================================================================
// Geometry Builders for Ancient Stone Shaft & Colosseum Amphitheater
// ============================================================================
function buildRoughStoneWallGeometry(width, height, depth, seed) {
  const geo = new THREE.BoxGeometry(width, height, depth, 14, 24, 10);
  const pos = geo.attributes.position;
  for (let i = 0; i < pos.count; i++) {
    let x = pos.getX(i);
    let y = pos.getY(i);
    let z = pos.getZ(i);
    const n1 = Math.sin(x * 0.65 + y * 0.42 + seed) * Math.cos(z * 0.55 - y * 0.31);
    const n2 = Math.sin(y * 1.7 + x * 1.3 - seed * 2.1) * 0.45;
    // Ruined stepped/sloping crest at top of ancient stone piers (Image #2!)
    const topFrac = clamp((y + height * 0.5) / height, 0, 1);
    const crestDrop = topFrac > 0.72 ? (topFrac - 0.72) * (Math.sin(z * 0.4 + seed) * 2.4 + 1.8) : 0;
    const disp = (n1 * 0.55 + n2 * 0.25) * (0.45 + 0.55 * topFrac);
    pos.setXYZ(i, x + disp, y - crestDrop, z + disp * 0.7);
  }
  geo.computeVertexNormals();
  return geo;
}

// ============================================================================
// Main Colosseum Glass Elevator Scene Factory
// ============================================================================
export function createColosseumScene(renderer) {
  const scene = new THREE.Scene();

  // Environment map for gleaming brushed stainless steel handrails & metallic details
  const envRT = createMediterraneanPMREM(renderer);
  scene.environment = envRT.texture;
  const brushedTex = createBrushedMetalTextures();

  const curPreset = clonePreset(TOD_PRESETS.noon);
  let targetPreset = TOD_PRESETS.noon;
  let currentTodKey = "noon";
  let styleBalance = 0.78;

  // Elevator motion state (starts at L1->L2 rising smoothly so first view is immediately alive!)
  const elevator = {
    altitude: 0.16, // 0.0 .. 1.0 -> 0.0m .. 24.0m
    velocity: 0.0,
    mode: "auto", // "auto" | "up" | "down" | "paused"
    autoDir: 1,
    pauseTimer: 0.0,
    sway: 0.0,
    swayVel: 0.0,
    prevVel: 0.0,
  };

  // 1. Shinkai Luminous Mediterranean Sky Dome
  const skyGeo = new THREE.SphereGeometry(340, 48, 32);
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
  scene.add(skyMesh);

  // Shared Roman Stone Material (regular + instanced variants)
  const stoneUniforms = {
    uSunDir: { value: curPreset.sunDir.clone() },
    uSunColor: { value: curPreset.sunColor.clone() },
    uTravertineLit: { value: curPreset.travertineLit.clone() },
    uTravertineShadow: { value: curPreset.travertineShadow.clone() },
    uBrickLit: { value: curPreset.brickLit.clone() },
    uHazeColor: { value: curPreset.hazeColor.clone() },
    uStyleBalance: { value: styleBalance },
  };
  const stoneMat = new THREE.ShaderMaterial({
    vertexShader: STONE_VERT,
    fragmentShader: STONE_FRAG,
    uniforms: stoneUniforms,
  });
  const stoneInstMat = new THREE.ShaderMaterial({
    vertexShader: STONE_VERT,
    fragmentShader: STONE_FRAG,
    uniforms: stoneUniforms,
  });
  const stoneMats = [stoneMat, stoneInstMat];

  // ==========================================================================
  // 2. Ancient Colosseum Exterior World & Elevator Shaft
  // ==========================================================================
  const worldGroup = new THREE.Group();
  scene.add(worldGroup);
  const rng = mulberry32(202607);

  // 2a. Shaft pit bottom & recessed steel floor grating (visible straight down!)
  const pitFloorGeo = new THREE.PlaneGeometry(14, 14);
  pitFloorGeo.rotateX(-Math.PI / 2);
  const pitFloorMesh = new THREE.Mesh(pitFloorGeo, stoneMat);
  pitFloorMesh.position.set(0, -1.6, -1.5);
  worldGroup.add(pitFloorMesh);

  // Grating ribs in the shaft pit bottom (matches Image #2 bottom edge!)
  const grateMat = new THREE.MeshStandardMaterial({
    color: "#393d45",
    metalness: 0.72,
    roughness: 0.42,
  });
  const grateGeo = new THREE.BoxGeometry(0.08, 0.14, 3.6);
  const grateInst = new THREE.InstancedMesh(grateGeo, grateMat, 14);
  const dummy = new THREE.Object3D();
  for (let i = 0; i < 14; i++) {
    dummy.position.set(-1.3 + i * 0.2, -1.35, -1.5);
    dummy.rotation.set(0, 0, 0);
    dummy.scale.set(1, 1, 1);
    dummy.updateMatrix();
    grateInst.setMatrixAt(i, dummy.matrix);
  }
  grateInst.instanceMatrix.needsUpdate = true;
  worldGroup.add(grateInst);

  // 2b. Flanking Ancient Tuff / Travertine Shaft Cliffs (Close Left & Right outside glass!)
  const leftCliffGeo = buildRoughStoneWallGeometry(8.5, 22.0, 12.0, 1.3);
  const leftCliff = new THREE.Mesh(leftCliffGeo, stoneMat);
  leftCliff.position.set(-5.95, 9.2, -3.2);
  leftCliff.rotation.y = 0.14;
  worldGroup.add(leftCliff);

  const rightCliffGeo = buildRoughStoneWallGeometry(8.5, 22.5, 12.0, 4.7);
  const rightCliff = new THREE.Mesh(rightCliffGeo, stoneMat);
  rightCliff.position.set(5.95, 9.5, -3.2);
  rightCliff.rotation.y = -0.14;
  worldGroup.add(rightCliff);

  // Lower front stone parapet wall (from y=-2 up to y=6.2 -> cabin clears it dramatically!)
  const lowerParapetGeo = buildRoughStoneWallGeometry(7.2, 7.4, 2.2, 8.2);
  const lowerParapet = new THREE.Mesh(lowerParapetGeo, stoneMat);
  lowerParapet.position.set(0, 2.0, -4.6);
  worldGroup.add(lowerParapet);

  // 2c. Vertical Steel Elevator Guide Rails & Periodic Wall Brackets (speed & parallax cues!)
  const steelDarkMat = new THREE.MeshStandardMaterial({
    color: "#2a2e36",
    metalness: 0.85,
    roughness: 0.32,
  });
  const railGeo = new THREE.BoxGeometry(0.11, 29.0, 0.14);
  for (const sx of [-1.46, 1.46]) {
    const rail = new THREE.Mesh(railGeo, steelDarkMat);
    rail.position.set(sx, 12.5, -0.4);
    worldGroup.add(rail);
  }
  const bracketGeo = new THREE.BoxGeometry(0.65, 0.16, 0.24);
  const bracketInst = new THREE.InstancedMesh(bracketGeo, steelDarkMat, 28);
  let bIdx = 0;
  for (let y = 0; y < 28; y += 2.0) {
    for (const sx of [-1.72, 1.72]) {
      dummy.position.set(sx, y, -0.4);
      dummy.rotation.set(0, 0, 0);
      dummy.scale.set(1, 1, 1);
      dummy.updateMatrix();
      bracketInst.setMatrixAt(bIdx++, dummy.matrix);
    }
  }
  bracketInst.instanceMatrix.needsUpdate = true;
  worldGroup.add(bracketInst);

  // 2d. Monumental Elliptical Colosseum Amphitheater (InstancedMesh Architecture!)
  const arenaCenterZ = -48.0;
  const blocks = []; // { x, y, z, sx, sy, sz, ry, tint }

  function pushBlock(x, y, z, sx, sy, sz, ry, tintR, tintG, tintB) {
    blocks.push({ x, y, z, sx, sy, sz, ry, tintR, tintG, tintB });
  }

  // Sunlit sand/travertine arena floor deck (partial deck + open hypogeum just like Image #2!)
  const arenaFloorGeo = new THREE.CircleGeometry(30, 48);
  arenaFloorGeo.rotateX(-Math.PI / 2);
  const arenaFloor = new THREE.Mesh(arenaFloorGeo, stoneMat);
  arenaFloor.position.set(0, 0.1, arenaCenterZ);
  worldGroup.add(arenaFloor);

  // Partial elevated wooden/sand arena stage on the near-left side (Image #2 white sunny terrace!)
  const stageDeckGeo = new THREE.BoxGeometry(18, 1.2, 14);
  const stageDeckMat = new THREE.MeshStandardMaterial({
    color: "#e6dcc8",
    roughness: 0.85,
    metalness: 0.02,
  });
  const stageDeck = new THREE.Mesh(stageDeckGeo, stageDeckMat);
  stageDeck.position.set(-4.0, 2.2, arenaCenterZ + 17.5);
  worldGroup.add(stageDeck);

  // Subterranean Hypogeum concentric labyrinth walls inside the arena floor!
  for (let ring = 0; ring < 5; ring++) {
    const rx = 8.0 + ring * 3.8;
    const rz = 6.0 + ring * 2.9;
    const segs = 16 + ring * 4;
    for (let s = 0; s < segs; s++) {
      if (rng() < 0.18) continue; // authentic ruined openings
      const ang = (s / segs) * Math.PI * 2;
      const x = Math.sin(ang) * rx;
      const z = arenaCenterZ + Math.cos(ang) * rz;
      const h = 2.6 + rng() * 1.1;
      const shade = 0.78 + rng() * 0.22;
      pushBlock(x, h * 0.5, z, 2.2, h, 0.65, ang, shade * 0.96, shade * 0.88, shade * 0.80);
    }
  }

  // Multi-tiered Curved Colosseum Cavea (3 main tiers + upper broken outer attic ring!)
  // Arc spans around the back & sides facing the elevator (ang from -1.95 to +1.95 around -Z)
  const tiers = [
    { rx: 32, rz: 25, baseY: 0.0, h: 7.8, bays: 38, attic: false },
    { rx: 38, rz: 30, baseY: 7.4, h: 8.2, bays: 42, attic: false },
    { rx: 44, rz: 35, baseY: 15.2, h: 8.6, bays: 46, attic: false },
    { rx: 49, rz: 39, baseY: 23.4, h: 9.2, bays: 46, attic: true }, // Iconic broken outer attic crown!
  ];

  for (let tIdx = 0; tIdx < tiers.length; tIdx++) {
    const tier = tiers[tIdx];
    for (let i = 0; i <= tier.bays; i++) {
      const frac = i / tier.bays;
      // Curve around the entire visible front/back/side bowl (-125° .. +125° centered on -Z)
      const ang = -2.18 + frac * 4.36;

      // Iconic Colosseum broken outer wall silhouette matching Image #2:
      // Left side rises taller to full attic height, middle-right has dramatic stepped ruins!
      if (tier.attic) {
        const keepLeft = ang < -0.58 && ang > -1.72;
        const keepBack = ang > -0.18 && ang < 0.75;
        if (!keepLeft && !keepBack) continue;
      }

      const sinA = Math.sin(ang);
      const cosA = -Math.cos(ang);
      const x = sinA * tier.rx;
      const z = arenaCenterZ + cosA * tier.rz;
      const yaw = Math.atan2(sinA / tier.rx, cosA / tier.rz);
      const shade = 0.86 + rng() * 0.24;

      // Vertical Roman travertine pier
      const pierH = tier.h * (tier.attic ? 0.82 + rng() * 0.26 : 0.96 + rng() * 0.08);
      pushBlock(x, tier.baseY + pierH * 0.5, z, 1.55, pierH, 2.35, yaw, shade, shade * 0.97, shade * 0.92);

      // Horizontal arch lintel / entablature cornice bridging adjacent piers
      if (i < tier.bays) {
        const angNext = -2.18 + ((i + 0.5) / tier.bays) * 4.36;
        const bx = Math.sin(angNext) * tier.rx;
        const bz = arenaCenterZ - Math.cos(angNext) * tier.rz;
        const bYaw = Math.atan2(Math.sin(angNext) / tier.rx, -Math.cos(angNext) / tier.rz);
        const spanW = (tier.rx * 4.36) / tier.bays + 0.45;
        // Upper entablature ring
        pushBlock(bx, tier.baseY + tier.h - 0.85, bz, spanW, 1.85, 2.45, bYaw, shade * 1.04, shade, shade * 0.94);
        // Recessed shadowed gallery backwall behind each arch opening!
        if (!tier.attic) {
          const rxIn = tier.rx + 2.9;
          const rzIn = tier.rz + 2.5;
          const wx = Math.sin(angNext) * rxIn;
          const wz = arenaCenterZ - Math.cos(angNext) * rzIn;
          pushBlock(wx, tier.baseY + tier.h * 0.48, wz, spanW * 1.05, tier.h * 0.94, 1.2, bYaw, shade * 0.58, shade * 0.54, shade * 0.56);
        }
        // Lower gallery balustrade / seating steps
        if (tIdx < 3) {
          const rxStep = tier.rx - 2.6;
          const rzStep = tier.rz - 2.1;
          const sxp = Math.sin(angNext) * rxStep;
          const szp = arenaCenterZ - Math.cos(angNext) * rzStep;
          pushBlock(sxp, tier.baseY + 1.35, szp, spanW * 0.96, 2.4, 3.6, bYaw, shade * 0.94, shade * 0.89, shade * 0.84);
        }
      }
    }
  }

  // Build single high-performance InstancedMesh for all Colosseum masonry blocks!
  const blockGeo = new THREE.BoxGeometry(1, 1, 1);
  const blockInst = new THREE.InstancedMesh(blockGeo, stoneInstMat, blocks.length);
  const blockTints = new Float32Array(blocks.length * 3);
  for (let i = 0; i < blocks.length; i++) {
    const b = blocks[i];
    dummy.position.set(b.x, b.y, b.z);
    dummy.rotation.set(0, b.ry, 0);
    dummy.scale.set(b.sx, b.sy, b.sz);
    dummy.updateMatrix();
    blockInst.setMatrixAt(i, dummy.matrix);
    blockTints[i * 3 + 0] = b.tintR;
    blockTints[i * 3 + 1] = b.tintG;
    blockTints[i * 3 + 2] = b.tintB;
  }
  blockGeo.setAttribute("aTint", new THREE.InstancedBufferAttribute(blockTints, 3));
  blockInst.instanceMatrix.needsUpdate = true;
  worldGroup.add(blockInst);

  // 2e. Iconic Distant Roman Umbrella Pines (Pinus pinea) peeking over the far back rim!
  const pineGroup = new THREE.Group();
  const trunkMat = new THREE.MeshStandardMaterial({ color: "#4d3a2b", roughness: 0.9 });
  const canopyMat = new THREE.MeshStandardMaterial({ color: "#2c4a2b", roughness: 0.82 });
  const trunkGeo = new THREE.CylinderGeometry(0.24, 0.36, 6.2, 6);
  const canopyGeo = new THREE.SphereGeometry(2.8, 10, 7);
  canopyGeo.scale(1.45, 0.42, 1.45);
  const pineCoords = [
    [-12, 23.8, -89, 1.15],
    [-7.5, 24.0, -90, 1.0],
    [-3.0, 23.6, -91, 0.92],
    [14.5, 23.5, -88, 1.1],
    [19.2, 23.2, -86, 0.95],
  ];
  for (const [px, py, pz, ps] of pineCoords) {
    const t = new THREE.Mesh(trunkGeo, trunkMat);
    t.position.set(px, py + 3.0 * ps, pz);
    t.scale.setScalar(ps);
    pineGroup.add(t);
    const c = new THREE.Mesh(canopyGeo, canopyMat);
    c.position.set(px, py + 6.2 * ps, pz);
    c.scale.setScalar(ps);
    pineGroup.add(c);
  }
  worldGroup.add(pineGroup);

  // 2f. Tiny Animated Strolling Visitors (Arena Deck + Gallery Viewing Terraces!)
  const visitorCount = 72;
  const visitorGeo = new THREE.CapsuleGeometry(0.18, 0.56, 4, 6);
  const visitorMat = new THREE.MeshStandardMaterial({ color: "#282e3c", roughness: 0.7 });
  const visitorInst = new THREE.InstancedMesh(visitorGeo, visitorMat, visitorCount);
  const visitorData = [];
  for (let i = 0; i < visitorCount; i++) {
    if (i < 38) {
      // Strolling on the sunlit arena deck
      visitorData.push({
        baseX: -11 + rng() * 14,
        y: 3.3,
        baseZ: arenaCenterZ + 12 + rng() * 11,
        ampX: 0.5 + rng() * 1.4,
        ampZ: 0.4 + rng() * 1.2,
        speed: 0.25 + rng() * 0.45,
        phase: rng() * Math.PI * 2,
      });
    } else {
      // Sightseeing along the upper curved viewing balcony
      const ang = -1.2 + rng() * 2.4;
      visitorData.push({
        baseX: Math.sin(ang) * 35.5,
        y: 8.6 + (rng() > 0.5 ? 7.8 : 0),
        baseZ: arenaCenterZ - Math.cos(ang) * 27.8,
        ampX: 0.6 + rng() * 0.9,
        ampZ: 0.3,
        speed: 0.2 + rng() * 0.35,
        phase: rng() * Math.PI * 2,
      });
    }
  }
  worldGroup.add(visitorInst);

  // 2g. Volumetric Sun God-Rays slicing diagonally across the Colosseum tiers!
  const godRayMat = new THREE.ShaderMaterial({
    vertexShader: GODRAY_VERT,
    fragmentShader: GODRAY_FRAG,
    transparent: true,
    depthWrite: false,
    blending: THREE.AdditiveBlending,
    side: THREE.DoubleSide,
    uniforms: {
      uColor: { value: curPreset.godRayColor.clone() },
      uIntensity: { value: 0.16 },
      uTime: { value: 0 },
    },
  });
  const godRayGroup = new THREE.Group();
  const rayGeo = new THREE.CylinderGeometry(1.8, 7.5, 52, 12, 1, true);
  const raySpecs = [
    { x: -12, y: 20, z: -26, rz: -0.34, rx: 0.28 },
    { x: 3, y: 22, z: -32, rz: -0.30, rx: 0.26 },
    { x: 16, y: 21, z: -24, rz: -0.36, rx: 0.25 },
    { x: -2, y: 17, z: -12, rz: -0.26, rx: 0.22 },
  ];
  for (const r of raySpecs) {
    const m = new THREE.Mesh(rayGeo, godRayMat);
    m.position.set(r.x, r.y, r.z);
    m.rotation.set(r.rx, 0, r.rz);
    godRayGroup.add(m);
  }
  worldGroup.add(godRayGroup);

  // 2h. Sunlit Floating Dust Motes across the shaft & amphitheater
  const dustCount = 150;
  const dustPos = new Float32Array(dustCount * 3);
  const dustPhase = new Float32Array(dustCount);
  const dustSize = new Float32Array(dustCount);
  for (let i = 0; i < dustCount; i++) {
    dustPos[i * 3 + 0] = (rng() - 0.5) * 24;
    dustPos[i * 3 + 1] = 2.0 + rng() * 26.0;
    dustPos[i * 3 + 2] = -2.0 - rng() * 34.0;
    dustPhase[i] = rng() * Math.PI * 2;
    dustSize[i] = 2.4 + rng() * 4.2;
  }
  const dustGeo = new THREE.BufferGeometry();
  dustGeo.setAttribute("position", new THREE.BufferAttribute(dustPos, 3));
  dustGeo.setAttribute("aPhase", new THREE.BufferAttribute(dustPhase, 1));
  dustGeo.setAttribute("aSize", new THREE.BufferAttribute(dustSize, 1));
  const dustMat = new THREE.ShaderMaterial({
    vertexShader: DUST_VERT,
    fragmentShader: DUST_FRAG,
    transparent: true,
    depthWrite: false,
    blending: THREE.AdditiveBlending,
    uniforms: {
      uTime: { value: 0 },
      uPixelRatio: { value: Math.min(window.devicePixelRatio || 1, 2) },
      uColor: { value: curPreset.sunFlareColor.clone() },
      uIntensity: { value: 0.55 },
    },
  });
  worldGroup.add(new THREE.Points(dustGeo, dustMat));

  // ==========================================================================
  // 3. Panoramic Glass Observation Elevator Cabin (Rides Vertically 0m -> 24m!)
  // ==========================================================================
  const cabinGroup = new THREE.Group();
  scene.add(cabinGroup);

  const brushedSteelMat = new THREE.MeshStandardMaterial({
    color: "#dce2eb",
    metalness: 0.93,
    roughness: 0.22,
    roughnessMap: brushedTex,
    bumpMap: brushedTex,
    bumpScale: 0.008,
    envMapIntensity: 1.45,
  });

  const darkFrameMat = new THREE.MeshStandardMaterial({
    color: "#1c2028",
    metalness: 0.78,
    roughness: 0.34,
    envMapIntensity: 1.0,
  });

  const darkTintedGlassMat = new THREE.MeshStandardMaterial({
    color: "#161a22",
    metalness: 0.62,
    roughness: 0.14,
    envMapIntensity: 1.25,
  });

  const cabinFloorMat = new THREE.MeshStandardMaterial({
    color: "#c8bfa8",
    roughness: 0.58,
    metalness: 0.08,
  });

  // 3a. Cabin Floor & Lower Structural Apron
  const cabinFloor = new THREE.Mesh(new THREE.BoxGeometry(2.54, 0.14, 2.22), cabinFloorMat);
  cabinFloor.position.set(0, -0.07, -0.14);
  cabinGroup.add(cabinFloor);

  // Dark steel bottom perimeter frame
  const bottomBeamF = new THREE.Mesh(new THREE.BoxGeometry(2.56, 0.16, 0.12), darkFrameMat);
  bottomBeamF.position.set(0, -0.04, -1.24);
  cabinGroup.add(bottomBeamF);

  // 3b. Signature Rippling Mirror Stainless-Steel Ceiling (Image #2 Top-Center!)
  const ceilingMat = new THREE.ShaderMaterial({
    vertexShader: CEILING_VERT,
    fragmentShader: CEILING_FRAG,
    uniforms: {
      uTime: { value: 0 },
      uAltitude: { value: elevator.altitude },
      uSkyZenith: { value: curPreset.skyZenith.clone() },
      uSkyHorizon: { value: curPreset.skyHorizon.clone() },
      uSunColor: { value: curPreset.sunColor.clone() },
      uTravertineLit: { value: curPreset.travertineLit.clone() },
      uCabinLedColor: { value: curPreset.cabinLedColor.clone() },
      uLedBoost: { value: curPreset.cabinLedBoost },
    },
  });
  const ceilingGeo = new THREE.PlaneGeometry(2.44, 2.08);
  ceilingGeo.rotateX(Math.PI / 2); // faces straight downward
  const ceilingMesh = new THREE.Mesh(ceilingGeo, ceilingMat);
  ceilingMesh.position.set(0, 2.40, -0.18);
  cabinGroup.add(ceilingMesh);

  // Outer ceiling steel bezel
  const topBeamF = new THREE.Mesh(new THREE.BoxGeometry(2.58, 0.12, 0.10), darkFrameMat);
  topBeamF.position.set(0, 2.46, -1.23);
  cabinGroup.add(topBeamF);

  // 3c. Dark Architectural Steel Corner Mullions & Vertical Side Return Pillars
  const mullionGeo = new THREE.BoxGeometry(0.08, 2.52, 0.09);
  for (const [mx, mz] of [[-1.24, -1.22], [1.24, -1.22], [-1.24, 0.90], [1.24, 0.90]]) {
    const m = new THREE.Mesh(mullionGeo, darkFrameMat);
    m.position.set(mx, 1.22, mz);
    cabinGroup.add(m);
  }
  // Subtle dark mirror side return panels framing left & right edges (like Image #2!)
  const sideReturnGeo = new THREE.BoxGeometry(0.06, 2.44, 0.62);
  const leftReturn = new THREE.Mesh(sideReturnGeo, darkTintedGlassMat);
  leftReturn.position.set(-1.25, 1.22, 0.62);
  cabinGroup.add(leftReturn);
  const rightReturn = new THREE.Mesh(sideReturnGeo, darkTintedGlassMat);
  rightReturn.position.set(1.25, 1.22, 0.62);
  cabinGroup.add(rightReturn);

  // 3d. Brushed Stainless-Steel Handrails & Vertical Stanchions (Image #2 Lower Frame!)
  // Front top rail
  const railFront = new THREE.Mesh(new THREE.BoxGeometry(2.34, 0.055, 0.055), brushedSteelMat);
  railFront.position.set(0, 0.98, -1.16);
  cabinGroup.add(railFront);
  // Left & right side rails
  const railSideGeo = new THREE.BoxGeometry(0.055, 0.055, 2.08);
  const railLeft = new THREE.Mesh(railSideGeo, brushedSteelMat);
  railLeft.position.set(-1.15, 0.98, -0.14);
  cabinGroup.add(railLeft);
  const railRight = new THREE.Mesh(railSideGeo, brushedSteelMat);
  railRight.position.set(1.15, 0.98, -0.14);
  cabinGroup.add(railRight);

  // Vertical stainless handrail stanchion posts
  const postGeo = new THREE.BoxGeometry(0.042, 0.98, 0.042);
  for (const [px, pz] of [[-0.64, -1.16], [0.64, -1.16], [-1.15, -1.16], [1.15, -1.16], [-1.15, 0.2], [1.15, 0.2]]) {
    const p = new THREE.Mesh(postGeo, brushedSteelMat);
    p.position.set(px, 0.49, pz);
    cabinGroup.add(p);
  }
  // Mid-height slender stainless glass clamp rail
  const midBar = new THREE.Mesh(new THREE.BoxGeometry(2.30, 0.025, 0.028), brushedSteelMat);
  midBar.position.set(0, 0.14, -1.16);
  cabinGroup.add(midBar);

  // 3e. Right-Hand Stainless Elevator Control Column (Live LED Display + Glowing Buttons!)
  const columnGroup = new THREE.Group();
  columnGroup.position.set(1.18, 0, -0.10);
  cabinGroup.add(columnGroup);

  const panelPlate = new THREE.Mesh(new THREE.BoxGeometry(0.05, 1.56, 0.44), brushedSteelMat);
  panelPlate.position.set(0.02, 1.24, 0.04);
  columnGroup.add(panelPlate);

  // Live-updating backlit LED floor/altitude screen
  const ledDisplay = createElevatorLedDisplay();
  ledDisplay.update(elevator.altitude * MAX_ALTITUDE_M, 1, currentTodKey);
  const screenBezel = new THREE.Mesh(new THREE.BoxGeometry(0.055, 0.22, 0.34), darkFrameMat);
  screenBezel.position.set(-0.004, 1.32, 0.02);
  columnGroup.add(screenBezel);

  const screenGeo = new THREE.PlaneGeometry(0.30, 0.17);
  screenGeo.rotateY(-Math.PI / 2);
  const screenMat = new THREE.MeshBasicMaterial({ map: ledDisplay.texture });
  const screenMesh = new THREE.Mesh(screenGeo, screenMat);
  screenMesh.position.set(-0.034, 1.32, 0.02);
  columnGroup.add(screenMesh);

  // Subtle metallic inspection plaque above the LED screen (matches Image #2!)
  const plaqueGeo = new THREE.PlaneGeometry(0.24, 0.28);
  plaqueGeo.rotateY(-Math.PI / 2);
  const plaqueMat = new THREE.MeshStandardMaterial({
    color: "#c8ced8",
    metalness: 0.72,
    roughness: 0.38,
  });
  const plaque = new THREE.Mesh(plaqueGeo, plaqueMat);
  plaque.position.set(-0.012, 1.78, 0.02);
  columnGroup.add(plaque);

  // Illuminated circular elevator floor buttons (`L1`..`L4` + control buttons)
  const buttonGeo = new THREE.CylinderGeometry(0.022, 0.022, 0.018, 16);
  buttonGeo.rotateZ(Math.PI / 2);
  const floorButtonMats = [];
  for (let i = 0; i < 6; i++) {
    const col = i % 2;
    const row = Math.floor(i / 2);
    const mat = new THREE.MeshStandardMaterial({
      color: "#d4dae4",
      metalness: 0.85,
      roughness: 0.22,
      emissive: new THREE.Color("#2b66d8"),
      emissiveIntensity: i < 4 ? 0.35 : 0.15,
    });
    floorButtonMats.push(mat);
    const btn = new THREE.Mesh(buttonGeo, mat);
    btn.position.set(-0.016, 0.74 + row * 0.09, -0.06 + col * 0.11);
    columnGroup.add(btn);
  }

  // Interior architectural LED accent light bars (top recess + floor toe-kick — magical at twilight!)
  const ledStripMat = new THREE.MeshBasicMaterial({ color: curPreset.cabinLedColor.clone() });
  const topLedStrip = new THREE.Mesh(new THREE.BoxGeometry(2.38, 0.024, 0.03), ledStripMat);
  topLedStrip.position.set(0, 2.38, -1.19);
  cabinGroup.add(topLedStrip);
  const floorLedStrip = new THREE.Mesh(new THREE.BoxGeometry(2.34, 0.02, 0.025), ledStripMat);
  floorLedStrip.position.set(0, 0.02, -1.16);
  cabinGroup.add(floorLedStrip);

  // 3f. 3-Sided Panoramic Observation Glass Panels (Front + Left + Right)
  const glassMat = new THREE.ShaderMaterial({
    vertexShader: GLASS_VERT,
    fragmentShader: GLASS_FRAG,
    transparent: true,
    depthWrite: false,
    side: THREE.DoubleSide,
    uniforms: {
      uAltitude: { value: elevator.altitude },
      uTime: { value: 0 },
      uSkyHorizon: { value: curPreset.skyHorizon.clone() },
      uSunColor: { value: curPreset.sunColor.clone() },
      uCabinLedColor: { value: curPreset.cabinLedColor.clone() },
      uLedBoost: { value: curPreset.cabinLedBoost },
    },
  });
  const frontGlass = new THREE.Mesh(new THREE.PlaneGeometry(2.42, 2.40), glassMat);
  frontGlass.position.set(0, 1.20, -1.22);
  cabinGroup.add(frontGlass);

  const sideGlassGeo = new THREE.PlaneGeometry(1.54, 2.40);
  const leftGlass = new THREE.Mesh(sideGlassGeo, glassMat);
  leftGlass.rotation.y = Math.PI / 2;
  leftGlass.position.set(-1.24, 1.20, -0.45);
  cabinGroup.add(leftGlass);

  const rightGlass = new THREE.Mesh(sideGlassGeo, glassMat);
  rightGlass.rotation.y = -Math.PI / 2;
  rightGlass.position.set(1.24, 1.20, -0.45);
  cabinGroup.add(rightGlass);

  // ==========================================================================
  // 4. Scene Lighting (Dynamic Elevation-Coupled Sunlight + Cabin Fill)
  // ==========================================================================
  const hemiLight = new THREE.HemisphereLight(curPreset.ambientSky, curPreset.ambientGround, 0.95);
  scene.add(hemiLight);
  const sunLight = new THREE.DirectionalLight(curPreset.sunColor, curPreset.keyIntensity);
  sunLight.position.copy(curPreset.sunDir).multiplyScalar(80);
  scene.add(sunLight);
  const cabinPointLight = new THREE.PointLight(curPreset.cabinLedColor, 1.1, 6.0, 1.5);
  cabinPointLight.position.set(0, 2.15, 0.0);
  cabinGroup.add(cabinPointLight);

  // ==========================================================================
  // Controls API & Update Loop (Zero Per-Frame Heap Allocations)
  // ==========================================================================
  function setTimeOfDay(todKey) {
    currentTodKey = todKey;
    targetPreset = TOD_PRESETS[todKey] || TOD_PRESETS.noon;
  }

  function setStyleBalance(val) {
    styleBalance = val;
    skyMat.uniforms.uStyleBalance.value = val;
    for (let i = 0; i < stoneMats.length; i++) {
      stoneMats[i].uniforms.uStyleBalance.value = val;
    }
  }

  function setElevatorMode(mode) {
    elevator.mode = mode;
    if (mode === "up") elevator.autoDir = 1;
    if (mode === "down") elevator.autoDir = -1;
    elevator.pauseTimer = 0;
  }

  function setElevatorAltitude(normAlt) {
    const clamped = clamp(normAlt, 0, 1);
    elevator.velocity = (clamped - elevator.altitude) * 4.0;
    elevator.altitude = clamped;
    elevator.mode = "paused";
  }

  function getElevatorState() {
    const meters = elevator.altitude * MAX_ALTITUDE_M;
    const floor = getFloorInfo(meters);
    return {
      altitudeNorm: elevator.altitude,
      altitudeMeters: meters,
      floorCode: floor.code,
      floorName: floor.name,
      direction: elevator.velocity,
      mode: elevator.mode,
    };
  }

  function stepElevatorPhysics(dt) {
    const maxSpeed = 0.058; // ~17s full 24m scenic climb
    let targetVel = 0;

    if (elevator.mode === "auto") {
      if (elevator.pauseTimer > 0) {
        elevator.pauseTimer -= dt;
        targetVel = 0;
      } else {
        // Smooth S-curve ease near the top & bottom endpoints
        const edgeDist = elevator.autoDir > 0 ? 1.0 - elevator.altitude : elevator.altitude;
        const startDist = elevator.autoDir > 0 ? elevator.altitude : 1.0 - elevator.altitude;
        const slowFactor = clamp(Math.min(edgeDist, startDist + 0.08) / 0.14, 0.16, 1.0);
        targetVel = elevator.autoDir * maxSpeed * slowFactor;
        if (edgeDist <= 0.002) {
          elevator.altitude = elevator.autoDir > 0 ? 1.0 : 0.0;
          elevator.autoDir *= -1;
          elevator.pauseTimer = elevator.autoDir < 0 ? 2.8 : 1.8; // linger longer at L4 ATTICO summit!
          targetVel = 0;
        }
      }
    } else if (elevator.mode === "up") {
      const rem = 1.0 - elevator.altitude;
      targetVel = rem > 0.002 ? maxSpeed * clamp(rem / 0.12, 0.18, 1.0) : 0;
      if (rem <= 0.002) elevator.altitude = 1.0;
    } else if (elevator.mode === "down") {
      const rem = elevator.altitude;
      targetVel = rem > 0.002 ? -maxSpeed * clamp(rem / 0.12, 0.18, 1.0) : 0;
      if (rem <= 0.002) elevator.altitude = 0.0;
    }

    // Smooth velocity acceleration & physical cabin spring micro-sway on start/stop
    const accel = (targetVel - elevator.velocity) * Math.min(1, dt * 3.8);
    elevator.velocity += accel;
    elevator.altitude = clamp(elevator.altitude + elevator.velocity * dt, 0, 1);

    const jerk = (elevator.velocity - elevator.prevVel) / Math.max(dt, 0.001);
    elevator.prevVel = elevator.velocity;
    // Spring-damper physical cabin bounce
    elevator.swayVel += (-jerk * 0.018 - elevator.sway * 28.0 - elevator.swayVel * 5.2) * dt;
    elevator.sway = clamp(elevator.sway + elevator.swayVel * dt, -0.045, 0.045);
  }

  function update(dt, elapsed, camera, inputState) {
    stepElevatorPhysics(dt);

    const lerpRate = Math.min(1, dt * 4.5);
    lerpPreset(curPreset, targetPreset, lerpRate);

    const altNorm = elevator.altitude;
    const altMeters = altNorm * MAX_ALTITUDE_M;
    const openness = smoothstep(0.08, 0.56, altNorm);

    // Move panoramic glass cabin vertically + subtle physical startup/arrival sway
    const cabinY = 0.65 + altMeters + elevator.sway;
    cabinGroup.position.set(0, cabinY, 0);

    // Update sky uniforms
    skyMat.uniforms.uTime.value = elapsed;
    skyMat.uniforms.uSunDir.value.copy(curPreset.sunDir);
    skyMat.uniforms.uSkyZenith.value.copy(curPreset.skyZenith);
    skyMat.uniforms.uSkyMid.value.copy(curPreset.skyMid);
    skyMat.uniforms.uSkyHorizon.value.copy(curPreset.skyHorizon);
    skyMat.uniforms.uCloudLit.value.copy(curPreset.cloudLit);
    skyMat.uniforms.uCloudShadow.value.copy(curPreset.cloudShadow);
    skyMat.uniforms.uCloudRim.value.copy(curPreset.cloudRim);
    skyMat.uniforms.uStarStrength.value = curPreset.starStrength;

    // Update stone uniforms on both regular & instanced materials
    for (let i = 0; i < stoneMats.length; i++) {
      const su = stoneMats[i].uniforms;
      su.uSunDir.value.copy(curPreset.sunDir);
      su.uSunColor.value.copy(curPreset.sunColor);
      su.uTravertineLit.value.copy(curPreset.travertineLit);
      su.uTravertineShadow.value.copy(curPreset.travertineShadow);
      su.uBrickLit.value.copy(curPreset.brickLit);
      su.uHazeColor.value.copy(curPreset.hazeColor);
    }

    // Update rippling chrome ceiling & glass sheen uniforms
    ceilingMat.uniforms.uTime.value = elapsed;
    ceilingMat.uniforms.uAltitude.value = altNorm;
    ceilingMat.uniforms.uSkyZenith.value.copy(curPreset.skyZenith);
    ceilingMat.uniforms.uSkyHorizon.value.copy(curPreset.skyHorizon);
    ceilingMat.uniforms.uSunColor.value.copy(curPreset.sunColor);
    ceilingMat.uniforms.uTravertineLit.value.copy(curPreset.travertineLit);
    ceilingMat.uniforms.uCabinLedColor.value.copy(curPreset.cabinLedColor);
    ceilingMat.uniforms.uLedBoost.value = curPreset.cabinLedBoost;

    glassMat.uniforms.uAltitude.value = altNorm;
    glassMat.uniforms.uTime.value = elapsed;
    glassMat.uniforms.uSkyHorizon.value.copy(curPreset.skyHorizon);
    glassMat.uniforms.uSunColor.value.copy(curPreset.sunColor);
    glassMat.uniforms.uCabinLedColor.value.copy(curPreset.cabinLedColor);
    glassMat.uniforms.uLedBoost.value = curPreset.cabinLedBoost;

    // Update live LED floor/altitude screen & active floor button glow
    ledDisplay.update(altMeters, elevator.velocity, currentTodKey);
    const activeFloorIdx = getFloorInfo(altMeters).index;
    for (let i = 0; i < 4; i++) {
      const m = floorButtonMats[i];
      m.emissive.copy(curPreset.cabinLedColor);
      m.emissiveIntensity = i === activeFloorIdx ? 1.8 * curPreset.cabinLedBoost : 0.14;
    }
    ledStripMat.color.copy(curPreset.cabinLedColor).multiplyScalar(0.8 + 0.8 * curPreset.cabinLedBoost);

    // Update volumetric sun god-rays & dust motes (bloom stronger as cabin emerges!)
    godRayMat.uniforms.uColor.value.copy(curPreset.godRayColor);
    godRayMat.uniforms.uTime.value = elapsed;
    godRayMat.uniforms.uIntensity.value = (0.06 + 0.18 * openness) * (0.5 + 0.5 * styleBalance);

    dustMat.uniforms.uTime.value = elapsed;
    dustMat.uniforms.uColor.value.copy(curPreset.sunFlareColor);
    dustMat.uniforms.uIntensity.value = 0.35 + 0.35 * openness;

    // Animate tiny strolling visitors in the amphitheater below
    for (let i = 0; i < visitorCount; i++) {
      const v = visitorData[i];
      dummy.position.set(
        v.baseX + Math.sin(elapsed * v.speed + v.phase) * v.ampX,
        v.y,
        v.baseZ + Math.cos(elapsed * v.speed * 0.8 + v.phase) * v.ampZ
      );
      dummy.rotation.set(0, 0, 0);
      dummy.scale.set(1, 1, 1);
      dummy.updateMatrix();
      visitorInst.setMatrixAt(i, dummy.matrix);
    }
    visitorInst.instanceMatrix.needsUpdate = true;

    // Dynamic elevation-coupled lighting (cooler shaded shaft -> radiant sunlit amphitheater!)
    hemiLight.color.copy(curPreset.ambientSky);
    hemiLight.groundColor.copy(curPreset.ambientGround);
    hemiLight.intensity = 0.62 + 0.48 * openness;
    sunLight.color.copy(curPreset.sunColor);
    sunLight.intensity = curPreset.keyIntensity * (0.48 + 0.52 * openness);
    sunLight.position.copy(curPreset.sunDir).multiplyScalar(80);
    cabinPointLight.color.copy(curPreset.cabinLedColor);
    cabinPointLight.intensity = (1.15 - 0.45 * openness) * curPreset.cabinLedBoost;

    // Camera rides inside the panoramic glass cabin with subtle parallax & look-around
    const yaw = inputState.yaw;
    const pitch = inputState.pitch;
    camera.fov = inputState.isSlotMode ? 60 : 58;
    const camX = yaw * 0.28;
    const camY = cabinY + 1.54 + pitch * 0.18;
    const camZ = 0.72 - Math.abs(yaw) * 0.06;
    camera.position.set(camX, camY, camZ);
    // Look slightly downward through the front glass & handrail across the Colosseum bowl
    const lookDownBias = -0.34 - openness * 0.14;
    camera.lookAt(
      yaw * 2.8,
      cabinY + 1.54 + lookDownBias + pitch * 1.45,
      -4.0
    );
  }

  const postParams = {
    sunDirection: curPreset.sunDir,
    sunFlareColor: curPreset.sunFlareColor,
    shadowTint: curPreset.shadowTint,
    highlightTint: curPreset.highlightTint,
    sunFlareStrength: curPreset.sunFlareStrength,
    exposure: curPreset.exposure,
    bloomThreshold: 0.74,
    vignette: 0.24,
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
    const openness = smoothstep(0.08, 0.58, elevator.altitude);
    postParams.sunFlareStrength = curPreset.sunFlareStrength * (0.28 + 0.72 * openness);
    postParams.exposure = curPreset.exposure * (0.94 + 0.08 * openness);
    return postParams;
  }

  function getAvatarLighting() {
    const openness = smoothstep(0.08, 0.58, elevator.altitude);
    avatarLighting.keyIntensity = curPreset.keyIntensity * (0.55 + 0.45 * openness);
    avatarLighting.bounceIntensity = curPreset.bounceIntensity * (0.65 + 0.35 * openness);
    avatarLighting.rimIntensity = curPreset.rimIntensity * (0.6 + 0.4 * openness);
    return avatarLighting;
  }

  function dispose() {
    envRT.dispose();
    brushedTex.dispose();
    ledDisplay.texture.dispose();
    skyGeo.dispose();
    skyMat.dispose();
    stoneMat.dispose();
    stoneInstMat.dispose();
    leftCliffGeo.dispose();
    rightCliffGeo.dispose();
    lowerParapetGeo.dispose();
    blockGeo.dispose();
    pitFloorGeo.dispose();
    grateGeo.dispose();
    grateMat.dispose();
    railGeo.dispose();
    bracketGeo.dispose();
    arenaFloorGeo.dispose();
    stageDeckGeo.dispose();
    stageDeckMat.dispose();
    trunkGeo.dispose();
    canopyGeo.dispose();
    trunkMat.dispose();
    canopyMat.dispose();
    visitorGeo.dispose();
    visitorMat.dispose();
    rayGeo.dispose();
    godRayMat.dispose();
    dustGeo.dispose();
    dustMat.dispose();
    ceilingGeo.dispose();
    ceilingMat.dispose();
    glassMat.dispose();
    brushedSteelMat.dispose();
    darkFrameMat.dispose();
    darkTintedGlassMat.dispose();
    cabinFloorMat.dispose();
  }

  return {
    id: "colosseum",
    scene,
    setTimeOfDay,
    setStyleBalance,
    setElevatorMode,
    setElevatorAltitude,
    getElevatorState,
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
    travertineLit: p.travertineLit.clone(),
    travertineShadow: p.travertineShadow.clone(),
    brickLit: p.brickLit.clone(),
    ambientSky: p.ambientSky.clone(),
    ambientGround: p.ambientGround.clone(),
    hazeColor: p.hazeColor.clone(),
    godRayColor: p.godRayColor.clone(),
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
    cabinLedColor: p.cabinLedColor.clone(),
    cabinLedBoost: p.cabinLedBoost,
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
  cur.travertineLit.lerp(dst.travertineLit, t);
  cur.travertineShadow.lerp(dst.travertineShadow, t);
  cur.brickLit.lerp(dst.brickLit, t);
  cur.ambientSky.lerp(dst.ambientSky, t);
  cur.ambientGround.lerp(dst.ambientGround, t);
  cur.hazeColor.lerp(dst.hazeColor, t);
  cur.godRayColor.lerp(dst.godRayColor, t);
  cur.sunFlareColor.lerp(dst.sunFlareColor, t);
  cur.shadowTint.lerp(dst.shadowTint, t);
  cur.highlightTint.lerp(dst.highlightTint, t);
  cur.bounceColor.lerp(dst.bounceColor, t);
  cur.rimColor.lerp(dst.rimColor, t);
  cur.cabinLedColor.lerp(dst.cabinLedColor, t);
  cur.sunFlareStrength += (dst.sunFlareStrength - cur.sunFlareStrength) * t;
  cur.exposure += (dst.exposure - cur.exposure) * t;
  cur.starStrength += (dst.starStrength - cur.starStrength) * t;
  cur.keyIntensity += (dst.keyIntensity - cur.keyIntensity) * t;
  cur.bounceIntensity += (dst.bounceIntensity - cur.bounceIntensity) * t;
  cur.rimIntensity += (dst.rimIntensity - cur.rimIntensity) * t;
  cur.cabinLedBoost += (dst.cabinLedBoost - cur.cabinLedBoost) * t;
}
