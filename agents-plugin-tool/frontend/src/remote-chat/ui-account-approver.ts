import type { AccountService, AccountStatus, PendingEnrollment } from "./account-service.ts";
import type { Subject } from "./account-roster.ts";
import type { AccountSubject } from "./adapters-account.ts";
import { createSubjectList, formatApproverError } from "./ui-account-subjects.ts";
import { createMeshPauseControl, formatMeshError } from "./ui-mesh-controls.ts";
import { button, el, field, reconcileKeyedChildren, setText } from "./ui-dom.ts";
import { countdownText, shortAccountID } from "./ui-serve-account.ts";
import type { Translate } from "./ui-strings.ts";

export type ApproverAccounts = Pick<AccountService, "accountIds" | "status" | "pendingEnrollments" | "approve" | "previewAffected" | "revoke" | "recertify" | "sync" | "lastAppendedSeq"
  | "canPauseMesh" | "canResumeMesh" | "meshPauseState" | "pauseMesh" | "resumeMesh">;
export interface AccountApproverDeps {
  doc: Document;
  t: Translate;
  accounts: ApproverAccounts;
  run: (task: () => Promise<unknown>) => void;
  /** Reports how many accounts are pinned, so callers can hide an empty entry point. */
  onAccounts?: (count: number) => void;
  now?: () => number;
}

export function subjectView(s: Subject): AccountSubject {
  return { subject_id: s.subject_id, ed25519_pub: s.ed25519_pub, label: s.label, kind: s.kind, approver: s.approver,
    status: s.revoked ? "revoked" : s.active ? "active" : "inactive" };
}
/** The PWA's own subject must be an active, unrevoked approver in its verified roster. */
export function ownIsApprover(status: Pick<AccountStatus, "own">): boolean {
  return !!status.own?.active && status.own.approver && !status.own.revoked;
}
function relayHost(raw: string): string { try { return new URL(raw).host; } catch { return raw; } }

/** PWA approver panel: one section per pinned account, signed with this device's key. */
export function createAccountApprover(deps: AccountApproverDeps) {
  const { doc, t, accounts, run } = deps;
  const now = deps.now ?? (() => Date.now());
  const element = el(doc, "div", "rc-acct rc-acct-approver");
  const empty = el(doc, "p", "rc-acct-hint", t("이 기기에 연결된 계정이 없습니다.")); empty.hidden = true;
  const list = el(doc, "div", "rc-acct-approver-list");
  const error = el(doc, "p", "rc-acct-inline-error"); error.setAttribute("role", "alert");
  element.append(empty, error, list);
  let destroyed = false; let ids: string[] = [];
  let tick: ReturnType<typeof globalThis.setTimeout> | undefined;
  const panels = new Map<string, ReturnType<typeof createPanel>>();
  const format = (cause: unknown) => formatApproverError(cause, t);

  function createPanel(id: string) {
    const section = el(doc, "section", "rc-acct-account");
    const head = el(doc, "div", "rc-acct-account-head");
    const name = el(doc, "strong", "", `${t("계정")}: ${shortAccountID(id)}`);
    const relay = el(doc, "span", "rc-serve-meta rc-acct-mono");
    const role = el(doc, "span", "rc-acct-chip");
    head.append(name, role, relay);
    const readOnly = el(doc, "p", "rc-acct-hint", t("이 기기에는 승인 권한이 없어 목록만 볼 수 있습니다.")); readOnly.hidden = true;
    const note = el(doc, "p", "rc-acct-note"); note.setAttribute("role", "status"); note.hidden = true;
    const panelError = el(doc, "p", "rc-acct-inline-error"); panelError.setAttribute("role", "alert");
    const approvals = el(doc, "div", "rc-acct-box rc-acct-approvals"); approvals.hidden = true;
    const cards = el(doc, "div", "rc-acct-enrollments");
    const noPending = el(doc, "p", "rc-acct-hint rc-acct-empty", t("대기 중인 승인 요청이 없습니다"));
    approvals.append(el(doc, "p", "rc-acct-label", t("승인 대기 중인 서버")),
      el(doc, "p", "rc-acct-hint", t("새 서버가 화면에 표시한 6자리 코드를 직접 입력해 일치할 때만 승인하세요. 코드가 다르면 승인하지 마세요.")), cards, noPending);
    const subjects = createSubjectList({ doc, t, run, formatError: format, onChanged: () => refresh(),
      actions: {
        defaultSince: (key) => accounts.lastAppendedSeq(id, key),
        preview: async (key, mode, since) => (await accounts.previewAffected(id, key, mode, since)).map(subjectView),
        revoke: (key, mode, since) => accounts.revoke(id, key, mode, since),
        recertify: (key) => accounts.recertify(id, key),
      } });
    const syncBtn = button(doc, t("동기화"), () => {
      if (syncBtn.disabled) return; syncBtn.disabled = true; setText(panelError, "");
      run(async () => { try { await accounts.sync(id); await refresh(); } catch (cause) { if (!destroyed) setText(panelError, format(cause)); } finally { syncBtn.disabled = false; } });
    });
    const actions = el(doc, "div", "rc-serve-actions"); actions.append(syncBtn);
    const meshControl = createMeshPauseControl({ doc, t, run, formatError: (cause) => formatMeshError(cause, t, formatApproverError),
      load: async () => {
        const [canPause, canResume, record] = await Promise.all([accounts.canPauseMesh(id), accounts.canResumeMesh(id), accounts.meshPauseState(id)]);
        return { paused: record?.record.paused === true, canPause, canResume };
      },
      pause: () => accounts.pauseMesh(id), resume: () => accounts.resumeMesh(id) });
    section.append(head, readOnly, note, panelError, meshControl.element, approvals, el(doc, "p", "rc-acct-label", t("서버와 기기")), subjects.element, actions);

    let pending: PendingEnrollment[] = []; let approver = false;
    const expiries = new Map<string, { node: HTMLElement; iso: string }>();
    const views = new WeakMap<HTMLElement, { label: HTMLElement; host: HTMLElement; expiry: HTMLElement }>();
    function card(e: PendingEnrollment): HTMLElement {
      const node = el(doc, "div", "rc-acct-enrollment");
      const label = el(doc, "strong"); const host = el(doc, "span", "rc-serve-meta rc-acct-mono"); const expiry = el(doc, "span", "rc-serve-meta rc-acct-expiry");
      const typed = field(doc, t("새 서버에 표시된 6자리")) as HTMLInputElement; typed.inputMode = "numeric"; typed.maxLength = 7; typed.autocomplete = "off"; typed.className += " rc-acct-sas-input";
      const grant = el(doc, "input"); grant.type = "checkbox"; grant.checked = true; grant.className = "rc-acct-grant";
      const grantLabel = el(doc, "label", "rc-acct-grant-label"); grantLabel.append(grant, el(doc, "span", "", t("승인 권한도 부여")));
      const rowError = el(doc, "p", "rc-acct-inline-error"); rowError.setAttribute("role", "alert");
      const digits = () => typed.value.replace(/\s+/g, "");
      const approve = button(doc, t("승인"), () => {
        const code = digits();
        if (approve.disabled || !/^\d{6}$/.test(code)) return;
        // The SAS is never shown here: the user reads it from the new server, and a mismatch never reaches the relay.
        if (code !== e.sas) { setText(rowError, format({ code: "sas_mismatch" })); return; }
        approve.disabled = true; setText(rowError, "");
        run(async () => {
          try { await accounts.approve(id, e.enrollment_id, code, grant.checked); if (destroyed) return; say(t("승인했습니다")); await refresh(); }
          catch (cause) { if (!destroyed) setText(rowError, format(cause)); }
          finally { approve.disabled = !/^\d{6}$/.test(digits()); }
        });
      }, "rc-primary");
      approve.disabled = true;
      typed.addEventListener("input", () => { approve.disabled = !/^\d{6}$/.test(digits()); setText(rowError, ""); });
      node.append(label, host, expiry, typed, grantLabel, approve, rowError);
      views.set(node, { label, host, expiry }); return node;
    }
    function say(text: string) { setText(note, text); note.hidden = !text; }
    function updateExpiry() {
      for (const r of expiries.values()) { const left = countdownText(r.iso, now()); setText(r.node, left ? (left === "00:00" ? t("만료됨") : `${t("만료까지")} ${left}`) : ""); }
    }
    function render(status: AccountStatus) {
      setText(relay, relayHost(status.relay_url));
      setText(role, approver ? t("승인 권한 있음") : t("읽기 전용")); role.className = "rc-acct-chip " + (approver ? "approver" : "kind");
      readOnly.hidden = approver; approvals.hidden = !approver;
      // Non-approvers get no enrollment cards at all, not merely hidden ones.
      reconcileKeyedChildren(cards, approver ? pending : [], (e) => e.enrollment_id, card, (node, e) => {
        const v = views.get(node)!; setText(v.label, e.enrollment.host_label || e.enrollment.host_id); setText(v.host, e.enrollment.host_id);
        expiries.set(e.enrollment_id, { node: v.expiry, iso: e.expires_at });
      });
      for (const key of [...expiries.keys()]) if (!approver || !pending.some((e) => e.enrollment_id === key)) expiries.delete(key);
      noPending.hidden = !approver || pending.length > 0;
      subjects.update(status.subjects.map(subjectView), approver, status.own?.ed25519_pub ?? "");
      updateExpiry(); schedule();
    }
    async function refresh(): Promise<void> {
      const status = await accounts.status(id);
      if (destroyed) return;
      approver = ownIsApprover(status); pending = [];
      if (approver) {
        try { pending = await accounts.pendingEnrollments(id); } catch (cause) { if (!destroyed) setText(panelError, format(cause)); }
      }
      if (!destroyed) render(status);
      await meshControl.refresh();
    }
    return { section, refresh, updateExpiry, ticking: () => expiries.size > 0, destroy: () => { subjects.destroy(); meshControl.destroy(); } };
  }

  function schedule() {
    if (destroyed) { if (tick !== undefined) globalThis.clearTimeout(tick); tick = undefined; return; }
    if (tick === undefined && [...panels.values()].some((p) => p.ticking())) {
      tick = globalThis.setTimeout(() => { tick = undefined; for (const p of panels.values()) p.updateExpiry(); schedule(); }, 1000);
    }
  }
  async function refresh(): Promise<void> {
    if (destroyed) return;
    setText(error, "");
    try { ids = await accounts.accountIds(); } catch (cause) { setText(error, format(cause)); return; }
    if (destroyed) return;
    for (const [key, panel] of panels) if (!ids.includes(key)) { panel.destroy(); panel.section.remove(); panels.delete(key); }
    for (const key of ids) if (!panels.has(key)) { const panel = createPanel(key); panels.set(key, panel); list.append(panel.section); }
    empty.hidden = ids.length > 0; deps.onAccounts?.(ids.length);
    const results = await Promise.allSettled(ids.map((key) => panels.get(key)!.refresh()));
    const failed = results.find((r) => r.status === "rejected");
    if (failed?.status === "rejected" && !destroyed) setText(error, format(failed.reason));
  }
  return {
    element, refresh,
    count: () => ids.length,
    destroy() { destroyed = true; for (const p of panels.values()) p.destroy(); schedule(); },
  };
}
