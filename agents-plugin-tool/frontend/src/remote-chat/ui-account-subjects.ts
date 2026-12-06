import type { AccountSubject } from "./adapters-account.ts";
import { button, el, field, reconcileKeyedChildren, setText } from "./ui-dom.ts";
import { formatRemoteError } from "./ui-strings.ts";
import type { Translate } from "./ui-strings.ts";

/** Shared by the PWA approver panel (device-signed) and the drawer (dashboard routes). */
export type RevokeMode = "retire" | "compromised";
export interface SubjectActions {
  /** The key's last known-good log seq, or undefined when the client cannot compute it. */
  defaultSince(key: string): Promise<number | undefined>;
  preview(key: string, mode: RevokeMode, since: number): Promise<AccountSubject[]>;
  revoke(key: string, mode: RevokeMode, since: number): Promise<void>;
  recertify(key: string): Promise<void>;
}

const KNOWN: Record<string, string> = {
  sas_mismatch: "입력한 6자리가 새 서버에 표시된 코드와 일치하지 않아 승인하지 않았습니다. 새 서버 화면을 다시 확인하세요.",
  enrollment_expired: "이 참여 요청은 만료되었습니다. 새 서버에서 다시 요청하세요.",
  unknown_enrollment: "이 참여 요청을 더 이상 찾을 수 없습니다. 만료되었거나 이미 처리되었습니다.",
  not_approver: "승인 권한이 없습니다. 승인 권한이 있는 서버나 기기에서 진행하세요.",
  issuer_invalid: "승인 권한이 없습니다. 승인 권한이 있는 서버나 기기에서 진행하세요.",
  subject_active: "이 항목은 이미 활성 상태라 재인증할 필요가 없습니다.",
  revoked_subject: "해제된 키는 다시 인증할 수 없습니다. 해당 서버나 기기를 새로 추가하세요.",
  unknown_subject: "명부에 없는 항목입니다. 동기화한 뒤 다시 시도하세요.",
  unknown_account: "이 계정 정보를 찾을 수 없습니다.",
  head_mismatch: "그 사이 명부가 변경되었습니다. 동기화한 뒤 다시 시도하세요.",
  invalid_record: "요청 내용이 올바르지 않습니다. 기준 로그 시점(seq)을 확인하세요.",
  account_pairing_unavailable: "이 PC는 승인 권한이 있는 계정 구성원이 아니어서 계정 기기로 페어링할 수 없습니다. '이 PC만 (게스트)'를 선택하세요.",
};

/** Map account error codes (AccountServiceError or RemoteRequestError) to localized text. */
export function formatApproverError(cause: unknown, t: Translate, fallback: (cause: unknown, t: Translate) => string = formatRemoteError): string {
  const code = (cause as { code?: unknown } | null)?.code;
  const text = typeof code === "string" ? KNOWN[code] : undefined;
  if (text) return t(text);
  if (cause instanceof Error && cause.name === "AccountServiceError" && typeof code === "string") return `${t("요청에 실패했습니다")} (${code})`;
  return fallback(cause, t);
}
export function subjectName(s: Pick<AccountSubject, "label" | "subject_id">): string {
  return s.label || (s.subject_id.length > 13 ? `${s.subject_id.slice(0, 8)}…${s.subject_id.slice(-4)}` : s.subject_id);
}
export function subjectChips(doc: Document, t: Translate, node: HTMLElement, s: AccountSubject): void {
  node.append(el(doc, "strong", "", subjectName(s)), el(doc, "span", "rc-acct-chip kind", s.kind === "host" ? t("서버") : t("기기")));
  if (s.approver) node.append(el(doc, "span", "rc-acct-chip approver", t("승인자")));
  node.append(el(doc, "span", "rc-acct-chip " + (s.status === "active" ? "ok" : s.status === "revoked" ? "fail" : "warn"),
    s.status === "active" ? t("활성") : s.status === "revoked" ? t("해제됨") : t("비활성")));
}

export interface SubjectListDeps {
  doc: Document;
  t: Translate;
  run: (task: () => Promise<unknown>) => void;
  actions: SubjectActions;
  formatError: (cause: unknown) => string;
  /** Called after a successful revoke or re-certify so the caller reloads its status. */
  onChanged?: () => Promise<unknown>;
}
type Row = AccountSubject & { manage: boolean };
const DEFAULT_HINT = "기본값은 이 키가 마지막으로 정상 사용된 로그 시점입니다. 그보다 이전부터 도난이 의심되면 더 이른 값으로 바꾸세요.";
const MANUAL_HINT = "여기서는 기본 시점을 계산할 수 없습니다. 이 키를 마지막으로 신뢰할 수 있었던 로그 시점(seq)을 입력하세요.";
let radioGroup = 0;

/** Subject list; revoke and re-certify controls exist only while `manage` is true. */
export function createSubjectList(deps: SubjectListDeps) {
  const { doc, t, run, actions } = deps;
  const element = el(doc, "div", "rc-acct-subjects");
  const list = el(doc, "div", "rc-acct-roster");
  let manage = false; let subjects: AccountSubject[] = []; let destroyed = false;

  // --- revoke panel ---
  const panel = el(doc, "div", "rc-acct-panel rc-acct-revoke"); panel.hidden = true;
  const title = el(doc, "strong", "rc-acct-revoke-title");
  const group = `rc-acct-mode-${++radioGroup}`;
  function choice(mode: RevokeMode, label: string, hint: string) {
    const input = el(doc, "input"); input.type = "radio"; input.name = group; input.value = mode; input.className = "rc-acct-mode";
    const wrap = el(doc, "label", "rc-acct-choice"); const text = el(doc, "span"); text.append(el(doc, "strong", "", t(label)), el(doc, "span", "rc-acct-hint", t(hint)));
    wrap.append(input, text); input.addEventListener("change", () => { if (input.checked) setMode(mode); });
    return { input, wrap };
  }
  const retire = choice("retire", "더 이상 사용하지 않음 (Retire)", "이 키만 해제합니다. 이 키가 이미 승인한 서버와 기기는 그대로 유지됩니다.");
  const compromised = choice("compromised", "분실·유출 — 아래 시점 이후 무효", "이 키가 기준 시점 이후에 승인한 서버와 기기는 모두 비활성화됩니다.");
  const sinceWrap = el(doc, "div", "rc-acct-since");
  const since = field(doc, t("기준 로그 시점 (seq)")) as HTMLInputElement; since.type = "number"; since.inputMode = "numeric"; since.min = "0"; since.className += " rc-acct-since-input";
  const sinceHint = el(doc, "p", "rc-acct-hint", t(DEFAULT_HINT));
  const previewBtn = button(doc, t("영향 미리보기"), () => refreshPreview());
  sinceWrap.append(since, previewBtn, sinceHint);
  const previewBox = el(doc, "div", "rc-acct-affected"); previewBox.setAttribute("role", "status");
  const previewLabel = el(doc, "p", "rc-acct-label", t("이 해제로 비활성화되는 항목"));
  const previewList = el(doc, "div", "rc-acct-roster rc-acct-affected-list");
  const previewNote = el(doc, "p", "rc-acct-hint");
  previewBox.append(previewLabel, previewList, previewNote);
  const panelError = el(doc, "p", "rc-acct-inline-error"); panelError.setAttribute("role", "alert");
  const confirm = button(doc, t("해제 확인"), () => submit(), "rc-danger-btn");
  const cancel = button(doc, t("취소"), () => close());
  const panelActions = el(doc, "div", "rc-serve-actions"); panelActions.append(confirm, cancel);
  panel.append(title, retire.wrap, compromised.wrap, sinceWrap, previewBox, panelError, panelActions);

  // --- re-certify follow-up ---
  const follow = el(doc, "div", "rc-acct-panel rc-acct-recertify"); follow.hidden = true;
  const followList = el(doc, "div", "rc-acct-roster");
  follow.append(el(doc, "p", "rc-acct-label", t("재인증이 필요한 항목")),
    el(doc, "p", "rc-acct-hint", t("해제로 비활성화된 항목입니다. 정상 항목이면 재인증해 다시 활성화하세요.")), followList,
    button(doc, t("닫기"), () => { follow.hidden = true; clear(followList); }));
  const listError = el(doc, "p", "rc-acct-inline-error"); listError.setAttribute("role", "alert");
  element.append(list, listError, panel, follow);

  let target: AccountSubject | undefined; let mode: RevokeMode = "retire";
  let previewed = ""; let affected: AccountSubject[] = []; let token = 0; let busy = false;
  const sinceValue = () => (mode === "retire" ? 0 : /^\d{1,15}$/.test(since.value.trim()) ? Number(since.value.trim()) : -1);
  const paramKey = () => `${mode}:${sinceValue()}`;
  function clear(node: HTMLElement) { while (node.firstChild) node.removeChild(node.firstChild); }
  function sync() {
    sinceWrap.hidden = mode !== "compromised";
    retire.input.checked = mode === "retire"; compromised.input.checked = mode === "compromised";
    previewBtn.disabled = busy || sinceValue() < 0;
    confirm.disabled = busy || !target || sinceValue() < 0 || previewed !== paramKey();
  }
  function showPreview(items: AccountSubject[] | undefined) {
    clear(previewList);
    for (const s of items ?? []) { const row = el(doc, "div", "rc-acct-subject"); subjectChips(doc, t, row, s); previewList.append(row); }
    setText(previewNote, items === undefined ? t("미리보기를 실행하면 영향받는 항목이 표시됩니다.") : items.length ? "" : t("비활성화되는 활성 항목이 없습니다."));
  }
  function invalidate() { token++; previewed = ""; affected = []; showPreview(undefined); sync(); }
  function setMode(next: RevokeMode) {
    mode = next; invalidate();
    if (sinceValue() >= 0) refreshPreview();
  }
  function refreshPreview() {
    const key = target?.ed25519_pub; const value = sinceValue();
    if (!key || value < 0) return;
    const mine = ++token, params = paramKey(); setText(panelError, "");
    run(async () => {
      try {
        const items = await actions.preview(key, mode, value);
        if (destroyed || mine !== token) return;
        affected = items; previewed = params; showPreview(items);
      } catch (cause) { if (!destroyed && mine === token) setText(panelError, deps.formatError(cause)); }
      finally { if (!destroyed && mine === token) sync(); }
    });
  }
  function open(subject: AccountSubject) {
    target = subject; mode = "retire"; since.value = ""; setText(panelError, "");
    setText(title, `${t("해제할 항목")}: ${subjectName(subject)}`); panel.hidden = false; invalidate();
    run(async () => {
      let value: number | undefined;
      try { value = await actions.defaultSince(subject.ed25519_pub); } catch { value = undefined; }
      if (destroyed || target !== subject) return;
      setText(sinceHint, t(value === undefined ? MANUAL_HINT : DEFAULT_HINT));
      // Never overwrite a value the user already typed.
      if (since.value !== "" || value === undefined) return;
      since.value = String(value);
      if (mode === "compromised") { invalidate(); refreshPreview(); } else sync();
    });
    refreshPreview();
  }
  function close() { token++; target = undefined; panel.hidden = true; previewed = ""; affected = []; setText(panelError, ""); sync(); }
  function submit() {
    const subject = target; const value = sinceValue();
    if (!subject || confirm.disabled || previewed !== paramKey()) return;
    const chosen = mode; const toRecertify = affected.filter((s) => s.ed25519_pub !== subject.ed25519_pub);
    busy = true; sync();
    run(async () => {
      try {
        await actions.revoke(subject.ed25519_pub, chosen, value);
        if (destroyed) return;
        close(); showFollowUp(toRecertify);
        await deps.onChanged?.();
      } catch (cause) { if (!destroyed) setText(panelError, deps.formatError(cause)); }
      finally { busy = false; if (!destroyed) sync(); }
    });
  }
  function showFollowUp(items: AccountSubject[]) {
    clear(followList); follow.hidden = !items.length;
    for (const s of items) {
      const row = el(doc, "div", "rc-acct-subject rc-acct-recertify-row"); subjectChips(doc, t, row, s);
      const rowError = el(doc, "span", "rc-acct-inline-error"); rowError.setAttribute("role", "alert");
      const done = el(doc, "span", "rc-acct-chip ok", t("재인증됨")); done.hidden = true;
      const btn = button(doc, t("재인증"), () => {
        if (btn.disabled) return; btn.disabled = true; setText(rowError, "");
        run(async () => {
          try { await actions.recertify(s.ed25519_pub); if (destroyed) return; btn.hidden = true; done.hidden = false; await deps.onChanged?.(); }
          catch (cause) { if (!destroyed) { setText(rowError, deps.formatError(cause)); btn.disabled = false; } }
        });
      }, "rc-primary rc-acct-recertify-btn");
      row.append(btn, done, rowError); followList.append(row);
    }
  }
  since.addEventListener("input", invalidate);
  since.addEventListener("keydown", (event) => { if ((event as KeyboardEvent).key === "Enter") refreshPreview(); });

  function renderRow(node: HTMLElement, s: Row) {
    clear(node); subjectChips(doc, t, node, s);
    if (!s.manage) return;
    // Revoked keys stay revoked; there is nothing left to act on.
    if (s.status !== "revoked") node.append(button(doc, t("해제"), () => { const live = subjects.find((x) => x.ed25519_pub === s.ed25519_pub); if (live) open(live); }, "rc-chip-btn rc-acct-revoke-btn"));
    if (s.status === "inactive") {
      const btn = button(doc, t("재인증"), () => {
        if (btn.disabled) return; btn.disabled = true; setText(listError, "");
        run(async () => {
          try { await actions.recertify(s.ed25519_pub); await deps.onChanged?.(); }
          catch (cause) { if (!destroyed) setText(listError, deps.formatError(cause)); }
          finally { btn.disabled = false; }
        });
      }, "rc-chip-btn rc-acct-recertify-btn");
      node.append(btn);
    }
  }
  sync();
  return {
    element,
    /** `ownKey` hides actions on the caller's own subject: leaving is the account section's job. */
    update(next: AccountSubject[], canManage: boolean, ownKey = "") {
      subjects = next; manage = canManage;
      reconcileKeyedChildren(list, next.map((s): Row => ({ ...s, manage: canManage && s.ed25519_pub !== ownKey })), (s) => s.ed25519_pub, () => el(doc, "div", "rc-acct-subject"), renderRow);
      if (!manage) { close(); follow.hidden = true; clear(followList); }
      else if (target && !next.some((s) => s.ed25519_pub === target!.ed25519_pub && s.status !== "revoked")) close();
    },
    canManage: () => manage,
    destroy() { destroyed = true; },
  };
}
