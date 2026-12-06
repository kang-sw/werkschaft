import { RemoteRequestError } from "./adapters.ts";
import type { AccountStatusView, LegacyRelayDeleteResult, LocalAccountAPI, MigrationDevice } from "./adapters-account.ts";
import { button, el, field, reconcileKeyedChildren, setText } from "./ui-dom.ts";
import type { Translate } from "./ui-strings.ts";

export interface MoveSectionDeps {
  doc: Document;
  t: Translate;
  api: LocalAccountAPI;
  signal: AbortSignal;
  run: (task: () => Promise<unknown>) => void;
  /** Generic account error text (shared with the rest of the account card). */
  formatError: (cause: unknown) => string;
  /** The move started an enrollment: the account card applies the returned status. */
  onMoved: (next: AccountStatusView) => void;
  /** The old relay was deleted: the account card reloads its status and the Serve tab refreshes. */
  onDeleted: () => Promise<unknown>;
}

const MOVE_ERRORS: Record<string, string> = {
  move_not_available: "이 PC는 이전할 개별 릴레이가 없거나 이미 계정 릴레이를 사용 중입니다.",
  invalid_record: "릴레이 URL이 올바르지 않습니다. https:// 로 시작하는 계정 릴레이 주소를 입력하세요.",
};

/** "Move to account relay" offer plus the migration card shown while an old per-host relay is kept. */
export function createMoveSection(deps: MoveSectionDeps) {
  const { doc, t, api, signal, run } = deps;
  let destroyed = false; let busy = false; let deleteBusy = false;
  let devices: MigrationDevice[] = [];
  const fail = (cause: unknown) => {
    const text = cause instanceof RemoteRequestError ? MOVE_ERRORS[cause.code] : undefined;
    return text ? t(text) : deps.formatError(cause);
  };

  // --- offer (per-host relay host, not yet an account member) ---
  const offer = el(doc, "section", "rc-serve-card rc-acct-card rc-acct-move"); offer.hidden = true;
  const url = field(doc, t("계정 릴레이 URL")) as HTMLInputElement; url.type = "url"; url.autocomplete = "off";
  const label = field(doc, t("이 서버 이름 (선택)")) as HTMLInputElement; label.autocomplete = "off";
  const moveError = el(doc, "p", "rc-modal-error rc-acct-error"); moveError.setAttribute("role", "alert");
  const moveBtn = button(doc, t("계정 릴레이로 이동"), () => {
    if (moveBtn.disabled) return;
    busy = true; setText(moveError, ""); sync();
    run(async () => {
      try { deps.onMoved(await api.move(url.value.trim(), label.value.trim(), signal)); if (!destroyed) { url.value = ""; label.value = ""; } }
      catch (cause) { if (!destroyed) setText(moveError, fail(cause)); }
      finally { busy = false; if (!destroyed) sync(); }
    });
  }, "rc-primary");
  url.addEventListener("input", () => sync());
  offer.append(el(doc, "h3", "", t("계정 릴레이로 이동")),
    el(doc, "p", "rc-acct-hint", t("이 PC는 지금 서버 전용 릴레이를 쓰고 있습니다. 계정 릴레이로 이동하면 페어링된 휴대폰이 자동으로 옮겨지고, 오래된 앱은 기존 릴레이를 삭제할 때까지 그대로 동작합니다. 먼저 이미 승인된 서버에서 이 PC의 참여를 승인해야 합니다.")),
    url, label, moveBtn, moveError);

  // --- migration card (status.migration present) ---
  const card = el(doc, "section", "rc-serve-card rc-acct-card rc-acct-migration"); card.hidden = true;
  const legacyLine = el(doc, "p", "rc-acct-kv");
  const unmovedLabel = el(doc, "div", "rc-acct-label", t("아직 이동하지 않은 기기"));
  const unmovedList = el(doc, "div", "rc-acct-roster rc-acct-unmoved");
  const unmovedNote = el(doc, "p", "rc-acct-hint");
  const deleteError = el(doc, "p", "rc-modal-error rc-acct-error"); deleteError.setAttribute("role", "alert");
  const confirmPanel = el(doc, "div", "rc-acct-confirm"); confirmPanel.hidden = true;
  const confirmList = el(doc, "div", "rc-acct-roster rc-acct-unmoved-confirm");
  const confirmBtn = button(doc, t("기존 릴레이 삭제 확인"), () => {
    if (confirmBtn.disabled) return;
    deleteBusy = true; setText(deleteError, ""); sync();
    run(async () => {
      let result: LegacyRelayDeleteResult;
      try { result = await api.deleteLegacyRelay(signal); }
      catch (cause) { if (!destroyed) { setText(deleteError, fail(cause)); deleteBusy = false; sync(); } return; }
      deleteBusy = false; if (destroyed) return;
      confirmPanel.hidden = true; showRemoved(result.removed_devices ?? []);
      try { await deps.onDeleted(); } catch { /* the next poll refreshes */ }
    });
  }, "rc-danger-btn");
  const cancelBtn = button(doc, t("취소"), () => { confirmPanel.hidden = true; setText(deleteError, ""); });
  confirmPanel.append(el(doc, "p", "rc-acct-hint", t("기존 릴레이를 삭제하면 아래 기기는 연결이 끊기며 다시 페어링해야 합니다. 되돌릴 수 없습니다.")), confirmList, confirmBtn, cancelBtn);
  const deleteBtn = button(doc, t("기존 릴레이 삭제"), () => { confirmPanel.hidden = false; setText(deleteError, ""); sync(); }, "rc-danger-btn");
  const removed = el(doc, "div", "rc-acct-outcome"); removed.hidden = true;
  const removedList = el(doc, "div", "rc-acct-roster");
  removed.append(el(doc, "p", "rc-acct-hint", t("기존 릴레이를 삭제했습니다. 아래 기기는 다시 페어링해야 합니다.")), removedList);
  card.append(el(doc, "h3", "", t("릴레이 이동 진행 중")), legacyLine,
    el(doc, "p", "rc-acct-hint", t("아직 이동하지 않은 기기는 기존 릴레이로 계속 동작합니다. 기존 릴레이는 직접 삭제할 때까지 유지됩니다.")),
    unmovedLabel, unmovedList, unmovedNote, deleteBtn, confirmPanel, deleteError, removed);

  const deviceRow = () => el(doc, "div", "rc-acct-subject");
  const nameOf = (d: MigrationDevice) => d.label || d.device_id;
  function fill(list: HTMLElement, items: MigrationDevice[]) {
    reconcileKeyedChildren(list, items, (d) => d.device_id, deviceRow, (node, d) => setText(node, nameOf(d)));
  }
  function showRemoved(items: MigrationDevice[]) {
    fill(removedList, items); removed.hidden = false;
  }
  function sync() {
    moveBtn.disabled = busy || url.value.trim() === "";
    confirmBtn.disabled = deleteBusy; deleteBtn.disabled = deleteBusy;
  }
  sync();

  return {
    offer, card,
    /** `perHost`: this host is on a per-host relay (not local-only). */
    update(view: AccountStatusView | undefined, perHost: boolean) {
      const state = view?.state ?? "none";
      offer.hidden = !(perHost && (state === "none" || state === "unclaimed") && !view?.migration);
      const m = view?.migration;
      card.hidden = !m && removed.hidden;
      if (!m) { confirmPanel.hidden = true; unmovedLabel.hidden = true; unmovedList.hidden = true; unmovedNote.hidden = true; deleteBtn.hidden = true; legacyLine.hidden = true; return; }
      removed.hidden = true; devices = m.unmoved ?? [];
      legacyLine.hidden = false; setText(legacyLine, `${t("기존 릴레이")}: ${m.legacy_relay_url}`);
      deleteBtn.hidden = false;
      unmovedLabel.hidden = !devices.length; unmovedList.hidden = !devices.length; unmovedNote.hidden = false;
      setText(unmovedNote, devices.length ? t("이 기기들은 이동할 때까지 기존 릴레이로 계속 연결됩니다.") : t("모든 기기가 이동했습니다. 기존 릴레이를 삭제해도 다시 페어링할 기기가 없습니다."));
      fill(unmovedList, devices); fill(confirmList, devices);
    },
    destroy() { destroyed = true; },
  };
}
