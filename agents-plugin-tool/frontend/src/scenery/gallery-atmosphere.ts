import { precipitationVertex, SKY_BASE_GLSL } from './sky-shaders.ts';

export const GALLERY_NOISE = `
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
`;

// Shared between the meadow materials and the sky. All lighting stays linear
// until this point. A cool toe keeps shadows legible through the glass dock.
export const GALLERY_LIGHT = `
${GALLERY_NOISE}
vec3 galleryGrade(vec3 hdr) {
  float night = uAtmosphereExt.z;
  vec3 x = max(hdr, vec3(0.0)) * uSkyTint.w;
  float l = dot(x, SKY_LUMA);
  x = mix(vec3(l), x, 1.04 + 0.08 * uStyleWeights.y - 0.12 * night);
  x = max(x, vec3(0.0)) * (1.0 + 0.08 * uStyleWeights.z);
  // Monotonic shoulder, even for the brightest sun glints.
  vec3 c = (x * (2.2 * x + 0.11)) / (x * (2.2 * x + 0.68) + 0.15);
  c += vec3(0.002, 0.005, 0.011) / (1.0 + 8.0 * l);
  float grain = fract(52.982 * fract(dot(gl_FragCoord.xy, vec2(0.06711, 0.00584))));
  return clamp(sqrt(c) + (grain - 0.5) / 255.0, 0.0, 1.0);
}

`;

const GALLERY_BACKDROP = `#version 300 es
precision highp float;
precision highp int;
${SKY_BASE_GLSL}
${GALLERY_LIGHT}

uniform vec3 uCamForward, uCamRight, uCamUp;
uniform vec2 uCamTan;
in vec2 vNdc;
out vec4 oFrag;

void main() {
  vec3 d = normalize(uCamForward + uCamRight * vNdc.x * uCamTan.x + uCamUp * vNdc.y * uCamTan.y);
  oFrag = vec4(galleryGrade(sampleBakedSky(d)), 1.0);
}`;

export const GALLERY_DISPLAY = {
  backdropFragment: GALLERY_BACKDROP,
  precipVertex: precipitationVertex({ rainLength: 0.37, rainOpacity: 0.68, snowSize: 0.81 }),
};
