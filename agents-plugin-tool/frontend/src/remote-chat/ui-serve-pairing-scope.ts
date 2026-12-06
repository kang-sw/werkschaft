import type { AccountStatusView, PairingScopeInput } from "./adapters-account.ts";
import { el, setText } from "./ui-dom.ts";
import type { Translate } from "./ui-strings.ts";
import type { PairCreateResult } from "./types.ts";

/**
 * Contract defaults: account scope when this host is an active approver member, else host;
 * approver authority when the roster has no active device yet. The daemon re-applies them.
 */
export function pairingScopeDefaults(view: AccountStatusView | undefined, hostId: string): PairingScopeInput {
  const subjects = view?.subjects ?? [];
  const available = !!hostId && subjects.some((s) => s.kind === "host" && s.subject_id === hostId && s.status === "active" && s.approver);
  return { scope: available ? "account" : "host", approver: !subjects.some((s) => s.kind === "device" && s.status === "active") };
}

let groups = 0;
/** Serve pairing-card controls; only an account member host shows them or sends a body. */
export function createPairingScope(doc: Document, t: Translate) {
  const element = el(doc, "div", "rc-pair-scope"); element.hidden = true;
  const name = `rc-pair-scope-${++groups}`;
  function radio(value: PairingScopeInput["scope"], label: string, hint: string) {
    const input = el(doc, "input"); input.type = "radio"; input.name = name; input.value = value; input.className = "rc-pair-scope-radio";
    const wrap = el(doc, "label", "rc-acct-choice"); const text = el(doc, "span");
    text.append(el(doc, "strong", "", t(label)), el(doc, "span", "rc-acct-hint", t(hint))); wrap.append(input, text);
    input.addEventListener("change", () => { if (input.checked) { scope = value; touched = true; sync(); } });
    return { input, wrap };
  }
  const account = radio("account", "계정 기기", "이 계정의 모든 서버에 자동으로 연결됩니다.");
  const host = radio("host", "이 PC만 (게스트)", "이 PC에만 연결됩니다. 다른 사람의 기기나 다른 계정에 사용하세요.");
  const approverInput = el(doc, "input"); approverInput.type = "checkbox"; approverInput.className = "rc-pair-approver";
  const approverLabel = el(doc, "label", "rc-acct-grant-label");
  approverLabel.append(approverInput, el(doc, "span", "", t("승인 권한 부여 (새 서버·기기 관리 및 승인)")));
  approverInput.addEventListener("change", () => { approver = approverInput.checked; touched = true; });
  const effective = el(doc, "p", "rc-acct-hint rc-pair-effective"); effective.setAttribute("role", "status"); effective.hidden = true;
  const error = el(doc, "p", "rc-acct-inline-error rc-pair-error"); error.setAttribute("role", "alert");
  element.append(el(doc, "p", "rc-acct-label", t("페어링 범위")), account.wrap, host.wrap, approverLabel, effective, error);

  let member = false; let touched = false;
  let scope: PairingScopeInput["scope"] = "host"; let approver = false;
  function sync() {
    account.input.checked = scope === "account"; host.input.checked = scope === "host";
    approverInput.checked = approver; approverLabel.hidden = scope !== "account";
  }
  return {
    element,
    /** Re-derive defaults until the user picks something; a non-member hides everything. */
    update(view: AccountStatusView | undefined, hostId: string) {
      const next = view?.state === "member";
      if (next !== member) { member = next; touched = false; effective.hidden = true; setText(error, ""); }
      element.hidden = !member;
      if (!member || touched) return;
      ({ scope, approver } = pairingScopeDefaults(view, hostId)); sync();
    },
    /** Request body: explicit options on member hosts, `{}` (today's bytes) otherwise. */
    body(): PairingScopeInput | Record<string, never> { return member ? { scope, approver: scope === "account" && approver } : {}; },
    applyResult(result: PairCreateResult) {
      setText(error, "");
      const effectiveScope = result.account_pairing;
      if (!effectiveScope) { effective.hidden = true; return; }
      setText(effective, `${t("적용된 범위")}: ${effectiveScope.scope === "account" ? t("계정 기기") : t("이 PC만 (게스트)")}`
        + (effectiveScope.scope === "account" ? ` · ${effectiveScope.approver ? t("승인 권한 있음") : t("승인 권한 없음")}` : ""));
      effective.hidden = false;
    },
    showError(text: string) { setText(error, text); effective.hidden = true; },
  };
}
