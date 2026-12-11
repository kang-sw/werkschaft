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

// Gallery cameras face the valley. Blue hour uses a single silver light in
// the position of the preset key, matching the snowfields and lake glints.
vec3 valleySky(vec3 d, float mu) {
  float night = uAtmosphereExt.z;
  float storm = uAtmosphereExt.y;
  float lowSun = (1.0 - smoothstep(0.15, 0.52, uSunDir.y)) * (1.0 - storm);
  float y = max(d.y, 0.0);
  float air = clamp(0.8 + uHaze * 0.2, 0.8, 1.3);
  vec3 top = mix(uCloudZenith, uCloudMid, 0.2) * vec3(0.68, 0.83, 0.94);
  vec3 horizon = mix(uCloudHorizon, uGroundFog.rgb, 0.24);
  vec3 c = mix(top, horizon, exp(-y * (5.3 + 2.0 * night) / air));
  c = mix(c, vec3(0.014, 0.026, 0.103), 0.64 * night * (1.0 - night) * 4.0 * smoothstep(0.08, 0.54, y));
  float a = max(0.0, 1.0 - mu);
  vec3 glow = uCloudSunGlow * (1.0 - 0.86 * storm);
  c += glow * ((0.09 + 0.21 * lowSun) * exp(-12.0 * a) + 0.32 * exp(-225.0 * a));
  return c;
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

float stars(vec2 angle) {
  vec2 grid = angle * 82.0;
  vec2 cell = floor(grid);
  float seed = mHash(cell);
  if (seed < 0.921) return 0.0;
  vec2 delta = fract(grid) - 0.16 - 0.68 * vec2(mHash(cell + 47.0), mHash(cell - 11.0));
  float k = (seed - 0.921) / 0.079;
  float r2 = dot(delta, delta);
  return k * k * (0.68 * exp(-300.0 * r2) + 0.038 * exp(-42.0 * r2));
}

// Add perspective to the cirrus veil in angular space. The fine structure
// follows the wind, so pointer parallax never drags a screen-space texture.
vec3 galleryClouds(vec3 sky, vec2 angle, float mu) {
  if (uCloudsEnabled < 0.5) return sky;
  float cover = uAtmosphereExt.y;
  float elevation = angle.y;
  vec2 drift = angle - vec2(uWindVec.x, uWindVec.y * 0.1) * (uWindVec.w * 0.00011);
  vec2 streak = drift;
  streak.y += 0.07 * sin(streak.x * 2.4 + uCloudMacro.z);
  float veil = mVnoise(streak * vec2(6.0, 48.0));
  float fibre = mVnoise(streak * vec2(29.0, 215.0) + veil * 1.8);
  float curl = mVnoise(drift * 57.0 + veil);
  float high = cloudLayerSample(0, angle.x, elevation).a;
  float opacity = smoothstep(0.10, 0.36, elevation)
    * (0.46 * high + 0.09 * smoothstep(0.56, 0.94, 0.71 * veil + 0.29 * fibre));
  sky = mix(sky, uCloudAmbTop + 0.22 * uCloudSunColor, opacity * (1.0 - cover));
  if (uCloudDeckEnabled < 0.5) return sky;

  float phase = 0.72 * cloudHg(mu, 0.72) * uCloudLook.x + 0.28 * cloudHg(mu, -0.25);
  float silver = 0.045 * uCloudLook.x * cloudHg(mu, 0.83);
  float aureole = exp(-13.0 * (1.0 - mu));
  float aboveMist = smoothstep(0.070, 0.220, elevation);
  for (int i = 1; i <= 3; i += 2) {
    // A little angular displacement breaks up the very regular small puffs.
    vec2 q = angle + (vec2(curl, veil) - 0.5) * (i == 1 ? 0.007 : 0.013);
    vec4 puff = cloudLayerSample(i, q.x, q.y);
    // A pair of oblique samples closes narrow gaps near the tower rims.
    // Keep the angular radius proportional to the cloud atlas texel size.
    if (i == 1 && puff.a < 0.94) {
      float radius = 2.4 * CLOUD_LAYER_PERIOD.y / float(textureSize(uCloudLayer1, 0).x);
      vec4 across = 0.5 * (cloudLayerSample(1, q.x - radius, q.y + radius * 0.7)
                         + cloudLayerSample(1, q.x + radius, q.y - radius * 0.7));
      puff = mix(puff, across, 0.88 * smoothstep(0.06, 0.74, across.a - puff.a));
    }
    if (puff.a < 0.001) continue;
    // The bakes store premultiplied optical terms. Change coverage and
    // illumination together, keeping translucent rims free of dark halos.
    float alpha = mix(puff.a, smoothstep(0.04, 0.89, puff.a), 0.48);
    float local = i == 3 ? mix(0.26 + 0.18 * veil, 1.0, cover) : 1.0;
    puff *= aboveMist * local * alpha / puff.a;
    vec3 light = cloudShade(puff, phase, silver, CLOUD_LAYER_PHASE[i]);
    float edge = (1.0 - puff.a) * puff.a;
    light *= mix(vec3(0.73, 0.81, 0.94), vec3(1.13, 1.09, 1.04), smoothstep(0.01, 0.44, puff.r));
    light += uCloudSunGlow * (edge * (0.14 + 0.72 * aureole) + 0.035 * aureole * puff.a)
           * (1.0 - cover);
    light *= 0.93 + 0.066 * curl + 0.08 * veil;
    sky = light + sky * (1.0 - puff.a);
  }
  return sky;
}

void main() {
  vec3 d = normalize(uCamForward + uCamRight * vNdc.x * uCamTan.x + uCamUp * vNdc.y * uCamTan.y);
  vec2 angle = vec2(atan(d.x, -d.z), asin(clamp(d.y, -1.0, 1.0)));
  float mu = clamp(dot(d, uSunDir), -1.0, 1.0);
  float night = uAtmosphereExt.z;
  float clear = (1.0 - uAtmosphereExt.y) * (1.0 - uAtmosphereExt.x);
  vec3 c = valleySky(d, mu);
  if (night > 0.28) {
    c += vec3(0.76, 0.88, 1.0) * stars(angle) * smoothstep(0.28, 0.98, night)
       * smoothstep(0.05, 0.35, d.y) * clear;
  }
  float radius = mix(0.010, 0.015, night);
  float disc = 1.0 - smoothstep(radius - 0.0009, radius + 0.0009, length(d - uSunDir));
  c += uCloudSunGlow * clear * (disc * uCloudLook.w + 0.52 * exp(-1450.0 * (1.0 - mu)));
  c = galleryClouds(c, angle, mu);
  c += vec3(0.46, 0.58, 0.85) * uWeatherEnv.w;
  c = mix(c, uGroundFog.rgb, clamp(0.23 + uAtmosphereExt.x, 0.0, 1.0) * exp(-max(d.y, 0.0) * mix(6.0, 2.1, uAtmosphereExt.x)));
  oFrag = vec4(galleryGrade(c), 1.0);
}`;

export const GALLERY_DISPLAY = {
  backdropFragment: GALLERY_BACKDROP,
  precipVertex: precipitationVertex({ rainLength: 0.37, rainOpacity: 0.68, snowSize: 0.81 }),
};
