import {AIR_LOOKUP} from './sky-shaders-air.ts';
// Ground-agnostic Sky & Cloud Base GLSL contract and internal bake shaders.
// Generalized from ocean-terrace-v3-layered/clouds.js: removes terrace/sea coupling,
// exposes unified environment uniforms (uSunDir, uWindVec, uGroundFog, uSkyTint, uHaze,
// uStyleWeights), and adds 0ms uniform-driven style grading (realistic / dramatic / painterly).

export const CLOUD_TEX_WIDTH = 2048;
export const CLOUD_TEX_HEIGHT = 512;
export const SHADOW_TEX_SIZE = 256;
export const SHADOW_EXTENT_M = 4000;
export const LAYER_COUNT = 4;
export const MAX_HEROES = 8;
export const MAX_LOBES = 64;
export const NOISE_SIZE = 64;

const DEG = Math.PI / 180;

export interface SkyLayer { name: string; w: number; h: number; periodDeg: number; el: [number, number]; sweep: number; phaseGain: number; texelRad: number; period: number }

/** Atlases span the half turn ahead and mirror behind it: the join is seamless and nothing in
 *  front spends texels on the far side. Rows are warped toward the horizon, see cloudLayerSample. */
export const LAYERS = [
  { name: 'cirrus', w: 1024, h: 256, periodDeg: 180, el: [0.0, Math.PI / 2], sweep: 0.14, phaseGain: 0.45, texelRad: 0.0031 },
  { name: 'hero', w: 2048, h: 512, periodDeg: 180, el: [-0.035, 1.14], sweep: 0.32, phaseGain: 1.0, texelRad: 0.0015 },
  { name: 'bank', w: 2048, h: 512, periodDeg: 180, el: [-0.03, 0.82], sweep: 0.72, phaseGain: 1.0, texelRad: 0.0015 },
  { name: 'near', w: 2048, h: 512, periodDeg: 180, el: [-0.03, Math.PI / 2], sweep: 1.22, phaseGain: 0.5, texelRad: 0.0015 },
] as SkyLayer[];
for (const L of LAYERS) L.period = L.periodDeg * DEG;

const glf = (x: number): string => {
  const v = Number(x);
  return Number.isInteger(v) ? v.toFixed(1) : String(Number(v.toFixed(7)));
};
const vec4Of = (pick: (layer: SkyLayer) => number): string => `vec4(${LAYERS.map(pick).map(glf).join(', ')})`;

// ---------------------------------------------------------------------------
// Public Ground-Agnostic GLSL Environment Contract
// ---------------------------------------------------------------------------
export const SKY_BASE_GLSL = `
// ---- sky-base.js: ground-agnostic layered cloud sky, shadows, haze & style grade ----
precision highp float;
precision highp sampler2D;

uniform sampler2D uCloudLayer0;   // far cirrus: strand fields, not colour, see cirrusVeil
uniform sampler2D uCloudLayer1;   // hero cloud formations
uniform sampler2D uCloudLayer2;   // sky view and aerial perspective atlas
uniform sampler2D uCloudLayer3;   // unified volumetric clouds
uniform sampler2D uCloudShadowMap;
uniform sampler2D uCloudPrev0;
uniform sampler2D uCloudPrev1;
uniform sampler2D uCloudPrev3;
uniform sampler2D uCloudShadowPrev;
uniform vec4 uCloudFade;

uniform vec4 uLayerShift;         // per-layer u offset (frame-rate UV sweep)
uniform vec4 uLayerPeriod;        // per-layer azimuth span of the atlas, mirrored past its edges
uniform vec3 uMoonDir;
uniform vec3 uMoonColor;
uniform vec3 uSunDir;             // normalized sun direction (+Y up, -Z forward)
uniform vec4 uWindVec;            // xy: world XZ wind velocity (m/s), z: speed (m/s), w: sim time (s)
uniform vec4 uGroundFog;          // rgb: linear fog/haze color, w: base aerial density
uniform vec4 uSkyTint;            // rgb: sky ambient tint, w: exposure
uniform float uHaze;              // atmospheric haze multiplier (0.2..2.2, default 1.0)
uniform vec3 uStyleWeights;       // x: realistic, y: dramatic, z: painterly (sum = 1)
uniform float uCloudsEnabled;     // 1.0 active, 0.0 hidden
uniform float uCloudDeckEnabled;  // 1.0 ground low-cloud deck active, 0.0 cirrus-only above-cloud-sea

uniform vec3 uCloudZenith;
uniform vec3 uCloudMid;
uniform vec3 uCloudHorizon;
uniform vec3 uCloudHaze;
uniform vec3 uCloudSunColor;
uniform vec3 uCloudAmbTop;
uniform vec3 uCloudAmbBottom;
uniform vec3 uCloudBounce;
uniform vec3 uCloudSunGlow;
uniform vec4 uCloudLook;          // silver lining, sun shafts, horizon mist, sun disk
uniform vec4 uWeatherEnv;         // x: wetness, y: snowCover, z: rainIntensity, w: lightning
uniform vec4 uAtmosphereExt;      // x: fogBoost, y: overcast, z: nightFactor, w: precipType (0 dry, 1 rain, 2 snow)
uniform vec4 uSeasonTint;         // rgb: seasonal meadow tint, w: seasonId (0 spring, 1 summer, 2 autumn, 3 winter)
uniform vec4 uCloudMacro;         // x: coverage (0..1), y: archetype deckBoost (0..1), z: seedPhaseX, w: seedPhaseZ

const vec4 CLOUD_LAYER_EL0 = ${vec4Of(L => L.el[0])};
const vec4 CLOUD_LAYER_EL1 = ${vec4Of(L => L.el[1])};
const vec4 CLOUD_LAYER_PHASE = ${vec4Of(L => L.phaseGain)};
const vec3 SKY_LUMA = vec3(0.2126, 0.7152, 0.0722);

uniform vec4 uPreviousShift;
uniform vec4 uEncodedBanks; // cirrus, hero, sky view, near
uniform float uPixelAngle;        // radians one backing pixel spans, about the same for every camera
uniform vec4 uShadowRotation[4]; // cos, sin, projected offset in UV
uniform float uShadowScale;
${AIR_LOOKUP}

float skyHash(vec3 p) {
  p = fract(p*vec3(0.1031,0.11369,0.13787));
  p += dot(p,p.yzx+19.19);
  return fract((p.x+p.y)*p.z);
}
float starDust(vec3 v) {
  vec3 cell = floor(v);
  vec3 f = fract(v);
  f = f*f*(3.0-2.0*f);
  vec2 s = vec2(0.0);
  for (int i=0; i<2; ++i) {
    vec3 p = cell+vec3(0,0,i);
    s[i] = mix(mix(skyHash(p),skyHash(p+vec3(1,0,0)),f.x),
               mix(skyHash(p+vec3(0,1,0)),skyHash(p+vec3(1,1,0)),f.x),f.y);
  }
  return mix(s.x,s.y,f.z);
}

vec3 nightSky(vec3 d) {
  // Integer longitude period so the star field also closes at the rear.
  vec2 grid = vec2(atan(d.x,-d.z)*96.766205 + 304.0,asin(clamp(d.y,0.0,1.0))*97.0);
  vec2 cell = floor(grid);
  cell.x = mod(cell.x,608.0);
  float h = skyHash(vec3(cell,0));
  vec3 stars = vec3(0.0);
  if (h > 0.924) {
    vec2 jitter = vec2(skyHash(vec3(cell,1)),skyHash(vec3(cell,2)));
    vec2 q = fract(grid)-0.15-0.7*jitter;
    float r2 = dot(q,q);
    float power = pow((h-0.924)/0.076,4.0);
    stars = mix(vec3(0.69,0.84,1.0),vec3(1.0,0.85,0.68),jitter.x)
      * (0.025+power) * (exp(-460.0*r2)+0.035*exp(-62.0*r2));
  }
  float dust = 0.53*starDust(d*9.0)+0.31*starDust(d*29.0)+0.16*starDust(d*101.0);
  float b = dot(d,normalize(vec3(0.72,0.64,0.23)))+0.10*(dust-0.5);
  float band = exp(-45.0*b*b)*(0.3+dust*dust)-0.20*exp(-540.0*b*b);
  return (stars+vec3(0.012,0.015,0.026)*band)*smoothstep(0.04,0.29,d.y);
}

vec3 cloudSkyGradient(vec3 d, float mu) {
  vec3 L = skyRadiance(uCloudLayer2,d,uSunDir,uEncodedBanks.z);
  float night = smoothstep(0.08,1.0,uAtmosphereExt.z);
  float clear = (1.0-uAtmosphereExt.y)*exp(-2.4*uAtmosphereExt.x);
  float disk = 1.0-smoothstep(0.0039,0.0055,length(d-uSunDir));
  L += directLight(uCloudLayer2,0.0)*clear*(1.0-night)
     * (disk*uCloudLook.w+0.45*exp(1800.0*(mu-1.0)));
  if (uAtmosphereExt.z > 0.05 && d.y > 0.0) {
    float moonAng = length(d-uMoonDir);
    float disc = 1.0-smoothstep(0.0058,0.0074,moonAng);
    L += uMoonColor*clear*(disc*6.0+0.25*exp(-155.0*moonAng*moonAng));
    if (night > 0.05) L += nightSky(d)*night*clear;
  }
  return L;
}

vec4 decodeCloud(vec4 s, int i) {
  if (uEncodedBanks[i] > 0.5) s.rgb = 16.0*s.rgb*s.rgb;
  return s;
}
vec4 strandHash(vec2 c) {
  vec4 x = vec4(c.x,c.x+1.0,c.x,c.x+1.0), y = vec4(c.y,c.y,c.y+1.0,c.y+1.0);
  vec4 a = fract(x*0.1031), b = fract(y*0.1030), e = fract(x*0.0973);
  vec4 s = a*(b+33.33)+b*(e+33.33)+e*(a+33.33);
  return fract((a+b+2.0*s)*(e+s));
}
// Cirrus strands at display resolution. Every octave is stretched along the one baked strand
// coordinate, so they cannot cross, and each fades to its mean before a pixel can alias it.
float cirrusVeil(vec4 s) {
  float thick = 1.0-s.a;
  if (thick < 0.03) return 0.0;
  if (uEncodedBanks.x > 0.5) s.rgb = vec3(s.r*8.0-4.0,s.g-0.5,s.b*16.0);
  // Eight-bit coordinates only carry the broader strands.
  float blur = s.b*uPixelAngle+0.004*uEncodedBanks.x;
  float n = 0.0, freq = 13.0;
  for (int k=0; k<4; ++k) {
    float keep = 1.0-smoothstep(0.20,0.50,blur*freq);
    if (keep <= 0.0) break;
    vec2 p = vec2(s.r*freq*0.075+0.31*s.g*freq+17.0*float(k),s.g*freq);
    vec2 c = floor(p), f = p-c;
    f = f*f*(3.0-2.0*f);
    vec4 h = strandHash(c);
    n += keep*(mix(mix(h.x,h.y,f.x),mix(h.z,h.w,f.x),f.y)-0.5);
    freq *= 2.6;
  }
  // Thinning ice loses its weaker strands first, which draws every end out into fine tips.
  float floorN = 0.24+0.36*(1.0-thick);
  return thick*smoothstep(floorN,floorN+0.36,0.5+0.25*n);
}
vec4 cirrusLayer(vec2 uv) {
  float f = uCloudFade.x;
  float a = cirrusVeil(textureLod(uCloudLayer0,uv+vec2(uLayerShift.x,0.0),0.0));
  if (f < 1.0) a = mix(cirrusVeil(textureLod(uCloudPrev0,uv+vec2(uPreviousShift.x,0.0),0.0)),a,f);
  if (a <= 0.0) return vec4(0,0,0,1);
  float az = (uv.x-0.5)*uLayerPeriod.x, el = uv.y/(2.0-uv.y)*CLOUD_LAYER_EL1.x;
  float mu = max(0.0,dot(vec3(sin(az)*cos(el),sin(el),-cos(az)*cos(el)),uSunDir));
  // Thin ice adds light to the sky behind it and hides little of it, so it never turns muddy.
  vec3 sun = directLight(uCloudLayer2,10.0);
  sun = mix(sun,vec3(dot(sun,vec3(0.30,0.55,0.15))),0.12);
  return vec4(sun*(a*(0.62+0.55*mu*mu*mu*mu)),1.0-0.30*a);
}
// Both UVs are measured relative to the same canonical ray. Decode
// before mixing so even the byte fallback crossfades in linear light.
vec4 cloudLayerFetch(int i, vec2 uv) {
  if (i == 2) return vec4(0,0,0,1);
  if (i == 0) return cirrusLayer(uv);
  float f = i == 1 ? uCloudFade.y : uCloudFade.z;
  vec2 b = uv + vec2(uLayerShift[i],0.0);
  vec4 current = i == 1 ? textureLod(uCloudLayer1,b,0.0) : textureLod(uCloudLayer3,b,0.0);
  current = decodeCloud(current,i);
  if (f >= 1.0) return current;
  vec2 a = uv + vec2(uPreviousShift[i],0.0);
  vec4 previous = i == 1 ? textureLod(uCloudPrev1,a,0.0) : textureLod(uCloudPrev3,a,0.0);
  previous = decodeCloud(previous,i);
  return mix(previous, current, f);
}
vec4 cloudLayerSample(int i, float az, float el) {
  float v = (el-CLOUD_LAYER_EL0[i])/(CLOUD_LAYER_EL1[i]-CLOUD_LAYER_EL0[i]);
  if (v <= 0.0 || v > 1.0) return vec4(0,0,0,1);
  // Inverse of the bake's row warp: twice the rows at the horizon, half at the top.
  return cloudLayerFetch(i,vec2(az/uLayerPeriod[i]+0.5,2.0*v/(1.0+v)));
}

// The public sample returns opacity. Internally A is transmittance.
vec4 sampleBakedSkyRGBA(vec3 dir) {
  vec3 d = dir*inversesqrt(max(dot(dir,dir),1e-12));
  bool clouds = uCloudsEnabled > 0.5 && d.y > 0.0;
  float el = 0.0, az = 0.0, T = 1.0;
  vec3 col = vec3(0.0);
  if (clouds) {
    el = asin(min(1.0,d.y));
    az = dot(d.xz,d.xz) < 1e-10 ? 0.0 : atan(d.x,-d.z);
    if (uCloudDeckEnabled > 0.5) {
      vec4 low = cloudLayerSample(3,az,el), hero = cloudLayerSample(1,az,el);
      col = low.rgb + low.a*hero.rgb;
      T = low.a*hero.a;
    }
  }
  // Nearest clouds first: behind a solid one neither the sky nor its cirrus is worth drawing.
  if (T > 0.0005) {
    vec3 far = cloudSkyGradient(d,clamp(dot(d,uSunDir),-1.0,1.0));
    float open = T;
    if (clouds) {
      vec4 ice = cloudLayerSample(0,az,el);
      far = ice.rgb + ice.a*far;
      T *= ice.a;
    }
    col += open*far;
  }
  col += vec3(0.49,0.63,0.96)*uWeatherEnv.w;
  float fog = uAtmosphereExt.x;
  col = mix(col,uGroundFog.rgb,clamp(fog*exp(-max(d.y,0.0)*(4.0-3.0*fog)),0.0,1.0));
  return vec4(col,1.0-T);
}

vec3 sampleBakedSky(vec3 dir) { return sampleBakedSkyRGBA(dir).rgb; }

vec2 shadowCoord(vec2 p, vec4 r) {
  return mat2(r.x,r.y,-r.y,r.x)*p + r.zw + 0.5;
}
float shadowBank(sampler2D tex, vec2 p, int i) {
  vec2 a = shadowCoord(p,uShadowRotation[i]);
  vec2 b = shadowCoord(p,uShadowRotation[i+1]);
  vec2 edge = max(abs(a-0.5),abs(b-0.5));
  float tr = textureLod(tex,a,0.0).r * textureLod(tex,b,0.0).g;
  return mix(tr,1.0,smoothstep(0.39,0.50,max(edge.x,edge.y)));
}
float sampleCloudShadow(vec2 worldXZ) {
  if (uCloudsEnabled < 0.5) return 1.0;
  vec2 p = worldXZ*uShadowScale;
  float tr = shadowBank(uCloudShadowMap,p,0);
  float f = uCloudFade.w;
  if (f < 1.0) tr = mix(shadowBank(uCloudShadowPrev,p,2),tr,f);
  // Dramatic mode deepens sweeping ground cloud shadows; overcast softens shadow contrast naturally.
  float floorVal = 0.58 * uStyleWeights.x + 0.38 * uStyleWeights.y + 0.61 * uStyleWeights.z;
  floorVal = mix(floorVal, 0.72, uAtmosphereExt.y * 0.85);
  float gamma = 1.05 * uStyleWeights.x + 1.45 * uStyleWeights.y + 0.90 * uStyleWeights.z;
  return mix(floorVal, 1.0, pow(tr, gamma));
}

// Unified Rayleigh/Mie aerial perspective & height-stratified valley mist for all ground modules.
vec3 applyAerialPerspective(vec3 col, vec3 worldPos, vec3 camPos) {
  vec3 toP = worldPos - camPos;
  float dist = length(toP);
  vec3 viewDir = toP / max(dist, 1e-4);
  float fogBoost = uAtmosphereExt.x;
  float baseDensity = uGroundFog.w * mix(uHaze, 1.0 + (uHaze - 1.0) * 0.45, uAtmosphereExt.y);
  // Exponential height falloff: thicker mist in valley basin, thinner on high alpine crests so peaks stay sculpted!
  float hAvg = max(0.5 * (camPos.y + worldPos.y), 0.0);
  float heightScale = exp(-hAvg * mix(0.00075, 0.0022, fogBoost));
  float opticalDepth = dist * baseDensity * (0.42 + 0.58 * heightScale);
  // Dense height-stratified valley fog bank: blankets lake & lower slopes while letting mountain peaks loom softly through mist.
  if (fogBoost > 0.01) {
    float denseFog = smoothstep(0.35, 0.95, fogBoost);
    float valleyBand = mix(0.18, 0.42, denseFog) + mix(0.82, 0.58, denseFog) * exp(-max(worldPos.y, 0.0) * mix(0.0052, 0.0030, denseFog));
    float rate = mix(0.00028, 0.00145, denseFog) * fogBoost;
    opticalDepth += max(dist - 16.0, 0.0) * rate * valleyBand;
  }
  float fog = 1.0 - exp(-opticalDepth);

  // Directional Mie in-scattering warms haze looking toward the sun, cools looking away.
  float mu = max(dot(viewDir, uSunDir), 0.0);
  vec3 fogCol = uGroundFog.rgb;
  fogCol = mix(fogCol, uCloudHorizon * 0.92, clamp(dist / 9000.0, 0.0, 0.55) * (1.0 - fogBoost * 0.75));
  fogCol += uCloudSunGlow * (0.14 * pow(mu, 5.0) * clamp(uHaze, 0.4, 1.8) * (1.0 - uAtmosphereExt.y * 0.78));
  fogCol += vec3(0.42, 0.52, 0.76) * (uWeatherEnv.w * 0.55);
  fogCol *= (1.0 - 0.12 * uStyleWeights.y + 0.08 * uStyleWeights.z);
  float maxFog = mix(0.86, 0.95, smoothstep(0.45, 0.95, fogBoost));
  return mix(col, fogCol, clamp(fog, 0.0, maxFog));
}

// 0ms uniform-driven style tone mapping & grading (linear HDR -> sRGB display).
// Soft highlight knee prevents sunset/bright cloud crests from clipping to flat #ffffff.
vec3 softKneeHDR(vec3 x) {
  float peak = max(max(x.r, x.g), x.b);
  if (peak <= 1.25) return x;
  float compressed = 1.25 + (peak - 1.25) / (1.0 + 0.26 * (peak - 1.25));
  return x * (compressed / peak);
}

vec3 skyGrade(vec3 hdr) {
  vec3 x = softKneeHDR(max(hdr * uSkyTint.w, vec3(0.0)));
  float realW = uStyleWeights.x;
  float dramW = uStyleWeights.y;
  float paintW = uStyleWeights.z;

  // ACES Filmic (Narkowicz fit) with subtle highlight roll-off preservation.
  vec3 aces = (x * (2.51 * x + 0.03)) / (x * (2.43 * x + 0.59) + 0.14);
  // Gently lift toe / preserve bright cream detail instead of hard clipping at 1.0.
  aces = aces / (1.0 + 0.06 * max(x - vec3(1.6), vec3(0.0)));

  // Hue-preserving luminous grade for painterly (clean warm cloud crowns, rich midtones).
  float l = dot(x, SKY_LUMA);
  float lm = (l * (2.51 * l + 0.03)) / (l * (2.43 * l + 0.59) + 0.14);
  vec3 hue = x * (lm / max(l, 1e-5));
  vec3 paintC = mix(hue, aces, smoothstep(0.45, 0.94, lm));
  float over = max(max(paintC.r, paintC.g), paintC.b) - 1.0;
  paintC += max(over, 0.0) * 0.24;

  // Dramatic: crisp cinema curve with controlled sunlit cloud highlights.
  vec3 dramX = x * 1.08;
  vec3 dramC = (dramX * (2.62 * dramX + 0.02)) / (dramX * (2.46 * dramX + 0.58) + 0.16);

  vec3 c = aces * realW + dramC * dramW + paintC * paintW;
  c = pow(clamp(c, 0.0, 0.992), vec3(1.0 / 2.2));

  // Style saturation & subtle micro-contrast polish in display space.
  float g = dot(c, SKY_LUMA);
  float sat = 1.03 * realW + 1.08 * dramW + 1.14 * paintW;
  c = mix(vec3(g), c, sat);
  vec3 sCurve = c * c * (3.0 - 2.0 * c);
  c = mix(c, sCurve, 0.14 * dramW);
  c = mix(c, c * vec3(1.025, 1.005, 0.965), 0.52 * paintW);

  float dither = fract(sin(dot(gl_FragCoord.xy, vec2(12.9898, 78.233))) * 43758.5453) - 0.5;
  return clamp(c + dither / 255.0, 0.0, 1.0);
}
// ---- end sky-base.js ----
`;

export const SNIPPET_UNIFORMS = [
  'uCloudLayer0', 'uCloudLayer1', 'uCloudLayer2', 'uCloudLayer3', 'uCloudShadowMap',
  'uCloudPrev0', 'uCloudPrev1', 'uCloudPrev3', 'uCloudShadowPrev', 'uCloudFade',
  'uLayerShift', 'uLayerPeriod', 'uSunDir', 'uMoonDir', 'uMoonColor', 'uWindVec', 'uGroundFog', 'uSkyTint', 'uHaze',
  'uStyleWeights', 'uCloudsEnabled', 'uCloudDeckEnabled',
  'uCloudZenith', 'uCloudMid', 'uCloudHorizon', 'uCloudHaze', 'uCloudSunColor',
  'uCloudAmbTop', 'uCloudAmbBottom', 'uCloudBounce', 'uCloudSunGlow', 'uCloudLook',
  'uShadowRotation', 'uShadowScale', 'uPreviousShift', 'uEncodedBanks', 'uPixelAngle', 'uWeatherEnv', 'uAtmosphereExt', 'uSeasonTint', 'uCloudMacro',
];

// ---------------------------------------------------------------------------
// Internal Bake & Backdrop Shaders
// ---------------------------------------------------------------------------

export const FULLSCREEN_VERTEX = `#version 300 es
precision highp float;
out vec2 vNdc;
void main() {
  vec2 p = vec2(float((gl_VertexID << 1) & 2), float(gl_VertexID & 2));
  vNdc = p * 2.0 - 1.0;
  gl_Position = vec4(vNdc, 0.0, 1.0);
}`;

// Sky backdrop rendered at far plane (z = 1.0) with depthFunc(LEQUAL) so occluded ground pixels skip shading.
export const SKY_BACKDROP_VERTEX = `#version 300 es
precision highp float;
out vec2 vNdc;
void main() {
  vec2 p = vec2(float((gl_VertexID << 1) & 2), float(gl_VertexID & 2));
  vNdc = p * 2.0 - 1.0;
  gl_Position = vec4(vNdc, 1.0, 1.0);
}`;

export const SKY_BACKDROP_FRAGMENT = `#version 300 es
precision highp float;
precision highp int;
precision highp sampler2D;
${SKY_BASE_GLSL}
in vec2 vNdc;
out vec4 oFrag;

uniform vec3 uCamForward;
uniform vec3 uCamRight;
uniform vec3 uCamUp;
uniform vec2 uCamTan; // tanHalfX, tanHalfY

void main() {
  vec3 dir = normalize(uCamForward + uCamRight * (vNdc.x * uCamTan.x) + uCamUp * (vNdc.y * uCamTan.y));
  vec3 hdr = sampleBakedSky(dir);
  oFrag = vec4(skyGrade(hdr), 1.0);
}`;

export const DEBUG_LAYER_FRAGMENT = `#version 300 es
precision highp float;
in vec2 vNdc;
out vec4 oFrag;
uniform sampler2D uDTex;
uniform int uDMode;          // 0 cloud layer, 1 shadow map
uniform float uDCursor;      // sweep cursor u in [0, 1)
uniform float uDActive;      // 1 when this layer is currently morph-baking
uniform float uDProgress;    // bake progress 0..1
uniform vec3 uDTint;         // layer accent
uniform vec2 uDSize;         // strip size in device pixels
uniform float uDTime;

void main() {
  vec2 uv = vNdc * 0.5 + 0.5;
  vec2 px = uv * uDSize;
  vec4 s = texture(uDTex, uv);
  vec3 c;
  if (uDMode == 0) {
    float a = 1.0 - clamp(s.a, 0.0, 1.0);
    vec3 bg = mix(vec3(0.05, 0.11, 0.22), vec3(0.18, 0.34, 0.58), uv.y);
    vec3 cloud = mix(vec3(0.72, 0.78, 0.88), vec3(0.98), smoothstep(0.2, 0.9, a));
    c = mix(bg, cloud, a);
    float dx = abs(px.x - fract(uDCursor) * uDSize.x);
    dx = min(dx, uDSize.x - dx);
    float pulse = 0.8 + 0.2 * sin(uDTime * 5.0);
    c = mix(c, uDTint, (1.0 - smoothstep(0.6, 1.6, dx)) * pulse);
    c += uDTint * exp(-dx * 0.35) * 0.35;
    if (uDActive > 0.5) {
      float bar = step(px.y, 3.0) * step(px.x, uDProgress * uDSize.x);
      c = mix(c, vec3(1.0, 0.86, 0.42), bar);
    }
  } else {
    vec3 tr = clamp(s.rgb, 0.0, 1.0);
    float prod = tr.r * tr.g * tr.b;
    c = mix(vec3(0.03, 0.05, 0.15), vec3(0.86, 0.94, 0.98), prod);
    c = mix(c, tr * vec3(0.95, 0.9, 1.0), 0.35);
  }
  float edgeD = min(min(px.x, px.y), min(uDSize.x - px.x, uDSize.y - px.y));
  vec3 frame = uDMode == 0 && uDActive > 0.5 ? vec3(1.0, 0.86, 0.42) : vec3(0.55, 0.60, 0.70);
  c = mix(c, frame, 1.0 - smoothstep(0.5, 1.5, edgeD));
  oFrag = vec4(c, 1.0);
}`;

// ---------------------------------------------------------------------------
// Instanced 3D Weather Precipitation Pass (1 DC when raining/snowing, 0 DC when dry)
// ---------------------------------------------------------------------------
export function precipitationVertex({ rainLength = 1, rainOpacity = 1, snowSize = 1 } = {}) {
  return `#version 300 es
precision highp float;

layout(location = 0) in vec2 aCorner; // (-1..1, -1..1) quad corners
layout(location = 1) in vec4 aDrop;   // xyz: base [0..1] box coords, w: seed (0..1)

uniform mat4 uViewProj;
uniform vec3 uCamPos;
uniform vec3 uCamRight;
uniform vec3 uCamUp;
uniform vec4 uWindVec;       // xy: wind m/s, z: speed, w: time
uniform vec4 uPrecipParams;  // x: type (1 rain, 2 snow), y: intensity (0..1), z: lightning (0..1), w: night (0..1)

out vec2 vUv;
out float vFade;
out float vSeed;
out float vType;

void main() {
  float pType = uPrecipParams.x;
  float intensity = uPrecipParams.y;
  float seed = aDrop.w;

  // Stochastic intensity culling so lighter rain/snow uses fewer visible particles seamlessly.
  if (pType < 0.5 || seed > max(intensity, 0.01)) {
    gl_Position = vec4(2.0, 2.0, 2.0, 1.0);
    vUv = vec2(0.0);
    vFade = 0.0;
    vSeed = seed;
    vType = 0.0;
    return;
  }

  float t = uWindVec.w;
  bool isSnow = pType > 1.5;

  // Camera-centered 3D seamless wrapping volume sized for dense cinematic rain sheets & swirling snowfall.
  vec3 box = isSnow ? vec3(30.0, 17.0, 30.0) : vec3(32.0, 19.0, 32.0);
  vec3 halfBox = box * 0.5;
  vec3 basePos = aDrop.xyz * box;

  vec3 vel;
  vec3 flutter = vec3(0.0);
  if (isSnow) {
    float fallSpd = 1.45 + 1.35 * fract(seed * 13.37);
    vec2 windDrift = uWindVec.xy * (0.28 + 0.22 * fract(seed * 7.91));
    vel = vec3(windDrift.x, -fallSpd, windDrift.y);
    flutter = vec3(
      sin(t * (1.2 + fract(seed * 5.1) * 0.9) + seed * 47.0) * 0.75,
      cos(t * 0.9 + seed * 31.0) * 0.18,
      cos(t * (1.1 + fract(seed * 8.3) * 0.8) + seed * 29.0) * 0.75
    );
  } else {
    float fallSpd = 16.5 + 9.5 * fract(seed * 11.73);
    vec2 windDrift = uWindVec.xy * (0.58 + 0.34 * fract(seed * 6.41));
    vel = vec3(windDrift.x, -fallSpd, windDrift.y);
  }

  vec3 pos = basePos + vel * t + flutter;
  vec3 rel = mod(pos - uCamPos + halfBox, box) - halfBox;
  vec3 worldCenter = uCamPos + rel;

  vec3 toCam = uCamPos - worldCenter;
  float dist = length(toCam);
  vec3 viewDir = toCam / max(dist, 1e-4);

  // Smooth fade near camera lens (< 1.4m) and near box boundary.
  float nearFade = smoothstep(1.3, 3.4, dist);
  float farFade = 1.0 - smoothstep(isSnow ? 10.5 : 11.5, isSnow ? 15.0 : 16.0, dist);
  float topFade = 1.0 - smoothstep(halfBox.y * 0.70, halfBox.y * 0.96, abs(rel.y));
  vFade = nearFade * farFade * topFade * clamp(0.55 + 0.45 * intensity, 0.0, 1.0);

  vec3 worldPos;
  if (isSnow) {
    float sz = (0.032 + 0.052 * fract(seed * 19.13)) * mix(0.85, 1.35, smoothstep(3.5, 14.0, dist));
    float ang = t * (0.6 + fract(seed * 3.7)) + seed * 6.28318;
    float ca = cos(ang), sa = sin(ang);
    vec2 rCorner = vec2(aCorner.x * ca - aCorner.y * sa, aCorner.x * sa + aCorner.y * ca);
    worldPos = worldCenter + (uCamRight * rCorner.x + uCamUp * rCorner.y) * sz * ${snowSize.toFixed(3)};
  } else {
    // Crisp fine wind-slanted velocity-aligned rain streak billboard.
    vec3 streakAxis = normalize(-vel);
    vec3 sideAxis = cross(streakAxis, viewDir);
    float sLen = length(sideAxis);
    sideAxis = sLen > 1e-4 ? sideAxis / sLen : uCamRight;
    float halfW = max(0.0072 + 0.0045 * fract(seed * 9.3), dist * 0.00105);
    float halfL = (0.30 + 0.34 * fract(seed * 17.1)) * (0.85 + 0.35 * intensity) * mix(0.85, 1.25, smoothstep(4.0, 15.0, dist));
    worldPos = worldCenter + sideAxis * (aCorner.x * halfW) + streakAxis * (aCorner.y * halfL * ${rainLength.toFixed(3)});
    vFade *= ${rainOpacity.toFixed(3)};
  }

  vUv = aCorner;
  vSeed = seed;
  vType = pType;
  gl_Position = uViewProj * vec4(worldPos, 1.0);
}`;
}
export const PRECIP_VERTEX = precipitationVertex();

export const PRECIP_FRAGMENT = `#version 300 es
precision highp float;

uniform vec3 uSkyTintRGB;
uniform vec3 uSunColor;
uniform vec4 uPrecipParams; // x: type, y: intensity, z: lightning, w: night

in vec2 vUv;
in float vFade;
in float vSeed;
in float vType;
out vec4 oFrag;

void main() {
  if (vFade <= 0.002) discard;

  if (vType > 1.5) {
    // Soft fluffy circular snowflake sprite.
    float r2 = dot(vUv, vUv);
    if (r2 > 1.0) discard;
    float soft = exp(-r2 * 4.2) * (1.0 - r2);
    float core = smoothstep(0.55, 0.0, sqrt(r2)) * 0.45;
    float alpha = clamp((soft + core) * vFade * (0.68 + 0.28 * fract(vSeed * 23.1)), 0.0, 0.92);
    vec3 tint = mix(vec3(0.88, 0.93, 0.99), vec3(0.98, 0.99, 1.0), 0.62);
    tint *= mix(1.0, 0.52, uPrecipParams.w);
    oFrag = vec4(tint, alpha);
  } else {
    // Crisp slanted rain streak: brighter droplet head at bottom (vUv.y = -1), soft tapered tail at top (+1).
    float xProf = 1.0 - smoothstep(0.15, 1.0, abs(vUv.x));
    float yProf = smoothstep(1.0, -0.35, vUv.y) * smoothstep(-1.0, -0.65, vUv.y);
    float alpha = xProf * yProf * vFade * (0.30 + 0.24 * fract(vSeed * 31.7) + 0.14 * uPrecipParams.y);
    if (alpha <= 0.004) discard;
    vec3 baseCol = mix(vec3(0.72, 0.80, 0.88), vec3(0.90, 0.94, 0.98), clamp(length(uSkyTintRGB) * 0.7, 0.0, 1.0));
    baseCol *= mix(1.0, 0.48, uPrecipParams.w);
    baseCol += vec3(0.45, 0.55, 0.75) * (uPrecipParams.z * 0.85);
    oFrag = vec4(clamp(baseCol, 0.0, 1.0), clamp(alpha, 0.0, 0.72));
  }
}`;
