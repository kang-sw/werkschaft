  function alive(att, run) { return current === att && att.run === run; }

  // Recovery clocks use performance.now (fakeable in tests) with Date.now as
  // a fallback; the rolling history is independent of the backoff index:
  // the 30s healthy reset clears the index, never the window.
  function nowMs() {
    try {
      const n = performance.now();
      if (Number.isFinite(n)) return n;
    } catch (_) { /* fall through to Date.now */ }
    const d = Date.now();
    return Number.isFinite(d) ? d : 0;
  }
  // Append one history entry to the attachment-local ring. The ring lives
  // on the attachment (not the run), so manual stop/start and reset on the
  // same attachment keep it; a fresh attachment starts a fresh ring. Every
  // field is validated against the closed code sets above, so no caller
  // can smuggle freeform text into a snapshot. Runs only on recovery
  // transitions, never on a hot path.
  function recordHistory(att, kind, target, reason, recoverable, action, hostReason) {
    if (!att) return;
    if (!Array.isArray(att.history)) att.history = [];
    const at = nowMs();
    const count = Number(att.recoveryCount);
    const entry = {
      atMs: Number.isFinite(at) ? at : null,
      kind: HISTORY_KINDS.has(kind) ? kind : "fault",
      target: HISTORY_TARGETS.has(target) ? target : "none",
      reason: HISTORY_REASONS.has(reason) ? reason : "unknown",
      recoverable: recoverable === true,
      recoveryCount: Number.isFinite(count) && count > 0 ? Math.floor(count) : 0,
      action: HISTORY_ACTIONS.has(action) ? action : "fallback"
    };
    if (HOST_HISTORY_REASONS.has(hostReason)) entry.hostReason = hostReason;
    att.history.push(entry);
    if (att.history.length > RECOVERY_HISTORY_MAX) {
      att.history.splice(0, att.history.length - RECOVERY_HISTORY_MAX);
    }
  }
  // The conductor target whose startup budget a cold (static/loading/
  // host-less) snapshot should report: the fallback host is created with
  // the default slot's budget, a default-mode primary likewise.
  function conductorTargetOf(att) {
    const run = att?.run;
    if (run?.fallback && att.authority === run.fallback.host) return "default";
    if (run?.defaultMode) return "default";
    if (att?.authority === "static" && run?.fallback) return "default";
    return "primary";
  }
  function cleanCount(value) {
    return Number.isSafeInteger(value) && value >= 0 ? value : 0;
  }
  // A detached, primitive-only copy of a host conductor snapshot with
  // exactly the (6550) fields; anything else the host returned is dropped.
  function cleanConductorSnapshot(raw, att) {
    if (!raw || typeof raw !== "object") return null;
    const budget = Number(raw.startupBudgetMs);
    return {
      generationId: cleanCount(raw.generationId),
      strikes: cleanCount(raw.strikes),
      paused: raw.paused === true,
      inflight: raw.inflight === true,
      pendingUpdatesCount: cleanCount(raw.pendingUpdatesCount),
      pendingAck: raw.pendingAck === true,
      lastAckAgeMs: Number.isFinite(raw.lastAckAgeMs) && raw.lastAckAgeMs >= 0 ? raw.lastAckAgeMs : null,
      startupBudgetMs: Number.isFinite(budget) && budget > 0 ? Math.floor(budget) : startupBudgetFor(att || {}, conductorTargetOf(att))
    };
  }
  function coldConductorSnapshot(att) {
    return {
      generationId: 0,
      strikes: 0,
      paused: att ? stagePaused(att.S) : false,
      inflight: false,
      pendingUpdatesCount: 0,
      pendingAck: false,
      lastAckAgeMs: null,
      startupBudgetMs: att ? startupBudgetFor(att, conductorTargetOf(att)) : STARTUP_BASE_MS
    };
  }
  // recoverySnapshot(): { conductor, history } for frontend dumps (6550).
  // The conductor comes from the current authority host's
  // conductorSnapshot() when the authority is a live host; static,
  // loading, host-less, and throwing/absent cases fall back to a cold
  // snapshot for the current target. History entries are fresh copies.
  function recoverySnapshot() {
    const att = current;
    const history = att && Array.isArray(att.history) ? att.history.map(entry => {
      const copy = {
        atMs: entry.atMs, kind: entry.kind, target: entry.target, reason: entry.reason,
        recoverable: entry.recoverable, recoveryCount: entry.recoveryCount, action: entry.action
      };
      if (HOST_HISTORY_REASONS.has(entry.hostReason)) copy.hostReason = entry.hostReason;
      return copy;
    }) : [];
    let conductor = null;
    const authority = att?.authority;
    if (authority && typeof authority === "object") {
      try { conductor = cleanConductorSnapshot(authority.conductorSnapshot?.(), att); } catch (_) { conductor = null; }
    }
    return { conductor: conductor || coldConductorSnapshot(att), history };
  }
  function pruneRecoveryWindow(att, now) {
    if (!Array.isArray(att.recoveryTimes)) att.recoveryTimes = [];
    att.recoveryTimes = att.recoveryTimes.filter(t => now - t < RECOVERY_WINDOW_MS);
  }
  function autoAttemptAllowed(att, now = nowMs()) {
    pruneRecoveryWindow(att, now);
    return att.recoveryTimes.length < RECOVERY_WINDOW_MAX;
  }
  function recordAutoAttempt(att, now = nowMs()) {
    pruneRecoveryWindow(att, now);
    if (att.recoveryTimes.length >= RECOVERY_WINDOW_MAX) return false;
    att.recoveryTimes.push(now);
    att.lastAutoAttemptAt = now;
    return true;
  }
  function startupBudgetFor(att, target) {
    const count = att.startupTimeouts?.[target] || 0;
    return Math.min(STARTUP_MAX_MS, STARTUP_BASE_MS + STARTUP_STEP_MS * count);
  }
  function removeSlotFrame(slot) {
    if (!slot) return;
    try { slot.frame?.remove?.(); } catch (_) { /* a closing frame only loses reuse */ }
    slot.frame = undefined;
  }
  function removeAllSlotFrames(att) {
    if (!att) return;
    removeSlotFrame(att.primarySlot);
    removeSlotFrame(att.defaultSlot);
  }
  // Single-conductor switches (pack <-> default replacement, recovery and
  // script-revision restarts) run through createPrimary after the previous
  // host was disposed, so its responsive bridge sits idle in its slot.
  // Adopt that frame plus the monotonic generation floor into the target
  // slot instead of stranding it beside a second iframe; when the target
  // already parks a frame, drop the duplicate source frame. A live host
  // never leaves its frame in its slot (host.start consumes it), so
  // adoption can never share an active frame. The reversible fallback
  // path (fallbackSandbox) does not adopt: its primary stays live.
  function adoptSlotFrame(fromSlot, toSlot) {
    if (!fromSlot || !toSlot || fromSlot === toSlot) return;
    const generation = Math.max(fromSlot.lastGeneration || 0, toSlot.lastGeneration || 0);
    if (fromSlot.frame) {
      if (toSlot.frame && toSlot.frame !== fromSlot.frame) removeSlotFrame(fromSlot);
      else if (toSlot.frame !== fromSlot.frame) {
        toSlot.frame = fromSlot.frame;
        fromSlot.frame = undefined;
      } else fromSlot.frame = undefined;
    }
    toSlot.lastGeneration = generation;
    fromSlot.lastGeneration = generation;
  }
  function markTeardown(att) { att.lastTeardownAt = nowMs(); }
  function cancelQuiet(att) {
    att.quietGen = (att.quietGen || 0) + 1;
    if (att.quietTimer !== null && att.quietTimer !== undefined) {
      clearTimeout(att.quietTimer);
      att.quietTimer = null;
    }
    const pending = att.quietPending;
    att.quietPending = null;
    const resolve = pending?.resolve || att.quietResolve;
    att.quietResolve = null;
    if (resolve) resolve(false);
  }
  function armQuiet(att, pending, delayMs) {
    const gen = att.quietGen = (att.quietGen || 0) + 1;
    pending.gen = gen;
    pending.dueAt = nowMs() + delayMs;
    pending.suspended = false;
    const handle = setTimeout(() => {
      // A stale callback must not clear a newer handle or settle the
      // resumed wait: only the current armed handle may do either.
      if (gen !== att.quietGen || att.quietPending !== pending) return;
      if (att.quietTimer === handle) att.quietTimer = null;
      if (stagePaused(att.S)) {
        // Fired while paused (the pause arrived without syncVisibility):
        // freeze at zero remaining instead of starting anything.
        pending.remainingMs = 0;
        pending.suspended = true;
        att.quietGen = (att.quietGen || 0) + 1;
        pending.gen = att.quietGen;
        return;
      }
      att.quietPending = null;
      if (att.quietResolve === pending.resolve) att.quietResolve = null;
      pending.resolve(alive(att, pending.run));
    }, delayMs);
    att.quietTimer = handle;
  }
  function suspendQuiet(att) {
    const pending = att?.quietPending;
    if (!pending || pending.suspended) return;
    pending.remainingMs = Math.max(0, (pending.dueAt || nowMs()) - nowMs());
    pending.suspended = true;
    att.quietGen = (att.quietGen || 0) + 1;
    pending.gen = att.quietGen;
    if (att.quietTimer !== null && att.quietTimer !== undefined) {
      clearTimeout(att.quietTimer);
      att.quietTimer = null;
    }
  }
  function resumeQuiet(att) {
    const pending = att?.quietPending;
    if (!pending || !pending.suspended) return false;
    if (!alive(att, pending.run)) { cancelQuiet(att); return false; }
    // The 300ms inter-generation quiet is measured in active time: a
    // teardown just before the pause still owes its remaining quiet.
    armQuiet(att, pending, pending.remainingMs);
    return true;
  }
  function waitQuiet(att, run) {
    const elapsed = nowMs() - (att.lastTeardownAt ?? -Infinity);
    const wait = Math.max(0, QUIET_MS - elapsed);
    if (wait <= 0 && !stagePaused(att.S) || typeof setTimeout !== "function") return Promise.resolve(alive(att, run));
    return new Promise(resolve => {
      const pending = att.quietPending = { run, resolve, gen: 0, dueAt: 0, remainingMs: wait, suspended: false };
      att.quietResolve = resolve;
      if (stagePaused(att.S)) {
        // Already paused: hold the wait (remaining frozen) until active.
        pending.suspended = true;
        att.quietGen = (att.quietGen || 0) + 1;
        pending.gen = att.quietGen;
        return;
      }
      armQuiet(att, pending, wait);
    });
  }
  function interruptHealthy(att) {
    if (!att) return;
    att.healthyGen = (att.healthyGen || 0) + 1;
    if (att.healthyTimer !== null && att.healthyTimer !== undefined) {
      clearTimeout(att.healthyTimer);
      att.healthyTimer = null;
    }
  }
  // A clean streak counts only while the host is the stage authority;
  // starting one never cancels a pending pack recovery timer (only a
  // healthy primary mixer apply does, in its handler below).
  function noteClean(att, run, hostObj) {
    if (!alive(att, run) || !hostObj || att.authority !== hostObj || !att.updateAuthority) return;
    if (stagePaused(att.S)) { interruptHealthy(att); return; }
    if (att.healthyTimer !== null && att.healthyTimer !== undefined) return;
    if (typeof setTimeout !== "function") return;
    const gen = att.healthyGen = (att.healthyGen || 0) + 1;
    const handle = setTimeout(() => {
      if (att.healthyTimer === handle) att.healthyTimer = null;
      if (gen !== att.healthyGen || !alive(att, run) || att.authority !== hostObj || stagePaused(att.S)) return;
      att.recoveryCount = 0;
      notifyRecovery(att);
    }, HEALTHY_RESET_MS);
    att.healthyTimer = handle;
  }
  function recoveryStateFor(att) {
    if (!att || !att.run) return "";
    if (att.manualRetryActive && att.manualRun === att.run) return "retrying";
    const run = att.run;
    if (att.authority !== "static" || !run.defaultFailed) return "";
    if (run.defaultPermanentFailure) return "permanent";
    if (hasPendingRecovery(att)) return "";
    return "locked";
  }
  function notifyRecovery(att) {
    if (!att || !att.S) return;
    const state = recoveryStateFor(att);
    if (state === att.recoveryStateCache) return;
    att.recoveryStateCache = state;
    try { att.S.syncRecovery?.(); } catch (_) { /* stage observers must not break recovery */ }
  }
  function settleManual(att, run) {
    if (att.manualRetryActive && att.manualRun === run) {
      att.manualRetryActive = false;
      att.manualRun = null;
    }
  }
  function latchPackFailure(att, recoverable, reason) {
    if (!recoverable) {
      att.packFailed = true;
      att.packPermanentFailure = true;
      att.packReason = reason || "";
      clearAutoWake(att);
    } else if (att.recoveryCount >= RECOVERY_DELAYS_MS.length || !autoAttemptAllowed(att)) {
      att.packFailed = true;
      att.packReason = reason || "";
    }
  }
  function hasPendingRecovery(att) {
    return !!att?.recoveryPending || (att?.recoveryTimer !== null && att?.recoveryTimer !== undefined);
  }
  function maybeVisibilityRetry(att) {
    const run = att.run;
    if (!alive(att, run)) return;
    const staticLocked = att.authority === "static" && run.defaultFailed && !run.defaultPermanentFailure;
    const packLatched = att.packFailed === true && att.packPermanentFailure !== true;
    if (!staticLocked && !packLatched) return;
    if (run.defaultPermanentFailure || att.packPermanentFailure === true) return;
    if (hasPendingRecovery(att)) return;
    const now = nowMs();
    pruneRecoveryWindow(att, now);
    if (att.recoveryTimes.length >= RECOVERY_WINDOW_MAX) return;
    if (att.lastAutoAttemptAt !== null && att.lastAutoAttemptAt !== undefined && now - att.lastAutoAttemptAt < VISIBILITY_COOLDOWN_MS) return;
    interruptHealthy(att);
    if (!recordAutoAttempt(att, now)) return;
    // Accepted retry only: the wake is spent with this charge, so it can
    // never charge or restart a second time behind the visibility retry.
    clearAutoWake(att);
    // Eligible return: clear only the transient pack latch (a deterministic
    // latch returned above). Clearing before the restart keeps start()
    // from treating the fresh pack attempt as a forced fallback.
    if (packLatched) { att.packFailed = false; att.packReason = ""; }
    const fallbackRetry = staticLocked && run.fallback && run.host && !run.hostDisposed && !run.defaultMode;
    recordHistory(att, "visibility", fallbackRetry ? "fallback" : "primary", "none", true, "retry");
    if (fallbackRetry) {
      run.defaultFailed = false;
      run.defaultPermanentFailure = false;
      run.failureReason = "";
      run.fallback = null;
      fallbackSandbox(att, run, run.fallbackReason || "", { fault: true, reasonCode: "none", recoverable: true });
    } else {
      stop(att);
      start(att);
    }
    notifyRecovery(att);
  }

  function applyMixer(att, state) {
    // A static fallback yields the stage; only switchAuthority hands it back.
    if (att.authority === "static") return;
    att.S.mixerState = state;
    // Monotone local count of applied mixer updates for stage diagnostics
    // (6550): MixerState itself carries no top-level sequence.
    att.S.mixerSeq = (Number.isSafeInteger(att.S.mixerSeq) && att.S.mixerSeq >= 0 ? att.S.mixerSeq : 0) + 1;
    att.S.rig?.setUpdatePathActive?.(true);
    att.S.rig?.setMixerState?.(state, !att.S.characterHidden && att.S.model?.renderer === "vrm"
      && att.S.vrmRailVisible && !att.S.doc?.hidden && !att.S.root?.hasAttribute?.("data-fdim"));
    wake(att.S);
  }

  function switchAuthority(att, source) {
    if (att.authority === source) return;
    // A clean streak belongs to the outgoing authority only.
    interruptHealthy(att);
    att.authority = source;
    att.S.rig?.clearSpawns?.("sm");
    att.S.rig?.resetBreakoutDedupe?.();
    // Null resets the clip mixer's spawn watermark without discarding clips.
    att.S.rig?.setMixerState?.(null);
    if (source === "static") {
      // Static fallback returns the stage to classic mode: the scenario runner,
      // legacy VRMA and the Clip V2 idle sentinel own the rig again. A null
      // base here would still read as script-owned and freeze the body.
      att.updateAuthority = false;
      att.S.mixerState = null;
      att.S.rig?.setUpdatePathActive?.(false);
      wake(att.S);
      return;
    }
    att.updateAuthority = true;
    applyMixer(att, { base: null, expression: "idle" });
  }

  function reportFallback(att, run, reason) {
    if (!alive(att, run) || run.fallbackReported) return;
    run.fallbackReported = true;
    report(att.S, att.pack.id, "fallback", reason);
  }

  function staticFallback(att, run, reason, recoverable, reasonCode, hostReason) {
    if (!alive(att, run) || run.defaultFailed) return;
    const isFallbackTarget = !!run.fallback;
    recordHistory(att, "fault", isFallbackTarget ? "fallback" : run.defaultMode ? "default" : "primary", reasonCode, recoverable === true, "static", hostReason);
    clearRecoveryTimer(att);
    // A permanent landing never wakes on its own; any wake armed for an
    // earlier transient latch is spent with the manual-only lock.
    if (!recoverable || att.packPermanentFailure === true) clearAutoWake(att);
    run.defaultFailed = true;
    run.defaultPermanentFailure = !recoverable;
    run.failureReason = reason;
    interruptHealthy(att);
    cancelQuiet(att);
    const target = run.fallback || run;
    target.stopTicker?.();
    target.stopTicker = null;
    if (host === target.host) host = null;
    target.host?.dispose();
    target.host = null;
    markTeardown(att);
    switchAuthority(att, "static");
    reportFallback(att, run, reason);
    const retrying = recoverable && scheduleRecovery(att, run, isFallbackTarget && !run.hostDisposed ? "fallback" : "primary");
    // Transient lock with no immediate backoff slot: arm the dedicated
    // wake instead of stranding the pill until a tab cycle or manual retry.
    if (!retrying && recoverable) maybeArmAutoWake(att, run);
    settleManual(att, run);
    warnFault(retrying ? "static fallback, retry " + att.recoveryCount + "/" + RECOVERY_DELAYS_MS.length
      : recoverable ? "static fallback, recovery exhausted" : "static fallback", reason, recoverable);
    notifyRecovery(att);
  }

  function clearRecoveryTimer(att) {
    if (!att) return;
    const pendingKind = att.recoveryPending?.kind;
    const hadPending = !!att.recoveryPending;
    const hadTimer = att.recoveryTimer !== null && att.recoveryTimer !== undefined;
    att.recoveryGen = (att.recoveryGen || 0) + 1;
    att.recoveryPending = null;
    if (!hadPending && !hadTimer) return;
    if (hadTimer) clearTimeout(att.recoveryTimer);
    att.recoveryTimer = null;
    recordHistory(att, "timer", pendingKind, "none", false, "cancel");
  }

  function armRecoveryTimer(att, pending, delayMs) {
    const gen = att.recoveryGen = (att.recoveryGen || 0) + 1;
    pending.gen = gen;
    pending.dueAt = nowMs() + delayMs;
    pending.suspended = false;
    const run = pending.run;
    const kind = pending.kind;
    const handle = setTimeout(() => {
      if (gen !== att.recoveryGen || att.recoveryPending !== pending) return;
      if (att.recoveryTimer === handle) att.recoveryTimer = null;
      if (current !== att || att.run !== run || att.S.cancel?.signal?.aborted) return;
      if (stagePaused(att.S)) {
        // Fired while paused without a syncVisibility pass: keep timer
        // ownership with zero remaining and spend no cap while hidden.
        pending.remainingMs = 0;
        pending.suspended = true;
        att.recoveryGen = (att.recoveryGen || 0) + 1;
        pending.gen = att.recoveryGen;
        notifyRecovery(att);
        return;
      }
      att.recoveryPending = null;
      recordHistory(att, "timer", kind, "none", true, "fire");
      interruptHealthy(att);
      if (!recordAutoAttempt(att)) { maybeArmAutoWake(att, run); notifyRecovery(att); return; }
      if (kind === "fallback" && att.run === run && run.host && !run.hostDisposed && !run.defaultMode) {
        run.defaultFailed = false;
        run.defaultPermanentFailure = false;
        run.failureReason = "";
        run.fallback = null;
        fallbackSandbox(att, run, run.fallbackReason || "", { fault: true, reasonCode: "none", recoverable: true });
        notifyRecovery(att);
        return;
      }
      // A scheduled primary restart must not strand a transient pack
      // latch: start() would read packFailed as a forced fallback and
      // never retry the pack. Deterministic latches are preserved.
      if (att.packPermanentFailure !== true) { att.packFailed = false; att.packReason = ""; }
      stop(att);
      start(att);
      notifyRecovery(att);
    }, delayMs);
    att.recoveryTimer = handle;
  }
  function suspendRecovery(att) {
    const pending = att?.recoveryPending;
    if (!pending || pending.suspended) return;
    pending.remainingMs = Math.max(0, (pending.dueAt || nowMs()) - nowMs());
    pending.suspended = true;
    att.recoveryGen = (att.recoveryGen || 0) + 1;
    pending.gen = att.recoveryGen;
    if (att.recoveryTimer !== null && att.recoveryTimer !== undefined) {
      clearTimeout(att.recoveryTimer);
      att.recoveryTimer = null;
    }
  }
  function resumeRecovery(att) {
    const pending = att?.recoveryPending;
    if (!pending || !pending.suspended) return false;
    if (!alive(att, pending.run) || att.S.cancel?.signal?.aborted) { clearRecoveryTimer(att); return false; }
    // Resume with the frozen remainder: the backoff index was already
    // spent at schedule time, the rolling cap is spent only on fire.
    armRecoveryTimer(att, pending, pending.remainingMs);
    return true;
  }

  function scheduleRecovery(att, run, kind) {
    if (!alive(att, run) || att.S.cancel?.signal?.aborted) return false;
    if (hasPendingRecovery(att)) return false;
    if (att.recoveryCount >= RECOVERY_DELAYS_MS.length) return false;
    if (!autoAttemptAllowed(att)) return false;
    if (typeof setTimeout !== "function") return false;
    const delayMs = RECOVERY_DELAYS_MS[att.recoveryCount++];
    const pending = att.recoveryPending = { run, kind, gen: 0, dueAt: 0, remainingMs: delayMs, suspended: false };
    if (stagePaused(att.S)) {
      pending.suspended = true;
      att.recoveryGen = (att.recoveryGen || 0) + 1;
      pending.gen = att.recoveryGen;
    } else {
      armRecoveryTimer(att, pending, delayMs);
    }
    recordHistory(att, "timer", kind, "none", true, "arm");
    // Ordinary recovery took ownership (e.g. the default faulted while a
    // pack wake was pending): the stale wake must never charge again.
    clearAutoWake(att);
    notifyRecovery(att);
    return true;
  }

