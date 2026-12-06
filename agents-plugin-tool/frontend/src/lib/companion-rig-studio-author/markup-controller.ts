import { paintCaptureCaptions } from "./quad-capture.ts";
import { paintBackdrop, studioBackdrop } from "./backdrop.ts";
import type { QuadCaptureResult } from "./quad-capture.ts";
import { studioText } from "./inspector.ts";
import { clampView, zoomAt, wheelZoom, gestureZoom } from "./markup-zoom.ts";
import { createInkHistory, drawInkSegment, mapInkPoint } from "./markup-ink.ts";
import type { InkTool } from "./markup-ink.ts";
import { markupOwnsKey } from "./markup-shortcuts.ts";

export const MARKUP_TEXT = {
  open: "js.companion.rig_studio.markup.open", title: "js.companion.rig_studio.markup.title",
  tools: "js.companion.rig_studio.markup.tools", pencil: "js.companion.rig_studio.markup.pencil",
  eraser: "js.companion.rig_studio.markup.eraser", undo: "js.companion.rig_studio.markup.undo",
  clear: "js.companion.rig_studio.markup.clear", attach: "js.companion.rig_studio.markup.attach",
  attaching: "js.companion.rig_studio.markup.attaching", cancel: "js.companion.rig_studio.markup.cancel",
  zoom_in: "js.companion.rig_studio.markup.zoom_in", zoom_out: "js.companion.rig_studio.markup.zoom_out",
  reset: "js.companion.rig_studio.markup.reset", help: "js.companion.rig_studio.markup.help",
  draw: "js.companion.rig_studio.markup.draw", black: "js.companion.rig_studio.markup.black",
  red: "js.companion.rig_studio.markup.red", green: "js.companion.rig_studio.markup.green", blue: "js.companion.rig_studio.markup.blue",
} as const;
type TextKey = keyof typeof MARKUP_TEXT;

export interface MarkupSession {
  result: QuadCaptureResult;
  valid(): boolean;
  attach(result: QuadCaptureResult): Promise<void>;
}

export function mountStudioMarkup(options: {
  backdrop?: ReturnType<typeof studioBackdrop>;
  freeze(): Promise<MarkupSession | undefined>;
  active(on: boolean): void;
  error(error: unknown): void;
}, doc: Document = document) {
  const entry = doc.getElementById("btnStudioMarkup") as HTMLButtonElement | null;
  const viewport = doc.getElementById("vp");
  if (!entry || !viewport) return;
  const win = doc.defaultView!;
  let opening = false, active = false;
  entry.addEventListener("click", () => { void enter(); });

  async function enter() {
    if (opening || active || entry!.disabled) return;
    opening = true; options.active(true);
    try {
      const session = await options.freeze();
      if (!session || !session.valid()) return;
      const bitmap = session.result.foreground ?? await createImageBitmap(session.result.blob);
      if (!session.valid()) { release(bitmap); return; }
      try { open(session, bitmap); } finally { release(bitmap); }
    } catch (error) { options.error(error); }
    finally { opening = false; if (!active) options.active(false); }
  }

  function release(bitmap: ImageBitmap | HTMLCanvasElement) {
    if ("close" in bitmap) bitmap.close(); else bitmap.width = bitmap.height = 0;
  }

  function open(session: MarkupSession, bitmap: ImageBitmap | HTMLCanvasElement) {
    const text = (key: TextKey) => studioText(MARKUP_TEXT[key]);
    const overlay = doc.createElement("div"); overlay.id = "studioMarkup"; overlay.tabIndex = -1;
    overlay.setAttribute("role", "region"); overlay.setAttribute("aria-label", text("title"));
    const bar = doc.createElement("div"); bar.className = "rsa-markup-actions";
    const title = doc.createElement("span"); title.textContent = text("title"); bar.append(title);
    const tools = doc.createElement("div"); tools.className = "rsa-markup-tools";
    tools.setAttribute("role", "toolbar"); tools.setAttribute("aria-label", text("tools"));
    const stage = doc.createElement("div"); stage.id = "studioMarkupStage";
    const sheet = doc.createElement("div"); sheet.id = "studioMarkupSheet";
    const background = doc.createElement("canvas"); background.id = "studioMarkupBackground";
    background.width = background.height = 1024;
    const backdrop = options.backdrop ?? studioBackdrop(doc);
    const base = doc.createElement("canvas"), ink = doc.createElement("canvas");
    base.id = "studioMarkupSnapshot"; ink.id = "studioMarkupInk";
    base.width = base.height = ink.width = ink.height = 1024;
    ink.setAttribute("aria-label", text("draw"));
    const baseCtx = base.getContext("2d")!, ctx = ink.getContext("2d")!;
    baseCtx.drawImage(bitmap, 0, 0);
    const paint = () => {
      const ctx = background.getContext("2d")!, spec = backdrop.get();
      paintBackdrop(ctx, 1024, 1024, spec);
      paintCaptureCaptions(ctx, session.result.captions ?? [], spec.ink);
    };
    paint();
    sheet.append(background, base, ink); stage.append(sheet);
    const help = doc.createElement("div"); help.className = "rsa-markup-help"; help.textContent = text("help");
    overlay.append(bar, tools, stage, help); viewport!.append(overlay);
    active = true;
    const abort = new AbortController(), signal = abort.signal;
    const history = createInkHistory(ctx);
    let busy = false, tool: InkTool = "pencil", color = "#ef4444", space = false;
    let pointer: number | null = null, pan: number | null = null, px = 0, py = 0, gesture = 1, frame = 0;
    const point = { x: 0, y: 0 }, previous = { x: 0, y: 0 };
    const view = { s: 1, x: 0, y: 0 }, goal = { ...view };
    const bounds = { sheet: 1, width: 1, height: 1 };
    const buttons: HTMLButtonElement[] = [];
    function button(parent: HTMLElement, action: string, key: TextKey, glyph?: string) {
      const b = doc.createElement("button"); b.type = "button"; b.dataset.markup = action;
      b.title = b.ariaLabel = text(key); b.textContent = glyph ?? text(key);
      buttons.push(b); parent.append(b); return b;
    }
    const backdropButton = doc.createElement("button"); backdropButton.type = "button";
    backdropButton.dataset.markup = "backdrop"; backdropButton.className = "rsa-backdrop";
    const syncBackdrop = () => {
      paint();
      backdropButton.style.setProperty("--rsa-backdrop", backdrop.get().css);
      backdropButton.dataset.backgroundId = backdrop.id();
      backdropButton.title = backdropButton.ariaLabel = backdrop.label();
    };
    const unsubscribeBackdrop = backdrop.subscribe(syncBackdrop); syncBackdrop();
    bar.append(backdropButton); buttons.push(backdropButton);
    button(bar, "zoom-out", "zoom_out", "−"); button(bar, "zoom-in", "zoom_in", "+");
    const badge = button(bar, "reset", "reset"); badge.id = "studioMarkupZoom";
    button(bar, "cancel", "cancel"); const attachButton = button(bar, "attach", "attach");
    button(tools, "pencil", "pencil", "✎"); button(tools, "eraser", "eraser", "▱");
    for (const [key, hex] of [["black", "#18181b"], ["red", "#ef4444"], ["green", "#22c55e"], ["blue", "#3b82f6"]] as const) {
      const b = button(tools, "color", key, ""); b.dataset.color = hex; b.style.setProperty("--ink-color", hex);
    }
    button(tools, "undo", "undo", "↶"); button(tools, "clear", "clear", "⌫");
    function controls() {
      for (const b of buttons) {
        const selected = b.dataset.color ? b.dataset.color === color : b.dataset.markup === tool;
        if (b.dataset.color || ["pencil", "eraser"].includes(b.dataset.markup!)) b.setAttribute("aria-pressed", String(selected));
        b.disabled = busy;
      }
      attachButton.textContent = text(busy ? "attaching" : "attach");
      stage.classList.toggle("eraser", tool === "eraser");
    }
    function render() {
      sheet.style.transform = `translate(calc(-50% + ${view.x}px), calc(-50% + ${view.y}px)) scale(${view.s})`;
      badge.hidden = goal.s <= 1.01 && Math.abs(goal.x) < .5 && Math.abs(goal.y) < .5; badge.textContent = Math.round(goal.s * 100) + "% ↺";
      stage.classList.toggle("can-pan", space); stage.classList.toggle("panning", pan !== null);
    }
    function animate() {
      frame = 0; let moving = false;
      for (const key of ["s", "x", "y"] as const) {
        const delta = goal[key] - view[key]; view[key] = Math.abs(delta) < .001 ? goal[key] : view[key] + delta * .24;
        if (view[key] !== goal[key]) moving = true;
      }
      render(); if (moving) frame = win.requestAnimationFrame(animate);
    }
    function schedule() { if (!frame) frame = win.requestAnimationFrame(animate); render(); }
    function settle() { win.cancelAnimationFrame(frame); frame = 0; Object.assign(view, goal); render(); }
    function available() { return !busy && pointer === null && pan === null; }
    function zoom(factor: number, x?: number, y?: number) {
      if (!available()) return;
      const rect = stage.getBoundingClientRect();
      zoomAt(goal, factor, x === undefined ? 0 : x - rect.left - rect.width / 2,
        y === undefined ? 0 : y - rect.top - rect.height / 2, bounds); schedule();
    }
    function reset() { if (available()) { Object.assign(goal, { s: 1, x: 0, y: 0 }); schedule(); } }
    function endPan() {
      const id = pan; pan = null;
      if (id !== null && stage.hasPointerCapture(id)) stage.releasePointerCapture(id);
      render();
    }
    function exit() {
      active = false; abort.abort(); observer.disconnect(); validity.disconnect();
      win.cancelAnimationFrame(frame); frame = 0; pointer = pan = null; space = false;
      Object.assign(view, { s: 1, x: 0, y: 0 }); Object.assign(goal, view);
      unsubscribeBackdrop(); background.width = background.height = 0;
      history.dispose(); base.width = base.height = ink.width = ink.height = 0;
      overlay.remove(); options.active(false); entry!.focus();
    }
    async function attach() {
      if (!available()) return;
      if (!session.valid()) { exit(); return; }
      busy = true; controls();
      const composite = doc.createElement("canvas"); composite.width = composite.height = 1024;
      try {
        const c = composite.getContext("2d")!; c.drawImage(background, 0, 0); c.drawImage(base, 0, 0); c.drawImage(ink, 0, 0);
        const blob = await new Promise<Blob>((resolve, reject) => composite.toBlob(b => b ? resolve(b) : reject(new Error("PNG encoding failed")), "image/png"));
        if (!session.valid()) { exit(); return; }
        await session.attach({ ...session.result, blob }); exit();
      } catch (error) { options.error(error); if (!session.valid()) exit(); }
      finally { composite.width = composite.height = 0; busy = false; if (active) controls(); }
    }
    function action(name: string, hex?: string) {
      if (busy) return;
      if (name === "cancel") { exit(); return; }
      if (name === "zoom-in") zoom(1.25); else if (name === "zoom-out") zoom(1 / 1.25);
      else if (name === "reset") reset();
      else if (available()) {
        if (name === "backdrop") backdrop.cycle();
        else if (name === "pencil" || name === "eraser") tool = name;
        else if (name === "color" && hex) color = hex;
        else if (name === "undo") history.undo();
        else if (name === "clear") { history.save(); ctx.clearRect(0, 0, 1024, 1024); }
        else if (name === "attach") { void attach(); }
        controls();
      }
    }
    overlay.addEventListener("click", event => {
      const b = (event.target as HTMLElement).closest<HTMLButtonElement>("button[data-markup]");
      if (b) action(b.dataset.markup!, b.dataset.color);
    }, { signal });
    const stop = (event: Event) => event.stopPropagation();
    for (const type of ["pointerdown", "pointermove", "pointerup", "click", "dblclick"]) overlay.addEventListener(type, stop, { signal });
    stage.addEventListener("wheel", event => {
      event.preventDefault(); zoom(wheelZoom(event.deltaY, event.deltaMode, event.ctrlKey, bounds.height), event.clientX, event.clientY);
    }, { passive: false, signal });
    stage.addEventListener("contextmenu", event => event.preventDefault(), { signal });
    for (const type of ["gesturestart", "gesturechange", "gestureend"]) stage.addEventListener(type, event => {
      event.preventDefault();
      const e = event as Event & { scale?: number; clientX?: number; clientY?: number };
      const value = e.scale ?? 1;
      if (type === "gesturechange") zoom(gestureZoom(value, gesture), e.clientX, e.clientY);
      gesture = type === "gestureend" ? 1 : value;
    }, { passive: false, signal });
    stage.addEventListener("pointerdown", event => {
      if (!(space && event.button === 0 || event.button === 1 || event.button === 2)) return;
      event.preventDefault(); event.stopImmediatePropagation();
      if (!available()) return;
      settle(); pan = event.pointerId; px = event.clientX; py = event.clientY; stage.setPointerCapture(pan); render();
    }, { capture: true, signal });
    stage.addEventListener("pointermove", event => {
      if (event.pointerId !== pan) return;
      goal.x += event.clientX - px; goal.y += event.clientY - py; px = event.clientX; py = event.clientY;
      clampView(goal, bounds); settle();
    }, { signal });
    ink.addEventListener("pointerdown", event => {
      if (!available() || event.button !== 0 || space) return;
      event.preventDefault(); settle(); history.save(); pointer = event.pointerId; ink.setPointerCapture(pointer);
      const rect = ink.getBoundingClientRect(); mapInkPoint(previous, event.clientX, event.clientY, rect);
      drawInkSegment(ctx, previous, previous, tool, color, rect.width);
    }, { signal });
    function segment(e: PointerEvent, rect: DOMRect) {
      mapInkPoint(point, e.clientX, e.clientY, rect); drawInkSegment(ctx, previous, point, tool, color, rect.width);
      previous.x = point.x; previous.y = point.y;
    }
    ink.addEventListener("pointermove", event => {
      if (event.pointerId !== pointer) return;
      const rect = ink.getBoundingClientRect(), events = event.getCoalescedEvents?.();
      if (events?.length) for (const e of events) segment(e, rect); else segment(event, rect);
    }, { signal });
    for (const type of ["pointerup", "pointercancel", "lostpointercapture"]) {
      stage.addEventListener(type, event => { if ((event as PointerEvent).pointerId === pan) endPan(); }, { signal });
      ink.addEventListener(type, event => { if ((event as PointerEvent).pointerId === pointer) pointer = null; }, { signal });
    }
    doc.addEventListener("keydown", event => {
      if (!markupOwnsKey(event, (event.target as HTMLElement)?.tagName)) return;
      event.preventDefault(); event.stopImmediatePropagation();
      if (busy) return;
      const key = event.key.toLowerCase();
      if (event.code === "Space") { space = true; render(); }
      else if (event.ctrlKey || event.metaKey) { if (key === "z" && !event.shiftKey) action("undo"); }
      else if (key === "p" || key === "b") action("pencil");
      else if (key === "e") action("eraser");
      else if (key === "enter") action("attach");
      else if (key === "escape") action("cancel");
      else if (key === "0") reset(); else if (["+", "=", "-"].includes(key)) zoom(key === "-" ? 1 / 1.25 : 1.25);
    }, { capture: true, signal });
    doc.addEventListener("keyup", event => { if (event.code === "Space") { space = false; render(); event.preventDefault(); event.stopImmediatePropagation(); } }, { capture: true, signal });
    win.addEventListener("blur", () => { space = false; pointer = null; endPan(); }, { signal });
    const resize = () => {
      bounds.width = stage.clientWidth; bounds.height = stage.clientHeight; bounds.sheet = Math.min(bounds.width, bounds.height);
      sheet.style.width = sheet.style.height = bounds.sheet + "px"; clampView(goal, bounds); settle();
    };
    const observer = new ResizeObserver(resize); observer.observe(stage);
    // Pack/reply UI changes invalidate the frozen referent without any polling loop.
    const validity = new MutationObserver(() => { if (active && !busy && !session.valid()) exit(); });
    validity.observe(doc.getElementById("studioApp") ?? doc.body, { subtree: true, childList: true, attributes: true, attributeFilter: ["data-pack-id", "src"] });
    resize(); controls(); overlay.focus();
  }
}
