import { validThumb } from "./attachments-model.ts";
import type { AttachmentLease, AttachmentViewer, AttachmentViewState } from "./attachments-viewer.ts";
import type { ApprovalAttachment, AttachmentDescriptor, ChatMessage } from "./types.ts";
import { button, el } from "./ui-dom.ts";
import { icon, iconButton } from "./ui-icons.ts";
import type { Translate } from "./ui-strings.ts";

export type AttachmentResolver = Pick<AttachmentViewer, "resolve">;
export type AttachmentSource = Pick<ChatMessage, "host_id">;

export function formatBytes(size: number): string {
  if (!Number.isFinite(size) || size < 1024) return `${Math.max(0, Math.floor(size || 0))} B`;
  const units = ["KB", "MB", "GB"] as const;
  let value = size / 1024, unit = 0;
  while (value >= 1024 && unit < units.length - 1) { value /= 1024; unit++; }
  return `${value >= 10 ? Math.round(value) : value.toFixed(1)} ${units[unit]}`;
}
/** Only a validated JPEG thumbnail becomes a data: URL; descriptors never supply markup. */
export function thumbnailSource(d: Pick<ApprovalAttachment, "kind" | "thumb_b64">): string | undefined {
  return d.kind === "image" && d.thumb_b64 && validThumb(d.thumb_b64) ? "data:image/jpeg;base64," + d.thumb_b64 : undefined;
}
export function fileInfo(doc: Document, d: Pick<ApprovalAttachment, "name" | "size" | "mime">): HTMLElement {
  const info = el(doc, "span", "rc-att-info");
  const name = el(doc, "span", "rc-att-name", d.name); name.title = d.name;
  info.append(name, el(doc, "span", "rc-att-meta", `${formatBytes(d.size)} · ${d.mime}`));
  return info;
}

interface CardView { element: HTMLElement; dispose(): void; }
interface RowView { key: string; container: HTMLElement; cards: CardView[]; }
export type AttachmentCards = ReturnType<typeof createAttachmentCards>;

/** Only near-viewport images and explicitly requested downloads hold viewer leases. */
export function createAttachmentCards(doc: Document, t: Translate, viewer: AttachmentResolver,
  open: (descriptor: AttachmentDescriptor, source: AttachmentSource) => void) {
  const rows = new Map<HTMLElement, RowView>();
  const IO = doc.defaultView?.IntersectionObserver;
  const images = new Map<Element, (entry: IntersectionObserverEntry) => void>();
  let observer: IntersectionObserver | undefined;
  // The timeline clips its children, so a document-root margin would stop at the scroller.
  // New keyed rows get their parent only after render, before the reconciliation sweep.
  function observeTimeline(parent: Node | null) {
    if (!IO || !parent || observer || !images.size) return;
    observer = new IO(entries => {
      for (const entry of entries) images.get(entry.target)?.(entry);
    }, { root: parent as HTMLElement, rootMargin: "800px 0px" });
    for (const element of images.keys()) observer.observe(element);
  }
  function drop(view: RowView) {
    view.cards.forEach(card => card.dispose());
    if (!images.size) { observer?.disconnect(); observer = undefined; }
    view.container.remove();
  }

  function card(d: AttachmentDescriptor, source: AttachmentSource): CardView {
    const node = el(doc, "div", "rc-att-card"); node.dataset.kind = d.kind;
    let active: AttachmentLease | undefined;
    let stop: (() => void) | undefined;
    let download: HTMLAnchorElement | undefined;
    let near = d.kind !== "image" || !IO;
    function release() {
      const lease = active; active = undefined;
      stop?.(); stop = undefined; lease?.release();
    }
    function resolve(save: boolean) {
      if (!near) return;
      release();
      const lease = viewer.resolve(d, source); active = lease;
      let pending = save;
      const show = (state: AttachmentViewState) => {
        if (active !== lease) return;
        paint(state);
        // Keep the lease through browser handoff, then make files evictable even
        // while their rows remain mounted. Another save resolves the idle cache again.
        if (pending && state.type === "file" && download) {
          pending = false;
          try { download.click(); }
          finally {
            if (d.kind === "file" && active === lease) { paint(undefined); release(); }
          }
        }
      };
      stop = lease.subscribe(show); show(lease.state);
    }
    function paint(state: AttachmentViewState | undefined) {
      node.textContent = ""; node.dataset.state = state?.type ?? "idle"; download = undefined;
      if (state?.type === "image" && d.kind === "image") {
        const preview = button(doc, "", () => { if (near) open(d, source); }, "rc-att-image");
        preview.title = d.name; preview.setAttribute("aria-label", t("이미지 크게 보기: {0}").replace("{0}", d.name));
        const img = el(doc, "img"); img.alt = d.name; img.decoding = "async";
        // A cached URL can still need decoding. Keep the parked height until intrinsic sizing is available.
        if (node.style.height) {
          const resize = () => { if (near && preview.parentNode === node) node.style.height = ""; };
          img.addEventListener("load", resize, { once: true });
          img.addEventListener("error", resize, { once: true });
        }
        img.src = state.objectURL;
        preview.append(img); node.append(preview, fileInfo(doc, d)); return;
      }
      if (d.kind === "image" && (!state || state.type === "loading")) {
        const placeholder = el(doc, "div", "rc-att-image rc-att-placeholder"); const src = thumbnailSource(d);
        if (node.style.height) placeholder.style.minHeight = "0";
        if (src) { const img = el(doc, "img"); img.src = src; img.alt = ""; placeholder.append(img); }
        if (state) {
          const status = el(doc, "span", "rc-att-status", t("불러오는 중…")); status.setAttribute("role", "status");
          placeholder.append(status);
        }
        node.append(placeholder, fileInfo(doc, d)); return;
      }
      node.style.height = "";
      const actions = el(doc, "span", "rc-att-actions");
      node.append(icon(doc, "file"), fileInfo(doc, d), actions);
      if (!state) actions.append(iconButton(doc, "download", `${t("다운로드")}: ${d.name}`, () => resolve(true), "rc-ibtn rc-att-download"));
      else if (state.type === "loading") actions.append(el(doc, "span", "rc-att-status", t("불러오는 중…")));
      else if (state.type === "file" || state.type === "image") {
        download = el(doc, "a", "rc-ibtn rc-att-download"); download.href = state.objectURL;
        download.download = state.type === "file" ? state.name : d.name; download.rel = "noopener";
        download.title = t("다운로드"); download.setAttribute("aria-label", `${t("다운로드")}: ${d.name}`);
        download.append(icon(doc, "download")); actions.append(download);
      } else {
        const status = el(doc, "span", "rc-att-status", t(state.type === "expired" ? "첨부 파일이 만료되었습니다"
          : state.type === "rejected" ? "무결성 확인에 실패한 첨부 파일입니다" : "첨부 파일을 불러올 수 없습니다"));
        actions.append(status);
        if (state.type === "unavailable") actions.append(button(doc, t("다시 시도"), () => resolve(d.kind === "file"), "rc-chip-btn rc-att-retry"));
      }
    }
    if (d.kind === "image" && IO) {
      paint(undefined);
      images.set(node, entry => {
        if (near === entry.isIntersecting) return;
        near = entry.isIntersecting;
        if (near) { resolve(false); return; }
        // Use the observer's border box, without forcing a layout read while scrolling.
        const height = entry.boundingClientRect.height;
        if (height > 0) node.style.height = height + "px";
        release(); paint(undefined);
      });
      observer?.observe(node);
    } else if (d.kind === "image") resolve(false);
    else paint(undefined);
    return { element: node, dispose() {
      near = false;
      if (images.delete(node)) observer?.unobserve(node);
      release();
    } };
  }

  return {
    /** `row` keys the lease; the card list is placed inside `into` (default: the row itself). */
    render(row: HTMLElement, message: ChatMessage, into: HTMLElement = row) {
      const list = message.attachments ?? [];
      const key = JSON.stringify([message.host_id ?? "", list]);
      const prior = rows.get(row);
      if (prior && (prior.key !== key || !list.length)) { drop(prior); rows.delete(row); }
      if (!list.length) return;
      let view = rows.get(row);
      if (!view) {
        const container = el(doc, "div", "rc-att-list"); container.setAttribute("aria-label", t("첨부 파일"));
        view = { key, container, cards: list.map((d) => card(d, { host_id: message.host_id })) };
        container.append(...view.cards.map((c) => c.element)); rows.set(row, view);
      }
      into.append(view.container);
      observeTimeline(row.parentNode);
    },
    /** Release leases for rows the keyed timeline removed. */
    sweep(parent: Node) {
      for (const [row, view] of rows) {
        if (row.parentNode !== parent || !row.contains(view.container)) { drop(view); rows.delete(row); }
      }
      observeTimeline(parent);
    },
    destroy() { for (const view of rows.values()) drop(view); rows.clear(); },
  };
}
