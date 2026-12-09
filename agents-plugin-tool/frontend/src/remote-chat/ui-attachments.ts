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

interface CardView { element: HTMLElement; lease?: AttachmentLease; stop?: () => void; }
interface RowView { key: string; container: HTMLElement; cards: CardView[]; }
export type AttachmentCards = ReturnType<typeof createAttachmentCards>;

/** Message cards own one viewer lease each; a removed or re-rendered row releases them. */
export function createAttachmentCards(doc: Document, t: Translate, viewer: AttachmentResolver,
  open: (descriptor: AttachmentDescriptor, source: AttachmentSource) => void) {
  const rows = new Map<HTMLElement, RowView>();
  function detach(view: CardView) { view.stop?.(); view.lease?.release(); view.stop = undefined; view.lease = undefined; }
  function drop(view: RowView) { view.cards.forEach(detach); view.container.remove(); }

  function card(d: AttachmentDescriptor, source: AttachmentSource): CardView {
    const view: CardView = { element: el(doc, "div", "rc-att-card") };
    view.element.dataset.kind = d.kind;
    let download: HTMLAnchorElement | undefined;
    function resolve(save: boolean) {
      detach(view);
      const lease = viewer.resolve(d, source); view.lease = lease;
      let pending = save;
      const show = (state: AttachmentViewState) => {
        paint(state);
        // A requested download starts once; later repaints keep the link for another save.
        if (pending && state.type === "file" && download) { pending = false; download.click(); }
      };
      view.stop = lease.subscribe(show); show(lease.state);
    }
    function paint(state: AttachmentViewState | undefined) {
      const node = view.element; node.textContent = ""; node.dataset.state = state?.type ?? "idle"; download = undefined;
      if (state?.type === "image" && d.kind === "image") {
        const preview = button(doc, "", () => open(d, source), "rc-att-image");
        preview.title = d.name; preview.setAttribute("aria-label", t("이미지 크게 보기: {0}").replace("{0}", d.name));
        const img = el(doc, "img"); img.src = state.objectURL; img.alt = d.name; img.decoding = "async";
        preview.append(img); node.append(preview, fileInfo(doc, d)); return;
      }
      if (state?.type === "loading" && d.kind === "image") {
        const placeholder = el(doc, "div", "rc-att-image rc-att-placeholder"); const src = thumbnailSource(d);
        if (src) { const img = el(doc, "img"); img.src = src; img.alt = ""; placeholder.append(img); }
        const status = el(doc, "span", "rc-att-status", t("불러오는 중…")); status.setAttribute("role", "status");
        placeholder.append(status); node.append(placeholder, fileInfo(doc, d)); return;
      }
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
    // Images preview on render; files fetch and decrypt only when the owner asks to save them.
    if (d.kind === "image") resolve(false); else paint(undefined);
    return view;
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
    },
    /** Release leases for rows the keyed timeline removed. */
    sweep(parent: Node) {
      for (const [row, view] of rows) if (row.parentNode !== parent) { drop(view); rows.delete(row); }
    },
    destroy() { for (const view of rows.values()) drop(view); rows.clear(); },
  };
}
