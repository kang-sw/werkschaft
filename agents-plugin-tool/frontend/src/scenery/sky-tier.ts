import {makeTarget} from './sky-gl.ts';
import {estimateSkyVramBytes} from './sky-profile.ts';
import type {SkyTier, ResolvedSkyProfile} from './sky-profile.ts';
import {TILE_W, TILE_H, SHADOW_UNIT, PREVIEW_QUALITY} from './sky-presets.ts';
import type {SkyResources, SkySnapshot, SkyTarget, SkyUnit} from './sky-engine-types.ts';

export const TIER_PROMOTE_PIXELS = 2_900_000;
export const TIER_DEMOTE_PIXELS = 2_400_000;
export const TIER_HOLD_MS = 1_500;
export const TIER_MIN_GL_SIZE = 4096;

export function supportsHiResTier(gl: WebGL2RenderingContext): boolean {
  const dims: unknown = gl.getParameter(gl.MAX_VIEWPORT_DIMS);
  const size = Number(gl.getParameter(gl.MAX_TEXTURE_SIZE));
  if (!dims || typeof dims !== 'object' || !('0' in dims) || !('1' in dims)) return false;
  return size >= TIER_MIN_GL_SIZE && Number(dims[0]) >= TIER_MIN_GL_SIZE && Number(dims[1]) >= TIER_MIN_GL_SIZE;
}

export function selectInitialTier(cssW: number, cssH: number, dpr: number, supported: boolean): SkyTier {
  return supported && cssW * cssH * dpr * dpr >= TIER_PROMOTE_PIXELS ? 2 : 1;
}

export function evaluateTierCandidate(currentTier: SkyTier, cssW: number, cssH: number, dpr: number, supported: boolean): SkyTier {
  if (!supported) return 1;
  const pixels = cssW * cssH * dpr * dpr;
  return currentTier === 1 ? (pixels >= TIER_PROMOTE_PIXELS ? 2 : 1) : (pixels <= TIER_DEMOTE_PIXELS ? 1 : 2);
}

export function supportsHalfFloatTargets(gl: WebGL2RenderingContext): boolean {
  return !!(gl.getExtension('EXT_color_buffer_float') || gl.getExtension('EXT_color_buffer_half_float'));
}

export function createUnitTargets(gl: WebGL2RenderingContext, profile: ResolvedSkyProfile, index: number, halfFloatSupported?: boolean): SkyUnit {
  const shadow = index === SHADOW_UNIT;
  const spec = shadow ? undefined : profile.layers[index]!;
  const w = shadow ? profile.shadowSize : spec!.w, h = shadow ? profile.shadowSize : spec!.h;
  const cols = Math.ceil(w / TILE_W), rows = Math.ceil(h / TILE_H);
  const targets: SkyTarget[] = [];
  try {
    const allocate = (halfFloat: boolean) => {
      for (let i = 0; i < 3; i++) targets.push(makeTarget(gl, w, h, gl.REPEAT, shadow ? gl.REPEAT : gl.CLAMP_TO_EDGE, halfFloat));
    };
    const halfFloat = !shadow && (halfFloatSupported ?? supportsHalfFloatTargets(gl));
    if (halfFloat) {
      try {
        allocate(true);
      } catch (error) {
        if (gl.isContextLost()) throw error;
        for (const target of targets) { gl.deleteFramebuffer(target.fbo); gl.deleteTexture(target.tex); }
        targets.length = 0;
      }
    }
    // Resolve the whole bank together: warm-up LINEAR blits require matching formats.
    if (targets.length === 0) allocate(false);
    return {
      index, spec, w, h, cols, rows, totalTiles: cols * rows, texelRad: spec?.texelRad ?? 0,
      A: targets[0]!, B: targets[1]!, S: targets[2]!,
      fade: 1, fadeDur: 1, stage: null, snap: null,
      pendingPromote: false, pendingBurst: false, burstFade: false, pendingFadeDur: 0, pendingSnap: null,
    };
  } catch (error) {
    if (gl.isContextLost()) throw error;
    for (const target of targets) { gl.deleteFramebuffer(target.fbo); gl.deleteTexture(target.tex); }
    throw error;
  }
}

/** Replace targets atomically; programs, noise and precipitation geometry stay alive. */
export function reallocateUnitTargets(gl: WebGL2RenderingContext, res: SkyResources, profile: ResolvedSkyProfile): void {
  const replacements: SkyUnit[] = [];
  try {
    for (const unit of res.units) if (unit) replacements.push(createUnitTargets(gl, profile, unit.index));
  } catch (error) {
    for (const unit of replacements) for (const t of [unit.A, unit.B, unit.S]) { gl.deleteFramebuffer(t.fbo); gl.deleteTexture(t.tex); }
    throw error;
  }
  for (const target of res.targets) { gl.deleteFramebuffer(target.fbo); gl.deleteTexture(target.tex); }
  res.targets = [];
  for (const next of replacements) {
    Object.assign(res.units[next.index]!, next);
    res.targets.push(next.A, next.B, next.S);
  }
  res.profile = allocatedProfile(profile, res);
}

export function allocatedProfile(profile: ResolvedSkyProfile, res: SkyResources): ResolvedSkyProfile {
  return {...profile, vram: estimateSkyVramBytes(profile, profile.enabledLayers,
    res.units.map(unit => !!unit?.B.halfFloat), res.air.view.halfFloat)};
}

export interface BakeSize { w: number; h: number; texelRad: number }
type SetupUnit = (unit: SkyUnit, snap: SkySnapshot, q: number[], size?: BakeSize) => void;

/** Reuse S as low-resolution scratch; only the current B is displayed during warm-up. */
export function warmUpUnit(gl: WebGL2RenderingContext, unit: SkyUnit, snap: SkySnapshot, setupUnit: SetupUnit): number {
  const maxWidth = unit.index === SHADOW_UNIT ? 128 : unit.index === 0 ? 256 : 512;
  const w = Math.min(unit.w, maxWidth);
  const h = Math.max(1, Math.round(unit.h * w / unit.w));
  const texelRad = unit.texelRad * unit.w / w;
  unit.B.snapshot = snap;
  const upscale = w !== unit.w || h !== unit.h;
  setupUnit(unit, snap, PREVIEW_QUALITY, {w, h, texelRad});
  gl.bindFramebuffer(gl.FRAMEBUFFER, upscale ? unit.S.fbo : unit.B.fbo);
  gl.viewport(0, 0, w, h);
  gl.enable(gl.SCISSOR_TEST);
  try {
    for (let y = 0; y < h; y += TILE_H) {
      gl.scissor(0, y, w, Math.min(TILE_H, h - y));
      gl.drawArrays(gl.TRIANGLES, 0, 3);
    }
    gl.disable(gl.SCISSOR_TEST);
    if (upscale) {
      gl.bindFramebuffer(gl.READ_FRAMEBUFFER, unit.S.fbo);
      gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, unit.B.fbo);
      gl.blitFramebuffer(0, 0, w, h, 0, 0, unit.w, unit.h, gl.COLOR_BUFFER_BIT, gl.LINEAR);
    }
  } finally {
    gl.disable(gl.SCISSOR_TEST);
    gl.bindFramebuffer(gl.READ_FRAMEBUFFER, null);
    gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, null);
  }
  return w * h;
}
