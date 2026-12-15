export function normalizeFrameCost(milliseconds: number): number {
  return Number.isFinite(milliseconds) ? Math.max(0, milliseconds) : 0;
}

/** Canvas-only acceptance seam; the engine measures the returned extra milliseconds. */
export function canvasFrameCost(canvas: HTMLCanvasElement, onChange?: (cost: number) => void): () => number {
  let cost = 0;
  Object.defineProperty(canvas, "__wsShaderPackFrameCost", {
    configurable: true,
    value: (milliseconds: number) => {
      cost = normalizeFrameCost(milliseconds);
      onChange?.(cost);
    },
  });
  return () => cost;
}
