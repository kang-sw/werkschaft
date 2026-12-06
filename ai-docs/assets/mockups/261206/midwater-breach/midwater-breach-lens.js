// Dynamic waterline-breach midwater — lens (glass) pass.
//
// Full-screen pass (FS_QUAD_VERT) that reads the world scene target and draws
// everything that happens ON the dome-port glass, so every effect refracts the
// live sky, ocean and water behind it:
//   * the optical meniscus where the wave meets the glass (refractive rim with
//     curved thickness, chromatic dispersion, specular sky rim, dark under-lip)
//   * emerge (uBreach.y): a draining wavy refraction sheet, gravity-driven
//     teardrop rivulets (wiped clear tracks, thinning wet streaks, pinched-off
//     beads), edge-weighted condensation beads, a damp-glass soft-focus haze
//     that dries to zero distortion, white-water edge on the line
//   * plunge (uBreach.z): multi-scale rising refractive air bubbles, turbulent
//     aeration cloud, a lens shockwave with a chromatic pulse
//   * production finish(): pane-glued vignette and dither (moved here from the
//     scene pass, which outputs tonemapped colour only)
//
// PORT: change the import paths to "./shader-common.ts" / "./shader-midwater.ts".
import { GL3_COMMON_HEADER, GL3_FRAG_HELPERS } from "./engine/companion-stage/shader-common.js";
import { BREACH_UNIFORMS, BREACH_WAVES } from "./midwater-breach-shader.js";

const DROPS = `
// Lens water in glass space G (pane heights on both axes, so drops keep their
// shape on any aspect). No outlines anywhere: water shows itself only by
// refracting the scene, a soft clear (unhazed) footprint, a sky glint and the
// light it focuses into its lower rim.
//   W.xy = refraction offset (G)   W.z = clear mask   W.w = glint
//   C.xy = chromatic offset (G)    C.z = caustic      C.w = (unused)
void bwLens(vec2 q, float r, float k, float fov, float a, inout vec4 W, inout vec4 C){
  float rr = length(q);
  if (rr >= 1.0 || a <= 0.0) return;
  float edge = ss(1.0, 0.72, rr);   // offset fades to zero at the rim: no seam, no ring
  // Plano-convex drop: a minified, inverted wide-angle image (fov in pane
  // heights, so even small drops hold a tiny upside-down horizon); the soft
  // rim compresses the surroundings instead of drawing a border.
  W.xy += -q * (r * k + fov) * (0.70 + 0.30 * rr * rr) * edge * a;
  W.z = max(W.z, ss(1.0, 0.80, rr) * a);
  // Small soft glint up-left (sky reflection) + faint sheen along the top rim.
  float g = ss(0.34, 0.0, length((q - vec2(-0.28, 0.44)) * vec2(1.0, 1.3)));
  float big = mix(0.18, 1.0, ss(0.003, 0.016, r));   // specks barely glint
  W.w += (g * g * 0.65 + ss(0.82, 0.97, rr) * ss(0.25, 0.95, q.y) * edge * 0.06) * a * big;
  C.xy += q * (r + fov * 0.10) * 0.12 * ss(0.35, 1.0, rr) * edge * a;   // 1-2 px dispersion
  C.z += (ss(0.20, 0.90, rr) * ss(0.10, -0.90, q.y) * 0.22 + 0.10) * edge * a;  // focused light + gathered sky
}

// Teardrop frame: plump bottom pulled by gravity, tapered neck above, lean.
vec2 bwTear(vec2 d, float r, float stretch, float lean){
  vec2 q = d / r;
  q.x -= lean * q.y;
  if (q.y > 0.0) { q.y /= stretch; q.x *= 1.0 + 1.1 * q.y * q.y; }
  else { q.y *= 0.88; q.x *= 0.96; }
  return q;
}

float bwTrack(float y, float bx, float cw, float ph){
  return bx + cw * (0.075 * sin(y * 17.0 + ph) + 0.035 * sin(y * 43.0 + ph * 1.7));
}

// One gravity-driven rivulet per column: the head breaks free after a short
// delay, accelerates (stick-slip), meanders, and leaves a tapering wet streak,
// a wiped clear track and pinched-off beads that evaporate behind it.
void bwRivulet(vec2 G, float cw, float seed, float t, float life, float front, float dens,
               float rMin, float rMax, float acc, float k, float fov, inout vec4 W, inout vec4 C){
  float col = floor(G.x / cw);
  float h0 = hash21(vec2(col, seed));
  if (h0 > dens) return;
  float h1 = hash21(vec2(col, seed + 1.7)), h2 = hash21(vec2(col, seed + 3.1)), h3 = hash21(vec2(col, seed + 5.3));
  float r = mix(rMin, rMax, h1 * h1);
  float y0 = mix(0.42, 1.08, h2);
  float s = max(t - (0.03 + 0.30 * h3), 0.0);
  float a = acc * (0.55 + 0.9 * h1);                 // heavier drops accelerate harder
  float v0 = 0.035 + 0.05 * h3;
  float sl = s + 0.035 * sin(s * 13.0 + h0 * 6.0);   // stick-slip, still monotonic
  float hy = y0 - (v0 * sl + 0.5 * a * sl * sl);
  float spd = v0 + a * sl;
  float bx = (col + 0.5) * cw + (h2 - 0.5) * cw * 0.28;
  float ph = h0 * 40.0;
  float vis = life * ss(front - 0.01, front + 0.05, hy);   // emerges from the draining sheet
  if (vis <= 0.0) return;
  float re = r * (0.45 + 0.55 * life);
  // Head.
  vec2 d = vec2(G.x - bwTrack(hy, bx, cw, ph), G.y - hy);
  if (abs(d.x) < re * 1.1 && d.y > -re * 1.1 && d.y < re * 3.0) {
    float stretch = 1.45 + min(spd * 2.2, 1.0);
    bwLens(bwTear(d, re, stretch, (h3 - 0.5) * 0.35), re, k, fov, vis, W, C);
  }
  // Trail above the head, back to where it broke free.
  float dy = G.y - hy, len = y0 - hy;
  if (dy <= re * 0.4 || dy > len + re) return;
  float dx = G.x - bwTrack(G.y, bx, cw, ph);
  float pass = (sqrt(v0 * v0 + 2.0 * a * max(y0 - G.y, 0.0)) - v0) / a;  // when the head was here
  float tau = max(s - pass, 0.0);
  float u = clamp(dy / max(len, 1e-3), 0.0, 1.0);
  float top = ss(len + re, len - re * 1.5, dy);
  // Wiped track: the head swept the mist away, so the glass reads sharp here.
  float wW = re * (1.05 - 0.35 * u);
  W.z = max(W.z, ss(1.0, 0.45, abs(dx) / wW) * top * life * (1.0 - 0.6 * ss(0.8, 2.2, tau)));
  // Wet streak: a thin cylindrical lens that thins and evaporates with age.
  float wT = re * 0.36 * (1.0 - 0.6 * u) * (1.0 - ss(0.20, 1.20, tau)) * top;
  if (wT > 2e-4 && abs(dx) < wT) {
    float tx = dx / wT, cyl = sqrt(1.0 - tx * tx);
    W.xy += vec2(-tx * (wT * 2.2 + fov * 0.16) * cyl, 0.0) * vis;
    W.w += ss(0.55, 0.0, abs(tx + 0.35)) * 0.03 * vis;
    C.x += tx * wT * 0.25 * vis;
  }
  // Pinched-off beads, anchored to the glass where the head left them.
  float qc = re * 0.95;
  float cy = floor(G.y / qc);
  float hb = hash21(vec2(col * 1.31 + cy * 0.73, seed + 7.7));
  if (hb < 0.62) {
    float yc = (cy + 0.5 + 0.25 * (hash21(vec2(cy, col + seed)) - 0.5)) * qc;
    float pb = (sqrt(v0 * v0 + 2.0 * a * max(y0 - yc, 0.0)) - v0) / a;
    float tb = s - pb;
    if (yc > hy + re * 1.4 && yc < y0 && tb > 0.0) {
      float rb = re * mix(0.12, 0.30, hb / 0.62) * (1.0 - ss(0.35, 1.6, tb)) * ss(0.0, 0.10, tb);
      vec2 cb = vec2(bwTrack(yc, bx, cw, ph) + (hash21(vec2(col, cy + seed)) - 0.5) * re * 0.7, yc);
      if (rb > 1e-4) bwLens((G - cb) / rb, rb, 2.6, fov * 0.22, vis, W, C);
    }
  }
}

// Fine condensation beads (round is right at this size), weighted toward the
// pane edges and lower two thirds, each evaporating at its own moment.
void bwBeads(vec2 G, float cell, float seed, float dens, float aspect, float t, float life,
             inout vec4 W, inout vec4 C){
  vec2 c = floor(G / cell), f = fract(G / cell);
  vec2 gc = (c + 0.5) * cell;
  float wgt = max(ss(0.80, 0.18, gc.y), ss(0.26, 0.50, abs(gc.x / aspect - 0.5)));
  float h = hash21(c + seed);
  if (h > dens * mix(0.12, 1.0, wgt)) return;
  vec2 ctr = 0.30 + 0.40 * vec2(hash21(c + seed + 1.1), hash21(c + seed + 2.3));
  float dry = 0.7 + 1.3 * hash21(c + seed + 4.9);
  float rad = mix(0.10, 0.26, hash21(c + seed + 3.7)) * (1.0 - ss(dry - 0.5, dry, t)) * life;
  if (rad < 0.03) return;
  float a = 1.0 - W.z;   // a passing rivulet already swept this spot
  bwLens((f - ctr) / rad, rad * cell, 2.4, 0.008, a, W, C);
}
`;

const BUBBLES = `
// Rising air bubbles (diverging lenses): an upright minified image, a bright
// total-reflection rim and a specular dot. Bigger bubbles rise faster; the
// burst launches them upward and they settle to terminal speed.
void bwBubbles(vec2 G, float cell, float seed, float age, float dens, float rise,
               inout vec2 off, inout float rim, inout float hi, inout float body){
  vec2 uv = G / cell;
  float column = floor(uv.x);
  float hc = hash21(vec2(column, seed));
  float travel = rise * (0.65 + 0.7 * hc) * (age + 0.45 * (1.0 - exp(-age * 3.0)));
  uv.y -= travel / cell;
  vec2 c = floor(uv), f = fract(uv);
  float h = hash21(c + seed * 3.3);
  if (h > dens) return;
  // Wobble moves the centre inside its own cell (never across a cell edge).
  vec2 ctr = vec2(0.36 + 0.28 * hash21(c + seed + 1.1), 0.34 + 0.32 * hash21(c + seed + 2.2));
  ctr.x += 0.07 * sin(uTime * (5.0 + 4.0 * hc) + h * 20.0 + c.y * 1.9);
  float r = mix(0.07, 0.26, pow(hash21(c + seed + 4.4), 1.8));
  vec2 e = (f - ctr) / r;
  e.x *= 1.0 + 0.10 * sin(uTime * 11.0 + h * 30.0);
  float rr = length(e);
  if (rr > 1.0) return;
  off += e * r * cell * 0.85;
  rim = max(rim, ss(0.74, 0.96, rr) * (1.0 - 0.5 * ss(0.96, 1.0, rr)));
  hi = max(hi, ss(0.24, 0.0, length(e - vec2(-0.36, 0.42))));
  body = max(body, ss(1.0, 0.9, rr));
}
`;

export const BREACH_LENS_FRAG = GL3_COMMON_HEADER + GL3_FRAG_HELPERS + BREACH_UNIFORMS + BREACH_WAVES + DROPS + BUBBLES + `
uniform sampler2D uScene;
out vec4 fragColor;
vec3 scn(vec2 uv){ return texture(uScene, clamp(uv, 0.5 / uRes, 1.0 - 0.5 / uRes)).rgb; }
vec3 toneL(vec3 c){ c = aces(max(c, vec3(0.0)) * 0.95); return pow(c, vec3(0.92)) * 0.9; }
void main(){
  vec2 uv = gl_FragCoord.xy / uRes;
  vec2 G = gl_FragCoord.xy / uRes.y;              // glass space, pane heights
  float pxPerG = uRes.y / uDpr;                   // css px per pane height
  float aspect = uRes.x / uRes.y;
  float emerge = uBreach.y, plunge = uBreach.z;
  float eAge = uBreachT.x, pAge = uBreachT.y;

  // Waterline on the glass (same wave field and phase as the scene pass).
  float lx = bwLensX();
  float eta = bwHeight(vec2(lx, 0.0));
  float lineV = bwLineAt(eta);
  float dL = (uv.y - lineV) * pxPerG;             // css px, + above water
  float slope = (bwLineAt(bwHeight(vec2(lx + 0.03, 0.0))) - lineV) / (0.03 / (2.0 * uCam.w));
  float above = ss(0.0, 2.0, dL), below = 1.0 - ss(-2.0, 0.0, dL);
  float lineVisible = step(-0.15, lineV) * step(lineV, 1.15);

  vec2 off = vec2(0.0);       // glass-space refraction offset
  float dark = 0.0, hi = 0.0, glow = 0.0;
  vec3 add = vec3(0.0);
  vec2 chroma = vec2(0.0);
  float keyLum = clamp(dot(uKeyCol * 0.7 + uAmb * 1.3, vec3(0.2126, 0.7152, 0.0722)), 0.10, 1.0);
  vec3 skyTop = scn(vec2(uv.x, 0.985));
  vec3 hiCol = mix(skyTop * 1.25, vec3(0.95, 0.98, 1.0), 0.55) * (0.35 + 0.65 * keyLum);

  // ---- plunge: lens shockwave + chromatic pulse ----
  if (plunge > 0.001) {
    vec2 cen = vec2(0.5 * aspect, 0.70);
    vec2 dv = G - cen;
    float dist = length(dv);
    float rs = 0.04 + pAge * 1.45;
    float band = (dist - rs) / 0.07;
    float ring = exp(-band * band) * plunge * (1.0 - ss(0.30, 0.95, pAge));
    vec2 dir = dv / (dist + 1e-4);
    off += dir * sin(band * 1.6) * 0.030 * ring;
    chroma += dir * (0.0025 * plunge * plunge * dist + 0.0070 * ring);
  }

  // ---- meniscus: the wave climbing the glass acts as a curved water lens ----
  float W = (5.0 + 3.5 * clamp(abs(slope), 0.0, 2.5) + 4.0 * emerge) * clamp(pxPerG / 320.0, 0.8, 1.6);
  float u = (dL - 0.25 * W) / W;
  float inBand = step(abs(u), 1.0) * lineVisible;
  if (inBand > 0.0) {
    float bend = -2.0 * u * W * (1.0 - u * u) / pxPerG;
    off.y += bend;
    chroma.y += bend * 0.10;
    hi += exp(-pow((u - 0.62) / 0.15, 2.0)) * 0.85;
    dark = max(dark, exp(-pow((u + 0.50) / 0.24, 2.0)) * 0.58);
    add += vec3(0.30, 0.62, 0.70) * exp(-pow((u + 0.93) / 0.07, 2.0)) * 0.22 * (0.4 + 0.6 * keyLum);
  }
  // Thin film clinging just above the line, always present at the meniscus.
  float film = exp(-max(dL - W, 0.0) / 9.0) * above * lineVisible;
  off.x += film * 0.0025 * sin(G.y * 140.0 + G.x * 25.0 + uTime * 2.0);

  // ---- emerge: draining refraction sheet, rivulets, damp-glass haze ----
  float haze = 0.0, wClear = 0.0, cau = 0.0, glint = 0.0;
  vec3 glintCol = vec3(0.0);
  if (emerge > 0.001) {
    float m = ss(1.0, 4.0, dL);                   // only the glass above the waterline
    float front = 1.08 - pow(eAge, 0.85) * 1.75;
    // Draining film front: gravity fingers (irregular, sharper downward lobes).
    float fsd = uBreachT.z * 13.0;
    float fing = vn(vec2(G.x * 11.0, fsd)) * 0.6 + vn(vec2(G.x * 27.0, fsd + 3.0)) * 0.4;
    front -= 0.09 * pow(fing, 2.2) * min(eAge * 2.5, 1.0);
    front += 0.012 * (vn(vec2(G.x * 60.0, fsd + 9.0)) - 0.5);
    float sheetFade = (1.0 - ss(0.6, 1.5, eAge)) * min(emerge * 1.6, 1.0);
    float sheet = ss(0.0, 0.05, front - G.y) * above * sheetFade;
    if (sheet > 0.0) {
      // Still-flowing film: wavy, downward-drifting lens distortion + soft sheen.
      vec2 fp = vec2(G.x * 22.0, G.y * 4.0 + eAge * 7.0);
      vec2 fw = vec2(vn(fp), vn(fp + vec2(5.2, 1.3))) - 0.5;
      float n0 = vn(fp + fw * 1.5), nx = vn(fp + fw * 1.5 + vec2(0.3, 0.0)), ny = vn(fp + fw * 1.5 + vec2(0.0, 0.3));
      off += vec2(nx - n0, (ny - n0) * 0.25) * 0.026 * sheet;
      hi += ss(0.60, 1.0, vn(fp * vec2(1.1, 0.7) + fw * 2.0 + 7.0)) * 0.014 * sheet;
    }
    // The film's leading edge: a purely refractive cylindrical kink (no line).
    float eU = (G.y - front) / 0.006;
    float edgeA = above * sheetFade * (1.0 - ss(0.5, 1.2, eAge)) * (0.35 + 0.65 * ss(0.35, 0.7, vn(vec2(G.x * 7.0, fsd + 5.0))));
    off.y += -0.006 * eU * exp(-eU * eU * 0.5) * edgeA;
    hi += exp(-pow(eU - 0.8, 2.0) * 0.7) * 0.02 * edgeA;

    float life = sqrt(ss(0.0, 0.45, emerge));
    float s = uBreachT.z * 31.0;
    vec4 wv = vec4(0.0), cv = vec4(0.0);
    // (a) heavy hero rivulets, (b) medium slower streaks, (c) condensation beads.
    bwRivulet(G, 0.16, s + 1.0, eAge, life, front, 0.55, 0.020, 0.034, 0.55, 2.0, 0.065, wv, cv);
    bwRivulet(G + vec2(0.031, 0.0), 0.075, s + 2.0, eAge, life, front, 0.45, 0.010, 0.016, 0.22, 2.0, 0.038, wv, cv);
    bwRivulet(G + vec2(0.017, 0.0), 0.052, s + 3.0, eAge * 0.85, life, front, 0.32, 0.006, 0.010, 0.10, 2.0, 0.03, wv, cv);
    float dryT = eAge * (1.0 + 0.3 * vn(G * 6.0 + s));
    bwBeads(G, 0.026, s + 4.0, 0.38, aspect, dryT, life * ss(front, front + 0.05, G.y), wv, cv);
    bwBeads(G + 0.007, 0.013, s + 5.0, 0.55, aspect, dryT * 1.15, life * ss(front, front + 0.03, G.y), wv, cv);
    off += wv.xy * m;
    chroma += cv.xy * m;
    wClear = wv.z * m;
    glint = wv.w * m;
    cau = cv.z * m;
    glintCol = mix(hiCol, toneL(uKeyCol * 2.2 + uAmb * 0.6), 0.55) * (0.55 + 0.45 * keyLum);
    // Damp-glass haze: soft focus everywhere wet, sharp where water wiped it.
    float wet = ss(0.0, 0.75, emerge) * (0.80 + 0.20 * vn(G * 3.0 + s));
    haze = max(wet * 0.78, sheet * 0.9) * (1.0 - wClear) * m;
    // Micro-roughness of the misted film (sub-pixel ripple, not visible grain).
    vec2 mq = G * 90.0 + s;
    off += (vec2(vn(mq), vn(mq + 3.7)) - 0.5) * 0.0016 * haze;

    // White-water lace riding the descending line.
    float lace = fbm4(vec2(G.x * 14.0 - uTime * 0.4, dL * 0.08 + uTime * 0.9));
    float laceBand = exp(-pow((dL - 0.6 * W) / (2.2 * W), 2.0)) * lineVisible;
    add += hiCol * ss(0.52, 0.78, lace) * laceBand * emerge * 0.85;
    float spray = step(0.985, hash21(floor(gl_FragCoord.xy / (2.0 * uDpr)) + floor(eAge * 14.0)));
    add += hiCol * spray * ss(4.0 * W, 0.0, dL) * above * emerge * ss(0.0, 0.2, 1.0 - eAge) * 0.8;
  }

  // ---- plunge: bubble burst + aeration cloud ----
  float rim = 0.0, bHi = 0.0, body = 0.0;
  float foam = 0.0;
  if (plunge > 0.001) {
    float s = uBreachT.w * 17.0;
    float prof = 0.25 + 0.75 * ss(0.05, 0.95, G.y + pAge * 0.35);
    vec2 bOff = vec2(0.0);
    bwBubbles(G, 0.15, s + 1.0, pAge, plunge * 0.16 * prof, 0.55, bOff, rim, bHi, body);
    bwBubbles(G, 0.075, s + 2.0, pAge, plunge * 0.26 * prof, 0.42, bOff, rim, bHi, body);
    bwBubbles(G, 0.040, s + 3.0, pAge, plunge * 0.32 * prof, 0.32, bOff, rim, bHi, body);
    bwBubbles(G, 0.022, s + 4.0, pAge, plunge * 0.40 * prof, 0.24, bOff, rim, bHi, body);
    off += bOff * below;
    vec2 fq = G * vec2(4.5, 3.2) + vec2(0.0, -pAge * 1.1);
    vec2 warp = vec2(fbm3(fq + uTime * 0.35), fbm3(fq.yx - uTime * 0.3 + 4.0)) - 0.5;
    float n = fbm4(fq + warp * 1.6);
    float top = ss(0.30, 1.0, G.y + 0.25 * (1.0 - plunge)) * plunge;
    foam = ss(0.62 - 0.30 * top, 0.92 - 0.2 * top, n) * top * below;
    off += warp * 0.02 * foam;
  }

  // ---- resolve: refracted scene with dispersion ----
  vec2 offUv = vec2(off.x / aspect, off.y);
  vec2 p = uv + offUv;
  vec3 col = vec3(scn(p + vec2(chroma.x / aspect, chroma.y)).r, scn(p).g, scn(p - vec2(chroma.x / aspect, chroma.y)).b);
  if (haze > 0.003) {
    // 9-tap golden-angle disc blur of the scene target (damp-glass soft focus).
    vec2 rad = (1.2 + 3.4 * haze) * uDpr / uRes;
    vec3 b = col * 0.16;
    for (int i = 0; i < 8; i++) {
      float fi = float(i);
      float ang = fi * 2.39996 + 0.6;
      b += scn(p + vec2(cos(ang), sin(ang)) * sqrt((fi + 0.5) / 8.0) * rad) * 0.105;
    }
    col = mix(col, b, ss(0.0, 0.6, haze));
    col = mix(col, col * 0.96 + hiCol * 0.05, haze * 0.6);   // scattered veil
  }
  col *= 1.0 - clamp(dark, 0.0, 0.85);
  col += col * cau * 0.55 + glintCol * (cau * 0.06 + glint);
  col += hiCol * hi + col * glow * 0.6 + add;
  if (plunge > 0.001) {
    vec3 airLight = toneL(uAmb * 1.5 + uKeyCol * 0.35 + vec3(0.03));
    vec3 rimCol = mix(airLight, vec3(0.92, 0.98, 1.0) * (0.35 + 0.65 * keyLum), 0.5);
    col = mix(col, col * 1.04 + airLight * 0.05, body * below);
    col += rimCol * rim * 0.42 * below + hiCol * bHi * 0.75 * below;
    vec3 foamCol = toneL(uAmb * 1.9 + uKeyCol * 0.55 + vec3(0.05));
    col = mix(col, foamCol * (0.85 + 0.25 * vn(G * 40.0 + uTime * 0.5)), clamp(foam, 0.0, 0.92));
  }

  // finish() tail: pane-glued vignette + dither.
  col *= mix(0.80, 1.0, ss(0.86, 0.28, length((uv - vec2(0.5, 0.52)) * vec2(1.0, 0.92))));
  col += (hash21(gl_FragCoord.xy + fract(uTime * 7.0)) - 0.5) / 255.0;
  fragColor = vec4(clamp(col, 0.0, 1.0), 1.0);
}
`;
