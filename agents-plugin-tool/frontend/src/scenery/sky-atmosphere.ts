import {makeTarget} from './sky-gl.ts';
import {lerp, smoothstep} from './math-utils.ts';
import {blendPalettes} from './sky-presets.ts';
import type {SkyResources, SkySnapshot, SkyTarget, SkyProgram} from './sky-engine-types.ts';
import type {SkyPalette, Vec3} from './types.ts';

/** Everything besides the baked clouds that decides how the current frame looks. */
export interface SkyDisplay {
  sunW:Vec3;
  palette:SkyPalette;
  tint:Vec3;
  seasonNumId:number;
  haze:number;
  overcast:number;
  fogBoost:number;
  nightFactor:number;
  wetness:number;
  snowCover:number;
  precipType:number;
  precipIntensity:number;
  coverage:number;
  deckBoost:number;
  visibilityKm:number;
  starAmt:number;
}
const DISPLAY_SCALARS = ['haze', 'overcast', 'fogBoost', 'nightFactor', 'wetness', 'snowCover',
  'coverage', 'deckBoost', 'visibilityKm', 'starAmt'] as const;
// Clock-driven drift stays below these per frame; a larger step is a requested change.
const DISPLAY_JUMP = {haze: 0.05, overcast: 0.03, fogBoost: 0.03, nightFactor: 0.03, wetness: 0.05,
  snowCover: 0.05, coverage: 0.05, precipIntensity: 0.05} as const;
const SUN_JUMP = Math.cos(1.5 * Math.PI / 180);
// The view LUT is re-rendered at this many steps per transition, not every frame.
const LUT_STEPS = 32;

function mixVec(a: Vec3, b: Vec3, t: number): Vec3 {
  return [lerp(a[0], b[0], t), lerp(a[1], b[1], t), lerp(a[2], b[2], t)];
}
function mixDisplay(a: SkyDisplay, b: SkyDisplay, t: number): SkyDisplay {
  if (t <= 0) return a;
  if (t >= 1) return b;
  const sun = mixVec(a.sunW, b.sunW, t), length = Math.hypot(...sun) || 1;
  const out = {...b, sunW: sun.map(v => v / length) as Vec3, palette: blendPalettes(a.palette, b.palette, t),
    tint: mixVec(a.tint, b.tint, t), seasonNumId: t < 0.5 ? a.seasonNumId : b.seasonNumId};
  for (const key of DISPLAY_SCALARS) out[key] = lerp(a[key], b[key], t);
  if (a.precipType === b.precipType) out.precipIntensity = lerp(a.precipIntensity, b.precipIntensity, t);
  else {
    // Rain and snow never morph into each other: one thins out before the other starts.
    out.precipType = t < 0.5 ? a.precipType : b.precipType;
    out.precipIntensity = t < 0.5 ? a.precipIntensity * (1 - 2 * t) : b.precipIntensity * (2 * t - 1);
  }
  return out;
}
function jumped(a: SkyDisplay, b: SkyDisplay) {
  if (a.precipType !== b.precipType) return true;
  for (const key of Object.keys(DISPLAY_JUMP) as (keyof typeof DISPLAY_JUMP)[]) {
    if (Math.abs(a[key] - b[key]) > DISPLAY_JUMP[key]) return true;
  }
  return a.sunW[0] * b.sunW[0] + a.sunW[1] * b.sunW[1] + a.sunW[2] * b.sunW[2] < SUN_JUMP
    || a.tint.some((v, i) => Math.abs(v - b.tint[i]!) > 0.04);
}

/** Holds the visible light while a changed sky bakes off-screen, then eases it in
 *  together with the cloud crossfade. Continuous drift passes through untouched. */
export function createSkyDisplayEase(duration: number) {
  let last: SkyDisplay | null = null, from: SkyDisplay | null = null;
  let shown: SkyDisplay | null = null, lut: SkyDisplay | null = null;
  let w = 1, holding = false, heldScene = 0;
  function reset() { last = from = shown = lut = null; w = 1; holding = false; }
  /** busy: clouds for the change are still baking; scene: completed cloud promotions. */
  function step(target: SkyDisplay, dt: number, busy: boolean, scene: number, instant: boolean) {
    if (last && shown && jumped(last, target)) { from = shown; w = 0; holding = true; heldScene = scene; }
    last = target;
    if (from && !(holding && busy && scene === heldScene)) {
      holding = false;
      w = instant || dt <= 0 ? 1 : Math.min(1, w + dt / duration);
      if (w >= 1) from = null;
    }
    if (!from) { shown = lut = target; return; }
    const eased = smoothstep(0, 1, w);
    shown = mixDisplay(from, target, eased);
    lut = mixDisplay(from, target, Math.round(eased * LUT_STEPS) / LUT_STEPS);
  }
  return {step, reset, get shown() { return shown; }, get lut() { return lut; }, get active() { return !!from; }};
}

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
