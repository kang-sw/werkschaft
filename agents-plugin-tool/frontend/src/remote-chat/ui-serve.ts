import { DEFAULT_PWA_ORIGIN, validatePWAOrigin } from "./crypto.ts";
import { RemoteRequestError } from "./adapters.ts";
import { button, el, field, reconcileKeyedChildren, setText } from "./ui-dom.ts";
import { attachHoldConfirm } from "./ui-hold.ts";
import { formatApproverError } from "./ui-account-subjects.ts";
import { createAccountSection, formatAccountError } from "./ui-serve-account.ts";
import { createMeshSection } from "./ui-serve-mesh.ts";
import { createPairingScope } from "./ui-serve-pairing-scope.ts";
import { formatRemoteError, harnessShort, stopped } from "./ui-strings.ts";
import type { Translate } from "./ui-strings.ts";
import type { CFDeployStatus, ContactSession, MountOptions, PairedDeviceView, PairCreateResult, ServeStatusView } from "./types.ts";

/** Rebuild the tiny QR vocabulary into our document; discard all other markup. */
export function safePairingSVG(doc: Document, raw: string): SVGSVGElement {
  const parsed = new DOMParser().parseFromString(raw, "image/svg+xml");
  const source = parsed.documentElement;
  if (source.localName !== "svg" || source.namespaceURI !== "http://www.w3.org/2000/svg" || parsed.querySelector("parsererror")) throw new Error("Invalid pairing QR");
  const allowed: Record<string, string[]> = { svg: ["viewBox", "width", "height"], rect: ["x", "y", "width", "height", "fill"], path: ["d", "fill"] };
  function copy(node: Element): SVGElement {
    const attributes = allowed[node.localName];
    if (!attributes || node.namespaceURI !== source.namespaceURI) throw new Error("Unsupported QR element");
    const next = doc.createElementNS("http://www.w3.org/2000/svg", node.localName);
    for (const name of attributes) {
      const value = node.getAttribute(name);
      if (value === null) continue;
      if (name === "fill" ? !/^(#[0-9a-f]{3,8}|black|white|none)$/i.test(value)
        : name === "d" ? !/^[MmLlHhVvZz0-9.,\s+\-]+$/.test(value) : !/^[0-9.,\s+\-]+$/.test(value)) throw new Error("Invalid QR attribute");
      next.setAttribute(name, value);
    }
    for (const child of node.children) next.append(copy(child));
    return next;
  }
  const svg = copy(source) as SVGSVGElement;
  svg.setAttribute("shape-rendering", "crispEdges");
  svg.setAttribute("role", "img"); svg.setAttribute("aria-label", "Pairing QR"); return svg;
}

function safeHTTPSURL(raw?: string): { href: string; label: string } | null {
  const label = raw?.trim() ?? "";
  if (!label) return null;
  try {
    const target = new URL(label);
    return target.protocol === "https:" ? { href: target.href, label } : null;
  } catch { return null; }
}

export function createServe(root: HTMLElement, options: MountOptions, t: Translate, run: (task: () => Promise<unknown>) => void,
  onStatus: (status: ServeStatusView) => void, invalidateHost?: (hostId: string) => void) {
  const doc = root.ownerDocument; const broker = options.broker; const adapter = options.localAdapter; const api = adapter?.api;
  const element = el(doc, "section", "rc-serve-main");
  const sidebarElement = el(doc, "div", "rc-serve-sidebar");
  const heading = el(doc, "header", "rc-serve-header");
  heading.append(el(doc, "h3", "", t("원격 연결 (Serve)")));
  const scroll = el(doc, "div", "rc-serve-scroll"); element.append(heading, scroll);
  const controller = new AbortController(); const signal = controller.signal;
  let visible = false; let destroyed = false; let pair: PairCreateResult | undefined; let tick: ReturnType<typeof globalThis.setTimeout> | undefined;
  let deployRevision = 0;
  let serveState: ServeStatusView | undefined;
  let deployState: CFDeployStatus | undefined;
  let canVerifyOnly = false;
  let startBusy = false; let verifyBusy = false; let redeployBusy = false;
  let disconnectBusy = false; let teardownBusy = false; let pairingBusy = false;
  let closeTeardownModal: (() => void) | undefined;
  const cleanups = new Map<string, () => void>();
  function action(text: string, task: () => Promise<unknown>, className = "rc-chip-btn") {
    const btn = button(doc, text, () => {
      if (btn.disabled) return; btn.disabled = true;
      run(async () => { try { await task(); } catch (cause) { setText(error, formatAccountError(cause, t)); } finally { btn.disabled = false; syncControls(); } });
    }, className); return btn;
  }
  function card(title: string) {
    const section = el(doc, "section", "rc-serve-card"); section.append(el(doc, "h3", "", title)); scroll.append(section); return section;
  }
  const accountApi = api?.account;
  const account = accountApi && api ? createAccountSection({ doc, t, api: accountApi, signal, run, cancelDeploy: () => api.cancelCFDeploy(signal), onChange: () => run(async () => { const status = await api.serveStatus(signal); if (!destroyed) { applyServeStatus(status); onStatus(status); } }) }) : undefined;
  const mesh = api?.mesh ? createMeshSection({ doc, t, api: api.mesh, signal, run, fallbackError: formatAccountError }) : undefined;
  const primary = card(t("서버별 Cloudflare 연결 (레거시 · 서버마다 Worker)"));
  primary.append(el(doc, "p", "rc-acct-hint", t("이미 서버별 Worker를 쓰는 PC를 위한 기존 방식입니다. 새로 시작한다면 위의 계정 릴레이를 권장합니다.")));
  const legacyHint = el(doc, "p", "rc-acct-hint"); scroll.insertBefore(legacyHint, primary);
  const start = button(doc, t("Cloudflare로 로그인 & 자동 연결"), () => {
    if (!api || start.disabled) return;
    startBusy = true; syncControls();
    run(async () => {
      try { await api.startCFDeploy("", signal); await refreshDeploy(); }
      catch (cause) { setText(error, formatAccountError(cause, t)); }
      finally { startBusy = false; if (!destroyed) syncControls(); }
    });
  }, "rc-primary");
  const progress = el(doc, "div", "rc-serve-progress"); progress.setAttribute("role", "status");
  const probeDetail = el(doc, "p", "rc-serve-probe-detail"); probeDetail.hidden = true;
  const oauth = el(doc, "a", "rc-serve-link", t("로그인 페이지 열기")); oauth.target = "_blank"; oauth.rel = "noopener noreferrer"; oauth.hidden = true;
  const copyOAuth = action(t("로그인 URL 복사"), () => doc.defaultView!.navigator.clipboard.writeText(oauth.href)); copyOAuth.hidden = true;
  const workerUrlWrap = el(doc, "div", "rc-serve-worker-url"); workerUrlWrap.hidden = true;
  const workerUrlLink = el(doc, "a", "rc-serve-link rc-serve-worker-link"); workerUrlLink.target = "_blank"; workerUrlLink.rel = "noopener noreferrer";
  workerUrlWrap.append(workerUrlLink);
  const cancel = action(t("취소"), async () => { if (api) { await api.cancelCFDeploy(signal); await refreshDeploy(); } }); cancel.hidden = true;
  const error = el(doc, "p", "rc-modal-error"); const accounts = el(doc, "div", "rc-stack");
  const verifyActions = el(doc, "div", "rc-serve-actions"); verifyActions.hidden = true;
  const verifyRetry = button(doc, t("검증·연결만 다시 시도"), () => {
    if (!api || verifyRetry.disabled) return;
    verifyBusy = true; syncControls();
    run(async () => {
      try { await api.verifyPendingCFDeploy(signal); await refreshDeploy(); }
      catch (cause) { setText(error, formatAccountError(cause, t)); }
      finally { verifyBusy = false; if (!destroyed) syncControls(); }
    });
  }, "rc-primary"); verifyRetry.hidden = true;
  const fullRedeploy = button(doc, t("전체 재배포"), () => {
    if (!api || fullRedeploy.disabled) return;
    redeployBusy = true; syncControls();
    run(async () => {
      try { await api.startCFDeploy("", signal); await refreshDeploy(); }
      catch (cause) { setText(error, formatAccountError(cause, t)); }
      finally { redeployBusy = false; if (!destroyed) syncControls(); }
    });
  }, "rc-chip-btn"); fullRedeploy.hidden = true;
  verifyActions.append(verifyRetry, fullRedeploy);
  const retry = action(t("다시 시도"), async () => { if (api) { await api.startCFDeploy("", signal); await refreshDeploy(); } }); retry.hidden = true;
  const manageActions = el(doc, "div", "rc-serve-actions"); manageActions.hidden = true;
  const disconnectBtn = button(doc, t("원격 연결 끊기 (Worker 유지)"), () => {
    if (!api || disconnectBtn.disabled) return;
    disconnectBusy = true; syncControls();
    run(async () => {
      try {
        const status = await api.disconnectRemote(signal);
        invalidateHost?.(adapter!.hostId);
        if (destroyed) return;
        clearPairing();
        applyServeStatus(status);
        onStatus(status);
        await refreshDeploy();
      } catch (cause) { setText(error, formatAccountError(cause, t)); } finally { disconnectBusy = false; if (!destroyed) syncControls(); }
    });
  }, "rc-chip-btn"); disconnectBtn.hidden = true;
  const teardownBtn = button(doc, t("Cloudflare Worker 삭제"), () => {
    if (!api || teardownBtn.disabled) return;
    openTeardownModal();
  }, "rc-danger-btn"); teardownBtn.hidden = true;
  manageActions.append(disconnectBtn, teardownBtn);
  primary.append(start, progress, probeDetail, oauth, copyOAuth, workerUrlWrap, cancel, error, accounts, verifyActions, retry, manageActions);
  const advanced = el(doc, "details", "rc-serve-advanced");
  advanced.append(el(doc, "summary", "", t("고급: 직접 연결 (자가 호스팅 · 사설망 · Tunnel · SSH)")));
  const url = field(doc, "Worker URL"); const token = field(doc, "HOST_TOKEN") as HTMLInputElement; token.type = "password"; token.autocomplete = "off";
  const name = field(doc, t("PC 이름 (선택)"));
  const health = el(doc, "span", "rc-badge"); health.setAttribute("role", "status");
  advanced.append(url, token, name, action(t("저장"), async () => {
    if (!api) return;
    const status = await api.configureServe({ transport_kind: "direct_relay_ws", relay_url: url.value.trim(), host_token: token.value, host_name: name.value.trim() }, signal);
    token.value = ""; if (!destroyed) { applyServeStatus(status); onStatus(status); }
  }), action(t("연결 테스트"), async () => {
    if (!api) return;
    const result = await api.checkHealth(url.value.trim(), token.value, signal);
    if (!destroyed) setText(health, result.health_ok && result.auth_ok ? "200 OK" : result.error?.message ?? result.error?.code ?? t("연결 실패"));
  }), health); primary.append(advanced);
  const pairing = card(t("1회용 기기 페어링")); pairing.className += " rc-pairing-card";
  const countdown = el(doc, "span", "rc-badge", "00:00");
  const qr = el(doc, "div", "rc-serve-qr"); qr.hidden = true;
  const uri = el(doc, "textarea", "rc-input rc-serve-uri"); uri.readOnly = true; uri.setAttribute("aria-label", t("페어링 링크 또는 URI")); uri.hidden = true;
  const copy = action(t("URI 복사"), () => doc.defaultView!.navigator.clipboard.writeText(uri.value)); copy.hidden = true;
  const legacyCopy = action(t("레거시 URI 복사"), () => doc.defaultView!.navigator.clipboard.writeText(pair!.pair_uri)); legacyCopy.hidden = true;
  const issue = button(doc, t("QR 발급 / 재발급"), () => {
    if (!api || issue.disabled) return;
    pairingBusy = true; syncControls();
    run(async () => {
      try {
        let result: PairCreateResult;
        try { result = await api.createPairing(signal, pairScope.body()); } catch (cause) {
          if (!(cause instanceof RemoteRequestError) || cause.code !== "account_pairing_unavailable") throw cause;
          if (!destroyed) pairScope.showError(formatApproverError(cause, t, formatAccountError)); return;
        }
        if (destroyed) return;
        const svg = safePairingSVG(doc, result.qr_svg); pairScope.applyResult(result);
        qr.firstChild?.remove(); qr.append(svg); pair = result;
        uri.value = result.pwa_pair_url || result.pair_uri; uri.hidden = false; copy.hidden = false; legacyCopy.hidden = !result.pwa_pair_url; qr.hidden = false; countdownTick();
      } finally { pairingBusy = false; if (!destroyed) syncControls(); }
    });
  }, "rc-primary");
  const pairHint = el(doc, "p", "rc-serve-hint", t("먼저 Cloudflare 자동 연결 또는 직접 연결을 완료하세요"));
  const pairScope = createPairingScope(doc, t);
  pairing.append(pairScope.element, countdown, qr, uri, copy, legacyCopy, issue, pairHint);
  pairing.append(el(doc, "p", "rc-serve-hint", t("카메라로 QR을 스캔하면 PWA가 열립니다. 연결할 PC를 확인하고 승인하세요.")));
  // Move the pairing card first without changing OAuth's position among links.
  scroll.insertBefore(pairing, primary);
  const originCard = card(t("사용자 지정 PWA Host URL"));
  originCard.className += " rc-pwa-origin";
  originCard.hidden = options.capabilities?.pwaOriginOverride === false;
  const originLabel = el(doc, "label", "", t("PWA Host URL"));
  const origin = field(doc, t("PWA Host URL")) as HTMLInputElement;
  origin.className += " rc-pwa-origin-input"; origin.type = "url"; origin.placeholder = DEFAULT_PWA_ORIGIN;
  const effective = el(doc, "p", "rc-pwa-effective");
  const originError = el(doc, "p", "rc-pwa-error"); originError.setAttribute("role", "alert");
  let originDirty = false;
  origin.addEventListener("input", () => { originDirty = true; setText(originError, ""); });
  async function saveOrigin(raw: string) {
    if (!api) return;
    let normalized: string;
    try { normalized = validatePWAOrigin(raw); }
    catch { setText(originError, t("HTTPS URL 또는 루프백 IP의 HTTP URL을 입력하세요. 쿼리와 프래그먼트는 사용할 수 없습니다.")); return; }
    setText(originError, "");
    try {
      const status = await api.updatePWAOrigin(normalized, signal);
      if (destroyed) return;
      originDirty = false; applyServeStatus(status); onStatus(status);
    } catch (cause) { if (!destroyed) setText(originError, formatRemoteError(cause, t)); }
  }
  const originRow = el(doc, "div", "rc-pwa-origin-row");
  originRow.append(origin, action(t("적용"), () => saveOrigin(origin.value), "rc-primary"),
    action(t("기본값 복원"), () => saveOrigin("")));
  originCard.append(originLabel, originRow, effective, originError);
  scroll.insertBefore(originCard, primary);
  if (account) scroll.insertBefore(account.element, primary);
  if (mesh) scroll.insertBefore(mesh.element, primary);
  const devicesCard = card(t("페어링된 기기")); sidebarElement.append(devicesCard); const devices = el(doc, "div", "rc-serve-devices"); devicesCard.append(devices);
  const sessionCard = card(t("이 PC 세션 원격 노출")); sidebarElement.append(sessionCard); const sessions = el(doc, "div", "rc-serve-sessions"); sessionCard.append(sessions);
  if (!api) setText(progress, t("이 PC 연결을 사용할 수 없습니다"));
  function stopTick() { if (tick !== undefined) globalThis.clearTimeout(tick); tick = undefined; }
  function clearPairing() {
    pair = undefined;
    stopTick();
    setText(countdown, "00:00");
    qr.firstChild?.remove();
    qr.hidden = true;
    uri.value = "";
    uri.hidden = true;
    copy.hidden = true; legacyCopy.hidden = true;
  }
  function syncControls() {
    const deployRunning = deployState?.state === "running";
    const opBusy = deployRunning || account?.deployRunning() || startBusy || verifyBusy || redeployBusy || disconnectBusy || teardownBusy;
    const locked = account?.locksLegacy() === true;
    start.disabled = !api || opBusy || locked;
    primary.hidden = locked;
    advanced.hidden = locked;
    setText(legacyHint, locked ? t("계정의 나가기 동작으로 먼저 이 PC를 계정에서 나가세요.") : "");
    legacyHint.hidden = !locked;
    retry.disabled = locked;
    cancel.hidden = !deployRunning;
    const showVerifyOnly = Boolean(api && canVerifyOnly && !deployRunning);
    verifyActions.hidden = !showVerifyOnly;
    verifyRetry.hidden = !showVerifyOnly;
    verifyRetry.disabled = !api || opBusy || locked;
    fullRedeploy.hidden = !showVerifyOnly;
    fullRedeploy.disabled = !api || opBusy || locked;
    retry.hidden = canVerifyOnly || (deployState?.state !== "failed" && deployState?.state !== "cancelled");
    const connected = Boolean(api && serveState && serveState.transport_kind !== "local_only");
    const hasCFWorker = Boolean(api && (serveState?.transport_kind === "cf_oauth" || serveState?.has_staged_cf_worker || canVerifyOnly));
    disconnectBtn.hidden = !connected || locked;
    disconnectBtn.disabled = !api || opBusy || locked;
    // An account member leaves through the account card; this per-host Worker delete would only call Leave.
    teardownBtn.hidden = !hasCFWorker || locked;
    teardownBtn.disabled = !api || opBusy;
    manageActions.hidden = !connected && !hasCFWorker;
    const relayReady = Boolean(api && serveState && serveState.transport_kind !== "local_only" && serveState.relay_url && serveState.has_host_token);
    issue.disabled = !relayReady || pairingBusy;
    pairScope.update(account?.view(), serveState?.host_id ?? "");
    pairHint.hidden = !api || relayReady;
  }
  function applyServeStatus(status: ServeStatusView) {
    serveState = status; account?.setHostId(status.host_id);
    account?.setPerHost(status.transport_kind !== "local_only" && !!status.relay_url && status.has_host_token);
    if (!originDirty) origin.value = status.pwa_origin_override || "";
    setText(effective, t("현재 PWA 주소") + ": " + (status.pwa_origin || DEFAULT_PWA_ORIGIN));
    if (typeof status.can_verify_only === "boolean") canVerifyOnly = status.can_verify_only;
    syncControls();
  }
  function openTeardownModal() {
    if (!api || destroyed) return;
    closeTeardownModal?.();
    const previous = (doc as { activeElement?: unknown }).activeElement;
    const modalController = new AbortController();
    const modalSignal = modalController.signal;
    const backdrop = el(doc, "div", "rc-modal-backdrop");
    const modalCard = el(doc, "section", "rc-modal-card");
    modalCard.setAttribute("role", "dialog"); modalCard.setAttribute("aria-modal", "true");
    modalCard.setAttribute("aria-label", t("Cloudflare Worker 삭제")); modalCard.tabIndex = -1;
    const heading = el(doc, "div", "rc-modal-head");
    const closeModal = () => {
      if (modalSignal.aborted) return;
      modalController.abort();
      backdrop.remove();
      if (closeTeardownModal === closeModal) closeTeardownModal = undefined;
      if (previous && typeof (previous as { focus?: unknown }).focus === "function" && (previous as { isConnected?: boolean }).isConnected) {
        (previous as HTMLElement).focus();
      }
    };
    closeTeardownModal = closeModal;
    const closeBtn = button(doc, t("닫기"), closeModal);
    heading.append(el(doc, "h3", "rc-modal-title", t("Cloudflare Worker 삭제")), closeBtn);
    const modalError = el(doc, "p", "rc-modal-error"); modalError.setAttribute("role", "alert");
    const workerName = serveState?.worker_name || deployState?.worker_name || "";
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
      if (!api || teardownBusy || destroyed || modalSignal.aborted) return;
      teardownBusy = true; syncControls();
      confirmBtn.disabled = true; cancelBtn.disabled = true;
      setText(modalError, "");
      reconcileKeyedChildren(modalAccounts, [] as { id: string; name: string }[], (a) => a.id, () => el(doc, "button"), () => {});
      let succeeded = false;
      try {
        const status = await api.teardownCFWorker(accountId || undefined, modalSignal);
        invalidateHost?.(adapter!.hostId);
        if (destroyed || modalSignal.aborted) return;
        succeeded = true;
        closeModal();
        clearPairing();
        applyServeStatus(status);
        onStatus(status);
      } catch (cause) {
        if (destroyed || modalSignal.aborted) return;
        setText(modalError, formatRemoteError(cause, t));
        if (cause instanceof RemoteRequestError && cause.code === "multiple_accounts_select" && cause.accounts?.length) {
          reconcileKeyedChildren(modalAccounts, cause.accounts, (a) => a.id, (account) =>
            button(doc, account.name || account.id, () => { run(() => runTeardown(account.id)); }, "rc-chip-btn"),
          (btn, account) => setText(btn, account.name || account.id));
        }
      } finally {
        teardownBusy = false;
        confirmBtn.disabled = false; cancelBtn.disabled = false;
        if (!destroyed) syncControls();
      }
      if (succeeded && !destroyed) await refresh();
    }
  }
  syncControls();
  function countdownTick() {
    stopTick();
    if (!visible || destroyed || doc.hidden || !pair) return;
    const seconds = Math.max(0, Math.ceil((Date.parse(pair.expires_at) - Date.now()) / 1000));
    setText(countdown, `${String(Math.floor(seconds / 60)).padStart(2, "0")}:${String(seconds % 60).padStart(2, "0")}`);
    if (seconds > 0) tick = globalThis.setTimeout(countdownTick, 1000);
    else { qr.hidden = true; uri.hidden = true; copy.hidden = true; legacyCopy.hidden = true; }
  }
  doc.addEventListener("visibilitychange", countdownTick, { signal });
  function deploy(status: CFDeployStatus) {
    if (destroyed) return;
    if (account?.claims(status)) { account.progress(status); syncControls(); return; }
    deployRevision++;
    deployState = status;
    if (status.state === "succeeded") canVerifyOnly = false;
    else if (typeof status.can_verify_only === "boolean") canVerifyOnly = status.can_verify_only;
    const steps = ["preflight", "oauth", "deploy", "secret", "verify", "connect"];
    setText(progress, `${steps.map((step) => step === status.step ? `[${step}]` : step).join(" → ")} · ${status.state}`);
    const detail = status.state === "succeeded" ? "" : (status.last_probe_detail?.trim() ?? "");
    setText(probeDetail, detail); probeDetail.hidden = !detail;
    const safeWorker = safeHTTPSURL(status.worker_url);
    if (safeWorker) {
      workerUrlLink.href = safeWorker.href; setText(workerUrlLink, safeWorker.label); workerUrlWrap.hidden = false;
    } else {
      workerUrlLink.href = ""; setText(workerUrlLink, ""); workerUrlWrap.hidden = true;
    }
    oauth.hidden = true; copyOAuth.hidden = true;
    if (status.state === "running" && status.step === "oauth" && status.oauth_url) {
      const target = safeHTTPSURL(status.oauth_url);
      if (target) { oauth.href = target.href; oauth.hidden = false; copyOAuth.hidden = false; }
    }
    const guidance: Record<string, string> = {
      missing_node_toolchain: t("Node.js와 npx를 설치한 뒤 다시 시도하세요"),
      multiple_accounts_select: t("연결할 Cloudflare 계정을 선택하세요"),
      subdomain_required: t("Cloudflare에서 workers.dev 하위 도메인을 설정한 뒤 다시 시도하세요"),
      oauth_timeout: t("로그인 시간이 만료되었습니다. 다시 시도하세요"),
      deploy_failed: t("배포에 실패했습니다. 계정 권한과 네트워크를 확인한 뒤 다시 시도하세요"), cancelled: t("취소됨"),
    };
    setText(error, status.error ? `${guidance[status.error.code] ?? status.error.code}${status.error.message ? ` · ${status.error.message}` : ""}` : "");
    reconcileKeyedChildren(accounts, status.error?.accounts ?? [], (a) => a.id, (account) =>
      action(account.name, async () => { if (api) { await api.startCFDeploy(account.id, signal); await refreshDeploy(); } }),
    (btn, account) => setText(btn, account.name));
    syncControls();
    if (status.state === "succeeded" && api) run(async () => {
      const statusView = await api.serveStatus(signal);
      if (!destroyed) { applyServeStatus(statusView); onStatus(statusView); }
    });
  }
  async function refreshDeploy() {
    if (!api) return;
    const revision = deployRevision; const status = await api.cfDeployStatus(signal);
    if (revision === deployRevision) deploy(status);
  }
  const stop = broker.subscribe((change) => {
    if (change.type === "adapter" && change.hostId === adapter?.hostId && change.event.type === "cf_deploy_progress") deploy(change.event);
  });
  const deviceViews = new WeakMap<HTMLElement, { name: HTMLElement; meta: HTMLElement }>();
  function updateDevices(records: PairedDeviceView[]) {
    const ids = new Set(records.map((r) => r.device_id));
    for (const [id, dispose] of cleanups) if (!ids.has(id)) { dispose(); cleanups.delete(id); }
    reconcileKeyedChildren(devices, records, (d) => d.device_id, (record) => {
      const row = el(doc, "div", "rc-serve-device"); const title = el(doc, "strong"); const meta = el(doc, "span", "rc-serve-meta");
      const revoke = button(doc, t("길게 눌러 연결 해제 (1.5s)"), () => {}, "rc-hold-btn"); revoke.setAttribute("aria-label", t("이 기기의 연결을 해제할까요?"));
      cleanups.set(record.device_id, attachHoldConfirm(revoke, () => {
        if (!api || revoke.disabled) return; revoke.disabled = true;
        run(async () => { try { await api.revokeDevice(record.device_id, signal); await refresh(); } finally { revoke.disabled = false; } });
      }));
      row.append(title, meta, revoke); deviceViews.set(row, { name: title, meta }); return row;
    }, (row, record) => {
      const view = deviceViews.get(row)!; setText(view.name, record.label || record.kind);
      setText(view.meta, `${record.kind} · ${record.online ? t("온라인") : t("오프라인")} · Push ${record.push_enabled ? "ON" : "OFF"} · ${record.last_seen_at}`);
    });
  }
  const sessionViews = new WeakMap<HTMLElement, { badge: HTMLElement; label: HTMLElement; toggle: HTMLInputElement; current: ContactSession }>();
  function renderSessions(parent: HTMLElement, entries: ContactSession[]) {
    reconcileKeyedChildren(parent, entries, (c) => c.session_reply_id, (contact) => {
      const row = el(doc, "div", "rc-serve-session"); const label = el(doc, "label"); const badge = el(doc, "span", "rc-hb"); const text = el(doc, "span", "rc-ab-label");
      const toggle = el(doc, "input", "rc-switch"); toggle.type = "checkbox"; toggle.setAttribute("role", "switch");
      const view = { badge, label: text, toggle, current: contact }; sessionViews.set(row, view);
      toggle.addEventListener("change", () => {
        const entry = view.current; const enabled = toggle.checked; toggle.checked = entry.binding_mode === "remote_bound"; toggle.disabled = true;
        run(async () => {
          try {
            if (!adapter) return;
            const belongs = (await broker.store.listConversations()).some((c) => c.members.some((m) => m.host_id === adapter.hostId && m.session_reply_id === entry.session_reply_id));
            const updated = await adapter.setSessionBinding(entry.session_reply_id, enabled ? "remote_bound" : belongs ? "local_only" : "unbound");
            await broker.receive(adapter.hostId, { v: 1, type: "directory_delta", upsert: [updated], remove: [], ts: new Date().toISOString() });
          } finally { toggle.disabled = false; }
        });
      });
      label.append(badge, text, toggle); row.append(label); return row;
    }, (row, contact) => {
      const view = sessionViews.get(row)!; view.current = contact; setText(view.badge, harnessShort(contact.harness)); setText(view.label, contact.session_label);
      view.toggle.checked = contact.binding_mode === "remote_bound";
      view.toggle.setAttribute("aria-label", `${contact.session_label} ${t("원격 노출")}`);
    });
  }
  const collapsed = new Set<string>();
  type GroupView = { header: HTMLButtonElement; title: HTMLElement; count: HTMLElement; children: HTMLElement; key: string };
  const groupViews = new WeakMap<HTMLElement, GroupView>();
  function makeGroup(kind: "workspace" | "worktree", key: string): HTMLElement {
    const group = el(doc, "div", "rc-serve-" + kind);
    const header = el(doc, "button", "rc-serve-" + kind + "-header");
    header.type = "button";
    const title = el(doc, "span", "rc-serve-group-title");
    const count = el(doc, "span", "rc-serve-count");
    const children = el(doc, "div", "rc-serve-" + kind + "-children");
    const view = { header, title, count, children, key }; groupViews.set(group, view);
    header.append(title, count); group.append(header, children);
    header.addEventListener("click", () => {
      if (collapsed.has(key)) collapsed.delete(key); else collapsed.add(key);
      syncCollapse(view);
    });
    return group;
  }
  function syncCollapse(view: GroupView) {
    view.children.hidden = collapsed.has(view.key);
    view.header.setAttribute("aria-expanded", String(!view.children.hidden));
  }
  function updateGroup(group: HTMLElement, title: string, entries: ContactSession[]) {
    const view = groupViews.get(group)!;
    setText(view.title, title);
    setText(view.count, entries.filter((c) => c.binding_mode === "remote_bound").length + "/" + entries.length);
    syncCollapse(view);
    return view.children;
  }
  const layouts = new WeakMap<HTMLElement, boolean>();
  function updateSessions() {
    const entries = broker.listContacts().filter((c) => c.host_id === adapter?.hostId && (!stopped(c) || c.remote_wakeable === true));
    const groups = exposureGroups(entries);
    reconcileKeyedChildren(sessions, groups, (g) => g.key,
      (g) => makeGroup("workspace", JSON.stringify(["workspace", g.key])), (node, g) => {
        const one = g.worktrees.length === 1 ? g.worktrees[0] : undefined;
        const title = (g.plain ? "▱ " : "▣ ") + g.name + (one && !g.plain && one.name ? " · " + one.name : "");
        const children = updateGroup(node, title, g.entries);
        if (layouts.has(children) && layouts.get(children) !== !!one) {
          reconcileKeyedChildren(children, [], () => "", () => el(doc, "div"), () => {});
        }
        layouts.set(children, !!one);
        if (one) { renderSessions(children, one.entries); return; }
        reconcileKeyedChildren(children, g.worktrees, (w) => w.key,
          (w) => makeGroup("worktree", JSON.stringify(["worktree", g.key, w.key])), (tree, w) => {
            const rows = updateGroup(tree, "⎇ " + w.name + (w.root ? " · " + t("루트") : ""), w.entries);
            renderSessions(rows, w.entries);
          });
      });
  }
  async function refresh(): Promise<void> {
    if (!api || destroyed) return;
    const [status, paired, directory] = await Promise.all([api.serveStatus(signal), api.listDevices(signal), api.listSessions(signal), refreshDeploy(), account?.refresh().catch(() => {}), mesh?.refresh().catch(() => {})]);
    if (destroyed) return;
    applyServeStatus(status);
    onStatus(status); if (!url.value) url.value = status.relay_url; if (!name.value) name.value = status.host_name;
    updateDevices(paired.devices);
    await broker.receive(adapter!.hostId, { v: 1, type: "directory_snapshot", entries: directory.entries, ts: new Date().toISOString() });
    updateSessions();
  }
  return { element, sidebarElement, refresh, updateSessions,
    setVisible(value: boolean) { visible = value; countdownTick(); account?.setVisible(value); mesh?.setVisible(value); if (!value) { closeTeardownModal?.(); for (const row of devices.querySelectorAll<HTMLButtonElement>(".rc-hold-btn")) row.dispatchEvent(new Event("blur")); } },
    destroy() { destroyed = true; account?.destroy(); mesh?.destroy(); closeTeardownModal?.(); stopTick(); controller.abort(); stop(); cleanups.forEach((fn) => fn()); cleanups.clear(); },
  };
}

const compareExposure = (a: string, b: string): number => a < b ? -1 : a > b ? 1 : 0;
export function exposureGroups(entries: ContactSession[]) {
  const workspaces = new Map<string, { key: string; name: string; plain: boolean; entries: ContactSession[]; worktrees: { key: string; name: string; dir: string; root: boolean; entries: ContactSession[] }[] }>();
  for (const c of [...entries].sort((a, b) => compareExposure(a.session_reply_id, b.session_reply_id))) {
    const key = c.workspace_key || c.dir_name;
    let group = workspaces.get(key);
    if (!group) { group = { key, name: c.workspace_name || c.dir_name, plain: c.is_plain_folder ?? false, entries: [], worktrees: [] }; workspaces.set(key, group); }
    group.entries.push(c);
    const treeKey = c.worktree_key || JSON.stringify([c.dir_name, c.branch_name]);
    let tree = group.worktrees.find((w) => w.key === treeKey);
    if (!tree) { tree = { key: treeKey, name: c.branch_name || c.dir_name, dir: c.dir_name, root: c.is_root ?? false, entries: [] }; group.worktrees.push(tree); }
    tree.entries.push(c);
  }
  const sessionSort = (a: ContactSession, b: ContactSession) => compareExposure(a.session_label, b.session_label) || compareExposure(a.session_reply_id, b.session_reply_id);
  const representativeSort = (a: ContactSession, b: ContactSession) =>
    Number(!!b.branch_name) - Number(!!a.branch_name)
    || compareExposure(a.branch_name, b.branch_name)
    || compareExposure(a.dir_name, b.dir_name)
    || compareExposure(a.session_reply_id, b.session_reply_id);
  const groups = [...workspaces.values()];
  for (const g of groups) {
    const names = g.entries.map((c) => c.workspace_name).filter((name): name is string => !!name).sort(compareExposure);
    const representative = [...g.entries].sort(representativeSort)[0]!;
    g.name = names[0] || representative.dir_name;
    g.plain = g.entries.some((c) => c.is_plain_folder === true);
    for (const w of g.worktrees) {
      // A subfolder session can lack branch metadata; prefer a member that carries it.
      const member = [...w.entries].sort(representativeSort)[0]!;
      w.name = member.branch_name || member.dir_name;
      w.dir = member.dir_name;
      w.root = w.entries.some((c) => c.is_root === true);
      w.entries.sort(sessionSort);
    }
  }
  return groups.sort((a, b) => compareExposure(a.name.toLowerCase(), b.name.toLowerCase()) || compareExposure(a.name, b.name) || compareExposure(a.key, b.key)).map((g) => {
    g.worktrees.sort((a, b) => Number(b.root) - Number(a.root) || compareExposure(a.name, b.name) || compareExposure(a.dir, b.dir) || compareExposure(a.key, b.key));
    return g;
  });
}
