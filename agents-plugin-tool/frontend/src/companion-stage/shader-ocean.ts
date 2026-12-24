import { TERRESTRIAL_SKY_HEADER, TERRESTRIAL_SKY_HELPERS } from "./sky-adapter.ts";

/** One directional wave train: length in stage units, steepness (amplitude x wavenumber), heading in radians. */
export interface OceanWave { length: number; steepness: number; heading: number }

// Heading 0 rolls straight at the camera. Long swells run close to the wind,
// shorter waves spread around it. The first OCEAN_SWELLS entries displace the
// surface; the rest only tilt it.
export const OCEAN_WAVES: readonly OceanWave[] = [
  { length: 8.6, steepness: 0.27, heading: 0.40 },
  { length: 5.5, steepness: 0.27, heading: -0.26 },
  { length: 3.5, steepness: 0.23, heading: 0.86 },
  { length: 2.3, steepness: 0.19, heading: 0.08 },
  { length: 1.50, steepness: 0.16, heading: -0.74 },
  { length: 0.98, steepness: 0.15, heading: 1.22 },
  { length: 0.64, steepness: 0.14, heading: 0.22 },
  { length: 0.42, steepness: 0.13, heading: -1.10 },
  { length: 0.27, steepness: 0.12, heading: 0.78 },
  { length: 0.18, steepness: 0.11, heading: -0.38 },
  { length: 0.12, steepness: 0.10, heading: 1.30 },
];
export const OCEAN_SWELLS = 5;
export const OCEAN_MARCH_STEPS = 18;
/** Mean of exp(sin(x) - 1), the crest profile: subtracting it keeps the sea level at y = 0. */
export const OCEAN_CREST_MEAN = 0.4658;
/** Swell gain at wind 0 (glassy) and 1 (storm). */
export const OCEAN_SWELL_GAIN: readonly [number, number] = [0.92, 1.70];

const glf = (n: number) => { const s = n.toFixed(5); return s.includes(".") ? s : `${s}.0`; };
const vec4s = (rows: number[][]) => rows.map(r => `vec4(${r.map(glf).join(", ")})`).join(", ");
const trains = OCEAN_WAVES.map(({ length, steepness, heading }, i) => {
  const k = 2 * Math.PI / length, kx = k * Math.sin(heading), kz = k * Math.cos(heading);
  // Deep-water dispersion with one stage unit read as four metres: long swells stay slow and heavy.
  const omega = 0.5 * Math.sqrt(9.8 * k);
  // The envelope breaks each train into short-crested groups that travel at half the phase speed.
  return {
    wave: [kx, kz, omega, i * 2.399963],
    group: [0.11 * kx + 0.23 * kz, 0.11 * kz - 0.23 * kx, 0.055 * omega, steepness / k],
  };
});
const N = OCEAN_WAVES.length;

export const FRAG_OCEAN = TERRESTRIAL_SKY_HEADER + TERRESTRIAL_SKY_HELPERS + `
out vec4 fragColor;
const vec4 WAVE[${N}] = vec4[${N}](${vec4s(trains.map(t => t.wave))});   // kx, kz, omega, phase
const vec4 GROUP[${N}] = vec4[${N}](${vec4s(trains.map(t => t.group))});  // envelope kx, kz, omega; amplitude
const float CREST_MEAN = ${glf(OCEAN_CREST_MEAN)};

// Integer hash: stays exact at any coordinate, so hours of drift never break the noise.
float ih(ivec2 c){
  uint h = uint(c.x) * 1597334677u ^ uint(c.y) * 3812015801u;
  h = (h ^ (h >> 15)) * 2246822519u; h ^= h >> 13;
  return float(h & 0xffffffu) / 16777215.0;
}
float on(vec2 p){
  ivec2 i = ivec2(floor(p)); vec2 f = fract(p); f = f * f * (3.0 - 2.0 * f);
  return mix(mix(ih(i), ih(i + ivec2(1, 0)), f.x), mix(ih(i + ivec2(0, 1)), ih(i + ivec2(1, 1)), f.x), f.y);
}

// Share of a wave train a pixel can still resolve; x is wavenumber times footprint (Nyquist at pi).
float resolved(float x){ return 1.0 - ss(0.7, 2.2, x); }
float groupGain(int i, vec2 p){ return 0.62 + 0.38 * sin(dot(GROUP[i].xy, p) + GROUP[i].z * uTime + WAVE[i].w * 1.7); }

float swell(vec2 p, float amp[${OCEAN_SWELLS}]){
  float h = 0.0;
  for (int i = 0; i < ${OCEAN_SWELLS}; i++) {
    float w = exp(sin(dot(WAVE[i].xy, p) + WAVE[i].z * uTime + WAVE[i].w) - 1.0);
    h += amp[i] * groupGain(i, p) * (w - CREST_MEAN);
  }
  return h;
}

// The shared sky as water sees it: no stars and no sun or moon disc. Those are
// smaller than a wave facet and would strobe; the glitter lobe carries the discs.
// Clouds are read twice, spread by the facet roughness, and stay part of the
// water's tone: broken cloud at full strength would paint over the relief.
vec3 reflectedSky(vec3 rd, vec3 across, float smear){
  vec3 d = normalize(rd + vec3(0.0, smear * 0.5, 0.0));
  d.z = -d.z;
  vec3 col = skyRadiance(uCloudLayer2, d, uSunDir, uEncodedBanks.z);
  if (uCloudsEnabled > 0.5) {
    vec3 sum = vec3(0.0);
    for (int j = 0; j < 2; j++) {
      float s = j == 0 ? smear : -smear;
      vec3 e = normalize(rd + across * (s * 0.5) + vec3(0.0, smear * 0.5 + s * 0.4, 0.0)), c = col;
      float el = asin(clamp(e.y, 0.0, 1.0)), az = atan(e.x, e.z);
      for (int i = 0; i < 4; i++) {
        if (i == 2 || (i != 0 && uCloudDeckEnabled < 0.5)) continue;
        vec4 layer = cloudLayerSample(i, az, el);
        c = layer.rgb + layer.a * c;
      }
      sum += c;
    }
    col = mix(col, sum * 0.5, mix(0.42, 1.0, uAtmosphereExt.y));
  }
  float fog = uAtmosphereExt.x;
  col = mix(col, uGroundFog.rgb, clamp(fog * exp(-d.y * (4.0 - 3.0 * fog)), 0.0, 1.0));
  return max(col, vec3(0.0)) * max(uSkyTint.w, 0.25);
}

// Slope-space sun or moon glitter. Variance a pixel cannot resolve widens the
// lobe instead of flickering, so the far path is a sheen and the near one sparkles.
// The soft shoulder keeps the light's own colour at any intensity.
float glitter(vec3 rd, vec3 l, vec2 slope, float var, float cosV){
  vec3 hv = normalize(l - rd);
  if (hv.y < 0.02) return 0.0;
  vec2 d = -hv.xz / hv.y - slope;
  float e = dot(d, d) / (2.0 * var);
  float f = 0.02 + 0.98 * pow(1.0 - max(dot(hv, l), 0.0), 5.0);
  float g = f * (exp(-e) + 0.10 / (1.0 + e * e * 0.3)) / (var * max(cosV, 0.12)) * 0.0013;
  return g / (1.0 + g);
}

// Colour of the water where the ray meets it at distance t.
vec3 surface(vec3 ro, vec3 rd, float t, float wind, float swellGain){
  float ry = min(rd.y, -1e-4), px = pxWorld(1.0);
  vec2 along = normalize(rd.xz), across = vec2(-along.y, along.x);
  vec2 p = rd.xz * t, q = p, foot = vec2(t * px / -ry, t * px);
  float h = ro.y + ry * t;

  // Gust patches roughen and slacken the chop far out to sea.
  vec2 gp = p * vec2(0.055, 0.11) + uTime * vec2(0.010, 0.022);
  float gust = mix(on(gp) * 0.65 + on(gp * 2.7 + 5.0) * 0.35, 0.5, ss(2.0, 9.0, foot.x));
  float chop = sqrt(0.07 + 0.93 * wind) * 1.75 * mix(0.55, 1.45, gust);

  // Slope, crest convergence and unresolved variance in one pass over the trains.
  vec2 slope = vec2(0.0), broad = vec2(0.0);
  vec2 warp = vec2(on(p * 1.3), on(p * 1.3 + 9.0)) - 0.5;
  // The base variance stands in for capillaries too short to draw at any range.
  float var = 0.0016 + 0.0004 * chop * chop + 0.006 * uWeatherEnv.z, crest = 0.0, cosV = -ry;
  for (int i = 0; i < ${N}; i++) {
    if (i == ${OCEAN_SWELLS}) {
      // A face tilted to the eye shows finer detail than flat water at this range.
      cosV = max((-ry + dot(rd.xz, slope)) * inversesqrt(1.0 + dot(slope, slope)), 0.35 * -ry);
      foot.x = t * px / cosV;
      q += warp * 0.8;
    }
    vec2 k = WAVE[i].xy;
    float x = length(vec2(dot(k, along), dot(k, across)) * foot);
    float a = GROUP[i].w * (i < ${OCEAN_SWELLS} ? swellGain : chop);
    float s2 = a * a * dot(k, k), fade = resolved(x);
    var += s2 * (0.045 * (1.0 - fade * fade) + 0.012 * min(x * x, 4.0) * fade);
    if (fade <= 0.0) continue;
    float ph = dot(k, q) + WAVE[i].z * uTime + WAVE[i].w;
    float s = sin(ph), c = cos(ph), w = exp(s - 1.0) * groupGain(i, p) * fade;
    vec2 g = k * (a * w * c);
    slope += g;
    broad += g * (resolved(x * 2.6) * (i < ${OCEAN_SWELLS} ? 1.0 : 0.3));
    if (i < 7) crest += sqrt(s2) * w * (s - c * c);
    if (i >= ${OCEAN_SWELLS - 1}) q -= g * 0.35 / length(k);   // ripples bunch up on the crests that carry them
  }
  vec3 n = normalize(vec3(-slope.x, 1.0, -slope.y));
  cosV = max(dot(-rd, n), 0.0);
  float rough = sqrt(var);
  float lift = clamp(h / (0.55 * swellGain) + 0.35, 0.0, 1.0);   // 0 in the troughs, 1 on the crests

  float night = uMisc.y, sun = 1.0 - night, dull = uAtmosphereExt.y, clear = 1.0 - dull * 0.85;
  float shade = mix(1.0, sampleCloudShadow(vec2(p.x, -p.y) * 24.0), 0.8);
  vec3 key = uKeyCol * shade;

  // Fresnel reflection of the shared sky, seen through the longer waves and
  // smeared by the ones below pixel size, so cloud edges stay soft on the water.
  vec3 r = reflect(rd, normalize(vec3(-broad.x, 1.0, -broad.y)));
  float open = mix(0.40, 1.0, ss(-0.20, 0.10, r.y)) * mix(0.74, 1.06, lift);   // troughs see less sky
  r.y = max(abs(r.y), 0.01);
  vec3 refl = reflectedSky(r, vec3(across.x, 0.0, across.y), rough + 0.07);
  float fres = 0.02 + 0.98 * pow(1.0 - cosV, 5.0 * exp(-2.69 * rough)) / (1.0 + 22.7 * pow(rough, 1.5));

  // Water body: indigo depth, blue upwelling light, and light carried through thin crests.
  float high = sun * ss(0.10, 0.60, uKeyDir.y);   // low light would drown in the tone curve's toe
  vec3 light = uAmb * (mix(4.6, 2.5, high) + 3.0 * night) + key * (0.02 + 0.16 * max(uKeyDir.y, 0.0));
  float face = clamp(1.0 - dot(slope, uKeyDir.xz) / max(uKeyDir.y, 0.35), 0.25, 2.2);
  vec3 deep = mix(vec3(0.003, 0.018, 0.052), vec3(0.014, 0.042, 0.056), dull);
  vec3 blue = mix(vec3(0.007, 0.092, 0.172), vec3(0.044, 0.152, 0.166), dull);
  vec3 body = mix(deep, blue, clamp(lift * 0.6 + 0.4 * cosV, 0.0, 1.0)) * light * mix(1.0, face, 0.85) * mix(0.62, 1.12, lift);
  float toward = ss(-0.3, 0.95, dot(along, normalize(uKeyDir.xz + vec2(1e-4))));
  float thin = lift * lift * (0.2 + 0.8 * ss(0.0, 0.30, dot(slope, along)));
  body += vec3(0.012, 0.290, 0.215) * thin * mix(0.35, 1.0, max(high, dull)) * (uAmb * 1.1 + key * (0.07 + 0.42 * toward));
  body *= uSeasonTint.rgb;
  body = mix(body, vec3(dot(body, vec3(0.2, 0.5, 0.3))), 0.35 * night);   // moonlight carries little colour
  vec3 col = mix(body, refl * open, fres);

  col += uSunCol * (sun * clear * shade * 0.55 * glitter(rd, stageSunDir(), slope, var, cosV));
  // A low sun also fills the faces beside its path, which would read as black humps against it.
  col += uSunCol * (sun * clear * shade * (1.0 - high) * 1.6 * glitter(rd, stageSunDir(), slope * 0.4, var + 0.045, cosV));
  col += mix(uMoonCol, vec3(dot(uMoonCol, vec3(0.34))), 0.55) * (night * clear * 6.0 * glitter(rd, stageMoonDir(), slope, var + 0.0015, cosV));

  // Whitecaps: only where trains converge into a steep crest, torn into lace.
  // Windrows: old foam drawn out along the wind in thin parallel lines.
  float cap = ss(0.0, 0.85, crest - mix(0.52, 0.0, pow(wind, 0.75)) + (gust - 0.5) * 0.4);
  vec2 lane = vec2(p.x * 0.85 - p.y * 0.53, p.x * 0.53 + p.y * 0.85);
  float row = ss(0.60, 0.95, on(vec2(lane.x * 1.7 + warp.x * 0.8, lane.y * 0.11 + uTime * 0.008)));
  row *= (0.16 + 0.6 * wind) * (1.0 - 0.6 * lift) * (1.0 - ss(0.25, 1.0, foot.x));
  if (cap + row > 0.01) {
    vec2 fpv = p + uTime * vec2(0.03, -0.05);
    float web = 1.0 - abs(on(fpv * vec2(5.0, 7.0) + warp * 2.6) * 2.0 - 1.0);
    float fine = 1.0 - abs(on(fpv * vec2(13.0, 18.0) - warp * 4.0) * 2.0 - 1.0);
    float lace = mix(web * 0.85 + fine * 0.15, 0.5, ss(0.02, 0.10, foot.x));
    float foam = ss(0.34, 1.66, lace + cap * 1.05) * ss(0.0, 0.25, cap);
    row *= ss(0.30, 0.85, lace) * ss(0.35, 0.75, on(p * 0.17 + 3.0));
    vec3 white = vec3(0.86, 0.93, 0.96) * (uAmb * mix(0.8, 1.15, dull) + key * (0.08 + 0.17 * max(dot(n, uKeyDir), 0.0)));
    col = mix(col, white * (0.72 + 0.5 * lace), clamp(foam + row, 0.0, 0.92));
  }

  // Marine aerial perspective. Clear air keeps a crisp darker sea line; fog closes it.
  float murk = uAtmosphereExt.x;
  float air = 1.0 - exp(-t * pow(2.2 / ro.y, 0.7) * (0.0042 + 0.045 * murk));
  return mix(col, stageHaze(rd) + uGlow * 0.08, air * mix(0.80, 1.0, ss(0.0, 0.6, murk)));
}

vec3 sea(vec3 ro, vec3 rd, float wind){
  float ry = min(rd.y, -1e-4), px = pxWorld(1.0);
  vec2 along = normalize(rd.xz), across = vec2(-along.y, along.x);
  // Swells settle towards the horizon, so far crests melt into the mist instead of standing out as humps.
  float swellGain = mix(${glf(OCEAN_SWELL_GAIN[0])}, ${glf(OCEAN_SWELL_GAIN[1])}, wind) * mix(0.40, 1.0, ss(0.02, 0.22, -ry));

  // Relief: march the swell slab. Trains the pixel cannot resolve are flattened
  // first, so the slab thins out and the bounded step count holds to the horizon.
  float t = ro.y / -ry, amp[${OCEAN_SWELLS}], total = 0.0;
  vec2 foot = vec2(t * px / -ry, t * px);
  for (int i = 0; i < ${OCEAN_SWELLS}; i++) {
    vec2 k = WAVE[i].xy;
    amp[i] = GROUP[i].w * swellGain * resolved(length(vec2(dot(k, along), dot(k, across)) * foot));
    total += amp[i];
  }
  if (total > 0.004) {
    float t0 = (ro.y - total * (1.0 - CREST_MEAN)) / -ry;
    float dt = total * 0.87 / -ry / 30.0;
    float g0 = 1e3, g1 = 1e3, ta = t0, tb = t0;
    for (int i = 0; i < ${OCEAN_MARCH_STEPS}; i++) {
      g1 = ro.y + ry * tb - swell(rd.xz * tb, amp);
      if (g1 < 0.0) break;
      ta = tb; g0 = g1;
      tb += max(g1 / (0.55 - ry), dt);
    }
    if (g1 < 0.0) for (int i = 0; i < 3; i++) {
      float tm = mix(ta, tb, clamp(g0 / max(g0 - g1, 1e-6), 0.04, 0.96));
      float gm = ro.y + ry * tm - swell(rd.xz * tm, amp);
      if (gm < 0.0) { tb = tm; g1 = gm; } else { ta = tm; g0 = gm; }
    }
    t = mix(ta, tb, clamp(g0 / max(g0 - g1, 1e-6), 0.0, 1.0));
  }
  return surface(ro, rd, t, wind, swellGain);
}

void main(){
  float elev = uWin.w;
  vec3 rd = viewRay(viewQ(), mix(0.02, 0.14, elev));
  vec3 ro = vec3(0.0, mix(2.2, 5.6, elev), 0.0);
  float wind = clamp((uWindVec.z - 2.0) / 20.0, 0.0, 1.0);
  // One pixel of coverage across the horizon keeps it steady while it scrolls.
  float cover = clamp(0.5 - rd.y / pxWorld(1.0), 0.0, 1.0);
  vec3 col = vec3(0.0);
  if (cover < 1.0) {
    vec3 up = vec3(rd.x, max(rd.y, 0.0), rd.z);
    col = sampleStageSkyLinear(up);
    col = mix(col, stageHaze(rd) + uGlow * 0.08, exp(-up.y * 60.0) * 0.65);
  }
  if (cover > 0.0) col = mix(col, sea(ro, rd, wind), cover);
  fragColor = finish(stageWeather(col, 0.0));
}
`;
