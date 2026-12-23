import { TERRESTRIAL_SKY_HEADER, TERRESTRIAL_SKY_HELPERS } from "./sky-adapter.ts";

// Alpine sea of clouds. One camera looks across two volumes: a deck of soft vapour
// (crests near y = 0, troughs about two units down) and a rock massif standing up
// through it. Both are marched with small fixed step budgets; nothing here allocates a
// texture or a target. Distances are scene units, roughly 150 m each.
export const DECK_STEPS = 32;
export const PEAK_STEPS = 20;
// The deck's unscaled height sums to at most DECK_SUM. Hanging it from its highest
// possible crest keeps that crest below the eye however deep a storm makes the relief.
export const DECK_SUM = 2.46;
export const DECK_CREST = 0.62;
export const DECK_RELIEF = [1.30, 1.45] as const;

// x, z, summit height above the deck, flank slope
export const PEAKS: readonly (readonly [number, number, number, number])[] = [
  [5.0, 24.0, 8.9, 1.85],
  [6.2, 24.7, 7.7, 1.50],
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
const float CRAG_MAX = 0.90;
// value noise with its analytic gradient
vec3 vnd(vec2 p){
  vec2 i = floor(p), f = p - i;
  vec2 u = f * f * (3.0 - 2.0 * f), du = 6.0 * f * (1.0 - f);
  float a = hash21(i), b = hash21(i + vec2(1.0, 0.0)), c = hash21(i + vec2(0.0, 1.0)), d = hash21(i + vec2(1.0, 1.0));
  float k = a - b - c + d;
  return vec3(a + (b - a) * u.x + (c - a) * u.y + k * u.x * u.y, du * (vec2(b - a, c - a) + k * u.yx));
}
const mat2 R1 = mat2(0.80, 0.60, -0.60, 0.80);
const mat2 R2 = mat2(0.28, 0.96, -0.96, 0.28);
float relief, floor0;   // height scale, lowest trough
const float HEAD = 1.35, LOBE = 4.3, CURL = 12.5;
// wind carries the whole deck; the lobes slide a little faster, so billows evolve
vec2 drift(){ return vec2(uTime * 0.055, uTime * 0.018); }

// Crossed waves bent into full, round-topped tufts, 0..1. Smooth to every order and
// free of hashing, so neighbouring tufts meet in a saddle, never in a line, and the
// march can afford the many short strides that soft vapour needs.
vec3 tuft(vec2 p){
  vec2 w = sin(p);
  float n = 0.5 + 0.25 * (w.x + w.y);
  return vec3(n * (2.0 - n), (0.5 - 0.5 * n) * cos(p));   // height, slope
}
vec3 swell(vec2 p){
  vec2 u = vec2(0.50 * p.x + 0.18 * p.y + 1.1, 0.43 * p.y - 0.23 * p.x + 0.4), w = sin(u);
  return vec3(0.5 + 0.25 * (w.x + w.y), cos(u));
}
// Cloud-top height seen from height y. Every octave is pushed along the slope of the
// one above it, which rolls the tufts over each other the way convection does, and
// slides with y so that flanks bulge instead of dropping as columns.
float deck(vec2 q, float y, float mid, float fine){
  vec2 p = q + drift();
  vec3 s = swell(p);
  vec3 a = tuft(R2 * p * HEAD + s.yz * 1.3);
  vec2 l = R1 * p * LOBE + a.yz * 2.6 + vec2(1.1, -2.5) * y + uTime * 0.03;
  vec3 b = tuft(l + 1.3 * sin(l.yx * 0.47 + 0.7));   // bent, so lobes never line up in rows
  float h = 0.45 * s.x + (0.30 + 0.85 * s.x) * a.x + mid * (0.16 + 0.46 * a.x) * b.x;
  if (fine > 0.0) h += fine * (0.06 + 0.18 * b.x) * tuft(R2 * p * CURL + b.yz * 4.0 + a.yz * 6.0 + vec2(-4.5, 6.5) * y - uTime * 0.05).x;
  return h * relief + floor0;
}
// the two largest scales only: enough to cast a shadow
float deckBulk(vec2 q){
  vec2 p = q + drift();
  vec3 s = swell(p);
  return (0.45 * s.x + (0.30 + 0.85 * s.x) * tuft(R2 * p * HEAD + s.yz * 1.3).x + 0.25) * relief + floor0;
}
// the shadow of the next billow toward the sun
vec3 Ls;
float shade(vec3 p){ return 1.0 - 0.60 * ss(-0.2, 0.9, deckBulk(p.xz + Ls.xz * 1.7) - (p.y + Ls.y * 1.7)); }
// density against depth: empty above 0, thickening to solid at 1; its integral; the inverse
float rhoOf(float u){ float c = clamp(u, 0.0, 1.0); return c * c; }
float gather(float u){ float c = clamp(u, 0.0, 1.0); return c * c * c * 0.3333 + max(u - 1.0, 0.0); }
float ungather(float g){ return g < 0.3333 ? pow(3.0 * g, 0.3333) : g + 0.6667; }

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
// Every crag lies inside a cone round its summit, so the ray's crossings of the seven
// cones bracket all the rock it can meet; most rays meet none and never march.
vec2 span;
void bracket(vec3 rd, float eye, vec4 k){
  float s2 = 0.593 * k.w * k.w, c = k.z + CRAG_MAX + 0.20 - eye;   // 0.77 k.w is the gentlest flank
  float a = s2 * dot(rd.xz, rd.xz) - rd.y * rd.y, b = c * rd.y - s2 * dot(k.xy, rd.xz), d = b * b - a * (s2 * dot(k.xy, k.xy) - c * c);
  if (d > 0.0 && a > 0.0) {
    float r = sqrt(d), near = (-b - r) / a;
    if (c > rd.y * near) span = vec2(min(span.x, near), max(span.y, (r - b) / a));
  }
}
void reach(vec3 rd, float eye){
  span = vec2(1e3, 0.0);
${eachPeak(args => `bracket(rd, eye, ${args.slice(0, args.indexOf(")") + 1)});`)}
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

// The shared sky without its baked cirrus sheet: air, sun, moon and stars only.
vec3 clearSky(vec3 rd){
  vec3 d = normalize(vec3(rd.x, rd.y, -rd.z));
  vec3 c = cloudSkyGradient(d, clamp(dot(d, uSunDir), -1.0, 1.0)) + vec3(0.49, 0.63, 0.96) * uWeatherEnv.w;
  float fog = uAtmosphereExt.x;
  c = mix(c, uGroundFog.rgb, clamp(fog * exp(-max(d.y, 0.0) * (4.0 - 3.0 * fog)), 0.0, 1.0));
  return max(c, vec3(0.0)) * max(uSkyTint.w, 0.25);
}
// A few gossamer ice wisps high up. A broad mask leaves most of the sky empty; inside
// it, fibres follow a slowly turning flow, so no two tails run parallel for long.
float wisps(vec3 rd){
  vec2 p = rd.xy / rd.z * 2.6 + vec2(uTime * 0.0011, 0.0);
  float veil = ss(0.58, 0.92, vn(p * vec2(0.85, 1.15) + vec2(2.3, 5.1)));
  if (veil < 0.004) return 0.0;
  vec3 w = vnd(p * 0.75 + vec2(8.2, 3.4));
  float turn = 0.45 + 1.5 * (w.x - 0.5);
  vec2 u = p + w.yz * 0.42;
  u = vec2(u.x + turn * u.y, u.y - turn * u.x) * inversesqrt(1.0 + turn * turn);
  float tail = 1.0 - abs(2.0 * vn(u * vec2(0.8, 1.8) + 3.0) - 1.0), silk = vn(u * vec2(1.8, 9.0) + w.yz * 1.5);
  return veil * tail * tail * tail * (0.50 + 0.50 * silk) * ss(0.30, 0.46, rd.y);
}

vec3 cloudLight(vec3 key, float direct, float ao){
  return uAmb * mix(0.60, 0.92, ao) + uZen * 0.35 + key * (direct + 0.10);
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
  float lowSun = ss(-0.06, 0.04, sun.y) * (1.0 - ss(0.18, 0.45, sun.y)) * (1.0 - gloom) * (1.0 - night);
  // above the haze a low sun still lights the whole vault: peach low down, mauve overhead
  float rise = max(rd.y, 0.0);
  vec3 sky = clearSky(vec3(rd.x, rise, rd.z)) + lowSun * mix(vec3(0.26, 0.130, 0.080), vec3(0.078, 0.072, 0.132), ss(0.0, 0.55, rise));
  vec3 bg = sky;
  if (rd.y > 0.30 && gloom < 0.9) bg += wisps(rd) * (key * 0.09 + uAmb * 0.07 + vec3(0.17, 0.090, 0.030) * lowSun) * (1.0 - gloom);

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
  float tEnd = min(54.0, rd.y < 0.0 ? (ro.y + 1.7) / down : 54.0);
  if (rd.y < 0.36) reach(rd, ro.y + lift); else span = vec2(1e3, 0.0);
  tEnd = min(tEnd, span.y);
  if (max(span.x, 7.0) < tEnd) {
    float t = max(span.x, 7.0), best = 1e5, tBest = 0.0, gp = 1e3;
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

  // ---- cloud deck: light gathered through soft vapour ----
  // The deck is a density, never a surface: nothing here tests for a hit. Each stride,
  // density and weight is a continuous function of the ray, so there is no silhouette
  // for a pixel to pop across and no step count to draw a contour.
  float T = 1.0; vec3 seen = vec3(0.0);   // of the visible vapour: depth, openness, sunlight
  Ls = normalize(vec3(L.x, max(L.y * 0.75, 0.24), L.z));
  vec2 sunward = normalize(L.xz + vec2(1e-3, 0.0));
  float t0 = (ro.y - CREST) / down;
  bool under = rd.y < -1e-3 && (t0 < tM || cover < 1.0);
  if (under) {
    float t = min(t0, 150.0), end = max(min(tM, (ro.y - floor0) / down), t), tp = t;
    float up = -9.0, gp = 0.0, mp = 0.0, thin = 0.0;
    vec3 last = vec3(t, 1.0, 0.5);
    for (int i = 0; i < ${DECK_STEPS}; i++) {
      // the march follows only the scales its strides can resolve; light keeps the rest
      float mid = clamp(1.35 - 0.016 * t, 0.3, 1.0), fine = clamp(1.3 - 0.10 * t, 0.0, 1.0);
      float y = ro.y + rd.y * t, h = deck(rd.xz * t, y, mid, fine);
      float s = h - y, soft = 0.10 + 0.012 * t, u = s / soft + 0.35, du = u - up, dt = t - tp;
      float m = exp(min(s, 0.0) * 2.2);
      // depth is taken as linear across the stride, which makes its optical depth exact
      float gu = gather(u), tb = 6.0 * dt * (abs(du) > 1e-3 ? (gu - gp) / du : rhoOf(u));
      float mist = 0.03 * (m + mp) * dt, a = exp(-tb - mist), w = T * (1.0 - a), wb = w * tb / (tb + mist + 1e-6);
      seen += (w - wb) * vec3(0.5 * (t + tp), 1.0, 0.62);
      thin += wb;
      if (thin > 0.04) {
        // where in the stride the eye's share of light comes from, by inverting that integral
        float deep = 1.0 / max(tb, 1e-4) - a / max(1.0 - a, 1e-4), uc = ungather(mix(gp, gu, clamp(deep, 0.0, 1.0)));
        float tc = mix(tp, t, abs(du) > 1e-3 ? clamp((uc - up) / du, 0.0, 1.0) : 0.5);
        // one tap toward the sun: vapour rising above this point there shades it here
        float yc = ro.y + rd.y * tc, e = 0.14 + 0.010 * tc, curl = clamp(1.5 - 0.045 * tc, 0.0, 1.0);
        float hc = deck(rd.xz * tc, yc, mid, curl), rise = (deck(rd.xz * tc + sunward * e, yc, mid, curl) - hc + 0.35 * max(hc - yc, 0.0)) / e;
        last = vec3(tc, ss(floor0 * 0.8, 0.1, hc), ss(1.4, -0.9, rise));
        seen += thin * last; thin = 0.0;
      }
      gp = gu;
      T *= a; tp = t; up = u; mp = m;
      if (T < 0.04 || t >= end) break;
      t = min(t + max(-(s + 0.35 * soft) * 0.75, (0.012 + 0.0015 * float(i)) * t + 0.03), end);
    }
    // whatever is left is the rock behind, or more cloud beside its silhouette and over
    // any foot of it that stands inside the deck
    float more = T * (1.0 - cover * ss(1.2, 0.1, up));
    seen += (more + thin) * last; T -= more;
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
  if (cover > 0.0) {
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
      float top = deck(pm.xz, pm.y, 1.0, 0.0), hc = pm.y - top, open = ss(floor0 * 0.8, 0.1, top);
      float wisp = vn(vec2(pm.x * 0.8 + uTime * 0.04, pm.y * 1.6)) * 0.6 + vn(vec2(pm.x * 2.1 + uTime * 0.07, pm.y * 3.7)) * 0.4;
      vec3 fogC = mix(cloudLight(key, (0.25 + 0.45 * open) * shade(vec3(pm.x, min(pm.y, top), pm.z)), 0.25 + 0.65 * open), sky, 1.0 - exp(-tM * 0.020));
      m = mix(m, fogC, exp(-max(hc, 0.0) * mix(2.6, 0.55, wisp)) * ss(5.0, 3.5, pm.y));
    }
    col = mix(col, m, cover);
  }
  if (under && T < 0.999) {
    seen /= 1.0 - T;
    float t = seen.x, ao = seen.y, fwd = pow(max(dot(rd, L), 0.0), 5.0);
    vec3 p = ro + rd * t;
    vec3 c = cloudLight(key, (1.10 * seen.z + 0.35 * fwd * ao) * shade(p), ao) + uGlow * 0.05;
    c = mix(c, sky, 1.0 - exp(-t * 0.020));
    col = mix(c, col, T);
  }
  fragColor = finish(stageWeather(col, 0.0));
}
`;
