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
  canResetMiniChat,
  createBridgeEventHold,
  type BridgeCallbackHost,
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
} from "./lib/command-modal-render.ts";
import {
  buildCoreActions,
  defaultSettingsSpecs,
  getCommandModalOwner,
  getMiniFrameBridge,
  getOverlayBroker,
  getTr,
  resolveLeadFromDOM,
  type CompactComposerInstance,
  type HostWindow,
  type MiniFrameBridgeInstance,
  type SessionWindowLike,
  type WsInputInstance,
} from "./lib/command-modal-host.ts";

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
  const bridgeHold = createBridgeEventHold();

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
  let resetPending = false;
  let pendingChatOps = 0;
  let priorFocus: HTMLElement | null = null;

  let activeLeadRid = "";
  let activeLeadLabel = "";
  let activeSessionWin: SessionWindowLike | null = null;
  let miniState: MiniChatState | null = null;
  let miniStateGen = 0;
  // Selection freshness is independent of bridge-only activity updates.
  let miniSelectionGen = 0;
  let miniResetEpoch = 0;
  let miniResetSeq = 0;
  let miniBridgeSeq = 0;
  let resetSettlement: { promise: Promise<void>; resolve: () => void } | null = null;
  let cachedUcmds: UcmdItem[] = [];
  let ucmdLeadRid = "";

  let selectedIndex = -1;
  let quickMatches: RankedQuickMatch[] = [];
  let prefixItems: CommandResultItem[] = [];
  let asyncTimer: number | null = null;
  let localTimer: number | null = null;
  let localSeq = 0;
  let pendingLocal: (() => void) | null = null;
  let composing = false;
  let draftTimer: number | null = null;
  let pendingDraft: { lead: string; value: string } | null = null;
  let settingsCache: SettingsActionSpec[] | null = null;
  let coreCache: CoreActionItem[] | null = null;
  let candidateCache: ReturnType<typeof buildQuickMatchCandidates> | null = null;
  const emptyBoardRows: readonly BoardIndexRow[] = [];
  let candidateRows: readonly BoardIndexRow[] | null = null;
  let candidateCommands: UcmdItem[] | null = null;
  let quickSignature = "";
  let loadingPrefix: PrefixKey | null = null;

  function discardDraft(): void {
    if (draftTimer !== null) win.clearTimeout(draftTimer);
    draftTimer = null;
    pendingDraft = null;
  }

  function flushDraft(): void {
    if (draftTimer !== null) win.clearTimeout(draftTimer);
    draftTimer = null;
    if (pendingDraft) draftStore.saveDraft(pendingDraft.lead, pendingDraft.value);
    pendingDraft = null;
  }

  function scheduleDraft(value: string): void {
    if (!activeLeadRid) return;
    pendingDraft = { lead: activeLeadRid, value };
    if (draftTimer !== null) win.clearTimeout(draftTimer);
    draftTimer = win.setTimeout(flushDraft, 250);
  }

  function cancelLocal(): void {
    localSeq++;
    if (localTimer !== null) win.clearTimeout(localTimer);
    localTimer = null;
    pendingLocal = null;
  }

  function flushLocal(): void {
    const work = pendingLocal;
    cancelLocal();
    work?.();
  }

  win.addEventListener("pagehide", flushDraft);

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
    if (persist) scheduleDraft(val);
  }

  function announce(msg: string): void {
    if (els) els.statusLive.textContent = msg;
  }

  function focusInput(): void {
    if (!openState) return;
    if (wsInput && typeof wsInput.focus === "function") {
      wsInput.focus();
      return;
    }
    composer?.ta.focus();
  }

  function isResettable(): boolean {
    return canResetMiniChat({
      hasLead: Boolean(activeLeadRid),
      unsupported: Boolean(miniState?.unsupported),
      resetPending,
      hasMiniSession: Boolean(miniState?.mini_reply_id),
      isActive: Boolean(miniState?.active),
      isRunning: Boolean(miniState?.running),
      hasPendingOp: pendingChatOps > 0,
    });
  }

  function beginPendingReset(): { promise: Promise<void>; resolve: () => void } {
    let resolve!: () => void;
    const promise = new Promise<void>((r) => {
      resolve = r;
    });
    const entry = {
      promise,
      resolve: () => {
        if (resetSettlement === entry) resetSettlement = null;
        resolve();
      },
    };
    resetSettlement = entry;
    return entry;
  }

  function settlePendingReset(): void {
    resetSettlement?.resolve();
  }

  async function waitForPendingReset(): Promise<void> {
    while (resetPending && resetSettlement) {
      await resetSettlement.promise;
    }
  }

  function syncResetButtonState(): void {
    if (!els) return;
    els.resetBtn.disabled = !isResettable();
    if (resetPending) els.resetBtn.setAttribute("aria-busy", "true");
    else els.resetBtn.removeAttribute("aria-busy");
  }

  function showDigestConfirmed(info: { to?: string; sent_at?: string }): void {
    if (!els) return;
    renderDigestConfirmed(els, info, tr, () => clearDigestConfirmed());
  }

  function clearDigestConfirmed(): void {
    if (els) renderDigestConfirmed(els, null, tr, () => {});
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

  function syncComposerFromState(parsed = parseCommandInput(inputValue())): void {
    if (els) {
      els.digestBtn.hidden = !activeLeadRid || !miniState?.mini_reply_id || Boolean(miniState?.unsupported);
      els.digestBtn.disabled = resetPending;
      syncResetButtonState();
    }
    if (!composer) return;
    // The daemon's active flag describes a turn; running describes a retained
    // provider process, which can stay alive while its transcript is idle.
    const running = Boolean(miniState?.active);
    composer.setRunning(running);
    const hasLead = Boolean(activeLeadRid);
    composer.setSendDisabled(resetPending || (parsed.mode === "hybrid" && (!hasLead || Boolean(miniState?.unsupported))));
    const sel = miniState?.resolved;
    composer.setSelection({
      harness: sel?.harness || "",
      model: sel?.model || (!miniState?.explicit?.harness && sel?.harness ? tr("js.cq.harness.auto_badge") : ""),
      effort: sel?.effort || "",
    });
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
        focusInput();
      });
    }
    renderUnavailableBanner(els, miniState?.unavailable, tr, () => openPicker(), chatError, () => {
      chatError = "";
      syncChatStageVisibility();
      syncResetButtonState();
    });
  }

  const bridgeHost: BridgeCallbackHost = {
    isResetPending: () => resetPending,
    isCurrent: (lead, epoch, seq) => seq === miniBridgeSeq && lead === activeLeadRid && epoch === miniResetEpoch,
    isReplayTarget: (lead, epoch) => lead === activeLeadRid && epoch === miniResetEpoch && !resetPending,
    bumpStateGen: () => {
      miniStateGen++;
    },
    applyState: (msg) => {
      if (miniState && typeof msg.running === "boolean") {
        miniState = { ...miniState, active: msg.running };
        syncComposerFromState();
      }
    },
    applyTurnSettled: () => {
      if (miniState?.active) {
        miniState = { ...miniState, active: false };
        syncComposerFromState();
      }
      if (activeLeadRid) void refreshMiniStateForLead(activeLeadRid);
    },
    applyDigestSent: (msg) => {
      // Confirmed only when bridge explicitly reports ok === true.
      if (msg && msg.ok === true && els) {
        showDigestConfirmed({ to: msg.to, sent_at: msg.at });
        announce(tr("js.cq.digest.sent"));
      }
    },
    onShortcut: (msg) => {
      if (msg.mode === "open") open();
      else toggle();
    },
    onEscape: () => handleEscape(),
  };

  function destroyMiniBridge(): void {
    miniBridgeSeq++;
    if (miniBridge) {
      miniBridge.destroy();
      miniBridge = null;
    }
  }

  function ensureMiniBridge(miniRid: string): void {
    const bridgeApi = getMiniFrameBridge(win);
    if (!els || !miniRid || !bridgeApi || typeof bridgeApi.createMiniFrameBridge !== "function") {
      return;
    }
    if (!miniBridge) {
      const cbs = bridgeHold.bind(activeLeadRid, miniResetEpoch, ++miniBridgeSeq, bridgeHost);
      miniBridge = bridgeApi.createMiniFrameBridge({
        host: els.frameHost,
        miniRid,
        win,
        isActive: () => openState,
        closePicker: () => closePicker(),
        ...cbs,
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

  function applyStateSnapshot(lead: string, epoch: number, gen: number, next: MiniChatState | null): boolean {
    if (lead !== activeLeadRid || epoch !== miniResetEpoch || resetPending || gen !== miniStateGen) {
      return false;
    }
    miniStateGen++;
    miniSelectionGen++;
    applyMiniState(next);
    return true;
  }

  async function refreshMiniStateForLead(leadRid: string): Promise<void> {
    miniSelectionGen++;
    const gen = ++miniStateGen;
    const epoch = miniResetEpoch;
    if (!leadRid) {
      applyMiniState(null);
      return;
    }
    try {
      const state = await miniClient.getState(leadRid);
      await waitForPendingReset();
      applyStateSnapshot(leadRid, epoch, gen, state);
    } catch {
      await waitForPendingReset();
      applyStateSnapshot(leadRid, epoch, gen, null);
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
    if (!activeLeadRid || !els || resetPending) return;
    const lead = activeLeadRid;
    const epoch = miniResetEpoch;
    const gen = ++miniStateGen;
    const selectionGen = ++miniSelectionGen;
    pendingChatOps++;
    syncResetButtonState();
    try {
      const res = await miniClient.setHarness(lead, sel);
      await waitForPendingReset();
      if (lead !== activeLeadRid || epoch !== miniResetEpoch || resetPending) return;
      if (selectionGen !== miniSelectionGen) return;
      if (res.ok && res.state) {
        chatError = "";
        if (!applyStateSnapshot(lead, epoch, gen, res.state)) {
          // Bridge replay can supersede activity without changing the successful selection.
          if (miniState) {
            applyMiniState({ ...miniState, explicit: res.state.explicit, resolved: res.state.resolved });
          }
          syncChatStageVisibility();
        }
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
    } catch {
      // Ignore transport failures on harness selection; pending state clears below.
    } finally {
      if (lead === activeLeadRid && epoch === miniResetEpoch) {
        pendingChatOps = Math.max(0, pendingChatOps - 1);
        syncResetButtonState();
      }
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
    syncResetButtonState();
    announce(chatError);
  }

  async function submitChatPrompt(prompt: string): Promise<void> {
    cancelLocal();
    flushDraft();
    if (!activeLeadRid || !prompt.trim() || miniState?.unsupported || resetPending) return;
    const lead = activeLeadRid;
    const epoch = miniResetEpoch;
    miniStateGen++;
    chatError = "";
    syncChatStageVisibility();
    // Retain persisted draft until admission succeeds; clear only visible input
    // so newer typing stays detectable and is never overwritten on failure.
    draftStore.saveDraft(lead, prompt);
    setInputValue("", false);
    pendingChatOps++;
    handleInputChange(true);

    try {
      if (!miniState?.mini_reply_id) {
        const ensureGen = ++miniStateGen;
        const ensured = await miniClient.ensure(lead);
        await waitForPendingReset();
        if (lead !== activeLeadRid || epoch !== miniResetEpoch || resetPending) return;
        if (!ensured.ok) {
          showSendFailure(lead, prompt, ensured);
          return;
        }
        if (ensured.state) applyStateSnapshot(lead, epoch, ensureGen, ensured.state);
      }

      const sendGen = ++miniStateGen;
      const sent = await miniClient.send(lead, prompt);
      await waitForPendingReset();
      if (lead !== activeLeadRid || epoch !== miniResetEpoch || resetPending) return;
      if (!sent.ok) {
        showSendFailure(lead, prompt, sent);
        return;
      }
      if (draftStore.loadDraft(lead) === prompt) {
        draftStore.clearDraft(lead);
      }
      chatError = "";
      if (sent.state) {
        if (!applyStateSnapshot(lead, epoch, sendGen, sent.state)) syncChatStageVisibility();
      } else {
        syncChatStageVisibility();
        if (sendGen === miniStateGen) void refreshMiniStateForLead(lead);
      }
    } catch (err) {
      await waitForPendingReset();
      if (lead !== activeLeadRid || epoch !== miniResetEpoch || resetPending) return;
      const msg = err instanceof Error && err.message ? err.message : "";
      showSendFailure(lead, prompt, { error: msg });
    } finally {
      if (lead === activeLeadRid && epoch === miniResetEpoch) {
        pendingChatOps = Math.max(0, pendingChatOps - 1);
        syncResetButtonState();
      }
    }
  }

  async function stopMiniRun(): Promise<void> {
    if (!activeLeadRid || resetPending) return;
    const lead = activeLeadRid;
    const epoch = miniResetEpoch;
    const gen = ++miniStateGen;
    pendingChatOps++;
    syncResetButtonState();
    try {
      const res = await miniClient.stop(lead);
      await waitForPendingReset();
      if (lead !== activeLeadRid || epoch !== miniResetEpoch || resetPending) return;
      if (res.ok && res.state) {
        applyStateSnapshot(lead, epoch, gen, res.state);
      }
    } finally {
      if (lead === activeLeadRid && epoch === miniResetEpoch) {
        pendingChatOps = Math.max(0, pendingChatOps - 1);
        syncResetButtonState();
      }
    }
  }

  async function resetMiniChat(): Promise<void> {
    cancelLocal();
    flushDraft();
    if (!els || !isResettable()) return;
    const lead = activeLeadRid;
    const epoch = miniResetEpoch;
    const seq = ++miniResetSeq;
    resetPending = true;
    const settlement = beginPendingReset();
    syncComposerFromState();

    let res: Awaited<ReturnType<typeof miniClient.reset>>;
    try {
      res = await miniClient.reset(lead);
    } catch (err) {
      res = { ok: false, error: err instanceof Error && err.message ? err.message : "", status: 0 };
    }

    try {
      if (lead !== activeLeadRid || seq !== miniResetSeq || epoch !== miniResetEpoch) return;
      resetPending = false;

      if (!res.ok) {
        chatError = res.unavailable?.message || res.error || tr("js.cq.error");
        bridgeHold.replay(lead, epoch, bridgeHost);
        syncComposerFromState();
        syncChatStageVisibility();
        announce(chatError);
        focusInput();
        return;
      }

      miniSelectionGen++;
      miniResetEpoch++;
      miniStateGen++;
      bridgeHold.discardByEpoch(lead, miniResetEpoch);
      pendingChatOps = 0;
      digestSending = false;
      destroyMiniBridge();
      chatError = "";
      closePicker();
      closeDigestPreview();
      clearDigestConfirmed();
      discardDraft();
      draftStore.clearDraft(lead);
      setInputValue("", false);
      applyMiniState(res.state ?? fallbackMiniState(lead));
      handleInputChange(true);
      announce(tr("js.cq.reset.done"));
      focusInput();
    } finally {
      settlement.resolve();
    }
  }

  async function openDigestPreview(): Promise<void> {
    if (!els || !activeLeadRid || resetPending) return;
    digestPreviewOpen = true;
    digestSending = false;
    digestError = "";
    const lead = activeLeadRid;
    const epoch = miniResetEpoch;
    const seq = ++digestReqSeq;
    renderDigestPreview(els, {
      initialText: digestDraft,
      sending: false,
      errorText: "",
      tr,
      onSend: (text) => void sendDigest(text),
      onCancel: () => closeDigestPreview(),
    });
    syncResetButtonState();
    if (!digestDraft) {
      const hist = await miniClient.getHistory(lead);
      await waitForPendingReset();
      if (lead !== activeLeadRid || epoch !== miniResetEpoch || !digestPreviewOpen || seq !== digestReqSeq || resetPending) return;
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
    syncResetButtonState();
  }

  async function sendDigest(content: string): Promise<void> {
    if (!els || !activeLeadRid || resetPending) return;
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
      syncResetButtonState();
      return;
    }
    const lead = activeLeadRid;
    const epoch = miniResetEpoch;
    digestSending = true;
    digestError = "";
    pendingChatOps++;
    renderDigestPreview(els, {
      initialText: trimmed,
      sending: true,
      errorText: "",
      tr,
      onSend: (t) => void sendDigest(t),
      onCancel: () => closeDigestPreview(),
    });
    syncResetButtonState();

    try {
      let res: Awaited<ReturnType<typeof miniClient.sendDigest>>;
      try {
        res = await miniClient.sendDigest(lead, trimmed);
      } catch (err) {
        res = { ok: false, error: err instanceof Error && err.message ? err.message : "" };
      }
      await waitForPendingReset();
      if (lead !== activeLeadRid || epoch !== miniResetEpoch || resetPending) return;
      digestSending = false;
      // Render sent-confirmation card ONLY after confirmed HTTP 200 { ok: true }.
      if (res.ok) {
        digestDraft = "";
        closeDigestPreview();
        showDigestConfirmed({ to: res.to, sent_at: res.sent_at });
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
        syncResetButtonState();
      }
    } finally {
      if (lead === activeLeadRid && epoch === miniResetEpoch) {
        pendingChatOps = Math.max(0, pendingChatOps - 1);
        syncResetButtonState();
      }
    }
  }

  function executeBoardPick(row: BoardIndexRow): void {
    // Keep detached hits until pick synchronously hydrates its target. Closing
    // first still restores modal focus before the landing takes focus.
    const searchBridge = paletteSearchBridge;
    paletteSearchBridge = null;
    close();
    try {
      if (row.kind === "session" && row.href) {
        navigateTo(row.href);
        return;
      }
      activeSessionWin?.WsBoardPaletteBridge?.pick(row, { keep: false });
    } finally {
      searchBridge?.endSearch?.();
    }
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

  function renderQuickMatches(): void {
    if (!els) return;
    const ids = quickMatches.map(m => m.id);
    renderQuickStrip(els, quickMatches, selectedIndex, (index) => {
      if (!openState || composing || parseCommandInput(inputValue()).mode !== "hybrid") return;
      const id = ids[index];
      flushLocal();
      const current = quickMatches.findIndex(m => m.id === id);
      if (current >= 0) executeQuickMatch(current);
    }, win.WsUcmdCard);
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
    flushLocal();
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
    if (!loading) loadingPrefix = null;
    const ids = prefixItems.map(item => item.id);
    const activateCommand = (action: "run" | "ask" | "edit", command: UcmdItem) => {
      if (!openState || composing) return;
      flushLocal();
      const current = prefixItems.find(item => item.ucmd?.id === command.id)?.ucmd;
      if (current) executeUcmd(action, current);
    };
    renderPrefixResults(els, {
      prefix,
      items: prefixItems,
      selectedIndex,
      loading,
      errorText,
      emptyText,
      tr,
      ucmdCard: win.WsUcmdCard ?? null,
      onPick: (i) => {
        if (!openState || composing) return;
        const id = ids[i];
        flushLocal();
        const current = prefixItems.findIndex(item => item.id === id);
        if (current >= 0) executePrefixResult(current);
      },
      onUcmdRun: (u) => activateCommand("run", u),
      onUcmdAsk: (u) => activateCommand("ask", u),
      onUcmdEdit: (u) => activateCommand("edit", u),
    });
  }

  function handleInputChange(skipDraftSave = false): void {
    if (!els || !openState) return;
    const raw = inputValue();
    if (!skipDraftSave) scheduleDraft(raw);
    cancelLocal();
    if (asyncTimer !== null) win.clearTimeout(asyncTimer);
    asyncTimer = null;
    queryTracker.cancel();
    const parsed = parseCommandInput(raw);
    selectedIndex = -1;
    // Rows remain visible during debounce, but cannot activate an older query.
    prefixItems = [];
    els.quickStrip.querySelectorAll(".is-sel").forEach((node) => node.classList.remove("is-sel"));
    syncComposerFromState(parsed);
    if (composing) return;
    if (parsed.mode === "hybrid" && !parsed.query) {
      runSearch(parsed);
      return;
    }
    const local = parsed.mode === "hybrid" || ["?", ">", "@", ":"].includes(parsed.prefix || "");
    const seq = localSeq;
    const work = () => {
      if (openState && !composing) runSearch(parsed);
    };
    if (local) pendingLocal = work;
    localTimer = win.setTimeout(() => {
      localTimer = win.setTimeout(() => {
        localTimer = null;
        if (seq !== localSeq || !openState || composing) return;
        pendingLocal = null;
        work();
      }, 0);
    }, parsed.mode === "hybrid" ? 180 : local ? 70 : 0);
  }

  function runSearch(parsed: ReturnType<typeof parseCommandInput>): void {
    if (!els) return;
    // Non-destructive mode switching: hide chat stage when prefix is active,
    // keeping the mini-session iframe mounted and live.
    if (parsed.mode === "hybrid") {
      els.chatStage.hidden = false;
      els.prefixStage.hidden = true;
      prefixItems = [];

      if (!parsed.query) {
        quickMatches = [];
        quickSignature = "";
        els.quickList.replaceChildren();
        els.quickStrip.hidden = true;
        loadingPrefix = null;
        return;
      }
      const rows = boardCache.get(activeLeadRid);
      const boardRows = rows.length ? rows : emptyBoardRows;
      settingsCache ??= defaultSettingsSpecs(tr, win);
      coreCache ??= buildCoreActions(tr);
      if (!candidateCache || candidateRows !== boardRows || candidateCommands !== cachedUcmds) {
        candidateCache = buildQuickMatchCandidates(boardRows, cachedUcmds, settingsCache, coreCache).map(c => ({
          ...c,
          preparedSearch: { title: c.title.toLocaleLowerCase(), extra: (c.searchText || c.subtitle || "").toLocaleLowerCase() },
        }));
        candidateRows = boardRows;
        candidateCommands = cachedUcmds;
      }
      quickMatches = parsed.query ? rankQuickMatches(parsed.query, candidateCache, 4) : [];
      const signature = JSON.stringify(quickMatches.map((m) => [m.id, m.title, m.subtitle]));
      if (signature !== quickSignature) {
        quickSignature = signature;
        renderQuickMatches();
      }
      els.quickStrip.hidden = quickMatches.length === 0;
      loadingPrefix = null;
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
      prefixItems = queryCommandsPrefix(q, cachedUcmds, settingsCache ??= defaultSettingsSpecs(tr, win), coreCache ??= buildCoreActions(tr));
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
    if (loadingPrefix !== prefix) renderCurrentPrefix(prefix, true, "", "");
    loadingPrefix = prefix;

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
    const res = getMiniFrameBridge(win)?.handleCommandModalEscape({
      broker: getOverlayBroker(win),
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
    els.resetBtn.addEventListener("click", () => void resetMiniChat());
    for (const chip of els.dialog.querySelectorAll<HTMLButtonElement>("[data-cq-prefix]")) {
      chip.addEventListener("click", () => {
        setInputValue(chip.dataset.cqPrefix || "");
        handleInputChange();
        focusInput();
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
          else {
            flushLocal();
            if (prefixItems.length > 0) executePrefixResult(selectedIndex >= 0 ? selectedIndex : 0);
          }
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
          if (ev.key === "ArrowDown" || ev.key === "ArrowUp" ||
            (ev.key === "Enter" && parseCommandInput(inputValue()).mode === "prefix")) flushLocal();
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
            if (parsed.mode === "hybrid") renderQuickMatches();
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

      composer.ta.addEventListener("compositionstart", () => { composing = true; cancelLocal(); queryTracker.cancel(); });
      composer.ta.addEventListener("compositionend", () => { composing = false; handleInputChange(); });

      if (win.WsInput && typeof win.WsInput.attach === "function") {
        wsInput = win.WsInput.attach(composer.ta, {
          keymap: "enter-send",
          features: { markdown: false, mentions: false, topics: false, slash: false },
          onBeforeKeyDown,
          onChange: () => handleInputChange(),
          onSubmit: () => {
            const parsed = parseCommandInput(inputValue());
            if (parsed.mode === "hybrid") void submitChatPrompt(parsed.query);
            else {
              flushLocal();
              if (prefixItems.length > 0) executePrefixResult(selectedIndex >= 0 ? selectedIndex : 0);
            }
          },
        });
      } else {
        composer.ta.addEventListener("keydown", onBeforeKeyDown);
        composer.ta.addEventListener("input", () => handleInputChange());
      }
    }
  }

  let paletteSearchBridge: BoardPaletteBridge | null = null;

  function syncLeadContext(): void {
    const resolved = resolveLeadFromDOM(win);
    const changed = resolved.rid !== activeLeadRid;
    if (changed) flushDraft();
    activeLeadRid = resolved.rid;
    activeLeadLabel = resolved.label || resolved.rid;
    activeSessionWin = resolved.win;

    if (els) {
      els.leadBadge.textContent = activeLeadLabel || tr("js.cq.lead.none");
    }

    if (changed) {
      miniStateGen++;
      miniSelectionGen++;
      miniResetEpoch++;
      miniResetSeq++;
      resetPending = false;
      pendingChatOps = 0;
      bridgeHold.clear();
      settlePendingReset();
      chatError = "";
      digestDraft = "";
      closePicker();
      closeDigestPreview();
      clearDigestConfirmed();
      destroyMiniBridge();
      miniState = null;
      cachedUcmds = [];
      ucmdLeadRid = "";
      setInputValue(activeLeadRid ? draftStore.loadDraft(activeLeadRid) : "");
      syncResetButtonState();
    }
  }

  function open(initialPrefix?: PrefixKey): void {
    ensureMounted();
    if (!els) return;
    if (!openState) {
      priorFocus = doc.activeElement as HTMLElement | null;
    }
    settingsCache = null;
    coreCache = null;
    candidateCache = null;
    quickSignature = "";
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
      paletteSearchBridge = activeSessionWin.WsBoardPaletteBridge;
      paletteSearchBridge.beginSearch?.();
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
    focusInput();
  }

  function close(): void {
    if (!openState || !els) return;
    cancelLocal();
    flushDraft();
    composing = false;
    miniStateGen++;
    openState = false;
    paletteSearchBridge?.endSearch?.();
    paletteSearchBridge = null;
    boardCache.invalidate();
    bridgeHold.clear();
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
  getCommandModalOwner(win)?.registerHandler({ open: () => open(), toggle, close, isOpen });
}

if (typeof window !== "undefined") {
  installCommandModal(window as unknown as HostWindow);
}
