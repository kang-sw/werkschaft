
import {NOISE_SIZE, FULLSCREEN_VERTEX, NOISE_FRAGMENT, } from './sky-shaders.ts';

export function makeProgram(gl: WebGL2RenderingContext, vsSrc: string, fsSrc: string, label: string) {
  const program = gl.createProgram()!;
  const shaders = [];
  try {
    for (const [type, source] of [[gl.VERTEX_SHADER, vsSrc], [gl.FRAGMENT_SHADER, fsSrc]] as const) {
      const shader = gl.createShader(type!)!;
      shaders.push(shader);
      gl.shaderSource(shader, source);
      gl.compileShader(shader);
      if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS) && !gl.isContextLost()) {
        throw new Error(`sky-base ${label} shader: ${gl.getShaderInfoLog(shader)}`);
      }
      gl.attachShader(program, shader);
    }
    gl.linkProgram(program);
    if (!gl.getProgramParameter(program, gl.LINK_STATUS) && !gl.isContextLost()) {
      throw new Error(`sky-base ${label} program: ${gl.getProgramInfoLog(program)}`);
    }
    const u: Record<string, WebGLUniformLocation | null> = {};
    const count = gl.getProgramParameter(program, gl.ACTIVE_UNIFORMS) || 0;
    for (let i = 0; i < count; i++) {
      const info = gl.getActiveUniform(program, i);
      if (!info) continue;
      const name = info.name.replace(/\[0\]$/, '');
      u[name] = gl.getUniformLocation(program, name);
    }
    return { program, u };
  } catch (error) {
    gl.deleteProgram(program);
    throw error;
  } finally {
    for (const shader of shaders) gl.deleteShader(shader);
  }
}

export function makeTarget(gl: WebGL2RenderingContext, w: number, h: number, wrapS: number, wrapT: number) {
  const tex = gl.createTexture()!;
  gl.bindTexture(gl.TEXTURE_2D, tex);
  gl.texStorage2D(gl.TEXTURE_2D, 1, gl.RGBA8, w, h);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, wrapS);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, wrapT);
  gl.bindTexture(gl.TEXTURE_2D, null);
  const fbo = gl.createFramebuffer()!;
  gl.bindFramebuffer(gl.FRAMEBUFFER, fbo);
  gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, tex, 0);
  if (gl.checkFramebufferStatus(gl.FRAMEBUFFER) !== gl.FRAMEBUFFER_COMPLETE && !gl.isContextLost()) {
    gl.deleteFramebuffer(fbo);
    gl.deleteTexture(tex);
    throw new Error('sky-base: RGBA8 render target incomplete');
  }
  return { tex, fbo, w, h };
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
  const gen = makeProgram(gl, FULLSCREEN_VERTEX, NOISE_FRAGMENT, 'noise');
  const tex = gl.createTexture()!;
  const fbo = gl.createFramebuffer()!;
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
    gl.bindFramebuffer(gl.FRAMEBUFFER, fbo);
    gl.useProgram(gen.program);
    gl.bindVertexArray(vao);
    gl.viewport(0, 0, noiseSize, noiseSize);
    gl.uniform1f(gen.u.uSize!, noiseSize);
    for (let z = 0; z < noiseSize; z++) {
      gl.framebufferTextureLayer(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, tex, 0, z);
      if (z === 0 && gl.checkFramebufferStatus(gl.FRAMEBUFFER) !== gl.FRAMEBUFFER_COMPLETE && !gl.isContextLost()) {
        throw new Error('sky-base: 3D noise layer not renderable');
      }
      gl.uniform1f(gen.u.uSlice!, (z + 0.5) / noiseSize);
      gl.drawArrays(gl.TRIANGLES, 0, 3);
    }
    gl.bindFramebuffer(gl.FRAMEBUFFER, null);
    gl.bindTexture(gl.TEXTURE_3D, tex);
    gl.generateMipmap(gl.TEXTURE_3D);
    gl.bindTexture(gl.TEXTURE_3D, null);
    return tex;
  } catch (error) {
    gl.deleteTexture(tex);
    throw error;
  } finally {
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
