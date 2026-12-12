export const STORAGE_KEY = "ws.companion.launcher.position";
export const BUTTON_SIZE = 44;
export const DRAG_THRESHOLD_PX = 6;
export const KEYBOARD_STEP_PX = 16;
export const KEYBOARD_FAST_STEP_PX = 48;

const CONTENT_EDGE_INSET = 8;
const VIEWPORT_MARGIN = 12;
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

function finiteNumber(value: unknown): number | null {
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

function readVisibleElementRect(el: Element | null | undefined, dx = 0, dy = 0): RectLike | null {
  if (!el || typeof el.getBoundingClientRect !== "function") return null;
  const htmlEl = el as HTMLElement;
  if (htmlEl.hidden) return null;
  const win = el.ownerDocument?.defaultView;
  if (win && typeof win.getComputedStyle === "function") {
    const style = win.getComputedStyle(el);
    if (style.display === "none" || style.visibility === "hidden" || style.opacity === "0") {
      return null;
    }
  }
  const rect = el.getBoundingClientRect();
  if (!(rect.width > 0) || !(rect.height > 0)) return null;
  return {
    left: rect.left + dx,
    top: rect.top + dy,
    right: rect.right + dx,
    bottom: rect.bottom + dy,
    width: rect.width,
    height: rect.height,
  };
}

function queryFirstVisible(root: ParentNode | null | undefined, selectors: readonly string[], dx = 0, dy = 0): RectLike | null {
  if (!root || typeof root.querySelector !== "function") return null;
  for (const selector of selectors) {
    const rect = readVisibleElementRect(root.querySelector(selector), dx, dy);
    if (rect) return rect;
  }
  return null;
}

export function measureShellAndFrame(doc: Document, win: Window, buttonSize = BUTTON_SIZE): ShellMeasurementResult {
  const viewport: ViewportSize = {
    width: Math.max(200, finiteNumber(win?.innerWidth) ?? 1280),
    height: Math.max(200, finiteNumber(win?.innerHeight) ?? 800),
  };

  let topFixedBottom = 0;
  if (typeof doc.querySelectorAll === "function") {
    for (const sel of [
      ".dwrap > .top",
      ".dwrap > .account-banner",
      ".dwrap > .daemon-confirm-banner",
      ".dwrap > #dash-banner",
    ]) {
      const rect = readVisibleElementRect(doc.querySelector(sel));
      if (rect) topFixedBottom = Math.max(topFixedBottom, rect.bottom);
    }
  }
  const well = typeof doc.querySelector === "function" ? readVisibleElementRect(doc.querySelector(".stage-well-bg")) : null;
  const bottomBar = typeof doc.querySelector === "function" ? readVisibleElementRect(doc.querySelector("#shell-bottom")) : null;

  const shell: ShellMetrics = {
    viewport,
    well,
    topFixedBottom,
    bottomFixedTop: bottomBar ? bottomBar.top : undefined,
  };

  let frameElement: HTMLIFrameElement | null = null;
  let frameDocument: Document | null = null;
  const measurement: LayoutMeasurement = {};
  const obstacles: RectLike[] = [];

  if (typeof doc.querySelector === "function") {
    const candidate = doc.querySelector(".sframe.on") as HTMLIFrameElement | null;
    if (candidate) {
      frameElement = candidate;
      const frameRect = readVisibleElementRect(candidate);
      if (frameRect) {
        try {
          const inner = candidate.contentDocument;
          if (inner) {
            frameDocument = inner;
            const dx = frameRect.left;
            const dy = frameRect.top;
            measurement.leftPane = queryFirstVisible(inner, ["#conv-gal", ".convo-shell", "#convo", "#files"], dx, dy);
            measurement.rightBoard = queryFirstVisible(inner, ["#bcol", ".file-preview-pane"], dx, dy);
            measurement.composer = queryFirstVisible(inner, ["#composer", ".composer"], dx, dy);

            if (typeof inner.querySelectorAll === "function") {
              const obstacleSelectors = [
                "#cvox",
                ".csend",
                ".cbadges > *:not([hidden]):not(.sbwrap)",
                ".cbadges .sbwrap > *:not([hidden])",
                "#convo-steer-all-btn",
                ".d-board-dial",
                ".board-toolbar",
                ".dr-handle",
                ".dr-fold",
              ];
              for (const sel of obstacleSelectors) {
                for (const node of inner.querySelectorAll(sel)) {
                  const rect = readVisibleElementRect(node, dx, dy);
                  if (rect) obstacles.push(rect);
                }
              }
            }
          }
        } catch {
          // Cross-origin or detached iframe: keep shell-only fallback measurements.
        }
      }
    }
  }

  measurement.obstacles = obstacles;
  const layout = detectLayoutMode(measurement);
  const bounds = computeContentBounds(shell, buttonSize);
  const popupSafeArea = computePopupSafeArea(shell);
  return { shell, measurement, layout, bounds, popupSafeArea, frameElement, frameDocument };
}

interface ActiveDrag {
  pointerId: number | null;
  startX: number;
  startY: number;
  lastX: number;
  lastY: number;
  origin: LauncherPoint;
  layout: LauncherLayoutMode;
  moved: boolean;
  captured: boolean;
  rafId: number;
}

export function createDragController(opts: DragControllerOptions): DragController {
  const buttonSize = opts.buttonSize ?? BUTTON_SIZE;
  const storage = opts.storage ?? null;
  const preferred: LauncherStoredPositions = readStoredPositions(storage);
  const raf = opts.raf ?? ((cb: () => void) => {
    if (typeof requestAnimationFrame === "function") return requestAnimationFrame(cb);
    return setTimeout(cb, 16) as unknown as number;
  });
  const cancelRaf = opts.cancelRaf ?? ((id: number) => {
    if (typeof cancelAnimationFrame === "function") cancelAnimationFrame(id);
    else clearTimeout(id as unknown as ReturnType<typeof setTimeout>);
  });
  const scheduleMicroClear = opts.scheduleMicroClear ?? ((cb: () => void) => setTimeout(cb, 0));
  const cancelMicroClear = opts.cancelMicroClear ?? ((id: ReturnType<typeof setTimeout>) => clearTimeout(id));

  let currentLayout: LauncherLayoutMode = "single";
  let currentBounds: ContentBounds = computeContentBounds({ viewport: { width: 1280, height: 800 } }, buttonSize);
  let currentSafeArea: RectLike = computePopupSafeArea({ viewport: { width: 1280, height: 800 } });
  let currentPoint: LauncherPoint = { x: currentBounds.minX, y: currentBounds.maxY };
  let currentIsCustom = false;
  let lastAppliedKey = "";
  let drag: ActiveDrag | null = null;
  let guardCleanup: (() => void) | null = null;
  let suppressClick = false;
  let suppressTimer: ReturnType<typeof setTimeout> | null = null;
  let suppressReleaseCleanup: (() => void) | null = null;
  let disposed = false;

  function clearSuppressRelease(): void {
    const fn = suppressReleaseCleanup;
    suppressReleaseCleanup = null;
    if (fn) fn();
  }

  function clearSuppress(): void {
    suppressClick = false;
    clearSuppressRelease();
    if (suppressTimer !== null) {
      cancelMicroClear(suppressTimer);
      suppressTimer = null;
    }
  }

  function armSuppress(): void {
    clearSuppress();
    suppressClick = true;
    suppressTimer = scheduleMicroClear(() => {
      suppressTimer = null;
      suppressClick = false;
    });
  }

  // Keep click suppression armed across a cancelled drag until the initiating
  // pointer actually releases (so Escape + delayed mouseup over the restored
  // button cannot toggle the popup). Fresh pointerdown, keyboard activation, or
  // disposal clear the guard immediately.
  function armSuppressUntilRelease(pointerId: number | null): void {
    clearSuppress();
    suppressClick = true;
    const onRelease = (raw: unknown): void => {
      const pe = raw as DragPointerEventLike;
      if (pointerId !== null && pe?.pointerId !== undefined && pe.pointerId !== pointerId) return;
      clearSuppressRelease();
      if (suppressClick) armSuppress();
    };
    opts.doc.addEventListener("pointerup", onRelease, true);
    opts.doc.addEventListener("pointercancel", onRelease, true);
    suppressReleaseCleanup = () => {
      opts.doc.removeEventListener("pointerup", onRelease, true);
      opts.doc.removeEventListener("pointercancel", onRelease, true);
    };
  }

  function apply(point: LauncherPoint, bounds: ContentBounds, force = false): void {
    currentPoint = point;
    const tip = computeTooltipAlignment(point, bounds, bounds.right + VIEWPORT_MARGIN);
    const key = `${point.x},${point.y},${tip.x},${tip.y}`;
    if (!force && key === lastAppliedKey) return;
    lastAppliedKey = key;
    opts.applyPosition(point, tip, bounds);
  }

  function releaseGuard(): void {
    const fn = guardCleanup;
    guardCleanup = null;
    if (fn) fn();
  }

  function releaseCapture(d: ActiveDrag): void {
    if (!d.captured || d.pointerId === null) return;
    d.captured = false;
    try {
      if (!opts.button.hasPointerCapture || opts.button.hasPointerCapture(d.pointerId)) {
        opts.button.releasePointerCapture?.(d.pointerId);
      }
    } catch {
      // Capture may already have been released by the browser.
    }
  }

  function applyDragFrame(d: ActiveDrag): LauncherPoint {
    const dx = d.lastX - d.startX;
    const dy = d.lastY - d.startY;
    const next = clampPoint({ x: d.origin.x + dx, y: d.origin.y + dy }, currentBounds);
    apply(next, currentBounds);
    opts.onReposition?.();
    return next;
  }

  function finishDrag(commit: boolean, restoreOnCancel = true, releasePending = false): void {
    const d = drag;
    if (!d) return;
    drag = null;
    if (d.rafId) {
      cancelRaf(d.rafId);
      d.rafId = 0;
    }
    releaseGuard();
    releaseCapture(d);
    if (d.moved) {
      opts.onDragStateChange?.(false);
    }

    if (commit && d.moved) {
      const committed = applyDragFrame(d);
      preferred[d.layout] = { x: committed.x, y: committed.y };
      currentIsCustom = true;
      writeStoredPositions(storage, preferred);
      armSuppress();
      return;
    }

    if (!commit && d.moved) {
      if (releasePending) armSuppressUntilRelease(d.pointerId);
      else armSuppress();
      if (restoreOnCancel) {
        const restored = clampPoint(d.origin, currentBounds);
        apply(restored, currentBounds, true);
        opts.onReposition?.();
      }
    }
  }

  function sync(force = false): LauncherDragState {
    if (disposed) return getState();
    const measured = opts.measure();
    const layoutChanged = measured.layout !== currentLayout;
    currentLayout = measured.layout;
    currentBounds = measured.bounds;
    currentSafeArea = measured.popupSafeArea;

    if (!opts.isFloating()) {
      if (drag) finishDrag(false, false, true);
      lastAppliedKey = "";
      return getState();
    }

    if (drag && layoutChanged) {
      finishDrag(false, false, true);
    }

    if (drag && drag.moved) {
      applyDragFrame(drag);
      return getState();
    }

    const resolved = resolveLauncherPosition({
      layout: currentLayout,
      preferred,
      measurement: measured.measurement,
      bounds: currentBounds,
      buttonSize,
    });
    currentIsCustom = resolved.isCustom;
    apply(resolved.point, currentBounds, force);
    return getState();
  }

  function handlePointerDown(event: DragPointerEventLike): void {
    if (disposed || !opts.isFloating()) return;
    if (event.button !== undefined && event.button !== 0) return;
    if (event.isPrimary === false) return;
    clearSuppress();
    if (drag) finishDrag(false, true);

    sync();
    const pointerId = typeof event.pointerId === "number" ? event.pointerId : null;
    const active: ActiveDrag = {
      pointerId,
      startX: event.clientX,
      startY: event.clientY,
      lastX: event.clientX,
      lastY: event.clientY,
      origin: { x: currentPoint.x, y: currentPoint.y },
      layout: currentLayout,
      moved: false,
      captured: false,
      rafId: 0,
    };
    drag = active;

    const matchesPointer = (ev: unknown): ev is DragPointerEventLike => {
      if (!drag || drag !== active) return false;
      const pe = ev as DragPointerEventLike;
      return active.pointerId === null || pe.pointerId === undefined || pe.pointerId === active.pointerId;
    };

    const onMove = (raw: unknown): void => {
      if (!matchesPointer(raw)) return;
      active.lastX = raw.clientX;
      active.lastY = raw.clientY;
      if (!active.moved) {
        if (Math.hypot(raw.clientX - active.startX, raw.clientY - active.startY) < DRAG_THRESHOLD_PX) {
          return;
        }
        active.moved = true;
        if (active.pointerId !== null) {
          try {
            opts.button.setPointerCapture?.(active.pointerId);
            active.captured = true;
          } catch {
            active.captured = false;
          }
        }
        opts.onDragStateChange?.(true);
      }
      if (!active.rafId) {
        active.rafId = raf(() => {
          active.rafId = 0;
          if (!disposed && drag === active && active.moved) {
            applyDragFrame(active);
          }
        });
      }
    };

    const onUp = (raw: unknown): void => {
      if (!matchesPointer(raw)) return;
      active.lastX = raw.clientX;
      active.lastY = raw.clientY;
      finishDrag(true, false, false);
    };

    const onCancel = (raw: unknown): void => {
      if (!matchesPointer(raw)) return;
      finishDrag(false, true, false);
    };

    const onLostCapture = (raw: unknown): void => {
      if (!matchesPointer(raw)) return;
      finishDrag(false, true, true);
    };

    const onBlur = (): void => {
      finishDrag(false, true, true);
    };

    const onKey = (raw: unknown): void => {
      const ke = raw as DragKeyEventLike;
      if (ke.key !== "Escape") return;
      if (active.moved) {
        ke.preventDefault?.();
        ke.stopPropagation?.();
      }
      finishDrag(false, true, true);
    };

    opts.doc.addEventListener("pointermove", onMove, true);
    opts.doc.addEventListener("pointerup", onUp, true);
    opts.doc.addEventListener("pointercancel", onCancel, true);
    opts.doc.addEventListener("keydown", onKey, true);
    opts.win.addEventListener("blur", onBlur);
    opts.button.addEventListener("lostpointercapture", onLostCapture);

    guardCleanup = () => {
      opts.doc.removeEventListener("pointermove", onMove, true);
      opts.doc.removeEventListener("pointerup", onUp, true);
      opts.doc.removeEventListener("pointercancel", onCancel, true);
      opts.doc.removeEventListener("keydown", onKey, true);
      opts.win.removeEventListener("blur", onBlur);
      opts.button.removeEventListener("lostpointercapture", onLostCapture);
    };
  }

  function resetLayout(layout?: LauncherLayoutMode): LauncherPoint {
    const target = layout ?? currentLayout;
    delete preferred[target];
    writeStoredPositions(storage, preferred);
    const state = sync();
    opts.onReposition?.();
    return state.point;
  }

  function handleKeyDown(event: DragKeyEventLike): boolean {
    if (disposed || !opts.isFloating()) return false;
    if (event.altKey || event.ctrlKey || event.metaKey) return false;
    if (event.key === "Enter" || event.key === " ") {
      clearSuppress();
      return false;
    }
    if (event.key === "Escape" && drag) {
      if (drag.moved) {
        event.preventDefault?.();
        event.stopPropagation?.();
      }
      finishDrag(false, true, true);
      return true;
    }
    if (event.key === "Home") {
      event.preventDefault?.();
      if (drag) finishDrag(false, false, true);
      resetLayout(currentLayout);
      return true;
    }

    const step = event.shiftKey ? KEYBOARD_FAST_STEP_PX : KEYBOARD_STEP_PX;
    let dx = 0;
    let dy = 0;
    switch (event.key) {
      case "ArrowLeft":
        dx = -step;
        break;
      case "ArrowRight":
        dx = step;
        break;
      case "ArrowUp":
        dy = -step;
        break;
      case "ArrowDown":
        dy = step;
        break;
      default:
        return false;
    }

    event.preventDefault?.();
    if (drag) finishDrag(false, false, true);
    sync();
    const next = clampPoint({ x: currentPoint.x + dx, y: currentPoint.y + dy }, currentBounds);
    if (next.x === currentPoint.x && next.y === currentPoint.y && currentIsCustom) {
      return true;
    }
    preferred[currentLayout] = { x: next.x, y: next.y };
    currentIsCustom = true;
    apply(next, currentBounds, true);
    writeStoredPositions(storage, preferred);
    opts.onReposition?.();
    return true;
  }

  function getState(): LauncherDragState {
    return {
      layout: currentLayout,
      point: { x: currentPoint.x, y: currentPoint.y },
      bounds: { ...currentBounds },
      popupSafeArea: { ...currentSafeArea },
      preferred: {
        ...(preferred.single ? { single: { ...preferred.single } } : {}),
        ...(preferred.split ? { split: { ...preferred.split } } : {}),
      },
      dragging: !!drag?.moved,
      isCustom: currentIsCustom,
    };
  }

  return {
    sync,
    isDragging() {
      return !!drag?.moved;
    },
    shouldSuppressClick() {
      if (!suppressClick) return false;
      clearSuppress();
      return true;
    },
    cancel(restore = true) {
      finishDrag(false, restore, true);
      if (!restore) lastAppliedKey = "";
    },
    resetLayout,
    getState,
    getPopupSafeArea() {
      return { ...currentSafeArea };
    },
    handlePointerDown,
    handleKeyDown,
    dispose() {
      if (disposed) return;
      finishDrag(false, false);
      clearSuppress();
      disposed = true;
    },
  };
}
