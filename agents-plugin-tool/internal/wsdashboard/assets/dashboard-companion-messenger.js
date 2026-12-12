(function (global) {
  "use strict";

  // ============================================================================
  // Floating KakaoTalk-Style Companion Messenger Popup
  // ============================================================================
  // Mounted directly under document.body (position: fixed) so .rail overflow
  // never clips it and Variant D resizable rail widths (220px..360px+) anchor
  // cleanly beside #rail-companion-slot.
  // ============================================================================

  const POPUP_DEFAULT_W = 360;
  const POPUP_DEFAULT_H = 540;

  function mdApi() {
    return global.WsCompanionMessengerMd || global.WsCompanion?.messengerMd || {};
  }

  function makeSvg(doc, nameOrPaths) {
    const api = mdApi();
    const paths = typeof nameOrPaths === "string" ? (api.ICONS?.[nameOrPaths] || []) : nameOrPaths;
    return api.makeSvg(doc, paths);
  }

  function t(key, fallback, ...args) {
    let text = fallback;
    if (typeof global.wsT === "function") {
      const resolved = global.wsT(key, ...args);
      if (resolved && resolved !== key) text = resolved;
    }
    if (args.length && text === fallback) {
      let idx = 0;
      text = text.replace(/%[sd]/g, () => String(args[idx++] ?? ""));
    }
    return text;
  }

  function computePopupRect(anchorRect, viewport, popupSize) {
    return mdApi().computePopupRect(anchorRect, viewport, popupSize);
  }

  function statusForSnapshot(snap) { return mdApi().statusForSnapshot(snap, t); }

  function createMessengerController() {
    // All mutable popup state lives on S so the control half (messenger-control.js)
    // shares it with this file; F receives the control half's functions.
    const S = {
      mounted: false,
      opts: null,
      cancel: null,
      openState: false,
      pinned: false,
      snapshot: {
        seq: 0,
        state: "laptop_ambient",
        posture: "laptop",
        phoneFaceDown: false,
        pendingApproval: null,
        unreadClient: 0,
        unreadAgent: 0,
      },
      brainMode: false,
      brainInfo: null,
      brainError: "",
      brainLoading: false,
      mountedBrainRid: "",
      brainDenied: false,
      brainAgentState: null,
      brainActionBusy: "",
      brainActionError: "",
      brainCloseArmTimer: null,
      brainInterruptTimer: null,
      brainClosed: false,
      brainStateVersion: 0,
      brainGeneration: 0,
      brainAction: null,
      brainProcBadge: null, brainProcLabel: null,
      brainInterruptBtn: null, brainStopBtn: null, brainCloseBtn: null,
      brainActionErrorEl: null,
      popoutBtn: null, pinBtn: null, settingsBtn: null, closeBtn: null,
      popup: null, caret: null, statusDot: null, nameEl: null, subtitleEl: null,
      brainWrap: null, brainFrame: null, brainFallbackEl: null, brainFallbackMsg: null, brainRetryBtn: null,
      // the panel's resize grips (null when the resize module is absent)
      resizer: null,
    };
    const F = {};

    function docRef() {
      return S.opts?.document || (typeof document !== "undefined" ? document : null);
    }

    function fetchImpl() {
      return S.opts?.fetch || (typeof fetch === "function" ? fetch.bind(global) : null);
    }

    function buildDom(doc) {
      S.popup = doc.createElement("section");
      S.popup.id = "companion-messenger";
      S.popup.className = "ws-cm-popup is-closed";
      S.popup.setAttribute("role", "dialog");
      S.popup.setAttribute("aria-modal", "false");
      S.popup.setAttribute("aria-hidden", "true");
      S.popup.setAttribute("aria-label", t("js.companion.messenger.title", "Companion"));

      S.caret = doc.createElement("div");
      S.caret.className = "ws-cm-caret";
      S.caret.setAttribute("aria-hidden", "true");

      // Header
      const header = doc.createElement("header");
      header.className = "ws-cm-header";

      const avatarWrap = doc.createElement("div");
      avatarWrap.className = "ws-cm-avatar";
      avatarWrap.append(makeSvg(doc, "avatar"));
      S.statusDot = doc.createElement("span");
      S.statusDot.className = "ws-cm-status-dot";
      S.statusDot.dataset.state = "laptop";
      avatarWrap.append(S.statusDot);

      const meta = doc.createElement("div");
      meta.className = "ws-cm-head-meta";
      const nameRow = doc.createElement("div");
      nameRow.className = "ws-cm-name-row";
      const channelHash = doc.createElement("span");
      channelHash.className = "ws-cm-channel-hash";
      channelHash.setAttribute("aria-hidden", "true");
      channelHash.textContent = "#";
      S.nameEl = doc.createElement("strong");
      S.nameEl.className = "ws-cm-name";
      S.nameEl.textContent = t("js.companion.messenger.title", "Companion");
      const rolePill = doc.createElement("span");
      rolePill.className = "ws-cm-role-pill";
      rolePill.textContent = "Co-Lead";
      nameRow.append(channelHash, S.nameEl, rolePill);
      S.subtitleEl = doc.createElement("div");
      S.subtitleEl.className = "ws-cm-subtitle";
      S.brainProcBadge = doc.createElement("span");
      S.brainProcBadge.className = "ws-cm-proc-badge";
      S.brainProcBadge.hidden = true;
      const procDot = doc.createElement("span");
      procDot.className = "ws-cm-proc-dot";
      procDot.setAttribute("aria-hidden", "true");
      S.brainProcLabel = doc.createElement("span");
      S.brainProcLabel.className = "ws-cm-proc-label";
      S.brainProcBadge.append(procDot, S.brainProcLabel);
      const detailRow = doc.createElement("div");
      detailRow.className = "ws-cm-detail-row";
      detailRow.append(S.brainProcBadge, S.subtitleEl);
      meta.append(nameRow, detailRow);

      const actions = doc.createElement("div");
      actions.className = "ws-cm-head-actions";

      function brainButton(action, icon, key, label) {
        const btn = doc.createElement("button");
        btn.type = "button";
        btn.className = "ws-cm-ibtn ws-cm-brain-action";
        btn.dataset.action = action;
        btn.title = t(key, label);
        btn.setAttribute("aria-label", btn.title);
        btn.hidden = true;
        btn.append(makeSvg(doc, icon));
        return btn;
      }
      S.brainInterruptBtn = brainButton("interrupt-brain", "interrupt", "js.companion.messenger.interrupt", "Interrupt turn");
      S.brainStopBtn = brainButton("stop-brain", "stopProcess", "js.companion.messenger.stop_process", "Stop process");
      S.brainStopBtn.className += " ws-cm-process-stop";
      S.brainCloseBtn = brainButton("close-brain", "resetSession", "js.companion.messenger.reset_session", "Reset / close session");
      S.brainCloseBtn.className += " ws-cm-brain-danger";

      S.popoutBtn = doc.createElement("button");
      S.popoutBtn.type = "button";
      S.popoutBtn.className = "ws-cm-ibtn";
      S.popoutBtn.dataset.action = "open-full-tab";
      S.popoutBtn.title = t("js.companion.messenger.open_full_tab", "Open in full tab");
      S.popoutBtn.setAttribute("aria-label", S.popoutBtn.title);
      S.popoutBtn.hidden = true;
      S.popoutBtn.append(makeSvg(doc, "external"));

      S.pinBtn = doc.createElement("button");
      S.pinBtn.type = "button";
      S.pinBtn.className = "ws-cm-ibtn";
      S.pinBtn.dataset.action = "toggle-pin";
      S.pinBtn.setAttribute("aria-pressed", "false");
      S.pinBtn.title = t("js.companion.messenger.pin", "Pin popup");
      S.pinBtn.setAttribute("aria-label", S.pinBtn.title);
      S.pinBtn.append(makeSvg(doc, "pin"));

      S.settingsBtn = doc.createElement("button");
      S.settingsBtn.type = "button";
      S.settingsBtn.className = "ws-cm-ibtn";
      S.settingsBtn.dataset.action = "open-settings";
      S.settingsBtn.title = t("js.companion.settings", "Companion settings");
      S.settingsBtn.setAttribute("aria-label", S.settingsBtn.title);
      S.settingsBtn.append(makeSvg(doc, "gear"));
      if (!S.opts?.openSettings) S.settingsBtn.hidden = true;

      S.closeBtn = doc.createElement("button");
      S.closeBtn.type = "button";
      S.closeBtn.className = "ws-cm-ibtn ws-cm-close";
      S.closeBtn.dataset.action = "close-messenger";
      S.closeBtn.title = t("js.companion.messenger.close", "Close messenger (Esc)");
      S.closeBtn.setAttribute("aria-label", S.closeBtn.title);
      S.closeBtn.append(makeSvg(doc, "close"));

      actions.append(S.brainInterruptBtn, S.brainStopBtn, S.brainCloseBtn, S.popoutBtn, S.pinBtn, S.settingsBtn, S.closeBtn);
      header.append(avatarWrap, meta, actions);

      // Compact Brain Frame Container (/s/<brainRid>?frame=1&compact=1)
      S.brainWrap = doc.createElement("div");
      S.brainWrap.className = "ws-cm-brain-wrap";
      S.brainWrap.hidden = true;

      S.brainFallbackEl = doc.createElement("div");
      S.brainFallbackEl.className = "ws-cm-brain-fallback";
      S.brainFallbackEl.setAttribute("role", "status");
      S.brainFallbackEl.hidden = true;
      S.brainFallbackMsg = doc.createElement("span");
      S.brainFallbackMsg.className = "ws-cm-brain-fallback-msg";
      S.brainRetryBtn = doc.createElement("button");
      S.brainRetryBtn.type = "button";
      S.brainRetryBtn.className = "ws-cm-brain-retry";
      S.brainRetryBtn.dataset.action = "retry-brain";
      S.brainRetryBtn.textContent = t("js.companion.messenger.brain_retry", "Retry");
      S.brainFallbackEl.append(S.brainFallbackMsg, S.brainRetryBtn);

      S.brainActionErrorEl = doc.createElement("button");
      S.brainActionErrorEl.type = "button";
      S.brainActionErrorEl.className = "ws-cm-action-error";
      S.brainActionErrorEl.setAttribute("role", "status");
      S.brainActionErrorEl.hidden = true;
      S.popup.append(S.caret, header, S.brainActionErrorEl, S.brainFallbackEl, S.brainWrap);
      doc.body.append(S.popup);
    }

    function readPopupPlacement() {
      if (!S.popup || !S.mounted) return null;
      if (S.popup.hasAttribute("data-settings-docked")) return { dockWidth: (S.resizer?.size()?.width || POPUP_DEFAULT_W) + "px" };
      const vw = global.innerWidth || 1280;
      const vh = global.innerHeight || 800;
      const sz = S.resizer?.size();
      const viewport = { width: vw, height: vh };
      const size = { width: sz?.width || POPUP_DEFAULT_W, height: sz?.height || POPUP_DEFAULT_H };
      // The host may lay the popup out from its trigger's place (above a
      // floating entry, stretched on a phone); otherwise it sits beside the anchor.
      const placed = typeof S.opts?.placePopup === "function" ? S.opts.placePopup(viewport, size) : null;
      const rect = placed || computePopupRect(typeof S.opts?.getAnchorRect === "function" ? S.opts.getAnchorRect() : null, viewport, size);
      return rect;
    }
    function applyPopupPlacement(rect) {
      if (!rect || !S.popup || !S.mounted) return;
      if (rect.dockWidth) {
        const parent = S.popup.parentElement;
        if (parent.style.getPropertyValue("--ws-cm-dock-width") !== rect.dockWidth) parent.style.setProperty("--ws-cm-dock-width", rect.dockWidth);
        return;
      }
      for (const key of ["left", "top", "width", "height"]) {
        const value = rect[key] + "px";
        if (S.popup.style[key] !== value) S.popup.style[key] = value;
      }
      if (S.caret) {
        if (S.caret.dataset.side !== rect.caretSide) S.caret.dataset.side = rect.caretSide;
        const bottom = rect.caretBottom + "px";
        if (S.caret.style.bottom !== bottom) S.caret.style.bottom = bottom;
      }
    }
    let popupPlacement = null;
    function reposition() { popupPlacement = null; applyPopupPlacement(readPopupPlacement()); }
    function repositionPhased() {
      const popup = S.popup, cancel = S.cancel;
      if (popupPlacement && popupPlacement.popup === popup && popupPlacement.cancel === cancel) return;
      const pending = popupPlacement = { popup, cancel };
      const current = () => popupPlacement === pending && S.mounted && S.popup === popup && S.cancel === cancel && !cancel?.signal.aborted;
      const read = () => {
        if (!current()) return;
        const rect = readPopupPlacement();
        const write = () => { if (current()) { popupPlacement = null; applyPopupPlacement(rect); } };
        if (typeof global.wsWritePhase === "function") global.wsWritePhase(write);
        else write();
      };
      if (typeof global.wsReadPhase === "function") global.wsReadPhase(read);
      else if (global.requestAnimationFrame) global.requestAnimationFrame(read);
      else read();
    }

    function isBrainActive() {
      return S.brainMode && !!(S.brainInfo && S.brainInfo.replyId);
    }

    function render() {
      if (!S.popup || !S.mounted) return;
      const st = statusForSnapshot(S.snapshot);
      const activeBrain = isBrainActive();
      if (S.statusDot) S.statusDot.dataset.state = st.dot;
      if (S.subtitleEl && !activeBrain) S.subtitleEl.textContent = st.subtitle;
    }

    function dispose() {
      F.clearCompactInput?.();
      F.resetBrainState?.();
      popupPlacement = null;
      F.releaseSettingsPopup?.();
      F.clearBrainControls?.();
      S.cancel?.abort();
      S.cancel = null;
      try { S.resizer?.destroy?.(); } catch (_) { /* best effort */ }
      S.resizer = null;
      S.popup?.remove?.();
      S.popoutBtn = S.pinBtn = S.settingsBtn = S.closeBtn = null;
      S.popup = S.caret = S.statusDot = S.nameEl = S.subtitleEl = null;
      S.brainWrap = S.brainFrame = S.brainFallbackEl = S.brainFallbackMsg = S.brainRetryBtn = null;
      S.brainFrameLoaded = false;
      S.brainMode = false;
      S.brainAgentState = null;
      S.brainClosed = false;
      S.brainProcBadge = S.brainProcLabel = null;
      S.brainInterruptBtn = S.brainStopBtn = S.brainCloseBtn = S.brainActionErrorEl = null;
      S.brainInfo = null;
      S.brainError = "";
      S.brainLoading = false;
      S.brainDenied = false;
      S.mountedBrainRid = "";
      S.cmTheme = undefined;
      S.openState = false;
      S.mounted = false;
    }

    Object.assign(F, global.WsCompanionMessengerControl.install({
      S, t, statusForSnapshot, docRef, fetchImpl, render, reposition, repositionPhased,
      buildDom, isBrainActive, dispose
    }));

    return {
      mount: F.mount,
      dispose,
      open: F.open,
      close: F.close,
      toggle: F.toggle,
      keyboardToggle: F.keyboardToggle,
      beginSettings: F.beginSettings,
      endSettings: F.endSettings,
      syncSettings: F.syncSettings,
      settingsShortcut: F.settingsShortcut,
      settingsFocus: F.settingsFocus,
      openPicker: F.openPicker,
      reposition, repositionPhased,
      applySnapshot: F.applySnapshot,
      syncTheme: F.syncTheme,
      syncAppearance: F.syncAppearance,
      syncMessengerTheme: F.syncMessengerTheme,
      onBrainChanged: F.onBrainChanged,
      isMounted() { return S.mounted; },
      isOpen() { return S.openState; },
      isPinned() { return S.pinned; },
      // True once the daemon refused this viewer the Brain (401/403): a remote
      // viewer, whose loopback-only companion write routes answer 404.
      isBrainDenied() { return S.brainDenied; },
      getState() { return { open: S.openState, pinned: S.pinned, brainMode: S.brainMode, brainInfo: S.brainInfo, snapshot: S.snapshot }; },
      computePopupRect
    };
  }


  const controller = createMessengerController();
  global.WsCompanionMessenger = controller;
  if (global.WsCompanion) {
    global.WsCompanion.messenger = controller;
    global.WsCompanion.computePopupRect = computePopupRect;
  }
})(window);
