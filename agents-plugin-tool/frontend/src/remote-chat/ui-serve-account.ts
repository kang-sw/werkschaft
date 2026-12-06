import { RemoteRequestError } from "./adapters.ts";
import type { AccountEnrollmentView, AccountLeaveResult, AccountStatusView, AccountSubject, LocalAccountAPI, SharedDeployView } from "./adapters-account.ts";
import { createSubjectList, formatApproverError } from "./ui-account-subjects.ts";
import { createMoveSection } from "./ui-serve-account-move.ts";
import { button, el, field, reconcileKeyedChildren, setText } from "./ui-dom.ts";
import { formatRemoteError } from "./ui-strings.ts";
import type { Translate } from "./ui-strings.ts";

export const SHARED_WORKER_NAME = "ws-remote-relay";
const STEPS = ["preflight", "oauth", "probe", "upload", "secret", "bootstrap", "enroll"];
const SHARED_ONLY_STEPS = new Set(["probe", "upload", "bootstrap", "enroll"]);
const SHARED_ERROR_CODES = new Set(["shared_probe_failed", "v2_required", "finish_setup_needed"]);

/** "123456" -> "123 456"; anything else is returned unchanged. */
export function formatSAS(raw: string): string {
  const digits = raw.replace(/\s+/g, "");
  return /^\d{6}$/.test(digits) ? `${digits.slice(0, 3)} ${digits.slice(3)}` : raw;
}
export function shortAccountID(id: string): string { return id.length > 13 ? `${id.slice(0, 8)}…${id.slice(-4)}` : id; }
/** mm:ss until `iso`, or "" when the timestamp is invalid; clamps at 00:00. */
export function countdownText(iso: string | undefined, now: number): string {
  const at = Date.parse(iso ?? "");
  if (Number.isNaN(at)) return "";
  const s = Math.max(0, Math.ceil((at - now) / 1000));
  return `${String(Math.floor(s / 60)).padStart(2, "0")}:${String(s % 60).padStart(2, "0")}`;
}
function safeHTTPS(raw?: string): string {
  try { const u = new URL((raw ?? "").trim()); return u.protocol === "https:" ? u.href : ""; } catch { return ""; }
}

export function formatAccountError(cause: unknown, t: Translate): string {
  if (cause instanceof RemoteRequestError) {
    const known: Record<string, string> = {
      sas_mismatch: "입력한 6자리가 새 서버에 표시된 코드와 일치하지 않아 승인하지 않았습니다. 새 서버 화면을 다시 확인하세요.",
      enrollment_expired: "이 참여 요청은 만료되었습니다. 새 서버에서 다시 요청하세요.",
      account_member: "계정의 나가기 동작으로 먼저 이 PC를 계정에서 나가세요.",
      not_member: "이 PC는 아직 계정 구성원이 아닙니다.",
      issuer_invalid: "이 PC의 인증서에는 승인 권한이 없습니다.",
      needs_approver_revoke: "다른 승인 서버에서 이 PC를 해제해야 완전히 나갈 수 있습니다.",
      confirmation_required: "확인 문구가 일치하지 않습니다.",
      finish_setup_needed: "릴레이 설정이 끝나지 않았습니다. '설정 완료'를 진행하세요.",
      account_mismatch: "다른 계정에 속한 릴레이입니다.",
      already_claimed: "이미 다른 계정이 소유한 릴레이입니다. 기존 서버에서 승인을 받으세요.",
      v2_required: "이 릴레이는 v2 계정 릴레이가 아닙니다. 새 버전으로 다시 배포하세요.",
      shared_probe_failed: "공유 릴레이 상태를 확인하지 못했습니다. 네트워크와 Cloudflare 계정을 확인하세요.",
    };
    const text = known[cause.code];
    if (text) return t(text);
    const base = formatRemoteError(cause, t);
    return base === cause.message || base === cause.serverMessage ? `${t("요청에 실패했습니다")} (${cause.code})` : base;
  }
  return formatRemoteError(cause, t);
}

export interface AccountSectionDeps {
  doc: Document;
  t: Translate;
  api: LocalAccountAPI;
  signal: AbortSignal;
  run: (task: () => Promise<unknown>) => void;
  cancelDeploy: () => Promise<unknown>;
  onChange?: () => void;
  now?: () => number;
}

type Row = { expiry: HTMLElement; iso: string };

export function createAccountSection(deps: AccountSectionDeps) {
  const { doc, t, api, signal, run } = deps;
  const now = deps.now ?? (() => Date.now());
  let view: AccountStatusView | undefined;
  let deploy: SharedDeployView | undefined;
  let enrollments: AccountEnrollmentView[] = [];
  let enrollmentsDenied = false;
  let sharedJobId = ""; let lastAction: "deploy" | "finish" = "deploy";
  let visible = false; let destroyed = false;
  let pollTimer: ReturnType<typeof globalThis.setTimeout> | undefined; let tickTimer: ReturnType<typeof globalThis.setTimeout> | undefined;
  const busy = new Set<HTMLElement>(); const rules = new Map<HTMLButtonElement, () => boolean>();
  const rows = new Map<string, Row>();

  const element = el(doc, "div", "rc-acct");
  const card = el(doc, "section", "rc-serve-card rc-acct-card");
  card.append(el(doc, "h3", "", t("계정 릴레이 (모바일 연결 · 여러 서버 공유)")));
  const chip = el(doc, "span", "rc-badge rc-acct-state"); chip.setAttribute("role", "status");
  const intro = el(doc, "p", "rc-acct-hint", t("한 번 배포한 Cloudflare Worker 하나를 내 모든 서버가 함께 쓰고, 새 서버는 기존 서버에서 승인해 추가합니다."));
  const note = el(doc, "p", "rc-acct-note"); note.setAttribute("role", "status"); note.hidden = true;
  const err = el(doc, "p", "rc-modal-error rc-acct-error"); err.setAttribute("role", "alert");

  function guarded(btn: HTMLButtonElement, task: () => Promise<unknown>, enabled: () => boolean = () => true) {
    rules.set(btn, enabled);
    btn.addEventListener("click", () => {
      if (btn.disabled || busy.has(btn)) return;
      busy.add(btn); setText(err, ""); note.hidden = true; syncDisabled();
      run(async () => {
        try { await task(); } catch (cause) { if (!destroyed) setText(err, formatAccountError(cause, t)); }
        finally { busy.delete(btn); if (!destroyed) syncDisabled(); }
      });
    });
    return btn;
  }
  const deployRunning = () => deploy?.state === "running";
  function syncDisabled() { for (const [btn, ok] of rules) btn.disabled = busy.has(btn) || !ok(); }
  function say(text: string) { setText(note, text); note.hidden = !text; }

  // --- setup (state none) ---
  const setup = el(doc, "div", "rc-acct-box");
  const createBtn = guarded(button(doc, t("계정 릴레이 만들기 (Cloudflare)"), () => {}, "rc-primary"), async () => {
    lastAction = "deploy"; const r = await api.startDeploy({}, signal); sharedJobId = r.job_id; await refresh();
  }, () => !deployRunning());
  const advanced = el(doc, "details", "rc-serve-advanced rc-acct-join");
  const joinUrl = field(doc, t("릴레이 URL")) as HTMLInputElement; joinUrl.type = "url";
  const joinToken = field(doc, t("부트스트랩 토큰 (선택, 저장·표시하지 않음)")) as HTMLInputElement; joinToken.type = "password"; joinToken.autocomplete = "off";
  const joinBtn = guarded(button(doc, t("계정에 참여 (v2)"), () => {}), async () => {
    const token = joinToken.value; joinToken.value = "";
    const next = await api.join(joinUrl.value.trim(), token, signal); joinUrl.value = ""; apply(next); await refresh();
  }, () => joinUrl.value.trim() !== "");
  joinUrl.addEventListener("input", syncDisabled);
  advanced.append(el(doc, "summary", "", t("고급: 직접 URL로 계정 참여 (v2 릴레이)")), joinUrl, joinToken, joinBtn);
  setup.append(createBtn, advanced);

  // --- unclaimed ---
  const unclaimed = el(doc, "div", "rc-acct-box");
  const finishBtn = guarded(button(doc, t("설정 완료"), () => {}, "rc-primary"), async () => {
    lastAction = "finish"; const r = await api.finishSetup({}, signal); sharedJobId = r.job_id; await refresh();
  }, () => !deployRunning());
  unclaimed.append(el(doc, "p", "rc-acct-hint", t("이 릴레이는 아직 소유자가 없는 상태입니다. 그래서 이 PC가 지금 소유자로 설정을 마칠 수 있습니다. 이미 소유자가 있는 릴레이에서는 불가능하며 기존 서버의 승인이 필요합니다.")), finishBtn);

  // --- enrolling ---
  const enrolling = el(doc, "div", "rc-acct-box");
  const sas = el(doc, "div", "rc-acct-sas"); sas.setAttribute("aria-label", "SAS");
  const enrollExpiry = el(doc, "p", "rc-acct-hint rc-acct-expiry");
  const waiting = el(doc, "p", "rc-acct-wait", t("승인 대기 중…")); waiting.setAttribute("role", "status");
  const refreshBtn = guarded(button(doc, t("상태 새로고침"), () => {}), async () => { apply(await api.sync(signal)); });
  enrolling.append(el(doc, "p", "rc-acct-hint", t("다른 서버에 표시된 6자리 코드와 아래 코드가 같은지 확인하고, 이미 승인된 서버의 Serve 탭에서 승인하세요.")), sas, enrollExpiry, waiting, refreshBtn);

  // --- member ---
  const member = el(doc, "div", "rc-acct-box");
  const idLine = el(doc, "p", "rc-acct-kv"); const relayLine = el(doc, "p", "rc-acct-kv");
  const authLost = el(doc, "p", "rc-acct-banner", t("이 PC의 인증이 릴레이에서 거부되었습니다. 연결이 끊겼을 수 있습니다. 승인된 서버에서 상태를 확인하세요.")); authLost.setAttribute("role", "alert");
  const lastError = el(doc, "p", "rc-acct-last-error");
  // The daemon reports each key's newest appended seq; an older daemon omits it and the user types one.
  const subjectList = createSubjectList({ doc, t, run, formatError: (cause) => formatApproverError(cause, t, formatAccountError), onChanged: () => refresh(),
    actions: {
      defaultSince: async (key) => { const seq = view?.subjects?.find((s) => s.ed25519_pub === key)?.last_appended_seq; return typeof seq === "number" ? seq : undefined; },
      preview: async (key, mode, since) => (await api.affected(key, mode, since, signal)).subjects ?? [],
      revoke: async (key, mode, since) => { apply(await api.revoke(key, mode, since, signal)); },
      recertify: async (key) => { apply(await api.recertify(key, signal)); },
    } });
  const roster = subjectList.element;
  const memberActions = el(doc, "div", "rc-serve-actions");
  const syncBtn = guarded(button(doc, t("동기화"), () => {}), async () => { apply(await api.sync(signal)); await loadEnrollments(); });
  const leaveBtn = button(doc, t("이 PC를 계정에서 나가기"), () => { leavePanel.hidden = false; leaveForce.hidden = !view?.auth_lost; setText(leaveError, ""); }, "rc-chip-btn");
  memberActions.append(syncBtn);
  member.append(idLine, relayLine, authLost, lastError, el(doc, "div", "rc-acct-label", t("구성원")), roster, memberActions);

  const leavePanel = el(doc, "div", "rc-acct-confirm"); leavePanel.hidden = true;
  const leaveError = el(doc, "p", "rc-modal-error"); leaveError.setAttribute("role", "alert");
  async function doLeave(force: boolean) {
    let result: AccountLeaveResult;
    try { result = await api.leave(force, signal); }
    catch (cause) {
      leaveForce.hidden = false;
      setText(leaveError, formatAccountError(cause, t)); return;
    }
    leavePanel.hidden = true; setText(leaveError, "");
    showLeaveOutcome(result); await refresh(); deps.onChange?.();
  }
  const leaveConfirm = guarded(button(doc, t("나가기 확인"), () => {}, "rc-danger-btn"), () => doLeave(false));
  const leaveForce = guarded(button(doc, t("다른 서버에서 해제하지 못해도 이 PC에서만 나가기"), () => {}, "rc-danger-btn"), () => doLeave(true)); leaveForce.hidden = true;
  const leaveCancel = button(doc, t("취소"), () => { leavePanel.hidden = true; }, "rc-chip-btn");
  leavePanel.append(el(doc, "p", "rc-acct-hint", t("로컬에서만 나가면 원격 인증서가 아직 유효할 수 있습니다.")), el(doc, "p", "rc-acct-hint", t("이 PC만 계정에서 나갑니다. 공유 릴레이(Cloudflare Worker)는 삭제되지 않으며 다른 서버는 계속 연결됩니다.")), leaveError, leaveConfirm, leaveForce, leaveCancel);
  const outcome = el(doc, "div", "rc-acct-outcome"); outcome.hidden = true;
  function showLeaveOutcome(result: AccountLeaveResult) {
    while (outcome.firstChild) outcome.removeChild(outcome.firstChild);
    if (result.still_active) {
      const s = result.still_active;
      outcome.append(el(doc, "p", "rc-acct-banner", t("이 PC에서는 나갔지만 릴레이에서는 아직 이 PC의 자격이 유효합니다. 승인 권한이 있는 서버에서 아래 항목을 해제(revoke)해야 합니다.")),
        el(doc, "p", "rc-acct-kv rc-acct-still", `${t("아직 유효한 항목")}: ${s.label || shortAccountID(s.subject_id)} · ${s.kind === "host" ? t("서버") : t("기기")} · ${shortAccountID(s.ed25519_pub)}`));
      outcome.hidden = false; say("");
    } else { outcome.hidden = true; say(t("이 PC의 계정 접근이 해제되었습니다. 공유 릴레이는 삭제되지 않았습니다.")); }
  }

  // --- shared deploy progress ---
  const progress = el(doc, "div", "rc-acct-progress"); progress.hidden = true;
  const progressLine = el(doc, "p", "rc-serve-progress"); progressLine.setAttribute("role", "status");
  const probe = el(doc, "p", "rc-serve-probe-detail");
  const oauthBtn = button(doc, t("로그인 페이지 열기"), () => { const u = safeHTTPS(deploy?.oauth_url); if (u) doc.defaultView?.open(u, "_blank", "noopener,noreferrer"); }, "rc-chip-btn");
  const oauthCopy = guarded(button(doc, t("로그인 URL 복사"), () => {}), async () => { const u = safeHTTPS(deploy?.oauth_url); if (u) await doc.defaultView!.navigator.clipboard.writeText(u); });
  const deployError = el(doc, "p", "rc-modal-error"); deployError.setAttribute("role", "alert");
  const pickAccounts = el(doc, "div", "rc-stack");
  const retryBtn = guarded(button(doc, t("다시 시도"), () => {}), async () => { await runShared(""); }, () => !deployRunning());
  const cancelBtn = guarded(button(doc, t("취소"), () => {}), async () => { await deps.cancelDeploy(); await refresh(); });
  async function runShared(accountId: string) {
    const input = accountId ? { account_id: accountId } : {};
    const r = lastAction === "finish" ? await api.finishSetup(input, signal) : await api.startDeploy(input, signal);
    sharedJobId = r.job_id; await refresh();
  }
  progress.append(progressLine, probe, oauthBtn, oauthCopy, deployError, pickAccounts, retryBtn, cancelBtn);

  card.append(chip, intro, note, err, setup, unclaimed, enrolling, member, leaveBtn, leavePanel, outcome, progress);

  // --- pending approvals ---
  const approvals = el(doc, "section", "rc-serve-card rc-acct-approvals");
  approvals.append(el(doc, "h3", "", t("승인 대기 중인 서버")), el(doc, "p", "rc-acct-hint", t("새 서버가 화면에 표시한 6자리 코드를 직접 입력해 일치할 때만 승인하세요. 코드가 다르면 승인하지 마세요.")));
  const list = el(doc, "div", "rc-acct-enrollments");
  const empty = el(doc, "p", "rc-acct-hint rc-acct-empty", t("대기 중인 승인 요청이 없습니다"));
  const denied = el(doc, "p", "rc-acct-hint", t("이 서버는 승인 요청을 볼 수 없습니다"));
  approvals.append(list, empty, denied);
  const rowViews = new WeakMap<HTMLElement, { label: HTMLElement; host: HTMLElement; expiry: HTMLElement; sas: HTMLElement }>();
  function makeRow(e: AccountEnrollmentView): HTMLElement {
    const row = el(doc, "div", "rc-acct-enrollment");
    const label = el(doc, "strong"); const host = el(doc, "span", "rc-serve-meta rc-acct-mono"); const expiry = el(doc, "span", "rc-serve-meta rc-acct-expiry");
    const code = el(doc, "div", "rc-acct-sas rc-acct-sas-sm");
    const typed = field(doc, t("새 서버에 표시된 6자리")) as HTMLInputElement; typed.inputMode = "numeric"; typed.maxLength = 7; typed.autocomplete = "off"; typed.className += " rc-acct-sas-input";
    const grant = el(doc, "input"); grant.type = "checkbox"; grant.checked = true; grant.className = "rc-acct-grant";
    const grantLabel = el(doc, "label", "rc-acct-grant-label"); grantLabel.append(grant, el(doc, "span", "", t("승인 권한도 부여")));
    const rowError = el(doc, "p", "rc-modal-error"); rowError.setAttribute("role", "alert");
    const approve = guarded(button(doc, t("승인"), () => {}, "rc-primary"), async () => {
      try {
        apply(await api.approve(e.enrollment_id, typed.value.replace(/\s+/g, ""), grant.checked, signal));
        setText(rowError, ""); say(t("승인했습니다"));
      } catch (cause) {
        setText(rowError, formatAccountError(cause, t));
        if (cause instanceof RemoteRequestError && cause.code === "enrollment_expired") await loadEnrollments();
        return;
      }
      await loadEnrollments();
    }, () => /^\d{6}$/.test(typed.value.replace(/\s+/g, "")));
    typed.addEventListener("input", syncDisabled);
    row.append(label, host, expiry, code, typed, grantLabel, approve, rowError);
    rowViews.set(row, { label, host, expiry, sas: code }); return row;
  }

  // --- danger zone ---
  const danger = el(doc, "section", "rc-serve-card rc-acct-danger");
  danger.append(el(doc, "h3", "", t("위험 영역")), el(doc, "p", "rc-acct-hint", t("공유 Cloudflare Worker(ws-remote-relay)를 삭제하면 이 계정의 모든 서버와 기기의 연결이 끊깁니다. 되돌릴 수 없습니다. 계속하려면 ws-remote-relay를 입력하세요.")));
  const confirmInput = field(doc, SHARED_WORKER_NAME) as HTMLInputElement; confirmInput.autocomplete = "off";
  const deleteBtn = guarded(button(doc, t("공유 Worker 삭제 확인"), () => {}, "rc-danger-btn"), async () => {
    const typed = confirmInput.value.trim();
    await api.deleteSharedWorker(typed, signal); confirmInput.value = ""; await refresh(); say(t("공유 릴레이 Worker를 삭제했습니다")); deps.onChange?.();
  }, () => confirmInput.value.trim() === SHARED_WORKER_NAME && !deployRunning());
  confirmInput.addEventListener("input", syncDisabled);
  danger.append(confirmInput, deleteBtn);
  // --- upgrade from a per-host relay ---
  let perHost = false;
  const move = createMoveSection({ doc, t, api, signal, run, formatError: (cause) => formatAccountError(cause, t),
    onMoved: (next) => { apply(next); run(async () => { try { await refresh(); } catch { /* shown by the next poll */ } }); },
    onDeleted: async () => { await refresh(); deps.onChange?.(); } });
  element.append(card, move.offer, move.card, approvals, danger);

  // --- rendering ---
  let hostId = "";
  /** This host's own subject, when it is an active approver; the drawer's approver controls key off it. */
  function ownApprover(): AccountSubject | undefined {
    return view?.state === "member" && hostId ? view.subjects?.find((s) => s.kind === "host" && s.subject_id === hostId && s.status === "active" && s.approver) : undefined;
  }
  function render() {
    const state = view?.state ?? "none";
    setup.hidden = state !== "none"; unclaimed.hidden = state !== "unclaimed"; enrolling.hidden = state !== "enrolling"; member.hidden = state !== "member";
    leaveBtn.hidden = state !== "member" && state !== "enrolling";
    if (view?.auth_lost) { leavePanel.hidden = false; leaveForce.hidden = false; }
    setText(chip, state === "member" ? t("상태: 계정 구성원") : state === "enrolling" ? t("상태: 승인 대기") : state === "unclaimed" ? t("상태: 설정 마무리 필요") : t("상태: 설정 전"));
    setText(sas, formatSAS(view?.sas ?? "")); updateCountdowns();
    if (state === "member" && view) {
      setText(idLine, `${t("계정")}: ${shortAccountID(view.account_id)}`); setText(relayLine, `${t("릴레이")}: ${view.relay_url}`);
      authLost.hidden = !view.auth_lost;
      setText(lastError, view.last_error ? `${t("마지막 오류")}: ${view.last_error}` : ""); lastError.hidden = !view.last_error;
    }
    const own = ownApprover();
    subjectList.update(state === "member" ? view?.subjects ?? [] : [], !!own, own?.ed25519_pub);
    move.update(view, perHost);
    approvals.hidden = state !== "member"; danger.hidden = state === "enrolling";
    empty.hidden = enrollmentsDenied || enrollments.length > 0; denied.hidden = !enrollmentsDenied;
    reconcileKeyedChildren(list, enrollmentsDenied ? [] : enrollments, (e) => e.enrollment_id, makeRow, (node, e) => {
      const v = rowViews.get(node)!; setText(v.label, e.host_label || e.host_id); setText(v.host, e.host_id); setText(v.sas, formatSAS(e.sas));
      rows.set(e.enrollment_id, { expiry: v.expiry, iso: e.expires_at });
    });
    for (const id of [...rows.keys()]) if (!enrollments.some((e) => e.enrollment_id === id)) rows.delete(id);
    renderProgress(); updateCountdowns(); syncDisabled(); schedule();
  }
  function renderProgress() {
    const d = deploy; const show = !!d && (d.state === "running" || d.state === "failed" || d.state === "cancelled");
    progress.hidden = !show; if (!d || !show) return;
    setText(progressLine, `${STEPS.map((s) => s === d.step ? `[${s}]` : s).join(" → ")} · ${d.state}`);
    const detail = d.last_probe_detail?.trim() ?? ""; setText(probe, detail); probe.hidden = !detail;
    const login = d.state === "running" && d.step === "oauth" && !!safeHTTPS(d.oauth_url);
    oauthBtn.hidden = !login; oauthCopy.hidden = !login;
    const guidance: Record<string, string> = { shared_probe_failed: "공유 릴레이 상태를 확인하지 못했습니다. 네트워크와 Cloudflare 계정을 확인하세요.", v2_required: "이 릴레이는 v2 계정 릴레이가 아닙니다. 새 버전으로 다시 배포하세요.", finish_setup_needed: "릴레이 설정이 끝나지 않았습니다. '설정 완료'를 진행하세요." };
    setText(deployError, d.error ? `${guidance[d.error.code] ? t(guidance[d.error.code]!) : d.error.code}${d.error.message && !guidance[d.error.code] ? ` · ${d.error.message}` : ""}` : "");
    reconcileKeyedChildren(pickAccounts, d.error?.accounts ?? [], (a) => a.id, (a) => guarded(button(doc, a.name || a.id, () => {}), () => runShared(a.id)), (b, a) => setText(b, a.name || a.id));
    retryBtn.hidden = d.state === "running" || d.error?.code === "finish_setup_needed" || !!d.error?.accounts?.length; cancelBtn.hidden = d.state !== "running";
  }
  function updateCountdowns() {
    const left = countdownText(view?.expires_at, now());
    setText(enrollExpiry, left && view?.state === "enrolling" ? (left === "00:00" ? t("만료됨") : `${t("만료까지")} ${left}`) : "");
    for (const r of rows.values()) { const l = countdownText(r.iso, now()); setText(r.expiry, l ? (l === "00:00" ? t("만료됨") : `${t("만료까지")} ${l}`) : ""); }
  }

  // --- data ---
  function apply(next: AccountStatusView) {
    const changed = view?.state !== next.state || view?.relay_url !== next.relay_url || view?.auth_lost !== next.auth_lost;
    view = { ...next, subjects: next.subjects ?? [] }; render();
    if (changed) deps.onChange?.();
  }
  async function loadEnrollments() {
    enrollmentsDenied = false;
    try { enrollments = (await api.enrollments(signal)).enrollments ?? []; }
    catch (cause) {
      enrollments = [];
      if (cause instanceof RemoteRequestError && (cause.status === 403 || cause.status === 409)) enrollmentsDenied = true;
    }
    if (!destroyed) render();
  }
  async function refresh(): Promise<void> {
    if (destroyed) return;
    let r;
    try { r = await api.status(signal); }
    catch (cause) {
      // An older daemon has no account routes: hide the section instead of offering dead buttons.
      if (cause instanceof RemoteRequestError && (cause.status === 404 || cause.status === 405)) { element.hidden = true; return; }
      throw cause;
    }
    if (destroyed) return; element.hidden = false;
    deploy = r.shared_deploy; if (deploy?.state === "running" && deploy.job_id) sharedJobId = deploy.job_id;
    apply(r);
    if (r.state === "member") await loadEnrollments(); else { enrollments = []; enrollmentsDenied = false; render(); }
  }
  /** Shared deploy steps share the per-host progress event; claim only the shared ones. */
  function claims(s: { job_id: string; step: string; error?: { code: string } }): boolean {
    return (!!sharedJobId && s.job_id === sharedJobId) || SHARED_ONLY_STEPS.has(s.step) || (!!s.error && SHARED_ERROR_CODES.has(s.error.code));
  }
  function progressEvent(s: SharedDeployView) {
    if (destroyed) return; sharedJobId ||= s.job_id; deploy = s; renderProgress(); syncDisabled();
    if (s.state === "succeeded" || s.state === "failed") run(async () => { try { await refresh(); if (s.state === "succeeded") deps.onChange?.(); } catch { /* shown by the next poll */ } });
  }

  // --- timers: only while the Serve tab and document are visible ---
  function active() { return visible && !destroyed && !doc.hidden; }
  function schedule() {
    if (!active()) {
      if (pollTimer !== undefined) globalThis.clearTimeout(pollTimer);
      if (tickTimer !== undefined) globalThis.clearTimeout(tickTimer);
      pollTimer = tickTimer = undefined; return;
    }
    const state = view?.state;
    const wait = state === "enrolling" || deployRunning() ? 3000 : state === "member" ? 10000 : 0;
    if (wait && pollTimer === undefined) pollTimer = globalThis.setTimeout(() => {
      pollTimer = undefined;
      run(async () => {
        try { if (view?.state === "enrolling") apply(await api.sync(signal)); else await refresh(); }
        catch { /* transient; the next tick retries */ }
        finally { if (!destroyed) schedule(); }
      });
    }, wait);
    if ((state === "enrolling" || rows.size > 0) && tickTimer === undefined) tickTimer = globalThis.setTimeout(() => { tickTimer = undefined; updateCountdowns(); schedule(); }, 1000);
  }
  doc.addEventListener("visibilitychange", schedule, { signal });
  render();
  return {
    element, refresh, claims, progress: progressEvent,
    isMember: () => view?.state === "member",
    /** Member status for the pairing card; undefined until the account status loads. */
    view: () => view,
    setHostId(id: string) { if (id !== hostId) { hostId = id; if (!destroyed) render(); } },
    /** True while this host talks to a per-host relay; gates the "Move to account relay" offer. */
    setPerHost(value: boolean) { if (value !== perHost) { perHost = value; if (!destroyed) render(); } },
    locksLegacy: () => view?.state === "member" || view?.state === "enrolling",
    deployRunning,
    setVisible(value: boolean) { visible = value; schedule(); },
    destroy() { destroyed = true; subjectList.destroy(); move.destroy(); schedule(); },
  };
}
