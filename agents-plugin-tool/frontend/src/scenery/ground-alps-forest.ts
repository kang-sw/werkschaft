// The stage pans by shifting the window, with a small eye translation.
// Store the distant crowns in that window at rest. Only the distant
// terrain masks individual samples. The live spur can reveal trees.
import type { Frame } from '../companion-stage/renderer.ts';
import { FS_QUAD_VERT } from '../companion-stage/shader-common.ts';
import { FULL_TRIANGLE } from './ground-pasture-draw.ts';
import type { PastureDrawKit, PastureScene } from './ground-pasture-draw.ts';
import type { LandMesh } from './ground-alps-terrain.ts';
import { FOREST, FOREST_MASK, FOREST_MATERIAL, LAND, SPRUCE } from './ground-alps-shaders.ts';
import { DEG } from './math-utils.ts';

export function createForest(gl: WebGL2RenderingContext, kit: PastureDrawKit, scene: PastureScene,
  configure: (program: WebGLProgram) => () => void, vertices: Float32Array, indices: Uint16Array,
  batches: Float32Array[], land: LandMesh[], limit: number) {
  const masks = land.map(mesh => kit.pass(LAND, FOREST_MASK, [[mesh.vertices, [3, 3, 4, 2]]], 0, 1, mesh.indices));
  const crowns = batches.map(instances => kit.pass(SPRUCE, FOREST_MATERIAL, [[vertices, [4]], [instances, [4, 4], 1]],
    0, instances.length / 8, indices));
  let w = 0, h = 0, scaleX = 0, scaleY = 0;
  let target: WebGLFramebuffer | null = null;
  let material: WebGLTexture | null = null, depth: WebGLTexture | null = null;
  const draw = kit.pass(FS_QUAD_VERT, FOREST, [[FULL_TRIANGLE, [2]]], 3, 0, undefined, undefined, program => {
    const lighting = configure(program);
    const scale = gl.getUniformLocation(program, 'uForestScale');
    const a = gl.getUniformLocation(program, 'uForestMaterial'), b = gl.getUniformLocation(program, 'uForestDepth');
    return () => {
      lighting();
      gl.uniform2f(scale, scaleX, scaleY);
      gl.activeTexture(gl.TEXTURE2);
      gl.bindTexture(gl.TEXTURE_2D, material);
      gl.uniform1i(a, 2);
      gl.activeTexture(gl.TEXTURE3);
      gl.bindTexture(gl.TEXTURE_2D, depth);
      gl.uniform1i(b, 3);
      gl.activeTexture(gl.TEXTURE0);
    };
  });

  function dispose() {
    if (target) gl.deleteFramebuffer(target);
    if (material) gl.deleteTexture(material);
    if (depth) gl.deleteTexture(depth);
    target = material = depth = null;
    w = h = 0;
  }

  function prepare(frame: Frame) {
    if (frame.w === w && frame.h === h) return 0;
    dispose();
    // At 1.5x per axis the crown gradients stay within 3% of live MSAA.
    // Include the full pointer range and a guard for the eye and filter.
    const [sx, sy, tx, ty] = frame.projection;
    const width = frame.w + 2 * (Math.ceil(frame.w * sx * .5 * Math.tan(3 * DEG)) + 2);
    const height = frame.h + 2 * (Math.ceil(frame.h * sy * .5 * Math.tan(2 * DEG)) + 2);
    scaleX = frame.w / width;
    scaleY = frame.h / height;
    const tw = Math.min(limit, Math.ceil(1.5 * width)), th = Math.min(limit, Math.ceil(1.5 * height));
    const shift = scene.parallax;
    try {
      target = gl.createFramebuffer();
      material = gl.createTexture();
      depth = gl.createTexture();
      if (!target || !material || !depth) throw new Error('Alps forest allocation failed');
      gl.bindFramebuffer(gl.FRAMEBUFFER, target);
      function attach(tex: WebGLTexture, format: number, slot: number) {
        gl.bindTexture(gl.TEXTURE_2D, tex);
        gl.texStorage2D(gl.TEXTURE_2D, 1, format, tw, th);
        gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.NEAREST);
        gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.NEAREST);
        gl.bindTexture(gl.TEXTURE_2D, null);
        gl.framebufferTexture2D(gl.FRAMEBUFFER, slot, gl.TEXTURE_2D, tex, 0);
      }
      attach(material, gl.RGBA8, gl.COLOR_ATTACHMENT0);
      attach(depth, gl.DEPTH_COMPONENT24, gl.DEPTH_ATTACHMENT);
      if (gl.checkFramebufferStatus(gl.FRAMEBUFFER) !== gl.FRAMEBUFFER_COMPLETE) {
        throw new Error('Alps forest framebuffer incomplete');
      }
      gl.viewport(0, 0, tw, th);
      gl.depthFunc(gl.LESS);
      gl.clearDepth(1);
      gl.clear(gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT);
      scene.parallax = [0, 0, 0, 0];
      // Same pose as the shadow casters. Foliage within 515 m still sways.
      const rest: Frame = { ...frame, time: 0, w: tw, h: th, projection: [sx * scaleX, sy * scaleY,
        (tx + sx * shift[2]) * scaleX, (ty + sy * shift[3]) * scaleY] };
      for (const mask of masks) mask(rest);
      for (const bake of crowns) bake(rest);
      w = frame.w;
      h = frame.h;
      return masks.length + crowns.length;
    } catch (err) {
      dispose();
      throw err;
    } finally {
      scene.parallax = shift;
      gl.bindFramebuffer(gl.FRAMEBUFFER, null);
    }
  }
  return { prepare, draw, dispose };
}
