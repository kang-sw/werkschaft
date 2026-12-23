  // --- Dedicated auto-wake timer (ticket 261223 (6752)/(6753)/(6760)) ---
  // Separate from recoveryTimer: hasPendingRecovery stays false while a
  // wake is pending, so recoveryStateFor keeps returning "locked" in
  // static fallback and maybeVisibilityRetry stays unblocked.
  function hasPendingWake(att) {
    return !!att?.wakePending || (att?.autoWakeTimer !== null && att?.autoWakeTimer !== undefined);
  }
  function isStaticLockedTransient(att, run) {
    return !!run && att.authority === "static" && run.defaultFailed === true && !run.defaultPermanentFailure;
  }
  function isPackLatchedTransient(att) {
    return att?.packFailed === true && att.packPermanentFailure !== true;
  }
  function clearAutoWake(att) {
    if (!att) return;
    const hadPending = !!att.wakePending;
    const hadTimer = att.autoWakeTimer !== null && att.autoWakeTimer !== undefined;
    if (!hadPending && !hadTimer) return;
    att.autoWakeGen = (att.autoWakeGen || 0) + 1;
    att.wakePending = null;
    if (hadTimer) clearTimeout(att.autoWakeTimer);
    att.autoWakeTimer = null;
  }
  function autoWakeDelayMs(att, now) {
    pruneRecoveryWindow(att, now);
    // Conditional terms (6752): each clock contributes only when it is
    // the binding exhaustion; both together wait for the later term.
    const windowReadyAt = att.recoveryTimes.length >= RECOVERY_WINDOW_MAX ? att.recoveryTimes[0] + RECOVERY_WINDOW_MS : 0;
    const cooldownReadyAt = att.recoveryCount >= RECOVERY_DELAYS_MS.length && att.lastAutoAttemptAt !== null && att.lastAutoAttemptAt !== undefined
      ? att.lastAutoAttemptAt + LOCK_WAKE_COOLDOWN_MS : 0;
    return Math.max(1000, Math.max(windowReadyAt, cooldownReadyAt) - now);
  }
  function maybeArmAutoWake(att, run) {
    if (!alive(att, run) || att.S.cancel?.signal?.aborted) return false;
    if (run.defaultPermanentFailure || att.packPermanentFailure === true) return false;
    if (hasPendingRecovery(att)) return false;
    if (!isStaticLockedTransient(att, run) && !isPackLatchedTransient(att)) return false;
    if (typeof setTimeout !== "function") return false;
    // Refresh: quiet/fetch waits and healthy resets may have slid a term
    // open (or closed the backoff term) since the earlier arming.
    if (hasPendingWake(att)) clearAutoWake(att);
    const delayMs = autoWakeDelayMs(att, nowMs());
    const pending = att.wakePending = { run, gen: 0, dueAt: 0, remainingMs: delayMs, suspended: false };
    if (stagePaused(att.S)) {
      pending.suspended = true;
      att.autoWakeGen = (att.autoWakeGen || 0) + 1;
      pending.gen = att.autoWakeGen;
    } else {
      armAutoWakeTimer(att, pending, delayMs);
    }
    notifyRecovery(att);
    return true;
  }
  function armAutoWakeTimer(att, pending, delayMs) {
    const gen = att.autoWakeGen = (att.autoWakeGen || 0) + 1;
    pending.gen = gen;
    pending.dueAt = nowMs() + delayMs;
    pending.suspended = false;
    const run = pending.run;
    const handle = setTimeout(() => {
      if (gen !== att.autoWakeGen || att.wakePending !== pending) return;
      if (att.autoWakeTimer === handle) att.autoWakeTimer = null;
      if (current !== att || att.run !== run || att.S.cancel?.signal?.aborted) return;
      if (stagePaused(att.S)) {
        pending.remainingMs = 0;
        pending.suspended = true;
        att.autoWakeGen = (att.autoWakeGen || 0) + 1;
        pending.gen = att.autoWakeGen;
        notifyRecovery(att);
        return;
      }
      att.wakePending = null;
      // Ordinary recovery owns the restart exclusively: never charge or
      // restart behind a pending recovery timer (6760).
      if (hasPendingRecovery(att)) { notifyRecovery(att); return; }
      if (run.defaultPermanentFailure || att.packPermanentFailure === true) { notifyRecovery(att); return; }
      const staticLocked = isStaticLockedTransient(att, run);
      if (!staticLocked && !isPackLatchedTransient(att)) { notifyRecovery(att); return; }
      pruneRecoveryWindow(att, nowMs());
      if (att.recoveryTimes.length >= RECOVERY_WINDOW_MAX) { maybeArmAutoWake(att, run); notifyRecovery(att); return; }
      interruptHealthy(att);
      att.recoveryCount = 0;
      if (att.packPermanentFailure !== true) { att.packFailed = false; att.packReason = ""; }
      if (!recordAutoAttempt(att)) { maybeArmAutoWake(att, run); notifyRecovery(att); return; }
      const fallbackRetry = staticLocked && run.fallback && run.host && !run.hostDisposed && !run.defaultMode;
      recordHistory(att, "timer", fallbackRetry ? "fallback" : "primary", "none", true, "auto-wake");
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
    }, delayMs);
    att.autoWakeTimer = handle;
  }
  function suspendAutoWake(att) {
    const pending = att?.wakePending;
    if (!pending || pending.suspended) return;
    pending.remainingMs = Math.max(0, (pending.dueAt || nowMs()) - nowMs());
    pending.suspended = true;
    att.autoWakeGen = (att.autoWakeGen || 0) + 1;
    pending.gen = att.autoWakeGen;
    if (att.autoWakeTimer !== null && att.autoWakeTimer !== undefined) {
      clearTimeout(att.autoWakeTimer);
      att.autoWakeTimer = null;
    }
  }
  function resumeAutoWake(att) {
    const pending = att?.wakePending;
    if (!pending || !pending.suspended) return false;
    if (!alive(att, pending.run) || att.S.cancel?.signal?.aborted) { clearAutoWake(att); return false; }
    armAutoWakeTimer(att, pending, pending.remainingMs);
    return true;
  }

  function releaseFallback(att, run) {
    const fallback = run.fallback;
    if (!fallback) return;
    run.fallback = null;
    fallback.stopTicker?.();
    fallback.host?.dispose();
    fallback.host = null;
    removeSlotFrame(att.defaultSlot);
    switchAuthority(att, run.host);
  }

  function stop(att) {
    liveMemory?.setHidden(true);
    clearRecoveryTimer(att);
    clearAutoWake(att);
    interruptHealthy(att);
    cancelQuiet(att);
    const run = att.run;
    att.run = null;
    if (run) {
      run.fallback?.stopTicker?.();
      run.fallback?.host?.dispose();
      run.stopTicker?.();
      run.host?.dispose();
    }
    if (host === run?.host) host = null;
    att.S.rig?.clearSpawns?.("sm");
    att.S.rig?.setUpdatePathActive?.(false);
    att.S.rig?.setMixerState?.(null);
    att.S.rig?.setSessionSwitchCallback?.(null);
    att.S.rig?.setClipMarkCallback?.(null);
    att.S.mixerState = null;
    att.stopSignals?.();
    att.stopSignals = null;
    att.wrap?.unwrap();
    att.wrap = null;
    att.authority = null;
    att.updateAuthority = false;
  }

  function disposeHost() {
    host?.dispose();
    host = null;
  }

  // The script revision an attachment runs: the pack's, or a newer one Studio announced.
  function revOf(att) {
    return att.etag || att.pack.rev;
  }

  // fetchScript reads the pack's script at rev. The rev is pack-wide, so a
  // clip or pack.json save between the announcement and this read answers 409
  // with the current rev; the script itself may be unchanged, so the read
  // follows that rev a few times instead of falling back. Resolves
  // { text, rev } with the rev actually served.
  async function fetchScript(packId, rev, signal) {
    let want = rev;
    for (let attempt = 0; attempt < 3; attempt++) {
      const url = "/api/companion/packs/" + encodeURIComponent(packId) + "/state-machine?rev=" + encodeURIComponent(want);
      const response = await fetch(url, { credentials: "same-origin", signal });
      const next = response.status === 409 ? response.headers?.get?.("X-Companion-Current-Rev") : "";
      if (next && next !== want) {
        want = next;
        continue;
      }
      if (!response.ok) throw new Error("the script could not be fetched (HTTP " + response.status + ")");
      return { text: await response.text(), rev: want };
    }
    throw new Error("the script could not be fetched (the pack kept changing)");
  }

  // One page request, shared by every attachment and fallback sandbox. The
  // digest is the immutable revision; rejected requests are evicted so recovery
  // retries or later attachments can fetch again.
  let defaultScriptPromise = null;
  const defaultScripts = new Map();
  function fetchDefaultScript() {
    if (!defaultScriptPromise) {
      const pending = (async () => {
        const response = await fetch("/api/companion/default-pack/state-machine", { credentials: "same-origin" });
        if (!response.ok) throw new Error("the default conductor could not be fetched (HTTP " + response.status + ")");
        const rev = response.headers.get("X-Companion-Script-Digest") || response.headers.get("ETag")?.replace(/^"|"$/g, "");
        if (!rev) throw new Error("the default conductor has no revision");
        if (!defaultScripts.has(rev)) defaultScripts.set(rev, { text: await response.text(), rev });
        return defaultScripts.get(rev);
      })();
      const wrapped = pending.catch(error => {
        if (defaultScriptPromise === wrapped) defaultScriptPromise = null;
        throw error;
      });
      defaultScriptPromise = wrapped;
    }
    return defaultScriptPromise;
  }

  function queueFor(att, run, event) {
    if (!alive(att, run)) return;
    if (run.ready) run.host?.queueEvent(event);
    if (!run.fallback) {
      run.recent.push(event);
      if (run.recent.length > 32) run.recent.shift();
    } else if (run.defaultFailed) return;
    else if (run.fallback.ready) run.fallback.host?.queueEvent(event);
    else {
      run.fallback.events.push(event);
      if (run.fallback.events.length > 32) run.fallback.events.shift();
    }
  }

  function getCtx(att, run, target) {
    if (att.S.model !== att.pack && alive(att, run)) queueMicrotask(() => {
      if (!alive(att, run)) return;
      detach();
      report(att.S, "", "none", "");
    });
    syncVisibility(att.S);
    const base = att.wrap?.ctx() || {};
    // Memory reads bind to the primary pack conductor's own host: the
    // init ctx passes its run as target, the ticker rechecks its target on
    // every call, and neither default path nor the fallback conductor
    // (which passes no target / a non-run target) ever receives a snapshot.
    // A separate reversible fallback alongside the primary does not inert
    // the primary's own reads; host identity, liveness and defaultMode do.
    const isPrimary = target === run && alive(att, run) && run.host && !run.hostDisposed && !run.defaultMode;
    if (!isPrimary || !liveMemory) return base;
    const memory = liveMemory.snapshot(att.pack.id);
    return memory ? { ...base, memory } : base;
  }

  function startTicker(att, run, target) {
    target.stopTicker = target.host.startUpdateTicker(() => getCtx(att, run, target), undefined,
      () => att.S.rig?.getCoLeadState?.()?.pendingLaptopSwapEpoch || 0);
  }

  async function fallbackSandbox(att, run, reason, opts = {}) {
    if (!alive(att, run) || run.fallback) return;
    if (run.defaultFailed) {
      switchAuthority(att, "static");
      reportFallback(att, run, run.failureReason);
      // A preserved permanent latch re-entering static must surface again.
      notifyRecovery(att);
      return;
    }
    run.fallbackReason = reason;
    warnFault("fallback to the default conductor", reason, true);
    let fbHost = null;
    const target = run.fallback = { host: null, events: run.recent.splice(0), ready: false };
    recordHistory(att, "fallback", "fallback", opts.reasonCode, opts.recoverable === true, opts.fault ? "fallback" : "handoff", opts.hostReason);
    if (opts.fault) {
      // Single-charge accounting (6752): the safety handoff to the healthy
      // default conductor is never charged; only an actual recovery
      // restart attempt (timer fire, visibility retry, wake) spends the
      // rolling window, exactly once.
      const quiet = await waitQuiet(att, run);
      if (!quiet || !alive(att, run) || run.fallback !== target || run.defaultFailed) return;
    }
    fbHost = run.lib.createSandboxHost({
      bridgeSlot: att.defaultSlot,
      startupBudgetMs: startupBudgetFor(att, "default"),
      onBooted: () => {
        if (!alive(att, run) || run.fallback !== target || target.host !== fbHost) return;
        att.startupTimeouts.default = 0;
      },
      onStartupTimeout: () => {
        if (!alive(att, run) || run.fallback !== target || target.host !== fbHost) return;
        att.startupTimeouts.default = Math.min(3, (att.startupTimeouts.default || 0) + 1);
      },
      onCleanUpdate: () => {
        if (!alive(att, run) || run.fallback !== target || target.host !== fbHost || run.defaultFailed) return;
        noteClean(att, run, fbHost);
      },
    });
    target.host = fbHost;
    switchAuthority(att, target.host);
    reportFallback(att, run, reason);
    target.host.onDiagnostic(d => {
      if (alive(att, run) && run.fallback === target && d.kind === "strike") {
        interruptHealthy(att);
        recordHistory(att, "fault", "fallback", "host-strike", true, "interrupt", d.hostReason);
      }
      if (alive(att, run) && run.fallback === target && target.ready && d.kind === "fallback") {
        staticFallback(att, run, d.message, d.recoverable === true, "host-fallback", d.hostReason);
      } else if (d.kind !== "ready" && d.kind !== "fallback" && d.message) warnOnce("default conductor " + d.kind + ": " + d.message);
    });
    target.host.onMixerState(state => {
      if (!alive(att, run) || run.fallback !== target || run.defaultFailed) return;
      if (state?.fallback) { interruptHealthy(att); staticFallback(att, run, "the default conductor requested fallback", false, "conductor-requested-fallback"); }
      else { applyMixer(att, state); noteClean(att, run, target.host); }
    });
    target.host.onSwapLaptop(epoch => {
      if (alive(att, run) && run.fallback === target && target.host === fbHost) att.S.rig?.commitLaptopSwap?.(epoch);
    });
    let script;
    const fallbackLive = () => alive(att, run) && run.fallback === target && target.host === fbHost && !run.defaultFailed;
    try {
      script = await fetchDefaultScript();
    } catch (error) {
      // A late fetch rejection after the primary reclaimed (or a static
      // fallback already landed) must not force the stage back to static.
      if (!fallbackLive()) return;
      staticFallback(att, run, String(error?.message || error), true, "fetch-failure");
      return;
    }
    if (!fallbackLive()) return;
    try {
      const result = await target.host.load({ packId: att.pack.id, etag: script.rev,
        scriptText: script.text, builtinScenarios: run.table, ctx: getCtx(att, run) });
      if (!fallbackLive()) return;
      if (result.status !== "active" || target.host.contract() !== "update") {
        const recoverable = result.status === "fallback" && result.recoverable === true;
        staticFallback(att, run, result.reason || "the default conductor did not load", recoverable, "load-failure", result.hostReason);
        return;
      }
      target.ready = true;
      for (const event of target.events.splice(0)) target.host.queueEvent(event);
      startTicker(att, run, target);
    } catch (error) {
      if (!fallbackLive()) return;
      staticFallback(att, run, String(error?.message || error), false, "execution-failure");
    }
  }

  async function loadConductor(att, run, script, useDefault) {
    if (!alive(att, run)) return;
    run.defaultMode = useDefault;
    run.ready = false;
    const primary = run.host;
    // An execution rejection is a deterministic load failure, unlike a
    // fetch failure (handled by callers as transient): convert it to the
    // same non-recoverable result a failed load returns, so a pack script
    // latches deterministically and the default path latches permanent.
    let result;
    let reasonCode = "load-failure";
    try {
      result = await primary.load({ packId: att.pack.id, etag: script.rev,
        scriptText: script.text, builtinScenarios: run.table, ctx: getCtx(att, run, run) });
    } catch (error) {
      reasonCode = "execution-failure";
      result = { status: "fallback", reason: String(error?.message || error), recoverable: false };
    }
    if (!alive(att, run)) return;
    const contract = primary.contract();
    if (result.status !== "active" || contract !== "update") {
      // A pack that loaded cleanly on the legacy onEvent contract is a
      // normal handoff, not a fault: the default conductor speaks the
      // update contract, so replace it immediately with no recovery
      // charge, no quiet delay, no pack-failure latch and no scheduled
      // pack retry. A later script revision re-attempts the pack through
      // scriptChanged. Real failures below keep every charge and delay.
      if (!useDefault && result.status === "active" && contract === "legacy") {
        await replaceWithDefault(att, run, "", { normalHandoff: true, reasonCode: "none" });
        return;
      }
      interruptHealthy(att);
      if (useDefault) {
        const recoverable = result.status === "fallback" && result.recoverable === true;
        staticFallback(att, run, result.reason || "the default conductor did not load", recoverable, reasonCode, result.hostReason);
      } else {
        const recoverable = result.status === "fallback" && result.recoverable === true;
        const why = result.status === "active" ? "" : (result.reason || "the script did not load");
        latchPackFailure(att, recoverable, why);
        await replaceWithDefault(att, run, why, { reasonCode, recoverable, hostReason: result.hostReason });
        if (recoverable && alive(att, run) && !run.defaultFailed) {
          if (!scheduleRecovery(att, run, "primary")) maybeArmAutoWake(att, run);
        }
      }
      return;
    }
    run.ready = true;
    for (const event of run.recent.splice(0)) primary.queueEvent(event);
    report(att.S, att.pack.id, run.status || "active", run.reason || "");
    if (run.status === "fallback") run.fallbackReported = true;
    startTicker(att, run, run);
    settleManual(att, run);
    notifyRecovery(att);
  }

  async function replaceWithDefault(att, run, reason, opts = {}) {
    if (!alive(att, run)) return;
    if (!opts.normalHandoff) {
      recordHistory(att, "fault", "primary", opts.reasonCode, opts.recoverable === true, "fallback", opts.hostReason);
    }
    recordHistory(att, "fallback", "default", opts.reasonCode, opts.recoverable === true, opts.normalHandoff ? "handoff" : "fallback", opts.normalHandoff ? undefined : opts.hostReason);
    if (reason) { run.status = "fallback"; run.reason = reason; warnFault("pack script replaced by the default conductor", reason, !att.packFailed); }
    run.stopTicker?.();
    run.stopTicker = null;
    run.ready = false;
    run.defaultMode = true;
    run.host.dispose();
    run.host = null;
    run.hostDisposed = true;
    markTeardown(att);
    // A normal handoff (legacy contract) skips the inter-generation
    // quiet: nothing failed. Fault replacements keep the quiet spacing
    // but are never charged (6752): the healthy default always spawns,
    // and only the scheduled restart attempt spends the window once.
    // Eligibility is rechecked after this quiet/fetch wait by the
    // caller's scheduleRecovery, so a cap that slid open meanwhile is
    // honored instead of the stale fault-time reading.
    if (!opts.normalHandoff) {
      const quiet = await waitQuiet(att, run);
      if (!quiet || !alive(att, run)) return;
    }
    run.host = host = createPrimary(att, run, "default");
    switchAuthority(att, run.host);
    let script;
    try {
      script = await fetchDefaultScript();
    } catch (error) {
      staticFallback(att, run, String(error?.message || error), true, "fetch-failure");
      return;
    }
    try {
      if (alive(att, run)) await loadConductor(att, run, script, true);
    } catch (error) {
      if (!alive(att, run) || run.defaultFailed) return;
      staticFallback(att, run, String(error?.message || error), false, "execution-failure");
    }
  }

