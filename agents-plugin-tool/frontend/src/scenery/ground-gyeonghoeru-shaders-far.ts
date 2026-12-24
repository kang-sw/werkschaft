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
    // peaks: their own sunward and shaded flanks, granite showing high up, deep in the mist
    float h0 = peaks(a);
    // flank light from the smooth mountain mass only (the ridged creases would stripe it). The
    // slope is sampled wider the further below the ridge, so a flank's light is crisp at the
    // crest and spreads into soft shoulders lower down instead of running as a full-height slab.
    float below = max(h0 - y, 0.0);
    float e = 0.004 + 2.2 * below, dh = (peakMass(a + e) - peakMass(a - e)) / (2.0 * e);
    // shallow gullies down the flanks break the masses without hard vertical edges
    float gully = vn(vec2(a * 46.0 + below * 60.0, below * 34.0)) - 0.5;
    float slope = clamp(dh * 4.0, -0.7, 0.7) * (1.0 - 0.55 * ss(0.0, 0.07, below));
    // spurs running down from the crest, slanting with the mountain's fall line: each has a sunward
    // and a shaded side, so the flanks read as folded rock and forest instead of a smooth mass
    float sx = a * 52.0 + clamp(dh * 6.0, -3.0, 3.0) * below * 140.0;
    float sv = below * 16.0, se = 0.18;
    float spur = (vn(vec2(sx + se, sv)) - vn(vec2(sx - se, sv))) / (2.0 * se);
    spur += 0.5 * (vn(vec2(sx * 2.3 + 0.4, sv * 2.0 + 7.0)) - vn(vec2(sx * 2.3 - 0.4, sv * 2.0 + 7.0))) / 0.8;
    float fold = clamp(spur * 0.45, -0.85, 0.85) * ss(0.0, 0.008, below);
    vec3 n = normalize(vec3(0.0, 0.55, 0.0) - vec3(sin(a), 0.0, cos(a)) * 0.6 - vec3(cos(a), 0.0, -sin(a)) * (slope + fold));
    float face = clamp(ss(-0.30, 0.50, dot(n, uKeyDir)) + 0.18 * gully, 0.0, 1.0);
    // the sunward lip of the crest catches a bright edge
    face = clamp(face + 0.35 * ss(0.005, 0.0, below) * ss(0.0, 0.4, dot(n, uKeyDir)), 0.0, 1.2);
    float rock = ss(0.58, 0.78, vn(vec2(a * 120.0, below * 120.0))) * ss(0.03, 0.0, below - 0.004) * ss(0.04, 0.09, h0);
    vec3 pineFar = vec3(0.10, 0.17, 0.11) * (lSky * 1.4 + lKey * 0.9);
    vec3 body = mix(mix(lSlate * 0.45, pineFar * 0.8, 0.75), mix(lSlate * 1.0, pineFar * 2.0, 0.62) + lKey * 0.2, face);
    body = mix(body, vec3(0.52, 0.50, 0.47) * (lKey * 1.1 + lSky * 0.5), rock * 0.45);
    vec3 farHill = mix(body, lMist + glow * 0.4, 0.20 - 0.10 * ss(0.0, 0.06, h0 - y));
    farHill = woods(farHill, a, y, h0 - 0.0015, 140.0, 0.0035, 0.25, 3.0, mix(farHill, lSlate, 0.25), mix(farHill, lSlate * 0.8, 0.45), px);
    col = mix(col, farHill, edgeAA(h0 - y, px));
    // wooded middle hills with autumn stands, nearer and more saturated
    float h1 = hills(a);
    float dh1 = (hills(a + e) - hills(a - e)) / (2.0 * e);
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
  if (rd.y > 0.0) col += sunMoon(wd) * (1.0 - edgeAA(peaks(a) - y, px));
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
