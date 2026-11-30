import { GL3_COMMON_HEADER, GL3_FRAG_HELPERS } from "./shader-common.ts";

const WATER = `
float waterline(vec2 q){
  float elev = uWin.w;
  float center = mix(0.46, 0.985, elev) + 0.04 * elev * (1.0 - elev);
  float wave = 0.020 * sin(q.x * 13.0 + uTime * 1.6) + 0.008 * sin(q.x * 31.0 - uTime * 2.1);
  // The water and fish share aperture coordinates. Scissor only clips the result.
  return gl_FragCoord.y / uRes.y - center - wave * mix(1.0, 0.12, elev * elev);
}
`;

export const MIDWATER_FRAG = GL3_COMMON_HEADER + GL3_FRAG_HELPERS + WATER + `
out vec4 fragColor;
void main(){
  vec2 q = viewQ();
  float line = waterline(q), underwater = -line;
  vec3 ray = viewRay(q, 0.045 * uWin.w);
  float day = 1.0 - uMisc.y;
  float ripple = sin(q.x * 45.0 + uTime * 2.0);
  vec3 sky = skyCol(ray) + sunMoon(ray) + vec3(starField(ray) * uMisc.x);
  vec3 color;
  if (line > 0.0) {
    float waves = pow(0.5 + 0.5 * sin(q.x * 26.0 + line * 180.0 - uTime * 1.8 + ripple), 8.0);
    color = mix(sky, sky * 0.50 + uKeyCol * waves * 0.38, exp(-line * 23.0));
  } else {
    float depth = max(0.0, underwater) + 0.32 * uWin.w;
    vec3 refracted = refract(normalize(vec3(ray.x * 0.6 + ripple * 0.02, -ray.z, abs(ray.y))), vec3(0,1,0), 1.333);
    float snell = smoothstep(0.0, 0.28, -refracted.y) * exp(-depth * 9.0);
    vec3 reflected = skyCol(normalize(vec3(ray.x, abs(ray.y) + 0.02, ray.z)));
    color = mix(vec3(0.012, 0.15, 0.22), vec3(0.002, 0.022, 0.065), smoothstep(0.0, 1.35, depth));
    color *= mix(0.34, 1.0, day);
    color += (1.0 - day) * vec3(0.002, 0.020, 0.008) * exp(-depth * 0.7);
    color += reflected * snell * 0.38;
    vec2 p = vec2(q.x + depth * 0.34, depth);
    float caustic = pow(0.5 + 0.5 * sin(p.x * 44.0 + sin(p.y * 29.0 - uTime * 1.2)) *
      cos(p.y * 24.0 + sin(p.x * 31.0 + uTime)), 7.0);
    float shafts = pow(0.5 + 0.5 * sin(p.x * 19.0 + uTime * 0.34), 5.0);
    color += uKeyCol * (caustic * 0.08 + shafts * 0.05) * exp(-depth * 2.3);
    vec2 bubble = q * vec2(19.0, 17.0) - vec2(0.0, uTime * 1.1);
    vec2 cell = floor(bubble);
    float seed = hash21(cell);
    float radius = length(fract(bubble) - vec2(0.26 + seed * 0.48, 0.5));
    color += vec3(0.32, 0.68, 0.73) * step(0.77, seed) *
      (1.0 - smoothstep(0.016, 0.05, abs(radius - 0.10))) * mix(0.22, 0.52, day);
  }
  color += mix(vec3(0.03, 0.18, 0.26), vec3(0.23, 0.53, 0.66), day) *
    exp(-abs(line + 0.005) * 170.0) * (0.68 + ripple * 0.16);
  fragColor = finish(color);
}
`;

export const FISH_VERT = GL3_COMMON_HEADER + `
layout(location = 0) in vec3 aPos;
layout(location = 1) in vec4 aFish;
out float vShade;
out float vFog;
void main(){
  float phase = aFish.x + uTime * aFish.w;
  vec3 center = vec3(sin(phase) * 3.6, aFish.y + sin(phase * 2.0) * 0.2, aFish.z + cos(phase) * 1.6);
  vec3 tangent = normalize(vec3(cos(phase) * 3.6, 0.0, -sin(phase) * 1.6));
  vec3 side = vec3(-tangent.z, 0.0, tangent.x);
  float sway = sin(uTime * 6.0 + aFish.x * 3.0) * max(-aPos.x, 0.0) * 0.32;
  float size = 0.16 + fract(aFish.x * 2.7) * 0.15;
  vec3 pos = center + size * (tangent * aPos.x + vec3(0.0, aPos.y, 0.0) + side * (aPos.z + sway));
  vShade = 0.65 + aPos.y;
  vFog = smoothstep(3.5, 15.0, pos.z);
  gl_Position = projectWin(pos, vec3(0, 0.50 * uWin.w, 0), 0.045 * uWin.w, 0.1, 32.0);
}
`;

export const FISH_FRAG = GL3_COMMON_HEADER + GL3_FRAG_HELPERS + WATER + `
in float vShade;
in float vFog;
out vec4 fragColor;
void main(){
  if (waterline(viewQ()) > -0.012) discard;
  vec3 col = mix(vec3(0.010, 0.033, 0.055), vec3(0.05, 0.23, 0.27), vFog);
  fragColor = finish(col * vShade * mix(1.0, 0.44, uMisc.y));
}
`;

export function fishGeometry() {
  // An angular body with two opposed flanks and a forked tail.
  const vertices = new Float32Array([
    0.85, 0, 0, 0.1, 0.33, 0, -0.72, 0, 0, 0.12, -0.24, 0,
    0.15, 0, 0.20, 0.15, 0, -0.20, -1.18, 0.31, 0, -1.04, 0, 0, -1.18, -0.31, 0,
  ]);
  const indices = new Uint16Array([
    0, 1, 4, 1, 2, 4, 2, 3, 4, 3, 0, 4, 0, 5, 1, 1, 5, 2, 2, 5, 3, 3, 5, 0,
    2, 6, 7, 2, 7, 8,
  ]);
  const instances = new Float32Array(54 * 4);
  for (let i = 0; i < 54; i++) {
    const school = Math.floor(i / 18);
    instances.set([i * 0.17 + school * 1.9, -0.38 - school * 0.63 - (i % 4) * 0.15,
      4.7 + school * 3.2 + (i % 5) * 0.42, 0.28 + school * 0.09], i * 4);
  }
  return { vertices, indices, instances };
}
