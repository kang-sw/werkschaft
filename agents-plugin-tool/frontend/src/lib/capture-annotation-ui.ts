import { intersectRect } from "../preview-region-capture.ts";
import type { Rect, Size } from "../preview-region-capture.ts";
import {
  ANNOTATION_COLORS,
  ANNOTATION_WIDTHS,
  clampToolbarPosition,
  clientToSource,
  createAnnotationEngine,
  pointInRect,
  renderOverlayCanvas,
  sourceScale,
} from "./capture-annotation.ts";
import type {
  AnnotationColor,
  AnnotationEngine,
  AnnotationMode,
  AnnotationTool,
  AnnotationWidth,
  ContentViewport,
  Point,
  Stroke,
} from "./capture-annotation.ts";

export type AnnotationStep = "idle" | "annotate" | "note";

export type AnnotationLayoutSnapshot = {
  layerSize: Size;
  layerOrigin: Point;
  layerScale: number;
  selectionClient: Rect | null;
  contentClient: Rect | null;
  sourceSize: Size | null;
  visibleBoundsClient?: Rect | null;
  dpr?: number;
  topSafe?: number;
};

export type AnnotationOverlayOptions = {
  doc: Document;
  layer: HTMLElement;
  t: (key: string, ...args: string[]) => string;
  readLayout(): AnnotationLayoutSnapshot;
  isNoteOpen(): boolean;
  isHostDragging(): boolean;
  onNext(): void;
  onCancel(): void;
  onMutate?(): void;
  onModeChange?(mode: AnnotationMode): void;
  exemptSelector?: string;
  nextLabel?: string;
  nextTitle?: string;
};

export type AnnotationOverlayController = {
  readonly engine: AnnotationEngine;
  readonly canvas: HTMLCanvasElement;
  readonly toolbar: HTMLElement;
  step(): AnnotationStep;
  isActive(): boolean;
  mode(): AnnotationMode;
  tool(): AnnotationTool;
  isDrawing(): boolean;
  hasStrokes(): boolean;
  strokes(): readonly Stroke[];
  enter(mode?: AnnotationMode): void;
  enterNote(): void;
  exit(clearStrokes?: boolean): void;
  setMode(mode: AnnotationMode): void;
  setProducing(busy: boolean): void;
  sync(layout: AnnotationLayoutSnapshot): void;
  handlePointerDown(e: PointerEvent): boolean;
  handlePointerMove(e: PointerEvent): boolean;
  handlePointerUp(e: PointerEvent): boolean;
  handleKeyDown(e: KeyboardEvent): boolean;
  clearSilent(): void;
  dispose(): void;
};

// Literal translation key maps keep every client key discoverable by wsi18n's key sweep.
const COLOR_KEYS: Record<AnnotationColor, string> = {
  "#FF3B30": "js.capture.annotate.color.red",
  "#FFD60A": "js.capture.annotate.color.yellow",
  "#34C759": "js.capture.annotate.color.green",
  "#0A84FF": "js.capture.annotate.color.blue",
  "#FFFFFF": "js.capture.annotate.color.white",
  "#000000": "js.capture.annotate.color.black",
};

const WIDTH_KEYS: Record<AnnotationWidth, string> = {
  2: "js.capture.annotate.width.thin",
  4: "js.capture.annotate.width.medium",
  8: "js.capture.annotate.width.thick",
};

const ICONS = {
  pen: '<svg class="li" viewBox="0 0 24 24" aria-hidden="true"><path d="M12 20h9"/><path d="M16.5 3.5a2.12 2.12 0 1 1 3 3L7 19l-4 1 1-4Z"/></svg>',
  eraser: '<svg class="li" viewBox="0 0 24 24" aria-hidden="true"><path d="m7 21-4.3-4.3c-1-1-1-2.5 0-3.4l9.6-9.6c1-1 2.5-1 3.4 0l5.6 5.6c1 1 1 2.5 0 3.4L13 21"/><path d="M22 21H7"/><path d="m5 11 9 9"/></svg>',
  undo: '<svg class="li" viewBox="0 0 24 24" aria-hidden="true"><path d="M3 7v6h6"/><path d="M21 17a9 9 0 0 0-9-9 9 9 0 0 0-6 2.3L3 13"/></svg>',
  redo: '<svg class="li" viewBox="0 0 24 24" aria-hidden="true"><path d="M21 7v6h-6"/><path d="M3 17a9 9 0 0 1 9-9 9 9 0 0 1 6 2.3l3 2.7"/></svg>',
  clear: '<svg class="li" viewBox="0 0 24 24" aria-hidden="true"><path d="M3 6h18"/><path d="M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6"/><path d="M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2"/></svg>',
  adjust: '<svg class="li" viewBox="0 0 24 24" aria-hidden="true"><path d="M6 2v14a2 2 0 0 0 2 2h14"/><path d="M18 22V8a2 2 0 0 0-2-2H2"/></svg>',
  next: '<svg class="li" viewBox="0 0 24 24" aria-hidden="true"><path d="M5 12h14"/><path d="m12 5 7 7-7 7"/></svg>',
};

const FALLBACK_TOOLBAR_SIZE: Size = { width: 460, height: 36 };

function isEditableTarget(el: Element | null): boolean {
  if (!el) return false;
  const tag = (el.tagName || "").toUpperCase();
  if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") return true;
  return (el as HTMLElement).isContentEditable === true;
}

function isFocusedOverlayButton(el: Element | null, layer: HTMLElement): boolean {
  if (!el || !layer.contains(el)) return false;
  return (el.tagName || "").toUpperCase() === "BUTTON";
}

function clientRectToLayer(r: Rect, origin: Point, scale: number): Rect {
  return {
    x: (r.x - origin.x) * scale,
    y: (r.y - origin.y) * scale,
    width: r.width * scale,
    height: r.height * scale,
  };
}

export function createAnnotationOverlay(opts: AnnotationOverlayOptions): AnnotationOverlayController {
  const { doc, layer, t } = opts;
  const exemptSelectors = (opts.exemptSelector ?? ".pv-rc-atoolbar, .wcam-bar")
    .split(",")
    .map((s) => s.trim())
    .filter(Boolean);
  const engine = createAnnotationEngine();

  const mk = <K extends keyof HTMLElementTagNameMap>(
    tag: K,
    cls: string,
    text?: string,
  ): HTMLElementTagNameMap[K] => {
    const el = doc.createElement(tag);
    if (cls) el.className = cls;
    if (text !== undefined) el.textContent = text;
    return el;
  };

  const canvas = mk("canvas", "pv-rc-draw-canvas");
  canvas.hidden = true;
  canvas.setAttribute("aria-hidden", "true");

  const toolbar = mk("div", "pv-rc-atoolbar");
  toolbar.hidden = true;
  toolbar.setAttribute("data-bpc-exempt", "");
  toolbar.setAttribute("role", "toolbar");
  toolbar.setAttribute("aria-label", t("js.capture.annotate.toolbar"));

  const mkBtn = (
    cls: string,
    action: string,
    label: string,
    iconHtml: string,
    text?: string,
  ): HTMLButtonElement => {
    const b = mk("button", "pv-rc-abtn " + cls);
    b.type = "button";
    b.title = label;
    b.setAttribute("aria-label", label);
    b.setAttribute("data-annotate-action", action);
    if (iconHtml) b.innerHTML = iconHtml;
    if (text !== undefined) b.appendChild(mk("span", "pv-rc-abtn-lbl", text));
    // Prevent mouse clicks from moving focus onto toolbar buttons so Enter
    // continues to advance to Next while Tab keyboard navigation still works.
    b.addEventListener("pointerdown", (e) => {
      e.preventDefault();
      e.stopPropagation();
    });
    return b;
  };

  const mkSep = (): HTMLElement => {
    const s = mk("span", "pv-rc-asep");
    s.setAttribute("aria-hidden", "true");
    return s;
  };

  const penBtn = mkBtn("is-icon", "pen", t("js.capture.annotate.pen"), ICONS.pen);
  const eraserBtn = mkBtn("is-icon", "eraser", t("js.capture.annotate.eraser"), ICONS.eraser);

  const colorGroup = mk("div", "pv-rc-agroup pv-rc-acolors");
  const colorBtns: Array<{ color: AnnotationColor; btn: HTMLButtonElement }> = [];
  for (const color of ANNOTATION_COLORS) {
    const label = t(COLOR_KEYS[color]);
    const b = mkBtn("pv-rc-aswatch", "color", label, "");
    b.setAttribute("data-annotate-color", color);
    const dot = mk("span", "pv-rc-aswatch-dot");
    dot.style.background = color;
    b.appendChild(dot);
    colorBtns.push({ color, btn: b });
    colorGroup.appendChild(b);
  }

  const widthGroup = mk("div", "pv-rc-agroup pv-rc-awidths");
  const widthBtns: Array<{ width: AnnotationWidth; btn: HTMLButtonElement }> = [];
  for (const width of ANNOTATION_WIDTHS) {
    const label = t(WIDTH_KEYS[width]);
    const b = mkBtn("pv-rc-awidth", "width", label, "");
    b.setAttribute("data-annotate-width", String(width));
    const dot = mk("span", "pv-rc-awidth-dot");
    const px = width === 2 ? 4 : width === 4 ? 7 : 10;
    dot.style.width = px + "px";
    dot.style.height = px + "px";
    b.appendChild(dot);
    widthBtns.push({ width, btn: b });
    widthGroup.appendChild(b);
  }

  const undoBtn = mkBtn("is-icon", "undo", t("js.capture.annotate.undo"), ICONS.undo);
  const redoBtn = mkBtn("is-icon", "redo", t("js.capture.annotate.redo"), ICONS.redo);
  const clearBtn = mkBtn("is-icon", "clear", t("js.capture.annotate.clear"), ICONS.clear);
  const adjustBtn = mkBtn(
    "is-text",
    "adjust",
    t("js.capture.annotate.adjust"),
    ICONS.adjust,
    t("js.capture.annotate.adjust"),
  );
  const nextBtn = mkBtn(
    "is-primary",
    "next",
    opts.nextTitle || t("js.capture.annotate.next.title"),
    "",
    opts.nextLabel || t("js.capture.annotate.next"),
  );
  const nextIcon = mk("span", "pv-rc-abtn-ic");
  nextIcon.innerHTML = ICONS.next;
  nextBtn.appendChild(nextIcon);

  toolbar.append(
    penBtn,
    eraserBtn,
    mkSep(),
    colorGroup,
    mkSep(),
    widthGroup,
    mkSep(),
    undoBtn,
    redoBtn,
    clearBtn,
    mkSep(),
    adjustBtn,
    nextBtn,
  );

  // Insert canvas directly before the selection box so it renders above the
  // underlying preview/image (z-index: 1) and beneath .pv-rc-box (z-index: 2).
  const firstBox = Array.from(layer.children).find((el) =>
    el.classList?.contains?.("pv-rc-box") ||
    (typeof el.className === "string" && el.className.split(/\s+/).includes("pv-rc-box")),
  );
  if (firstBox && typeof layer.insertBefore === "function") layer.insertBefore(canvas, firstBox);
  else layer.appendChild(canvas);
  layer.appendChild(toolbar);

  let step: AnnotationStep = "idle";
  let mode: AnnotationMode = "draw";
  let producing = false;
  let disposed = false;
  let lastLayout: AnnotationLayoutSnapshot | null = null;
  let toolbarSize: Size = { ...FALLBACK_TOOLBAR_SIZE };
  let activePointer: { id: number; tool: AnnotationTool; viewport: ContentViewport; scale: number } | null = null;

  const cleanups: (() => void)[] = [];
  const listen = (target: EventTarget, type: string, fn: (e: Event) => void): void => {
    target.addEventListener(type, fn as EventListener);
    cleanups.push(() => target.removeEventListener(type, fn as EventListener));
  };

  // Track the rendered toolbar box passively via ResizeObserver so clamping
  // never triggers a synchronous post-write layout read.
  const RO = (doc.defaultView as (Window & { ResizeObserver?: typeof ResizeObserver }) | null)?.ResizeObserver ??
    (typeof ResizeObserver === "function" ? ResizeObserver : undefined);
  if (typeof RO === "function") {
    const ro = new RO((entries) => {
      if (disposed) return;
      const entry = entries[entries.length - 1];
      if (!entry) return;
      const box = Array.isArray(entry.borderBoxSize) ? entry.borderBoxSize[0] : entry.borderBoxSize;
      const w = box ? box.inlineSize : entry.contentRect.width;
      const h = box ? box.blockSize : entry.contentRect.height;
      if (w > 0 && h > 0) {
        toolbarSize = { width: w, height: h };
        positionToolbar();
      }
    });
    ro.observe(toolbar);
    cleanups.push(() => ro.disconnect());
  }

  function releasePointer(): void {
    if (!activePointer) return;
    const id = activePointer.id;
    activePointer = null;
    try {
      if (typeof layer.hasPointerCapture === "function" && layer.hasPointerCapture(id)) {
        layer.releasePointerCapture(id);
      }
    } catch { /* detached */ }
  }

  function updateAttrsAndButtons(): void {
    if (step === "idle") {
      layer.removeAttribute("data-annotate-mode");
      layer.removeAttribute("data-annotate-tool");
      canvas.hidden = true;
      toolbar.hidden = true;
      return;
    }
    canvas.hidden = false;
    if (step === "note") {
      layer.setAttribute("data-annotate-mode", "note");
      layer.removeAttribute("data-annotate-tool");
      toolbar.hidden = true;
      return;
    }
    layer.setAttribute("data-annotate-mode", mode);
    layer.setAttribute("data-annotate-tool", engine.tool());
    toolbar.hidden = false;

    const isDraw = mode === "draw";
    penBtn.setAttribute("aria-pressed", isDraw && engine.tool() === "pen" ? "true" : "false");
    eraserBtn.setAttribute("aria-pressed", isDraw && engine.tool() === "eraser" ? "true" : "false");
    adjustBtn.setAttribute("aria-pressed", mode === "adjust" ? "true" : "false");
    for (const item of colorBtns) {
      item.btn.setAttribute("aria-pressed", item.color === engine.color() ? "true" : "false");
    }
    for (const item of widthBtns) {
      item.btn.setAttribute("aria-pressed", item.width === engine.width() ? "true" : "false");
    }
    penBtn.disabled = producing;
    eraserBtn.disabled = producing;
    for (const item of colorBtns) item.btn.disabled = producing;
    for (const item of widthBtns) item.btn.disabled = producing;
    undoBtn.disabled = producing || !engine.canUndo();
    redoBtn.disabled = producing || !engine.canRedo();
    clearBtn.disabled = producing || !engine.hasStrokes();
    adjustBtn.disabled = producing;
    nextBtn.disabled = producing;
  }

  function positionToolbar(): void {
    if (step !== "annotate" || !lastLayout || !lastLayout.selectionClient) return;
    const { layerSize, layerOrigin, layerScale, selectionClient, visibleBoundsClient, topSafe } = lastLayout;
    if (layerSize.width <= 0 || layerSize.height <= 0) return;
    const selInLayer = clientRectToLayer(selectionClient, layerOrigin, layerScale);
    const fullLayer: Rect = { x: 0, y: 0, width: layerSize.width, height: layerSize.height };
    let bounds: Rect = fullLayer;
    if (visibleBoundsClient) {
      const visInLayer = clientRectToLayer(visibleBoundsClient, layerOrigin, layerScale);
      const clipped = intersectRect(visInLayer, fullLayer);
      if (clipped && clipped.width > 0 && clipped.height > 0) bounds = clipped;
    }
    const maxW = Math.max(0, bounds.width - 16);
    toolbar.style.maxWidth = bounds.width < layerSize.width - 0.5 ? Math.floor(maxW) + "px" : "";
    const effectiveToolbar: Size = {
      width: Math.min(toolbarSize.width, maxW),
      height: toolbarSize.height,
    };
    const relSel: Rect = {
      x: selInLayer.x - bounds.x,
      y: selInLayer.y - bounds.y,
      width: selInLayer.width,
      height: selInLayer.height,
    };
    const relTopSafe = Math.max(0, (topSafe ?? 0) - bounds.y);
    const pos = clampToolbarPosition(relSel, effectiveToolbar, { width: bounds.width, height: bounds.height }, { topSafe: relTopSafe });
    toolbar.style.left = Math.round(bounds.x + pos.left) + "px";
    toolbar.style.top = Math.round(bounds.y + pos.top) + "px";
    toolbar.setAttribute("data-placement", pos.placement);
  }

  function redrawCanvas(): void {
    if (step === "idle" || !lastLayout) return;
    const { layerSize, layerOrigin, layerScale, selectionClient, contentClient, sourceSize } = lastLayout;
    if (!contentClient || !sourceSize || layerSize.width <= 0 || layerSize.height <= 0) return;
    const contentInLayer = clientRectToLayer(contentClient, layerOrigin, layerScale);
    // In Draw and Note steps clip strokes to the selection box so the view is
    // 1:1 WYSIWYG with the exported PNG. In Adjust mode leave strokes unclipped
    // (naturally dimmed outside the box by .pv-rc-box's shadow) so users see
    // where anchored strokes sit while moving or resizing the frame.
    const clipInLayer =
      selectionClient && (step === "note" || mode === "draw")
        ? clientRectToLayer(selectionClient, layerOrigin, layerScale)
        : null;
    const dpr = lastLayout.dpr ?? doc.defaultView?.devicePixelRatio ?? 1;
    renderOverlayCanvas(canvas, engine.strokes(), engine.activeStroke(), {
      layerSize,
      dpr,
      contentInLayer,
      sourceSize,
      clipInLayer,
    });
  }

  function setMode(next: AnnotationMode): void {
    if (step !== "annotate") return;
    if (mode === next) return;
    if (activePointer) {
      if (activePointer.tool === "pen") engine.cancelActiveStroke();
      else engine.endErase();
      releasePointer();
    }
    mode = next;
    updateAttrsAndButtons();
    redrawCanvas();
    opts.onModeChange?.(mode);
  }

  function notifyMutated(): void {
    updateAttrsAndButtons();
    redrawCanvas();
    opts.onMutate?.();
  }

  function triggerNext(): void {
    if (disposed || step !== "annotate" || producing) return;
    if (activePointer) {
      if (activePointer.tool === "pen") {
        if (engine.endStroke()) opts.onMutate?.();
      } else {
        engine.endErase();
      }
      releasePointer();
    }
    opts.onNext();
  }

  listen(penBtn, "click", (e) => {
    e.preventDefault();
    e.stopPropagation();
    if (producing) return;
    engine.setTool("pen");
    if (mode !== "draw") setMode("draw");
    else updateAttrsAndButtons();
  });
  listen(eraserBtn, "click", (e) => {
    e.preventDefault();
    e.stopPropagation();
    if (producing) return;
    engine.setTool("eraser");
    if (mode !== "draw") setMode("draw");
    else updateAttrsAndButtons();
  });
  for (const item of colorBtns) {
    listen(item.btn, "click", (e) => {
      e.preventDefault();
      e.stopPropagation();
      if (producing) return;
      engine.setColor(item.color);
      engine.setTool("pen");
      if (mode !== "draw") setMode("draw");
      else updateAttrsAndButtons();
    });
  }
  for (const item of widthBtns) {
    listen(item.btn, "click", (e) => {
      e.preventDefault();
      e.stopPropagation();
      if (producing) return;
      engine.setWidth(item.width);
      engine.setTool("pen");
      if (mode !== "draw") setMode("draw");
      else updateAttrsAndButtons();
    });
  }
  listen(undoBtn, "click", (e) => {
    e.preventDefault();
    e.stopPropagation();
    if (producing) return;
    if (engine.undo()) notifyMutated();
  });
  listen(redoBtn, "click", (e) => {
    e.preventDefault();
    e.stopPropagation();
    if (producing) return;
    if (engine.redo()) notifyMutated();
  });
  listen(clearBtn, "click", (e) => {
    e.preventDefault();
    e.stopPropagation();
    if (producing) return;
    if (engine.clear()) notifyMutated();
  });
  listen(adjustBtn, "click", (e) => {
    e.preventDefault();
    e.stopPropagation();
    if (producing) return;
    setMode(mode === "adjust" ? "draw" : "adjust");
  });
  listen(nextBtn, "click", (e) => {
    e.preventDefault();
    e.stopPropagation();
    triggerNext();
  });

  function blurToolbarIfFocused(): void {
    const active = doc.activeElement as HTMLElement | null;
    if (active && toolbar.contains(active) && typeof active.blur === "function") active.blur();
  }

  return {
    engine,
    canvas,
    toolbar,
    step: () => step,
    isActive: () => step === "annotate",
    mode: () => mode,
    tool: () => engine.tool(),
    isDrawing: () => activePointer !== null,
    hasStrokes: () => engine.hasStrokes(),
    strokes: () => engine.strokes(),

    enter(initialMode: AnnotationMode = "draw") {
      if (disposed) return;
      step = "annotate";
      mode = initialMode;
      producing = false;
      updateAttrsAndButtons();
      positionToolbar();
      redrawCanvas();
      opts.onModeChange?.(mode);
    },

    enterNote() {
      if (disposed) return;
      if (activePointer) {
        if (activePointer.tool === "pen") engine.cancelActiveStroke();
        else engine.endErase();
        releasePointer();
      }
      step = "note";
      producing = false;
      updateAttrsAndButtons();
      redrawCanvas();
    },

    exit(clearStrokes = true) {
      if (disposed) return;
      releasePointer();
      step = "idle";
      mode = "draw";
      producing = false;
      if (clearStrokes) engine.reset();
      else engine.cancelActiveStroke();
      updateAttrsAndButtons();
    },

    setMode,

    setProducing(busy: boolean) {
      producing = busy;
      if (step === "annotate") updateAttrsAndButtons();
    },

    sync(layout: AnnotationLayoutSnapshot) {
      if (disposed) return;
      lastLayout = layout;
      if (step === "idle") return;
      if (step === "annotate") positionToolbar();
      redrawCanvas();
    },

    handlePointerDown(e: PointerEvent): boolean {
      if (disposed) return false;
      const tgt = e.target as Element | null;
      if (tgt && typeof tgt.closest === "function" && exemptSelectors.some((sel) => tgt.closest(sel))) {
        return true;
      }
      if (step === "note") return true;
      if (step !== "annotate" || mode !== "draw") return false;
      if (producing || activePointer || !e.isPrimary || (e.pointerType === "mouse" && e.button !== 0)) return true;

      e.preventDefault();
      e.stopPropagation();
      blurToolbarIfFocused();

      const layout = opts.readLayout();
      lastLayout = layout;
      const { selectionClient, contentClient, sourceSize } = layout;
      if (!selectionClient || !contentClient || !sourceSize) return true;
      const clientPt: Point = { x: e.clientX, y: e.clientY };
      if (!pointInRect(clientPt, selectionClient)) return true;

      const viewport: ContentViewport = { displayRect: contentClient, sourceSize };
      const srcPt = clientToSource(clientPt, viewport);
      if (!srcPt) return true;
      const scale = sourceScale(viewport);
      const tool = engine.tool();
      activePointer = { id: e.pointerId, tool, viewport, scale };
      try {
        if (typeof layer.setPointerCapture === "function") layer.setPointerCapture(e.pointerId);
      } catch { /* detached */ }

      if (tool === "pen") {
        engine.beginStroke(srcPt, scale);
        redrawCanvas();
      } else {
        const removed = engine.beginErase(srcPt, scale);
        if (removed) notifyMutated();
      }
      return true;
    },

    handlePointerMove(e: PointerEvent): boolean {
      if (!activePointer || e.pointerId !== activePointer.id) return false;
      e.preventDefault();
      const srcPt = clientToSource({ x: e.clientX, y: e.clientY }, activePointer.viewport);
      if (!srcPt) return true;
      if (activePointer.tool === "pen") {
        if (engine.appendStrokePoint(srcPt, activePointer.scale)) redrawCanvas();
      } else {
        if (engine.moveErase(srcPt, activePointer.scale)) notifyMutated();
      }
      return true;
    },

    handlePointerUp(e: PointerEvent): boolean {
      if (!activePointer || e.pointerId !== activePointer.id) return false;
      const ap = activePointer;
      if (e.type === "pointerup") {
        const srcPt = clientToSource({ x: e.clientX, y: e.clientY }, ap.viewport);
        if (srcPt) {
          if (ap.tool === "pen") engine.appendStrokePoint(srcPt, ap.scale);
          else if (engine.moveErase(srcPt, ap.scale)) notifyMutated();
        }
      }
      releasePointer();
      if (ap.tool === "pen") {
        if (engine.endStroke()) notifyMutated();
        else redrawCanvas();
      } else {
        engine.endErase();
        updateAttrsAndButtons();
      }
      return true;
    },

    handleKeyDown(e: KeyboardEvent): boolean {
      if (disposed || e.isComposing || opts.isNoteOpen()) return false;

      if (e.key === "Escape") {
        if (e.defaultPrevented) return false;
        e.preventDefault();
        e.stopPropagation();
        if (activePointer || opts.isHostDragging()) return true;
        if (step === "annotate" && mode === "adjust") {
          setMode("draw");
          return true;
        }
        opts.onCancel();
        return true;
      }

      if (step !== "annotate") return false;

      const active = doc.activeElement;
      if ((e.ctrlKey || e.metaKey) && !e.altKey) {
        if (isEditableTarget(active)) return false;
        const lower = (e.key || "").toLowerCase();
        if (lower === "z") {
          e.preventDefault();
          e.stopPropagation();
          if (producing) return true;
          if (e.shiftKey ? engine.redo() : engine.undo()) notifyMutated();
          return true;
        }
        if (lower === "y" && !e.shiftKey) {
          e.preventDefault();
          e.stopPropagation();
          if (producing) return true;
          if (engine.redo()) notifyMutated();
          return true;
        }
      }

      if (e.key === "Enter" && !e.ctrlKey && !e.metaKey && !e.altKey && !e.shiftKey) {
        if (isEditableTarget(active) || isFocusedOverlayButton(active, layer)) return false;
        e.preventDefault();
        e.stopPropagation();
        if (activePointer || opts.isHostDragging() || producing) return true;
        triggerNext();
        return true;
      }

      return false;
    },

    clearSilent() {
      engine.clearSilent();
      updateAttrsAndButtons();
      redrawCanvas();
    },

    dispose() {
      if (disposed) return;
      disposed = true;
      releasePointer();
      cleanups.splice(0).forEach((fn) => {
        try { fn(); } catch { /* ignore */ }
      });
      layer.removeAttribute("data-annotate-mode");
      layer.removeAttribute("data-annotate-tool");
      canvas.remove();
      toolbar.remove();
      engine.dispose();
      lastLayout = null;
    },
  };
}
