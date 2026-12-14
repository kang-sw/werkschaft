import type { Rect, Size } from "../preview-region-capture.ts";

export const ANNOTATION_COLORS = [
  "#FF3B30",
  "#FFD60A",
  "#34C759",
  "#0A84FF",
  "#FFFFFF",
  "#000000",
] as const;

export type AnnotationColor = (typeof ANNOTATION_COLORS)[number];
export const DEFAULT_ANNOTATION_COLOR: AnnotationColor = "#FF3B30";

export const ANNOTATION_WIDTHS = [2, 4, 8] as const;
export type AnnotationWidth = (typeof ANNOTATION_WIDTHS)[number];
export const DEFAULT_ANNOTATION_WIDTH: AnnotationWidth = 4;

export const ANNOTATION_HISTORY_CAP = 100;
export const ERASER_BASE_TOLERANCE_PX = 6;

export type AnnotationTool = "pen" | "eraser";
export type AnnotationMode = "draw" | "adjust";

export type Point = {
  readonly x: number;
  readonly y: number;
};

export type Stroke = {
  readonly id: number;
  readonly color: AnnotationColor;
  readonly width: number;
  readonly points: readonly Point[];
};

export type ContentViewport = {
  displayRect: Rect;
  sourceSize: Size;
};

export type OverlayRenderMapping = {
  layerSize: Size;
  dpr: number;
  contentInLayer: Rect;
  sourceSize: Size;
  clipInLayer?: Rect | null;
};

export type ToolbarPlacement = "bottom" | "top" | "inside-bottom";
export type ToolbarPosition = {
  left: number;
  top: number;
  placement: ToolbarPlacement;
};

function finitePositive(n: number): boolean {
  return Number.isFinite(n) && n > 0;
}

function validViewport(vp: ContentViewport): boolean {
  return (
    finitePositive(vp.displayRect.width) &&
    finitePositive(vp.displayRect.height) &&
    finitePositive(vp.sourceSize.width) &&
    finitePositive(vp.sourceSize.height)
  );
}

export function clientToSource(pt: Point, vp: ContentViewport): Point | null {
  if (!validViewport(vp)) return null;
  const sx = vp.sourceSize.width / vp.displayRect.width;
  const sy = vp.sourceSize.height / vp.displayRect.height;
  return {
    x: (pt.x - vp.displayRect.x) * sx,
    y: (pt.y - vp.displayRect.y) * sy,
  };
}

export function sourceToClient(pt: Point, vp: ContentViewport): Point | null {
  if (!validViewport(vp)) return null;
  const kx = vp.displayRect.width / vp.sourceSize.width;
  const ky = vp.displayRect.height / vp.sourceSize.height;
  return {
    x: vp.displayRect.x + pt.x * kx,
    y: vp.displayRect.y + pt.y * ky,
  };
}

export function sourceScale(vp: ContentViewport): number {
  if (!validViewport(vp)) return 1;
  const sx = vp.sourceSize.width / vp.displayRect.width;
  const sy = vp.sourceSize.height / vp.displayRect.height;
  return (sx + sy) / 2;
}

export function pointInRect(pt: Point, rect: Rect): boolean {
  return (
    pt.x >= rect.x &&
    pt.x <= rect.x + rect.width &&
    pt.y >= rect.y &&
    pt.y <= rect.y + rect.height
  );
}

export function clampPointToRect(pt: Point, rect: Rect): Point {
  return {
    x: Math.max(rect.x, Math.min(rect.x + rect.width, pt.x)),
    y: Math.max(rect.y, Math.min(rect.y + rect.height, pt.y)),
  };
}

export function clampToolbarPosition(
  selInLayer: Rect,
  toolbarSize: Size,
  layerSize: Size,
  opts?: { gap?: number; margin?: number; topSafe?: number },
): ToolbarPosition {
  const gap = opts?.gap ?? 8;
  const margin = opts?.margin ?? 8;
  const topSafe = opts?.topSafe ?? margin;
  const maxLeft = Math.max(margin, layerSize.width - toolbarSize.width - margin);
  const idealLeft = selInLayer.x + (selInLayer.width - toolbarSize.width) / 2;
  const left = Math.max(margin, Math.min(maxLeft, idealLeft));

  const maxTop = Math.max(margin, layerSize.height - toolbarSize.height - margin);
  const belowTop = selInLayer.y + selInLayer.height + gap;
  if (belowTop + toolbarSize.height <= layerSize.height - margin && belowTop >= margin) {
    return { left, top: belowTop, placement: "bottom" };
  }
  const aboveTop = selInLayer.y - gap - toolbarSize.height;
  if (aboveTop >= topSafe && aboveTop <= maxTop) {
    return { left, top: aboveTop, placement: "top" };
  }
  const insideBottom = Math.min(
    selInLayer.y + selInLayer.height - toolbarSize.height - margin,
    maxTop,
  );
  const top = Math.max(margin, Math.min(maxTop, insideBottom));
  return { left, top, placement: "inside-bottom" };
}

export function pointToSegmentDistance(p: Point, a: Point, b: Point): number {
  const dx = b.x - a.x;
  const dy = b.y - a.y;
  const lenSq = dx * dx + dy * dy;
  if (lenSq <= 1e-12) return Math.hypot(p.x - a.x, p.y - a.y);
  const t = Math.max(0, Math.min(1, ((p.x - a.x) * dx + (p.y - a.y) * dy) / lenSq));
  return Math.hypot(p.x - (a.x + t * dx), p.y - (a.y + t * dy));
}

function cross(o: Point, a: Point, b: Point): number {
  return (a.x - o.x) * (b.y - o.y) - (a.y - o.y) * (b.x - o.x);
}

function onSegment(p: Point, a: Point, b: Point): boolean {
  const eps = 1e-9;
  return (
    p.x >= Math.min(a.x, b.x) - eps &&
    p.x <= Math.max(a.x, b.x) + eps &&
    p.y >= Math.min(a.y, b.y) - eps &&
    p.y <= Math.max(a.y, b.y) + eps
  );
}

export function segmentsIntersect(a0: Point, a1: Point, b0: Point, b1: Point): boolean {
  const d1 = cross(b0, b1, a0);
  const d2 = cross(b0, b1, a1);
  const d3 = cross(a0, a1, b0);
  const d4 = cross(a0, a1, b1);
  if (((d1 > 0 && d2 < 0) || (d1 < 0 && d2 > 0)) && ((d3 > 0 && d4 < 0) || (d3 < 0 && d4 > 0))) {
    return true;
  }
  const eps = 1e-9;
  if (Math.abs(d1) <= eps && onSegment(a0, b0, b1)) return true;
  if (Math.abs(d2) <= eps && onSegment(a1, b0, b1)) return true;
  if (Math.abs(d3) <= eps && onSegment(b0, a0, a1)) return true;
  if (Math.abs(d4) <= eps && onSegment(b1, a0, a1)) return true;
  return false;
}

export function segmentToSegmentDistance(a0: Point, a1: Point, b0: Point, b1: Point): number {
  if (segmentsIntersect(a0, a1, b0, b1)) return 0;
  return Math.min(
    pointToSegmentDistance(a0, b0, b1),
    pointToSegmentDistance(a1, b0, b1),
    pointToSegmentDistance(b0, a0, a1),
    pointToSegmentDistance(b1, a0, a1),
  );
}

export function hitTestStroke(stroke: Stroke, p0: Point, p1: Point, tolerance: number): boolean {
  const pts = stroke.points;
  if (pts.length === 0) return false;
  const radius = stroke.width / 2 + Math.max(0, tolerance);
  const segMinX = Math.min(p0.x, p1.x) - radius;
  const segMaxX = Math.max(p0.x, p1.x) + radius;
  const segMinY = Math.min(p0.y, p1.y) - radius;
  const segMaxY = Math.max(p0.y, p1.y) + radius;

  if (pts.length === 1) {
    const pt = pts[0]!;
    if (pt.x < segMinX || pt.x > segMaxX || pt.y < segMinY || pt.y > segMaxY) return false;
    return pointToSegmentDistance(pt, p0, p1) <= radius;
  }

  let minX = Infinity;
  let maxX = -Infinity;
  let minY = Infinity;
  let maxY = -Infinity;
  for (let i = 0; i < pts.length; i++) {
    const pt = pts[i]!;
    if (pt.x < minX) minX = pt.x;
    if (pt.x > maxX) maxX = pt.x;
    if (pt.y < minY) minY = pt.y;
    if (pt.y > maxY) maxY = pt.y;
  }
  if (maxX < segMinX || minX > segMaxX || maxY < segMinY || minY > segMaxY) return false;

  for (let i = 0; i < pts.length - 1; i++) {
    if (segmentToSegmentDistance(pts[i]!, pts[i + 1]!, p0, p1) <= radius) return true;
  }
  return false;
}

export type AnnotationEngine = {
  tool(): AnnotationTool;
  setTool(tool: AnnotationTool): void;
  color(): AnnotationColor;
  setColor(color: AnnotationColor): void;
  width(): AnnotationWidth;
  setWidth(width: AnnotationWidth): void;
  strokes(): readonly Stroke[];
  activeStroke(): Stroke | null;
  hasStrokes(): boolean;
  canUndo(): boolean;
  canRedo(): boolean;
  undoCount(): number;
  redoCount(): number;
  beginStroke(pt: Point, sourcePerDisplayPx: number): Stroke;
  appendStrokePoint(pt: Point, sourcePerDisplayPx: number): boolean;
  endStroke(): boolean;
  cancelActiveStroke(): boolean;
  beginErase(pt: Point, sourcePerDisplayPx: number): boolean;
  moveErase(pt: Point, sourcePerDisplayPx: number): boolean;
  endErase(): boolean;
  clear(): boolean;
  undo(): boolean;
  redo(): boolean;
  clearSilent(): void;
  reset(): void;
  dispose(): void;
};

type MutableStroke = {
  id: number;
  color: AnnotationColor;
  width: number;
  points: Point[];
};

export function createAnnotationEngine(opts?: { historyCap?: number }): AnnotationEngine {
  const cap = Math.max(1, Math.floor(opts?.historyCap ?? ANNOTATION_HISTORY_CAP));
  let nextId = 1;
  let currentTool: AnnotationTool = "pen";
  let currentColor: AnnotationColor = DEFAULT_ANNOTATION_COLOR;
  let currentWidth: AnnotationWidth = DEFAULT_ANNOTATION_WIDTH;
  let committed: readonly Stroke[] = [];
  let draft: MutableStroke | null = null;
  let eraseGesture: { last: Point; pushed: boolean; removedAny: boolean } | null = null;
  let undoStack: (readonly Stroke[])[] = [];
  let redoStack: (readonly Stroke[])[] = [];

  function pushUndo(snapshot: readonly Stroke[]): void {
    undoStack.push(snapshot);
    if (undoStack.length > cap) undoStack.splice(0, undoStack.length - cap);
    redoStack = [];
  }

  function eraseBetween(p0: Point, p1: Point, sourcePerDisplayPx: number): boolean {
    if (committed.length === 0) return false;
    const scale = finitePositive(sourcePerDisplayPx) ? sourcePerDisplayPx : 1;
    const tolerance = ERASER_BASE_TOLERANCE_PX * scale;
    let removed = false;
    const remaining: Stroke[] = [];
    for (let i = 0; i < committed.length; i++) {
      const s = committed[i]!;
      if (hitTestStroke(s, p0, p1, tolerance)) removed = true;
      else remaining.push(s);
    }
    if (!removed) return false;
    if (eraseGesture && !eraseGesture.pushed) {
      pushUndo(committed);
      eraseGesture.pushed = true;
    } else if (!eraseGesture) {
      pushUndo(committed);
    }
    if (eraseGesture) eraseGesture.removedAny = true;
    committed = remaining;
    return true;
  }

  function reset(): void {
    currentTool = "pen";
    currentColor = DEFAULT_ANNOTATION_COLOR;
    currentWidth = DEFAULT_ANNOTATION_WIDTH;
    committed = [];
    draft = null;
    eraseGesture = null;
    undoStack = [];
    redoStack = [];
  }

  return {
    tool: () => currentTool,
    setTool(tool) {
      currentTool = tool;
    },
    color: () => currentColor,
    setColor(color) {
      if ((ANNOTATION_COLORS as readonly string[]).includes(color)) currentColor = color;
    },
    width: () => currentWidth,
    setWidth(width) {
      if ((ANNOTATION_WIDTHS as readonly number[]).includes(width)) currentWidth = width;
    },
    strokes: () => committed,
    activeStroke: () => draft,
    hasStrokes: () => committed.length > 0 || draft !== null,
    canUndo: () => undoStack.length > 0,
    canRedo: () => redoStack.length > 0,
    undoCount: () => undoStack.length,
    redoCount: () => redoStack.length,

    beginStroke(pt, sourcePerDisplayPx) {
      eraseGesture = null;
      const scale = finitePositive(sourcePerDisplayPx) ? sourcePerDisplayPx : 1;
      draft = {
        id: nextId++,
        color: currentColor,
        width: currentWidth * scale,
        points: [{ x: pt.x, y: pt.y }],
      };
      return draft;
    },

    appendStrokePoint(pt, sourcePerDisplayPx) {
      if (!draft) return false;
      const prev = draft.points[draft.points.length - 1];
      const scale = finitePositive(sourcePerDisplayPx) ? sourcePerDisplayPx : 1;
      const minDist = 0.5 * scale;
      if (prev && Math.hypot(pt.x - prev.x, pt.y - prev.y) < minDist) return false;
      draft.points.push({ x: pt.x, y: pt.y });
      return true;
    },

    endStroke() {
      if (!draft) return false;
      const finished: Stroke = {
        id: draft.id,
        color: draft.color,
        width: draft.width,
        points: draft.points.slice(),
      };
      draft = null;
      if (finished.points.length === 0) return false;
      pushUndo(committed);
      committed = committed.concat(finished);
      return true;
    },

    cancelActiveStroke() {
      if (!draft) return false;
      draft = null;
      return true;
    },

    beginErase(pt, sourcePerDisplayPx) {
      draft = null;
      const point = { x: pt.x, y: pt.y };
      eraseGesture = { last: point, pushed: false, removedAny: false };
      return eraseBetween(point, point, sourcePerDisplayPx);
    },

    moveErase(pt, sourcePerDisplayPx) {
      const point = { x: pt.x, y: pt.y };
      if (!eraseGesture) {
        eraseGesture = { last: point, pushed: false, removedAny: false };
        return eraseBetween(point, point, sourcePerDisplayPx);
      }
      const prev = eraseGesture.last;
      eraseGesture.last = point;
      return eraseBetween(prev, point, sourcePerDisplayPx);
    },

    endErase() {
      if (!eraseGesture) return false;
      const removed = eraseGesture.removedAny;
      eraseGesture = null;
      return removed;
    },

    clear() {
      draft = null;
      eraseGesture = null;
      if (committed.length === 0) return false;
      pushUndo(committed);
      committed = [];
      return true;
    },

    undo() {
      draft = null;
      eraseGesture = null;
      if (undoStack.length === 0) return false;
      const prev = undoStack.pop()!;
      redoStack.push(committed);
      if (redoStack.length > cap) redoStack.splice(0, redoStack.length - cap);
      committed = prev;
      return true;
    },

    redo() {
      draft = null;
      eraseGesture = null;
      if (redoStack.length === 0) return false;
      const next = redoStack.pop()!;
      undoStack.push(committed);
      if (undoStack.length > cap) undoStack.splice(0, undoStack.length - cap);
      committed = next;
      return true;
    },

    clearSilent() {
      draft = null;
      eraseGesture = null;
      committed = [];
      undoStack = [];
      redoStack = [];
    },

    reset,
    dispose: reset,
  };
}

function drawStroke(ctx: CanvasRenderingContext2D, stroke: Stroke): void {
  const pts = stroke.points;
  if (pts.length === 0) return;
  if (pts.length === 1) {
    const p0 = pts[0]!;
    ctx.fillStyle = stroke.color;
    ctx.beginPath();
    ctx.arc(p0.x, p0.y, stroke.width / 2, 0, Math.PI * 2);
    ctx.fill();
    return;
  }
  ctx.strokeStyle = stroke.color;
  ctx.lineWidth = stroke.width;
  ctx.lineCap = "round";
  ctx.lineJoin = "round";
  ctx.beginPath();
  const p0 = pts[0]!;
  ctx.moveTo(p0.x, p0.y);
  if (pts.length === 2) {
    const p1 = pts[1]!;
    ctx.lineTo(p1.x, p1.y);
  } else {
    for (let i = 1; i < pts.length - 1; i++) {
      const curr = pts[i]!;
      const next = pts[i + 1]!;
      ctx.quadraticCurveTo(curr.x, curr.y, (curr.x + next.x) / 2, (curr.y + next.y) / 2);
    }
    const last = pts[pts.length - 1]!;
    ctx.lineTo(last.x, last.y);
  }
  ctx.stroke();
}

export function renderStrokes(
  ctx: CanvasRenderingContext2D,
  strokes: readonly Stroke[],
  activeStroke?: Stroke | null,
): void {
  if (typeof ctx.beginPath !== "function") return;
  for (let i = 0; i < strokes.length; i++) drawStroke(ctx, strokes[i]!);
  if (activeStroke) drawStroke(ctx, activeStroke);
}

export function renderOverlayCanvas(
  canvas: HTMLCanvasElement,
  strokes: readonly Stroke[],
  activeStroke: Stroke | null,
  mapping: OverlayRenderMapping,
): void {
  const dpr = finitePositive(mapping.dpr) ? mapping.dpr : 1;
  const lw = Math.max(0, mapping.layerSize.width);
  const lh = Math.max(0, mapping.layerSize.height);
  const targetW = Math.max(1, Math.round(lw * dpr));
  const targetH = Math.max(1, Math.round(lh * dpr));
  if (canvas.width !== targetW) canvas.width = targetW;
  if (canvas.height !== targetH) canvas.height = targetH;
  const ctx = canvas.getContext("2d");
  if (!ctx || typeof ctx.clearRect !== "function") return;
  if (typeof ctx.setTransform === "function") ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  ctx.clearRect(0, 0, lw, lh);
  if (strokes.length === 0 && !activeStroke) return;
  if (
    !finitePositive(mapping.contentInLayer.width) ||
    !finitePositive(mapping.contentInLayer.height) ||
    !finitePositive(mapping.sourceSize.width) ||
    !finitePositive(mapping.sourceSize.height)
  ) {
    return;
  }
  ctx.save();
  if (mapping.clipInLayer) {
    ctx.beginPath();
    ctx.rect(
      mapping.clipInLayer.x,
      mapping.clipInLayer.y,
      mapping.clipInLayer.width,
      mapping.clipInLayer.height,
    );
    ctx.clip();
  }
  ctx.translate(mapping.contentInLayer.x, mapping.contentInLayer.y);
  ctx.scale(
    mapping.contentInLayer.width / mapping.sourceSize.width,
    mapping.contentInLayer.height / mapping.sourceSize.height,
  );
  renderStrokes(ctx, strokes, activeStroke);
  ctx.restore();
}

export function compositeStrokesOnCanvas(
  ctx: CanvasRenderingContext2D,
  strokes: readonly Stroke[],
  cropRect: Rect,
  targetSize: Size,
): void {
  if (
    strokes.length === 0 ||
    !finitePositive(cropRect.width) ||
    !finitePositive(cropRect.height) ||
    !finitePositive(targetSize.width) ||
    !finitePositive(targetSize.height) ||
    typeof ctx.save !== "function"
  ) {
    return;
  }
  ctx.save();
  if (typeof ctx.beginPath === "function" && typeof ctx.rect === "function" && typeof ctx.clip === "function") {
    ctx.beginPath();
    ctx.rect(0, 0, targetSize.width, targetSize.height);
    ctx.clip();
  }
  ctx.scale(targetSize.width / cropRect.width, targetSize.height / cropRect.height);
  ctx.translate(-cropRect.x, -cropRect.y);
  renderStrokes(ctx, strokes);
  ctx.restore();
}

export async function compositeStrokesOnBlob(
  doc: Document,
  blob: Blob,
  strokes: readonly Stroke[],
  cropRect: Rect,
): Promise<Blob> {
  if (strokes.length === 0 || !finitePositive(cropRect.width) || !finitePositive(cropRect.height)) {
    return blob;
  }
  if (typeof createImageBitmap !== "function") return blob;
  let bitmap: ImageBitmap | null = null;
  try {
    bitmap = await createImageBitmap(blob);
    const cv = doc.createElement("canvas");
    cv.width = bitmap.width;
    cv.height = bitmap.height;
    const ctx = cv.getContext("2d");
    if (!ctx) return blob;
    ctx.drawImage(bitmap, 0, 0);
    compositeStrokesOnCanvas(ctx, strokes, cropRect, { width: bitmap.width, height: bitmap.height });
    const baked = await new Promise<Blob | null>((resolve) => cv.toBlob(resolve, "image/png"));
    return baked && baked.type === "image/png" && baked.size > 0 ? baked : blob;
  } catch {
    return blob;
  } finally {
    bitmap?.close();
  }
}
