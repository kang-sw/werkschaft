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
