// Dynamic waterline-breach midwater — lens (glass) pass.
//
// Full-screen pass (FS_QUAD_VERT) that reads the world scene target and draws
// everything that happens ON the dome-port glass, so every effect refracts the
// live sky, ocean and water behind it:
//   * the optical meniscus where the wave meets the glass (refractive rim with
//     curved thickness, chromatic dispersion, specular sky rim, dark under-lip)
//   * emerge (uBreach.y): water-sheet runoff, refractive droplets that slide
//     under gravity with wet trails and evaporate, white-water edge on the line
//   * plunge (uBreach.z): multi-scale rising refractive air bubbles, turbulent
//     aeration cloud, a lens shockwave with a chromatic pulse
//   * production finish(): pane-glued vignette and dither (moved here from the
//     scene pass, which outputs tonemapped colour only)
//
// PORT: change the import paths to "./shader-common.ts" / "./shader-midwater.ts".
import { GL3_COMMON_HEADER, GL3_FRAG_HELPERS } from "./engine/companion-stage/shader-common.js";
import { BREACH_UNIFORMS, BREACH_WAVES } from "./midwater-breach-shader.js";

const DROPS = `
// Droplets in glass space G (pane heights). Columns break free after a random
// delay and slide (stick-slip, accelerating); each drop leaves a thin wet trail
// back to where the sheet left it. life shrinks the radius (evaporation).
void bwDrops(vec2 G, float cell, float seed, float age, float life, float front, float dens,
             inout vec2 off, inout float dark, inout float hi, inout float glow){
  vec2 uv = G / cell;
  float column = floor(uv.x);
  float hc = hash21(vec2(column, seed));
  float delay = 0.25 + 1.1 * hash21(vec2(column, seed + 1.3));
  float s = max(age - delay, 0.0);
  float slide = s * s * (0.25 + 0.9 * hc) * (0.05 / cell);
  uv.y += slide;
  vec2 c = floor(uv), f = fract(uv);
  for (int k = 0; k < 2; k++) {
    vec2 cc = c - vec2(0.0, float(k));
    float h = hash21(cc + seed * 7.0);
    // Clustered coverage: drops bead in patches where the sheet tore first.
    float patchD = dens * (0.25 + 1.1 * ss(0.30, 0.75, vn((cc + 0.5) * cell * 5.0 + seed)));
    if (h > patchD) continue;
    vec2 ctr = vec2(0.30 + 0.40 * hash21(cc + seed + 3.1), 0.30 + 0.40 * hash21(cc + seed + 5.7));
    if ((cc.y + ctr.y - slide) * cell < front) continue;   // the sheet has not drained here yet
    float r = mix(0.08, 0.24, pow(hash21(cc + seed + 9.2), 1.6)) * life;  // fits its cell: no clipping
    if (r < 0.02) continue;
    vec2 dv = f + vec2(0.0, float(k)) - ctr;
    vec2 e = dv / vec2(r, r * (1.0 + 0.25 * min(slide, 1.0)));
    float rr = length(e);
    if (rr < 1.0) {
      // Plano-convex water lens: an inverted, wide-angle image of the scene.
      float dome = sqrt(1.0 - rr * rr);
      off += -e * r * cell * 2.2 * (0.55 + 0.45 * dome);
      dark = max(dark, ss(0.78, 1.0, rr) * 0.38);
      hi += ss(0.26, 0.0, length(e - vec2(-0.30, 0.42))) * 0.75 + ss(0.90, 0.99, rr) * ss(0.3, 0.9, e.y) * 0.18;
      glow += ss(0.70, 0.0, length(e - vec2(0.08, -0.50))) * 0.22;
    }
    float trail = min(slide, 2.0);
    if (dv.y > 0.0 && dv.y < trail) {
      float w = r * 0.34 * (1.0 - 0.5 * dv.y / max(trail, 1e-3));
      float tx = dv.x / max(w, 1e-3);
      if (abs(tx) < 1.0) {
        float fade = 1.0 - ss(0.4, 1.0, dv.y / max(trail, 1e-3));
        off.x += -tx * w * cell * 1.2 * fade;
        dark = max(dark, ss(0.55, 1.0, abs(tx)) * 0.22 * fade);
        hi += (1.0 - abs(tx)) * 0.06 * fade;
      }
    }
  }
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

  // ---- emerge: sheet runoff, droplets, white-water edge ----
  if (emerge > 0.001) {
    float front = 1.08 - pow(eAge, 0.85) * 1.75;
    // Draining film front: gravity fingers (irregular, sharper downward lobes).
    float fsd = uBreachT.z * 13.0;
    float fing = vn(vec2(G.x * 11.0, fsd)) * 0.6 + vn(vec2(G.x * 27.0, fsd + 3.0)) * 0.4;
    front -= 0.09 * pow(fing, 2.2) * min(eAge * 2.5, 1.0);
    front += 0.012 * (vn(vec2(G.x * 60.0, fsd + 9.0)) - 0.5);
    float sheetFade = (1.0 - ss(0.6, 1.5, eAge)) * min(emerge * 1.6, 1.0);
    float sheet = ss(0.0, 0.03, front - G.y) * above * sheetFade;
    if (sheet > 0.0) {
      vec2 fp = vec2(G.x * 34.0, G.y * 5.0 + eAge * 9.0);
      float n0 = vn(fp), nx = vn(fp + vec2(0.35, 0.0)), ny = vn(fp + vec2(0.0, 0.35));
      off += vec2(nx - n0, (ny - n0) * 0.5) * 0.022 * sheet;
      hi += ss(0.80, 0.97, vn(fp * vec2(1.6, 0.35) + 7.0)) * 0.035 * sheet;
      dark = max(dark, 0.05 * sheet);
    }
    // The film's leading edge is a thin cylindrical lens: a refractive kink with
    // a faint crest that breaks up along x, not a continuous waterline.
    float eU = (G.y - front) / 0.0035;
    float edgeA = above * sheetFade * (1.0 - ss(0.5, 1.2, eAge)) * (0.25 + 0.75 * ss(0.35, 0.7, vn(vec2(G.x * 7.0, fsd + 5.0))));
    off.y += -0.005 * eU * exp(-eU * eU * 0.5) * edgeA;
    hi += exp(-pow(eU - 0.5, 2.0)) * 0.16 * edgeA;
    dark = max(dark, exp(-pow(eU + 1.2, 2.0) * 0.6) * 0.12 * edgeA);

    float life = sqrt(ss(0.0, 0.45, emerge));
    float s = uBreachT.z * 31.0;
    vec2 dOff = vec2(0.0);
    float dDark = 0.0, dHi = 0.0, dGlow = 0.0;
    bwDrops(G, 0.085, s + 1.0, eAge, life, front, 0.42, dOff, dDark, dHi, dGlow);
    bwDrops(G, 0.045, s + 2.0, eAge, life * 0.95, front, 0.34, dOff, dDark, dHi, dGlow);
    bwDrops(G, 0.022, s + 3.0, eAge * 0.6, life * 0.9, front, 0.26, dOff, dDark, dHi, dGlow);
    float m = ss(1.0, 4.0, dL);
    off += dOff * m;
    dark = max(dark, dDark * m);
    hi += dHi * m;
    glow += dGlow * m;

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
  col *= 1.0 - clamp(dark, 0.0, 0.85);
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
