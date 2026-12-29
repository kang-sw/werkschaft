import type { OverlayOptions } from "./ui-overlay-history.ts";
import { lightboxGestures } from "./ui-lightbox-gestures.ts";
import type { AttachmentViewState } from "./attachments-viewer.ts";
import type { AttachmentDescriptor } from "./types.ts";
import type { AttachmentResolver, AttachmentSource } from "./ui-attachments.ts";
import { button, el, setText } from "./ui-dom.ts";
import { icon } from "./ui-icons.ts";
import type { Translate } from "./ui-strings.ts";

/** The shared modal host supplies focus trap, Escape, backdrop and focus return. */
export interface LightboxHost {
  panel(title: string, content: HTMLElement, onClose: () => void, settings?: OverlayOptions): void;
  close(): void;
}
export type Lightbox = ReturnType<typeof createLightbox>;

export function createLightbox(doc: Document, t: Translate, viewer: AttachmentResolver, host: LightboxHost) {
  let active: object | undefined;
  return {
    open(d: AttachmentDescriptor, source: AttachmentSource) {
      const content = el(doc, "div", "rc-lightbox"); content.dataset.zoom = "fit";
      const bar = el(doc, "div", "rc-lightbox-bar");
      const zoom = button(doc, t("원본 크기"), () => toggle(), "rc-chip-btn rc-lightbox-zoom");
      zoom.setAttribute("aria-pressed", "false");
      const download = el(doc, "a", "rc-chip-btn rc-lightbox-download");
      download.append(icon(doc, "download"), el(doc, "span", "", t("다운로드"))); download.hidden = true;
      bar.append(zoom, download);
      const stage = el(doc, "div", "rc-lightbox-stage");
      const img = el(doc, "img", "rc-lightbox-img"); img.alt = d.name; img.hidden = true;

      const status = el(doc, "p", "rc-att-status"); status.setAttribute("role", "status");
      stage.append(img, status); content.append(bar, stage);
      const gestures = lightboxGestures(stage, img, (actual) => {
        content.dataset.zoom = actual ? "actual" : "fit";
        zoom.setAttribute("aria-pressed", String(actual)); setText(zoom, t(actual ? "화면에 맞춤" : "원본 크기"));
      });
      function toggle() { if (!zoom.disabled) gestures.toggle(); }
      function closeOnBackground(event: MouseEvent) { if (event.target === stage) host.close(); }
      stage.addEventListener("click", closeOnBackground);
      const lease = viewer.resolve(d, source);
      const paint = (state: AttachmentViewState) => {
        // SVG and other non-raster bytes never reach an <img>; the viewer reports them as files.
        const ready = state.type === "image" && d.kind === "image";
        if (ready) { img.src = state.objectURL; download.href = state.objectURL; download.download = d.name; }
        img.hidden = download.hidden = zoom.disabled = !ready; status.hidden = ready;
        setText(status, ready ? "" : t(state.type === "loading" ? "불러오는 중…" : state.type === "expired" ? "첨부 파일이 만료되었습니다"
          : state.type === "rejected" ? "무결성 확인에 실패한 첨부 파일입니다" : "첨부 파일을 불러올 수 없습니다"));
      };
      const stop = lease.subscribe(paint); paint(lease.state);
      const token = {}; active = token;
      let root: HTMLElement | null = null;
      host.panel(d.name, content, () => {
        root?.classList.remove("rc-lightbox-open");
        stage.removeEventListener("click", closeOnBackground);
        gestures.destroy(); stop(); lease.release();
        if (active === token) active = undefined;
      });
      const card = content.closest(".rc-modal-card");
      card?.classList.add("rc-lightbox-card");
      card?.closest(".rc-modal-backdrop")?.classList.add("rc-lightbox-backdrop");
      root = content.closest(".rc-root");
      if (root?.dataset.mode === "mobile") root.classList.add("rc-lightbox-open");
    },
    get isOpen(): boolean { return !!active; },
    close() { if (active) host.close(); },
  };
}
