// Option A+ unified central Command Search + Mini-Assistant Chat modal.
// Mounts once in the top-level dashboard document (shell or standalone session),
// registers with window.WsCommandModalOwner, and reuses the shared compact
// composer (.ccomp + WsInput), mini-session iframe (WsMiniFrameBridge), and
// user command cards (WsUcmdCard) with zero copied visual variants.

import {
  parseCommandInput,
  createQueryTracker,
  createDraftStore,
  createBridgeEventHold,
  type PrefixKey,
} from "./lib/command-modal-state.ts";
import { createMiniChatClient } from "./lib/command-modal-adapters.ts";
import { createModalShell, type ModalElements } from "./lib/command-modal-render.ts";
import {
  getCommandModalOwner,
  getMiniFrameBridge,
  getOverlayBroker,
  getTr,
  resolveLeadFromDOM,
  type CompactComposerInstance,
  type HostWindow,
  type SessionWindowLike,
  type WsInputInstance,
} from "./lib/command-modal-host.ts";
import { createCommandModalChat } from "./lib/command-modal-chat.ts";
import { createCommandModalSearchFlow } from "./lib/command-modal-search-flow.ts";

function safeLocalStorage(w: Window): Storage | null {
  try {
    return w.localStorage;
  } catch {
    return null;
  }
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

  let openState = false;
  let priorFocus: HTMLElement | null = null;

  let activeLeadRid = "";
  let activeLeadLabel = "";
  let activeSessionWin: SessionWindowLike | null = null;
  let composing = false;
  let draftTimer: number | null = null;
  let pendingDraft: { lead: string; value: string } | null = null;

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

  win.addEventListener("pagehide", flushDraft);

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

  const chat = createCommandModalChat({
    win,
    doc,
    tr,
    miniClient,
    draftStore,
    bridgeHold,
    get els() { return els; },
    get composer() { return composer; },
    get openState() { return openState; },
    get activeLeadRid() { return activeLeadRid; },
    currentTheme,
    inputValue,
    setInputValue,
    announce,
    focusInput,
    discardDraft,
    flushDraft,
    cancelLocal: () => searchFlow.cancelLocal(),
    handleInputChange: (skipDraftSave) => searchFlow.handleInputChange(skipDraftSave),
    open,
    toggle,
    handleEscape,
  });

  const searchFlow = createCommandModalSearchFlow({
    win,
    doc,
    tr,
    fetchFn,
    queryTracker,
    get els() { return els; },
    get composer() { return composer; },
    get openState() { return openState; },
    get composing() { return composing; },
    get activeLeadRid() { return activeLeadRid; },
    get activeSessionWin() { return activeSessionWin; },
    inputValue,
    setInputValue,
    announce,
    focusInput,
    scheduleDraft,
    syncComposerFromState: (parsed) => chat.syncComposerFromState(parsed),
    submitChatPrompt: (prompt) => chat.submitChatPrompt(prompt),
    handleEscape,
    close,
    showForLead,
  });

  function handleEscape(): void {
    const res = getMiniFrameBridge(win)?.handleCommandModalEscape({
      broker: getOverlayBroker(win),
      closePicker: () => {
        if (chat.backPicker()) return true;
        if (chat.isDigestPreviewOpen()) {
          chat.closeDigestPreview();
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
    searchFlow.attachResultObserver(els.resultList);
    els.quickNotice.addEventListener("click", searchFlow.retryBoardSearch);
    els.prefixNotice.addEventListener("click", searchFlow.retryBoardSearch);
    els.quickMore.addEventListener("click", searchFlow.pageQuickMatches);

    els.closeBtn.addEventListener("click", () => close());
    els.resetBtn.addEventListener("click", () => void chat.resetMiniChat());
    for (const chip of els.dialog.querySelectorAll<HTMLButtonElement>("[data-cq-prefix]")) {
      chip.addEventListener("click", () => {
        setInputValue(chip.dataset.cqPrefix || "");
        searchFlow.handleInputChange();
        focusInput();
      });
    }
    els.digestBtn.addEventListener("click", () => chat.toggleDigestPreview());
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
          if (parsed.mode === "hybrid") void chat.submitChatPrompt(parsed.query);
          else searchFlow.submitPrefix();
        },
        onStop: () => chat.stopMiniRun(),
        onPick: () => chat.togglePicker(),
      });
      els.composerSlot.append(composer.el);

      composer.ta.addEventListener("compositionstart", () => {
        composing = true;
        searchFlow.cancelLocal();
        queryTracker.cancel();
      });
      composer.ta.addEventListener("compositionend", () => {
        composing = false;
        searchFlow.handleInputChange();
      });

      if (win.WsInput && typeof win.WsInput.attach === "function") {
        wsInput = win.WsInput.attach(composer.ta, {
          keymap: "enter-send",
          features: { markdown: false, mentions: false, topics: false, slash: false },
          onBeforeKeyDown: (ev) => searchFlow.handleComposerKeyDown(ev),
          onChange: () => searchFlow.handleInputChange(),
          onSubmit: () => {
            const parsed = parseCommandInput(inputValue());
            if (parsed.mode === "hybrid") void chat.submitChatPrompt(parsed.query);
            else searchFlow.submitPrefix();
          },
        });
      } else {
        composer.ta.addEventListener("keydown", (ev) => searchFlow.handleComposerKeyDown(ev));
        composer.ta.addEventListener("input", () => searchFlow.handleInputChange());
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
      searchFlow.clearBoardAndLocalRows();
    }
    activeLeadRid = resolved.rid;
    activeLeadLabel = resolved.label || resolved.rid;
    activeSessionWin = resolved.win;

    if (els) {
      els.leadBadge.textContent = activeLeadLabel || tr("js.cq.lead.none");
    }

    if (changed) {
      chat.resetForLeadChange();
      searchFlow.clearUcmds();
      setInputValue(activeLeadRid ? draftStore.loadDraft(activeLeadRid) : "");
      chat.syncResetButtonState();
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
    searchFlow.resetCachesOnOpen();
    syncLeadContext();
    chat.bumpStateGen();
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
      void chat.refreshMiniStateForLead(activeLeadRid);
      void searchFlow.loadUcmdsForLead(activeLeadRid);
    } else {
      chat.applyMiniState(null);
    }

    searchFlow.handleInputChange();
    focusInput();
  }

  function close(): void {
    if (!openState || !els) return;
    searchFlow.cancelLocal();
    flushDraft();
    composing = false;
    chat.bumpStateGen();
    openState = false;
    chat.pauseRunningOnClose();
    searchFlow.clearBoardAndEnterPending();
    chat.clearOverlaysOnClose();
    queryTracker.cancel();
    searchFlow.clearAsyncTimer();
    els.pickerHost.replaceChildren();
    // A closed modal retains no result rows.
    searchFlow.resetOnClose();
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
    searchFlow.cancelLocal();
    searchFlow.clearAsyncTimer();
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
