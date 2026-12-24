export const STORAGE_KEY = "ws.companion.launcher.position";
export const BUTTON_SIZE = 44;
export const DRAG_THRESHOLD_PX = 6;
export const KEYBOARD_STEP_PX = 16;
export const KEYBOARD_FAST_STEP_PX = 48;

const CONTENT_EDGE_INSET = 8;
export const VIEWPORT_MARGIN = 12;
const BOTTOM_BAR_GAP = 10;
const BOARD_INSET_X = 12;
const BOARD_INSET_Y = 12;
const COMPOSER_GAP = 10;
const OBSTACLE_GAP = 8;
const POPUP_GAP = 10;
const POPUP_DEFAULT_W = 360;
const POPUP_DEFAULT_H = 540;
const POPUP_MIN_USABLE = 240;
const POPUP_FALLBACK_BOTTOM_CLEAR = 38;
const POPUP_CARET_MIN = 28;
const POPUP_CARET_TOP_PAD = 36;
const TIP_TOP_THRESHOLD = 48;
const TIP_RIGHT_THRESHOLD = 160;

export type LauncherLayoutMode = "single" | "split";
export type PopupPlacementSide = "above" | "below" | "right" | "left";
export type PopupCaretSide = "none" | "left" | "right";

export interface RectLike {
  left: number;
  top: number;
  right: number;
  bottom: number;
  width: number;
  height: number;
}

export interface LauncherPoint {
  x: number;
  y: number;
}

export interface LauncherStoredPositions {
  single?: LauncherPoint;
  split?: LauncherPoint;
}

export interface ViewportSize {
  width: number;
  height: number;
}

export interface PopupSize {
  width: number;
  height: number;
}

export interface ShellMetrics {
  viewport: ViewportSize;
  well?: RectLike | null;
  topFixedBottom?: number;
  bottomFixedTop?: number;
}

export interface LayoutMeasurement {
  leftPane?: RectLike | null;
  rightBoard?: RectLike | null;
  composer?: RectLike | null;
  obstacles?: readonly RectLike[];
}

export interface ContentBounds {
  left: number;
  top: number;
  right: number;
  bottom: number;
  minX: number;
  maxX: number;
  minY: number;
  maxY: number;
  buttonSize: number;
}

export interface FloatingPopupRect {
  left: number;
  top: number;
  width: number;
  height: number;
  caretSide: PopupCaretSide;
  caretBottom: number;
  placement: PopupPlacementSide;
}

export interface TooltipAlignment {
  x: "left" | "right";
  y: "above" | "below";
}

export interface StorageLike {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
  removeItem(key: string): void;
}

export interface ShellMeasurementResult {
  shell: ShellMetrics;
  measurement: LayoutMeasurement;
  layout: LauncherLayoutMode;
  bounds: ContentBounds;
  popupSafeArea: RectLike;
  frameElement: HTMLIFrameElement | null;
  frameDocument: Document | null;
}

export interface LauncherDragState {
  layout: LauncherLayoutMode;
  point: LauncherPoint;
  bounds: ContentBounds;
  popupSafeArea: RectLike;
  preferred: LauncherStoredPositions;
  dragging: boolean;
  isCustom: boolean;
}

export interface DragPointerEventLike {
  pointerId?: number;
  button?: number;
  isPrimary?: boolean;
  clientX: number;
  clientY: number;
  preventDefault?: () => void;
}

export interface DragKeyEventLike {
  key: string;
  shiftKey?: boolean;
  altKey?: boolean;
  ctrlKey?: boolean;
  metaKey?: boolean;
  preventDefault?: () => void;
  stopPropagation?: () => void;
}

export interface DragTargetLike {
  setPointerCapture?: (pointerId: number) => void;
  releasePointerCapture?: (pointerId: number) => void;
  hasPointerCapture?: (pointerId: number) => boolean;
  addEventListener: (type: string, listener: (event: unknown) => void, options?: unknown) => void;
  removeEventListener: (type: string, listener: (event: unknown) => void, options?: unknown) => void;
}

export interface DragEventTargetLike {
  addEventListener: (type: string, listener: (event: unknown) => void, options?: unknown) => void;
  removeEventListener: (type: string, listener: (event: unknown) => void, options?: unknown) => void;
}

export interface DragControllerOptions {
  button: DragTargetLike;
  doc: DragEventTargetLike;
  win: DragEventTargetLike;
  storage?: StorageLike | null;
  buttonSize?: number;
  isFloating: () => boolean;
  measure: () => {
    layout: LauncherLayoutMode;
    measurement: LayoutMeasurement;
    bounds: ContentBounds;
    popupSafeArea: RectLike;
  };
  applyPosition: (point: LauncherPoint, tip: TooltipAlignment, bounds: ContentBounds) => void;
  onDragStateChange?: (dragging: boolean) => void;
  onReposition?: () => void;
  raf?: (cb: () => void) => number;
  cancelRaf?: (id: number) => void;
  scheduleMicroClear?: (cb: () => void) => ReturnType<typeof setTimeout>;
  cancelMicroClear?: (id: ReturnType<typeof setTimeout>) => void;
}

export interface DragController {
  sync(force?: boolean): LauncherDragState;
  isDragging(): boolean;
  shouldSuppressClick(): boolean;
  cancel(restore?: boolean): void;
  resetLayout(layout?: LauncherLayoutMode): LauncherPoint;
  getState(): LauncherDragState;
  getPopupSafeArea(): RectLike;
  handlePointerDown(event: DragPointerEventLike): void;
  handleKeyDown(event: DragKeyEventLike): boolean;
  dispose(): void;
}

function clamp(value: number, min: number, max: number): number {
  if (max < min) return min;
  return Math.min(Math.max(value, min), max);
}

export function finiteNumber(value: unknown): number | null {
  return typeof value === "number" && Number.isFinite(value) ? value : null;
}

function validRect(rect: RectLike | null | undefined): rect is RectLike {
  return !!rect &&
    Number.isFinite(rect.left) &&
    Number.isFinite(rect.top) &&
    Number.isFinite(rect.right) &&
    Number.isFinite(rect.bottom) &&
    Number.isFinite(rect.width) &&
    Number.isFinite(rect.height) &&
    rect.width > 0 &&
    rect.height > 0;
}

function rectsOverlap(a: RectLike, b: RectLike): boolean {
  return a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom;
}

function makeButtonRect(x: number, y: number, size: number): RectLike {
  return { left: x, top: y, right: x + size, bottom: y + size, width: size, height: size };
}

function sanitizePoint(raw: unknown): LauncherPoint | undefined {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return undefined;
  const candidate = raw as { x?: unknown; y?: unknown };
  const x = finiteNumber(candidate.x);
  const y = finiteNumber(candidate.y);
  if (x === null || y === null) return undefined;
  return { x: Math.round(x), y: Math.round(y) };
}

export function readStoredPositions(storage: StorageLike | null | undefined): LauncherStoredPositions {
  if (!storage) return {};
  try {
    const raw = storage.getItem(STORAGE_KEY);
    if (!raw) return {};
    const parsed: unknown = JSON.parse(raw);
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return {};
    const obj = parsed as { single?: unknown; split?: unknown };
    const result: LauncherStoredPositions = {};
    const single = sanitizePoint(obj.single);
    const split = sanitizePoint(obj.split);
    if (single) result.single = single;
    if (split) result.split = split;
    return result;
  } catch {
    return {};
  }
}

export function writeStoredPositions(
  storage: StorageLike | null | undefined,
  positions: LauncherStoredPositions,
): boolean {
  if (!storage) return false;
  try {
    const clean: LauncherStoredPositions = {};
    if (positions.single) {
      const p = sanitizePoint(positions.single);
      if (p) clean.single = p;
    }
    if (positions.split) {
      const p = sanitizePoint(positions.split);
      if (p) clean.split = p;
    }
    if (!clean.single && !clean.split) {
      storage.removeItem(STORAGE_KEY);
    } else {
      storage.setItem(STORAGE_KEY, JSON.stringify(clean));
    }
    return true;
  } catch {
    return false;
  }
}

export function detectLayoutMode(measurement: LayoutMeasurement | null | undefined): LauncherLayoutMode {
  const left = measurement?.leftPane;
  const right = measurement?.rightBoard;
  if (!validRect(left) || !validRect(right)) return "single";
  const verticalOverlap = Math.min(left.bottom, right.bottom) - Math.max(left.top, right.top);
  if (verticalOverlap <= 40) return "single";
  const sideThreshold = left.left + Math.min(left.width * 0.5, 100);
  return right.left >= sideThreshold ? "split" : "single";
}

export function computeContentBounds(shell: ShellMetrics, buttonSize = BUTTON_SIZE): ContentBounds {
  const vw = Math.max(200, finiteNumber(shell.viewport.width) ?? 1280);
  const vh = Math.max(200, finiteNumber(shell.viewport.height) ?? 800);
  const size = Math.max(16, Math.round(finiteNumber(buttonSize) ?? BUTTON_SIZE));
  const well = validRect(shell.well) ? shell.well : null;

  const topFixed = Math.max(0, finiteNumber(shell.topFixedBottom) ?? 0);
  const bottomFixed = finiteNumber(shell.bottomFixedTop);
  const baseLeft = well ? Math.max(0, well.left) : 0;
  const baseRight = well ? Math.min(vw, well.right) : vw;
  const baseTop = Math.max(topFixed, well ? well.top : 0);
  const baseBottom = Math.min(
    vh,
    bottomFixed !== null && bottomFixed > 0 ? bottomFixed : vh,
    well ? well.bottom : vh,
  );

  const left = Math.round(Math.max(baseLeft + 6, VIEWPORT_MARGIN));
  const right = Math.round(Math.min(baseRight - 6, vw - VIEWPORT_MARGIN));
  const top = Math.round(Math.max(baseTop + CONTENT_EDGE_INSET, VIEWPORT_MARGIN));
  const bottom = Math.round(Math.min(baseBottom - BOTTOM_BAR_GAP, vh - VIEWPORT_MARGIN));

  const minX = Math.max(0, Math.min(left, Math.max(0, vw - size)));
  const maxX = Math.max(minX, Math.min(vw - size, right - size));
  const minY = Math.max(0, Math.min(top, Math.max(0, vh - size)));
  const maxY = Math.max(minY, Math.min(vh - size, bottom - size));

  return {
    left: minX,
    top: minY,
    right: maxX + size,
    bottom: maxY + size,
    minX,
    maxX,
    minY,
    maxY,
    buttonSize: size,
  };
}

export function clampPoint(point: LauncherPoint, bounds: ContentBounds): LauncherPoint {
  return {
    x: Math.round(clamp(point.x, bounds.minX, bounds.maxX)),
    y: Math.round(clamp(point.y, bounds.minY, bounds.maxY)),
  };
}

function clearVerticalObstacles(
  x: number,
  y: number,
  size: number,
  obstacles: readonly RectLike[],
  bounds: ContentBounds,
): LauncherPoint {
  let nextY = y;
  for (let pass = 0; pass < 3; pass++) {
    const box = makeButtonRect(x, nextY, size);
    let moved = false;
    for (const obs of obstacles) {
      if (!validRect(obs) || !rectsOverlap(box, obs)) continue;
      const above = Math.round(obs.top - OBSTACLE_GAP - size);
      if (above >= bounds.minY && above < nextY) {
        nextY = above;
        moved = true;
      }
    }
    if (!moved) break;
  }
  return clampPoint({ x, y: nextY }, bounds);
}

export function computeDefaultPosition(
  layout: LauncherLayoutMode,
  measurement: LayoutMeasurement | null | undefined,
  bounds: ContentBounds,
  buttonSize = bounds.buttonSize || BUTTON_SIZE,
): LauncherPoint {
  const size = Math.max(16, Math.round(buttonSize));
  const obstacles = (measurement?.obstacles ?? []).filter(validRect);

  if (layout === "split" && validRect(measurement?.rightBoard)) {
    const board = measurement.rightBoard;
    let x = Math.round(board.left + BOARD_INSET_X);
    if (validRect(measurement.leftPane)) {
      x = Math.max(x, Math.round(measurement.leftPane.right + OBSTACLE_GAP));
    }
    if (validRect(measurement.composer)) {
      x = Math.max(x, Math.round(measurement.composer.right + OBSTACLE_GAP));
    }
    x = clamp(x, bounds.minX, bounds.maxX);
    let y = clamp(Math.round(Math.min(board.bottom - BOARD_INSET_Y - size, bounds.maxY)), bounds.minY, bounds.maxY);

    // If a narrow board brings a right-side control (such as the board dial) close,
    // nudge left toward the board's inner edge before lifting above any bottom obstacle.
    for (let pass = 0; pass < 2; pass++) {
      let moved = false;
      for (const obs of obstacles) {
        const box = makeButtonRect(x, y, size);
        if (!rectsOverlap(box, obs)) continue;
        if (obs.left > board.left + size + 4) {
          const leftCandidate = clamp(Math.round(obs.left - OBSTACLE_GAP - size), Math.max(bounds.minX, Math.round(board.left + 4)), bounds.maxX);
          if (!rectsOverlap(makeButtonRect(leftCandidate, y, size), obs)) {
            if (leftCandidate !== x) {
              x = leftCandidate;
              moved = true;
            }
            continue;
          }
        }
        const above = Math.round(obs.top - OBSTACLE_GAP - size);
        if (above >= bounds.minY && above < y) {
          y = above;
          moved = true;
        }
      }
      if (!moved) break;
    }
    return clampPoint({ x, y }, bounds);
  }

  // One-column mode: start at the left edge just above the visible composer
  // and nearby controls, or above the bottom bar when no composer is visible.
  if (validRect(measurement?.composer)) {
    const composer = measurement.composer;
    const x = clamp(Math.round(composer.left), bounds.minX, bounds.maxX);
    const initialY = clamp(Math.round(composer.top - COMPOSER_GAP - size), bounds.minY, bounds.maxY);
    return clearVerticalObstacles(x, initialY, size, obstacles, bounds);
  }

  const pane = validRect(measurement?.rightBoard)
    ? measurement.rightBoard
    : validRect(measurement?.leftPane)
      ? measurement.leftPane
      : null;
  const x = pane
    ? clamp(Math.round(pane.left + BOARD_INSET_X), bounds.minX, bounds.maxX)
    : bounds.minX;
  return clearVerticalObstacles(x, bounds.maxY, size, obstacles, bounds);
}

export function resolveLauncherPosition(input: {
  layout: LauncherLayoutMode;
  preferred: LauncherStoredPositions;
  measurement: LayoutMeasurement | null | undefined;
  bounds: ContentBounds;
  buttonSize?: number;
}): { point: LauncherPoint; isCustom: boolean } {
  const saved = input.preferred[input.layout];
  if (saved) {
    return {
      point: clampPoint(saved, input.bounds),
      isCustom: true,
    };
  }
  return {
    point: computeDefaultPosition(input.layout, input.measurement, input.bounds, input.buttonSize ?? input.bounds.buttonSize),
    isCustom: false,
  };
}

export function computeTooltipAlignment(
  point: LauncherPoint,
  bounds: ContentBounds,
  viewportWidth?: number,
): TooltipAlignment {
  const vw = Math.max(bounds.right, finiteNumber(viewportWidth) ?? bounds.right);
  return {
    x: vw - (point.x + bounds.buttonSize) < TIP_RIGHT_THRESHOLD ? "right" : "left",
    y: point.y - bounds.top < TIP_TOP_THRESHOLD ? "below" : "above",
  };
}

export function computePopupSafeArea(shell: ShellMetrics): RectLike {
  const vw = Math.max(320, finiteNumber(shell.viewport.width) ?? 1280);
  const vh = Math.max(320, finiteNumber(shell.viewport.height) ?? 800);
  const topFixed = Math.max(0, finiteNumber(shell.topFixedBottom) ?? 0);
  const bottomFixed = finiteNumber(shell.bottomFixedTop);
  const left = VIEWPORT_MARGIN;
  const right = Math.max(left + POPUP_MIN_USABLE, vw - VIEWPORT_MARGIN);
  const top = Math.round(Math.max(VIEWPORT_MARGIN, topFixed + CONTENT_EDGE_INSET));
  const bottomLimit = bottomFixed !== null && bottomFixed > 0
    ? bottomFixed - VIEWPORT_MARGIN
    : vh - POPUP_FALLBACK_BOTTOM_CLEAR;
  const bottom = Math.round(Math.max(top + POPUP_MIN_USABLE, Math.min(vh - VIEWPORT_MARGIN, bottomLimit)));
  return {
    left,
    top,
    right,
    bottom,
    width: Math.max(0, right - left),
    height: Math.max(0, bottom - top),
  };
}

export function computeFloatingPopupRect(
  anchor: RectLike | null | undefined,
  viewport: ViewportSize,
  size?: PopupSize | null,
  safeArea?: RectLike | null,
): FloatingPopupRect | null {
  if (!validRect(anchor)) return null;
  const vw = Math.max(320, finiteNumber(viewport.width) ?? 1280);
  const vh = Math.max(320, finiteNumber(viewport.height) ?? 800);
  const area: RectLike = validRect(safeArea)
    ? {
        left: Math.max(VIEWPORT_MARGIN, Math.round(safeArea.left)),
        top: Math.max(VIEWPORT_MARGIN, Math.round(safeArea.top)),
        right: Math.min(vw - VIEWPORT_MARGIN, Math.round(safeArea.right)),
        bottom: Math.min(vh - VIEWPORT_MARGIN, Math.round(safeArea.bottom)),
        width: 0,
        height: 0,
      }
    : {
        left: VIEWPORT_MARGIN,
        top: VIEWPORT_MARGIN,
        right: vw - VIEWPORT_MARGIN,
        bottom: Math.max(VIEWPORT_MARGIN + POPUP_MIN_USABLE, vh - POPUP_FALLBACK_BOTTOM_CLEAR),
        width: 0,
        height: 0,
      };
  area.width = Math.max(1, area.right - area.left);
  area.height = Math.max(1, area.bottom - area.top);

  const desiredW = Math.max(1, Math.round(finiteNumber(size?.width) ?? POPUP_DEFAULT_W));
  const desiredH = Math.max(1, Math.round(finiteNumber(size?.height) ?? POPUP_DEFAULT_H));
  const w = Math.min(desiredW, area.width);
  const h = Math.min(desiredH, area.height);

  const roomAbove = Math.floor(anchor.top - POPUP_GAP - area.top);
  const roomBelow = Math.floor(area.bottom - (anchor.bottom + POPUP_GAP));
  const roomRight = Math.floor(area.right - (anchor.right + POPUP_GAP));
  const roomLeft = Math.floor(anchor.left - POPUP_GAP - area.left);

  interface Candidate {
    side: PopupPlacementSide;
    fitsFull: boolean;
    usable: boolean;
    fitW: number;
    fitH: number;
    room: number;
  }

  const candidates: Candidate[] = [
    {
      side: "above",
      fitsFull: roomAbove >= h,
      usable: roomAbove >= Math.min(POPUP_MIN_USABLE, h),
      fitW: w,
      fitH: Math.min(h, Math.max(0, roomAbove)),
      room: roomAbove,
    },
    {
      side: "below",
      fitsFull: roomBelow >= h,
      usable: roomBelow >= Math.min(POPUP_MIN_USABLE, h),
      fitW: w,
      fitH: Math.min(h, Math.max(0, roomBelow)),
      room: roomBelow,
    },
    {
      side: "right",
      fitsFull: roomRight >= w,
      usable: roomRight >= Math.min(POPUP_MIN_USABLE, w),
      fitW: Math.min(w, Math.max(0, roomRight)),
      fitH: h,
      room: roomRight,
    },
    {
      side: "left",
      fitsFull: roomLeft >= w,
      usable: roomLeft >= Math.min(POPUP_MIN_USABLE, w),
      fitW: Math.min(w, Math.max(0, roomLeft)),
      fitH: h,
      room: roomLeft,
    },
  ];

  const fullFit = candidates.find((c) => c.fitsFull);
  let chosen: Candidate;
  let constrained = false;
  if (fullFit) {
    chosen = fullFit;
  } else {
    const usable = candidates.filter((c) => c.usable);
    if (usable.length > 0) {
      chosen = usable.reduce((best, cur) => (cur.fitW * cur.fitH > best.fitW * best.fitH ? cur : best));
    } else {
      constrained = true;
      chosen = candidates.reduce((best, cur) => (cur.room > best.room ? cur : best));
    }
  }

  const finalW = Math.round(constrained ? w : chosen.fitW);
  const finalH = Math.round(constrained ? h : chosen.fitH);
  const anchorMidY = anchor.top + anchor.height * 0.5;

  let left: number;
  let top: number;
  let caretSide: PopupCaretSide = "none";
  let caretBottom = 0;

  switch (chosen.side) {
    case "above":
      left = clamp(Math.round(anchor.left), area.left, area.right - finalW);
      top = clamp(Math.round(anchor.top - POPUP_GAP - finalH), area.top, area.bottom - finalH);
      break;
    case "below":
      left = clamp(Math.round(anchor.left), area.left, area.right - finalW);
      top = clamp(Math.round(anchor.bottom + POPUP_GAP), area.top, area.bottom - finalH);
      break;
    case "right": {
      left = clamp(Math.round(anchor.right + POPUP_GAP), area.left, area.right - finalW);
      const desiredBottom = Math.min(area.bottom, Math.max(anchor.bottom, area.top + finalH));
      top = clamp(Math.round(desiredBottom - finalH), area.top, area.bottom - finalH);
      if (!constrained) {
        caretSide = "left";
        caretBottom = Math.round(clamp(top + finalH - anchorMidY, POPUP_CARET_MIN, Math.max(POPUP_CARET_MIN, finalH - POPUP_CARET_TOP_PAD)));
      }
      break;
    }
    case "left": {
      left = clamp(Math.round(anchor.left - POPUP_GAP - finalW), area.left, area.right - finalW);
      const desiredBottom = Math.min(area.bottom, Math.max(anchor.bottom, area.top + finalH));
      top = clamp(Math.round(desiredBottom - finalH), area.top, area.bottom - finalH);
      if (!constrained) {
        caretSide = "right";
        caretBottom = Math.round(clamp(top + finalH - anchorMidY, POPUP_CARET_MIN, Math.max(POPUP_CARET_MIN, finalH - POPUP_CARET_TOP_PAD)));
      }
      break;
    }
  }

  return {
    left: Math.round(left),
    top: Math.round(top),
    width: finalW,
    height: finalH,
    caretSide,
    caretBottom,
    placement: chosen.side,
  };
}

