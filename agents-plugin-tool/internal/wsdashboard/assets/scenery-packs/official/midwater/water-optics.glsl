// viewQ() framing of the production stage, plus pitch and dome-port widening.
vec3 bwRay(vec2 q){
  vec3 r = normalize(vec3(q.x * uCam.y, (q.y - uCam.z) * uCam.y, F));
  float c = cos(uCam.x), s = sin(uCam.x);
  return vec3(r.x, r.y * c + r.z * s, r.z * c - r.y * s);
}
vec3 bwTone(vec3 col){ col = aces(max(col, vec3(0.0)) * 0.95); return pow(col, vec3(0.92)) * 0.9; }

const vec3 BW_K = vec3(0.46, 0.105, 0.068);     // Beer-Lambert extinction per metre
const vec3 BW_ALB = vec3(0.13, 0.60, 0.68);     // in-scatter tint: coastal turquoise
struct BwLight { vec3 dir; vec3 col; float up; float clear; float night; };
BwLight bwLight(){
  vec3 s = stageSunDir(), m = stageMoonDir();
  BwLight L;
  L.night = clamp(uMisc.y, 0.0, 1.0);
  float sw = ss(-0.05, 0.10, s.y) * (1.0 - L.night);
  float mw = ss(-0.04, 0.08, m.y) * L.night;
  L.dir = normalize(mix(s, m, mw / (sw + mw + 1e-4)) + vec3(0.0, 1e-3, 0.0));
  float sunLum = dot(uSunCol, vec3(0.2126, 0.7152, 0.0722));
  L.col = uSunCol * sw / (1.0 + 0.6 * sunLum) + uMoonCol * mw * 0.30;
  L.up = max(L.dir.y, 0.0);
  L.clear = (1.0 - 0.82 * clamp(uAtmosphereExt.y, 0.0, 1.0)) * exp(-1.1 * max(uAtmosphereExt.x, 0.0));
  return L;
}
vec3 bwSurfaceE(BwLight L){
  float direct = (0.35 + 0.65 * sqrt(L.up)) * ss(-0.02, 0.10, L.up) * L.clear;
  vec3 skyFill = (uAmb * 0.95 + uZen * 0.30) * mix(1.0, 0.35, L.night);
  return L.col * direct + skyFill + vec3(0.005, 0.080, 0.074) * L.night;
}
vec3 bwShaftTint(BwLight L){ return mix(BW_ALB, vec3(0.62, 0.80, 0.88), L.night); }
vec3 bwLightInWater(BwLight L){ return refract(-L.dir, vec3(0.0, 1.0, 0.0), 0.7502); }
// Radiance of the open water column seen along rd from depth D: brighter looking
// up toward the lit surface, darker looking down, a forward-scatter glow around
// the refracted light.
vec3 bwVolume(vec3 rd, float D, vec3 E, BwLight L){
  float dEff = max(D - rd.y * 3.5, 0.0) + 0.25;
  vec3 k = BW_K + vec3(0.02, 0.035, 0.05) * clamp(uWeatherEnv.z + 0.6 * uWeatherEnv.x, 0.0, 1.0);
  vec3 deep = mix(vec3(0.0035, 0.011, 0.040), vec3(0.0020, 0.017, 0.025), L.night);
  float fwd = pow(max(dot(rd, -bwLightInWater(L)), 0.0), 5.0) * L.clear;
  return E * BW_ALB * (0.62 + 0.55 * fwd) * exp(-k * dEff) + deep;
}
float bwCaustic(vec2 p, float t){
  vec2 w = vec2(vn(p * 0.7 + vec2(t * 0.11, 0.0)), vn(p * 0.7 + vec2(4.3, -t * 0.09))) - 0.5;
  vec2 r = p + w * 1.7;
  float a = 1.0 - abs(2.0 * vn(r * 1.9 + vec2(0.0, t * 0.21)) - 1.0);
  float b = 1.0 - abs(2.0 * vn(r * 3.3 - vec2(t * 0.17, 0.0) + 9.1) - 1.0);
  return pow(a, 6.0) * 0.60 + pow(b, 8.0) * 0.40 + pow(a * b, 3.0) * 0.45;
}
