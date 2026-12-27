// Sky and distant hills for the gallery "gyeonghoeru" ground: the shared
// backdrop sky behind layered painted ranges, drawn as a full-screen pass.
import { FRAG_HEAD } from './ground-gyeonghoeru-shaders.ts';

// ---- sky and distant hills -------------------------------------------------

export const SKY_VERT = `#version 300 es
precision highp float;
layout(location = 0) in vec2 aPos;
out vec2 vNdc;
void main(){ vNdc = aPos; gl_Position = vec4(aPos, 0.99999, 1.0); }
`;

const FAR_GLSL = `
uniform vec3 uCamF, uCamR, uCamU;
uniform vec2 uCamTan;
float edgeAA(float d, float px){ return clamp(d / px + 0.5, 0.0, 1.0); }
float ridged(float x){ return 1.0 - abs(2.0 * vn(vec2(x, 0.37 * x)) - 1.0); }

// One belt of woodland on the line base, in azimuth / elevation-tangent units.
vec3 woods(vec3 col, float a, float y, float base, float crowns, float tall, float clearing, float seed, vec3 lit, vec3 dark, float px){
  if (y > base + tall * 1.15 || y < base - tall * 0.5) return col;
  float stand = ss(clearing, clearing + 0.34, vn(vec2(a * 6.5 + seed, seed)));
  float x = a * crowns + seed, h = 0.0;
  for (int k = 0; k < 2; k++) {
    float u = x + 0.5 * float(k), r = hash21(vec2(floor(u) + 0.5, seed + float(k))), b = fract(r * 57.31);
    float s = 2.0 * abs(fract(u) - 0.5);
    h = max(h, (0.42 + 0.58 * r) * sqrt(max(1.0 - pow(s, mix(1.3, 1.9, b)), 0.0)));
  }
  float leaf = vn(vec2(x * 4.3, y * crowns * 4.3));
  float top = tall * (h * (0.35 + 0.65 * stand) + 0.34 * (leaf - 0.5)) * ss(0.0, 0.25, stand);
  float d = base + top - y;
  vec3 crown = mix(lit, dark, clamp(1.7 * d / tall + 0.9 * (0.5 - leaf), 0.0, 1.0));
  return mix(col, crown, edgeAA(d, px) * ss(-0.45, -0.10, (y - base) / tall));
}

float azGauss(float a, float c, float w){ float d = mod(a - c + 3.14159265, 6.2831853) - 3.14159265; return exp(-d * d / (w * w)); }

// far granite peaks: Bugaksan to the north, Inwangsan to the west, Namsan to the south
float peakMass(float a){
  float h = 0.034 + 0.008 * sin(2.0 * a + 0.4);
  h += 0.112 * azGauss(a, 0.12, 0.19) + 0.048 * azGauss(a, 0.46, 0.13) + 0.098 * azGauss(a, -1.15, 0.21) + 0.050 * azGauss(a, -0.70, 0.17);
  h += 0.050 * azGauss(a, 3.00, 0.33) + 0.030 * azGauss(a, 1.50, 0.33);
  return h;
}
float peaks(float a){
  float h = peakMass(a);
  h += 0.022 * (ridged(a * 11.0) - 0.5) + 0.010 * (ridged(a * 37.0 + 3.0) - 0.5) + 0.0032 * (ridged(a * 120.0) - 0.5);
  return h;
}
// a nearer, lower range standing in front of the peaks' feet
float ridge2Mass(float a){
  return 0.022 + 0.004 * sin(2.6 * a + 1.3) + 0.040 * azGauss(a, 0.35, 0.25) + 0.034 * azGauss(a, -0.85, 0.30) + 0.030 * azGauss(a, 2.60, 0.40);
}
float ridge2(float a){
  return ridge2Mass(a) + 0.008 * (ridged(a * 17.0 + 5.0) - 0.5) + 0.003 * (ridged(a * 61.0 + 1.0) - 0.5) + 0.0012 * (ridged(a * 190.0) - 0.5);
}

// One painted range below its crest h0 (dh: slope of its smooth mass): spurs folding down the fall
// line with a sunward and a shaded side, forest in the folds, granite on the crests and outcrops,
// a snow cap in winter, then its own aerial haze.
vec3 rangeShade(float a, float y, float h0, float dh, float seed, float rockAmt, vec3 hazeCol, float hazeK){
  float below = max(h0 - y, 0.0);
  float gully = vn(vec2(a * 46.0 + below * 60.0 + seed, below * 34.0)) - 0.5;
  float slope = clamp(dh * 4.0, -0.7, 0.7) * (1.0 - 0.55 * ss(0.0, 0.07, below));
  float sx = a * 52.0 + seed * 7.0 + clamp(dh * 6.0, -3.0, 3.0) * below * 140.0;
  float sv = below * 16.0, se = 0.18;
  float spur = (vn(vec2(sx + se, sv)) - vn(vec2(sx - se, sv))) / (2.0 * se);
  spur += 0.5 * (vn(vec2(sx * 2.3 + 0.4, sv * 2.0 + 7.0)) - vn(vec2(sx * 2.3 - 0.4, sv * 2.0 + 7.0))) / 0.8;
  float fold = clamp(spur * 0.45, -0.85, 0.85) * ss(0.0, 0.008, below);
  vec3 n = normalize(vec3(0.0, 0.55, 0.0) - vec3(sin(a), 0.0, cos(a)) * 0.6 - vec3(cos(a), 0.0, -sin(a)) * (slope + fold));
  float kd = dot(n, uKeyDir);
  float face = clamp(ss(-0.30, 0.50, kd) + 0.18 * gully, 0.0, 1.0);
  face = clamp(face + 0.35 * ss(0.005, 0.0, below) * ss(0.0, 0.4, kd), 0.0, 1.2);
  // bare granite: the crest line, ribs where a spur turns sunward, and scattered outcrops
  float outcrop = ss(0.56, 0.74, vn(vec2(a * 120.0 + seed * 3.0, below * 120.0))) * ss(0.045, 0.0, below);
  float rib = ss(0.25, 0.6, fold) * ss(0.03, 0.0, below);
  float crest = ss(0.008, 0.0, below) * ss(0.45, 0.70, vn(vec2(a * 64.0 + seed, 1.0)));
  float rock = clamp((max(outcrop, crest * 0.8) + 0.5 * rib) * rockAmt, 0.0, 1.0);
  float rust = ss(0.48, 0.72, vn(vec2(a * 70.0 + seed, below * 90.0 + seed)));
  vec3 litF = mix(vec3(0.15, 0.24, 0.11), vec3(0.46, 0.24, 0.08), rust * lSeason.z * 0.65);
  litF = mix(litF, vec3(0.28, 0.23, 0.18), lSeason.x * 0.65);
  vec3 shadeF = mix(vec3(0.05, 0.10, 0.08), vec3(0.09, 0.08, 0.08), lSeason.x * 0.5) * (lSky * 1.4 + lKey * 0.12);
  vec3 forest = mix(shadeF, litF * (lKey * (0.15 + 1.2 * face) + lSky * 0.6), ss(0.1, 0.9, face));
  vec3 granite = vec3(0.50, 0.46, 0.41) * (lKey * (0.10 + 0.95 * face) + lSky * 0.45) * (0.8 + 0.4 * gully);
  vec3 body = mix(forest, granite, rock);
  float snow = lSeason.y * ss(0.035, 0.012, below + 0.01 * gully) * ss(0.03, 0.07, h0);
  body = mix(body, vec3(0.90, 0.93, 0.97) * (lKey * (0.15 + 1.1 * face) + lSky * 0.8), snow);
  float hk = clamp(hazeK + 0.3 * clamp(uHaze * 0.5, 0.0, 1.0), 0.0, 1.0);
  hk = mix(hk, min(1.0, hk * 1.5 + 0.06), 0.4 * ss(0.0, 0.06, below));
  return mix(body, hazeCol, hk);
}
float hills(float a){
  return 0.015 + 0.008 * sin(3.1 * a + 1.0) + 0.005 * sin(7.3 * a + 2.0) + 0.003 * (ridged(a * 19.0) - 0.5) + 0.010 * azGauss(a, 0.05, 0.5);
}

vec3 farScene(vec3 rd, float px){
  vec3 wd = toWorld(rd);
  vec3 col = sampleStageSkyLinear(vec3(wd.x, max(wd.y, 0.0005), wd.z));
  float hw = 1.0 - ss(0.004, mix(0.085, 0.13, clamp(uHaze * 0.5, 0.0, 1.0)), rd.y);
  col = mix(col, mix(uGroundFog.rgb, stageHaze(rd) + uGlow * 0.06, hw), hw * 0.85);
  float hz = length(rd.xz), y = rd.y / hz, a = atan(rd.x, rd.z);
  float aK = atan(uKeyDir.x, uKeyDir.z);
  float toSun = 0.5 + 0.5 * cos(a - aK);
  vec3 glow = uGlow * lLow * pow(toSun, 6.0);
  if (y < 0.20) {
    // peaks, then a nearer ridge in front of their feet: each range has its own palette (shaded
    // forest folds, lit forest, granite on the crests and outcrops) and its own depth of haze
    float h0 = peaks(a);
    float below = max(h0 - y, 0.0);
    float e = 0.004 + 2.2 * below;
    vec3 hazeCol = mix(sampleStageSkyLinear(vec3(wd.x, 0.04, wd.z)), lMist, 0.45) + glow * 0.4;
    vec3 farHill = rangeShade(a, y, h0, (peakMass(a + e) - peakMass(a - e)) / (2.0 * e), 0.0, ss(0.04, 0.09, h0), hazeCol, 0.17);
    col = mix(col, farHill, edgeAA(h0 - y, px));
    float hr = ridge2(a), br = max(hr - y, 0.0), er = 0.004 + 2.2 * br;
    vec3 ridgeCol = rangeShade(a, y, hr, (ridge2Mass(a + er) - ridge2Mass(a - er)) / (2.0 * er), 9.0, 0.25, hazeCol, 0.09);
    ridgeCol = woods(ridgeCol, a, y, hr - 0.0012, 150.0, 0.0030, 0.30, 5.0, mix(ridgeCol, hazeCol, 0.10), mix(ridgeCol * 0.7, hazeCol, 0.25), px);
    col = mix(col, ridgeCol, edgeAA(hr - y, px));
    // wooded middle hills with autumn stands, nearer and more saturated
    float h1 = hills(a);
    float e1 = 0.004 + 2.2 * max(h1 - y, 0.0), dh1 = (hills(a + e1) - hills(a - e1)) / (2.0 * e1);
    vec3 n1 = normalize(vec3(0.0, 0.6, 0.0) - vec3(sin(a), 0.0, cos(a)) * 0.6 - vec3(cos(a), 0.0, -sin(a)) * dh1 * 12.0);
    float f1 = ss(-0.2, 0.5, dot(n1, uKeyDir));
    float patchA = vn(vec2(a * 30.0, y * 120.0)), patchB = vn(vec2(a * 85.0 + 4.0, y * 300.0));
    vec3 pineC = vec3(0.07, 0.16, 0.08), fallC = mix(vec3(0.62, 0.30, 0.08), vec3(0.75, 0.55, 0.10), patchB);
    vec3 foliage = mix(pineC, mix(vec3(0.16, 0.30, 0.10), fallC, lSeason.z), ss(0.45, 0.70, patchA));
    foliage = mix(foliage, vec3(0.30, 0.27, 0.24), lSeason.x * 0.6);
    foliage = mix(foliage, vec3(0.80, 0.84, 0.92), lSeason.y * 0.6);
    vec3 hillLit = foliage * (lKey * (0.2 + 1.2 * f1) + lSky * 0.6);
    float deep = 1.0 - exp(-950.0 * 0.0015 * (1.0 + lLow));
    vec3 midHill = mix(hillLit, lMist + glow * 0.5, deep * (0.75 + 0.25 * ss(0.0, 0.03, h1 - y)));
    vec3 crownLit = mix(midHill, lMist, 0.1), crownDark = mix(midHill * 0.65, lSlate * 0.6, 0.3);
    midHill = mix(midHill, crownDark, 0.35 * ss(0.4, 0.8, patchB));
    col = woods(col, a, y, h1 - 0.002, 95.0, 0.006, 0.12, 11.0, crownLit, crownDark, px);
    col = mix(col, midHill, edgeAA(h1 - y, px));
    // the city floor between the hills and the palace groves
    float h2 = 0.004 + 0.002 * sin(5.0 * a + 0.3);
    vec3 low = mix(lMist, foliage * (lSky * 0.8 + lKey * 0.4), 0.30);
    col = woods(col, a, y, h2, 60.0, 0.007, 0.30, 23.0, mix(low, crownLit, 0.5), mix(low, crownDark, 0.6), px);
    col = mix(col, low, edgeAA(h2 - y, px));
  }
  if (rd.y > 0.0) col += sunMoon(wd) * (1.0 - edgeAA(max(peaks(a), ridge2(a)) - y, px));
  return col;
}
`;

export const SKY_FRAG = FRAG_HEAD + FAR_GLSL + `
in vec2 vNdc;
out vec4 outColor;
void main(){
  lookSetup();
  vec3 rd = normalize(uCamF + uCamR * vNdc.x * uCamTan.x + uCamU * vNdc.y * uCamTan.y);
  if (uMirror > 0.5) rd.y = -rd.y;
  vec3 col = farScene(rd, uFrame.x / max(length(rd.xz), 0.2));
  outColor = uMirror > 0.5 ? vec4(encodeRefl(col), 1.0) : finish(col);
}
`;
