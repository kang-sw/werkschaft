import { RemoteRequestError } from "./adapters.ts";
import { button, el, reconcileKeyedChildren, setText } from "./ui-dom.ts";
import type { OverlayHistory } from "./ui-overlay-history.ts";
import { formatRemoteError } from "./ui-strings.ts";
import type { Translate } from "./ui-strings.ts";
import type { MountOptions, ServeStatusView } from "./types.ts";

/** Worker deletion keeps its cancellation, focus and overlay lifetime in one place. */
export function createServeDelete(root: HTMLElement, t: Translate, options: {
  api: NonNullable<MountOptions["localAdapter"]>["api"] | undefined;
  run(task: () => Promise<unknown>): void;
  workerName(): string; isDestroyed(): boolean; busy(): boolean; setBusy(value: boolean): void;
  invalidateHost?(): void; onSuccess(status: ServeStatusView): void; refresh(): Promise<void>;
}, history?: OverlayHistory) {
  const doc = root.ownerDocument; const { api, run } = options;
  let destroyed = false;
  let closeTeardownModal: ((navigate?: boolean) => void) | undefined;
  function open() {
    if (!api || destroyed || options.isDestroyed()) return;
    closeTeardownModal?.();
    const previous = (doc as { activeElement?: unknown }).activeElement;
    const modalController = new AbortController();
    const modalSignal = modalController.signal;
    const backdrop = el(doc, "div", "rc-modal-backdrop");
    const modalCard = el(doc, "section", "rc-modal-card");
    modalCard.setAttribute("role", "dialog"); modalCard.setAttribute("aria-modal", "true");
    modalCard.setAttribute("aria-label", t("Cloudflare Worker 삭제")); modalCard.tabIndex = -1;
    const heading = el(doc, "div", "rc-modal-head");
    let release: ((navigate?: boolean) => void) | undefined;
    const closeModal = (navigate = true) => {
      if (modalSignal.aborted) return;
      modalController.abort();
      release?.(navigate);
      backdrop.remove();
      if (closeTeardownModal === closeModal) closeTeardownModal = undefined;
      if (previous && typeof (previous as { focus?: unknown }).focus === "function" && (previous as { isConnected?: boolean }).isConnected) {
        (previous as HTMLElement).focus();
      }
    };
    closeTeardownModal = closeModal;
    release = history?.register(() => closeModal());
    const closeBtn = button(doc, t("닫기"), closeModal);
    heading.append(el(doc, "h3", "rc-modal-title", t("Cloudflare Worker 삭제")), closeBtn);
    const modalError = el(doc, "p", "rc-modal-error"); modalError.setAttribute("role", "alert");
    const workerName = options.workerName();
    const notice = el(doc, "p", "rc-modal-notice",
      t("이 Cloudflare Worker가 삭제되고 페어링된 모바일 기기 연결이 모두 해제됩니다. 이 PC의 에이전트 세션 기록은 그대로 유지됩니다."));
    const modalAccounts = el(doc, "div", "rc-stack");
    const actionsRow = el(doc, "div", "rc-modal-actions");
    const cancelBtn = button(doc, t("취소"), closeModal, "rc-chip-btn");
    const confirmBtn = button(doc, t("Worker 삭제 확인"), () => { run(() => runTeardown("")); }, "rc-danger-btn");
    actionsRow.append(cancelBtn, confirmBtn);
    modalCard.append(heading, modalError);
    if (workerName) modalCard.append(el(doc, "code", "rc-serve-worker-pill", workerName));
    modalCard.append(notice, modalAccounts, actionsRow);
    backdrop.append(modalCard);
    root.append(backdrop);
    backdrop.addEventListener("click", (event) => { if (event.target === backdrop) closeModal(); }, { signal: modalSignal });
    const onKeyDown = (event: Event) => {
      const keyEvent = event as KeyboardEvent;
      if (keyEvent.key === "Escape") { event.stopPropagation(); closeModal(); return; }
      if (keyEvent.key === "Tab" && typeof modalCard.querySelectorAll === "function") {
        const nodes = [...modalCard.querySelectorAll<HTMLElement>("button:not(:disabled),input:not(:disabled),textarea:not(:disabled),a[href]")].filter((n) => !n.hidden);
        const first = nodes[0]; const last = nodes.at(-1);
        if (!first) { event.preventDefault(); modalCard.focus?.(); }
        else if (keyEvent.shiftKey && (doc.activeElement === first || doc.activeElement === modalCard)) { event.preventDefault(); last?.focus?.(); }
        else if (!keyEvent.shiftKey && doc.activeElement === last) { event.preventDefault(); first.focus?.(); }
      }
    };
    modalCard.addEventListener("keydown", onKeyDown, { signal: modalSignal });
    doc.addEventListener("keydown", (event) => { if ((event as KeyboardEvent).key === "Escape") closeModal(); }, { signal: modalSignal });
    modalCard.focus?.();
    async function runTeardown(accountId: string) {
      if (!api || options.busy() || options.isDestroyed() || modalSignal.aborted) return;
      options.setBusy(true);
      confirmBtn.disabled = true; cancelBtn.disabled = true;
      setText(modalError, "");
      reconcileKeyedChildren(modalAccounts, [] as { id: string; name: string }[], (a) => a.id, () => el(doc, "button"), () => {});
      let succeeded = false;
      try {
        const status = await api.teardownCFWorker(accountId || undefined, modalSignal);
        options.invalidateHost?.();
        if (options.isDestroyed() || modalSignal.aborted) return;
        succeeded = true;
        closeModal();
        options.onSuccess(status);
      } catch (cause) {
        if (options.isDestroyed() || modalSignal.aborted) return;
        setText(modalError, formatRemoteError(cause, t));
        if (cause instanceof RemoteRequestError && cause.code === "multiple_accounts_select" && cause.accounts?.length) {
          reconcileKeyedChildren(modalAccounts, cause.accounts, (a) => a.id, (account) =>
            button(doc, account.name || account.id, () => { run(() => runTeardown(account.id)); }, "rc-chip-btn"),
          (btn, account) => setText(btn, account.name || account.id));
        }
      } finally {
        options.setBusy(false);
        confirmBtn.disabled = false; cancelBtn.disabled = false;
      }
      if (succeeded && !options.isDestroyed()) await options.refresh();
    }
  }
  return { open, close() { closeTeardownModal?.(); }, destroy() { destroyed = true; closeTeardownModal?.(false); } };
}
