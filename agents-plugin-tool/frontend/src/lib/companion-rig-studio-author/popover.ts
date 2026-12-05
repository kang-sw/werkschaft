// Shared Rig Studio popover layer. Panels live in one fixed top-level layer
// (#studioPopLayer) so the clipped viewport and drawer never cut them off.
export interface StudioPopoverOptions {
  anchor: HTMLElement;
  panel: HTMLElement;
  align?: "start" | "end";
  onOpen?(): void;
  onClose?(): void;
}
export interface StudioPopoverHandle { open(): void; close(): void; toggle(): void; isOpen(): boolean; reposition(): void; dispose(): void; }
export interface StudioPopoverLayer { register(opts: StudioPopoverOptions): StudioPopoverHandle; closeAll(): void; readonly root: HTMLElement; }

const GAP = 6, MARGIN = 8;
const layers = new WeakMap<Document, StudioPopoverLayer>();

/** Pure placement: below the anchor, clamped to the viewport, flipped above when there is no room below. */
export function placeStudioPopover(
  anchor: DOMRect, size: { width: number; height: number }, viewport: { width: number; height: number }, align: "start" | "end" = "start",
): { left: number; top: number; flipped: boolean } {
  const preferred = align === "end" ? anchor.right - size.width : anchor.left;
  const left = Math.max(MARGIN, Math.min(preferred, viewport.width - size.width - MARGIN));
  const below = anchor.bottom + GAP;
  if (below + size.height <= viewport.height - MARGIN) return { left, top: below, flipped: false };
  return { left, top: Math.max(MARGIN, anchor.top - GAP - size.height), flipped: true };
}

function viewportSize(doc: Document) {
  const view = doc.defaultView, el = doc.documentElement;
  return { width: view?.innerWidth || el?.clientWidth || 0, height: view?.innerHeight || el?.clientHeight || 0 };
}

export function getStudioPopoverLayer(doc: Document = document): StudioPopoverLayer {
  const existing = layers.get(doc);
  if (existing) return existing;
  let root = doc.getElementById("studioPopLayer");
  if (!root) {
    root = doc.createElement("div"); root.id = "studioPopLayer"; root.className = "rs-pop-layer";
    (doc.getElementById("studioApp") ?? doc.body).append(root);
  }
  const layerRoot = root;
  let current: (StudioPopoverHandle & { anchor: HTMLElement; panel: HTMLElement }) | null = null;
  let seq = 0;
  const inside = (node: Node | null, el: HTMLElement) => !!node && (el === node || !!el.contains?.(node));
  doc.addEventListener("pointerdown", event => {
    const target = event.target as Node | null;
    if (current && !inside(target, current.panel) && !inside(target, current.anchor)) current.close();
  }, true);
  doc.addEventListener("keydown", event => {
    if (event.key !== "Escape" || !current) return;
    const anchor = current.anchor;
    event.preventDefault(); event.stopPropagation?.();
    current.close(); anchor.focus?.();
  }, true);
  const follow = () => current?.reposition();
  doc.defaultView?.addEventListener("resize", follow);
  doc.addEventListener("scroll", follow, true);

  const layer: StudioPopoverLayer = {
    root: layerRoot,
    closeAll() { current?.close(); },
    register(opts) {
      const { anchor, panel } = opts;
      if (panel.parentNode !== layerRoot) layerRoot.append(panel);
      panel.classList.add("rs-pop");
      panel.hidden = true;
      if (!panel.id) panel.id = "studioPop" + (++seq);
      if (!anchor.getAttribute?.("aria-haspopup")) anchor.setAttribute("aria-haspopup", panel.getAttribute?.("role") === "menu" ? "menu" : "dialog");
      anchor.setAttribute("aria-expanded", "false");
      anchor.setAttribute("aria-controls", panel.id);
      const handle = {
        anchor, panel,
        isOpen: () => current === handle && !panel.hidden,
        open() {
          if (handle.isOpen()) return;
          if (current && current !== handle) current.close();
          current = handle;
          panel.hidden = false;
          anchor.setAttribute("aria-expanded", "true"); anchor.classList.add("rs-open");
          opts.onOpen?.();
          handle.reposition();
        },
        close() {
          if (current !== handle) return;
          current = null;
          panel.hidden = true;
          anchor.setAttribute("aria-expanded", "false"); anchor.classList.remove("rs-open");
          opts.onClose?.();
        },
        toggle() { if (handle.isOpen()) handle.close(); else handle.open(); },
        reposition() {
          const rect = anchor.getBoundingClientRect?.();
          if (!handle.isOpen() || !rect) return;
          const box = panel.getBoundingClientRect?.();
          const size = { width: box?.width || panel.offsetWidth || 0, height: box?.height || panel.offsetHeight || 0 };
          const at = placeStudioPopover(rect, size, viewportSize(doc), opts.align);
          panel.style.left = at.left + "px"; panel.style.top = at.top + "px";
          panel.dataset.flipped = String(at.flipped);
        },
        dispose() { handle.close(); anchor.removeEventListener("click", onClick); },
      };
      const onClick = () => handle.toggle();
      anchor.addEventListener("click", onClick);
      return handle;
    },
  };
  layers.set(doc, layer);
  return layer;
}
