import { button, el, field, reconcileKeyedChildren, setText } from "./ui-dom.ts";
import { attachHoldConfirm } from "./ui-hold.ts";
import { harnessShort, metadata, stopped } from "./ui-strings.ts";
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

export function createServe(root: HTMLElement, options: MountOptions, t: Translate, run: (task: () => Promise<unknown>) => void,
  onStatus: (status: ServeStatusView) => void) {
  const doc = root.ownerDocument; const broker = options.broker; const adapter = options.localAdapter; const api = adapter?.api;
  const element = el(doc, "div", "rc-stack");
  const controller = new AbortController(); const signal = controller.signal;
  let visible = false; let destroyed = false; let pair: PairCreateResult | undefined; let tick: ReturnType<typeof globalThis.setTimeout> | undefined;
  let deployRevision = 0;
  const cleanups = new Map<string, () => void>();
  function action(text: string, task: () => Promise<unknown>, className = "rc-chip-btn") {
    const btn = button(doc, text, () => {
      if (btn.disabled) return; btn.disabled = true;
      run(async () => { try { await task(); } finally { btn.disabled = false; } });
    }, className); return btn;
  }
  function card(title: string) {
    const section = el(doc, "section", "rc-serve-card"); section.append(el(doc, "h3", "", title)); element.append(section); return section;
  }
  const primary = card(t("Cloudflare 자동 연결"));
  const start = action(t("Cloudflare로 로그인 & 자동 연결"), async () => {
    if (!api) return; await api.startCFDeploy("", signal); await refreshDeploy();
  }, "rc-primary");
  const progress = el(doc, "div", "rc-serve-progress"); progress.setAttribute("role", "status");
  const oauth = el(doc, "a", "rc-serve-link", t("로그인 페이지 열기")); oauth.target = "_blank"; oauth.rel = "noopener noreferrer"; oauth.hidden = true;
  const copyOAuth = action(t("로그인 URL 복사"), () => doc.defaultView!.navigator.clipboard.writeText(oauth.href)); copyOAuth.hidden = true;
  const cancel = action(t("취소"), async () => { if (api) { await api.cancelCFDeploy(signal); await refreshDeploy(); } }); cancel.hidden = true;
  const error = el(doc, "p", "rc-modal-error"); const accounts = el(doc, "div", "rc-stack");
  const retry = action(t("다시 시도"), async () => { if (api) { await api.startCFDeploy("", signal); await refreshDeploy(); } }); retry.hidden = true;
  primary.append(start, progress, oauth, copyOAuth, cancel, error, accounts, retry);
  const advanced = el(doc, "details", "rc-serve-advanced");
  advanced.append(el(doc, "summary", "", t("고급: 직접 연결 (자가 호스팅 · 사설망 · Tunnel · SSH)")));
  const url = field(doc, "Worker URL"); const token = field(doc, "HOST_TOKEN") as HTMLInputElement; token.type = "password"; token.autocomplete = "off";
  const name = field(doc, t("PC 이름 (선택)"));
  const health = el(doc, "span", "rc-badge"); health.setAttribute("role", "status");
  advanced.append(url, token, name, action(t("저장"), async () => {
    if (!api) return;
    const status = await api.configureServe({ transport_kind: "direct_relay_ws", relay_url: url.value.trim(), host_token: token.value, host_name: name.value.trim() }, signal);
    token.value = ""; if (!destroyed) onStatus(status);
  }), action(t("연결 테스트"), async () => {
    if (!api) return;
    const result = await api.checkHealth(url.value.trim(), token.value, signal);
    if (!destroyed) setText(health, result.health_ok && result.auth_ok ? "200 OK" : result.error?.message ?? result.error?.code ?? t("연결 실패"));
  }), health); primary.append(advanced);
  const pairing = card(t("1회용 기기 페어링"));
  const countdown = el(doc, "span", "rc-badge", "00:00");
  const qr = el(doc, "div", "rc-serve-qr"); qr.hidden = true;
  const uri = el(doc, "textarea", "rc-input rc-serve-uri"); uri.readOnly = true; uri.setAttribute("aria-label", "ws-pair://v1 URI"); uri.hidden = true;
  const copy = action(t("URI 복사"), () => doc.defaultView!.navigator.clipboard.writeText(uri.value)); copy.hidden = true;
  const issue = action(t("QR 발급 / 재발급"), async () => {
    if (!api) return;
    const result = await api.createPairing(signal); if (destroyed) return;
    const svg = safePairingSVG(doc, result.qr_svg);
    qr.firstChild?.remove(); qr.append(svg); pair = result;
    uri.value = result.pair_uri; uri.hidden = false; copy.hidden = false; qr.hidden = false; countdownTick();
  }, "rc-primary");
  pairing.append(countdown, qr, uri, copy, issue);
  const devicesCard = card(t("페어링된 기기")); const devices = el(doc, "div", "rc-serve-devices"); devicesCard.append(devices);
  const sessionCard = card(t("이 PC 세션 원격 노출")); const sessions = el(doc, "div", "rc-serve-sessions"); sessionCard.append(sessions);
  if (!api) { start.disabled = true; issue.disabled = true; setText(progress, t("이 PC 연결을 사용할 수 없습니다")); }
  function stopTick() { if (tick !== undefined) globalThis.clearTimeout(tick); tick = undefined; }
  function countdownTick() {
    stopTick();
    if (!visible || destroyed || doc.hidden || !pair) return;
    const seconds = Math.max(0, Math.ceil((Date.parse(pair.expires_at) - Date.now()) / 1000));
    setText(countdown, `${String(Math.floor(seconds / 60)).padStart(2, "0")}:${String(seconds % 60).padStart(2, "0")}`);
    if (seconds > 0) tick = globalThis.setTimeout(countdownTick, 1000);
    else { qr.hidden = true; uri.hidden = true; copy.hidden = true; }
  }
  doc.addEventListener("visibilitychange", countdownTick, { signal });
  function deploy(status: CFDeployStatus) {
    if (destroyed) return; deployRevision++;
    const steps = ["preflight", "oauth", "deploy", "secret", "verify", "connect"];
    setText(progress, `${steps.map((step) => step === status.step ? `[${step}]` : step).join(" → ")} · ${status.state}`);
    start.disabled = status.state === "running" || !api; cancel.hidden = status.state !== "running"; retry.hidden = status.state !== "failed" && status.state !== "cancelled";
    oauth.hidden = true; copyOAuth.hidden = true;
    if (status.state === "running" && status.step === "oauth" && status.oauth_url) {
      try { const target = new URL(status.oauth_url); if (target.protocol === "https:") { oauth.href = target.href; oauth.hidden = false; copyOAuth.hidden = false; } } catch { /* Invalid URLs stay inert. */ }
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
    if (status.state === "succeeded" && api) run(async () => { const statusView = await api.serveStatus(signal); if (!destroyed) onStatus(statusView); });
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
  const sessionViews = new WeakMap<HTMLElement, { badge: HTMLElement; label: HTMLElement; meta: HTMLElement; toggle: HTMLInputElement; current: ContactSession }>();
  function updateSessions() {
    const entries = broker.listContacts().filter((c) => c.host_id === adapter?.hostId && !stopped(c));
    reconcileKeyedChildren(sessions, entries, (c) => c.session_reply_id, (contact) => {
      const row = el(doc, "div", "rc-serve-session"); const label = el(doc, "label"); const badge = el(doc, "span", "rc-hb"); const text = el(doc, "span", "rc-ab-label");
      const meta = el(doc, "div", "rc-serve-meta"); const toggle = el(doc, "input"); toggle.type = "checkbox"; toggle.setAttribute("role", "switch");
      const view = { badge, label: text, meta, toggle, current: contact }; sessionViews.set(row, view);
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
      label.append(badge, text, toggle); row.append(label, meta); return row;
    }, (row, contact) => {
      const view = sessionViews.get(row)!; view.current = contact; setText(view.badge, harnessShort(contact.harness)); setText(view.label, contact.session_label);
      setText(view.meta, metadata(contact)); view.toggle.checked = contact.binding_mode === "remote_bound";
      view.toggle.setAttribute("aria-label", `${contact.session_label} ${t("원격 노출")}`);
    });
  }
  async function refresh(): Promise<void> {
    if (!api || destroyed) return;
    const [status, paired, directory] = await Promise.all([api.serveStatus(signal), api.listDevices(signal), api.listSessions(signal), refreshDeploy()]);
    if (destroyed) return;
    onStatus(status); if (!url.value) url.value = status.relay_url; if (!name.value) name.value = status.host_name;
    updateDevices(paired.devices);
    await broker.receive(adapter!.hostId, { v: 1, type: "directory_snapshot", entries: directory.entries, ts: new Date().toISOString() });
    updateSessions();
  }
  return { element, refresh, updateSessions,
    setVisible(value: boolean) { visible = value; countdownTick(); if (!value) for (const row of devices.querySelectorAll<HTMLButtonElement>(".rc-hold-btn")) row.dispatchEvent(new Event("blur")); },
    destroy() { destroyed = true; stopTick(); controller.abort(); stop(); cleanups.forEach((fn) => fn()); cleanups.clear(); },
  };
}
