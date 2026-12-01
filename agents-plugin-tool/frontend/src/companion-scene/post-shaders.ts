// Approved HDR bloom, sun shafts, anamorphic streak, and Anime/AgX grade.
const POST_COMMON = /* glsl */ `
varying vec2 vUv;
float hash12(vec2 p){ vec3 p3 = fract(vec3(p.xyx) * 0.1031); p3 += dot(p3, p3.yzx + 33.33); return fract((p3.x + p3.y) * p3.z); }
float luma(vec3 c){ return dot(c, vec3(0.2126, 0.7152, 0.0722)); }
`;

export const PREFILTER = POST_COMMON + /* glsl */ `
uniform sampler2D tSrc; uniform vec2 uTexel; uniform float uThreshold; uniform float uKnee;
vec3 s(vec2 o){ return min(texture2D(tSrc, vUv + o * uTexel).rgb, vec3(300.0)); }
float kw(vec3 c){ return 1.0 / (1.0 + luma(c) * 0.3); }
void main(){
  vec3 a = s(vec2(-2.0, 2.0)), b = s(vec2(0.0, 2.0)), c = s(vec2(2.0, 2.0));
  vec3 d = s(vec2(-2.0, 0.0)), e = s(vec2(0.0, 0.0)), f = s(vec2(2.0, 0.0));
  vec3 g = s(vec2(-2.0, -2.0)), h = s(vec2(0.0, -2.0)), i = s(vec2(2.0, -2.0));
  vec3 j = s(vec2(-1.0, 1.0)), k = s(vec2(1.0, 1.0)), l = s(vec2(-1.0, -1.0)), m = s(vec2(1.0, -1.0));
  vec3 g0 = (j + k + l + m) * 0.25, g1 = (a + b + d + e) * 0.25, g2 = (b + c + e + f) * 0.25, g3 = (d + e + g + h) * 0.25, g4 = (e + f + h + i) * 0.25;
  float w0 = 0.5 * kw(g0), w1 = 0.125 * kw(g1), w2 = 0.125 * kw(g2), w3 = 0.125 * kw(g3), w4 = 0.125 * kw(g4);
  vec3 col = (g0 * w0 + g1 * w1 + g2 * w2 + g3 * w3 + g4 * w4) / (w0 + w1 + w2 + w3 + w4);
  float br = max(col.r, max(col.g, col.b));
  float rq = clamp(br - uThreshold + uKnee, 0.0, 2.0 * uKnee); rq = rq * rq / (4.0 * uKnee + 1e-4);
  float w = max(rq, br - uThreshold) / max(br, 1e-4);
  gl_FragColor = vec4(col * w, 1.0);
}`;

export const DOWN = POST_COMMON + /* glsl */ `
uniform sampler2D tSrc; uniform vec2 uTexel;
vec3 s(vec2 o){ return texture2D(tSrc, vUv + o * uTexel).rgb; }
void main(){
  vec3 a = s(vec2(-2.0, 2.0)), b = s(vec2(0.0, 2.0)), c = s(vec2(2.0, 2.0));
  vec3 d = s(vec2(-2.0, 0.0)), e = s(vec2(0.0, 0.0)), f = s(vec2(2.0, 0.0));
  vec3 g = s(vec2(-2.0, -2.0)), h = s(vec2(0.0, -2.0)), i = s(vec2(2.0, -2.0));
  vec3 j = s(vec2(-1.0, 1.0)), k = s(vec2(1.0, 1.0)), l = s(vec2(-1.0, -1.0)), m = s(vec2(1.0, -1.0));
  vec3 col = e * 0.125 + (a + c + g + i) * 0.03125 + (b + d + f + h) * 0.0625 + (j + k + l + m) * 0.125;
  gl_FragColor = vec4(col, 1.0);
}`;

export const UP = POST_COMMON + /* glsl */ `
uniform sampler2D tLow; uniform sampler2D tCur; uniform vec2 uTexel; uniform float uRadius;
vec3 s(vec2 o){ return texture2D(tLow, vUv + o * uTexel * uRadius).rgb; }
void main(){
  vec3 t = s(vec2(-1.0, 1.0)) + s(vec2(1.0, 1.0)) + s(vec2(-1.0, -1.0)) + s(vec2(1.0, -1.0));
  t += 2.0 * (s(vec2(0.0, 1.0)) + s(vec2(0.0, -1.0)) + s(vec2(-1.0, 0.0)) + s(vec2(1.0, 0.0)));
  t += 4.0 * s(vec2(0.0));
  gl_FragColor = vec4(texture2D(tCur, vUv).rgb + t / 16.0, 1.0);
}`;

export const RAY_SRC = POST_COMMON + /* glsl */ `
uniform sampler2D tSrc; uniform vec2 uSun; uniform float uAspect; uniform vec2 uTexel;
void main(){
  vec4 c = vec4(0.0);
  c += texture2D(tSrc, vUv + vec2(-1.0, -1.0) * uTexel);
  c += texture2D(tSrc, vUv + vec2(1.0, -1.0) * uTexel);
  c += texture2D(tSrc, vUv + vec2(-1.0, 1.0) * uTexel);
  c += texture2D(tSrc, vUv + vec2(1.0, 1.0) * uTexel);
  c *= 0.25;
  float sky = 1.0 - clamp(c.a, 0.0, 1.0);
  vec2 d = vUv - uSun; d.x *= uAspect;
  float w = pow(clamp(1.0 - length(d) / 0.85, 0.0, 1.0), 1.6);
  vec3 col = min(c.rgb, vec3(16.0)) * sky * w;
  col *= smoothstep(0.35, 1.8, luma(col));
  gl_FragColor = vec4(col, 1.0);
}`;

export const RAY_BLUR = POST_COMMON + /* glsl */ `
uniform sampler2D tSrc; uniform vec2 uSun; uniform float uDensity; uniform float uDecay; uniform float uWeight;
void main(){
  vec2 delta = (vUv - uSun) * uDensity / 40.0;
  vec2 uv = vUv - delta * hash12(gl_FragCoord.xy);
  float dec = 1.0; vec3 acc = vec3(0.0);
  for (int i = 0; i < 40; i++){ acc += texture2D(tSrc, uv).rgb * dec; dec *= uDecay; uv -= delta; }
  gl_FragColor = vec4(acc * uWeight / 40.0, 1.0);
}`;

export const STREAK = POST_COMMON + /* glsl */ `
uniform sampler2D tSrc; uniform vec2 uTexel; uniform float uStep; uniform float uThreshold;
void main(){
  vec3 acc = vec3(0.0); float ws = 0.0;
  for (int i = -7; i <= 7; i++){
    float w = exp(-abs(float(i)) * 0.32);
    acc += texture2D(tSrc, vUv + vec2(float(i) * uStep * uTexel.x, 0.0)).rgb * w; ws += w;
  }
  vec3 r = acc / ws;
  if (uThreshold > 0.0) r = max(r - vec3(uThreshold), vec3(0.0));
  gl_FragColor = vec4(r, 1.0);
}`;

export const COMPOSITE = POST_COMMON + /* glsl */ `
uniform sampler2D tScene; uniform sampler2D tBloom; uniform sampler2D tRays; uniform sampler2D tStreak; uniform sampler2D tGhost;
uniform float uExposure; uniform float uBloomStr; uniform float uRayStr; uniform float uStreakStr; uniform float uGhostStr;
uniform float uStylize; uniform float uTime; uniform float uVignette; uniform float uGrain; uniform float uSat; uniform float uFade; uniform float uCA;
uniform vec3 uRayColor; uniform vec3 uGradeShadow; uniform vec3 uGradeHigh; uniform vec3 uGradeGain; uniform float uContrast;
uniform vec2 uSun; uniform float uSunVis; uniform float uAspect;
vec3 linToSrgb(vec3 c){ c = max(c, vec3(0.0)); return mix(c * 12.92, 1.055 * pow(c, vec3(1.0 / 2.4)) - 0.055, step(vec3(0.0031308), c)); }
// Anime: hue-preserving linear toe up to 0.62 (keeps MToon / cel albedo intact)
// with an exponential shoulder and white bleach for hot highlights.
vec3 animeTone(vec3 c){
  float L = luma(c); float k = 0.62;
  float Lt = L < k ? L : k + (1.0 - k) * (1.0 - exp(-(L - k) / (1.0 - k)));
  vec3 t = c * (Lt / max(L, 1e-5));
  float m = max(t.r, max(t.g, t.b));
  if (m > 1.0) t = mix(t / m, vec3(1.0), clamp((m - 1.0) / (m * 1.2), 0.0, 1.0));
  return linToSrgb(clamp(t, 0.0, 1.0));
}
// Minimal AgX (Troy Sobotka / Benjamin Wrensch fit) with a punchy look.
vec3 agxContrast(vec3 x){ vec3 x2 = x * x; vec3 x4 = x2 * x2;
  return 15.5 * x4 * x2 - 40.14 * x4 * x + 31.96 * x4 - 6.868 * x2 * x + 0.4298 * x2 + 0.1191 * x - 0.00232; }
vec3 agxDisplay(vec3 v){
  const mat3 m = mat3(0.842479062253094, 0.0423282422610123, 0.0423756549057051, 0.0784335999999992, 0.878468636469772, 0.0784336, 0.0792237451477643, 0.0791661274605434, 0.879142973793104);
  const mat3 mi = mat3(1.19687900512017, -0.0528968517574562, -0.0529716355144438, -0.0980208811401368, 1.15190312990417, -0.0980434501171241, -0.0990297440797205, -0.0989611768448433, 1.15107367264116);
  const float lo = -12.47393; const float hi = 4.026069;
  v = m * max(v, vec3(1e-10));
  v = clamp(log2(v), lo, hi); v = (v - lo) / (hi - lo);
  v = agxContrast(v);
  float l = luma(v); v = pow(max(v, vec3(0.0)), vec3(1.25)); v = l + 1.25 * (v - l);
  v = mi * v;
  return clamp(v, 0.0, 1.0);
}
void main(){
  vec2 c = vUv - 0.5; float r2 = dot(c, c);
  vec2 ca = c * r2 * uCA;
  vec3 col = vec3(texture2D(tScene, vUv - ca).r, texture2D(tScene, vUv).g, texture2D(tScene, vUv + ca).b);
  col += texture2D(tBloom, vUv).rgb * uBloomStr;
  col += texture2D(tRays, vUv).rgb * uRayStr * uRayColor * uSunVis;
  col += texture2D(tStreak, vUv).rgb * uStreakStr * vec3(0.72, 0.86, 1.0);
  vec2 gd = vec2(0.5) - vUv; vec3 gh = vec3(0.0);
  if (uGhostStr > 0.001) {
  for (int i = 0; i < 4; i++){
    float fi = float(i);
    vec2 guv = vUv + gd * (0.55 + fi * 0.42);
    float fall = pow(max(1.0 - length(guv - 0.5) / 0.7071, 0.0), 3.0);
    vec3 tint = mix(vec3(0.5, 0.75, 1.0), vec3(1.0, 0.65, 0.4), fract(fi * 0.37 + 0.2));
    gh += texture2D(tGhost, guv).rgb * fall * tint;
  }
  vec2 hv = normalize(gd + 1e-5) * 0.42; // halo ring
  gh += texture2D(tGhost, vUv + hv).rgb * pow(max(1.0 - length(vUv + hv - 0.5) / 0.7071, 0.0), 4.0) * vec3(0.7, 0.85, 1.0) * 0.6;
  col += gh * uGhostStr;
  }
  col *= uExposure;
  vec3 d = mix(animeTone(col), agxDisplay(col), uStylize);
  float l = luma(d);
  d = mix(vec3(l), d, uSat);
  d += uGradeShadow * (1.0 - smoothstep(0.0, 0.55, l)) + uGradeHigh * smoothstep(0.45, 1.0, l);
  d = (d - 0.5) * uContrast + 0.5;
  d *= uGradeGain;
  vec2 vc = c * vec2(uAspect, 1.0) / max(uAspect, 1.0);
  d *= 1.0 - uVignette * smoothstep(0.18, 0.75, length(vc) * 1.15);
  d *= uFade;
  d += (hash12(gl_FragCoord.xy + fract(uTime * 7.31) * 113.0) - 0.5) * uGrain;
  d += (hash12(gl_FragCoord.xy * 1.37 + 17.0) - 0.5) / 255.0;
  gl_FragColor = vec4(clamp(d, 0.0, 1.0), 1.0);
}`;

