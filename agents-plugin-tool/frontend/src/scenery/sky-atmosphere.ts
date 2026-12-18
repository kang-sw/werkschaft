import {makeTarget} from './sky-gl.ts';
import type {SkyResources, SkySnapshot, SkyTarget, SkyProgram} from './sky-engine-types.ts';

export function makeAtmosphere(gl: WebGL2RenderingContext) {
  function allocate(half: boolean) {
    const targets: SkyTarget[] = [];
    function target(w: number, h: number) {
      const t = makeTarget(gl,w,h,gl.CLAMP_TO_EDGE,gl.CLAMP_TO_EDGE,half);
      targets.push(t);
      return t;
    }
    try {
      return {trans:target(128,48), multi:target(32,16), view:target(192,128), staged:target(192,128)};
    } catch (error) {
      for (const t of targets) { gl.deleteFramebuffer(t.fbo); gl.deleteTexture(t.tex); }
      if (!half) throw error;
    }
  }
  if (gl.getExtension('EXT_color_buffer_float') || gl.getExtension('EXT_color_buffer_half_float')) {
    const targets = allocate(true);
    if (targets) return targets;
  }
  return allocate(false)!;
}

export function matchesAtmosphere(t: SkyTarget, sunY: number, haze: number, cover: number, night: number) {
  const stored = t.snapshot;
  return !!stored && Math.abs(stored.sunW[1]! - sunY) < 0.0001 && stored.atmosphere[0] === haze
    && stored.atmosphere[1] === cover && stored.atmosphere[2] === night;
}

// Cache a separate illumination snapshot while S is being filled. A time
// change between rows must never leave a horizontal lighting discontinuity.
export function updateAtmosphere(gl: WebGL2RenderingContext, res: SkyResources, snap: SkySnapshot, staged: boolean) {
  const {trans, multi, view, staged: scratch} = res.air;
  const [haze, cover, night] = snap.atmosphere;
  if (matchesAtmosphere(view, snap.sunW[1]!, haze, cover, night)) return view;
  if (staged && matchesAtmosphere(scratch, snap.sunW[1]!, haze, cover, night)) return scratch;
  function pass(p: SkyProgram, t: SkyTarget) {
    gl.useProgram(p.program);
    gl.uniform3fv(p.u.uAir!, snap.atmosphere);
    if (p.u.uTrans) gl.uniform1i(p.u.uTrans,0);
    if (p.u.uMulti) gl.uniform1i(p.u.uMulti,1);
    if (p.u.uSunY) gl.uniform1f(p.u.uSunY,snap.sunW[1]!);
    if (p.u.uEncoded) gl.uniform1f(p.u.uEncoded,t.halfFloat ? 0 : 1);
    gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER,t.fbo);
    gl.viewport(0,0,t.w,t.h);
    gl.drawArrays(gl.TRIANGLES,0,3);
    t.snapshot = snap;
  }
  gl.activeTexture(gl.TEXTURE0);
  if (trans.snapshot?.atmosphere[0] !== haze) {
    pass(res.transmittance,trans);
    gl.bindTexture(gl.TEXTURE_2D,trans.tex);
    pass(res.multiple,multi);
  }
  gl.bindTexture(gl.TEXTURE_2D,trans.tex);
  gl.activeTexture(gl.TEXTURE1);
  gl.bindTexture(gl.TEXTURE_2D,multi.tex);
  const target = staged ? scratch : view;
  pass(res.skyView,target);
  gl.activeTexture(gl.TEXTURE0);
  gl.bindTexture(gl.TEXTURE_2D,null);
  return target;
}
