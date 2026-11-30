/* Procedural scenic backdrop for #rail-companion-slot: one full-screen triangle,
   one fragment program per preset (only the active one draws => +1 draw call).
   All layers are 2D (FBM / trig); parallax comes from per-layer offsets of the
   smoothed scroll (uScrollNorm 0..1, uScrollPx) plus a gently drifting
   uHorizonY. Output is premultiplied alpha with a smoothstep top feather. */
(function () {
  "use strict";

  var VERT = [
    "attribute vec2 aPos;",
    "varying vec2 vUv;",
    "void main(){ vUv = aPos * 0.5 + 0.5; gl_Position = vec4(aPos, 0.0, 1.0); }"
  ].join("\n");

  var COMMON = [
    "#ifdef GL_FRAGMENT_PRECISION_HIGH",
    "precision highp float;",
    "#else",
    "precision mediump float;",
    "#endif",
    "uniform vec2 uRes;",
    "uniform float uTime;",
    "uniform float uScrollNorm;",  // 0 = top of rail (high floor), 1 = bottom (low floor / window open)
    "uniform float uScrollPx;",    // smoothed scrollTop in CSS px (near-frame 1:1-ish motion)
    "uniform float uHorizonY;",    // eye-level horizon in canvas uv (0 bottom .. 1 top)
    "uniform float uReveal;",      // 0 = rows cover the slot, 1 = empty bottom space fully revealed
    "uniform float uFrame;",       // frame / gate / balcony on-off
    "uniform float uBaseAlpha;",   // opacity while rows still cover the slot
    "uniform float uFeather;",     // top feather span in uv
    "uniform float uDpr;",
    "// time of day (0..24h) and the muted palette derived from it in JS (timePalette)",
    "uniform float uTimeOfDay;",
    "uniform vec3 uSkyTop;",
    "uniform vec3 uSkyHor;",
    "uniform vec3 uGlow;",     // horizon glow (dawn / golden hour / dusk)
    "uniform vec3 uLand;",     // exposure tint for clouds / ridges / water (night = 1)
    "uniform vec3 uSunCol;",
    "uniform vec3 uSun;",      // x (p-space), elevation above horizon (uv), visibility
    "uniform vec3 uMoon;",     // x, elevation, visibility
    "uniform float uStars;",
    "varying vec2 vUv;",
    "",
    "const float K_MID = 0.20;",   // medium parallax ratio
    "const float K_NEAR = 0.46;",  // strong parallax ratio
    "",
    "// smoothstep that is defined for reversed edges (GLSL leaves e0 >= e1 undefined)",
    "float ss(float e0, float e1, float x){ float t = clamp((x - e0) / (e1 - e0), 0.0, 1.0); return t * t * (3.0 - 2.0 * t); }",
    "float hash21(vec2 p){ p = fract(p * vec2(234.34, 435.345)); p += dot(p, p + 34.23); return fract(p.x * p.y); }",
    "float vnoise(vec2 p){",
    "  vec2 i = floor(p); vec2 f = fract(p); vec2 u = f * f * (3.0 - 2.0 * f);",
    "  float a = hash21(i), b = hash21(i + vec2(1.0, 0.0)), c = hash21(i + vec2(0.0, 1.0)), d = hash21(i + vec2(1.0, 1.0));",
    "  return mix(mix(a, b, u.x), mix(c, d, u.x), u.y);",
    "}",
    "float fbm(vec2 p){",
    "  float v = 0.0, a = 0.5;",
    "  for (int i = 0; i < 5; i++) { v += a * vnoise(p); p = mat2(1.6, 1.2, -1.2, 1.6) * p + 3.1; a *= 0.5; }",
    "  return v;",
    "}",
    "float fbm3(vec2 p){",
    "  float v = 0.0, a = 0.5;",
    "  for (int i = 0; i < 3; i++) { v += a * vnoise(p); p = mat2(1.6, 1.2, -1.2, 1.6) * p + 3.1; a *= 0.5; }",
    "  return v;",
    "}",
    "float ridge1(float x, float seed){",
    "  float v = 0.0, a = 0.55;",
    "  for (int i = 0; i < 5; i++) { float n = 1.0 - abs(vnoise(vec2(x, seed + float(i) * 1.7)) * 2.0 - 1.0); v += a * n * n; x = x * 2.03 + 1.3; a *= 0.48; }",
    "  return v;",
    "}",
    "float stars(vec2 p, float dens, float t){",
    "  vec2 sp = p * dens; vec2 cell = floor(sp); vec2 f = fract(sp) - 0.5;",
    "  float h = hash21(cell);",
    "  vec2 off = vec2(hash21(cell + 7.1), hash21(cell + 3.7)) - 0.5;",
    "  float d = length(f - off * 0.6);",
    "  return step(0.935, h) * ss(0.09, 0.0, d) * (0.55 + 0.45 * sin(t * (0.8 + h * 1.5) + h * 40.0));",
    "}",
    "float px(){ return 1.0 / uRes.y; }",
    "vec3 skyBase(float sh){ return mix(uSkyHor, uSkyTop, ss(0.0, 0.85, sh)); }",
    "// sun + moon on their elevation arcs (far layer: they ride the horizon only)",
    "vec3 celestial(vec2 p, float hor){",
    "  float above = ss(hor - 0.004, hor + 0.012, p.y);",
    "  vec2 sp = vec2(uSun.x, hor + uSun.y); float sd = length(p - sp);",
    "  vec3 c = uSunCol * (ss(0.034, 0.028, sd) * 0.55 + exp(-sd * 7.0) * 0.20 + exp(-sd * 22.0) * 0.14) * uSun.z;",
    "  vec2 mp = vec2(uMoon.x, hor + uMoon.y); float md = length(p - mp);",
    "  float disc = ss(0.031, 0.027, md);",
    "  c += vec3(0.72, 0.75, 0.80) * (disc * (0.46 + 0.1 * fbm3((p - mp) * 60.0)) + exp(-md * 9.0) * 0.09 + exp(-md * 28.0) * 0.08) * uMoon.z;",
    "  return c * above;",
    "}",
    "vec4 finish(vec3 col, vec2 uv){",
    "  // window opens / clarifies as the empty bottom space is revealed",
    "  float clarity = mix(0.58, 1.0, uReveal);",
    "  col = mix(vec3(0.085, 0.088, 0.105), col, clarity);",
    "  // soft vignette keeps edges quiet behind the rail rows",
    "  vec2 q = (uv - vec2(0.5, 0.42)) * vec2(1.15, 0.95);",
    "  col *= mix(0.78, 1.0, ss(0.78, 0.18, length(q)));",
    "  float top = 1.0 - ss(1.0 - uFeather, 1.0, uv.y);",
    "  float a = mix(uBaseAlpha, 1.0, uReveal) * top;",
    "  col += (hash21(gl_FragCoord.xy + fract(uTime * 7.0)) - 0.5) / 255.0;",  // dither against banding
    "  return vec4(col * a, a);",
    "}",
    ""
  ].join("\n");

  // ---------- Preset A: Cloud Elevator ----------
  var FRAG_A = COMMON + [
    "float deck(float x, float y, float top, float amp, float freq, float speed, out float rim){",
    "  float n = fbm(vec2(x * freq + uTime * speed, top * 9.0));",
    "  float edge = top + amp * (n - 0.5);",
    "  float d = edge - y;",
    "  rim = exp(-max(d, 0.0) * 60.0) * ss(-0.004, 0.004, d);",
    "  return ss(-0.006, 0.02, d);",
    "}",
    "void main(){",
    "  vec2 uv = vUv; float a = uRes.x / uRes.y; float c = uScrollNorm;",
    "  vec2 p = vec2((uv.x - 0.5) * a, uv.y);",
    "  float hor = uHorizonY;",
    "  float sh = clamp((uv.y - hor) / max(1.0 - hor, 0.1), 0.0, 1.0);",
    "  vec3 col = skyBase(sh);",
    "  float fy = uv.y - (hor - 0.40);",                                   // far layer local y
    "  col += vec3(0.72, 0.76, 0.9) * stars(vec2(p.x, fy), 46.0, uTime) * 0.30 * uStars * ss(0.12, 0.55, sh);",
    "  col += uGlow * exp(-abs(uv.y - hor) * 13.0) * 0.45;",              // time-of-day horizon glow
    "  col += celestial(p, hor);",
    "  float rim;",
    "  // far horizon haze deck (moves with the horizon only)",
    "  float dF = deck(p.x, uv.y, hor - 0.012, 0.045, 2.6, 0.004, rim);",
    "  col = mix(col, (vec3(0.17, 0.145, 0.18) + uGlow * 0.25 * rim) * uLand, dF * 0.9);",
    "  // mid cloud deck (medium parallax)",
    "  float ym = uv.y - K_MID * c;",
    "  float dM = deck(p.x, ym, 0.27, 0.10, 1.5, 0.010, rim);",
    "  float shadeM = fbm3(vec2(p.x * 4.0 + uTime * 0.01, ym * 9.0));",
    "  vec3 midCol = mix(vec3(0.085, 0.082, 0.12), vec3(0.195, 0.175, 0.23), shadeM * 0.95);",
    "  midCol += (vec3(0.26, 0.22, 0.30) + uGlow * 0.6) * rim * 0.7;",
    "  col = mix(col, midCol * uLand, dM);",
    "  // near wisps drifting up past the glass (strong parallax, repeating bands)",
    "  float yn = uv.y - K_NEAR * c;",
    "  float band = fract((yn + 0.12) / 0.86) * 0.86;",
    "  float bm = ss(0.0, 0.10, band) * ss(0.36, 0.16, band);",
    "  float wn = fbm(vec2(p.x * 2.4 + uTime * 0.028, yn * 3.2 - uTime * 0.01));",
    "  float wisp = ss(0.48, 0.78, wn) * bm;",
    "  col = mix(col, vec3(0.30, 0.28, 0.34) * min(uLand, vec3(1.25)), wisp * 0.38);",
    "  // depth glow rises with reveal",
    "  col += vec3(0.10, 0.08, 0.12) * exp(-abs(uv.y - hor) * 7.0) * 0.35 * uReveal;",
    "  if (uFrame > 0.5) {",
    "    // glass reflection sheen",
    "    float s = uv.x + uv.y * 0.45;",
    "    col += vec3(0.05, 0.05, 0.07) * ss(0.02, 0.0, abs(s - 0.86)) * 0.5;",
    "    // shaft beam passing across the glass (near frame, ~0.6x row speed)",
    "    float yPx = uv.y * uRes.y / uDpr + uScrollPx * 0.6;",
    "    float beam = fract(yPx / 310.0) * 310.0;",
    "    float bl = ss(0.0, 1.5, beam) * ss(5.5, 4.0, beam);",
    "    col = mix(col, vec3(0.035, 0.037, 0.045), bl * 0.4);",
    "    col += vec3(0.10, 0.10, 0.13) * ss(5.5, 6.5, beam) * ss(7.5, 6.5, beam) * 0.4;",
    "    // elevator door pillars slide outward as the window opens",
    "    float pw = mix(0.115, 0.06, uReveal);",
    "    float ex = min(uv.x, 1.0 - uv.x);",
    "    float fw = 1.2 / uRes.x;",
    "    float pil = 1.0 - ss(pw - fw, pw + fw, ex);",
    "    float brush = vnoise(vec2(uv.x * uRes.x * 0.9, uv.y * 3.0)) * 0.012;",
    "    vec3 metal = vec3(0.052, 0.055, 0.064) + brush + vec3(0.03) * ss(0.0, pw, ex);",
    "    float notch = fract(yPx / 155.0) * 155.0;",                 // floor brackets on the pillars
    "    metal *= 1.0 - 0.35 * (ss(0.0, 1.0, notch) * ss(3.0, 2.0, notch));",
    "    col = mix(col, metal, pil);",
    "    float rimL = exp(-abs(ex - pw) * uRes.x * 0.7);",            // ambient rim along the inner edge
    "    col += vec3(0.20, 0.19, 0.27) * rimL * 0.45;",
    "  }",
    "  gl_FragColor = finish(col, uv);",
    "}"
  ].join("\n");

  // ---------- Preset B: Moonlit Ocean Gate ----------
  var FRAG_B = COMMON + [
    "void main(){",
    "  vec2 uv = vUv; float a = uRes.x / uRes.y; float c = uScrollNorm;",
    "  vec2 p = vec2((uv.x - 0.5) * a, uv.y);",
    "  float hor = uHorizonY;",
    "  float sh = clamp((uv.y - hor) / max(1.0 - hor, 0.1), 0.0, 1.0);",
    "  vec3 col = skyBase(sh) * vec3(0.95, 1.0, 1.08);",
    "  float fy = uv.y - (hor - 0.40);",
    "  col += vec3(0.7, 0.75, 0.88) * stars(vec2(p.x, fy) + 3.3, 40.0, uTime) * 0.22 * uStars * ss(0.25, 0.7, sh);",
    "  col += uGlow * exp(-abs(uv.y - hor) * 11.0) * 0.35;",
    "  col += celestial(p, hor);",
    "  // reflection source: whichever of sun / moon is brighter right now",
    "  bool sunLead = uSun.z * 1.4 > uMoon.z;",
    "  vec2 m = sunLead ? vec2(uSun.x, hor + uSun.y) : vec2(uMoon.x, hor + uMoon.y);",
    "  vec3 moonCol = sunLead ? uSunCol * 1.2 * uSun.z : vec3(0.74, 0.76, 0.80) * uMoon.z;",
    "  if (uv.y < hor) {",
    "    float dy = max(hor - uv.y, 0.0015);",
    "    float camH = mix(0.85, 0.32, c);",                                 // true perspective: eye height drops with scroll
    "    float z = camH / dy;",
    "    float xw = p.x * z;",
    "    float r1 = vnoise(vec2(xw * 0.9 + uTime * 0.05, z * 2.2 - uTime * 0.45));",   // far band
    "    float r2 = vnoise(vec2(xw * 2.3 - uTime * 0.07, z * 5.0 - uTime * 0.8));",    // mid band
    "    float r3 = sin(z * 5.5 - uTime * 1.1 + vnoise(vec2(xw * 0.6, z * 0.3)) * 4.0);", // near crest swell
    "    float waves = r1 * 0.55 + r2 * 0.45;",
    "    vec3 water = mix(vec3(0.07, 0.085, 0.115), vec3(0.018, 0.026, 0.045), ss(0.0, 0.28, dy));",
    "    water += vec3(0.08, 0.10, 0.14) * ss(0.62, 0.92, waves) * 0.35;",
    "    float nearW = ss(0.12, 0.35, dy);",
    "    water += vec3(0.07, 0.085, 0.12) * ss(0.86, 1.0, r3) * nearW * 0.55;",
    "    float w = 0.022 + dy * 0.55;",                                     // moon reflection column widens toward the viewer
    "    float rq = (p.x - m.x) / w;",
    "    float rc = exp(-rq * rq);",
    "    float glit = ss(0.52, 0.86, waves * 0.7 + r2 * 0.3);",
    "    water += moonCol * rc * (0.05 + 0.42 * glit) * (0.55 + 0.45 * ss(0.0, 0.25, dy));",
    "    col = water * uLand + uSkyHor * 0.12 * (1.0 - ss(0.0, 0.3, dy));",  // sea takes the sky tint near the horizon
    "    col = mix(col, uSkyHor * 1.05 + vec3(0.03), exp(-dy * 26.0) * 0.75);",    // misty horizon below
    "  }",
    "  col = mix(col, uSkyHor * 1.05 + vec3(0.03), exp(-max(uv.y - hor, 0.0) * 22.0) * 0.55 * step(hor, uv.y));",
    "  col += vec3(0.07, 0.085, 0.11) * exp(-abs(uv.y - hor) * 8.0) * 0.4 * uReveal;",
    "  if (uFrame > 0.5) {",
    "    // recessed stone gate (near layer, strong parallax); opening widens with reveal",
    "    float yg = uv.y - 0.30 * c;",
    "    float hw = mix(0.36, 0.43, uReveal) * a;",
    "    float spring = 0.70;",
    "    float d = (yg < spring) ? abs(p.x) - hw : length(vec2(p.x, yg - spring)) - hw;",
    "    d = max(d, -0.12 - yg);",                                         // sill at yg = -0.12 (rises into view near the bottom)
    "    float fw = 1.4 / uRes.y;",
    "    float wall = ss(-fw, fw, d);",
    "    vec2 bp = vec2(p.x * 8.0, yg * 11.0);",
    "    bp.x += step(1.0, mod(floor(bp.y), 2.0)) * 0.5;",
    "    vec2 bf = fract(bp);",
    "    float mortar = ss(0.0, 0.05, bf.x) * ss(0.0, 0.08, bf.y);",
    "    vec3 stone = (vec3(0.046, 0.049, 0.058) + vnoise(bp * 3.0) * 0.012) * min(uLand, vec3(1.35));",
    "    stone *= mix(0.72, 1.0, mortar);",
    "    float jamb = ss(0.045, 0.0, d);",                          // moonlit inner jamb (depth bevel)
    "    stone = mix(stone, vec3(0.085, 0.095, 0.118), jamb * 0.8);",
    "    col *= mix(1.0, 0.62, ss(-0.05, 0.0, d) * (1.0 - wall));",    // ambient occlusion inside the reveal
    "    col = mix(col, stone, wall);",
    "  }",
    "  gl_FragColor = finish(col, uv);",
    "}"
  ].join("\n");

  // ---------- Preset C: Misty Mountain Window ----------
  var FRAG_C = COMMON + [
    "void main(){",
    "  vec2 uv = vUv; float a = uRes.x / uRes.y; float c = uScrollNorm;",
    "  vec2 p = vec2((uv.x - 0.5) * a, uv.y);",
    "  float hor = uHorizonY;",
    "  float sh = clamp((uv.y - hor) / max(1.0 - hor, 0.1), 0.0, 1.0);",
    "  vec3 col = skyBase(sh);",
    "  float fy = uv.y - (hor - 0.40);",
    "  col += vec3(0.8, 0.78, 0.86) * stars(vec2(p.x, fy) + 9.1, 44.0, uTime) * 0.22 * uStars * ss(0.35, 0.8, sh);",
    "  col += celestial(p, hor);",
    "  // city glow at night + time-of-day horizon glow",
    "  vec3 cityGlow = vec3(0.34, 0.19, 0.10) * 0.22 * uStars;",
    "  col += (uGlow * 0.6 + cityGlow) * exp(-abs(uv.y - hor) * 9.0) * (0.7 + 0.3 * vnoise(vec2(p.x * 3.0, 0.0)));",
    "  vec3 haze = mix(vec3(0.175, 0.145, 0.17), uSkyHor * 0.9 + vec3(0.02), 0.6);",
    "  // far ridge (horizon layer)",
    "  float hF = hor + 0.025 + 0.11 * ridge1(p.x * 1.5 + 3.0, 0.0);",
    "  float fw = 1.2 / uRes.y;",
    "  float mF = ss(hF + fw, hF - fw, uv.y);",
    "  vec3 farCol = mix(vec3(0.145, 0.12, 0.17) * uLand, haze, 0.45);",
    "  vec2 lc = floor(vec2(p.x * 90.0, uv.y * 90.0));",                       // faint city lights at the far foot
    "  float lights = step(0.975, hash21(lc)) * ss(hor + 0.03, hor - 0.01, uv.y) * ss(hor - 0.06, hor - 0.02, uv.y);",
    "  farCol += vec3(0.85, 0.58, 0.32) * lights * 0.22 * uStars * (0.7 + 0.3 * sin(uTime * 2.0 + hash21(lc) * 20.0));",
    "  col = mix(col, farCol, mF);",
    "  col = mix(col, haze, ss(hF, hF - 0.12, uv.y) * 0.45 * (0.6 + 0.4 * fbm3(vec2(p.x * 2.0 + uTime * 0.01, uv.y * 6.0))));",
    "  // mid ridge (medium parallax) with mist pooling below its crest",
    "  float ym = uv.y - K_MID * c;",
    "  float hM = 0.29 + 0.14 * ridge1(p.x * 2.1 + 11.0, 4.0);",
    "  float mM = ss(hM + fw, hM - fw, ym);",
    "  vec3 midCol = vec3(0.088, 0.084, 0.118) + vec3(0.22, 0.15, 0.15) * exp(-(hM - ym) * 90.0) * 0.55;",
    "  col = mix(col, midCol * uLand, mM);",
    "  float mistM = ss(hM - 0.02, hM - 0.17, ym) * (0.45 + 0.55 * fbm(vec2(p.x * 2.6 + uTime * 0.018, ym * 7.0)));",
    "  col = mix(col, vec3(0.155, 0.145, 0.18) * uLand, mistM * 0.6 * mM);",
    "  // near ridge (strong parallax), nearly silhouette with a tree-line edge",
    "  float yn = uv.y - K_NEAR * c;",
    "  float hN = 0.07 + 0.12 * ridge1(p.x * 2.7 + 27.0, 9.0) + 0.009 * vnoise(vec2(p.x * 70.0, 2.0));",
    "  float mN = ss(hN + fw, hN - fw, yn);",
    "  vec3 nearCol = vec3(0.044, 0.046, 0.062) + vec3(0.16, 0.11, 0.10) * exp(-(hN - yn) * 140.0) * 0.45;",
    "  col = mix(col, nearCol * min(uLand, vec3(1.4)), mN);",
    "  col = mix(col, vec3(0.11, 0.105, 0.135), ss(hN - 0.01, hN - 0.12, yn) * mN * 0.28 * fbm3(vec2(p.x * 3.0 - uTime * 0.02, yn * 8.0)));",
    "  col += vec3(0.12, 0.07, 0.05) * exp(-abs(uv.y - hor) * 6.0) * 0.3 * uReveal;",
    "  if (uFrame > 0.5) {",
    "    // open casement shutters (swing wider with reveal)",
    "    float sw = mix(0.13, 0.065, uReveal);",
    "    float ex = min(uv.x, 1.0 - uv.x);",
    "    float fx = 1.2 / uRes.x;",
    "    float sh2 = 1.0 - ss(sw - fx, sw + fx, ex);",
    "    float slat = fract((uv.y - K_NEAR * c) * 38.0);",
    "    vec3 wood = vec3(0.055, 0.047, 0.047) * mix(0.75, 1.05, ss(0.0, 0.25, slat));",
    "    wood += vec3(0.02) * ss(0.0, sw, ex);",
    "    col = mix(col, wood, sh2);",
    "    col += vec3(0.24, 0.16, 0.12) * exp(-abs(ex - sw) * uRes.x * 0.7) * 0.35;",
    "    // balcony railing rises into view as the viewer descends",
    "    float yr = uv.y + 0.20 - 0.50 * c;",
    "    float rail = ss(-fw, fw, yr) * ss(0.016 + fw, 0.016 - fw, yr);",
    "    float bal = step(yr, 0.0) * ss(0.0055, 0.0035, abs(fract(p.x * 15.0) - 0.5) / 15.0);",
    "    vec3 iron = vec3(0.045, 0.045, 0.054);",
    "    col = mix(col, iron, max(rail, bal));",
    "    col += vec3(0.2, 0.15, 0.13) * rail * ss(0.008, 0.016, yr) * 0.35;",
    "  }",
    "  gl_FragColor = finish(col, uv);",
    "}"
  ].join("\n");

  var SOURCES = [FRAG_A, FRAG_B, FRAG_C];
  var UNIFORMS = ["uRes", "uTime", "uScrollNorm", "uScrollPx", "uHorizonY", "uReveal", "uFrame", "uBaseAlpha", "uFeather", "uDpr",
    "uTimeOfDay", "uSkyTop", "uSkyHor", "uGlow", "uLand", "uSunCol", "uSun", "uMoon", "uStars"];

  // Muted 24h palette (dark-UI exposure: sky never brighter than ~0.33 linear-ish).
  // keyframes: [hour, skyTop, skyHor, glow, land, stars]
  var NIGHT = [[0.035, 0.042, 0.075], [0.09, 0.10, 0.14], [0.06, 0.06, 0.09], [1, 1, 1], 1];
  var KEYS = [
    [0.0].concat(NIGHT),
    [4.8].concat(NIGHT),
    [5.8, [0.055, 0.06, 0.10], [0.17, 0.12, 0.16], [0.22, 0.12, 0.14], [1.05, 1.0, 1.05], 0.65],
    [6.8, [0.10, 0.12, 0.19], [0.30, 0.20, 0.20], [0.40, 0.22, 0.15], [1.35, 1.2, 1.2], 0.08],
    [8.0, [0.12, 0.165, 0.255], [0.24, 0.255, 0.295], [0.12, 0.11, 0.10], [1.7, 1.75, 1.85], 0],
    [12.0, [0.13, 0.19, 0.29], [0.25, 0.28, 0.32], [0.09, 0.09, 0.09], [1.85, 1.9, 2.0], 0],
    [16.5, [0.12, 0.16, 0.25], [0.27, 0.25, 0.26], [0.18, 0.13, 0.10], [1.7, 1.6, 1.6], 0],
    [18.2, [0.10, 0.10, 0.18], [0.36, 0.20, 0.15], [0.48, 0.22, 0.10], [1.6, 1.25, 1.1], 0.04],
    [19.4, [0.06, 0.06, 0.12], [0.19, 0.12, 0.16], [0.22, 0.12, 0.14], [1.15, 1.0, 1.1], 0.5],
    [20.4].concat(NIGHT),
    [24.0].concat(NIGHT)
  ];
  function lerp3(a, b, t) { return [a[0] + (b[0] - a[0]) * t, a[1] + (b[1] - a[1]) * t, a[2] + (b[2] - a[2]) * t]; }
  function smooth01(x) { x = Math.min(1, Math.max(0, x)); return x * x * (3 - 2 * x); }
  function timePalette(h, aspect) {
    h = ((h % 24) + 24) % 24;
    var i = 0; while (i < KEYS.length - 2 && KEYS[i + 1][0] <= h) i++;
    var A = KEYS[i], B = KEYS[i + 1], t = smooth01((h - A[0]) / (B[0] - A[0] || 1));
    var span = 0.42 * aspect;
    // sun: rises 06:00, sets 18:60(=18:36); arc peaks at noon-ish
    var df = (h - 6.0) / 12.6, sunEl = 0.46 * Math.sin(Math.PI * df) - 0.03;
    var sunVis = df > -0.05 && df < 1.05 ? smooth01((sunEl + 0.04) / 0.07) : 0;
    var low = smooth01((sunEl - 0.04) / 0.28);
    var sunCol = lerp3([0.95, 0.5, 0.28], [0.92, 0.86, 0.74], low).map(function (v) { return v * 0.6; });
    // moon: rises ~18:30, sets ~06:30
    var nf = (((h - 18.5) % 24) + 24) % 24 / 12, moonEl = nf <= 1 ? 0.40 * Math.sin(Math.PI * nf) - 0.02 : -1;
    var moonVis = moonEl > -0.5 ? smooth01((moonEl + 0.03) / 0.07) * (1 - 0.85 * smooth01((sunEl + 0.02) / 0.12)) : 0;
    return {
      skyTop: lerp3(A[1], B[1], t), skyHor: lerp3(A[2], B[2], t), glow: lerp3(A[3], B[3], t), land: lerp3(A[4], B[4], t),
      stars: A[5] + (B[5] - A[5]) * t,
      sun: [-span + 2 * span * Math.min(1, Math.max(0, df)), sunEl, sunVis], sunCol: sunCol,
      moon: [-span + 2 * span * Math.min(1, Math.max(0, nf)), moonEl, moonVis]
    };
  }

  function compile(gl, type, src) {
    var sh = gl.createShader(type);
    gl.shaderSource(sh, src);
    gl.compileShader(sh);
    if (!gl.getShaderParameter(sh, gl.COMPILE_STATUS)) {
      var log = gl.getShaderInfoLog(sh);
      gl.deleteShader(sh);
      throw new Error(log || "shader compile failed");
    }
    return sh;
  }

  function create(canvas) {
    var gl = null;
    try {
      gl = canvas.getContext("webgl", { alpha: true, premultipliedAlpha: true, antialias: false, depth: false, stencil: false, powerPreference: "low-power" }) ||
           canvas.getContext("experimental-webgl", { alpha: true, premultipliedAlpha: true });
    } catch (e) { gl = null; }
    if (!gl) return fallback(canvas, "WebGL을 사용할 수 없어 정적 그라데이션으로 대체했습니다");

    var progs = [];
    try {
      var vs = compile(gl, gl.VERTEX_SHADER, VERT);
      SOURCES.forEach(function (src) {
        var fs = compile(gl, gl.FRAGMENT_SHADER, src);
        var pr = gl.createProgram();
        gl.attachShader(pr, vs); gl.attachShader(pr, fs);
        gl.bindAttribLocation(pr, 0, "aPos");
        gl.linkProgram(pr);
        if (!gl.getProgramParameter(pr, gl.LINK_STATUS)) throw new Error(gl.getProgramInfoLog(pr) || "link failed");
        var u = {};
        UNIFORMS.forEach(function (n) { u[n] = gl.getUniformLocation(pr, n); });
        progs.push({ p: pr, u: u });
      });
    } catch (err) {
      if (window.console) console.warn("[backdrop] shader error:", err);
      return { ok: false, error: String(err && err.message || err), resize: function () {}, render: function () {} };
    }

    var buf = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, buf);
    gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-1, -1, 3, -1, -1, 3]), gl.STATIC_DRAW);
    gl.enableVertexAttribArray(0);
    gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 0, 0);
    gl.disable(gl.DEPTH_TEST);
    gl.disable(gl.BLEND);

    var dpr = 1;
    function resize(cssW, cssH, ratio) {
      dpr = ratio;
      var w = Math.max(1, Math.round(cssW * ratio)), h = Math.max(1, Math.round(cssH * ratio));
      if (canvas.width !== w || canvas.height !== h) { canvas.width = w; canvas.height = h; }
      gl.viewport(0, 0, w, h);
    }

    function render(s) {
      var pr = progs[s.preset] || progs[0];
      gl.useProgram(pr.p);
      var u = pr.u;
      gl.uniform2f(u.uRes, canvas.width, canvas.height);
      gl.uniform1f(u.uTime, s.time);
      gl.uniform1f(u.uScrollNorm, s.scrollNorm);
      gl.uniform1f(u.uScrollPx, s.scrollPx);
      gl.uniform1f(u.uHorizonY, s.horizonY);
      gl.uniform1f(u.uReveal, s.reveal);
      gl.uniform1f(u.uFrame, s.frame ? 1 : 0);
      gl.uniform1f(u.uBaseAlpha, s.baseAlpha);
      gl.uniform1f(u.uFeather, s.feather);
      gl.uniform1f(u.uDpr, dpr);
      var tp = timePalette(s.timeOfDay, canvas.width / canvas.height);
      gl.uniform1f(u.uTimeOfDay, s.timeOfDay);
      gl.uniform3fv(u.uSkyTop, tp.skyTop); gl.uniform3fv(u.uSkyHor, tp.skyHor);
      gl.uniform3fv(u.uGlow, tp.glow); gl.uniform3fv(u.uLand, tp.land);
      gl.uniform3fv(u.uSunCol, tp.sunCol); gl.uniform3fv(u.uSun, tp.sun); gl.uniform3fv(u.uMoon, tp.moon);
      gl.uniform1f(u.uStars, tp.stars);
      gl.clearColor(0, 0, 0, 0);
      gl.clear(gl.COLOR_BUFFER_BIT);
      gl.drawArrays(gl.TRIANGLES, 0, 3);   // the single +1 draw call
    }

    return { ok: true, resize: resize, render: render };
  }

  // Canvas 2D graceful fallback: a static, preset-tinted gradient with the same
  // top feather and reveal-driven opacity, so the bust and rows stay readable.
  function fallback(canvas, msg) {
    var ctx = canvas.getContext("2d");
    var TINTS = [["#2d2430", "#17161f", "#0c0d14"], ["#1b2230", "#0c1220", "#060a12"], ["#3a2622", "#1b1622", "#0b0c14"]];
    var dpr = 1;
    return {
      ok: false, fallback: true, message: msg,
      resize: function (w, h, ratio) { dpr = ratio; canvas.width = Math.round(w * ratio); canvas.height = Math.round(h * ratio); },
      render: function (s) {
        if (!ctx) return;
        var W = canvas.width, H = canvas.height, t = TINTS[s.preset] || TINTS[0];
        ctx.clearRect(0, 0, W, H);
        var g = ctx.createLinearGradient(0, 0, 0, H);
        g.addColorStop(0, t[2]); g.addColorStop(1 - s.horizonY, t[0]); g.addColorStop(1, t[1]);
        ctx.globalAlpha = s.baseAlpha + (1 - s.baseAlpha) * s.reveal;
        ctx.fillStyle = g; ctx.fillRect(0, 0, W, H);
        ctx.globalCompositeOperation = "destination-in";
        var f = ctx.createLinearGradient(0, 0, 0, H * s.feather);
        f.addColorStop(0, "rgba(0,0,0,0)"); f.addColorStop(1, "rgba(0,0,0,1)");
        // full-canvas fill: destination-in clears whatever the source does not cover
        ctx.globalAlpha = 1; ctx.fillStyle = f; ctx.fillRect(0, 0, W, H);
        ctx.globalCompositeOperation = "source-over";
      }
    };
  }

  window.CrsBackdrop = { create: create, timePalette: timePalette };
})();
