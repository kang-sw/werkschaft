import type { MeshNotice } from "./mesh-notice.ts";
import { button, el, reconcileKeyedChildren, setText } from "./ui-dom.ts";
import type { Translate } from "./ui-strings.ts";

/** Wall-clock hh:mm for an ISO timestamp; an unparsable value is shown as received. */
export function clockText(iso: string): string {
  const at = new Date(iso);
  return Number.isNaN(at.getTime()) ? iso : at.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" });
}

/** Maps the mesh route and account-service codes (RemoteRequestError or AccountServiceError) to friendly text. */
export function formatMeshError(cause: unknown, t: Translate, fallback: (cause: unknown, t: Translate) => string): string {
  switch ((cause as { code?: unknown } | null)?.code) {
    case "not_member": return t("이 서버나 기기는 아직 계정 구성원이 아니어서 에이전트 메시를 제어할 수 없습니다.");
    case "not_approver": return t("승인 권한이 있는 서버나 기기에서만 재개할 수 있습니다.");
    case "stale_pause": return t("그 사이 다른 서버나 기기가 상태를 바꿨습니다. 새로고침한 뒤 다시 시도하세요.");
    case "relay_unavailable": return t("릴레이에 연결하지 못했습니다. 잠시 후 다시 시도하세요.");
    case "bridge_unavailable": return t("에이전트 메시 연결을 사용할 수 없습니다. 이 서버의 계정 연결 상태를 확인하세요.");
  }
  return fallback(cause, t);
}

export interface MeshPauseState { paused: boolean; canPause: boolean; canResume: boolean }
export interface MeshPauseControlDeps {
  doc: Document;
  t: Translate;
  run: (task: () => Promise<unknown>) => void;
  load: () => Promise<MeshPauseState>;
  pause: () => Promise<unknown>;
  resume: () => Promise<unknown>;
  formatError: (cause: unknown) => string;
}

/** PWA account-level kill switch: Pause for any member device, Resume for approvers, both behind a confirmation. */
export function createMeshPauseControl(deps: MeshPauseControlDeps) {
  const { doc, t, run } = deps;
  const element = el(doc, "div", "rc-acct-box rc-mesh-pause"); element.hidden = true;
  const head = el(doc, "div", "rc-acct-account-head");
  const state = el(doc, "span", "rc-acct-chip"); state.setAttribute("role", "status");
  head.append(el(doc, "strong", "", t("에이전트 메시")), state);
  const hint = el(doc, "p", "rc-acct-hint");
  const error = el(doc, "p", "rc-acct-inline-error"); error.setAttribute("role", "alert");
  const pauseBtn = button(doc, t("메시 일시정지"), () => ask("pause"), "rc-danger-btn");
  const resumeBtn = button(doc, t("메시 재개"), () => ask("resume"), "rc-primary");
  const actions = el(doc, "div", "rc-serve-actions"); actions.append(pauseBtn, resumeBtn);
  const confirm = el(doc, "div", "rc-acct-confirm"); confirm.hidden = true;
  const confirmText = el(doc, "p", "rc-acct-hint");
  const confirmBtn = button(doc, t("확인"), () => submit(), "rc-primary");
  const cancelBtn = button(doc, t("취소"), () => { pending = undefined; syncConfirm(); }, "rc-chip-btn");
  confirm.append(confirmText, confirmBtn, cancelBtn);
  element.append(head, hint, error, actions, confirm);
  let current: MeshPauseState | undefined; let pending: "pause" | "resume" | undefined; let busy = false; let destroyed = false;

  function ask(kind: "pause" | "resume") { setText(error, ""); pending = kind; syncConfirm(); }
  function syncConfirm() {
    confirm.hidden = !pending;
    setText(confirmText, pending === "pause" ? t("계정의 모든 서버에서 에이전트 메시 메일 전송이 중단됩니다. 계속할까요?")
      : pending === "resume" ? t("계정의 모든 서버에서 에이전트 메시가 다시 시작됩니다. 계속할까요?") : "");
    confirmBtn.disabled = cancelBtn.disabled = busy;
  }
  function render() {
    const s = current;
    element.hidden = !s || (!s.canPause && !s.canResume);
    if (!s) return;
    setText(state, s.paused ? t("일시정지됨") : t("작동 중")); state.className = "rc-acct-chip " + (s.paused ? "warn" : "ok");
    pauseBtn.hidden = s.paused || !s.canPause; resumeBtn.hidden = !s.paused || !s.canResume;
    setText(hint, s.paused ? (s.canResume ? t("일시정지 중에는 계정의 모든 서버에서 메시 메일이 전송되지 않습니다.") : t("승인 권한이 있는 서버나 기기에서만 재개할 수 있습니다.")) : "");
    hint.hidden = !hint.textContent;
    if (pending && ((pending === "pause" && pauseBtn.hidden) || (pending === "resume" && resumeBtn.hidden))) pending = undefined;
    syncConfirm();
  }
  function submit() {
    const kind = pending; if (!kind || busy) return;
    busy = true; syncConfirm();
    run(async () => {
      try {
        await (kind === "pause" ? deps.pause() : deps.resume());
        if (destroyed) return;
        pending = undefined; setText(error, ""); current = { ...(current ?? { canPause: true, canResume: kind === "resume" }), paused: kind === "pause" };
      } catch (cause) { if (!destroyed) setText(error, deps.formatError(cause)); }
      finally { busy = false; if (!destroyed) { render(); await refresh(); } }
    });
  }
  async function refresh(): Promise<void> {
    try { const next = await deps.load(); if (destroyed) return; current = next; }
    catch (cause) { if (!destroyed) { setText(error, deps.formatError(cause)); if (!current) element.hidden = true; } return; }
    render();
  }
  return { element, refresh, destroy() { destroyed = true; } };
}

export interface MeshNoticesDeps { doc: Document; t: Translate; max?: number }

/** Transient, dismissible banners for loop-breaker events; never stored, newest last, at most `max` shown. */
export function createMeshNotices(deps: MeshNoticesDeps) {
  const { doc, t } = deps; const max = deps.max ?? 3;
  const element = el(doc, "div", "rc-mesh-notices"); element.setAttribute("aria-live", "polite");
  let items: { key: string; text: string }[] = [];
  function render() {
    reconcileKeyedChildren(element, items, (n) => n.key, (n) => {
      const row = el(doc, "div", "rc-toast rc-mesh-notice"); row.setAttribute("role", "status");
      const close = button(doc, "×", () => { items = items.filter((i) => i.key !== n.key); render(); }, "rc-chip-btn");
      close.title = t("닫기"); close.setAttribute("aria-label", close.title);
      row.append(el(doc, "span"), close);
      return row;
    }, (row, n) => setText(row.firstChild!, n.text));
    element.hidden = items.length === 0;
  }
  render();
  return {
    element,
    show(notice: MeshNotice) {
      const key = `${notice.local_session}\u0000${notice.peer}`;
      const text = `${notice.local_session} ↔ ${notice.peer} · ${t("루프 차단기가 에이전트 메시를 일시정지했습니다")} (${t("해제 예정")} ${clockText(notice.until)})`;
      items = [...items.filter((i) => i.key !== key), { key, text }].slice(-max); render();
    },
    count: () => items.length,
  };
}
