import type { Three, UniformMap, ShaderParameters, ShaderMaterial, Mesh, Material } from "./three-types.ts";
// Shared GLSL chunks + the shared uniform block every world material binds by
// reference. Updating one `{ value }` here updates every material at once.
// All world shaders write *linear HDR* into the engine's half-float target;
// tone mapping / grading happens once in the post pipeline.

export function createSharedUniforms(THREE: Three) {
  const v3 = (x = 0, y = 0, z = 0) => ({ value: new THREE.Vector3(x, y, z) });
  return {
    uTime: { value: 0 },
    uSunDir: v3(0.3, 0.6, -0.7),
    uSunColor: v3(5, 4.8, 4.4),
    uSkyZenith: v3(0.05, 0.16, 0.6),
    uSkyHorizon: v3(0.6, 0.8, 1.0),
    uSkyGlow: v3(0, 0, 0),
    uAmbientSky: v3(0.3, 0.4, 0.6),
    uAmbientGround: v3(0.2, 0.2, 0.18),
    uShadowTint: v3(0.8, 0.85, 1.15),
    uHazeColor: v3(0.6, 0.75, 0.95),
    uHazeDensity: { value: 0.0002 },
    uHazeFalloff: { value: 0.001 },
    uHazeBase: { value: 0 },
    uStylize: { value: 0.25 },
    uNight: { value: 0 },
    uClipReflect: { value: 0 },
    uLamp: { value: 0 },
    uLampColor: v3(1.0, 0.62, 0.3),
    uCloudLit: v3(1, 1, 1),
    uCloudShadow: v3(0.5, 0.55, 0.75),
    uWind: { value: new THREE.Vector2(1, 0.3) },
    uShadowMap0: { value: null as import("./three-types.ts").Texture | null },
    uShadowMap1: { value: null as import("./three-types.ts").Texture | null },
    uShadowMatrix0: { value: new THREE.Matrix4() },
    uShadowMatrix1: { value: new THREE.Matrix4() },
    uShadowParams: { value: new THREE.Vector4(0.001, 0.002, 1 / 2048, 1 / 2048) },
    uShadowParams2: { value: new THREE.Vector4(0.05, 0.5, 1, 0) },
    uShadowOn: { value: 0 },
  };
}

export const COMMON = /* glsl */ `
uniform float uTime;
uniform vec3 uSunDir;
uniform vec3 uSunColor;
uniform vec3 uSkyZenith;
uniform vec3 uSkyHorizon;
uniform vec3 uSkyGlow;
uniform vec3 uAmbientSky;
uniform vec3 uAmbientGround;
uniform vec3 uShadowTint;
uniform vec3 uHazeColor;
uniform float uHazeDensity;
uniform float uHazeFalloff;
uniform float uHazeBase;
uniform float uStylize;
uniform float uNight;
uniform float uClipReflect;
uniform float uLamp;
uniform vec3 uLampColor;
uniform vec3 uCloudLit;
uniform vec3 uCloudShadow;
uniform vec2 uWind;
float saturate(float x){ return clamp(x, 0.0, 1.0); }
vec3 saturate3(vec3 x){ return clamp(x, 0.0, 1.0); }
float luma(vec3 c){ return dot(c, vec3(0.2126, 0.7152, 0.0722)); }
`;

export const NOISE = /* glsl */ `
float hash11(float p){ p = fract(p * 0.1031); p *= p + 33.33; p *= p + p; return fract(p); }
float hash12(vec2 p){ vec3 p3 = fract(vec3(p.xyx) * 0.1031); p3 += dot(p3, p3.yzx + 33.33); return fract((p3.x + p3.y) * p3.z); }
float hash13(vec3 p3){ p3 = fract(p3 * 0.1031); p3 += dot(p3, p3.zyx + 31.32); return fract((p3.x + p3.y) * p3.z); }
vec2 hash22(vec2 p){ vec3 p3 = fract(vec3(p.xyx) * vec3(0.1031, 0.1030, 0.0973)); p3 += dot(p3, p3.yzx + 33.33); return fract((p3.xx + p3.yz) * p3.zy); }
float vnoise(vec2 p){
  vec2 i = floor(p); vec2 f = fract(p); vec2 u = f * f * (3.0 - 2.0 * f);
  return mix(mix(hash12(i), hash12(i + vec2(1.0, 0.0)), u.x), mix(hash12(i + vec2(0.0, 1.0)), hash12(i + vec2(1.0, 1.0)), u.x), u.y);
}
float vnoise3(vec3 p){
  vec3 i = floor(p); vec3 f = fract(p); vec3 u = f * f * (3.0 - 2.0 * f);
  float a = hash13(i), b = hash13(i + vec3(1.0, 0.0, 0.0)), c = hash13(i + vec3(0.0, 1.0, 0.0)), d = hash13(i + vec3(1.0, 1.0, 0.0));
  float e = hash13(i + vec3(0.0, 0.0, 1.0)), f1 = hash13(i + vec3(1.0, 0.0, 1.0)), g = hash13(i + vec3(0.0, 1.0, 1.0)), h = hash13(i + vec3(1.0, 1.0, 1.0));
  return mix(mix(mix(a, b, u.x), mix(c, d, u.x), u.y), mix(mix(e, f1, u.x), mix(g, h, u.x), u.y), u.z);
}
const mat2 ROT2 = mat2(1.6, 1.2, -1.2, 1.6);
float fbm2(vec2 p){ float s = 0.0, a = 0.5; for (int i = 0; i < 5; i++){ s += a * vnoise(p); p = ROT2 * p; a *= 0.5; } return s / 0.96875; }
float fbm2lo(vec2 p){ float s = 0.0, a = 0.5; for (int i = 0; i < 3; i++){ s += a * vnoise(p); p = ROT2 * p; a *= 0.5; } return s / 0.875; }
float fbm3(vec3 p){ float s = 0.0, a = 0.5; for (int i = 0; i < 4; i++){ s += a * vnoise3(p); p = p * 2.03 + vec3(1.7, 9.2, 3.1); a *= 0.5; } return s / 0.9375; }
float ridged2(vec2 p){
  float s = 0.0, a = 0.5, w = 1.0;
  for (int i = 0; i < 5; i++){ float n = 1.0 - abs(vnoise(p) * 2.0 - 1.0); n *= n; n *= w; w = clamp(n * 1.6, 0.0, 1.0); s += n * a; p = ROT2 * p; a *= 0.5; }
  return s;
}
vec2 voronoi2(vec2 p){
  vec2 i = floor(p), f = fract(p); float md = 8.0; float id = 0.0;
  for (int y = -1; y <= 1; y++) for (int x = -1; x <= 1; x++){
    vec2 g = vec2(float(x), float(y)); vec2 o = hash22(i + g); vec2 r = g + o - f; float d = dot(r, r);
    if (d < md){ md = d; id = hash12(i + g); }
  }
  return vec2(sqrt(md), id);
}
`;

// Sky radiance model shared by the dome, haze in-scatter, water fallback and
// glass reflections so every surface agrees on the same sky.
export const ATMOS = /* glsl */ `
vec3 skyRadiance(vec3 dir){
  float h = dir.y;
  float hh = max(h, 0.0);
  float mu = dot(dir, uSunDir);
  float t = pow(1.0 - hh, 3.2);
  // per-channel falloff: red lifts last, so the mid band stays cyan-blue
  // instead of the grey-violet a plain RGB lerp produces
  vec3 tt = vec3(pow(t, 1.9), pow(t, 1.25), t);
  vec3 col = mix(uSkyZenith, uSkyHorizon, tt);
  float sunSide = 0.5 + 0.5 * mu;
  col += uSkyGlow * pow(1.0 - hh, 7.0) * (0.25 + 0.75 * pow(sunSide, 2.5));
  float g = 0.78;
  float mie = (1.0 - g * g) / pow(max(1.0 + g * g - 2.0 * g * mu, 1e-4), 1.5);
  col += uSunColor * mie * 0.0045 * (1.0 - 0.7 * uNight);
  if (h < 0.0) col = mix(col, mix(uSkyHorizon, uAmbientGround * 0.9, 0.55), smoothstep(0.0, -0.2, h));
  return col;
}
vec3 aerial(vec3 col, vec3 wp){
  vec3 d = wp - cameraPosition; float dist = length(d); vec3 v = d / max(dist, 1e-3);
  float k = uHazeFalloff * v.y;
  float h0 = max(cameraPosition.y - uHazeBase, 0.0);
  float path = abs(k) > 1e-6 ? (1.0 - exp(-k * dist)) / k : dist;
  float od = uHazeDensity * exp(-uHazeFalloff * h0) * path;
  float fog = 1.0 - exp(-max(od, 0.0));
  vec3 skyH = skyRadiance(normalize(vec3(v.x, max(v.y, 0.0) * 0.35 + 0.015, v.z)));
  float mu = dot(v, uSunDir);
  vec3 ins = mix(uHazeColor, skyH, 0.55) + uSunColor * 0.03 * pow(max(mu, 0.0), 8.0) * (1.0 - uNight);
  return mix(col, ins, fog);
}
`;

export const LIGHTING = /* glsl */ `
uniform sampler2D uShadowMap0;
uniform sampler2D uShadowMap1;
uniform mat4 uShadowMatrix0;
uniform mat4 uShadowMatrix1;
uniform vec4 uShadowParams;
uniform vec4 uShadowParams2;
uniform float uShadowOn;
float pcf3(sampler2D m, vec3 sc, float bias, float texel){
  float s = 0.0;
  for (int y = -1; y <= 1; y++) for (int x = -1; x <= 1; x++){
    s += step(sc.z - bias, texture2D(m, sc.xy + vec2(float(x), float(y)) * texel).r);
  }
  return s / 9.0;
}
bool inUnit(vec3 c){ return c.x > 0.003 && c.x < 0.997 && c.y > 0.003 && c.y < 0.997 && c.z < 0.999; }
float sunShadow(vec3 wp, vec3 n){
  if (uShadowOn < 0.5) return 1.0;
  float s = 1.0;
  vec3 c0 = (uShadowMatrix0 * vec4(wp + n * uShadowParams2.x * 1.6, 1.0)).xyz;
  if (inUnit(c0)) {
    s = pcf3(uShadowMap0, c0, uShadowParams.x, uShadowParams.z);
    if (uShadowParams2.z > 1.5) {
      float e = max(abs(c0.x - 0.5), abs(c0.y - 0.5));
      if (e > 0.43) {
        vec3 c1 = (uShadowMatrix1 * vec4(wp + n * uShadowParams2.y * 1.6, 1.0)).xyz;
        float s1 = inUnit(c1) ? pcf3(uShadowMap1, c1, uShadowParams.y, uShadowParams.w) : 1.0;
        s = mix(s, s1, smoothstep(0.43, 0.495, e));
      }
    }
  } else if (uShadowParams2.z > 1.5) {
    vec3 c1 = (uShadowMatrix1 * vec4(wp + n * uShadowParams2.y * 1.6, 1.0)).xyz;
    if (inUnit(c1)) s = pcf3(uShadowMap1, c1, uShadowParams.y, uShadowParams.w);
  }
  return mix(smoothstep(0.2, 0.8, s), s, uStylize);
}
vec3 hemiAmbient(vec3 n){ return mix(uAmbientGround, uAmbientSky, clamp(n.y * 0.5 + 0.5, 0.0, 1.0)); }
float celDiffuse(float ndl){
  float a = smoothstep(-0.04, 0.12, ndl);
  a *= mix(0.84, 1.0, smoothstep(0.32, 0.62, ndl));
  return mix(a, max(ndl, 0.0), uStylize);
}
// Anime-film light model: crisp terminator, coloured (sky-tinted) shadows,
// warm lit planes. Realism end falls back to plain Lambert + neutral ambient.
vec3 lightSurface(vec3 albedo, vec3 n, float shadow, float ao){
  float ndl = dot(n, uSunDir);
  float d = celDiffuse(ndl) * shadow;
  vec3 tint = mix(uShadowTint, vec3(1.0), uStylize);
  vec3 amb = hemiAmbient(n) * ao * mix(tint, vec3(1.0), d * 0.6);
  return albedo * (uSunColor * d + amb);
}
`;

// Shared fullscreen-triangle vertex shader for post passes.
export const FS_VERT = /* glsl */ `
varying vec2 vUv;
void main(){ vUv = position.xy * 0.5 + 0.5; gl_Position = vec4(position.xy, 0.0, 1.0); }
`;

// Build a world material plus its depth-only twin for the shadow pass. Both
// share one uniforms object so wind / ruin clipping stay in sync.
export function makeWorldMaterial<U extends UniformMap>(THREE: Three, { uniforms, vertexShader, fragmentShader, defines = {}, side, transparent = false, depthWrite = true, blending, extra = {}, castShadow = true, alphaToCoverage = false }: WorldMaterialOptions<U>) {
  const mat = new THREE.ShaderMaterial({
    uniforms, vertexShader, fragmentShader, defines: { ...defines },
    side: side ?? THREE.FrontSide, transparent, depthWrite, alphaToCoverage, ...extra,
  });
  if (blending !== undefined) mat.blending = blending;
  let depthMat: ShaderMaterial<U> | null = null;
  if (castShadow) {
    depthMat = new THREE.ShaderMaterial({
      uniforms, vertexShader, fragmentShader, defines: { ...defines, SHADOW_PASS: 1 },
      side: THREE.DoubleSide,
    });
  }
  return { mat, depthMat };
}

export function attachDepth(mesh: Mesh, depthMat: Material | null) {
  if (depthMat) mesh.userData.depthMat = depthMat;
  return mesh;
}

export type SharedUniforms = ReturnType<typeof createSharedUniforms>;
export interface WorldMaterialOptions<U extends UniformMap> extends ShaderParameters<U> {
  uniforms: U; vertexShader: string; fragmentShader: string;
  extra?: Partial<ShaderParameters<U>>; castShadow?: boolean;
}
