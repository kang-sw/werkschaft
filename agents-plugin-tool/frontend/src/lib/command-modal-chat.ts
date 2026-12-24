// Mini-chat, digest preview, harness/model picker, and reset lifecycle
// controller for the unified Command Search + Mini-Assistant Chat modal.

import {
  canResetMiniChat,
  parseCommandInput,
  type BridgeCallbackHost,
  type BridgeEventHold,
  type DraftStore,
  type ParsedInput,
} from "./command-modal-state.ts";
import {
  type MiniChatClient,
  type MiniChatState,
  type MiniHarnessSelection,
} from "./command-modal-adapters.ts";
import {
  renderDigestConfirmed,
  renderDigestPreview,
  renderHarnessPicker,
  renderUnavailableBanner,
  renderWelcome,
  type ModalElements,
} from "./command-modal-render.ts";
import {
  getMiniFrameBridge,
  type CompactComposerInstance,
  type HostWindow,
  type MiniFrameBridgeInstance,
} from "./command-modal-host.ts";
import type { ModelPicker } from "./model-picker-types.ts";

export interface CommandModalChatRuntime {
  readonly win: HostWindow;
  readonly doc: Document;
  readonly tr: (key: string, ...args: string[]) => string;
  readonly miniClient: MiniChatClient;
  readonly draftStore: DraftStore;
  readonly bridgeHold: BridgeEventHold;
  readonly els: ModalElements | null;
  readonly composer: CompactComposerInstance | null;
  readonly openState: boolean;
  readonly activeLeadRid: string;
  currentTheme(): "light" | "dark";
  inputValue(): string;
  setInputValue(val: string, persist?: boolean): void;
  announce(msg: string): void;
  focusInput(): void;
  discardDraft(): void;
  flushDraft(): void;
  cancelLocal(): void;
  handleInputChange(skipDraftSave?: boolean): void;
  open(): void;
  toggle(): void;
  handleEscape(): void;
}

export interface CommandModalChatApi {
  isPickerOpen(): boolean;
  isDigestPreviewOpen(): boolean;
  closePicker(): boolean;
  backPicker(): boolean;
  openPicker(errorText?: string): void;
  togglePicker(): void;
  openDigestPreview(): Promise<void>;
  closeDigestPreview(): void;
  toggleDigestPreview(): void;
  syncResetButtonState(): void;
  syncComposerFromState(parsed?: ParsedInput): void;
  applyMiniState(next: MiniChatState | null): void;
  refreshMiniStateForLead(leadRid: string): Promise<void>;
  submitChatPrompt(prompt: string): Promise<void>;
  stopMiniRun(): Promise<void>;
  resetMiniChat(): Promise<void>;
  bumpStateGen(): void;
  pauseRunningOnClose(): void;
  clearOverlaysOnClose(): void;
  resetForLeadChange(): void;
}

export function createCommandModalChat(rt: CommandModalChatRuntime): CommandModalChatApi {
  const { win, doc, tr, miniClient, draftStore, bridgeHold } = rt;

  let miniBridge: MiniFrameBridgeInstance | null = null;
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

  let miniState: MiniChatState | null = null;
  let miniStateGen = 0;
  // Selection freshness is independent of bridge-only activity updates.
  let miniSelectionGen = 0;
  let miniResetEpoch = 0;
  let miniResetSeq = 0;
  let miniBridgeSeq = 0;
  let resetSettlement: { promise: Promise<void>; resolve: () => void } | null = null;

  function isResettable(): boolean {
    return canResetMiniChat({
      hasLead: Boolean(rt.activeLeadRid),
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
    if (!rt.els) return;
    rt.els.resetBtn.disabled = !isResettable();
    if (resetPending) rt.els.resetBtn.setAttribute("aria-busy", "true");
    else rt.els.resetBtn.removeAttribute("aria-busy");
  }

  function showDigestConfirmed(info: { to?: string; sent_at?: string }): void {
    if (!rt.els) return;
    renderDigestConfirmed(rt.els, info, tr, () => clearDigestConfirmed());
  }

  function clearDigestConfirmed(): void {
    if (rt.els) renderDigestConfirmed(rt.els, null, tr, () => {});
  }

  function closePicker(): boolean {
    if (!pickerOpen) return false;
    pickerOpen = false;
    const focused = doc.activeElement?.closest(".cq-hpick")
      || (modelPicker && rt.els && win.WsModelPicker?.owns(rt.els.pickerHost, doc.activeElement));
    modelPicker?.dispose();
    modelPicker = null;
    if (rt.els) rt.els.pickerHost.hidden = true;
    if (focused && rt.openState) rt.composer?.harnessBtn.focus();
    rt.composer?.setPickerOpen(false);
    return true;
  }

  function backPicker(): boolean {
    return modelPicker?.close(true) || closePicker();
  }

  function openPicker(errorText?: string): void {
    if (!rt.els || !miniState || miniState.unsupported) return;
    const refocus = pickerOpen && doc.activeElement?.closest(".cq-hpick");
    pickerOpen = true;
    rt.els.pickerHost.hidden = false;
    rt.composer?.setPickerOpen(true);
    modelPicker?.dispose();
    modelPicker = renderHarnessPicker(rt.els, {
      state: miniState,
      errorText,
      tr,
      onSelect: (sel) => void applyHarnessSelection(sel),
      onClose: () => {
        closePicker();
      },
    });
    if (refocus) rt.composer?.harnessBtn.focus();
  }

  function syncComposerFromState(parsed = parseCommandInput(rt.inputValue())): void {
    if (rt.els) {
      rt.els.digestBtn.hidden = !rt.activeLeadRid || !miniState?.mini_reply_id || Boolean(miniState?.unsupported);
      rt.els.digestBtn.disabled = resetPending;
      syncResetButtonState();
    }
    if (!rt.composer) return;
    // The daemon's active flag describes a turn; running describes a retained
    // provider process, which can stay alive while its transcript is idle.
    const running = Boolean(miniState?.active);
    const stopTarget = rt.openState && !resetPending && rt.activeLeadRid
      ? miniState?.mini_reply_id || rt.activeLeadRid
      : null;
    rt.composer.setRunning(running, stopTarget);
    const hasLead = Boolean(rt.activeLeadRid);
    rt.composer.setSendDisabled(resetPending || (parsed.mode === "hybrid" && (!hasLead || Boolean(miniState?.unsupported))));
    const sel = miniState?.resolved;
    rt.composer.setSelection({
      harness: sel?.harness || "",
      model: sel?.model || (!miniState?.explicit?.harness && sel?.harness ? tr("js.cq.harness.auto_badge") : ""),
      effort: sel?.effort || "",
    });
  }

  function syncChatStageVisibility(): void {
    if (!rt.els) return;
    const hasActiveFrame = Boolean(miniState?.mini_reply_id && !miniState?.unsupported);
    rt.els.welcomeHost.hidden = hasActiveFrame;
    rt.els.frameHost.hidden = !hasActiveFrame;
    if (!hasActiveFrame) {
      renderWelcome(rt.els, tr, Boolean(rt.activeLeadRid), Boolean(miniState?.unsupported), (prefix) => {
        rt.setInputValue(prefix);
        rt.handleInputChange();
        rt.focusInput();
      });
    }
    renderUnavailableBanner(rt.els, miniState?.unavailable, tr, () => openPicker(), chatError, () => {
      chatError = "";
      syncChatStageVisibility();
      syncResetButtonState();
    });
  }

  const bridgeHost: BridgeCallbackHost = {
    isResetPending: () => resetPending,
    isCurrent: (lead, epoch, seq) => seq === miniBridgeSeq && lead === rt.activeLeadRid && epoch === miniResetEpoch,
    isReplayTarget: (lead, epoch) => lead === rt.activeLeadRid && epoch === miniResetEpoch && !resetPending,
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
      if (rt.activeLeadRid) void refreshMiniStateForLead(rt.activeLeadRid);
    },
    applyDigestSent: (msg) => {
      // Confirmed only when bridge explicitly reports ok === true.
      if (msg && msg.ok === true && rt.els) {
        showDigestConfirmed({ to: msg.to, sent_at: msg.at });
        rt.announce(tr("js.cq.digest.sent"));
      }
    },
    onShortcut: (msg) => {
      if (msg.mode === "open") rt.open();
      else rt.toggle();
    },
    onEscape: () => rt.handleEscape(),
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
    if (!rt.els || !miniRid || !bridgeApi || typeof bridgeApi.createMiniFrameBridge !== "function") {
      return;
    }
    if (!miniBridge) {
      const cbs = bridgeHold.bind(rt.activeLeadRid, miniResetEpoch, ++miniBridgeSeq, bridgeHost);
      miniBridge = bridgeApi.createMiniFrameBridge({
        host: rt.els.frameHost,
        miniRid,
        win,
        isActive: () => rt.openState,
        closePicker: backPicker,
        ...cbs,
      });
    } else if (miniBridge.getMiniRid() !== miniRid) {
      miniBridge.setMiniRid(miniRid);
    }
    miniBridge.syncTheme(rt.currentTheme());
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
    if (lead !== rt.activeLeadRid || epoch !== miniResetEpoch || resetPending || gen !== miniStateGen) {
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

  async function applyHarnessSelection(sel: MiniHarnessSelection): Promise<void> {
    if (!rt.activeLeadRid || !rt.els || resetPending) return;
    const lead = rt.activeLeadRid;
    const epoch = miniResetEpoch;
    const gen = ++miniStateGen;
    const selectionGen = ++miniSelectionGen;
    pendingChatOps++;
    syncResetButtonState();
    try {
      const res = await miniClient.setHarness(lead, sel);
      await waitForPendingReset();
      if (lead !== rt.activeLeadRid || epoch !== miniResetEpoch || resetPending) return;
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
      if (lead === rt.activeLeadRid && epoch === miniResetEpoch) {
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
    if (lead === rt.activeLeadRid && !rt.inputValue()) {
      rt.setInputValue(prompt);
      rt.handleInputChange();
    }
  }

  function showSendFailure(
    lead: string,
    prompt: string,
    res: { unavailable?: MiniChatState["unavailable"]; error?: string },
  ): void {
    restoreSubmittedPrompt(lead, prompt);
    if (lead !== rt.activeLeadRid) return;
    if (res.unavailable) {
      chatError = "";
      applyMiniState({ ...(miniState ?? fallbackMiniState(lead)), unavailable: res.unavailable });
      rt.announce(res.unavailable.message);
      return;
    }
    chatError = res.error || tr("js.cq.error");
    syncChatStageVisibility();
    syncResetButtonState();
    rt.announce(chatError);
  }

  async function submitChatPrompt(prompt: string): Promise<void> {
    rt.cancelLocal();
    rt.flushDraft();
    if (!rt.activeLeadRid || !prompt.trim() || miniState?.unsupported || resetPending) return;
    const lead = rt.activeLeadRid;
    const epoch = miniResetEpoch;
    miniStateGen++;
    chatError = "";
    syncChatStageVisibility();
    // Retain persisted draft until admission succeeds; clear only visible input
    // so newer typing stays detectable and is never overwritten on failure.
    draftStore.saveDraft(lead, prompt);
    rt.setInputValue("", false);
    pendingChatOps++;
    rt.handleInputChange(true);

    try {
      if (!miniState?.mini_reply_id) {
        const ensureGen = ++miniStateGen;
        const ensured = await miniClient.ensure(lead);
        await waitForPendingReset();
        if (lead !== rt.activeLeadRid || epoch !== miniResetEpoch || resetPending) return;
        if (!ensured.ok) {
          showSendFailure(lead, prompt, ensured);
          return;
        }
        if (ensured.state) applyStateSnapshot(lead, epoch, ensureGen, ensured.state);
      }

      const sendGen = ++miniStateGen;
      const sent = await miniClient.send(lead, prompt);
      await waitForPendingReset();
      if (lead !== rt.activeLeadRid || epoch !== miniResetEpoch || resetPending) return;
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
      if (lead !== rt.activeLeadRid || epoch !== miniResetEpoch || resetPending) return;
      const msg = err instanceof Error && err.message ? err.message : "";
      showSendFailure(lead, prompt, { error: msg });
    } finally {
      if (lead === rt.activeLeadRid && epoch === miniResetEpoch) {
        pendingChatOps = Math.max(0, pendingChatOps - 1);
        syncResetButtonState();
      }
    }
  }

  async function stopMiniRun(): Promise<void> {
    if (!rt.activeLeadRid || resetPending) return;
    const lead = rt.activeLeadRid;
    const epoch = miniResetEpoch;
    const gen = ++miniStateGen;
    pendingChatOps++;
    syncResetButtonState();
    try {
      const res = await miniClient.stop(lead);
      await waitForPendingReset();
      if (lead !== rt.activeLeadRid || epoch !== miniResetEpoch || resetPending) return;
      if (res.ok && res.state) {
        applyStateSnapshot(lead, epoch, gen, res.state);
      }
    } finally {
      if (lead === rt.activeLeadRid && epoch === miniResetEpoch) {
        pendingChatOps = Math.max(0, pendingChatOps - 1);
        syncResetButtonState();
      }
    }
  }

  async function resetMiniChat(): Promise<void> {
    rt.cancelLocal();
    rt.flushDraft();
    if (!rt.els || !isResettable()) return;
    const lead = rt.activeLeadRid;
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
      if (lead !== rt.activeLeadRid || seq !== miniResetSeq || epoch !== miniResetEpoch) return;
      resetPending = false;

      if (!res.ok) {
        chatError = res.unavailable?.message || res.error || tr("js.cq.error");
        bridgeHold.replay(lead, epoch, bridgeHost);
        syncComposerFromState();
        syncChatStageVisibility();
        rt.announce(chatError);
        rt.focusInput();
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
      rt.discardDraft();
      draftStore.clearDraft(lead);
      rt.setInputValue("", false);
      applyMiniState(res.state ?? fallbackMiniState(lead));
      rt.handleInputChange(true);
      rt.announce(tr("js.cq.reset.done"));
      rt.focusInput();
    } finally {
      settlement.resolve();
    }
  }

  async function openDigestPreview(): Promise<void> {
    if (!rt.els || !rt.activeLeadRid || resetPending) return;
    digestPreviewOpen = true;
    digestSending = false;
    digestError = "";
    const lead = rt.activeLeadRid;
    const epoch = miniResetEpoch;
    const seq = ++digestReqSeq;
    renderDigestPreview(rt.els, {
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
      if (lead !== rt.activeLeadRid || epoch !== miniResetEpoch || !digestPreviewOpen || seq !== digestReqSeq || resetPending) return;
      const typed = rt.els.digestHost.querySelector<HTMLTextAreaElement>(".cq-digest-input")?.value ?? "";
      if (typed) return;
      const lastAssistant = [...hist.messages].reverse().find(
        (m) => (m.kind === "reply" || m.kind === "assistant") && m.preview,
      );
      if (lastAssistant) {
        digestDraft = lastAssistant.preview;
        renderDigestPreview(rt.els, {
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
    if (rt.els) renderDigestPreview(rt.els, null);
    syncResetButtonState();
  }

  async function sendDigest(content: string): Promise<void> {
    if (!rt.els || !rt.activeLeadRid || resetPending) return;
    const trimmed = content.trim();
    digestDraft = trimmed;
    if (!trimmed) {
      digestError = tr("js.cq.digest.empty");
      renderDigestPreview(rt.els, {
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
    const lead = rt.activeLeadRid;
    const epoch = miniResetEpoch;
    digestSending = true;
    digestError = "";
    pendingChatOps++;
    renderDigestPreview(rt.els, {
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
      if (lead !== rt.activeLeadRid || epoch !== miniResetEpoch || resetPending) return;
      digestSending = false;
      // Render sent-confirmation card ONLY after confirmed HTTP 200 { ok: true }.
      if (res.ok) {
        digestDraft = "";
        closeDigestPreview();
        showDigestConfirmed({ to: res.to, sent_at: res.sent_at });
        rt.announce(tr("js.cq.digest.sent"));
      } else {
        digestError = res.error || tr("js.cq.error");
        renderDigestPreview(rt.els, {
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
      if (lead === rt.activeLeadRid && epoch === miniResetEpoch) {
        pendingChatOps = Math.max(0, pendingChatOps - 1);
        syncResetButtonState();
      }
    }
  }

  return {
    isPickerOpen: () => pickerOpen,
    isDigestPreviewOpen: () => digestPreviewOpen,
    closePicker,
    backPicker,
    openPicker,
    togglePicker: () => {
      if (pickerOpen) closePicker();
      else openPicker();
    },
    openDigestPreview,
    closeDigestPreview,
    toggleDigestPreview: () => {
      if (digestPreviewOpen) closeDigestPreview();
      else void openDigestPreview();
    },
    syncResetButtonState,
    syncComposerFromState,
    applyMiniState,
    refreshMiniStateForLead,
    submitChatPrompt,
    stopMiniRun,
    resetMiniChat,
    bumpStateGen: () => {
      miniStateGen++;
    },
    pauseRunningOnClose: () => {
      rt.composer?.setRunning(Boolean(miniState?.active), null);
    },
    clearOverlaysOnClose: () => {
      bridgeHold.clear();
      closePicker();
      closeDigestPreview();
    },
    resetForLeadChange: () => {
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
      rt.els?.pickerHost.replaceChildren();
      closeDigestPreview();
      clearDigestConfirmed();
      destroyMiniBridge();
      rt.composer?.setRunning(false, null);
      miniState = null;
    },
  };
}
