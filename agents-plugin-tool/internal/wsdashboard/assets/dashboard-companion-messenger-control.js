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
      S, t, statusForSnapshot, docRef, fetchImpl, render, reposition, repositionPhased,
      buildDom, isBrainActive, dispose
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
      global.wsWritePhase(messengerResizePrepare);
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

    function applySnapshot(next) {
      if (!next || typeof next !== "object") return;
      // SSE events can race: drop a snapshot older than the
      // one shown (same daemon epoch, lower seq).
      const newer = global.WsCompanion?.phoneSnapNewer;
      if (typeof newer === "function" && !newer(S.snapshot, next)) return;
      const pendingApproval = next.pendingApproval && typeof next.pendingApproval === "object" && next.pendingApproval.requestId
        ? next.pendingApproval
        : null;
      S.snapshot = { ...next, pendingApproval };
      render();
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
      const badgeStyle = global.WsBadgeStyle.get();
      postToBrainFrame({ wsShell: "appearance", fontMessenger, cmTheme: currentMessengerTheme(), badgeStyle });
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

    const INPUT_SOURCES = { browser: true, desktop: true, none: true };
    const VOICE_STAGES = { idle: true, recording: true, transcribing: true, refining: true };
    const compactInputState = {
      voiceActive: false, voiceSource: "none", voiceSurface: "none",
      typingActive: false, typingLastMs: 0, typingSource: "none", typingSurface: "none"
    };

    function cleanInputEnum(v, allowed, fb) {
      return typeof v === "string" && Object.prototype.hasOwnProperty.call(allowed, v) ? v : fb;
    }
    function cleanCompactVoice(raw) {
      const r = raw && typeof raw === "object" ? raw : {};
      const stage = cleanInputEnum(r.stage, VOICE_STAGES, "idle");
      const active = stage !== "idle" && r.active === true;
      return {
        active,
        stage: active ? stage : "idle",
        source: cleanInputEnum(r.source, INPUT_SOURCES, "none"),
        surface: r.surface === "companion-messenger" ? "companion-messenger" : "none"
      };
    }
    function cleanCompactTyping(raw) {
      const r = raw && typeof raw === "object" ? raw : {};
      const n = Number(r.lastTypedMs);
      return {
        active: r.active === true,
        lastTypedMs: Number.isFinite(n) && n >= 0 ? Math.min(Math.floor(n), Number.MAX_SAFE_INTEGER) : 0,
        source: cleanInputEnum(r.source, INPUT_SOURCES, "none"),
        surface: r.surface === "companion-messenger" ? "companion-messenger" : "none"
      };
    }
    function forwardCompactInput(data) {
      const sm = global.WsCompanion?.stateMachine;
      if (!data || typeof data.input !== "object" || !data.input) return;
      const patch = {};
      if (data.input.voice !== undefined) {
        patch.voice = cleanCompactVoice(data.input.voice);
        compactInputState.voiceActive = patch.voice.active;
        compactInputState.voiceSource = patch.voice.source;
        compactInputState.voiceSurface = patch.voice.surface;
      }
      if (data.input.typing !== undefined) {
        patch.typing = cleanCompactTyping(data.input.typing);
        compactInputState.typingActive = patch.typing.active;
        compactInputState.typingLastMs = patch.typing.lastTypedMs;
        compactInputState.typingSource = patch.typing.source;
        compactInputState.typingSurface = patch.typing.surface;
      }
      const events = [];
      if (Array.isArray(data.events)) {
        for (const ev of data.events.slice(0, 8)) {
          if (!ev || (ev.kind !== "user:voice_activity" && ev.kind !== "user:typing_activity")) continue;
          events.push({
            kind: ev.kind,
            payload: ev.kind === "user:voice_activity" ? cleanCompactVoice(ev.payload) : cleanCompactTyping(ev.payload)
          });
        }
      }
      sm?.reportInput?.(patch, { emit: true, events });
    }
    function clearCompactInput() {
      if (!compactInputState.voiceActive && !compactInputState.typingActive) return;
      const sm = global.WsCompanion?.stateMachine;
      const patch = {}, events = [];
      if (compactInputState.voiceActive) {
        const v = { active: false, stage: "idle", source: compactInputState.voiceSource, surface: compactInputState.voiceSurface };
        patch.voice = v;
        events.push({ kind: "user:voice_activity", payload: v });
      }
      if (compactInputState.typingActive) {
        const t = { active: false, lastTypedMs: compactInputState.typingLastMs, source: compactInputState.typingSource, surface: compactInputState.typingSurface };
        patch.typing = t;
        events.push({ kind: "user:typing_activity", payload: t });
      }
      compactInputState.voiceActive = compactInputState.typingActive = false;
      sm?.reportInput?.(patch, { emit: true, events });
    }

    function syncBrainVisibility(shown) {
      if (!shown) clearCompactInput();
      if (!S.brainFrame) return;
      if (!shown && typeof S.brainFrame.contentWindow?.wsHideFrame === "function") {
        try { S.brainFrame.contentWindow.wsHideFrame(); } catch (_) { /* best effort */ }
      }
      postToBrainFrame({ wsShell: "shown", shown: !!shown });
      if (shown) { syncTheme(currentTheme()); syncAppearance(); }
    }

    function clearCloseArm() {
      if (S.brainCloseArmTimer !== null) clearTimeout(S.brainCloseArmTimer);
      S.brainCloseArmTimer = null;
      S.brainCloseBtn?.removeAttribute("data-armed");
      if (S.brainCloseBtn) {
        S.brainCloseBtn.title = t("js.companion.messenger.reset_session", "Reset / close session");
        S.brainCloseBtn.setAttribute("aria-label", S.brainCloseBtn.title);
      }
    }

    function finishBrainAction() {
      if (S.brainInterruptTimer !== null) clearTimeout(S.brainInterruptTimer);
      S.brainInterruptTimer = null;
      S.brainActionBusy = "";
      S.brainAction = null;
    }

    function clearBrainControls() {
      S.brainInterruptHold?.cancel();
      clearCloseArm();
      finishBrainAction();
      S.brainActionError = "";
      S.brainStateVersion++;
      S.brainGeneration++;
      brainPending = null;
      S.brainLoading = false;
    }

    function syncBrainControls() {
      const st = S.brainAgentState;
      const visible = isBrainActive() && !!S.mountedBrainRid && !!st;
      const gone = st?.status === "closed" || st?.status === "handed_off";
      let state = "stopped";
      if (st?.status === "closed") state = "closed";
      else if (st?.status === "handed_off") state = "handed-off";
      else if (st?.compacting) state = "compacting";
      else if (st?.running) state = "running";
      else if (st?.process) state = "idle";
      const labels = {
        running: t("js.companion.messenger.process.running", "Running"),
        compacting: t("js.hud.compacting", "Compacting"),
        idle: t("js.companion.messenger.process.idle", "Idle"),
        stopped: t("js.companion.messenger.process.stopped", "Stopped"),
        closed: t("js.companion.messenger.process.closed", "Closed"),
        "handed-off": t("js.companion.messenger.process.handed_off", "Handed off")
      };
      if (S.brainProcBadge) {
        S.brainProcBadge.hidden = !visible;
        S.brainProcBadge.dataset.procState = state;
        S.brainProcBadge.title = labels[state];
        S.brainProcLabel.textContent = labels[state];
      }
      [
        // Like the composer's interrupt badge, Interrupt stays hidden while
        // compacting so a hold never cuts the compaction short.
        [S.brainInterruptBtn, st?.running && !st?.compacting],
        [S.brainStopBtn, st?.canControl],
        [S.brainCloseBtn, st?.canControl]
      ].forEach(([btn, allowed]) => {
        if (!btn) return;
        btn.hidden = !visible || gone || !allowed;
        btn.disabled = !!S.brainActionBusy || (btn === S.brainStopBtn && (!st?.process || !!st?.compacting));
        if (btn === S.brainInterruptBtn && (btn.hidden || btn.disabled)) S.brainInterruptHold?.cancel();
        if (btn === S.brainStopBtn) {
          btn.title = st?.process ? t("js.companion.messenger.stop_process", "Stop process") : t("js.companion.messenger.process_stopped_asleep", "Process stopped (asleep)");
          btn.setAttribute("aria-label", btn.title);
        }
      });
      if (!visible || gone) clearCloseArm();
      if (S.brainActionErrorEl) {
        S.brainActionErrorEl.hidden = !S.brainActionError;
        S.brainActionErrorEl.textContent = S.brainActionError;
        S.brainActionErrorEl.title = t("js.companion.messenger.dismiss_error", "Dismiss error");
        S.brainActionErrorEl.setAttribute("aria-label", S.brainActionError + " — " + S.brainActionErrorEl.title);
      }
    }

    function applyBrainAgentState(data, rid) {
      if (!data || S.mountedBrainRid !== rid || (data.id || data.rid) !== rid) return;
      const relay = data.wsCompanionCompact === "agent-state";
      const status = String(data.status || "");
      const gone = status === "closed" || status === "handed_off";
      S.brainAgentState = {
        rid, status, process: !gone && !!data.process,
        running: !gone && (status === "running" || (relay && !!data.running)),
        compacting: !gone && !!data.compacting,
        canControl: relay ? !!data.canControl : !!data.can_control,
        safeStop: relay ? !!data.safeStop : !!data.safe_stop
      };
      S.brainStateVersion++;
      // A relay proves the frame's scripts listen; a picker asked for before
      // then waits for it.
      if (relay) S.brainRelayRid = rid;
      if (S.brainInterruptTimer !== null && !S.brainAgentState.running) finishBrainAction();
      syncBrainControls();
      deliverPicker();
    }

    // openPicker shows the Messenger (docked beside a wide Settings) and asks
    // its Brain frame for the model picker. False when it cannot show here,
    // such as behind a narrow Settings modal; the caller decides what to close.
    function openPicker() {
      if (!S.mounted || !S.popup) return false;
      let shown;
      if (settingsSession && !isSettingsDocked()) shown = settingsShortcut();
      else shown = S.openState || open();
      if (!shown) return false;
      // The picker takes focus inside the frame; a later composer focus
      // from the open handshake would close it again.
      S.focusRequested = false;
      S.settingsFocusPending = false;
      S.pickerWanted = true;
      deliverPicker();
      return true;
    }
    function deliverPicker() {
      if (!S.pickerWanted || !S.openState || !S.brainFrame || !S.mountedBrainRid || S.brainRelayRid !== S.mountedBrainRid) return;
      S.pickerWanted = false;
      S.brainFrame.focus?.();
      postToBrainFrame({ wsCompanionCompact: "open-picker" });
    }

    function hasAgentRoutes() { return docRef()?.documentElement?.getAttribute?.("data-agents") !== "0"; }
    async function refreshBrainAgentState(rid) {
      const f = fetchImpl(), cancel = S.cancel, version = S.brainStateVersion;
      if (!f || !rid || !hasAgentRoutes()) return;
      try {
        const res = await f("/agents/" + encodeURIComponent(rid), { credentials: "same-origin" });
        const data = res.status === 404 ? { id: rid, status: "closed" } : await res.json();
        if (!S.mounted || S.cancel !== cancel || S.mountedBrainRid !== rid || S.brainStateVersion !== version) return;
        if (res.ok || res.status === 404) applyBrainAgentState(data, rid);
      } catch (_) { /* The iframe relay remains the live source after a failed read. */ }
    }

    function reportBrainState(data) {
      if (!data || typeof data !== "object" || typeof data.phase !== "string") return false;
      const sm = window.WsCompanion?.stateMachine;
      if (typeof sm?.reportBrain === "function") {
        return sm.reportBrain(data) !== false;
      }
      return true;
    }

    function resetBrainState() {
      window.WsCompanion?.stateMachine?.resetBrain?.();
    }

    function showBrainClosed() {
      clearCompactInput();
      resetBrainState();
      clearBrainControls();
      S.brainFrame?.remove();
      S.brainFrame = null;
      S.mountedBrainRid = "";
      S.brainInfo = null;
      S.brainMode = false;
      S.brainAgentState = null;
      S.brainClosed = true;
      S.brainError = "";
      applyBrainView();
    }

    async function runBrainAction(kind) {
      const st = S.brainAgentState, rid = S.mountedBrainRid;
      if (!isBrainActive() || !st || S.brainActionBusy || st.status === "closed" || st.status === "handed_off") return;
      if (kind === "interrupt" ? !st.running || st.compacting : !st.canControl || (kind === "stop" && !st.process)) return;
      clearCloseArm();
      S.brainActionError = "";
      S.brainActionBusy = kind;
      const action = S.brainAction = { rid, cancel: S.cancel };
      const current = () => S.mounted && S.cancel === action.cancel && S.mountedBrainRid === rid && S.brainAction === action;
      syncBrainControls();
      try {
        if (kind === "interrupt" && S.brainFrame?.contentWindow) {
          // Bounded only while awaiting the mounted composer's interrupt reply.
          S.brainInterruptTimer = setTimeout(() => {
            if (!current()) return;
            finishBrainAction();
            S.brainActionError = t("js.companion.messenger.action_timeout", "The session did not respond. Try again.");
            syncBrainControls();
            refreshBrainAgentState(rid);
          }, 10000);
          S.brainFrame.contentWindow.postMessage({ wsCompanionCompact: "interrupt" }, currentOrigin());
          return;
        }
        // No mounted composer exists to restore into. The fallback's `returned`
        // strings are model envelopes and are intentionally unused.
        const res = await fetchImpl()("/agents/" + encodeURIComponent(rid) + "/" + kind, {
          method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" }, body: "{}"
        });
        let data = null;
        try { data = await res.json(); } catch (_) { /* Non-JSON HTTP refusal. */ }
        if (!current()) return;
        if (!res.ok) {
          S.brainActionError = data?.error || t("js.companion.messenger.action_error", "Could not update the session. Try again.");
          if (res.status === 404 || res.status === 409) await refreshBrainAgentState(rid);
        } else if (kind === "close") {
          applyBrainAgentState(data, rid);
          showBrainClosed();
        } else applyBrainAgentState(data, rid);
      } catch (_) {
        if (current()) {
          finishBrainAction();
          S.brainActionError = t("js.companion.messenger.action_error", "Could not update the session. Try again.");
          syncBrainControls();
        }
      } finally {
        // A delegated interrupt finishes on reply, idle state, timeout or dispose.
        if (current() && S.brainInterruptTimer === null) { finishBrainAction(); syncBrainControls(); }
      }
    }

    async function confirmBrainClose() {
      if (S.brainActionBusy || S.brainCloseBtn?.hidden) return;
      const btn = S.brainCloseBtn, rid = S.mountedBrainRid, cancel = S.cancel;
      if (typeof global.wsConfirm === "function") {
        S.brainActionBusy = "confirm";
        syncBrainControls();
        let accepted = false;
        try {
          accepted = await global.wsConfirm(t("js.companion.messenger.reset_confirm", "Close this session and clear its chat history?"), {
            accept: t("js.companion.messenger.reset_accept", "Close session"),
            cancel: t("js.companion.messenger.reset_cancel", "Cancel"), opener: btn, tone: "danger"
          });
        } catch (_) {
          if (S.cancel === cancel && S.mountedBrainRid === rid) S.brainActionError = t("js.companion.messenger.action_error", "Could not update the session. Try again.");
        } finally {
          if (S.cancel === cancel && S.mountedBrainRid === rid) { S.brainActionBusy = ""; syncBrainControls(); }
        }
        if (!accepted || !S.mounted || S.cancel !== cancel || S.mountedBrainRid !== rid) return;
      } else if (S.brainCloseArmTimer === null) {
        btn.setAttribute("data-armed", "");
        btn.title = t("js.companion.messenger.reset_armed", "Click again to close this session");
        btn.setAttribute("aria-label", btn.title);
        S.brainCloseArmTimer = setTimeout(clearCloseArm, 3500);
        return;
      }
      runBrainAction("close");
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
          try {
            if (S.brainFrame?.contentWindow?.location?.href === "about:blank") return;
          } catch (_) { /* cross-origin or unloading */ }
          S.brainFrameLoaded = true;
          syncTheme(currentTheme());
          syncAppearance();
          syncBrainVisibility(S.openState);
          if (S.openState) focusComposer();
        }, S.cancel ? { signal: S.cancel.signal } : undefined);
        S.brainWrap.replaceChildren(S.brainFrame);
        global.WsOverlayBroker?.registerFrame(S.brainFrame);
      }
      if (S.mountedBrainRid !== replyId || S.brainFrame.getAttribute("src") !== src) {
        clearBrainControls();
        S.brainAgentState = null;
        S.brainRelayRid = "";
        S.brainClosed = false;
        S.brainFrameLoaded = false;
        S.mountedBrainRid = replyId;
        S.brainFrame.src = src;
        S.brainFrame.setAttribute("src", src);
        refreshBrainAgentState(replyId);
      }
    }

    function applyBrainView() {
      if (!S.popup || !S.mounted) return;
      const activeBrain = isBrainActive();
      const legacyStatus = activeBrain ? null : statusForSnapshot(S.snapshot);
      S.popup.dataset.mode = activeBrain ? "brain" : "legacy";
      if (S.brainWrap) S.brainWrap.hidden = !activeBrain;
      if (S.popoutBtn) S.popoutBtn.hidden = !activeBrain;
      if (S.brainFallbackEl) {
        S.brainFallbackEl.hidden = activeBrain || (!S.brainError && !S.brainClosed);
        if (S.brainClosed) S.brainFallbackMsg.textContent = t("js.companion.messenger.session_closed", "Session closed. Start a new session when you are ready.");
        S.brainRetryBtn.textContent = S.brainClosed ? t("js.companion.messenger.start_session", "Start new session") : t("js.companion.messenger.brain_retry", "Retry");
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
      syncBrainControls();
    }

    // ensureBrain shares one in-flight handshake; callers may await it.
    let brainPending = null;
    const BRAIN_UNAVAILABLE = () => t("js.companion.messenger.brain_unavailable", "Companion Lead is unavailable — retry to reconnect.");
    function ensureBrain() {
      if (!brainPending) {
        const pending = fetchBrain().finally(() => { if (brainPending === pending) brainPending = null; });
        brainPending = pending;
      }
      return brainPending;
    }

    async function fetchBrain() {
      const f = fetchImpl();
      if (!f || S.brainLoading) return;
      S.brainLoading = true;
      const cancel = S.cancel, generation = S.brainGeneration;
      const startedRid = S.mountedBrainRid || (typeof S.brainInfo?.replyId === "string" ? S.brainInfo.replyId.trim() : "");
      const current = () => S.mounted && S.cancel === cancel && S.brainGeneration === generation;
      try {
        const res = await f("/api/companion/brain", { credentials: "same-origin" });
        if (!current()) return;
        S.brainDenied = !!res && (res.status === 401 || res.status === 403);
        if (!res || S.brainDenied) {
          // An unauthenticated or refused viewer sees the retry panel, never a
          // silent switch to the loopback-only /api/companion/phone/* routes.
          S.brainMode = false;
          resetBrainState();
          S.brainError = BRAIN_UNAVAILABLE();
          applyBrainView();
          return;
        }
        let data = null;
        try { data = await res.json(); } catch (_) { data = null; }
        if (!current()) return;
        if (res.ok && data && data.ready && data.replyId) {
          const liveRid = typeof S.brainInfo?.replyId === "string" ? S.brainInfo.replyId.trim() : "";
          if (liveRid && liveRid !== startedRid && data.replyId !== liveRid) return;
          const changed = S.mountedBrainRid && S.mountedBrainRid !== data.replyId;
          S.brainInfo = data;
          S.brainMode = true;
          S.brainError = "";
          reportBrainState(data);
          mountBrainFrame(data.replyId);
          applyBrainView();
          if (S.openState && !changed) syncBrainVisibility(true);
          return;
        }
        // 503 ({ready:false,error}), any other failure, or a body that is not a
        // ready Brain: the retry panel, never the legacy routes.
        if (data && data.activity_seq !== undefined) reportBrainState(data);
        else resetBrainState();
        S.brainMode = false;
        S.brainError = (data && data.error) || BRAIN_UNAVAILABLE();
        applyBrainView();
      } catch (_) {
        if (!current()) return;
        // A network error is a Brain error, not a legacy daemon.
        S.brainDenied = false;
        S.brainMode = false;
        resetBrainState();
        S.brainError = BRAIN_UNAVAILABLE();
        applyBrainView();
      } finally {
        if (S.cancel === cancel && S.brainGeneration === generation) S.brainLoading = false;
      }
    }

    function onBrainChanged(payload) {
      if (!payload || typeof payload !== "object") return;
      const nextRid = typeof payload.replyId === "string" ? payload.replyId.trim() : "";
      const prevRid = S.mountedBrainRid || (typeof S.brainInfo?.replyId === "string" ? S.brainInfo.replyId.trim() : "");
      if (!nextRid) {
        S.brainGeneration++;
        brainPending = null;
        S.brainLoading = false;
        if (typeof payload.phase === "string" && payload.phase.trim() &&
            (payload.seq !== undefined || payload.activity_seq !== undefined)) {
          reportBrainState(payload);
        } else {
          resetBrainState();
        }
        return;
      }
      if (prevRid && prevRid !== nextRid) {
        S.brainGeneration++;
        brainPending = null;
        S.brainLoading = false;
      }
      if (typeof payload.phase === "string" && payload.phase.trim()) {
        reportBrainState(payload);
      } else if (S.mountedBrainRid && S.mountedBrainRid !== nextRid) {
        resetBrainState();
      }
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
          try { S.brainFrame.contentWindow?.focus?.(); } catch (_) { /* unloading */ }
          if (S.brainFrameLoaded !== false) S.settingsFocusPending = false;
        }
        postToBrainFrame({ wsShell: "companion-focus" });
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
      global.WsCompanion?.stateMachine?.reportMetadata?.({ messenger: { open: true } });
      const handshake = ensureBrain();
      handshake.then(() => focusComposer());
      if (S.brainMode && S.brainFrame) {
        syncBrainVisibility(true);
      }
      render();
      applyBrainView();
      focusComposer();
      return true;
    }

    function close(options) {
      S.brainInterruptHold?.cancel();
      clearCloseArm();
      if (!S.mounted || !S.popup || !S.openState) return false;
      if (settingsSession && isSettingsDocked() && !options?.settings) {
        settingsSession.dismissed = true;
        restoreSettingsPopup();
        settingsSession.dialog.querySelector("iframe")?.focus?.();
      }
      S.focusRequested = false;
      S.settingsFocusPending = false;
      S.pickerWanted = false;
      S.openState = false;
      S.popup.classList.add("is-closed");
      S.popup.setAttribute("aria-hidden", "true");
      if (S.brainMode && S.brainFrame) syncBrainVisibility(false);
      S.opts?.onOpenChange?.(false);
      global.WsCompanion?.stateMachine?.reportMetadata?.({ messenger: { open: false } });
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
      S.brainInterruptHold = global.WsHoldConfirm?.attach?.(S.brainInterruptBtn, {
        duration: 500,
        rejectText: t("js.interrupt.hold.reject", "Hold 0.5s to interrupt"),
        canStart: btn => S.openState && !btn.hidden && !btn.disabled && !S.brainActionBusy &&
          isBrainActive() && S.brainInfo.replyId === S.mountedBrainRid && S.brainAgentState?.rid === S.mountedBrainRid,
        onConfirm: (btn, held) => { if (held) runBrainAction("interrupt"); }
      });
      S.brainStopBtn.addEventListener("click", () => runBrainAction("stop"), sig);
      S.brainCloseBtn.addEventListener("click", confirmBrainClose, sig);
      S.brainCloseBtn.addEventListener("blur", clearCloseArm, sig);
      global.addEventListener?.("blur", clearCloseArm, sig);
      S.brainActionErrorEl.addEventListener("click", () => { S.brainActionError = ""; syncBrainControls(); }, sig);

      S.popoutBtn.addEventListener("click", () => {
        if (!S.brainInfo || !S.brainInfo.replyId) return;
        global.open?.("/s/" + encodeURIComponent(S.brainInfo.replyId), "_blank", "noopener");
      }, sig);

      S.brainRetryBtn.addEventListener("click", () => {
        S.brainError = "";
        applyBrainView();
        ensureBrain();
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
        if (event.origin !== origin) return;
        if (event.source !== S.brainFrame.contentWindow) return;
        const data = event.data;
        if (!data || typeof data !== "object") return;
        if (data.rid === S.mountedBrainRid) {
          if (data.wsCompanionCompact === "agent-state") applyBrainAgentState(data, data.rid);
          if (data.wsCompanionCompact === "interrupt-result" && S.brainActionBusy === "interrupt") {
            finishBrainAction();
            S.brainActionError = data.ok ? "" : (data.error || t("js.companion.messenger.action_error", "Could not update the session. Try again."));
            syncBrainControls();
          }
        }
        if (data.wsShell === "ready") syncAppearance();
        if (data.wsShell === "key" && S.openState && !S.brainFrame.hidden && S.brainFrame.getClientRects?.().length
            && (data.key !== "command-modal" || data.rid === S.mountedBrainRid)) {
          const match = global.WsCommandShortcut?.commandMessage(data);
          if (match) global.WsCommandModalOwner?.trigger(match.key, match.mode);
        }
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
        if (data.wsShell === "companion-input") {
          forwardCompactInput(data);
        }
      }, sig);

      if (global.wsCompanionPhoneState && typeof global.wsCompanionPhoneState === "object") {
        applySnapshot(global.wsCompanionPhoneState);
      }
      render();
      applyBrainView();
      placePopup();
      syncSettings();
    }

    return {
      clearCompactInput, clearBrainControls, resetBrainState, mount, open, close, toggle, keyboardToggle, applySnapshot, syncTheme, syncAppearance, syncMessengerTheme, onBrainChanged,
      beginSettings, endSettings, syncSettings, settingsShortcut, settingsFocus, releaseSettingsPopup, openPicker
    };
  }

  global.WsCompanionMessengerControl = { install };
})(window);
