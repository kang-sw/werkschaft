(function (C) {
  "use strict";

  // ============================================================================
  // Companion Stage Coordinator (Lifecycle, Pack Loading, Frame Loop & Public API)
  // ============================================================================

  const { clamp } = C;
  const {
    VRM_BREAKOUT_FPS,
    VRM_ACTIVE_FPS,
    VRM_IDLE_FPS,
    VRM_IDLE_AFTER_MS,
    tOr
  } = C.stageInternals;
  let mountedRailObserver, mountedStage = null;

  // Numeric samples only on normal ticks; WsJank allocates a crumb for slow phases.
  function slowPhase(op, start) {
    const end = performance.now();
    if (end - start > 16 && typeof WsJank !== "undefined" && WsJank) WsJank.stage?.("companion", op, start, end - start);
    return end;
  }

  function gearIcon(doc) {
    const ns = "http://www.w3.org/2000/svg";
    const svg = doc.createElementNS(ns, "svg");
    svg.setAttribute("viewBox", "0 0 24 24");
    svg.setAttribute("aria-hidden", "true");
    const teeth = doc.createElementNS(ns, "circle");
    for (const [name, value] of [["cx", "12"], ["cy", "12"], ["r", "8"], ["fill", "none"], ["stroke", "currentColor"],
      ["stroke-width", "4"], ["stroke-dasharray", "3.14 3.14"]]) teeth.setAttribute(name, value);
    const ring = doc.createElementNS(ns, "circle");
    for (const [name, value] of [["cx", "12"], ["cy", "12"], ["r", "5"], ["fill", "none"], ["stroke", "currentColor"],
      ["stroke-width", "2.5"]]) ring.setAttribute(name, value);
    svg.append(teeth, ring);
    return svg;
  }

  // Unread count beside the projected laptop; signals fills the count.
  function unreadPopButton(doc) {
    const ns = "http://www.w3.org/2000/svg";
    const svgEl = (viewBox, cls) => {
      const svg = doc.createElementNS(ns, "svg");
      svg.setAttribute("viewBox", viewBox);
      svg.setAttribute("aria-hidden", "true");
      svg.setAttribute("class", cls);
      return svg;
    };
    const el = (tag, attrs) => {
      const node = doc.createElementNS(ns, tag);
      for (const [name, value] of attrs) node.setAttribute(name, value);
      return node;
    };
    const button = doc.createElement("button");
    button.type = "button";
    button.className = "ws-companion-unread-pop";
    button.hidden = true;
    button.setAttribute("aria-controls", "companion-messenger");
    const tail = svgEl("0 0 7 9", "ws-companion-unread-pop-tail");
    tail.append(el("path", [["d", "M7 0 L1.2 4.1 C0.4 4.7 0.6 5.8 1.6 6.1 L7 8.5 Z"]]));
    const icon = svgEl("0 0 24 24", "ws-companion-unread-pop-icon");
    icon.append(el("path", [["d", "M21 11.5a8.38 8.38 0 0 1-.9 3.8 8.5 8.5 0 0 1-7.6 4.7 8.38 8.38 0 0 1-3.8-.9L3 21l1.9-5.7a8.38 8.38 0 0 1-.9-3.8 8.5 8.5 0 0 1 4.7-7.6 8.38 8.38 0 0 1 3.8-.9h.5a8.48 8.48 0 0 1 8 8v.5z"],
      ["fill", "none"], ["stroke", "currentColor"], ["stroke-width", "2"], ["stroke-linecap", "round"], ["stroke-linejoin", "round"]]));
    for (const cx of ["9.5", "12.5", "15.5"]) icon.append(el("circle", [["cx", cx], ["cy", "11.5"], ["r", "1"], ["fill", "currentColor"]]));
    const num = doc.createElement("span");
    num.className = "ws-companion-unread-pop-num";
    const tip = doc.createElement("span");
    tip.className = "ws-companion-unread-pop-tip";
    tip.setAttribute("aria-hidden", "true");
    const tipText = doc.createElement("span");
    const kbd = doc.createElement("kbd");
    kbd.textContent = "Shift+Space";
    tip.append(tipText, kbd);
    button.append(tail, icon, num, tip);
    return { button, num, tipText };
  }

  function createRecoveryDom(doc, options, handlers) {
    const slot = doc.createElement("div");
    slot.className = "ws-companion-recovery-slot";
    slot.dataset.mode = "docked";
    slot.hidden = true;
    const pill = doc.createElement("div");
    pill.className = "ws-companion-recovery";
    pill.setAttribute("role", "status");
    pill.setAttribute("aria-live", "polite");
    pill.hidden = true;
    const dot = doc.createElement("span");
    dot.className = "ws-companion-recovery-dot";
    dot.setAttribute("aria-hidden", "true");
    const label = doc.createElement("span");
    label.className = "ws-companion-recovery-label";
    const labelFull = doc.createElement("span");
    labelFull.className = "ws-companion-recovery-label-full";
    labelFull.textContent = tOr("js.companion.recovery.stopped", "State machine stopped");
    const labelShort = doc.createElement("span");
    labelShort.className = "ws-companion-recovery-label-short";
    labelShort.textContent = tOr("js.companion.recovery.short", "Stopped");
    const labelBusy = doc.createElement("span");
    labelBusy.className = "ws-companion-recovery-label-busy";
    labelBusy.textContent = tOr("js.companion.recovery.retrying", "Retrying…");
    labelBusy.hidden = true;
    label.append(labelFull, labelShort, labelBusy);
    const retry = doc.createElement("button");
    retry.type = "button";
    retry.className = "ws-companion-recovery-retry";
    retry.textContent = tOr("js.companion.recovery.retry", "Retry");
    retry.addEventListener("click", event => {
      event.stopPropagation();
      handlers.onRecoveryRetry();
    }, options);
    pill.append(dot, label, retry);
    slot.append(pill);
    return {
      recoverySlot: slot,
      recoveryPill: pill,
      recoveryLabelFull: labelFull,
      recoveryLabelShort: labelShort,
      recoveryLabelBusy: labelBusy,
      recoveryRetry: retry
    };
  }

  function createStageDom(doc, options, handlers) {
    const node = doc.createElement("div");
    node.className = "ws-companion";
    node.dataset.renderer = "none";
    node.dataset.dock = "hidden";
    const hit = doc.createElement("div");
    hit.className = "ws-companion-hit";
    const character = doc.createElement("button");
    character.type = "button";
    character.className = "ws-companion-character";
    // A body click (or Enter/Space) toggles the messenger dialog and knocks.
    // Its label names that action; the hover pill renders data-tip (no native
    // title, so no second browser tooltip), and layout swaps both on toggle.
    const bodyLabel = tOr("js.companion.messenger.body_open", "Open messenger");
    character.dataset.tip = bodyLabel;
    character.setAttribute("aria-label", bodyLabel);
    character.setAttribute("aria-haspopup", "dialog");
    character.setAttribute("aria-expanded", "false");
    character.setAttribute("aria-controls", "companion-messenger");
    const stageOverlay = doc.createElement("div");
    stageOverlay.className = "ws-companion-stage-overlay";
    stageOverlay.setAttribute("aria-hidden", "true");
    stageOverlay.hidden = true;
    const vrmContainer = doc.createElement("div");
    vrmContainer.className = "ws-companion-vrm-wrap";
    vrmContainer.setAttribute("aria-hidden", "true");
    vrmContainer.hidden = true;
    stageOverlay.append(vrmContainer);
    const grip = doc.createElement("div");
    grip.className = "ws-companion-resize";
    grip.tabIndex = 0;
    grip.setAttribute("role", "slider");
    grip.setAttribute("aria-orientation", "vertical");
    grip.setAttribute("aria-label", wsT("js.companion.resize"));
    // Initial range mirrors the layout control (152..360, starting height 240);
    // the layout pass refreshes it against the live cap.
    grip.setAttribute("aria-valuemin", "152");
    grip.setAttribute("aria-valuemax", "360");
    grip.setAttribute("aria-valuenow", "240");
    const gear = doc.createElement("button");
    gear.type = "button";
    gear.className = "ws-companion-gear";
    gear.title = wsT("js.companion.settings");
    gear.setAttribute("aria-label", gear.title);
    gear.append(gearIcon(doc));
    if (handlers.openSettings) {
      gear.addEventListener("click", () => {
        handlers.onOpenSettings(gear);
      }, options);
    } else {
      gear.hidden = true;
    }
    const openLabel = tOr("js.companion.messenger.open", "Open companion messenger");
    const { button: unreadPop, num: unreadPopNum, tipText: unreadPopTip } = unreadPopButton(doc);
    unreadPop.addEventListener("click", event => {
      event.stopPropagation();
      handlers.onUnreadPopClick(unreadPop);
    }, options);
    const laptopHit = doc.createElement("button");
    laptopHit.type = "button";
    laptopHit.className = "ws-companion-laptop-hit";
    laptopHit.title = openLabel;
    laptopHit.setAttribute("aria-label", laptopHit.title);
    laptopHit.setAttribute("aria-expanded", "false");
    laptopHit.setAttribute("aria-pressed", "false");
    laptopHit.setAttribute("aria-controls", "companion-messenger");
    laptopHit.hidden = true;
    laptopHit.addEventListener("click", event => {
      event.stopPropagation();
      handlers.onLaptopClick(laptopHit);
    }, options);
    const knockFxLayer = doc.createElement("div");
    knockFxLayer.className = "ws-companion-knock-fx";
    knockFxLayer.setAttribute("aria-hidden", "true");
    hit.append(character, laptopHit, unreadPop, knockFxLayer);
    hit.hidden = true;
    const dock = doc.createElement("div");
    dock.className = "ws-companion-dock";
    dock.hidden = true;
    // Shared dock controls.
    dock.append(gear);
    window.wsCompanionRemote?.mount(dock, "ws-companion-gear", options.signal, gear.hidden);
    grip.hidden = true;
    // Pinned rail window modes resize the character from its crown; the grip
    // then sizes the scenic bay (dashboard-companion-stage-bay.js).
    const crown = doc.createElement("div");
    crown.className = "ws-companion-crown-resize";
    crown.tabIndex = 0;
    crown.setAttribute("role", "slider");
    crown.setAttribute("aria-orientation", "vertical");
    crown.setAttribute("aria-label", wsT("js.companion.resize"));
    crown.hidden = true;
    const recovery = createRecoveryDom(doc, options, handlers);
    const menu = doc.createElement("div");
    menu.className = "ws-companion-menu";
    menu.setAttribute("aria-label", wsT("js.companion.character"));
    menu.hidden = true;
    node.append(stageOverlay, hit, dock, grip, crown, recovery.recoverySlot, menu);
    doc.body.append(node);
    return { node, hit, dock, character, stageOverlay, vrmContainer, grip, crown, gear, unreadPop, unreadPopNum, unreadPopTip, laptopHit, knockFxLayer, menu, ...recovery };
  }

  // opts.sceneryOnly mounts just the rail window scenery: no VRM pack, hit
  // targets, loops, messenger entry or popup (the messenger host owns those
  // at the messenger level; at the off level there is none).
  function mount(config, _mute, openSettings, onEntryPlace, opts = {}) {
    const sceneryOnly = !!opts.sceneryOnly;
    const doc = document, root = doc.documentElement, rail = doc.getElementById("rail");
    const cancel = new AbortController(), options = { signal: cancel.signal };
    let controls = null;
    const dom = createStageDom(doc, options, {
      openSettings,
      onOpenSettings(gear) {
        controls.close();
        openSettings(gear);
      },
      onChatClick(trigger) {
        controls.close();
        window.WsCompanionMessenger?.toggle?.(trigger);
      },
      onLaptopClick(laptopHit) {
        controls.close();
        markVrmActivity();
        window.WsCompanionMessenger?.toggle?.(laptopHit);
        schedule();
      },
      // The pop only opens (never closes) the messenger; opening marks the
      // Brain read through onOpenChange, and an already open one reads here.
      onUnreadPopClick() {
        controls.close();
        markVrmActivity();
        const messenger = window.WsCompanionMessenger;
        if (!messenger?.isOpen?.()) messenger?.open?.();
        signals.markBrainRead();
        schedule();
      },
      // Stage pill retry is current-tab direct resetAndRetry (no BroadcastChannel).
      onRecoveryRetry() {
        if (isModalDimActive() || S.characterHidden || !isVrm() || !S.vrmRailVisible) return;
        if (C.stateMachine?.recoveryState?.() === "retrying") return;
        controls.close();
        markVrmActivity();
        C.stateMachine?.resetAndRetry?.();
        syncRecovery();
        schedule();
      }
    });
    // The messenger entry wherever no docked VRM body is on screen (below
    // 1600px, a collapsed rail, or no VRM loaded): the same Variant A entry the
    // messenger level mounts, which takes the rail slot only while no VRM can.
    // Its predicates read S lazily; the first refresh runs once S exists.
    const entry = sceneryOnly ? null : C.messengerEntry?.({
      doc,
      signal: cancel.signal,
      openSettings: openSettings ? opener => { controls.close(); openSettings(opener); } : null,
      onToggle(button) {
        controls.close();
        window.WsCompanionMessenger?.toggle?.(button);
      },
      allowDock: () => !isVrm(),
      vrmDocked: () => !S.characterHidden && S.node.dataset.dock === "rail-slot",
      onPlace: typeof onEntryPlace === "function" ? onEntryPlace : null
    }) || null;

    const S = {
      doc,
      root,
      rail,
      cancel,
      options,
      ...dom,
      entry,
      narrowBtn: entry?.button || null,
      narrowBadge: entry?.badge || null,
      sceneryOnly,
      sceneryDocked: false,
      characterHidden: !sceneryOnly && (() => { try { return localStorage.getItem("ws.companion.characterHidden") === "1"; } catch (_) { return false; } })(),
      model: null,
      rig: null,
      view: null,
      runner: C.scenarioRunner(),
      timing: C.timing(),
      state: window.WsShell.companionContext(),
      activeRid: root.dataset.rid || "",
      posture: { activity: "idle", rid: "" },
      sessionInactive: false,
      switchedAt: -Infinity,
      markedRid: undefined,
      railMark: undefined,
      railEvents: C.railSignals(),
      pairs: C.signalPairs(),
      currentConfig: config,
      frame: 0,
      idleTimer: 0,
      rafErrorStreak: 0,
      rafErrorLogged: false,
      last: 0,
      now: 0,
      viewStart: 0,
      lastBusy: 0,
      nextIdle: 45000,
      userAway: !!C.focus?.away?.(),
      lastVrmRenderAt: -Infinity,
      mixerSeq: 0,
      lastVrmActivityAt: performance.now(),
      vrmIdleMode: false,
      vrmBreakoutActive: false,
      vrmTargetFps: VRM_ACTIVE_FPS,
      lastVrmGazeX: 0,
      lastVrmGazeY: 0,
      vrmRailVisible: false,
      cursorSeen: false,
      lastVrmW: 0,
      lastVrmH: 0,
      lastVrmDpr: 0,
      lastVrmVw: 0,
      lastVrmVh: 0,
      lastVrmAnchorLeft: NaN,
      lastVrmAnchorTop: NaN,
      beat: null,
      viewBeat: null,
      viewPlaying: null,
      fx: null,
      decoration: null,
      fxWidth: 36,
      fxHeight: 24,
      lastCount: null,
      quipCtrl: null,
      alertCtrl: C.alertSource?.create?.(dom.node, doc) || null,
      alertUntil: -Infinity,
      quipUntil: 0,
      pendingQuip: "",
      wasVrmSpeaking: false,
      size: 96,
      vrmHeight: 240,
      dpr: 1,
      vw: 0,
      vh: 0,
      dirty: true,
      frameElement: null,
      frameInput: null,
      frameBox: null,
      home: { x: 0, y: 0, vrm: false, rail: false, hidden: true, avoiding: false },
      vrmPointer: null,
      lastVrmPointer: null,
      hitArea: "",
      companionHover: false,
      lastLaptopHitBox: null,
      lastLaptopHitStyle: { hidden: true, left: "", top: "", width: "", height: "", source: "" },
      laptopHitArea: { w: 0, h: 0 },
      lastUnreadPopStyle: { hidden: true, left: "", top: "", side: "" },
      // The pop's count: the daemon's Brain unread once its rail stream sent
      // companion-brain-unread (brainUnread), else the legacy unreadClient.
      unreadCount: 0,
      brainUnread: null,
      latestPhoneSnap: null,
      latestMood: null,
      // Phone gesture received while no rig was mounted; replayed after the
      // latest phone snapshot once a rig mounts unless a newer snapshot came.
      pendingPhoneGesture: "",
      wideMq: typeof window.matchMedia === "function" ? window.matchMedia("(min-width: 1600px)") : null,
      position: { x: 0, y: 0 },
      cursor: { x: 0, y: 0 },
      gaze: { x: 0, y: 0 },
      bodyBox: {},
      guards: { routeKind: "home", pose: "stand", idleMs: 0 },
      marks: Object.create(null),
      knockTimers: new Set()
    };

    const restore = doc.createElement("button");
    restore.type = "button";
    restore.className = "ws-companion-restore-btn";
    restore.title = wsT("js.companion.show");
    restore.setAttribute("aria-label", restore.title);
    restore.innerHTML = '<svg viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2"><circle cx="12" cy="7" r="3"/><path d="M5 21v-3a7 7 0 0 1 14 0v3M3 4v5h5M3 9a10 10 0 0 1 18 3"/></svg>';
    restore.hidden = !S.characterHidden;
    S.node.append(restore);
    restore.addEventListener("click", () => setCharacterHidden(false), options);

    let stageLease = null, layoutCtrl = null;
    let recoveryLeaveTimer = 0, recoveryLeaveListener = null, recoveryLastLock = "";
    function clearRecoveryLeave() {
      if (recoveryLeaveTimer) { clearTimeout(recoveryLeaveTimer); recoveryLeaveTimer = 0; }
      if (recoveryLeaveListener) {
        S.recoveryPill.removeEventListener("transitionend", recoveryLeaveListener);
        recoveryLeaveListener = null;
      }
      accountFrames();
    }
    function hideRecoveryImmediate() {
      clearRecoveryLeave();
      S.recoveryPill.classList.remove("leaving", "busy");
      S.recoveryPill.hidden = true;
      S.recoverySlot.hidden = true;
      delete S.recoveryPill.dataset.state;
      S.recoveryRetry.disabled = false;
      S.recoveryRetry.hidden = false;
    }
    function cancelRecoveryLeave() {
      if (!recoveryLeaveTimer && !S.recoveryPill.classList.contains("leaving")) return;
      hideRecoveryImmediate();
    }
    function recoveryTitle(state) {
      const kind = state === "retrying" ? recoveryLastLock : state;
      if (kind === "permanent") return tOr("js.companion.recovery.permanent", "Stopped by a script error. Retry to run again.");
      if (kind === "locked") return tOr("js.companion.recovery.transient", "Temporary load exhausted auto-recovery.");
      return tOr("js.companion.recovery.retrying", "Retrying…");
    }
    function syncRecovery() {
      if (sceneryOnly) return;
      const stageVisible = !cancel.signal.aborted && isVrm() && S.vrmRailVisible && !S.characterHidden;
      const state = C.stateMachine?.recoveryState?.() || "";
      if (!stageVisible) {
        hideRecoveryImmediate();
        return;
      }
      if (state === "locked" || state === "permanent" || state === "retrying") {
        clearRecoveryLeave();
        if (state === "locked" || state === "permanent") recoveryLastLock = state;
        const busy = state === "retrying";
        S.recoveryPill.classList.remove("leaving");
        S.recoveryPill.classList.toggle("busy", busy);
        S.recoveryPill.dataset.state = state;
        S.recoveryPill.title = recoveryTitle(state);
        S.recoveryLabelFull.hidden = busy;
        S.recoveryLabelShort.hidden = busy;
        S.recoveryLabelBusy.hidden = !busy;
        S.recoveryRetry.hidden = busy;
        S.recoveryRetry.disabled = busy;
        layoutCtrl.syncRecoveryPlacement(true);
        S.recoverySlot.hidden = false;
        S.recoveryPill.hidden = false;
        return;
      }
      if (S.recoveryPill.hidden || S.recoverySlot.hidden) {
        hideRecoveryImmediate();
        return;
      }
      if (S.recoveryPill.classList.contains("leaving")) return;
      if (S.doc.hidden || reducedMotion?.matches) {
        hideRecoveryImmediate();
        return;
      }
      S.recoveryPill.classList.add("leaving");
      S.recoveryRetry.disabled = true;
      const finish = () => hideRecoveryImmediate();
      recoveryLeaveListener = event => {
        if (event && event.target !== S.recoveryPill) return;
        finish();
      };
      S.recoveryPill.addEventListener("transitionend", recoveryLeaveListener);
      recoveryLeaveTimer = setTimeout(finish, 320);
      accountFrames();
    }
    S.syncRecovery = syncRecovery;
    S.cancelRecoveryLeave = cancelRecoveryLeave;

    function setCharacterHidden(hidden) {
      S.characterRestorePending = S.characterHidden && !hidden;
      S.characterHidden = !!hidden;
      try { localStorage.setItem("ws.companion.characterHidden", hidden ? "1" : "0"); } catch (_) { /* storage unavailable */ }
      restore.hidden = !hidden;
      S.alertCtrl?.hide?.();
      if (hidden) {
        if (S.frame) cancelAnimationFrame(S.frame);
        S.frame = 0;
        if (S.idleTimer) clearTimeout(S.idleTimer);
        S.idleTimer = 0;
        S.rig?.pause?.();
      }
      S.last = 0;
      // Suspension can cancel the queued layout; apply visibility before it does.
      layoutCtrl.setOverlayVisible(S.vrmRailVisible);
      layoutCtrl.layout();
      controls.close();
      S.entry?.refresh();
      schedule();
    }

    function isVrm() { return S.rig?.renderer === "vrm"; }
    function stageScene() { return sceneryOnly || (isVrm() && S.model) ? S.currentConfig.stageScene : "off"; }
    const stageWindow = rail && C.stageWindow?.(rail, stageScene,
      () => {
        // Scenery has its own scheduler even when no avatar loop is running.
        if (sceneryOnly || !isVrm() || S.characterHidden) S.vrmIdleMode = performance.now() - S.lastVrmActivityAt >= VRM_IDLE_AFTER_MS;
        return S.vrmIdleMode;
      },
      () => { markVrmActivity(true); schedule(); }, {
        tod: () => S.currentConfig.stageSceneTod || "auto",
        quality: () => S.currentConfig.stageSceneQuality || "balanced",
        view: () => S.currentConfig.stageSceneView || "",
        windowMode: () => S.currentConfig.windowMode || "bottom",
        setLighting: snapshot => S.rig?.setSceneLighting?.(snapshot)
      });
    function markVrmActivity(fromWindowScroll = false) {
      S.lastVrmActivityAt = performance.now();
      if (S.vrmIdleMode) {
        S.vrmIdleMode = false;
        if (S.idleTimer) { clearTimeout(S.idleTimer); S.idleTimer = 0; }
        if (!fromWindowScroll) stageWindow?.wake();
      }
    }

    const reducedMotion = window.matchMedia?.("(prefers-reduced-motion: reduce)");
    let scrollList = null, scrollOff = null, scrollTop = 0, scrollAt = 0, motionAt = 0;
    let railVelocity = 0, railAcceleration = 0;

    function resetScrollMotion() {
      scrollAt = motionAt = railVelocity = railAcceleration = 0;
    }

    function settleScrollMotion(now) {
      if (!scrollAt) return;
      const elapsed = Math.max(0, now - Math.max(motionAt, scrollAt + 48));
      if (!elapsed) return;
      railVelocity *= Math.exp(-elapsed / 55);
      railAcceleration *= Math.exp(-elapsed / 70);
      motionAt = now;
      if (Math.abs(railVelocity) < 0.002 && Math.abs(railAcceleration) < 0.002) resetScrollMotion();
    }

    function onRailScroll() {
      if (doc.hidden || (stageLease && !stageLease.isActive())) return;
      if (window.wsReadPhase) {
        window.wsReadPhase(() => {
          if (!scrollList || doc.hidden) return;
          const top = scrollList.scrollTop;
          window.wsWritePhase(() => sampleRailScroll(top), { owner: "companion-stage", key: "scroll-motion-apply" });
        }, { owner: "companion-stage", key: "scroll-motion" });
      }
    }
    function sampleRailScroll(top) {
      if (!scrollList || doc.hidden) return;
      const delta = top - scrollTop;
      scrollTop = top;
      if (!delta || !S.vrmRailVisible || doc.hidden || reducedMotion?.matches) return;
      const now = performance.now();
      settleScrollMotion(now);
      const elapsed = scrollAt ? clamp(now - scrollAt, 8, 70) : 16;
      // Normalize against 2,000 px/s and 12,000 px/s² before smoothing.
      const sample = clamp(delta / elapsed / 2, -1, 1);
      const accel = clamp((sample - railVelocity) / (0.006 * elapsed), -1, 1);
      railVelocity += (sample - railVelocity) * (1 - Math.exp(-elapsed / 45));
      railAcceleration += (accel - railAcceleration) * (1 - Math.exp(-elapsed / 60));
      scrollAt = motionAt = now;
      markVrmActivity();
      schedule();
    }

    let railSyncFrame = null, railBindDirty = false, railWindowDirty = false;
    function flushRailSync() {
      railSyncFrame = null;
      accountFrames();
      if (cancel.signal.aborted) return;
      const started = performance.now();
      if (railBindDirty) {
        railBindDirty = false;
        if (isVrm() && (!stageLease || stageLease.isActive())) bindScrollMotion(rail?.querySelector("#rlist") || null);
        stageWindow?.sync();
      }
      if (railWindowDirty) { railWindowDirty = false; stageWindow?.refresh(); }
      slowPhase("rail.sync", started);
    }
    function scheduleRailSync() {
      if (doc.hidden || cancel.signal.aborted) return;
      // The suspended VRM lease stops avatar work, not scenery placement: a
      // mounted scene still follows a swapped rail. flushRailSync binds scroll
      // motion only under an active lease; onActive replays the rest.
      const vrmActive = !stageLease || stageLease.isActive();
      const scene = vrmActive ? "" : stageScene();
      if (!vrmActive && (!scene || scene === "off")) return;
      if (!railSyncFrame && window.wsWritePhase) railSyncFrame = window.wsWritePhase(flushRailSync, { owner: "companion-stage", key: "rail-sync" });
      else if (!window.wsWritePhase) flushRailSync();
      if (vrmActive) accountFrames();
    }

    function bindScrollMotion(next) {
      if (scrollList === next) return;
      scrollOff?.(); scrollOff = null;
      scrollList?.removeEventListener("scroll", onRailScroll);
      scrollList = next;
      scrollTop = 0;
      resetScrollMotion();
      if (next && window.wsReadPhase) window.wsReadPhase(() => {
        if (scrollList === next && !doc.hidden) scrollTop = next.scrollTop;
      }, { owner: "companion-stage", key: "scroll-motion" });
      if (next && stageLease) scrollOff = stageLease.addListener(next, "scroll", onRailScroll, { passive: true });
      else next?.addEventListener("scroll", onRailScroll, { passive: true });
    }

    reducedMotion?.addEventListener?.("change", resetScrollMotion, options);
    function onStageVisibilityChange() {
      resetScrollMotion();
      // A hidden document runs no frame and schedule() returns on the
      // inactive lease, so the transition itself must notify the state
      // machine (hosts pause, live-memory mirror pauses with records kept
      // in page RAM; on return the visibility retry runs). The lease sync
      // suspends/resumes stage work; both calls are idempotent while the
      // visible state is unchanged.
      C.stateMachine?.syncVisibility(S);
      stageLease?.sync?.();
    }
    doc.addEventListener("visibilitychange", onStageVisibilityChange, options);

    // The focus report carries the session this stage shows and the pack it
    // renders; when no VRM pack is active, empty pack is reported.
    function reportFocus() { C.focus?.show(S.activeRid, S.model?.id || ""); }
    function notice(key) { window.WsToast?.show(wsT("js.companion." + key), { kind: "notice" }); }
    function isModalDimActive() { return !!(S.root?.hasAttribute?.("data-fdim")); }

    const signals = C.stageSignals.create(S, {
      isVrm,
      isModalDimActive,
      markVrmActivity,
      reportFocus,
      requestPack,
      schedule,
      abortVrmBreakout(reason) { return layoutCtrl.abortVrmBreakout(reason); },
      invalidated() { layoutCtrl.invalidated(); },
      syncUnreadPop() { layoutCtrl?.syncUnreadPop(); }
    });
    S.quipCtrl = C.quip?.create?.(dom.node, doc, signals.clearDialogue) || null;
    layoutCtrl = C.stageLayout.create(S, {
      isVrm,
      isModalDimActive,
      markVrmActivity,
      schedule,
      openSettings,
      signals
    });

    stageLease = window.wsActivityLease?.register({
      owner: "companion-stage", surface: "vrm", releaseCondition: "hidden, undocked, opted out, context lost or disposed",
      deferSync: true,
      isActive: () => !doc.hidden && !cancel.signal.aborted && isVrm() && !S.characterHidden && S.vrmRailVisible && !S.rig?.isContextLost?.(),
      onSuspend() {
        if (S.frame) cancelAnimationFrame(S.frame);
        if (S.idleTimer) clearTimeout(S.idleTimer);
        S.frame = S.idleTimer = 0;
        railSyncFrame?.cancel?.(); railSyncFrame = null;
        bindScrollMotion(null);
        signals.setActive(false);
        S.quipCtrl?.setActive(false);
        S.alertCtrl?.setActive(false);
        layoutCtrl.setActive(false);
        S.last = 0; S.lastVrmRenderAt = -Infinity;
        S.rig?.pause?.();
        S.cancelRecoveryLeave?.();
        stageLease.setResources({ raf: 0, timers: 0 });
        S.rafErrorStreak = 0;
        S.rafErrorLogged = false;
        // Suspension runs no frame (and schedule() returns on the inactive
        // lease), so notify the state machine here: hosts and the
        // live-memory mirror pause from the stagePaused() snapshot of S,
        // with activity/memory state preserved for the resume below.
        C.stateMachine?.syncVisibility(S);
      },
      onActive({ suspendedMs }) {
        // Speech uses simulation dt; its visible bubble deadline must pause too.
        if (S.quipUntil) S.quipUntil += suspendedMs;
        S.last = 0; S.lastVrmRenderAt = -Infinity;
        bindScrollMotion(rail?.querySelector("#rlist") || null);
        signals.setActive(true);
        S.quipCtrl?.setActive(true);
        S.alertCtrl?.setActive(true);
        layoutCtrl.setActive(true);
        S.rig?.resume?.();
        // Resume notification precedes the first frame (visibility retry
        // and live-memory unpause); schedule() repeats it idempotently.
        C.stateMachine?.syncVisibility(S);
        if (railBindDirty || railWindowDirty) scheduleRailSync();
        schedule();
      }
    });
    S.stageLease = stageLease;
    S.syncActivity = () => stageLease?.sync();
    S.syncWindow = () => stageWindow?.sync();
    S.accountFrames = accountFrames;
    function accountFrames() {
      stageLease?.setResources({ raf: (S.frame ? 1 : 0) + (S.layoutScheduled ? 1 : 0) + (railSyncFrame ? 1 : 0), timers: (S.idleTimer ? 1 : 0) + (recoveryLeaveTimer ? 1 : 0) + S.knockTimers.size });
    }

    function clearStage() {
      signals.clearDialogue();
      layoutCtrl.abortVrmBreakout("pack-cleared");
      if (S.rig && typeof S.rig.dispose === "function") S.rig.dispose();
      S.rig = null;
      S.model = null;
      bindScrollMotion(null);
      stageWindow?.sync();
      S.view = null;
      S.beat = null;
      S.viewBeat = null;
      S.viewPlaying = null;
      S.fx = null;
      S.lastCount = null;
      S.vrmRailVisible = false;
      S.vrmIdleMode = false;
      S.vrmBreakoutActive = false;
      S.vrmPointer = null;
      S.lastVrmPointer = null;
      S.lastVrmW = 0;
      S.lastVrmH = 0;
      S.lastVrmDpr = 0;
      S.lastVrmVw = 0;
      S.lastVrmVh = 0;
      S.lastVrmAnchorLeft = NaN;
      S.lastVrmAnchorTop = NaN;
      layoutCtrl.clearRailDock();
      layoutCtrl.setHitArea("");
      layoutCtrl.setBodyHit(false);
      S.node.dataset.pack = "";
      S.node.dataset.rev = "";
      S.node.dataset.renderer = "none";
      S.node.dataset.dock = "hidden";
      S.node.dataset.avoiding = "0";
      S.node.removeAttribute("data-render-mode");
      S.stageOverlay.hidden = true;
      S.vrmContainer.hidden = true;
      S.hit.hidden = true;
      S.dock.hidden = true;
      S.grip.hidden = true;
      S.crown.hidden = true;
      recoveryLastLock = "";
      hideRecoveryImmediate();
      layoutCtrl.syncLaptopHit();
      controls.close();
      if (S.decoration) S.decoration.hidden = true;
      S.alertCtrl?.hide?.();
      if (S.frame) { cancelAnimationFrame(S.frame); S.frame = 0; }
      if (S.idleTimer) { clearTimeout(S.idleTimer); S.idleTimer = 0; }
      S.last = 0;
      S.lastVrmRenderAt = -Infinity;
      S.home = { x: 0, y: 0, vrm: false, rail: false, hidden: true, avoiding: false };
      // clearRailDock's refresh ran while the dock still read rail-slot; with
      // the body gone the entry takes the slot (or floats) now.
      S.entry?.refresh?.();
      reportFocus();
      S.syncActivity?.();
    }

    const loader = C.packLoader(pack => {
      if (!pack || pack.renderer !== "vrm") {
        clearStage();
        return;
      }
      const makeAdapter = C.makeVrmAdapter || C.makeVrmRig;
      if (typeof makeAdapter !== "function") {
        clearStage();
        return;
      }
      const next = makeAdapter(pack, {
        onReady: () => {
          if (S.characterHidden || !S.vrmRailVisible) { next.pause?.(); return; }
          layoutCtrl.syncLaptopHit(next.getLaptopBounds?.());
          markVrmActivity();
          layoutCtrl.invalidated();
        },
        onLaptopBoundsChange: bounds => {
          if (S.rig === next) layoutCtrl.syncLaptopHit(bounds);
        },
        onRenderModeChange: mode => {
          if (S.rig === next) {
            S.node.dataset.renderMode = mode || "docked";
            layoutCtrl.measureCharacter();
            layoutCtrl.syncLaptopHit();
            layoutCtrl.syncRecoveryPlacement();
          }
        },
        onContextLost: () => {
          cancelAnimationFrame(S.frame);
          if (S.idleTimer) { clearTimeout(S.idleTimer); S.idleTimer = 0; }
          S.frame = 0;
          S.last = 0;
          S.lastVrmRenderAt = -Infinity;
          S.syncActivity?.();
        },
        onContextRestored: () => {
          if (S.characterHidden || !S.vrmRailVisible) { next.pause?.(); return; }
          markVrmActivity();
          layoutCtrl.invalidated();
        },
        onSpeechStart: () => {
          if (S.rig === next && S.vrmRailVisible && !S.doc.hidden) {
            markVrmActivity();
            schedule();
          }
        },
        onSpeechStop: () => {
          if (S.rig === next && S.vrmRailVisible && !S.doc.hidden) {
            schedule();
          }
        }
      });
      next.view("stand", null, "idle", []);
      const prevRig = S.rig;
      if (prevRig && prevRig !== next && typeof prevRig.dispose === "function") prevRig.dispose();
      S.model = pack;
      S.rig = next;
      resetScrollMotion();
      signals.replayPhoneToRig();
      S.runner = C.scenarioRunner(pack.manifest.scenarios);
      C.stateMachine?.attach(S, pack);
      S.timing = C.timing(pack.manifest);
      if (S.now - S.switchedAt < 900) S.runner.fire("route.switch", S.switchedAt, S.guards);
      S.viewBeat = null;
      S.dirty = true;
      S.node.dataset.pack = pack.id;
      S.node.dataset.rev = pack.rev;
      S.node.dataset.renderer = "vrm";
      S.vrmContainer.hidden = false;
      S.vrmRailVisible = false;
      S.lastVrmW = 0;
      S.lastVrmH = 0;
      S.lastVrmDpr = 0;
      S.lastVrmVw = 0;
      S.lastVrmVh = 0;
      S.lastVrmAnchorLeft = NaN;
      S.lastVrmAnchorTop = NaN;
      S.syncActivity?.();
      layoutCtrl.clearRailDock();
      layoutCtrl.layout();
      const sr = S.home.rail ? { left: S.home.x - S.size / 2, top: S.home.y - S.vrmHeight, width: S.size, height: S.vrmHeight } : null;
      const anchorW = Math.max(160, Math.round(sr && sr.width > 0 ? sr.width : S.size));
      const anchorH = Math.max(140, Math.round(sr && sr.height > 0 ? sr.height : S.vrmHeight));
      const anchorL = sr && Number.isFinite(sr.left) && sr.width > 0 ? sr.left : Math.max(0, S.home.x - anchorW / 2);
      const anchorT = sr && Number.isFinite(sr.top) && sr.height > 0 ? sr.top : Math.max(0, S.home.y - anchorH);
      const nextDpr = Math.min(S.dpr, 2);
      next.mount?.(S.vrmContainer, {
        width: anchorW,
        height: anchorH,
        dpr: nextDpr,
        viewport: { width: Math.max(64, Math.round(S.vw || window.innerWidth || anchorW)), height: Math.max(64, Math.round(S.vh || window.innerHeight || anchorH)), dpr: nextDpr },
        anchorRect: { left: anchorL, top: anchorT, width: anchorW, height: anchorH }
      });
      if (!S.characterHidden && S.vrmRailVisible) {
        markVrmActivity();
        layoutCtrl.setOverlayVisible(true);
      } else {
        next.pause?.();
        layoutCtrl.setOverlayVisible(S.vrmRailVisible);
      }
      reportFocus();
      syncRecovery();
      if (!S.menu.hidden) controls.rebuild();
      schedule();
    }, () => notice("pack_failed"));

    controls = C.quickMenu(S.node, S.character, S.menu, options, {
      getActiveVrmPackId: () => isVrm() ? S.model?.id || "" : "",
      getConfig: () => S.currentConfig,
      async setConfig(key, value) {
        const response = await fetch("/api/config/set", {
          method: "POST", credentials: "same-origin",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ scope: "global", key, value })
        });
        if (!response.ok) throw new Error("settings_failed");
      },
      returnHome: layoutCtrl.returnHome,
      resetSize: layoutCtrl.resetSize,
      mute: () => setCharacterHidden(!S.characterHidden),
      getCharacterHidden: () => S.characterHidden,
      notice,
      openSettings,
      extraTriggers: [S.laptopHit, S.gear],
      onOpen() {
        layoutCtrl.placeMenu();
        if (isVrm() && S.vrmRailVisible) { markVrmActivity(); schedule(); }
      },
      async reloadPack() {
        await loader.reload(cancel.signal);
        if (!cancel.signal.aborted) requestPack(true);
      }
    });

    layoutCtrl.bindLayout(controls);
    S.entry?.refresh();
    // No VRM load will lay the stage out: do it once the rail is measurable.
    if (sceneryOnly) layoutCtrl.invalidated();

    function apply(next) {
      if (!sceneryOnly && C.levelOf(next) !== C.levelOf(S.currentConfig)) setCharacterHidden(false);
      S.currentConfig = next;
      if (sceneryOnly || S.characterHidden) markVrmActivity();
      if (S.menu && !S.menu.hidden) controls.rebuild();
      // The scene decides whether the rail slot docks at all, then what it shows.
      if (sceneryOnly) layoutCtrl.invalidated();
      stageWindow?.sync();
      requestPack();
    }

    function requestPack(force) {
      if (sceneryOnly) return;
      loader.load(S.currentConfig.pack || "", S.state, force);
    }

    function packsChanged() { requestPack(true); }

    let compositeBase, compositePatch, compositeBeat, frameSlot = -Infinity;

    // RAF exception guard: a throwing frame (layout, beat composition,
    // character placement, or the trailing schedule() itself) must not kill
    // the loop silently. Log once per consecutive streak to the captured
    // console (console.warn feeds the frontend log ring) and retry through
    // the existing S.idleTimer -> schedule() path after 0/50/250ms, capped
    // at 1000ms; the first clean frame resets streak and latch. Reusing
    // schedule() keeps frame acquisition in its one designated site, and
    // the retry timer call is guarded so a throwing schedule() re-enters
    // here with the next backoff instead of escaping the timer callback.
    function noteAnimateError(err) {
      if (cancel.signal.aborted) return;
      const delays = [0, 50, 250, 1000];
      const streak = S.rafErrorStreak || 0;
      const delay = delays[Math.min(streak, delays.length - 1)];
      S.rafErrorStreak = streak + 1;
      if (!S.rafErrorLogged) {
        S.rafErrorLogged = true;
        try {
          if (typeof console !== "undefined") (console.warn || console.debug)?.call(console, "[companion stage] animate frame failed; retrying with backoff:", err);
        } catch (_) { /* the capture ring must not break the retry path */ }
      }
      try {
        // schedule() may already have booked a frame/timer before throwing
        // (e.g. while accounting frames); that booking keeps the loop alive.
        if (S.frame || S.idleTimer) return;
        S.idleTimer = setTimeout(function () {
          S.idleTimer = 0;
          try {
            schedule();
          } catch (retryErr) {
            noteAnimateError(retryErr);
          }
        }, delay);
        accountFrames();
      } catch (_) { /* contained: the next wake path calls schedule() afresh */ }
    }

    function animate(stamp) {
      try {
        animateFrame(stamp);
      } catch (err) {
        noteAnimateError(err);
        return;
      }
      S.rafErrorStreak = 0;
      S.rafErrorLogged = false;
    }

    function animateFrame(stamp) {
      S.frame = 0;
      accountFrames();
      if (S.doc.hidden || cancel.signal.aborted || S.rig?.isContextLost?.()) {
        S.syncActivity?.();
        return;
      }
      if (!isVrm()) return;
      let phaseAt = performance.now();
      // applyLayout() unconditionally clears S.dirty on every layout pass, so animate() resumes drawing next tick.
      if (S.dirty) { layoutCtrl.layout(); schedule(); return; }
      phaseAt = slowPhase("animate.layout", phaseAt);
      if (S.characterHidden || !S.vrmRailVisible) {
        S.syncActivity?.();
        return;
      }
      if (S.quipUntil && stamp >= S.quipUntil) signals.clearDialogue();
      const breakoutActive = !!S.rig?.getBreakoutState?.().active;
      const clipOneShot = !!S.rig?.isClipOneShotActive?.();
      const speaking = !!S.rig?.isSpeaking?.();
      const urgent = S.posture.activity === "permission" || S.posture.activity === "error" || S.now < S.alertUntil;
      const typingActive = !!(C.stateMachine?.inputState?.(S) || S.state.input)?.typing?.active;
      const activeNow = typingActive || clipOneShot || !!S.rig?.isClipLoopActive?.() || speaking || !!S.rig?.getCoLeadState?.()?.pendingLaptopSwap ||
        S.knockFxLayer.children.length > 0;
      if (activeNow) markVrmActivity();
      else if (S.wasVrmSpeaking && !speaking) markVrmActivity();
      S.wasVrmSpeaking = speaking;
      const idleElapsed = performance.now() - S.lastVrmActivityAt;
      S.vrmIdleMode = !activeNow && idleElapsed >= VRM_IDLE_AFTER_MS;
      S.vrmBreakoutActive = breakoutActive;
      const targetFps = breakoutActive ? VRM_BREAKOUT_FPS : (S.vrmIdleMode ? VRM_IDLE_FPS : VRM_ACTIVE_FPS);
      S.vrmTargetFps = targetFps;
      const minInterval = 1000 / targetFps;
      const jitterSlack = targetFps >= 60 ? 2 : (targetFps >= 30 ? 5.5 : 4);
      if (S.lastVrmRenderAt > -Infinity && stamp - S.lastVrmRenderAt < minInterval - jitterSlack) {
        slowPhase("animate.state", phaseAt);
        schedule();
        return;
      }
      frameSlot = Number.isFinite(frameSlot) && S.lastVrmRenderAt > -Infinity
        ? frameSlot + Math.max(1, Math.floor((stamp - frameSlot + 0.01) / minInterval)) * minInterval : stamp;
      S.lastVrmRenderAt = stamp;
      const dt = S.last ? clamp(stamp - S.last, 0, S.vrmIdleMode ? 200 : 50) : 16;
      S.now += dt;
      S.last = stamp;
      if (S.posture.activity !== "idle" || S.userAway) S.nextIdle = S.now + 45000;
      else if (S.now >= S.nextIdle) { signals.fire("idle.long"); S.nextIdle = S.now + 45000; }
      const playing = S.runner.tick(S.now, false);
      const basePlaying = playing?.partial ? null : playing;
      let next = basePlaying?.beat || S.timing.passive.idle;
      if (playing?.partial) {
        if (compositeBase !== next || compositePatch !== playing.beat) {
          compositeBase = next;
          compositePatch = playing.beat;
          compositeBeat = { ...next, ...playing.beat };
        }
        next = compositeBeat;
      }
      next = C.stateMachine?.composeBeat(S, next, playing) || next;
      if (S.viewBeat !== next || S.viewPlaying !== playing) signals.setBeat(next, playing);
      S.position.x = S.home.x;
      S.position.y = S.home.y;
      const age = (S.now - S.viewStart) / 1000;
      const progress = basePlaying?.beat.ms ? clamp((S.now - basePlaying.start) / basePlaying.beat.ms, 0, 1) : basePlaying ? 0 : age % 2.3 / 2.3;
      layoutCtrl.measureCharacter();
      signals.look(age, dt, basePlaying);
      if (Math.abs(S.gaze.x - S.lastVrmGazeX) > 0.015 || Math.abs(S.gaze.y - S.lastVrmGazeY) > 0.015) {
        S.lastVrmGazeX = S.gaze.x;
        S.lastVrmGazeY = S.gaze.y;
        markVrmActivity();
      }
      if (S.vrmIdleMode || reducedMotion?.matches) resetScrollMotion();
      else settleScrollMotion(performance.now());
      const vrmExtra = {
        railVelocity,
        railAcceleration,
        progress,
        age,
        beat: next,
        playing,
        position: { x: S.position.x, y: S.position.y },
        marks: S.marks,
        viewport: { width: S.vw, height: S.vh },
        modalDim: isModalDimActive(),
        sessionInactive: !!S.sessionInactive,
        urgent,
        speaking: speaking && !S.quipUntil
      };
      phaseAt = slowPhase("animate.state", phaseAt);
      layoutCtrl.placeCharacter(age, vrmExtra);
      phaseAt = slowPhase("animate.character", phaseAt);
      const fxOverride = playing?.partial && playing.beat.fx !== undefined;
      const fxProgress = fxOverride ? clamp((S.now - playing.start) / (playing.until - playing.start), 0, 1) : progress;
      signals.effects(fxOverride ? playing : basePlaying, fxProgress, age);
      slowPhase("animate.effects", phaseAt);
      schedule();
    }

    function schedule() {
      if (stageLease) {
        stageLease.sync();
        accountFrames();
      }
      // Notification precedes the inactive-lease return: syncVisibility is
      // the only path that pauses the hosts/live-memory mirror while
      // suspended and, on return to visible, fires the static-lock retry.
      C.stateMachine?.syncVisibility(S);
      if (stageLease && !stageLease.isActive()) return;
      if (S.lastVrmRenderAt === -Infinity && S.idleTimer) { clearTimeout(S.idleTimer); S.idleTimer = 0; }
      if (S.characterHidden || S.frame || S.idleTimer || !isVrm() || S.doc.hidden || cancel.signal.aborted || S.rig?.isContextLost?.() || !S.vrmRailVisible) return;
      const fps = S.vrmBreakoutActive ? VRM_BREAKOUT_FPS : (S.vrmIdleMode ? VRM_IDLE_FPS : VRM_ACTIVE_FPS);
      const remaining = 1000 / fps - (performance.now() - (S.lastVrmRenderAt > -Infinity ? frameSlot : -Infinity));
      if (fps >= 60 || remaining <= 0) { S.frame = requestAnimationFrame(animate); if (stageLease) accountFrames(); return; }
      S.idleTimer = setTimeout(function() {
        S.idleTimer = 0;
        if (!S.characterHidden && !S.frame && isVrm() && !S.doc.hidden && !cancel.signal.aborted &&
            !S.rig?.isContextLost?.() && S.vrmRailVisible) S.frame = requestAnimationFrame(animate);
        if (stageLease) accountFrames();
      }, remaining);
      if (stageLease) accountFrames();
    }

    const stopAway = C.focus?.subscribe?.(away => {
      S.userAway = !!away;
      if (!away) { S.lastBusy = S.now; S.nextIdle = S.now + 45000; }
      if ((sceneryOnly || (isVrm() && S.vrmRailVisible)) && !S.doc.hidden) { markVrmActivity(); schedule(); }
    }) || null;
    mountedRailObserver = signals.observeRail;
    if (rail) signals.observeRail(rail, S.activeRid, true);
    let packChannel = null;
    if (typeof BroadcastChannel === "function") {
      try {
        packChannel = new BroadcastChannel("ws-companion-packs");
        packChannel.addEventListener("message", ev => {
          if (ev?.data?.type === "companion-packs-changed") packsChanged();
        });
      } catch (_) { packChannel = null; }
    }
    requestPack();
    const api = {
      apply,
      showCharacter() { setCharacterHidden(false); },
      railSwapped() {
        railBindDirty = true;
        // Scenery-only layout is not avatar work: re-open the replaced slot
        // and re-target the rail observers; its flush re-homes the bay too.
        if (sceneryOnly) layoutCtrl.railSwapped();
        scheduleRailSync();
      },
      railRowsChanged() { railWindowDirty = true; scheduleRailSync(); },
      railScrollRestored(list) {
        if (scrollList === list && stageLease?.isActive()) window.wsReadPhase(() => {
          if (scrollList === list) scrollTop = list.scrollTop;
        }, { owner: "companion-stage", key: "scroll-motion" });
      },
      reset: signals.reset,
      context: signals.context,
      receiveSignal: signals.receiveSignal,
      trackFrame: layoutCtrl.trackFrame,
      command: signals.command,
      phoneState: signals.phoneState,
      brainUnread: signals.brainUnread,
      setMood: signals.setMood,
      closeMenu: controls.close,
      packsChanged,
      resetSize: layoutCtrl.resetSize,
      resetBay: layoutCtrl.resetBay,
      returnHome: layoutCtrl.returnHome,
      triggerBreakout(mode, spec) {
        if (!isVrm() || !S.vrmRailVisible || S.doc.hidden || isModalDimActive()) return "docked";
        const res = S.rig?.triggerBreakout?.(mode, spec) ?? "docked";
        S.node.dataset.renderMode = res;
        layoutCtrl.measureCharacter();
        layoutCtrl.syncLaptopHit();
        layoutCtrl.syncRecoveryPlacement();
        markVrmActivity();
        S.lastVrmRenderAt = -Infinity;
        schedule();
        return res;
      },
      abortBreakout(reason) { return layoutCtrl.abortVrmBreakout(reason); },
      setVrmRenderMode(mode) {
        const res = S.rig?.setRenderMode?.(mode) ?? "docked";
        S.node.dataset.renderMode = res;
        layoutCtrl.measureCharacter();
        layoutCtrl.syncLaptopHit();
        layoutCtrl.syncRecoveryPlacement();
        if (isVrm() && S.vrmRailVisible && !S.doc.hidden) {
          markVrmActivity();
          S.lastVrmRenderAt = -Infinity;
          schedule();
        }
        return res;
      },
      phoneWake: signals.phoneWake,
      wake() {
        if ((sceneryOnly || (isVrm() && S.vrmRailVisible)) && !S.doc.hidden) {
          markVrmActivity();
          schedule();
        }
      },
      debugState() {
        const slotEl = S.rail?.querySelector("#rail-companion-slot");
        const slotRect = slotEl && !slotEl.hidden ? slotEl.getBoundingClientRect() : null;
        // Stage diagnostics (6550)/(6558): primitive fields only, computed
        // on this demand read (never on the RAF hot path). The render age
        // uses the same performance clock as the RAF stamp that set
        // lastVrmRenderAt; the -Infinity sentinel and any non-finite or
        // negative age serialize as null. No raw mixer state is exposed
        // here beyond the pre-existing vrm debugState below.
        const renderedAt = Number.isFinite(S.lastVrmRenderAt) ? S.lastVrmRenderAt : null;
        const renderAge = renderedAt === null ? null : performance.now() - renderedAt;
        let leaseActive = false;
        try { leaseActive = !!stageLease?.isActive?.(); } catch (_) { leaseActive = false; }
        return {
          renderer: S.rig?.renderer || "none",
          pack: S.model?.id || "",
          dock: S.node.dataset.dock || "",
          entry: S.entry?.place?.() || "",
          hidden: S.hit.hidden,
          vrmRailVisible: S.vrmRailVisible,
          characterHidden: S.characterHidden,
          size: S.size,
          vrmHeight: S.vrmHeight,
          home: { ...S.home },
          position: { ...S.position },
          railSlotRect: slotRect ? { left: slotRect.left, top: slotRect.top, right: slotRect.right, bottom: slotRect.bottom, width: slotRect.width, height: slotRect.height } : null,
          avoiding: false,
          companionHover: S.companionHover,
          bodyHit: S.node.dataset.bodyHit === "1",
          vrmIdleMode: S.vrmIdleMode,
          vrmBreakoutActive: S.vrmBreakoutActive,
          vrmTargetFps: S.vrmTargetFps,
          hitBox: { x: S.bodyBox.x, y: S.bodyBox.y, width: S.bodyBox.width, height: S.bodyBox.height },
          laptopHitBox: S.lastLaptopHitBox ? { ...S.lastLaptopHitBox } : null,
          unreadClient: S.latestPhoneSnap?.unreadClient || 0,
          unread: S.unreadCount,
          unreadPopBox: S.lastUnreadPopStyle.hidden ? null : { left: S.lastUnreadPopStyle.left, top: S.lastUnreadPopStyle.top, side: S.lastUnreadPopStyle.side },
          messengerOpen: !!window.WsCompanionMessenger?.isOpen?.(),
          stage: {
            frameActive: !!S.frame,
            idleTimerActive: !!S.idleTimer,
            lastVrmRenderAt: renderedAt,
            lastVrmRenderAgeMs: renderAge !== null && Number.isFinite(renderAge) && renderAge >= 0 ? renderAge : null,
            leaseActive,
            hasMixerState: S.mixerState != null,
            mixerSeq: Number.isSafeInteger(S.mixerSeq) && S.mixerSeq >= 0 ? S.mixerSeq : 0,
            hasBaseClip: S.mixerState?.base != null
          },
          vrm: S.rig?.debugState?.() || null,
          projectedBounds: isVrm() ? (S.rig?.getCharacterBounds?.() || null) : null,
          headAnchor: isVrm() ? (S.rig?.getHeadAnchor?.() || null) : null
        };
      },
      dispose() {
        if (mountedRailObserver === signals.observeRail) mountedRailObserver = null;
        if (mountedStage === api) mountedStage = null;
        stopAway?.();
        stageLease?.dispose();
        railSyncFrame?.cancel?.(); railSyncFrame = null;
        bindScrollMotion(null);
        stageWindow?.dispose();
        for (const tid of S.knockTimers) clearTimeout(tid);
        S.knockTimers.clear();
        hideRecoveryImmediate();
        // The messenger host owns the popup beside a scenery-only stage.
        if (!sceneryOnly) {
          window.WsCompanionMessenger?.dispose?.();
          C.messengerPresence?.set?.(false);
        }
        try { packChannel?.close?.(); } catch (_) { /* ignore */ }
        packChannel = null;
        cancel.abort();
        S.frameInput?.abort();
        cancelAnimationFrame(S.frame);
        if (S.idleTimer) { clearTimeout(S.idleTimer); S.idleTimer = 0; }
        signals.clearDialogue();
        if (typeof S.rig?.dispose === "function") S.rig.dispose();
        S.rig = null;
        S.entry?.dispose();
        layoutCtrl.dispose();
        loader.dispose();
        S.quipCtrl?.dispose?.();
        S.alertCtrl?.dispose?.();
        S.node.remove();
        C.focus?.show("", "");
      }
    };
    // The rail stream's opening companion-brain-unread may predate this mount.
    if (window.wsCompanionBrainUnread) signals.brainUnread(window.wsCompanionBrainUnread);
    mountedStage = api;
    return api;
  }

  const vrmSetRenderMode = C.setVrmRenderMode;
  const vrmSetMood = C.setCompanionMood;
  const vrmTriggerBreakout = C.triggerVrmBreakout;
  const vrmAbortBreakout = C.abortVrmBreakout;
  Object.assign(C, {
    mount,
    railSignals: C.railSignals,
    signalPairs: C.signalPairs,
    resizeControl: C.resizeControl,
    phoneSnapNewer: C.phoneSnapNewer,
    debugStage() { return mountedStage?.debugState?.() || null; },
    setVrmRenderMode(mode) { return mountedStage ? mountedStage.setVrmRenderMode(mode) : (vrmSetRenderMode?.(mode) ?? "docked"); },
    setCompanionMood(mood) { return mountedStage ? mountedStage.setMood(mood) : (vrmSetMood?.(mood) ?? null); },
    triggerVrmBreakout(mode, spec) { return mountedStage ? mountedStage.triggerBreakout(mode, spec) : (vrmTriggerBreakout?.(mode, spec) ?? "docked"); },
    abortVrmBreakout(reason) { return mountedStage ? mountedStage.abortBreakout(reason) : (vrmAbortBreakout?.(reason) ?? false); },
    wakeStage() { mountedStage?.wake?.(); },
    railSwapped() { mountedStage?.railSwapped(); C.messengerHost?.railSwapped(); },
    railRowsChanged() { mountedStage?.railRowsChanged(); },
    railScrollRestored(list) { mountedStage?.railScrollRestored(list); },
    phoneWake() { mountedStage?.phoneWake?.(); },
    phoneState(snap) { mountedStage?.phoneState?.(snap); },
    toggleMessenger() { return window.WsCompanionMessenger?.toggle?.() ?? false; },
    openMessenger() { return window.WsCompanionMessenger?.open?.() ?? false; },
    closeMessenger() { return window.WsCompanionMessenger?.close?.() ?? false; },
    hasRailObserver() { return !!mountedRailObserver; },
    observeRail(fragment, activeRid, baseline) { mountedRailObserver?.(fragment, activeRid, baseline); }
  });
})(window.WsCompanion);
