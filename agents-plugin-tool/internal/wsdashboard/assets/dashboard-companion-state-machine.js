(function () {
  "use strict";

  // Every attachment runs an update conductor in an isolated sandbox.
  const C = window.WsCompanion || (window.WsCompanion = {});
  // Settings (dashboard-settings-companion-packs.js) and Rig Studio
  // (STATE_MACHINE_CHANNEL) load without this bundle and mirror these two;
  // stage-integration.test.ts pins all three copies together.
  const CHANNEL = "ws-companion-state-machine";
  const PREF = "ws.companion.stateMachine.builtin.";
  const RECOVERY_DELAYS_MS = [1000, 4000];
  const BRAIN_PHASES = new Set(["working", "waiting_subagent", "bg_job", "idle"]);
  const BRAIN_COUNT_MAX = 9999;

  let liveBrain = { phase: "idle", runningSubagents: 0, runningExecJobs: 0 };
  let brainIdentity = "";
  let brainEpoch = "";
  let brainSeq = null;
  const runnerByS = new WeakMap();
  let activeRunnerEntry = null;

  function clampBrainCount(val) {
    const n = Number(val);
    if (!Number.isFinite(n) || n <= 0) return 0;
    return Math.min(BRAIN_COUNT_MAX, Math.floor(n));
  }

  function normalizeBrainPhase(raw) {
    if (typeof raw !== "string") return "idle";
    const phase = raw.trim().toLowerCase();
    return BRAIN_PHASES.has(phase) ? phase : "idle";
  }

  function normalizeBrainState(raw) {
    if (!raw || typeof raw !== "object") {
      return { phase: "idle", runningSubagents: 0, runningExecJobs: 0 };
    }
    const phaseSource = raw.phase !== undefined ? raw.phase : raw.next;
    return {
      phase: normalizeBrainPhase(phaseSource),
      runningSubagents: clampBrainCount(raw.runningSubagents),
      runningExecJobs: clampBrainCount(raw.runningExecJobs)
    };
  }

  function getBrainContext() {
    return {
      phase: liveBrain.phase,
      runningSubagents: liveBrain.runningSubagents,
      runningExecJobs: liveBrain.runningExecJobs
    };
  }

  function sanitizeBrainPhasePayload(raw, fallbackBrain) {
    const src = raw && typeof raw === "object" ? raw : {};
    return {
      prev: normalizeBrainPhase(src.prev),
      next: normalizeBrainPhase(src.next !== undefined ? src.next : (src.phase !== undefined ? src.phase : fallbackBrain?.phase)),
      runningSubagents: src.runningSubagents !== undefined ? clampBrainCount(src.runningSubagents) : clampBrainCount(fallbackBrain?.runningSubagents),
      runningExecJobs: src.runningExecJobs !== undefined ? clampBrainCount(src.runningExecJobs) : clampBrainCount(fallbackBrain?.runningExecJobs)
    };
  }

  function resolveBrainTarget(opts) {
    if (opts?.fireFn) {
      return { S: opts.S || current?.S || null, fireFn: opts.fireFn, isLive: opts.isLive || (() => true) };
    }
    if (current?.wrap && current?.S) {
      return { S: current.S, fireFn: (...a) => current.wrap.fire(...a), isLive: () => true };
    }
    if (opts?.S && runnerByS.has(opts.S)) {
      return runnerByS.get(opts.S);
    }
    if (activeRunnerEntry && activeRunnerEntry.isLive()) {
      return activeRunnerEntry;
    }
    return { S: opts?.S || current?.S || null, fireFn: null, isLive: () => false };
  }

  function normalizeBrainEpoch(raw) {
    if (typeof raw === "number") return Number.isFinite(raw) && raw !== 0 ? String(raw) : "";
    if (typeof raw === "string") return raw.trim();
    return "";
  }

  function parseBrainSeq(val) {
    if (val === undefined || val === null || val === "" || typeof val === "boolean") return null;
    const n = Number(val);
    if (!Number.isFinite(n) || n < 0) return null;
    return Math.floor(n);
  }

  function extractBrainSeq(raw) {
    if (!raw || typeof raw !== "object") return null;
    const actSeq = parseBrainSeq(raw.activity_seq);
    if (actSeq !== null) return actSeq;
    return parseBrainSeq(raw.seq);
  }

  function resetBrainWatermark() {
    brainIdentity = "";
    brainEpoch = "";
    brainSeq = null;
  }

  function admitBrainState(raw) {
    if (!raw || typeof raw !== "object") return true;
    const kind = typeof raw.kind === "string" ? raw.kind.trim().toLowerCase() : "";
    const hasIdentity = Object.prototype.hasOwnProperty.call(raw, "replyId");
    const identity = typeof raw.replyId === "string" ? raw.replyId.trim() : "";
    const isClear = (kind === "handoff" && !identity) || (hasIdentity && !identity && !!brainIdentity);
    const epoch = normalizeBrainEpoch(raw.epoch);
    const seq = extractBrainSeq(raw);
    if (epoch && epoch !== brainEpoch) {
      brainIdentity = isClear ? "" : (identity || brainIdentity);
      brainEpoch = epoch;
      brainSeq = seq;
      return true;
    }
    if (seq !== null && brainSeq !== null && seq <= brainSeq) {
      return false;
    }
    if (isClear) {
      brainIdentity = "";
      if (seq !== null) brainSeq = seq;
      return true;
    }
    if (identity && identity !== brainIdentity) {
      brainIdentity = identity;
    }
    if (seq !== null) {
      brainSeq = seq;
    }
    return true;
  }

  function commitBrainState(raw, opts) {
    if (!opts?.isReset && !admitBrainState(raw)) return false;
    const prev = liveBrain;
    const next = normalizeBrainState(raw);
    liveBrain = next;
    const target = resolveBrainTarget(opts);
    if (target.S) target.S.brain = getBrainContext();
    if (current?.S && current.S !== target.S) current.S.brain = getBrainContext();
    if (opts?.silent !== true && next.phase !== prev.phase && target.fireFn && target.isLive()) {
      const atMs = Number.isFinite(opts?.atMs) ? opts.atMs : Date.now();
      const payload = {
        prev: prev.phase,
        next: next.phase,
        runningSubagents: next.runningSubagents,
        runningExecJobs: next.runningExecJobs
      };
      target.fireFn("brain:phase", atMs, target.S?.guards || {}, { kind: "brain:phase", atMs, __internal: true, payload });
      C.wakeStage?.();
    }
    return true;
  }

  function reportBrain(raw, opts) {
    return commitBrainState(raw, opts);
  }

  function resetBrain(opts) {
    resetBrainWatermark();
    return commitBrainState({ phase: "idle", runningSubagents: 0, runningExecJobs: 0 }, { ...opts, isReset: true });
  }
  const boundStages = new WeakSet();
  const warned = new Set();
  let modulePromise = null;
  let host = null;
  let current = null;
  // The attached pack that had no script, so a Studio "script" message can
  // start one without a pack reload.
  let dormant = null;
  let channel = null;
  let last = { packId: "", status: "none", reason: "" };
  let liveSignals = null;
  // Page-scoped live memory (host RAM authoritative, daemon RAM mirror).
  // Created once per page from the loaded library and deliberately NOT
  // stopped by stop()/detach(): the slot survives reattachment and
  // recovery, and bootstrap stale-seed guards decide what may reseed it.
  let liveMemory = null;
  const spawnStats = { intent: 0, mixer: 0, last: null };
  function recordSpawn(entries, path = "intent") {
    const list = Array.isArray(entries) ? entries : [entries];
    for (const entry of list) if (entry) { spawnStats[path]++; spawnStats.last = entry; }
  }

  let queuedMetadata = {};
  function isUpdateActive() { return current?.updateAuthority === true; }
  function scriptOwnsBase(stageS, directedBeatOverride) {
    const st = stageS || current?.S;
    if (!st) return null;
    if (!isUpdateActive() || !st.mixerState || st.mixerState.base === undefined) return false;
    const dBeat = directedBeatOverride !== undefined ? directedBeatOverride : st.runner?.directedBeat?.(st.now);
    return !(dBeat && C.clipV2?.hasDirectedClip?.(st.model, dBeat));
  }
  function syncVisibility(S) {
    if (current?.S === S) {
      const paused = !!(S.doc?.hidden || S.characterHidden || S.vrmRailVisible === false);
      host?.setPaused(paused);
      current.run?.fallback?.host?.setPaused(paused);
      // The live-memory mirror follows the same paused (hidden/opted-out)
      // stage state: no mirror timers run while paused, pending writes
      // resume on visibility, and page RAM is kept throughout.
      if (liveMemory) liveMemory.setHidden(paused);
    }
  }
  function reportSignal(kind, payload) {
    return !!liveSignals?.event(kind, payload);
  }
  function reportMetadata(patch) {
    if (!patch || typeof patch !== "object") return;
    for (const [topic, data] of Object.entries(patch)) {
      if (liveSignals) liveSignals.report(topic, data);
      else queuedMetadata[topic] = { ...queuedMetadata[topic], ...data };
    }
  }
  function composeBeat(S, passive, playing) {
    const state = isUpdateActive() ? S.mixerState : null;
    const patch = playing?.entry.priority === 62 ? playing.beat : null;
    const clipped = patch && C.clipV2?.hasDirectedClip?.(S.model, patch);
    if (!state && (!patch || clipped)) return passive;
    const expression = clipped ? patch.expression ?? state?.expression ?? "idle" : state?.expression ?? "idle";
    const gaze = state?.gaze;
    if (S.mixerBeatBase !== passive || S.mixerBeatState !== state || S.mixerBeatPatch !== patch || S.mixerBeat.expression !== expression) {
      S.mixerBeatBase = passive; S.mixerBeatState = state; S.mixerBeatPatch = patch;
      S.mixerBeat = { ...passive };
      S.mixerBeat.expression = expression;
      if (patch?.gaze === undefined && (typeof gaze === "string" || gaze?.target === "dir")) {
        S.mixerBeat.gaze = gaze;
      }
    }
    return S.mixerBeat;
  }
  const { resetLiveInput, cleanTimestamp, cleanVoiceState, cleanTypingState, createInputTracker, readInputState, reportInput } = C.createStateMachineInput(() => current || dormant);

  let inputTrackers = new WeakMap();
  function inputState(S) {
    let tracker = inputTrackers.get(S);
    if (!tracker) {
      tracker = createInputTracker();
      inputTrackers.set(S, tracker);
    }
    return readInputState(S, tracker);
  }

  // The one live-memory instance for this page. Only fetch is injected
  // from this classic realm: clock and timers stay with the module realm
  // (some hosts run this script without timer globals), and visibility
  // arrives through syncVisibility above.
  function ensureLiveMemory(run) {
    if (!liveMemory) {
      liveMemory = run.lib.createLiveMemory({
        fetch: (url, init) => fetch(url, init),
      });
    }
    return liveMemory;
  }

  function loadLib() {
    if (!modulePromise) {
      modulePromise = import("/s/companion-state-machine.mjs").catch(error => {
        modulePromise = null;
        throw error;
      });
    }
    return modulePromise;
  }

  // Faults (strikes, timeouts, fallbacks) go to console.warn so the frontend
  // capture ring (WsFrontendLog) keeps them for dumps; both paths are bounded.
  let faultWarnings = 0;
  let lastFault = null;
  function clipText(value, max) {
    const text = String(value ?? "");
    return text.length > max ? text.slice(0, max) + "…" : text;
  }
  function warnOnce(message) {
    if (warned.has(message) || warned.size > 64) return;
    warned.add(message);
    console.warn("[companion state machine] " + message);
  }
  function warnFault(kind, message, recoverable) {
    lastFault = { kind, message: clipText(message, 300), recoverable: recoverable === true, atMs: Date.now() };
    if (faultWarnings >= 64) return;
    faultWarnings++;
    console.warn("[companion state machine] " + kind + ": " + clipText(message, 300));
  }

  function prefersBuiltin(packId) {
    try { return !!packId && window.localStorage?.getItem(PREF + packId) === "1"; } catch (_) { return false; }
  }

  function post(message) {
    try { ensureChannel()?.postMessage(message); } catch (_) { /* a closed channel only loses the sync */ }
  }

  function setBuiltin(packId, builtin) {
    if (!packId) return;
    try {
      if (builtin) window.localStorage?.setItem(PREF + packId, "1");
      else window.localStorage?.removeItem(PREF + packId);
    } catch (_) { /* storage may be unavailable; the broadcast still applies */ }
    post({ type: "engine", packId, builtin: !!builtin });
    engineChanged(packId, !!builtin);
  }

  // eligible: the daemon serves a script whenever it holds bytes for it. A
  // broken disk copy (sm.error with bytes) keeps the last good script served,
  // so a missing or never-loaded script uses the default conductor.
  function eligible(pack) {
    const sm = pack?.stateMachine;
    return !!(pack?.id && sm && typeof sm === "object" && !sm.missing && sm.bytes > 0);
  }

  // The intent catalog through the shared builder (lib.scriptCatalog, which
  // Rig Studio's simulator uses too): clip-v2 keys and the stage's expression
  // / gesture vocabulary united with the merged scenario table's names.
  function catalogOf(lib, pack, table) {
    const vocab = C.vrmVocabulary?.(pack) || {};
    const catalog = lib.scriptCatalog({
      clipCatalog: C.clipV2?.catalog?.(pack?.manifest),
      expressions: [...Object.keys(vocab.expressions || {}), ...Object.keys(pack?.expressionMap || {})],
      gestures: Object.keys(vocab.gestures || {}),
      stickers: pack?.manifest?.stickers
    }, table);
    return { catalog, clipKeys: new Set(catalog.clips) };
  }

  // liveCounts reads the stage's authoritative counters: the messenger unread
  // count (syncUnread) and the rail's open asks / approvals. A count the stage
  // has not read yet is left to the translator's own tally.
  function liveCounts(S) {
    const out = {};
    if (Number.isFinite(S.unreadCount)) out.unreadCount = S.unreadCount;
    const rail = S.railEvents?.counts?.();
    if (rail) {
      out.openAsks = rail.openAsks;
      out.pendingApprovals = rail.pendingApprovals;
    }
    return out;
  }

  // Translate stage signals into the conductor event stream.
  function wrapRunner(S, runner, opts) {
    const { lib, host: sandbox } = opts;
    const originalFire = runner.fire;
    if (S && typeof S === "object" && !S.brain) S.brain = getBrainContext();
    const runnerEntry = { S, fireFn: (...a) => fire(...a), isLive: () => live };
    if (S && typeof S === "object") runnerByS.set(S, runnerEntry);
    activeRunnerEntry = runnerEntry;
    const translator = lib.createClassicTranslator(() => liveCounts(S));
    const catalog = opts.catalog || { clips: [], expressions: [], gestures: [] };
    const queueEvent = opts.queueEvent || (event => sandbox.queueEvent(event));
    let live = true;
    // passthrough: true while a static fallback yields the stage to the classic runner.
    const passthrough = typeof opts.passthrough === "function" ? opts.passthrough : () => false;
    const disabled = C.disabledNotificationCues(opts.table);
    function ctx() {
      const counts = translator.counters();
      const activity = S.posture?.activity;
      const input = inputState(S);
      const composerTyping = !!(input.typing.active && input.typing.surface === "main-composer") ||
        activity === "typing_user" || S.state?.activity === "typing_user";
      const metadata = liveSignals?.context() || {};
      return {
        lead: {
          sessionId: S.activeRid || "",
          phase: activity === "streaming" ? "replying" : activity,
          openAsks: counts.openAsks,
          runningSubagents: counts.runningSubagents,
          inactive: S.sessionInactive === true
        },
        rail: { pendingApprovals: counts.pendingApprovals, failures: counts.failures, completions: counts.completions },
        ...metadata,
        notifications: { autoCues: S.model?.manifest?.notifications?.auto_cues !== false, disabled },
        pendingLaptopSwap: S.rig?.getCoLeadState?.()?.pendingLaptopSwap === true,
        ui: { ...metadata.ui, clockMs: Date.now(), composerTyping },
        messenger: { ...metadata.messenger, unreadCount: counts.unreadCount },
        brain: getBrainContext(),
        input,
        catalog
      };
    }

    function fire(kind, now, guards, signal) {
      if (kind === "brain.state") {
        const atMs = Number.isFinite(signal?.atMs) ? signal.atMs : (Number.isFinite(now) ? now : Date.now());
        return commitBrainState(signal?.brain || signal?.payload || signal, { S, fireFn: fire, isLive: () => live, atMs });
      }
      if (!live || passthrough()) return originalFire.call(runner, kind, now, guards, signal);
      const token = typeof signal?.token === "string" ? signal.token : undefined;
      if (kind === "brain:phase" && signal?.__internal !== true) {
        const next = normalizeBrainState(signal?.payload || signal);
        const prevPhase = liveBrain.phase;
        liveBrain = next;
        S.brain = getBrainContext();
        if (next.phase === prevPhase) return;
        signal = {
          kind: "brain:phase",
          atMs: Number.isFinite(signal?.atMs) ? signal.atMs : (Number.isFinite(now) ? now : Date.now()),
          payload: {
            prev: prevPhase,
            next: next.phase,
            runningSubagents: next.runningSubagents,
            runningExecJobs: next.runningExecJobs
          }
        };
      }
      const isDirectInput = kind === "user:voice_activity" || kind === "user:typing_activity";
      const isDirectBrain = kind === "brain:phase";
      let event = null;
      let context = null;
      if (isDirectInput || isDirectBrain) {
        context = ctx();
        event = {
          kind,
          atMs: cleanTimestamp(now),
          payload: isDirectBrain
            ? sanitizeBrainPhasePayload(signal?.payload, context.brain)
            : (kind === "user:voice_activity"
              ? (signal?.payload ? cleanVoiceState(signal.payload) : context.input.voice)
              : (signal?.payload ? cleanTypingState(signal.payload) : context.input.typing))
        };
      } else {
        event = translator.translate(kind, now, { idleMs: guards?.idleMs, inactive: S.sessionInactive === true, token });
      }
      const updateEvent = event || lib.translateUpdateClassic(kind, cleanTimestamp(now), { typing: ctx().input.typing });
      if (updateEvent) queueEvent(updateEvent);
      if (kind === "mail.recv") queueEvent({ kind: "mail:received", atMs: cleanTimestamp(now), payload: {} });
    }

    runner.fire = fire;
    return {
      fire, ctx, translator,
      unwrap() {
        if (!live) return;
        live = false;
        runner.fire = originalFire;
      }
    };
  }

  function wake(S) {
    S.lastVrmActivityAt = performance.now();
    C.wakeStage?.();
  }

  function report(S, packId, status, reason) {
    last = { packId: packId || "", status, reason: reason || "" };
    if (S?.node?.dataset) {
      if (status === "none") delete S.node.dataset.stateMachine;
      else S.node.dataset.stateMachine = status;
    }
    try { window.dispatchEvent(new CustomEvent("ws-companion-state-machine", { detail: { ...last } })); } catch (_) { /* no window events */ }
    post({ type: "status", ...last });
  }

  function alive(att, run) { return current === att && att.run === run; }

  function applyMixer(att, state) {
    // A static fallback yields the stage; only switchAuthority hands it back.
    if (att.authority === "static") return;
    att.S.mixerState = state;
    att.S.rig?.setUpdatePathActive?.(true);
    att.S.rig?.setMixerState?.(state, !att.S.characterHidden && att.S.model?.renderer === "vrm"
      && att.S.vrmRailVisible && !att.S.doc?.hidden && !att.S.root?.hasAttribute?.("data-fdim"));
    wake(att.S);
  }

  function switchAuthority(att, source) {
    if (att.authority === source) return;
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

  function staticFallback(att, run, reason, recoverable) {
    if (!alive(att, run) || run.defaultFailed) return;
    run.defaultFailed = true;
    run.defaultPermanentFailure = !recoverable;
    run.failureReason = reason;
    const isFallbackTarget = !!run.fallback;
    const target = run.fallback || run;
    target.stopTicker?.();
    target.stopTicker = null;
    if (host === target.host) host = null;
    target.host?.dispose();
    target.host = null;
    switchAuthority(att, "static");
    reportFallback(att, run, reason);
    const retrying = recoverable && scheduleRecovery(att, run, isFallbackTarget && !run.hostDisposed ? "fallback" : "primary");
    warnFault(retrying ? "static fallback, retry " + att.recoveryCount + "/" + RECOVERY_DELAYS_MS.length
      : recoverable ? "static fallback, recovery exhausted" : "static fallback", reason, recoverable);
  }

  function clearRecoveryTimer(att) {
    if (!att || att.recoveryTimer === null || att.recoveryTimer === undefined) return;
    clearTimeout(att.recoveryTimer);
    att.recoveryTimer = null;
  }

  function scheduleRecovery(att, run, kind) {
    if (!alive(att, run) || att.S.cancel?.signal?.aborted) return false;
    if (att.recoveryTimer !== null) return false;
    if (att.recoveryCount >= RECOVERY_DELAYS_MS.length) return false;
    const delayMs = RECOVERY_DELAYS_MS[att.recoveryCount++];
    att.recoveryTimer = setTimeout(() => {
      att.recoveryTimer = null;
      if (current !== att || att.S.cancel?.signal?.aborted) return;
      if (kind === "fallback" && att.run === run && run.host && !run.hostDisposed) {
        run.defaultFailed = false;
        run.defaultPermanentFailure = false;
        run.failureReason = "";
        run.fallback = null;
        fallbackSandbox(att, run, run.fallbackReason || "");
        return;
      }
      stop(att);
      start(att);
    }, delayMs);
    return true;
  }

  function releaseFallback(att, run) {
    const fallback = run.fallback;
    if (!fallback) return;
    run.fallback = null;
    fallback.stopTicker?.();
    fallback.host?.dispose();
    fallback.host = null;
    switchAuthority(att, run.host);
  }

  function stop(att) {
    clearRecoveryTimer(att);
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
    const isPrimary = target === run && !!run?.host && run.host === target.host && !run.defaultMode;
    if (!isPrimary || !liveMemory) return base;
    const memory = liveMemory.snapshot(att.pack.id);
    return memory ? { ...base, memory } : base;
  }

  function startTicker(att, run, target) {
    target.stopTicker = target.host.startUpdateTicker(() => getCtx(att, run, target), undefined,
      () => att.S.rig?.getCoLeadState?.()?.pendingLaptopSwapEpoch || 0);
  }

  async function fallbackSandbox(att, run, reason) {
    if (!alive(att, run) || run.fallback) return;
    if (run.defaultFailed) {
      switchAuthority(att, "static");
      reportFallback(att, run, run.failureReason);
      return;
    }
    run.fallbackReason = reason;
    warnFault("fallback to the default conductor", reason, true);
    const target = run.fallback = { host: run.lib.createSandboxHost(), events: run.recent.splice(0), ready: false };
    switchAuthority(att, target.host);
    reportFallback(att, run, reason);
    target.host.onDiagnostic(d => {
      if (alive(att, run) && run.fallback === target && target.ready && d.kind === "fallback") {
        staticFallback(att, run, d.message, d.recoverable === true);
      } else if (d.kind !== "ready" && d.kind !== "fallback" && d.message) warnOnce("default conductor " + d.kind + ": " + d.message);
    });
    target.host.onMixerState(state => {
      if (!alive(att, run) || run.fallback !== target || run.defaultFailed) return;
      if (state?.fallback) staticFallback(att, run, "the default conductor requested fallback", false);
      else applyMixer(att, state);
    });
    target.host.onSwapLaptop(epoch => {
      if (alive(att, run) && run.fallback === target) att.S.rig?.commitLaptopSwap?.(epoch);
    });
    let script;
    try {
      script = await fetchDefaultScript();
    } catch (error) {
      staticFallback(att, run, String(error?.message || error), true);
      return;
    }
    if (!alive(att, run) || run.fallback !== target) return;
    try {
      const result = await target.host.load({ packId: att.pack.id, etag: script.rev,
        scriptText: script.text, builtinScenarios: run.table, ctx: getCtx(att, run) });
      if (!alive(att, run) || run.fallback !== target) return;
      if (result.status !== "active" || target.host.contract() !== "update" || run.defaultFailed) {
        const recoverable = result.status === "fallback" && result.recoverable === true;
        staticFallback(att, run, result.reason || "the default conductor did not load", recoverable);
        return;
      }
      target.ready = true;
      for (const event of target.events.splice(0)) target.host.queueEvent(event);
      startTicker(att, run, target);
    } catch (error) { staticFallback(att, run, String(error?.message || error), false); }
  }

  async function loadConductor(att, run, script, useDefault) {
    if (!alive(att, run)) return;
    run.defaultMode = useDefault;
    run.ready = false;
    const primary = run.host;
    const result = await primary.load({ packId: att.pack.id, etag: script.rev,
      scriptText: script.text, builtinScenarios: run.table, ctx: getCtx(att, run, run) });
    if (!alive(att, run)) return;
    if (result.status !== "active" || primary.contract() !== "update") {
      if (useDefault) {
        const recoverable = result.status === "fallback" && result.recoverable === true;
        staticFallback(att, run, result.reason || "the default conductor did not load", recoverable);
      } else {
        const recoverable = result.status === "fallback" && result.recoverable === true;
        const why = result.status === "active" ? "" : (result.reason || "the script did not load");
        if (!recoverable || att.recoveryCount >= RECOVERY_DELAYS_MS.length) {
          att.packFailed = true;
          att.packReason = why;
        }
        await replaceWithDefault(att, run, why);
        if (recoverable && alive(att, run) && !run.defaultFailed) {
          scheduleRecovery(att, run, "primary");
        }
      }
      return;
    }
    run.ready = true;
    for (const event of run.recent.splice(0)) primary.queueEvent(event);
    report(att.S, att.pack.id, run.status || "active", run.reason || "");
    if (run.status === "fallback") run.fallbackReported = true;
    startTicker(att, run, run);
  }

  async function replaceWithDefault(att, run, reason) {
    if (!alive(att, run)) return;
    if (reason) { run.status = "fallback"; run.reason = reason; warnFault("pack script replaced by the default conductor", reason, !att.packFailed); }
    run.stopTicker?.();
    run.stopTicker = null;
    run.ready = false;
    run.defaultMode = true;
    run.host.dispose();
    run.host = null;
    run.hostDisposed = true;
    run.host = host = createPrimary(att, run);
    switchAuthority(att, run.host);
    let script;
    try {
      script = await fetchDefaultScript();
    } catch (error) {
      staticFallback(att, run, String(error?.message || error), true);
      return;
    }
    try {
      if (alive(att, run)) await loadConductor(att, run, script, true);
    } catch (error) { staticFallback(att, run, String(error?.message || error), false); }
  }

  function createPrimary(att, run) {
    const memory = ensureLiveMemory(run);
    const primary = run.lib.createSandboxHost({
      // Writes bind to the primary pack conductor's own host: a stale
      // host or a default-mode run drops the commit, while the primary
      // keeps writing its own slot even while a separate reversible
      // fallback conductor yields the stage. The fallback host is created
      // without this sink at all.
      commitMemory: change => {
        if (!alive(att, run) || run.host !== primary || run.defaultMode) return;
        memory.commit(att.pack.id, change);
      },
    });
    primary.onDiagnostic(async d => {
      if (!alive(att, run) || run.host !== primary) return;
      if (d.kind === "fallback" && run.ready) {
        if (run.defaultMode) {
          staticFallback(att, run, d.message, d.recoverable === true);
        } else {
          run.hostDisposed = true;
          const recoverable = d.recoverable === true;
          if (!recoverable || att.recoveryCount >= RECOVERY_DELAYS_MS.length) {
            att.packFailed = true;
            att.packReason = d.message || "";
          }
          await fallbackSandbox(att, run, d.message);
          if (recoverable && alive(att, run) && !run.defaultFailed) {
            scheduleRecovery(att, run, "primary");
          }
        }
      } else if (d.kind !== "ready" && d.message) warnOnce(d.kind + ": " + d.message);
    });
    primary.onMixerState(state => {
      if (!alive(att, run) || run.host !== primary) return;
      if (state?.fallback) {
        if (run.defaultMode) staticFallback(att, run, "the default conductor requested fallback", false);
        else fallbackSandbox(att, run, "the script requested fallback");
        return;
      }
      if (run.defaultMode && run.defaultFailed) return;
      if (!run.defaultMode && !run.hostDisposed) clearRecoveryTimer(att);
      releaseFallback(att, run);
      run.recent.length = 0;
      if (run.fallbackReported) {
        run.fallbackReported = false;
        report(att.S, att.pack.id, run.status || "active", run.reason || "");
      }
      applyMixer(att, state);
    });
    primary.onSwapLaptop(epoch => {
      if (alive(att, run) && run.host === primary && !run.fallback) att.S.rig?.commitLaptopSwap?.(epoch);
    });
    return primary;
  }

  async function start(att) {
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
      run.host = host = createPrimary(att, run);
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
        const script = await fetchDefaultScript();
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
            const why = String(error?.message || error);
            att.packFailed = true;
            att.packReason = why;
            await replaceWithDefault(att, run, why);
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
    } catch (error) { staticFallback(att, run, String(error?.message || error), true); }
  }

  function detachInternal(preserveBrain) {
    const prevS = current?.S || activeRunnerEntry?.S || null;
    if (current) stop(current);
    current = null;
    liveSignals = null;
    dormant = null;
    activeRunnerEntry = null;
    resetLiveInput();
    inputTrackers = new WeakMap();
    if (!preserveBrain) resetBrain({ S: prevS, silent: true });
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
      att.packReason = "";
      stop(att);
      start(att);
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
      recoveryCount: 0, recoveryTimer: null, packFailed: false, packReason: "" };
    start(att);
  }

  function engineChanged(packId, builtin) {
    const att = current;
    if (!att || att.pack.id !== packId) return;
    att.recoveryCount = 0;
    att.packFailed = false;
    att.packReason = "";
    if (builtin) {
      stop(att);
      disposeHost();
      start(att);
    } else {
      stop(att);
      start(att);
    }
  }

  // Manual retry clears any pending recovery timer and makes one fresh attempt
  // (including transient default/builtin faults), preserving the per-revision
  // automatic recoveryCount budget; permanent default failures stay blocked.
  function retry(packId) {
    const att = current;
    if (!att || att.pack.id !== packId) return;
    att.S.rig?.retryClipMixer?.();
    if (att.run?.defaultPermanentFailure) return;
    if (prefersBuiltin(packId) && !att.run?.defaultFailed) return;
    att.packFailed = false;
    att.packReason = "";
    stop(att);
    start(att);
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
    return {
      packId: clipText(att.pack?.id, 120), mode, updateAuthority: att.updateAuthority === true,
      recoveryCount: att.recoveryCount, recoveryPending: att.recoveryTimer !== null && att.recoveryTimer !== undefined,
      packFailed: att.packFailed === true, packReason: clipText(att.packReason, 300),
      defaultMode: run?.defaultMode === true, defaultFailed: run?.defaultFailed === true,
      defaultPermanentFailure: run?.defaultPermanentFailure === true, failureReason: clipText(run?.failureReason, 300),
      ready: run?.ready === true, hostStatus
    };
  }

  C.stateMachine = {
    attach, detach, wrapRunner, retry, setBuiltin, prefersBuiltin, eligible, fetchScript, reportInput, inputState,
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
