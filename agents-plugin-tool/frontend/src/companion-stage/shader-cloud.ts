import { TERRESTRIAL_SKY_HEADER, TERRESTRIAL_SKY_HELPERS } from "./sky-adapter.ts";

// Alpine sea of clouds. Two real height fields share one camera: the cloud deck
// (crests near y = 0, troughs about two units down) and a massif standing up through it.
// Both are marched with small fixed step budgets; nothing here allocates a
// texture or a target. Distances are scene units, roughly 150 m each.
export const DECK_STEPS = 14;
export const PEAK_STEPS = 20;
// The deck's unscaled height sums to at most DECK_SUM. Hanging it from its highest
// possible crest keeps that crest below the eye however deep a storm makes the relief.
export const DECK_SUM = 2.26;
export const DECK_CREST = 0.62;
export const DECK_RELIEF = [1.25, 1.40] as const;

// x, z, summit height above the deck, flank slope
export const PEAKS: readonly (readonly [number, number, number, number])[] = [
  [5.0, 24.0, 8.9, 1.85],
  [6.9, 25.2, 6.5, 1.20],
  [10.6, 27.0, 5.6, 1.10],
  [-12.2, 44.0, 9.2, 1.25],
  [-18.8, 42.0, 6.6, 1.05],
  [-7.6, 47.0, 5.6, 0.95],
  [-7.4, 10.5, 3.3, 0.95],
];
// Unrolled with literal arguments: the march evaluates every summit at every step,
// so the compiler has to see constants rather than an indexed table.
const eachPeak = (line: (args: string) => string) => PEAKS.map((peak, i) => {
  const turn = i * 1.3 - 0.26, list = (v: readonly number[]) => v.map(n => n.toFixed(4)).join(", ");
  return "  " + line(`vec4(${list(peak)}), vec2(${list([Math.cos(turn), Math.sin(turn)])})`);
}).join("\n");

export const FRAG_CLOUD = TERRESTRIAL_SKY_HEADER + TERRESTRIAL_SKY_HELPERS + `
out vec4 fragColor;
const float SUM = ${DECK_SUM.toFixed(2)};
const float CREST = ${DECK_CREST.toFixed(2)};
const float SKIM = 0.35;   // slope assumed between two march samples; higher only adds haze
const float CRAG_MAX = 0.90;
// value noise with its analytic gradient
vec3 vnd(vec2 p){
  vec2 i = floor(p), f = p - i;
  vec2 u = f * f * (3.0 - 2.0 * f), du = 6.0 * f * (1.0 - f);
  float a = hash21(i), b = hash21(i + vec2(1.0, 0.0)), c = hash21(i + vec2(0.0, 1.0)), d = hash21(i + vec2(1.0, 1.0));
  float k = a - b - c + d;
  return vec3(a + (b - a) * u.x + (c - a) * u.y + k * u.x * u.y, du * (vec2(b - a, c - a) + k * u.yx));
}
// slow undulation of the whole deck, 0..1, gradient in units of 0.11 p
vec3 swell(vec2 p){
  float u = 0.50 * p.x + 0.18 * p.y + 1.1, v = 0.43 * p.y - 0.23 * p.x + 0.4;
  return vec3(0.5 + 0.25 * (sin(u) + sin(v)), 2.27 * (cos(u) * vec2(0.50, 0.18) + cos(v) * vec2(-0.23, 0.43)));
}
// noise folded about its midline: rounded lobes parted by soft creases
vec3 billow(vec2 p){
  vec3 n = vnd(p);
  float s = 2.0 * n.x - 1.0, e = sqrt(s * s + 0.03);
  return vec3(e, 2.0 * s / e * n.yz);
}
// Jittered cumulus heads: quartic domes, flat-topped with steep flanks, blended by
// their own weight so neighbours meet in soft folds. Returns height and gradient.
// Support never reaches past the 2x2 window, so there is no cell seam.
vec3 puff(vec2 p){
  vec2 g = floor(p - 0.5);
  float s2 = 1e-3, s3 = 0.0; vec2 d2 = vec2(0.0), d3 = vec2(0.0);
  for (int j = 0; j < 4; j++) {
    vec2 c = g + vec2(float(j & 1), float(j >> 1));
    float h = hash21(c);
    vec2 d = p - c - 0.5 - 0.6 * (vec2(h, fract(h * 57.31)) - 0.5);
    float amp = 0.35 + 0.65 * fract(h * 91.7);
    float k = min(2.04 * dot(d, d), 1.0);
    float v = amp * (1.0 - k * k);
    vec2 dv = -8.16 * amp * k * step(k, 0.999) * d;
    float vv = v * v;
    s2 += vv; s3 += vv * v; d2 += 2.0 * v * dv; d3 += 3.0 * vv * dv;
  }
  float r = s3 / s2;
  return vec3(r, (d3 - r * d2) / s2);
}
// small heads crowding a big one: folds are eased shut so they read as vapour, not cracks
vec3 floret(vec2 p){
  vec3 v = puff(p);
  float k = clamp((v.x - 0.10) / 0.55, 0.0, 1.0);
  return vec3(0.10 + 0.55 * k * k * (1.0 - 0.3333 * k) * 1.5, v.yz * k * (2.0 - k) * 1.5);
}
const mat2 R1 = mat2(0.80, 0.60, -0.60, 0.80);
const mat2 R2 = mat2(0.28, 0.96, -0.96, 0.28);
float relief, floor0;   // height scale, lowest trough
const float LOBE = 1.05, HEAD = 0.45;
// wind carries the whole deck; the lobes slide a little faster, so billows evolve
vec2 drift(){ return vec2(uTime * 0.055, uTime * 0.018); }

// deck height for marching: swell + heads + lobes
float deck(vec2 q){
  vec2 p = q + drift();
  vec3 s = swell(p), b = billow(R1 * p * LOBE + uTime * 0.008);
  float a = puff((p + s.yz * 1.6 + (b.yz * R1) * 0.17) * HEAD).x;
  return (0.55 * s.x + (0.35 + 0.85 * s.x) * a + (0.30 + 0.70 * a) * 0.50 * b.x) * relief + floor0;
}
// full height + gradient for shading; w = how open the fold is, 0..1
vec4 deckFine(vec2 q, float fp){
  vec2 p = q + drift();
  vec3 s = swell(p), b = billow(R1 * p * LOBE + uTime * 0.008);
  vec3 a = puff((p + s.yz * 1.6 + (b.yz * R1) * 0.17) * HEAD);
  vec3 c = floret(R2 * p * 1.6 - uTime * 0.012 + b.yz * 0.14), d = billow(R1 * p * 3.3 + 3.7 + uTime * 0.02 + c.yz * 0.22);
  float kc = 0.170 * (1.0 - ss(0.20, 0.60, fp)), kd = 0.075 * (1.0 - ss(0.08, 0.26, fp));
  float ka = 0.35 + 0.85 * s.x, kb = (0.30 + 0.70 * a.x) * 0.50;
  float h = 0.55 * s.x + ka * a.x + kb * b.x + kc * c.x + kd * d.x;
  vec2 g = s.yz * 0.11 * (0.55 + 0.85 * a.x) + a.yz * HEAD * (ka + 0.28 * b.x)
    + (b.yz * R1) * LOBE * kb + (c.yz * R2) * 1.6 * kc + (d.yz * R1) * 3.3 * kd;
  return vec4(h * relief + floor0, g * relief, 0.35 * a.x + 0.30 * b.x + 0.20 * c.x + 0.15 * d.x);
}
// the two largest scales only: enough to cast a shadow
float deckBulk(vec2 q){
  vec2 p = q + drift();
  vec3 s = swell(p);
  return (0.55 * s.x + (0.35 + 0.85 * s.x) * puff((p + s.yz * 1.6) * HEAD).x + 0.15) * relief + floor0;
}

// Faceted pyramid distance: sharp arete lines, softened toward a cone. One side of
// each axis falls away more gently, so no summit is a symmetric pyramid.
vec2 lean(vec2 l){ return vec2(l.x > 0.0 ? 1.0 : 0.66, l.y > 0.0 ? 0.74 : 1.0); }
// summit envelope: height, gradient; also the face's own frame for the fall-line ribs
vec3 env;
vec4 face;   // x: across the face, y: distance from the summit, zw: across axis
void envelope(vec2 p, vec4 k, vec2 e1){
  vec2 d = p - k.xy, e2 = vec2(-e1.y, e1.x);
  vec2 l = vec2(dot(d, e1), dot(d, e2)), sk = lean(l), al = abs(l) * sk;
  bool x = al.x > al.y;
  float len = length(d) + 1e-3;
  float h = k.z - k.w * (0.65 * max(al.x, al.y) + 0.45 * len);
  if (h > env.x) {
    env = vec3(h, -k.w * (0.65 * (x ? e1 * sign(l.x) * sk.x : e2 * sign(l.y) * sk.y) + 0.45 * d / len));
    face = x ? vec4(l.y, len, e2) : vec4(l.x + 9.0, len, e1);
  }
}
vec3 peakEnv(vec2 p){
  env = vec3(-40.0, 0.0, 0.0);
${eachPeak(args => `envelope(p, ${args});`)}
  return env;
}
// x: height of y above the envelope, y: safe travel before any crag can be touched.
// A summit the ray is already leaving must not hold back the stride to the next one.
vec2 heading;
vec2 gapTo(vec2 p, float y, vec4 k, vec2 e1){
  vec2 d = p - k.xy, l = vec2(dot(d, e1), dot(d, vec2(-e1.y, e1.x))), al = abs(l) * lean(l);
  float g = y - k.z + k.w * (0.65 * max(al.x, al.y) + 0.45 * length(d));
  return vec2(g, (g - CRAG_MAX) / (1.1 * k.w + 0.12) * (dot(d, heading) > 0.0 ? 4.0 : 1.0));
}
vec2 peakGap(vec2 p, float y){
  vec2 r = vec2(1e3);
${eachPeak(args => `r = min(r, gapTo(p, y, ${args}));`)}
  return r;
}
// ridged octaves carve ribs and gullies into the envelope; octaves finer than the
// pixel footprint fade out instead of sparkling
vec2 broad;   // gradient of the three largest octaves: what snow settles on
vec3 crag(vec2 p, int oct, float fp){
  vec3 r = vec3(0.0);
  float a = 1.35, f = 0.46;
  mat2 m = mat2(1.0, 0.0, 0.0, 1.0);
  for (int i = 0; i < oct; i++) {
    vec3 n = vnd(m * p * f + float(i) * 7.3);
    float s = 2.0 * n.x - 1.0, w = a * (1.0 - ss(0.16, 0.55, f * fp));
    float e = sqrt(s * s + 0.012);
    r.x += w * (0.5 - e);
    r.yz += w * -2.0 * s / e * f * (n.yz * m);
    a *= 0.46; f *= 2.07; m = R1 * m;
    if (i == 2) broad = r.yz;
  }
  return r;
}

vec3 cloudLight(vec3 key, float direct, float ao){
  return uAmb * mix(0.25, 0.92, ao) + uZen * 0.35 * ao + key * direct;
}

void main(){
  vec2 q = viewQ();
  float elev = uWin.w, night = uMisc.y, gloom = uAtmosphereExt.y;
  vec3 rd = viewRay(q, mix(0.09, 0.23, elev));
  float lift = 0.38 * gloom + 0.18 * clamp(uAtmosphereExt.x, 0.0, 1.0);         // storms swell the deck up the flanks
  vec3 ro = vec3(0.0, mix(1.25, 3.3, elev) - lift, 0.0);
  relief = mix(${DECK_RELIEF.map(n => n.toFixed(2)).join(", ")}, gloom);
  floor0 = CREST - SUM * relief;
  heading = rd.xz;
  float px = pxWorld(1.0), down = max(-rd.y, 1e-4);
  vec3 sun = stageSunDir(), L = uKeyDir;
  vec3 key = uKeyCol * vec3(0.350, 0.340, 0.320) * mix(1.0, 2.7, night);
  vec3 sky = sampleStageSkyLinear(vec3(rd.x, max(rd.y, 0.0), rd.z));
  vec3 bg = sky;

  float lowSun = ss(-0.06, 0.04, sun.y) * (1.0 - ss(0.18, 0.45, sun.y)) * (1.0 - gloom) * (1.0 - night);
  if (lowSun > 0.01) {
    float sdot = max(dot(rd, sun), 0.0);
    vec2 sv = rd.xy - sun.xy;
    vec2 sd = sv / (length(sv) + 1e-4);
    float rays = vn(sd * 3.0 + uTime * 0.02) * 0.6 + vn(sd * 7.0 + 3.0 - uTime * 0.015) * 0.4;
    bg += uSunCol * (ss(0.35, 0.85, rays) * pow(sdot, 14.0) * 0.032 + pow(sdot, 90.0) * 0.07) * lowSun;
  }
  // two thin aurora ribbons: soft hem, fine rays, long fade upward
  float auroraAmt = night * uMisc.x * (1.0 - gloom * 0.9);
  if (auroraAmt > 0.01 && rd.y > 0.1) {
    vec3 glow = vec3(0.0);
    for (int i = 0; i < 2; i++) {
      float k = float(i), x = rd.x / rd.z * (1.0 + 0.4 * k) + 1.7 * k;
      float hem = rd.y / rd.z - (0.34 + 0.22 * k + 0.10 * sin(x * 3.1 + uTime * 0.03) + 0.16 * (vn(vec2(x * 4.3, uTime * 0.02 + 9.0 * k)) - 0.5));
      float rays = 0.30 + 0.70 * vn(vec2(x * 52.0 + hem * 4.0, uTime * 0.07 + 5.0 * k));
      float patchy = ss(0.20, 0.85, vn(vec2(x * 3.4 + 3.0, uTime * 0.025 + 3.0 * k)));
      float cur = (ss(-0.09, 0.05, hem) * exp(-max(hem, 0.0) * (6.0 - 1.5 * k)) * rays + 0.13 * exp(-abs(hem) * 5.0)) * patchy;
      glow += mix(vec3(0.05, 0.30, 0.22), vec3(0.15, 0.12, 0.34), ss(0.0, 0.28, hem)) * cur * (1.0 - 0.45 * k);
    }
    bg += glow * 0.95 * auroraAmt * ss(0.1, 0.22, rd.y);
  }

  // ---- massif: long safe strides over the envelope, short ones among the crags ----
  float tM = 1e5, cover = 0.0; vec3 pm = vec3(0.0);
  float tEnd = min(54.0, rd.y < 0.0 ? (ro.y + 1.3) / down : (10.0 - lift - ro.y) / max(rd.y, 1e-3));
  if (rd.y < 0.36 && tEnd > 7.0) {
    float t = 7.0, best = 1e5, tBest = 0.0, gp = 1e3;
    for (int i = 0; i < ${PEAK_STEPS}; i++) {
      vec3 p = ro + rd * t;
      vec2 b = peakGap(p.xz, p.y + lift);
      float d = max(b.y, 0.30);
      if (b.x < CRAG_MAX + 0.20) {
        float g = b.x - crag(p.xz, 3, 0.0).x, c = g / t;
        if (c < best) { best = c; tBest = t; }
        if (g < 0.002 * t) { best = 0.0; tBest = t + min(g, 0.0) * 0.5; break; }
        d = g < gp ? max(g * 0.52, (0.004 + 0.0010 * float(i)) * t) : max(g * 2.2, 0.025 * t);
        gp = g;
      }
      t += d;
      if (t > tEnd) break;
    }
    cover = ss(2.5 * px, 0.8 * px, best);
    if (cover > 0.0) { tM = tBest; pm = ro + rd * tM; }
  }

  // ---- cloud deck: stride to the first crossing, then two secant refinements ----
  float tC = 1e5, tau = 0.0, tauT = 0.0;
  float t0 = (ro.y - CREST) / down;
  if (rd.y < -1e-3 && t0 < tM) {
    float t = min(t0, 150.0), tp = t, gp = 1e3, vp = 0.0, dt = 1.0;
    float bottom = (ro.y - floor0) / down;
    for (int i = 0; i < ${DECK_STEPS}; i++) {
      float g = ro.y + rd.y * t - deck(rd.xz * t);
      if (g < 0.0) {
        if (i > 0) {
          float tm = mix(tp, t, gp / (gp - g));
          float gm = ro.y + rd.y * tm - deck(rd.xz * tm);
          t = gm > 0.0 ? mix(tm, t, gm / (gm - g)) : mix(tp, tm, gp / (gp - gm));
        }
        break;
      }
      float fall = clamp(0.5 + (gp - g) / dt, 0.0, 1.0);
      // Vapour shed by a crest the ray has just skimmed feathers every silhouette. The
      // middle sample is the closest pass the slope allows between two steps, so a thin
      // crest fades in before the march first lands on it instead of popping.
      float soft = 0.09 + 2.0 * px * t, v = exp(-g / soft);
      float near = exp(-max(0.5 * (gp + g - SKIM * dt), 0.0) / soft);
      float w = (1.0 - fall) * (v + vp + 2.0 * near) * 0.45 * (min(t, tM) - tp);
      tau += w; tauT += w * tp;
      vp = v;
      // lengthen smoothly as the surface falls away; the floor grows so every ray lands
      tp = t; gp = g;
      dt = min(max(g / (0.36 + 0.24 * fall + down), (0.012 + 0.004 * float(i)) * t), bottom - t);
      t += dt;
      if (t > tM) break;
    }
    tC = t;
  }

  // ---- far glacier range, a hazed silhouette on the horizon ----
  if (cover < 1.0 && rd.y > -0.03 && rd.y < 0.16) {
    float ax = rd.x / rd.z, ey = rd.y / rd.z;
    vec3 r1 = vnd(vec2(ax * 5.5 + 2.6, 1.7)), r2 = vnd(vec2(ax * 13.0 + 9.0, 4.1)), r3 = vnd(vec2(ax * 31.0, 8.3));
    float me = (0.30 + 7.5 * r1.x * (0.45 + 0.75 * (1.0 - abs(2.0 * r2.x - 1.0))) + 0.8 * (1.0 - abs(2.0 * r3.x - 1.0)) - ro.y * 0.55 - lift) / 62.0;
    float m = ss(me + px, me - px, ey);
    if (m > 0.0) {
      float facing = clamp(0.5 - 0.5 * sign(L.x + 1e-3) * (r2.y * sign(0.5 - r2.x) * 0.6 + r3.y * sign(0.5 - r3.x) * 0.5 + r1.y * 0.6), 0.0, 1.0);
      vec3 fc = uAmb * 0.62 + key * (0.10 + 0.75 * facing);
      fc = mix(fc, sky, 0.62 + 0.38 * ss(0.035, -0.005, ey));
      bg = mix(bg, fc, m);
    }
  }

  vec3 col = bg;
  if (cover > 0.0 && tM < tC) {
    vec3 e = peakEnv(pm.xz), c = crag(pm.xz, 6, tM * px);
    // ribs and couloirs running down the fall line of each face
    vec3 fl = vnd(vec2(face.x * 1.5 + c.x * 0.5, face.y * 0.30 + 4.0));
    float fs = 2.0 * fl.x - 1.0, fe = sqrt(fs * fs + 0.02);
    vec2 rib = face.zw * (-2.0 * fs / fe * fl.y * 1.5) * 0.42;
    vec2 g = e.yz + c.yz * 0.80 + rib, gs = e.yz * 0.85 + broad * 0.70 + c.yz * 0.16 + rib;
    vec3 n = normalize(vec3(-g.x, 1.0, -g.y));
    // bring the key round to the viewer's side so faces model instead of silhouetting
    vec3 Lm = normalize(vec3(L.x * 1.5, L.y * 0.8 + 0.12, L.z * 0.15 - 0.22));
    float snow = ss(0.47, 0.57, inversesqrt(1.0 + dot(gs, gs)) + 0.16 * (fe - 0.5) - 0.05 * c.x + 0.014 * pm.y + uWeatherEnv.y * 0.25);
    vec3 alb = mix(vec3(0.112, 0.102, 0.098) * uSeasonTint.rgb, vec3(0.86, 0.90, 0.96), snow);
    float ao = 0.55 + 0.45 * ss(-0.9, 0.5, c.x);
    vec3 m = alb * (uAmb * 0.85 * ao + uZen * 0.3 + key * 0.95 * max(dot(n, Lm), 0.0));
    m = mix(m, mix(sky, uStageFog.rgb, 0.5), 1.0 - exp(-max(tM - 9.0, 0.0) * 0.0135));
    // collar: vapour banked against the flank, thinning upward in wisps
    if (pm.y < 5.0) {
      float hc = pm.y - deck(pm.xz);
      float wisp = vn(vec2(pm.x * 0.8 + uTime * 0.04, pm.y * 1.6)) * 0.6 + vn(vec2(pm.x * 2.1 + uTime * 0.07, pm.y * 3.7)) * 0.4;
      vec3 fogC = mix(cloudLight(key, 0.55, 0.8), sky, 1.0 - exp(-tM * 0.02));
      m = mix(m, fogC, exp(-max(hc, 0.0) * mix(2.6, 0.55, wisp)) * ss(5.0, 3.5, pm.y));
    }
    col = mix(col, m, cover);
  }
  float fwd = pow(max(dot(rd, L), 0.0), 5.0);
  if (tC < tM) {
    vec3 p = ro + rd * tC;
    vec4 f = deckFine(p.xz, tC * px / sqrt(max(down, 0.02)));
    vec3 n = normalize(vec3(-f.y, 0.75, -f.z));
    vec3 Ls = normalize(vec3(L.x, max(L.y * 0.75, 0.24), L.z));
    float shadow = 1.0 - 0.85 * ss(-0.15, 0.7, deckBulk(p.xz + Ls.xz * 1.7) - (p.y + Ls.y * 1.7));
    float diff = clamp((dot(n, Ls) + 0.40) / 1.40, 0.0, 1.0);
    float ao = ss(floor0, -0.45, f.x) * (0.40 + 0.60 * ss(0.12, 0.62, f.w));
    float rim = ss(0.3, 0.8, f.w) * pow(1.0 - max(dot(n, -rd), 0.0), 2.0) * (0.10 + 1.3 * fwd);
    vec3 c = cloudLight(key, (1.22 * diff + rim) * shadow * (0.62 + 0.38 * ao), ao) + uGlow * 0.05;
    // thin mist pooled in the troughs, sliding over the folds in patches
    float mist = ss(-0.45, -1.75, p.y) * (0.25 + 0.75 * ss(0.25, 0.75, vn(p.xz * 0.45 + drift() * 1.7)));
    c = mix(c, cloudLight(key, 0.34 * (0.4 + 0.6 * shadow) + 0.3 * fwd, 0.85), 0.62 * mist);
    c = mix(c, sky, 1.0 - exp(-tC * 0.020));
    col = c;
  }
  if (tau > 0.0) {
    vec3 v = cloudLight(key, 0.56 + 0.45 * fwd, 0.85);
    v = mix(v, sky, 1.0 - exp(-tauT / tau * 0.020));
    col = mix(col, v, 1.0 - exp(-2.6 * tau));
  }
  fragColor = finish(stageWeather(col, 0.0));
}
`;
