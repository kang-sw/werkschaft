/** Canvas-only acceptance seam; the engine measures the returned extra milliseconds. */
export function canvasFrameCost(canvas: HTMLCanvasElement): () => number {
  let cost = 0;
  Object.defineProperty(canvas, "__wsShaderPackFrameCost", {
    configurable: true,
    value: (milliseconds: number) => { cost = Number.isFinite(milliseconds) ? Math.max(0, milliseconds) : 0; },
  });
  return () => cost;
}
