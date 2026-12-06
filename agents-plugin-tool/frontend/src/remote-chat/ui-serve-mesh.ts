import { RemoteRequestError } from "./adapters.ts";
import type { MeshRosterWarning, MeshStatus, MeshStatusBreaker, MeshStatusPeer, ServeMeshAPI } from "./serve-mesh-api.ts";
import { button, el, reconcileKeyedChildren, setText } from "./ui-dom.ts";
import { clockText, formatMeshError } from "./ui-mesh-controls.ts";
import type { Translate } from "./ui-strings.ts";

export interface MeshSectionDeps {
  doc: Document;
  t: Translate;
  api: Pick<ServeMeshAPI, "getMeshStatus" | "setMeshEnabled" | "setMeshPaused" | "resetMeshBreakers">;
  signal: AbortSignal;
  run: (task: () => Promise<unknown>) => void;
  /** Formats errors that are not mesh codes (the Serve tab's account error mapper). */
  fallbackError: (cause: unknown, t: Translate) => string;
}

/** Serve tab "Agent mesh" card: hidden until the daemon reports the mesh as available. */
export function createMeshSection(deps: MeshSectionDeps) {
  const { doc, t, api, signal, run } = deps;
  let status: MeshStatus | undefined; let busy = false; let visible = false; let destroyed = false;
  let pollTimer: ReturnType<typeof globalThis.setTimeout> | undefined;

  const element = el(doc, "section", "rc-serve-card rc-mesh-card"); element.hidden = true;
  element.append(el(doc, "h3", "", t("에이전트 메시 (서버 간 세션 메일)")));
  const err = el(doc, "p", "rc-modal-error rc-acct-error"); err.setAttribute("role", "alert");
  const toggle = el(doc, "input"); toggle.type = "checkbox"; toggle.className = "rc-mesh-enabled";
  const toggleLabel = el(doc, "label", "rc-acct-grant-label"); toggleLabel.append(toggle, el(doc, "span", "", t("에이전트 메시 사용")));
  const intro = el(doc, "p", "rc-acct-hint", t("이 계정 서버들에서 원격 연결된 세션끼리 종단간 암호화로 메일을 주고받게 합니다."));
  const state = el(doc, "span", "rc-acct-chip"); state.setAttribute("role", "status");
  const stateText = el(doc, "span", "rc-serve-meta");
  const stateLine = el(doc, "p", "rc-mesh-state"); stateLine.append(state, stateText);
  const pauseHint = el(doc, "p", "rc-acct-hint");
  const pauseBtn = button(doc, t("계정 전체 일시정지"), () => act(() => api.setMeshPaused(!status?.paused, signal)), "rc-danger-btn");
  const connLine = el(doc, "p", "rc-acct-kv");
  const peersHead = el(doc, "div", "rc-acct-label", t("연결된 서버"));
  const peers = el(doc, "div", "rc-mesh-list");
  const peersEmpty = el(doc, "p", "rc-acct-hint rc-acct-empty", t("메시로 연결된 다른 서버가 없습니다"));
  const breakersHead = el(doc, "div", "rc-acct-label", t("루프 차단기로 멈춘 세션 쌍"));
  const breakerHint = el(doc, "p", "rc-acct-hint", t("루프 차단기는 빠르게 반복되는 루프만 감지합니다. 느리고 다양한 대화는 계정 전체 일시정지로 멈추세요."));
  const breakers = el(doc, "div", "rc-mesh-list");
  const breakersEmpty = el(doc, "p", "rc-acct-hint rc-acct-empty", t("차단 중인 세션 쌍이 없습니다"));
  const resetAll = button(doc, t("모두 해제"), () => act(() => api.resetMeshBreakers(undefined, signal)), "rc-chip-btn");
  const warnHead = el(doc, "div", "rc-acct-label", t("명부 경고"));
  const warnings = el(doc, "div", "rc-mesh-list");
  element.append(err, intro, toggleLabel, stateLine, pauseHint, pauseBtn, connLine, peersHead, peers, peersEmpty, breakersHead, breakerHint, breakers, breakersEmpty, resetAll, warnHead, warnings);

  toggle.addEventListener("change", () => { const enabled = toggle.checked; act(() => api.setMeshEnabled(enabled, signal)); });
  /** Every action re-renders from the status the daemon answers with; a failure restores the controls from the last status. */
  function act(task: () => Promise<MeshStatus>) {
    if (busy || destroyed) return;
    busy = true; setText(err, ""); render();
    run(async () => {
      try { apply(await task()); }
      catch (cause) {
        if (!destroyed) setText(err, formatMeshError(cause, t, deps.fallbackError));
        if (!destroyed && cause instanceof RemoteRequestError && cause.code === "stale_pause") { try { apply(await api.getMeshStatus(signal)); } catch { /* the next poll retries */ } }
      } finally { busy = false; if (!destroyed) render(); }
    });
  }

  const connection: Record<MeshStatus["connection_state"], () => string> = {
    connected: () => t("연결됨"), connecting: () => t("연결 중"), disconnected: () => t("연결 끊김"), error: () => t("오류"),
  };
  const breakerRows = new WeakMap<HTMLElement, { text: HTMLElement; until: HTMLElement; reset: HTMLButtonElement }>();
  function render() {
    const s = status;
    element.hidden = !s?.available;
    if (!s) return;
    toggle.checked = s.mesh_enabled; toggle.disabled = busy;
    setText(state, s.paused ? t("일시정지됨") : t("작동 중")); state.className = "rc-acct-chip " + (s.paused ? "warn" : "ok");
    setText(stateText, s.paused && s.paused_by ? `${t("일시정지한 곳")}: ${s.paused_by}` : "");
    setText(pauseHint, s.paused ? t("일시정지 중에는 계정의 모든 서버에서 메시 메일이 전송되지 않습니다. 승인 권한이 있는 서버나 기기에서만 재개할 수 있습니다.") : ""); pauseHint.hidden = !s.paused;
    setText(pauseBtn, s.paused ? t("계정 전체 재개") : t("계정 전체 일시정지")); pauseBtn.className = s.paused ? "rc-primary" : "rc-danger-btn"; pauseBtn.disabled = busy;
    setText(connLine, `${t("연결 상태")}: ${connection[s.connection_state]?.() ?? s.connection_state}`);
    reconcileKeyedChildren(peers, s.peers, (p: MeshStatusPeer) => p.host_id, () => el(doc, "div", "rc-acct-kv"),
      (row, p) => setText(row, `${p.host_label || p.host_id} · ${p.sessions}${t("개 세션")}`));
    peersEmpty.hidden = s.peers.length > 0;
    reconcileKeyedChildren(breakers, s.breakers, (b: MeshStatusBreaker) => b.pair_id, (b) => {
      const row = el(doc, "div", "rc-mesh-breaker"); const text = el(doc, "span"); const until = el(doc, "span", "rc-serve-meta");
      const reset = button(doc, t("차단 해제"), () => act(() => api.resetMeshBreakers(b.pair_id, signal)), "rc-chip-btn");
      row.append(text, until, reset); breakerRows.set(row, { text, until, reset }); return row;
    }, (row, b) => { const v = breakerRows.get(row)!; setText(v.text, `${b.local_session_label} ↔ ${b.peer_host_label} / ${b.peer_session_label}`); setText(v.until, `${t("해제 예정")} ${clockText(b.until)}`); });
    for (const row of Array.from(breakers.children)) { const v = breakerRows.get(row as HTMLElement); if (v) v.reset.disabled = busy; }
    breakersEmpty.hidden = s.breakers.length > 0; resetAll.hidden = s.breakers.length === 0; resetAll.disabled = busy;
    warnHead.hidden = s.roster_warnings.length === 0;
    reconcileKeyedChildren(warnings, s.roster_warnings, (w: MeshRosterWarning) => `${w.host_id}:${w.reason}`, () => el(doc, "p", "rc-acct-banner"),
      (row, w) => setText(row, `${w.host_label || w.host_id} · ${w.reason === "hash_mismatch" ? t("명부 해시가 일치하지 않습니다") : t("명부를 확인할 수 없습니다")} (seq ${w.seq})`));
    schedule();
  }
  function apply(next: MeshStatus) { status = { ...next, peers: next.peers ?? [], breakers: next.breakers ?? [], roster_warnings: next.roster_warnings ?? [] }; render(); }
  async function refresh(): Promise<void> {
    if (destroyed) return;
    let next: MeshStatus;
    try { next = await api.getMeshStatus(signal); }
    catch (cause) {
      // An older daemon has no mesh routes: hide the card instead of offering dead controls.
      if (cause instanceof RemoteRequestError && (cause.status === 404 || cause.status === 405)) { status = undefined; element.hidden = true; return; }
      throw cause;
    }
    if (!destroyed) apply(next);
  }
  // The account section's cadence: poll every 10s only while the Serve tab and document are visible.
  function schedule() {
    const active = visible && !destroyed && !doc.hidden && !!status;
    if (!active) { if (pollTimer !== undefined) globalThis.clearTimeout(pollTimer); pollTimer = undefined; return; }
    if (pollTimer !== undefined) return;
    pollTimer = globalThis.setTimeout(() => {
      pollTimer = undefined;
      run(async () => { try { if (!busy) await refresh(); } catch { /* transient; the next tick retries */ } finally { if (!destroyed) schedule(); } });
    }, 10000);
  }
  doc.addEventListener("visibilitychange", schedule, { signal });
  return {
    element, refresh, schedule,
    view: () => status,
    setVisible(value: boolean) { visible = value; schedule(); },
    destroy() { destroyed = true; schedule(); },
  };
}
