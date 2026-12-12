import { compileProgram, compileProgramSteps } from './math-utils.ts';
import { runInitSync } from './init-tasks.ts';
import type { ParallelCompile } from './init-tasks.ts';

import {NOISE_SIZE, FULLSCREEN_VERTEX, NOISE_FRAGMENT, } from './sky-shaders.ts';

export const makeProgram = compileProgram;

export function makeTarget(gl: WebGL2RenderingContext, w: number, h: number, wrapS: number, wrapT: number, halfFloat = false) {
  const tex = gl.createTexture()!;
  gl.bindTexture(gl.TEXTURE_2D, tex);
  if (halfFloat) gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA16F, w, h, 0, gl.RGBA, gl.HALF_FLOAT, null);
  else gl.texStorage2D(gl.TEXTURE_2D, 1, gl.RGBA8, w, h);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, wrapS);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, wrapT);
  gl.bindTexture(gl.TEXTURE_2D, null);
  const fbo = gl.createFramebuffer()!;
  gl.bindFramebuffer(gl.FRAMEBUFFER, fbo);
  gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, tex, 0);
  if (gl.checkFramebufferStatus(gl.FRAMEBUFFER) !== gl.FRAMEBUFFER_COMPLETE && (halfFloat || !gl.isContextLost())) {
    gl.deleteFramebuffer(fbo);
    gl.deleteTexture(tex);
    throw new Error('sky-base: render target incomplete');
  }
  return { tex, fbo, w, h, halfFloat };
}

export function makeSolid(gl: WebGL2RenderingContext, rgba: number[], wrapT: number) {
  const tex = gl.createTexture()!;
  gl.bindTexture(gl.TEXTURE_2D, tex);
  gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA8, 1, 1, 0, gl.RGBA, gl.UNSIGNED_BYTE, new Uint8Array(rgba));
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.REPEAT);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, wrapT);
  gl.bindTexture(gl.TEXTURE_2D, null);
  return tex;
}

export function buildNoise(gl: WebGL2RenderingContext, vao: WebGLVertexArrayObject | null, noiseSize = NOISE_SIZE) {
  return runInitSync(buildNoiseSteps(gl, vao, undefined, noiseSize));
}

export function* buildNoiseSteps(gl: WebGL2RenderingContext, vao: WebGLVertexArrayObject | null, parallel?: ParallelCompile | null, noiseSize = NOISE_SIZE): Generator<string, WebGLTexture, void> {
  const gen = yield* compileProgramSteps(gl, FULLSCREEN_VERTEX, NOISE_FRAGMENT, 'sky noise', parallel);
  const tex = gl.createTexture()!;
  const fbo = gl.createFramebuffer()!;
  let complete = false;
  try {
    const levels = Math.floor(Math.log2(noiseSize)) + 1;
    gl.bindTexture(gl.TEXTURE_3D, tex);
    gl.texStorage3D(gl.TEXTURE_3D, levels, gl.RGBA8, noiseSize, noiseSize, noiseSize);
    gl.texParameteri(gl.TEXTURE_3D, gl.TEXTURE_MIN_FILTER, gl.LINEAR_MIPMAP_LINEAR);
    gl.texParameteri(gl.TEXTURE_3D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
    for (const axis of [gl.TEXTURE_WRAP_S, gl.TEXTURE_WRAP_T, gl.TEXTURE_WRAP_R]) {
      gl.texParameteri(gl.TEXTURE_3D, axis, gl.REPEAT);
    }
    gl.bindTexture(gl.TEXTURE_3D, null);
    yield 'sky noise storage';
    for (let first = 0; first < noiseSize; first += 8) {
      gl.bindFramebuffer(gl.FRAMEBUFFER, fbo);
      gl.useProgram(gen.program);
      gl.bindVertexArray(vao);
      gl.viewport(0, 0, noiseSize, noiseSize);
      gl.uniform1f(gen.u.uSize!, noiseSize);
      for (let z = first; z < Math.min(first + 8, noiseSize); z++) {
        gl.framebufferTextureLayer(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, tex, 0, z);
        if (z === 0 && gl.checkFramebufferStatus(gl.FRAMEBUFFER) !== gl.FRAMEBUFFER_COMPLETE && !gl.isContextLost()) {
          throw new Error('sky-base: 3D noise layer not renderable');
        }
        gl.uniform1f(gen.u.uSlice!, (z + 0.5) / noiseSize);
        gl.drawArrays(gl.TRIANGLES, 0, 3);
      }
      gl.bindFramebuffer(gl.FRAMEBUFFER, null);
      gl.bindVertexArray(null);
      yield 'sky noise slices';
    }
    gl.bindTexture(gl.TEXTURE_3D, tex);
    gl.generateMipmap(gl.TEXTURE_3D);
    gl.bindTexture(gl.TEXTURE_3D, null);
    yield 'sky noise mipmap';
    complete = true;
    return tex;
  } finally {
    if (!complete) gl.deleteTexture(tex);
    gl.bindFramebuffer(gl.FRAMEBUFFER, null);
    gl.deleteFramebuffer(fbo);
    gl.deleteProgram(gen.program);
  }
}

export const SAVE_CAPS = ['BLEND', 'DEPTH_TEST', 'CULL_FACE', 'STENCIL_TEST', 'SCISSOR_TEST',
  'RASTERIZER_DISCARD', 'POLYGON_OFFSET_FILL', 'SAMPLE_ALPHA_TO_COVERAGE', 'SAMPLE_COVERAGE', 'DITHER'] as const;

export function saveGL(gl: WebGL2RenderingContext) {
  const s = {
    drawFb: gl.getParameter(gl.DRAW_FRAMEBUFFER_BINDING),
    readFb: gl.getParameter(gl.READ_FRAMEBUFFER_BINDING),
    viewport: gl.getParameter(gl.VIEWPORT),
    scissor: gl.getParameter(gl.SCISSOR_BOX),
    program: gl.getParameter(gl.CURRENT_PROGRAM),
    vao: gl.getParameter(gl.VERTEX_ARRAY_BINDING),
    active: gl.getParameter(gl.ACTIVE_TEXTURE),
    colorMask: gl.getParameter(gl.COLOR_WRITEMASK),
    depthMask: gl.getParameter(gl.DEPTH_WRITEMASK),
    depthFunc: gl.getParameter(gl.DEPTH_FUNC),
    caps: SAVE_CAPS.map(c => gl.isEnabled(gl[c]!)),
    tex: [] as [WebGLTexture | null, WebGLTexture | null][],
  };
  for (let unit = 0; unit < 2; unit++) {
    gl.activeTexture(gl.TEXTURE0 + unit);
    s.tex.push([gl.getParameter(gl.TEXTURE_BINDING_2D), gl.getParameter(gl.TEXTURE_BINDING_3D)]);
  }
  gl.activeTexture(s.active);
  return s;
}

export function restoreGL(gl: WebGL2RenderingContext, s: ReturnType<typeof saveGL> | null) {
  if (!s || gl.isContextLost()) return;
  for (let unit = 0; unit < 2; unit++) {
    gl.activeTexture(gl.TEXTURE0 + unit);
    gl.bindTexture(gl.TEXTURE_2D, s.tex[unit]![0]!);
    gl.bindTexture(gl.TEXTURE_3D, s.tex[unit]![1]!);
  }
  gl.activeTexture(s.active);
  gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, s.drawFb);
  gl.bindFramebuffer(gl.READ_FRAMEBUFFER, s.readFb);
  if (s.viewport) gl.viewport(s.viewport[0]!, s.viewport[1]!, s.viewport[2]!, s.viewport[3]!);
  if (s.scissor) gl.scissor(s.scissor[0]!, s.scissor[1]!, s.scissor[2]!, s.scissor[3]!);
  gl.useProgram(s.program);
  gl.bindVertexArray(s.vao);
  if (s.colorMask) gl.colorMask(s.colorMask[0]!, s.colorMask[1]!, s.colorMask[2]!, s.colorMask[3]!);
  gl.depthMask(s.depthMask);
  gl.depthFunc(s.depthFunc);
  SAVE_CAPS.forEach((c, i) => (s.caps[i]! ? gl.enable(gl[c]!) : gl.disable(gl[c]!)));
}

/** Null snapshot texture bindings whose textures the caller has deleted, so
 *  restoreGL binds null instead of a deleted handle: rebinding a deleted
 *  texture raises INVALID_OPERATION, which a later getError() reader (a
 *  shader pack upload) misreads as its own failure. Bindings for textures
 *  outside `deleted` are left intact. */
export function dropDeletedTextureBindings(s: ReturnType<typeof saveGL>, deleted: ReadonlySet<WebGLTexture>): void {
  for (const pair of s.tex) {
    if (pair[0] && deleted.has(pair[0])) pair[0] = null;
    if (pair[1] && deleted.has(pair[1])) pair[1] = null;
  }
}
