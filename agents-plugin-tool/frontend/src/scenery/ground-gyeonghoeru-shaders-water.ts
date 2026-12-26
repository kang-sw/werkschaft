// Water and precipitation shaders for the gallery "gyeonghoeru" ground; they
// share the scene-frame head of ground-gyeonghoeru-shaders.ts.
import { FRAG_HEAD } from './ground-gyeonghoeru-shaders.ts';

// ---- water ------------------------------------------------------------------

export const WATER_VERT = `#version 300 es
precision highp float;
layout(location = 0) in vec2 aPos;
uniform mat4 uViewProj;
out vec3 vPos;
void main(){
  vPos = vec3(aPos.x, 0.0, aPos.y);
  gl_Position = uViewProj * vec4(vPos, 1.0);
}
`;

export const WATER_FRAG = FRAG_HEAD + `
in vec3 vPos;
out vec4 outColor;

// height gradient of the water surface: slow swell, wind ripples, rain rings
vec2 ripple(vec2 w, float dist, float fp){
  float t = uTime, wind = length(uWind);
  vec2 dir = wind > 0.01 ? uWind / wind : vec2(0.8, 0.6);
  float calm = 0.35 + 0.65 * ss(0.0, 8.0, wind);
  vec2 g = vec2(0.0);
  // fine ripples fade where a pixel spans most of their wavelength (grazing, narrow views) instead of aliasing into steps
  float fade = ss(140.0, 25.0, dist) * ss(0.25, 0.06, fp);
  // each swell fades once a pixel spans a tenth of its wavelength, so no band packs into a sawtooth
  g += dir * cos(dot(w, dir) * 0.9 - t * 1.1) * 0.25 * ss(1.0, 0.5, fp);
  g += vec2(dir.y, -dir.x) * cos(dot(w, vec2(dir.y, -dir.x)) * 1.7 + t * 0.8) * 0.12 * ss(0.55, 0.25, fp);
  vec2 q = w * 1.3 + dir * t * 0.35;
  float e = 0.35;
  g += vec2(vn(q + vec2(e, 0.0)) - vn(q - vec2(e, 0.0)), vn(q + vec2(0.0, e)) - vn(q - vec2(0.0, e))) * 1.6 * fade;
  g *= calm;
  float rain = uWeatherEnv.z;
  if (rain > 0.01 && dist < 60.0) {
    vec2 cell = floor(w / 0.9), f = fract(w / 0.9) - 0.5;
    float hsh = hash21(cell), ph = fract(t * 0.9 + hsh);
    vec2 c = f - (vec2(hash21(cell + 3.1), hash21(cell + 7.7)) - 0.5) * 0.6;
    float r = length(c), ring = sin((r - ph * 0.55) * 60.0) * ss(0.1, 0.0, abs(r - ph * 0.55)) * (1.0 - ph);
    g += c / max(r, 1e-3) * ring * 2.5 * rain * ss(60.0, 10.0, dist) * step(hsh, 0.25 + 0.6 * rain);
  }
  return g;
}

void main(){
  lookSetup();
  vec3 p = vPos;
  vec3 V = p - uEye; float dist = length(V); V /= dist;
  vec2 fw = fwidth(p.xz);
  vec2 g = ripple(p.xz, dist, max(fw.x, fw.y));
  float ice = lSeason.x * ss(0.3, 0.7, uWeatherEnv.y);
  g *= 1.0 - 0.85 * ice;
  vec3 N = normalize(vec3(-g.x * 0.045, 1.0, -g.y * 0.045));
  float cosi = max(dot(-V, N), 0.0);
  float R = mix(0.42, 1.0, pow(1.0 - cosi, 3.0));
  vec2 uv = gl_FragCoord.xy / uRes;
  // the reflection is the scene drawn mirrored from this very camera: offset it by the ripples
  // mostly vertical: seen at a grazing angle the ripples stretch the image down, and a sideways
  // wobble would zigzag every upright edge
  vec2 off = vec2(N.x * 0.35, N.z) * (0.11 / (1.0 + 0.06 * dist)) * vec2(1.0, uRes.x / uRes.y);
  // Blur: a texel or so at the waterline, stretched vertically the further the reflected
  // surface stands above the water (its height is kept in the reflection's alpha), so the
  // bank stays crisp where it meets its image and tall things smear into streaks.
  vec2 tx = uFrame.y / uRes;
  vec2 c0 = clamp(uv + off, vec2(0.001), vec2(0.999));
  float hgt = texture(uRefl, c0).a * 40.0;
  float L2 = hgt / max(-V.y, 0.02), spread = L2 / (dist + L2);
  float wind = length(uWind), stir = 0.45 + 0.55 * ss(0.0, 8.0, wind);
  // a reflection drawn without multisampling (uFrame.z = 1) gets a slightly wider kernel over its stair-stepped edges
  float rv = tx.y * (0.8 + 0.4 * uFrame.z + 1.5 * (1.0 - cosi)) + spread * 0.014 * stir + ice * 0.01;
  float rh = tx.x * (1.0 + 0.4 * uFrame.z) + spread * 0.003 * stir;
  vec3 refl = vec3(0.0); float wsum = 0.0;
  for (int k = -3; k <= 3; k++) {
    float fk = float(k), wk = exp(-fk * fk * 0.25);
    // fixed taps spread a little sideways too: a soft 2D kernel, no per-pixel pattern
    vec2 o = vec2(0.7 * rh * sin(fk * 2.1), fk * rv / 3.0);
    refl += decodeRefl(texture(uRefl, clamp(c0 + o, vec2(0.001), vec2(0.999))).rgb) * wk;
    wsum += wk;
  }
  refl /= wsum;
  // far water at a grazing angle picks up more of the open sky
  vec3 Rw = reflect(V, N);
  vec3 skyR = sampleStageSkyLinear(toWorld(vec3(Rw.x, max(Rw.y, 0.01), Rw.z)));
  refl = mix(refl, skyR, ss(60.0, 260.0, dist) * 0.2);
  vec3 K = uKeyDir;
  float sh = hallShadow(p, K);
  // a dark, faintly green body: the old pond is deep and still
  vec3 body = mix(vec3(0.010, 0.040, 0.045), vec3(0.020, 0.055, 0.040), ss(-30.0, 30.0, p.x)) * (lSky * 2.4 + lKey * 0.6 * sh);
  vec2 q = p.xz;
  float shore = min(min(q.x - POND.x, POND.y - q.x), min(q.y - POND.z, POND.w - q.y));
  body *= mix(0.6, 1.0, ss(0.0, 6.0, shore));
  vec3 tint = mix(vec3(0.80, 0.93, 0.95), vec3(0.92, 0.96, 0.97), cosi);
  vec3 col = body * (1.0 - R) + refl * R * tint * 0.92;
  // At steep angles the smooth reflection sees almost only the dark zenith.
  // Scatter some sky light and a longer, broken trail from the lit colonnade
  // on the steeper wave faces. Project back into the actual mirrored scene so
  // gaps, occluders and the positions of the lights follow the camera.
  float night = ss(0.45, 1.0, uMisc.y) * (1.0 - ice) * ss(0.13, 0.29, -V.y);
  if (night > 0.0) {
    float range = max(length(uEye.xz) - HALL.y, 1.0);
    float crest = vn(vec2(p.x * 4.6, length(p.xz) * 12.0) + g * 2.4 + uTime * vec2(0.3, -1.2));
    float slope = dot(g, V.xz);
    vec2 ray = normalize(Rw.xz);
    vec2 target = uEye.xz + ray * range;
    float height = clamp(4.0 + 7.0 * slope + 4.0 * (crest - 0.5), 0.0, UPPER_TOP);
    vec4 clip = uViewProj * vec4(target.x, -height, target.y, 1.0);
    vec2 tap = 0.5 + 0.5 * clip.xy / max(clip.w, 0.001);
    vec3 lights = decodeRefl(textureLod(uRefl, clamp(tap, 0.0, 1.0), 0.0).rgb);
    float trail = ss(0.42, 0.87, crest + 0.3 * slope) * ss(0.76, 0.20, -V.y);
    float edge = max(abs(tap.x - 0.5), abs(tap.y - 0.5));
    float scatter = trail * ss(0.5, 0.47, edge) * stir;
    col += night * mix(lSky * (0.12 + 0.10 * crest), lights * 0.58, scatter);
  }
  // glints of the sun on the ripples
  vec3 H = reflect(V, N);
  float glint = pow(max(dot(H, K), 0.0), 380.0) * 3.5 + pow(max(dot(H, K), 0.0), 40.0) * 0.08;
  col += uKeyCol * 0.25 * glint * sh * (1.0 - ice);
  // night: the islet's waterline floodlights (one every 3.6 m, 0.5 m off the wall) glitter warm
  // on the ripples just off the stone and pool faintly at its foot
  vec2 qa = abs(q), qe = qa - ISLAND;
  float qo = max(qe.x, qe.y);
  if (uMisc.y > 0.02 && qo > -0.5 && qo < 6.0) {
    bool sx = qe.x > qe.y;
    // the same fixture as the wall's scallop above it: slot, offset and brightness
    float fid = floor((sx ? q.y : q.x) / 3.6 + 0.5);
    vec2 fh = fixtureHash(fid, sx ? vec2(sign(q.x), 0.0) : vec2(0.0, sign(q.y)));
    float fl = fid * 3.6 + (fh.y - 0.5) * 0.7;
    vec3 fx = sx ? vec3(sign(q.x) * (ISLAND.x + 0.5), 0.15, fl) : vec3(fl, 0.15, sign(q.y) * (ISLAND.y + 0.5));
    vec3 Lf = fx - p; float lf = length(Lf); Lf /= lf;
    float sp = pow(max(dot(H, Lf), 0.0), 90.0);
    col += vec3(1.0, 0.66, 0.34) * ss(0.02, 0.45, uMisc.y) * (1.0 - ice) * (0.65 + 0.7 * fh.x) * (sp * 1.6 + 0.06 * ss(1.6, 0.0, lf)) / (1.0 + 0.6 * lf * lf);
  }
  // ice: pale, rough and snow-dusted
  vec3 iceCol = mix(vec3(0.55, 0.62, 0.70), vec3(0.85, 0.88, 0.93), uWeatherEnv.y * (0.6 + 0.4 * vn(q * 0.35))) * (lSky * 0.95 + lKey * (0.1 + 0.9 * max(K.y, 0.0)) * sh);
  col = mix(col, mix(iceCol, refl * 0.5, 0.25), ice * 0.9);
  col = air(col, V, dist);
  outColor = finish(col);
}
`;

// ---- precipitation ---------------------------------------------------------

export const PRECIP_VERT = `#version 300 es
precision highp float;
uniform mat4 uViewProj;
uniform vec3 uEye;
uniform vec3 uCamF;
uniform vec4 uPrecip; // type, intensity, time, unused
uniform vec2 uWind;
out vec2 vUv;
out float vAlpha;
void main(){
  vec2 corners[6] = vec2[6](vec2(-1,-1), vec2(1,-1), vec2(1,1), vec2(-1,-1), vec2(1,1), vec2(-1,1));
  vec2 q = corners[gl_VertexID];
  float seed = float(gl_InstanceID) + 1.0, t = uPrecip.z;
  vec3 r3 = fract(seed * vec3(0.8191725, 0.6710436, 0.5497005));
  bool snow = uPrecip.x > 1.5;
  float speed = snow ? 1.4 : 17.0;
  vec3 f = normalize(vec3(uCamF.x, 0.0, uCamF.z)), s = vec3(f.z, 0.0, -f.x);
  float z = 1.5 + 38.0 * r3.z;
  vec3 pos = uEye + f * z + s * (r3.x - 0.5) * z * 1.6;
  pos.y += mod(r3.y * 26.0 - t * speed, 26.0) - 9.0;
  pos.xz += uWind * mod(r3.y * 3.0 + t, 3.0) * 0.10;
  pos.x += snow ? sin(t * 0.6 + seed) * 0.35 : 0.0;
  float radius = snow ? 0.03 + 0.02 * r3.x : 0.011;
  vec3 along = snow ? vec3(0.0, radius, 0.0) : vec3(-uWind.x * 0.004, 0.26, -uWind.y * 0.004);
  pos += s * radius * q.x + along * q.y;
  gl_Position = uViewProj * vec4(pos, 1.0);
  vUv = q;
  vAlpha = uPrecip.y * (1.0 - smoothstep(26.0, 40.0, z)) * (snow ? 0.8 : 0.42);
}
`;

export const PRECIP_FRAG = FRAG_HEAD + `
uniform vec4 uPrecip;
in vec2 vUv;
in float vAlpha;
out vec4 outColor;
void main(){
  lookSetup();
  float shape = uPrecip.x > 1.5 ? 1.0 - ss(0.25, 1.0, length(vUv)) : (1.0 - ss(0.2, 1.0, abs(vUv.x))) * (1.0 - abs(vUv.y) * 0.5);
  float alpha = shape * vAlpha;
  if (alpha < 0.005) discard;
  vec3 light = uAmb * 0.65 + uKeyCol * 0.4 + mix(vec3(0.16), vec3(0.04, 0.06, 0.11), uMisc.y) + uWeatherEnv.w * vec3(0.6, 0.7, 1.0);
  outColor = vec4(finish(light).rgb, alpha);
}
`;
