import type { Quality } from "./types.ts";

export const QUALITY = {
  low: { dpr: 1, bloom: 0, cascades: [512], reflection: 0, particles: 0.35 },
  balanced: { dpr: 1.5, bloom: 4, cascades: [1024, 512], reflection: 512, particles: 0.65 },
  high: { dpr: 2, bloom: 6, cascades: [2048, 1024], reflection: 1024, particles: 1 },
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
