/* Procedural scenery seen THROUGH the floor-attached window bay.
   The canvas lives inside .crs-aperture (the last thing in .rlist), so the DOM
   clips it to the opening and it scrolls 1:1 with the list. The shader does
   not glue the scene to the opening: every layer is placed in world space,
     layerY(k) = g.y - (1 - k) * uWinOff
   where g is the pane-local uv and uWinOff is how far (in window heights) the
   opening still sits below its resting position. k = 0 would be fixed to the
   rail viewport (infinitely far), k = 1 rides with the frame. So far sky,
   horizon, sun and moon barely move while the rising window uncovers them;
   mid clouds/waves/ridges move moderately; near wisps, railing move strongly.
   One full-screen triangle, one program per preset (+1 draw call), scissored
   to the visible part of the pane. Output is opaque: nothing is feathered. */
(function () {
  "use strict";

  var VERT = [
    "attribute vec2 aPos;",
    "void main(){ gl_Position = vec4(aPos, 0.0, 1.0); }"
  ].join("\n");

  var COMMON = [
    "#ifdef GL_FRAGMENT_PRECISION_HIGH",
    "precision highp float;",
    "#else",
    "precision mediump float;",
    "#endif",
    "uniform vec2 uRes;",
    "uniform float uDpr;",
    "uniform float uTime;",
    "uniform vec4 uWinRect;",     // x: pane left in panel px, y: pane bottom above the rail edge (px, <0 = still hidden), z: width, w: height
    "uniform float uWinOff;",     // pane offset below its resting place, in pane heights (1:1 with scrollTop)
    "uniform float uNorm;",       // damped list scroll 0..1 (eye height: 0 = high floor, 1 = window floor)
    "uniform float uScrollPx;",   // raw scrollTop (shaft beams)
    "uniform float uHorizonY;",   // horizon in far-layer coords
    "uniform float uFrame;",      // preset ornaments (pillars / arch / shutters + railing)
    "uniform float uTimeOfDay;",
    "uniform vec3 uSkyTop;",
    "uniform vec3 uSkyHor;",
    "uniform vec3 uGlow;",
    "uniform vec3 uLand;",
    "uniform vec3 uSunCol;",
    "uniform vec3 uSun;",         // x (p-space), elevation above horizon, visibility
    "uniform vec3 uMoon;",
    "uniform float uStars;",
    "",
    "const float K_FAR = 0.10;",  // sky / horizon / sun / moon: gentle
    "const float K_MID = 0.42;",  // cloud deck / swell / mid ridge: moderate
    "const float K_NEAR = 0.78;", // wisps / railing / near ridge: strong
    "",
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
    "vec2 paneUv(){ return gl_FragCoord.xy / uDpr / uWinRect.zw; }",          // glued to the frame (k = 1)
    "float layerY(float gy, float k){ return gy - (1.0 - k) * uWinOff; }",    // world-space layer height
    "float aspect(){ return uWinRect.z / uWinRect.w; }",
    "vec3 skyBase(float sh){ return mix(uSkyHor, uSkyTop, ss(0.0, 0.85, sh)); }",
    "// key light for lit cloud tops / crests / stone edges (sun by day, moon by night, glow at dusk)",
    "vec3 keyLight(){ return uSunCol * uSun.z * 1.25 + vec3(0.55, 0.58, 0.68) * uMoon.z * 0.55 + uGlow * 0.7; }",
    "vec3 celestial(vec2 p, float hor){",
    "  float above = ss(hor - 0.004, hor + 0.012, p.y);",
    "  vec2 sp = vec2(uSun.x, hor + uSun.y); float sd = length(p - sp);",
    "  vec3 c = uSunCol * (ss(0.034, 0.028, sd) * 0.55 + exp(-sd * 7.0) * 0.20 + exp(-sd * 22.0) * 0.14) * uSun.z;",
    "  vec2 mp = vec2(uMoon.x, hor + uMoon.y); float md = length(p - mp);",
    "  float disc = ss(0.031, 0.027, md);",
    "  c += vec3(0.72, 0.75, 0.80) * (disc * (0.46 + 0.1 * fbm3((p - mp) * 60.0)) + exp(-md * 9.0) * 0.09 + exp(-md * 28.0) * 0.08) * uMoon.z;",
    "  return c * above;",
    "}",
    "// tinted glass pane: quiet vignette + a diagonal sheen glued to the glass. Opaque.",
    "vec4 finish(vec3 col, vec2 g){",
    "  vec2 q = (g - vec2(0.5, 0.48)) * vec2(1.0, 0.95);",
    "  col *= mix(0.80, 1.0, ss(0.82, 0.22, length(q)));",
    "  float s = g.x + g.y * 0.55;",
    "  col += vec3(0.045, 0.05, 0.066) * ss(0.04, 0.0, abs(s - 1.06)) * 0.55;",
    "  col += vec3(0.035, 0.038, 0.048) * ss(0.012, 0.0, abs(s - 1.16)) * 0.6;",
    "  col += (hash21(gl_FragCoord.xy + fract(uTime * 7.0)) - 0.5) / 255.0;",
    "  return vec4(col, 1.0);",
    "}",
    ""
  ].join("\n");

  // ---------- Preset A: glass elevator over a cloud sea ----------
  var FRAG_A = COMMON + [
    "float deck(float x, float y, float top, float amp, float freq, float speed, out float rim){",
    "  float n = fbm(vec2(x * freq + uTime * speed, top * 9.0));",
    "  float edge = top + amp * (n - 0.5);",
    "  float d = edge - y;",
    "  rim = exp(-max(d, 0.0) * 55.0) * ss(-0.004, 0.004, d);",
    "  return ss(-0.006, 0.018, d);",
    "}",
    "void main(){",
    "  vec2 g = paneUv(); float a = aspect();",
    "  float yF = layerY(g.y, K_FAR), yM = layerY(g.y, K_MID), yN = layerY(g.y, K_NEAR);",
    "  vec2 p = vec2((g.x - 0.5) * a, yF);",
    "  float hor = uHorizonY;",
    "  float sh = clamp((yF - hor) / max(1.0 - hor, 0.1), 0.0, 1.0);",
    "  vec3 col = skyBase(sh);",
    "  col += vec3(0.72, 0.76, 0.9) * stars(p, 46.0, uTime) * 0.32 * uStars * ss(0.10, 0.5, sh);",
    "  col += uGlow * exp(-abs(yF - hor) * 12.0) * 0.5;",
    "  col += celestial(p, hor);",
    "  vec3 L = keyLight();",
    "  float rim;",
    "  // far deck right on the horizon (moves with the far layer)",
    "  float dF = deck(p.x, yF, hor - 0.01, 0.05, 2.6, 0.004, rim);",
    "  vec3 farCol = mix(uSkyHor * 0.78, vec3(0.19, 0.175, 0.215) * uLand, 0.5) + L * rim * 0.35;",
    "  col = mix(col, farCol, dF * 0.92);",
    "  // mid cloud sea: lit crests over a dark, shadowed body (contrast reads at night, noon and sunset)",
    "  float topM = hor - 0.09;",
    "  float dM = deck(p.x, yM, topM, 0.15, 1.45, 0.010, rim);",
    "  float shadeM = fbm3(vec2(p.x * 4.0 + uTime * 0.01, yM * 9.0));",
    "  float depthM = clamp((topM - yM) / 0.22, 0.0, 1.0) + (0.5 - shadeM) * 0.55;",
    "  vec3 lit = vec3(0.25, 0.235, 0.29) * uLand + L * 0.22;",
    "  vec3 body = vec3(0.05, 0.052, 0.078) * mix(vec3(1.0), uLand, 0.55);",
    "  vec3 midCol = mix(lit, body, ss(0.05, 0.85, depthM));",
    "  midCol += L * rim * 0.95;",
    "  col = mix(col, midCol, dM);",
    "  col *= 1.0 - 0.35 * ss(0.0, 0.05, topM - yM) * (1.0 - dM);",   // shadowed gap between decks
    "  // near wisps sliding past the glass (strong parallax, repeating bands)",
    "  float band = fract((yN + 0.10) / 0.82) * 0.82;",
    "  float bm = ss(0.0, 0.10, band) * ss(0.34, 0.15, band);",
    "  float wn = fbm(vec2(p.x * 2.4 + uTime * 0.028, yN * 3.2 - uTime * 0.01));",
    "  float wisp = ss(0.50, 0.78, wn) * bm;",
    "  col = mix(col, vec3(0.30, 0.285, 0.34) * min(uLand, vec3(1.3)) + L * 0.15, wisp * 0.42);",
    "  if (uFrame > 0.5) {",
    "    vec2 fc = gl_FragCoord.xy / uDpr;",
    "    // shaft beams sliding across the glass as the cab moves",
    "    float yPx = fc.y + uScrollPx * 0.6;",
    "    float beam = fract(yPx / 310.0) * 310.0;",
    "    float bl = ss(0.0, 1.5, beam) * ss(5.5, 4.0, beam);",
    "    col = mix(col, vec3(0.035, 0.037, 0.045), bl * 0.45);",
    "    col += vec3(0.10, 0.10, 0.13) * ss(5.5, 6.5, beam) * ss(7.5, 6.5, beam) * 0.4;",
    "    // glass mullion posts glued to the cab frame (k = 1)",
    "    float ex = min(fc.x, uWinRect.z - fc.x);",
    "    float pw = 7.0;",
    "    float pil = 1.0 - ss(pw - 0.6, pw + 0.6, ex);",
    "    float brush = vnoise(vec2(fc.x * 0.9, fc.y * 0.02)) * 0.012;",
    "    vec3 metal = vec3(0.058, 0.061, 0.070) + brush + vec3(0.03) * ss(0.0, pw, ex);",
    "    col = mix(col, metal, pil);",
    "    col += (vec3(0.16, 0.16, 0.22) + L * 0.25) * exp(-abs(ex - pw) * 0.8) * 0.45;",
    "  }",
    "  gl_FragColor = finish(col, g);",
    "}"
  ].join("\n");

  // ---------- Preset B: coastal stone gate over the sea ----------
  var FRAG_B = COMMON + [
    "void main(){",
    "  vec2 g = paneUv(); float a = aspect();",
    "  float yF = layerY(g.y, K_FAR), yM = layerY(g.y, K_MID);",
    "  vec2 p = vec2((g.x - 0.5) * a, yF);",
    "  float hor = uHorizonY;",
    "  float sh = clamp((yF - hor) / max(1.0 - hor, 0.1), 0.0, 1.0);",
    "  vec3 col = skyBase(sh) * vec3(0.95, 1.0, 1.08);",
    "  col += vec3(0.7, 0.75, 0.88) * stars(p + 3.3, 40.0, uTime) * 0.24 * uStars * ss(0.2, 0.6, sh);",
    "  col += uGlow * exp(-abs(yF - hor) * 11.0) * 0.38;",
    "  col += celestial(p, hor);",
    "  vec3 L = keyLight();",
    "  bool sunLead = uSun.z * 1.4 > uMoon.z;",
    "  vec2 m = sunLead ? vec2(uSun.x, hor + uSun.y) : vec2(uMoon.x, hor + uMoon.y);",
    "  vec3 refl = sunLead ? uSunCol * 1.2 * uSun.z : vec3(0.74, 0.76, 0.80) * uMoon.z;",
    "  if (yF < hor) {",
    "    // sea plane in true perspective; the eye height drops while you scroll down",
    "    float dy = max(hor - yF, 0.0015);",
    "    float camH = mix(0.80, 0.34, uNorm);",
    "    float z = camH / dy;",
    "    float xw = p.x * z;",
    "    float r1 = vnoise(vec2(xw * 0.9 + uTime * 0.05, z * 2.2 - uTime * 0.45));",
    "    float r2 = vnoise(vec2(xw * 2.3 - uTime * 0.07, z * 5.0 - uTime * 0.8));",
    "    float r3 = sin(z * 5.5 - uTime * 1.1 + vnoise(vec2(xw * 0.6, z * 0.3)) * 4.0);",
    "    float waves = r1 * 0.55 + r2 * 0.45;",
    "    vec3 water = mix(vec3(0.07, 0.085, 0.115), vec3(0.018, 0.026, 0.045), ss(0.0, 0.28, dy));",
    "    water += vec3(0.08, 0.10, 0.14) * ss(0.62, 0.92, waves) * 0.38;",
    "    water += vec3(0.07, 0.085, 0.12) * ss(0.86, 1.0, r3) * ss(0.12, 0.35, dy) * 0.6;",
    "    float w = 0.022 + dy * 0.55;",
    "    float rq = (p.x - m.x) / w;",
    "    float glit = ss(0.52, 0.86, waves * 0.7 + r2 * 0.3);",
    "    water += refl * exp(-rq * rq) * (0.05 + 0.42 * glit) * (0.55 + 0.45 * ss(0.0, 0.25, dy));",
    "    col = water * uLand + uSkyHor * 0.12 * (1.0 - ss(0.0, 0.3, dy));",
    "    col = mix(col, uSkyHor * 1.05 + vec3(0.03), exp(-dy * 26.0) * 0.75);",
    "  }",
    "  col = mix(col, uSkyHor * 1.05 + vec3(0.03), exp(-max(yF - hor, 0.0) * 22.0) * 0.55 * step(hor, yF));",
    "  // a distant headland sitting on the horizon (far layer)",
    "  float hH = hor + 0.012 + 0.05 * ridge1(p.x * 1.2 + 5.0, 2.0) * ss(-0.05, 0.35, p.x);",
    "  col = mix(col, mix(vec3(0.06, 0.065, 0.085) * uLand, uSkyHor, 0.35), ss(hH + 0.002, hH - 0.002, yF) * ss(hor - 0.002, hor + 0.004, yF));",
    "  // drifting sea fog bank on the mid layer: moves against the far sea as the window rises",
    "  float fog = ss(0.55, 0.80, fbm3(vec2(p.x * 1.8 + uTime * 0.012, yM * 5.0))) * ss(hor - 0.20, hor - 0.08, yM) * ss(hor + 0.06, hor - 0.02, yM);",
    "  col = mix(col, uSkyHor * 0.9 + vec3(0.025), fog * 0.45);",
    "  if (uFrame > 0.5) {",
    "    // stone arch springing from the jambs, glued to the frame (k = 1)",
    "    vec2 q = vec2((g.x - 0.5) * a, g.y);",
    "    float hw = 0.5 * a - 0.012;",
    "    float spring = 0.50;",
    "    float d = (q.y < spring) ? abs(q.x) - hw : length(vec2(q.x, q.y - spring)) - hw;",
    "    float fw = 1.2 / uRes.y * uDpr;",
    "    float wall = ss(-fw, fw, d);",
    "    float ring = 1.0 - ss(0.055, 0.058, d);",                     // voussoir ring band
    "    float ang = atan(q.y - spring, q.x);",
    "    float vj = abs(fract(ang / 0.21) - 0.5);",                    // radial joints
    "    vec2 bp = vec2(q.x * 9.0, q.y * 12.0);",
    "    bp.x += step(1.0, mod(floor(bp.y), 2.0)) * 0.5;",
    "    vec2 bf = fract(bp);",
    "    float mortar = (q.y > spring && ring > 0.5) ? ss(0.47, 0.44, vj) : ss(0.0, 0.05, bf.x) * ss(0.0, 0.08, bf.y);",
    "    vec3 stone = (vec3(0.052, 0.054, 0.062) + vnoise(bp * 3.0) * 0.014) * min(uLand, vec3(1.35));",
    "    stone *= mix(0.70, 1.0, mortar);",
    "    stone += L * 0.10 * ring * step(spring, q.y);",
    "    stone = mix(stone, vec3(0.085, 0.092, 0.112) + L * 0.12, ss(0.022, 0.0, d) * 0.85);",  // lit intrados bevel
    "    col *= mix(1.0, 0.6, ss(-0.06, 0.0, d) * (1.0 - wall));",      // occlusion inside the reveal
    "    col = mix(col, stone, wall);",
    "  }",
    "  gl_FragColor = finish(col, g);",
    "}"
  ].join("\n");

  // ---------- Preset C: open window, misty mountain ridges ----------
  var FRAG_C = COMMON + [
    "void main(){",
    "  vec2 g = paneUv(); float a = aspect();",
    "  float yF = layerY(g.y, K_FAR), yM = layerY(g.y, K_MID), yN = layerY(g.y, K_NEAR);",
    "  vec2 p = vec2((g.x - 0.5) * a, yF);",
    "  float hor = uHorizonY;",
    "  float sh = clamp((yF - hor) / max(1.0 - hor, 0.1), 0.0, 1.0);",
    "  vec3 col = skyBase(sh);",
    "  col += vec3(0.8, 0.78, 0.86) * stars(p + 9.1, 44.0, uTime) * 0.24 * uStars * ss(0.3, 0.75, sh);",
    "  col += celestial(p, hor);",
    "  vec3 L = keyLight();",
    "  vec3 cityGlow = vec3(0.34, 0.19, 0.10) * 0.22 * uStars;",
    "  col += (uGlow * 0.6 + cityGlow) * exp(-abs(yF - hor) * 9.0) * (0.7 + 0.3 * vnoise(vec2(p.x * 3.0, 0.0)));",
    "  vec3 haze = mix(vec3(0.175, 0.145, 0.17), uSkyHor * 0.9 + vec3(0.02), 0.6);",
    "  float fw = 1.2 * uDpr / uRes.y;",
    "  // far ridge on the horizon (far layer)",
    "  float hF = hor + 0.02 + 0.10 * ridge1(p.x * 1.5 + 3.0, 0.0);",
    "  float mF = ss(hF + fw, hF - fw, yF);",
    "  vec3 farCol = mix(vec3(0.145, 0.12, 0.17) * uLand, haze, 0.45);",
    "  vec2 lc = floor(vec2(p.x * 90.0, yF * 90.0));",
    "  float lights = step(0.975, hash21(lc)) * ss(hor + 0.03, hor - 0.01, yF) * ss(hor - 0.07, hor - 0.02, yF);",
    "  farCol += vec3(0.85, 0.58, 0.32) * lights * 0.24 * uStars * (0.7 + 0.3 * sin(uTime * 2.0 + hash21(lc) * 20.0));",
    "  col = mix(col, farCol, mF);",
    "  col = mix(col, haze, ss(hF, hF - 0.12, yF) * 0.45 * (0.6 + 0.4 * fbm3(vec2(p.x * 2.0 + uTime * 0.01, yF * 6.0))));",
    "  // mid ridge (moderate parallax) with mist pooling under the crest",
    "  float hM = hor - 0.12 + 0.13 * ridge1(p.x * 2.1 + 11.0, 4.0);",
    "  float mM = ss(hM + fw, hM - fw, yM);",
    "  vec3 midCol = vec3(0.088, 0.084, 0.118) + (vec3(0.16, 0.11, 0.11) + L * 0.4) * exp(-max(hM - yM, 0.0) * 90.0) * 0.55;",   // max(): no exp overflow (inf * 0 = NaN) above the crest
    "  col = mix(col, midCol * uLand, mM);",
    "  float mistM = ss(hM - 0.02, hM - 0.17, yM) * (0.45 + 0.55 * fbm(vec2(p.x * 2.6 + uTime * 0.018, yM * 7.0)));",
    "  col = mix(col, vec3(0.155, 0.145, 0.18) * uLand, mistM * 0.6 * mM);",
    "  // near ridge (strong parallax): tree-line silhouette",
    "  float hN = 0.06 + 0.11 * ridge1(p.x * 2.7 + 27.0, 9.0) + 0.009 * vnoise(vec2(p.x * 70.0, 2.0));",
    "  float mN = ss(hN + fw, hN - fw, yN);",
    "  vec3 nearCol = vec3(0.044, 0.046, 0.062) + (vec3(0.12, 0.08, 0.07) + L * 0.3) * exp(-max(hN - yN, 0.0) * 140.0) * 0.45;",
    "  col = mix(col, nearCol * min(uLand, vec3(1.4)), mN);",
    "  if (uFrame > 0.5) {",
    "    vec2 fc = gl_FragCoord.xy / uDpr;",
    "    // balcony railing just outside the sill (near layer: rises fastest into view)",
    "    float yr = (yN - 0.20) * uWinRect.w;",                        // px relative to the rail top bar
    "    float rail = ss(-0.8, 0.8, yr) * ss(4.8, 3.2, yr);",
    "    float bot = ss(-0.8, 0.8, yr + 46.0) * ss(3.6, 2.0, yr + 46.0);",
    "    float bal = step(yr, 0.0) * step(-46.0, yr) * ss(1.6, 0.8, abs(fract(fc.x / 17.0) - 0.5) * 17.0);",
    "    vec3 iron = vec3(0.042, 0.042, 0.052);",
    "    col = mix(col, iron, max(max(rail, bot), bal));",
    "    col += (vec3(0.14, 0.11, 0.10) + L * 0.35) * rail * ss(2.0, 4.0, yr) * 0.5;",
    "    // open casement shutters folded against the jambs (glued, k = 1)",
    "    float ex = min(fc.x, uWinRect.z - fc.x);",
    "    float sw = 17.0;",
    "    float sh2 = 1.0 - ss(sw - 0.6, sw + 0.6, ex);",
    "    float slat = fract(fc.y / 6.0);",
    "    vec3 wood = vec3(0.062, 0.050, 0.047) * mix(0.72, 1.06, ss(0.0, 0.3, slat));",
    "    wood += vec3(0.022) * ss(0.0, sw, ex);",
    "    col = mix(col, wood, sh2);",
    "    col += (vec3(0.20, 0.13, 0.10) + L * 0.3) * exp(-abs(ex - sw) * 0.7) * 0.32;",
    "  }",
    "  gl_FragColor = finish(col, g);",
    "}"
  ].join("\n");

  var SOURCES = [FRAG_A, FRAG_B, FRAG_C];
  var UNIFORMS = ["uRes", "uDpr", "uTime", "uWinRect", "uWinOff", "uNorm", "uScrollPx", "uHorizonY", "uFrame",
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
    var span = 0.40 * aspect;
    // sun: rises 06:00, sets 18:36; moon: rises ~18:30, sets ~06:30 (elevation in far-layer uv)
    var df = (h - 6.0) / 12.6, sunEl = 0.42 * Math.sin(Math.PI * df) - 0.03;
    var sunVis = df > -0.05 && df < 1.05 ? smooth01((sunEl + 0.04) / 0.07) : 0;
    var low = smooth01((sunEl - 0.04) / 0.28);
    var sunCol = lerp3([0.95, 0.5, 0.28], [0.92, 0.86, 0.74], low).map(function (v) { return v * 0.6; });
    var nf = (((h - 18.5) % 24) + 24) % 24 / 12, moonEl = nf <= 1 ? 0.38 * Math.sin(Math.PI * nf) - 0.02 : -1;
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

  // visible band of the pane in device px, measured from the canvas bottom (GL origin)
  function visibleBand(s, dpr, H) {
    var y0 = Math.max(0, Math.floor(s.visFrom * dpr));
    return y0 >= H ? null : { y: y0, h: H - y0 };
  }

  function create(canvas) {
    var gl = null;
    try {
      gl = canvas.getContext("webgl", { alpha: false, antialias: false, depth: false, stencil: false, powerPreference: "low-power" }) ||
           canvas.getContext("experimental-webgl", { alpha: false });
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
      return fallback(canvas, "셰이더를 초기화하지 못해 정적 그라데이션으로 대체했습니다", true);
    }

    var buf = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, buf);
    gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-1, -1, 3, -1, -1, 3]), gl.STATIC_DRAW);
    gl.enableVertexAttribArray(0);
    gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 0, 0);
    gl.disable(gl.DEPTH_TEST);
    gl.disable(gl.BLEND);
    gl.enable(gl.SCISSOR_TEST);

    var dpr = 1;
    function resize(cssW, cssH, ratio) {
      dpr = ratio;
      var w = Math.max(1, Math.round(cssW * ratio)), h = Math.max(1, Math.round(cssH * ratio));
      if (canvas.width !== w || canvas.height !== h) { canvas.width = w; canvas.height = h; }
      gl.viewport(0, 0, w, h);
    }

    // returns false when no pixel of the pane is on screen (nothing drawn)
    function render(s) {
      var band = visibleBand(s, dpr, canvas.height);
      if (!band) return false;
      gl.scissor(0, band.y, canvas.width, band.h);   // hard clip: only the visible pane rows are shaded
      var pr = progs[s.preset] || progs[0];
      gl.useProgram(pr.p);
      var u = pr.u;
      gl.uniform2f(u.uRes, canvas.width, canvas.height);
      gl.uniform1f(u.uDpr, dpr);
      gl.uniform1f(u.uTime, s.time);
      gl.uniform4f(u.uWinRect, s.winRect[0], s.winRect[1], s.winRect[2], s.winRect[3]);
      gl.uniform1f(u.uWinOff, s.winOff);
      gl.uniform1f(u.uNorm, s.norm);
      gl.uniform1f(u.uScrollPx, s.scrollPx);
      gl.uniform1f(u.uHorizonY, s.horizonY);
      gl.uniform1f(u.uFrame, s.frame ? 1 : 0);
      var tp = timePalette(s.timeOfDay, s.winRect[2] / Math.max(1, s.winRect[3]));
      gl.uniform1f(u.uTimeOfDay, s.timeOfDay);
      gl.uniform3fv(u.uSkyTop, tp.skyTop); gl.uniform3fv(u.uSkyHor, tp.skyHor);
      gl.uniform3fv(u.uGlow, tp.glow); gl.uniform3fv(u.uLand, tp.land);
      gl.uniform3fv(u.uSunCol, tp.sunCol); gl.uniform3fv(u.uSun, tp.sun); gl.uniform3fv(u.uMoon, tp.moon);
      gl.uniform1f(u.uStars, tp.stars);
      gl.drawArrays(gl.TRIANGLES, 0, 3);   // the single +1 draw call
      return true;
    }

    return { ok: true, resize: resize, render: render };
  }

  // Canvas 2D graceful fallback: static preset-tinted gradient, still world-anchored
  // (the horizon stays put on screen while the pane rises) and still opaque.
  function fallback(canvas, msg) {
    var ctx = canvas.getContext("2d");
    var TINTS = [["#2d2430", "#17161f", "#0c0d14"], ["#1b2230", "#0c1220", "#060a12"], ["#3a2622", "#1b1622", "#0b0c14"]];
    var dpr = 1;
    return {
      ok: false, fallback: true, message: msg,
      resize: function (w, h, ratio) { dpr = ratio; canvas.width = Math.round(w * ratio); canvas.height = Math.round(h * ratio); },
      render: function (s) {
        if (!ctx) return false;
        var W = canvas.width, H = canvas.height, t = TINTS[s.preset] || TINTS[0];
        var shift = (1 - 0.10) * s.winOff * H;               // far layer offset in device px
        var horY = H - (s.horizonY * H) - shift;              // canvas-space y of the horizon
        var g = ctx.createLinearGradient(0, horY - H, 0, horY + H * 0.6);
        g.addColorStop(0, t[2]); g.addColorStop(0.62, t[0]); g.addColorStop(1, t[1]);
        ctx.fillStyle = g; ctx.fillRect(0, 0, W, H);
        return true;
      }
    };
  }

  window.CrsBackdrop = { create: create, timePalette: timePalette };
})();
