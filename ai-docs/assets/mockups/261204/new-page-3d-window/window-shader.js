// Pure WebGL2 1-pass 3D window renderer for the Werkschaft Pinned Gallery empty page.
// Zero external dependencies; includes graceful fallback, context-loss recovery,
// pointer parallax damping, quality/FPS budgeting, and prefers-reduced-motion support.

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
    "// ---------------- Scene 0: Rainy Night City Window ----------------",
    "vec3 rainDropLayer(vec2 uv, float t, float scale) {",
    "  vec2 st = uv * vec2(scale, scale * 0.28);",
    "  float colId = floor(st.x);",
    "  float colSeed = hash11(colId * 13.7 + scale);",
    "  st.y += t * (0.28 + colSeed * 0.24) + colSeed * 19.0;",
    "  vec2 id = floor(st);",
    "  vec2 f = fract(st) - 0.5;",
    "  float cellSeed = hash21(id + scale * 3.1);",
    "  if (cellSeed < 0.38) {",
    "    return vec3(0.0);",
    "  }",
    "  float xWobble = sin(st.y * 2.4 + cellSeed * 6.28) * 0.14;",
    "  float xOff = (cellSeed - 0.5) * 0.42 + xWobble;",
    "  float yOff = (hash11(cellSeed * 17.3) - 0.5) * 0.24;",
    "  float dy = f.y - yOff;",
    "  vec2 d = vec2(f.x - xOff, dy * 2.1);",
    "  float dist = length(d);",
    "  float radius = mix(0.11, 0.22, hash11(cellSeed * 41.0));",
    "  float dropMask = smoothstep(radius, radius * 0.25, dist);",
    "  float trailMask = smoothstep(radius * 0.48, 0.0, abs(f.x - xOff)) * smoothstep(0.0, 0.06, dy) * smoothstep(0.42, 0.04, dy);",
    "  vec2 normal = normalize(d + vec2(0.0001)) * dropMask;",
    "  return vec3(normal * 0.026, max(dropMask, trailMask * 0.35));",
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
    "      if (rnd.x < 0.58) continue;",
    "      vec2 center = vec2(float(dx), float(dy)) + 0.22 + 0.56 * rnd;",
    "      float pulse = 0.85 + 0.15 * sin(t * (0.7 + rnd.y) + rnd.x * 6.28);",
    "      float d = length(f - center);",
    "      float r = mix(0.18, 0.42, rnd.y);",
    "      float orb = smoothstep(r, r * 0.22, d);",
    "      float rim = smoothstep(r, r * 0.78, d) * smoothstep(r * 0.45, r * 0.82, d);",
    "      float huePick = hash21(cell * 3.7);",
    "      vec3 warmCol = mix(vec3(0.96, 0.66, 0.34), vec3(0.88, 0.48, 0.42), huePick);",
    "      vec3 coolCol = mix(vec3(0.44, 0.66, 0.98), vec3(0.56, 0.80, 0.90), huePick);",
    "      vec3 col = mix(coolCol, warmCol, step(0.32 - warmBias * 0.15, huePick));",
    "      acc += col * (orb * 0.72 + rim * 0.28) * pulse;",
    "    }",
    "  }",
    "  return acc;",
    "}",
    "",
    "float skylineSil(vec2 uv, float cols, float baseH, float ampH, float seed) {",
    "  float cid = floor(uv.x * cols);",
    "  float h = baseH + hash11(cid * 7.13 + seed) * ampH;",
    "  float stepEdge = step(0.15, hash11(cid * 3.7 + seed * 2.0));",
    "  h += stepEdge * 0.045;",
    "  return smoothstep(h + 0.008, h - 0.008, uv.y);",
    "}",
    "",
    "vec3 renderRainyNight(vec2 p, vec2 look, float t, float mood, float detail) {",
    "  vec2 glassUv = p - look * 0.018;",
    "  vec3 dropA = rainDropLayer(glassUv, t, 8.5);",
    "  vec3 dropB = rainDropLayer(glassUv + vec2(0.37, 0.11), t * 0.72, 14.0);",
    "  vec3 dropC = vec3(0.0);",
    "  if (detail > 1.25) {",
    "    dropC = rainDropLayer(glassUv + vec2(0.71, 0.29), t * 1.15, 22.0) * 0.65;",
    "  }",
    "  vec2 refractVec = dropA.xy * 0.95 + dropB.xy * 0.65 + dropC.xy * 0.4;",
    "  float glassWet = clamp(dropA.z + dropB.z * 0.75 + dropC.z * 0.45, 0.0, 1.0);",
    "",
    "  // Mood palettes: 0.0 dawn slate, 0.5 dusk amber, 1.0 deep midnight",
    "  vec3 topDawn = vec3(0.055, 0.082, 0.145);",
    "  vec3 horDawn = vec3(0.145, 0.195, 0.290);",
    "  vec3 topDusk = vec3(0.085, 0.082, 0.140);",
    "  vec3 horDusk = vec3(0.280, 0.165, 0.175);",
    "  vec3 topNight = vec3(0.028, 0.036, 0.062);",
    "  vec3 horNight = vec3(0.075, 0.098, 0.155);",
    "",
    "  float d1 = smoothstep(0.0, 0.5, mood);",
    "  float d2 = smoothstep(0.5, 1.0, mood);",
    "  vec3 skyTop = mix(mix(topDawn, topDusk, d1), topNight, d2);",
    "  vec3 skyHor = mix(mix(horDawn, horDusk, d1), horNight, d2);",
    "",
    "  vec2 skyP = p - look * 0.085 + refractVec * 0.65;",
    "  float grad = smoothstep(-0.32, 0.45, skyP.y);",
    "  vec3 col = mix(skyHor, skyTop, grad);",
    "",
    "  // Soft night cloud haze",
    "  float cloud = fbm(vec2(skyP.x * 2.1 + t * 0.015, skyP.y * 3.4 + 1.2), detail);",
    "  col += (skyHor * 0.45 + vec3(0.02, 0.03, 0.05)) * smoothstep(0.35, 0.75, cloud) * smoothstep(-0.15, 0.4, skyP.y) * 0.45;",
    "",
    "  // Far skyline",
    "  vec2 farP = p - look * 0.072 + refractVec * 0.75;",
    "  float farMask = skylineSil(farP, 18.0, -0.22, 0.20, 1.7);",
    "  vec3 farBuild = mix(skyHor * 0.52, vec3(0.035, 0.042, 0.068), 0.65);",
    "  col = mix(col, farBuild, farMask * 0.85);",
    "",
    "  // Mid skyline + subtle distant window glows",
    "  vec2 midP = p - look * 0.052 + refractVec * 0.9;",
    "  float midMask = skylineSil(midP, 11.5, -0.27, 0.21, 5.3);",
    "  vec3 midBuild = vec3(0.024, 0.028, 0.044);",
    "  vec2 winGrid = midP * vec2(84.0, 118.0);",
    "  float winCell = hash21(floor(winGrid));",
    "  vec2 winLocal = abs(fract(winGrid) - 0.5);",
    "  float winDot = step(winLocal.x, 0.24) * step(winLocal.y, 0.26) * step(0.84, winCell);",
    "  vec3 winCol = mix(vec3(0.45, 0.65, 0.95), vec3(0.95, 0.72, 0.42), hash11(winCell * 29.0));",
    "  midBuild += winCol * winDot * 0.22 * (0.45 + 0.55 * mood);",
    "  col = mix(col, midBuild, midMask);",
    "",
    "  // Out-of-focus bokeh lights along horizon",
    "  vec2 bokehP = p - look * 0.046 + refractVec * 1.35;",
    "  float horizonBand = smoothstep(0.14, -0.18, bokehP.y) * smoothstep(-0.52, -0.20, bokehP.y);",
    "  float warmBias = mix(0.2, 0.85, smoothstep(0.15, 0.85, mood));",
    "  vec3 bokeh = bokehPass(bokehP + vec2(0.1, 0.18), 4.6, t, warmBias) * 0.40;",
    "  if (detail > 0.85) {",
    "    bokeh += bokehPass(bokehP + vec2(1.7, 0.32), 7.8, t * 0.8, warmBias) * 0.24;",
    "  }",
    "  if (detail > 1.25) {",
    "    bokeh += bokehPass(bokehP + vec2(3.1, 0.45), 11.5, t * 1.1, warmBias) * 0.16;",
    "  }",
    "  col += bokeh * horizonBand * (0.65 + 0.55 * glassWet);",
    "",
    "  // Falling rain streaks in mid-air",
    "  vec2 streakP = p - look * 0.032;",
    "  vec2 rainUv = vec2(streakP.x * 28.0 + streakP.y * 3.8, streakP.y * 2.8 + t * 2.2);",
    "  float rCell = hash21(floor(rainUv));",
    "  float rLine = smoothstep(0.10, 0.0, abs(fract(rainUv.x) - 0.5)) * smoothstep(0.0, 0.3, fract(rainUv.y)) * smoothstep(1.0, 0.5, fract(rainUv.y));",
    "  float streak = rLine * step(0.76, rCell) * 0.075;",
    "  col += mix(skyHor, vec3(0.65, 0.76, 0.92), 0.4) * streak;",
    "",
    "  // Subtle droplet rim highlight & glass mist",
    "  col += vec3(0.45, 0.56, 0.74) * glassWet * 0.045;",
    "  float rimSpec = max(0.0, dot(normalize(vec3(dropA.xy * 18.0, 1.0)), normalize(vec3(0.4, 0.7, 0.6))));",
    "  col += vec3(0.85, 0.78, 0.72) * pow(rimSpec, 6.0) * dropA.z * 0.06;",
    "",
    "  // Lower ambient mist",
    "  float lowMist = smoothstep(0.02, -0.50, p.y - look.y * 0.04);",
    "  col = mix(col, skyHor * 0.42, lowMist * 0.38);",
    "  return col;",
    "}",
    "",
    "// ---------------- Scene 1: Alpine Dawn Cloud Sea ----------------",
    "float mountainHeight(float x, float seed, float freq, float amp) {",
    "  float n1 = noise1(x * freq + seed);",
    "  float n2 = noise1(x * freq * 2.3 + seed * 1.9) * 0.45;",
    "  float n3 = noise1(x * freq * 5.1 + seed * 3.3) * 0.16;",
    "  return (n1 + n2 + n3) * amp;",
    "}",
    "",
    "vec3 renderAlpineDawn(vec2 p, vec2 look, float t, float mood, float detail) {",
    "  // 0.0 alpenglow dawn, 0.5 warm golden hour, 1.0 moonlit night",
    "  vec3 topDawn = vec3(0.065, 0.088, 0.165);",
    "  vec3 midDawn = vec3(0.210, 0.185, 0.295);",
    "  vec3 horDawn = vec3(0.680, 0.405, 0.345);",
    "",
    "  vec3 topDay = vec3(0.095, 0.150, 0.255);",
    "  vec3 midDay = vec3(0.265, 0.290, 0.360);",
    "  vec3 horDay = vec3(0.750, 0.525, 0.320);",
    "",
    "  vec3 topNight = vec3(0.026, 0.042, 0.082);",
    "  vec3 midNight = vec3(0.072, 0.105, 0.175);",
    "  vec3 horNight = vec3(0.165, 0.230, 0.340);",
    "",
    "  float d1 = smoothstep(0.0, 0.5, mood);",
    "  float d2 = smoothstep(0.5, 1.0, mood);",
    "  vec3 skyTop = mix(mix(topDawn, topDay, d1), topNight, d2);",
    "  vec3 skyMid = mix(mix(midDawn, midDay, d1), midNight, d2);",
    "  vec3 skyHor = mix(mix(horDawn, horDay, d1), horNight, d2);",
    "",
    "  vec2 skyP = p - look * 0.092;",
    "  float hNorm = clamp((skyP.y + 0.15) / 0.65, 0.0, 1.0);",
    "  vec3 col = mix(skyHor, mix(skyMid, skyTop, smoothstep(0.22, 1.0, hNorm)), smoothstep(0.0, 0.55, hNorm));",
    "",
    "  // Sun / Moon glow",
    "  vec2 sunPos = vec2(mix(0.28, -0.22, mood), mix(0.06, 0.25, d2));",
    "  float sunDist = length(skyP - sunPos);",
    "  vec3 sunCol = mix(mix(vec3(1.0, 0.72, 0.52), vec3(1.0, 0.84, 0.56), d1), vec3(0.75, 0.85, 1.0), d2);",
    "  col += sunCol * exp(-sunDist * 3.8) * mix(0.55, 0.35, d2);",
    "  col += sunCol * smoothstep(0.06, 0.015, sunDist) * mix(0.45, 0.32, d2);",
    "",
    "  // Subtle twilight stars",
    "  float starVis = clamp((1.0 - smoothstep(0.0, 0.25, mood)) * 0.35 + smoothstep(0.58, 0.95, mood) * 0.9, 0.0, 1.0);",
    "  if (starVis > 0.01) {",
    "    vec2 sg = skyP * 68.0;",
    "    vec2 sid = floor(sg);",
    "    vec2 sr = hash22(sid);",
    "    float sMask = step(0.955, sr.x) * smoothstep(0.14, 0.0, length(fract(sg) - (0.2 + 0.6 * sr)));",
    "    float twinkle = 0.7 + 0.3 * sin(t * 1.4 + sr.y * 12.0);",
    "    col += vec3(0.84, 0.90, 1.0) * sMask * twinkle * starVis * smoothstep(0.05, 0.35, skyP.y);",
    "  }",
    "",
    "  // Far mountain ridge",
    "  vec2 pFar = p - look * 0.078;",
    "  float rFar = -0.10 + mountainHeight(pFar.x, 4.1, 2.2, 0.14);",
    "  float mFar = smoothstep(rFar + 0.008, rFar - 0.008, pFar.y);",
    "  vec3 farCol = mix(skyHor * 0.55, skyMid * 0.58, 0.55);",
    "  col = mix(col, farCol, mFar);",
    "",
    "  // Mid mountain ridge",
    "  vec2 pMid = p - look * 0.058;",
    "  float rMid = -0.16 + mountainHeight(pMid.x, 12.4, 2.9, 0.13);",
    "  float mMid = smoothstep(rMid + 0.006, rMid - 0.006, pMid.y);",
    "  vec3 midCol = mix(skyMid * 0.38, vec3(0.06, 0.075, 0.115), 0.55);",
    "  col = mix(col, midCol, mMid);",
    "",
    "  // Analytical drifting cloud sea (2-layer domain-warped FBM, zero raymarching)",
    "  vec2 pCloud1 = p - look * 0.042;",
    "  float nBack = fbm(vec2(pCloud1.x * 2.2 + t * 0.018, pCloud1.y * 5.2 + 2.0), detail);",
    "  float deckTop1 = -0.09 + (nBack - 0.5) * 0.11;",
    "  float cloudMask1 = smoothstep(deckTop1 + 0.08, deckTop1 - 0.05, pCloud1.y);",
    "  vec3 cloudBase = mix(skyMid * 0.45, vec3(0.07, 0.085, 0.13), 0.5);",
    "  vec3 cloudLit = mix(skyHor * 0.92, sunCol * 0.65, 0.35);",
    "  float crest1 = smoothstep(deckTop1 - 0.10, deckTop1 + 0.02, pCloud1.y);",
    "  col = mix(col, mix(cloudBase, cloudLit, crest1 * 0.72), cloudMask1 * 0.84);",
    "",
    "  // Near mountain flank + foreground cloud wisp",
    "  vec2 pNear = p - look * 0.032;",
    "  float rNear = -0.25 + mountainHeight(pNear.x, 27.3, 3.6, 0.10);",
    "  float mNear = smoothstep(rNear + 0.005, rNear - 0.005, pNear.y);",
    "  col = mix(col, vec3(0.042, 0.048, 0.072), mNear * 0.92);",
    "",
    "  vec2 pCloud2 = p - look * 0.024;",
    "  float nFront = fbm(vec2(pCloud2.x * 3.1 - t * 0.026, pCloud2.y * 6.5 + 8.4), detail);",
    "  float deckTop2 = -0.22 + (nFront - 0.5) * 0.12;",
    "  float cloudMask2 = smoothstep(deckTop2 + 0.09, deckTop2 - 0.06, pCloud2.y);",
    "  float crest2 = smoothstep(deckTop2 - 0.11, deckTop2 + 0.02, pCloud2.y);",
    "  col = mix(col, mix(cloudBase * 0.82, cloudLit * 0.85, crest2 * 0.65), cloudMask2 * 0.78);",
    "",
    "  // Gentle sunbeam / moonbeam shafts",
    "  vec2 rayDir = normalize(p - sunPos - look * 0.05);",
    "  float ang = atan(rayDir.y, rayDir.x);",
    "  float shafts = 0.5 + 0.5 * sin(ang * 14.0 + noise1(ang * 6.0 + t * 0.08) * 3.0);",
    "  shafts = pow(shafts, 3.0) * exp(-sunDist * 1.9);",
    "  col += sunCol * shafts * 0.085;",
    "",
    "  // Foreground dust motes near window glass",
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
    "// ---------------- Scene 2: Observatory Aurora ----------------",
    "float starLayer(vec2 uv, float scale, float t, float seed) {",
    "  vec2 gv = uv * scale;",
    "  vec2 id = floor(gv);",
    "  vec2 f = fract(gv);",
    "  vec2 r = hash22(id + seed);",
    "  if (r.x < 0.91) return 0.0;",
    "  vec2 pos = 0.18 + 0.64 * r;",
    "  float d = length(f - pos);",
    "  float size = mix(0.035, 0.085, r.y);",
    "  float twinkle = 0.72 + 0.28 * sin(t * (1.1 + r.x * 1.8) + r.y * 19.0);",
    "  return smoothstep(size, 0.0, d) * twinkle;",
    "}",
    "",
    "vec3 renderObservatory(vec2 p, vec2 look, float t, float mood, float detail) {",
    "  // 0.0 astronomical twilight, 0.5 plum dusk, 1.0 deep night",
    "  vec3 topTwilight = vec3(0.032, 0.052, 0.105);",
    "  vec3 horTwilight = vec3(0.095, 0.155, 0.240);",
    "  vec3 topDusk = vec3(0.055, 0.052, 0.102);",
    "  vec3 horDusk = vec3(0.215, 0.135, 0.195);",
    "  vec3 topNight = vec3(0.022, 0.030, 0.056);",
    "  vec3 horNight = vec3(0.052, 0.082, 0.135);",
    "",
    "  float d1 = smoothstep(0.0, 0.5, mood);",
    "  float d2 = smoothstep(0.5, 1.0, mood);",
    "  vec3 skyTop = mix(mix(topTwilight, topDusk, d1), topNight, d2);",
    "  vec3 skyHor = mix(mix(horTwilight, horDusk, d1), horNight, d2);",
    "",
    "  vec2 skyP = p - look * 0.095;",
    "  vec3 col = mix(skyHor, skyTop, smoothstep(-0.35, 0.45, skyP.y));",
    "",
    "  // Multi-depth subtle starfield",
    "  float starDim = mix(0.65, 1.0, d2) * mix(1.0, 0.55, d1 * (1.0 - d2));",
    "  float s1 = starLayer(p - look * 0.092, 42.0, t, 3.1);",
    "  float s2 = starLayer(p - look * 0.080, 74.0, t * 0.85, 11.7) * 0.65;",
    "  float s3 = 0.0;",
    "  if (detail > 1.25) {",
    "    s3 = starLayer(p - look * 0.072, 108.0, t * 1.1, 21.3) * 0.45;",
    "  }",
    "  float aboveHor = smoothstep(-0.36, -0.10, skyP.y);",
    "  col += vec3(0.76, 0.85, 1.0) * s1 * 0.55 * starDim * aboveHor;",
    "  col += vec3(0.95, 0.90, 0.82) * s2 * 0.45 * starDim * aboveHor;",
    "  col += vec3(0.72, 0.84, 0.98) * s3 * 0.40 * starDim * aboveHor;",
    "",
    "  // Silky aurora ribbons",
    "  vec2 aurP = p - look * 0.060;",
    "  vec3 auroraAcc = vec3(0.0);",
    "  int ribbonCount = (detail > 1.25) ? 4 : 3;",
    "  for (int i = 0; i < 4; i++) {",
    "    if (i >= ribbonCount) break;",
    "    float fi = float(i);",
    "    float phase = fi * 1.7 + t * (0.065 + fi * 0.014);",
    "    float wave = 0.06 * sin(aurP.x * 2.2 + phase) + 0.045 * cos(aurP.x * 3.7 - phase * 0.7);",
    "    float warp = (fbm(vec2(aurP.x * 1.4 + t * 0.025 + fi * 2.1, fi * 3.3), detail) - 0.5) * 0.16;",
    "    float ribbonY = -0.02 + fi * 0.075 + wave + warp;",
    "    float dy = aurP.y - ribbonY;",
    "    float curtain = smoothstep(-0.045, 0.015, dy) * exp(-max(dy, 0.0) * 6.8);",
    "    float striations = 0.65 + 0.35 * noise2(vec2(aurP.x * 8.5 + t * 0.08 + fi * 4.0, aurP.y * 1.4));",
    "    float topFade = smoothstep(0.0, 0.24, dy);",
    "    vec3 baseTint = mix(vec3(0.20, 0.72, 0.58), vec3(0.32, 0.76, 0.72), fi / 3.0);",
    "    vec3 upperTint = mix(vec3(0.36, 0.45, 0.86), vec3(0.56, 0.40, 0.84), mood);",
    "    vec3 rCol = mix(baseTint, upperTint, topFade);",
    "    auroraAcc += rCol * curtain * striations * 0.26;",
    "  }",
    "  float aurMask = smoothstep(-0.28, -0.05, aurP.y) * smoothstep(0.48, 0.12, aurP.y);",
    "  col += auroraAcc * aurMask * mix(0.65, 1.0, d2);",
    "",
    "  // Distant calm observatory ridge",
    "  vec2 horP = p - look * 0.042;",
    "  float ridge = -0.34 + 0.03 * sin(horP.x * 2.1 + 0.8) + 0.02 * noise1(horP.x * 5.0 + 3.2);",
    "  float ridgeMask = smoothstep(ridge + 0.006, ridge - 0.006, horP.y);",
    "  col = mix(col, vec3(0.022, 0.026, 0.040), ridgeMask);",
    "",
    "  // Curved observatory glass reflection arc",
    "  vec2 glassP = p - look * 0.016;",
    "  float arcDist = abs(length(glassP - vec2(-0.35, -0.55)) - 0.92);",
    "  float arcGlow = smoothstep(0.08, 0.0, arcDist) * 0.035;",
    "  col += vec3(0.60, 0.74, 0.96) * arcGlow;",
    "  return col;",
    "}",
    "",
    "void main() {",
    "  vec2 uv = gl_FragCoord.xy / u_resolution;",
    "  float scaleDim = mix(u_resolution.y, u_resolution.x, 0.22);",
    "  vec2 p = (gl_FragCoord.xy - 0.5 * u_resolution) / max(scaleDim, 1.0);",
    "  vec2 look = clamp(u_pointer, -1.0, 1.0);",
    "",
    "  vec3 col = vec3(0.078, 0.082, 0.094);",
    "  if (u_scene == 0) {",
    "    col = renderRainyNight(p, look, u_time, u_mood, u_detail);",
    "  } else if (u_scene == 1) {",
    "    col = renderAlpineDawn(p, look, u_time, u_mood, u_detail);",
    "  } else {",
    "    col = renderObservatory(p, look, u_time, u_mood, u_detail);",
    "  }",
    "",
    "  // Recessed architectural window AO vignette",
    "  vec2 edge = abs(uv - 0.5) * 2.0;",
    "  float boxEdge = max(edge.x, edge.y);",
    "  float recess = smoothstep(0.76, 1.03, boxEdge);",
    "  col *= 1.0 - recess * mix(0.24, 0.48, u_frame);",
    "",
    "  // Subtle tone compression + dithering to prevent dark gradient banding",
    "  col = col / (vec3(1.0) + col * 0.22);",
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
        mood: 0.82,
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

      // Smoothly damp pointer parallax even at throttled framerates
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
        // True low-frequency wakeup during idle so JS timer matches idle FPS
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
