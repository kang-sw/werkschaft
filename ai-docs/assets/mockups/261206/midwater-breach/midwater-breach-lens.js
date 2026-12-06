// Dynamic waterline-breach midwater — lens (glass) pass.
//
// Full-screen pass (FS_QUAD_VERT) that reads the world scene target and draws
// everything that happens ON the dome-port glass, so every effect refracts the
// live sky, ocean and water behind it:
//   * the optical meniscus where the wave meets the glass (refractive rim with
//     curved thickness, chromatic dispersion, specular sky rim, dark under-lip)
//   * lens water (uWater): NO drawn drop shapes. The simulated water
//     (midwater-breach-sim.js) is splatted into a metaball heightfield
//     (midwater-breach-water.js); here its iso-surface becomes a contact-angle
//     dome h, and the normal N = normalize(-dh/dx, -dh/dy, 1) from a Sobel
//     finite difference alone drives refraction, rim dispersion, grazing
//     Fresnel and key-light glints. A damp-glass soft focus clears inside the
//     water and along the wiped tracks and dries to zero.
//   * emerge (uBreach.y): white-water lace on the descending line
//   * plunge (uBreach.z): multi-scale rising refractive air bubbles, turbulent
//     aeration cloud, a lens shockwave with a chromatic pulse
//   * production finish(): pane-glued vignette and dither (moved here from the
//     scene pass, which outputs tonemapped colour only)
//
// PORT: change the import paths to "./shader-common.ts" / "./shader-midwater.ts".
import { GL3_COMMON_HEADER, GL3_FRAG_HELPERS } from "./engine/companion-stage/shader-common.js";
import { BREACH_UNIFORMS, BREACH_WAVES } from "./midwater-breach-shader.js";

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

export const BREACH_LENS_FRAG = GL3_COMMON_HEADER + GL3_FRAG_HELPERS + BREACH_UNIFORMS + BREACH_WAVES + BUBBLES + `
uniform sampler2D uScene;
uniform sampler2D uField;   // R: metaball sum, G: radius-weighted sum (x R_NORM)
uniform sampler2D uTrail;   // R: wipe stamp time, G: sheen stamp time (/ TIME_NORM)
uniform vec4 uWater;        // x: sim time s, y: wet (0 = skip), z: damp haze, w: field decode scale
uniform vec4 uWaterTex;     // xy: field texel (uv), z: iso, w: TIME_NORM
out vec4 fragColor;
// Cubic B-spline field fetch (4 bilinear taps): a C2 field, so the finite
// differences below give crease-free normals even under a drop's strong
// minification (plain bilinear taps would print texel-diagonal starbursts).
vec2 lwTex(vec2 fuv){
  vec2 sz = 1.0 / uWaterTex.xy, st = fuv * sz - 0.5, i = floor(st), f = st - i;
  vec2 f2 = f * f, f3 = f2 * f;
  vec2 w0 = (1.0 - 3.0 * f + 3.0 * f2 - f3) / 6.0, w1 = (4.0 - 6.0 * f2 + 3.0 * f3) / 6.0;
  vec2 w2 = (1.0 + 3.0 * f + 3.0 * f2 - 3.0 * f3) / 6.0, w3 = f3 / 6.0;
  vec2 s0 = w0 + w1, s1 = w2 + w3;
  vec2 c0 = (i - 0.5 + w1 / s0) / sz, c1 = (i + 1.5 + w3 / s1) / sz;
  vec2 t = s0.y * (s0.x * texture(uField, c0).rg + s1.x * texture(uField, vec2(c1.x, c0.y)).rg)
         + s1.y * (s0.x * texture(uField, vec2(c0.x, c1.y)).rg + s1.x * texture(uField, c1).rg);
  return t / uWater.w;
}
// Contact-angle dome over the iso-surface; height scales with the local drop
// radius, so every drop keeps the same contact angle at any size.
float lwH(vec2 fuv, out float F, out float rl){
  vec2 t = lwTex(fuv);
  F = t.x;
  rl = t.x > 1e-3 ? t.y * 0.04 / t.x : 0.0;
  float iso = uWaterTex.z;
  // Saturating profile: where kernels overlap (lobes, tails, merges) the dome
  // tops out smoothly instead of stacking bumps, so one drop is one lens.
  float fn = max(t.x - iso, 0.0) / max(1e-4, 1.0 - iso);
  return pow(1.0 - exp(-1.7 * fn), 0.6) * rl * 0.85;
}
float lwH(vec2 fuv){ float F, rl; return lwH(fuv, F, rl); }
vec3 scn(vec2 uv){ return texture(uScene, clamp(uv, 0.5 / uRes, 1.0 - 0.5 / uRes)).rgb; }
// Lens-water minification: the scene target carries mipmaps while the glass is
// wet, so a tiny inverted image is filtered instead of aliasing (lod 0 = scn).
vec3 scnL(vec2 uv, float lod){ return textureLod(uScene, clamp(uv, 0.5 / uRes, 1.0 - 0.5 / uRes), lod).rgb; }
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

  // ---- emerge: white-water lace riding the descending line ----
  if (emerge > 0.001) {
    float lace = fbm4(vec2(G.x * 14.0 - uTime * 0.4, dL * 0.08 + uTime * 0.9));
    float laceBand = exp(-pow((dL - 0.6 * W) / (2.2 * W), 2.0)) * lineVisible;
    add += hiCol * ss(0.52, 0.78, lace) * laceBand * emerge * 0.85;
    float spray = step(0.985, hash21(floor(gl_FragCoord.xy / (2.0 * uDpr)) + floor(eAge * 14.0)));
    add += hiCol * spray * ss(4.0 * W, 0.0, dL) * above * emerge * ss(0.0, 0.2, 1.0 - eAge) * 0.8;
  }

  // ---- lens water: pure grad(h) optics of the simulated heightfield ----
  float haze = 0.0, fres = 0.0, glint = 0.0, wLod = 0.0, sheen = 0.0;
  vec3 glintCol = vec3(0.0);
  if (uWater.y > 0.5) {
    float m = ss(1.0, 4.0, dL);                   // only the glass above the waterline
    vec2 tx = uWaterTex.xy;
    vec2 tr = texture(uTrail, uv).rg * uWaterTex.w;
    float now = uWater.x + 0.05, dry = 1.0 - ss(3.0, 4.6, uWater.x);
    float wipe = tr.x > 0.0 ? (1.0 - ss(0.0, 3.2, now - tr.x)) * dry : 0.0;
    // Residual film behind a slide: microns thick, so it bends nothing; it
    // only glazes the clean track with a faint sky sheen (stamp edges are
    // "older", so the glaze has a soft profile and narrows as it dries).
    sheen = tr.y > 0.0 ? (1.0 - ss(0.0, 2.2, now - tr.y)) * dry * m : 0.0;
    float F0 = lwTex(uv).x, body = 0.0;
    vec3 N = vec3(0.0, 0.0, 1.0);
    if (F0 > 0.004) {                           // dry glass skips the stencil
      float rl0;
      lwH(uv, F0, rl0);
      // 3x3 Sobel finite difference of h over one field texel.
      float a00 = lwH(uv + vec2(-tx.x, -tx.y)), a10 = lwH(uv + vec2(0.0, -tx.y)), a20 = lwH(uv + vec2(tx.x, -tx.y));
      float a01 = lwH(uv + vec2(-tx.x, 0.0)), a21 = lwH(uv + vec2(tx.x, 0.0));
      float a02 = lwH(uv + vec2(-tx.x, tx.y)), a12 = lwH(uv + vec2(0.0, tx.y)), a22 = lwH(uv + vec2(tx.x, tx.y));
      vec2 dG = vec2(tx.x * aspect, tx.y);        // one field texel in glass units
      float gx = ((a20 + 2.0 * a21 + a22) - (a00 + 2.0 * a01 + a02)) / (8.0 * dG.x);
      float gy = ((a02 + 2.0 * a12 + a22) - (a00 + 2.0 * a10 + a20)) / (8.0 * dG.y);
      N = normalize(vec3(-gx, -gy, 1.0));
      float tilt = length(N.xy);
      body = ss(uWaterTex.z, uWaterTex.z * 2.5, F0);   // inside the water
      // Refraction: a plano-convex drop shows a minified, inverted scene.
      vec2 wOff = -N.xy * (0.045 + 1.5 * rl0) * m;
      off += wOff;
      vec2 wq = (uv + vec2(wOff.x / aspect, wOff.y)) * uRes;   // water-only sample point (px)
      wLod = clamp(0.5 * log2(max(dot(dFdx(wq), dFdx(wq)), dot(dFdy(wq), dFdy(wq)))) - 0.25, 0.0, 3.0);
      // <= 1 px dispersion, steepest rims only (the image inside is minified).
      vec2 wc = wOff * 0.02 * ss(0.6, 0.95, tilt);
      chroma += wc * min(1.0, uDpr / uRes.y / max(length(wc), 1e-6));
      // Grazing Schlick Fresnel (sky) and a crisp key-light glint, only where N tilts.
      fres = 0.98 * pow(1.0 - N.z, 5.0) * m;
      vec3 L = normalize(vec3(-0.45 + 0.5 * clamp(uKeyDir.x, -1.0, 1.0), 0.5 + 0.3 * max(uKeyDir.y, 0.0), 0.62));
      float nh = max(dot(N, normalize(L + vec3(0.0, 0.0, 1.0))), 0.0);
      glint = (pow(nh, 1100.0) * 0.9 + pow(nh, 90.0) * 0.03) * ss(0.05, 0.2, tilt) * m;
      glintCol = mix(vec3(1.0), toneL(uKeyCol * 2.4 + uAmb * 0.5), 0.5) * (0.30 + 0.70 * keyLum);
    }
    // Damp glass: soft focus everywhere wet, crisp inside water and wiped tracks.
    haze = uWater.z * (1.0 - body) * (1.0 - wipe) * m;
    vec2 mq = G * 130.0;
    off += (vec2(vn(mq), vn(mq + 3.7)) - 0.5) * 0.0012 * haze;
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
  vec2 cq = vec2(chroma.x / aspect, chroma.y);
  vec3 col = vec3(scnL(p + cq, wLod).r, scnL(p, wLod).g, scnL(p - cq, wLod).b);
  if (haze > 0.003) {
    // 9-tap golden-angle disc blur of the scene target (damp-glass soft focus).
    vec2 rad = (0.8 + 2.2 * haze) * uDpr / uRes;
    vec3 b = col * 0.16;
    for (int i = 0; i < 8; i++) {
      float fi = float(i);
      float ang = fi * 2.39996 + 0.6;
      b += scn(p + vec2(cos(ang), sin(ang)) * sqrt((fi + 0.5) / 8.0) * rad) * 0.105;
    }
    col = mix(col, b, ss(0.0, 0.5, haze));
    col = mix(col, col * 0.97 + hiCol * 0.04, haze * 0.5);   // scattered veil
  }
  col += hiCol * (clamp(fres * 0.22, 0.0, 0.26) + 0.035 * sheen * sheen) + glintCol * glint;   // reflection only adds light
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
