/* v3 · 3D scenery seen through the floor-attached window bay.
   Every preset is a real 3D view: a pinhole camera (ro, rd) whose image plane
   is anchored to the rail, not to the moving opening:
     q  = ((x - W/2) / H, (y - D) / H - HOR)      D = px the pane still sits below rest
     rd = normalize(q.x, q.y - tilt, F)
   so the opening uncovers a world that stays put on screen, and as the user
   scrolls up (window moves down, D increases), "elev" (D / H, 1:1 with scroll)
   raises the eye and pitches the view steeper downward, which gives true
   depth parallax (near ground moves down, wider ground/floor opens below).
     0 ocean   — analytic water plane t = ro.y / -rd.y, 6 sharp wave octaves
                 faded by pixel footprint, Schlick Fresnel sky reflection,
                 sun/moon glitter path, perspective cloud plane, horizon mist
     1 meadow  — bounded heightfield march (24 steps, 2-octave LOD) + normals,
                 grazing-ray crest AA, travelling wind bands, blade sheen,
                 flowers, cloud shadows, fireflies
     2 rain    — bokeh light planes at depths 3/6/12/24 + skyline at 34, wet
                 street mirror below the horizon, refracting drops glued to the
                 glass, three depths of slanted rain
     3 cloud   — 7 depth-sliced domain-warped cloud planes composited front to
                 back with sun-offset self-shadow and HG silver lining, ridged
                 mountains at 24 emerging through the deck, low-sun shafts,
                 stars and aurora at night
   One full-screen triangle, one program per preset (+1 draw call), scissored
   to the visible rows of the pane. Output is opaque, ACES tonemapped. */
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
    "uniform vec2 uRes;",       // canvas size in device px
    "uniform float uDpr;",
    "uniform float uTime;",
    "uniform vec4 uWin;",       // x: pane width, y: pane height (css px), z: px below rest (1:1 with scrollTop), w: elev 0..1 (1:1 with scroll)
    "uniform vec3 uSunDir;",
    "uniform vec3 uMoonDir;",
    "uniform vec3 uSunCol;",    // includes visibility
    "uniform vec3 uMoonCol;",
    "uniform vec3 uKeyDir;",    // dominant light (sun by day, moon by night)
    "uniform vec3 uKeyCol;",
    "uniform vec3 uZen;",
    "uniform vec3 uHor;",
    "uniform vec3 uGlow;",
    "uniform vec3 uAmb;",
    "uniform vec4 uMisc;",      // x: stars, y: night 0..1, z: hour, w: dawn mist
    "",
    "const float F = 1.2;",     // focal length (vertical fov ~ 45 deg)
    "const float HOR = 0.46;",  // rest horizon height in pane heights
    "",
    "float ss(float a, float b, float x){ float t = clamp((x - a) / (b - a), 0.0, 1.0); return t * t * (3.0 - 2.0 * t); }",
    "float hash21(vec2 p){ p = fract(p * vec2(234.34, 435.345)); p += dot(p, p + 34.23); return fract(p.x * p.y); }",
    "float vn(vec2 p){",
    "  vec2 i = floor(p); vec2 f = fract(p); vec2 u = f * f * (3.0 - 2.0 * f);",
    "  float a = hash21(i), b = hash21(i + vec2(1.0, 0.0)), c = hash21(i + vec2(0.0, 1.0)), d = hash21(i + vec2(1.0, 1.0));",
    "  return mix(mix(a, b, u.x), mix(c, d, u.x), u.y);",
    "}",
    "const mat2 ROT = mat2(1.6, 1.2, -1.2, 1.6);",
    "float fbm3(vec2 p){ float v = 0.0, a = 0.5; for (int i = 0; i < 3; i++) { v += a * vn(p); p = ROT * p + 3.1; a *= 0.5; } return v / 0.875; }",
    "float fbm4(vec2 p){ float v = 0.0, a = 0.5; for (int i = 0; i < 4; i++) { v += a * vn(p); p = ROT * p + 3.1; a *= 0.5; } return v / 0.9375; }",
    "vec2 viewQ(){ vec2 fc = gl_FragCoord.xy / uDpr; return vec2((fc.x - 0.5 * uWin.x) / uWin.y, (fc.y - uWin.z) / uWin.y - HOR); }",
    "vec2 glassUv(){ return gl_FragCoord.xy / uDpr / uWin.y; }",                 // glued to the pane
    "vec3 viewRay(vec2 q, float tilt){ return normalize(vec3(q.x, q.y - tilt, F)); }",
    "float pxWorld(float t){ return t / (F * uWin.y * uDpr); }",                // world size of one device px at distance t
    "",
    "vec3 skyCol(vec3 rd){",
    "  float y = max(rd.y, 0.0);",
    "  vec3 c = mix(uHor, uZen, ss(-0.01, 0.45, sqrt(y) * 0.75 + y * 0.5));",
    "  float sd = max(dot(rd, uSunDir), 0.0);",
    "  c += uGlow * (0.32 * exp(-y * 8.0) + 0.6 * pow(sd, 6.0) * exp(-y * 2.5));",
    "  return c;",
    "}",
    "vec3 haze(vec3 rd){ return skyCol(normalize(vec3(rd.x, 0.0, rd.z))); }",
    "vec3 sunMoon(vec3 rd){",
    "  float sd = dot(rd, uSunDir), md = dot(rd, uMoonDir);",
    "  vec3 c = uSunCol * (ss(0.99955, 0.99972, sd) * 4.0 + pow(max(sd, 0.0), 900.0) * 1.5 + pow(max(sd, 0.0), 70.0) * 0.10);",
    "  float disc = ss(0.99958, 0.99972, md);",
    "  float maria = 0.82 + 0.18 * vn((rd.xy - uMoonDir.xy) * 260.0);",
    "  c += uMoonCol * (disc * 2.4 * maria + pow(max(md, 0.0), 300.0) * 0.5 + pow(max(md, 0.0), 30.0) * 0.06);",
    "  return c;",
    "}",
    "float starField(vec3 rd){",
    "  vec2 p = rd.xy / max(rd.z, 0.2) * 64.0;",
    "  vec2 c = floor(p); vec2 f = fract(p) - 0.5;",
    "  float h = hash21(c);",
    "  vec2 o = (vec2(hash21(c + 7.1), hash21(c + 3.7)) - 0.5) * 0.6;",
    "  float d = length(f - o);",
    "  float tw = 0.6 + 0.4 * sin(uTime * (0.7 + h * 1.8) + h * 50.0);",
    "  return step(0.93, h) * max(0.0, 1.0 - d / 0.2) * tw * (0.35 + 0.65 * hash21(c + 1.3)) * ss(0.01, 0.15, rd.y);",
    "}",
    "// perspective cloud plane overhead (shared by ocean and meadow)",
    "vec4 skyClouds(vec3 ro, vec3 rd, float height, float cover){",
    "  if (rd.y < 0.012) return vec4(0.0);",
    "  float t = (height - ro.y) / rd.y;",
    "  vec2 p = (ro.xz + rd.xz * t) * 0.035 + vec2(uTime * 0.010, uTime * 0.004);",
    "  vec2 w = vec2(vn(p * 0.8 + 3.0), vn(p * 0.8 - 2.0)) - 0.5;",
    "  float n = fbm3(p + w * 0.9);",
    "  float a = ss(cover, cover + 0.30, n) * ss(0.012, 0.11, rd.y);",
    "  float fwd = pow(max(dot(rd, uSunDir), 0.0), 4.0);",
    "  vec3 c = uAmb * 0.78 + uKeyCol * (0.28 + 0.55 * fwd) * (1.15 - 0.6 * ss(0.5, 0.95, n)) + uGlow * 0.45 * exp(-rd.y * 5.0);",
    "  return vec4(c, a * 0.9);",
    "}",
    "vec3 aces(vec3 x){ return clamp((x * (2.51 * x + 0.03)) / (x * (2.43 * x + 0.59) + 0.14), 0.0, 1.0); }",
    "// tinted glass, dark-UI exposure: tonemap, a quiet vignette glued to the pane, dither. Opaque.",
    "vec4 finish(vec3 col){",
    "  col = aces(max(col, vec3(0.0)) * 0.95);",
    "  col = pow(col, vec3(0.92)) * 0.9;",
    "  vec2 g = gl_FragCoord.xy / uRes;",
    "  col *= mix(0.80, 1.0, ss(0.86, 0.28, length((g - vec2(0.5, 0.52)) * vec2(1.0, 0.92))));",
    "  col += (hash21(gl_FragCoord.xy + fract(uTime * 7.0)) - 0.5) / 255.0;",
    "  return vec4(col, 1.0);",
    "}",
    ""
  ].join("\n");

  // ---------- 0 · ocean ----------
  var FRAG_OCEAN = COMMON + [
    "float waves(vec2 p, float fp, out vec2 grad){",
    "  float h = 0.0, amp = 0.26, fr = 0.42, ang = 0.35;",
    "  grad = vec2(0.0);",
    "  for (int i = 0; i < 6; i++) {",
    "    vec2 d = vec2(sin(ang), cos(ang));",
    "    float ph = dot(d, p) * fr + uTime * sqrt(9.8 * fr) * 0.55 + float(i) * 1.7;",
    "    float w = exp(sin(ph) - 1.0);",                                       // sharp crests, wide troughs
    "    float fade = 1.0 - ss(0.45, 1.3, fr * fp);",                          // drop octaves finer than ~2 px: no moire
    "    h += amp * w * fade;",
    "    grad += d * (amp * w * cos(ph) * fr * fade);",
    "    amp *= 0.6; fr *= 1.9; ang += 2.39996;",
    "  }",
    "  return h;",
    "}",
    "void main(){",
    "  vec2 q = viewQ();",
    "  float elev = uWin.w;",
    "  float tilt = mix(0.02, 0.14, elev);",
    "  vec3 rd = viewRay(q, tilt);",
    "  vec3 ro = vec3(0.0, mix(1.3, 5.0, elev), 0.0);",
    "  vec3 col;",
    "  if (rd.y >= 0.0) {",
    "    col = skyCol(rd) + vec3(0.75, 0.8, 1.0) * starField(rd) * uMisc.x;",
    "    vec4 cl = skyClouds(ro, rd, 9.0, 0.50);",
    "    col += sunMoon(rd) * (1.0 - cl.a);",
    "    col = mix(col, cl.rgb, cl.a);",
    "    col = mix(col, haze(rd) + uGlow * 0.08, exp(-rd.y * 60.0) * 0.65);",   // horizon mist
    "  } else {",
    "    float ry = min(rd.y, -1e-4);",
    "    float t = ro.y / -ry;",
    "    vec3 p = ro + rd * t;",
    "    float fp = pxWorld(t) / sqrt(-ry);",
    "    vec2 gr; float h = waves(p.xz + vec2(0.0, uTime * 0.25), fp, gr);",
    "    vec3 n = normalize(vec3(-gr.x * 0.55, 1.0, -gr.y * 0.55));",
    "    vec3 r = reflect(rd, n); r.y = abs(r.y);",
    "    float fres = 0.02 + 0.98 * pow(1.0 - max(dot(-rd, n), 0.0), 5.0);",
    "    vec3 refl = skyCol(r);",
    "    vec4 rc = skyClouds(ro, r, 9.0, 0.50);",
    "    refl = mix(refl, rc.rgb, rc.a * 0.7);",
    "    vec3 light = uAmb * 0.9 + uKeyCol * (0.25 + 0.55 * max(uKeyDir.y, 0.0));",
    "    vec3 body = vec3(0.004, 0.040, 0.066) * light + vec3(0.02, 0.24, 0.21) * h * light * (0.6 + 0.8 * max(dot(n, uKeyDir), 0.0));",
    "    col = mix(body, refl, fres);",
    "    // sun / moon: tight specular + a broad lobe broken into glitter on facing facets",
    "    float sd = max(dot(r, uSunDir), 0.0), md = max(dot(r, uMoonDir), 0.0);",
    "    float sp = hash21(floor(p.xz * vec2(5.0, 2.5)) + floor(uTime * 5.0));",
    "    float gf = 1.0 - ss(0.04, 0.22, fp * 5.0);",
    "    float glit = 0.35 + 2.2 * step(0.84, sp) * gf;",
    "    col += uSunCol * (pow(sd, 700.0) * 10.0 + pow(sd, 80.0) * 0.32 * glit);",
    "    col += uMoonCol * (pow(md, 500.0) * 7.0 + pow(md, 50.0) * 0.55 * glit);",
    "    col += vec3(0.9, 0.95, 1.0) * ss(0.36, 0.52, h) * (uAmb * 0.25 + uKeyCol * 0.12) * gf;",   // crest foam
    "    col = mix(col, haze(rd) + uGlow * 0.08, 1.0 - exp(-t * 0.011));",
    "  }",
    "  gl_FragColor = finish(col);",
    "}"
  ].join("\n");

  // ---------- 1 · meadow ----------
  var FRAG_MEADOW = COMMON + [
    "float terr(vec2 p){ return 1.3 * vn(p * 0.08) + 0.55 * vn(p * 0.2 + 3.0) + 0.2 * vn(p * 0.5 + 7.0) - 1.0; }",
    "float terrM(vec2 p){ return 1.3 * vn(p * 0.08) + 0.55 * vn(p * 0.2 + 3.0) - 0.9; }",   // march LOD: the fine octave averages out (+-0.1)
    "vec3 motes(vec2 q, float tilt){",
    "  vec3 acc = vec3(0.0);",
    "  for (int i = 0; i < 3; i++) {",
    "    float fi = float(i);",
    "    float sc = 7.0 + fi * 5.0;",
    "    vec2 p = q * sc + vec2(uTime * 0.12 * (1.0 + fi * 0.4), uWin.w * sc * (0.5 - fi * 0.12)) + fi * 13.1;",
    "    vec2 c = floor(p); vec2 f = fract(p);",
    "    float h = hash21(c + fi * 7.0);",
    "    vec2 o = 0.5 + 0.3 * vec2(sin(uTime * (0.5 + h) + h * 30.0), cos(uTime * (0.4 + h * 0.7) + h * 17.0));",
    "    float d = length(f - o);",
    "    float blink = ss(0.1, 1.0, sin(uTime * (0.9 + h * 1.6) + h * 40.0));",
    "    float night = uMisc.y;",
    "    vec3 fly = vec3(1.0, 0.82, 0.32) * exp(-d * d * 260.0) * 2.2 * blink * night * step(0.72, h);",
    "    vec3 pollen = vec3(1.0, 0.96, 0.80) * exp(-d * d * 2200.0) * 0.16 * blink * (1.0 - night) * step(0.86, h);",
    "    acc += (fly + pollen) * (1.0 - fi * 0.25);",
    "  }",
    "  return acc * ss(0.10, -0.05, q.y - tilt);",
    "}",
    "const float TMAX = 70.0;",
    "vec3 ground(vec3 ro, vec3 rd, float t){",
    "  vec3 p = ro + rd * t;",
    "  float e = 0.02 + 0.004 * t;",
    "  float h0 = terr(p.xz);",
    "  vec3 n = normalize(vec3(h0 - terr(p.xz + vec2(e, 0.0)), e, h0 - terr(p.xz + vec2(0.0, e))));",
    "  vec2 wd = vec2(0.8, -0.6);",
    "  float pat = vn(p.xz * 0.35);",
    "  vec3 alb = mix(vec3(0.045, 0.16, 0.022), vec3(0.19, 0.34, 0.05), pat);",
    "  alb = mix(alb, vec3(0.30, 0.27, 0.08), ss(0.62, 0.9, vn(p.xz * 0.12 + 11.0)) * 0.55);",
    "  // traveling wind bands: the grass bends and flashes its lighter underside",
    "  float wave = sin(dot(p.xz, wd) * 0.55 - uTime * 1.6 + 2.2 * vn(p.xz * 0.12));",
    "  float band = ss(0.15, 1.0, wave);",
    "  float nearF = 1.0 - ss(2.5, 9.0, t);",
    "  float blade = vn(vec2(dot(p.xz, vec2(-wd.y, wd.x)) * 26.0, dot(p.xz, wd) * 4.0 + band * 0.8));",
    "  alb *= mix(1.0, 0.65 + 0.7 * blade, nearF);",
    "  float dif = max(dot(n, uKeyDir), 0.0);",
    "  float cs = ss(0.42, 0.70, fbm3(p.xz * 0.045 + wd * uTime * 0.08));",     // drifting cloud shadows
    "  float sh = 1.0 - 0.6 * cs * (1.0 - uMisc.y);",
    "  vec3 lit = uKeyCol * dif * sh * 1.35 + uAmb * (0.18 + 0.30 * n.y);",
    "  vec3 col = alb * lit;",
    "  float rim = pow(1.0 - max(dot(-rd, n), 0.0), 2.0);",
    "  float bandFar = 1.0 - 0.6 * ss(18.0, 55.0, t);",
    "  col += (uKeyCol * 0.30 * sh + uAmb * 0.10) * vec3(0.80, 1.0, 0.45) * band * (0.35 + 0.65 * rim) * bandFar;",
    "  col *= 1.0 - 0.32 * ss(0.2, 1.0, -wave) * bandFar;",
    "  // wildflowers in the near/mid field",
    "  vec2 fc = p.xz * 2.2; vec2 ci = floor(fc); float fh = hash21(ci);",
    "  vec2 fo = vec2(hash21(ci + 3.1), hash21(ci + 5.7)) * 0.6 + 0.2;",
    "  float fl = step(0.92, fh) * ss(0.14, 0.06, length(fract(fc) - fo)) * (1.0 - ss(7.0, 15.0, t));",
    "  vec3 fcol = fh > 0.975 ? vec3(0.95, 0.92, 0.86) : fh > 0.955 ? vec3(0.98, 0.78, 0.22) : fh > 0.94 ? vec3(0.9, 0.38, 0.55) : vec3(0.58, 0.48, 0.95);",
    "  col = mix(col, fcol * (uKeyCol * (0.3 + 0.7 * dif) * sh + uAmb * 0.7) * 0.6, fl);",
    "  float mistK = 0.015 * (1.0 + 2.2 * uMisc.w);",
    "  float fog = max(1.0 - exp(-t * mistK), ss(0.55 * TMAX, TMAX, t));",   // fully hazed by the far lid
    "  return mix(col, haze(rd) + uGlow * 0.06, fog);",
    "}",
    "void main(){",
    "  vec2 q = viewQ();",
    "  float elev = uWin.w;",
    "  float tilt = mix(0.02, 0.14, elev);",
    "  vec3 rd = viewRay(q, tilt);",
    "  vec2 o = vec2(14.0, uTime * 0.12);",
    "  float gh = max(terr(o), -0.35);",
    "  vec3 ro = vec3(o.x, gh + mix(0.75, 3.0, elev), o.y);",
    "  float topH = 1.05;",
    "  float tMax = TMAX;",
    "  if (rd.y > 0.0) tMax = min(tMax, (topH - ro.y) / rd.y);",
    "  float t = 0.25, tPrev = 0.25, d = 1.0, dPrev = 1.0;",
    "  float mr = 1e3, tm = 0.0;",                                             // closest grazing approach (for a soft crest)
    "  bool hit = false, past = false;",
    "  if (tMax > 0.0) {",
    "    for (int i = 0; i < 24; i++) {",
    "      vec3 p = ro + rd * t;",
    "      d = p.y - terrM(p.xz);",
    "      if (d < 0.0) { hit = true; break; }",
    "      if (t > tMax) { past = true; break; }",
    "      float r = d / t; if (r < mr) { mr = r; tm = t; }",
    "      tPrev = t; dPrev = d;",
    "      t += max(d * (0.8 + 0.03 * t), 0.03 * t + 0.02);",
    "    }",
    "    if (hit) t = tPrev + (t - tPrev) * dPrev / max(dPrev - d, 1e-4);",
    "    else if (!past && t <= tMax) hit = true;",                             // out of steps below the lid: far ground
    "  }",
    "  vec3 col;",
    "  if (hit) {",
    "    col = ground(ro, rd, t);",
    "  } else {",
    "    col = skyCol(rd) + vec3(0.75, 0.8, 1.0) * starField(rd) * uMisc.x;",
    "    vec4 cl = skyClouds(ro, rd, 10.0, 0.52);",
    "    col += sunMoon(rd) * (1.0 - cl.a);",
    "    col = mix(col, cl.rgb, cl.a);",
    "    float hw = mix(0.45 + 0.4 * uMisc.w, 1.0, ss(0.0, -0.03, rd.y));",
    "    col = mix(col, haze(rd) + uGlow * 0.06, exp(-max(rd.y, 0.0) * 40.0) * hw);",
    "    // anti-aliased crest: a ray that grazed within ~2 px of a ridge takes part of its color",
    "    float cov = ss(2.2 / (F * uWin.y * uDpr), 0.0, mr);",
    "    if (cov > 0.0) col = mix(col, ground(ro, rd, tm), cov);",
    "  }",
    "  col += motes(q, tilt);",
    "  gl_FragColor = finish(col);",
    "}"
  ].join("\n");

  // ---------- 2 · rain-streaked glass, bokeh city ----------
  var FRAG_RAIN = COMMON + [
    "vec3 bokeh(vec2 P, float cell, float rad, float seed, float pxCell, float bright, float stretch, float dmul){",
    "  vec2 g = vec2(P.x, P.y * stretch) / cell;",
    "  vec2 c = floor(g); vec2 f = fract(g);",
    "  float h = hash21(c + seed);",
    "  float yW = (c.y + 0.5) * cell / stretch;",
    "  float dens = mix(0.06, 0.40, ss(5.5, 0.6, yW)) * step(-0.2, yW) * dmul;",   // dense along the street band
    "  if (h > dens) return vec3(0.0);",
    "  float r = rad * (0.6 + 0.4 * hash21(c + seed + 4.4));",
    "  vec2 o = 0.5 + (vec2(hash21(c + seed + 1.3), hash21(c + seed + 2.9)) - 0.5) * (1.0 - 2.0 * r);",
    "  float d = length(f - o);",
    "  float aa = 1.4 / pxCell + r * 0.12;",                                    // defocused edge, never razor sharp
    "  float disk = ss(r + aa, r - aa, d) * 0.55;",                             // translucent circle of confusion
    "  float rim = ss(r * 0.5, r, d);",
    "  float k = hash21(c + seed + 8.8);",
    "  vec3 tc = k < 0.34 ? vec3(1.0, 0.58, 0.26) : k < 0.52 ? vec3(1.0, 0.40, 0.14) : k < 0.70 ? vec3(0.32, 0.80, 1.0) : k < 0.84 ? vec3(1.0, 0.26, 0.22) : vec3(0.95, 0.90, 0.82);",
    "  float flick = 0.82 + 0.18 * sin(uTime * (0.4 + 2.5 * k) + h * 31.0);",
    "  return tc * disk * (0.42 + 0.58 * rim) * bright * flick;",
    "}",
    "float streaks(vec2 q, float dens, float speed, float seed, float len){",
    "  vec2 p = vec2(q.x - q.y * 0.22, q.y) * dens;",                         // slanted rain
    "  float cx = floor(p.x); float h = hash21(vec2(cx, seed));",
    "  float x = fract(p.x) - 0.5 - (h - 0.5) * 0.5;",
    "  float y = fract(p.y * 0.07 + uTime * speed * (0.8 + 0.4 * h) + h * 13.0);",
    "  float w = max(0.05, 0.9 * dens / uWin.y / uDpr);",
    "  return ss(w, 0.0, abs(x)) * ss(0.0, 0.03, y) * ss(len, 0.0, y) * step(0.45, h);",
    "}",
    "// water on the glass: static beads + sliding drops with trails; returns a refraction offset in view units",
    "vec2 glassDrops(vec2 g, out float hl, out float edge){",
    "  vec2 off = vec2(0.0); hl = 0.0; edge = 0.0;",
    "  for (int i = 0; i < 2; i++) {",
    "    float fi = float(i);",
    "    float sc = 9.0 + fi * 10.0;",
    "    vec2 p = g * sc + fi * 7.3;",
    "    vec2 c = floor(p); vec2 f = fract(p);",
    "    float h = hash21(c + 17.0 * fi);",
    "    float r = 0.10 + 0.14 * hash21(c + 9.9);",
    "    vec2 o = 0.5 + (vec2(hash21(c + 3.3), hash21(c + 5.1)) - 0.5) * (1.0 - 2.0 * r);",
    "    vec2 v = (f - o) / r;",
    "    float d = length(v);",
    "    float m = step(0.5, h) * ss(1.0, 0.82, d);",
    "    off -= v * (r / sc) * 1.4 * m;",                                     // a bead is a tiny inverting lens
    "    edge = max(edge, m * ss(0.45, 1.0, d));",
    "    hl = max(hl, m * ss(0.32, 0.0, length(v - vec2(-0.32, 0.42))));",
    "  }",
    "  float sc = 5.0;",
    "  float cx = floor(g.x * sc); float h = hash21(vec2(cx, 41.0));",
    "  float dx = (fract(g.x * sc) - 0.5 - (h - 0.5) * 0.5) / sc;",
    "  float y0 = 1.15 - fract(uTime * (0.035 + 0.06 * h) + h * 7.0) * 1.4;",   // drop slides down the pane
    "  float dy = g.y - y0;",
    "  float r = 0.016 + 0.01 * h;",
    "  dx += sin(g.y * 31.0 + h * 9.0) * 0.004;",
    "  vec2 v = vec2(dx, dy * 0.82) / r;",
    "  float m = step(0.35, h) * ss(1.0, 0.8, length(v));",
    "  off -= v * r * 1.6 * m;",
    "  edge = max(edge, m * ss(0.45, 1.0, length(v)));",
    "  hl = max(hl, m * ss(0.3, 0.0, length(v - vec2(-0.3, 0.4))));",
    "  float tr = step(0.35, h) * step(0.0, dy) * (1.0 - ss(0.0, 0.32, dy)) * ss(0.0035, 0.0, abs(dx));",   // wet trail
    "  off += vec2(0.006, 0.0) * tr;",
    "  edge = max(edge, tr * 0.5);",
    "  return off;",
    "}",
    "void main(){",
    "  vec2 g = glassUv();",
    "  float hl, edge;",
    "  vec2 off = glassDrops(g, hl, edge);",
    "  vec2 q = viewQ() + off;",
    "  float elev = uWin.w;",
    "  float tilt = mix(0.02, 0.12, elev);",
    "  vec3 rd = viewRay(q, tilt);",
    "  vec3 ro = vec3(0.6 * sin(uTime * 0.025), mix(1.1, 3.8, elev), 0.0);",
    "  float night = uMisc.y;",
    "  float bright = mix(0.22, 1.0, night) + 0.25 * length(uGlow) * (1.0 - night);",
    "  // overcast sky: desaturated toward silver-blue, keeps the dusk/night tint",
    "  vec3 sky = skyCol(rd);",
    "  float l = dot(sky, vec3(0.3, 0.5, 0.2));",
    "  sky = mix(vec3(l) * vec3(0.80, 0.87, 1.0), sky, 0.5) * 0.85 + uGlow * 0.18 * exp(-max(rd.y, 0.0) * 6.0);",
    "  vec3 mist = mix(uHor, vec3(dot(uHor, vec3(0.33))), 0.4) * 0.8 + vec3(0.05, 0.04, 0.06) * night;",
    "  float zg = rd.y < -1e-4 ? ro.y * rd.z / -rd.y : 1e5;",                 // where the ray meets the wet street
    "  vec3 col = sky;",
    "  if (rd.y < 0.0) {",
    "    vec3 rs = skyCol(vec3(rd.x, -rd.y, rd.z));",
    "    float ll = dot(rs, vec3(0.3, 0.5, 0.2));",
    "    vec3 street = mix(vec3(ll) * vec3(0.8, 0.87, 1.0), rs, 0.5) * 0.34 + vec3(0.012, 0.013, 0.018);",
    "    col = mix(street, mist, 1.0 - exp(-zg * 0.03));",
    "  }",
    "  // skyline (z = 34) or its reflection",
    "  {",
    "    float z = 34.0; bool rf = zg < z;",
    "    vec2 P = ro.xy + rd.xy * (z / rd.z);",
    "    if (rf) P.y = -P.y;",
    "    float bx = floor(P.x / 2.4);",
    "    float hb = 1.5 + 9.0 * pow(hash21(vec2(bx, 3.0)), 2.0);",
    "    float soft = 0.35;",
    "    float bm = ss(hb + soft, hb - soft, P.y) * step(0.0, P.y);",
    "    // sparse, rain-blurred windows: coarse per-building grid, soft cells, dimmed by the wet air",
    "    vec2 ws = vec2(1.1, 0.8) * (0.85 + 0.3 * hash21(vec2(bx, 9.0)));",
    "    vec2 wp = P * ws + vec2(hash21(vec2(bx, 5.0)), 0.0);",
    "    vec2 wf = abs(fract(wp) - 0.5);",
    "    float wl = step(0.80, hash21(floor(wp) + bx * 3.7));",
    "    float win = wl * ss(0.42, 0.18, wf.x) * ss(0.42, 0.22, wf.y) * (0.5 + 0.5 * hash21(floor(wp) + 1.7)) * step(0.4, P.y) * ss(hb - 0.1, hb - 0.6, P.y);",
    "    vec3 bcol = mix(mist * 0.55, vec3(0.025, 0.026, 0.04), 0.5) + vec3(1.0, 0.70, 0.40) * win * 0.22 * mix(0.15, 1.0, night);",
    "    col = mix(col, bcol, bm * (rf ? 0.45 : 0.85));",
    "  }",
    "  // bokeh planes, far to near (near ones parallax hardest as the eye rises)",
    "  for (int i = 3; i >= 0; i--) {",
    "    float fi = float(i);",
    "    float z = 3.0 * pow(2.0, fi);",
    "    bool rf = zg < z;",
    "    vec2 P = ro.xy + rd.xy * (z / rd.z) + vec2(fi * 5.3, 0.0);",
    "    float stretch = 1.0;",
    "    float w = 1.0;",
    "    if (rf) { P.y = -P.y; stretch = 0.32; w = 0.42; }",
    "    float cell = 0.75 + 0.08 * z;",
    "    float rad = 0.15 + 0.035 * fi;",                                     // near layers: small in cell terms, still big on screen
    "    float pxCell = cell * F * uWin.y * uDpr / z;",
    "    vec3 b = bokeh(P, cell, rad, fi * 19.7, pxCell, bright, stretch, 0.45 + 0.18 * fi);",
    "    col += b * w * exp(-z * 0.025) * (0.6 + 0.13 * fi);",
    "  }",
    "  col = mix(col, mist, 0.10);",
    "  // rain between glass and city: three slanted depths that shift downward as the eye rises",
    "  vec2 rq = viewQ();",
    "  float rn = streaks(rq + vec2(0.0, elev * 0.40), 26.0, 0.9, 1.0, 0.45) * 0.55",
    "           + streaks(rq + vec2(0.0, elev * 0.18), 46.0, 0.7, 2.0, 0.35) * 0.35",
    "           + streaks(rq + vec2(0.0, elev * 0.06), 80.0, 0.55, 3.0, 0.28) * 0.22;",
    "  col += (mist * 0.9 + vec3(0.04) + uKeyCol * 0.04) * rn;",
    "  // drops: darker refracting rim + a specular glint",
    "  col *= 1.0 - edge * 0.35;",
    "  col += (vec3(0.35, 0.38, 0.45) * (1.0 - night) + vec3(0.45, 0.40, 0.32) * night) * hl * 0.45;",
    "  gl_FragColor = finish(col);",
    "}"
  ].join("\n");

  // ---------- 3 · cloud sea ----------
  var FRAG_CLOUD = COMMON + [
    "float ridge(float x){",
    "  float v = 0.0, a = 0.55;",
    "  for (int i = 0; i < 4; i++) { float n = 1.0 - abs(vn(vec2(x, float(i) * 1.7)) * 2.0 - 1.0); v += a * n * n; x = x * 2.03 + 1.3; a *= 0.48; }",
    "  return v;",
    "}",
    "float hg(float c, float g){ float g2 = g * g; return (1.0 - g2) / (12.566 * pow(1.0 + g2 - 2.0 * g * c, 1.5)); }",
    "void main(){",
    "  vec2 q = viewQ();",
    "  float elev = uWin.w;",
    "  float tilt = mix(0.03, 0.16, elev);",
    "  vec3 rd = viewRay(q, tilt);",
    "  vec3 ro = vec3(0.0, mix(0.35, 2.1, elev), 0.0);",
    "  float night = uMisc.y;",
    "  vec3 bg = skyCol(rd) + vec3(0.75, 0.8, 1.0) * starField(rd) * uMisc.x;",
    "  // crepuscular shafts fanning out around the sun (periodic in angle: no seam)",
    "  vec2 sv = rd.xy - uSunDir.xy;",
    "  vec2 sdir = sv / (length(sv) + 1e-4);",
    "  float rays = vn(sdir * 7.0 + uTime * 0.03) * vn(sdir * 13.0 + 3.0 - uTime * 0.02);",
    "  float lowSun = ss(-0.06, 0.04, uSunDir.y) * (1.0 - ss(0.18, 0.45, uSunDir.y));",   // shafts only near the horizon
    "  float sdot = max(dot(rd, uSunDir), 0.0);",
    "  bg += uSunCol * ss(0.2, 0.75, rays) * pow(sdot, 10.0) * (1.0 - pow(sdot, 400.0)) * 0.2 * lowSun * step(0.0, rd.y);",
    "  // aurora curtains at night: soft hem, vertical folds, fading upward",
    "  float yA = rd.y - (0.20 + 0.05 * sin(rd.x * 5.0 + uTime * 0.15) + 0.04 * vn(vec2(rd.x * 9.0, uTime * 0.08)));",
    "  float fold = vn(vec2(rd.x * 48.0, uTime * 0.25)) * vn(vec2(rd.x * 17.0 + 5.0, uTime * 0.12));",
    "  float cur = ss(-0.035, 0.01, yA) * exp(-max(yA, 0.0) * 9.0) * (0.3 + 0.7 * ss(0.0, 0.6, fold)) * ss(-0.5, 0.1, -abs(rd.x) + 0.25);",
    "  bg += mix(vec3(0.10, 0.80, 0.50), vec3(0.42, 0.25, 0.80), ss(0.0, 0.16, yA)) * cur * 0.55 * night * uMisc.x;",
    "  bg += sunMoon(rd);",
    "  // distant range at z = 24 standing up through the deck",
    "  float Dm = 24.0;",
    "  float ax = rd.x / rd.z;",
    "  float rx = ax * 4.2 + 4.0;",
    "  float r0 = ridge(rx);",
    "  float mh = -1.0 + 3.7 * r0;",                                          // ridged noise: sharp crests, open valleys
    "  float ey = rd.y / rd.z;",
    "  float me = (mh - ro.y) / Dm;",
    "  float aa = 1.5 / (F * uWin.y * uDpr);",
    "  float mtn = ss(me + aa, me - aa, ey);",
    "  float slope = (ridge(rx + 0.03) - ridge(rx - 0.03)) * 16.0;",        // smooth facing term, no hard flip
    "  float sunSide = clamp(0.5 - slope * sign(uKeyDir.x + 1e-3), 0.0, 1.0);",
    "  float below = (me - ey) * Dm;",                                        // world units under the crest line
    "  float streak = vn(vec2(rx * 14.0, ey * Dm * 2.2));",
    "  float snow = ss(0.55, 0.15, below + 0.35 * streak);",
    "  vec3 rock = uAmb * 0.20 + uKeyCol * 0.16 * sunSide;",
    "  vec3 snowC = uAmb * 0.50 + uKeyCol * (0.12 + 0.62 * sunSide);",
    "  vec3 mcol = mix(rock, snowC, snow);",
    "  mcol = mix(mcol, haze(rd), 0.30 + 0.45 * ss(0.4, 1.6, below));",     // the base melts into the deck haze
    "  bg = mix(bg, mcol, mtn);",
    "  float tLim = mtn > 0.5 ? Dm / rd.z : 1e5;",
    "  // cloud deck: 7 slices, front to back, early exit",
    "  vec3 acc = vec3(0.0); float A = 0.0;",
    "  if (rd.y < -1e-4) {",
    "    float fwd = hg(dot(rd, uKeyDir), 0.55);",
    "    vec3 hz = haze(rd);",
    "    vec2 sxz = normalize(uKeyDir.xz + vec2(1e-3, 0.0)) * 0.22;",          // one step toward the light, in noise units
    "    for (int i = 0; i < 7; i++) {",
    "      float fi = float(i);",
    "      float t = (ro.y + fi * 0.14) / -rd.y;",
    "      if (t > tLim) break;",
    "      vec2 p = (ro.xz + rd.xz * t) * 0.95 + vec2(uTime * 0.05, uTime * 0.016) + fi * vec2(0.37, 0.21);",
    "      vec2 w = vec2(vn(p * 0.6 + uTime * 0.02), vn(p * 0.6 + 4.3)) - 0.5;",
    "      vec2 pw = p + w * 0.8;",                                            // light warp: billows, not marble
    "      float den = fbm4(pw);",
    "      float fp = pxWorld(t) / sqrt(-rd.y) * 0.95;",
    "      float blur = ss(0.22, 0.9, fp * 8.0);",                             // footprint blur only where the fine octave would alias
    "      den = mix(den, 0.56, blur);",
    "      // directional self-shadow: denser toward the light = this side is in shade",
    "      float lit = 0.6;",
    "      if (i < 3) lit = mix(clamp(0.55 + (den - fbm3(pw + sxz)) * 3.2, 0.0, 1.0), 0.6, blur);",
    "      float a = ss(0.40 - 0.035 * fi, 0.62 - 0.02 * fi, den);",
    "      if (i == 6) a = 1.0;",
    "      float depth = min(fi / 4.0, 1.0);",                                 // gaps fall off quickly into shade
    "      float edge = 4.0 * a * (1.0 - a);",
    "      float top = ss(0.48, 0.82, den) * (1.0 - depth);",                  // billow tops catch the light
    "      vec3 shade = uAmb * (0.50 - 0.32 * depth) + uZen * 0.22 * (1.0 - night);",   // cool, sky-lit undersides
    "      vec3 sunlit = uAmb * 0.55 + uKeyCol * (0.30 + 0.85 * lit);",
    "      vec3 c = mix(shade, sunlit, top * (0.35 + 0.65 * lit)) * 0.88;",
    "      c += uKeyCol * edge * (0.10 + 3.2 * fwd) * (1.0 - depth);",       // silver lining
    "      c += uGlow * 0.22 * (1.0 - depth);",
    "      c = mix(c, hz, 1.0 - exp(-t * 0.045));",
    "      acc += (1.0 - A) * a * c;",
    "      A += (1.0 - A) * a;",
    "      if (A > 0.985) break;",
    "    }",
    "  }",
    "  vec3 col = acc + (1.0 - A) * bg;",
    "  gl_FragColor = finish(col);",
    "}"
  ].join("\n");

  var SOURCES = [FRAG_OCEAN, FRAG_MEADOW, FRAG_RAIN, FRAG_CLOUD, FRAG_MEADOW, FRAG_CLOUD];
  var UNIFORMS = ["uRes", "uDpr", "uTime", "uWin", "uSunDir", "uMoonDir", "uSunCol", "uMoonCol", "uKeyDir", "uKeyCol",
    "uZen", "uHor", "uGlow", "uAmb", "uMisc"];

  // 24h palette. keyframes: [hour, zenith, horizon, glow, ambient, stars]
  var NIGHT = [[0.010, 0.014, 0.035], [0.030, 0.040, 0.080], [0.020, 0.030, 0.060], [0.030, 0.040, 0.070], 1];
  var KEYS = [
    [0.0].concat(NIGHT),
    [4.8].concat(NIGHT),
    [5.9, [0.05, 0.05, 0.12], [0.35, 0.20, 0.22], [0.60, 0.30, 0.25], [0.12, 0.09, 0.12], 0.5],
    [6.8, [0.15, 0.20, 0.38], [0.85, 0.55, 0.45], [1.00, 0.55, 0.35], [0.30, 0.25, 0.28], 0],
    [8.5, [0.10, 0.30, 0.65], [0.55, 0.70, 0.85], [0.50, 0.45, 0.35], [0.45, 0.50, 0.60], 0],
    [12.5, [0.06, 0.28, 0.70], [0.50, 0.72, 0.92], [0.40, 0.40, 0.35], [0.55, 0.62, 0.75], 0],
    [16.5, [0.08, 0.25, 0.60], [0.60, 0.65, 0.75], [0.70, 0.50, 0.30], [0.50, 0.50, 0.55], 0],
    [18.0, [0.12, 0.15, 0.35], [1.00, 0.55, 0.25], [1.30, 0.60, 0.20], [0.40, 0.30, 0.25], 0],
    [18.7, [0.08, 0.07, 0.20], [0.75, 0.30, 0.18], [1.00, 0.35, 0.12], [0.22, 0.15, 0.17], 0.1],
    [19.6, [0.03, 0.04, 0.11], [0.18, 0.12, 0.20], [0.25, 0.12, 0.15], [0.08, 0.07, 0.12], 0.6],
    [20.6].concat(NIGHT),
    [24.0].concat(NIGHT)
  ];
  var DEG = Math.PI / 180;
  function lerp3(a, b, t) { return [a[0] + (b[0] - a[0]) * t, a[1] + (b[1] - a[1]) * t, a[2] + (b[2] - a[2]) * t]; }
  function scale3(a, k) { return [a[0] * k, a[1] * k, a[2] * k]; }
  function smooth01(x) { x = Math.min(1, Math.max(0, x)); return x * x * (3 - 2 * x); }
  function dir(az, el) { return [Math.sin(az) * Math.cos(el), Math.sin(el), Math.cos(az) * Math.cos(el)]; }
  function norm3(v) { var l = Math.hypot(v[0], v[1], v[2]) || 1; return [v[0] / l, v[1] / l, v[2] / l]; }

  function palette(h) {
    h = ((h % 24) + 24) % 24;
    var i = 0; while (i < KEYS.length - 2 && KEYS[i + 1][0] <= h) i++;
    var A = KEYS[i], B = KEYS[i + 1], t = smooth01((h - A[0]) / (B[0] - A[0] || 1));
    // sun: rises ~06:06, sets ~18:42, peaks at 62 deg; kept near the view axis so dawn/sunset fall inside the window
    var df = (h - 6.1) / 12.6;
    var sunElDeg = Math.sin(Math.PI * df) * 62;
    var sunDir = dir(0.55 * (df - 0.5), sunElDeg * DEG);
    var sunVis = smooth01((sunElDeg + 2) / 5);
    var low = smooth01((sunElDeg - 2) / 22);
    var sunCol = scale3(lerp3([1.6, 0.62, 0.26], [1.45, 1.38, 1.22], low), sunVis);
    // moon: up ~18:30–06:30 on a low arc so it reads inside the window
    var mf = (((h - 18.5) % 24) + 24) % 24 / 12;
    var moonElDeg = Math.sin(Math.PI * mf) * 20;
    var moonDir = dir(0.45 * (0.5 - mf), moonElDeg * DEG);
    var moonVis = smooth01((moonElDeg + 1) / 4) * (1 - smooth01((sunElDeg + 4) / 6));
    var moonCol = scale3([0.36, 0.42, 0.55], moonVis);
    var w = sunVis;
    var keyDir = norm3([sunDir[0] * w + moonDir[0] * (1 - w), Math.max(0.06, sunDir[1] * w + moonDir[1] * (1 - w)), sunDir[2] * w + moonDir[2] * (1 - w)]);
    var keyCol = [sunCol[0] + moonCol[0] * 0.9, sunCol[1] + moonCol[1] * 0.9, sunCol[2] + moonCol[2] * 0.9];
    var mist = Math.exp(-Math.pow((h - 6.5) / 1.1, 2));
    return {
      zen: lerp3(A[1], B[1], t), hor: lerp3(A[2], B[2], t), glow: lerp3(A[3], B[3], t), amb: lerp3(A[4], B[4], t),
      stars: A[5] + (B[5] - A[5]) * t, night: 1 - smooth01((sunElDeg + 8) / 12), mist: mist,
      sunDir: sunDir, sunCol: sunCol, sunElDeg: sunElDeg, moonDir: moonDir, moonCol: moonCol, keyDir: keyDir, keyCol: keyCol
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

  // GPU time via disjoint timer queries (async, never stalls; absent on many drivers)
  function makeTimer(gl, isGL2) {
    var ext = isGL2 ? gl.getExtension("EXT_disjoint_timer_query_webgl2") : gl.getExtension("EXT_disjoint_timer_query");
    if (!ext) return null;
    var q = null, open = false, ms = 0, have = false;
    return {
      begin: function () {
        if (q) return false;
        q = isGL2 ? gl.createQuery() : ext.createQueryEXT();
        if (isGL2) gl.beginQuery(ext.TIME_ELAPSED_EXT, q); else ext.beginQueryEXT(ext.TIME_ELAPSED_EXT, q);
        open = true; return true;
      },
      end: function () {
        if (!open) return;
        if (isGL2) gl.endQuery(ext.TIME_ELAPSED_EXT); else ext.endQueryEXT(ext.TIME_ELAPSED_EXT);
        open = false;
      },
      poll: function () {
        if (!q || open) return;
        var avail = isGL2 ? gl.getQueryParameter(q, gl.QUERY_RESULT_AVAILABLE) : ext.getQueryObjectEXT(q, ext.QUERY_RESULT_AVAILABLE_EXT);
        if (!avail) return;
        var disjoint = gl.getParameter(ext.GPU_DISJOINT_EXT);
        if (!disjoint) {
          var ns = isGL2 ? gl.getQueryParameter(q, gl.QUERY_RESULT) : ext.getQueryObjectEXT(q, ext.QUERY_RESULT_EXT);
          var v = ns / 1e6;
          ms = have ? ms + (v - ms) * 0.15 : v; have = true;
        }
        if (isGL2) gl.deleteQuery(q); else ext.deleteQueryEXT(q);
        q = null;
      },
      ms: function () { return have ? ms : null; }
    };
  }

  function create(canvas) {
    var gl = null, isGL2 = false;
    var opts = { alpha: false, antialias: true, depth: true, stencil: false, powerPreference: "low-power", preserveDrawingBuffer: false };
    try {
      gl = canvas.getContext("webgl2", opts);
      if (gl) isGL2 = true;
      else gl = canvas.getContext("webgl", opts) || canvas.getContext("experimental-webgl", opts);
    } catch (e) { gl = null; }
    if (!gl) return fallback(canvas, "WebGL을 사용할 수 없어 정적 그라데이션으로 대체했습니다");

    var progs = [];
    var s3d = null;
    try {
      var vs = compile(gl, gl.VERTEX_SHADER, VERT);
      // Only compile distinct full-screen GLSL1 shaders (ocean, meadow-fallback, rain-fallback, cloud)
      [FRAG_OCEAN, FRAG_MEADOW, FRAG_RAIN, FRAG_CLOUD].forEach(function (src) {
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
      if (isGL2 && window.CrsScenes3D) {
        s3d = window.CrsScenes3D.create(gl);
      }
    } catch (err) {
      if (window.console) console.error("[scenes] shader error:", err);
      return fallback(canvas, "셰이더를 초기화하지 못해 정적 그라데이션으로 대체했습니다");
    }

    var fsVao = isGL2 ? gl.createVertexArray() : null;
    if (fsVao) gl.bindVertexArray(fsVao);
    var buf = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, buf);
    gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-1, -1, 3, -1, -1, 3]), gl.STATIC_DRAW);
    gl.enableVertexAttribArray(0);
    gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 0, 0);
    if (fsVao) gl.bindVertexArray(null);
    gl.disable(gl.DEPTH_TEST);
    gl.disable(gl.BLEND);
    gl.disable(gl.CULL_FACE);
    gl.enable(gl.SCISSOR_TEST);

    var timer = makeTimer(gl, isGL2);
    var lost = false;
    canvas.addEventListener("webglcontextlost", function (e) { e.preventDefault(); lost = true; });

    var dpr = 1;
    function resize(cssW, cssH, ratio) {
      dpr = ratio;
      var w = Math.max(1, Math.round(cssW * ratio)), h = Math.max(1, Math.round(cssH * ratio));
      if (canvas.width !== w || canvas.height !== h) { canvas.width = w; canvas.height = h; }
      gl.viewport(0, 0, w, h);
    }

    var FALLBACK_MAP = [0, 1, 2, 3, 1, 3];

    // s = {preset, time, timeOfDay, win:[W, H, D, elev], visFrom}; returns the shaded device rows (0 = nothing drawn)
    function render(s) {
      if (lost) return 0;
      if (timer) timer.poll();
      var y0 = Math.max(0, Math.floor(s.visFrom * dpr));
      if (y0 >= canvas.height) return 0;
      gl.enable(gl.SCISSOR_TEST);
      gl.scissor(0, y0, canvas.width, canvas.height - y0);    // hard clip: only visible pane rows are shaded
      var tp = palette(s.timeOfDay);
      var timing = timer ? timer.begin() : false;
      if (s3d && s3d.hasPreset(s.preset)) {
        s3d.render(s.preset, {
          w: canvas.width, h: canvas.height, dpr: dpr,
          time: s.time, timeOfDay: s.timeOfDay, win: s.win, tp: tp
        });
      } else {
        gl.disable(gl.DEPTH_TEST);
        gl.disable(gl.BLEND);
        gl.disable(gl.CULL_FACE);
        if (fsVao) gl.bindVertexArray(fsVao);
        else {
          gl.bindBuffer(gl.ARRAY_BUFFER, buf);
          gl.enableVertexAttribArray(0);
          gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 0, 0);
        }
        var pr = progs[FALLBACK_MAP[s.preset] || 0] || progs[0], u = pr.u;
        gl.useProgram(pr.p);
        gl.uniform2f(u.uRes, canvas.width, canvas.height);
        gl.uniform1f(u.uDpr, dpr);
        gl.uniform1f(u.uTime, s.time);
        gl.uniform4f(u.uWin, s.win[0], s.win[1], s.win[2], s.win[3]);
        gl.uniform3fv(u.uSunDir, tp.sunDir); gl.uniform3fv(u.uMoonDir, tp.moonDir);
        gl.uniform3fv(u.uSunCol, tp.sunCol); gl.uniform3fv(u.uMoonCol, tp.moonCol);
        gl.uniform3fv(u.uKeyDir, tp.keyDir); gl.uniform3fv(u.uKeyCol, tp.keyCol);
        gl.uniform3fv(u.uZen, tp.zen); gl.uniform3fv(u.uHor, tp.hor); gl.uniform3fv(u.uGlow, tp.glow); gl.uniform3fv(u.uAmb, tp.amb);
        gl.uniform4f(u.uMisc, tp.stars, tp.night, s.timeOfDay, tp.mist);
        gl.drawArrays(gl.TRIANGLES, 0, 3);                       // the single +1 draw call
        if (fsVao) gl.bindVertexArray(null);
      }
      if (timing) timer.end();
      return canvas.height - y0;
    }

    function stats(preset) {
      if (s3d && s3d.hasPreset(preset)) return s3d.stats(preset);
      return { draws: 1, instances: 0, triangles: 1 };
    }

    return {
      ok: true, api: isGL2 ? "WebGL2" : "WebGL1", resize: resize, render: render, stats: stats,
      gpuMs: function () { return timer ? timer.ms() : null; }, hasTimer: !!timer,
      size: function () { return [canvas.width, canvas.height]; }
    };
  }

  // Canvas 2D fallback: static preset-tinted gradient whose horizon stays rail-anchored. Opaque.
  function fallback(canvas, msg) {
    var ctx = canvas.getContext("2d");
    var TINTS = [
      ["#2b4a66", "#0f2236", "#06101c"],
      ["#3e5a3a", "#1c2c1e", "#0b120d"],
      ["#3a3550", "#1a1826", "#0b0b12"],
      ["#5a5f78", "#2a2e44", "#0e1020"],
      ["#2a4a38", "#13241a", "#09110c"],
      ["#265890", "#0b1830", "#04060c"]
    ];
    var dpr = 1;
    return {
      ok: false, api: "Canvas2D", message: msg, hasTimer: false,
      gpuMs: function () { return null; },
      stats: function () { return { draws: 1, instances: 0, triangles: 0 }; },
      size: function () { return [canvas.width, canvas.height]; },
      resize: function (w, h, ratio) { dpr = ratio; canvas.width = Math.max(1, Math.round(w * ratio)); canvas.height = Math.max(1, Math.round(h * ratio)); },
      render: function (s) {
        if (!ctx) return 0;
        var W = canvas.width, H = canvas.height, t = TINTS[s.preset] || TINTS[0];
        var horY = H - ((0.46 + 0.12 * (s.win[3] || 0)) * s.win[1] + s.win[2]) * dpr;
        var g = ctx.createLinearGradient(0, horY - H, 0, horY + H * 0.6);
        g.addColorStop(0, t[2]); g.addColorStop(0.62, t[0]); g.addColorStop(1, t[1]);
        ctx.fillStyle = g; ctx.fillRect(0, 0, W, H);
        return H;
      }
    };
  }

  window.CrsScenes = { create: create, palette: palette, presets: ["ocean", "meadow", "city", "cloud", "forest", "earth"] };
})();
