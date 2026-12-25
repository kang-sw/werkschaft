// Retain the actual colour and depth samples of a stationary view. Glass and
// sky still draw into it every frame, so drifting clouds move in both places.
import { FS_QUAD_VERT } from '../companion-stage/shader-common.ts';
import type { Frame } from '../companion-stage/renderer.ts';
import { FULL_TRIANGLE } from './ground-pasture-draw.ts';
import type { PastureDrawKit, PastureScene } from './ground-pasture-draw.ts';
import type { Vec4 } from './types.ts';

const COPY = `#version 300 es
precision highp float;
uniform highp sampler2D uView;
out vec4 outColor;
void main() { outColor = texelFetch(uView,ivec2(gl_FragCoord.xy),0); }
`;

function allocate(gl: WebGL2RenderingContext, w: number, h: number, samples: number) {
  const target = gl.createFramebuffer(), resolved = gl.createFramebuffer();
  const color = gl.createRenderbuffer(), depth = gl.createRenderbuffer(), texture = gl.createTexture();
  function dispose() {
    gl.deleteFramebuffer(target);
    gl.deleteFramebuffer(resolved);
    gl.deleteRenderbuffer(color);
    gl.deleteRenderbuffer(depth);
    gl.deleteTexture(texture);
  }
  let complete = false;
  try {
    if (!target || !resolved || !color || !depth || !texture) return null;
    gl.bindFramebuffer(gl.FRAMEBUFFER,target);
    function attach(buffer: WebGLRenderbuffer, format: number, slot: number) {
      gl.bindRenderbuffer(gl.RENDERBUFFER,buffer);
      gl.renderbufferStorageMultisample(gl.RENDERBUFFER,samples,format,w,h);
      gl.framebufferRenderbuffer(gl.FRAMEBUFFER,slot,gl.RENDERBUFFER,buffer);
    }
    attach(color,gl.RGBA8,gl.COLOR_ATTACHMENT0);
    attach(depth,gl.DEPTH_COMPONENT24,gl.DEPTH_ATTACHMENT);
    if (gl.checkFramebufferStatus(gl.FRAMEBUFFER) !== gl.FRAMEBUFFER_COMPLETE) return null;

    // WebGL cannot blit into the multisampled default framebuffer. Resolve
    // to a single-sample texture, then copy at exact pixel centres.
    gl.bindFramebuffer(gl.FRAMEBUFFER,resolved);
    gl.activeTexture(gl.TEXTURE0+11);
    gl.bindTexture(gl.TEXTURE_2D,texture);
    gl.texStorage2D(gl.TEXTURE_2D,1,gl.RGBA8,w,h);
    gl.texParameteri(gl.TEXTURE_2D,gl.TEXTURE_MIN_FILTER,gl.NEAREST);
    gl.texParameteri(gl.TEXTURE_2D,gl.TEXTURE_MAG_FILTER,gl.NEAREST);
    gl.framebufferTexture2D(gl.FRAMEBUFFER,gl.COLOR_ATTACHMENT0,gl.TEXTURE_2D,texture,0);
    complete = gl.checkFramebufferStatus(gl.FRAMEBUFFER) === gl.FRAMEBUFFER_COMPLETE;
    return complete ? { target, resolved, texture, dispose } : null;
  } finally {
    gl.bindFramebuffer(gl.FRAMEBUFFER,null);
    gl.bindRenderbuffer(gl.RENDERBUFFER,null);
    gl.activeTexture(gl.TEXTURE0);
    if (!complete) dispose();
  }
}

export function createCityView(gl: WebGL2RenderingContext, kit: PastureDrawKit, scene: PastureScene) {
  gl.bindFramebuffer(gl.FRAMEBUFFER,null);
  const samples = gl.getParameter(gl.SAMPLES) as number;
  const limit = Math.min(gl.getParameter(gl.MAX_RENDERBUFFER_SIZE),gl.getParameter(gl.MAX_TEXTURE_SIZE));
  const supported = !samples || (samples <= 4 && [gl.RGBA8,gl.DEPTH_COMPONENT24].every(format =>
    (gl.getInternalformatParameter(gl.RENDERBUFFER,format,gl.SAMPLES) as Int32Array).includes(samples)));
  let view: ReturnType<typeof allocate> = null;
  let width = 0, height = 0, yaw = 0, pitch = 0;
  let lighting: number[] | null = null;
  let failed = false, valid = false;
  const copy = kit.pass(FS_QUAD_VERT,COPY,[[FULL_TRIANGLE,[2]]],3,0,undefined,undefined,p => {
    const sampler = gl.getUniformLocation(p,'uView');
    return () => {
      gl.activeTexture(gl.TEXTURE0+11);
      gl.bindTexture(gl.TEXTURE_2D,view!.texture);
      gl.uniform1i(sampler,11);
      gl.activeTexture(gl.TEXTURE0);
    };
  });

  function begin({ w,h }: Frame, season: Vec4) {
    const [,,pan,tilt] = scene.parallax;
    const resized = width !== w || height !== h;
    if (resized) {
      view?.dispose();
      view = null;
      width = w;
      height = h;
      failed = false;
    }
    // Draw directly during motion and interactive resize. Bound the single
    // retained surface to 36 MiB including four colour/depth samples.
    if (resized || yaw !== pan || pitch !== tilt) {
      yaw = pan;
      pitch = tilt;
      lighting = null;
      return null;
    }
    if (failed || !supported || w > limit || h > limit || w*h > 1024*1024) return null;
    view ??= allocate(gl,w,h,samples);
    if (!view) { failed = true; return null; }

    // Snapshot every non-sky input to the opaque shaders. Compare against
    // the last full draw, so tiny calendar and solar changes accumulate.
    const e = scene.env!, l = scene.lighting!;
    const state = [...season,...l.keyDir,...l.keyCol,...l.amb,l.night,...e.fogColor,
      e.wetness,e.snowCover,e.lightning,e.fogBoost,e.overcast];
    const previous = lighting;
    const reuse = previous !== null && state.every((v,i) => Math.abs(v-previous[i]!) < 1/16384);
    if (!reuse) {
      lighting = state;
      valid = false;
      // Bypass the resolve when a changing sky invalidates successive
      // frames. Populate the retained view when lighting settles again.
      if (previous) return null;
    }
    const hit = valid;
    valid = true;
    return { target: view.target, reuse: hit };
  }
  function present(frame: Frame) {
    gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER,view!.resolved);
    gl.blitFramebuffer(0,0,width,height,0,0,width,height,gl.COLOR_BUFFER_BIT,gl.NEAREST);
    gl.bindFramebuffer(gl.FRAMEBUFFER,null);
    gl.disable(gl.DEPTH_TEST);
    copy(frame);
  }
  return { begin, present, dispose() { view?.dispose(); } };
}
