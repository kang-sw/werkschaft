// Option A+ unified central Command Search + Mini-Assistant Chat modal.
// Mounts once in the top-level dashboard document (shell or standalone session),
// registers with window.WsCommandModalOwner, and reuses the shared compact
// composer (.ccomp + WsInput), mini-session iframe (WsMiniFrameBridge), and
// user command cards (WsUcmdCard) with zero copied visual variants.

import {
  parseCommandInput,
  rankQuickMatches,
  stepKeyNavigation,
  createQueryTracker,
  createDraftStore,
  type PrefixKey,
  type RankedQuickMatch,
} from "./lib/command-modal-state.ts";
import {
  createBoardIndexCache,
  buildQuickMatchCandidates,
  queryHelpPrefix,
  queryCommandsPrefix,
  queryBoardPrefix,
  queryJumpPrefix,
  queryConvSearch,
  queryFileFind,
  queryFileContent,
  queryTrackerAndAudit,
  createMiniChatClient,
  type BoardIndexRow,
  type BoardPaletteBridge,
  type CommandResultItem,
  type CoreActionItem,
  type MiniChatState,
  type MiniHarnessSelection,
  type SettingsActionSpec,
  type TrackerSearchHit,
  type UcmdItem,
} from "./lib/command-modal-adapters.ts";
import {
  createModalShell,
  renderQuickStrip,
  renderPrefixResults,
  renderWelcome,
  renderUnavailableBanner,
  renderDigestPreview,
  renderDigestConfirmed,
  renderHarnessPicker,
  type ModalElements,
  type UcmdCardRenderer,
} from "./lib/command-modal-render.ts";

interface CompactComposerInstance {
  el: HTMLElement;
  ta: HTMLTextAreaElement;
  sendBtn: HTMLButtonElement;
  harnessBtn: HTMLButtonElement;
  setRunning(running: boolean): void;
  setSelection(sel: { harness?: string; model?: string; effort?: string }): void;
  setSendDisabled(disabled: boolean): void;
  setPickerOpen(open: boolean): void;
  grow(): void;
  destroy(): void;
}

interface WsInputInstance {
  getValue(): string;
  setValue(val: string): void;
  focus(): void;
  destroy(): void;
}

interface MiniFrameBridgeInstance {
  getMiniRid(): string;
  setMiniRid(nextRid: string): boolean;
  syncTheme(theme: "light" | "dark"): boolean;
  destroy(): void;
}

interface SessionWindowLike extends Window {
  WsBoardPaletteBridge?: BoardPaletteBridge;
  WsUcmdBridge?: {
    list(): UcmdItem[];
    run(item: UcmdItem): void;
    ask(item: UcmdItem): void;
    edit(item: UcmdItem): void;
  };
  WsPreview?: { open(path: string, opts?: { line?: number }): void };
  WsAudit?: { openEvent?(id: string): void; openCall?(id: string): void };
  WsTracker?: {
    searchAll?(query: string, signal?: AbortSignal): Promise<readonly TrackerSearchHit[]>;
    openItem?(store: string, item: string, opts?: { focus?: string }): boolean;
  };
  wsJumpToEntry?(entryId: string): void;
}

interface HostWindow extends Window {
  WsCompactComposer?: {
    create(
      doc: Document,
      opts?: {
        placeholder?: string;
        toolbar?: {
          mic?: boolean;
          harness?: boolean;
          model?: boolean;
          effort?: boolean;
          ctx?: boolean;
          stop?: boolean;
          agents?: boolean;
        };
        onSend?: () => void;
        onStop?: () => void;
        onPick?: (kind: string) => void;
      },
    ): CompactComposerInstance;
  };
  WsInput?: {
    attach(
      el: HTMLTextAreaElement,
      opts?: {
        keymap?: string;
        features?: Record<string, boolean>;
        onBeforeKeyDown?: (ev: KeyboardEvent) => boolean | void;
        onChange?: () => void;
        onSubmit?: () => void;
      },
    ): WsInputInstance;
  };
  WsUcmdCard?: UcmdCardRenderer;
  WsShellHost?: {
    activeLead?(): { rid: string; label: string; win: SessionWindowLike | null };
    navigate?(href: string, entryId?: string): void;
    openSettings?(section?: string, query?: string): void;
    toggleTheme?(): void;
    toggleRail?(): void;
    reloadFrame?(): void;
    goHome?(): void;
  };
  WsSettingsCatalog?: ReadonlyArray<{ key: string; section: string; label?: string; description?: string; surface?: string }>;
  WsCommandModal?: {
    mount(): void;
    open(initialPrefix?: PrefixKey): void;
    toggle(): void;
    close(): void;
    isOpen(): boolean;
    activeLeadRid(): string;
  };
}

function getTr(win: HostWindow): (key: string, ...args: string[]) => string {
  return (key: string, ...args: string[]) => {
    if (typeof win.wsT === "function") return win.wsT(key, ...args);
    return args.length ? `${key}(${args.join(",")})` : key;
  };
}

function resolveLeadFromDOM(win: HostWindow): { rid: string; label: string; win: SessionWindowLike | null } {
  const hostApi = win.WsShellHost;
  if (hostApi && typeof hostApi.activeLead === "function") {
    const info = hostApi.activeLead();
    if (info && info.rid) return info;
  }
  const doc = win.document;
  const activeFrame = doc.querySelector("#frames > iframe.sframe.on") as HTMLIFrameElement | null;
  if (activeFrame) {
    let fWin: SessionWindowLike | null = null;
    let fRid = "";
    let fLabel = "";
    try {
      fWin = activeFrame.contentWindow as SessionWindowLike | null;
      const fDoc = activeFrame.contentDocument;
      fRid = fDoc?.documentElement?.getAttribute("data-rid") || "";
      fLabel = fDoc?.querySelector(".sname .snm")?.textContent?.trim() || "";
    } catch {
      fWin = null;
    }
    if (!fRid) fRid = doc.documentElement.getAttribute("data-rid") || "";
    if (!fLabel) {
      fLabel =
        doc.querySelector(`.rs[data-rid="${fRid}"] .rid`)?.textContent?.trim() ||
        doc.querySelector(".top .sname .snm")?.textContent?.trim() ||
        fRid;
    }
    return { rid: fRid, label: fLabel, win: fWin };
  }
  const ownRid = doc.documentElement.getAttribute("data-rid") || "";
  const ownLabel = doc.querySelector(".sname .snm")?.textContent?.trim() || ownRid;
  return { rid: ownRid, label: ownLabel, win: win as unknown as SessionWindowLike };
}

function defaultSettingsSpecs(tr: (key: string) => string, win: HostWindow): SettingsActionSpec[] {
  const cat = win.WsSettingsCatalog;
  if (Array.isArray(cat) && cat.length > 0) {
    const out: SettingsActionSpec[] = [];
    for (const s of cat) {
      if (!s || !s.key || s.surface === "deprecated" || s.surface === "unimplemented") continue;
      out.push({
        key: s.key,
        section: s.section || "workflow",
        label: s.label ? tr(s.label) : s.key,
        description: s.description ? tr(s.description) : "",
      });
    }
    return out;
  }
  return [
    { key: "settings.workflow", section: "workflow", label: "Workflow settings" },
    { key: "settings.execution", section: "execution", label: "Execution & Harnesses" },
    { key: "settings.appearance", section: "appearance", label: "Appearance & Fonts" },
    { key: "settings.tiers", section: "tiers", label: "Tier Routing" },
    { key: "settings.account", section: "account", label: "Account & Providers" },
    { key: "settings.voice", section: "voice", label: "Voice Input" },
    { key: "settings.companion", section: "companion", label: "Companion" },
    { key: "settings.adapters", section: "adapters", label: "Adapters & Dashboard" },
  ];
}

function buildCoreActions(tr: (key: string) => string): CoreActionItem[] {
  return [
    { id: "theme", title: tr("js.cq.action.theme"), subtitle: tr("js.cq.action.theme.sub"), keywords: "theme dark light" },
    { id: "settings", title: tr("js.cq.action.settings"), subtitle: tr("js.cq.action.settings.sub"), keywords: "settings config preferences" },
    { id: "rail", title: tr("js.cq.action.rail"), subtitle: tr("js.cq.action.rail.sub"), keywords: "rail sidebar toggle" },
    { id: "reload", title: tr("js.cq.action.reload"), subtitle: tr("js.cq.action.reload.sub"), keywords: "reload refresh frame" },
    { id: "home", title: tr("js.cq.action.home"), subtitle: tr("js.cq.action.home.sub"), keywords: "home index sessions" },
  ];
}

export function installCommandModal(win: HostWindow = window as unknown as HostWindow): void {
  const doc = win.document;
  if (!doc || !doc.documentElement) return;
  if (doc.documentElement.hasAttribute("data-frame") || doc.documentElement.hasAttribute("data-compact")) {
    return;
  }
  if (win.WsCommandModal) return;

  const tr = getTr(win);
  const fetchFn = win.fetch.bind(win);
  const miniClient = createMiniChatClient(fetchFn);
  const boardCache = createBoardIndexCache();
  const queryTracker = createQueryTracker();
  const draftStore = createDraftStore(safeLocalStorage(win));

  let els: ModalElements | null = null;
  let composer: CompactComposerInstance | null = null;
  let wsInput: WsInputInstance | null = null;
  let miniBridge: MiniFrameBridgeInstance | null = null;

  let openState = false;
  let pickerOpen = false;
  let digestPreviewOpen = false;
  let digestSending = false;
  let digestError = "";
  let digestDraft = "";
  let digestReqSeq = 0;
  let chatError = "";
  let priorFocus: HTMLElement | null = null;

  let activeLeadRid = "";
  let activeLeadLabel = "";
  let activeSessionWin: SessionWindowLike | null = null;
  let miniState: MiniChatState | null = null;
  let miniStateGen = 0;
  let cachedUcmds: UcmdItem[] = [];
  let ucmdLeadRid = "";

  let selectedIndex = -1;
  let quickMatches: RankedQuickMatch[] = [];
  let prefixItems: CommandResultItem[] = [];
  let asyncTimer: number | null = null;

  function safeLocalStorage(w: Window): Storage | null {
    try {
      return w.localStorage;
    } catch {
      return null;
    }
  }

  function currentTheme(): "light" | "dark" {
    return doc.documentElement.getAttribute("data-theme") === "light" ? "light" : "dark";
  }

  function inputValue(): string {
    if (wsInput) return wsInput.getValue();
    return composer?.ta.value ?? "";
  }

  function setInputValue(val: string, persist = true): void {
    if (wsInput) wsInput.setValue(val);
    else if (composer) {
      composer.ta.value = val;
      composer.grow();
    }
    if (persist && activeLeadRid) draftStore.saveDraft(activeLeadRid, val);
  }

  function announce(msg: string): void {
    if (els) els.statusLive.textContent = msg;
  }

  function closePicker(): boolean {
    if (!pickerOpen) return false;
    pickerOpen = false;
    if (els) els.pickerHost.hidden = true;
    composer?.setPickerOpen(false);
    return true;
  }

  function openPicker(): void {
    if (!els || !miniState || miniState.unsupported) return;
    pickerOpen = true;
    els.pickerHost.hidden = false;
    composer?.setPickerOpen(true);
    renderHarnessPicker(els, {
      state: miniState,
      tr,
      onSelect: (sel) => void applyHarnessSelection(sel),
      onClose: () => {
        closePicker();
      },
    });
  }

  function syncComposerFromState(): void {
    if (!composer) return;
    // The daemon's active flag describes a turn; running describes a retained
    // provider process, which can stay alive while its transcript is idle.
    const running = Boolean(miniState?.active);
    composer.setRunning(running);
    const hasLead = Boolean(activeLeadRid);
    const parsed = parseCommandInput(inputValue());
    composer.setSendDisabled(parsed.mode === "hybrid" && (!hasLead || Boolean(miniState?.unsupported)));
    const sel = miniState?.resolved;
    composer.setSelection({
      harness: sel?.harness || "",
      model: sel?.model || (!miniState?.explicit?.harness && sel?.harness ? tr("js.cq.harness.auto_badge") : ""),
      effort: sel?.effort || "",
    });
    if (els) {
      els.digestBtn.hidden = !activeLeadRid || !miniState?.mini_reply_id || Boolean(miniState?.unsupported);
    }
  }

  function syncChatStageVisibility(): void {
    if (!els) return;
    const hasActiveFrame = Boolean(miniState?.mini_reply_id && !miniState?.unsupported);
    els.welcomeHost.hidden = hasActiveFrame;
    els.frameHost.hidden = !hasActiveFrame;
    if (!hasActiveFrame) {
      renderWelcome(els, tr, Boolean(activeLeadRid), Boolean(miniState?.unsupported), (prefix) => {
        setInputValue(prefix);
        handleInputChange();
        composer?.ta.focus();
      });
    }
    renderUnavailableBanner(els, miniState?.unavailable, tr, () => openPicker(), chatError, () => {
      chatError = "";
      syncChatStageVisibility();
    });
  }

  function destroyMiniBridge(): void {
    if (miniBridge) {
      miniBridge.destroy();
      miniBridge = null;
    }
  }

  function ensureMiniBridge(miniRid: string): void {
    if (!els || !miniRid || !win.WsMiniFrameBridge || typeof win.WsMiniFrameBridge.createMiniFrameBridge !== "function") {
      return;
    }
    if (!miniBridge) {
      miniBridge = win.WsMiniFrameBridge.createMiniFrameBridge({
        host: els.frameHost,
        miniRid,
        win,
        isActive: () => openState,
        closePicker: () => closePicker(),
        onState: (msg) => {
          if (miniState && typeof msg.running === "boolean") {
            miniState = { ...miniState, active: msg.running };
            syncComposerFromState();
          }
        },
        onTurnSettled: () => {
          if (activeLeadRid) void refreshMiniStateForLead(activeLeadRid);
        },
        onDigestSent: (msg) => {
          // Confirmed only when bridge explicitly reports ok === true.
          if (msg && msg.ok === true && els) {
            renderDigestConfirmed(els, { to: msg.to, sent_at: msg.at }, tr, () => {
              if (els) renderDigestConfirmed(els, null, tr, () => {});
            });
            announce(tr("js.cq.digest.sent"));
          }
        },
        onShortcut: (msg) => {
          if (msg.mode === "open") open();
          else toggle();
        },
        onEscape: () => handleEscape(),
      });
    } else if (miniBridge.getMiniRid() !== miniRid) {
      miniBridge.setMiniRid(miniRid);
    }
    miniBridge.syncTheme(currentTheme());
  }

  function applyMiniState(next: MiniChatState | null): void {
    miniState = next;
    syncComposerFromState();
    syncChatStageVisibility();
    if (next && next.mini_reply_id && !next.unsupported) {
      ensureMiniBridge(next.mini_reply_id);
    } else {
      destroyMiniBridge();
    }
  }

  async function refreshMiniStateForLead(leadRid: string): Promise<void> {
    const gen = ++miniStateGen;
    if (!leadRid) {
      applyMiniState(null);
      return;
    }
    try {
      const state = await miniClient.getState(leadRid);
      if (leadRid !== activeLeadRid || gen !== miniStateGen) return;
      applyMiniState(state);
    } catch {
      if (leadRid !== activeLeadRid || gen !== miniStateGen) return;
      applyMiniState(null);
    }
  }

  async function loadUcmdsForLead(leadRid: string): Promise<void> {
    if (!leadRid) {
      cachedUcmds = [];
      ucmdLeadRid = "";
      return;
    }
    if (ucmdLeadRid === leadRid && cachedUcmds.length > 0) return;
    const bridgeList = activeSessionWin?.WsUcmdBridge?.list?.();
    if (Array.isArray(bridgeList) && bridgeList.length > 0) {
      cachedUcmds = bridgeList;
      ucmdLeadRid = leadRid;
      return;
    }
    try {
      const resp = await fetchFn(`/s/${encodeURIComponent(leadRid)}/user-commands`, {
        credentials: "same-origin",
        cache: "no-store",
      });
      if (!resp.ok || leadRid !== activeLeadRid) return;
      const data = (await resp.json()) as { commands?: UcmdItem[] };
      if (leadRid !== activeLeadRid) return;
      cachedUcmds = Array.isArray(data?.commands) ? data.commands : [];
      ucmdLeadRid = leadRid;
      if (openState) handleInputChange();
    } catch {
      // Leave cached list empty on failure.
    }
  }

  async function applyHarnessSelection(sel: MiniHarnessSelection): Promise<void> {
    if (!activeLeadRid || !els) return;
    const lead = activeLeadRid;
    miniStateGen++;
    const res = await miniClient.setHarness(lead, sel);
    if (lead !== activeLeadRid) return;
    if (res.ok && res.state) {
      chatError = "";
      applyMiniState(res.state);
      closePicker();
      return;
    }
    // 503 preserves prior server choice; surface structured error inside picker.
    if (miniState) {
      renderHarnessPicker(els, {
        state: miniState,
        tr,
        errorText: res.unavailable?.message || res.error || tr("js.cq.error"),
        onSelect: (nextSel) => void applyHarnessSelection(nextSel),
        onClose: () => {
          closePicker();
        },
      });
    }
  }

  function fallbackMiniState(lead: string): MiniChatState {
    return {
      lead_reply_id: lead,
      mini_reply_id: "",
      iframe_url: "",
      active: false,
      running: false,
    };
  }

  function restoreSubmittedPrompt(lead: string, prompt: string): void {
    if (lead === activeLeadRid && !inputValue()) {
      setInputValue(prompt);
      handleInputChange();
    }
  }

  function showSendFailure(
    lead: string,
    prompt: string,
    res: { unavailable?: MiniChatState["unavailable"]; error?: string },
  ): void {
    restoreSubmittedPrompt(lead, prompt);
    if (lead !== activeLeadRid) return;
    if (res.unavailable) {
      chatError = "";
      applyMiniState({ ...(miniState ?? fallbackMiniState(lead)), unavailable: res.unavailable });
      announce(res.unavailable.message);
      return;
    }
    chatError = res.error || tr("js.cq.error");
    syncChatStageVisibility();
    announce(chatError);
  }

  async function submitChatPrompt(prompt: string): Promise<void> {
    if (!activeLeadRid || !prompt.trim() || miniState?.unsupported) return;
    const lead = activeLeadRid;
    miniStateGen++;
    chatError = "";
    syncChatStageVisibility();
    // Retain persisted draft until admission succeeds; clear only visible input
    // so newer typing stays detectable and is never overwritten on failure.
    draftStore.saveDraft(lead, prompt);
    setInputValue("", false);
    handleInputChange(true);

    try {
      if (!miniState?.mini_reply_id) {
        miniStateGen++;
        const ensured = await miniClient.ensure(lead);
        if (!ensured.ok) {
          showSendFailure(lead, prompt, ensured);
          return;
        }
        if (lead !== activeLeadRid) return;
        if (ensured.state) applyMiniState(ensured.state);
      }

      miniStateGen++;
      const sent = await miniClient.send(lead, prompt);
      if (!sent.ok) {
        showSendFailure(lead, prompt, sent);
        return;
      }
      if (draftStore.loadDraft(lead) === prompt) {
        draftStore.clearDraft(lead);
      }
      if (lead !== activeLeadRid) return;
      chatError = "";
      if (sent.state) applyMiniState(sent.state);
      else void refreshMiniStateForLead(lead);
    } catch (err) {
      const msg = err instanceof Error && err.message ? err.message : "";
      showSendFailure(lead, prompt, { error: msg });
    }
  }

  async function stopMiniRun(): Promise<void> {
    if (!activeLeadRid) return;
    const lead = activeLeadRid;
    miniStateGen++;
    const res = await miniClient.stop(lead);
    if (lead === activeLeadRid && res.ok && res.state) {
      applyMiniState(res.state);
    }
  }

  async function openDigestPreview(): Promise<void> {
    if (!els || !activeLeadRid) return;
    digestPreviewOpen = true;
    digestSending = false;
    digestError = "";
    const lead = activeLeadRid;
    const seq = ++digestReqSeq;
    renderDigestPreview(els, {
      initialText: digestDraft,
      sending: false,
      errorText: "",
      tr,
      onSend: (text) => void sendDigest(text),
      onCancel: () => closeDigestPreview(),
    });
    if (!digestDraft) {
      const hist = await miniClient.getHistory(lead);
      if (lead !== activeLeadRid || !digestPreviewOpen || seq !== digestReqSeq) return;
      const typed = els.digestHost.querySelector<HTMLTextAreaElement>(".cq-digest-input")?.value ?? "";
      if (typed) return;
      const lastAssistant = [...hist.messages].reverse().find(
        (m) => (m.kind === "reply" || m.kind === "assistant") && m.preview,
      );
      if (lastAssistant) {
        digestDraft = lastAssistant.preview;
        renderDigestPreview(els, {
          initialText: digestDraft,
          sending: false,
          errorText: "",
          tr,
          onSend: (text) => void sendDigest(text),
          onCancel: () => closeDigestPreview(),
        });
      }
    }
  }

  function closeDigestPreview(): void {
    digestReqSeq++;
    digestPreviewOpen = false;
    digestSending = false;
    digestError = "";
    digestDraft = "";
    if (els) renderDigestPreview(els, null);
  }

  async function sendDigest(content: string): Promise<void> {
    if (!els || !activeLeadRid) return;
    const trimmed = content.trim();
    digestDraft = trimmed;
    if (!trimmed) {
      digestError = tr("js.cq.digest.empty");
      renderDigestPreview(els, {
        initialText: content,
        sending: false,
        errorText: digestError,
        tr,
        onSend: (t) => void sendDigest(t),
        onCancel: () => closeDigestPreview(),
      });
      return;
    }
    const lead = activeLeadRid;
    digestSending = true;
    digestError = "";
    renderDigestPreview(els, {
      initialText: trimmed,
      sending: true,
      errorText: "",
      tr,
      onSend: (t) => void sendDigest(t),
      onCancel: () => closeDigestPreview(),
    });

    const res = await miniClient.sendDigest(lead, trimmed);
    if (lead !== activeLeadRid) return;
    digestSending = false;
    // Render sent-confirmation card ONLY after confirmed HTTP 200 { ok: true }.
    if (res.ok) {
      digestDraft = "";
      closeDigestPreview();
      renderDigestConfirmed(els, { to: res.to, sent_at: res.sent_at }, tr, () => {
        if (els) renderDigestConfirmed(els, null, tr, () => {});
      });
      announce(tr("js.cq.digest.sent"));
    } else {
      digestError = res.error || tr("js.cq.error");
      renderDigestPreview(els, {
        initialText: trimmed,
        sending: false,
        errorText: digestError,
        tr,
        onSend: (t) => void sendDigest(t),
        onCancel: () => closeDigestPreview(),
      });
    }
  }

  function executeBoardPick(row: BoardIndexRow): void {
    close();
    if (row.kind === "session" && row.href) {
      navigateTo(row.href);
      return;
    }
    activeSessionWin?.WsBoardPaletteBridge?.pick(row, { keep: false });
  }

  function navigateTo(href: string, entryId?: string): void {
    const hostApi = win.WsShellHost;
    if (hostApi && typeof hostApi.navigate === "function") {
      hostApi.navigate(href, entryId);
      return;
    }
    const dest = entryId ? `${href}#${encodeURIComponent(entryId)}` : href;
    win.location.assign(dest);
  }

  function executeCoreAction(id: string): void {
    close();
    const hostApi = win.WsShellHost;
    if (id === "theme") hostApi?.toggleTheme?.();
    else if (id === "settings") hostApi?.openSettings?.();
    else if (id === "rail") hostApi?.toggleRail?.();
    else if (id === "reload") hostApi?.reloadFrame?.();
    else if (id === "home") hostApi?.goHome?.();
  }

  function executeSetting(spec: SettingsActionSpec): void {
    close();
    const hostApi = win.WsShellHost;
    if (hostApi && typeof hostApi.openSettings === "function") {
      hostApi.openSettings(spec.section, spec.key);
    } else {
      win.location.assign(`/settings?section=${encodeURIComponent(spec.section)}`);
    }
  }

  function executeUcmd(action: "run" | "ask" | "edit", item: UcmdItem): void {
    const bridge = activeSessionWin?.WsUcmdBridge;
    close();
    if (!bridge) return;
    if (action === "run") bridge.run(item);
    else if (action === "ask") bridge.ask(item);
    else bridge.edit(item);
  }

  function executeQuickMatch(index: number): void {
    const m = quickMatches[index];
    if (!m) return;
    if (m.kind.startsWith("board-") || m.kind === "session") {
      executeBoardPick(m.payload as BoardIndexRow);
    } else if (m.kind === "setting") {
      executeSetting(m.payload as SettingsActionSpec);
    } else if (m.kind === "command") {
      const payload = m.payload as UcmdItem | CoreActionItem;
      if ("line" in payload) executeUcmd("run", payload);
      else executeCoreAction(payload.id);
    }
  }

  function executePrefixResult(index: number): void {
    const item = prefixItems[index];
    if (!item) return;
    if (item.insertPrefix) {
      setInputValue(item.insertPrefix);
      handleInputChange();
      composer?.ta.focus();
      return;
    }
    if (item.boardRow) {
      executeBoardPick(item.boardRow);
      return;
    }
    if (item.ucmd) {
      executeUcmd("run", item.ucmd);
      return;
    }
    if (item.coreActionId) {
      executeCoreAction(item.coreActionId);
      return;
    }
    if (item.setting) {
      executeSetting(item.setting);
      return;
    }
    if (item.convHit) {
      const hit = item.convHit;
      close();
      if (hit.session_id === activeLeadRid && activeSessionWin?.wsJumpToEntry) {
        activeSessionWin.wsJumpToEntry(hit.entry_id);
      } else {
        navigateTo(`/s/${encodeURIComponent(hit.session_id)}`, hit.entry_id);
      }
      return;
    }
    if (item.filePath) {
      close();
      activeSessionWin?.WsPreview?.open(item.filePath, item.fileLine ? { line: item.fileLine } : undefined);
      return;
    }
    if (item.auditHit) {
      close();
      if (item.auditHit.event_id && activeSessionWin?.WsAudit?.openEvent) {
        activeSessionWin.WsAudit.openEvent(item.auditHit.event_id);
      } else if (item.auditHit.call_id && activeSessionWin?.WsAudit?.openCall) {
        activeSessionWin.WsAudit.openCall(item.auditHit.call_id);
      }
      return;
    }
    if (item.trackerHit) {
      close();
      const th = item.trackerHit;
      activeSessionWin?.WsTracker?.openItem?.(th.store, th.item, th.comment ? { focus: th.comment } : undefined);
    }
  }

  function renderCurrentPrefix(prefix: PrefixKey, loading: boolean, errorText: string, emptyText: string): void {
    if (!els) return;
    renderPrefixResults(els, {
      prefix,
      items: prefixItems,
      selectedIndex,
      loading,
      errorText,
      emptyText,
      tr,
      ucmdCard: win.WsUcmdCard ?? null,
      onPick: (i) => executePrefixResult(i),
      onUcmdRun: (u) => executeUcmd("run", u),
      onUcmdAsk: (u) => executeUcmd("ask", u),
      onUcmdEdit: (u) => executeUcmd("edit", u),
    });
  }

  function handleInputChange(skipDraftSave = false): void {
    if (!els) return;
    const raw = inputValue();
    if (!skipDraftSave && activeLeadRid) draftStore.saveDraft(activeLeadRid, raw);

    if (asyncTimer !== null) {
      win.clearTimeout(asyncTimer);
      asyncTimer = null;
    }
    queryTracker.cancel();

    const parsed = parseCommandInput(raw);
    selectedIndex = -1;
    syncComposerFromState();

    // Non-destructive mode switching: hide chat stage when prefix is active,
    // keeping the mini-session iframe mounted and live.
    if (parsed.mode === "hybrid") {
      els.chatStage.hidden = false;
      els.prefixStage.hidden = true;
      prefixItems = [];

      const boardRows = boardCache.get(activeLeadRid);
      const settings = defaultSettingsSpecs(tr, win);
      const coreActions = buildCoreActions(tr);
      const candidates = buildQuickMatchCandidates(boardRows, cachedUcmds, settings, coreActions);
      quickMatches = rankQuickMatches(parsed.query, candidates, 4);
      renderQuickStrip(els, quickMatches, selectedIndex, (i) => executeQuickMatch(i), win.WsUcmdCard);
      return;
    }

    // Prefix mode: hide chat stage & quick strip, show full-body prefix results.
    els.chatStage.hidden = true;
    els.quickStrip.hidden = true;
    els.prefixStage.hidden = false;
    quickMatches = [];

    const prefix = parsed.prefix as PrefixKey;
    const q = parsed.query;

    if (prefix === "?") {
      prefixItems = queryHelpPrefix(q, tr);
      renderCurrentPrefix(prefix, false, "", tr("js.cq.empty.results"));
      return;
    }
    if (prefix === ">") {
      prefixItems = queryCommandsPrefix(q, cachedUcmds, defaultSettingsSpecs(tr, win), buildCoreActions(tr));
      renderCurrentPrefix(prefix, false, "", tr("js.cq.empty.results"));
      return;
    }
    if (prefix === "@") {
      const rows = boardCache.get(activeLeadRid);
      prefixItems = queryBoardPrefix(q, rows);
      renderCurrentPrefix(prefix, false, "", activeLeadRid ? tr("js.cq.empty.results") : tr("js.cq.empty.lead"));
      return;
    }
    if (prefix === ":") {
      const rows = boardCache.get(activeLeadRid);
      prefixItems = queryJumpPrefix(q, rows);
      renderCurrentPrefix(prefix, false, "", activeLeadRid ? tr("js.cq.empty.results") : tr("js.cq.empty.lead"));
      return;
    }

    // Async prefixes (#, /, ", !) use monotonic query sequence + AbortController.
    if (!q && prefix !== "!") {
      prefixItems = [];
      renderCurrentPrefix(prefix, false, "", tr("js.cq.empty.query"));
      return;
    }
    if ((prefix === "/" || prefix === '"') && !activeLeadRid) {
      prefixItems = [];
      renderCurrentPrefix(prefix, false, "", tr("js.cq.empty.lead"));
      return;
    }

    const token = queryTracker.begin();
    prefixItems = [];
    renderCurrentPrefix(prefix, true, "", "");

    asyncTimer = win.setTimeout(() => {
      asyncTimer = null;
      if (!token.isCurrent()) return;
      void runAsyncPrefix(prefix, q, token);
    }, 110);
  }

  async function runAsyncPrefix(
    prefix: PrefixKey,
    q: string,
    token: { signal: AbortSignal; isCurrent(): boolean },
  ): Promise<void> {
    try {
      let items: CommandResultItem[] = [];
      if (prefix === "#") {
        const res = await queryConvSearch(q, fetchFn, token.signal);
        items = res.items;
      } else if (prefix === "/") {
        items = await queryFileFind(activeLeadRid, q, fetchFn, token.signal);
      } else if (prefix === '"') {
        const res = await queryFileContent(activeLeadRid, q, fetchFn, token.signal);
        items = res.items;
      } else if (prefix === "!") {
        const trackerFn = activeSessionWin?.WsTracker?.searchAll
          ? (tq: string, sig?: AbortSignal) => activeSessionWin!.WsTracker!.searchAll!(tq, sig)
          : null;
        items = await queryTrackerAndAudit(activeLeadRid, q, fetchFn, trackerFn, token.signal);
      }
      if (!token.isCurrent()) return;
      prefixItems = items;
      selectedIndex = -1;
      renderCurrentPrefix(prefix, false, "", tr("js.cq.empty.results"));
    } catch (err) {
      if (!token.isCurrent()) return;
      if (err instanceof DOMException && err.name === "AbortError") return;
      prefixItems = [];
      renderCurrentPrefix(prefix, false, tr("js.cq.error"), "");
    }
  }

  function handleEscape(): void {
    const res = win.WsMiniFrameBridge?.handleCommandModalEscape({
      broker: win.WsOverlayBroker ?? null,
      closePicker: () => {
        if (closePicker()) return true;
        if (digestPreviewOpen) {
          closeDigestPreview();
          return true;
        }
        return false;
      },
      closeModal: () => close(),
    });
    if (!res || res === "none") close();
  }

  function ensureMounted(): void {
    if (els) return;
    els = createModalShell(doc, tr);

    els.closeBtn.addEventListener("click", () => close());
    for (const chip of els.dialog.querySelectorAll<HTMLButtonElement>("[data-cq-prefix]")) {
      chip.addEventListener("click", () => {
        setInputValue(chip.dataset.cqPrefix || "");
        handleInputChange();
        composer?.ta.focus();
      });
    }
    els.digestBtn.addEventListener("click", () => {
      if (digestPreviewOpen) closeDigestPreview();
      else void openDigestPreview();
    });
    els.backdrop.addEventListener("click", (ev) => {
      if (ev.target === els?.backdrop) close();
    });

    // Focus trap inside modal + Escape handling.
    els.dialog.addEventListener("keydown", (ev) => {
      if (ev.key === "Escape") {
        ev.preventDefault();
        ev.stopPropagation();
        handleEscape();
        return;
      }
      if (ev.key === "Tab") {
        const focusables = Array.from(
          els!.dialog.querySelectorAll<HTMLElement>(
            'button:not([disabled]):not([hidden]), textarea:not([disabled]), select:not([disabled]), input:not([disabled]), [contenteditable="true"], [tabindex]:not([tabindex="-1"])',
          ),
        ).filter((n) => !n.closest("[hidden]") && n.getClientRects().length > 0);
        if (focusables.length === 0) return;
        const first = focusables[0]!;
        const last = focusables[focusables.length - 1]!;
        if (ev.shiftKey && doc.activeElement === first) {
          ev.preventDefault();
          last.focus();
        } else if (!ev.shiftKey && doc.activeElement === last) {
          ev.preventDefault();
          first.focus();
        }
      }
    });

    // Mount Contract 1: shared WsCompactComposer + WsInput.attach.
    if (win.WsCompactComposer && typeof win.WsCompactComposer.create === "function") {
      composer = win.WsCompactComposer.create(doc, {
        placeholder: tr("js.cq.input.placeholder"),
        toolbar: { stop: true },
        onSend: () => {
          const parsed = parseCommandInput(inputValue());
          if (parsed.mode === "hybrid") void submitChatPrompt(parsed.query);
          else if (prefixItems.length > 0) executePrefixResult(selectedIndex >= 0 ? selectedIndex : 0);
        },
        onStop: () => void stopMiniRun(),
        onPick: () => {
          if (pickerOpen) closePicker();
          else openPicker();
        },
      });
      els.composerSlot.append(composer.el);

      const onBeforeKeyDown = (ev: KeyboardEvent): boolean | void => {
        if (ev.isComposing || ev.keyCode === 229) return;
        if (ev.key === "Escape") {
          ev.preventDefault();
          ev.stopPropagation();
          handleEscape();
          return true;
        }
        if (ev.key === "ArrowDown" || ev.key === "ArrowUp" || (ev.key === "Enter" && !ev.shiftKey && !ev.ctrlKey && !ev.metaKey && !ev.altKey)) {
          const parsed = parseCommandInput(inputValue());
          const count = parsed.mode === "hybrid" ? quickMatches.length : prefixItems.length;
          const out = stepKeyNavigation({
            mode: parsed.mode,
            selectedIndex,
            itemCount: count,
            key: ev.key,
            text: parsed.query,
          });
          if (!out.handled) return;
          ev.preventDefault();
          ev.stopPropagation();
          selectedIndex = out.selectedIndex;
          if (out.action === "move") {
            if (parsed.mode === "hybrid") renderQuickStrip(els!, quickMatches, selectedIndex, (i) => executeQuickMatch(i), win.WsUcmdCard);
            else renderCurrentPrefix(parsed.prefix as PrefixKey, false, "", tr("js.cq.empty.results"));
          } else if (out.action === "submit-chat") {
            void submitChatPrompt(out.text);
          } else if (out.action === "pick-quick") {
            executeQuickMatch(out.index);
          } else if (out.action === "pick-result") {
            executePrefixResult(out.index);
          }
          return true;
        }
      };

      if (win.WsInput && typeof win.WsInput.attach === "function") {
        wsInput = win.WsInput.attach(composer.ta, {
          keymap: "enter-send",
          features: { markdown: false, mentions: false, topics: false, slash: false },
          onBeforeKeyDown,
          onChange: () => handleInputChange(),
          onSubmit: () => {
            const parsed = parseCommandInput(inputValue());
            if (parsed.mode === "hybrid") void submitChatPrompt(parsed.query);
            else if (prefixItems.length > 0) executePrefixResult(selectedIndex >= 0 ? selectedIndex : 0);
          },
        });
      } else {
        composer.ta.addEventListener("keydown", onBeforeKeyDown);
        composer.ta.addEventListener("input", () => handleInputChange());
      }
    }
  }

  function syncLeadContext(): void {
    const resolved = resolveLeadFromDOM(win);
    const changed = resolved.rid !== activeLeadRid;
    activeLeadRid = resolved.rid;
    activeLeadLabel = resolved.label || resolved.rid;
    activeSessionWin = resolved.win;

    if (els) {
      els.leadBadge.textContent = activeLeadLabel || tr("js.cq.lead.none");
    }

    if (changed) {
      miniStateGen++;
      chatError = "";
      digestDraft = "";
      closePicker();
      closeDigestPreview();
      if (els) renderDigestConfirmed(els, null, tr, () => {});
      destroyMiniBridge();
      miniState = null;
      cachedUcmds = [];
      ucmdLeadRid = "";
      setInputValue(activeLeadRid ? draftStore.loadDraft(activeLeadRid) : "");
    }
  }

  function open(initialPrefix?: PrefixKey): void {
    ensureMounted();
    if (!els) return;
    if (!openState) {
      priorFocus = doc.activeElement as HTMLElement | null;
    }
    syncLeadContext();
    miniStateGen++;
    openState = true;
    els.backdrop.hidden = false;
    doc.documentElement.setAttribute("data-cq-open", "1");

    const trigger = doc.getElementById("tkqs");
    if (trigger) trigger.setAttribute("aria-expanded", "true");

    if (initialPrefix) {
      setInputValue(initialPrefix);
    }

    // Active Obligation #1: run full-history board hydration once per open per
    // lead/epoch, updating quick matches / @ / : as older pages finish loading.
    if (activeLeadRid && activeSessionWin?.WsBoardPaletteBridge) {
      const lead = activeLeadRid;
      void boardCache.ensureHydrated(lead, activeSessionWin.WsBoardPaletteBridge, () => {
        if (openState && lead === activeLeadRid) handleInputChange();
      });
    }
    if (activeLeadRid) {
      void refreshMiniStateForLead(activeLeadRid);
      void loadUcmdsForLead(activeLeadRid);
    } else {
      applyMiniState(null);
    }

    handleInputChange();
    composer?.ta.focus();
  }

  function close(): void {
    if (!openState || !els) return;
    miniStateGen++;
    openState = false;
    closePicker();
    closeDigestPreview();
    queryTracker.cancel();
    if (asyncTimer !== null) {
      win.clearTimeout(asyncTimer);
      asyncTimer = null;
    }
    els.backdrop.hidden = true;
    doc.documentElement.removeAttribute("data-cq-open");

    const trigger = doc.getElementById("tkqs");
    if (trigger) trigger.setAttribute("aria-expanded", "false");

    if (priorFocus && priorFocus.isConnected && typeof priorFocus.focus === "function") {
      try {
        priorFocus.focus();
      } catch {
        // Ignore unfocusable elements.
      }
    }
    priorFocus = null;
  }

  function toggle(): void {
    if (openState) close();
    else open();
  }

  function isOpen(): boolean {
    return openState;
  }

  const api = {
    mount: ensureMounted,
    open,
    toggle,
    close,
    isOpen,
    activeLeadRid: () => activeLeadRid,
  };

  win.WsCommandModal = api;
  win.WsCommandModalOwner?.registerHandler({ open: () => open(), toggle, close, isOpen });
}

if (typeof window !== "undefined") {
  installCommandModal(window as unknown as HostWindow);
}
