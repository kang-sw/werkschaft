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
