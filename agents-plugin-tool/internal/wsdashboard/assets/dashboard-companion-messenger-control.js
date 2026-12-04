(function (global) {
  "use strict";

  // ============================================================================
  // Companion Messenger - control half
  // ============================================================================
  // Network, Brain handshake/iframe, open/close and mount wiring. Loaded before
  // dashboard-companion-messenger.js, which calls install() once while building
  // the controller and shares its state object S and helper functions.
  // ============================================================================

  function install(c) {
    const {
      S, t, statusForSnapshot, docRef, fetchImpl, render, reposition, repositionPhased, syncInputSize,
      resetComposer, buildDom, attachWsInput, isBrainActive, dispose
    } = c;

    let resizePreparing = false, resizePending = null;
    function placePopup() { if (!resizePreparing) reposition(); }
    // Refit and Settings docking may each request positioning. Resize prepares
    // them once, then measures the anchor in the following shared read pass.
    function messengerResizeInvalidated() {
      const cancel = S.cancel;
      if (resizePending === cancel) return;
      resizePending = cancel;
      function messengerResizePrepare() {
        if (resizePending === cancel) resizePending = null;
        if (!S.mounted || S.cancel !== cancel || cancel?.signal.aborted) return;
        resizePreparing = true;
        try { S.resizer?.refit?.(); syncSettings(); }
        finally { resizePreparing = false; }
        repositionPhased();
      }
      if (typeof global.wsWritePhase === "function") global.wsWritePhase(messengerResizePrepare);
      else if (global.requestAnimationFrame) global.requestAnimationFrame(messengerResizePrepare);
      else messengerResizePrepare();
    }

    // One transient Settings session; no persisted state or polling.
    let settingsSession = null;
    function settingsCapable() {
      return !!settingsSession && global.innerWidth >= 1280 &&
        typeof settingsSession.slot.moveBefore === "function";
    }
    function isSettingsDocked() {
      return !!S.popup?.hasAttribute?.("data-settings-docked");
    }
    function keepSettingsChat() {
      return settingsSession && (settingsSession.wasOpen || settingsSession.engaged || S.pinned);
    }
    function restoreSettingsPopup(focusSettings) {
      if (!settingsSession) return;
      const wasDocked = isSettingsDocked();
      const hadFocus = wasDocked && S.popup.contains(docRef().activeElement);
      if (wasDocked) {
        // appendChild would destroy the live iframe browsing context.
        docRef().body.moveBefore(S.popup, null);
        S.popup.removeAttribute("data-settings-docked");
      }
      settingsSession.dialog.removeAttribute("data-settings-chat");
      settingsSession.slot.hidden = true;
      if (wasDocked) placePopup();
      if (focusSettings && hadFocus) settingsSession.dialog.querySelector("iframe")?.focus?.();
    }
    function syncSettings() {
      if (!settingsSession) return;
      if (!S.mounted || !settingsCapable() || settingsSession.dismissed) {
        if (isSettingsDocked()) {
          const keep = keepSettingsChat();
          restoreSettingsPopup(true);
          if (!keep) close({ settings: true });
        }
        return;
      }
      if (isSettingsDocked()) return;
      S.focusRequested = false;
      settingsSession.slot.hidden = false;
      settingsSession.dialog.setAttribute("data-settings-chat", "");
      S.popup.setAttribute("data-settings-docked", "");
      settingsSession.slot.moveBefore(S.popup, null);
      placePopup();
      if (!S.openState) open({ focus: false });
    }
    function beginSettings(dialog, slot) {
      if (settingsSession) return;
      settingsSession = { dialog, slot, wasOpen: !!S.openState, engaged: false, dismissed: false };
      S.focusRequested = false;
      S.settingsFocusPending = false;
      syncSettings();
    }
    function endSettings() {
      if (!settingsSession) return;
      const keep = keepSettingsChat();
      S.settingsFocusPending = false;
      restoreSettingsPopup();
      settingsSession = null;
      if (!keep) close({ settings: true });
    }
    function settingsShortcut() {
      if (!settingsCapable() || !S.mounted) return false;
      settingsSession.dismissed = false;
      settingsSession.engaged = true;
      syncSettings();
      S.focusRequested = true;
      S.settingsFocusPending = true;
      if (!S.openState) open();
      else focusComposer();
      return true;
    }
    function settingsFocus() {
      if (settingsSession) { S.focusRequested = false; S.settingsFocusPending = false; }
    }
    function settingsUserSend() {
      if (settingsSession && isSettingsDocked()) settingsSession.engaged = true;
    }
    function releaseSettingsPopup() {
      settingsFocus();
      restoreSettingsPopup(true);
    }

    async function fetchThread() {
      const f = fetchImpl();
      if (!f) return;
      try {
        const res = await f("/api/companion/phone/thread", { credentials: "same-origin" });
        if (!res || !res.ok) return;
        const data = await res.json();
        S.fetchedOnce = true;
        applySnapshot(data);
        S.opts?.onSnapshot?.(data);
      } catch (_) { /* best effort */ }
    }

    async function markRead() {
      const f = fetchImpl();
      if (!f) return;
      try {
        const res = await f("/api/companion/phone/mark-read", {
          method: "POST",
          credentials: "same-origin",
          headers: { "Content-Type": "application/json" },
          body: "{}"
        });
        if (res && res.ok) {
          const data = await res.json();
          applySnapshot(data);
          S.opts?.onSnapshot?.(data);
        }
      } catch (_) { /* best effort */ }
    }

    async function sendMessage() {
      if (!S.inputEl || S.sending) return;
      const text = S.inputEl.value.trim();
      if (!text) return;
      const f = fetchImpl();
      if (!f) return;
      S.sending = true;
      syncInputSize();
      try {
        const res = await f("/api/companion/phone/send", {
          method: "POST",
          credentials: "same-origin",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ text })
        });
        if (!res || !res.ok) {
          global.WsToast?.show?.(t("js.companion.messenger.send_failed", "Failed to send message."), { kind: "warn" });
          return;
        }
        const data = await res.json();
        settingsUserSend();
        resetComposer();
        // The server answers {message, thread}; `snapshot` is kept as a fallback.
        const next = data?.thread || data?.snapshot;
        if (next) {
          applySnapshot(next);
          S.opts?.onSnapshot?.(next);
        }
      } catch (_) {
        global.WsToast?.show?.(t("js.companion.messenger.send_failed", "Failed to send message."), { kind: "warn" });
      } finally {
        S.sending = false;
        syncInputSize();
        S.inputEl?.focus?.();
      }
    }

    async function resetSummary() {
      const f = fetchImpl();
      if (!f) return;
      try {
        const res = await f("/api/companion/phone/reset-summary", {
          method: "POST",
          credentials: "same-origin",
          headers: { "Content-Type": "application/json" },
          body: "{}"
        });
        if (res && res.ok) {
          const data = await res.json();
          applySnapshot(data);
          S.opts?.onSnapshot?.(data);
        }
      } catch (_) { /* best effort */ }
    }

    function applySnapshot(next) {
      if (!next || typeof next !== "object") return;
      // SSE events and POST responses race: drop a snapshot older than the
      // one shown (same daemon epoch, lower seq).
      const newer = global.WsCompanion?.phoneSnapNewer;
      if (typeof newer === "function" && !newer(S.snapshot, next)) return;
      const pendingApproval = next.pendingApproval && typeof next.pendingApproval === "object" && next.pendingApproval.requestId
        ? next.pendingApproval
        : null;
      S.snapshot = {
        ...S.snapshot,
        ...next,
        pendingApproval,
        messages: Array.isArray(next.messages) ? next.messages : S.snapshot.messages,
        tier1Summary: Array.isArray(next.tier1Summary) ? next.tier1Summary : S.snapshot.tier1Summary,
        rotationMeta: next.rotationMeta && typeof next.rotationMeta === "object" ? next.rotationMeta : S.snapshot.rotationMeta
      };
      render();
      // The legacy /phone/* routes exist only on a daemon without the Brain
      // route (404): never call them in Brain, denied, or error states.
      if (S.openState && S.brainLegacy && !S.brainMode && (S.snapshot.unreadClient || 0) > 0) {
        markRead();
      }
    }

    function currentOrigin() {
      try { return global.location?.origin || ""; } catch (_) { return ""; }
    }

    function currentTheme() {
      const doc = docRef();
      return doc?.documentElement?.getAttribute?.("data-theme") === "light" ? "light" : "dark";
    }

    function postToBrainFrame(payload) {
      if (!S.brainFrame || !S.brainFrame.contentWindow || typeof S.brainFrame.contentWindow.postMessage !== "function") return;
      try {
        S.brainFrame.contentWindow.postMessage(payload, currentOrigin() || "*");
      } catch (_) { /* iframe unloading */ }
    }

    const MESSENGER_THEMES = ["default", "butter", "skyline", "channel", "mint", "forest"];

    function normalizeMessengerTheme(theme) {
      return typeof theme === "string" && MESSENGER_THEMES.includes(theme) ? theme : "default";
    }

    function currentMessengerTheme() {
      if (typeof S.cmTheme === "string") return S.cmTheme;
      return normalizeMessengerTheme(global.wsCompanionConfig?.messengerTheme);
    }

    function applyMessengerTheme(theme) {
      const next = normalizeMessengerTheme(theme === undefined ? global.wsCompanionConfig?.messengerTheme : theme);
      S.cmTheme = next;
      if (S.popup) S.popup.setAttribute("data-cm-theme", next);
      return next;
    }

    function syncAppearance() {
      const fonts = global.WsAppearanceFonts;
      const fontMessenger = fonts ? fonts.sanitize(fonts.read().messenger) : "";
      postToBrainFrame({ wsShell: "appearance", fontMessenger, cmTheme: currentMessengerTheme() });
    }

    function syncMessengerTheme(theme) {
      const next = applyMessengerTheme(theme);
      syncAppearance();
      return next;
    }

    function syncTheme(theme) {
      const next = typeof theme === "string" ? (theme === "light" ? "light" : "dark") : currentTheme();
      if (!S.brainFrame) return;
      postToBrainFrame({ wsShell: "theme", theme: next });
    }

    function syncBrainVisibility(shown) {
      if (!S.brainFrame) return;
      if (!shown && typeof S.brainFrame.contentWindow?.wsHideFrame === "function") {
        try { S.brainFrame.contentWindow.wsHideFrame(); } catch (_) { /* best effort */ }
      }
      postToBrainFrame({ wsShell: "shown", shown: !!shown });
      if (shown) { syncTheme(currentTheme()); syncAppearance(); }
    }

    function mountBrainFrame(replyId) {
      const doc = docRef();
      if (!doc || !S.brainWrap || !replyId) return;
      const src = "/s/" + encodeURIComponent(replyId) + "?frame=1&compact=1";
      if (!S.brainFrame) {
        S.brainFrame = doc.createElement("iframe");
        S.brainFrame.className = "ws-cm-frame";
        S.brainFrame.setAttribute("title", t("js.companion.messenger.title", "Companion"));
        S.brainFrame.addEventListener("load", () => {
          syncTheme(currentTheme());
          syncAppearance();
          syncBrainVisibility(S.openState);
          if (S.openState) focusComposer();
        }, S.cancel ? { signal: S.cancel.signal } : undefined);
        S.brainWrap.replaceChildren(S.brainFrame);
      }
      if (S.mountedBrainRid !== replyId || S.brainFrame.getAttribute("src") !== src) {
        S.mountedBrainRid = replyId;
        S.brainFrame.src = src;
        S.brainFrame.setAttribute("src", src);
      }
    }

    function applyBrainView() {
      if (!S.popup || !S.mounted) return;
      const activeBrain = isBrainActive();
      // A refused or errored Brain shows only the retry panel: the legacy
      // thread and composer would post to dead loopback-only /phone/* routes.
      const blocked = !activeBrain && (S.brainDenied || !!S.brainError);
      const legacyStatus = activeBrain ? null : statusForSnapshot(S.snapshot);
      S.popup.dataset.mode = activeBrain ? "brain" : "legacy";
      if (S.brainWrap) S.brainWrap.hidden = !activeBrain;
      if (S.popoutBtn) S.popoutBtn.hidden = !activeBrain;
      if (S.tier1Btn) S.tier1Btn.hidden = activeBrain || blocked;
      if (S.tier1Strip && (activeBrain || blocked)) S.tier1Strip.hidden = true;
      if (S.threadEl) S.threadEl.hidden = activeBrain || blocked;
      if (S.typingEl) {
        if (activeBrain || blocked) {
          S.typingEl.hidden = true;
        } else if (S.typingLabel && legacyStatus) {
          S.typingEl.hidden = !legacyStatus.typing;
          S.typingLabel.textContent = legacyStatus.typing;
        }
      }
      if (S.composerEl) S.composerEl.hidden = activeBrain || blocked;
      if (S.brainFallbackEl) {
        S.brainFallbackEl.hidden = activeBrain || !S.brainError;
        if (S.brainFallbackMsg && S.brainError) S.brainFallbackMsg.textContent = S.brainError;
      }
      if (S.nameEl) {
        const persona = activeBrain && S.brainInfo.personaName ? String(S.brainInfo.personaName).trim() : "";
        S.nameEl.textContent = persona || t("js.companion.messenger.title", "Companion");
      }
      if (S.subtitleEl) {
        if (activeBrain) {
          const parts = [];
          if (S.brainInfo.harness) parts.push(S.brainInfo.harness);
          if (S.brainInfo.model) parts.push(S.brainInfo.model);
          S.subtitleEl.textContent = parts.length ? parts.join(" · ") : t("js.companion.messenger.brain_ready", "Full Lead connected");
        } else if (legacyStatus) {
          S.subtitleEl.textContent = legacyStatus.subtitle;
        }
      }
    }

    // ensureBrain shares one in-flight handshake; callers may await it.
    let brainPending = null;
    const BRAIN_UNAVAILABLE = () => t("js.companion.messenger.brain_unavailable", "Companion Lead is unavailable — retry to reconnect.");
    function ensureBrain() {
      if (!brainPending) brainPending = fetchBrain().finally(() => { brainPending = null; });
      return brainPending;
    }

    async function fetchBrain() {
      const f = fetchImpl();
      if (!f || S.brainLoading) return;
      S.brainLoading = true;
      try {
        const res = await f("/api/companion/brain", { credentials: "same-origin" });
        S.brainLegacy = !!res && res.status === 404;
        S.brainDenied = !!res && (res.status === 401 || res.status === 403);
        if (S.brainLegacy) {
          S.brainMode = false;
          S.brainError = "";
          applyBrainView();
          return;
        }
        if (!res || S.brainDenied) {
          // An unauthenticated or refused viewer sees the retry panel, never a
          // silent switch to the loopback-only /api/companion/phone/* routes.
          S.brainMode = false;
          S.brainError = BRAIN_UNAVAILABLE();
          applyBrainView();
          return;
        }
        let data = null;
        try { data = await res.json(); } catch (_) { data = null; }
        if (res.ok && data && data.ready && data.replyId) {
          const changed = S.mountedBrainRid && S.mountedBrainRid !== data.replyId;
          S.brainInfo = data;
          S.brainMode = true;
          S.brainError = "";
          mountBrainFrame(data.replyId);
          applyBrainView();
          if (S.openState && !changed) syncBrainVisibility(true);
          return;
        }
        // 503 ({ready:false,error}), any other failure, or a body that is not a
        // ready Brain: the retry panel, never the legacy routes.
        S.brainMode = false;
        S.brainError = (data && data.error) || BRAIN_UNAVAILABLE();
        applyBrainView();
      } catch (_) {
        // A network error is a Brain error, not a legacy daemon.
        S.brainLegacy = false;
        S.brainDenied = false;
        S.brainMode = false;
        S.brainError = BRAIN_UNAVAILABLE();
        applyBrainView();
      } finally {
        S.brainLoading = false;
      }
    }

    function onBrainChanged(payload) {
      if (!payload || typeof payload !== "object") return;
      const nextRid = typeof payload.replyId === "string" ? payload.replyId.trim() : "";
      if (!nextRid) return;
      if (!S.brainInfo) S.brainInfo = { replyId: nextRid, ready: true };
      else S.brainInfo = { ...S.brainInfo, replyId: nextRid, ready: true };
      if (S.brainMode || S.brainFrame) {
        S.brainMode = true;
        S.brainError = "";
        mountBrainFrame(nextRid);
        applyBrainView();
        if (S.openState) syncBrainVisibility(true);
      }
    }

    function focusComposer() {
      if (!S.mounted || !S.openState || S.focusRequested === false) return;
      if (S.brainMode) {
        // A preserved iframe may already name its composer as active while
        // Settings still owns the outer focus chain. Focus both levels.
        if (S.settingsFocusPending && S.brainFrame) {
          S.brainFrame.focus?.();
          S.settingsFocusPending = false;
        }
        postToBrainFrame({ wsShell: "companion-focus" });
      }
      else if (!S.brainDenied && !S.brainError) {
        S.inputEl?.focus?.();
        if (S.brainLegacy) S.settingsFocusPending = false;
      }
    }

    function keyboardToggle() {
      S.focusRequested = true;
      if (!S.mounted || !S.popup) return false;
      if (S.openState && !S.pinned) return close();
      if (!S.openState) return open();
      focusComposer();
      return true;
    }

    function open(options) {
      // Background nudges must not open an inert popup behind Settings or
      // override this session's explicit dismissal.
      if (settingsSession && !isSettingsDocked()) return false;
      S.focusRequested = options?.focus !== false;
      if (!S.mounted || !S.popup) return false;
      S.openState = true;
      placePopup();
      S.popup.classList.remove("is-closed");
      S.popup.setAttribute("aria-hidden", "false");
      S.opts?.onOpenChange?.(true);
      const handshake = ensureBrain();
      handshake.then(() => focusComposer());
      if (S.brainMode && S.brainFrame) {
        syncBrainVisibility(true);
      } else {
        // The legacy thread loads only once the handshake proved the daemon
        // has no Brain route (404): never alongside a Brain, and never after a
        // refusal, a 503, or a network error.
        handshake.then(() => {
          if (!S.openState || S.brainMode || !S.brainLegacy) return;
          if (!S.fetchedOnce) fetchThread();
          if ((S.snapshot.unreadClient || 0) > 0) markRead();
        });
      }
      render();
      applyBrainView();
      if (!S.brainMode && S.threadEl) S.threadEl.scrollTop = S.threadEl.scrollHeight;
      focusComposer();
      return true;
    }

    function close(options) {
      if (!S.mounted || !S.popup || !S.openState) return false;
      if (settingsSession && isSettingsDocked() && !options?.settings) {
        settingsSession.dismissed = true;
        restoreSettingsPopup();
        settingsSession.dialog.querySelector("iframe")?.focus?.();
      }
      S.focusRequested = false;
      S.settingsFocusPending = false;
      S.openState = false;
      S.popup.classList.add("is-closed");
      S.popup.setAttribute("aria-hidden", "true");
      if (S.brainMode && S.brainFrame) syncBrainVisibility(false);
      S.opts?.onOpenChange?.(false);
      return true;
    }

    function toggle() {
      return S.openState ? (close(), false) : open();
    }

    function mount(mountOptions) {
      if (S.mounted) dispose();
      S.opts = mountOptions || {};
      const doc = docRef();
      if (!doc || !doc.body) return;
      S.mounted = true;
      S.cancel = new AbortController();
      const sig = { signal: S.cancel.signal };
      buildDom(doc);
      applyMessengerTheme();

      S.popoutBtn.addEventListener("click", () => {
        if (!S.brainInfo || !S.brainInfo.replyId) return;
        global.open?.("/s/" + encodeURIComponent(S.brainInfo.replyId), "_blank", "noopener");
      }, sig);

      S.brainRetryBtn.addEventListener("click", () => {
        S.brainError = "";
        applyBrainView();
        ensureBrain();
      }, sig);

      S.tier1Btn.addEventListener("click", () => {
        S.tier1Open = !S.tier1Open;
        S.tier1Strip.hidden = !S.tier1Open;
        S.tier1Btn.setAttribute("aria-pressed", S.tier1Open ? "true" : "false");
        S.tier1Btn.setAttribute("aria-expanded", S.tier1Open ? "true" : "false");
      }, sig);

      S.pinBtn.addEventListener("click", () => {
        S.pinned = !S.pinned;
        S.pinBtn.setAttribute("aria-pressed", S.pinned ? "true" : "false");
      }, sig);

      S.settingsBtn.addEventListener("click", () => {
        // Open first: the shell may move this same live popup into its modal.
        S.opts?.openSettings?.(S.settingsBtn);
        if (!isSettingsDocked() && !S.pinned) close();
      }, sig);

      S.closeBtn.addEventListener("click", () => close(), sig);
      S.tier1ResetBtn.addEventListener("click", () => resetSummary(), sig);
      if (!S.cc) S.sendBtn.addEventListener("click", () => sendMessage(), sig);

      // WsInput, when present, owns Enter (send) / Shift+Enter (newline), the
      // IME composition guard and list continuation; its onChange keeps the
      // send button state in sync. The plain textarea gets the same keys.
      S.inputApi = attachWsInput();
      if (S.cc) S.cc.setMicAvailable(!!S.inputApi?.voice);
      if (!S.inputApi) {
        S.inputEl.addEventListener("input", syncInputSize, sig);
        S.inputEl.addEventListener("keydown", event => {
          if (event.key === "Enter" && !event.shiftKey && !event.isComposing && event.keyCode !== 229) {
            event.preventDefault();
            sendMessage();
          }
        }, sig);
      }

      S.popup.addEventListener("pointerdown", () => { S.focusRequested = true; }, sig);
      doc.addEventListener("keydown", event => {
        if (event.defaultPrevented) return;
        if (event.key === "Escape" && S.openState && (!S.pinned || isSettingsDocked())) {
          if (isSettingsDocked() && !S.popup.contains(event.target)) return;
          event.preventDefault();
          const docked = isSettingsDocked();
          close();
          if (!docked) S.opts?.getChatButton?.()?.focus?.();
        }
      }, sig);

      doc.addEventListener("pointerdown", event => {
        if (!S.openState) return;
        const target = event.target;
        if (S.popup?.contains(target)) return;
        if (isSettingsDocked() && settingsSession.dialog.contains(target)) {
          settingsFocus();
          return;
        }
        if (S.pinned) return;
        const btn = S.opts?.getChatButton?.();
        if (btn && (btn === target || btn.contains(target))) return;
        if (S.opts?.isToggleTarget?.(target, event)) return;
        close();
      }, sig);

      // resizable panel: grips update an in-memory size (rAF-coalesced), the
      // size persists once per drag
      S.resizer = global.WsCompanionMessengerResize?.attach(S.popup, {
        doc, getSide: () => S.caret?.dataset.side, onResize: placePopup
      }) || null;
      global.addEventListener?.("resize", messengerResizeInvalidated, sig);
      global.addEventListener?.("storage", event => {
        if (event.key === "ws_dashboard_fonts" || event.key === null) syncAppearance();
      }, sig);
      global.addEventListener?.("message", event => {
        if (!event || !S.brainFrame || !S.brainFrame.contentWindow) return;
        const origin = currentOrigin();
        if (origin && event.origin !== origin) return;
        if (event.source !== S.brainFrame.contentWindow) return;
        const data = event.data;
        if (!data || typeof data !== "object") return;
        if (data.wsShell === "ready") syncAppearance();
        // The compact frame is outside the shell bridge's entry map: its press,
        // activity and key posts (and a send) count as presence for the away timer.
        if (data.wsShell === "press" || data.wsShell === "activity" || data.wsShell === "key" ||
            data.wsCompanionCompact === "user-send") {
          try { docRef()?.dispatchEvent(new CustomEvent("ws-shell-activity")); } catch (_) { /* no doc */ }
        }
        if (data.wsShell === "key" && data.key === "companion" && S.openState) {
          if (!settingsShortcut()) keyboardToggle();
        }
        // Focused Brain frames relay Escape here rather than through the
        // shell's entry map. Match the parent document's unpinned close rule.
        if (data.wsShell === "key" && data.key === "esc" && S.openState && (!S.pinned || isSettingsDocked())) {
          const docked = isSettingsDocked();
          close();
          if (!docked) S.opts?.getChatButton?.()?.focus?.();
        }
        if (data.wsCompanionCompact === "user-send") {
          settingsUserSend();
          // A host without a body (the messenger level) opts out of the reflex.
          if (S.opts?.reflex !== false) global.WsCompanion?.reflex?.onUserSend?.(data);
          S.opts?.onUserSend?.(data);
        }
      }, sig);

      if (global.wsCompanionPhoneState && typeof global.wsCompanionPhoneState === "object") {
        applySnapshot(global.wsCompanionPhoneState);
      } else {
        render();
      }
      applyBrainView();
      placePopup();
      syncSettings();
    }

    return {
      mount, open, close, toggle, keyboardToggle, applySnapshot, syncTheme, syncAppearance, syncMessengerTheme, onBrainChanged, sendMessage,
      beginSettings, endSettings, syncSettings, settingsShortcut, settingsFocus, releaseSettingsPopup
    };
  }

  global.WsCompanionMessengerControl = { install };
})(window);
