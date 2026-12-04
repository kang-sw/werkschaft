// Pure WebGL2 1-pass 3D terrace window renderer for the Werkschaft Pinned Gallery empty page.
// Zero external dependencies; aspect-safe full-height framing for both tall portrait
// and wide landscape viewports, pointer parallax damping, quality/FPS budgeting,
// context-loss recovery, and prefers-reduced-motion support.

(function (global) {
  "use strict";

  var VERT_SRC = [
    "#version 300 es",
    "precision highp float;",
    "void main() {",
    "  vec2 pos = vec2(",
    "    float((gl_VertexID == 1) ? 3 : -1),",
    "    float((gl_VertexID == 2) ? 3 : -1)",
    "  );",
    "  gl_Position = vec4(pos, 0.0, 1.0);",
    "}"
  ].join("\n");

  var FRAG_SRC = [
    "#version 300 es",
    "precision highp float;",
    "",
    "uniform vec2 u_resolution;",
    "uniform float u_time;",
    "uniform vec2 u_pointer;",
    "uniform int u_scene;",
    "uniform float u_mood;",
    "uniform float u_detail;",
    "uniform float u_frame;",
    "",
    "out vec4 fragColor;",
    "",
    "float hash11(float p) {",
    "  p = fract(p * 0.1031);",
    "  p *= p + 33.33;",
    "  p *= p + p;",
    "  return fract(p);",
    "}",
    "",
    "float hash21(vec2 p) {",
    "  vec3 p3 = fract(vec3(p.xyx) * 0.1031);",
    "  p3 += dot(p3, p3.yzx + 33.33);",
    "  return fract((p3.x + p3.y) * p3.z);",
    "}",
    "",
    "vec2 hash22(vec2 p) {",
    "  vec3 p3 = fract(vec3(p.xyx) * vec3(0.1031, 0.1030, 0.0973));",
    "  p3 += dot(p3, p3.yzx + 33.33);",
    "  return fract((p3.xx + p3.yz) * p3.zy);",
    "}",
    "",
    "float noise2(vec2 p) {",
    "  vec2 i = floor(p);",
    "  vec2 f = fract(p);",
    "  vec2 u = f * f * (3.0 - 2.0 * f);",
    "  float a = hash21(i);",
    "  float b = hash21(i + vec2(1.0, 0.0));",
    "  float c = hash21(i + vec2(0.0, 1.0));",
    "  float d = hash21(i + vec2(1.0, 1.0));",
    "  return mix(mix(a, b, u.x), mix(c, d, u.x), u.y);",
    "}",
    "",
    "float noise1(float x) {",
    "  float i = floor(x);",
    "  float f = fract(x);",
    "  float u = f * f * (3.0 - 2.0 * f);",
    "  return mix(hash11(i), hash11(i + 1.0), u);",
    "}",
    "",
    "float fbm(vec2 p, float detail) {",
    "  float sum = 0.0;",
    "  float amp = 0.5;",
    "  mat2 rot = mat2(0.80, -0.60, 0.60, 0.80);",
    "  for (int i = 0; i < 5; i++) {",
    "    if (i >= 3 && detail < 0.85) break;",
    "    if (i >= 4 && detail < 1.25) break;",
    "    sum += amp * noise2(p);",
    "    p = rot * p * 2.04 + vec2(11.3, 7.1);",
    "    amp *= 0.5;",
    "  }",
    "  return sum;",
    "}",
    "",
    "// ---------------- Scene 0: Rainy Night City Terrace ----------------",
    "vec3 rainDropLayer(vec2 uv, float t, float scale) {",
    "  vec2 st = uv * vec2(scale, scale * 0.28);",
    "  float colId = floor(st.x);",
    "  float colSeed = hash11(colId * 13.7 + scale);",
    "  st.y += t * (0.28 + colSeed * 0.22) + colSeed * 19.0;",
    "  vec2 id = floor(st);",
    "  vec2 f = fract(st) - 0.5;",
    "  float cellSeed = hash21(id + scale * 3.1);",
    "  if (cellSeed < 0.44) {",
    "    return vec3(0.0);",
    "  }",
    "  float xWobble = sin(st.y * 2.4 + cellSeed * 6.28) * 0.12;",
    "  float xOff = (cellSeed - 0.5) * 0.42 + xWobble;",
    "  float yOff = (hash11(cellSeed * 17.3) - 0.5) * 0.24;",
    "  float dy = f.y - yOff;",
    "  vec2 d = vec2(f.x - xOff, dy * 2.1);",
    "  float dist = length(d);",
    "  float radius = mix(0.10, 0.20, hash11(cellSeed * 41.0));",
    "  float dropMask = smoothstep(radius, radius * 0.25, dist);",
    "  float trailMask = smoothstep(radius * 0.48, 0.0, abs(f.x - xOff)) * smoothstep(0.0, 0.06, dy) * smoothstep(0.42, 0.04, dy);",
    "  vec2 normal = normalize(d + vec2(0.0001)) * dropMask;",
    "  return vec3(normal * 0.022, max(dropMask, trailMask * 0.30));",
    "}",
    "",
    "vec3 bokehPass(vec2 uv, float scale, float t, float warmBias) {",
    "  vec2 gv = uv * scale;",
    "  vec2 id = floor(gv);",
    "  vec2 f = fract(gv);",
    "  vec3 acc = vec3(0.0);",
    "  for (int dy = -1; dy <= 1; dy++) {",
    "    for (int dx = -1; dx <= 1; dx++) {",
    "      vec2 cell = id + vec2(float(dx), float(dy));",
    "      vec2 rnd = hash22(cell + scale * 1.7);",
    "      if (rnd.x < 0.56) continue;",
    "      vec2 center = vec2(float(dx), float(dy)) + 0.22 + 0.56 * rnd;",
    "      float pulse = 0.86 + 0.14 * sin(t * (0.7 + rnd.y) + rnd.x * 6.28);",
    "      float d = length(f - center);",
    "      float r = mix(0.16, 0.40, rnd.y);",
    "      float orb = smoothstep(r, r * 0.20, d);",
    "      float rim = smoothstep(r, r * 0.78, d) * smoothstep(r * 0.45, r * 0.82, d);",
    "      float huePick = hash21(cell * 3.7);",
    "      vec3 warmCol = mix(vec3(0.98, 0.70, 0.38), vec3(0.90, 0.52, 0.44), huePick);",
    "      vec3 coolCol = mix(vec3(0.46, 0.68, 0.98), vec3(0.58, 0.82, 0.92), huePick);",
    "      vec3 col = mix(coolCol, warmCol, step(0.30 - warmBias * 0.14, huePick));",
    "      acc += col * (orb * 0.72 + rim * 0.28) * pulse;",
    "    }",
    "  }",
    "  return acc;",
    "}",
    "",
    "vec2 towerSample(vec2 uv, float cols, float baseY, float ampH, float seed) {",
    "  float cid = floor(uv.x * cols);",
    "  float rnd = hash11(cid * 7.13 + seed);",
    "  float rnd2 = hash11(cid * 19.7 + seed * 1.7);",
    "  float h = baseY + rnd * ampH + step(0.68, rnd2) * (ampH * 0.42);",
    "  float inBody = smoothstep(h + 0.004, h - 0.004, uv.y);",
    "  float localX = fract(uv.x * cols);",
    "  float gap = step(0.08, localX) * step(localX, 0.92);",
    "  float mask = inBody * gap;",
    "  float beacon = 0.0;",
    "  if (rnd2 > 0.74) {",
    "    float spireX = abs(localX - 0.5);",
    "    float spire = step(spireX, 0.03) * step(h, uv.y) * step(uv.y, h + 0.045);",
    "    float tip = smoothstep(0.016, 0.0, length(vec2((localX - 0.5) / cols, uv.y - (h + 0.045))));",
    "    beacon = spire * 0.4 + tip;",
    "  }",
    "  return vec2(mask, beacon);",
    "}",
    "",
    "vec3 renderRainyNight(vec2 p, vec2 uv, vec2 look, float t, float mood, float detail) {",
    "  vec2 glassUv = p - look * 0.016;",
    "  vec3 dropA = rainDropLayer(glassUv, t, 8.0);",
    "  vec3 dropB = rainDropLayer(glassUv + vec2(0.37, 0.11), t * 0.72, 13.5);",
    "  vec3 dropC = vec3(0.0);",
    "  if (detail > 1.25) {",
    "    dropC = rainDropLayer(glassUv + vec2(0.71, 0.29), t * 1.12, 20.0) * 0.65;",
    "  }",
    "  vec2 refractVec = dropA.xy * 0.90 + dropB.xy * 0.60 + dropC.xy * 0.35;",
    "  float glassWet = clamp(dropA.z + dropB.z * 0.75 + dropC.z * 0.45, 0.0, 1.0);",
    "",
    "  // Rich full-height sky palettes (0.0 dawn slate, 0.5 dusk amber, 1.0 urban midnight)",
    "  vec3 topDawn = vec3(0.075, 0.125, 0.235);",
    "  vec3 midDawn = vec3(0.135, 0.205, 0.335);",
    "  vec3 horDawn = vec3(0.245, 0.305, 0.425);",
    "",
    "  vec3 topDusk = vec3(0.082, 0.102, 0.195);",
    "  vec3 midDusk = vec3(0.195, 0.155, 0.255);",
    "  vec3 horDusk = vec3(0.440, 0.245, 0.220);",
    "",
    "  vec3 topNight = vec3(0.042, 0.062, 0.118);",
    "  vec3 midNight = vec3(0.082, 0.115, 0.198);",
    "  vec3 horNight = vec3(0.165, 0.185, 0.275);",
    "",
    "  float d1 = smoothstep(0.0, 0.5, mood);",
    "  float d2 = smoothstep(0.5, 1.0, mood);",
    "  vec3 skyTop = mix(mix(topDawn, topDusk, d1), topNight, d2);",
    "  vec3 skyMid = mix(mix(midDawn, midDusk, d1), midNight, d2);",
    "  vec3 skyHor = mix(mix(horDawn, horDusk, d1), horNight, d2);",
    "",
    "  vec2 skyP = p - look * 0.088 + refractVec * 0.60;",
    "  float skyY = clamp((uv.y - 0.16 - look.y * 0.04) / 0.84, 0.0, 1.0);",
    "  vec3 col = mix(skyHor, mix(skyMid, skyTop, smoothstep(0.25, 1.0, skyY)), smoothstep(0.0, 0.48, skyY));",
    "",
    "  // Subtle urban horizon glow dome & soft illuminated rain clouds",
    "  vec3 urbanDome = mix(vec3(0.28, 0.34, 0.48), vec3(0.55, 0.34, 0.26), 0.5 + 0.5 * (1.0 - d2));",
    "  float cloud = fbm(vec2(skyP.x * 1.7 + t * 0.014, skyP.y * 2.8 + 1.5), detail);",
    "  float cloudBand = smoothstep(0.28, 0.72, cloud) * smoothstep(-0.18, 0.56, skyP.y);",
    "  col += mix(skyMid * 0.65, urbanDome * 0.45, smoothstep(0.45, -0.10, skyP.y)) * cloudBand * 0.55;",
    "",
    "  // Far skyline towers (high-rise overlook around p.y = -0.16..+0.14)",
    "  vec2 farP = p - look * 0.070 + refractVec * 0.75;",
    "  vec2 farT = towerSample(farP, 11.0, -0.14, 0.20, 2.3);",
    "  vec3 farBuild = mix(skyHor * 0.55, vec3(0.055, 0.072, 0.115), 0.62);",
    "  col = mix(col, farBuild, farT.x * 0.88);",
    "  float pulseBeacon = 0.5 + 0.5 * sin(t * 2.2 + floor(farP.x * 11.0));",
    "  col += vec3(0.95, 0.38, 0.34) * farT.y * (0.35 + 0.65 * pulseBeacon) * 0.7;",
    "",
    "  // Mid skyline towers with warm & cool glowing office/apartment windows",
    "  vec2 midP = p - look * 0.050 + refractVec * 0.90;",
    "  vec2 midT = towerSample(midP, 7.5, -0.22, 0.22, 7.1);",
    "  vec3 midBuild = vec3(0.036, 0.044, 0.070);",
    "  vec2 winGrid = midP * vec2(74.0, 110.0);",
    "  float winCell = hash21(floor(winGrid));",
    "  vec2 winLocal = abs(fract(winGrid) - 0.5);",
    "  float winDot = step(winLocal.x, 0.26) * step(winLocal.y, 0.24) * step(0.76, winCell);",
    "  vec3 winCol = mix(vec3(0.50, 0.72, 1.0), vec3(0.98, 0.75, 0.44), hash11(winCell * 31.0));",
    "  float nightLit = mix(0.45, 1.0, smoothstep(0.1, 0.85, mood));",
    "  midBuild += winCol * winDot * 0.36 * nightLit;",
    "  col = mix(col, midBuild, midT.x);",
    "  col += vec3(0.95, 0.45, 0.36) * midT.y * (0.4 + 0.6 * sin(t * 1.8 + 1.1)) * 0.6;",
    "",
    "  // Warm street/riverfront bokeh visible below skyline and behind terrace balustrade",
    "  vec2 bokehP = p - look * 0.042 + refractVec * 1.35;",
    "  float lowerCityBand = smoothstep(0.02, -0.14, bokehP.y) * smoothstep(-0.42, -0.22, bokehP.y);",
    "  float warmBias = mix(0.25, 0.85, smoothstep(0.12, 0.88, mood));",
    "  vec3 bokeh = bokehPass(bokehP + vec2(0.1, 0.24), 4.8, t, warmBias) * 0.50;",
    "  if (detail > 0.85) {",
    "    bokeh += bokehPass(bokehP + vec2(1.7, 0.36), 8.2, t * 0.8, warmBias) * 0.28;",
    "  }",
    "  if (detail > 1.25) {",
    "    bokeh += bokehPass(bokehP + vec2(3.1, 0.48), 12.0, t * 1.1, warmBias) * 0.18;",
    "  }",
    "  col += bokeh * lowerCityBand * (0.72 + 0.55 * glassWet);",
    "",
    "  // Subtle atmospheric haze below horizon",
    "  float cityMist = smoothstep(-0.04, -0.38, p.y - look.y * 0.03);",
    "  col = mix(col, mix(skyHor * 0.45, vec3(0.065, 0.075, 0.110), 0.5), cityMist * 0.42);",
    "",
    "  // Falling rain streaks across the full-height pane",
    "  vec2 streakP = p - look * 0.028;",
    "  vec2 rainUv = vec2(streakP.x * 26.0 + streakP.y * 3.4, streakP.y * 2.5 + t * 2.1);",
    "  float rCell = hash21(floor(rainUv));",
    "  float rLine = smoothstep(0.10, 0.0, abs(fract(rainUv.x) - 0.5)) * smoothstep(0.0, 0.3, fract(rainUv.y)) * smoothstep(1.0, 0.5, fract(rainUv.y));",
    "  col += mix(skyHor, vec3(0.68, 0.78, 0.94), 0.45) * rLine * step(0.78, rCell) * 0.075;",
    "",
    "  // Glass droplet specular sheen + warm interior terrace edge reflection",
    "  col += vec3(0.46, 0.58, 0.76) * glassWet * 0.042;",
    "  float rimSpec = max(0.0, dot(normalize(vec3(dropA.xy * 18.0, 1.0)), normalize(vec3(0.4, 0.7, 0.6))));",
    "  col += vec3(0.90, 0.80, 0.70) * pow(rimSpec, 6.0) * dropA.z * 0.055;",
    "  float interiorGlow = smoothstep(0.22, 0.0, uv.y) * u_frame * 0.08;",
    "  col += vec3(0.75, 0.52, 0.34) * interiorGlow;",
    "  return col;",
    "}",
    "",
    "// ---------------- Scene 1: Alpine Lodge Terrace (Cloud Sea) ----------------",
    "float mountainHeight(float x, float seed, float freq, float amp) {",
    "  float n1 = noise1(x * freq + seed);",
    "  float n2 = noise1(x * freq * 2.3 + seed * 1.9) * 0.45;",
    "  float n3 = noise1(x * freq * 5.1 + seed * 3.3) * 0.16;",
    "  return (n1 + n2 + n3) * amp;",
    "}",
    "",
    "vec3 renderAlpineDawn(vec2 p, vec2 uv, vec2 look, float t, float mood, float detail) {",
    "  vec3 topDawn = vec3(0.078, 0.112, 0.215);",
    "  vec3 midDawn = vec3(0.235, 0.210, 0.340);",
    "  vec3 horDawn = vec3(0.720, 0.435, 0.365);",
    "",
    "  vec3 topDay = vec3(0.115, 0.195, 0.340);",
    "  vec3 midDay = vec3(0.300, 0.335, 0.430);",
    "  vec3 horDay = vec3(0.780, 0.560, 0.350);",
    "",
    "  vec3 topNight = vec3(0.036, 0.058, 0.118);",
    "  vec3 midNight = vec3(0.088, 0.130, 0.220);",
    "  vec3 horNight = vec3(0.195, 0.265, 0.390);",
    "",
    "  float d1 = smoothstep(0.0, 0.5, mood);",
    "  float d2 = smoothstep(0.5, 1.0, mood);",
    "  vec3 skyTop = mix(mix(topDawn, topDay, d1), topNight, d2);",
    "  vec3 skyMid = mix(mix(midDawn, midDay, d1), midNight, d2);",
    "  vec3 skyHor = mix(mix(horDawn, horDay, d1), horNight, d2);",
    "",
    "  vec2 skyP = p - look * 0.092;",
    "  float skyY = clamp((uv.y - 0.20 - look.y * 0.04) / 0.80, 0.0, 1.0);",
    "  vec3 col = mix(skyHor, mix(skyMid, skyTop, smoothstep(0.24, 1.0, skyY)), smoothstep(0.0, 0.52, skyY));",
    "",
    "  // Sun / Moon positioned in upper-mid sky for tall panoramic feel",
    "  vec2 sunPos = vec2(mix(0.22, -0.18, mood), mix(0.18, 0.34, d2));",
    "  float sunDist = length(skyP - sunPos);",
    "  vec3 sunCol = mix(mix(vec3(1.0, 0.74, 0.54), vec3(1.0, 0.86, 0.58), d1), vec3(0.78, 0.88, 1.0), d2);",
    "  col += sunCol * exp(-sunDist * 3.4) * mix(0.52, 0.34, d2);",
    "  col += sunCol * smoothstep(0.055, 0.015, sunDist) * mix(0.45, 0.32, d2);",
    "",
    "  // High cirrus wisps filling the tall upper sky",
    "  float cirrus = fbm(vec2(skyP.x * 1.4 + t * 0.012, skyP.y * 4.5 + 3.2), detail);",
    "  float cirrusMask = smoothstep(0.46, 0.76, cirrus) * smoothstep(0.02, 0.45, skyP.y);",
    "  col += mix(skyMid, sunCol, 0.45) * cirrusMask * 0.24;",
    "",
    "  // Subtle twilight / night stars",
    "  float starVis = clamp((1.0 - smoothstep(0.0, 0.25, mood)) * 0.35 + smoothstep(0.58, 0.95, mood) * 0.9, 0.0, 1.0);",
    "  if (starVis > 0.01) {",
    "    vec2 sg = skyP * 64.0;",
    "    vec2 sid = floor(sg);",
    "    vec2 sr = hash22(sid);",
    "    float sMask = step(0.955, sr.x) * smoothstep(0.14, 0.0, length(fract(sg) - (0.2 + 0.6 * sr)));",
    "    float twinkle = 0.7 + 0.3 * sin(t * 1.4 + sr.y * 12.0);",
    "    col += vec3(0.84, 0.90, 1.0) * sMask * twinkle * starVis * smoothstep(0.05, 0.45, skyP.y);",
    "  }",
    "",
    "  // Far mountain ridge",
    "  vec2 pFar = p - look * 0.076;",
    "  float rFar = -0.02 + mountainHeight(pFar.x, 4.1, 2.0, 0.16);",
    "  float mFar = smoothstep(rFar + 0.008, rFar - 0.008, pFar.y);",
    "  vec3 farCol = mix(skyHor * 0.62, skyMid * 0.64, 0.52);",
    "  col = mix(col, farCol, mFar);",
    "",
    "  // Mid mountain ridge",
    "  vec2 pMid = p - look * 0.056;",
    "  float rMid = -0.10 + mountainHeight(pMid.x, 12.4, 2.7, 0.14);",
    "  float mMid = smoothstep(rMid + 0.006, rMid - 0.006, pMid.y);",
    "  vec3 midCol = mix(skyMid * 0.40, vec3(0.068, 0.084, 0.128), 0.56);",
    "  col = mix(col, midCol, mMid);",
    "",
    "  // Analytical drifting cloud sea in the valley",
    "  vec2 pCloud1 = p - look * 0.042;",
    "  float nBack = fbm(vec2(pCloud1.x * 2.0 + t * 0.016, pCloud1.y * 4.8 + 2.0), detail);",
    "  float deckTop1 = -0.06 + (nBack - 0.5) * 0.11;",
    "  float cloudMask1 = smoothstep(deckTop1 + 0.08, deckTop1 - 0.05, pCloud1.y);",
    "  vec3 cloudBase = mix(skyMid * 0.48, vec3(0.075, 0.092, 0.145), 0.48);",
    "  vec3 cloudLit = mix(skyHor * 0.92, sunCol * 0.68, 0.38);",
    "  float crest1 = smoothstep(deckTop1 - 0.10, deckTop1 + 0.02, pCloud1.y);",
    "  col = mix(col, mix(cloudBase, cloudLit, crest1 * 0.72), cloudMask1 * 0.85);",
    "",
    "  // Near mountain flank + foreground cloud wisp",
    "  vec2 pNear = p - look * 0.032;",
    "  float rNear = -0.21 + mountainHeight(pNear.x, 27.3, 3.4, 0.11);",
    "  float mNear = smoothstep(rNear + 0.005, rNear - 0.005, pNear.y);",
    "  col = mix(col, vec3(0.046, 0.054, 0.082), mNear * 0.92);",
    "",
    "  vec2 pCloud2 = p - look * 0.022;",
    "  float nFront = fbm(vec2(pCloud2.x * 2.8 - t * 0.024, pCloud2.y * 6.0 + 8.4), detail);",
    "  float deckTop2 = -0.19 + (nFront - 0.5) * 0.12;",
    "  float cloudMask2 = smoothstep(deckTop2 + 0.09, deckTop2 - 0.06, pCloud2.y);",
    "  float crest2 = smoothstep(deckTop2 - 0.11, deckTop2 + 0.02, pCloud2.y);",
    "  col = mix(col, mix(cloudBase * 0.82, cloudLit * 0.85, crest2 * 0.65), cloudMask2 * 0.80);",
    "",
    "  // Gentle diagonal light shafts",
    "  vec2 rayDir = normalize(p - sunPos - look * 0.05);",
    "  float ang = atan(rayDir.y, rayDir.x);",
    "  float shafts = 0.5 + 0.5 * sin(ang * 13.0 + noise1(ang * 6.0 + t * 0.08) * 3.0);",
    "  shafts = pow(shafts, 3.0) * exp(-sunDist * 1.8);",
    "  col += sunCol * shafts * 0.085;",
    "",
    "  // Floating dust motes near the terrace",
    "  vec2 moteP = (p - look * 0.014) * 14.0;",
    "  vec2 midCell = floor(moteP);",
    "  vec2 mRnd = hash22(midCell + 31.4);",
    "  if (mRnd.x > 0.78) {",
    "    vec2 drift = vec2(sin(t * 0.4 + mRnd.y * 6.28), cos(t * 0.35 + mRnd.x * 6.28)) * 0.18;",
    "    float mDist = length(fract(moteP) - (0.5 + drift));",
    "    float mote = smoothstep(0.07, 0.01, mDist) * (0.4 + 0.6 * sin(t * 0.9 + mRnd.x * 10.0));",
    "    col += sunCol * mote * 0.14;",
    "  }",
    "  return col;",
    "}",
    "",
    "// ---------------- Scene 2: Starlight Lake Terrace (Aurora) ----------------",
    "float starLayer(vec2 uv, float scale, float t, float seed) {",
    "  vec2 gv = uv * scale;",
    "  vec2 id = floor(gv);",
    "  vec2 f = fract(gv);",
    "  vec2 r = hash22(id + seed);",
    "  if (r.x < 0.89) return 0.0;",
    "  vec2 pos = 0.18 + 0.64 * r;",
    "  float d = length(f - pos);",
    "  float size = mix(0.035, 0.088, r.y);",
    "  float twinkle = 0.72 + 0.28 * sin(t * (1.1 + r.x * 1.8) + r.y * 19.0);",
    "  return smoothstep(size, 0.0, d) * twinkle;",
    "}",
    "",
    "vec3 sampleAurora(vec2 aurP, float t, float mood, float detail) {",
    "  vec3 auroraAcc = vec3(0.0);",
    "  int ribbonCount = (detail > 1.25) ? 4 : 3;",
    "  for (int i = 0; i < 4; i++) {",
    "    if (i >= ribbonCount) break;",
    "    float fi = float(i);",
    "    float phase = fi * 1.7 + t * (0.065 + fi * 0.014);",
    "    float wave = 0.06 * sin(aurP.x * 2.0 + phase) + 0.045 * cos(aurP.x * 3.5 - phase * 0.7);",
    "    float warp = (fbm(vec2(aurP.x * 1.3 + t * 0.025 + fi * 2.1, fi * 3.3), detail) - 0.5) * 0.16;",
    "    float ribbonY = 0.08 + fi * 0.095 + wave + warp;",
    "    float dy = aurP.y - ribbonY;",
    "    float curtain = smoothstep(-0.05, 0.018, dy) * exp(-max(dy, 0.0) * 5.8);",
    "    float striations = 0.65 + 0.35 * noise2(vec2(aurP.x * 8.0 + t * 0.08 + fi * 4.0, aurP.y * 1.4));",
    "    float topFade = smoothstep(0.0, 0.28, dy);",
    "    vec3 baseTint = mix(vec3(0.22, 0.78, 0.62), vec3(0.34, 0.80, 0.76), fi / 3.0);",
    "    vec3 upperTint = mix(vec3(0.40, 0.50, 0.90), vec3(0.60, 0.44, 0.88), mood);",
    "    vec3 rCol = mix(baseTint, upperTint, topFade);",
    "    auroraAcc += rCol * curtain * striations * 0.28;",
    "  }",
    "  return auroraAcc;",
    "}",
    "",
    "vec3 renderObservatory(vec2 p, vec2 uv, vec2 look, float t, float mood, float detail) {",
    "  vec3 topTwilight = vec3(0.048, 0.080, 0.160);",
    "  vec3 horTwilight = vec3(0.135, 0.210, 0.320);",
    "  vec3 topDusk = vec3(0.072, 0.070, 0.145);",
    "  vec3 horDusk = vec3(0.265, 0.165, 0.235);",
    "  vec3 topNight = vec3(0.032, 0.046, 0.092);",
    "  vec3 horNight = vec3(0.078, 0.125, 0.205);",
    "",
    "  float d1 = smoothstep(0.0, 0.5, mood);",
    "  float d2 = smoothstep(0.5, 1.0, mood);",
    "  vec3 skyTop = mix(mix(topTwilight, topDusk, d1), topNight, d2);",
    "  vec3 skyHor = mix(mix(horTwilight, horDusk, d1), horNight, d2);",
    "",
    "  vec2 skyP = p - look * 0.095;",
    "  float horY = -0.06;",
    "  float isWater = smoothstep(horY + 0.006, horY - 0.006, skyP.y);",
    "  float skyY = clamp((abs(skyP.y - horY)) / 0.68, 0.0, 1.0);",
    "  vec3 skyCol = mix(skyHor, skyTop, smoothstep(0.0, 0.85, skyY));",
    "",
    "  // Faint Milky Way dust band across the upper sky",
    "  float mwAxis = (skyP.x * 0.65 + skyP.y - 0.16);",
    "  float mwGlow = exp(-mwAxis * mwAxis * 12.0) * fbm(vec2(skyP.x * 2.4, skyP.y * 2.4 + 4.1), detail);",
    "  skyCol += mix(vec3(0.16, 0.22, 0.36), vec3(0.24, 0.22, 0.38), d1) * mwGlow * 0.32;",
    "",
    "  // Multi-depth starfield",
    "  float starDim = mix(0.70, 1.0, d2) * mix(1.0, 0.55, d1 * (1.0 - d2));",
    "  float s1 = starLayer(p - look * 0.092, 40.0, t, 3.1);",
    "  float s2 = starLayer(p - look * 0.080, 70.0, t * 0.85, 11.7) * 0.65;",
    "  float s3 = 0.0;",
    "  if (detail > 1.25) {",
    "    s3 = starLayer(p - look * 0.072, 102.0, t * 1.1, 21.3) * 0.45;",
    "  }",
    "  skyCol += vec3(0.78, 0.87, 1.0) * s1 * 0.60 * starDim;",
    "  skyCol += vec3(0.95, 0.90, 0.82) * s2 * 0.48 * starDim;",
    "  skyCol += vec3(0.74, 0.85, 0.98) * s3 * 0.42 * starDim;",
    "",
    "  // High arching aurora curtains",
    "  vec2 aurP = p - look * 0.060;",
    "  float aurMask = smoothstep(-0.04, 0.10, aurP.y) * smoothstep(0.66, 0.25, aurP.y);",
    "  skyCol += sampleAurora(aurP, t, mood, detail) * aurMask * mix(0.70, 1.0, d2);",
    "",
    "  // Water reflection below the distant mountain shoreline",
    "  vec2 waterP = vec2(skyP.x, horY + abs(skyP.y - horY));",
    "  float ripple = (noise2(vec2(p.x * 16.0, p.y * 95.0 - t * 0.9)) - 0.5) * 0.024;",
    "  vec3 waterCol = mix(skyHor * 0.52, skyTop * 0.65, smoothstep(0.0, 0.5, skyY));",
    "  waterCol += sampleAurora(vec2(aurP.x + ripple, horY + abs(aurP.y - horY)), t, mood, detail) * 0.45 * mix(0.70, 1.0, d2);",
    "  waterCol += vec3(0.65, 0.78, 0.95) * smoothstep(0.02, 0.0, abs(ripple)) * 0.025;",
    "",
    "  vec3 col = mix(skyCol, waterCol, isWater);",
    "",
    "  // Distant alpine shoreline ridge",
    "  vec2 horP = p - look * 0.045;",
    "  float ridge = horY + 0.032 + 0.025 * sin(horP.x * 2.1 + 0.8) + 0.025 * noise1(horP.x * 5.2 + 3.2);",
    "  float ridgeMask = smoothstep(ridge + 0.005, ridge - 0.005, horP.y) * smoothstep(horY - 0.015, horY + 0.005, horP.y);",
    "  col = mix(col, vec3(0.026, 0.034, 0.056), ridgeMask);",
    "  return col;",
    "}",
    "",
    "void main() {",
    "  vec2 uv = gl_FragCoord.xy / u_resolution;",
    "  float aspect = u_resolution.x / max(u_resolution.y, 1.0);",
    "  vec2 p = vec2((uv.x - 0.5) * aspect, uv.y - 0.36);",
    "  vec2 look = clamp(u_pointer, -1.0, 1.0);",
    "",
    "  vec3 col = vec3(0.078, 0.082, 0.094);",
    "  if (u_scene == 0) {",
    "    col = renderRainyNight(p, uv, look, u_time, u_mood, u_detail);",
    "  } else if (u_scene == 1) {",
    "    col = renderAlpineDawn(p, uv, look, u_time, u_mood, u_detail);",
    "  } else {",
    "    col = renderObservatory(p, uv, look, u_time, u_mood, u_detail);",
    "  }",
    "",
    "  // Subtle architectural glass edge softening (preserves full-height brightness)",
    "  vec2 edge = abs(uv - 0.5) * 2.0;",
    "  float sideVignette = smoothstep(0.84, 1.05, edge.x);",
    "  col *= 1.0 - sideVignette * mix(0.14, 0.28, u_frame);",
    "",
    "  // Tone compression + dither to prevent 8-bit dark sky banding",
    "  col = col / (vec3(1.0) + col * 0.18);",
    "  float dither = (hash21(gl_FragCoord.xy + fract(u_time) * 13.0) - 0.5) / 255.0;",
    "  col = clamp(col + dither, 0.0, 1.0);",
    "  fragColor = vec4(col, 1.0);",
    "}"
  ].join("\n");

  var TIERS = {
    lite: { id: "lite", scale: 0.65, maxDpr: 1.0, activeFps: 24, idleFps: 4, detail: 0.65 },
    balanced: { id: "balanced", scale: 1.0, maxDpr: 1.25, activeFps: 30, idleFps: 6, detail: 1.0 },
    heavy: { id: "heavy", scale: 1.0, maxDpr: 2.0, activeFps: 60, idleFps: 12, detail: 1.65 }
  };

  var SCENES = {
    "rainy-night": 0,
    "alpine-dawn": 1,
    "observatory": 2
  };

  function compileShader(gl, type, source) {
    var shader = gl.createShader(type);
    if (!shader) return null;
    gl.shaderSource(shader, source);
    gl.compileShader(shader);
    if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) {
      var log = gl.getShaderInfoLog(shader) || "Shader compile error";
      gl.deleteShader(shader);
      throw new Error(log);
    }
    return shader;
  }

  function buildProgram(gl) {
    var vs = compileShader(gl, gl.VERTEX_SHADER, VERT_SRC);
    var fs = compileShader(gl, gl.FRAGMENT_SHADER, FRAG_SRC);
    var prog = gl.createProgram();
    if (!prog) {
      if (vs) gl.deleteShader(vs);
      if (fs) gl.deleteShader(fs);
      throw new Error("Could not create WebGL2 program");
    }
    gl.attachShader(prog, vs);
    gl.attachShader(prog, fs);
    gl.linkProgram(prog);
    gl.deleteShader(vs);
    gl.deleteShader(fs);
    if (!gl.getProgramParameter(prog, gl.LINK_STATUS)) {
      var log = gl.getProgramInfoLog(prog) || "Program link error";
      gl.deleteProgram(prog);
      throw new Error(log);
    }
    return prog;
  }

  function createWindowRenderer(canvas, initialOpts) {
    var opts = Object.assign(
      {
        scene: "rainy-night",
        tier: "balanced",
        idleThrottle: true,
        mood: 0.76,
        frame: true,
        reducedMotion: false
      },
      initialOpts || {}
    );

    var gl = null;
    var program = null;
    var vao = null;
    var locs = {};
    var contextLost = false;
    var fallbackReason = null;

    var rafId = 0;
    var idleTimerId = 0;
    var resizeObserver = null;

    var sleeping = false;
    var sleepReason = "";
    var lastActivityAt = performance.now();
    var lastDrawAt = 0;
    var simTime = 0.0;
    var lastTickAt = performance.now();

    var pointerTarget = { x: 0.0, y: 0.0 };
    var pointerCurrent = { x: 0.0, y: 0.0 };

    var width = 1;
    var height = 1;
    var effectiveDpr = 1;

    var drawTimestamps = [];
    var avgSubmitMs = 0.0;
    var currentFps = 0.0;

    function activeTier() {
      return TIERS[opts.tier] || TIERS.balanced;
    }

    function initGL() {
      try {
        gl = canvas.getContext("webgl2", {
          alpha: false,
          antialias: false,
          depth: false,
          stencil: false,
          powerPreference: "low-power",
          preserveDrawingBuffer: false
        });
      } catch (err) {
        gl = null;
      }

      if (!gl) {
        fallbackReason = "WebGL2 미지원";
        return false;
      }

      try {
        program = buildProgram(gl);
        vao = gl.createVertexArray();
        locs = {
          u_resolution: gl.getUniformLocation(program, "u_resolution"),
          u_time: gl.getUniformLocation(program, "u_time"),
          u_pointer: gl.getUniformLocation(program, "u_pointer"),
          u_scene: gl.getUniformLocation(program, "u_scene"),
          u_mood: gl.getUniformLocation(program, "u_mood"),
          u_detail: gl.getUniformLocation(program, "u_detail"),
          u_frame: gl.getUniformLocation(program, "u_frame")
        };
        fallbackReason = null;
        return true;
      } catch (err) {
        fallbackReason = "셰이더 오류";
        if (typeof console !== "undefined" && console.error) {
          console.error("[window-shader]", err);
        }
        return false;
      }
    }

    function updateCanvasSize() {
      var tier = activeTier();
      var rect = canvas.getBoundingClientRect();
      var cssW = Math.max(1, Math.round(rect.width));
      var cssH = Math.max(1, Math.round(rect.height));
      var rawDpr = global.devicePixelRatio || 1;
      effectiveDpr = Math.min(rawDpr, tier.maxDpr);
      width = Math.max(1, Math.round(cssW * effectiveDpr * tier.scale));
      height = Math.max(1, Math.round(cssH * effectiveDpr * tier.scale));
      if (canvas.width !== width || canvas.height !== height) {
        canvas.width = width;
        canvas.height = height;
      }
    }

    function clearTimers() {
      if (rafId) {
        global.cancelAnimationFrame(rafId);
        rafId = 0;
      }
      if (idleTimerId) {
        global.clearTimeout(idleTimerId);
        idleTimerId = 0;
      }
    }

    function isIdle(now) {
      return !!(opts.idleThrottle && now - lastActivityAt >= 2500);
    }

    function currentState() {
      if (fallbackReason) return "fallback";
      if (contextLost || sleeping) return "sleep";
      return isIdle(performance.now()) ? "idle" : "active";
    }

    function drawFrame(now) {
      if (!gl || !program || contextLost || sleeping) return;

      var tStart = performance.now();
      var dt = Math.min(0.1, Math.max(0.0, (now - lastTickAt) / 1000.0));
      lastTickAt = now;

      if (!opts.reducedMotion) {
        simTime += dt;
      }

      var damp = 1.0 - Math.exp(-dt * 11.0);
      pointerCurrent.x += (pointerTarget.x - pointerCurrent.x) * damp;
      pointerCurrent.y += (pointerTarget.y - pointerCurrent.y) * damp;

      updateCanvasSize();

      gl.viewport(0, 0, width, height);
      gl.useProgram(program);
      gl.bindVertexArray(vao);

      var tier = activeTier();
      var sceneIndex = SCENES[opts.scene];
      if (sceneIndex === undefined) sceneIndex = 0;

      gl.uniform2f(locs.u_resolution, width, height);
      gl.uniform1f(locs.u_time, simTime);
      gl.uniform2f(locs.u_pointer, pointerCurrent.x, pointerCurrent.y);
      gl.uniform1i(locs.u_scene, sceneIndex);
      gl.uniform1f(locs.u_mood, opts.mood);
      gl.uniform1f(locs.u_detail, tier.detail);
      gl.uniform1f(locs.u_frame, opts.frame ? 1.0 : 0.0);

      gl.drawArrays(gl.TRIANGLES, 0, 3);
      gl.bindVertexArray(null);

      var submitElapsed = performance.now() - tStart;
      avgSubmitMs = avgSubmitMs === 0 ? submitElapsed : avgSubmitMs * 0.82 + submitElapsed * 0.18;

      lastDrawAt = now;
      drawTimestamps.push(now);
      while (drawTimestamps.length > 0 && now - drawTimestamps[0] > 1000) {
        drawTimestamps.shift();
      }
      if (drawTimestamps.length >= 2) {
        var span = (drawTimestamps[drawTimestamps.length - 1] - drawTimestamps[0]) / 1000.0;
        currentFps = span > 0 ? (drawTimestamps.length - 1) / span : 0;
      } else {
        currentFps = 1;
      }
    }

    function scheduleNext(now) {
      if (sleeping || contextLost || fallbackReason) return;
      var tier = activeTier();
      var idle = isIdle(now);
      var targetFps = idle ? tier.idleFps : tier.activeFps;
      var intervalMs = 1000.0 / Math.max(1, targetFps);

      if (idle) {
        idleTimerId = global.setTimeout(function () {
          idleTimerId = 0;
          if (!sleeping && !contextLost) {
            rafId = global.requestAnimationFrame(tick);
          }
        }, intervalMs);
      } else {
        rafId = global.requestAnimationFrame(tick);
      }
    }

    function tick(now) {
      rafId = 0;
      if (sleeping || contextLost || fallbackReason) return;

      var tier = activeTier();
      var idle = isIdle(now);
      var targetFps = idle ? tier.idleFps : tier.activeFps;
      var minInterval = targetFps >= 59 ? 0 : 1000.0 / targetFps - 2.5;

      if (lastDrawAt === 0 || now - lastDrawAt >= minInterval) {
        drawFrame(now);
      }
      scheduleNext(now);
    }

    function onContextLost(e) {
      e.preventDefault();
      contextLost = true;
      clearTimers();
      currentFps = 0;
      avgSubmitMs = 0;
      sleepReason = "WebGL 컨텍스트 손실";
    }

    function onContextRestored() {
      contextLost = false;
      sleepReason = "";
      initGL();
      if (!sleeping && !fallbackReason) {
        lastTickAt = performance.now();
        lastDrawAt = 0;
        rafId = global.requestAnimationFrame(tick);
      }
    }

    canvas.addEventListener("webglcontextlost", onContextLost, false);
    canvas.addEventListener("webglcontextrestored", onContextRestored, false);

    if (typeof global.ResizeObserver === "function") {
      resizeObserver = new global.ResizeObserver(function () {
        if (!sleeping && !contextLost && !fallbackReason) {
          lastDrawAt = 0;
          drawFrame(performance.now());
        }
      });
      resizeObserver.observe(canvas);
    }

    var ok = initGL();
    if (ok) {
      updateCanvasSize();
      drawFrame(performance.now());
      scheduleNext(performance.now());
    }

    return {
      setOptions: function (nextOpts) {
        Object.assign(opts, nextOpts || {});
        lastActivityAt = performance.now();
        if (!sleeping && !contextLost && !fallbackReason) {
          clearTimers();
          lastDrawAt = 0;
          drawFrame(performance.now());
          scheduleNext(performance.now());
        }
      },
      setPointer: function (nx, ny) {
        pointerTarget.x = Math.max(-1, Math.min(1, nx));
        pointerTarget.y = Math.max(-1, Math.min(1, ny));
        this.markActivity();
      },
      markActivity: function () {
        var wasIdle = isIdle(performance.now());
        lastActivityAt = performance.now();
        if (!sleeping && !contextLost && !fallbackReason && wasIdle) {
          clearTimers();
          lastDrawAt = 0;
          rafId = global.requestAnimationFrame(tick);
        }
      },
      sleep: function (reason) {
        if (sleeping) {
          sleepReason = reason || sleepReason;
          return;
        }
        sleeping = true;
        sleepReason = reason || "비가시 절전";
        clearTimers();
        drawTimestamps = [];
        currentFps = 0.0;
        avgSubmitMs = 0.0;
      },
      wake: function () {
        if (!sleeping) return;
        sleeping = false;
        sleepReason = "";
        lastActivityAt = performance.now();
        lastTickAt = performance.now();
        lastDrawAt = 0;
        drawTimestamps = [];
        if (!contextLost && !fallbackReason) {
          drawFrame(performance.now());
          scheduleNext(performance.now());
        }
      },
      getTelemetry: function () {
        var tier = activeTier();
        var state = currentState();
        return {
          state: state,
          reason: fallbackReason || sleepReason || "",
          fps: state === "sleep" || state === "fallback" ? 0 : currentFps,
          targetFps: state === "idle" ? tier.idleFps : tier.activeFps,
          submitMs: state === "sleep" || state === "fallback" ? 0 : avgSubmitMs,
          width: width,
          height: height,
          dpr: effectiveDpr,
          scale: tier.scale,
          detail: tier.detail,
          reducedMotion: !!opts.reducedMotion,
          passLabel: fallbackReason ? "CSS 대체 배경" : "1-pass WebGL2"
        };
      },
      destroy: function () {
        clearTimers();
        if (resizeObserver) resizeObserver.disconnect();
        canvas.removeEventListener("webglcontextlost", onContextLost);
        canvas.removeEventListener("webglcontextrestored", onContextRestored);
        if (gl) {
          if (vao) gl.deleteVertexArray(vao);
          if (program) gl.deleteProgram(program);
        }
      }
    };
  }

  global.WsWindowShader = {
    createWindowRenderer: createWindowRenderer,
    TIERS: TIERS,
    SCENES: SCENES
  };
})(window);
