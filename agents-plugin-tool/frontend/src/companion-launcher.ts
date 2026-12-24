import {
  BUTTON_SIZE,
  DRAG_THRESHOLD_PX,
  KEYBOARD_FAST_STEP_PX,
  KEYBOARD_STEP_PX,
  STORAGE_KEY,
  VIEWPORT_MARGIN,
  clampPoint,
  computeContentBounds,
  computeDefaultPosition,
  computeFloatingPopupRect,
  computePopupSafeArea,
  computeTooltipAlignment,
  detectLayoutMode,
  finiteNumber,
  readStoredPositions,
  resolveLauncherPosition,
  writeStoredPositions,
} from "./lib/companion-launcher-layout.ts";
import type {
  ContentBounds,
  DragController,
  DragControllerOptions,
  DragEventTargetLike,
  DragKeyEventLike,
  DragPointerEventLike,
  DragTargetLike,
  FloatingPopupRect,
  LauncherDragState,
  LauncherLayoutMode,
  LauncherPoint,
  LauncherStoredPositions,
  LayoutMeasurement,
  PopupCaretSide,
  PopupPlacementSide,
  PopupSize,
  RectLike,
  ShellMeasurementResult,
  ShellMetrics,
  StorageLike,
  TooltipAlignment,
  ViewportSize,
} from "./lib/companion-launcher-layout.ts";

export {
  BUTTON_SIZE,
  DRAG_THRESHOLD_PX,
  KEYBOARD_FAST_STEP_PX,
  KEYBOARD_STEP_PX,
  STORAGE_KEY,
  clampPoint,
  computeContentBounds,
  computeDefaultPosition,
  computeFloatingPopupRect,
  computePopupSafeArea,
  computeTooltipAlignment,
  detectLayoutMode,
  readStoredPositions,
  resolveLauncherPosition,
  writeStoredPositions,
};
export type {
  ContentBounds,
  DragController,
  DragControllerOptions,
  DragEventTargetLike,
  DragKeyEventLike,
  DragPointerEventLike,
  DragTargetLike,
  FloatingPopupRect,
  LauncherDragState,
  LauncherLayoutMode,
  LauncherPoint,
  LauncherStoredPositions,
  LayoutMeasurement,
  PopupCaretSide,
  PopupPlacementSide,
  PopupSize,
  RectLike,
  ShellMeasurementResult,
  ShellMetrics,
  StorageLike,
  TooltipAlignment,
  ViewportSize,
};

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
