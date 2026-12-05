export interface InkPoint { x: number; y: number }
export type InkTool = "pencil" | "eraser";

/** Mutates a reusable point so pointermove allocates no point objects. */
export function mapInkPoint(out: InkPoint, x: number, y: number, rect: Pick<DOMRect, "left" | "top" | "width" | "height">) {
  out.x = (x - rect.left) * 1024 / rect.width;
  out.y = (y - rect.top) * 1024 / rect.height;
  return out;
}

export function drawInkSegment(ctx: CanvasRenderingContext2D, p: InkPoint, q: InkPoint, tool: InkTool, color: string, cssWidth: number) {
  ctx.globalCompositeOperation = tool === "eraser" ? "destination-out" : "source-over";
  ctx.strokeStyle = ctx.fillStyle = color;
  ctx.lineWidth = (tool === "eraser" ? 36 : 3.5) * 1024 / cssWidth;
  ctx.lineCap = ctx.lineJoin = "round";
  ctx.beginPath(); ctx.moveTo(p.x, p.y); ctx.lineTo(q.x, q.y); ctx.stroke();
  if (p.x === q.x && p.y === q.y) {
    ctx.beginPath(); ctx.arc(p.x, p.y, ctx.lineWidth / 2, 0, Math.PI * 2); ctx.fill();
  }
  ctx.globalCompositeOperation = "source-over";
}

export function createInkHistory(ctx: CanvasRenderingContext2D) {
  const history: ImageData[] = [];
  return {
    get depth() { return history.length; },
    save() { history.push(ctx.getImageData(0, 0, 1024, 1024)); if (history.length > 20) history.shift(); },
    undo() { const image = history.pop(); if (image) ctx.putImageData(image, 0, 0); },
    dispose() { history.length = 0; },
  };
}
