(function () {
  "use strict";

  // Every attachment runs an update conductor in an isolated sandbox.
  const C = window.WsCompanion || (window.WsCompanion = {});
  // Settings (dashboard-settings-companion-packs.js) and Rig Studio
  // (STATE_MACHINE_CHANNEL) load without this bundle and mirror these two;
  // stage-integration.test.ts pins all three copies together.
  const CHANNEL = "ws-companion-state-machine";
  const PREF = "ws.companion.stateMachine.builtin.";
  const RECOVERY_DELAYS_MS = [1000, 4000, 15000, 60000];
  const RECOVERY_WINDOW_MS = 600000;
  const RECOVERY_WINDOW_MAX = 12;
  const LOCK_WAKE_COOLDOWN_MS = 120000;
  const VISIBILITY_COOLDOWN_MS = 15000;
  const HEALTHY_RESET_MS = 30000;
  const QUIET_MS = 300;
  const STARTUP_BASE_MS = 2000;
  const STARTUP_STEP_MS = 1000;
  const STARTUP_MAX_MS = 5000;
  const BRAIN_PHASES = new Set(["working", "waiting_subagent", "bg_job", "idle"]);
  const BRAIN_COUNT_MAX = 9999;
  // Recovery history (ticket 261222 (6550)/(6558)): an attachment-local
  // ring of at most 16 entries, each seven primitive fields plus an
  // optional closed hostReason, built only from the closed code sets
  // below. Raw fault reasons, script text,
  // and pack/session identifiers are never passed into recordHistory:
  // callers pass one of these stable internal codes instead.
  const RECOVERY_HISTORY_MAX = 16;
  const HISTORY_KINDS = new Set(["fault", "fallback", "timer", "visibility", "reset"]);
  const HISTORY_TARGETS = new Set(["primary", "default", "fallback", "static", "none"]);
  const HISTORY_REASONS = new Set(["none", "unknown", "host-fallback", "host-strike", "load-failure",
    "fetch-failure", "execution-failure", "script-requested-fallback", "conductor-requested-fallback",
    "recovery-window-exhausted"]);
  const HISTORY_ACTIONS = new Set(["static", "fallback", "handoff", "arm", "fire", "cancel", "retry", "reset", "interrupt", "auto-wake"]);
  // Closed host sub-reason codes (ticket 261223 (6754)); only these exact
  // values may ride on a history entry, and only on host-origin entries.
  const HOST_HISTORY_REASONS = new Set(["bridge-timeout", "worker-start-timeout", "init-timeout", "hard-stall",
    "call-timeout", "self-budget", "handler-throw", "protocol-no-duration", "protocol-error", "invalid-intent",
    "invalid-mixer-state", "script-oversize", "bridge-hello-failed", "worker-ready-failed"]);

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
  // Keep records across reattachment and recovery. Only the mirror
  // scheduler pauses when the stage detaches.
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
  function stagePaused(S) {
    return !!(S?.doc?.hidden || S?.characterHidden || S?.vrmRailVisible === false);
  }
  function syncVisibility(S) {
    if (current?.S === S) {
      const att = current;
      const paused = stagePaused(S);
      const docHidden = !!S?.doc?.hidden;
      // Only an observed document hidden -> visible transition may spend
      // the exhausted-recovery visibility retry. Character/rail pauses
      // resume suspended timers below but never trigger that retry.
      const docReturned = att.docHidden === true && !docHidden;
      att.docHidden = docHidden;
      att.paused = paused;
      host?.setPaused(paused);
      att.run?.fallback?.host?.setPaused(paused);
      // The live-memory mirror follows the same paused (hidden/opted-out)
      // stage state: no mirror timers run while paused, pending writes
      // resume on visibility, and page RAM is kept throughout.
      if (liveMemory) liveMemory.setHidden(paused);
      if (paused) {
        interruptHealthy(att);
        // Suspend (do not drop or spend) pending automatic starts: the
        // recovery backoff and the fault quiet wait freeze with their
        // remaining time and resume when the stage is active again.
        suspendRecovery(att);
        suspendAutoWake(att);
        suspendQuiet(att);
      } else {
        const resumedRecovery = resumeRecovery(att);
        // Wake resumes independently: it must never suppress a visibility retry.
        resumeAutoWake(att);
        resumeQuiet(att);
        if (docReturned && !resumedRecovery) maybeVisibilityRetry(att);
      }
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

