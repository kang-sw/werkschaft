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
      // Hiding recalls a roaming body to the dock at once; speech stays.
      if (doc.hidden) layoutCtrl.abortVrmBreakout("hidden");
      stageLease?.sync?.();
    }
    doc.addEventListener("visibilitychange", onStageVisibilityChange, options);

    // The focus report carries the session this stage shows and the pack it
    // renders; when no VRM pack is active, empty pack is reported.
    function reportFocus() { C.focus?.show(S.activeRid, S.model?.id || ""); }
    const NOTICE_KEYS = {
      pack_failed: "js.companion.pack_failed",
      reload_denied: "js.companion.reload_denied",
      reload_failed: "js.companion.reload_failed",
      settings_failed: "js.companion.settings_failed"
    };
    function notice(key) {
      const resolved = Object.prototype.hasOwnProperty.call(NOTICE_KEYS, key) ? NOTICE_KEYS[key] : key;
      window.WsToast?.show(wsT(resolved), { kind: "notice" });
    }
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

