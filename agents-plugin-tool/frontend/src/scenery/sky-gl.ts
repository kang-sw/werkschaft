import { compileProgram, compileProgramSteps } from './math-utils.ts';
import { runInitSync } from './init-tasks.ts';
import type { ParallelCompile } from './init-tasks.ts';

import {NOISE_SIZE, FULLSCREEN_VERTEX, NOISE_FRAGMENT, } from './sky-shaders.ts';

export const makeProgram = compileProgram;

export function makeTarget(gl: WebGL2RenderingContext, w: number, h: number, wrapS: number, wrapT: number, halfFloat = false) {
  const tex = gl.createTexture();
  if (!tex) throw new Error('sky-base: target texture allocation failed');
  let fbo: WebGLFramebuffer | null = null;
  try {
    gl.bindTexture(gl.TEXTURE_2D, tex);
    if (halfFloat) gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA16F, w, h, 0, gl.RGBA, gl.HALF_FLOAT, null);
    else gl.texStorage2D(gl.TEXTURE_2D, 1, gl.RGBA8, w, h);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, wrapS);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, wrapT);
    gl.bindTexture(gl.TEXTURE_2D, null);
    fbo = gl.createFramebuffer();
    if (!fbo) throw new Error('sky-base: framebuffer allocation failed');
    gl.bindFramebuffer(gl.FRAMEBUFFER, fbo);
    gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, tex, 0);
    if (gl.checkFramebufferStatus(gl.FRAMEBUFFER) !== gl.FRAMEBUFFER_COMPLETE) {
      throw new Error('sky-base: render target incomplete');
    }
    return { tex, fbo, w, h, halfFloat };
  } catch (error) {
    if (!gl.isContextLost()) {
      if (fbo) gl.deleteFramebuffer(fbo);
      gl.deleteTexture(tex);
    }
    throw error;
  }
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

// These uploads never switch texture units. Save just the binding on the
// current unit, which can be different each time the host resumes us.
export function withInitTexture<T>(gl: WebGL2RenderingContext, staged: boolean, target: number, upload: () => T): T {
  if (!staged) return upload();
  const texture = gl.getParameter(target === gl.TEXTURE_3D ? gl.TEXTURE_BINDING_3D : gl.TEXTURE_BINDING_2D);
  try {
    return upload();
  } finally {
    if (!gl.isContextLost()) gl.bindTexture(target, texture);
  }
}

export function withInitTargets<T>(gl: WebGL2RenderingContext, staged: boolean, allocate: () => T): T {
  if (!staged) return allocate();
  const draw = gl.getParameter(gl.DRAW_FRAMEBUFFER_BINDING);
  const read = gl.getParameter(gl.READ_FRAMEBUFFER_BINDING);
  try {
    return withInitTexture(gl, staged, gl.TEXTURE_2D, allocate);
  } finally {
    if (!gl.isContextLost()) {
      gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, draw);
      gl.bindFramebuffer(gl.READ_FRAMEBUFFER, read);
    }
  }
}

export function buildNoise(gl: WebGL2RenderingContext, vao: WebGLVertexArrayObject | null, noiseSize = NOISE_SIZE) {
  return runInitSync(buildNoiseSteps(gl, vao, undefined, noiseSize));
}

export function* buildNoiseSteps(gl: WebGL2RenderingContext, vao: WebGLVertexArrayObject | null, parallel?: ParallelCompile | null, noiseSize = NOISE_SIZE, staged = false): Generator<string, WebGLTexture, void> {
  const gen = yield* compileProgramSteps(gl, FULLSCREEN_VERTEX, NOISE_FRAGMENT, 'sky noise', parallel);
  const tex = gl.createTexture()!;
  const fbo = gl.createFramebuffer()!;
  let complete = false;
  try {
    withInitTexture(gl, staged, gl.TEXTURE_3D, () => {
      const levels = Math.floor(Math.log2(noiseSize)) + 1;
      gl.bindTexture(gl.TEXTURE_3D, tex);
      gl.texStorage3D(gl.TEXTURE_3D, levels, gl.RGBA8, noiseSize, noiseSize, noiseSize);
      gl.texParameteri(gl.TEXTURE_3D, gl.TEXTURE_MIN_FILTER, gl.LINEAR_MIPMAP_LINEAR);
      gl.texParameteri(gl.TEXTURE_3D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
      for (const axis of [gl.TEXTURE_WRAP_S, gl.TEXTURE_WRAP_T, gl.TEXTURE_WRAP_R]) {
        gl.texParameteri(gl.TEXTURE_3D, axis, gl.REPEAT);
      }
      gl.bindTexture(gl.TEXTURE_3D, null);
    });
    yield 'sky noise storage';
    for (let first = 0; first < noiseSize; first += 8) {
      // Use only the draw binding so a separate read framebuffer stays intact.
      const target = staged ? gl.DRAW_FRAMEBUFFER : gl.FRAMEBUFFER;
      const saved = staged ? {
        draw: gl.getParameter(gl.DRAW_FRAMEBUFFER_BINDING),
        program: gl.getParameter(gl.CURRENT_PROGRAM),
        vao: gl.getParameter(gl.VERTEX_ARRAY_BINDING),
        viewport: gl.getParameter(gl.VIEWPORT),
      } : null;
      try {
        gl.bindFramebuffer(target, fbo);
        gl.useProgram(gen.program);
        gl.bindVertexArray(vao);
        gl.viewport(0, 0, noiseSize, noiseSize);
        gl.uniform1f(gen.u.uSize!, noiseSize);
        for (let z = first; z < Math.min(first + 8, noiseSize); z++) {
          gl.framebufferTextureLayer(target, gl.COLOR_ATTACHMENT0, tex, 0, z);
          if (z === 0 && gl.checkFramebufferStatus(target) !== gl.FRAMEBUFFER_COMPLETE && !gl.isContextLost()) {
            throw new Error('sky-base: 3D noise layer not renderable');
          }
          gl.uniform1f(gen.u.uSlice!, (z + 0.5) / noiseSize);
          gl.drawArrays(gl.TRIANGLES, 0, 3);
        }
      } finally {
        if (!gl.isContextLost()) {
          gl.bindFramebuffer(target, saved ? saved.draw : null);
          gl.bindVertexArray(saved ? saved.vao : null);
          if (saved) {
            gl.useProgram(saved.program);
            const v = saved.viewport;
            gl.viewport(v[0], v[1], v[2], v[3]);
          }
        }
      }
      yield 'sky noise slices';
    }
    withInitTexture(gl, staged, gl.TEXTURE_3D, () => {
      gl.bindTexture(gl.TEXTURE_3D, tex);
      gl.generateMipmap(gl.TEXTURE_3D);
      gl.bindTexture(gl.TEXTURE_3D, null);
    });
    yield 'sky noise mipmap';
    complete = true;
    return tex;
  } finally {
    if (!gl.isContextLost()) {
      if (!complete) gl.deleteTexture(tex);
      if (!staged) gl.bindFramebuffer(gl.FRAMEBUFFER, null);
      gl.deleteFramebuffer(fbo);
      gl.deleteProgram(gen.program);
    }
  }
}

export const SAVE_CAPS = ['BLEND', 'DEPTH_TEST', 'CULL_FACE', 'STENCIL_TEST', 'SCISSOR_TEST',
  'RASTERIZER_DISCARD', 'POLYGON_OFFSET_FILL', 'SAMPLE_ALPHA_TO_COVERAGE', 'SAMPLE_COVERAGE', 'DITHER'] as const;

export interface SavedTextureBinding {
  unit: number;
  kind: '2d' | '3d';
  texture: WebGLTexture | null;
}

export interface SavedGLState {
  drawFb: WebGLFramebuffer | null;
  /** Present only on full snapshots (resource init, blits, tier replacement). */
  readFb?: WebGLFramebuffer | null;
  viewport: ArrayLike<number> | null;
  scissor: ArrayLike<number> | null;
  program: WebGLProgram | null;
  vao: WebGLVertexArrayObject | null;
  active: number;
  colorMask: ArrayLike<boolean> | null;
  caps: boolean[];
  tex: SavedTextureBinding[];
}

const FULL_TEXTURE_BINDINGS: readonly { unit: number; kind: '2d' | '3d' }[] = [
  { unit: 0, kind: '2d' }, { unit: 0, kind: '3d' },
  { unit: 1, kind: '2d' }, { unit: 1, kind: '3d' },
];

// Sky bake draws only touch unit 0's 2D/3D bindings (noise + atmosphere)
// and unit 1's 2D binding (atmosphere/atlas). Unit 1's 3D binding is never
// mutated, so draw-only snapshots skip that query.
const DRAW_TEXTURE_BINDINGS: readonly { unit: number; kind: '2d' | '3d' }[] = [
  { unit: 0, kind: '2d' }, { unit: 0, kind: '3d' },
  { unit: 1, kind: '2d' },
];

function snapshotGL(gl: WebGL2RenderingContext, includeReadFb: boolean, bindings: readonly { unit: number; kind: '2d' | '3d' }[]): SavedGLState {
  const s: SavedGLState = {
    drawFb: gl.getParameter(gl.DRAW_FRAMEBUFFER_BINDING) as WebGLFramebuffer | null,
    viewport: gl.getParameter(gl.VIEWPORT),
    scissor: gl.getParameter(gl.SCISSOR_BOX),
    program: gl.getParameter(gl.CURRENT_PROGRAM) as WebGLProgram | null,
    vao: gl.getParameter(gl.VERTEX_ARRAY_BINDING) as WebGLVertexArrayObject | null,
    active: gl.getParameter(gl.ACTIVE_TEXTURE) as number,
    colorMask: gl.getParameter(gl.COLOR_WRITEMASK),
    caps: SAVE_CAPS.map(c => gl.isEnabled(gl[c]!)),
    tex: [],
  };
  if (includeReadFb) s.readFb = gl.getParameter(gl.READ_FRAMEBUFFER_BINDING) as WebGLFramebuffer | null;
  let activeUnit = -1;
  for (const binding of bindings) {
    if (binding.unit !== activeUnit) {
      gl.activeTexture(gl.TEXTURE0 + binding.unit);
      activeUnit = binding.unit;
    }
    const query = binding.kind === '3d' ? gl.TEXTURE_BINDING_3D : gl.TEXTURE_BINDING_2D;
    s.tex.push({ unit: binding.unit, kind: binding.kind, texture: gl.getParameter(query) as WebGLTexture | null });
  }
  gl.activeTexture(s.active);
  return s;
}

/** Full snapshot including the read framebuffer for blits, resource
 *  construction and tier replacement. Bake draws never mutate depth state, so
 *  DEPTH_WRITEMASK/DEPTH_FUNC are deliberately not queried. */
export function saveGL(gl: WebGL2RenderingContext): SavedGLState {
  return snapshotGL(gl, true, FULL_TEXTURE_BINDINGS);
}

/** Draw-only snapshot for bake callbacks: DRAW_FRAMEBUFFER is restored and
 *  the caller's READ_FRAMEBUFFER binding is left untouched. */
export function saveDrawGL(gl: WebGL2RenderingContext): SavedGLState {
  return snapshotGL(gl, false, DRAW_TEXTURE_BINDINGS);
}

export function restoreGL(gl: WebGL2RenderingContext, s: SavedGLState | null) {
  if (!s || gl.isContextLost()) return;
  let activeUnit = -1;
  for (const entry of s.tex) {
    if (entry.unit !== activeUnit) {
      gl.activeTexture(gl.TEXTURE0 + entry.unit);
      activeUnit = entry.unit;
    }
    gl.bindTexture(entry.kind === '3d' ? gl.TEXTURE_3D : gl.TEXTURE_2D, entry.texture);
  }
  gl.activeTexture(s.active);
  gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, s.drawFb);
  if (s.readFb !== undefined) gl.bindFramebuffer(gl.READ_FRAMEBUFFER, s.readFb);
  if (s.viewport) gl.viewport(s.viewport[0]!, s.viewport[1]!, s.viewport[2]!, s.viewport[3]!);
  if (s.scissor) gl.scissor(s.scissor[0]!, s.scissor[1]!, s.scissor[2]!, s.scissor[3]!);
  gl.useProgram(s.program);
  gl.bindVertexArray(s.vao);
  if (s.colorMask) gl.colorMask(s.colorMask[0]!, s.colorMask[1]!, s.colorMask[2]!, s.colorMask[3]!);
  SAVE_CAPS.forEach((c, i) => (s.caps[i]! ? gl.enable(gl[c]!) : gl.disable(gl[c]!)));
}

/** Null snapshot texture bindings whose textures the caller has deleted, so
 *  restoreGL binds null instead of a deleted handle: rebinding a deleted
 *  texture raises INVALID_OPERATION, which a later getError() reader (a
 *  shader pack upload) misreads as its own failure. Bindings for textures
 *  outside `deleted` are left intact. */
export function dropDeletedTextureBindings(s: SavedGLState, deleted: ReadonlySet<WebGLTexture>): void {
  for (const entry of s.tex) {
    if (entry.texture && deleted.has(entry.texture)) entry.texture = null;
  }
}
