import {makeTarget, withInitTargets} from './sky-gl.ts';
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
      // Less than a full turn has no opposite edge to join, so it mirrors instead of showing a seam.
      const wrap = spec && spec.period < 6.28 ? gl.MIRRORED_REPEAT : gl.REPEAT;
      for (let i = 0; i < 3; i++) targets.push(makeTarget(gl, w, h, wrap, shadow ? gl.REPEAT : gl.CLAMP_TO_EDGE, halfFloat));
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
      pendingPromote: false, pendingBurst: false, pendingRefine: false, burstFade: false, pendingFadeDur: 0, pendingSnap: null,
    };
  } catch (error) {
    if (gl.isContextLost()) throw error;
    for (const target of targets) { gl.deleteFramebuffer(target.fbo); gl.deleteTexture(target.tex); }
    throw error;
  }
}

export function deleteUnitTargets(gl: WebGL2RenderingContext, targets: SkyTarget[]) {
  if (gl.isContextLost()) return;
  for (const target of targets) {
    gl.deleteFramebuffer(target.fbo);
    gl.deleteTexture(target.tex);
  }
}

// Only the unit targets belong to this bank. Programs, atmosphere, noise
// and geometry stay with the sky across tier changes.
export function createTierBank(gl: WebGL2RenderingContext, live: SkyResources, profile: ResolvedSkyProfile) {
  const bank: SkyResources = {...live, profile, units: live.units.map(() => null), targets: []};
  const halfFloat = supportsHalfFloatTargets(gl);
  function allocate(index: number, staged: boolean) {
    withInitTargets(gl, staged, () => {
      const unit = createUnitTargets(gl, profile, index, halfFloat);
      bank.units[index] = unit;
      bank.targets.push(unit.A, unit.B, unit.S);
    });
  }
  return {bank, allocate};
}

/** Copy the visible pair into resized targets. UV space is shared, so the baked
 *  phases stay valid. Returns false when the formats cannot be blitted. */
export function carryUnit(gl: WebGL2RenderingContext, from: SkyUnit, to: SkyUnit): boolean {
  if (from.B.halfFloat !== to.B.halfFloat || from.A.halfFloat !== to.A.halfFloat) return false;
  gl.disable(gl.SCISSOR_TEST);
  try {
    for (const bank of from.fade < 1 ? ['A', 'B'] as const : ['B'] as const) {
      gl.bindFramebuffer(gl.READ_FRAMEBUFFER, from[bank].fbo);
      gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, to[bank].fbo);
      gl.blitFramebuffer(0, 0, from.w, from.h, 0, 0, to.w, to.h, gl.COLOR_BUFFER_BIT, gl.LINEAR);
      to[bank].snapshot = from[bank].snapshot;
    }
  } finally {
    if (!gl.isContextLost()) {
      gl.bindFramebuffer(gl.READ_FRAMEBUFFER, null);
      gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, null);
    }
  }
  to.fade = from.fade;
  to.fadeDur = from.fadeDur;
  to.burstFade = from.burstFade;
  to.snap = from.snap;
  return true;
}

/** carry runs after allocation succeeds and before the old targets are released. */
export function reallocateUnitTargets(gl: WebGL2RenderingContext, res: SkyResources, profile: ResolvedSkyProfile,
  carry?: (bank: SkyResources) => void): void {
  const {bank, allocate} = createTierBank(gl, res, profile);
  try {
    for (const unit of res.units) if (unit) allocate(unit.index, false);
    bank.profile = allocatedProfile(profile, bank);
    carry?.(bank);
  } catch (error) {
    deleteUnitTargets(gl, bank.targets);
    throw error;
  }
  deleteUnitTargets(gl, res.targets);
  res.units = bank.units;
  res.targets = bank.targets;
  res.profile = bank.profile;
}

export function allocatedProfile(profile: ResolvedSkyProfile, res: SkyResources): ResolvedSkyProfile {
  return {...profile, vram: estimateSkyVramBytes(profile, profile.enabledLayers,
    res.units.map(unit => !!unit?.B.halfFloat), res.air.view.halfFloat)};
}

export interface BakeSize { w: number; h: number; texelRad: number }
type SetupUnit = (unit: SkyUnit, snap: SkySnapshot, q: number[], size?: BakeSize) => void;

export function warmUpDimensions(unit: SkyUnit) {
  const maxWidth = unit.index === SHADOW_UNIT ? 128 : unit.index === 0 ? 256 : 512;
  // Half of a small atlas still previews sharply; wide ones stop at the cap.
  const w = unit.spec ? Math.min(unit.w / 2, maxWidth) : Math.min(unit.w, maxWidth);
  const h = Math.max(1, Math.round(unit.h * w / unit.w));
  return {w, h, texelRad: unit.texelRad * unit.w / w, upscale: w !== unit.w || h !== unit.h};
}

export function warmUpUpscales(unit: SkyUnit): boolean {
  return warmUpDimensions(unit).upscale;
}

/** Reuse S as low-resolution scratch; only the current B is displayed during warm-up. */
export function warmUpUnit(gl: WebGL2RenderingContext, unit: SkyUnit, snap: SkySnapshot, setupUnit: SetupUnit): number {
  const {w, h, texelRad, upscale} = warmUpDimensions(unit);
  unit.B.snapshot = snap;
  setupUnit(unit, snap, PREVIEW_QUALITY, {w, h, texelRad});
  gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, upscale ? unit.S.fbo : unit.B.fbo);
  // The LINEAR upscale filters one texel past its source rectangle, into whatever
  // S held before. Shade that guard column and row too.
  const drawW = upscale ? w + 1 : w, drawH = upscale ? h + 1 : h;
  gl.viewport(0, 0, drawW, drawH);
  gl.enable(gl.SCISSOR_TEST);
  try {
    for (let y = 0; y < h; y += TILE_H) {
      // The last strip takes the guard row with it, so the draw count stays.
      gl.scissor(0, y, drawW, y + TILE_H < h ? TILE_H : drawH - y);
      gl.drawArrays(gl.TRIANGLES, 0, 3);
    }
    gl.disable(gl.SCISSOR_TEST);
    if (upscale) {
      gl.bindFramebuffer(gl.READ_FRAMEBUFFER, unit.S.fbo);
      gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, unit.B.fbo);
      gl.blitFramebuffer(0, 0, w, h, 0, 0, unit.w, unit.h, gl.COLOR_BUFFER_BIT, gl.LINEAR);
    }
  } finally {
    if (!gl.isContextLost()) {
      gl.disable(gl.SCISSOR_TEST);
      // Only the upscale blit touches the read binding; draw-only warm-ups
      // leave the caller's READ_FRAMEBUFFER binding intact.
      if (upscale) gl.bindFramebuffer(gl.READ_FRAMEBUFFER, null);
      gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, null);
    }
  }
  return w * h;
}
