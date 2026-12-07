(function () {
  "use strict";

  // Update scripts conduct the layered mixer; legacy scripts keep runner arbitration.
  const C = window.WsCompanion || (window.WsCompanion = {});
  // Settings (dashboard-settings-companion-packs.js) and Rig Studio
  // (STATE_MACHINE_CHANNEL) load without this bundle and mirror these two;
  // stage-integration.test.ts pins all three copies together.
  const CHANNEL = "ws-companion-state-machine";
  const PREF = "ws.companion.stateMachine.builtin.";
  const BEAT = ["pose", "expression", "gesture", "gaze", "fx", "stage", "prop", "clip"];
  const INPUT_SOURCES = new Set(["browser", "desktop", "none"]);
  const INPUT_SURFACES = new Set(["main-composer", "companion-messenger", "whiteboard", "none"]);
  const VOICE_STAGES = new Set(["idle", "recording", "transcribing", "refining"]);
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
  let modulePromise = null;
  let host = null;
  let current = null;
  // The attached pack that had no script, so a Studio "script" message can
  // start one without a pack reload.
  let dormant = null;
  let channel = null;
  let last = { packId: "", status: "none", reason: "" };
  let liveSignals = null;
  const spawnStats = { intent: 0, mixer: 0, last: null };
  function recordSpawn(entries, path = "intent") {
    const list = Array.isArray(entries) ? entries : [entries];
    for (const entry of list) if (entry) { spawnStats[path]++; spawnStats.last = entry; }
  }

  let queuedMetadata = {};
  function isUpdateActive() { return !!(current?.wrap && host?.isUpdateActive()); }
  function scriptOwnsBase(stageS, directedBeatOverride) {
    const st = stageS || current?.S;
    if (!st) return null;
    if (!isUpdateActive() || !st.mixerState || st.mixerState.base === undefined) return false;
    const dBeat = directedBeatOverride !== undefined ? directedBeatOverride : st.runner?.directedBeat?.(st.now);
    return !(dBeat && C.clipV2?.hasDirectedClip?.(st.model, dBeat));
  }
  function syncVisibility(S) {
    if (current?.S === S) host?.setPaused(!!(S.doc?.hidden || S.characterHidden || S.vrmRailVisible === false));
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
      if (gaze !== undefined && patch?.gaze === undefined) S.mixerBeat.gaze = gaze;
    }
    return S.mixerBeat;
  }
  let liveInput = {
    voice: { active: false, stage: "idle", source: "none", surface: "none" },
    typing: { active: false, lastTypedMs: 0, source: "none", surface: "none" }
  };
  let liveInputSet = { voice: false, typing: false };
  let inputSeq = 0;
  let liveInputSeq = { voice: 0, typing: 0 };
  let lastEmitVoiceEdge = "";
  let lastEmitTypingEdge = "";
  const boundStages = new WeakSet();
  const warned = new Set();

  function resetLiveInput() {
    liveInput = {
      voice: { active: false, stage: "idle", source: "none", surface: "none" },
      typing: { active: false, lastTypedMs: 0, source: "none", surface: "none" }
    };
    liveInputSet = { voice: false, typing: false };
    liveInputSeq = { voice: 0, typing: 0 };
    lastEmitVoiceEdge = "";
    lastEmitTypingEdge = "";
    inputSeq = 0;
  }

  function cleanEnum(value, allowed, fallback) {
    return typeof value === "string" && allowed.has(value) ? value : fallback;
  }

  function cleanTimestamp(value) {
    return typeof value === "number" && Number.isFinite(value) && value >= 0
      ? Math.min(Math.round(value), 8.64e15) : 0;
  }

  function cleanVoiceState(raw) {
    const r = raw && typeof raw === "object" ? raw : {};
    const stage = cleanEnum(r.stage, VOICE_STAGES, "idle");
    const active = stage !== "idle" && r.active !== false;
    return {
      active,
      stage: active ? stage : "idle",
      source: cleanEnum(r.source, INPUT_SOURCES, "none"),
      surface: cleanEnum(r.surface, INPUT_SURFACES, "none")
    };
  }

  function cleanTypingState(raw) {
    const r = raw && typeof raw === "object" ? raw : {};
    return {
      active: r.active === true,
      lastTypedMs: cleanTimestamp(r.lastTypedMs),
      source: cleanEnum(r.source, INPUT_SOURCES, "none"),
      surface: cleanEnum(r.surface, INPUT_SURFACES, "none")
    };
  }

  function voiceEdgeKey(v) {
    return (v.active ? "1" : "0") + "|" + v.stage;
  }

  function voiceValueSig(v) {
    return voiceEdgeKey(v) + "|" + v.source + "|" + v.surface;
  }

  function typingValueSig(t) {
    return (t.active ? "1" : "0") + "|" + t.lastTypedMs + "|" + t.source + "|" + t.surface;
  }

  function createInputTracker() {
    return { rawVoiceSig: "", rawVoiceSeq: 0, rawTypingSig: "", rawTypingSeq: 0 };
  }

  function pickInputChannel(raw, rawSeq, direct, directSet, directSeq) {
    if (!raw) return directSet ? { ...direct } : null;
    if (!directSet || rawSeq >= directSeq) {
      if (directSet && direct.active && !raw.active &&
          direct.surface === "companion-messenger" && raw.surface !== "companion-messenger") {
        return { ...direct };
      }
      return { ...raw };
    }
    return { ...direct };
  }

  function readInputState(S, tracker) {
    const raw = S?.state?.input && typeof S.state.input === "object" ? S.state.input : null;
    const rawVoice = raw?.voice ? cleanVoiceState(raw.voice) : null;
    const rawTyping = raw?.typing ? cleanTypingState(raw.typing) : null;
    if (tracker) {
      const nextVSig = rawVoice ? voiceValueSig(rawVoice) : "";
      if (nextVSig !== tracker.rawVoiceSig) {
        tracker.rawVoiceSig = nextVSig;
        tracker.rawVoiceSeq = nextVSig ? ++inputSeq : 0;
      }
      const nextTSig = rawTyping ? typingValueSig(rawTyping) : "";
      if (nextTSig !== tracker.rawTypingSig) {
        tracker.rawTypingSig = nextTSig;
        tracker.rawTypingSeq = nextTSig ? ++inputSeq : 0;
      }
    }
    const rawVoiceSeq = tracker ? tracker.rawVoiceSeq : 0;
    const rawTypingSeq = tracker ? tracker.rawTypingSeq : 0;
    const voice = pickInputChannel(rawVoice, rawVoiceSeq, liveInput.voice, liveInputSet.voice, liveInputSeq.voice);
    const typing = pickInputChannel(rawTyping, rawTypingSeq, liveInput.typing, liveInputSet.typing, liveInputSeq.typing);
    return {
      voice: cleanVoiceState(voice),
      typing: cleanTypingState(typing)
    };
  }

  function emitDirectInputEvent(kind, payload) {
    const att = current || dormant;
    const st = att?.S;
    if (!st) return;
    const now = Number.isFinite(st.now) ? st.now : Date.now();
    if (payload.active === true && Number.isFinite(st.now)) {
      st.lastBusy = st.now;
      st.nextIdle = st.now + 45000;
    }
    if (typeof st.runner?.fire === "function") {
      const stamp = cleanTimestamp(now);
      st.runner.fire(kind, now, st.guards, {
        kind,
        token: kind + ":direct:" + stamp,
        source: "direct",
        payload
      });
    }
  }

  function reportInput(patch, opts) {
    if (!patch || typeof patch !== "object") {
      return { voice: { ...liveInput.voice }, typing: { ...liveInput.typing } };
    }
    const prevVoiceEdge = lastEmitVoiceEdge || voiceEdgeKey(liveInput.voice);
    const prevTypingEdge = lastEmitTypingEdge || (liveInput.typing.active ? "1" : "0");
    if (patch.voice !== undefined) {
      liveInput.voice = cleanVoiceState(patch.voice);
      liveInputSet.voice = true;
      liveInputSeq.voice = ++inputSeq;
      lastEmitVoiceEdge = voiceEdgeKey(liveInput.voice);
    }
    if (patch.typing !== undefined) {
      liveInput.typing = cleanTypingState(patch.typing);
      liveInputSet.typing = true;
      liveInputSeq.typing = ++inputSeq;
      lastEmitTypingEdge = liveInput.typing.active ? "1" : "0";
    }
    if (opts && opts.emit) {
      if (Array.isArray(opts.events) && opts.events.length) {
        let voiceEdge = prevVoiceEdge, typingEdge = prevTypingEdge;
        for (const ev of opts.events) {
          if (!ev || (ev.kind !== "user:voice_activity" && ev.kind !== "user:typing_activity")) continue;
          const payload = ev.kind === "user:voice_activity"
            ? cleanVoiceState(ev.payload || liveInput.voice)
            : cleanTypingState(ev.payload || liveInput.typing);
          if (ev.kind === "user:voice_activity") {
            const next = voiceEdgeKey(payload);
            if (next === voiceEdge) continue;
            lastEmitVoiceEdge = voiceEdge = next;
          } else {
            const next = payload.active ? "1" : "0";
            if (next === typingEdge) continue;
            lastEmitTypingEdge = typingEdge = next;
          }
          emitDirectInputEvent(ev.kind, payload);
        }
      } else {
        if (patch.voice !== undefined && lastEmitVoiceEdge !== prevVoiceEdge) {
          emitDirectInputEvent("user:voice_activity", { ...liveInput.voice });
        }
        if (patch.typing !== undefined && lastEmitTypingEdge !== prevTypingEdge) {
          emitDirectInputEvent("user:typing_activity", { ...liveInput.typing });
        }
      }
    }
    return { voice: { ...liveInput.voice }, typing: { ...liveInput.typing } };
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

  function warnOnce(message) {
    if (warned.has(message) || warned.size > 64) return;
    warned.add(message);
    console.debug("[companion state machine] " + message);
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
  // so only a missing or never-loaded script leaves the stage classic.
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

  // wrapRunner installs the script path on one runner object. It is pure over
  // its inputs (S fields, the runner, and opts.lib / opts.host) so it can be
  // exercised without a browser. Returns { ctx, apply, unwrap, translator }.
  function wrapRunner(S, runner, opts) {
    const { lib, host: sandbox } = opts;
    const orig = { fire: runner.fire, reset: runner.reset, clear: runner.clear, endReply: runner.endReply };
    if (S && typeof S === "object" && !S.brain) S.brain = getBrainContext();
    const runnerEntry = { S, fireFn: (...a) => fire(...a), isLive: () => live };
    if (S && typeof S === "object") runnerByS.set(S, runnerEntry);
    activeRunnerEntry = runnerEntry;
    const translator = lib.createClassicTranslator(() => liveCounts(S));
    const urgent = new Set([...lib.URGENT_CLASSIC_KINDS, ...lib.urgentClassicKinds(opts.table || {})]);
    const catalog = opts.catalog || { clips: [], expressions: [], gestures: [] };
    const inputTracker = createInputTracker();
    let epoch = 0;
    let replyEpoch = 0;
    let live = true, pendingBeats = null, pendingTopSpawn = null, scriptEntry = null;
    const previousStep = runner.hooks.onStep;
    // The entry lasts across all timeline steps; ruleBeat excludes directed holds.
    const owner = () => live && S.runner === runner && runner.ruleBeat()?.entry === scriptEntry ? scriptEntry : null;
    function spawn(entries, token) {
      if (!entries || blocked()) return;
      recordSpawn(entries);
      S.rig?.spawn?.(entries, token);
      opts.wake?.();
    }
    runner.hooks.onStep = (beat, record) => {
      previousStep?.(beat, record);
      if (!live || S.runner !== runner || sandbox.contract() !== "legacy") return;
      if (pendingBeats && record.entry.beats[0] === pendingBeats[0]) scriptEntry = record.entry;
      if (record.entry !== scriptEntry || !beat.spawn || beat.spawn === pendingTopSpawn) return;
      spawn(beat.spawn, scriptEntry.beats.some(b => b.gesture || b.clip) ? owner : null);
    };


    const disabled = C.disabledNotificationCues(opts.table);
    function ctx() {
      const counts = translator.counters();
      const activity = S.posture?.activity;
      const input = readInputState(S, inputTracker);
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

    function blocked() {
      return lib.shouldDropScriptIntent({ activity: S.posture?.activity, now: S.now, alertUntil: S.alertUntil });
    }

    // Intent -> runner beats, mirroring scenarioRunner's `{ ...data, ...step }`.
    // A clip plays through the gesture path when the pack's clip-v2 catalog
    // has it (the rig resolves clip-v2 action keys as gestures); otherwise
    // the stage has no public clip hook, so it is dropped with a diagnostic.
    function beatsOf(intent) {
      const top = {};
      for (const field of BEAT) if (intent[field] !== undefined) top[field] = intent[field];
      const steps = Array.isArray(intent.steps) && intent.steps.length ? intent.steps
        : Object.keys(top).length ? [{ ms: intent.durationMs ?? 1000 }] : [];
      return steps.map((step, index) => {
        const beat = { ...top, ...step };
        if (index === 0 && beat.spawn === undefined && intent.spawn) beat.spawn = intent.spawn;
        if (beat.clip !== undefined) {
          if (!beat.gesture && opts.clipKeys?.has(beat.clip)) beat.gesture = beat.clip;
          else warnOnce("clip \"" + beat.clip + "\" has no stage hook" + (beat.gesture ? " beside a gesture" : "") + "; ignored");
          delete beat.clip;
        }
        return beat;
      });
    }

    function apply(intent, now, kind, signal) {
      if (blocked()) return false;
      const beats = beatsOf(intent);
      pendingBeats = beats; pendingTopSpawn = intent.spawn;
      let accepted;
      try {
        accepted = beats.length > 0 && runner.inject(beats, now, intent.priority, intent.id || "script", kind || undefined, signal);
      } finally { pendingBeats = pendingTopSpawn = null; }
      spawn(intent.spawn, accepted && beats.some(b => b.gesture || b.clip) ? owner : null);
      const ms = beats.reduce((total, beat) => total + (beat.ms || 0), 0) || intent.durationMs || 0;
      // Speech-only intents obey the same holder rule as inject: never over a
      // directed (62) or higher-priority beat.
      const free = () => (runner.tick(now)?.entry.priority ?? -Infinity) <= Math.min(55, intent.priority);
      const spoken = !!intent.speech && (accepted || !beats.length && free()) && !!opts.speak?.(intent.speech, ms);
      if (accepted || spoken) opts.wake?.();
      return accepted;
    }

    function fire(kind, now, guards, signal) {
      if (kind === "brain.state") {
        const atMs = Number.isFinite(signal?.atMs) ? signal.atMs : (Number.isFinite(now) ? now : Date.now());
        return commitBrainState(signal?.brain || signal?.payload || signal, { S, fireFn: fire, isLive: () => live, atMs });
      }
      if (!live) return orig.fire.call(runner, kind, now, guards, signal);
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
      if (sandbox.contract() === "update") {
        const updateEvent = event || lib.translateUpdateClassic(kind, cleanTimestamp(now), { typing: ctx().input.typing });
        if (updateEvent) sandbox.queueEvent(updateEvent);
        if (kind === "mail.recv") sandbox.queueEvent({ kind: "mail:received", atMs: cleanTimestamp(now), payload: {} });
        if (sandbox.isUpdateActive()) return;
        // A reversible fallback restores built-ins immediately.
        if (!isDirectBrain) orig.fire.call(runner, kind, now, guards, signal);
        return;
      }
      const active = sandbox.state().status === "active";
      if (!event || !active || (!isDirectInput && !isDirectBrain && urgent.has(kind))) {
        if (!isDirectBrain) orig.fire.call(runner, kind, now, guards, signal);
        // Urgent kinds still reach the script for its own state; the intent is discarded.
        if (event && active) sandbox.onEvent(event, context || ctx()).catch(() => {});
        return;
      }
      const at = epoch, reply = replyEpoch, snapshot = guards ? { ...guards } : guards;
      const settle = result => {
        // reset()/clear() or a finished reply since dispatch would have
        // removed the classic beat too; a replaced runner is gone.
        if (at !== epoch || S.runner !== runner || kind === "session.replying" && reply !== replyEpoch) return;
        const intent = result && !result.fallback ? result.intent : null;
        if (live && intent && !blocked()) {
          apply(intent, now, kind, signal);
          return;
        }
        if (!isDirectBrain) orig.fire.call(runner, kind, now, snapshot, signal);
      };
      sandbox.onEvent(event, context || ctx()).then(settle, () => settle(null));
    }

    runner.fire = fire;
    runner.reset = function () { epoch++; return orig.reset.apply(runner, arguments); };
    runner.clear = function () { epoch++; return orig.clear.apply(runner, arguments); };
    runner.endReply = function () { replyEpoch++; return orig.endReply.apply(runner, arguments); };

    return {
      fire, ctx, apply, translator,
      deliverMark(ev) {
        if (!live || S.runner !== runner || opts.isLive?.() === false ||
            sandbox.contract() !== "legacy" || sandbox.state().status !== "active") return;
        const at = epoch;
        sandbox.onEvent(ev, ctx()).then(result => {
          if (live && at === epoch && S.runner === runner && opts.isLive?.() !== false &&
              sandbox.contract() === "legacy" && sandbox.state().status === "active" &&
              result?.intent && !result.fallback && !blocked()) apply(result.intent, S.now, null, null);
        }, () => {});
      },
      onTick(intent) {
        if (live && S.runner === runner && !blocked()) apply(intent, S.now, null, null);
      },
      unwrap() {
        if (!live) return;
        live = false;
        runner.hooks.onStep = previousStep;
        Object.assign(runner, orig);
      }
    };
  }

  function speak(S, text, ms) {
    if (!text || !S.rig || !S.vrmRailVisible || S.doc?.hidden || S.rig.isContextLost?.()) return false;
    const ttl = Math.min(15000, Math.max(2500, ms || 0));
    const durationMs = Math.min(ttl, C.vrmSpeech?.estimateDurationMs?.(text) || ttl);
    S.quipUntil = performance.now() + durationMs;
    S.pendingQuip = text;
    S.rig.startSpeech?.(text, { durationMs, mouthOnly: true });
    return true;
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

  function reportState(att, state) {
    if (current !== att) return;
    if (state?.status === "active") report(att.S, att.pack.id, "active", "");
    else if (state?.status === "fallback") report(att.S, att.pack.id, "fallback", state.reason);
  }

  function onDiagnostic(diagnostic) {
    const att = current;
    if (!att || diagnostic.packId !== att.pack.id || diagnostic.etag !== revOf(att)) return;
    if (diagnostic.kind === "fallback") {
      att.S.rig?.clearSpawns?.("sm");
      att.S.rig?.setUpdatePathActive?.(false);
      att.S.rig?.setMixerState?.(null);
      att.S.mixerState = null;
      report(att.S, att.pack.id, "fallback", diagnostic.message);
    }
    else if (diagnostic.kind === "ready") report(att.S, att.pack.id, "active", "");
    else if (diagnostic.message) warnOnce(diagnostic.kind + ": " + diagnostic.message);
  }

  function stop(att) {
    att.S.rig?.clearSpawns?.("sm");
    att.S.rig?.setUpdatePathActive?.(false);
    att.S.rig?.setMixerState?.(null);
    att.S.rig?.setSessionSwitchCallback?.(null);
    att.S.rig?.setClipMarkCallback?.(null);
    att.S.mixerState = null;
    att.stopSignals?.();
    att.stopSignals = null;
    att.stopMixer?.(); att.stopSwap?.();
    att.stopTicker?.();
    att.stopTicker = null;
    att.wrap?.unwrap();
    att.wrap = null;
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

  async function start(att) {
    report(att.S, att.pack.id, "loading", "");
    let lib, scriptText;
    let rev = revOf(att);
    const wanted = rev;
    try {
      lib = await loadLib();
      const got = await fetchScript(att.pack.id, rev, att.S.cancel?.signal);
      scriptText = got.text;
      rev = got.rev;
    } catch (error) {
      if (current === att && revOf(att) === wanted) report(att.S, att.pack.id, "fallback", String(error?.message || error));
      return;
    }
    if (current !== att || att.wrap || revOf(att) !== wanted || prefersBuiltin(att.pack.id)) return;
    // Diagnostics and later announcements compare against the served rev.
    att.etag = rev;
    const table = lib.mergeScenarioTable(window.WsCompanionBuiltins?.scenarios || {}, att.pack.manifest?.scenarios);
    const { catalog, clipKeys } = catalogOf(lib, att.pack, table);
    if (!host) {
      host = lib.createSandboxHost();
      host.onDiagnostic(onDiagnostic);
    }
    liveSignals = lib.createLiveSignals(event => {
      if (current !== att) return;
      if (host.contract() === "update") host.queueEvent(event);
      else if (event.kind === "clip:mark") att.wrap?.deliverMark(event);
    }, () => Date.now());
    for (const [topic, data] of Object.entries(queuedMetadata)) liveSignals.report(topic, data);
    queuedMetadata = {};
    att.stopSignals = lib.bindLiveProducers(C, att.S);
    function syncAuthority() {
      if (current !== att) return;
      const active = host.isUpdateActive();
      att.S.rig?.setUpdatePathActive?.(active);
      if (!active) { att.S.mixerState = null; att.S.rig?.setMixerState?.(null); }
    }
    att.stopMixer = host.onMixerState(state => {
      if (current !== att) return;
      if (state?.fallback) att.S.rig?.clearSpawns?.("sm");
      att.S.mixerState = state?.fallback ? null : state;
      syncAuthority();
      att.S.rig?.setMixerState?.(att.S.mixerState, !att.S.characterHidden && att.S.model?.renderer === "vrm"
        && att.S.vrmRailVisible && !att.S.doc.hidden && !att.S.root?.hasAttribute?.("data-fdim"));
      wake(att.S);
    });
    att.stopSwap = host.onSwapLaptop(epoch => att.S.rig?.commitLaptopSwap?.(epoch));
    att.S.rig?.setSessionSwitchCallback?.(changed => liveSignals.report("session:switch", { changed }));
    att.S.rig?.setClipMarkCallback?.((name, clip, timeSec, frameToken) =>
      liveSignals.clipMark({ mark: name, clip, timeSec }, frameToken));
    att.wrap = wrapRunner(att.S, att.runner, {
      lib, host, table, catalog, clipKeys, isLive: () => current === att,
      speak: (text, ms) => speak(att.S, text, ms),
      wake: () => wake(att.S)
    });
    // The stage clears a pack without a new attach (no pack / a 2D pack); the
    // ticker notices the stage dropped this pack and releases the sandbox.
    const getCtx = () => {
      if (att.S.model !== att.pack && current === att) queueMicrotask(() => {
        if (current !== att) return;
        detach();
        disposeHost();
        report(att.S, "", "none", "");
      });
      host.setPaused(!!(att.S.doc?.hidden || att.S.characterHidden || att.S.vrmRailVisible === false));
      syncAuthority();
      return att.wrap?.ctx() || {};
    };
    att.installTicker = () => {
      att.stopTicker?.();
      syncAuthority();
      att.stopTicker = host.contract() === "update"
        ? host.startUpdateTicker(getCtx, undefined, () => att.S.rig?.getCoLeadState?.()?.pendingLaptopSwapEpoch || 0)
        : host.startTicker(getCtx, intent => att.wrap?.onTick(intent));
    };
    const loadingWrap = att.wrap;
    try {
      const state = await host.load({ packId: att.pack.id, etag: rev, scriptText, builtinScenarios: table, ctx: att.wrap.ctx() });
      if (current !== att || att.wrap !== loadingWrap || revOf(att) !== rev) return;
      reportState(att, state);
      att.installTicker();
    } catch (error) {
      if (current === att) report(att.S, att.pack.id, "fallback", String(error?.message || error));
    }
  }

  function detachInternal(preserveBrain) {
    const prevS = current?.S || activeRunnerEntry?.S || null;
    if (current) stop(current);
    current = null;
    liveSignals = null;
    dormant = null;
    activeRunnerEntry = null;
    resetLiveInput();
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
  // builds the pack's runner. Without an eligible script it only detaches.
  function attach(S, pack) {
    detachInternal(true);
    if (S && typeof S === "object") S.brain = getBrainContext();
    ensureChannel();
    bindStage(S);
    if (!eligible(pack)) {
      disposeHost();
      dormant = pack?.id ? { S, pack } : null;
      report(S, pack?.id, "none", "");
      return;
    }
    activate(S, pack, "");
  }

  function activate(S, pack, etag) {
    dormant = null;
    const att = current = { S, pack, runner: S.runner, wrap: null, stopTicker: null, etag };
    if (prefersBuiltin(pack.id)) {
      disposeHost();
      report(S, pack.id, "builtin", "");
      return;
    }
    start(att);
  }

  function engineChanged(packId, builtin) {
    const att = current;
    if (!att || att.pack.id !== packId) return;
    if (builtin) {
      stop(att);
      disposeHost();
      report(att.S, packId, "builtin", "");
    } else if (!att.wrap) {
      start(att);
    }
  }

  function retry(packId) {
    const att = current;
    if (!att || att.pack.id !== packId || prefersBuiltin(packId)) return;
    if (att.wrap && host) {
      report(att.S, packId, "loading", "");
      host.retry().then(state => {
        if (current !== att) return;
        reportState(att, state);
        att.installTicker?.();
      }, () => {});
    } else {
      stop(att);
      start(att);
    }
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

  C.stateMachine = {
    attach, detach, wrapRunner, retry, setBuiltin, prefersBuiltin, eligible, fetchScript, reportInput,
    reportBrain, resetBrain, reportMetadata, reportSignal, isUpdateActive, scriptOwnsBase, composeBeat, syncVisibility,
    brain() { return getBrainContext(); },
    status() { return { ...last }; },
    recordSpawn, diagnostics() { return { spawns: { ...spawnStats }, signals: liveSignals?.diagnostics() || null }; },
    CHANNEL, PREF
  };
})();
