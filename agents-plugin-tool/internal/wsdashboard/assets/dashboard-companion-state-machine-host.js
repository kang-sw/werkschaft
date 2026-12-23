  function createPrimary(att, run, target = "primary") {
    // This host replaces a disposed predecessor (pack <-> default,
    // recovery restart, script revision): adopt its idle parked bridge
    // into this target's slot so the switch keeps one conductor frame
    // instead of stranding the predecessor's beside a fresh one.
    if (target === "default") adoptSlotFrame(att.primarySlot, att.defaultSlot);
    else adoptSlotFrame(att.defaultSlot, att.primarySlot);
    const memory = ensureLiveMemory(run);
    let primary = null;
    let hostGone = false;
    const hostLive = () => alive(att, run) && run.host === primary && !hostGone;
    primary = run.lib.createSandboxHost({
      bridgeSlot: target === "default" ? att.defaultSlot : att.primarySlot,
      startupBudgetMs: startupBudgetFor(att, target),
      onBooted: () => {
        if (!hostLive()) return;
        att.startupTimeouts[target] = 0;
      },
      onStartupTimeout: () => {
        if (!hostLive()) return;
        att.startupTimeouts[target] = Math.min(3, (att.startupTimeouts[target] || 0) + 1);
      },
      onCleanUpdate: () => {
        if (!hostLive() || run.defaultFailed) return;
        noteClean(att, run, primary);
      },
      // Writes bind to the primary pack conductor's own host: a stale
      // host or a default-mode run drops the commit, while the primary
      // keeps writing its own slot even while a separate reversible
      // fallback conductor yields the stage. The fallback host is created
      // without this sink at all.
      commitMemory: change => {
        if (!alive(att, run) || run.host !== primary || hostGone || run.hostDisposed || run.defaultMode) return;
        memory.commit(att.pack.id, change);
      },
    });
    primary.onDiagnostic(async d => {
      if (!alive(att, run) || run.host !== primary) return;
      if (d.kind === "strike") {
        interruptHealthy(att);
        recordHistory(att, "fault", run.defaultMode ? "default" : "primary", "host-strike", true, "interrupt", d.hostReason);
      }
      if (d.kind === "fallback" && run.ready) {
        if (hostGone) return;
        interruptHealthy(att);
        if (run.defaultMode) {
          staticFallback(att, run, d.message, d.recoverable === true, "host-fallback", d.hostReason);
        } else {
          hostGone = true;
          run.hostDisposed = true;
          // The faulted host is dead: stop its ticker so it cannot tick
          // or reclaim the stage; recovery restarts it wholesale.
          run.stopTicker?.();
          run.stopTicker = null;
          markTeardown(att);
          const recoverable = d.recoverable === true;
          latchPackFailure(att, recoverable, d.message || "");
          recordHistory(att, "fault", "primary", "host-fallback", recoverable, "fallback", d.hostReason);
          await fallbackSandbox(att, run, d.message, { fault: true, reasonCode: "host-fallback", recoverable, hostReason: d.hostReason });
          if (recoverable && alive(att, run) && !run.defaultFailed) {
            if (!scheduleRecovery(att, run, "primary")) maybeArmAutoWake(att, run);
          }
        }
      } else if (d.kind !== "ready" && d.message) warnOnce(d.kind + ": " + d.message);
    });
    primary.onMixerState(state => {
      // A faulted/dead primary (hostGone) can no longer reclaim or hand
      // off; only a live reversible primary may. Stale commits from it
      // are dropped by the same guard in commitMemory above.
      if (!alive(att, run) || run.host !== primary || hostGone) return;
      if (state?.fallback) {
        interruptHealthy(att);
        if (run.defaultMode) staticFallback(att, run, "the default conductor requested fallback", false, "conductor-requested-fallback");
        else fallbackSandbox(att, run, "the script requested fallback", { fault: false, reasonCode: "script-requested-fallback" });
        return;
      }
      if (run.defaultMode && run.defaultFailed) return;
      const wasDefaultFailed = run.defaultFailed === true;
      const wasPermanent = run.defaultPermanentFailure === true;
      if (!run.defaultMode && !run.hostDisposed) { clearRecoveryTimer(att); clearAutoWake(att); }
      releaseFallback(att, run);
      if (wasDefaultFailed && !run.defaultMode) {
        // Clean primary reclaim after the default conductor faulted
        // during a reversible handoff. A permanent latch is preserved
        // so the next handoff shows permanent again; a transient latch
        // is cancelled with its pending recovery, permitting a fresh
        // fallback under the cap.
        if (!wasPermanent) {
          run.defaultFailed = false;
          run.defaultPermanentFailure = false;
          run.failureReason = "";
        }
      }
      run.recent.length = 0;
      if (run.fallbackReported) {
        run.fallbackReported = false;
        report(att.S, att.pack.id, run.status || "active", run.reason || "");
      }
      applyMixer(att, state);
      noteClean(att, run, primary);
      notifyRecovery(att);
    });
    primary.onSwapLaptop(epoch => {
      if (alive(att, run) && run.host === primary && !hostGone && !run.fallback) att.S.rig?.commitLaptopSwap?.(epoch);
    });
    return primary;
  }

  async function start(att) {
    clearRecoveryTimer(att);
    const forcedFallback = att.packFailed && !prefersBuiltin(att.pack.id);
    const run = att.run = { host: null, fallback: null, recent: [], defaultFailed: false, defaultPermanentFailure: false, hostDisposed: false,
      status: prefersBuiltin(att.pack.id) ? "builtin" : !eligible(att.pack) && !att.etag ? "none" : forcedFallback ? "fallback" : "",
      reason: forcedFallback ? att.packReason : "" };
    switchAuthority(att, run);
    if (run.status && run.status !== "fallback") report(att.S, att.pack.id, run.status, "");
    else report(att.S, att.pack.id, "loading", "");
    try {
      run.lib = await loadLib();
      if (!alive(att, run)) return;
      run.table = run.lib.mergeScenarioTable(window.WsCompanionBuiltins?.scenarios || {}, att.pack.manifest?.scenarios);
      const { catalog } = catalogOf(run.lib, att.pack, run.table);
      run.host = host = createPrimary(att, run, run.status ? "default" : "primary");
      liveSignals = run.lib.createLiveSignals(event => queueFor(att, run, event), () => Date.now());
      for (const [topic, data] of Object.entries(queuedMetadata)) liveSignals.report(topic, data);
      queuedMetadata = {};
      att.stopSignals = run.lib.bindLiveProducers(C, att.S);
      att.wrap = wrapRunner(att.S, att.runner, { lib: run.lib, host, table: run.table, catalog,
        queueEvent: event => queueFor(att, run, event), passthrough: () => att.updateAuthority !== true });
      att.S.rig?.setSessionSwitchCallback?.(changed => liveSignals?.report("session:switch", { changed }));
      att.S.rig?.setClipMarkCallback?.((name, clip, timeSec, frameToken) =>
        liveSignals?.clipMark({ mark: name, clip, timeSec }, frameToken));
      if (run.status) {
        run.defaultMode = true;
        switchAuthority(att, run.host);
        let script;
        try { script = await fetchDefaultScript(); }
        catch (error) {
          // Fetch failure is transient; an execution rejection inside
          // loadConductor is deterministic and handled there.
          if (alive(att, run)) staticFallback(att, run, String(error?.message || error), true, "fetch-failure");
          return;
        }
        if (alive(att, run)) await loadConductor(att, run, script, true);
      }
      else {
        // Bootstrap the daemon RAM snapshot in parallel with the script
        // fetch (the helper bounds it to 500 ms including the body and
        // resolves empty on 404/503/non-OK/timeout). This primary branch
        // only: neither default path bootstraps. Seeding lands in the
        // page slot before loadConductor, so the first update reads
        // ctx.memory synchronously.
        const memoryReady = ensureLiveMemory(run).bootstrap(att.pack.id);
        let script;
        try { script = await fetchScript(att.pack.id, revOf(att), att.S.cancel?.signal); }
        catch (error) {
          if (alive(att, run)) {
            // Transport/fetch failure is transient timing pressure, unlike
            // a script that arrived and then failed to execute: hand to the
            // default conductor and keep the pack retryable.
            const why = String(error?.message || error);
            latchPackFailure(att, true, why);
            await replaceWithDefault(att, run, why, { reasonCode: "fetch-failure", recoverable: true });
            if (alive(att, run) && !run.defaultFailed) { if (!scheduleRecovery(att, run, "primary")) maybeArmAutoWake(att, run); }
          }
          return;
        }
        if (!alive(att, run)) return;
        await memoryReady;
        if (!alive(att, run)) return;
        att.etag = script.rev;
        switchAuthority(att, run.host);
        await loadConductor(att, run, script, false);
      }
    } catch (error) { staticFallback(att, run, String(error?.message || error), true, "unknown"); }
  }

  function detachInternal(preserveBrain) {
    const prevS = current?.S || activeRunnerEntry?.S || null;
    const prevAtt = current;
    if (current) stop(current);
    if (prevAtt) removeAllSlotFrames(prevAtt);
    current = null;
    liveSignals = null;
    dormant = null;
    activeRunnerEntry = null;
    resetLiveInput();
    inputTrackers = new WeakMap();
    if (!preserveBrain) resetBrain({ S: prevS, silent: true });
    if (prevS) { try { prevS.syncRecovery?.(); } catch (_) { /* stage observers must not break detach */ } }
  }

  function detach() {
    detachInternal(false);
  }

  // Studio announced a new script revision for packId: reload it in place.
  // A pack attached without a script starts one (the stage's pack object is
  // unchanged, so its runner and ticker bookkeeping stay valid).
  function scriptChanged(packId, etag) {
    if (current && current.pack.id === packId) {
      const att = current;
      if (revOf(att) === etag) return;
      att.etag = etag;
      if (prefersBuiltin(packId)) return;
      att.recoveryCount = 0;
      att.packFailed = false;
      att.packPermanentFailure = false;
      att.packReason = "";
      if (att.startupTimeouts) { att.startupTimeouts.primary = 0; att.startupTimeouts.default = 0; }
      stop(att);
      start(att);
      notifyRecovery(att);
    } else if (dormant && dormant.pack.id === packId && dormant.S.model === dormant.pack && !dormant.S.cancel?.signal?.aborted) {
      activate(dormant.S, dormant.pack, etag);
    }
  }

  function bindStage(S) {
    const signal = S.cancel?.signal;
    if (!signal || boundStages.has(S)) return;
    boundStages.add(S);
    signal.addEventListener("abort", () => {
      if (current?.S !== S) return;
      detach();
      disposeHost();
    }, { once: true });
  }

  // attach is called by the stage each time a pack activates, right after it
  // builds the pack's runner. Missing scripts retain dormant Studio activation.
  function attach(S, pack) {
    detachInternal(true);
    if (S && typeof S === "object") S.brain = getBrainContext();
    ensureChannel();
    bindStage(S);
    if (!eligible(pack)) {
      if (!pack?.id) { report(S, "", "none", ""); return; }
      activate(S, pack, "");
      dormant = { S, pack };
      return;
    }
    activate(S, pack, "");
  }

  function activate(S, pack, etag) {
    dormant = null;
    const att = current = { S, pack, runner: S.runner, wrap: null, stopTicker: null, etag,
      recoveryCount: 0, recoveryTimer: null, recoveryGen: 0, recoveryPending: null, recoveryTimes: [], lastAutoAttemptAt: null,
      autoWakeTimer: null, autoWakeGen: 0, wakePending: null,
      history: [],
      packFailed: false, packReason: "", packPermanentFailure: false,
      primarySlot: {}, defaultSlot: {}, startupTimeouts: { primary: 0, default: 0 },
      healthyTimer: null, healthyGen: 0, quietTimer: null, quietResolve: null, quietGen: 0, quietPending: null,
      lastTeardownAt: -Infinity, paused: stagePaused(S), docHidden: !!S?.doc?.hidden, manualRetryActive: false, manualRun: null,
      recoveryStateCache: "" };
    start(att);
    notifyRecovery(att);
  }

  function engineChanged(packId, builtin) {
    const att = current;
    if (!att || att.pack.id !== packId) return;
    att.recoveryCount = 0;
    att.packFailed = false;
    att.packPermanentFailure = false;
    att.packReason = "";
    if (att.startupTimeouts) { att.startupTimeouts.primary = 0; att.startupTimeouts.default = 0; }
    if (builtin) {
      stop(att);
      disposeHost();
      removeAllSlotFrames(att);
      start(att);
    } else {
      stop(att);
      removeAllSlotFrames(att);
      start(att);
    }
    notifyRecovery(att);
  }

  // Full manual reset for the current attachment: replenishes the backoff
  // index and the rolling window, clears every failure latch and pending
  // timer, and restarts immediately. Discarding the old hosts also drops
  // their failed-script caches; the bridge slots carry across so a parked
  // responsive frame is reused by the fresh host.
  function resetAndRetry() {
    const att = current;
    if (!att) return;
    const resetRun = att.run;
    const resetTarget = att.authority === "static" ? "static"
      : resetRun?.fallback && att.authority === resetRun.fallback.host ? "fallback"
      : resetRun && att.authority === resetRun.host ? (resetRun.defaultMode ? "default" : "primary")
      : "none";
    att.S.rig?.retryClipMixer?.();
    clearRecoveryTimer(att);
    clearAutoWake(att);
    interruptHealthy(att);
    cancelQuiet(att);
    att.recoveryCount = 0;
    att.recoveryTimes = [];
    att.lastAutoAttemptAt = null;
    att.packFailed = false;
    att.packPermanentFailure = false;
    att.packReason = "";
    if (att.startupTimeouts) { att.startupTimeouts.primary = 0; att.startupTimeouts.default = 0; }
    recordHistory(att, "reset", resetTarget, "none", false, "reset");
    stop(att);
    const started = start(att);
    att.manualRetryActive = true;
    att.manualRun = att.run;
    notifyRecovery(att);
    return started;
  }

  function retry(packId) {
    const att = current;
    if (!att || att.pack.id !== packId) return;
    resetAndRetry();
  }

  function ensureChannel() {
    if (channel || typeof BroadcastChannel !== "function") return channel;
    try {
      channel = new BroadcastChannel(CHANNEL);
      channel.addEventListener("message", ev => {
        const data = ev?.data;
        if (!data || typeof data !== "object") return;
        if (data.type === "engine" && typeof data.packId === "string") engineChanged(data.packId, data.builtin === true);
        else if (data.type === "retry" && typeof data.packId === "string") retry(data.packId);
        else if (data.type === "script" && typeof data.packId === "string" && typeof data.etag === "string" && data.etag) scriptChanged(data.packId, data.etag);
        else if (data.type === "status-request" && current) post({ type: "status", ...last });
      });
    } catch (_) { channel = null; }
    return channel;
  }

  // attachmentDiagnostics: a flat, bounded view of the live attachment for
  // frontend dumps; it reads state only.
  function attachmentDiagnostics() {
    const att = current;
    if (!att) return dormant ? { packId: clipText(dormant.pack?.id, 120), mode: "dormant" } : null;
    const run = att.run;
    const authority = att.authority;
    const mode = authority === "static" ? "static" : !authority ? "none"
      : run?.fallback && authority === run.fallback.host ? "fallback"
      : run && authority === run.host ? (run.defaultMode ? "default" : "pack") : "loading";
    let hostStatus = null;
    try { hostStatus = run?.host?.state?.()?.status || null; } catch (_) { hostStatus = "error"; }
    // Budget telemetry rides the attachment snapshot (6758): the used
    // count is pruned on read by arithmetic only, never by mutating
    // att.recoveryTimes from a diagnostics read.
    const diagNow = nowMs();
    let recoveryWindowUsed = 0;
    if (Array.isArray(att.recoveryTimes)) {
      for (const t of att.recoveryTimes) if (diagNow - t < RECOVERY_WINDOW_MS) recoveryWindowUsed++;
    }
    return {
      packId: clipText(att.pack?.id, 120), mode, updateAuthority: att.updateAuthority === true,
      recoveryCount: att.recoveryCount, recoveryPending: hasPendingRecovery(att),
      recoveryWindowUsed, recoveryWindowMax: RECOVERY_WINDOW_MAX, autoWakePending: hasPendingWake(att),
      packFailed: att.packFailed === true, packReason: clipText(att.packReason, 300),
      defaultMode: run?.defaultMode === true, defaultFailed: run?.defaultFailed === true,
      defaultPermanentFailure: run?.defaultPermanentFailure === true, failureReason: clipText(run?.failureReason, 300),
      ready: run?.ready === true, hostStatus
    };
  }

  C.stateMachine = {
    attach, detach, wrapRunner, retry, resetAndRetry, recoveryState: () => recoveryStateFor(current), recoverySnapshot, setBuiltin, prefersBuiltin, eligible, fetchScript, reportInput, inputState,
    reportBrain, resetBrain, reportMetadata, reportSignal, isUpdateActive, scriptOwnsBase, composeBeat, syncVisibility,
    brain() { return getBrainContext(); },
    status() { return { ...last }; },
    recordSpawn, diagnostics() {
      return { spawns: { ...spawnStats }, signals: liveSignals?.diagnostics() || null,
        attachment: attachmentDiagnostics(), lastFault: lastFault && { ...lastFault } };
    },
    CHANNEL, PREF
  };
})();
