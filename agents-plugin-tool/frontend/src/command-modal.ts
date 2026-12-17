// Option A+ unified central Command Search + Mini-Assistant Chat modal.
// Mounts once in the top-level dashboard document (shell or standalone session),
// registers with window.WsCommandModalOwner, and reuses the shared compact
// composer (.ccomp + WsInput), mini-session iframe (WsMiniFrameBridge), and
// user command cards (WsUcmdCard) with zero copied visual variants.

import {
  compareQuickMatches,
  mergeRanked,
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
  boardHitToQuickMatch,
  boardHitToResult,
  buildQuickMatchCandidates,
  compareBoardResults,
  normalizeBoardRows,
  queryBoardSearch,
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
  type BoardPickOrigin,
  type BoardSearchMode,
  type CommandResultItem,
  type CoreActionItem,
  type MiniChatState,
  type MiniHarnessSelection,
  type SettingsActionSpec,
  type UcmdItem,
} from "./lib/command-modal-adapters.ts";
import {
  QUICK_WINDOW,
  RESULT_WINDOW,
  createModalShell,
  createResultWindowObserver,
  redrawKeepingFocus,
  revealRow,
  setNotice,
  setRowSelected,
  windowStart,
  renderQuickStrip,
  renderPrefixResults,
  renderWelcome,
  renderUnavailableBanner,
  renderDigestPreview,
  renderDigestConfirmed,
  renderHarnessPicker,
  type ModalElements,
  type ResultWindow,
  type ResultWindowObserver,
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
import type { ModelPicker } from "./lib/model-picker-types.ts";

// The daemon half of the current quick, `@` or `:` query. A repeat of the same
// key starts from the hits already on screen, so an incomplete or failed answer
// never empties the list.
interface BoardSearch {
  readonly key: string;
  readonly lead: string;
  readonly mode: BoardSearchMode;
  readonly query: string;
  quick: readonly RankedQuickMatch[];
  items: readonly CommandResultItem[];
  pending: boolean;
  notice: "" | "updated" | "error";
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
  const queryTracker = createQueryTracker();
  const draftStore = createDraftStore(safeLocalStorage(win));
  const bridgeHold = createBridgeEventHold();

  let els: ModalElements | null = null;
  let composer: CompactComposerInstance | null = null;
  let wsInput: WsInputInstance | null = null;
  let miniBridge: MiniFrameBridgeInstance | null = null;

  let openState = false;
  let pickerOpen = false;
  let modelPicker: ModelPicker | null = null;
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
  // Identity behind selectedIndex, so a selection survives arriving results.
  let selectedId = "";
  let quickMatches: RankedQuickMatch[] = [];
  let quickStart = 0;
  let quickRows: readonly HTMLElement[] = [];
  let prefixItems: CommandResultItem[] = [];
  let resultStart = 0;
  let resultView: ResultWindow | null = null;
  let resultObserver: ResultWindowObserver | null = null;
  let prefixState: { prefix: PrefixKey; loading: boolean; errorText: string; emptyText: string } | null = null;
  let board: BoardSearch | null = null;
  // Enter pressed before the board answered: open its first result on arrival.
  let enterPending = false;
  let localRows: readonly BoardIndexRow[] | null = null;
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
    const focused = doc.activeElement?.closest(".cq-hpick")
      || (modelPicker && els && win.WsModelPicker?.owns(els.pickerHost, doc.activeElement));
    modelPicker?.dispose();
    modelPicker = null;
    if (els) els.pickerHost.hidden = true;
    if (focused && openState) composer?.harnessBtn.focus();
    composer?.setPickerOpen(false);
    return true;
  }

  function backPicker(): boolean {
    return modelPicker?.close(true) || closePicker();
  }

  function openPicker(errorText?: string): void {
    if (!els || !miniState || miniState.unsupported) return;
    const refocus = pickerOpen && doc.activeElement?.closest(".cq-hpick");
    pickerOpen = true;
    els.pickerHost.hidden = false;
    composer?.setPickerOpen(true);
    modelPicker?.dispose();
    modelPicker = renderHarnessPicker(els, {
      state: miniState,
      errorText,
      tr,
      onSelect: (sel) => void applyHarnessSelection(sel),
      onClose: () => {
        closePicker();
      },
    });
    if (refocus) composer?.harnessBtn.focus();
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
    const stopTarget = openState && !resetPending && activeLeadRid ? miniState?.mini_reply_id || activeLeadRid : null;
    composer.setRunning(running, stopTarget);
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
        closePicker: backPicker,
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
      refreshLocalMatches();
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
      if (pickerOpen) openPicker(res.unavailable?.message || res.error || tr("js.cq.error"));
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

  function executeBoardPick(row: BoardIndexRow, origin: BoardPickOrigin): void {
    if (row.kind === "session" && row.href) {
      close();
      navigateTo(row.href);
      return;
    }
    const lead = resolveLeadFromDOM(win);
    if (lead.rid !== activeLeadRid) {
      // The row belongs to a session that is no longer shown.
      showForLead();
      return;
    }
    // Closing first restores focus before the landing takes it. The bridge owns
    // the navigation from here, including loading a target that is not mounted.
    close();
    void lead.win?.WsBoardPaletteBridge?.pick(row, { keep: false, origin });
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

  function select(index: number, items: readonly { readonly id: string }[]): void {
    selectedIndex = index;
    selectedId = items[index]?.id ?? "";
  }

  function reselect(items: readonly { readonly id: string }[]): void {
    select(selectedId ? items.findIndex((item) => item.id === selectedId) : -1, items);
  }

  // Rail sessions and unsent drafts, read once per open.
  function readLocalRows(): readonly BoardIndexRow[] {
    if (localRows) return localRows;
    const bridge = activeSessionWin?.WsBoardPaletteBridge;
    if (!bridge) return emptyBoardRows;
    const rows = normalizeBoardRows(bridge.rows());
    localRows = rows.length ? rows : emptyBoardRows;
    return localRows;
  }

  function boardNotice(count: number): string {
    if (board?.notice === "updated") return tr("js.cq.board.updated");
    if (board?.notice === "error") return tr("js.cq.error");
    return board?.pending && count > 0 ? tr("js.cq.loading") : "";
  }

  function retryBoardSearch(): void {
    if (!openState || composing) return;
    if (pendingLocal) flushLocal();
    else runSearch(parseCommandInput(inputValue()));
    focusInput();
  }

  function clearQuickMatches(): void {
    quickMatches = [];
    quickRows = [];
    quickSignature = "";
    els?.quickList.replaceChildren();
    if (els) els.quickStrip.hidden = true;
  }

  function showQuickMatches(query: string): void {
    settingsCache ??= defaultSettingsSpecs(tr, win);
    coreCache ??= buildCoreActions(tr);
    const rows = readLocalRows();
    if (!candidateCache || candidateRows !== rows || candidateCommands !== cachedUcmds) {
      candidateCache = buildQuickMatchCandidates(rows, cachedUcmds, settingsCache, coreCache).map(c => ({
        ...c,
        preparedSearch: { title: c.title.toLocaleLowerCase(), extra: (c.searchText || c.subtitle || "").toLocaleLowerCase() },
      }));
      candidateRows = rows;
      candidateCommands = cachedUcmds;
    }
    const local = rankQuickMatches(query, candidateCache, Infinity);
    quickMatches = board ? mergeRanked(local, board.quick, compareQuickMatches) : local;
    reselect(quickMatches);
    renderQuickMatches();
  }

  function renderQuickMatches(): void {
    if (!els) return;
    const strip = els;
    quickStart = windowStart(quickStart, selectedIndex, quickMatches.length, QUICK_WINDOW);
    const start = quickStart;
    const shown = quickMatches.slice(start, start + QUICK_WINDOW);
    const signature = JSON.stringify([start, quickMatches.length, shown.map((m) => [m.id, m.title, m.subtitle])]);
    if (signature === quickSignature) {
      quickRows.forEach((row, offset) => setRowSelected(row, start + offset === selectedIndex));
    } else {
      quickSignature = signature;
      redrawKeepingFocus(doc, () => {
        quickRows = renderQuickStrip(strip, quickMatches, start, selectedIndex, (index, origin) => {
          if (!openState || composing || parseCommandInput(inputValue()).mode !== "hybrid") return;
          const id = shown[index - start]?.id;
          flushLocal();
          const current = quickMatches.findIndex(m => m.id === id);
          if (current >= 0) executeQuickMatch(current, origin);
        }, win.WsUcmdCard);
      }, () => quickRows, focusInput);
    }
    const notice = boardNotice(quickMatches.length);
    setNotice(strip.quickNotice, notice, Boolean(board?.notice));
    strip.quickStrip.hidden = quickMatches.length === 0 && !notice;
  }

  function pageQuickMatches(): void {
    if (!openState || composing) return;
    if (pendingLocal) {
      flushLocal();
      return;
    }
    quickStart = quickStart + QUICK_WINDOW < quickMatches.length ? quickStart + QUICK_WINDOW : 0;
    select(-1, quickMatches);
    renderQuickMatches();
  }

  function executeQuickMatch(index: number, origin: BoardPickOrigin): void {
    const m = quickMatches[index];
    if (!m) return;
    if (m.kind.startsWith("board-") || m.kind === "session") {
      executeBoardPick(m.payload as BoardIndexRow, origin);
    } else if (m.kind === "setting") {
      executeSetting(m.payload as SettingsActionSpec);
    } else if (m.kind === "command") {
      const payload = m.payload as UcmdItem | CoreActionItem;
      if ("line" in payload) executeUcmd("run", payload);
      else executeCoreAction(payload.id);
    }
  }

  // Enter or Send in prefix mode: the selected result, else the first one. The
  // first board result is known only once the daemon has answered.
  function submitPrefix(): void {
    flushLocal();
    if (selectedIndex < 0 && board?.pending) {
      enterPending = true;
      return;
    }
    executePrefixResult(Math.max(0, selectedIndex), "keyboard");
  }

  function executePrefixResult(index: number, origin: BoardPickOrigin): void {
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
      executeBoardPick(item.boardRow, origin);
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
    if (!loading) loadingPrefix = null;
    prefixState = { prefix, loading, errorText, emptyText };
    drawPrefixResults(true);
  }

  function drawPrefixResults(reveal: boolean): void {
    if (!els || !prefixState) return;
    const stage = els;
    const state = prefixState;
    resultStart = windowStart(resultStart, reveal ? selectedIndex : -1, prefixItems.length, RESULT_WINDOW, RESULT_WINDOW / 2);
    const ids = prefixItems.map(item => item.id);
    const activateCommand = (action: "run" | "ask" | "edit", command: UcmdItem) => {
      if (!openState || composing) return;
      flushLocal();
      const current = prefixItems.find(item => item.ucmd?.id === command.id)?.ucmd;
      if (current) executeUcmd(action, current);
    };
    redrawKeepingFocus(doc, () => {
      resultView = renderPrefixResults(stage, {
        ...state,
        items: prefixItems,
        start: resultStart,
        selectedIndex,
        reveal,
        rowPitch: resultObserver?.pitch(),
        tr,
        ucmdCard: win.WsUcmdCard ?? null,
        onPick: (i, origin) => {
          if (!openState || composing) return;
          const id = ids[i];
          flushLocal();
          const current = prefixItems.findIndex(item => item.id === id);
          if (current >= 0) executePrefixResult(current, origin);
        },
        onUcmdRun: (u) => activateCommand("run", u),
        onUcmdAsk: (u) => activateCommand("ask", u),
        onUcmdEdit: (u) => activateCommand("edit", u),
      });
    }, () => resultView?.rows ?? [], focusInput);
    setNotice(stage.prefixNotice, boardNotice(prefixItems.length), Boolean(board?.notice));
    if (resultView) resultObserver?.watch(resultView, prefixItems.length);
  }

  function shiftResultWindow(start: number): void {
    // Rows of a superseded query stay visible while typing but no longer scroll.
    if (!openState || prefixItems.length === 0) return;
    resultStart = start;
    drawPrefixResults(false);
  }

  function moveResultSelection(index: number): void {
    select(index, prefixItems);
    const view = resultView;
    if (!view || index >= view.start + view.rows.length || (index >= 0 && index < view.start)) {
      drawPrefixResults(true);
      return;
    }
    view.rows.forEach((row, offset) => setRowSelected(row, view.start + offset === index));
    revealRow(view.rows[index - view.start]);
  }

  function showCommandResults(query: string): void {
    prefixItems = queryCommandsPrefix(query, cachedUcmds, settingsCache ??= defaultSettingsSpecs(tr, win), coreCache ??= buildCoreActions(tr));
    reselect(prefixItems);
    renderCurrentPrefix(">", false, "", tr("js.cq.empty.results"));
  }

  function showBoardResults(prefix: "@" | ":", query: string): void {
    const rows = readLocalRows();
    const local = prefix === "@" ? queryBoardPrefix(query, rows) : queryJumpPrefix(query, rows);
    prefixItems = board ? mergeRanked(local, board.items, compareBoardResults) : local;
    reselect(prefixItems);
    const loading = Boolean(board?.pending) && prefixItems.length === 0;
    const emptyText = !activeLeadRid ? tr("js.cq.empty.lead") : board?.notice ? "" : tr("js.cq.empty.results");
    renderCurrentPrefix(prefix, loading, "", emptyText);
  }

  // Re-ranks browser-side candidates without restarting the board search.
  function refreshLocalMatches(): void {
    if (!openState || composing || pendingLocal) return;
    const parsed = parseCommandInput(inputValue());
    if (parsed.mode === "hybrid" && parsed.query) showQuickMatches(parsed.query);
    else if (parsed.prefix === ">") showCommandResults(parsed.query);
  }

  function clearAsyncTimer(): void {
    if (asyncTimer !== null) win.clearTimeout(asyncTimer);
    asyncTimer = null;
  }

  function boardModeOf(parsed: ReturnType<typeof parseCommandInput>): BoardSearchMode | null {
    if (!activeLeadRid) return null;
    if (parsed.mode === "hybrid") return parsed.query ? "quick" : null;
    if (parsed.prefix === "@") return "board";
    return parsed.prefix === ":" ? "jump" : null;
  }

  function startBoardSearch(parsed: ReturnType<typeof parseCommandInput>): void {
    const mode = boardModeOf(parsed);
    if (!mode) {
      board = null;
      return;
    }
    const key = `${activeLeadRid}\n${mode}\n${parsed.query}`;
    const shown = board?.key === key ? board : null;
    const search: BoardSearch = {
      key,
      lead: activeLeadRid,
      mode,
      query: parsed.query,
      quick: shown?.quick ?? [],
      items: shown?.items ?? [],
      pending: true,
      notice: "",
    };
    board = search;
    clearAsyncTimer();
    const token = queryTracker.begin();
    asyncTimer = win.setTimeout(() => {
      asyncTimer = null;
      if (token.isCurrent()) void runBoardSearch(search, token);
    }, 110);
  }

  async function runBoardSearch(
    search: BoardSearch,
    token: { signal: AbortSignal; isCurrent(): boolean },
  ): Promise<void> {
    let notice: BoardSearch["notice"] = "";
    try {
      const res = await queryBoardSearch(search.lead, search.mode, search.query, fetchFn, token.signal);
      if (!token.isCurrent() || board !== search) return;
      if (!res.complete) notice = "updated";
      else if (search.mode === "quick") search.quick = res.results.map(boardHitToQuickMatch);
      else search.items = res.results.map((hit) => boardHitToResult(search.mode === "board" ? "@" : ":", hit));
    } catch {
      if (!token.isCurrent() || board !== search) return;
      notice = "error";
    }
    if (resolveLeadFromDOM(win).rid !== activeLeadRid) {
      // The shell switched sessions behind the modal: rebind to the new lead.
      showForLead();
      return;
    }
    search.pending = false;
    search.notice = notice;
    const pick = enterPending && !notice;
    enterPending = false;
    if (search.mode === "quick") showQuickMatches(search.query);
    else showBoardResults(search.mode === "board" ? "@" : ":", search.query);
    if (notice) announce(boardNotice(0));
    else if (pick) executePrefixResult(Math.max(0, selectedIndex), "keyboard");
  }

  function handleInputChange(skipDraftSave = false): void {
    if (!els || !openState) return;
    const raw = inputValue();
    if (!skipDraftSave) scheduleDraft(raw);
    cancelLocal();
    clearAsyncTimer();
    queryTracker.cancel();
    const parsed = parseCommandInput(raw);
    selectedIndex = -1;
    selectedId = "";
    quickStart = 0;
    resultStart = 0;
    enterPending = false;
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
      if (!openState || composing || !els) return;
      els.resultList.scrollTop = 0;
      runSearch(parsed);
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
    startBoardSearch(parsed);
    // Non-destructive mode switching: hide chat stage when prefix is active,
    // keeping the mini-session iframe mounted and live.
    if (parsed.mode === "hybrid") {
      els.chatStage.hidden = false;
      els.prefixStage.hidden = true;
      prefixItems = [];
      resultObserver?.disconnect();
      loadingPrefix = null;
      if (parsed.query) showQuickMatches(parsed.query);
      else clearQuickMatches();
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
      showCommandResults(q);
      return;
    }
    if (prefix === "@" || prefix === ":") {
      showBoardResults(prefix, q);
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
      select(-1, prefixItems);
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
        if (backPicker()) return true;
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
    resultObserver = createResultWindowObserver(win, els.resultList, shiftResultWindow);
    els.quickNotice.addEventListener("click", retryBoardSearch);
    els.prefixNotice.addEventListener("click", retryBoardSearch);
    els.quickMore.addEventListener("click", pageQuickMatches);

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
          else submitPrefix();
        },
        onStop: stopMiniRun,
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
        const parsed = parseCommandInput(inputValue());
        const hybrid = parsed.mode === "hybrid";
        const enter = ev.key === "Enter" && !ev.shiftKey && !ev.ctrlKey && !ev.metaKey && !ev.altKey;
        const move = ev.key === "ArrowDown" || ev.key === "ArrowUp" || (!hybrid && (ev.key === "PageDown" || ev.key === "PageUp"));
        if (!enter && !move) return;
        if (enter && !hybrid) {
          ev.preventDefault();
          ev.stopPropagation();
          submitPrefix();
          return true;
        }
        if (move) {
          flushLocal();
          enterPending = false;
        }
        const out = stepKeyNavigation({
          mode: parsed.mode,
          // The first ArrowDown enters the page of the strip that is on screen.
          selectedIndex: hybrid && selectedIndex < 0 && ev.key === "ArrowDown" ? quickStart - 1 : selectedIndex,
          itemCount: hybrid ? quickMatches.length : prefixItems.length,
          key: ev.key,
          text: parsed.query,
        });
        if (!out.handled) return;
        ev.preventDefault();
        ev.stopPropagation();
        if (out.action === "move") {
          if (hybrid) {
            select(out.selectedIndex, quickMatches);
            renderQuickMatches();
          } else {
            moveResultSelection(out.selectedIndex);
          }
        } else if (out.action === "submit-chat") {
          void submitChatPrompt(out.text);
        } else if (out.action === "pick-quick") {
          executeQuickMatch(out.index, "keyboard");
        }
        return true;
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
            else submitPrefix();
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
    if (changed) {
      flushDraft();
      // A jump still loading in the session being left must not land later.
      activeSessionWin?.WsBoardPaletteBridge?.cancelNavigation?.();
      board = null;
      localRows = null;
    }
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
      els?.pickerHost.replaceChildren();
      closeDigestPreview();
      clearDigestConfirmed();
      destroyMiniBridge();
      composer?.setRunning(false, null);
      miniState = null;
      cachedUcmds = [];
      ucmdLeadRid = "";
      setInputValue(activeLeadRid ? draftStore.loadDraft(activeLeadRid) : "");
      syncResetButtonState();
    }
  }

  function open(initialPrefix?: PrefixKey): void {
    if (doc.querySelector("dialog[data-wcam-layer][open]")) return;
    showForLead(initialPrefix);
  }

  // An already open palette still follows session changes under review.
  function showForLead(initialPrefix?: PrefixKey): void {
    ensureMounted();
    if (!els) return;
    if (!openState) {
      priorFocus = doc.activeElement as HTMLElement | null;
    }
    settingsCache = null;
    coreCache = null;
    candidateCache = null;
    localRows = null;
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

    // Opening loads no board data: quick, `@` and `:` queries ask the daemon,
    // which searches the whole board history.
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
    composer?.setRunning(Boolean(miniState?.active), null);
    board = null;
    enterPending = false;
    bridgeHold.clear();
    closePicker();
    closeDigestPreview();
    queryTracker.cancel();
    clearAsyncTimer();
    els.pickerHost.replaceChildren();
    // A closed modal retains no result rows.
    resultObserver?.disconnect();
    resultView = null;
    prefixItems = [];
    els.resultList.replaceChildren();
    clearQuickMatches();
    localRows = null;
    candidateCache = null;
    candidateRows = null;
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
    if (doc.querySelector("dialog[data-wcam-layer][open]")) return;
    if (openState) close();
    else showForLead();
  }

  function isOpen(): boolean {
    return openState;
  }

  // A session switch ends the pending search and any jump still loading in the
  // session being left, whether or not the modal is open. The selection event
  // precedes the shown route, so an open modal rebinds only on the latter.
  let leaving = false;
  function leaveSession(): void {
    leaving = true;
    activeSessionWin?.WsBoardPaletteBridge?.cancelNavigation?.();
    cancelLocal();
    clearAsyncTimer();
    queryTracker.cancel();
  }
  doc.addEventListener("ws-shell-select", leaveSession);
  doc.addEventListener("ws-shell-route", () => {
    if (!leaving && resolveLeadFromDOM(win).rid === activeLeadRid) return;
    if (!leaving) leaveSession();
    leaving = false;
    if (openState) showForLead();
  });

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
