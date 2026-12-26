// Bake each tree's unlit relief from its own mesh and viewing direction.
// Only leaf fall changes the geometry. The moving eye, sky and illumination
// are evaluated against that relief at draw time.
import type { Frame } from '../companion-stage/renderer.ts';
import type { PastureDrawKit } from './ground-pasture-draw.ts';
import { EYE, type buildTree } from './ground-namsan-land.ts';
import * as shader from './ground-namsan-shaders.ts';

// Project the seeded geometry to each tree's root plane. The upper bound
// includes the leaf tips and winter forks. A little guard space contains
// the tiny projection changes through leaf fall and rounding at tile edges.
function bounds(roots: Float32Array, vertices: Float32Array) {
  const boxes = new Float32Array(roots.length/2);
  for (let i = 0; i < roots.length; i += 8) {
    const x = roots[i]!, y = roots[i+1]!-EYE, z = roots[i+2]!, size = roots[i+3]!;
    const a = roots[i+4]!, b = roots[i+5]!, c = roots[i+6]!, d = roots[i+7]!;
    const cos = Math.cos(a*6.283), sin = Math.sin(a*6.283);
    let left = 0, right = 0, low = 0, high = 0;
    for (let j = 0; j < vertices.length; j += 7) {
      const h = vertices[j+1]!;
      const u = vertices[j]!*(.51+.82*b)+h*h*(a-.5)*.47;
      const v = vertices[j+2]!*(1.26-.45*c)+h*h*(d-.5)*.47;
      const r = u*sin+v*cos;
      const scale = 1/(z+r*size);
      const px = ((u*cos-v*sin)*z-x*r)*scale;
      const py = (h*(1+.38*(u*(d-.5)+v*(b-.5)))*z-y*r)*scale;
      left = Math.min(left,px);
      right = Math.max(right,px);
      low = Math.min(low,py);
      high = Math.max(high,py);
    }
    boxes.set([left-.035,low-.035,right-left+.07,high-low+.07],i/2);
  }
  return boxes;
}

export function packTrees(roots: Float32Array, tree: ReturnType<typeof buildTree>, limit: number) {
  const boxes = bounds(roots,tree.vertices);
  const order = Array.from({ length: roots.length/8 },(_,i) => i*8);
  const span = (i: number) => roots[i+3]!/roots[i+2]!;
  order.sort((a,b) => span(b)*boxes[b/2+3]!-span(a)*boxes[a/2+3]!);
  const tiles = new Float32Array(order.length*4);
  const width = Math.min(3072,limit);
  for (let scale = 3840; ; scale *= .94) {
    let x = 0, y = 0, band = 0;
    for (const i of order) {
      const w = Math.ceil(span(i)*scale*boxes[i/2+2]!);
      const h = Math.ceil(span(i)*scale*boxes[i/2+3]!);
      if (x+w > width) { y += band; x = band = 0; }
      tiles.set([x,y,w,h],i/2);
      band = Math.max(band,h);
      x += w;
    }
    if (y+band <= width) return { width, height: y+band, tiles, boxes };
    if (scale < 100) throw new Error('Namsan tree atlas too small');
  }
}

export function createForest(gl: WebGL2RenderingContext, kit: PastureDrawKit, roots: Float32Array,
  tree: ReturnType<typeof buildTree>, configure: (p: WebGLProgram) => () => void, limit: number) {
  const { width, height, tiles, boxes } = packTrees(roots,tree,limit);
  const target = gl.createFramebuffer(), normal = gl.createTexture(), depth = gl.createTexture();
  function dispose() {
    gl.deleteTexture(normal);
    gl.deleteTexture(depth);
    gl.deleteFramebuffer(target);
  }
  try {
    if (!target || !normal || !depth) throw new Error('Namsan tree allocation failed');
    gl.bindFramebuffer(gl.FRAMEBUFFER,target);
    const attach = (texture: WebGLTexture, format: number, slot: number) => {
      gl.bindTexture(gl.TEXTURE_2D,texture);
      gl.texStorage2D(gl.TEXTURE_2D,1,format,width,height);
      gl.texParameteri(gl.TEXTURE_2D,gl.TEXTURE_MIN_FILTER,gl.NEAREST);
      gl.texParameteri(gl.TEXTURE_2D,gl.TEXTURE_MAG_FILTER,gl.NEAREST);
      gl.framebufferTexture2D(gl.FRAMEBUFFER,slot,gl.TEXTURE_2D,texture,0);
    };
    attach(normal,gl.RGBA8,gl.COLOR_ATTACHMENT0);
    attach(depth,gl.DEPTH_COMPONENT24,gl.DEPTH_ATTACHMENT);
    gl.bindTexture(gl.TEXTURE_2D,null);
    if (gl.checkFramebufferStatus(gl.FRAMEBUFFER) !== gl.FRAMEBUFFER_COMPLETE) {
      throw new Error('Namsan tree framebuffer incomplete');
    }
    const count = roots.length/8;
    const bake = kit.pass(shader.TREE,shader.TREE_MATERIAL,
      [[tree.vertices,[3,3,1]],[roots,[4,4],1],[tiles,[4],1],[boxes,[4],1]],0,count,tree.indices,undefined,configure);
    const corners = new Float32Array([0,0, 1,0, 0,1, 1,1]);
    const paint = kit.pass(shader.CROWN,shader.TREE_FRAG,
      [[corners,[2]],[roots,[4,4],1],[tiles,[4],1],[boxes,[4],1]],0,count,new Uint16Array([0,1,2,2,1,3]),undefined,p => {
        const light = configure(p);
        const a = gl.getUniformLocation(p,'uTreeNormal'), b = gl.getUniformLocation(p,'uTreeDepth');
        return () => {
          light();
          gl.activeTexture(gl.TEXTURE0+12);
          gl.bindTexture(gl.TEXTURE_2D,normal);
          gl.uniform1i(a,12);
          gl.activeTexture(gl.TEXTURE0+13);
          gl.bindTexture(gl.TEXTURE_2D,depth);
          gl.uniform1i(b,13);
          gl.activeTexture(gl.TEXTURE0);
        };
      });
    let shape = -1;
    function prepare(frame: Frame, winter: number) {
      const next = winter <= .43 ? 0 : winter;
      if (Math.abs(next-shape) < .001) return false;
      gl.bindFramebuffer(gl.FRAMEBUFFER,target);
      gl.viewport(0,0,width,height);
      gl.clear(gl.DEPTH_BUFFER_BIT);
      bake({ ...frame, w: width, h: height });
      shape = next;
      return true;
    }
    function draw(frame: Frame) {
      gl.enable(gl.SAMPLE_ALPHA_TO_COVERAGE);
      try { paint(frame); } finally { gl.disable(gl.SAMPLE_ALPHA_TO_COVERAGE); }
    }
    return { prepare, draw, dispose };
  } catch (error) {
    dispose();
    throw error;
  } finally {
    gl.bindFramebuffer(gl.FRAMEBUFFER,null);
  }
}
