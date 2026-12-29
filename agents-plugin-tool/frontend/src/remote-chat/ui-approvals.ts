import type { OverlayOptions } from "./ui-overlay-history.ts";
import { applyHostColor } from "./host-colors.ts";
import type { HostColors } from "./host-colors.ts";
import type { TransferApprovals } from "./transfer-approvals.ts";
import type { HostRecord, TransferApprovalRecord } from "./types.ts";
import { fileInfo, thumbnailSource } from "./ui-attachments.ts";
import { button, el, reconcileKeyedChildren, setText } from "./ui-dom.ts";
import { icon, iconButton } from "./ui-icons.ts";
import type { Translate } from "./ui-strings.ts";

export interface ApprovalOptions {
  approvals: Pick<TransferApprovals, "ready" | "list" | "subscribe" | "decide">;
  hosts(): HostRecord[];
  colors(): HostColors;
  panel(title: string, content: HTMLElement, onClose: () => void, settings?: OverlayOptions): void;
  now?(): number;
}
export type ApprovalSurface = ReturnType<typeof createApprovals>;
interface Item { record: TransferApprovalRecord; expired: boolean; error: string; busy: boolean; }

/** Owner approval cards: a pinned banner per pane opens one live list; status envelopes repaint every device. */
export function createApprovals(doc: Document, t: Translate, options: ApprovalOptions) {
  const banners = new Map<HTMLElement, HTMLElement>();
  const dismissed = new Set<string>(); const errors = new Map<string, string>(); const inflight = new Set<string>();
  let records: TransferApprovalRecord[] = []; let list: HTMLElement | undefined; let empty: HTMLElement | undefined; let closed = false;
  const now = () => options.now?.() ?? Date.now();
  const expired = (r: TransferApprovalRecord) => r.status === "pending_approval" && !!r.request && Date.parse(r.request.expires_at) <= now();
  const pending = (r: TransferApprovalRecord) => r.status === "pending_approval" && !!r.request && !expired(r);

  function badge(hostId: string, label: string) {
    const node = el(doc, "span", "rc-apv-pc", label || hostId); node.title = label || hostId;
    applyHostColor(node, hostId, options.colors()); return node;
  }
  function statusLabel(item: Item) {
    const r = item.record;
    if (item.expired) return t("만료됨");
    switch (r.status) {
      case "pending_approval": return t(r.deciding || item.busy ? "처리 중…" : "승인 대기 중");
      case "approved": return t("승인됨 · 전송 중");
      case "denied": return t("거부됨");
      case "expired": return t("만료됨");
      case "delivered": return t("전달됨");
      default: return t("전송 실패");
    }
  }
  function decide(r: TransferApprovalRecord, decision: "approve" | "deny") {
    if (inflight.has(r.id)) return;
    inflight.add(r.id); errors.delete(r.id); render();
    void options.approvals.decide(r.host_id, r.transfer_id, decision)
      .catch(() => { errors.set(r.id, t("결정을 보내지 못했습니다. 연결을 확인한 뒤 다시 시도하세요")); })
      .finally(() => { inflight.delete(r.id); render(); });
  }
  function paint(card: HTMLElement, item: Item) {
    const r = item.record, req = r.request, resolved = item.expired || r.status !== "pending_approval";
    card.textContent = ""; card.className = "rc-apv-card" + (resolved ? " is-resolved" : "");
    card.dataset.status = item.expired ? "expired" : r.status; card.dataset.transfer = r.transfer_id;
    const head = el(doc, "div", "rc-apv-head"); const route = el(doc, "div", "rc-apv-route");
    if (req) {
      route.append(badge(req.sender_host_id, req.sender_host_label), el(doc, "span", "rc-apv-arrow", "→"));
      const targets = new Map(req.recipients.map((x) => [x.host_id, x.host_label]));
      for (const [id, label] of targets) route.append(badge(id, label));
    }
    const status = el(doc, "span", "rc-apv-status", statusLabel(item));
    head.append(route, status);
    if (resolved) head.append(iconButton(doc, "close", t("승인 카드 닫기"), () => { dismissed.add(r.id); render(); }, "rc-ibtn rc-apv-dismiss"));
    card.append(head);
    if (req) {
      const sessions = req.recipients.map((x) => x.session_label || x.session_reply_id).join(", ");
      card.append(el(doc, "p", "rc-apv-sessions", `${req.sender_label || req.sender_session_reply_id} → ${sessions}`));
      if (req.room_title) card.append(el(doc, "p", "rc-apv-room", t("채팅방: {0}").replace("{0}", req.room_title)));
      if (req.text_preview) card.append(el(doc, "p", "rc-apv-preview", req.text_preview));
      const files = el(doc, "ul", "rc-apv-files");
      for (const a of req.attachments) {
        const row = el(doc, "li", "rc-apv-file"); const src = thumbnailSource(a);
        if (src) { const img = el(doc, "img", "rc-apv-thumb"); img.src = src; img.alt = ""; row.append(img); } else row.append(icon(doc, "file"));
        const sha = button(doc, a.sha256.slice(0, 12), () => {
          const full = sha.getAttribute("aria-expanded") !== "true";
          sha.setAttribute("aria-expanded", String(full)); setText(sha, full ? a.sha256 : a.sha256.slice(0, 12));
        }, "rc-apv-sha");
        sha.title = t("SHA-256 지문: {0}").replace("{0}", a.sha256); sha.setAttribute("aria-label", sha.title); sha.setAttribute("aria-expanded", "false");
        row.append(fileInfo(doc, a), sha); files.append(row);
      }
      card.append(files);
      const expires = new Date(req.expires_at);
      card.append(el(doc, "p", "rc-apv-expiry", t("만료 시각: {0}").replace("{0}", Number.isNaN(expires.getTime()) ? req.expires_at : expires.toLocaleString())));
    }
    const outcome = el(doc, "div", "rc-apv-outcome");
    if (r.decided_by) {
      const self = options.hosts().some((h) => h.host_id === r.host_id && h.slot_id === r.decided_by);
      outcome.append(el(doc, "p", "", t("결정한 기기: {0}").replace("{0}", self ? t("이 기기") : r.decided_by)));
    }
    if (r.reason) outcome.append(el(doc, "p", "", t("사유: {0}").replace("{0}", r.reason)));
    if (r.skipped.length) outcome.append(el(doc, "p", "", t("전달되지 않음: {0}").replace("{0}", r.skipped.map((s) => `${s.host_label || s.host_id}/${s.session_reply_id}`).join(", "))));
    if (outcome.childNodes.length) card.append(outcome);
    if (pending(r)) {
      const actions = el(doc, "div", "rc-apv-actions"); const waiting = !!r.deciding || item.busy;
      const approve = button(doc, t("승인"), () => decide(r, "approve"), "rc-primary rc-apv-approve");
      const deny = button(doc, t("거부"), () => decide(r, "deny"), "rc-danger-btn rc-apv-deny");
      approve.disabled = deny.disabled = waiting; card.setAttribute("aria-busy", String(waiting));
      actions.append(approve, deny); card.append(actions);
    } else card.removeAttribute("aria-busy");
    if (item.error && pending(r)) { const alert = el(doc, "p", "rc-apv-error", item.error); alert.setAttribute("role", "alert"); card.append(alert); }
  }
  function render() {
    if (closed) return;
    const count = records.filter(pending).length;
    for (const [node, text] of banners) { node.hidden = !count; setText(text, t("파일 전송 승인 대기 {0}건").replace("{0}", String(count))); }
    if (!list || !empty) return;
    const items: Item[] = records.filter((r) => !dismissed.has(r.id))
      .map((record) => ({ record, expired: expired(record), error: errors.get(record.id) ?? "", busy: inflight.has(record.id) }))
      .sort((a, b) => Number(pending(b.record)) - Number(pending(a.record)));
    reconcileKeyedChildren(list, items, (x) => x.record.id, () => el(doc, "article", "rc-apv-card"), paint);
    empty.hidden = items.length > 0;
  }
  function open() {
    const content = el(doc, "div", "rc-apv-panel"); const items = el(doc, "div", "rc-apv-list");
    const none = el(doc, "p", "rc-modal-notice", t("승인 요청이 없습니다"));
    content.append(items, none); list = items; empty = none; render();
    options.panel(t("파일 전송 승인 요청"), content, () => { if (list === items) list = empty = undefined; }, { preserveOnSelect: true });
  }
  const refresh = () => { records = options.approvals.list(); render(); };
  const stop = options.approvals.subscribe(refresh);
  void options.approvals.ready.then(refresh, () => {});
  return {
    open, refresh,
    banner() {
      const node = el(doc, "div", "rc-apv-banner"); node.setAttribute("role", "status"); node.hidden = true;
      const text = el(doc, "span", "rc-apv-banner-text");
      node.append(icon(doc, "lock"), text, button(doc, t("검토"), open, "rc-primary rc-apv-review"));
      banners.set(node, text); render(); return node;
    },
    destroy() { closed = true; stop(); banners.clear(); list = empty = undefined; },
  };
}
