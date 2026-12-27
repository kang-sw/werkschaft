import { cleanPreviewRasterHints } from "./camera-render.ts";
interface ZoomState {
  overlay: HTMLDivElement;
  scaler: HTMLDivElement;
  label: HTMLElement;
  title: HTMLElement;
  scale: number;
  applyScale(): void;
}

let zoomState: ZoomState | null = null;

export function isZoomOverlayOpen(): boolean { return !!zoomState && !zoomState.overlay.hidden; }

export function closeZoomOverlay(): void {
  if (!zoomState) return;
  zoomState.overlay.hidden = true;
  zoomState.scaler.innerHTML = "";
}

export function ensureZoomOverlay(doc: Document = document): ZoomState {
  if (zoomState) return zoomState;
  const overlay = doc.createElement("div");
  overlay.className = "wsv-zoom-overlay";
  overlay.hidden = true;
  overlay.setAttribute("role", "dialog");
  overlay.setAttribute("aria-modal", "true");
  overlay.innerHTML =
    '<div class="wsv-zoom-dialog">' +
      '<div class="wsv-zoom-bar">' +
        '<span class="wsv-zoom-title">다이어그램 확대 보기</span>' +
        '<div class="wsv-zoom-controls">' +
          '<button type="button" class="wsv-zoom-btn" data-zoom="out">−</button>' +
          '<span class="wsv-zoom-btn" data-zoom="pct" style="cursor:default">100%</span>' +
          '<button type="button" class="wsv-zoom-btn" data-zoom="in">+</button>' +
          '<button type="button" class="wsv-zoom-btn" data-zoom="reset">맞춤</button>' +
          '<button type="button" class="wsv-zoom-btn" data-zoom="close">✕ 닫기</button>' +
        "</div>" +
      "</div>" +
      '<div class="wsv-zoom-canvas"><div class="wsv-zoom-scaler"></div></div>' +
    "</div>";
  doc.body.appendChild(overlay);
  const scaler = overlay.querySelector<HTMLDivElement>(".wsv-zoom-scaler")!;
  const label = overlay.querySelector<HTMLElement>('[data-zoom="pct"]')!;
  const title = overlay.querySelector<HTMLElement>(".wsv-zoom-title")!;
  const state: ZoomState = {
    overlay, scaler, label, title, scale: 1,
    applyScale() {
      scaler.style.transform = "scale(" + state.scale + ")";
      label.textContent = Math.round(state.scale * 100) + "%";
    }
  };
  zoomState = state;
  overlay.addEventListener("click", function (ev) {
    if (ev.target === overlay) { closeZoomOverlay(); return; }
    const btn = (ev.target as Element).closest("[data-zoom]");
    if (!btn) return;
    const act = btn.getAttribute("data-zoom");
    if (act === "close") closeZoomOverlay();
    else if (act === "in") { state.scale = Math.min(2.4, +(state.scale + 0.2).toFixed(2)); state.applyScale(); }
    else if (act === "out") { state.scale = Math.max(0.5, +(state.scale - 0.2).toFixed(2)); state.applyScale(); }
    else if (act === "reset") { state.scale = 1; state.applyScale(); }
  });
  doc.addEventListener("keydown", function (ev) { if (ev.key === "Escape" && !overlay.hidden) { ev.preventDefault(); closeZoomOverlay(); } });
  return state;
}

export function openZoomPreview(worldEl: HTMLElement, w: number, h: number, titleText?: string): void {
  const z = ensureZoomOverlay(worldEl.ownerDocument);
  z.title.textContent = titleText || "2D 다이어그램 정적 확대 보기";
  const clone = worldEl.cloneNode(true) as HTMLElement;
  cleanPreviewRasterHints(clone);
  clone.style.position = "relative";
  clone.style.transform = "none";
  clone.style.pointerEvents = "none";
  clone.style.width = Math.round(w) + "px";
  clone.style.height = Math.round(h) + "px";
  z.scaler.innerHTML = "";
  z.scaler.appendChild(clone);
  z.scale = 1;
  z.applyScale();
  z.overlay.hidden = false;
}
