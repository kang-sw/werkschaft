/* v3 · Modular WebGL2 3D instanced geometry & shader renderer.
   Handles the genuine 3D polygonal / instanced / orbital presets using the
   exact rail-anchored asymmetric window projection matching scenes-gl.js:
     q  = ((fc.x - 0.5*W)/H, (fc.y - D)/H - HOR)
     rd = normalize(q.x, q.y - tilt, F)
   All static meshes & instance attribute buffers are pre-built once at init
   (zero per-frame JS buffer allocations) and rendered with DEPTH_TEST + clean
   WebGL2 VAO/state hygiene inside the scissored visible pane rows.

   Presets implemented here:
     meadow (1) — 24h sky + analytic heightfield base writing exact gl_FragDepth
                  + 6,400 instanced 3D pointy-triangle grass blades anchored on
                  terr(xz) + 220 instanced 3D wildflowers + 90 pollen/fireflies
     city   (2) — 24h sky + reflective river/avenue plane + 240 instanced 3D
                  skyscrapers & mid-rises + 140 stepped setbacks/spires + 64
                  aviation beacons + 160 moving avenue traffic light streaks
     forest (4) — 24h sky with sunlit canopy god-rays + rolling mossy floor
                  + 176 instanced tapered 3D trunks + ~1,040 instanced layered
                  pointy-triangle conifer bough tiers + 2,400 instanced fern &
                  grass floor tufts + 80 sunlit dust / night fireflies
     earth  (5) — 3D orbital Earth from Low-Earth Orbit with procedural
                  continents, relief shading, ocean glint, drifting cloud deck
                  with surface shadows, Rayleigh/Mie blue atmospheric limb &
                  sunset terminator, nocturnal golden city-light clusters,
                  plus 3D instanced starfield / orbital sparkle layer */
(function () {
  "use strict";

  // Deterministic PRNG so instance layouts are repeatable and crisp
  function mulberry32(seed) {
    var a = seed >>> 0;
    return function () {
      a = (a + 0x6D2B79F5) >>> 0;
      var t = Math.imul(a ^ (a >>> 15), 1 | a);
      t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
      return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
    };
  }

  // ---------- Shared GLSL ES 3.00 snippets ----------
  var GL3_COMMON_HEADER = [
    "#version 300 es",
    "precision highp float;",
    "uniform vec2 uRes;",
    "uniform float uDpr;",
    "uniform float uTime;",
    "uniform vec4 uWin;",     // x: apW, y: apH, z: D, w: elev
    "uniform vec3 uSunDir;",
    "uniform vec3 uMoonDir;",
    "uniform vec3 uSunCol;",
    "uniform vec3 uMoonCol;",
    "uniform vec3 uKeyDir;",
    "uniform vec3 uKeyCol;",
    "uniform vec3 uZen;",
    "uniform vec3 uHor;",
    "uniform vec3 uGlow;",
    "uniform vec3 uAmb;",
    "uniform vec4 uMisc;",    // x: stars, y: night, z: hour, w: dawn mist
    "const float F = 1.2;",
    "const float HOR = 0.46;",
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
    "// Exact rail-anchored asymmetric window projection matching viewQ() / viewRay()",
    "vec4 projectWin(vec3 worldPos, vec3 ro, float tilt, float zNear, float zFar){",
    "  vec3 v = worldPos - ro;",
    "  float wCss = max(1.0, uRes.x / uDpr);",
    "  float hCss = max(1.0, uRes.y / uDpr);",
    "  float H = uWin.y, W = uWin.x, D = uWin.z;",
    "  float cx = (2.0 * F * H / wCss) * v.x + (W / wCss - 1.0) * v.z;",
    "  float cy = (2.0 * F * H / hCss) * v.y + (2.0 * ((tilt + HOR) * H + D) / hCss - 1.0) * v.z;",
    "  float cz = ((zFar + zNear) / (zFar - zNear)) * v.z - (2.0 * zFar * zNear / (zFar - zNear));",
    "  return vec4(cx, cy, cz, v.z);",
    "}",
    "float depthFromVz(float vz, float zNear, float zFar){",
    "  return clamp((zFar / (zFar - zNear)) * (1.0 - zNear / max(vz, zNear)), 0.0, 0.99999);",
    "}",
    ""
  ].join("\n");

  var GL3_FRAG_HELPERS = [
    "vec2 viewQ(){ vec2 fc = gl_FragCoord.xy / uDpr; return vec2((fc.x - 0.5 * uWin.x) / uWin.y, (fc.y - uWin.z) / uWin.y - HOR); }",
    "vec3 viewRay(vec2 q, float tilt){ return normalize(vec3(q.x, q.y - tilt, F)); }",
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

  var FS_QUAD_VERT = [
    "#version 300 es",
    "layout(location = 0) in vec2 aPos;",
    "void main(){ gl_Position = vec4(aPos, 0.99999, 1.0); }"
  ].join("\n");

  // ==========================================================================
  // PRESET 1 · MEADOW (3D Instanced Pointy-Triangle Grass + Wildflowers + Motes)
  // ==========================================================================
  var MEADOW_TERR_GLSL = [
    "float meadowH(vec2 p){",
    "  float rolling = 1.28 * vn(p * 0.085) + 0.52 * vn(p * 0.21 + 3.0) + 0.14 * vn(p * 0.52 + 7.0) - 0.98;",
    "  // gentle amphitheater slope so near grass sits cleanly below eye and distant ridges frame the skyline",
    "  float distSlope = 0.028 * max(0.0, p.y - 6.0) * sin(p.x * 0.14 + 0.7);",
    "  return rolling + distSlope;",
    "}",
    "vec3 meadowCam(float elev){",
    "  vec2 o = vec2(14.0, 0.0);",
    "  float gh = meadowH(o);",
    "  return vec3(o.x, gh + mix(0.82, 3.35, elev), o.y);",
    "}",
    "float meadowTilt(float elev){ return mix(0.02, 0.16, elev); }",
    ""
  ].join("\n");

  var MEADOW_BASE_FRAG = GL3_COMMON_HEADER + GL3_FRAG_HELPERS + MEADOW_TERR_GLSL + [
    "out vec4 outColor;",
    "const float ZNEAR = 0.15;",
    "const float ZFAR = 90.0;",
    "const float TMAX = 72.0;",
    "vec3 groundCol(vec3 ro, vec3 rd, float t){",
    "  vec3 p = ro + rd * t;",
    "  float e = 0.03 + 0.004 * t;",
    "  float h0 = meadowH(p.xz);",
    "  vec3 n = normalize(vec3(h0 - meadowH(p.xz + vec2(e, 0.0)), e, h0 - meadowH(p.xz + vec2(0.0, e))));",
    "  vec2 wd = vec2(0.8, -0.6);",
    "  float pat = vn(p.xz * 0.34);",
    "  vec3 alb = mix(vec3(0.038, 0.145, 0.020), vec3(0.165, 0.31, 0.045), pat);",
    "  alb = mix(alb, vec3(0.28, 0.25, 0.075), ss(0.62, 0.90, vn(p.xz * 0.12 + 11.0)) * 0.50);",
    "  // darken near soil slightly under the dense 3D grass canopy + fine blade texture when seen from above",
    "  float nearTex = vn(vec2(dot(p.xz, vec2(0.6, 0.8)) * 22.0, dot(p.xz, wd) * 4.5));",
    "  alb *= mix(0.66 + 0.34 * nearTex, 1.0, ss(5.0, 22.0, t));",
    "  float wave = sin(dot(p.xz, wd) * 0.55 - uTime * 1.75 + 2.2 * vn(p.xz * 0.12));",
    "  float band = ss(0.15, 1.0, wave);",
    "  float dif = max(dot(n, uKeyDir), 0.0) * 0.85 + 0.22 * max(dot(n, normalize(vec3(0.35, 0.55, -0.75))), 0.0);",
    "  float cs = ss(0.42, 0.70, fbm3(p.xz * 0.045 + wd * uTime * 0.08));",
    "  float sh = 1.0 - 0.58 * cs * (1.0 - uMisc.y);",
    "  vec3 lit = uKeyCol * dif * sh * 1.32 + uAmb * (0.18 + 0.30 * n.y);",
    "  vec3 col = alb * lit;",
    "  float rim = pow(1.0 - max(dot(-rd, n), 0.0), 2.0);",
    "  float bandFar = 1.0 - 0.55 * ss(18.0, 56.0, t);",
    "  col += (uKeyCol * 0.28 * sh + uAmb * 0.09) * vec3(0.80, 1.0, 0.44) * band * (0.35 + 0.65 * rim) * bandFar;",
    "  col *= 1.0 - 0.28 * ss(0.2, 1.0, -wave) * bandFar;",
    "  float mistK = 0.015 * (1.0 + 2.1 * uMisc.w);",
    "  float fog = max(1.0 - exp(-t * mistK), ss(0.55 * TMAX, TMAX, t));",
    "  return mix(col, haze(rd) + uGlow * 0.06, fog);",
    "}",
    "void main(){",
    "  vec2 q = viewQ();",
    "  float elev = uWin.w;",
    "  float tilt = meadowTilt(elev);",
    "  vec3 rd = viewRay(q, tilt);",
    "  vec3 ro = meadowCam(elev);",
    "  float topH = 2.4;",
    "  float tMax = TMAX;",
    "  if (rd.y > 0.0) tMax = min(tMax, max(0.0, (topH - ro.y) / rd.y));",
    "  float t = 0.25, tPrev = 0.25, d = 1.0, dPrev = 1.0;",
    "  float mr = 1e3, tm = 0.0;",
    "  bool hit = false, past = false;",
    "  if (tMax > 0.25) {",
    "    for (int i = 0; i < 28; i++) {",
    "      vec3 p = ro + rd * t;",
    "      d = p.y - meadowH(p.xz);",
    "      if (d < 0.0) { hit = true; break; }",
    "      if (t > tMax) { past = true; break; }",
    "      float r = d / t; if (r < mr) { mr = r; tm = t; }",
    "      tPrev = t; dPrev = d;",
    "      t += max(d * (0.76 + 0.025 * t), 0.028 * t + 0.02);",
    "    }",
    "    if (hit) {",
    "      // 2 binary-search steps for exact terrain intersection & crisp depth alignment",
    "      float a = tPrev, b = t;",
    "      for (int j = 0; j < 2; j++) {",
    "        float m = 0.5 * (a + b);",
    "        if ((ro.y + rd.y * m) - meadowH((ro + rd * m).xz) < 0.0) b = m; else a = m;",
    "      }",
    "      t = 0.5 * (a + b);",
    "    }",
    "    else if (!past && t <= tMax) hit = true;",
    "  }",
    "  vec3 col;",
    "  if (hit) {",
    "    col = groundCol(ro, rd, t);",
    "    gl_FragDepth = depthFromVz(rd.z * t + 0.08 + 0.012 * t, ZNEAR, ZFAR);",
    "  } else {",
    "    col = skyCol(rd) + vec3(0.75, 0.8, 1.0) * starField(rd) * uMisc.x;",
    "    vec4 cl = skyClouds(ro, rd, 10.0, 0.52);",
    "    col += sunMoon(rd) * (1.0 - cl.a);",
    "    col = mix(col, cl.rgb, cl.a);",
    "    float hw = mix(0.45 + 0.4 * uMisc.w, 1.0, ss(0.0, -0.03, rd.y));",
    "    col = mix(col, haze(rd) + uGlow * 0.06, exp(-max(rd.y, 0.0) * 40.0) * hw);",
    "    float cov = ss(2.2 / (F * uWin.y * uDpr), 0.0, mr);",
    "    if (cov > 0.0) col = mix(col, groundCol(ro, rd, tm), cov);",
    "    gl_FragDepth = 0.99999;",
    "  }",
    "  outColor = finish(col);",
    "}"
  ].join("\n");

  var MEADOW_GRASS_VERT = GL3_COMMON_HEADER + MEADOW_TERR_GLSL + [
    "layout(location = 0) in vec3 aVert;",      // x: side (-1..1), y: height t (0..1), z: spine fold
    "layout(location = 1) in vec4 aInstPos;",   // x: worldX, y: worldZ, z: height, w: width
    "layout(location = 2) in vec4 aInstVar;",   // x: yaw, y: lean, z: hueSeed, w: phase
    "out float vT;",
    "out float vSide;",
    "out float vHue;",
    "out float vGust;",
    "out vec3 vWorldPos;",
    "out vec3 vNormal;",
    "out vec3 vCam;",
    "const float ZNEAR = 0.15;",
    "const float ZFAR = 90.0;",
    "void main(){",
    "  float elev = uWin.w;",
    "  vec3 ro = meadowCam(elev);",
    "  float tilt = meadowTilt(elev);",
    "  vec2 xz = aInstPos.xy;",
    "  float baseH = meadowH(xz);",
    "  float t = aVert.y;",
    "  float dist = max(0.5, xz.y - ro.z);",
    "  // smoothly taper distant blades into the hill heightfield so no seam appears",
    "  float distFade = 1.0 - ss(15.0, 26.5, dist);",
    "  float bladeH = aInstPos.z * mix(0.25, 1.0, distFade);",
    "  float bladeW = aInstPos.w * (1.0 + 0.045 * dist) * mix(0.3, 1.0, distFade);",
    "  vec2 wd = vec2(0.8, -0.6);",
    "  float gustWave = sin(dot(xz, wd) * 0.55 - uTime * 1.75 + 2.2 * vn(xz * 0.12));",
    "  float flutter = sin(uTime * 3.8 + aInstVar.w * 28.0 + dot(xz, wd) * 1.8) * 0.28;",
    "  float gust = ss(-0.2, 1.0, gustWave);",
    "  float bend = (aInstVar.y + 0.18 + 0.52 * gust + 0.14 * flutter) * t * t;",
    "  float cy = cos(aInstVar.x), sy = sin(aInstVar.x);",
    "  vec2 right = vec2(cy, -sy);",
    "  vec2 faceDir = vec2(sy, cy);",
    "  float halfW = bladeW * (1.0 - pow(t, 1.25));",
    "  vec3 local;",
    "  local.xz = right * (aVert.x * halfW) + faceDir * (aVert.z * halfW * 0.42 + bend * bladeH * 0.35) + wd * (bend * bladeH * 0.72);",
    "  local.y = bladeH * t * max(0.45, 1.0 - 0.32 * bend * bend);",
    "  vec3 wp = vec3(xz.x + local.x, baseH - 0.03 + local.y, xz.y + local.z);",
    "  // terrain slope normal blended with blade facet normal",
    "  float e = 0.08;",
    "  vec3 tn = normalize(vec3(baseH - meadowH(xz + vec2(e, 0.0)), e, baseH - meadowH(xz + vec2(0.0, e))));",
    "  vec3 bladeN = normalize(vec3(faceDir.x * 0.55 + right.x * aVert.x * 0.45, 0.72 + 0.25 * t, faceDir.y * 0.55 + right.y * aVert.x * 0.45));",
    "  vNormal = normalize(mix(tn, bladeN, 0.65));",
    "  vWorldPos = wp;",
    "  vCam = ro;",
    "  vT = t;",
    "  vSide = aVert.x;",
    "  vHue = aInstVar.z;",
    "  vGust = gust;",
    "  gl_Position = projectWin(wp, ro, tilt, ZNEAR, ZFAR);",
    "}"
  ].join("\n");

  var MEADOW_GRASS_FRAG = GL3_COMMON_HEADER + GL3_FRAG_HELPERS + [
    "in float vT;",
    "in float vSide;",
    "in float vHue;",
    "in float vGust;",
    "in vec3 vWorldPos;",
    "in vec3 vNormal;",
    "in vec3 vCam;",
    "out vec4 outColor;",
    "const float TMAX = 72.0;",
    "void main(){",
    "  vec3 rel = vWorldPos - vCam;",
    "  float dist = length(rel);",
    "  vec3 rd = rel / max(dist, 1e-4);",
    "  vec2 wd = vec2(0.8, -0.6);",
    "  vec3 n = normalize(vNormal);",
    "  if (!gl_FrontFacing) n = -n;",
    "  // rich emerald to sunlit olive-gold gradient per blade & along height",
    "  vec3 rootCol = mix(vec3(0.022, 0.085, 0.015), vec3(0.045, 0.12, 0.018), vHue);",
    "  vec3 midCol  = mix(vec3(0.075, 0.26, 0.035), vec3(0.20, 0.36, 0.052), vHue);",
    "  vec3 tipCol  = mix(vec3(0.24, 0.46, 0.08), vec3(0.46, 0.44, 0.11), vHue * 0.85);",
    "  vec3 alb = mix(rootCol, midCol, ss(0.0, 0.55, vT));",
    "  alb = mix(alb, tipCol, ss(0.50, 1.0, vT));",
    "  // center-spine ridge shading for 3D crispness",
    "  alb *= 0.88 + 0.18 * (1.0 - abs(vSide));",
    "  float ao = mix(0.24, 1.0, pow(clamp(vT, 0.0, 1.0), 0.72));",
    "  float cs = ss(0.42, 0.70, fbm3(vWorldPos.xz * 0.045 + wd * uTime * 0.08));",
    "  float sh = 1.0 - 0.58 * cs * (1.0 - uMisc.y);",
    "  float dif = max(dot(n, uKeyDir), 0.0) * 0.7 + 0.3 * max(n.y, 0.0);",
    "  vec3 col = alb * (uKeyCol * dif * sh * 1.45 + uAmb * (0.24 + 0.36 * vT)) * ao;",
    "  // sunlit translucent tip / subsurface scattering + wind-gust sheen",
    "  float backLit = pow(max(dot(rd, uKeyDir), 0.0), 3.0);",
    "  float sss = (0.28 + 0.95 * backLit) * pow(vT, 1.5) * sh;",
    "  vec3 sssTint = mix(vec3(0.68, 0.98, 0.30), vec3(0.62, 0.78, 1.0), uMisc.y);",
    "  col += uKeyCol * sssTint * sss * 0.52;",
    "  col += (uKeyCol * 0.24 * sh + uAmb * 0.08) * vec3(0.82, 1.0, 0.48) * vGust * pow(vT, 1.2) * 0.55;",
    "  // exact same fog curve as terrain base",
    "  float mistK = 0.015 * (1.0 + 2.1 * uMisc.w);",
    "  float fog = max(1.0 - exp(-dist * mistK), ss(0.55 * TMAX, TMAX, dist));",
    "  col = mix(col, haze(rd) + uGlow * 0.06, fog);",
    "  outColor = finish(col);",
    "}"
  ].join("\n");

  var MEADOW_FLOWER_VERT = GL3_COMMON_HEADER + MEADOW_TERR_GLSL + [
    "layout(location = 0) in vec3 aVert;",      // 3D flower cup vertex
    "layout(location = 1) in vec4 aInstPos;",   // x: worldX, y: worldZ, z: stemH, w: scale
    "layout(location = 2) in vec4 aInstVar;",   // x: yaw, y: colorIdx, z: phase, w: unused
    "out vec3 vColor;",
    "out float vShade;",
    "out vec3 vWorldPos;",
    "out vec3 vCam;",
    "const float ZNEAR = 0.15;",
    "const float ZFAR = 90.0;",
    "void main(){",
    "  float elev = uWin.w;",
    "  vec3 ro = meadowCam(elev);",
    "  float tilt = meadowTilt(elev);",
    "  vec2 xz = aInstPos.xy;",
    "  float baseH = meadowH(xz);",
    "  vec2 wd = vec2(0.8, -0.6);",
    "  float gust = ss(-0.2, 1.0, sin(dot(xz, wd) * 0.55 - uTime * 1.75 + 2.2 * vn(xz * 0.12)));",
    "  float sway = (0.14 + 0.34 * gust + 0.06 * sin(uTime * 3.1 + aInstVar.z * 20.0)) * aInstPos.z;",
    "  float c = cos(aInstVar.x), s = sin(aInstVar.x);",
    "  vec3 p = vec3(aVert.x * c - aVert.z * s, aVert.y, aVert.x * s + aVert.z * c) * aInstPos.w;",
    "  vec3 wp = vec3(xz.x + wd.x * sway + p.x, baseH + aInstPos.z + p.y, xz.y + wd.y * sway + p.z);",
    "  float k = aInstVar.y;",
    "  vec3 petal = k < 0.28 ? vec3(0.96, 0.94, 0.88) : k < 0.56 ? vec3(0.98, 0.78, 0.22) : k < 0.78 ? vec3(0.94, 0.44, 0.58) : vec3(0.62, 0.54, 0.96);",
    "  vColor = mix(vec3(0.98, 0.74, 0.14), petal, ss(0.18, 0.45, length(aVert.xz)));",
    "  vShade = 0.65 + 0.35 * clamp(aVert.y * 2.5 + 0.5, 0.0, 1.0);",
    "  vWorldPos = wp;",
    "  vCam = ro;",
    "  gl_Position = projectWin(wp, ro, tilt, ZNEAR, ZFAR);",
    "}"
  ].join("\n");

  var MEADOW_FLOWER_FRAG = GL3_COMMON_HEADER + GL3_FRAG_HELPERS + [
    "in vec3 vColor;",
    "in float vShade;",
    "in vec3 vWorldPos;",
    "in vec3 vCam;",
    "out vec4 outColor;",
    "void main(){",
    "  vec3 rel = vWorldPos - vCam;",
    "  float dist = length(rel);",
    "  vec3 rd = rel / max(dist, 1e-4);",
    "  vec3 lit = uKeyCol * 0.95 + uAmb * 0.65;",
    "  vec3 col = vColor * lit * vShade * 0.72;",
    "  float fog = 1.0 - exp(-dist * 0.015 * (1.0 + 2.1 * uMisc.w));",
    "  col = mix(col, haze(rd) + uGlow * 0.06, fog);",
    "  outColor = finish(col);",
    "}"
  ].join("\n");

  // Shared 3D drifting motes (pollen / fireflies) for Meadow & Forest
  var MOTE_VERT = GL3_COMMON_HEADER + [
    "layout(location = 0) in vec2 aQuad;",      // -1..1 billboard quad
    "layout(location = 1) in vec4 aInstPos;",   // x, baseY, z, size
    "layout(location = 2) in vec4 aInstVar;",   // x: phase, y: speed, z: amp, w: tint
    "uniform vec3 uCamPos;",
    "uniform float uTilt;",
    "uniform float uZFar;",
    "out vec2 vUv;",
    "out float vBlink;",
    "out float vTint;",
    "void main(){",
    "  float ph = aInstVar.x * 40.0 + uTime * aInstVar.y;",
    "  vec3 wp = vec3(",
    "    aInstPos.x + sin(ph * 0.7) * aInstVar.z,",
    "    aInstPos.y + cos(ph * 0.9) * (aInstVar.z * 0.55),",
    "    aInstPos.z + sin(ph * 0.5 + 1.3) * aInstVar.z",
    "  );",
    "  vec4 clip = projectWin(wp, uCamPos, uTilt, 0.15, uZFar);",
    "  float pxScale = aInstPos.w * (1.0 + 0.6 * uMisc.y);",
    "  float wCss = max(1.0, uRes.x / uDpr);",
    "  float hCss = max(1.0, uRes.y / uDpr);",
    "  clip.xy += aQuad * vec2(2.0 * F * uWin.y / wCss, 2.0 * F * uWin.y / hCss) * pxScale;",
    "  gl_Position = clip;",
    "  vUv = aQuad;",
    "  vBlink = ss(0.05, 1.0, sin(uTime * (0.9 + aInstVar.y * 1.4) + aInstVar.x * 55.0));",
    "  vTint = aInstVar.w;",
    "}"
  ].join("\n");

  var MOTE_FRAG = GL3_COMMON_HEADER + [
    "in vec2 vUv;",
    "in float vBlink;",
    "in float vTint;",
    "out vec4 outColor;",
    "void main(){",
    "  float r2 = dot(vUv, vUv);",
    "  if (r2 > 1.0) discard;",
    "  float glow = exp(-r2 * 4.8);",
    "  float night = uMisc.y;",
    "  vec3 firefly = mix(vec3(1.0, 0.84, 0.28), vec3(0.75, 1.0, 0.35), vTint) * glow * (0.35 + 0.85 * vBlink) * night * 1.35;",
    "  vec3 pollen = vec3(1.0, 0.96, 0.82) * exp(-r2 * 9.0) * (0.2 + 0.4 * vBlink) * (1.0 - night) * 0.42;",
    "  outColor = vec4(firefly + pollen, 1.0);",
    "}"
  ].join("\n");

  // ==========================================================================
  // PRESET 2 · CITY (3D Instanced Polygonal Skyscrapers + Spires + Traffic)
  // ==========================================================================
  var CITY_CAM_GLSL = [
    "vec3 cityCam(float elev){ return vec3(0.0, mix(9.2, 26.0, elev), 0.0); }",
    "float cityTilt(float elev){ return mix(0.015, 0.25, elev); }",
    ""
  ].join("\n");

  var CITY_BASE_FRAG = GL3_COMMON_HEADER + GL3_FRAG_HELPERS + CITY_CAM_GLSL + [
    "out vec4 outColor;",
    "const float ZNEAR = 0.4;",
    "const float ZFAR = 220.0;",
    "void main(){",
    "  vec2 q = viewQ();",
    "  float elev = uWin.w;",
    "  float tilt = cityTilt(elev);",
    "  vec3 rd = viewRay(q, tilt);",
    "  vec3 ro = cityCam(elev);",
    "  float night = uMisc.y;",
    "  vec3 cityGlow = mix(vec3(0.08, 0.09, 0.12), vec3(0.20, 0.12, 0.22), night) + uGlow * 0.25;",
    "  if (rd.y >= 0.0) {",
    "    vec3 col = skyCol(rd) + vec3(0.75, 0.82, 1.0) * starField(rd) * uMisc.x * 0.85;",
    "    vec4 cl = skyClouds(ro, rd, 48.0, 0.56);",
    "    col += sunMoon(rd) * (1.0 - cl.a);",
    "    col = mix(col, cl.rgb + cityGlow * 0.30 * night, cl.a * 0.78);",
    "    // warm urban light dome rising above the horizon",
    "    col += cityGlow * exp(-rd.y * 7.5) * mix(0.18, 0.92, night);",
    "    gl_FragDepth = 0.99999;",
    "    outColor = finish(col);",
    "  } else {",
    "    float t = min(ZFAR - 1.0, ro.y / max(-rd.y, 1e-4));",
    "    vec3 p = ro + rd * t;",
    "    // central dark reflective river/boulevard corridor + flanking dark asphalt avenues",
    "    float riverMask = 1.0 - ss(5.6, 6.4, abs(p.x));",
    "    float curb = ss(6.8, 6.2, abs(p.x)) * ss(5.5, 6.1, abs(p.x));",
    "    vec3 rDir = normalize(vec3(rd.x, abs(rd.y), rd.z));",
    "    vec3 skyR = skyCol(rDir) + cityGlow * exp(-rDir.y * 5.0) * mix(0.15, 0.8, night);",
    "    // subtle water ripples & reflected skyscraper shimmer in the central boulevard/river",
    "    float rip = sin(p.z * 2.2 - uTime * 2.4 + vn(p.xz * 0.9) * 5.0) * 0.5 + 0.5;",
    "    float shimmer = ss(0.46, 0.94, vn(vec2(p.x * 1.15, p.z * 0.16 + rip * 0.35))) * mix(0.22, 1.0, night);",
    "    vec3 shimmerCol = mix(vec3(1.0, 0.66, 0.28), vec3(0.35, 0.80, 1.0), vn(vec2(p.x * 0.65, p.z * 0.09)));",
    "    float fres = 0.08 + 0.82 * pow(1.0 - max(-rd.y, 0.0), 4.0);",
    "    vec3 river = mix(vec3(0.012, 0.018, 0.032), skyR * 0.78, fres) + shimmerCol * shimmer * 0.44 * (0.5 + 0.5 * rip);",
    "    // street grid & dashed lane lines",
    "    float roadGrid = ss(0.06, 0.0, abs(fract(p.x * 0.14) - 0.5)) + ss(0.05, 0.0, abs(fract(p.z * 0.08) - 0.5));",
    "    vec3 street = vec3(0.025, 0.028, 0.036) * (uAmb * 1.1 + 0.35) + skyR * 0.14 * fres;",
    "    street += vec3(0.85, 0.68, 0.35) * roadGrid * 0.08 * (0.4 + 0.6 * night);",
    "    // glowing boulevard edge lamps",
    "    float lampZ = ss(0.16, 0.02, abs(fract(p.z * 0.18) - 0.5));",
    "    vec3 col = mix(street, river, riverMask) + vec3(1.0, 0.74, 0.42) * curb * (0.28 + 0.8 * lampZ) * mix(0.15, 0.9, night);",
    "    float fog = 1.0 - exp(-t * 0.0085);",
    "    vec3 hz = haze(rd) + cityGlow * mix(0.20, 0.88, night);",
    "    col = mix(col, hz, fog);",
    "    gl_FragDepth = depthFromVz(rd.z * t + 0.05, ZNEAR, ZFAR);",
    "    outColor = finish(col);",
    "  }",
    "}"
  ].join("\n");

  var CITY_BLDG_VERT = GL3_COMMON_HEADER + CITY_CAM_GLSL + [
    "layout(location = 0) in vec3 aPos;",       // unit box [-0.5..0.5, 0..1, -0.5..0.5]
    "layout(location = 1) in vec3 aNorm;",
    "layout(location = 2) in vec4 aInstPos;",   // x, baseY, z, height
    "layout(location = 3) in vec4 aInstDims;",  // x: width, y: depth, z: seed, w: style (0..3)
    "out vec3 vWorldPos;",
    "out vec3 vLocal;",
    "out vec3 vNormal;",
    "out vec3 vDims;",
    "out float vSeed;",
    "out float vStyle;",
    "out vec3 vCam;",
    "const float ZNEAR = 0.4;",
    "const float ZFAR = 220.0;",
    "void main(){",
    "  float elev = uWin.w;",
    "  vec3 ro = cityCam(elev);",
    "  float tilt = cityTilt(elev);",
    "  vec3 dims = vec3(aInstDims.x, aInstPos.w, aInstDims.y);",
    "  vec3 wp = vec3(aInstPos.x, aInstPos.y, aInstPos.z) + aPos * dims;",
    "  vWorldPos = wp;",
    "  vLocal = aPos;",
    "  vNormal = aNorm;",
    "  vDims = dims;",
    "  vSeed = aInstDims.z;",
    "  vStyle = aInstDims.w;",
    "  vCam = ro;",
    "  gl_Position = projectWin(wp, ro, tilt, ZNEAR, ZFAR);",
    "}"
  ].join("\n");

  var CITY_BLDG_FRAG = GL3_COMMON_HEADER + GL3_FRAG_HELPERS + [
    "in vec3 vWorldPos;",
    "in vec3 vLocal;",
    "in vec3 vNormal;",
    "in vec3 vDims;",
    "in float vSeed;",
    "in float vStyle;",
    "in vec3 vCam;",
    "out vec4 outColor;",
    "void main(){",
    "  vec3 rel = vWorldPos - vCam;",
    "  float dist = length(rel);",
    "  vec3 rd = rel / max(dist, 1e-4);",
    "  vec3 n = normalize(vNormal);",
    "  float night = uMisc.y;",
    "  float dusk = ss(-0.1, 0.35, length(uGlow)) * (1.0 - night);",
    "  float litAmt = clamp(night * 1.1 + dusk * 0.55, 0.06, 1.0);",
    "  // architectural palette: glass steel, warm limestone, dark slate",
    "  vec3 baseMat = vStyle < 1.0 ? vec3(0.09, 0.12, 0.16) : vStyle < 2.0 ? vec3(0.16, 0.16, 0.18) : vec3(0.11, 0.13, 0.18);",
    "  baseMat *= 0.80 + 0.40 * fract(vSeed * 13.7);",
    "  float dif = max(dot(n, uKeyDir), 0.0) * 0.85 + 0.22 * max(dot(n, normalize(vec3(0.35, 0.55, -0.75))), 0.0);",
    "  vec3 reflDir = reflect(rd, n);",
    "  reflDir.y = max(reflDir.y, 0.04);",
    "  float fres = 0.06 + 0.72 * pow(1.0 - max(dot(-rd, n), 0.0), 4.0);",
    "  vec3 skyRefl = skyCol(reflDir) * (vStyle < 1.0 ? 0.85 : 0.40);",
    "  vec3 col = baseMat * (uKeyCol * dif * 1.05 + uAmb * (0.42 + 0.32 * max(n.y, 0.0)));",
    "  col = mix(col, skyRefl, fres * (1.0 - 0.55 * night));",
    "  // rooftop vs vertical facades",
    "  if (n.y > 0.5) {",
    "    float edge = max(abs(vLocal.x), abs(vLocal.z));",
    "    float parapet = ss(0.42, 0.49, edge);",
    "    col *= mix(0.70, 1.15, parapet);",
    "    // subtle rooftop crown trim glow on landmark towers",
    "    if (vStyle >= 2.0 && vDims.y > 11.0) {",
    "      vec3 crownCol = fract(vSeed * 7.3) > 0.45 ? vec3(0.32, 0.78, 1.0) : vec3(1.0, 0.68, 0.30);",
    "      col += crownCol * parapet * 0.75 * litAmt;",
    "    }",
    "  } else if (vStyle < 2.8) {",
    "    // crisp room-by-room architectural window grid on side & front facades",
    "    float uCoord = abs(n.x) > 0.5 ? (vLocal.z + 0.5) * vDims.z : (vLocal.x + 0.5) * vDims.x;",
    "    float vCoord = vLocal.y * vDims.y;",
    "    float cellW = vStyle < 1.0 ? 0.38 : 0.48;",
    "    float cellH = vStyle < 1.0 ? 0.46 : 0.56;",
    "    vec2 wg = vec2(uCoord / cellW, vCoord / cellH);",
    "    vec2 wc = floor(wg); vec2 wf = fract(wg);",
    "    float padX = vStyle < 1.0 ? 0.14 : 0.22;",
    "    float padY = vStyle < 1.0 ? 0.20 : 0.26;",
    "    float pane = ss(padX, padX + 0.08, wf.x) * ss(1.0 - padX, 1.0 - padX - 0.08, wf.x)",
    "               * ss(padY, padY + 0.08, wf.y) * ss(1.0 - padY, 1.0 - padY - 0.08, wf.y);",
    "    // keep ground lobby & top mechanical floor dark/distinct",
    "    float bandMask = ss(0.5, 1.1, vCoord) * ss(vDims.y - 0.30, vDims.y - 0.95, vCoord);",
    "    // floor-level occupancy + individual room randomness",
    "    float floorLit = hash21(vec2(wc.y, vSeed * 91.3));",
    "    float roomH = hash21(wc + vec2(vSeed * 43.1, abs(n.x) * 19.7));",
    "    float occ = vStyle < 1.0 ? step(0.38, floorLit) * step(0.28, roomH) : step(0.52, roomH);",
    "    float fadeFoot = 1.0 - ss(85.0, 185.0, dist);",
    "    // warm tungsten, soft office white, occasional cool cyan tech floor",
    "    vec3 winCol = roomH > 0.87 ? vec3(0.42, 0.86, 1.0) : roomH > 0.62 ? vec3(1.0, 0.76, 0.42) : vec3(0.96, 0.89, 0.78);",
    "    float bright = (0.55 + 0.78 * fract(roomH * 17.3)) * litAmt * fadeFoot;",
    "    // daytime glass reflections in panes",
    "    col = mix(col, col * 0.55 + skyRefl * 0.72, pane * bandMask * (1.0 - night) * 0.55);",
    "    col += winCol * pane * bandMask * occ * bright * 1.55;",
    "    // glowing crown accent line near roof on tall landmarks",
    "    if (vStyle >= 2.0 && vDims.y > 10.0) {",
    "      float crownLine = ss(vDims.y - 0.55, vDims.y - 0.22, vCoord) * ss(vDims.y, vDims.y - 0.12, vCoord);",
    "      vec3 crownCol = fract(vSeed * 7.3) > 0.45 ? vec3(0.36, 0.84, 1.0) : vec3(1.0, 0.68, 0.28);",
    "      col += crownCol * crownLine * 1.65 * litAmt;",
    "    }",
    "  } else {",
    "    // metallic rooftop spire / antenna",
    "    col = mix(col, vec3(0.55, 0.60, 0.70) * (uAmb + uKeyCol * 0.5 + 0.12), 0.5);",
    "  }",
    "  // subtle ground-bounce urban glow on lower floors at night",
    "  col += vec3(0.24, 0.14, 0.08) * exp(-vWorldPos.y * 0.18) * night * 0.55;",
    "  vec3 cityGlow = mix(vec3(0.08, 0.09, 0.12), vec3(0.20, 0.12, 0.22), night) + uGlow * 0.25;",
    "  float fog = 1.0 - exp(-dist * 0.0085);",
    "  col = mix(col, haze(rd) + cityGlow * mix(0.20, 0.88, night), fog);",
    "  outColor = finish(col);",
    "}"
  ].join("\n");

  // City aviation beacons + moving avenue traffic streaks
  var CITY_LIGHT_VERT = GL3_COMMON_HEADER + CITY_CAM_GLSL + [
    "layout(location = 0) in vec2 aQuad;",      // -1..1 quad
    "layout(location = 1) in vec4 aInstPos;",   // x, y, z, size
    "layout(location = 2) in vec4 aInstVar;",   // x: kind (0=beacon, 1=headlight, 2=taillight), y: speed, z: phase, w: span
    "out vec2 vUv;",
    "out vec3 vCol;",
    "out float vAlpha;",
    "const float ZNEAR = 0.4;",
    "const float ZFAR = 220.0;",
    "void main(){",
    "  float elev = uWin.w;",
    "  vec3 ro = cityCam(elev);",
    "  float tilt = cityTilt(elev);",
    "  vec3 wp = aInstPos.xyz;",
    "  float kind = aInstVar.x;",
    "  float blink = 1.0;",
    "  vec3 col = vec3(1.0, 0.18, 0.16);",
    "  vec2 sc = vec2(aInstPos.w);",
    "  if (kind < 0.5) {",
    "    // rooftop aviation beacon: crisp red/amber pulse",
    "    float cyc = fract(uTime * 0.42 + aInstVar.z);",
    "    blink = ss(0.0, 0.08, cyc) * ss(0.36, 0.12, cyc) * 0.85 + 0.15;",
    "    col = aInstVar.w > 0.5 ? vec3(1.0, 0.20, 0.18) : vec3(1.0, 0.58, 0.16);",
    "  } else {",
    "    // moving traffic light streak along avenue Z",
    "    float span = aInstVar.w;",
    "    float dir = kind < 1.5 ? -1.0 : 1.0;",
    "    float zAnim = fract(aInstVar.z + dir * uTime * aInstVar.y / span);",
    "    wp.z = 7.0 + zAnim * span;",
    "    col = kind < 1.5 ? vec3(1.0, 0.94, 0.82) : vec3(1.0, 0.20, 0.16);",
    "    sc = vec2(aInstPos.w * 1.4, aInstPos.w * 0.72);",
    "  }",
    "  vec4 clip = projectWin(wp, ro, tilt, ZNEAR, ZFAR);",
    "  float wCss = max(1.0, uRes.x / uDpr);",
    "  float hCss = max(1.0, uRes.y / uDpr);",
    "  clip.xy += aQuad * vec2(2.0 * F * uWin.y / wCss, 2.0 * F * uWin.y / hCss) * sc;",
    "  gl_Position = clip;",
    "  vUv = aQuad;",
    "  vCol = col;",
    "  float distFade = exp(-max(0.0, wp.z - 8.0) * 0.008);",
    "  vAlpha = blink * distFade * mix(0.35, 1.15, uMisc.y);",
    "}"
  ].join("\n");

  var CITY_LIGHT_FRAG = GL3_COMMON_HEADER + [
    "in vec2 vUv;",
    "in vec3 vCol;",
    "in float vAlpha;",
    "out vec4 outColor;",
    "void main(){",
    "  float r2 = dot(vUv, vUv);",
    "  if (r2 > 1.0) discard;",
    "  float core = exp(-r2 * 10.0) + 0.35 * exp(-r2 * 2.8);",
    "  outColor = vec4(vCol * core * vAlpha, 1.0);",
    "}"
  ].join("\n");

  // ==========================================================================
  // PRESET 4 · FOREST (3D Instanced Pointy-Triangle Conifers + Ferns + Rays)
  // ==========================================================================
  var FOREST_TERR_GLSL = [
    "float forestH(vec2 p){",
    "  float hills = 1.45 * vn(p * 0.065 + 2.3) + 0.55 * vn(p * 0.18 + 5.1) + 0.15 * vn(p * 0.45 + 1.2) - 1.05;",
    "  // central forest glade corridor slightly recessed, rising onto wooded slopes on left/right",
    "  float valley = 0.042 * min(p.x * p.x, 140.0) * (1.0 - 0.35 * ss(25.0, 65.0, p.y));",
    "  float riseBack = 0.032 * max(0.0, p.y - 16.0);",
    "  return hills + valley + riseBack;",
    "}",
    "vec3 forestCam(float elev){",
    "  vec2 o = vec2(0.0, 0.0);",
    "  float gh = forestH(o);",
    "  return vec3(o.x, gh + mix(1.20, 5.80, elev), o.y);",
    "}",
    "float forestTilt(float elev){ return mix(0.02, 0.22, elev); }",
    ""
  ].join("\n");

  var FOREST_BASE_FRAG = GL3_COMMON_HEADER + GL3_FRAG_HELPERS + FOREST_TERR_GLSL + [
    "out vec4 outColor;",
    "const float ZNEAR = 0.18;",
    "const float ZFAR = 95.0;",
    "const float TMAX = 78.0;",
    "vec3 forestMistCol(vec3 rd){",
    "  vec3 h = haze(rd);",
    "  vec3 forestTint = mix(vec3(0.18, 0.30, 0.28), vec3(0.03, 0.06, 0.11), uMisc.y);",
    "  return mix(h, forestTint + uGlow * 0.14, 0.32);",
    "}",
    "vec3 floorCol(vec3 ro, vec3 rd, float t){",
    "  vec3 p = ro + rd * t;",
    "  float e = 0.04 + 0.004 * t;",
    "  float h0 = forestH(p.xz);",
    "  vec3 n = normalize(vec3(h0 - forestH(p.xz + vec2(e, 0.0)), e, h0 - forestH(p.xz + vec2(0.0, e))));",
    "  float moss = vn(p.xz * 0.42);",
    "  float needle = vn(p.xz * 1.45 + 4.0);",
    "  vec3 alb = mix(vec3(0.045, 0.085, 0.030), vec3(0.10, 0.19, 0.055), moss);",
    "  // mossy dirt path along the clearing center",
    "  float path = exp(-p.x * p.x * 0.16) * (0.55 + 0.45 * vn(p.xz * 0.3));",
    "  alb = mix(alb, vec3(0.11, 0.085, 0.055), path * 0.55);",
    "  alb *= 0.78 + 0.35 * needle;",
    "  // dappled sunlit canopy patches shifting softly in the breeze",
    "  float dapple = ss(0.34, 0.72, fbm3(p.xz * 0.36 + vec2(uTime * 0.06, -uTime * 0.03)));",
    "  float dif = max(dot(n, uKeyDir), 0.0) * 0.85 + 0.22 * max(dot(n, normalize(vec3(0.35, 0.55, -0.75))), 0.0);",
    "  float sunPatch = mix(0.34, 1.35, dapple) * (1.0 - 0.52 * uMisc.y);",
    "  vec3 nightFloor = vec3(0.05, 0.09, 0.14) * uMisc.y;",
    "  vec3 col = alb * (uKeyCol * dif * sunPatch + uAmb * (0.34 + 0.36 * n.y) + nightFloor);",
    "  float fogK = 0.022 * (1.0 + 0.9 * uMisc.w + 0.35 * uMisc.y);",
    "  float fog = max(1.0 - exp(-t * fogK), ss(0.58 * TMAX, TMAX, t));",
    "  return mix(col, forestMistCol(rd), fog);",
    "}",
    "void main(){",
    "  vec2 q = viewQ();",
    "  float elev = uWin.w;",
    "  float tilt = forestTilt(elev);",
    "  vec3 rd = viewRay(q, tilt);",
    "  vec3 ro = forestCam(elev);",
    "  float topH = 8.0;",
    "  float tMax = TMAX;",
    "  if (rd.y > 0.0) tMax = min(tMax, max(0.0, (topH - ro.y) / rd.y));",
    "  float t = 0.3, tPrev = 0.3, d = 1.0, dPrev = 1.0;",
    "  bool hit = false, past = false;",
    "  if (tMax > 0.3) {",
    "    for (int i = 0; i < 28; i++) {",
    "      vec3 p = ro + rd * t;",
    "      d = p.y - forestH(p.xz);",
    "      if (d < 0.0) { hit = true; break; }",
    "      if (t > tMax) { past = true; break; }",
    "      tPrev = t; dPrev = d;",
    "      t += max(d * (0.72 + 0.02 * t), 0.03 * t + 0.03);",
    "    }",
    "    if (hit) {",
    "      float a = tPrev, b = t;",
    "      for (int j = 0; j < 2; j++) {",
    "        float m = 0.5 * (a + b);",
    "        if ((ro.y + rd.y * m) - forestH((ro + rd * m).xz) < 0.0) b = m; else a = m;",
    "      }",
    "      t = 0.5 * (a + b);",
    "    }",
    "    else if (!past && t <= tMax) hit = true;",
    "  }",
    "  vec3 col;",
    "  if (hit) {",
    "    col = floorCol(ro, rd, t);",
    "    gl_FragDepth = depthFromVz(rd.z * t + 0.06 + 0.01 * t, ZNEAR, ZFAR);",
    "  } else {",
    "    col = skyCol(rd) + vec3(0.75, 0.82, 1.0) * starField(rd) * uMisc.x;",
    "    vec4 cl = skyClouds(ro, rd, 16.0, 0.54);",
    "    col += sunMoon(rd) * (1.0 - cl.a);",
    "    col = mix(col, cl.rgb, cl.a * 0.8);",
    "    // sunlit diagonal god-rays fanning down into the misty clearing",
    "    float rayCoord = q.x * 2.6 - q.y * 1.15;",
    "    float shafts = ss(0.45, 0.88, vn(vec2(rayCoord * 2.4 + uTime * 0.04, 1.7))) * ss(0.35, 0.85, vn(vec2(rayCoord * 5.2 - uTime * 0.02, 4.3)));",
    "    float sunFacing = pow(max(dot(rd, uKeyDir), 0.0), 3.0) * 0.7 + 0.3;",
    "    col += (uSunCol * 0.28 + uGlow * 0.16) * shafts * sunFacing * ss(-0.1, 0.35, rd.y) * (1.0 - uMisc.y) * 0.65;",
    "    col = mix(col, forestMistCol(rd), exp(-max(rd.y, 0.0) * 14.0) * 0.72);",
    "    gl_FragDepth = 0.99999;",
    "  }",
    "  outColor = finish(col);",
    "}"
  ].join("\n");

  var FOREST_TRUNK_VERT = GL3_COMMON_HEADER + FOREST_TERR_GLSL + [
    "layout(location = 0) in vec3 aPos;",       // unit tapered cylinder y in [0..1]
    "layout(location = 1) in vec3 aNorm;",
    "layout(location = 2) in vec4 aInstPos;",   // x: worldX, y: worldZ, z: height, w: radius
    "layout(location = 3) in vec4 aInstVar;",   // x: leanX, y: leanZ, z: seed, w: swayPhase
    "out vec3 vWorldPos;",
    "out vec3 vNormal;",
    "out float vY;",
    "out float vSeed;",
    "out vec3 vCam;",
    "const float ZNEAR = 0.18;",
    "const float ZFAR = 95.0;",
    "void main(){",
    "  float elev = uWin.w;",
    "  vec3 ro = forestCam(elev);",
    "  float tilt = forestTilt(elev);",
    "  vec2 xz = aInstPos.xy;",
    "  float baseH = forestH(xz);",
    "  float h = aInstPos.z;",
    "  float sway = sin(uTime * 0.95 + aInstVar.w * 20.0 + xz.x * 0.25) * 0.16 * aPos.y * aPos.y;",
    "  vec3 wp = vec3(",
    "    xz.x + aPos.x * aInstPos.w + aInstVar.x * aPos.y + sway,",
    "    baseH - 0.15 + aPos.y * h,",
    "    xz.y + aPos.z * aInstPos.w + aInstVar.y * aPos.y + sway * 0.4",
    "  );",
    "  vWorldPos = wp;",
    "  vNormal = aNorm;",
    "  vY = aPos.y;",
    "  vSeed = aInstVar.z;",
    "  vCam = ro;",
    "  gl_Position = projectWin(wp, ro, tilt, ZNEAR, ZFAR);",
    "}"
  ].join("\n");

  var FOREST_TRUNK_FRAG = GL3_COMMON_HEADER + GL3_FRAG_HELPERS + [
    "in vec3 vWorldPos;",
    "in vec3 vNormal;",
    "in float vY;",
    "in float vSeed;",
    "in vec3 vCam;",
    "out vec4 outColor;",
    "const float TMAX = 78.0;",
    "void main(){",
    "  vec3 rel = vWorldPos - vCam;",
    "  float dist = length(rel);",
    "  vec3 rd = rel / max(dist, 1e-4);",
    "  vec3 n = normalize(vNormal);",
    "  float bark = vn(vec2(atan(n.z, n.x) * 4.0 + vSeed * 12.0, vWorldPos.y * 2.8));",
    "  vec3 colBark = mix(vec3(0.09, 0.062, 0.044), vec3(0.18, 0.125, 0.088), bark);",
    "  // moss tint climbing up the shaded trunk base",
    "  colBark = mix(colBark, vec3(0.06, 0.14, 0.045), ss(0.32, 0.0, vY) * 0.55);",
    "  float dif = max(dot(n, uKeyDir), 0.0) * 0.85 + 0.22 * max(dot(n, normalize(vec3(0.35, 0.55, -0.75))), 0.0);",
    "  float ao = mix(0.45, 0.95, vY);",
    "  vec3 col = colBark * (uKeyCol * dif * 0.85 + uAmb * 0.35) * ao;",
    "  vec3 mistC = mix(haze(rd), mix(vec3(0.18, 0.30, 0.28), vec3(0.03, 0.06, 0.11), uMisc.y) + uGlow * 0.14, 0.32);",
    "  float fogK = 0.024 * (1.0 + 0.9 * uMisc.w + 0.45 * uMisc.y);",
    "  float fog = max(1.0 - exp(-dist * fogK), ss(0.58 * TMAX, TMAX, dist));",
    "  col = mix(col, mistC, fog);",
    "  outColor = finish(col);",
    "}"
  ].join("\n");

  // Layered pointy-triangle pine bough whorl shader
  var FOREST_BOUGH_VERT = GL3_COMMON_HEADER + FOREST_TERR_GLSL + [
    "layout(location = 0) in vec3 aPos;",       // pointy bough whorl vertex
    "layout(location = 1) in vec3 aNorm;",
    "layout(location = 2) in float aTip;",      // 0 at trunk hub, 1 at pointy needle tip
    "layout(location = 3) in vec4 aInstPos;",   // x: worldX, y: worldZ, z: yOffset, w: radius
    "layout(location = 4) in vec4 aInstVar;",   // x: tierHeight, y: yaw, z: tierFrac (0..1), w: seed
    "out vec3 vWorldPos;",
    "out vec3 vNormal;",
    "out float vTip;",
    "out float vTier;",
    "out float vSeed;",
    "out vec3 vCam;",
    "const float ZNEAR = 0.18;",
    "const float ZFAR = 95.0;",
    "void main(){",
    "  float elev = uWin.w;",
    "  vec3 ro = forestCam(elev);",
    "  float tilt = forestTilt(elev);",
    "  vec2 xz = aInstPos.xy;",
    "  float baseH = forestH(xz);",
    "  float c = cos(aInstVar.y), s = sin(aInstVar.y);",
    "  vec3 p = vec3(aPos.x * c - aPos.z * s, aPos.y, aPos.x * s + aPos.z * c);",
    "  vec3 n = vec3(aNorm.x * c - aNorm.z * s, aNorm.y, aNorm.x * s + aNorm.z * c);",
    "  // organic canopy wind sway: higher tiers & outer pointy tips flex smoothly",
    "  float wPh = uTime * 1.15 + aInstVar.w * 25.0 + xz.x * 0.24 - xz.y * 0.15;",
    "  float sway = (sin(wPh) * 0.16 + sin(wPh * 2.3 + 1.1) * 0.05) * (0.3 + 0.9 * aInstVar.z);",
    "  float tipFlutter = sin(uTime * 2.8 + aInstVar.w * 40.0 + aPos.x * 3.0) * 0.06 * aTip;",
    "  vec3 wp = vec3(",
    "    xz.x + p.x * aInstPos.w + sway * (0.6 + 0.8 * aTip),",
    "    baseH + aInstPos.z + p.y * aInstVar.x + tipFlutter,",
    "    xz.y + p.z * aInstPos.w + sway * 0.4",
    "  );",
    "  vWorldPos = wp;",
    "  vNormal = normalize(n);",
    "  vTip = aTip;",
    "  vTier = aInstVar.z;",
    "  vSeed = aInstVar.w;",
    "  vCam = ro;",
    "  gl_Position = projectWin(wp, ro, tilt, ZNEAR, ZFAR);",
    "}"
  ].join("\n");

  var FOREST_BOUGH_FRAG = GL3_COMMON_HEADER + GL3_FRAG_HELPERS + [
    "in vec3 vWorldPos;",
    "in vec3 vNormal;",
    "in float vTip;",
    "in float vTier;",
    "in float vSeed;",
    "in vec3 vCam;",
    "out vec4 outColor;",
    "const float TMAX = 78.0;",
    "void main(){",
    "  vec3 rel = vWorldPos - vCam;",
    "  float dist = length(rel);",
    "  vec3 rd = rel / max(dist, 1e-4);",
    "  vec3 n = normalize(vNormal);",
    "  if (!gl_FrontFacing) n = -n;",
    "  // deep spruce/pine interior to bright sunlit needle tips",
    "  vec3 innerCol = mix(vec3(0.018, 0.060, 0.032), vec3(0.030, 0.085, 0.038), vSeed);",
    "  vec3 outerCol = mix(vec3(0.055, 0.185, 0.068), vec3(0.115, 0.240, 0.072), vSeed);",
    "  vec3 alb = mix(innerCol, outerCol, ss(0.15, 0.95, vTip));",
    "  // warm golden-green catch on upper crown tiers",
    "  alb = mix(alb, alb * vec3(1.15, 1.22, 0.95), vTier * 0.55);",
    "  float ao = mix(0.28, 1.0, 0.35 * vTier + 0.65 * vTip);",
    "  float dif = max(dot(n, uKeyDir), 0.0) * 0.78 + 0.22 * max(n.y, 0.0);",
    "  vec3 col = alb * (uKeyCol * dif * 1.45 + uAmb * (0.28 + 0.30 * vTier)) * ao;",
    "  // translucent rim glow on outer pointy bough tips",
    "  float rim = pow(1.0 - max(dot(-rd, n), 0.0), 2.5);",
    "  float backLit = pow(max(dot(rd, uKeyDir), 0.0), 3.0);",
    "  col += uKeyCol * mix(vec3(0.55, 0.88, 0.35), vec3(0.45, 0.68, 0.95), uMisc.y) * (0.25 * rim + 0.65 * backLit) * pow(vTip, 1.6) * (0.35 + 0.65 * vTier) * 0.55;",
    "  vec3 mistC = mix(haze(rd), mix(vec3(0.18, 0.30, 0.28), vec3(0.03, 0.06, 0.11), uMisc.y) + uGlow * 0.14, 0.32);",
    "  float fogK = 0.024 * (1.0 + 0.9 * uMisc.w + 0.45 * uMisc.y);",
    "  float fog = max(1.0 - exp(-dist * fogK), ss(0.58 * TMAX, TMAX, dist));",
    "  col = mix(col, mistC, fog);",
    "  outColor = finish(col);",
    "}"
  ].join("\n");

  // Forest floor ferns & grass tufts (pointy triangles anchored on forestH)
  var FOREST_FERN_VERT = GL3_COMMON_HEADER + FOREST_TERR_GLSL + [
    "layout(location = 0) in vec3 aVert;",      // x: side, y: t (0..1), z: spine
    "layout(location = 1) in vec4 aInstPos;",   // x: worldX, y: worldZ, z: height, w: width
    "layout(location = 2) in vec4 aInstVar;",   // x: yaw, y: arch, z: hueSeed, w: phase
    "out float vT;",
    "out float vHue;",
    "out vec3 vWorldPos;",
    "out vec3 vCam;",
    "const float ZNEAR = 0.18;",
    "const float ZFAR = 95.0;",
    "void main(){",
    "  float elev = uWin.w;",
    "  vec3 ro = forestCam(elev);",
    "  float tilt = forestTilt(elev);",
    "  vec2 xz = aInstPos.xy;",
    "  float baseH = forestH(xz);",
    "  float t = aVert.y;",
    "  float dist = max(0.5, xz.y - ro.z);",
    "  float fade = 1.0 - ss(12.0, 21.0, dist);",
    "  float h = aInstPos.z * mix(0.2, 1.0, fade);",
    "  float w = aInstPos.w * mix(0.25, 1.0, fade);",
    "  float c = cos(aInstVar.x), s = sin(aInstVar.x);",
    "  vec2 right = vec2(c, -s);",
    "  vec2 outDir = vec2(s, c);",
    "  float sway = sin(uTime * 1.45 + aInstVar.w * 24.0 + xz.x * 0.5) * 0.14 * t * t;",
    "  float arch = (aInstVar.y + sway) * t * t;",
    "  float halfW = w * (1.0 - pow(t, 1.2));",
    "  vec3 wp = vec3(",
    "    xz.x + right.x * (aVert.x * halfW) + outDir.x * (arch * h * 1.1),",
    "    baseH - 0.06 + h * t * max(0.4, 1.0 - 0.42 * arch * arch),",
    "    xz.y + right.y * (aVert.x * halfW) + outDir.y * (arch * h * 1.1)",
    "  );",
    "  vT = t;",
    "  vHue = aInstVar.z;",
    "  vWorldPos = wp;",
    "  vCam = ro;",
    "  gl_Position = projectWin(wp, ro, tilt, ZNEAR, ZFAR);",
    "}"
  ].join("\n");

  var FOREST_FERN_FRAG = GL3_COMMON_HEADER + GL3_FRAG_HELPERS + [
    "in float vT;",
    "in float vHue;",
    "in vec3 vWorldPos;",
    "in vec3 vCam;",
    "out vec4 outColor;",
    "const float TMAX = 78.0;",
    "void main(){",
    "  vec3 rel = vWorldPos - vCam;",
    "  float dist = length(rel);",
    "  vec3 rd = rel / max(dist, 1e-4);",
    "  vec3 alb = mix(vec3(0.035, 0.115, 0.034), mix(vec3(0.10, 0.29, 0.068), vec3(0.17, 0.32, 0.080), vHue), vT);",
    "  float dapple = ss(0.36, 0.72, fbm3(vWorldPos.xz * 0.36 + vec2(uTime * 0.06, -uTime * 0.03)));",
    "  float ao = mix(0.44, 1.0, pow(vT, 0.65));",
    "  vec3 nightRim = vec3(0.10, 0.18, 0.28) * pow(vT, 1.3) * uMisc.y;",
    "  vec3 col = alb * (uKeyCol * mix(0.40, 1.35, dapple) * (1.0 - 0.50 * uMisc.y) + uAmb * (0.34 + 0.30 * vT) + vec3(0.04, 0.08, 0.13) * uMisc.y) * ao + nightRim;",
    "  vec3 mistC = mix(haze(rd), mix(vec3(0.18, 0.30, 0.28), vec3(0.04, 0.08, 0.14), uMisc.y) + uGlow * 0.14, 0.32);",
    "  float fogK = 0.022 * (1.0 + 0.9 * uMisc.w + 0.35 * uMisc.y);",
    "  float fog = max(1.0 - exp(-dist * fogK), ss(0.58 * TMAX, TMAX, dist));",
    "  col = mix(col, mistC, fog);",
    "  outColor = finish(col);",
    "}"
  ].join("\n");

  // ==========================================================================
  // PRESET 5 · EARTH FROM SPACE (Low-Earth Orbit 3D Planet + Atmosphere + City Lights)
  // ==========================================================================
  var EARTH_FRAG = GL3_COMMON_HEADER + GL3_FRAG_HELPERS + [
    "out vec4 outColor;",
    "// 3D value noise for seamless spherical continents & clouds (zero pole pinching)",
    "float hash31(vec3 p){ p = fract(p * vec3(443.897, 441.423, 437.195)); p += dot(p, p.yzx + 19.19); return fract((p.x + p.y) * p.z); }",
    "float vn3(vec3 p){",
    "  vec3 i = floor(p); vec3 f = fract(p); f = f * f * (3.0 - 2.0 * f);",
    "  float n000 = hash31(i), n100 = hash31(i + vec3(1,0,0)), n010 = hash31(i + vec3(0,1,0)), n110 = hash31(i + vec3(1,1,0));",
    "  float n001 = hash31(i + vec3(0,0,1)), n101 = hash31(i + vec3(1,0,1)), n011 = hash31(i + vec3(0,1,1)), n111 = hash31(i + vec3(1,1,1));",
    "  return mix(mix(mix(n000, n100, f.x), mix(n010, n110, f.x), f.y),",
    "             mix(mix(n001, n101, f.x), mix(n011, n111, f.x), f.y), f.z);",
    "}",
    "float fbm3d(vec3 p){",
    "  float v = 0.0, a = 0.52;",
    "  for (int i = 0; i < 4; i++) {",
    "    v += a * vn3(p);",
    "    p = p * 2.04 + vec3(1.7, 3.1, 2.3);",
    "    a *= 0.48;",
    "  }",
    "  return v;",
    "}",
    "float fbm3d5(vec3 p){",
    "  float v = 0.0, a = 0.50;",
    "  for (int i = 0; i < 5; i++) {",
    "    v += a * vn3(p);",
    "    p = p * 2.07 + vec3(2.1, 1.3, 3.7);",
    "    a *= 0.48;",
    "  }",
    "  return v;",
    "}",
    "vec2 sphHit(vec3 ro, vec3 rd, vec3 c, float r){",
    "  vec3 oc = ro - c;",
    "  float b = dot(oc, rd);",
    "  float h = b * b - (dot(oc, oc) - r * r);",
    "  if (h < 0.0) return vec2(-1.0);",
    "  h = sqrt(h);",
    "  return vec2(-b - h, -b + h);",
    "}",
    "mat2 rot2(float a){ float c = cos(a), s = sin(a); return mat2(c, -s, s, c); }",
    "float continentH(vec3 sp){",
    "  vec3 w = vec3(vn3(sp * 2.4 + 1.4), vn3(sp * 2.4 + 5.7), vn3(sp * 2.4 - 3.2)) - 0.5;",
    "  float base = fbm3d5(sp * 2.55 + w * 0.72);",
    "  float fine = (vn3(sp * 28.0 + w) - 0.5) * 0.055;",
    "  float ridge = 1.0 - abs(vn3(sp * 8.2 + w * 0.5) * 2.0 - 1.0);",
    "  return base + fine + ridge * ridge * 0.15;",
    "}",
    "float cloudDensity(vec3 sp, float t){",
    "  vec3 p = sp;",
    "  p.xz = rot2(t * 0.010) * p.xz;",
    "  vec3 sw = vec3(vn3(p * 3.8 + 2.0), vn3(p * 3.8 - 4.0), vn3(p * 3.8 + 7.0)) - 0.5;",
    "  float n = fbm3d5(p * 5.2 + sw * 1.25);",
    "  float band = 0.065 * sin(p.y * 14.0 + sw.x * 3.2);",
    "  return ss(0.51, 0.76, n + band);",
    "}",
    "vec3 deepSpace(vec3 rd, vec3 sunDir){",
    "  vec3 col = vec3(0.0025, 0.0038, 0.0095);",
    "  // faint tilted Milky Way nebula dust band",
    "  vec3 mw = normalize(vec3(rd.x * 0.8 + rd.y * 0.6, -rd.x * 0.6 + rd.y * 0.8, rd.z));",
    "  float band = exp(-mw.y * mw.y * 14.0);",
    "  float dust = fbm3d(mw * 5.2 + 3.0);",
    "  float rift = ss(0.40, 0.70, vn3(mw * 11.0 + 1.0));",
    "  col += mix(vec3(0.04, 0.06, 0.13), vec3(0.11, 0.08, 0.16), dust) * band * dust * (1.0 - 0.55 * rift);",
    "  // crisp multi-scale deep-space starfield with color temperature variation",
    "  for (int i = 0; i < 2; i++) {",
    "    float sc = i == 0 ? 110.0 : 210.0;",
    "    vec3 p = rd * sc;",
    "    vec3 id = floor(p); vec3 f = fract(p) - 0.5;",
    "    float h = hash31(id + float(i) * 31.0);",
    "    vec3 o = (vec3(hash31(id + 1.3), hash31(id + 2.7), hash31(id + 4.1)) - 0.5) * 0.55;",
    "    float d = length(f - o);",
    "    float tw = 0.72 + 0.28 * sin(uTime * (1.2 + h * 2.5) + h * 60.0);",
    "    float st = step(i == 0 ? 0.992 : 0.994, h) * ss(0.24, 0.02, d) * tw * (i == 0 ? 1.35 : 0.75);",
    "    vec3 scCol = h > 0.9975 ? vec3(0.76, 0.86, 1.0) : h > 0.995 ? vec3(1.0, 0.96, 0.88) : vec3(1.0, 0.82, 0.64);",
    "    col += scCol * st;",
    "  }",
    "  // distant solar glare when sun is in frame (tight realistic disc + subtle corona)",
    "  float sd = max(dot(rd, sunDir), 0.0);",
    "  col += vec3(1.0, 0.95, 0.86) * (pow(sd, 2400.0) * 5.0 + pow(sd, 260.0) * 0.14);",
    "  return col;",
    "}",
    "void main(){",
    "  vec2 q = viewQ();",
    "  float elev = uWin.w;",
    "  // orbital cupola rises higher above Earth limb and tilts downward as elev 0 -> 1",
    "  float tilt = mix(0.02, 0.24, elev);",
    "  vec3 rd = viewRay(q, tilt);",
    "  float R = 6.37;",
    "  float RAtm = 6.72;",
    "  float RCloud = 6.415;",
    "  vec3 ro = vec3(0.0, mix(0.66, 2.45, elev), 0.0);",
    "  vec3 center = vec3(0.0, -R + 0.32, mix(3.35, 4.95, elev));",
    "  // 24h solar illumination rotates around Earth: 12h sunlit day, 6h dawn, 18h dusk, 22-03h night city lights",
    "  float hr = uMisc.z;",
    "  float sunAng = (hr - 12.0) * 0.2617993878;",
    "  vec3 sunDir = normalize(vec3(sin(sunAng) * 0.94, 0.26 * cos(sunAng) + 0.14, -cos(sunAng) * 0.94));",
    "  vec3 col = deepSpace(rd, sunDir);",
    "  vec2 hitAtm = sphHit(ro, rd, center, RAtm);",
    "  vec2 hitEarth = sphHit(ro, rd, center, R);",
    "  float spin = uTime * 0.016 + 0.65;",
    "  if (hitEarth.x > 0.0) {",
    "    vec3 p = ro + rd * hitEarth.x;",
    "    vec3 n = normalize(p - center);",
    "    // planet-fixed rotated coordinates",
    "    vec3 sp = n;",
    "    sp.xz = rot2(spin) * sp.xz;",
    "    float h0 = continentH(sp);",
    "    float seaLevel = 0.575;",
    "    float landMask = ss(seaLevel - 0.010, seaLevel + 0.012, h0);",
    "    float coast = ss(seaLevel - 0.065, seaLevel + 0.005, h0) * (1.0 - landMask);",
    "    float lat = abs(sp.y);",
    "    float polar = ss(0.75, 0.87, lat + 0.09 * vn3(sp * 6.0));",
    "    // topographic relief normal perturbation on continents",
    "    float eps = 0.012;",
    "    vec3 t1 = normalize(cross(abs(n.y) < 0.9 ? vec3(0,1,0) : vec3(1,0,0), n));",
    "    vec3 t2 = cross(n, t1);",
    "    vec3 sp1 = n + t1 * eps; sp1.xz = rot2(spin) * sp1.xz;",
    "    vec3 sp2 = n + t2 * eps; sp2.xz = rot2(spin) * sp2.xz;",
    "    float dh1 = (continentH(normalize(sp1)) - h0) / eps;",
    "    float dh2 = (continentH(normalize(sp2)) - h0) / eps;",
    "    vec3 surfN = normalize(n - (t1 * dh1 + t2 * dh2) * 0.30 * landMask);",
    "    // bathymetry & biome albedo",
    "    vec3 deepSea = vec3(0.008, 0.036, 0.115);",
    "    vec3 shallowSea = vec3(0.025, 0.165, 0.255);",
    "    vec3 oceanCol = mix(deepSea, shallowSea, coast);",
    "    float arid = ss(0.42, 0.72, vn3(sp * 3.4 + 4.2)) * (1.0 - ss(0.38, 0.65, lat));",
    "    float mtn = ss(seaLevel + 0.10, seaLevel + 0.24, h0);",
    "    vec3 lush = vec3(0.055, 0.165, 0.065);",
    "    vec3 desert = vec3(0.36, 0.29, 0.18);",
    "    vec3 alpine = vec3(0.30, 0.28, 0.26);",
    "    vec3 landCol = mix(lush, desert, arid * 0.85);",
    "    landCol = mix(landCol, alpine, mtn * 0.8);",
    "    landCol = mix(landCol, vec3(0.86, 0.90, 0.95), ss(seaLevel + 0.21, seaLevel + 0.29, h0) * 0.85);",
    "    vec3 surfAlb = mix(oceanCol, landCol, landMask);",
    "    surfAlb = mix(surfAlb, vec3(0.82, 0.88, 0.94), polar);",
    "    // illumination + warm sunset terminator band",
    "    float ndl = dot(n, sunDir);",
    "    float reliefNdl = max(dot(surfN, sunDir), 0.0);",
    "    float dayMask = ss(-0.10, 0.14, ndl);",
    "    float termBand = exp(-pow((ndl - 0.01) / 0.11, 2.0));",
    "    vec3 sunTint = mix(vec3(1.0, 0.42, 0.16), vec3(1.15, 1.12, 1.05), ss(-0.04, 0.25, ndl));",
    "    // cloud deck shadow onto surface",
    "    vec3 cloudShP = normalize(sp + vec3(sunDir.x, sunDir.y, sunDir.z) * 0.018);",
    "    float cShadow = cloudDensity(cloudShP, uTime);",
    "    float sh = 1.0 - 0.58 * cShadow * dayMask;",
    "    vec3 surface = surfAlb * (sunTint * reliefNdl * sh * 1.48 + vec3(0.014, 0.024, 0.050));",
    "    // ocean specular sun-glint",
    "    vec3 hVec = normalize(sunDir - rd);",
    "    float spec = pow(max(dot(n, hVec), 0.0), 55.0) * (1.0 - landMask) * (1.0 - polar) * dayMask * sh;",
    "    surface += sunTint * spec * 0.95;",
    "    // crisp NASA-style golden metropolitan city light clusters & coastal webs on the dark night hemisphere",
    "    float nightMask = ss(0.10, -0.08, ndl);",
    "    if (nightMask > 0.005 && landMask > 0.10) {",
    "      float urbanRegion = ss(0.32, 0.66, vn3(sp * 8.5 + 9.1)) * (1.0 - polar) * (1.0 - mtn * 0.75);",
    "      float coastalBoost = ss(seaLevel + 0.14, seaLevel + 0.002, h0) * 0.85 + 0.35;",
    "      float metroHubs = pow(vn3(sp * 48.0 + 3.2), 3.6) * 4.5;",
    "      float pinpoint = pow(vn3(sp * 130.0 - 2.4), 3.2) * 5.8;",
    "      float web = pow(1.0 - abs(vn3(sp * 36.0 + 1.1) * 2.0 - 1.0), 8.0) * ss(0.36, 0.72, vn3(sp * 22.0 + 6.0)) * 2.2;",
    "      float cities = (metroHubs + pinpoint + web) * (0.28 + 0.95 * urbanRegion) * coastalBoost * landMask;",
    "      vec3 cityCol = mix(vec3(1.0, 0.62, 0.18), vec3(1.0, 0.90, 0.60), vn3(sp * 90.0));",
    "      surface += cityCol * cities * nightMask * 3.2;",
    "    }",
    "    // elevated drifting multi-layer cloud deck",
    "    vec2 hitCloud = sphHit(ro, rd, center, RCloud);",
    "    float cAlpha = 0.0;",
    "    if (hitCloud.x > 0.0) {",
    "      vec3 cp = normalize(ro + rd * hitCloud.x - center);",
    "      vec3 csp = cp; csp.xz = rot2(spin) * csp.xz;",
    "      cAlpha = cloudDensity(csp, uTime);",
    "      float cNdl = max(dot(cp, sunDir), 0.0);",
    "      vec3 cLit = sunTint * (cNdl * 1.38 + termBand * 0.36) + vec3(0.015, 0.025, 0.055);",
    "      // clouds veil day surface strongly, while letting bright nocturnal city glow diffuse gently through",
    "      surface = mix(surface, cLit * 0.86, cAlpha * mix(0.88, 0.45, nightMask));",
    "    }",
    "    // Fresnel Rayleigh blue atmospheric scatter over the globe + sunset terminator",
    "    float limb = pow(1.0 - max(dot(n, -rd), 0.0), 3.2);",
    "    vec3 rayleigh = vec3(0.20, 0.55, 1.05);",
    "    vec3 sunset = vec3(1.0, 0.38, 0.14);",
    "    vec3 atmoOver = mix(rayleigh, sunset, termBand * 0.78) * limb * (0.20 + 1.45 * dayMask + 0.55 * termBand);",
    "    // subtle polar aurora arc on the dark side",
    "    float aurLat = exp(-pow((lat - 0.66) / 0.08, 2.0));",
    "    float aurWave = ss(0.45, 0.85, vn3(sp * 14.0 + vec3(uTime * 0.18, 0.0, 0.0)));",
    "    atmoOver += mix(vec3(0.10, 0.95, 0.55), vec3(0.40, 0.25, 0.95), aurWave) * aurLat * aurWave * nightMask * 0.42;",
    "    col = surface + atmoOver;",
    "    gl_FragDepth = depthFromVz(rd.z * hitEarth.x, 0.2, 120.0);",
    "  } else {",
    "    gl_FragDepth = 0.99999;",
    "  }",
    "  // Outer atmospheric halo beyond Earth's horizon limb (glowing Rayleigh/Mie shell)",
    "  if (hitAtm.y > 0.0) {",
    "    float t0 = max(0.0, hitAtm.x);",
    "    float t1 = hitEarth.x > 0.0 ? min(hitAtm.y, hitEarth.x) : hitAtm.y;",
    "    if (t1 > t0) {",
    "      vec3 haloAcc = vec3(0.0);",
    "      float seg = (t1 - t0) / 6.0;",
    "      for (int i = 0; i < 6; i++) {",
    "        float ts = t0 + (float(i) + 0.5) * seg;",
    "        vec3 sp = ro + rd * ts;",
    "        vec3 sn = normalize(sp - center);",
    "        float altN = clamp((length(sp - center) - R) / (RAtm - R), 0.0, 1.0);",
    "        float dens = exp(-altN * 5.2);",
    "        float ndl = dot(sn, sunDir);",
    "        float lit = ss(-0.24, 0.20, ndl);",
    "        float term = exp(-pow((ndl + 0.02) / 0.16, 2.0));",
    "        float fwd = pow(max(dot(rd, sunDir), 0.0), 5.0);",
    "        vec3 sc = mix(vec3(0.22, 0.58, 1.08), vec3(1.0, 0.40, 0.15), term * 0.72) * (0.14 + 1.15 * lit + 0.65 * term + 0.45 * fwd * lit);",
    "        haloAcc += sc * dens * seg * 0.42;",
    "      }",
    "      col += haloAcc * (hitEarth.x > 0.0 ? 0.45 : 1.05);",
    "    }",
    "  }",
    "  outColor = finish(col);",
    "}"
  ].join("\n");

  // 3D instanced orbital sparkle / foreground dust & high-altitude satellite glints
  var EARTH_ORBIT_VERT = GL3_COMMON_HEADER + [
    "layout(location = 0) in vec2 aQuad;",
    "layout(location = 1) in vec4 aInstPos;",   // x, y, z, size
    "layout(location = 2) in vec4 aInstVar;",   // x: phase, y: speed, z: temp, w: unused
    "out vec2 vUv;",
    "out vec3 vCol;",
    "out float vAlpha;",
    "void main(){",
    "  float elev = uWin.w;",
    "  float tilt = mix(0.03, 0.24, elev);",
    "  vec3 ro = vec3(0.0, mix(0.76, 2.55, elev), 0.0);",
    "  float ph = aInstVar.x * 24.0 + uTime * aInstVar.y;",
    "  vec3 wp = aInstPos.xyz + vec3(sin(ph) * 0.22, cos(ph * 0.8) * 0.14, 0.0);",
    "  vec4 clip = projectWin(wp, ro, tilt, 0.2, 120.0);",
    "  float wCss = max(1.0, uRes.x / uDpr);",
    "  float hCss = max(1.0, uRes.y / uDpr);",
    "  clip.xy += aQuad * vec2(2.0 * F * uWin.y / wCss, 2.0 * F * uWin.y / hCss) * aInstPos.w;",
    "  gl_Position = clip;",
    "  vUv = aQuad;",
    "  vCol = mix(vec3(0.76, 0.88, 1.0), vec3(1.0, 0.88, 0.72), aInstVar.z);",
    "  vAlpha = 0.45 + 0.55 * sin(uTime * (1.2 + aInstVar.y * 2.0) + aInstVar.x * 50.0);",
    "}"
  ].join("\n");

  var EARTH_ORBIT_FRAG = GL3_COMMON_HEADER + [
    "in vec2 vUv;",
    "in vec3 vCol;",
    "in float vAlpha;",
    "out vec4 outColor;",
    "void main(){",
    "  float r2 = dot(vUv, vUv);",
    "  if (r2 > 1.0) discard;",
    "  float core = exp(-r2 * 14.0);",
    "  float crossStar = (exp(-abs(vUv.y) * 18.0) * exp(-abs(vUv.x) * 3.5) + exp(-abs(vUv.x) * 18.0) * exp(-abs(vUv.y) * 3.5)) * 0.35;",
    "  outColor = vec4(vCol * (core + crossStar) * vAlpha * 0.85, 1.0);",
    "}"
  ].join("\n");

  // ==========================================================================
  // Procedural 3D Geometry Builders (called once at init)
  // ==========================================================================

  // Pointy-triangle tapered grass blade: 7 verts, 5 triangles
  function buildGrassBladeMesh() {
    // [side (-1..1), height t (0..1), spineFold]
    var verts = new Float32Array([
      -1.0, 0.00, 0.0,
       1.0, 0.00, 0.0,
      -0.86, 0.34, 0.25,
       0.86, 0.34, 0.25,
      -0.46, 0.68, 0.40,
       0.46, 0.68, 0.40,
       0.00, 1.00, 0.20
    ]);
    var idx = new Uint16Array([
      0, 1, 2,  1, 3, 2,
      2, 3, 4,  3, 5, 4,
      4, 5, 6
    ]);
    return { verts: verts, idx: idx, triCount: 5 };
  }

  // 3D pointy-petal wildflower cup: 5 petals = 5 triangles around a raised center
  function buildFlowerMesh() {
    var verts = [0, 0.06, 0];
    var idx = [];
    var petals = 5;
    for (var i = 0; i < petals; i++) {
      var a0 = (i / petals) * Math.PI * 2;
      var a1 = ((i + 0.5) / petals) * Math.PI * 2;
      var a2 = ((i + 1.0) / petals) * Math.PI * 2;
      var b = verts.length / 3;
      verts.push(Math.cos(a0) * 0.45, 0.14, Math.sin(a0) * 0.45);
      verts.push(Math.cos(a1) * 1.00, 0.28, Math.sin(a1) * 1.00);
      verts.push(Math.cos(a2) * 0.45, 0.14, Math.sin(a2) * 0.45);
      idx.push(0, b, b + 1, 0, b + 1, b + 2);
    }
    return { verts: new Float32Array(verts), idx: new Uint16Array(idx), triCount: petals * 2 };
  }

  // Indexed 3D skyscraper box with flat per-face normals (CCW in +Z-forward window space): 20 verts, 10 triangles
  function buildBoxMesh() {
    var faces = [
      // -Z camera-facing front
      { n: [0, 0, -1], p: [[-0.5, 0, -0.5], [0.5, 0, -0.5], [0.5, 1, -0.5], [-0.5, 1, -0.5]] },
      // +Z back
      { n: [0, 0, 1], p: [[0.5, 0, 0.5], [-0.5, 0, 0.5], [-0.5, 1, 0.5], [0.5, 1, 0.5]] },
      // -X left face (visible on right-side blocks x > 0)
      { n: [-1, 0, 0], p: [[-0.5, 0, 0.5], [-0.5, 0, -0.5], [-0.5, 1, -0.5], [-0.5, 1, 0.5]] },
      // +X right face (visible on left-side blocks x < 0)
      { n: [1, 0, 0], p: [[0.5, 0, -0.5], [0.5, 0, 0.5], [0.5, 1, 0.5], [0.5, 1, -0.5]] },
      // +Y roof
      { n: [0, 1, 0], p: [[-0.5, 1, -0.5], [0.5, 1, -0.5], [0.5, 1, 0.5], [-0.5, 1, 0.5]] }
    ];
    var data = [];
    var idx = [];
    for (var i = 0; i < faces.length; i++) {
      var f = faces[i], b = i * 4;
      for (var k = 0; k < 4; k++) {
        data.push(f.p[k][0], f.p[k][1], f.p[k][2], f.n[0], f.n[1], f.n[2]);
      }
      idx.push(b, b + 1, b + 2, b, b + 2, b + 3);
    }
    return { data: new Float32Array(data), idx: new Uint16Array(idx), triCount: 10 };
  }

  // Tapered 6-sided 3D tree trunk cylinder: 12 triangles
  function buildTrunkMesh() {
    var segs = 6;
    var data = [];
    var idx = [];
    for (var i = 0; i < segs; i++) {
      var a0 = (i / segs) * Math.PI * 2;
      var a1 = ((i + 1) / segs) * Math.PI * 2;
      var c0 = Math.cos(a0), s0 = Math.sin(a0);
      var c1 = Math.cos(a1), s1 = Math.sin(a1);
      var b = i * 4;
      // bottom radius 1.0, top radius 0.28
      data.push(c0 * 1.0, 0.0, s0 * 1.0, c0, 0.1, s0);
      data.push(c1 * 1.0, 0.0, s1 * 1.0, c1, 0.1, s1);
      data.push(c1 * 0.28, 1.0, s1 * 0.28, c1, 0.1, s1);
      data.push(c0 * 0.28, 1.0, s0 * 0.28, c0, 0.1, s0);
      idx.push(b, b + 1, b + 2, b, b + 2, b + 3);
    }
    return { data: new Float32Array(data), idx: new Uint16Array(idx), triCount: segs * 2 };
  }

  // Layered pointy-triangle pine bough whorl: 9 folded 3D pointy bough fronds = 18 triangles
  function buildPineBoughMesh() {
    var fronds = 9;
    var data = []; // [px, py, pz, nx, ny, nz, tip]
    var idx = [];
    for (var i = 0; i < fronds; i++) {
      var ang = (i / fronds) * Math.PI * 2;
      var ca = Math.cos(ang), sa = Math.sin(ang);
      var rx = -sa, rz = ca;
      var droop = (i % 2 === 0 ? -0.22 : -0.10);
      var rOut = (i % 2 === 0 ? 1.05 : 0.88);
      var halfW = 0.42;
      var b = i * 4;
      // 0: inner crown hub (high), 1: left shoulder, 2: right shoulder, 3: sharp outer pointy tip
      var p0 = [0, 1.0, 0];
      var p1 = [ca * 0.36 + rx * halfW, 0.24, sa * 0.36 + rz * halfW];
      var p2 = [ca * 0.36 - rx * halfW, 0.24, sa * 0.36 - rz * halfW];
      var p3 = [ca * rOut, droop, sa * rOut];
      // left face normal & right face normal for faceted crispness
      var nL = [ca * 0.45 + rx * 0.55, 0.68, sa * 0.45 + rz * 0.55];
      var nR = [ca * 0.45 - rx * 0.55, 0.68, sa * 0.45 - rz * 0.55];
      var nT = [ca * 0.65, 0.76, sa * 0.65];
      data.push(p0[0], p0[1], p0[2], nT[0], nT[1], nT[2], 0.05);
      data.push(p1[0], p1[1], p1[2], nL[0], nL[1], nL[2], 0.55);
      data.push(p2[0], p2[1], p2[2], nR[0], nR[1], nR[2], 0.55);
      data.push(p3[0], p3[1], p3[2], nT[0], nT[1], nT[2], 1.00);
      idx.push(b, b + 1, b + 3, b, b + 3, b + 2);
    }
    return { data: new Float32Array(data), idx: new Uint16Array(idx), triCount: fronds * 2 };
  }

  // ==========================================================================
  // Instance Data Generators (called once at init)
  // ==========================================================================

  function generateMeadowInstances() {
    var rnd = mulberry32(2611301);
    var GRASS_N = 7600;
    var gPos = new Float32Array(GRASS_N * 4);
    var gVar = new Float32Array(GRASS_N * 4);
    for (var i = 0; i < GRASS_N; i++) {
      var u = (i + rnd()) / GRASS_N;
      var z = 0.75 + 25.5 * Math.pow(u, 1.50);
      var spread = z * 0.82 + 0.9;
      var x = 14.0 + (rnd() * 2 - 1) * spread;
      var h = 0.26 + 0.36 * Math.pow(rnd(), 0.75);
      var w = 0.025 + 0.022 * rnd();
      gPos[i * 4 + 0] = x;
      gPos[i * 4 + 1] = z;
      gPos[i * 4 + 2] = h;
      gPos[i * 4 + 3] = w;
      gVar[i * 4 + 0] = rnd() * Math.PI * 2;       // yaw
      gVar[i * 4 + 1] = 0.08 + 0.32 * rnd();       // lean
      gVar[i * 4 + 2] = rnd();                     // hue seed
      gVar[i * 4 + 3] = rnd();                     // flutter phase
    }

    var FLOWER_N = 240;
    var fPos = new Float32Array(FLOWER_N * 4);
    var fVar = new Float32Array(FLOWER_N * 4);
    for (var j = 0; j < FLOWER_N; j++) {
      var zf = 1.4 + 15.0 * Math.pow(rnd(), 1.35);
      var xf = 14.0 + (rnd() * 2 - 1) * (zf * 0.72 + 0.5);
      fPos[j * 4 + 0] = xf;
      fPos[j * 4 + 1] = zf;
      fPos[j * 4 + 2] = 0.24 + 0.22 * rnd();
      fPos[j * 4 + 3] = 0.022 + 0.016 * rnd();
      fVar[j * 4 + 0] = rnd() * Math.PI * 2;
      fVar[j * 4 + 1] = rnd();
      fVar[j * 4 + 2] = rnd();
      fVar[j * 4 + 3] = 0;
    }

    var MOTE_N = 90;
    var mPos = new Float32Array(MOTE_N * 4);
    var mVar = new Float32Array(MOTE_N * 4);
    for (var k = 0; k < MOTE_N; k++) {
      var zm = 1.8 + 14.0 * rnd();
      mPos[k * 4 + 0] = 14.0 + (rnd() * 2 - 1) * (zm * 0.65);
      mPos[k * 4 + 1] = 0.3 + 2.4 * rnd();
      mPos[k * 4 + 2] = zm;
      mPos[k * 4 + 3] = 0.024 + 0.028 * rnd();
      mVar[k * 4 + 0] = rnd();
      mVar[k * 4 + 1] = 0.4 + 0.8 * rnd();
      mVar[k * 4 + 2] = 0.25 + 0.45 * rnd();
      mVar[k * 4 + 3] = rnd();
    }

    return { grassN: GRASS_N, gPos: gPos, gVar: gVar, flowerN: FLOWER_N, fPos: fPos, fVar: fVar, moteN: MOTE_N, mPos: mPos, mVar: mVar };
  }

  function generateCityInstances() {
    var rnd = mulberry32(2611302);
    var bPos = [];
    var bDims = [];
    var lPos = [];
    var lVar = [];

    function addBox(x, baseY, z, h, w, d, seed, style) {
      bPos.push(x, baseY, z, h);
      bDims.push(w, d, seed, style);
    }

    // Sweeping panoramic metropolis along a wide river/boulevard vista (|x| >= 7.8):
    // near blocks stay low/mid-rise so the dramatic stepped skyscraper skyline, crowns & spires frame the sky!
    for (var row = 0; row < 26; row++) {
      var zBase = 13.0 + row * 4.8;
      var maxCols = row < 4 ? 3 : row < 12 ? 6 : 8;
      for (var side = -1; side <= 1; side += 2) {
        for (var col = 0; col < maxCols; col++) {
          if (row < 2 && col === 0 && rnd() < 0.45) continue;
          var x = side * (8.4 + col * 4.5 + (rnd() - 0.5) * 0.8);
          var z = zBase + (rnd() - 0.5) * 1.2;
          var w = 2.5 + rnd() * 1.9;
          var d = 2.5 + rnd() * 1.9;
          // Graded skyline amphitheater: low near foreground (4..9), soaring landmark skyscrapers mid/far (12..30)
          var nearCap = Math.min(1.0, (row + 0.6) / 4.2);
          var midPeak = Math.exp(-Math.pow((row - 7.5) / 6.0, 2));
          var colPeak = Math.exp(-Math.pow((col - 1.1) / 3.0, 2));
          var h = (3.8 + rnd() * 6.5 + (midPeak * 15.0 + colPeak * 9.0) * (0.40 + 0.78 * rnd())) * (0.45 + 0.55 * nearCap);
          if (row <= 1) h = Math.min(h, 8.2);
          var seed = rnd();
          var style = h > 15.5 ? 2.2 : rnd() < 0.58 ? 0.4 : 1.4;
          addBox(x, 0.0, z, h, w, d, seed, style);

          // Stepped architectural setback + rooftop crown spire + blinking aviation beacon
          if (h > 11.5 && rnd() < 0.75) {
            var sh = 1.6 + rnd() * 3.8;
            var sw = w * (0.55 + rnd() * 0.18);
            var sd = d * (0.55 + rnd() * 0.18);
            addBox(x, h, z, sh, sw, sd, seed + 0.17, style);
            var topY = h + sh;
            if (topY > 14.5 && rnd() < 0.72) {
              var spireH = 2.4 + rnd() * 4.8;
              addBox(x, topY, z, spireH, 0.16, 0.16, seed, 3.0);
              lPos.push(x, topY + spireH + 0.14, z, 0.28);
              lVar.push(0.0, 0.0, rnd(), rnd());
            } else if (topY > 13.0 && rnd() < 0.40) {
              lPos.push(x + sw * 0.42, topY + 0.18, z - sd * 0.42, 0.20);
              lVar.push(0.0, 0.0, rnd(), rnd());
            }
          }
        }
      }
    }

    // Iconic distant skyline across the central river horizon (z = 78..138) so the center vista has majestic landmark towers
    for (var k = 0; k < 28; k++) {
      var xd = (k - 13.5) * 3.8 + (rnd() - 0.5) * 1.4;
      var zd = 82.0 + rnd() * 46.0;
      var centerPeak = Math.exp(-Math.pow(xd / 16.0, 2));
      var hd = 9.0 + rnd() * 14.0 + centerPeak * (10.0 + rnd() * 14.0);
      var wd = 2.8 + rnd() * 2.2;
      var sd2 = rnd();
      var st2 = hd > 20.0 ? 2.2 : rnd() < 0.5 ? 0.5 : 1.4;
      addBox(xd, 0.0, zd, hd, wd, wd, sd2, st2);
      if (hd > 18.0 && rnd() < 0.65) {
        var spH = 3.0 + rnd() * 6.0;
        addBox(xd, hd, zd, spH, 0.20, 0.20, sd2, 3.0);
        lPos.push(xd, hd + spH + 0.16, zd, 0.32);
        lVar.push(0.0, 0.0, rnd(), rnd());
      }
    }

    // Moving avenue traffic light streaks along riverside avenues (headlights oncoming + taillights receding)
    var lanes = [-6.2, -5.8, 5.8, 6.2, -10.6, 10.6];
    for (var t = 0; t < 180; t++) {
      var laneIdx = t % lanes.length;
      var lx = lanes[laneIdx] + (rnd() - 0.5) * 0.14;
      var isHead = (laneIdx % 2 === 0);
      lPos.push(lx, 0.28, 10.0, 0.18 + rnd() * 0.08);
      lVar.push(isHead ? 1.0 : 2.0, 6.0 + rnd() * 7.0, rnd(), 105.0);
    }

    return {
      bldgN: bPos.length / 4,
      bPos: new Float32Array(bPos),
      bDims: new Float32Array(bDims),
      lightN: lPos.length / 4,
      lPos: new Float32Array(lPos),
      lVar: new Float32Array(lVar)
    };
  }

  function generateForestInstances() {
    var rnd = mulberry32(2611304);
    var tPos = [];
    var tVar = [];
    var bPos = [];
    var bVar = [];

    function addTree(x, z, h, trunkR, tiers) {
      var seed = rnd();
      var phase = rnd();
      tPos.push(x, z, h * 0.88, trunkR);
      tVar.push((rnd() - 0.5) * 0.18, (rnd() - 0.5) * 0.18, seed, phase);
      for (var i = 0; i < tiers; i++) {
        var frac = i / Math.max(1, tiers - 1); // 0 bottom, 1 crown apex
        var yOff = h * (0.20 + frac * 0.72);
        var rad = h * (0.29 * (1.0 - frac * 0.72)) * (0.88 + 0.24 * rnd());
        var tierH = h * (0.26 * (1.0 - frac * 0.42));
        bPos.push(x, z, yOff, rad);
        bVar.push(tierH, rnd() * Math.PI * 2, frac, seed);
      }
    }

    // 1. Near framing pine giants flanking the central glade (keep |x| > 2.2 so vista stays open)
    for (var i = 0; i < 24; i++) {
      var side = (i % 2 === 0) ? -1 : 1;
      var z = 3.6 + (i / 24) * 11.5 + rnd() * 0.9;
      var x = side * (2.3 + Math.pow(rnd(), 0.7) * 6.5);
      var h = 5.4 + rnd() * 4.4;
      addTree(x, z, h, 0.15 + rnd() * 0.09, 6);
    }

    // 2. Mid-ground layered woodland grove (z = 13..38)
    for (var j = 0; j < 76; j++) {
      var zm = 13.0 + Math.pow(rnd(), 0.95) * 26.0;
      var spread = zm * 0.65 + 4.0;
      var xm = (rnd() * 2 - 1) * spread;
      // keep a winding narrow glade opening right down the center for visual depth
      if (Math.abs(xm - Math.sin(zm * 0.14) * 1.4) < 1.35 && zm < 26.0) {
        xm += (xm >= 0 ? 1.9 : -1.9);
      }
      var hm = 4.6 + rnd() * 4.8;
      addTree(xm, zm, hm, 0.13 + rnd() * 0.08, 6);
    }

    // 3. Distant misty treeline ridges (z = 38..68)
    for (var k = 0; k < 76; k++) {
      var zd = 38.0 + rnd() * 30.0;
      var xd = (rnd() * 2 - 1) * (zd * 0.68 + 6.0);
      var hd = 5.5 + rnd() * 6.0;
      addTree(xd, zd, hd, 0.16 + rnd() * 0.08, 5);
    }

    // Forest-floor fern blades & grass tufts anchored on forestH
    var FERN_N = 3200;
    var fPos = new Float32Array(FERN_N * 4);
    var fVar = new Float32Array(FERN_N * 4);
    for (var f = 0; f < FERN_N; f++) {
      var zf = 0.95 + 19.5 * Math.pow(rnd(), 1.45);
      var xf = (rnd() * 2 - 1) * (zf * 0.72 + 1.0);
      fPos[f * 4 + 0] = xf;
      fPos[f * 4 + 1] = zf;
      fPos[f * 4 + 2] = 0.24 + 0.34 * rnd();
      fPos[f * 4 + 3] = 0.026 + 0.024 * rnd();
      fVar[f * 4 + 0] = rnd() * Math.PI * 2;
      fVar[f * 4 + 1] = 0.26 + 0.48 * rnd();
      fVar[f * 4 + 2] = rnd();
      fVar[f * 4 + 3] = rnd();
    }

    // Drifting woodland dust motes / nocturnal fireflies
    var MOTE_N = 80;
    var mPos = new Float32Array(MOTE_N * 4);
    var mVar = new Float32Array(MOTE_N * 4);
    for (var m = 0; m < MOTE_N; m++) {
      var zm2 = 2.6 + 18.0 * rnd();
      mPos[m * 4 + 0] = (rnd() * 2 - 1) * (zm2 * 0.45 + 0.8);
      mPos[m * 4 + 1] = 0.45 + 4.0 * rnd();
      mPos[m * 4 + 2] = zm2;
      mPos[m * 4 + 3] = 0.022 + 0.024 * rnd();
      mVar[m * 4 + 0] = rnd();
      mVar[m * 4 + 1] = 0.35 + 0.75 * rnd();
      mVar[m * 4 + 2] = 0.30 + 0.50 * rnd();
      mVar[m * 4 + 3] = rnd();
    }

    return {
      trunkN: tPos.length / 4, tPos: new Float32Array(tPos), tVar: new Float32Array(tVar),
      boughN: bPos.length / 4, bPos: new Float32Array(bPos), bVar: new Float32Array(bVar),
      fernN: FERN_N, fPos: fPos, fVar: fVar,
      moteN: MOTE_N, mPos: mPos, mVar: mVar
    };
  }

  function generateEarthOrbitInstances() {
    var rnd = mulberry32(2611305);
    var N = 140;
    var pos = new Float32Array(N * 4);
    var v = new Float32Array(N * 4);
    for (var i = 0; i < N; i++) {
      var z = 18.0 + rnd() * 60.0;
      pos[i * 4 + 0] = (rnd() * 2 - 1) * (z * 0.65);
      pos[i * 4 + 1] = 1.2 + rnd() * (z * 0.48);
      pos[i * 4 + 2] = z;
      pos[i * 4 + 3] = 0.06 + rnd() * 0.14;
      v[i * 4 + 0] = rnd();
      v[i * 4 + 1] = 0.15 + rnd() * 0.35;
      v[i * 4 + 2] = rnd();
      v[i * 4 + 3] = 0;
    }
    return { count: N, pos: pos, v: v };
  }

  // ==========================================================================
  // WebGL2 Program / VAO Helper
  // ==========================================================================
  var STD_UNIFORMS = [
    "uRes", "uDpr", "uTime", "uWin", "uSunDir", "uMoonDir", "uSunCol", "uMoonCol",
    "uKeyDir", "uKeyCol", "uZen", "uHor", "uGlow", "uAmb", "uMisc",
    "uCamPos", "uTilt", "uZFar"
  ];

  function compileShader(gl, type, src, label) {
    var sh = gl.createShader(type);
    gl.shaderSource(sh, src);
    gl.compileShader(sh);
    if (!gl.getShaderParameter(sh, gl.COMPILE_STATUS)) {
      var log = gl.getShaderInfoLog(sh) || "compile failed";
      gl.deleteShader(sh);
      throw new Error("[" + label + "] " + log);
    }
    return sh;
  }

  function makeProgram(gl, vsSrc, fsSrc, label) {
    var vs = compileShader(gl, gl.VERTEX_SHADER, vsSrc, label + ".vert");
    var fs = compileShader(gl, gl.FRAGMENT_SHADER, fsSrc, label + ".frag");
    var pr = gl.createProgram();
    gl.attachShader(pr, vs);
    gl.attachShader(pr, fs);
    gl.linkProgram(pr);
    gl.deleteShader(vs);
    gl.deleteShader(fs);
    if (!gl.getProgramParameter(pr, gl.LINK_STATUS)) {
      var log = gl.getProgramInfoLog(pr) || "link failed";
      gl.deleteProgram(pr);
      throw new Error("[" + label + "] " + log);
    }
    var u = {};
    for (var i = 0; i < STD_UNIFORMS.length; i++) {
      var n = STD_UNIFORMS[i];
      u[n] = gl.getUniformLocation(pr, n);
    }
    return { p: pr, u: u };
  }

  function uploadStdUniforms(gl, u, ctx) {
    var tp = ctx.tp;
    if (u.uRes) gl.uniform2f(u.uRes, ctx.w, ctx.h);
    if (u.uDpr) gl.uniform1f(u.uDpr, ctx.dpr);
    if (u.uTime) gl.uniform1f(u.uTime, ctx.time);
    if (u.uWin) gl.uniform4f(u.uWin, ctx.win[0], ctx.win[1], ctx.win[2], ctx.win[3]);
    if (u.uSunDir) gl.uniform3fv(u.uSunDir, tp.sunDir);
    if (u.uMoonDir) gl.uniform3fv(u.uMoonDir, tp.moonDir);
    if (u.uSunCol) gl.uniform3fv(u.uSunCol, tp.sunCol);
    if (u.uMoonCol) gl.uniform3fv(u.uMoonCol, tp.moonCol);
    if (u.uKeyDir) gl.uniform3fv(u.uKeyDir, tp.keyDir);
    if (u.uKeyCol) gl.uniform3fv(u.uKeyCol, tp.keyCol);
    if (u.uZen) gl.uniform3fv(u.uZen, tp.zen);
    if (u.uHor) gl.uniform3fv(u.uHor, tp.hor);
    if (u.uGlow) gl.uniform3fv(u.uGlow, tp.glow);
    if (u.uAmb) gl.uniform3fv(u.uAmb, tp.amb);
    if (u.uMisc) gl.uniform4f(u.uMisc, tp.stars, tp.night, ctx.timeOfDay, tp.mist);
  }

  function makeStaticBuf(gl, target, arr) {
    var b = gl.createBuffer();
    gl.bindBuffer(target, b);
    gl.bufferData(target, arr, gl.STATIC_DRAW);
    return b;
  }

  // ==========================================================================
  // Renderer Factory
  // ==========================================================================
  function create(gl) {
    // Fullscreen triangle VAO
    var fsVao = gl.createVertexArray();
    gl.bindVertexArray(fsVao);
    makeStaticBuf(gl, gl.ARRAY_BUFFER, new Float32Array([-1, -1, 3, -1, -1, 3]));
    gl.enableVertexAttribArray(0);
    gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 0, 0);
    gl.bindVertexArray(null);

    // Shared billboard quad buffer (-1..1, 2 triangles = 6 verts)
    var quadBuf = makeStaticBuf(gl, gl.ARRAY_BUFFER, new Float32Array([-1, -1, 1, -1, 1, 1, -1, -1, 1, 1, -1, 1]));

    // ---------- Build Meadow ----------
    var progMeadowBase = makeProgram(gl, FS_QUAD_VERT, MEADOW_BASE_FRAG, "meadow.base");
    var progMeadowGrass = makeProgram(gl, MEADOW_GRASS_VERT, MEADOW_GRASS_FRAG, "meadow.grass");
    var progMeadowFlower = makeProgram(gl, MEADOW_FLOWER_VERT, MEADOW_FLOWER_FRAG, "meadow.flower");
    var progMote = makeProgram(gl, MOTE_VERT, MOTE_FRAG, "shared.mote");

    var mData = generateMeadowInstances();
    var bladeMesh = buildGrassBladeMesh();
    var meadowGrassVao = gl.createVertexArray();
    gl.bindVertexArray(meadowGrassVao);
    makeStaticBuf(gl, gl.ARRAY_BUFFER, bladeMesh.verts);
    gl.enableVertexAttribArray(0);
    gl.vertexAttribPointer(0, 3, gl.FLOAT, false, 0, 0);
    makeStaticBuf(gl, gl.ELEMENT_ARRAY_BUFFER, bladeMesh.idx);
    makeStaticBuf(gl, gl.ARRAY_BUFFER, mData.gPos);
    gl.enableVertexAttribArray(1);
    gl.vertexAttribPointer(1, 4, gl.FLOAT, false, 0, 0);
    gl.vertexAttribDivisor(1, 1);
    makeStaticBuf(gl, gl.ARRAY_BUFFER, mData.gVar);
    gl.enableVertexAttribArray(2);
    gl.vertexAttribPointer(2, 4, gl.FLOAT, false, 0, 0);
    gl.vertexAttribDivisor(2, 1);
    gl.bindVertexArray(null);

    var flowerMesh = buildFlowerMesh();
    var meadowFlowerVao = gl.createVertexArray();
    gl.bindVertexArray(meadowFlowerVao);
    makeStaticBuf(gl, gl.ARRAY_BUFFER, flowerMesh.verts);
    gl.enableVertexAttribArray(0);
    gl.vertexAttribPointer(0, 3, gl.FLOAT, false, 0, 0);
    makeStaticBuf(gl, gl.ELEMENT_ARRAY_BUFFER, flowerMesh.idx);
    makeStaticBuf(gl, gl.ARRAY_BUFFER, mData.fPos);
    gl.enableVertexAttribArray(1);
    gl.vertexAttribPointer(1, 4, gl.FLOAT, false, 0, 0);
    gl.vertexAttribDivisor(1, 1);
    makeStaticBuf(gl, gl.ARRAY_BUFFER, mData.fVar);
    gl.enableVertexAttribArray(2);
    gl.vertexAttribPointer(2, 4, gl.FLOAT, false, 0, 0);
    gl.vertexAttribDivisor(2, 1);
    gl.bindVertexArray(null);

    var meadowMoteVao = gl.createVertexArray();
    gl.bindVertexArray(meadowMoteVao);
    gl.bindBuffer(gl.ARRAY_BUFFER, quadBuf);
    gl.enableVertexAttribArray(0);
    gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 0, 0);
    makeStaticBuf(gl, gl.ARRAY_BUFFER, mData.mPos);
    gl.enableVertexAttribArray(1);
    gl.vertexAttribPointer(1, 4, gl.FLOAT, false, 0, 0);
    gl.vertexAttribDivisor(1, 1);
    makeStaticBuf(gl, gl.ARRAY_BUFFER, mData.mVar);
    gl.enableVertexAttribArray(2);
    gl.vertexAttribPointer(2, 4, gl.FLOAT, false, 0, 0);
    gl.vertexAttribDivisor(2, 1);
    gl.bindVertexArray(null);

    // ---------- Build City ----------
    var progCityBase = makeProgram(gl, FS_QUAD_VERT, CITY_BASE_FRAG, "city.base");
    var progCityBldg = makeProgram(gl, CITY_BLDG_VERT, CITY_BLDG_FRAG, "city.bldg");
    var progCityLight = makeProgram(gl, CITY_LIGHT_VERT, CITY_LIGHT_FRAG, "city.light");

    var cData = generateCityInstances();
    var boxMesh = buildBoxMesh();
    var cityBldgVao = gl.createVertexArray();
    gl.bindVertexArray(cityBldgVao);
    makeStaticBuf(gl, gl.ARRAY_BUFFER, boxMesh.data);
    gl.enableVertexAttribArray(0);
    gl.vertexAttribPointer(0, 3, gl.FLOAT, false, 24, 0);
    gl.enableVertexAttribArray(1);
    gl.vertexAttribPointer(1, 3, gl.FLOAT, false, 24, 12);
    makeStaticBuf(gl, gl.ELEMENT_ARRAY_BUFFER, boxMesh.idx);
    makeStaticBuf(gl, gl.ARRAY_BUFFER, cData.bPos);
    gl.enableVertexAttribArray(2);
    gl.vertexAttribPointer(2, 4, gl.FLOAT, false, 0, 0);
    gl.vertexAttribDivisor(2, 1);
    makeStaticBuf(gl, gl.ARRAY_BUFFER, cData.bDims);
    gl.enableVertexAttribArray(3);
    gl.vertexAttribPointer(3, 4, gl.FLOAT, false, 0, 0);
    gl.vertexAttribDivisor(3, 1);
    gl.bindVertexArray(null);

    var cityLightVao = gl.createVertexArray();
    gl.bindVertexArray(cityLightVao);
    gl.bindBuffer(gl.ARRAY_BUFFER, quadBuf);
    gl.enableVertexAttribArray(0);
    gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 0, 0);
    makeStaticBuf(gl, gl.ARRAY_BUFFER, cData.lPos);
    gl.enableVertexAttribArray(1);
    gl.vertexAttribPointer(1, 4, gl.FLOAT, false, 0, 0);
    gl.vertexAttribDivisor(1, 1);
    makeStaticBuf(gl, gl.ARRAY_BUFFER, cData.lVar);
    gl.enableVertexAttribArray(2);
    gl.vertexAttribPointer(2, 4, gl.FLOAT, false, 0, 0);
    gl.vertexAttribDivisor(2, 1);
    gl.bindVertexArray(null);

    // ---------- Build Forest ----------
    var progForestBase = makeProgram(gl, FS_QUAD_VERT, FOREST_BASE_FRAG, "forest.base");
    var progForestTrunk = makeProgram(gl, FOREST_TRUNK_VERT, FOREST_TRUNK_FRAG, "forest.trunk");
    var progForestBough = makeProgram(gl, FOREST_BOUGH_VERT, FOREST_BOUGH_FRAG, "forest.bough");
    var progForestFern = makeProgram(gl, FOREST_FERN_VERT, FOREST_FERN_FRAG, "forest.fern");

    var fData = generateForestInstances();
    var trunkMesh = buildTrunkMesh();
    var forestTrunkVao = gl.createVertexArray();
    gl.bindVertexArray(forestTrunkVao);
    makeStaticBuf(gl, gl.ARRAY_BUFFER, trunkMesh.data);
    gl.enableVertexAttribArray(0);
    gl.vertexAttribPointer(0, 3, gl.FLOAT, false, 24, 0);
    gl.enableVertexAttribArray(1);
    gl.vertexAttribPointer(1, 3, gl.FLOAT, false, 24, 12);
    makeStaticBuf(gl, gl.ELEMENT_ARRAY_BUFFER, trunkMesh.idx);
    makeStaticBuf(gl, gl.ARRAY_BUFFER, fData.tPos);
    gl.enableVertexAttribArray(2);
    gl.vertexAttribPointer(2, 4, gl.FLOAT, false, 0, 0);
    gl.vertexAttribDivisor(2, 1);
    makeStaticBuf(gl, gl.ARRAY_BUFFER, fData.tVar);
    gl.enableVertexAttribArray(3);
    gl.vertexAttribPointer(3, 4, gl.FLOAT, false, 0, 0);
    gl.vertexAttribDivisor(3, 1);
    gl.bindVertexArray(null);

    var boughMesh = buildPineBoughMesh();
    var forestBoughVao = gl.createVertexArray();
    gl.bindVertexArray(forestBoughVao);
    makeStaticBuf(gl, gl.ARRAY_BUFFER, boughMesh.data);
    gl.enableVertexAttribArray(0);
    gl.vertexAttribPointer(0, 3, gl.FLOAT, false, 28, 0);
    gl.enableVertexAttribArray(1);
    gl.vertexAttribPointer(1, 3, gl.FLOAT, false, 28, 12);
    gl.enableVertexAttribArray(2);
    gl.vertexAttribPointer(2, 1, gl.FLOAT, false, 28, 24);
    makeStaticBuf(gl, gl.ELEMENT_ARRAY_BUFFER, boughMesh.idx);
    makeStaticBuf(gl, gl.ARRAY_BUFFER, fData.bPos);
    gl.enableVertexAttribArray(3);
    gl.vertexAttribPointer(3, 4, gl.FLOAT, false, 0, 0);
    gl.vertexAttribDivisor(3, 1);
    makeStaticBuf(gl, gl.ARRAY_BUFFER, fData.bVar);
    gl.enableVertexAttribArray(4);
    gl.vertexAttribPointer(4, 4, gl.FLOAT, false, 0, 0);
    gl.vertexAttribDivisor(4, 1);
    gl.bindVertexArray(null);

    var forestFernVao = gl.createVertexArray();
    gl.bindVertexArray(forestFernVao);
    makeStaticBuf(gl, gl.ARRAY_BUFFER, bladeMesh.verts);
    gl.enableVertexAttribArray(0);
    gl.vertexAttribPointer(0, 3, gl.FLOAT, false, 0, 0);
    makeStaticBuf(gl, gl.ELEMENT_ARRAY_BUFFER, bladeMesh.idx);
    makeStaticBuf(gl, gl.ARRAY_BUFFER, fData.fPos);
    gl.enableVertexAttribArray(1);
    gl.vertexAttribPointer(1, 4, gl.FLOAT, false, 0, 0);
    gl.vertexAttribDivisor(1, 1);
    makeStaticBuf(gl, gl.ARRAY_BUFFER, fData.fVar);
    gl.enableVertexAttribArray(2);
    gl.vertexAttribPointer(2, 4, gl.FLOAT, false, 0, 0);
    gl.vertexAttribDivisor(2, 1);
    gl.bindVertexArray(null);

    var forestMoteVao = gl.createVertexArray();
    gl.bindVertexArray(forestMoteVao);
    gl.bindBuffer(gl.ARRAY_BUFFER, quadBuf);
    gl.enableVertexAttribArray(0);
    gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 0, 0);
    makeStaticBuf(gl, gl.ARRAY_BUFFER, fData.mPos);
    gl.enableVertexAttribArray(1);
    gl.vertexAttribPointer(1, 4, gl.FLOAT, false, 0, 0);
    gl.vertexAttribDivisor(1, 1);
    makeStaticBuf(gl, gl.ARRAY_BUFFER, fData.mVar);
    gl.enableVertexAttribArray(2);
    gl.vertexAttribPointer(2, 4, gl.FLOAT, false, 0, 0);
    gl.vertexAttribDivisor(2, 1);
    gl.bindVertexArray(null);

    // ---------- Build Earth ----------
    var progEarth = makeProgram(gl, FS_QUAD_VERT, EARTH_FRAG, "earth.planet");
    var progEarthOrbit = makeProgram(gl, EARTH_ORBIT_VERT, EARTH_ORBIT_FRAG, "earth.orbit");

    var eData = generateEarthOrbitInstances();
    var earthOrbitVao = gl.createVertexArray();
    gl.bindVertexArray(earthOrbitVao);
    gl.bindBuffer(gl.ARRAY_BUFFER, quadBuf);
    gl.enableVertexAttribArray(0);
    gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 0, 0);
    makeStaticBuf(gl, gl.ARRAY_BUFFER, eData.pos);
    gl.enableVertexAttribArray(1);
    gl.vertexAttribPointer(1, 4, gl.FLOAT, false, 0, 0);
    gl.vertexAttribDivisor(1, 1);
    makeStaticBuf(gl, gl.ARRAY_BUFFER, eData.v);
    gl.enableVertexAttribArray(2);
    gl.vertexAttribPointer(2, 4, gl.FLOAT, false, 0, 0);
    gl.vertexAttribDivisor(2, 1);
    gl.bindVertexArray(null);

    // Clean state restoration helper
    function resetGLState() {
      gl.bindVertexArray(null);
      gl.disable(gl.DEPTH_TEST);
      gl.depthMask(true);
      gl.disable(gl.BLEND);
      gl.disable(gl.CULL_FACE);
    }

    // JS-side height approximation matching meadowCam/forestCam for mote billboard origin
    function hash21Js(x, y) {
      var px = (x * 234.34) % 1; if (px < 0) px += 1;
      var py = (y * 435.345) % 1; if (py < 0) py += 1;
      var d = px * (px + 34.23) + py * (py + 34.23);
      px += d; py += d;
      var r = (px * py) % 1;
      return r < 0 ? r + 1 : r;
    }
    function vnJs(x, y) {
      var ix = Math.floor(x), iy = Math.floor(y);
      var fx = x - ix, fy = y - iy;
      var ux = fx * fx * (3 - 2 * fx), uy = fy * fy * (3 - 2 * fy);
      var a = hash21Js(ix, iy), b = hash21Js(ix + 1, iy);
      var c = hash21Js(ix, iy + 1), d = hash21Js(ix + 1, iy + 1);
      return (a + (b - a) * ux) + ((c + (d - c) * ux) - (a + (b - a) * ux)) * uy;
    }
    var MEADOW_H0 = 1.28 * vnJs(14 * 0.085, 0) + 0.52 * vnJs(14 * 0.21 + 3, 3) + 0.14 * vnJs(14 * 0.52 + 7, 7) - 0.98;
    var FOREST_H0 = 1.45 * vnJs(2.3, 2.3) + 0.55 * vnJs(5.1, 5.1) + 0.15 * vnJs(1.2, 1.2) - 1.05;

    var STATS = {
      1: { draws: 4, instances: mData.grassN + mData.flowerN + mData.moteN, triangles: mData.grassN * bladeMesh.triCount + mData.flowerN * flowerMesh.triCount + mData.moteN * 2 },
      2: { draws: 3, instances: cData.bldgN + cData.lightN, triangles: cData.bldgN * boxMesh.triCount + cData.lightN * 2 },
      4: { draws: 5, instances: fData.trunkN + fData.boughN + fData.fernN + fData.moteN, triangles: fData.trunkN * trunkMesh.triCount + fData.boughN * boughMesh.triCount + fData.fernN * bladeMesh.triCount + fData.moteN * 2 },
      5: { draws: 2, instances: eData.count, triangles: eData.count * 2 }
    };

    function render(preset, ctx) {
      gl.enable(gl.DEPTH_TEST);
      gl.depthMask(true);
      gl.depthFunc(gl.ALWAYS);
      gl.clearDepth(1.0);
      gl.clear(gl.DEPTH_BUFFER_BIT);
      gl.disable(gl.BLEND);
      gl.disable(gl.CULL_FACE);

      var elev = ctx.win[3];

      if (preset === 1) {
        // 1. Sky + Analytic Rolling Hills Base (writes exact gl_FragDepth)
        gl.useProgram(progMeadowBase.p);
        uploadStdUniforms(gl, progMeadowBase.u, ctx);
        gl.bindVertexArray(fsVao);
        gl.drawArrays(gl.TRIANGLES, 0, 3);

        // 2. Instanced 3D Pointy-Triangle Grass Blades
        gl.depthFunc(gl.LEQUAL);
        gl.useProgram(progMeadowGrass.p);
        uploadStdUniforms(gl, progMeadowGrass.u, ctx);
        gl.bindVertexArray(meadowGrassVao);
        gl.drawElementsInstanced(gl.TRIANGLES, bladeMesh.idx.length, gl.UNSIGNED_SHORT, 0, mData.grassN);

        // 3. Instanced 3D Wildflowers
        gl.useProgram(progMeadowFlower.p);
        uploadStdUniforms(gl, progMeadowFlower.u, ctx);
        gl.bindVertexArray(meadowFlowerVao);
        gl.drawElementsInstanced(gl.TRIANGLES, flowerMesh.idx.length, gl.UNSIGNED_SHORT, 0, mData.flowerN);

        // 4. Additive Floating Pollen / Night Fireflies
        gl.depthMask(false);
        gl.enable(gl.BLEND);
        gl.blendFunc(gl.ONE, gl.ONE);
        gl.useProgram(progMote.p);
        uploadStdUniforms(gl, progMote.u, ctx);
        gl.uniform3f(progMote.u.uCamPos, 14.0, MEADOW_H0 + 0.82 + (3.35 - 0.82) * elev, 0.0);
        gl.uniform1f(progMote.u.uTilt, 0.02 + 0.14 * elev);
        gl.uniform1f(progMote.u.uZFar, 90.0);
        gl.bindVertexArray(meadowMoteVao);
        gl.drawArraysInstanced(gl.TRIANGLES, 0, 6, mData.moteN);
      } else if (preset === 2) {
        // 1. Sky + Reflective Boulevard/River Floor
        gl.useProgram(progCityBase.p);
        uploadStdUniforms(gl, progCityBase.u, ctx);
        gl.bindVertexArray(fsVao);
        gl.drawArrays(gl.TRIANGLES, 0, 3);

        // 2. Instanced 3D Polygonal Skyscrapers, Setbacks & Rooftop Spires
        gl.depthFunc(gl.LEQUAL);
        gl.enable(gl.CULL_FACE);
        gl.cullFace(gl.BACK);
        gl.useProgram(progCityBldg.p);
        uploadStdUniforms(gl, progCityBldg.u, ctx);
        gl.bindVertexArray(cityBldgVao);
        gl.drawElementsInstanced(gl.TRIANGLES, boxMesh.idx.length, gl.UNSIGNED_SHORT, 0, cData.bldgN);

        // 3. Additive Rooftop Aviation Beacons + Moving Traffic Streaks
        gl.disable(gl.CULL_FACE);
        gl.depthMask(false);
        gl.enable(gl.BLEND);
        gl.blendFunc(gl.ONE, gl.ONE);
        gl.useProgram(progCityLight.p);
        uploadStdUniforms(gl, progCityLight.u, ctx);
        gl.bindVertexArray(cityLightVao);
        gl.drawArraysInstanced(gl.TRIANGLES, 0, 6, cData.lightN);
      } else if (preset === 4) {
        // 1. Sky + God-Rays + Mossy Forest Floor
        gl.useProgram(progForestBase.p);
        uploadStdUniforms(gl, progForestBase.u, ctx);
        gl.bindVertexArray(fsVao);
        gl.drawArrays(gl.TRIANGLES, 0, 3);

        // 2. Instanced Tapered 3D Trunks
        gl.depthFunc(gl.LEQUAL);
        gl.useProgram(progForestTrunk.p);
        uploadStdUniforms(gl, progForestTrunk.u, ctx);
        gl.bindVertexArray(forestTrunkVao);
        gl.drawElementsInstanced(gl.TRIANGLES, trunkMesh.idx.length, gl.UNSIGNED_SHORT, 0, fData.trunkN);

        // 3. Instanced Pointy-Triangle Conifer Bough Tiers
        gl.useProgram(progForestBough.p);
        uploadStdUniforms(gl, progForestBough.u, ctx);
        gl.bindVertexArray(forestBoughVao);
        gl.drawElementsInstanced(gl.TRIANGLES, boughMesh.idx.length, gl.UNSIGNED_SHORT, 0, fData.boughN);

        // 4. Instanced Forest-Floor Fern & Grass Tufts
        gl.useProgram(progForestFern.p);
        uploadStdUniforms(gl, progForestFern.u, ctx);
        gl.bindVertexArray(forestFernVao);
        gl.drawElementsInstanced(gl.TRIANGLES, bladeMesh.idx.length, gl.UNSIGNED_SHORT, 0, fData.fernN);

        // 5. Additive Sunlit Dust / Night Fireflies
        gl.depthMask(false);
        gl.enable(gl.BLEND);
        gl.blendFunc(gl.ONE, gl.ONE);
        gl.useProgram(progMote.p);
        uploadStdUniforms(gl, progMote.u, ctx);
        gl.uniform3f(progMote.u.uCamPos, 0.0, FOREST_H0 + 1.20 + (5.80 - 1.20) * elev, 0.0);
        gl.uniform1f(progMote.u.uTilt, 0.02 + 0.20 * elev);
        gl.uniform1f(progMote.u.uZFar, 95.0);
        gl.bindVertexArray(forestMoteVao);
        gl.drawArraysInstanced(gl.TRIANGLES, 0, 6, fData.moteN);
      } else if (preset === 5) {
        // 1. Deep Space + 3D Orbital Earth + Cloud Deck + Rayleigh/Mie Limb + Night City Lights
        gl.useProgram(progEarth.p);
        uploadStdUniforms(gl, progEarth.u, ctx);
        gl.bindVertexArray(fsVao);
        gl.drawArrays(gl.TRIANGLES, 0, 3);

        // 2. Instanced 3D Star/Orbital Sparkles (occluded cleanly behind Earth via depth buffer)
        gl.depthFunc(gl.LEQUAL);
        gl.depthMask(false);
        gl.enable(gl.BLEND);
        gl.blendFunc(gl.ONE, gl.ONE);
        gl.useProgram(progEarthOrbit.p);
        uploadStdUniforms(gl, progEarthOrbit.u, ctx);
        gl.bindVertexArray(earthOrbitVao);
        gl.drawArraysInstanced(gl.TRIANGLES, 0, 6, eData.count);
      }

      resetGLState();
      return STATS[preset] || { draws: 1, instances: 0, triangles: 1 };
    }

    function hasPreset(preset) {
      return !!STATS[preset];
    }

    function stats(preset) {
      return STATS[preset] || { draws: 1, instances: 0, triangles: 1 };
    }

    return { render: render, hasPreset: hasPreset, stats: stats };
  }

  window.CrsScenes3D = { create: create };
})();
