import type { Quality } from "./types.ts";

export const QUALITY = {
  // low intentionally disables HDR MSAA (msaa: 0): with dpr 1, no bloom and no
  // reflection, it is the minimum-GPU tier and renders straight to the canvas.
  low: { dpr: 1, bloom: 0, msaa: 0, reflectionEvery: 1, cascades: [512], reflection: 0, particles: 0.35 },
  // balanced: 1.25 DPR, 2x MSAA, 3 down / 2 up bloom, reflection refreshed every 3rd draw.
  balanced: { dpr: 1.25, bloom: 3, msaa: 2, reflectionEvery: 3, cascades: [1024, 512], reflection: 512, particles: 0.65 },
  high: { dpr: 2, bloom: 6, msaa: 4, reflectionEvery: 1, cascades: [2048, 1024], reflection: 1024, particles: 1 },
} as const;
export function pixelRatio(dpr: number, quality: Quality): number {
  return Math.min(QUALITY[quality].dpr, Math.max(0.5, Number.isFinite(dpr) ? dpr : 1));
}
export function reflectionSize(w: number, h: number, quality: Quality): { width: number; height: number } | null {
  const cap = QUALITY[quality].reflection;
  if (!cap) return null;
  const width = Math.max(1, Math.floor(Number.isFinite(w) ? w / 2 : 1));
  const height = Math.max(1, Math.floor(Number.isFinite(h) ? h / 2 : 1));
  const scale = Math.min(1, cap / Math.max(width, height));
  return { width: Math.max(1, Math.floor(width * scale)), height: Math.max(1, Math.floor(height * scale)) };
}
export interface ClipRect { x: number; y: number; w: number; h: number }
// Visible slice of a W x H backing store, top-left origin in CSS px, converted to
// backing-pixel rows. `bottom` is the GL (bottom-left) origin row. null: draw all.
export function backingScissor(clip: ClipRect | null | undefined, pr: number, W: number, H: number, margin = 0) {
  if (!clip) return null;
  if (!(clip.w > 0) || !(clip.h > 0)) return { empty: true as const, x: 0, bottom: 0, w: 0, h: 0 };
  const m = margin * pr;
  const x0 = Math.max(0, Math.floor(clip.x * pr - m)), x1 = Math.min(W, Math.ceil((clip.x + clip.w) * pr + m));
  const y0 = Math.max(0, Math.floor(clip.y * pr - m)), y1 = Math.min(H, Math.ceil((clip.y + clip.h) * pr + m));
  if (x1 <= x0 || y1 <= y0) return { empty: true as const, x: 0, bottom: 0, w: 0, h: 0 };
  if (x0 === 0 && y0 === 0 && x1 === W && y1 === H) return null;
  return { empty: false as const, x: x0, bottom: H - y1, w: x1 - x0, h: y1 - y0 };
}
// Reflection cadence: refresh every Nth draw, or at once when the view moved.
export function createReflectionGate() {
  let skipped = 0, fresh = false;
  return {
    reset() { skipped = 0; fresh = false; },
    // `moved`: the view, sun, or target changed past its epsilon since the last refresh.
    shouldRender(every: number, moved: boolean): boolean {
      if (!fresh || moved || skipped + 1 >= Math.max(1, every)) { fresh = true; skipped = 0; return true; }
      skipped++; return false;
    },
  };
}
export function createShadowInvalidator() {
  let dirty = true, last: { x: number; y: number; z: number } | null = null, above: boolean | null = null;
  return {
    invalidate() { dirty = true; },
    shouldRender(sun: { x: number; y: number; z: number }): boolean {
      const on = sun.y > 0.02;
      if (above !== on) dirty = true;
      above = on;
      if (!on) return false;
      const length = Math.hypot(sun.x, sun.y, sun.z);
      if (!Number.isFinite(length) || length === 0) return false;
      const x = sun.x / length, y = sun.y / length, z = sun.z / length;
      const moved = !last || x * last.x + y * last.y + z * last.z <= Math.cos(2 * Math.PI / 180) + 1e-12;
      if (!dirty && !moved) return false;
      last = { x, y, z }; dirty = false;
      return true;
    },
  };
}
