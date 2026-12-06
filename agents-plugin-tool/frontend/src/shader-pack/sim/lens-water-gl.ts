import { MAX_KERNELS, MAX_SEGS, FILM_END, TIME_NORM } from "./lens-water-sim.ts";
import type { LensWaterSim } from "./lens-water-sim.ts";

interface Target { tex: WebGLTexture | null; fbo: WebGLFramebuffer | null }
interface Program { p: WebGLProgram; u: Record<string, WebGLUniformLocation | null> }

export const FIELD8_SCALE = 0.25;
const FIELD_MAX = 512;

const SPLAT_VERT = `#version 300 es
layout(location = 0) in vec4 aK;   // x, y (glass G), support radius (G), amplitude
layout(location = 1) in vec2 aR;   // x: drop radius / R_NORM
uniform float uAspect;
uniform vec2 uMinR;                // 2.2 field texels in G (micro-beads stay smooth domes)
out vec2 vQ;
out vec3 vA;
void main(){
  vec2 c = vec2(float(gl_VertexID & 1), float(gl_VertexID >> 1)) * 2.0 - 1.0;
  float R = max(aK.z, uMinR.x);
  vQ = c;
  vA = vec3(aK.w * (aK.z * aK.z) / (R * R), aR.x, 0.0);   // widened specks keep their volume
  vec2 G = aK.xy + c * R;
  gl_Position = vec4(G.x / uAspect * 2.0 - 1.0, G.y * 2.0 - 1.0, 0.0, 1.0);
}`;

const SPLAT_FRAG = `#version 300 es
precision highp float;
in vec2 vQ;
in vec3 vA;
uniform float uScale;
out vec4 o;
void main(){
  float d = length(vQ);
  if (d >= 1.0) discard;
  float e = 1.0 - d;
  float w = e * e * e * (1.0 + 3.0 * d) * vA.x;      // Wendland C2, compact support
  o = vec4(w, w * vA.y, 0.0, 0.0) * uScale;
}`;

const QUAD_VERT = `#version 300 es
void main(){ vec2 p = vec2(float((gl_VertexID << 1) & 2), float(gl_VertexID & 2)); gl_Position = vec4(p * 2.0 - 1.0, 0.0, 1.0); }`;

// Draining sheet (0..FILM_END s): uneven thickness that thins below the iso
// level in organic dewetting holes, a front receding from the top with
// Rayleigh-Taylor finger lobes and a capillary ridge riding that front.
const FILM_FRAG = `#version 300 es
precision highp float;
uniform vec2 uFieldRes;
uniform float uAspect;
uniform vec4 uFilm;   // x: t s, y: seed, z: waterline (G), w: scale
out vec4 o;
float h21(vec2 p){ p = fract(p * vec2(234.34, 435.345)); p += dot(p, p + 34.23); return fract(p.x * p.y); }
float vn(vec2 p){ vec2 i = floor(p), f = fract(p), u = f * f * (3.0 - 2.0 * f);
  return mix(mix(h21(i), h21(i + vec2(1, 0)), u.x), mix(h21(i + vec2(0, 1)), h21(i + vec2(1, 1)), u.x), u.y); }
float fbm(vec2 p){ return 0.5 * vn(p) + 0.3 * vn(p * 2.03 + 3.1) + 0.2 * vn(p * 4.11 + 7.7); }
void main(){
  vec2 G = gl_FragCoord.xy / uFieldRes * vec2(uAspect, 1.0);
  float t = uFilm.x, sd = uFilm.y * 37.0;
  float fing = 0.6 * vn(vec2(G.x * 9.0, sd)) + 0.4 * vn(vec2(G.x * 23.0, sd + 3.0));
  float front = 1.06 - pow(t, 1.2) * 1.3 - 0.13 * pow(fing, 2.2) * min(t * 3.0, 1.0)
              + 0.012 * (vn(vec2(G.x * 57.0, sd + 9.0)) - 0.5);
  float below = front - G.y;
  float inSheet = smoothstep(0.0, 0.02, below) * smoothstep(uFilm.z - 0.01, uFilm.z + 0.02, G.y);
  if (inSheet <= 0.0) { o = vec4(0.0); return; }
  vec2 fp = vec2(G.x * 6.5, G.y * 3.2 + t * 2.4);
  vec2 wq = vec2(fbm(fp + sd), fbm(fp.yx + sd + 5.0)) - 0.5;
  float n = fbm(fp + wq * 1.4 + sd * 0.5);
  float n2 = vn(G * vec2(29.0, 17.0) + vec2(0.0, t * 5.0) + sd);
  float level = 0.40 * (1.0 - smoothstep(0.0, 0.62, t)) * (0.8 + 0.4 * smoothstep(1.0, 0.0, G.y));
  float ridge = exp(-pow(below / 0.022 - 1.0, 2.0)) * 0.30 * (1.0 - smoothstep(0.25, ${FILM_END.toFixed(2)}, t)) * fing;
  float F = (level * (0.35 + 1.05 * n + 0.25 * n2) + ridge) * inSheet;
  float rad = mix(0.008, 0.016, smoothstep(0.0, 0.3, ridge));   // film thickness weight (x R_NORM)
  o = vec4(F, F * rad / 0.04, 0.0, 0.0) * uFilm.w;
}`;

// Wiped track: capsule from the drop's last stamp to where it is now.
const TRAIL_VERT = `#version 300 es
layout(location = 0) in vec4 aS;   // x0, y0, x1, y1 (G)
layout(location = 1) in vec4 aP;   // wipe radius, sheen radius, stamp time (norm), edge age (norm)
uniform float uAspect;
uniform float uMinR;               // 2 field texels in G: no texel-square stamps
out vec2 vG;
flat out vec4 vS;
flat out vec4 vP;
void main(){
  vec2 c = vec2(float(gl_VertexID & 1), float(gl_VertexID >> 1)) * 2.0 - 1.0;
  vec2 a = aS.xy, b = aS.zw, d = b - a;
  float l = length(d);
  vec2 u = l > 1e-6 ? d / l : vec2(0.0, -1.0), v = vec2(-u.y, u.x);
  vP = vec4(max(aP.x, uMinR), max(aP.y, uMinR * 0.5), aP.zw);
  float R = vP.x * 1.05 + 0.002;
  vG = (a + b) * 0.5 + u * c.x * (l * 0.5 + R) + v * c.y * R;
  vS = aS;
  gl_Position = vec4(vG.x / uAspect * 2.0 - 1.0, vG.y * 2.0 - 1.0, 0.0, 1.0);
}`;

const TRAIL_FRAG = `#version 300 es
precision highp float;
in vec2 vG;
flat in vec4 vS;
flat in vec4 vP;
out vec4 o;
void main(){
  vec2 a = vS.xy, ba = vS.zw - vS.xy, pa = vG - a;
  float k = clamp(dot(pa, ba) / max(dot(ba, ba), 1e-10), 0.0, 1.0);
  float d = length(pa - ba * k);
  if (d >= vP.x) discard;
  float wipe = vP.z - vP.w * pow(d / vP.x, 2.0);
  float sheen = d < vP.y ? vP.z - vP.w * 2.6 * pow(d / vP.y, 2.0) : 0.0;   // edge ~2.3 s "older": smooth film profile
  o = vec4(max(wipe, 1e-3), max(sheen, 0.0), 0.0, 0.0);
}`;

function build(gl: WebGL2RenderingContext, vs: string, fs: string): Program {
  const p = gl.createProgram();
  if (!p) throw new Error("lens water program allocation failed");
  try {
    for (const [type, src] of [[gl.VERTEX_SHADER, vs], [gl.FRAGMENT_SHADER, fs]] as const) {
      const s = gl.createShader(type);
      if (!s) throw new Error("lens water shader allocation failed");
      try {
        gl.shaderSource(s, src);
        gl.compileShader(s);
        if (!gl.getShaderParameter(s, gl.COMPILE_STATUS)) throw new Error(gl.getShaderInfoLog(s) ?? "lens water shader failed");
        gl.attachShader(p, s);
      } finally { gl.deleteShader(s); }
    }
    gl.linkProgram(p);
    if (!gl.getProgramParameter(p, gl.LINK_STATUS)) throw new Error(gl.getProgramInfoLog(p) ?? "lens water link failed");
    const u: Record<string, WebGLUniformLocation | null> = {};
    const n = gl.getProgramParameter(p, gl.ACTIVE_UNIFORMS);
    for (let i = 0; i < n; i++) { const name = gl.getActiveUniform(p, i)!.name; u[name] = gl.getUniformLocation(p, name); }
    return { p, u };
  } catch (error) { gl.deleteProgram(p); throw error; }
}

export function createLensWaterGL(gl: WebGL2RenderingContext) {
  const floatOk = !!(gl.getExtension("EXT_color_buffer_float") || gl.getExtension("EXT_color_buffer_half_float"));
  let half = floatOk;
  const field: Target = { tex: null, fbo: null }, trail: Target = { tex: null, fbo: null };
  let fw = 0, fh = 0, aspect = 1, drained = 0, lastW = 0, lastH = 0;
  const textures: [WebGLTexture | null, WebGLTexture | null] = [null, null];
  let progs: { splat: Program; film: Program; trail: Program } | null = null;
  const infoData: [number, number, number, number] = [1, 1, half ? 1 : FIELD8_SCALE, TIME_NORM];
  const kernelData = new Float32Array(MAX_KERNELS * 6);
  let kBuf: WebGLBuffer | null = null, sBuf: WebGLBuffer | null = null;
  let kVao: WebGLVertexArrayObject | null = null, sVao: WebGLVertexArrayObject | null = null, quadVao: WebGLVertexArrayObject | null = null;

  function alloc(t: Target) {
    t.tex ??= gl.createTexture();
    t.fbo ??= gl.createFramebuffer();
    if (!t.tex || !t.fbo) throw new Error("Lens water target allocation failed");
    gl.bindTexture(gl.TEXTURE_2D, t.tex);
    if (half) gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA16F, fw, fh, 0, gl.RGBA, gl.HALF_FLOAT, null);
    else gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA8, fw, fh, 0, gl.RGBA, gl.UNSIGNED_BYTE, null);
    for (const [k, v] of [[gl.TEXTURE_MIN_FILTER, gl.LINEAR], [gl.TEXTURE_MAG_FILTER, gl.LINEAR], [gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE], [gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE]] as const) gl.texParameteri(gl.TEXTURE_2D, k, v);
    gl.bindTexture(gl.TEXTURE_2D, null);
    gl.bindFramebuffer(gl.FRAMEBUFFER, t.fbo);
    gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, t.tex, 0);
    const ok = gl.checkFramebufferStatus(gl.FRAMEBUFFER) === gl.FRAMEBUFFER_COMPLETE;
    if (ok) { gl.clearColor(0, 0, 0, 0); gl.clear(gl.COLOR_BUFFER_BIT); }
    gl.bindFramebuffer(gl.FRAMEBUFFER, null);
    return ok;
  }

  // Half-res, capped at FIELD_MAX on the long side, square texels in G.
  function ensure(w: number, h: number) {
    lastW = w; lastH = h;
    const s = Math.min(0.5, FIELD_MAX / Math.max(w, h));
    const nw = Math.max(8, Math.round(w * s)), nh = Math.max(8, Math.round(h * s));
    aspect = w / h;
    if (field.tex && nw === fw && nh === fh) return false;
    fw = nw; fh = nh;
    if (!(alloc(field) && alloc(trail))) {
      if (!half) throw new Error("Lens water targets incomplete");
      half = false;
      if (!(alloc(field) && alloc(trail))) throw new Error("Lens water fallback targets incomplete");
    }
    infoData[0] = 1 / fw; infoData[1] = 1 / fh; infoData[2] = half ? 1 : FIELD8_SCALE;
    drained = 0;   // new trail target: restamp the whole history
    if (!progs) init();
    return true;
  }

  function init() {
    const made: Program[] = [];
    try {
      const splat = build(gl, SPLAT_VERT, SPLAT_FRAG); made.push(splat);
      const film = build(gl, QUAD_VERT, FILM_FRAG); made.push(film);
      const trail = build(gl, TRAIL_VERT, TRAIL_FRAG); made.push(trail);
      progs = { splat, film, trail };
    } catch (error) { for (const p of made) gl.deleteProgram(p.p); throw error; }
    kBuf = gl.createBuffer(); sBuf = gl.createBuffer();
    kVao = gl.createVertexArray();
    if (!kBuf || !sBuf || !kVao) throw new Error("Lens water buffer allocation failed");
    gl.bindVertexArray(kVao);
    gl.bindBuffer(gl.ARRAY_BUFFER, kBuf);
    gl.bufferData(gl.ARRAY_BUFFER, kernelData.byteLength, gl.DYNAMIC_DRAW);
    gl.enableVertexAttribArray(0); gl.vertexAttribPointer(0, 4, gl.FLOAT, false, 24, 0); gl.vertexAttribDivisor(0, 1);
    gl.enableVertexAttribArray(1); gl.vertexAttribPointer(1, 2, gl.FLOAT, false, 24, 16); gl.vertexAttribDivisor(1, 1);
    sVao = gl.createVertexArray();
    if (!sVao) throw new Error("Lens water vertex array allocation failed");
    gl.bindVertexArray(sVao);
    gl.bindBuffer(gl.ARRAY_BUFFER, sBuf);
    // Reserve the complete bounded trail stream before live frames.
    gl.bufferData(gl.ARRAY_BUFFER, MAX_SEGS * 8 * Float32Array.BYTES_PER_ELEMENT, gl.STREAM_DRAW);
    gl.enableVertexAttribArray(0); gl.vertexAttribPointer(0, 4, gl.FLOAT, false, 32, 0); gl.vertexAttribDivisor(0, 1);
    gl.enableVertexAttribArray(1); gl.vertexAttribPointer(1, 4, gl.FLOAT, false, 32, 16); gl.vertexAttribDivisor(1, 1);
    quadVao = gl.createVertexArray();
    if (!quadVao) throw new Error("Lens water quad allocation failed");
    gl.bindVertexArray(null);
    gl.bindBuffer(gl.ARRAY_BUFFER, null);
  }

  return {
    ensure,
    get textures(): [WebGLTexture | null, WebGLTexture | null] {
      textures[0] = field.tex; textures[1] = trail.tex; return textures;
    },
    // Lens-composite uniforms: [1/fw, 1/fh, decode scale, TIME_NORM].
    info: () => infoData,
    restampAll() { drained = 0; },
    clearTrail() {
      if (!trail.fbo) return;
      gl.bindFramebuffer(gl.FRAMEBUFFER, trail.fbo);
      gl.clearColor(0, 0, 0, 0); gl.clear(gl.COLOR_BUFFER_BIT);
      gl.bindFramebuffer(gl.FRAMEBUFFER, null);
      drained = 0;
    },
    // Render both targets for the current sim state; lineY = waterline (G).
    render(sim: LensWaterSim, lineY: number, counters?: { drawCalls: number; waterUploads: number }) {
      if (!progs) init();
      const programs = progs!;
      const scale = half ? 1 : FIELD8_SCALE;
      gl.disable(gl.DEPTH_TEST); gl.disable(gl.SCISSOR_TEST); gl.disable(gl.CULL_FACE);
      gl.viewport(0, 0, fw, fh);
      gl.enable(gl.BLEND);
      // waterField: clear, then additive metaball sum.
      gl.bindFramebuffer(gl.FRAMEBUFFER, field.fbo);
      gl.clearColor(0, 0, 0, 0); gl.clear(gl.COLOR_BUFFER_BIT);
      gl.blendEquation(gl.FUNC_ADD); gl.blendFunc(gl.ONE, gl.ONE);
      if (sim.time < FILM_END) {
        const f = programs.film;
        gl.useProgram(f.p);
        gl.uniform2f(f.u.uFieldRes!, fw, fh); gl.uniform1f(f.u.uAspect!, aspect);
        gl.uniform4f(f.u.uFilm!, sim.time, sim.seedUnit ?? 0, lineY, scale);
        gl.bindVertexArray(quadVao);
        gl.drawArrays(gl.TRIANGLES, 0, 3);
        if (counters) counters.drawCalls++;
      }
      const n = sim.kernels(kernelData);
      if (n) {
        const s = programs.splat;
        gl.useProgram(s.p);
        gl.uniform1f(s.u.uAspect!, aspect); gl.uniform2f(s.u.uMinR!, 2.2 / fh, 0); gl.uniform1f(s.u.uScale!, scale);
        gl.bindBuffer(gl.ARRAY_BUFFER, kBuf);
        gl.bufferSubData(gl.ARRAY_BUFFER, 0, kernelData, 0, n * 6);
        if (counters) counters.waterUploads++;
        gl.bindVertexArray(kVao);
        gl.drawArraysInstanced(gl.TRIANGLE_STRIP, 0, 4, n);
        if (counters) counters.drawCalls++;
      }
      // trail: MAX-blend new stamps only (whole history after a re-allocation).
      const total = sim.segCount;
      if (total < drained) drained = 0;
      if (total > drained) {
        const t = programs.trail;
        gl.bindFramebuffer(gl.FRAMEBUFFER, trail.fbo);
        if (drained === 0) { gl.clearColor(0, 0, 0, 0); gl.clear(gl.COLOR_BUFFER_BIT); }
        gl.blendEquation(gl.MAX);
        gl.useProgram(t.p);
        gl.uniform1f(t.u.uAspect!, aspect); gl.uniform1f(t.u.uMinR!, 2.0 / fh);
        gl.bindBuffer(gl.ARRAY_BUFFER, sBuf);
        gl.bufferSubData(gl.ARRAY_BUFFER, 0, sim.segments, drained * 8, (total - drained) * 8);
        if (counters) counters.waterUploads++;
        gl.bindVertexArray(sVao);
        gl.drawArraysInstanced(gl.TRIANGLE_STRIP, 0, 4, total - drained);
        if (counters) counters.drawCalls++;
        drained = total;
      }
      gl.blendEquation(gl.FUNC_ADD);
      gl.disable(gl.BLEND);
      gl.bindVertexArray(null);
      gl.bindBuffer(gl.ARRAY_BUFFER, null);
      gl.bindFramebuffer(gl.FRAMEBUFFER, null);
    },
    onContextLost() {
      field.tex = trail.tex = null; field.fbo = trail.fbo = null;
      kBuf = sBuf = null; kVao = sVao = quadVao = null;
      progs = null; fw = fh = drained = 0;
    },
    onContextRestored() {
      half = !!(gl.getExtension("EXT_color_buffer_float") || gl.getExtension("EXT_color_buffer_half_float"));
      if (lastW && lastH) ensure(lastW, lastH);
    },
    estimateBytes(w: number, h: number) { return estimateLensWaterBytes(w, h, half ? "RGBA16F" : "RGBA8"); },
    dispose() {
      for (const t of [field, trail]) { if (t.fbo) gl.deleteFramebuffer(t.fbo); if (t.tex) gl.deleteTexture(t.tex); t.fbo = null; t.tex = null; }
      if (progs) for (const k of Object.keys(progs) as Array<keyof typeof progs>) gl.deleteProgram(progs[k].p);
      for (const b of [kBuf, sBuf]) if (b) gl.deleteBuffer(b);
      for (const v of [kVao, sVao, quadVao]) if (v) gl.deleteVertexArray(v);
      progs = null; fw = fh = 0;
    },
  };
}

/** Two half-resolution color targets; vertex buffers are separately bounded. */
export function estimateLensWaterBytes(width: number, height: number, format: "RGBA16F" | "RGBA8" = "RGBA16F"): number {
  const scale = Math.min(0.5, FIELD_MAX / Math.max(width, height));
  const w = Math.max(8, Math.round(width * scale)), h = Math.max(8, Math.round(height * scale));
  return w * h * (format === "RGBA16F" ? 8 : 4) * 2;
}
